//go:build integration

package docker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yang482/kube-dryfit/internal/measure"
)

const (
	integrationTimeout        = 60 * time.Second
	integrationCleanupTimeout = 10 * time.Second
	// 기반 이미지를 내려받는 시간도 포함한다.
	integrationBuildTimeout = 5 * time.Minute
)

// docker는 테스트 준비와 정리에 쓰는 명령을 기한 안에 실행한다.
func docker(timeout time.Duration, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.WaitDelay = time.Second
	return cmd.CombinedOutput()
}

// cleanupContext는 테스트의 취소와 무관하게 정리할 수 있는 기한을 둔다.
func cleanupContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), integrationCleanupTimeout)
}

// buildSample은 샘플 앱에 환경 변수를 넣은 테스트용 이미지를 만들고, 끝나면 만든 태그만 지운다.
// golang 이미지가 로컬에 없으면 docker build가 내려받는다.
func buildSample(t *testing.T, env string) string {
	t.Helper()
	source := filepath.Join("..", "..", "testdata", "sample-app")
	dockerfile, err := os.ReadFile(filepath.Join(source, "Dockerfile"))
	if err != nil {
		t.Fatalf("read Dockerfile: %v", err)
	}

	image := fmt.Sprintf("kube-dryfit-test:%d", time.Now().UnixNano())
	path := filepath.Join(t.TempDir(), "Dockerfile")
	if err := os.WriteFile(path, []byte(string(dockerfile)+"\nENV "+env+"\n"), 0o600); err != nil {
		t.Fatalf("write Dockerfile: %v", err)
	}
	if output, err := docker(integrationBuildTimeout, "build", "--tag", image, "--file", path, source); err != nil {
		t.Fatalf("build sample image: %v\n%s", err, output)
	}
	t.Cleanup(func() {
		if output, err := docker(integrationCleanupTimeout, "image", "rm", image); err != nil {
			t.Errorf("remove sample image: %v\n%s", err, output)
		}
	})
	return image
}

// recorder는 정리 여부를 확인할 수 있도록 회차 정보를 기록한다.
type recorder struct {
	*Client
	run     measure.Run
	started func()
}

func (r *recorder) Create(ctx context.Context, spec measure.Spec) (string, error) {
	r.run = spec.Run
	return r.Client.Create(ctx, spec)
}

func (r *recorder) Start(ctx context.Context, id string) error {
	err := r.Client.Start(ctx, id)
	if err == nil && r.started != nil {
		r.started()
	}
	return err
}

func (r *recorder) assertRemoved(t *testing.T) {
	t.Helper()
	ctx, cancel := cleanupContext()
	defer cancel()
	output, err := r.Client.run(ctx, r.Client.host, "container", "ls", "--all", "--quiet",
		"--filter", "label="+labelRunID+"="+r.run.ID)
	if err != nil {
		t.Fatalf("list containers: %v", err)
	}
	if output != "" {
		t.Errorf("container %s was not removed", r.run.Name)
	}
}

func TestIntegrationStartup(t *testing.T) {
	const delay = time.Second
	tests := []struct {
		name    string
		env     string
		maxWait time.Duration
		check   func(*testing.T, measure.StartupResult)
	}{
		{
			name: "ready", env: "SAMPLE_START_DELAY=1s", maxWait: 30 * time.Second,
			check: func(t *testing.T, result measure.StartupResult) {
				if result.Outcome != measure.Ready || result.HostElapsed < delay {
					t.Errorf("result = %+v, want ready after at least %v", result, delay)
				}
			},
		},
		{
			name: "exited", env: "SAMPLE_MODE=exit SAMPLE_START_DELAY=1s", maxWait: 30 * time.Second,
			check: func(t *testing.T, result measure.StartupResult) {
				if result.Outcome != measure.Exited || result.ExitCode != 1 {
					t.Errorf("result = %+v, want exit code 1", result)
				}
			},
		},
		{
			name: "timed out", env: "SAMPLE_MODE=unready", maxWait: 3 * time.Second,
			check: func(t *testing.T, result measure.StartupResult) {
				if result.Outcome != measure.TimedOut || result.LastStatus != 503 {
					t.Errorf("result = %+v, want timeout with status 503", result)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			image := buildSample(t, tt.env)
			ctx, cancel := context.WithTimeout(t.Context(), integrationTimeout)
			defer cancel()
			runtime := &recorder{Client: New()}

			result, err := startup(ctx, runtime, measure.Config{
				Image: image, Port: 8080, Path: "/ready", MaxWait: tt.maxWait,
			})
			if err != nil {
				t.Fatalf("startup() error = %v", err)
			}
			tt.check(t, result)
			runtime.assertRemoved(t)
		})
	}
}

// oomRecorder는 상태를 조회하기 직전에 docker가 기록한 메모리 부족 여부를 따로 읽어 둔다.
// 조회한 뒤에 읽으면 그사이 기록이 바뀌어 측정 결과와 다를 수 있다.
type oomRecorder struct {
	*recorder
	reported string
	err      error
}

func (r *oomRecorder) Inspect(ctx context.Context, id string, port int) (measure.State, error) {
	r.reported, r.err = r.Client.run(ctx, r.Client.host, "container", "inspect", "--format", "{{.State.OOMKilled}}", id)
	return r.recorder.Inspect(ctx, id, port)
}

func TestIntegrationOutOfMemory(t *testing.T) {
	// 종료를 기다리는 도중에 메모리 제한을 넘도록 시작을 늦춘다.
	image := buildSample(t, "SAMPLE_MODE=oom SAMPLE_START_DELAY=1s")
	ctx, cancel := context.WithTimeout(t.Context(), integrationTimeout)
	defer cancel()
	runtime := &oomRecorder{recorder: &recorder{Client: New()}}

	result, err := startup(ctx, runtime, measure.Config{
		Image: image, Port: 8080, Path: "/ready", MaxWait: 30 * time.Second,
		Limits: measure.Limits{MemoryBytes: measure.Limit{Specified: true, Value: 64 << 20}},
	})
	if err != nil {
		t.Fatalf("startup() error = %v", err)
	}
	if result.Outcome != measure.Exited || result.ExitCode != 137 || result.OOMUnconfirmed {
		t.Errorf("result = %+v, want exit code 137 and a confirmed state", result)
	}
	// docker가 메모리 부족을 기록하지 않는 경우도 있으므로 기록했을 때만 결과에 전달됐는지 확인한다.
	switch {
	case runtime.err != nil:
		t.Errorf("read docker state: %v", runtime.err)
	case runtime.reported == "true" && !result.OOMKilled:
		t.Errorf("result = %+v, want the out-of-memory kill reported by docker", result)
	case runtime.reported != "true":
		t.Logf("docker reported OOMKilled=%s", runtime.reported)
	}
	runtime.assertRemoved(t)
}

// 별도의 docker 설정 디렉터리를 쓰므로 사용자의 컨텍스트를 바꾸지 않고, 주소에 연결하지도 않는다.
func TestIntegrationEndpointSelection(t *testing.T) {
	const (
		local  = "unix:///var/run/docker.sock"
		remote = "tcp://192.0.2.1:2375"
	)
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	for name, host := range map[string]string{"test-local": local, "test-remote": remote} {
		if output, err := docker(integrationCleanupTimeout, "context", "create", name, "--docker", "host="+host); err != nil {
			t.Fatalf("create context: %v\n%s", err, output)
		}
	}

	tests := []struct {
		name          string
		host, context string
		wantErr       bool
	}{
		{name: "default"},
		{name: "local host", host: local},
		{name: "remote host", host: remote, wantErr: true},
		{name: "local context", context: "test-local"},
		{name: "remote context", context: "test-remote", wantErr: true},
		{name: "missing context", context: "test-missing", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// docker는 빈 값을 설정하지 않은 것으로 본다.
			t.Setenv("DOCKER_HOST", tt.host)
			t.Setenv("DOCKER_CONTEXT", tt.context)
			if err := New().checkEndpoint(t.Context()); (err != nil) != tt.wantErr {
				t.Errorf("checkEndpoint() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// 환경 변수의 우선순위를 가정하지 않고, 조회한 주소가 docker가 실제로 연결하는 주소인지 확인한다.
func TestIntegrationEndpointMatchesConnection(t *testing.T) {
	const (
		fromContext = "unix:///nonexistent/from-context.sock"
		fromHost    = "unix:///nonexistent/from-host.sock"
	)
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	if output, err := docker(integrationCleanupTimeout, "context", "create", "test", "--docker", "host="+fromContext); err != nil {
		t.Fatalf("create context: %v\n%s", err, output)
	}
	t.Setenv("DOCKER_CONTEXT", "test")
	t.Setenv("DOCKER_HOST", fromHost)

	client := New()
	inspected, err := client.run(t.Context(), "", "context", "inspect", "--format", "{{.Endpoints.docker.Host}}")
	if err != nil {
		t.Fatalf("inspect context: %v", err)
	}
	if inspected != fromContext && inspected != fromHost {
		t.Fatalf("inspected endpoint = %q, want one of the test endpoints", inspected)
	}
	_, err = client.run(t.Context(), "", "version", "--format", "{{.Server.Version}}")
	if err == nil || !strings.Contains(err.Error(), inspected) {
		t.Errorf("docker version error = %v, want a failed connection to %s", err, inspected)
	}
}

// 연결 주소를 확인한 뒤 환경 변수가 바뀌어도 처음 확인한 데몬을 써야 한다.
func TestIntegrationEndpointIsPinned(t *testing.T) {
	image := buildSample(t, "SAMPLE_MODE=ready")
	runtime := &recorder{Client: New()}
	report, err := measure.Repeat(t.Context(), runtime, measure.Config{
		Image: image, Port: 8080, Path: "/ready", MaxWait: 30 * time.Second,
	}, 2, measure.Progress{Round: func(number int, _ measure.Round) {
		if number == 1 {
			t.Setenv("DOCKER_HOST", "unix:///nonexistent/other.sock")
		}
	}})
	if err != nil || report.Single.Ready() != 2 {
		t.Errorf("Repeat() = %+v, %v, want two ready runs", report, err)
	}
	runtime.assertRemoved(t)
}

func TestIntegrationRenamedContainerIsReported(t *testing.T) {
	image := buildSample(t, "SAMPLE_MODE=ready")
	ctx, cancel := context.WithTimeout(t.Context(), integrationTimeout)
	defer cancel()
	client := New()
	id := fmt.Sprintf("rename-%d", time.Now().UnixNano())
	run := measure.Run{ID: id, Name: "kube-dryfit-" + id}

	container, err := client.Create(ctx, measure.Spec{Run: run, Image: image, Port: 8080})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := cleanupContext()
		defer cancel()
		if _, err := client.run(ctx, "", "rm", "-f", "-v", container); err != nil {
			t.Errorf("remove renamed container %s: %v", container, err)
		}
	})
	if _, err := client.run(ctx, "", "rename", container, run.Name+"-renamed"); err != nil {
		t.Fatalf("rename container: %v", err)
	}

	if err := client.Remove(ctx, run, false); !errors.Is(err, errRenamed) {
		t.Errorf("Remove() error = %v, want %v", err, errRenamed)
	}
	if _, err := client.run(ctx, "", "container", "inspect", "--format", "{{.Id}}", container); err != nil {
		t.Errorf("renamed container was removed: %v", err)
	}
}

func TestIntegrationEnvFile(t *testing.T) {
	const secret = "fake-secret"
	image := buildSample(t, "SAMPLE_MODE=ready")
	tests := []struct {
		name, content string
		wantErr       bool
	}{
		{name: "applied", content: "SAMPLE_MODE=exit\n"},
		{name: "name with space", content: "MY " + secret + "=value\n", wantErr: true},
		{name: "no name", content: "=" + secret + "\n", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "test.env")
			if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
				t.Fatalf("write env file: %v", err)
			}
			runtime := &recorder{Client: New()}
			result, err := startup(t.Context(), runtime, measure.Config{
				Image: image, Port: 8080, Path: "/ready", MaxWait: 30 * time.Second, EnvFile: path,
			})
			runtime.assertRemoved(t)
			if !tt.wantErr {
				if err != nil || result.Outcome != measure.Exited {
					t.Errorf("startup() = %+v, %v, want the app to exit", result, err)
				}
				return
			}
			if err == nil || errors.Is(err, measure.ErrCreateUncertain) || !strings.Contains(err.Error(), "invalid format") {
				t.Errorf("startup() error = %v, want a definite env file error", err)
			}
			if err != nil && strings.Contains(err.Error(), secret) {
				t.Errorf("startup() error exposes the env file: %v", err)
			}
		})
	}
}

func TestIntegrationNetwork(t *testing.T) {
	image := buildSample(t, "SAMPLE_MODE=ready")
	create := func(args ...string) string {
		name := fmt.Sprintf("kube-dryfit-test-%d", time.Now().UnixNano())
		if output, err := docker(integrationCleanupTimeout, append([]string{"network", "create"}, append(args, name)...)...); err != nil {
			t.Fatalf("create network: %v\n%s", err, output)
		}
		t.Cleanup(func() {
			if output, err := docker(integrationCleanupTimeout, "network", "rm", name); err != nil {
				t.Errorf("remove network: %v\n%s", err, output)
			}
		})
		return name
	}
	bridge, internal := create(), create("--internal")
	cfg := measure.Config{Image: image, Port: 8080, Path: "/ready", MaxWait: 30 * time.Second}

	cfg.Network = bridge
	attached := ""
	runtime := &recorder{Client: New()}
	runtime.started = func() {
		attached, _ = runtime.Client.run(t.Context(), "", "container", "inspect",
			"--format", "{{range $name, $_ := .NetworkSettings.Networks}}{{$name}}{{end}}", runtime.run.Name)
	}
	report, err := measure.Repeat(t.Context(), runtime, cfg, 1, measure.Progress{})
	if err != nil || report.Single.Ready() != 1 {
		t.Errorf("Repeat() = %+v, %v, want one ready run", report, err)
	}
	if attached != bridge {
		t.Errorf("attached network = %q, want %q", attached, bridge)
	}
	runtime.assertRemoved(t)

	for _, network := range []string{internal, "host", "none", bridge + "-missing"} {
		cfg.Network = network
		runtime := &recorder{Client: New()}
		if _, err := measure.Repeat(t.Context(), runtime, cfg, 1, measure.Progress{}); err == nil {
			t.Errorf("Repeat() with network %q: error = nil, want an error", network)
		}
		if runtime.run.ID != "" {
			t.Errorf("container was created on unsupported network %q", network)
		}
	}
}

func TestIntegrationKeepFailed(t *testing.T) {
	tests := []struct {
		name, env   string
		wantOutcome measure.Outcome
	}{
		{name: "exited", env: "SAMPLE_MODE=exit", wantOutcome: measure.Exited},
		{name: "timed out", env: "SAMPLE_MODE=unready", wantOutcome: measure.TimedOut},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			image := buildSample(t, tt.env)
			runtime := &recorder{Client: New()}
			t.Cleanup(func() {
				ctx, cancel := cleanupContext()
				defer cancel()
				if err := runtime.Remove(ctx, runtime.run, false); err != nil {
					t.Errorf("remove kept container %s: %v", runtime.run.Name, err)
				}
			})

			report, err := measure.Repeat(t.Context(), runtime, measure.Config{
				Image: image, Port: 8080, Path: "/ready", MaxWait: time.Second, KeepFailed: true,
			}, 3, measure.Progress{})
			if err != nil {
				t.Fatalf("Repeat() error = %v", err)
			}
			if len(report.Single) != 1 || report.Single[0].Results[0].Outcome != tt.wantOutcome || report.KeptID() == "" {
				t.Fatalf("Repeat() = %+v, want one kept %q run", report, tt.wantOutcome)
			}
			state, err := runtime.Inspect(t.Context(), report.KeptID(), 8080)
			if err != nil || state.Running {
				t.Errorf("Inspect() = %+v, %v, want a stopped container", state, err)
			}
		})
	}
}

func TestIntegrationLimits(t *testing.T) {
	image := buildSample(t, "SAMPLE_MODE=ready")
	limit := func(value int64) measure.Limit { return measure.Limit{Specified: true, Value: value} }
	cfg := measure.Config{Image: image, Port: 8080, Path: "/ready", MaxWait: 30 * time.Second}

	t.Run("applied", func(t *testing.T) {
		cfg := cfg
		cfg.Limits = measure.Limits{MilliCPU: limit(500), MemoryBytes: limit(64 << 20)}
		runtime := &recorder{Client: New()}
		result, err := startup(t.Context(), runtime, cfg)
		if err != nil {
			t.Fatalf("startup() error = %v", err)
		}
		if result.Outcome != measure.Ready || result.CPUUnconfirmed || result.MemoryUnconfirmed {
			t.Errorf("startup() = %+v, want ready with confirmed limits", result)
		}
		runtime.assertRemoved(t)
	})
	// 만들어지지 않은 것이 분명하므로 정리 기한까지 기다리지 않는다.
	t.Run("rejected", func(t *testing.T) {
		for name, limits := range map[string]measure.Limits{
			"cpu":    {MilliCPU: limit(1_000_000)},
			"memory": {MemoryBytes: limit(1 << 20)},
		} {
			cfg := cfg
			cfg.Limits = limits
			_, err := startup(t.Context(), New(), cfg)
			if err == nil || errors.Is(err, measure.ErrCreateUncertain) {
				t.Errorf("%s: startup() error = %v, want a definite rejection", name, err)
			}
		}
	})
}

// 첫 회차가 끝난 뒤 태그를 종료되는 이미지로 옮겨도 처음 확인한 이미지로 계속 측정해야 한다.
func TestIntegrationRepeatKeepsImage(t *testing.T) {
	const delay = 500 * time.Millisecond
	image := buildSample(t, "SAMPLE_START_DELAY=500ms")
	other := buildSample(t, "SAMPLE_MODE=exit")
	// 태그를 옮기면 원래 이미지가 지워질 수 있으므로 다른 태그를 하나 더 둔다.
	keep := image + "-keep"
	tag := func(source, target string) {
		if output, err := docker(integrationCleanupTimeout, "tag", source, target); err != nil {
			t.Errorf("tag image: %v\n%s", err, output)
		}
	}
	tag(image, keep)
	t.Cleanup(func() {
		if output, err := docker(integrationCleanupTimeout, "image", "rm", keep); err != nil {
			t.Errorf("remove image tag: %v\n%s", err, output)
		}
	})

	ctx, cancel := context.WithTimeout(t.Context(), integrationTimeout)
	defer cancel()
	report, err := measure.Repeat(ctx, New(), measure.Config{
		Image: image, Port: 8080, Path: "/ready", MaxWait: 30 * time.Second,
	}, 3, measure.Progress{Round: func(number int, _ measure.Round) {
		if number == 1 {
			tag(other, image)
		}
	}})
	if err != nil {
		t.Fatalf("Repeat() error = %v", err)
	}
	if len(report.Single) != 3 || report.Single.Failed() != 0 {
		t.Fatalf("Repeat() = %+v, want three ready runs", report)
	}
	for i, round := range report.Single {
		run := round.Results[0]
		if run.HostElapsed < delay {
			t.Errorf("run %d host elapsed = %v, want at least %v", i+1, run.HostElapsed, delay)
		}
	}
}

func TestIntegrationInterruptRemovesContainer(t *testing.T) {
	image := buildSample(t, "SAMPLE_MODE=unready")
	ctx, cancel := context.WithTimeout(t.Context(), integrationTimeout)
	defer cancel()
	runtime := &recorder{Client: New(), started: cancel}

	_, err := startup(ctx, runtime, measure.Config{
		Image: image, Port: 8080, Path: "/ready", MaxWait: 30 * time.Second,
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("startup() error = %v, want %v", err, context.Canceled)
	}
	runtime.assertRemoved(t)
}

func TestIntegrationNameConflictKeepsOtherContainer(t *testing.T) {
	image := buildSample(t, "SAMPLE_MODE=ready")
	ctx, cancel := context.WithTimeout(t.Context(), integrationTimeout)
	defer cancel()
	client := New()
	id := fmt.Sprintf("conflict-%d", time.Now().UnixNano())
	run := measure.Run{ID: id, Name: "kube-dryfit-" + id}

	other, err := client.run(ctx, "", "create", "--pull", "never", "--name", run.Name, image)
	if err != nil {
		t.Fatalf("create other container: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := cleanupContext()
		defer cancel()
		if _, err := client.run(ctx, "", "rm", "-f", "-v", other); err != nil {
			t.Errorf("remove other container %s: %v", other, err)
		}
	})

	_, err = client.Create(ctx, measure.Spec{Run: run, Image: image, Port: 8080})
	if err == nil || errors.Is(err, measure.ErrCreateUncertain) || !strings.Contains(err.Error(), "already in use") {
		t.Errorf("Create() error = %v, want a name conflict", err)
	}
	if err := client.Remove(ctx, run, false); err != nil {
		t.Errorf("Remove() error = %v", err)
	}
	if _, err := client.run(ctx, "", "container", "inspect", "--format", "{{.Id}}", other); err != nil {
		t.Errorf("other container was removed: %v", err)
	}
}

// groupRecorder는 함께 시작한 컨테이너들의 회차 정보를 모은다.
type groupRecorder struct {
	*Client
	runs    []measure.Run
	started func()
}

func (r *groupRecorder) Create(ctx context.Context, spec measure.Spec) (string, error) {
	r.runs = append(r.runs, spec.Run)
	return r.Client.Create(ctx, spec)
}

func (r *groupRecorder) Start(ctx context.Context, id string) error {
	err := r.Client.Start(ctx, id)
	if err == nil && r.started != nil {
		r.started()
	}
	return err
}

func TestIntegrationTogether(t *testing.T) {
	const count = 4
	tests := []struct {
		name        string
		env         string
		keepFailed  bool
		interrupt   bool
		wantOutcome measure.Outcome
		// 준비된 컨테이너가 없으면 시작이 겹쳤는지 알 수 없다.
		wantOverlapped, wantKnown bool
	}{
		{name: "ready", env: "SAMPLE_START_DELAY=1s", wantOutcome: measure.Ready, wantOverlapped: true, wantKnown: true},
		{name: "keep first failure", env: "SAMPLE_MODE=exit SAMPLE_START_DELAY=1s", keepFailed: true, wantOutcome: measure.Exited},
		{name: "interrupted", env: "SAMPLE_MODE=unready", interrupt: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			image := buildSample(t, tt.env)
			ctx, cancel := context.WithTimeout(t.Context(), integrationTimeout)
			defer cancel()
			runtime := &groupRecorder{Client: New()}
			if tt.interrupt {
				runtime.started = cancel
			}
			t.Cleanup(func() {
				ctx, cancel := cleanupContext()
				defer cancel()
				for _, run := range runtime.runs {
					if err := runtime.Remove(ctx, run, false); err != nil {
						t.Errorf("remove container %s: %v", run.Name, err)
					}
				}
			})

			round, err := measure.Together(ctx, runtime, measure.Config{
				Image: image, Port: 8080, Path: "/ready", MaxWait: 30 * time.Second, KeepFailed: tt.keepFailed,
			}, count)
			if tt.interrupt != errors.Is(err, context.Canceled) || (err != nil && !tt.interrupt) {
				t.Fatalf("Together() error = %v, want interrupted %v", err, tt.interrupt)
			}
			if round.Ready() != (tt.wantOutcome == measure.Ready) {
				t.Errorf("Together() = %+v, want outcome %q", round, tt.wantOutcome)
			}
			if overlapped, known := round.Overlapped(); overlapped != tt.wantOverlapped || known != tt.wantKnown {
				t.Errorf("Overlapped() = %v, %v, want %v, %v (start gap %v)",
					overlapped, known, tt.wantOverlapped, tt.wantKnown, round.StartGap())
			}
			for i, result := range round.Results {
				if result.Outcome != tt.wantOutcome || (result.KeptID != "") != (tt.keepFailed && i == 0) {
					t.Errorf("container %d = %+v, want outcome %q", i+1, result, tt.wantOutcome)
				}
			}

			if len(runtime.runs) != count {
				t.Fatalf("created runs = %v, want %d", runtime.runs, count)
			}
			listCtx, cancelList := cleanupContext()
			defer cancelList()
			for i, run := range runtime.runs {
				output, err := runtime.Client.run(listCtx, "", "container", "ls", "--all", "--quiet",
					"--filter", "label="+labelRunID+"="+run.ID)
				if err != nil {
					t.Fatalf("list containers: %v", err)
				}
				if (output != "") != (tt.keepFailed && i == 0) {
					t.Errorf("container %d left = %q", i+1, output)
				}
			}
		})
	}
}

// exitedRuntime은 준비된 컨테이너의 상태를 다시 조회하기 전에 실제로 종료되기를 기다린다.
type exitedRuntime struct {
	*groupRecorder
	mu        sync.Mutex
	inspected map[string]bool
}

func (r *exitedRuntime) Inspect(ctx context.Context, id string, port int) (measure.State, error) {
	r.mu.Lock()
	again := r.inspected[id]
	r.inspected[id] = true
	r.mu.Unlock()
	if again {
		if _, err := r.Wait(ctx, id); err != nil {
			return measure.State{}, err
		}
	}
	return r.groupRecorder.Inspect(ctx, id, port)
}

func TestIntegrationExitAfterReady(t *testing.T) {
	image := buildSample(t, "SAMPLE_MODE=exit-after-ready")
	ctx, cancel := context.WithTimeout(t.Context(), integrationTimeout)
	defer cancel()
	runtime := &exitedRuntime{groupRecorder: &groupRecorder{Client: New()}, inspected: map[string]bool{}}

	round, err := measure.Together(ctx, runtime, measure.Config{
		Image: image, Port: 8080, Path: "/ready", MaxWait: 30 * time.Second,
	}, 2)
	if err != nil {
		t.Fatalf("Together() error = %v", err)
	}
	if round.Ready() {
		t.Error("Ready() = true, want false")
	}
	for i, result := range round.Results {
		if result.Outcome != measure.Ready || !result.ExitedAfterReady || result.ExitCode != 1 || result.HostElapsed <= 0 {
			t.Errorf("container %d = %+v, want ready and then exit code 1", i+1, result)
		}
	}
	for _, run := range runtime.runs {
		output, err := runtime.Client.run(ctx, "", "container", "ls", "--all", "--quiet", "--filter", "label="+labelRunID+"="+run.ID)
		if err != nil || output != "" {
			t.Errorf("container %s left = %q, %v", run.Name, output, err)
		}
	}
}
