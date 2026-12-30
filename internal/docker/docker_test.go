package docker

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yang482/kube-dryfit/internal/measure"
)

// startup은 컨테이너 하나로 한 회차를 측정한다.
func startup(ctx context.Context, runtime measure.Runtime, cfg measure.Config) (measure.StartupResult, error) {
	round, err := measure.Together(ctx, runtime, cfg, 1)
	return round.Results[0], err
}

// checkResponse는 Check의 조회 명령에 답한다. 다른 명령이면 false를 반환한다.
func checkResponse(args []string) (string, bool) {
	switch args[0] {
	case "context":
		return "unix:///var/run/docker.sock", true
	case "version":
		return `{"version":"29.0.0","os":"linux","arch":"arm64"}`, true
	case "info":
		return `{"cpus":4,"memory":8589934592}`, true
	case "image":
		return `{"id":"sha256:image","os":"linux","arch":"amd64"}`, true
	default:
		return "", false
	}
}

var testRun = measure.Run{ID: "abc123", Name: "kube-dryfit-abc123"}

const ownedContainer = `{"id":"full-id","name":"/kube-dryfit-abc123",` +
	`"labels":{"io.kube-dryfit.managed":"true","io.kube-dryfit.run-id":"abc123"},` +
	`"state":{"running":true,"exitCode":0,"startedAt":"2026-01-02T03:04:05.123456789Z"},` +
	`"limits":{"nanoCpu":500000000,"memory":805306368,"memorySwap":805306368},` +
	`"ports":{"8080/tcp":[{"HostIp":"127.0.0.1","HostPort":"49153"}]}}`

func TestCreateArguments(t *testing.T) {
	var got []string
	client := &Client{run: func(_ context.Context, _ string, args ...string) (string, error) {
		got = args
		return "full-id", nil
	}}

	id, err := client.Create(t.Context(), measure.Spec{Run: testRun, Image: "api:local", Port: 8080})
	if err != nil || id != "full-id" {
		t.Fatalf("Create() = %q, %v", id, err)
	}
	want := []string{
		"create", "--pull", "never", "--name", "kube-dryfit-abc123",
		"--label", "io.kube-dryfit.managed=true",
		"--label", "io.kube-dryfit.run-id=abc123",
		"--publish", "127.0.0.1::8080", "api:local",
	}
	if !slices.Equal(got, want) {
		t.Errorf("docker arguments = %q, want %q", got, want)
	}
}

func TestCreateEnvironmentArguments(t *testing.T) {
	var got []string
	client := &Client{run: func(_ context.Context, _ string, args ...string) (string, error) {
		got = args
		return "full-id", nil
	}}
	spec := measure.Spec{Run: testRun, Image: "api:local", Port: 8080, Network: "network-id", EnvFile: "test.env"}
	if _, err := client.Create(t.Context(), spec); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	want := []string{"--network", "network-id", "--env-file", "test.env", "api:local"}
	if len(got) < len(want) || !slices.Equal(got[len(got)-len(want):], want) {
		t.Errorf("docker arguments = %q, want suffix %q", got, want)
	}
}

// 장비 정보는 표시에만 쓰므로 조회하지 못해도 측정할 수 있어야 한다.
func TestCheckWithoutHostInformation(t *testing.T) {
	tests := []struct {
		name   string
		output string
		err    error
	}{
		{name: "command failed", err: errors.New("info failed")},
		{name: "invalid output", output: "unexpected"},
		{name: "missing values", output: `{"cpus":null,"memory":null}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &Client{run: func(_ context.Context, _ string, args ...string) (string, error) {
				if args[0] == "info" {
					return tt.output, tt.err
				}
				output, _ := checkResponse(args)
				return output, nil
			}}
			target, err := client.Check(t.Context(), measure.Config{Image: "api:local"})
			if err != nil {
				t.Fatalf("Check() error = %v", err)
			}
			if target.ImageID != "sha256:image" || target.HostError == nil {
				t.Errorf("Check() = %+v, want an image and a host error", target)
			}
		})
	}
}

// Linux 컨테이너용이 아닌 이미지는 만들기 전에 거절한다.
func TestCheckRejectsUnsupportedImage(t *testing.T) {
	for _, system := range []string{"windows", ""} {
		client := &Client{run: func(_ context.Context, _ string, args ...string) (string, error) {
			if args[0] == "image" {
				return `{"id":"sha256:image","os":"` + system + `","arch":"amd64"}`, nil
			}
			output, _ := checkResponse(args)
			return output, nil
		}}
		target, err := client.Check(t.Context(), measure.Config{Image: "api:local"})
		if err == nil || !strings.Contains(err.Error(), "only linux container images") || target.ImageID != "" {
			t.Errorf("Check() with os %q = %+v, %v, want an unsupported image error", system, target, err)
		}
	}
}

func TestCheckNetwork(t *testing.T) {
	tests := []struct {
		name    string
		output  string
		err     error
		wantErr bool
	}{
		{name: "bridge", output: `{"id":"network-id","driver":"bridge","internal":false}`},
		{name: "internal", output: `{"id":"network-id","driver":"bridge","internal":true}`, wantErr: true},
		{name: "overlay", output: `{"id":"network-id","driver":"overlay","internal":false}`, wantErr: true},
		{name: "no id", output: `{"driver":"bridge"}`, wantErr: true},
		{name: "missing", err: errors.New("network not found"), wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &Client{run: func(_ context.Context, _ string, args ...string) (string, error) {
				if output, ok := checkResponse(args); ok {
					return output, nil
				}
				return tt.output, tt.err
			}}
			got, err := client.Check(t.Context(), measure.Config{Image: "api:local", Network: "test"})
			if (err != nil) != tt.wantErr {
				t.Fatalf("Check() error = %v, wantErr %v", err, tt.wantErr)
			}
			want := measure.Target{
				ImageID: "sha256:image", ImagePlatform: "linux/amd64", NetworkID: "network-id",
				Runtime: "Docker 29.0.0", HostPlatform: "linux/arm64", HostCPUs: 4, HostMemory: 8 << 30,
			}
			if !tt.wantErr && got != want {
				t.Errorf("Check() = %+v, want %+v", got, want)
			}
		})
	}
}

// 환경 변수 파일을 쓰면 생성, 시작, 정리 중 어느 오류에도 docker의 출력을 넣지 않는다.
func TestEnvFileHidesDockerOutput(t *testing.T) {
	const secret = "fake-secret"
	fail := func(command, stderr string) error {
		return &commandError{command: command, stderr: stderr, err: errors.New("exit status 1")}
	}
	tests := []struct {
		name       string
		createErr  error
		envFile    string
		wantReason string
		wantSecret bool
	}{
		{
			name: "invalid file", envFile: "test.env", wantReason: "invalid format",
			createErr: fail("create", "docker: --env-file: invalid env file (test.env): no variable name on line '="+secret+"'"),
		},
		{name: "unknown create error", envFile: "test.env", wantReason: "hidden", createErr: fail("create", "error: "+secret)},
		{name: "start error", envFile: "test.env", wantReason: "hidden"},
		{name: "without env file", wantReason: secret, wantSecret: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client := &Client{run: func(_ context.Context, _ string, args ...string) (string, error) {
					if output, ok := checkResponse(args); ok {
						return output, nil
					}
					if args[0] == "create" {
						return "full-id", tt.createErr
					}
					return "", fail(args[0], "error: "+secret)
				}}
				_, err := measure.Repeat(t.Context(), client, measure.Config{
					Image: "api:local", Port: 8080, Path: "/ready", MaxWait: time.Second, EnvFile: tt.envFile,
				}, 1, measure.Progress{})
				var cleanupErr *measure.CleanupError
				if !errors.As(err, &cleanupErr) {
					t.Fatalf("Repeat() error = %v, want a joined cleanup error", err)
				}
				if got := strings.Contains(err.Error(), secret); got != tt.wantSecret {
					t.Errorf("error contains docker output = %v, want %v: %v", got, tt.wantSecret, err)
				}
				if !strings.Contains(err.Error(), tt.wantReason) {
					t.Errorf("Repeat() error = %v, want reason %q", err, tt.wantReason)
				}
			})
		})
	}
}

func TestLimitArgs(t *testing.T) {
	limit := func(value int64) measure.Limit { return measure.Limit{Specified: true, Value: value} }
	tests := []struct {
		name   string
		limits measure.Limits
		want   []string
	}{
		{name: "not specified"},
		{name: "none", limits: measure.Limits{MilliCPU: limit(0), MemoryBytes: limit(0)}},
		{name: "half cpu", limits: measure.Limits{MilliCPU: limit(500)}, want: []string{"--cpus", "0.500"}},
		{name: "more than one cpu", limits: measure.Limits{MilliCPU: limit(1050)}, want: []string{"--cpus", "1.050"}},
		{
			name: "memory without swap", limits: measure.Limits{MemoryBytes: limit(768 << 20)},
			want: []string{"--memory", "805306368b", "--memory-swap", "805306368b"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := limitArgs(tt.limits); !slices.Equal(got, tt.want) {
				t.Errorf("limitArgs() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCreateUncertain(t *testing.T) {
	failed := func(stderr string) error {
		return &commandError{command: "create", stderr: stderr, err: errors.New("exit status 1")}
	}
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "not started", err: &commandError{command: "create", notStarted: true, err: errors.New("not found")}},
		{name: "name conflict", err: failed(`Error response from daemon: Conflict. The container name "/kube-dryfit-abc123" is already in use by container "other".`)},
		{name: "missing image", err: failed("Error response from daemon: No such image: api:local")},
		{name: "invalid env file", err: failed("docker: --env-file: invalid env file (test.env): variable 'A B' contains whitespaces")},
		{name: "invalid env file in docker 28", err: failed("docker: invalid env file (test.env): no variable name on line '=x'")},
		{name: "invalid env file in docker 26", err: failed("docker: poorly formatted environment: variable 'A B' contains whitespaces.")},
		{name: "invalid utf8 in docker 26", err: failed("docker: env file test.env contains invalid utf8 bytes at line 2: [255 254].")},
		{name: "missing env file in docker 28", err: failed("docker: open test.env: no such file or directory")},
		{name: "too many cpus", err: failed("Error response from daemon: range of CPUs is from 0.01 to 8.00, as there are only 8 CPUs available")},
		{name: "too little memory", err: failed("Error response from daemon: Minimum memory limit allowed is 6MB")},
		{name: "other name conflict", err: failed(`Error response from daemon: Conflict. The container name "/other" is already in use by container "x".`), want: true},
		{name: "unknown daemon error", err: failed("Error response from daemon: something failed"), want: true},
		{name: "changed wording", err: failed("Error response from daemon: name already taken"), want: true},
		{name: "connection lost", err: failed("error during connect: EOF"), want: true},
		{name: "cancelled", err: &commandError{command: "create", err: context.Canceled}, want: true},
		{name: "no id", want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &Client{run: func(context.Context, string, ...string) (string, error) { return "", tt.err }}
			_, err := client.Create(t.Context(), measure.Spec{Run: testRun, Image: "api:local", Port: 8080})
			if err == nil {
				t.Fatal("Create() error = nil, want an error")
			}
			if got := errors.Is(err, measure.ErrCreateUncertain); got != tt.want {
				t.Errorf("uncertain = %v, want %v (error: %v)", got, tt.want, err)
			}
		})
	}
}

func TestRunDockerNotStarted(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	// 이미 취소됐으므로 docker가 설치돼 있어도 실행하지 않는다.
	_, err := runDocker(ctx, "", "version")
	var commandErr *commandError
	if !errors.As(err, &commandErr) || !commandErr.notStarted {
		t.Errorf("runDocker() error = %v, want a command that was not started", err)
	}
}

func TestLocalEndpoint(t *testing.T) {
	tests := []struct {
		host string
		want bool
	}{
		{host: "unix:///var/run/docker.sock", want: true},
		{host: "npipe:////./pipe/docker_engine", want: true},
		{host: "npipe:////server/pipe/docker_engine"},
		{host: "npipe:////./pipe/"},
		{host: "unix://docker.sock"},
		{host: "unix:///"},
		{host: "tcp://127.0.0.1:2375"},
		{host: "ssh://user@192.0.2.1"},
		{host: "/var/run/docker.sock"},
		{host: ""},
	}

	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			if got := localEndpoint(tt.host); got != tt.want {
				t.Errorf("localEndpoint(%q) = %v, want %v", tt.host, got, tt.want)
			}
		})
	}
}

func TestUnsupportedEndpointStopsBeforeCreate(t *testing.T) {
	tests := []struct {
		name string
		host string
		err  error
	}{
		{name: "tcp", host: "tcp://192.0.2.1:2375"},
		{name: "ssh", host: "ssh://user@192.0.2.1"},
		{name: "empty"},
		{name: "lookup failed", err: errors.New("context not found")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var commands []string
			client := &Client{run: func(_ context.Context, _ string, args ...string) (string, error) {
				commands = append(commands, strings.Join(args[:2], " "))
				return tt.host, tt.err
			}}
			_, err := measure.Repeat(t.Context(), client, measure.Config{
				Image: "api:local", Port: 8080, Path: "/ready", MaxWait: time.Second,
			}, 1, measure.Progress{})
			if err == nil {
				t.Fatal("Repeat() error = nil, want an error")
			}
			if strings.Contains(err.Error(), "192.0.2.1") {
				t.Errorf("Repeat() error = %v, want no address", err)
			}
			if want := []string{"context inspect"}; !slices.Equal(commands, want) {
				t.Errorf("docker commands = %q, want %q", commands, want)
			}
		})
	}
}

// 측정 도중 docker의 기본 컨텍스트가 바뀌어도 생성과 정리에 처음 확인한 주소만 써야 한다.
func TestEndpointIsPinned(t *testing.T) {
	const (
		first  = "unix:///var/run/first.sock"
		second = "unix:///var/run/second.sock"
	)
	stopped := strings.Replace(ownedContainer, `"running":true`, `"running":false`, 1)
	tests := []struct {
		name        string
		disconnect  bool
		wantRuns    int
		wantCleanup bool
	}{
		{name: "context changed", wantRuns: 2},
		{name: "daemon disconnected", disconnect: true, wantCleanup: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				current, connected := first, true
				daemon := &fakeDaemon{}
				client := &Client{run: func(ctx context.Context, host string, args ...string) (string, error) {
					if args[0] == "context" {
						return current, nil
					}
					if host != first {
						t.Errorf("docker %s used host %q, want %q", args[0], host, first)
					}
					if !connected {
						return "", errors.New("connection failed")
					}
					if output, ok := checkResponse(args); ok {
						return output, nil
					}
					switch args[0] {
					case "create":
						current, connected = second, !tt.disconnect
						name := args[slices.Index(args, "--name")+1]
						daemon.removed = nil
						daemon.container = strings.ReplaceAll(stopped, "abc123", strings.TrimPrefix(name, "kube-dryfit-"))
						return "full-id", nil
					case "start":
						return "", nil
					default:
						return daemon.run(ctx, host, args...)
					}
				}}

				report, err := measure.Repeat(t.Context(), client, measure.Config{
					Image: "api:local", Port: 8080, Path: "/ready", MaxWait: time.Second,
				}, 2, measure.Progress{})
				if len(report.Single) != tt.wantRuns {
					t.Errorf("completed runs = %d, want %d (error: %v)", len(report.Single), tt.wantRuns, err)
				}
				var cleanupErr *measure.CleanupError
				if got := errors.As(err, &cleanupErr); got != tt.wantCleanup {
					t.Errorf("Repeat() error = %v, want cleanup error %v", err, tt.wantCleanup)
				}
			})
		})
	}
}

func TestCommandTimeout(t *testing.T) {
	const longWait = 3 * commandTimeout
	// unresponsive는 앞의 명령에는 답하고 지정한 명령에만 응답하지 않는다.
	unresponsive := func(command string) *Client {
		return &Client{run: func(ctx context.Context, _ string, args ...string) (string, error) {
			if !strings.HasPrefix(strings.Join(args, " "), command) {
				output, _ := checkResponse(args)
				return output, nil
			}
			<-ctx.Done()
			return "", &commandError{command: args[0], err: ctx.Err()}
		}}
	}
	check := func(ctx context.Context, c *Client) error {
		_, err := c.Check(ctx, measure.Config{Image: "api:local"})
		return err
	}
	tests := []struct {
		command string
		call    func(context.Context, *Client) error
		want    time.Duration
	}{
		{command: "context inspect", call: check, want: commandTimeout},
		{command: "version", call: check, want: commandTimeout},
		{command: "image inspect", call: check, want: commandTimeout},
		{command: "create", want: commandTimeout, call: func(ctx context.Context, c *Client) error {
			_, err := c.Create(ctx, measure.Spec{Run: testRun, Image: "api:local", Port: 8080})
			if !errors.Is(err, measure.ErrCreateUncertain) {
				t.Errorf("Create() error = %v, want %v", err, measure.ErrCreateUncertain)
			}
			return err
		}},
		{command: "start", want: commandTimeout, call: func(ctx context.Context, c *Client) error {
			return c.Start(ctx, "full-id")
		}},
		{command: "container inspect", want: commandTimeout, call: func(ctx context.Context, c *Client) error {
			_, err := c.Inspect(ctx, "full-id", 8080)
			return err
		}},
		{command: "wait", want: longWait, call: func(ctx context.Context, c *Client) error {
			_, err := c.Wait(ctx, "full-id")
			return err
		}},
	}

	for _, tt := range tests {
		t.Run(tt.command, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), longWait)
				defer cancel()
				start := time.Now()
				if err := tt.call(ctx, unresponsive(tt.command)); !errors.Is(err, context.DeadlineExceeded) {
					t.Errorf("error = %v, want %v", err, context.DeadlineExceeded)
				}
				if elapsed := time.Since(start); elapsed != tt.want {
					t.Errorf("elapsed = %v, want %v", elapsed, tt.want)
				}
			})
		})
	}
}

func TestInspect(t *testing.T) {
	startedAt := time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)
	tests := []struct {
		name   string
		output string
		want   measure.State
	}{
		{
			name:   "running",
			output: ownedContainer,
			want: measure.State{Running: true, StartedAt: startedAt, Address: "127.0.0.1:49153", Limits: measure.AppliedLimits{
				NanoCPU: 500_000_000, MemoryBytes: 768 << 20, MemorySwapBytes: 768 << 20,
			}},
		},
		{
			name:   "exited",
			output: `{"state":{"running":false,"exitCode":1,"startedAt":"2026-01-02T03:04:05.123456789Z"},"ports":{}}`,
			want:   measure.State{ExitCode: 1, StartedAt: startedAt},
		},
		{
			name:   "killed for running out of memory",
			output: `{"state":{"running":false,"exitCode":137,"oomKilled":true,"startedAt":"2026-01-02T03:04:05.123456789Z"},"ports":{}}`,
			want:   measure.State{ExitCode: 137, OOMKilled: true, StartedAt: startedAt},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &Client{run: func(context.Context, string, ...string) (string, error) { return tt.output, nil }}
			got, err := client.Inspect(t.Context(), "full-id", 8080)
			if err != nil {
				t.Fatalf("Inspect() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("Inspect() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// fakeDaemon은 정리에 쓰는 조회와 삭제 명령에만 답한다.
type fakeDaemon struct {
	container   string    // 조회 결과. 비어 있으면 컨테이너가 없다.
	appearsAt   time.Time // 이 시각 전에는 목록에 나타나지 않는다.
	removeFails int
	removed     []string
}

func (d *fakeDaemon) run(_ context.Context, _ string, args ...string) (string, error) {
	switch command := strings.Join(args[:2], " "); command {
	case "container ls":
		if d.container == "" || len(d.removed) > 0 || time.Now().Before(d.appearsAt) {
			return "", nil
		}
		return "full-id", nil
	case "container inspect":
		return d.container, nil
	case "rm -f":
		if d.removeFails > 0 {
			d.removeFails--
			return "", errors.New("remove failed")
		}
		d.removed = append(d.removed, args[len(args)-1])
		return "", nil
	default:
		return "", errors.New("unexpected command: " + command)
	}
}

// synctest의 가상 시계를 쓰므로 실제로 기다리지 않는다.
func TestRemove(t *testing.T) {
	const timeout = 10 * time.Second
	tests := []struct {
		name         string
		container    string
		appearsAfter time.Duration
		removeFails  int
		uncertain    bool
		wantRemoved  bool
		wantErr      bool
		wantElapsed  time.Duration
	}{
		{name: "owned", container: ownedContainer, wantRemoved: true},
		{name: "not created"},
		{
			name:      "renamed",
			container: strings.Replace(ownedContainer, "/kube-dryfit-abc123", "/other", 1),
			wantErr:   true,
		},
		{
			name:      "different run",
			container: strings.Replace(ownedContainer, `"io.kube-dryfit.run-id":"abc123"`, `"io.kube-dryfit.run-id":"other"`, 1),
		},
		{
			name:      "not managed",
			container: strings.Replace(ownedContainer, `"io.kube-dryfit.managed":"true",`, "", 1),
		},
		{
			name: "retry", container: ownedContainer, removeFails: 2,
			wantRemoved: true, wantElapsed: 2 * removeInterval,
		},
		{
			name: "keeps failing", container: ownedContainer, removeFails: 1000,
			wantErr: true, wantElapsed: timeout,
		},
		{
			name: "created late", container: ownedContainer, appearsAfter: time.Second, uncertain: true,
			wantRemoved: true, wantElapsed: time.Second,
		},
		{name: "still uncertain", uncertain: true, wantErr: true, wantElapsed: timeout},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), timeout)
				defer cancel()
				start := time.Now()
				daemon := &fakeDaemon{
					container:   tt.container,
					appearsAt:   start.Add(tt.appearsAfter),
					removeFails: tt.removeFails,
				}

				err := (&Client{run: daemon.run}).Remove(ctx, testRun, tt.uncertain)
				if (err != nil) != tt.wantErr {
					t.Errorf("Remove() error = %v, wantErr %v", err, tt.wantErr)
				}
				var want []string
				if tt.wantRemoved {
					want = []string{"full-id"}
				}
				if !slices.Equal(daemon.removed, want) {
					t.Errorf("removed = %q, want %q", daemon.removed, want)
				}
				if elapsed := time.Since(start); elapsed != tt.wantElapsed {
					t.Errorf("elapsed = %v, want %v", elapsed, tt.wantElapsed)
				}
			})
		})
	}
}

func TestPreserve(t *testing.T) {
	const timeout = 20 * time.Second
	stopped := strings.Replace(ownedContainer, `"running":true`, `"running":false`, 1)
	tests := []struct {
		name        string
		container   string
		stopFails   int
		wantStops   int
		wantErr     string
		wantElapsed time.Duration
	}{
		{name: "already exited", container: stopped},
		{name: "running", container: ownedContainer, wantStops: 1, wantElapsed: removeInterval},
		{name: "stop retried", container: ownedContainer, stopFails: 1, wantStops: 2, wantElapsed: 2 * removeInterval},
		{name: "stop keeps failing", container: ownedContainer, stopFails: 1000, wantStops: -1, wantErr: "full-id", wantElapsed: timeout},
		{name: "renamed", container: strings.Replace(ownedContainer, "/kube-dryfit-abc123", "/other", 1), wantErr: errRenamed.Error()},
		{name: "missing", wantErr: "not found"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), timeout)
				defer cancel()
				daemon := &fakeDaemon{container: tt.container}
				stops := 0
				client := &Client{run: func(ctx context.Context, _ string, args ...string) (string, error) {
					if args[0] != "stop" {
						return daemon.run(ctx, "", args...)
					}
					if want := []string{"stop", "-t", "10", "full-id"}; !slices.Equal(args, want) {
						t.Errorf("docker arguments = %q, want %q", args, want)
					}
					stops++
					if stops <= tt.stopFails {
						return "", errors.New("stop failed")
					}
					daemon.container = stopped
					return "", nil
				}}

				start := time.Now()
				id, err := client.Preserve(ctx, testRun)
				if tt.wantErr == "" && (err != nil || id != "full-id") {
					t.Errorf("Preserve() = %q, %v, want full-id", id, err)
				}
				if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
					t.Errorf("Preserve() error = %v, want %q", err, tt.wantErr)
				}
				if tt.wantStops >= 0 && stops != tt.wantStops {
					t.Errorf("stops = %d, want %d", stops, tt.wantStops)
				}
				if len(daemon.removed) != 0 {
					t.Errorf("removed = %q, want none", daemon.removed)
				}
				if elapsed := time.Since(start); elapsed != tt.wantElapsed {
					t.Errorf("elapsed = %v, want %v", elapsed, tt.wantElapsed)
				}
			})
		})
	}
}

// 생성 요청의 응답을 받지 못한 뒤 컨테이너가 뒤늦게 나타나도 지워야 한다.
func TestStartupRemovesContainerCreatedLate(t *testing.T) {
	const appearsAfter = 2 * time.Second
	tests := []struct {
		name        string
		hang        bool
		stderr      string
		wantRemoved bool
		wantElapsed time.Duration
	}{
		{name: "connection lost", stderr: "error during connect: EOF", wantRemoved: true, wantElapsed: appearsAfter},
		{name: "create timed out", hang: true, wantRemoved: true, wantElapsed: commandTimeout + appearsAfter},
		{name: "missing image", stderr: "Error response from daemon: No such image: api:local"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				daemon := &fakeDaemon{}
				client := &Client{run: func(ctx context.Context, _ string, args ...string) (string, error) {
					switch args[0] {
					case "create":
						if tt.hang {
							<-ctx.Done()
						}
						if tt.wantRemoved {
							name := args[slices.Index(args, "--name")+1]
							id := strings.TrimPrefix(name, "kube-dryfit-")
							daemon.container = strings.ReplaceAll(ownedContainer, "abc123", id)
							daemon.appearsAt = time.Now().Add(appearsAfter)
						}
						return "", &commandError{command: "create", stderr: tt.stderr, err: errors.New("exit status 1")}
					default:
						return daemon.run(ctx, "", args...)
					}
				}}

				start := time.Now()
				_, err := startup(t.Context(), client, measure.Config{
					Image: "api:local", Port: 8080, Path: "/ready", MaxWait: time.Second,
				})
				if err == nil {
					t.Error("startup() error = nil, want an error")
				}
				var cleanupErr *measure.CleanupError
				if errors.As(err, &cleanupErr) {
					t.Errorf("startup() error = %v, want no cleanup error", err)
				}
				if removed := len(daemon.removed) == 1; removed != tt.wantRemoved {
					t.Errorf("removed = %q, want removed %v", daemon.removed, tt.wantRemoved)
				}
				if elapsed := time.Since(start); elapsed != tt.wantElapsed {
					t.Errorf("elapsed = %v, want %v", elapsed, tt.wantElapsed)
				}
			})
		})
	}
}
