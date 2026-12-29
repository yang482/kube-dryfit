package measure

import (
	"context"
	"errors"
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
	report, err := Repeat(t.Context(), runtime, testConfig(10*time.Second), 3, func(number int, _ StartupResult) {
		numbers = append(numbers, number)
		runtime.state = server
	})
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
	report, err := Repeat(t.Context(), runtime, cfg, 5, func(int, StartupResult) {
		runtime.state = State{ExitCode: 1}
	})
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
	if _, err := Repeat(t.Context(), runtime, cfg, 1, func(int, StartupResult) {}); err != nil {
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
			report, err := Repeat(ctx, tt.runtime, testConfig(time.Second), 3, func(int, StartupResult) {
				if tt.afterRun != nil {
					tt.afterRun(tt.runtime, cancel)
				}
			})
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Repeat() error = %v, want %v", err, tt.wantErr)
			}
			if len(report.Single) != tt.wantRuns || len(tt.runtime.images) != tt.created {
				t.Errorf("runs = %d, created = %d, want %d and %d", len(report.Single), len(tt.runtime.images), tt.wantRuns, tt.created)
			}
		})
	}
}
