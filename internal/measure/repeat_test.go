package measure

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"
)

func ready(after time.Duration) StartupResult {
	return StartupResult{Outcome: Ready, LastStatus: http.StatusOK, ReadyAfter: after, HostElapsed: after}
}

// roundsOf는 컨테이너를 하나씩 시작한 회차들을 만든다.
func roundsOf(results ...StartupResult) Rounds {
	var rounds Rounds
	for _, result := range results {
		rounds = append(rounds, Round{Results: []StartupResult{result}})
	}
	return rounds
}

func TestRoundsStats(t *testing.T) {
	const ms = time.Millisecond
	timedOut := StartupResult{Outcome: TimedOut}
	exited := StartupResult{Outcome: Exited, ExitCode: 1}
	suspect := StartupResult{Outcome: Ready, ReadyAfter: 2 * time.Second, HostElapsed: time.Second}

	wrongCPU, wrongMemory := ready(8*time.Second), ready(8*time.Second)
	wrongCPU.CPUUnconfirmed = true
	wrongMemory.MemoryUnconfirmed = true

	tests := []struct {
		name       string
		runs       []StartupResult
		wantFailed int
		want       Stats
	}{
		{name: "no runs"},
		{name: "one", runs: []StartupResult{ready(8200 * ms)}, want: Stats{Samples: 1, Min: 8200 * ms, Median: 8200 * ms, Max: 8200 * ms}},
		{
			name: "odd with failures",
			runs: []StartupResult{ready(8200 * ms), ready(8500 * ms), timedOut, ready(9100 * ms), exited}, wantFailed: 2,
			want: Stats{Samples: 3, Min: 8200 * ms, Median: 8500 * ms, Max: 9100 * ms},
		},
		{
			name: "even", runs: []StartupResult{ready(8500 * ms), ready(8200 * ms)},
			want: Stats{Samples: 2, Min: 8200 * ms, Median: 8350 * ms, Max: 8500 * ms},
		},
		{name: "all failed", runs: []StartupResult{timedOut, exited}, wantFailed: 2},
		{
			name: "clock suspect", runs: []StartupResult{ready(500 * ms), suspect},
			want: Stats{Samples: 1, Min: 500 * ms, Median: 500 * ms, Max: 500 * ms},
		},
		{
			name: "cpu mismatch", runs: []StartupResult{ready(37 * time.Second), wrongCPU, ready(39 * time.Second)},
			want: Stats{Samples: 2, Min: 37 * time.Second, Median: 38 * time.Second, Max: 39 * time.Second},
		},
		{
			name: "memory mismatch", runs: []StartupResult{wrongMemory, ready(9 * time.Second)},
			want: Stats{Samples: 1, Min: 9 * time.Second, Median: 9 * time.Second, Max: 9 * time.Second},
		},
		{name: "only limit mismatch", runs: []StartupResult{wrongCPU, wrongMemory}},
		{name: "only clock suspect", runs: []StartupResult{suspect}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rounds := roundsOf(tt.runs...)
			got, ok := rounds.Stats()
			if got != tt.want || ok != (tt.want.Samples > 0) {
				t.Errorf("Stats() = %+v, %v, want %+v", got, ok, tt.want)
			}
			if rounds.Failed() != tt.wantFailed || rounds.Ready() != len(tt.runs)-tt.wantFailed {
				t.Errorf("ready = %d, failed = %d, want failed %d", rounds.Ready(), rounds.Failed(), tt.wantFailed)
			}
			for i, round := range rounds {
				if round.Results[0] != tt.runs[i] {
					t.Errorf("Stats() changed run %d: %+v", i+1, round)
				}
			}
		})
	}
}

// 함께 시작한 회차는 컨테이너 수와 관계없이 한 번으로 세고, 통계에는 준비된 컨테이너를 모두 쓴다.
func TestRoundsCountsRoundsNotContainers(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	readyIn := func(offset, after time.Duration) StartupResult {
		result := ready(after)
		result.StartedAt = start.Add(offset)
		return result
	}
	exitedLater := readyIn(0, 4*time.Second)
	exitedLater.ExitedAfterReady = true

	rounds := Rounds{
		{Results: []StartupResult{readyIn(0, 2*time.Second), readyIn(0, 3*time.Second)}},
		{Results: []StartupResult{readyIn(0, 5*time.Second), {Outcome: TimedOut, StartedAt: start}}},
		{Results: []StartupResult{exitedLater, readyIn(0, 6*time.Second)}},
		// 시작 시각이 없어 겹쳤는지 알 수 없다.
		{Results: []StartupResult{readyIn(0, 3*time.Second), ready(3 * time.Second)}},
		// 두 번째가 시작하기 전에 첫 번째가 준비됐다.
		{Results: []StartupResult{readyIn(0, time.Second), readyIn(2*time.Second, time.Second)}},
	}
	if rounds.Ready() != 1 || rounds.Failed() != 4 {
		t.Errorf("ready = %d, failed = %d, want 1 and 4", rounds.Ready(), rounds.Failed())
	}
	stats, ok := rounds.Stats()
	if want := (Stats{Samples: 9, Min: time.Second, Median: 3 * time.Second, Max: 6 * time.Second}); !ok || stats != want {
		t.Errorf("Stats() = %+v, %v, want %+v", stats, ok, want)
	}
}

func TestReportKeptID(t *testing.T) {
	kept := StartupResult{Outcome: TimedOut, KeptID: "kept-id"}
	for name, report := range map[string]Report{
		"single":     {Single: roundsOf(ready(time.Second), kept)},
		"concurrent": {Single: roundsOf(ready(time.Second)), Concurrent: Rounds{{Results: []StartupResult{ready(time.Second), kept, ready(time.Second)}}}},
	} {
		if got := report.KeptID(); got != "kept-id" {
			t.Errorf("%s: KeptID() = %q, want kept-id", name, got)
		}
	}
	if got := (Report{Single: roundsOf(ready(time.Second))}).KeptID(); got != "" {
		t.Errorf("KeptID() = %q, want none", got)
	}
}

func TestCeilMillisecond(t *testing.T) {
	const ms = time.Millisecond
	for value, want := range map[time.Duration]time.Duration{
		0: 0, 1: ms, ms: ms, ms + 1: 2 * ms, -1: 0, -ms: -ms, -ms - 1: -ms,
	} {
		if got := CeilMillisecond(value); got != want {
			t.Errorf("CeilMillisecond(%d) = %v, want %v", value, got, want)
		}
	}
}

func TestRepeatContinuesAfterAppFailure(t *testing.T) {
	server := startServer(t, func(http.ResponseWriter, *http.Request) {})
	runtime := &fakeRuntime{state: State{ExitCode: 7}}
	var numbers []int

	// 첫 회차는 종료되고 이후에는 준비된다.
	report, err := Repeat(t.Context(), runtime, testConfig(10*time.Second), 3, Progress{Round: func(number int, _ Round) {
		numbers = append(numbers, number)
		runtime.state = server
	}})
	if err != nil {
		t.Fatalf("Repeat() error = %v", err)
	}
	if report.Requested != 3 || len(report.Single) != 3 || report.Single.Failed() != 1 || report.Single[0].Results[0].Outcome != Exited {
		t.Errorf("Repeat() = %+v, want the first of three runs to fail", report)
	}
	if want := []int{1, 2, 3}; !slices.Equal(numbers, want) {
		t.Errorf("reported runs = %v, want %v", numbers, want)
	}
	// 태그 대신 처음에 확인한 ID를 모든 회차에 쓴다.
	if want := []string{"sha256:sample", "sha256:sample", "sha256:sample"}; !slices.Equal(runtime.images, want) {
		t.Errorf("created images = %q, want %q", runtime.images, want)
	}
	if report.Config.Image != "sample:local" || report.Target.ImageID != "sha256:sample" {
		t.Errorf("reported image = %q (%q)", report.Config.Image, report.Target.ImageID)
	}
	if len(runtime.removed) != 3 || runtime.removed[0] == runtime.removed[1] {
		t.Errorf("removed runs = %v, want three distinct runs", runtime.removed)
	}
}

func TestRepeatStopsAfterKeepingFailure(t *testing.T) {
	server := startServer(t, func(http.ResponseWriter, *http.Request) {})
	runtime := &fakeRuntime{state: server}
	cfg := testConfig(10 * time.Second)
	cfg.KeepFailed = true

	// 첫 회차는 준비되고 두 번째 회차는 종료된다.
	report, err := Repeat(t.Context(), runtime, cfg, 5, Progress{Round: func(int, Round) {
		runtime.state = State{ExitCode: 1}
	}})
	if err != nil {
		t.Fatalf("Repeat() error = %v", err)
	}
	if len(report.Single) != 2 || report.Single.Failed() != 1 || report.KeptID() != "kept-id" {
		t.Errorf("Repeat() = %+v, want to stop after the second run", report)
	}
	if len(runtime.removed) != 1 || len(runtime.preserved) != 1 || runtime.preserved[0] != runtime.created {
		t.Errorf("removed = %v, preserved = %v, want one each", runtime.removed, runtime.preserved)
	}
}

func TestRepeatPassesEnvironment(t *testing.T) {
	runtime := &fakeRuntime{}
	cfg := testConfig(time.Second)
	cfg.Network, cfg.EnvFile = "test", "test.env"
	if _, err := Repeat(t.Context(), runtime, cfg, 1, Progress{}); err != nil {
		t.Fatalf("Repeat() error = %v", err)
	}
	if runtime.network != "test-id" || runtime.envFile != "test.env" {
		t.Errorf("network = %q, env file = %q, want test-id and test.env", runtime.network, runtime.envFile)
	}
}

func TestRepeatStops(t *testing.T) {
	tests := []struct {
		name     string
		runtime  *fakeRuntime
		afterRun func(*fakeRuntime, context.CancelFunc)
		wantErr  error
		wantRuns int
		created  int
	}{
		{name: "check failed", runtime: &fakeRuntime{checkErr: errRuntime}, wantErr: errRuntime},
		{
			name: "create failed in second run", runtime: &fakeRuntime{},
			afterRun: func(f *fakeRuntime, _ context.CancelFunc) { f.createErr = errRuntime },
			wantErr:  errRuntime, wantRuns: 1, created: 2,
		},
		{name: "cleanup failed", runtime: &fakeRuntime{removeErr: errRuntime}, wantErr: errRuntime, wantRuns: 1, created: 1},
		{
			name: "interrupted between runs", runtime: &fakeRuntime{},
			afterRun: func(_ *fakeRuntime, cancel context.CancelFunc) { cancel() },
			wantErr:  context.Canceled, wantRuns: 1, created: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			report, err := Repeat(ctx, tt.runtime, testConfig(time.Second), 3, Progress{Round: func(int, Round) {
				if tt.afterRun != nil {
					tt.afterRun(tt.runtime, cancel)
				}
			}})
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Repeat() error = %v, want %v", err, tt.wantErr)
			}
			if len(report.Single) != tt.wantRuns || len(tt.runtime.images) != tt.created {
				t.Errorf("runs = %d, created = %d, want %d and %d", len(report.Single), len(tt.runtime.images), tt.wantRuns, tt.created)
			}
		})
	}
}

// 단독을 모두 잰 뒤 요청한 수만큼 함께 시작하고, 사전 확인은 한 번만 한다.
func TestRepeatComparesConditions(t *testing.T) {
	const runs, count = 2, 3
	runtime := newGroup(t, make([]fakeApp, runs+runs*count)...)
	cfg := testConfig(10 * time.Second)
	cfg.Concurrency = count

	var sizes, numbers []int
	checked := 0
	report, err := Repeat(t.Context(), runtime, cfg, runs, Progress{
		Checked: func(Target) { checked++ },
		Round: func(number int, round Round) {
			numbers, sizes = append(numbers, number), append(sizes, len(round.Results))
		},
	})
	if err != nil {
		t.Fatalf("Repeat() error = %v", err)
	}
	if !slices.Equal(sizes, []int{1, 1, count, count}) || !slices.Equal(numbers, []int{1, 2, 1, 2}) {
		t.Errorf("reported sizes = %v, numbers = %v, want two single and two concurrent rounds", sizes, numbers)
	}
	if len(report.Single) != runs || len(report.Concurrent) != runs || !report.Compares() || report.ConcurrentSkipped() {
		t.Errorf("Repeat() = %+v, want %d rounds each", report, runs)
	}
	if checked != 1 || len(runtime.numbers("check")) != 1 {
		t.Errorf("checked = %d, runtime checks = %v, want one", checked, runtime.numbers("check"))
	}
	if created, removed := runtime.numbers("create"), runtime.numbers("remove"); len(created) != runs+runs*count || !slices.Equal(created, removed) {
		t.Errorf("created = %v, removed = %v, want all removed", created, removed)
	}
}

func TestRepeatDecidesWhetherToCompare(t *testing.T) {
	exited := fakeApp{exit: alreadyClosed()}
	othersReady := make(chan struct{})
	tests := []struct {
		name           string
		apps           []fakeApp
		runs           int
		keepFailed     bool
		wantErr        error
		wantSingle     int
		wantConcurrent int
		wantSkipped    bool
		wantKept       string
	}{
		{name: "one run each", apps: make([]fakeApp, 3), runs: 1, wantSingle: 1, wantConcurrent: 1},
		{name: "some single runs failed", apps: []fakeApp{exited, {}, {}, {}, {}, {}}, runs: 2, wantSingle: 2, wantConcurrent: 2},
		{name: "never ready", apps: []fakeApp{exited, exited}, runs: 2, wantSingle: 2, wantSkipped: true},
		{name: "single kept", apps: []fakeApp{{}, exited}, runs: 2, keepFailed: true, wantSingle: 2, wantKept: "kept-2"},
		{name: "concurrent kept", apps: []fakeApp{{}, {}, {}, exited}, runs: 2, keepFailed: true, wantSingle: 2, wantConcurrent: 1, wantKept: "kept-4"},
		{name: "single error", apps: []fakeApp{{startErr: errRuntime}}, runs: 1, wantErr: errRuntime},
		{name: "concurrent error", apps: []fakeApp{{}, {}, {startErr: errRuntime}}, runs: 1, wantErr: errRuntime, wantSingle: 1},
		// 재확인을 마치지 못한 회차는 성공으로 보일 수 있으므로 기록하지 않는다.
		{name: "recheck error", apps: []fakeApp{{}, {}, {recheckErr: errRuntime}}, runs: 1, wantErr: errRuntime, wantSingle: 1},
		{name: "inspect error after others were ready", apps: []fakeApp{{}, {}, {start: othersReady, inspectErr: errRuntime}}, runs: 1, wantErr: errRuntime, wantSingle: 1},
		{name: "concurrent cleanup error", apps: []fakeApp{{}, {}, {removeErr: errRuntime}}, runs: 1, wantErr: errRuntime, wantSingle: 1, wantConcurrent: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runtime := newGroup(t, tt.apps...)
			cfg := testConfig(10 * time.Second)
			cfg.Concurrency, cfg.KeepFailed = 2, tt.keepFailed
			runtime.onEvent = func(event string) {
				// 함께 시작한 2번이 준비된 뒤에 3번의 상태를 조회하게 한다.
				if event == "waited 2" && tt.apps[len(tt.apps)-1].start != nil {
					close(othersReady)
				}
			}
			reported := 0
			report, err := Repeat(t.Context(), runtime, cfg, tt.runs, Progress{Round: func(int, Round) { reported++ }})
			if want := tt.wantSingle + tt.wantConcurrent; reported != want {
				t.Errorf("reported rounds = %d, want only the %d finished", reported, want)
			}
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Repeat() error = %v, want %v", err, tt.wantErr)
			}
			if len(report.Single) != tt.wantSingle || len(report.Concurrent) != tt.wantConcurrent {
				t.Errorf("rounds = %d and %d, want %d and %d", len(report.Single), len(report.Concurrent), tt.wantSingle, tt.wantConcurrent)
			}
			if report.ConcurrentSkipped() != tt.wantSkipped || report.KeptID() != tt.wantKept {
				t.Errorf("skipped = %v, kept = %q, want %v and %q", report.ConcurrentSkipped(), report.KeptID(), tt.wantSkipped, tt.wantKept)
			}
		})
	}
}

func TestReportSlowdown(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	group := func(gap time.Duration, results ...StartupResult) Round {
		for i := range results {
			results[i].StartedAt = start.Add(time.Duration(i) * gap)
		}
		return Round{Results: results}
	}
	good := group(0, ready(4*time.Second), ready(6*time.Second))
	concurrent := Rounds{good}
	apart := group(time.Minute, ready(6*time.Second), ready(6*time.Second))
	partial := group(0, ready(time.Hour), StartupResult{Outcome: TimedOut})
	tests := []struct {
		name   string
		report Report
		want   float64
	}{
		{name: "both", report: Report{Single: roundsOf(ready(2 * time.Second)), Concurrent: concurrent}, want: 2.5},
		{name: "no single sample", report: Report{Concurrent: concurrent}},
		{name: "no concurrent sample", report: Report{Single: roundsOf(ready(time.Second))}},
		{name: "starts never overlapped", report: Report{Single: roundsOf(ready(5 * time.Second)), Concurrent: Rounds{apart, apart, apart}}},
		{name: "failed rounds ignored", report: Report{Single: roundsOf(ready(2 * time.Second)), Concurrent: Rounds{partial, good, apart}}, want: 2.5},
		{name: "zero single median", report: Report{Single: roundsOf(ready(0)), Concurrent: concurrent}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, ok := tt.report.Slowdown(); got != tt.want || ok != (tt.want != 0) {
				t.Errorf("Slowdown() = %v, %v, want %v", got, ok, tt.want)
			}
		})
	}
}

func TestCleanupErrors(t *testing.T) {
	first, second := &CleanupError{RunID: "1", Err: errRuntime}, &CleanupError{RunID: "2", Err: errRuntime}
	err := fmt.Errorf("run 1: %w", errors.Join(errRuntime, errors.Join(nil, first, second)))
	if got := CleanupErrors(err); !slices.Equal(got, []*CleanupError{first, second}) {
		t.Errorf("CleanupErrors() = %v, want both in order", got)
	}
	for _, err := range []error{nil, errRuntime, fmt.Errorf("run 1: %w", errRuntime)} {
		if got := CleanupErrors(err); len(got) != 0 {
			t.Errorf("CleanupErrors(%v) = %v, want none", err, got)
		}
	}
}
