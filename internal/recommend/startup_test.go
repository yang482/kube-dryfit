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

// reportOf는 자원 조건을 모두 지정한 기록을 만든다.
func reportOf(runs ...measure.StartupResult) measure.Report {
	return measure.Report{
		Config: measure.Config{Limits: measure.Limits{
			MilliCPU:    measure.Limit{Specified: true, Value: 500},
			MemoryBytes: measure.Limit{Specified: true, Value: 768 << 20},
		}},
		Requested: len(runs),
		Runs:      runs,
	}
}

func TestStartupCandidate(t *testing.T) {
	tests := []struct {
		name          string
		slowest       time.Duration
		wantSlowest   time.Duration // 비어 있으면 slowest와 같다.
		wantWait      time.Duration
		wantThreshold int
	}{
		{name: "minimum", slowest: second, wantWait: 30 * second, wantThreshold: 6},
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
			got, reasons := Startup(reportOf(ready(tt.slowest), ready(tt.slowest-second/10), ready(tt.slowest-second/10)))
			if len(reasons) != 0 {
				t.Fatalf("Startup() reasons = %v, want none", reasons)
			}
			if tt.wantSlowest == 0 {
				tt.wantSlowest = tt.slowest
			}
			want := StartupProbe{
				Period: 5 * second, Timeout: second, FailureThreshold: tt.wantThreshold,
				Slowest: tt.wantSlowest, Factor: 2, MinWait: 30 * second, Wait: tt.wantWait,
			}
			if got != want {
				t.Errorf("Startup() = %+v, want %+v", got, want)
			}
			if budget := got.Budget(); budget < tt.wantWait || budget-tt.wantWait >= 5*second {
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
			report: measure.Report{Runs: []measure.StartupResult{clock, timedOut, exited}},
			want:   []Reason{AppExited, AppTimedOut, CPUNotSpecified, MemoryNotSpecified, TooFewReadyRuns, ClockSuspect},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			probe, reasons := Startup(tt.report)
			if !slices.Equal(reasons, tt.want) {
				t.Errorf("Startup() reasons = %v, want %v", reasons, tt.want)
			}
			if held := probe == (StartupProbe{}); held != (len(tt.want) > 0) {
				t.Errorf("Startup() = %+v, want a candidate only without reasons", probe)
			}
		})
	}
}
