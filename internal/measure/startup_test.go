package measure

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// startup은 컨테이너 하나로 한 회차를 측정한다.
func startup(ctx context.Context, runtime Runtime, cfg Config) (StartupResult, error) {
	round, err := Together(ctx, runtime, cfg, 1)
	return round.Results[0], err
}

// fakeRuntime은 컨테이너 대신 테스트 서버의 주소를 돌려준다.
type fakeRuntime struct {
	checkErr   error
	createErr  error
	startErr   error
	inspectErr error
	removeErr  error
	// preserve가 없으면 바로 성공한다.
	preserve func(ctx context.Context) error
	state    State
	// inspectDelay 동안 ctx가 취소되면 조회 오류를 반환한다.
	inspectDelay time.Duration
	// inspectExited는 두 번째 조회부터 쓴다. 없으면 처음과 같은 상태를 반환한다.
	inspectExited func(ctx context.Context) (State, error)
	inspections   int
	// wait가 없으면 측정이 끝날 때까지 실행 중인 앱으로 본다.
	wait func(ctx context.Context) (int, error)

	created       Run
	images        []string
	limits        Limits
	network       string
	envFile       string
	removed       []Run
	preserved     []Run
	uncertain     bool
	removeCtxErr  error
	removeHasTime bool
}

func (f *fakeRuntime) Check(_ context.Context, cfg Config) (Target, error) {
	target := Target{ImageID: "sha256:sample"}
	if cfg.Network != "" {
		target.NetworkID = cfg.Network + "-id"
	}
	return target, f.checkErr
}

func (f *fakeRuntime) Create(_ context.Context, spec Spec) (string, error) {
	f.created = spec.Run
	f.images = append(f.images, spec.Image)
	f.limits = spec.Limits
	f.network, f.envFile = spec.Network, spec.EnvFile
	return "container-id", f.createErr
}

func (f *fakeRuntime) Start(context.Context, string) error { return f.startErr }

func (f *fakeRuntime) Inspect(ctx context.Context, _ string, _ int) (State, error) {
	f.inspections++
	if f.inspections > 1 && f.inspectExited != nil {
		return f.inspectExited(ctx)
	}
	select {
	case <-time.After(f.inspectDelay):
	case <-ctx.Done():
		return State{}, ctx.Err()
	}
	state := f.state
	if state.StartedAt.IsZero() {
		state.StartedAt = time.Now()
	}
	return state, f.inspectErr
}

func (f *fakeRuntime) Wait(ctx context.Context, _ string) (int, error) {
	if f.wait != nil {
		return f.wait(ctx)
	}
	<-ctx.Done()
	return 0, ctx.Err()
}

func (f *fakeRuntime) Remove(ctx context.Context, run Run, uncertain bool) error {
	f.removed = append(f.removed, run)
	f.uncertain = uncertain
	f.removeCtxErr = ctx.Err()
	_, f.removeHasTime = ctx.Deadline()
	return f.removeErr
}

func (f *fakeRuntime) Preserve(ctx context.Context, run Run) (string, error) {
	f.preserved = append(f.preserved, run)
	if f.preserve != nil {
		if err := f.preserve(ctx); err != nil {
			return "", err
		}
	}
	return "kept-id", nil
}

func (f *fakeRuntime) assertRemoved(t *testing.T) {
	t.Helper()
	if len(f.removed) != 1 || f.removed[0] != f.created {
		t.Errorf("removed runs = %v, want only %v", f.removed, f.created)
	}
	if f.removeCtxErr != nil || !f.removeHasTime {
		t.Errorf("cleanup context: error = %v, has deadline = %v", f.removeCtxErr, f.removeHasTime)
	}
}

func startServer(t *testing.T, handler http.HandlerFunc) State {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return State{Running: true, Address: strings.TrimPrefix(server.URL, "http://")}
}

func testConfig(maxWait time.Duration) Config {
	return Config{Image: "sample:local", Port: 8080, Path: "/ready", MaxWait: maxWait}
}

func TestStartupReadyAfterRetry(t *testing.T) {
	var requests atomic.Int32
	runtime := &fakeRuntime{state: startServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ready" {
			t.Errorf("path = %q, want /ready", r.URL.Path)
		}
		if requests.Add(1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})}

	result, err := startup(t.Context(), runtime, testConfig(10*time.Second))
	if err != nil {
		t.Fatalf("startup() error = %v", err)
	}
	if result.Outcome != Ready || result.LastStatus != http.StatusOK || result.LastError != nil {
		t.Errorf("startup() = %+v, want ready with status 200", result)
	}
	if result.ReadyAfter < 2*retryInterval || result.HostElapsed < result.ReadyAfter {
		t.Errorf("ready after %v, host elapsed %v", result.ReadyAfter, result.HostElapsed)
	}
	if result.ClockSuspect() {
		t.Error("ClockSuspect() = true, want false")
	}
	runtime.assertRemoved(t)
}

func TestStartupDoesNotFollowRedirect(t *testing.T) {
	runtime := &fakeRuntime{state: startServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ready" {
			t.Errorf("redirect followed to %q", r.URL.Path)
		}
		http.Redirect(w, r, "/login", http.StatusFound)
	})}

	result, err := startup(t.Context(), runtime, testConfig(10*time.Second))
	if err != nil {
		t.Fatalf("startup() error = %v", err)
	}
	if result.Outcome != Ready || result.LastStatus != http.StatusFound {
		t.Errorf("startup() = %+v, want ready with status 302", result)
	}
}

func TestStartupTimesOut(t *testing.T) {
	runtime := &fakeRuntime{state: startServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})}

	result, err := startup(t.Context(), runtime, testConfig(500*time.Millisecond))
	if err != nil {
		t.Fatalf("startup() error = %v", err)
	}
	if result.Outcome != TimedOut || result.LastStatus != http.StatusServiceUnavailable {
		t.Errorf("startup() = %+v, want timeout with status 503", result)
	}
	runtime.assertRemoved(t)
}

// 상태 조회가 최대 대기 시간보다 오래 걸려도 도구 오류가 아니라 앱의 시간 초과로 기록한다.
func TestStartupTimesOutDuringSlowInspect(t *testing.T) {
	const maxWait = 50 * time.Millisecond
	runtime := &fakeRuntime{inspectDelay: 4 * maxWait, state: startServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})}

	result, err := startup(t.Context(), runtime, testConfig(maxWait))
	if err != nil {
		t.Fatalf("startup() error = %v", err)
	}
	if result.Outcome != TimedOut {
		t.Errorf("startup() = %+v, want timeout", result)
	}
	runtime.assertRemoved(t)
}

func TestStartupExitedWhileProbing(t *testing.T) {
	requested := make(chan struct{}, 1)
	state := startServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		select {
		case requested <- struct{}{}:
		default:
		}
	})
	runtime := &fakeRuntime{state: state, wait: func(ctx context.Context) (int, error) {
		select {
		case <-requested:
			return 7, nil
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}}

	result, err := startup(t.Context(), runtime, testConfig(10*time.Second))
	if err != nil {
		t.Fatalf("startup() error = %v", err)
	}
	if result.Outcome != Exited || result.ExitCode != 7 {
		t.Errorf("startup() = %+v, want exit code 7", result)
	}
	runtime.assertRemoved(t)
}

func TestStartupExitedBeforeInspect(t *testing.T) {
	runtime := &fakeRuntime{state: State{ExitCode: 137, OOMKilled: true}}
	result, err := startup(t.Context(), runtime, testConfig(time.Second))
	if err != nil {
		t.Fatalf("startup() error = %v", err)
	}
	if result.Outcome != Exited || result.ExitCode != 137 || !result.OOMKilled {
		t.Errorf("startup() = %+v, want an out-of-memory kill with exit code 137", result)
	}
	// 처음 받은 상태에 필요한 값이 모두 있다.
	if runtime.inspections != 1 {
		t.Errorf("inspections = %d, want 1", runtime.inspections)
	}
	runtime.assertRemoved(t)
}

// 기다리는 도중 종료되면 종료 코드만 알 수 있으므로 메모리 부족 여부를 따로 조회한다.
func TestStartupChecksOOMAfterExit(t *testing.T) {
	tests := []struct {
		name            string
		state           State
		inspectErr      error
		interrupt       bool
		wantKilled      bool
		wantUnconfirmed bool
	}{
		{name: "killed", state: State{ExitCode: 137, OOMKilled: true}, wantKilled: true},
		{name: "exited with 137 by itself", state: State{ExitCode: 137}},
		{name: "check failed", inspectErr: errRuntime, wantUnconfirmed: true},
		{name: "interrupted during check", inspectErr: context.Canceled, interrupt: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			runtime := &fakeRuntime{
				state: startServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }),
				wait:  func(context.Context) (int, error) { return 137, nil },
				inspectExited: func(context.Context) (State, error) {
					if tt.interrupt {
						cancel()
					}
					return tt.state, tt.inspectErr
				},
			}

			result, err := startup(ctx, runtime, testConfig(10*time.Second))
			runtime.assertRemoved(t)
			if tt.interrupt {
				if !errors.Is(err, context.Canceled) {
					t.Errorf("startup() = %+v, %v, want %v", result, err, context.Canceled)
				}
				return
			}
			if err != nil {
				t.Fatalf("startup() error = %v", err)
			}
			if result.Outcome != Exited || result.ExitCode != 137 || result.OOMKilled != tt.wantKilled || result.OOMUnconfirmed != tt.wantUnconfirmed {
				t.Errorf("startup() = %+v, want exit code 137, killed %v, unconfirmed %v", result, tt.wantKilled, tt.wantUnconfirmed)
			}
		})
	}
}

func TestOOMCheckHasTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		runtime := &fakeRuntime{inspectDelay: time.Hour}
		start := time.Now()
		if killed, unconfirmed := oomKilled(t.Context(), runtime, "container-id", 8080); killed || !unconfirmed {
			t.Errorf("oomKilled() = %v, %v, want unconfirmed", killed, unconfirmed)
		}
		if elapsed := time.Since(start); elapsed != oomCheckTimeout {
			t.Errorf("gave up after %v, want %v", elapsed, oomCheckTimeout)
		}
	})
}

func TestStartupInterrupted(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	runtime := &fakeRuntime{state: startServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		cancel()
	})}

	result, err := startup(ctx, runtime, testConfig(10*time.Second))
	if !errors.Is(err, context.Canceled) {
		t.Errorf("startup() error = %v, want %v", err, context.Canceled)
	}
	if result.Outcome != "" {
		t.Errorf("startup() outcome = %q, want none", result.Outcome)
	}
	runtime.assertRemoved(t)
}

func TestStartupRuntimeErrors(t *testing.T) {
	tests := []struct {
		name          string
		runtime       *fakeRuntime
		wantErr       error
		wantUncertain bool
	}{
		{name: "create", runtime: &fakeRuntime{createErr: errRuntime}, wantErr: errRuntime},
		{
			name:    "uncertain create",
			runtime: &fakeRuntime{createErr: ErrCreateUncertain}, wantErr: ErrCreateUncertain,
			wantUncertain: true,
		},
		{name: "start", runtime: &fakeRuntime{startErr: errRuntime}, wantErr: errRuntime},
		{name: "inspect", runtime: &fakeRuntime{inspectErr: errRuntime}, wantErr: errRuntime},
		{
			name: "wait",
			runtime: &fakeRuntime{
				state: State{Running: true, Address: "127.0.0.1:0"},
				wait:  func(context.Context) (int, error) { return 0, errRuntime },
			},
			wantErr: errRuntime,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := startup(t.Context(), tt.runtime, testConfig(10*time.Second))
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("startup() error = %v, want %v", err, tt.wantErr)
			}
			tt.runtime.assertRemoved(t)
			if tt.runtime.uncertain != tt.wantUncertain {
				t.Errorf("uncertain = %v, want %v", tt.runtime.uncertain, tt.wantUncertain)
			}
		})
	}
}

func TestStartupKeepFailed(t *testing.T) {
	unready := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }
	tests := []struct {
		name          string
		runtime       *fakeRuntime
		handler       http.HandlerFunc
		interrupt     bool
		wantOutcome   Outcome
		wantPreserved bool
		wantKept      bool
		wantRemoved   bool
		wantCleanup   bool
	}{
		{name: "exited", runtime: &fakeRuntime{state: State{ExitCode: 1}}, wantOutcome: Exited, wantPreserved: true, wantKept: true},
		{name: "timed out", runtime: &fakeRuntime{}, handler: unready, wantOutcome: TimedOut, wantPreserved: true, wantKept: true},
		{name: "ready", runtime: &fakeRuntime{}, handler: func(http.ResponseWriter, *http.Request) {}, wantOutcome: Ready, wantRemoved: true},
		{name: "runtime error", runtime: &fakeRuntime{startErr: errRuntime}, wantRemoved: true},
		{
			name:        "stop failed",
			runtime:     &fakeRuntime{state: State{ExitCode: 1}, preserve: func(context.Context) error { return errRuntime }},
			wantOutcome: Exited, wantPreserved: true, wantCleanup: true,
		},
		{
			name: "interrupted while stopping", runtime: &fakeRuntime{state: State{ExitCode: 1}}, interrupt: true,
			wantOutcome: Exited, wantPreserved: true, wantRemoved: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tt.handler != nil {
				tt.runtime.state = startServer(t, tt.handler)
			}
			if tt.interrupt {
				tt.runtime.preserve = func(ctx context.Context) error {
					cancel()
					<-ctx.Done()
					return ctx.Err()
				}
			}
			cfg := testConfig(300 * time.Millisecond)
			cfg.KeepFailed = true

			result, err := startup(ctx, tt.runtime, cfg)
			if result.Outcome != tt.wantOutcome || (result.KeptID == "kept-id") != tt.wantKept {
				t.Errorf("startup() = %+v, want outcome %q, kept %v", result, tt.wantOutcome, tt.wantKept)
			}
			if got := len(tt.runtime.preserved) == 1; got != tt.wantPreserved {
				t.Errorf("preserved runs = %v, want preserved %v", tt.runtime.preserved, tt.wantPreserved)
			}
			if tt.wantRemoved {
				tt.runtime.assertRemoved(t)
			} else if len(tt.runtime.removed) != 0 {
				t.Errorf("removed runs = %v, want none", tt.runtime.removed)
			}
			var cleanupErr *CleanupError
			if got := errors.As(err, &cleanupErr); got != tt.wantCleanup {
				t.Errorf("startup() error = %v, want cleanup error %v", err, tt.wantCleanup)
			}
		})
	}
}

func TestStartupReportsUnconfirmedLimits(t *testing.T) {
	cfg := testConfig(time.Second)
	cfg.Limits = Limits{MilliCPU: Limit{Specified: true, Value: 500}, MemoryBytes: Limit{Specified: true, Value: 1 << 30}}
	runtime := &fakeRuntime{state: State{ExitCode: 1, Limits: AppliedLimits{NanoCPU: 500_000_000}}}

	result, err := startup(t.Context(), runtime, cfg)
	if err != nil {
		t.Fatalf("startup() error = %v", err)
	}
	if result.CPUUnconfirmed || !result.MemoryUnconfirmed {
		t.Errorf("startup() = %+v, want only memory unconfirmed", result)
	}
	if runtime.limits != cfg.Limits {
		t.Errorf("created limits = %+v, want %+v", runtime.limits, cfg.Limits)
	}
}

func TestStartupUnpublishedPort(t *testing.T) {
	runtime := &fakeRuntime{state: State{Running: true}}
	if _, err := startup(t.Context(), runtime, testConfig(time.Second)); err == nil {
		t.Error("startup() error = nil, want an error")
	}
	runtime.assertRemoved(t)
}

func TestStartupJoinsCleanupError(t *testing.T) {
	errStart := errors.New("start failed")
	errRemove := errors.New("remove failed")
	runtime := &fakeRuntime{startErr: errStart, removeErr: errRemove}

	_, err := startup(t.Context(), runtime, testConfig(time.Second))
	var cleanupErr *CleanupError
	if !errors.As(err, &cleanupErr) {
		t.Fatalf("startup() error = %v, want CleanupError", err)
	}
	if cleanupErr.Container != runtime.created.Name {
		t.Errorf("cleanup container = %q, want %q", cleanupErr.Container, runtime.created.Name)
	}
	if !errors.Is(err, errStart) || !errors.Is(err, errRemove) {
		t.Errorf("startup() error = %v, want both causes", err)
	}
}

func TestClockSuspect(t *testing.T) {
	tests := []struct {
		name   string
		result StartupResult
		want   bool
	}{
		{name: "equal", result: StartupResult{Outcome: Ready, ReadyAfter: time.Second, HostElapsed: time.Second}},
		{name: "negative", result: StartupResult{Outcome: Ready, ReadyAfter: -1, HostElapsed: time.Second}, want: true},
		{name: "longer than host", result: StartupResult{Outcome: Ready, ReadyAfter: time.Second + 1, HostElapsed: time.Second}, want: true},
		// 런타임이 시작 시각을 알려주지 않으면 경과 시간이 비정상적으로 길어진다.
		{name: "start time missing", result: StartupResult{Outcome: Ready, ReadyAfter: time.Since(time.Time{}), HostElapsed: time.Second}, want: true},
		{name: "not ready", result: StartupResult{Outcome: TimedOut, ReadyAfter: -1}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.result.ClockSuspect(); got != tt.want {
				t.Errorf("ClockSuspect() = %v, want %v", got, tt.want)
			}
		})
	}
}
