package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yang482/kube-dryfit/internal/measure"
	"github.com/yang482/kube-dryfit/internal/output"
)

func TestParseArgs(t *testing.T) {
	valid := []string{"measure", "--image", "api:local", "--port", "8080", "--path", "/ready"}
	with := func(extra ...string) []string {
		return append(append([]string{}, valid...), extra...)
	}
	want := options{
		config: measure.Config{Image: "api:local", Port: 8080, Path: "/ready", MaxWait: defaultMaxWait, ObserveAfterReady: observeTime, Concurrency: 1},
		runs:   3, language: output.English,
	}
	withPath := func(path string) options {
		opts := want
		opts.config.Path = path
		return opts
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
	korean := want
	korean.language = output.Korean
	concurrent := want
	concurrent.config.Concurrency = 4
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
		{name: "korean", args: with("--lang", "ko"), want: korean},
		{name: "unknown language", args: with("--lang", "ja"), wantErr: true},
		{name: "one run", args: with("--runs", "1"), want: oneRun},
		{name: "zero runs", args: with("--runs", "0"), wantErr: true},
		{name: "negative runs", args: with("--runs", "-1"), wantErr: true},
		{name: "too many runs", args: with("--runs", "101"), wantErr: true},
		{name: "fractional runs", args: with("--runs", "1.5"), wantErr: true},
		{name: "concurrency", args: with("--concurrency", "4"), want: concurrent},
		{name: "explicit single", args: with("--concurrency", "1"), want: want},
		{name: "zero concurrency", args: with("--concurrency", "0"), wantErr: true},
		{name: "too much concurrency", args: with("--concurrency", "11"), wantErr: true},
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
		{name: "path starting with two slashes", args: with("--path", "//example/ready"), wantErr: true},
		{name: "path with fragment", args: with("--path", "/ready#section"), wantErr: true},
		{name: "path with query", args: with("--path", "/ready?full=1&x=2"), want: withPath("/ready?full=1&x=2")},
		{name: "path with encoded hash", args: with("--path", "/ready%23section"), want: withPath("/ready%23section")},
		{name: "path outside ascii", args: with("--path", "/준비"), want: withPath("/준비")},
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

// productObserveTime은 줄이기 전의 값이다.
var productObserveTime = observeTime

// 가짜 앱을 회차마다 2초씩 지켜보지 않게 한다.
func TestMain(m *testing.M) {
	observeTime = time.Millisecond
	m.Run()
}

func TestObserveTime(t *testing.T) {
	if productObserveTime != 2*time.Second {
		t.Errorf("observe time = %v, want 2s", productObserveTime)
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

// fakeRuntime은 항상 준비되거나 바로 종료되는 앱을 재현한다.
type fakeRuntime struct {
	address string // 비어 있으면 앱이 바로 종료된다.
	created int
	// before는 회차 번호를 받아 생성 직전에 호출된다.
	before    func(run int) error
	removeErr func(run int) error
}

func newReadyRuntime(t *testing.T) *fakeRuntime {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(server.Close)
	return &fakeRuntime{address: strings.TrimPrefix(server.URL, "http://")}
}

func (f *fakeRuntime) Check(ctx context.Context, _ measure.Config) (measure.Target, error) {
	return measure.Target{ImageID: "sha256:abc"}, ctx.Err()
}

func (f *fakeRuntime) Create(ctx context.Context, _ measure.Spec) (string, error) {
	f.created++
	if f.before != nil {
		if err := f.before(f.created); err != nil {
			return "", err
		}
	}
	return "container-id", ctx.Err()
}

func (f *fakeRuntime) Start(context.Context, string) error { return nil }

func (f *fakeRuntime) Inspect(context.Context, string, int) (measure.State, error) {
	return measure.State{Running: f.address != "", ExitCode: 1, StartedAt: time.Now(), Address: f.address}, nil
}

func (f *fakeRuntime) Wait(ctx context.Context, _ string) (int, error) {
	<-ctx.Done()
	return 0, ctx.Err()
}

func (f *fakeRuntime) Remove(context.Context, measure.Run, bool) error {
	if f.removeErr != nil {
		return f.removeErr(f.created)
	}
	return nil
}

func (f *fakeRuntime) Preserve(context.Context, measure.Run) (string, error) { return "kept-id", nil }

// gatedReadyDelay는 시계가 드물게 갱신되는 Windows에서도 시작과 준비가 같은 시각으로 기록되지 않게 한다.
const gatedReadyDelay = 20 * time.Millisecond

// gatedRuntime은 만든 컨테이너가 모두 시작한 뒤에야 준비됐다고 응답해, 시작이 항상 겹치게 한다.
type gatedRuntime struct {
	*fakeRuntime
	// failInspect는 상태 조회가 실패할 컨테이너의 ID다.
	failInspect string
	// exitsLater가 참인 컨테이너는 준비된 뒤 상태를 다시 조회할 때 종료돼 있다.
	exitsLater func(number int) bool

	mu      sync.Mutex
	started *sync.Cond
	waiting map[string]bool // 만들었지만 아직 처음 조회하지 않은 컨테이너
}

func newGatedRuntime(t *testing.T) *gatedRuntime {
	t.Helper()
	g := &gatedRuntime{waiting: map[string]bool{}}
	g.started = sync.NewCond(&g.mu)
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		g.mu.Lock()
		for len(g.waiting) > 0 {
			g.started.Wait()
		}
		g.mu.Unlock()
		time.Sleep(gatedReadyDelay)
	}))
	t.Cleanup(server.Close)
	g.fakeRuntime = &fakeRuntime{address: strings.TrimPrefix(server.URL, "http://")}
	return g
}

func (g *gatedRuntime) Create(ctx context.Context, spec measure.Spec) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	_, err := g.fakeRuntime.Create(ctx, spec)
	id := strconv.Itoa(g.created)
	g.waiting[id] = true
	return id, err
}

func (g *gatedRuntime) Inspect(ctx context.Context, id string, port int) (measure.State, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	state, err := g.fakeRuntime.Inspect(ctx, id, port)
	number, _ := strconv.Atoi(id)
	if !g.waiting[id] && g.exitsLater != nil && g.exitsLater(number) {
		state.Running = false
	}
	delete(g.waiting, id)
	g.started.Broadcast()
	if id == g.failInspect {
		err = errors.New("inspect failed")
	}
	return state, err
}

func measureArgs(extra ...string) []string {
	return append([]string{"measure", "--image", "api:local", "--port", "8080", "--path", "/ready", "--cpu", "none", "--memory", "none"}, extra...)
}

const (
	candidateField = "periodSeconds: 1\n  timeoutSeconds: 1\n  failureThreshold: 30"
	heldText       = "no startupProbe recommendation:"
)

func TestRunRecommends(t *testing.T) {
	for language, comment := range map[string]string{
		"en": "# Single-instance measurement; concurrent startup not verified\n",
		"ko": "# 단독 실행 기준, 동시 시작 미검증\n",
	} {
		t.Run(language, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if got := Run(t.Context(), measureArgs("--lang", language), newReadyRuntime(t), &stdout, &stderr); got != exitOK {
				t.Fatalf("Run() = %d, want %d\n%s", got, exitOK, stderr.String())
			}
			_, yaml, found := strings.Cut(stdout.String(), comment)
			if !found || !strings.Contains(yaml, "startupProbe:\n") || !strings.HasSuffix(yaml, candidateField+"\n") {
				t.Errorf("stdout = %q, want to end with yaml", stdout.String())
			}
		})
	}
}

// 후보를 계산할 만큼 성공했더라도 측정을 마치지 못했으면 추천하지 않는다.
func TestRunStopsWithoutRecommendation(t *testing.T) {
	errRuntime := errors.New("runtime failed")
	tests := []struct {
		name       string
		runs       string
		setup      func(*fakeRuntime, context.CancelFunc)
		want       int
		wantStderr string
	}{
		{
			name: "runtime error", runs: "5", want: exitError, wantStderr: "error: run 4: create container: runtime failed",
			setup: func(f *fakeRuntime, _ context.CancelFunc) {
				f.before = func(run int) error {
					if run == 4 {
						return errRuntime
					}
					return nil
				}
			},
		},
		{
			name: "last cleanup failed", runs: "3", want: exitError, wantStderr: "docker ps --all",
			setup: func(f *fakeRuntime, _ context.CancelFunc) {
				f.removeErr = func(run int) error {
					if run == 3 {
						return errRuntime
					}
					return nil
				}
			},
		},
		{
			name: "interrupted", runs: "5", want: exitInterrupted, wantStderr: "interrupted;",
			setup: func(f *fakeRuntime, cancel context.CancelFunc) {
				f.before = func(run int) error {
					if run == 4 {
						cancel()
					}
					return nil
				}
			},
		},
		{
			name: "interrupted during last cleanup", runs: "3", want: exitInterrupted, wantStderr: "interrupted;",
			setup: func(f *fakeRuntime, cancel context.CancelFunc) {
				f.removeErr = func(run int) error {
					if run == 3 {
						cancel()
					}
					return nil
				}
			},
		},
		{
			name: "cleanup failed after interrupt", runs: "5", want: exitError, wantStderr: "docker ps --all",
			setup: func(f *fakeRuntime, cancel context.CancelFunc) {
				f.removeErr = func(run int) error {
					if run == 3 {
						cancel()
						return errRuntime
					}
					return nil
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			runtime := newReadyRuntime(t)
			tt.setup(runtime, cancel)
			var stdout, stderr bytes.Buffer
			if got := Run(ctx, measureArgs("--runs", tt.runs), runtime, &stdout, &stderr); got != tt.want {
				t.Errorf("Run() = %d, want %d", got, tt.want)
			}
			if !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("stderr = %q, want %q", stderr.String(), tt.wantStderr)
			}
			if !strings.Contains(stdout.String(), "3 completed, 3 ready") {
				t.Errorf("stdout = %q, want the partial record", stdout.String())
			}
			if strings.Contains(stdout.String(), "failureThreshold") || strings.Contains(stdout.String(), heldText) {
				t.Errorf("stdout = %q, want no recommendation or reasons", stdout.String())
			}
		})
	}
}

func TestRunHolds(t *testing.T) {
	tests := []struct {
		name          string
		args          []string
		wantCompleted string
		wantStderr    string
	}{
		{name: "app failed", args: measureArgs(), wantCompleted: "3 requested, 3 completed"},
		{name: "kept container", args: measureArgs("--keep-failed"), wantCompleted: "3 requested, 1 completed", wantStderr: "docker rm -v kept-id"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if got := Run(t.Context(), tt.args, &fakeRuntime{}, &stdout, &stderr); got != exitNotReady {
				t.Errorf("Run() = %d, want %d", got, exitNotReady)
			}
			if !strings.Contains(stdout.String(), tt.wantCompleted) || !strings.Contains(stdout.String(), heldText) ||
				strings.Contains(stdout.String(), "failureThreshold") {
				t.Errorf("stdout = %q, want %q and reasons without yaml", stdout.String(), tt.wantCompleted)
			}
			if !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("stderr = %q, want %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}

// 앞의 회차가 성공 횟수를 채웠어도 컨테이너를 남기고 멈췄으면 추천하지 않는다.
func TestRunHoldsAfterKeepingLaterRun(t *testing.T) {
	runtime := newReadyRuntime(t)
	runtime.before = func(run int) error {
		if run == 4 {
			runtime.address = ""
		}
		return nil
	}
	var stdout, stderr bytes.Buffer
	if got := Run(t.Context(), measureArgs("--runs", "5", "--keep-failed"), runtime, &stdout, &stderr); got != exitNotReady {
		t.Errorf("Run() = %d, want %d", got, exitNotReady)
	}
	if !strings.Contains(stdout.String(), "5 requested, 4 completed") || !strings.Contains(stdout.String(), heldText) ||
		strings.Contains(stdout.String(), "failureThreshold") {
		t.Errorf("stdout = %q, want four runs and reasons without yaml", stdout.String())
	}
	if !strings.Contains(stderr.String(), "docker rm -v kept-id") {
		t.Errorf("stderr = %q, want the kept container", stderr.String())
	}
}

// 단독과 동시 모두 성공 횟수를 채웠어도, 동시 회차 하나가 실패하면 단독 기준 YAML도 내지 않는다.
func TestPrintRecommendationHoldsOnConcurrentFailure(t *testing.T) {
	started := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ready := measure.StartupResult{Outcome: measure.Ready, LastStatus: 200, StartedAt: started, ReadyAfter: time.Second, HostElapsed: time.Second}
	timedOut := measure.StartupResult{Outcome: measure.TimedOut, LastStatus: 503, StartedAt: started}
	single := measure.Round{Results: []measure.StartupResult{ready}}
	four := measure.Round{Results: []measure.StartupResult{ready, ready, ready, ready}}
	report := measure.Report{
		Config: measure.Config{Concurrency: 4, Limits: measure.Limits{
			MilliCPU: measure.Limit{Specified: true}, MemoryBytes: measure.Limit{Specified: true},
		}},
		Single: measure.Rounds{single, single, single}, Concurrent: measure.Rounds{four, four, four},
	}

	var stdout, stderr bytes.Buffer
	if got := printRecommendation(output.New(&stdout, &stderr, output.English), report); got != exitOK || !strings.Contains(stdout.String(), "startupProbe:\n") {
		t.Fatalf("printRecommendation() = %d, want a recommendation before the failure\n%s", got, stdout.String())
	}

	// 최대 횟수로 쟀으면 더 늘리라고 안내하지 않는다.
	for requested, want := range map[int]bool{maxRuns - 1: true, maxRuns: false} {
		report.Requested = requested
		stdout.Reset()
		printRecommendation(output.New(&stdout, &stderr, output.English), report)
		if got := strings.Contains(stdout.String(), "more --runs"); got != want {
			t.Errorf("%d runs: stdout = %q, want advice on --runs %v", requested, stdout.String(), want)
		}
	}

	report.Concurrent = append(report.Concurrent, measure.Round{Results: []measure.StartupResult{ready, ready, timedOut, ready}})
	stdout.Reset()
	if got := printRecommendation(output.New(&stdout, &stderr, output.English), report); got != exitNotReady {
		t.Errorf("printRecommendation() = %d, want %d", got, exitNotReady)
	}
	if got := stdout.String(); strings.Count(got, "  - ") != 1 || !strings.Contains(got, "within the maximum wait") ||
		strings.Contains(got, "startupProbe:") || strings.Contains(got, "failureThreshold") {
		t.Errorf("stdout = %q, want only the timeout reason without yaml", got)
	}
}

// 입력한 수만큼 실제로 함께 시작하고 모두 기록하는지 CLI부터 확인한다.
func TestRunComparesRequestedConcurrency(t *testing.T) {
	const runs, count = 3, 4
	yaml := map[string]string{}
	for language, comment := range map[string]string{
		"en": "# Measured single and 4 concurrent starts; other counts not verified\n",
		"ko": "# 단독 및 4개 동시 시작 측정, 그 외 동시 수 미검증\n",
	} {
		runtime := newGatedRuntime(t)
		var stdout, stderr bytes.Buffer
		if got := Run(t.Context(), measureArgs("--concurrency", "4", "--lang", language), runtime, &stdout, &stderr); got != exitOK {
			t.Fatalf("%s: Run() = %d, want %d\n%s%s", language, got, exitOK, stdout.String(), stderr.String())
		}
		if want := runs + runs*count; runtime.created != want {
			t.Errorf("%s: created = %d, want %d", language, runtime.created, want)
		}
		if language == "en" {
			if got := strings.Count(stdout.String(), "4 of 4 ready"); got != runs || !strings.Contains(stdout.String(), "(samples: 12)") {
				t.Errorf("stdout = %q, want %d concurrent rounds with 12 samples", stdout.String(), runs)
			}
		}
		_, fields, found := strings.Cut(stdout.String(), comment)
		if !found {
			t.Errorf("%s: stdout = %q, want %q", language, stdout.String(), comment)
		}
		_, yaml[language], _ = strings.Cut(fields, "\n") // 측정값이 들어가는 두 번째 주석은 뺀다.
	}
	if yaml["en"] != yaml["ko"] || !strings.HasPrefix(yaml["en"], "startupProbe:\n") {
		t.Errorf("yaml = %q and %q, want equal settings", yaml["en"], yaml["ko"])
	}
}

// 준비된 뒤 종료되면 단독에서도 성공으로 세지 않는다.
func TestRunHoldsAfterExitAfterReady(t *testing.T) {
	tests := []struct {
		name        string
		exitsLater  func(number int) bool
		wantCreated int
		want        string
	}{
		{name: "single", exitsLater: func(int) bool { return true }, wantCreated: 3, want: "[2 concurrent] skipped all 3 runs because no single run succeeded\n"},
		{name: "only when concurrent", exitsLater: func(number int) bool { return number > 3 }, wantCreated: 9, want: "[2 concurrent] runs: 3 requested, 3 completed, 0 ready, 3 failed\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runtime := newGatedRuntime(t)
			runtime.exitsLater = tt.exitsLater
			var stdout, stderr bytes.Buffer
			if got := Run(t.Context(), measureArgs("--concurrency", "2"), runtime, &stdout, &stderr); got != exitNotReady {
				t.Errorf("Run() = %d, want %d", got, exitNotReady)
			}
			if runtime.created != tt.wantCreated || !strings.Contains(stdout.String(), tt.want) ||
				!strings.Contains(stdout.String(), "no longer running at the final check (exit code 1)") ||
				!strings.Contains(stdout.String(), heldText) || strings.Contains(stdout.String(), "failureThreshold") {
				t.Errorf("created = %d, stdout =\n%s\nwant %d created, %q, and reasons without yaml", runtime.created, stdout.String(), tt.wantCreated, tt.want)
			}
		})
	}
}

// 동시 회차 도중 도구 오류가 나면 끝난 회차까지만 보여주고 추천하지 않는다.
func TestRunReportsErrorDuringConcurrentRound(t *testing.T) {
	runtime := newGatedRuntime(t)
	runtime.failInspect = "6" // 단독 3개 다음 동시 회차의 세 번째
	var stdout, stderr bytes.Buffer
	if got := Run(t.Context(), measureArgs("--concurrency", "4"), runtime, &stdout, &stderr); got != exitError {
		t.Errorf("Run() = %d, want %d", got, exitError)
	}
	if !strings.Contains(stdout.String(), "[single] runs: 3 requested, 3 completed, 3 ready") ||
		!strings.Contains(stdout.String(), "[4 concurrent] runs: 3 requested, 0 completed") ||
		strings.Contains(stdout.String(), "[4 concurrent] run 1/3") || strings.Contains(stdout.String(), "startupProbe") {
		t.Errorf("stdout = %q, want only finished runs without yaml", stdout.String())
	}
	if !strings.Contains(stderr.String(), "4 concurrent, run 1: container 3: inspect container: inspect failed") {
		t.Errorf("stderr = %q, want the failed container", stderr.String())
	}
}

// 추천에 필요한 횟수보다 적게 재도 비교 결과는 보여준다.
func TestRunComparesWithoutRecommendation(t *testing.T) {
	var stdout, stderr bytes.Buffer
	runtime := newGatedRuntime(t)
	if got := Run(t.Context(), measureArgs("--runs", "1", "--concurrency", "2"), runtime, &stdout, &stderr); got != exitNotReady {
		t.Errorf("Run() = %d, want %d", got, exitNotReady)
	}
	if runtime.created != 3 || !strings.Contains(stdout.String(), "times the single median") || strings.Contains(stdout.String(), "failureThreshold") {
		t.Errorf("created = %d, stdout = %q, want a comparison without yaml", runtime.created, stdout.String())
	}
}

// limitedWriter는 정해진 바이트까지만 쓰고 그 뒤에는 디스크가 가득 찬 것처럼 실패한다.
type limitedWriter struct {
	bytes.Buffer
	limit int
}

func (w *limitedWriter) Write(data []byte) (int, error) {
	if remaining := w.limit - w.Len(); len(data) > remaining {
		written, _ := w.Buffer.Write(data[:remaining])
		return written, errors.New("disk is full")
	}
	return w.Buffer.Write(data)
}

func TestRunReportsOutputFailure(t *testing.T) {
	var full, discard bytes.Buffer
	if got := Run(t.Context(), measureArgs(), newReadyRuntime(t), &full, &discard); got != exitOK {
		t.Fatalf("Run() = %d, want %d", got, exitOK)
	}
	tests := []struct {
		name        string
		limit       int
		wantCreated int
	}{
		{name: "first run", limit: 0, wantCreated: 1},
		{name: "summary", limit: strings.Index(full.String(), "image:") + 3, wantCreated: 3},
		// 측정 시간에 따라 길이가 조금 달라져도 YAML 안에서 실패하도록 여유를 둔다.
		{name: "yaml", limit: full.Len() - 40, wantCreated: 3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runtime := newReadyRuntime(t)
			removed := 0
			runtime.removeErr = func(int) error { removed++; return nil }
			stdout := &limitedWriter{limit: tt.limit}
			var stderr bytes.Buffer
			if got := Run(t.Context(), measureArgs(), runtime, stdout, &stderr); got != exitError {
				t.Errorf("Run() = %d, want %d", got, exitError)
			}
			if !strings.Contains(stderr.String(), "error: write output: disk is full") || strings.Contains(stderr.String(), "canceled") {
				t.Errorf("stderr = %q, want only the output error", stderr.String())
			}
			if runtime.created != tt.wantCreated || removed != tt.wantCreated {
				t.Errorf("created = %d, removed = %d, want %d", runtime.created, removed, tt.wantCreated)
			}
		})
	}
}

func TestRunInterruptedBeforeStart(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var stdout, stderr bytes.Buffer
	if got := Run(ctx, measureArgs(), &fakeRuntime{}, &stdout, &stderr); got != exitInterrupted {
		t.Errorf("Run() = %d, want %d", got, exitInterrupted)
	}
	if !strings.Contains(stderr.String(), "interrupted;") || strings.Contains(stderr.String(), "error:") {
		t.Errorf("stderr = %q, want only an interruption notice", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty", stdout.String())
	}
}

// 컨테이너를 남긴 뒤에 온 중단 신호로 정리가 끝났다고 알리지 않는다.
func TestMeasurementCodeAfterKeeping(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	kept := measure.Report{Single: measure.Rounds{{Results: []measure.StartupResult{{Outcome: measure.Exited, KeptID: "kept-id"}}}}}
	if got := measurementCode(ctx, kept, nil); got != exitOK {
		t.Errorf("measurementCode() = %d, want %d", got, exitOK)
	}
}
