// Package recommend는 측정 기록으로 설정 후보나 보류 사유를 계산한다.
package recommend

import (
	"time"

	"github.com/yang482/kube-dryfit/internal/measure"
)

const (
	// MinReadyRuns는 추천에 필요한 준비 성공 횟수다.
	MinReadyRuns = 3

	// HeldDifference와 HeldRatio는 편차로 추천을 보류하는 기준이다. 둘 다 만족해야 보류한다.
	HeldDifference = 5 * time.Second
	HeldRatio      = 2
)

const (
	safetyFactor = 2
	minWait      = 30 * time.Second
	probePeriod  = 5 * time.Second
	probeTimeout = time.Second
)

// Reason은 추천을 보류하는 사유의 코드다. 표시할 문구는 출력 단계에서 정한다.
type Reason string

const (
	AppExited          Reason = "app-exited"
	AppTimedOut        Reason = "app-timed-out"
	Redirected         Reason = "redirected"
	CPUNotSpecified    Reason = "cpu-not-specified"
	MemoryNotSpecified Reason = "memory-not-specified"
	TooFewReadyRuns    Reason = "too-few-ready-runs"
	LargeSpread        Reason = "large-spread"
	LimitMismatch      Reason = "limit-mismatch"
	ClockSuspect       Reason = "clock-suspect"
)

// Reasons는 모든 보류 사유를 표시할 순서대로 반환한다.
func Reasons() []Reason {
	return []Reason{
		AppExited, AppTimedOut, Redirected, CPUNotSpecified, MemoryNotSpecified,
		TooFewReadyRuns, LargeSpread, LimitMismatch, ClockSuspect,
	}
}

// StartupProbe는 startupProbe 설정 후보와 계산 근거다.
type StartupProbe struct {
	Period           time.Duration
	Timeout          time.Duration
	FailureThreshold int

	// Wait는 Slowest의 Factor배와 MinWait 중 큰 값이다.
	// Slowest는 가장 느린 준비 시간을 밀리초로 올림한 값이다. 표시한 숫자로 같은 결과를 계산할 수 있다.
	Slowest time.Duration
	Factor  int
	MinWait time.Duration
	Wait    time.Duration
}

// Budget은 후보가 허용하는 시간이다. 검사 간격에 맞춰 올림하므로 Wait 이상이다.
func (p StartupProbe) Budget() time.Duration {
	return p.Period * time.Duration(p.FailureThreshold)
}

// Spread는 통계에 쓴 준비 시간의 편차다. 표시한 숫자로 같은 판정을 할 수 있도록 밀리초로 올림한다.
type Spread struct {
	Fastest, Slowest time.Duration
}

// SpreadOf는 쓸 수 있는 표본이 없으면 빈 값을 반환한다.
func SpreadOf(report measure.Report) Spread {
	stats, _ := report.Stats()
	return Spread{Fastest: measure.CeilMillisecond(stats.Min), Slowest: measure.CeilMillisecond(stats.Max)}
}

func (s Spread) Difference() time.Duration { return s.Slowest - s.Fastest }

func (s Spread) Ratio() float64 { return float64(s.Slowest) / float64(s.Fastest) }

func (s Spread) large() bool {
	return s.Difference() >= HeldDifference && s.Slowest >= s.Fastest*HeldRatio
}

// Startup은 startupProbe 후보를 계산한다. 보류 사유가 하나라도 있으면 사유만 반환한다.
// 통계에서 제외한 회차까지 포함한 전체 기록으로 판단한다.
func Startup(report measure.Report) (StartupProbe, []Reason) {
	spread := SpreadOf(report)
	if reasons := holdReasons(report, spread); len(reasons) > 0 {
		return StartupProbe{}, reasons
	}

	wait := max(spread.Slowest*safetyFactor, minWait)
	return StartupProbe{
		Period:           probePeriod,
		Timeout:          probeTimeout,
		FailureThreshold: int((wait + probePeriod - 1) / probePeriod),
		Slowest:          spread.Slowest,
		Factor:           safetyFactor,
		MinWait:          minWait,
		Wait:             wait,
	}, nil
}

func holdReasons(report measure.Report, spread Spread) []Reason {
	found := map[Reason]bool{
		CPUNotSpecified:    !report.Config.Limits.MilliCPU.Specified,
		MemoryNotSpecified: !report.Config.Limits.MemoryBytes.Specified,
		TooFewReadyRuns:    report.Ready() < MinReadyRuns,
		LargeSpread:        spread.large(),
	}
	for _, run := range report.Runs {
		switch run.Outcome {
		case measure.Exited:
			found[AppExited] = true
		case measure.TimedOut:
			found[AppTimedOut] = true
		case measure.Ready:
			if run.LastStatus >= 300 {
				found[Redirected] = true
			}
		}
		if run.CPUUnconfirmed || run.MemoryUnconfirmed {
			found[LimitMismatch] = true
		}
		if run.ClockSuspect() {
			found[ClockSuspect] = true
		}
	}

	var reasons []Reason
	for _, reason := range Reasons() {
		if found[reason] {
			reasons = append(reasons, reason)
		}
	}
	return reasons
}
