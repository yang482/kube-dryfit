package recommend

import (
	"slices"
	"testing"
	"time"

	"github.com/yang482/kube-dryfit/internal/measure"
)

const second = time.Second

func ready(after time.Duration) measure.StartupResult {
	return measure.StartupResult{Outcome: measure.Ready, LastStatus: 200, ReadyAfter: after, HostElapsed: after}
}

// roundsOf는 컨테이너를 하나씩 시작한 회차들을 만든다.
func roundsOf(results ...measure.StartupResult) measure.Rounds {
	var rounds measure.Rounds
	for _, result := range results {
		rounds = append(rounds, measure.Round{Results: []measure.StartupResult{result}})
	}
	return rounds
}

// reportOf는 자원 조건을 모두 지정한 기록을 만든다.
func reportOf(runs ...measure.StartupResult) measure.Report {
	return measure.Report{
		Config: measure.Config{Limits: measure.Limits{
			MilliCPU:    measure.Limit{Specified: true, Value: 500},
			MemoryBytes: measure.Limit{Specified: true, Value: 768 << 20},
		}},
		Requested: len(runs),
		Single:    roundsOf(runs...),
	}
}

func TestStartupCandidate(t *testing.T) {
	tests := []struct {
		name          string
		slowest       time.Duration
		wantSlowest   time.Duration // 비어 있으면 slowest와 같다.
		wantWait      time.Duration
		wantPeriod    time.Duration // 비어 있으면 5초다.
		wantThreshold int
	}{
		{name: "fast", slowest: second, wantWait: 30 * second, wantPeriod: second, wantThreshold: 30},
		{name: "just below the period", slowest: 4999 * time.Millisecond, wantWait: 30 * second, wantPeriod: second, wantThreshold: 30},
		{name: "rounded up to the period", slowest: 5*second - 1, wantSlowest: 5 * second, wantWait: 30 * second, wantThreshold: 6},
		{name: "at the period", slowest: 5 * second, wantWait: 30 * second, wantThreshold: 6},
		{name: "just above the period", slowest: 5001 * time.Millisecond, wantWait: 30 * second, wantThreshold: 6},
		{name: "at minimum", slowest: 15 * second, wantWait: 30 * second, wantThreshold: 6},
		{name: "just above minimum", slowest: 15*second + 1, wantSlowest: 15001 * time.Millisecond, wantWait: 30002 * time.Millisecond, wantThreshold: 7},
		{name: "one millisecond above minimum", slowest: 15001 * time.Millisecond, wantWait: 30002 * time.Millisecond, wantThreshold: 7},
		{name: "rounded up", slowest: 21 * second, wantWait: 42 * second, wantThreshold: 9},
		{name: "exact multiple", slowest: 40 * second, wantWait: 80 * second, wantThreshold: 16},
		{name: "fraction", slowest: 39400 * time.Millisecond, wantWait: 78800 * time.Millisecond, wantThreshold: 16},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// 가장 느린 회차의 순서와 관계없이 같은 결과를 낸다.
			got, holds := Startup(reportOf(ready(tt.slowest), ready(tt.slowest-second/10), ready(tt.slowest-second/10)))
			if len(holds) != 0 {
				t.Fatalf("Startup() holds = %v, want none", holds)
			}
			if tt.wantSlowest == 0 {
				tt.wantSlowest = tt.slowest
			}
			if tt.wantPeriod == 0 {
				tt.wantPeriod = 5 * second
			}
			want := StartupProbe{
				Period: tt.wantPeriod, Timeout: second, FailureThreshold: tt.wantThreshold,
				Slowest: tt.wantSlowest, Basis: SingleSlowest, Concurrency: 1, Factor: 2, MinWait: 30 * second, Wait: tt.wantWait,
			}
			if got != want {
				t.Errorf("Startup() = %+v, want %+v", got, want)
			}
			if budget := got.Budget(); budget < tt.wantWait || budget-tt.wantWait >= tt.wantPeriod {
				t.Errorf("Budget() = %v, want at least %v within one period", budget, tt.wantWait)
			}
		})
	}
}

func TestStartupHolds(t *testing.T) {
	redirect, highestRedirect := ready(second), ready(second)
	redirect.LastStatus = 300
	highestRedirect.LastStatus = 399
	lastSuccess := ready(second)
	lastSuccess.LastStatus = 299
	wrongCPU, wrongMemory, clock := ready(second), ready(second), ready(second)
	wrongCPU.CPUUnconfirmed = true
	wrongMemory.MemoryUnconfirmed = true
	clock.ReadyAfter = -1
	exited := measure.StartupResult{Outcome: measure.Exited, ExitCode: 1}
	timedOut := measure.StartupResult{Outcome: measure.TimedOut, LastStatus: 503}

	noLimits := reportOf(ready(second), ready(second), ready(second))
	noLimits.Config.Limits = measure.Limits{}
	explicitNone := noLimits
	explicitNone.Config.Limits = measure.Limits{MilliCPU: measure.Limit{Specified: true}, MemoryBytes: measure.Limit{Specified: true}}
	seconds := func(values ...float64) measure.Report {
		var runs []measure.StartupResult
		for _, value := range values {
			runs = append(runs, ready(time.Duration(value*1000)*time.Millisecond))
		}
		return reportOf(runs...)
	}

	tests := []struct {
		name   string
		report measure.Report
		want   []Reason
	}{
		{name: "three ready runs", report: seconds(1, 1, 1)},
		{name: "two ready runs", report: seconds(1, 1), want: []Reason{TooFewReadyRuns}},
		{name: "no runs", report: reportOf(), want: []Reason{TooFewReadyRuns}},
		{name: "one exit among enough runs", report: reportOf(ready(second), exited, ready(second), ready(second)), want: []Reason{AppExited}},
		{name: "one timeout among enough runs", report: reportOf(ready(second), ready(second), ready(second), timedOut), want: []Reason{AppTimedOut}},
		{name: "redirect", report: reportOf(ready(second), redirect, ready(second)), want: []Reason{Redirected}},
		{name: "highest redirect status", report: reportOf(ready(second), ready(second), highestRedirect), want: []Reason{Redirected}},
		{name: "every limit mismatched", report: reportOf(wrongCPU, wrongCPU, wrongMemory), want: []Reason{LimitMismatch}},
		{name: "last non-redirect status", report: reportOf(ready(second), lastSuccess, ready(second))},
		{name: "limits not specified", report: noLimits, want: []Reason{CPUNotSpecified, MemoryNotSpecified}},
		{name: "limits explicitly none", report: explicitNone},
		// 통계에서 제외돼 남은 표본이 충분해도 보류한다.
		{name: "cpu mismatch", report: reportOf(ready(second), ready(second), ready(second), wrongCPU), want: []Reason{LimitMismatch}},
		{name: "memory mismatch", report: reportOf(wrongMemory, ready(second), ready(second), ready(second)), want: []Reason{LimitMismatch}},
		{name: "clock suspect", report: reportOf(ready(second), clock, ready(second), ready(second)), want: []Reason{ClockSuspect}},
		{name: "large spread", report: seconds(10, 30, 30), want: []Reason{LargeSpread}},
		{name: "spread at both limits", report: seconds(5, 10, 10), want: []Reason{LargeSpread}},
		// 판정에는 화면에 표시하는 값(5.001초, 10.001초)을 쓴다.
		{name: "ratio below limit after rounding", report: reportOf(ready(5000100*time.Microsecond), ready(10000200*time.Microsecond), ready(10*second))},
		{name: "ratio at limit after rounding", report: reportOf(ready(5000100*time.Microsecond), ready(10001100*time.Microsecond), ready(10*second)), want: []Reason{LargeSpread}},
		{name: "small difference", report: seconds(1, 2, 3)},
		{name: "difference below limit", report: seconds(4.999, 9.998, 9.998)},
		{name: "ratio below limit", report: seconds(5.001, 10.001, 10.001)},
		{
			name:   "several reasons in fixed order",
			report: measure.Report{Single: roundsOf(clock, timedOut, exited)},
			want:   []Reason{AppExited, AppTimedOut, CPUNotSpecified, MemoryNotSpecified, TooFewReadyRuns, ClockSuspect},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			probe, holds := Startup(tt.report)
			var reasons []Reason
			for _, hold := range holds {
				reasons = append(reasons, hold.Reason)
				input := hold.Reason == CPUNotSpecified || hold.Reason == MemoryNotSpecified
				if (hold.Concurrency == 0) != input || (hold.Concurrency == 1) == input {
					t.Errorf("hold = %+v, want the condition it came from", hold)
				}
			}
			if !slices.Equal(reasons, tt.want) {
				t.Errorf("Startup() reasons = %v, want %v", reasons, tt.want)
			}
			if held := probe == (StartupProbe{}); held != (len(tt.want) > 0) {
				t.Errorf("Startup() = %+v, want a candidate only without reasons", probe)
			}
		})
	}
}

var started = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// together는 동시에 시작해 values초 만에 준비된 회차를 만든다.
func together(values ...float64) measure.Round {
	var round measure.Round
	for _, value := range values {
		result := ready(time.Duration(value*1000) * time.Millisecond)
		result.StartedAt = started
		round.Results = append(round.Results, result)
	}
	return round
}

// with는 회차의 마지막 결과를 바꾼 사본을 만든다.
func with(round measure.Round, change func(*measure.StartupResult)) measure.Round {
	round.Results = slices.Clone(round.Results)
	change(&round.Results[len(round.Results)-1])
	return round
}

func concurrentReport(single []float64, rounds ...measure.Round) measure.Report {
	var runs []measure.StartupResult
	for _, value := range single {
		runs = append(runs, ready(time.Duration(value*1000)*time.Millisecond))
	}
	report := reportOf(runs...)
	report.Config.Concurrency, report.Concurrent = 4, rounds
	return report
}

func TestStartupUsesSlowerCondition(t *testing.T) {
	round := together(19, 20, 20, 21)
	justBelow := with(round, func(r *measure.StartupResult) { r.ReadyAfter -= 100 * time.Microsecond })
	tests := []struct {
		name          string
		report        measure.Report
		wantSlowest   time.Duration
		wantBasis     Basis
		wantPeriod    time.Duration
		wantThreshold int
	}{
		{
			name:   "concurrent is slower",
			report: concurrentReport([]float64{7, 7, 8}, round, together(19, 20, 20, 21.3), round), wantSlowest: 21300 * time.Millisecond,
			wantBasis: ConcurrentSlowest, wantPeriod: 5 * second, wantThreshold: 9,
		},
		{
			name:   "single is slower",
			report: concurrentReport([]float64{21, 21.3, 21}, together(16, 16, 16, 17), together(16, 16, 16, 17), together(16, 16, 16, 17)), wantSlowest: 21300 * time.Millisecond,
			wantBasis: SingleSlowest, wantPeriod: 5 * second, wantThreshold: 9,
		},
		{
			name:   "equal",
			report: concurrentReport([]float64{20, 21, 20}, round, round, round), wantSlowest: 21 * second,
			wantBasis: EquallySlow, wantPeriod: 5 * second, wantThreshold: 9,
		},
		{
			// 화면에 같은 숫자로 보이면 같은 값으로 다룬다.
			name:   "equal after rounding",
			report: concurrentReport([]float64{20, 21, 20}, justBelow, justBelow, justBelow), wantSlowest: 21 * second,
			wantBasis: EquallySlow, wantPeriod: 5 * second, wantThreshold: 9,
		},
		{
			name:   "both are fast",
			report: concurrentReport([]float64{1, 1, 1}, together(2, 2, 2, 4.9), together(2, 2, 2, 4.9), together(2, 2, 2, 4.9)), wantSlowest: 4900 * time.Millisecond,
			wantBasis: ConcurrentSlowest, wantPeriod: second, wantThreshold: 30,
		},
		{
			// 단독이 빨라도 동시 시작이 느리면 간격을 줄이지 않는다.
			name:   "only single is fast",
			report: concurrentReport([]float64{1, 1, 1}, together(2, 2, 2, 5), together(2, 2, 2, 5), together(2, 2, 2, 5)), wantSlowest: 5 * second,
			wantBasis: ConcurrentSlowest, wantPeriod: 5 * second, wantThreshold: 6,
		},
		{
			// 동시 시작이 빨라도 단독이 느리면 간격을 줄이지 않는다.
			name:   "only concurrent is fast",
			report: concurrentReport([]float64{5, 5, 5}, together(2, 2, 2, 4.9), together(2, 2, 2, 4.9), together(2, 2, 2, 4.9)), wantSlowest: 5 * second,
			wantBasis: SingleSlowest, wantPeriod: 5 * second, wantThreshold: 6,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, holds := Startup(tt.report)
			if len(holds) != 0 {
				t.Fatalf("Startup() holds = %+v, want none", holds)
			}
			if got.Slowest != tt.wantSlowest || got.Basis != tt.wantBasis || got.Concurrency != 4 ||
				got.Period != tt.wantPeriod || got.FailureThreshold != tt.wantThreshold {
				t.Errorf("Startup() = %+v, want slowest %v (%s), period %v, threshold %d", got, tt.wantSlowest, tt.wantBasis, tt.wantPeriod, tt.wantThreshold)
			}
		})
	}
}

func TestStartupHoldsPerCondition(t *testing.T) {
	single := []float64{7, 7, 8}
	good := together(19, 20, 20, 21)
	bad := func(change func(*measure.StartupResult)) measure.Report {
		return concurrentReport(single, good, good, good, with(good, change))
	}
	noLimits := concurrentReport(single, good, good, good)
	noLimits.Config.Limits = measure.Limits{}

	tests := []struct {
		name   string
		report measure.Report
		want   []Hold
	}{
		{name: "three rounds", report: concurrentReport(single, good, good, good)},
		// 준비된 컨테이너가 4개여도 회차는 한 번이다.
		{name: "one round of four", report: concurrentReport(single, good), want: []Hold{{Reason: TooFewReadyRuns, Concurrency: 4}}},
		{
			name: "one round each", report: concurrentReport([]float64{7}, good),
			want: []Hold{{Reason: TooFewReadyRuns, Concurrency: 1}, {Reason: TooFewReadyRuns, Concurrency: 4}},
		},
		{name: "concurrent rounds missing", report: concurrentReport(single), want: []Hold{{Reason: TooFewReadyRuns, Concurrency: 4}}},
		{name: "concurrent skipped", report: concurrentReport(nil), want: []Hold{{Reason: TooFewReadyRuns, Concurrency: 1}}},
		{
			name: "one exited in the last round",
			report: bad(func(r *measure.StartupResult) {
				*r = measure.StartupResult{Outcome: measure.Exited, StartedAt: started}
			}),
			want: []Hold{{Reason: AppExited, Concurrency: 4}},
		},
		{
			name: "one timed out in the last round",
			report: bad(func(r *measure.StartupResult) {
				*r = measure.StartupResult{Outcome: measure.TimedOut, StartedAt: started}
			}),
			want: []Hold{{Reason: AppTimedOut, Concurrency: 4}},
		},
		{
			name: "one exited after ready", report: bad(func(r *measure.StartupResult) { r.ExitedAfterReady = true }),
			want: []Hold{{Reason: ExitedAfterReady, Concurrency: 4}},
		},
		{
			name: "one started after another was ready", report: bad(func(r *measure.StartupResult) { r.StartedAt = started.Add(19 * second) }),
			want: []Hold{{Reason: StartedApart, Concurrency: 4}},
		},
		{name: "redirect", report: bad(func(r *measure.StartupResult) { r.LastStatus = 302 }), want: []Hold{{Reason: Redirected, Concurrency: 4}}},
		{name: "limit mismatch", report: bad(func(r *measure.StartupResult) { r.CPUUnconfirmed = true }), want: []Hold{{Reason: LimitMismatch, Concurrency: 4}}},
		{name: "clock suspect", report: bad(func(r *measure.StartupResult) { r.ReadyAfter = -1 }), want: []Hold{{Reason: ClockSuspect, Concurrency: 4}}},
		{
			name: "start time missing", report: bad(func(r *measure.StartupResult) { r.StartedAt = time.Time{} }),
			want: []Hold{{Reason: ClockSuspect, Concurrency: 4}},
		},
		{
			// 겹쳤다고 확인하지 못한 회차는 성공 횟수에도 넣지 않는다.
			name:   "start time missing in one of three",
			report: concurrentReport(single, good, good, with(good, func(r *measure.StartupResult) { r.StartedAt = time.Time{} })),
			want:   []Hold{{Reason: TooFewReadyRuns, Concurrency: 4}, {Reason: ClockSuspect, Concurrency: 4}},
		},
		{
			name: "no usable concurrent samples",
			report: func() measure.Report {
				round := together(20, 20, 20, 20)
				for i := range round.Results {
					round.Results[i].MemoryUnconfirmed = true
				}
				return concurrentReport(single, round, round, round)
			}(),
			want: []Hold{{Reason: LimitMismatch, Concurrency: 4}},
		},
		{
			// 회차마다 가장 느린 값이 비슷하면 컨테이너 사이의 편차로는 보류하지 않는다.
			name: "spread within rounds", report: concurrentReport(single, together(1, 2, 3, 60), together(1, 2, 59, 60), together(1, 58, 59, 60)),
		},
		{
			name: "spread between rounds", report: concurrentReport(single, good, good, together(10, 10, 10, 10)),
			want: []Hold{{Reason: LargeSpread, Concurrency: 4, Spread: Spread{Fastest: 10 * second, Slowest: 21 * second}}},
		},
		{
			name: "spread between rounds at both limits", report: concurrentReport(single, together(1, 5), together(1, 10), together(1, 10)),
			want: []Hold{{Reason: LargeSpread, Concurrency: 4, Spread: Spread{Fastest: 5 * second, Slowest: 10 * second}}},
		},
		{name: "difference between rounds below limit", report: concurrentReport(single, together(1, 4.999), together(1, 9.998), together(1, 9.998))},
		{name: "ratio between rounds below limit", report: concurrentReport(single, together(1, 5.001), together(1, 10.001), together(1, 10.001))},
		{
			name: "spread with two rounds", report: concurrentReport(single, together(1, 5), together(1, 10)),
			want: []Hold{{Reason: TooFewReadyRuns, Concurrency: 4}, {Reason: LargeSpread, Concurrency: 4, Spread: Spread{Fastest: 5 * second, Slowest: 10 * second}}},
		},
		{
			// 실패한 회차에서 얻은 값은 편차 판정에 섞지 않는다.
			name: "failed round is not compared",
			report: concurrentReport(single, good, good, good, with(together(1, 1), func(r *measure.StartupResult) {
				*r = measure.StartupResult{Outcome: measure.TimedOut, StartedAt: started}
			})),
			want: []Hold{{Reason: AppTimedOut, Concurrency: 4}},
		},
		{
			name:   "round with an excluded value is not compared",
			report: concurrentReport(single, good, good, good, with(together(1, 1), func(r *measure.StartupResult) { r.CPUUnconfirmed = true })),
			want:   []Hold{{Reason: LimitMismatch, Concurrency: 4}},
		},
		{
			name: "spread in both", report: concurrentReport([]float64{5, 10, 10}, good, good, together(10, 10, 10, 10)),
			want: []Hold{
				{Reason: LargeSpread, Concurrency: 1, Spread: Spread{Fastest: 5 * second, Slowest: 10 * second}},
				{Reason: LargeSpread, Concurrency: 4, Spread: Spread{Fastest: 10 * second, Slowest: 21 * second}},
			},
		},
		{name: "limits not specified once", report: noLimits, want: []Hold{{Reason: CPUNotSpecified}, {Reason: MemoryNotSpecified}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			probe, holds := Startup(tt.report)
			if !slices.Equal(holds, tt.want) {
				t.Errorf("Startup() holds = %+v, want %+v", holds, tt.want)
			}
			if held := probe == (StartupProbe{}); held != (len(tt.want) > 0) {
				t.Errorf("Startup() = %+v, want a candidate only without holds", probe)
			}
		})
	}
}

// 시험 기록의 회차별 범위를 그대로 넣어 추천이 어떻게 달라지는지 확인한다.
func TestStartupWithRecordedRounds(t *testing.T) {
	tests := []struct {
		name       string
		report     measure.Report
		wantBudget time.Duration
		wantUneven int
	}{
		{
			name:       "waits for a lock in turn",
			report:     concurrentReport([]float64{15.333, 15.337, 15.333}, together(15.389, 60.344), together(15.400, 60.391), together(15.401, 60.365)),
			wantBudget: 125 * second, wantUneven: 3,
		},
		{
			name:       "uses every core",
			report:     concurrentReport([]float64{16.102, 16.286, 16.102}, together(64.151, 64.389), together(63.950, 64.339), together(63.705, 64.441)),
			wantBudget: 130 * second,
		},
		{
			name:       "spring boot",
			report:     concurrentReport([]float64{6.060, 6.115, 6.060}, together(14.782, 15.972), together(15.651, 15.986), together(14.770, 16.229)),
			wantBudget: 35 * second,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			probe, holds := Startup(tt.report)
			if len(holds) != 0 || probe.Budget() != tt.wantBudget {
				t.Errorf("Startup() = %+v, %+v, want a budget of %v", probe, holds, tt.wantBudget)
			}
			if got := Uneven(tt.report.Concurrent); got.Compared != 3 || got.Count != tt.wantUneven {
				t.Errorf("Uneven() = %+v, want %d of 3 rounds", got, tt.wantUneven)
			}
		})
	}
}

// 성공 횟수는 세 번이지만, 값이 하나 제외된 회차는 편차 비교에서만 빠진다.
func TestExcludedValueKeepsReadyCount(t *testing.T) {
	excluded := with(together(1, 1, 1, 1), func(r *measure.StartupResult) { r.CPUUnconfirmed = true })
	report := concurrentReport([]float64{7, 7, 8}, together(19, 20, 20, 21), together(19, 20, 21, 22), excluded)

	if ready := report.Concurrent.Ready(); ready != 3 {
		t.Errorf("Ready() = %d, want 3", ready)
	}
	if stats, ok := report.Concurrent.Stats(); !ok || stats.Samples != 11 || stats.Min != second {
		t.Errorf("Stats() = %+v, want 11 samples from every round", stats)
	}
	if compared, spread := SlowestSpread(report.Concurrent); compared != 2 || spread != (Spread{21 * second, 22 * second}) {
		t.Errorf("SlowestSpread() = %d, %+v, want 21s to 22s from two rounds", compared, spread)
	}
	if got := Uneven(report.Concurrent); got != (UnevenRounds{Compared: 2}) {
		t.Errorf("Uneven() = %+v, want none of two rounds", got)
	}
	want := []Hold{{Reason: LimitMismatch, Concurrency: 4}}
	if _, holds := Startup(report); !slices.Equal(holds, want) {
		t.Errorf("Startup() holds = %+v, want %+v", holds, want)
	}
}

func TestUneven(t *testing.T) {
	even := together(19, 20, 20, 21)
	timedOut := with(together(1, 60, 60), func(r *measure.StartupResult) {
		*r = measure.StartupResult{Outcome: measure.TimedOut, StartedAt: started}
	})
	excluded := with(together(1, 60), func(r *measure.StartupResult) { r.CPUUnconfirmed = true })
	tests := []struct {
		name   string
		rounds measure.Rounds
		want   UnevenRounds
	}{
		{name: "no rounds"},
		{name: "even", rounds: measure.Rounds{even, even}, want: UnevenRounds{Compared: 2}},
		{name: "one round", rounds: measure.Rounds{together(1, 60)}, want: UnevenRounds{Compared: 1, Count: 1, Widest: Spread{second, 60 * second}, Number: 1}},
		{name: "at both limits", rounds: measure.Rounds{together(5, 10)}, want: UnevenRounds{Compared: 1, Count: 1, Widest: Spread{5 * second, 10 * second}, Number: 1}},
		{name: "difference below limit", rounds: measure.Rounds{together(4.999, 9.998)}, want: UnevenRounds{Compared: 1}},
		{name: "ratio below limit", rounds: measure.Rounds{together(5.001, 10.001)}, want: UnevenRounds{Compared: 1}},
		{
			// 빠진 회차가 있어도 화면에 표시한 회차 번호를 쓴다.
			name: "widest of several", rounds: measure.Rounds{timedOut, excluded, together(10, 30), together(10, 40), together(10, 40), even},
			want: UnevenRounds{Compared: 4, Count: 3, Widest: Spread{10 * second, 40 * second}, Number: 4},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Uneven(tt.rounds); got != tt.want {
				t.Errorf("Uneven() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// 가장 분명한 근거 하나를, 그 근거가 나온 첫 번째 사유에만 채운다.
func TestMemoryEvidence(t *testing.T) {
	exit := func(code int, killed bool) measure.StartupResult {
		return measure.StartupResult{Outcome: measure.Exited, ExitCode: code, OOMKilled: killed}
	}
	exitedLater := func(code int, killed bool) measure.StartupResult {
		result := ready(second)
		result.ExitedAfterReady, result.ExitCode, result.OOMKilled = true, code, killed
		return result
	}
	unconfirmed := func(code int) measure.StartupResult {
		result := exit(code, false)
		result.OOMUnconfirmed = true
		return result
	}
	good := ready(second)
	together := func(single, last measure.StartupResult) measure.Report {
		report := reportOf(good, good, good, single)
		report.Config.Concurrency = 2
		round := measure.Round{Results: []measure.StartupResult{good, last}}
		report.Concurrent = measure.Rounds{round, round, round}
		return report
	}

	tests := []struct {
		name            string
		report          measure.Report
		want            MemoryEvidence
		wantReason      Reason
		wantConcurrency int
	}{
		{name: "reported", report: reportOf(good, good, good, exit(137, true)), want: OOMReported, wantReason: AppExited, wantConcurrency: 1},
		{name: "exit code only", report: reportOf(good, good, good, exit(137, false)), want: ExitedWith137, wantReason: AppExited, wantConcurrency: 1},
		{name: "other exit code", report: reportOf(good, good, good, exit(1, false))},
		{name: "unconfirmed with 137", report: reportOf(good, good, good, unconfirmed(137)), want: ExitedWith137, wantReason: AppExited, wantConcurrency: 1},
		{name: "unconfirmed with another code", report: reportOf(good, good, good, unconfirmed(1))},
		{name: "reported with another code", report: reportOf(good, good, good, exit(1, true)), want: OOMReported, wantReason: AppExited, wantConcurrency: 1},
		{name: "mixed runs", report: reportOf(exit(137, false), exit(137, true), exit(1, false)), want: OOMReported, wantReason: AppExited, wantConcurrency: 1},
		{name: "reported only when concurrent", report: together(exit(137, false), exit(137, true)), want: OOMReported, wantReason: AppExited, wantConcurrency: 2},
		{name: "after ready", report: together(good, exitedLater(137, true)), want: OOMReported, wantReason: ExitedAfterReady, wantConcurrency: 2},
		{name: "code only after ready", report: together(good, exitedLater(137, false)), want: ExitedWith137, wantReason: ExitedAfterReady, wantConcurrency: 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, holds := Startup(tt.report)
			var found []Hold
			for _, hold := range holds {
				if hold.Memory != "" {
					found = append(found, hold)
				}
			}
			if tt.want == "" {
				if len(found) != 0 {
					t.Errorf("Startup() holds = %+v, want no memory evidence", holds)
				}
				return
			}
			if len(found) != 1 || found[0].Memory != tt.want || found[0].Reason != tt.wantReason || found[0].Concurrency != tt.wantConcurrency {
				t.Errorf("Startup() holds = %+v, want only %q on %q with concurrency %d", holds, tt.want, tt.wantReason, tt.wantConcurrency)
			}
		})
	}
}
