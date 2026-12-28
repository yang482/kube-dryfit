package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yang482/kube-dryfit/internal/measure"
)

func TestParseArgs(t *testing.T) {
	valid := []string{"measure", "--image", "api:local", "--port", "8080", "--path", "/ready"}
	with := func(extra ...string) []string {
		return append(append([]string{}, valid...), extra...)
	}
	want := options{
		config: measure.Config{Image: "api:local", Port: 8080, Path: "/ready", MaxWait: defaultMaxWait},
		runs:   3,
	}
	shortWait := want
	shortWait.config.MaxWait = 3 * time.Second
	limited := want
	limited.config.Limits = measure.Limits{
		MilliCPU:    measure.Limit{Specified: true, Value: 500},
		MemoryBytes: measure.Limit{Specified: true},
	}
	directory := t.TempDir()
	envFile := filepath.Join(directory, "test.env")
	if err := os.WriteFile(envFile, []byte("A=value\n"), 0o600); err != nil {
		t.Fatalf("write env file: %v", err)
	}
	environment := want
	environment.config.Network, environment.config.EnvFile = "test", envFile
	keepFailed := want
	keepFailed.config.KeepFailed = true
	oneRun := want
	oneRun.runs = 1

	tests := []struct {
		name    string
		args    []string
		want    options
		wantErr bool
	}{
		{name: "defaults", args: valid, want: want},
		{name: "max wait", args: with("--max-wait", "3s"), want: shortWait},
		{name: "limits", args: with("--cpu", "500m", "--memory", "none"), want: limited},
		{name: "invalid cpu", args: with("--cpu", "half"), wantErr: true},
		{name: "invalid memory", args: with("--memory", "768M"), wantErr: true},
		{name: "environment", args: with("--network", "test", "--env-file", envFile), want: environment},
		{name: "host network", args: with("--network", "host"), wantErr: true},
		{name: "no network", args: with("--network", "none"), wantErr: true},
		{name: "container network", args: with("--network", "container:other"), wantErr: true},
		{name: "empty network", args: with("--network", ""), wantErr: true},
		{name: "network looks like option", args: with("--network=--help"), wantErr: true},
		{name: "missing env file", args: with("--env-file", envFile+".missing"), wantErr: true},
		{name: "env file is a directory", args: with("--env-file", directory), wantErr: true},
		{name: "empty env file name", args: with("--env-file", ""), wantErr: true},
		{name: "keep failed", args: with("--keep-failed"), want: keepFailed},
		{name: "one run", args: with("--runs", "1"), want: oneRun},
		{name: "zero runs", args: with("--runs", "0"), wantErr: true},
		{name: "negative runs", args: with("--runs", "-1"), wantErr: true},
		{name: "too many runs", args: with("--runs", "101"), wantErr: true},
		{name: "fractional runs", args: with("--runs", "1.5"), wantErr: true},
		{name: "no command", wantErr: true},
		{name: "unknown command", args: []string{"apply"}, wantErr: true},
		{name: "unknown option", args: with("--unknown"), wantErr: true},
		{name: "extra argument", args: with("extra"), wantErr: true},
		{name: "missing image", args: []string{"measure", "--port", "8080", "--path", "/ready"}, wantErr: true},
		{name: "image looks like option", args: with("--image=--privileged"), wantErr: true},
		{name: "missing port", args: []string{"measure", "--image", "api:local", "--path", "/ready"}, wantErr: true},
		{name: "port out of range", args: with("--port", "65536"), wantErr: true},
		{name: "missing path", args: []string{"measure", "--image", "api:local", "--port", "8080"}, wantErr: true},
		{name: "relative path", args: with("--path", "ready"), wantErr: true},
		{name: "invalid path", args: with("--path", "/%zz"), wantErr: true},
		{name: "zero max wait", args: with("--max-wait", "0s"), wantErr: true},
		{name: "max wait without unit", args: with("--max-wait", "3"), wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseArgs(tt.args)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseArgs() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && got != tt.want {
				t.Errorf("parseArgs() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseArgsHelp(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"measure", "--help"}} {
		if _, err := parseArgs(args); !errors.Is(err, flag.ErrHelp) {
			t.Errorf("parseArgs(%v) error = %v, want %v", args, err, flag.ErrHelp)
		}
	}
}

func TestExitCode(t *testing.T) {
	ready := readyResult(time.Second)
	wrongMemory := ready
	wrongMemory.MemoryUnconfirmed = true
	exited := measure.StartupResult{Outcome: measure.Exited, ExitCode: 1}
	suspect := measure.StartupResult{Outcome: measure.Ready, ReadyAfter: -time.Second, HostElapsed: time.Second}
	cleanupErr := &measure.CleanupError{Container: "kube-dryfit-test", Err: errors.New("remove failed")}
	tests := []struct {
		name        string
		runs        []measure.StartupResult
		err         error
		interrupted bool
		want        int
	}{
		{name: "all ready", runs: []measure.StartupResult{ready, ready}, want: exitOK},
		{name: "some exited", runs: []measure.StartupResult{ready, exited, ready}, want: exitNotReady},
		{name: "timed out", runs: []measure.StartupResult{{Outcome: measure.TimedOut}}, want: exitNotReady},
		{name: "some clocks suspect", runs: []measure.StartupResult{ready, suspect}, want: exitOK},
		{name: "some limits mismatched", runs: []measure.StartupResult{ready, wrongMemory}, want: exitOK},
		{name: "all limits mismatched", runs: []measure.StartupResult{wrongMemory}, want: exitNotReady},
		{name: "all clocks suspect", runs: []measure.StartupResult{suspect}, want: exitNotReady},
		{name: "runtime error", runs: []measure.StartupResult{ready}, err: errors.New("connection failed"), want: exitError},
		{name: "interrupted", runs: []measure.StartupResult{exited}, err: context.Canceled, interrupted: true, want: exitInterrupted},
		{name: "cleanup failed after exit", runs: []measure.StartupResult{exited}, err: cleanupErr, want: exitError},
		{
			name:        "interrupted after keeping",
			runs:        []measure.StartupResult{{Outcome: measure.Exited, KeptID: "kept-id"}},
			interrupted: true,
			want:        exitNotReady,
		},
		{
			name:        "cleanup failed after interrupt",
			err:         errors.Join(context.Canceled, cleanupErr),
			interrupted: true,
			want:        exitError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tt.interrupted {
				cancel()
			}
			if got := exitCode(ctx, measure.Report{Runs: tt.runs}, tt.err); got != tt.want {
				t.Errorf("exitCode() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestRunUsage(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		want       int
		wantStdout bool
	}{
		{name: "help", args: []string{"--help"}, want: exitOK, wantStdout: true},
		{name: "invalid input", args: []string{"measure"}, want: exitUsage},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			// 입력 단계에서 끝나므로 런타임을 쓰지 않는다.
			if got := Run(t.Context(), tt.args, nil, &stdout, &stderr); got != tt.want {
				t.Errorf("Run() = %d, want %d", got, tt.want)
			}
			output, other := &stderr, &stdout
			if tt.wantStdout {
				output, other = &stdout, &stderr
			}
			if !strings.Contains(output.String(), usage) || other.Len() != 0 {
				t.Errorf("stdout = %q, stderr = %q", stdout.String(), stderr.String())
			}
		})
	}
}

// cancelledRuntime은 이미지 확인 중에 중단된 상황을 재현한다. 다른 동작은 호출되지 않아야 한다.
type cancelledRuntime struct {
	measure.Runtime
	cancel context.CancelFunc
}

func (r cancelledRuntime) Check(ctx context.Context, _, _ string) (measure.Target, error) {
	r.cancel()
	return measure.Target{}, ctx.Err()
}

func TestRunInterrupted(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var stdout, stderr bytes.Buffer
	args := []string{"measure", "--image", "api:local", "--port", "8080", "--path", "/ready"}

	if got := Run(ctx, args, cancelledRuntime{cancel: cancel}, &stdout, &stderr); got != exitInterrupted {
		t.Errorf("Run() = %d, want %d", got, exitInterrupted)
	}
	if !strings.Contains(stderr.String(), "interrupted;") || strings.Contains(stderr.String(), "error:") {
		t.Errorf("stderr = %q, want only an interruption notice", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty", stdout.String())
	}
}

// exitedRuntime은 바로 종료되는 앱과 컨테이너 보존을 재현한다.
type exitedRuntime struct{ measure.Runtime }

func (exitedRuntime) Check(context.Context, string, string) (measure.Target, error) {
	return measure.Target{ImageID: "sha256:abc"}, nil
}
func (exitedRuntime) Create(context.Context, measure.Spec) (string, error) { return "kept-id", nil }
func (exitedRuntime) Start(context.Context, string) error                  { return nil }
func (exitedRuntime) Inspect(context.Context, string, int) (measure.State, error) {
	return measure.State{ExitCode: 1}, nil
}
func (exitedRuntime) Preserve(context.Context, measure.Run) (string, error) { return "kept-id", nil }

func TestRunKeepsFailedContainer(t *testing.T) {
	var stdout, stderr bytes.Buffer
	args := []string{"measure", "--image", "api:local", "--port", "8080", "--path", "/ready", "--keep-failed"}
	if got := Run(t.Context(), args, exitedRuntime{}, &stdout, &stderr); got != exitNotReady {
		t.Errorf("Run() = %d, want %d", got, exitNotReady)
	}
	for _, want := range []string{"environment variables and logs", "docker logs kept-id", "docker rm -v kept-id"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr = %q, want %q", stderr.String(), want)
		}
	}
	if !strings.Contains(stdout.String(), "3 requested, 1 completed") {
		t.Errorf("stdout = %q, want to stop after the first run", stdout.String())
	}
}

func readyResult(after time.Duration) measure.StartupResult {
	return measure.StartupResult{Outcome: measure.Ready, LastStatus: 200, ReadyAfter: after, HostElapsed: after + 100*time.Millisecond}
}

func TestDescribe(t *testing.T) {
	tests := []struct {
		name   string
		result measure.StartupResult
		want   string
	}{
		{name: "ready", result: readyResult(1500 * time.Millisecond), want: "ready after 1.50s (HTTP 200, host elapsed 1.60s)"},
		{
			name:   "exited",
			result: measure.StartupResult{Outcome: measure.Exited, ExitCode: 7, LastError: errors.New("EOF")},
			want:   "app exited before becoming ready (exit code 7, last HTTP error: EOF)",
		},
		{
			name:   "timed out",
			result: measure.StartupResult{Outcome: measure.TimedOut, LastStatus: 503},
			want:   "app did not become ready within the maximum wait, last HTTP status: 503",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := describe(tt.result); got != tt.want {
				t.Errorf("describe() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPrintSummary(t *testing.T) {
	wrongCPU := readyResult(500 * time.Millisecond)
	wrongCPU.CPUUnconfirmed = true
	tests := []struct {
		name   string
		report measure.Report
		want   string
	}{
		{name: "not started", report: measure.Report{Image: "api:local", Requested: 3}},
		{
			name: "partial failure",
			report: measure.Report{Image: "api:local", ImageID: "sha256:abc", Requested: 5, Limits: measure.Limits{MilliCPU: measure.Limit{Specified: true, Value: 500}}, Runs: []measure.StartupResult{
				readyResult(8200 * time.Millisecond), readyResult(8500 * time.Millisecond), {Outcome: measure.TimedOut},
			}},
			want: "image: api:local (sha256:abc)\nrequested limits: cpu 500m, memory not specified\n" +
				"runs: 5 requested, 3 completed, 2 ready, 1 failed\n" +
				"startup time: min 8.20s, median 8.35s, max 8.50s (samples: 2)\n" +
				"check the port, path, and dependent services\n",
		},
		{
			name: "limit mismatch",
			report: measure.Report{Image: "api:local", ImageID: "sha256:abc", Requested: 2, Runs: []measure.StartupResult{
				readyResult(time.Second), wrongCPU,
			}},
			want: "image: api:local (sha256:abc)\nrequested limits: cpu not specified, memory not specified\n" +
				"runs: 2 requested, 2 completed, 2 ready, 0 failed\n" +
				"excluded from statistics: 1 ready runs with unreliable conditions\n" +
				"startup time: min 1.00s, median 1.00s, max 1.00s (samples: 1)\n",
		},
		{
			name:   "no runs",
			report: measure.Report{Image: "api:local", ImageID: "sha256:abc", Requested: 1},
			want: "image: api:local (sha256:abc)\nrequested limits: cpu not specified, memory not specified\nruns: 1 requested, 0 completed, 0 ready, 0 failed\n" +
				"startup time: no usable samples\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			printSummary(&output, tt.report)
			if output.String() != tt.want {
				t.Errorf("printSummary() = %q, want %q", output.String(), tt.want)
			}
		})
	}
}
