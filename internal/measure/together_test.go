package measure

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

var errRuntime = errors.New("runtime failed")

// fakeApp은 함께 시작하는 컨테이너 하나의 동작이다. 비어 있으면 바로 준비되어 끝까지 실행된다.
type fakeApp struct {
	createErr, startErr, inspectErr, removeErr error
	// recheckErr는 준비된 뒤 상태를 다시 조회할 때만 발생한다.
	recheckErr error
	// start가 있으면 닫힐 때까지 시작 요청이 끝나지 않는다.
	start <-chan struct{}
	// ready가 있으면 닫힐 때까지 503으로 응답한다.
	ready <-chan struct{}
	// exit가 닫히면 컨테이너가 종료된 상태가 된다. Wait에는 알리지 않는다.
	exit <-chan struct{}
	// waitErr가 있으면 종료 감시에 실패한다.
	waitErr error
	// onRequest는 요청을 처음 받았을 때 호출된다.
	onRequest func()
}

// groupRuntime은 만든 순서대로 번호를 붙인 컨테이너들을 재현하고 호출 순서를 기록한다.
type groupRuntime struct {
	apps     []fakeApp
	onEvent  func(event string)
	preserve func(ctx context.Context) error

	mu        sync.Mutex
	events    []string
	addresses []string
	runs      []Run
	uncertain []int
}

func newGroup(t *testing.T, apps ...fakeApp) *groupRuntime {
	t.Helper()
	g := &groupRuntime{apps: apps}
	for _, app := range apps {
		var first sync.Once
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if app.onRequest != nil {
				first.Do(app.onRequest)
			}
			if app.ready != nil && !closed(app.ready) {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		}))
		t.Cleanup(server.Close)
		g.addresses = append(g.addresses, strings.TrimPrefix(server.URL, "http://"))
	}
	return g
}

func closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func (g *groupRuntime) record(action string, index int) {
	event := fmt.Sprintf("%s %d", action, index+1)
	g.mu.Lock()
	g.events = append(g.events, event)
	g.mu.Unlock()
	if g.onEvent != nil {
		g.onEvent(event)
	}
}

// numbers는 action을 호출한 컨테이너 번호를 오름차순으로 반환한다.
func (g *groupRuntime) numbers(action string) []int {
	g.mu.Lock()
	defer g.mu.Unlock()
	var numbers []int
	for _, event := range g.events {
		if name, value, _ := strings.Cut(event, " "); name == action {
			number, _ := strconv.Atoi(value)
			numbers = append(numbers, number)
		}
	}
	slices.Sort(numbers)
	return numbers
}

func (g *groupRuntime) index(id string) int {
	index, _ := strconv.Atoi(id)
	return index
}

func (g *groupRuntime) Check(context.Context, Config) (Target, error) {
	g.record("check", 0)
	return Target{}, nil
}

func (g *groupRuntime) Create(_ context.Context, spec Spec) (string, error) {
	g.mu.Lock()
	index := len(g.runs)
	g.runs = append(g.runs, spec.Run)
	g.mu.Unlock()
	g.record("create", index)
	return strconv.Itoa(index), g.apps[index].createErr
}

func (g *groupRuntime) Start(ctx context.Context, id string) error {
	index := g.index(id)
	g.record("start", index)
	app := g.apps[index]
	if app.start != nil {
		select {
		case <-app.start:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return app.startErr
}

func (g *groupRuntime) Inspect(_ context.Context, id string, _ int) (State, error) {
	index := g.index(id)
	g.record("inspect", index)
	app := g.apps[index]
	if app.recheckErr != nil && slices.Contains(g.numbers("waited"), index+1) {
		return State{}, app.recheckErr
	}
	if closed(app.exit) {
		return State{ExitCode: 100 + index, OOMKilled: true, StartedAt: time.Now()}, app.inspectErr
	}
	return State{Running: true, StartedAt: time.Now(), Address: g.addresses[index]}, app.inspectErr
}

// Wait는 종료 통지가 늦는 런타임처럼 컨테이너가 종료돼도 ctx가 취소될 때까지 반환하지 않는다.
func (g *groupRuntime) Wait(ctx context.Context, id string) (int, error) {
	index := g.index(id)
	defer g.record("waited", index)
	if err := g.apps[index].waitErr; err != nil {
		return 0, err
	}
	<-ctx.Done()
	return 0, ctx.Err()
}

func (g *groupRuntime) Remove(ctx context.Context, run Run, uncertain bool) error {
	g.mu.Lock()
	index := slices.Index(g.runs, run)
	if uncertain {
		g.uncertain = append(g.uncertain, index+1)
	}
	g.mu.Unlock()
	if _, ok := ctx.Deadline(); !ok || ctx.Err() != nil {
		return errors.New("cleanup context is not usable")
	}
	g.record("remove", index)
	return g.apps[index].removeErr
}

func (g *groupRuntime) Preserve(ctx context.Context, run Run) (string, error) {
	g.mu.Lock()
	index := slices.Index(g.runs, run)
	g.mu.Unlock()
	g.record("preserve", index)
	if g.preserve != nil {
		if err := g.preserve(ctx); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("kept-%d", index+1), nil
}

func alreadyClosed() <-chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}

func TestTogetherKeepsEveryContainerUntilAllReady(t *testing.T) {
	const count = 4
	lastReady := make(chan struct{})
	apps := make([]fakeApp, count)
	apps[3].ready = lastReady
	runtime := newGroup(t, apps...)
	runtime.onEvent = func(event string) {
		switch {
		case strings.HasPrefix(event, "start") && len(runtime.numbers("create")) != count:
			t.Errorf("%s before every container was created", event)
		case strings.HasPrefix(event, "remove") && !closed(lastReady):
			t.Errorf("%s before the last container became ready", event)
		case strings.HasPrefix(event, "remove") && len(runtime.numbers("waited")) != count:
			t.Errorf("%s before every exit watch ended", event)
		}
	}
	timer := time.AfterFunc(300*time.Millisecond, func() { close(lastReady) })
	defer timer.Stop()

	round, err := Together(t.Context(), runtime, testConfig(10*time.Second), count)
	if err != nil {
		t.Fatalf("Together() error = %v", err)
	}
	if !round.Ready() || len(round.Results) != count {
		t.Errorf("Together() = %+v, want %d ready containers", round, count)
	}
	if got := runtime.numbers("remove"); !slices.Equal(got, []int{1, 2, 3, 4}) {
		t.Errorf("removed = %v, want all", got)
	}
	runs := map[Run]bool{}
	for _, run := range runtime.runs {
		runs[run] = true
	}
	if len(runs) != count {
		t.Errorf("runs = %v, want distinct names", runtime.runs)
	}
}

// 한 컨테이너의 시작 요청이 늦어도 이미 시작한 컨테이너는 바로 관찰한다.
func TestTogetherObservesWithoutWaitingForOtherStarts(t *testing.T) {
	requested := make(chan struct{})
	runtime := newGroup(t, fakeApp{start: requested}, fakeApp{onRequest: func() { close(requested) }})

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	round, err := Together(ctx, runtime, testConfig(10*time.Second), 2)
	if err != nil || !round.Ready() {
		t.Errorf("Together() = %+v, %v, want both ready", round, err)
	}
}

// 준비된 뒤 종료된 앱은 종료 통지가 없어도 정리하기 전에 찾아낸다.
// "waited N"은 컨테이너 N의 결과가 나와 종료 감시를 끝냈다는 뜻이다.
func TestTogetherReportsExitAfterReady(t *testing.T) {
	tests := []struct {
		name       string
		exitOn     string
		wantExited bool
	}{
		{name: "before the last is ready", exitOn: "waited 1", wantExited: true},
		{name: "between the last ready and the check", exitOn: "waited 2", wantExited: true},
		{name: "during cleanup", exitOn: "remove 1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exit, secondReady := make(chan struct{}), make(chan struct{})
			runtime := newGroup(t, fakeApp{exit: exit}, fakeApp{ready: secondReady})
			runtime.onEvent = func(event string) {
				if event == tt.exitOn {
					close(exit)
				}
				if event == "waited 1" {
					close(secondReady)
				}
			}

			round, err := Together(t.Context(), runtime, testConfig(10*time.Second), 2)
			if err != nil {
				t.Fatalf("Together() error = %v", err)
			}
			first, second := round.Results[0], round.Results[1]
			if first.Outcome != Ready || first.ExitedAfterReady != tt.wantExited || first.HostElapsed <= 0 {
				t.Errorf("first result = %+v, want ready and exited later %v", first, tt.wantExited)
			}
			if tt.wantExited && first.ExitCode != 100 {
				t.Errorf("first exit code = %d, want 100", first.ExitCode)
			}
			if first.OOMKilled != tt.wantExited {
				t.Errorf("first OOMKilled = %v, want %v", first.OOMKilled, tt.wantExited)
			}
			if second.Outcome != Ready || second.ExitedAfterReady {
				t.Errorf("second result = %+v, want ready", second)
			}
			if round.Ready() == tt.wantExited {
				t.Errorf("Ready() = %v, want %v", round.Ready(), !tt.wantExited)
			}
		})
	}
}

// 하나만 잴 때도 준비된 뒤 종료되면 실패로 기록하고, 요청하면 남긴다.
func TestStartupReportsExitAfterReady(t *testing.T) {
	for _, keep := range []bool{false, true} {
		exit := make(chan struct{})
		runtime := newGroup(t, fakeApp{exit: exit})
		runtime.onEvent = func(event string) {
			if event == "waited 1" {
				close(exit)
			}
		}
		cfg := testConfig(10 * time.Second)
		cfg.KeepFailed = keep

		result, err := startup(t.Context(), runtime, cfg)
		if err != nil || result.Outcome != Ready || !result.ExitedAfterReady || result.ExitCode != 100 {
			t.Errorf("startup() = %+v, %v, want ready and then exit code 100", result, err)
		}
		if kept, removed := len(runtime.numbers("preserve")), len(runtime.numbers("remove")); (result.KeptID != "") != keep || (kept == 1) != keep || kept+removed != 1 {
			t.Errorf("keep %v: kept ID = %q, preserved = %d, removed = %d", keep, result.KeptID, kept, removed)
		}
	}
}

// 관찰은 종료 정보만 더하고, 추천에 쓰는 준비 시간은 바꾸지 않는다.
func TestCheckStillRunningWaits(t *testing.T) {
	ready := StartupResult{Outcome: Ready, LastStatus: http.StatusOK, ReadyAfter: 3 * time.Second, HostElapsed: 4 * time.Second}
	exitedLater := ready
	exitedLater.ExitedAfterReady, exitedLater.ExitCode, exitedLater.OOMKilled = true, 137, true
	timedOut := StartupResult{Outcome: TimedOut}
	running, stopped := State{Running: true}, State{ExitCode: 137, OOMKilled: true}
	tests := []struct {
		name         string
		result, want StartupResult
		state        State
		cancelAfter  time.Duration
		wantElapsed  time.Duration
		wantErr      error
		inspections  int
	}{
		{name: "still running", result: ready, want: ready, state: running, wantElapsed: ObserveTime, inspections: 1},
		{name: "exited", result: ready, want: exitedLater, state: stopped, wantElapsed: ObserveTime, inspections: 1},
		{name: "none ready", result: timedOut, want: timedOut, state: running},
		{name: "interrupted", result: ready, want: ready, state: stopped, cancelAfter: time.Second, wantElapsed: time.Second, wantErr: context.Canceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tt.cancelAfter > 0 {
					time.AfterFunc(tt.cancelAfter, cancel)
				}
				runtime := &fakeRuntime{state: tt.state}
				exited := StartupResult{Outcome: Exited, ExitCode: 1}
				results := []StartupResult{tt.result, exited}
				cfg := Config{ObserveAfterReady: ObserveTime}
				start := time.Now()
				if err := checkStillRunning(ctx, runtime, cfg, []*member{{id: "1"}, {id: "2"}}, results); !errors.Is(err, tt.wantErr) {
					t.Errorf("checkStillRunning() error = %v, want %v", err, tt.wantErr)
				}
				if elapsed := time.Since(start); elapsed != tt.wantElapsed || runtime.inspections != tt.inspections {
					t.Errorf("inspected %d times after %v, want %d after %v", runtime.inspections, elapsed, tt.inspections, tt.wantElapsed)
				}
				if want := []StartupResult{tt.want, exited}; !slices.Equal(results, want) {
					t.Errorf("results = %+v, want %+v", results, want)
				}
			})
		})
	}
}

// 지켜보는 동안 중단하면 준비된 회차도 끝난 것으로 기록하지 않고 모두 정리한다.
func TestRepeatInterruptedWhileObserving(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	runtime := newGroup(t, fakeApp{})
	runtime.onEvent = func(event string) {
		if event == "waited 1" {
			time.AfterFunc(50*time.Millisecond, cancel)
		}
	}
	cfg := testConfig(10 * time.Second)
	cfg.KeepFailed, cfg.ObserveAfterReady = true, time.Hour

	report, err := Repeat(ctx, runtime, cfg, 1, Progress{})
	if !errors.Is(err, context.Canceled) || len(report.Single) != 0 {
		t.Errorf("Repeat() = %+v, %v, want no finished run and %v", report, err, context.Canceled)
	}
	if kept, removed := runtime.numbers("preserve"), runtime.numbers("remove"); len(kept) != 0 || !slices.Equal(removed, []int{1}) {
		t.Errorf("preserved = %v, removed = %v, want only removed", kept, removed)
	}
}

// 준비된 뒤의 상태를 확인하지 못하면 도구 오류다. 앱의 실패가 아니므로 컨테이너를 남기지 않는다.
func TestTogetherReportsRecheckError(t *testing.T) {
	runtime := newGroup(t, fakeApp{}, fakeApp{recheckErr: errRuntime}, fakeApp{})
	cfg := testConfig(10 * time.Second)
	cfg.KeepFailed = true

	round, err := Together(t.Context(), runtime, cfg, 3)
	if !errors.Is(err, errRuntime) || !strings.Contains(err.Error(), "container 2: inspect container after ready") {
		t.Errorf("Together() error = %v, want the recheck error of container 2", err)
	}
	for i, result := range round.Results {
		if result.Outcome != Ready || result.HostElapsed <= 0 || result.ExitedAfterReady || result.KeptID != "" {
			t.Errorf("container %d = %+v, want the ready record", i+1, result)
		}
	}
	if preserved := runtime.numbers("preserve"); len(preserved) != 0 {
		t.Errorf("preserved = %v, want none", preserved)
	}
	if removed := runtime.numbers("remove"); !slices.Equal(removed, []int{1, 2, 3}) {
		t.Errorf("removed = %v, want all", removed)
	}
}

func TestTogetherRejectsInvalidCount(t *testing.T) {
	for _, count := range []int{0, -1} {
		runtime := newGroup(t)
		round, err := Together(t.Context(), runtime, testConfig(time.Second), count)
		if err == nil || round.Ready() || len(runtime.events) != 0 {
			t.Errorf("Together(%d) = %+v, %v, events %v, want an error before any runtime call", count, round, err, runtime.events)
		}
	}
}

func TestTogetherRecordsMixedOutcomes(t *testing.T) {
	never := make(chan struct{})
	runtime := newGroup(t, fakeApp{}, fakeApp{ready: never, exit: alreadyClosed()}, fakeApp{ready: never})
	round, err := Together(t.Context(), runtime, testConfig(400*time.Millisecond), 3)
	if err != nil {
		t.Fatalf("Together() error = %v", err)
	}
	for i, want := range []Outcome{Ready, Exited, TimedOut} {
		if got := round.Results[i].Outcome; got != want {
			t.Errorf("container %d outcome = %q, want %q", i+1, got, want)
		}
	}
	if round.Results[1].ExitCode != 101 || round.Ready() {
		t.Errorf("Together() = %+v, want exit code 101 and not ready", round)
	}
	if got := runtime.numbers("remove"); !slices.Equal(got, []int{1, 2, 3}) {
		t.Errorf("removed = %v, want all", got)
	}
}

// 도구 오류가 하나라도 나면 준비되지 않는 나머지를 기다리지 않고 모두 정리한다.
func TestTogetherStopsOnRuntimeError(t *testing.T) {
	never := make(chan struct{})
	waiting := fakeApp{ready: never}
	tests := []struct {
		name          string
		apps          []fakeApp
		wantErr       string
		wantStarted   int
		wantRemoved   []int
		wantUncertain []int
	}{
		{
			name: "create", apps: []fakeApp{waiting, {createErr: errRuntime}, waiting},
			wantErr: "container 2: create container", wantRemoved: []int{1, 2},
		},
		{
			name: "uncertain create", apps: []fakeApp{waiting, waiting, {createErr: fmt.Errorf("%w: %w", ErrCreateUncertain, errRuntime)}},
			wantErr: "container 3: create container", wantRemoved: []int{1, 2, 3}, wantUncertain: []int{3},
		},
		{
			name: "start", apps: []fakeApp{waiting, {startErr: errRuntime}, waiting},
			wantErr: "container 2: start container", wantStarted: 3, wantRemoved: []int{1, 2, 3},
		},
		{
			name: "inspect", apps: []fakeApp{waiting, waiting, {inspectErr: errRuntime}},
			wantErr: "container 3: inspect container", wantStarted: 3, wantRemoved: []int{1, 2, 3},
		},
		{
			name: "exit watch", apps: []fakeApp{{ready: never, waitErr: errRuntime}, waiting, waiting},
			wantErr: "container 1: wait for container", wantStarted: 3, wantRemoved: []int{1, 2, 3},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runtime := newGroup(t, tt.apps...)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			round, err := Together(ctx, runtime, testConfig(time.Minute), len(tt.apps))
			if !errors.Is(err, errRuntime) || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Together() error = %v, want %q", err, tt.wantErr)
			}
			if round.Ready() || len(round.Results) != len(tt.apps) {
				t.Errorf("Together() = %+v, want an incomplete round", round)
			}
			if got := len(runtime.numbers("start")); got != tt.wantStarted {
				t.Errorf("started = %d, want %d", got, tt.wantStarted)
			}
			if got := runtime.numbers("remove"); !slices.Equal(got, tt.wantRemoved) {
				t.Errorf("removed = %v, want %v", got, tt.wantRemoved)
			}
			if !slices.Equal(runtime.uncertain, tt.wantUncertain) {
				t.Errorf("uncertain = %v, want %v", runtime.uncertain, tt.wantUncertain)
			}
		})
	}
}

func TestTogetherInterrupted(t *testing.T) {
	never := make(chan struct{})
	for _, action := range []string{"create 2", "start 2", "request"} {
		t.Run(action, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			apps := []fakeApp{{}, {ready: never}, {ready: never}}
			switch action {
			case "create 2":
				apps[1].createErr = context.Canceled
			case "request":
				apps[1].onRequest = cancel
			}
			runtime := newGroup(t, apps...)
			runtime.onEvent = func(event string) {
				if event == action {
					cancel()
				}
			}
			if _, err := Together(ctx, runtime, testConfig(time.Minute), 3); !errors.Is(err, context.Canceled) {
				t.Errorf("Together() error = %v, want %v", err, context.Canceled)
			}
			if got, want := runtime.numbers("remove"), runtime.numbers("create"); !slices.Equal(got, want) {
				t.Errorf("removed = %v, want every created container %v", got, want)
			}
		})
	}
}

func TestTogetherKeepsFirstFailure(t *testing.T) {
	never := make(chan struct{})
	tests := []struct {
		name          string
		interrupt     bool
		preserveErr   error
		wantKept      string
		wantRemoved   []int
		wantInCleanup bool
	}{
		{name: "kept", wantKept: "kept-2", wantRemoved: []int{1, 3}},
		{name: "interrupted", interrupt: true, wantRemoved: []int{1, 2, 3}},
		{name: "stop failed", preserveErr: errRuntime, wantRemoved: []int{1, 3}, wantInCleanup: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			// 3번이 먼저 끝나도 번호가 앞선 2번을 남긴다.
			runtime := newGroup(t, fakeApp{}, fakeApp{ready: never}, fakeApp{ready: never, exit: alreadyClosed()})
			runtime.preserve = func(ctx context.Context) error {
				if tt.interrupt {
					cancel()
					<-ctx.Done()
					return ctx.Err()
				}
				return tt.preserveErr
			}
			cfg := testConfig(400 * time.Millisecond)
			cfg.KeepFailed = true

			round, err := Together(ctx, runtime, cfg, 3)
			var cleanupErr *CleanupError
			if got := errors.As(err, &cleanupErr); got != tt.wantInCleanup {
				t.Errorf("Together() error = %v, want cleanup error %v", err, tt.wantInCleanup)
			}
			for i, result := range round.Results {
				want := ""
				if i == 1 {
					want = tt.wantKept
				}
				if result.KeptID != want {
					t.Errorf("container %d kept id = %q, want %q", i+1, result.KeptID, want)
				}
			}
			if got := runtime.numbers("preserve"); !slices.Equal(got, []int{2}) {
				t.Errorf("preserved = %v, want only 2", got)
			}
			if got := runtime.numbers("remove"); !slices.Equal(got, tt.wantRemoved) {
				t.Errorf("removed = %v, want %v", got, tt.wantRemoved)
			}
		})
	}
}

// 나머지를 지우는 동안 중단되면, 남겼다고 알린 컨테이너와 실제로 남은 컨테이너가 같아야 한다.
func TestTogetherInterruptedWhileRemovingOthers(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	preserved := make(chan struct{})
	runtime := newGroup(t, fakeApp{}, fakeApp{exit: alreadyClosed()})
	runtime.apps[0].removeErr = errRuntime
	runtime.preserve = func(context.Context) error {
		close(preserved)
		return nil
	}
	runtime.onEvent = func(event string) {
		if event == "remove 1" {
			<-preserved
			cancel()
		}
	}
	cfg := testConfig(10 * time.Second)
	cfg.KeepFailed = true

	round, err := Together(ctx, runtime, cfg, 2)
	kept := round.Results[1].KeptID != ""
	if removed := slices.Contains(runtime.numbers("remove"), 2); kept == removed {
		t.Errorf("reported kept = %v, removed = %v, want exactly one", kept, removed)
	}
	var cleanupErr *CleanupError
	if !errors.As(err, &cleanupErr) || cleanupErr.Container != runtime.runs[0].Name {
		t.Errorf("Together() error = %v, want cleanup error for container 1", err)
	}
}

func TestTogetherReportsEveryCleanupFailure(t *testing.T) {
	runtime := newGroup(t, fakeApp{removeErr: errRuntime}, fakeApp{}, fakeApp{removeErr: errRuntime})
	round, err := Together(t.Context(), runtime, testConfig(10*time.Second), 3)
	if err == nil {
		t.Fatal("Together() error = nil, want cleanup errors")
	}
	if !round.Ready() {
		t.Errorf("Together() = %+v, want the results to be kept", round)
	}
	first := strings.Index(err.Error(), runtime.runs[0].Name)
	last := strings.Index(err.Error(), runtime.runs[2].Name)
	if first < 0 || last < first || strings.Contains(err.Error(), runtime.runs[1].Name) {
		t.Errorf("Together() error = %v, want containers 1 and 3 in order", err)
	}
	if got := runtime.numbers("remove"); !slices.Equal(got, []int{1, 2, 3}) {
		t.Errorf("removed = %v, want all", got)
	}
}

func TestRound(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	readyAt := func(offset, after time.Duration) StartupResult {
		result := ready(after)
		result.StartedAt = start.Add(offset)
		return result
	}
	exitedLater := readyAt(0, time.Second)
	exitedLater.ExitedAfterReady = true
	suspect := readyAt(0, -time.Second)

	readyAtLastStart := readyAt(0, time.Second)
	noStart := ready(time.Second)
	exited := StartupResult{Outcome: Exited, ExitCode: 1, StartedAt: start}
	timedOut := StartupResult{Outcome: TimedOut, StartedAt: start}

	type overlap struct{ overlapped, known bool }
	yes, no, unknown := overlap{true, true}, overlap{false, true}, overlap{}
	tests := []struct {
		name        string
		results     []StartupResult
		wantReady   bool
		wantGap     time.Duration
		wantOverlap overlap
	}{
		{name: "empty", wantOverlap: unknown},
		{name: "single", results: []StartupResult{readyAt(0, time.Second)}, wantReady: true, wantOverlap: yes},
		{
			name: "overlapped", results: []StartupResult{readyAt(300*time.Millisecond, time.Second), readyAt(0, time.Second)},
			wantReady: true, wantGap: 300 * time.Millisecond, wantOverlap: yes,
		},
		{
			name: "one ready before the last start", results: []StartupResult{readyAt(0, time.Second), readyAt(2*time.Second, time.Second)},
			wantReady: true, wantGap: 2 * time.Second, wantOverlap: no,
		},
		{
			name: "ready at the last start", results: []StartupResult{readyAtLastStart, readyAt(time.Second, time.Second)},
			wantReady: true, wantGap: time.Second, wantOverlap: no,
		},
		{
			name: "clock suspect", results: []StartupResult{suspect, readyAt(2*time.Second, time.Second)},
			wantReady: true, wantGap: 2 * time.Second, wantOverlap: unknown,
		},
		{name: "start time missing", results: []StartupResult{readyAt(0, time.Second), noStart}, wantReady: true, wantOverlap: unknown},
		{name: "exited after ready", results: []StartupResult{exitedLater, readyAt(0, time.Second)}, wantOverlap: yes},
		{name: "some timed out", results: []StartupResult{readyAt(0, time.Second), timedOut}, wantOverlap: yes},
		{name: "all exited", results: []StartupResult{exited, exited}, wantOverlap: unknown},
		{name: "all timed out", results: []StartupResult{timedOut, timedOut}, wantOverlap: unknown},
		{name: "exited and timed out", results: []StartupResult{exited, timedOut, exited}, wantOverlap: unknown},
		{name: "no result", results: []StartupResult{readyAt(0, time.Second), {}}, wantOverlap: unknown},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			round := Round{Results: tt.results}
			if round.Ready() != tt.wantReady || round.StartGap() != tt.wantGap {
				t.Errorf("ready = %v, gap = %v, want %v, %v", round.Ready(), round.StartGap(), tt.wantReady, tt.wantGap)
			}
			overlapped, known := round.Overlapped()
			if got := (overlap{overlapped, known}); got != tt.wantOverlap {
				t.Errorf("Overlapped() = %+v, want %+v", got, tt.wantOverlap)
			}
		})
	}
}
