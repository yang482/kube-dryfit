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
	// fastProbePeriod는 가장 느린 값이 probePeriod보다 짧을 때 쓴다. 첫 검사 전에 준비된 앱이 검사를 기다리는 시간을 줄인다.
	fastProbePeriod = time.Second
	probeTimeout    = time.Second
)

// Reason은 추천을 보류하는 사유의 코드다. 표시할 문구는 출력 단계에서 정한다.
type Reason string

const (
	AppExited          Reason = "app-exited"
	AppTimedOut        Reason = "app-timed-out"
	ExitedAfterReady   Reason = "exited-after-ready"
	StartedApart       Reason = "started-apart"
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
		AppExited, AppTimedOut, ExitedAfterReady, StartedApart, Redirected, CPUNotSpecified, MemoryNotSpecified,
		TooFewReadyRuns, LargeSpread, LimitMismatch, ClockSuspect,
	}
}

// Hold는 추천을 보류하는 사유와 그 사유가 나온 조건이다.
type Hold struct {
	Reason Reason
	// Concurrency는 함께 시작한 컨테이너 수다. 단독이면 1이고, 측정값이 아니라 입력에서 나온 사유면 0이다.
	Concurrency int
	// Spread는 그 조건에서 회차별로 가장 느린 값의 편차다. Reason이 LargeSpread일 때만 채운다.
	Spread Spread
	// Memory는 앱이 메모리 부족으로 종료됐을 수 있다는 근거다. 같은 안내를 되풀이하지 않도록 사유 하나에만 채운다.
	Memory MemoryEvidence
}

// MemoryEvidence는 메모리 부족을 의심하는 근거다. 근거가 없으면 비어 있다.
type MemoryEvidence string

const (
	// OOMReported는 런타임이 메모리 부족에 따른 종료를 기록했음을 뜻한다.
	OOMReported MemoryEvidence = "oom-reported"
	// ExitedWith137은 그 기록 없이 종료 코드만 137임을 뜻한다. 앱이 직접 이 코드로 종료했을 수도 있다.
	ExitedWith137 MemoryEvidence = "exited-with-137"
)

// killedExitCode는 SIGKILL로 종료된 프로세스의 종료 코드다.
const killedExitCode = 137

// Basis는 가장 느린 준비 시간이 나온 조건이다.
type Basis string

const (
	SingleSlowest     Basis = "single"
	ConcurrentSlowest Basis = "concurrent"
	EquallySlow       Basis = "equal"
)

// StartupProbe는 startupProbe 설정 후보와 계산 근거다.
type StartupProbe struct {
	Period           time.Duration
	Timeout          time.Duration
	FailureThreshold int

	// Wait는 Slowest의 Factor배와 MinWait 중 큰 값이다.
	// Slowest는 가장 느린 준비 시간을 밀리초로 올림한 값이다. 표시한 숫자로 같은 결과를 계산할 수 있다.
	Slowest time.Duration
	// Basis는 Slowest가 나온 조건이다. 밀리초로 올림한 값이 같으면 EquallySlow다.
	Basis Basis
	// Concurrency는 함께 시작해 확인한 컨테이너 수다. 단독으로만 측정했으면 1이다.
	Concurrency int

	Factor  int
	MinWait time.Duration
	Wait    time.Duration
}

// Budget은 후보가 허용하는 시간이다. 검사 간격에 맞춰 올림하므로 Wait 이상이다.
func (p StartupProbe) Budget() time.Duration {
	return p.Period * time.Duration(p.FailureThreshold)
}

// Spread는 가장 빠른 값과 가장 느린 값의 편차다. 표시한 숫자로 같은 판정을 할 수 있도록 밀리초로 올림한다.
type Spread struct {
	Fastest, Slowest time.Duration
}

// SlowestSpread는 비교할 수 있는 회차의 수와, 회차마다 가장 느린 값 하나씩을 골라 비교한 편차다.
// 추천값을 가장 느린 값으로 계산하므로 그 값이 회차마다 비슷한지 본다. 비교할 회차가 없으면 편차는 비어 있다.
func SlowestSpread(rounds measure.Rounds) (compared int, spread Spread) {
	for _, round := range rounds {
		if !round.Comparable() {
			continue
		}
		_, _, slowest := round.ReadyRange()
		slowest = measure.CeilMillisecond(slowest)
		if compared == 0 || slowest < spread.Fastest {
			spread.Fastest = slowest
		}
		spread.Slowest = max(spread.Slowest, slowest)
		compared++
	}
	return compared, spread
}

// UnevenRounds는 함께 시작한 컨테이너의 준비 시간이 크게 다른 회차다. 추천을 보류하지는 않는다.
type UnevenRounds struct {
	// Compared는 확인한 회차 수이고 Count는 그중 편차가 큰 회차 수다.
	Compared, Count int
	// Widest는 차이가 가장 큰 회차의 편차이고 Number는 1부터 센 그 회차의 번호다. Count가 0이면 쓰지 않는다.
	Widest Spread
	Number int
}

// Uneven은 비교할 수 있는 회차에서 컨테이너 사이의 편차를 보류 기준과 같은 기준으로 확인한다.
// 차례로 기다리는 앱은 회차마다 가장 느린 값이 같아 SlowestSpread로는 드러나지 않는다.
func Uneven(rounds measure.Rounds) UnevenRounds {
	var found UnevenRounds
	for i, round := range rounds {
		if !round.Comparable() {
			continue
		}
		found.Compared++
		_, fastest, slowest := round.ReadyRange()
		spread := Spread{Fastest: measure.CeilMillisecond(fastest), Slowest: measure.CeilMillisecond(slowest)}
		if !spread.large() {
			continue
		}
		found.Count++
		if spread.Difference() > found.Widest.Difference() {
			found.Widest, found.Number = spread, i+1
		}
	}
	return found
}

func (s Spread) Difference() time.Duration { return s.Slowest - s.Fastest }

func (s Spread) Ratio() float64 { return float64(s.Slowest) / float64(s.Fastest) }

func (s Spread) large() bool {
	return s.Difference() >= HeldDifference && s.Slowest >= s.Fastest*HeldRatio
}

// Startup은 startupProbe 후보를 계산한다. 어느 조건이든 보류 사유가 하나라도 있으면 사유만 반환한다.
// 통계에서 제외한 값까지 포함한 전체 기록으로 판단한다.
func Startup(report measure.Report) (StartupProbe, []Hold) {
	if holds := holdsOf(report); len(holds) > 0 {
		return StartupProbe{}, holds
	}

	// 보류 사유가 없으면 모든 회차를 비교할 수 있으므로 전체에서 가장 느린 값이다.
	_, single := SlowestSpread(report.Single)
	slowest, basis, concurrency := single.Slowest, SingleSlowest, 1
	if report.Compares() {
		concurrency = report.Config.Concurrency
		switch _, together := SlowestSpread(report.Concurrent); {
		case together.Slowest > slowest:
			slowest, basis = together.Slowest, ConcurrentSlowest
		case together.Slowest == slowest:
			basis = EquallySlow
		}
	}

	period := probePeriod
	if slowest < probePeriod {
		period = fastProbePeriod
	}
	wait := max(slowest*safetyFactor, minWait)
	return StartupProbe{
		Period:           period,
		Timeout:          probeTimeout,
		FailureThreshold: int((wait + period - 1) / period),
		Slowest:          slowest,
		Basis:            basis,
		Concurrency:      concurrency,
		Factor:           safetyFactor,
		MinWait:          minWait,
		Wait:             wait,
	}, nil
}

// holdsOf는 보류 사유를 Reasons의 순서로 반환한다. 같은 사유는 단독을 먼저 둔다.
func holdsOf(report measure.Report) []Hold {
	input := map[Reason]bool{
		CPUNotSpecified:    !report.Config.Limits.MilliCPU.Specified,
		MemoryNotSpecified: !report.Config.Limits.MemoryBytes.Specified,
	}
	single := reasonsIn(report.Single)
	var concurrent map[Reason]bool
	// 단독 측정에 문제가 있어 동시 측정을 시작하지 않았으면 원인인 단독의 사유만 알린다.
	skipped := len(report.Concurrent) == 0 && len(single) > 0
	if report.Compares() && !skipped {
		concurrent = reasonsIn(report.Concurrent)
	}

	var holds []Hold
	add := func(reason Reason, concurrency int, rounds measure.Rounds) {
		hold := Hold{Reason: reason, Concurrency: concurrency}
		if reason == LargeSpread {
			_, hold.Spread = SlowestSpread(rounds)
		}
		holds = append(holds, hold)
	}
	for _, reason := range Reasons() {
		if input[reason] {
			add(reason, 0, nil)
		}
		if single[reason] {
			add(reason, 1, report.Single)
		}
		if concurrent[reason] {
			add(reason, report.Config.Concurrency, report.Concurrent)
		}
	}
	addMemoryEvidence(holds, report)
	return holds
}

// addMemoryEvidence는 전체 기록에서 가장 분명한 근거를 그 근거가 나온 첫 번째 사유에 채운다.
func addMemoryEvidence(holds []Hold, report measure.Report) {
	for _, evidence := range []MemoryEvidence{OOMReported, ExitedWith137} {
		for i, hold := range holds {
			if hold.Reason != AppExited && hold.Reason != ExitedAfterReady {
				continue
			}
			rounds := report.Single
			if hold.Concurrency > 1 {
				rounds = report.Concurrent
			}
			if hasMemoryEvidence(rounds, hold.Reason == ExitedAfterReady, evidence) {
				holds[i].Memory = evidence
				return
			}
		}
	}
}

// hasMemoryEvidence는 준비되기 전에 종료된 앱, afterReady이면 준비된 뒤 종료된 앱에 evidence가 있는지 확인한다.
func hasMemoryEvidence(rounds measure.Rounds, afterReady bool, evidence MemoryEvidence) bool {
	for _, round := range rounds {
		for _, result := range round.Results {
			exited := result.Outcome == measure.Exited
			if afterReady {
				exited = result.ExitedAfterReady
			}
			if !exited {
				continue
			}
			if evidence == OOMReported && result.OOMKilled || evidence == ExitedWith137 && result.ExitCode == killedExitCode {
				return true
			}
		}
	}
	return false
}

// reasonsIn은 한 조건의 기록에서 나온 보류 사유를 모은다. 조건을 섞으면 동시 시작이 느린 것까지 편차로 보게 된다.
func reasonsIn(rounds measure.Rounds) map[Reason]bool {
	found := map[Reason]bool{}
	if rounds.Ready() < MinReadyRuns {
		found[TooFewReadyRuns] = true
	}
	if _, spread := SlowestSpread(rounds); spread.large() {
		found[LargeSpread] = true
	}
	for _, round := range rounds {
		if len(round.Results) > 1 && round.Ready() {
			// 모두 준비됐는데도 겹쳤는지 알 수 없으면 시작 시각을 믿을 수 없는 것이다.
			switch overlapped, known := round.Overlapped(); {
			case !known:
				found[ClockSuspect] = true
			case !overlapped:
				found[StartedApart] = true
			}
		}
		for _, result := range round.Results {
			switch result.Outcome {
			case measure.Exited:
				found[AppExited] = true
			case measure.TimedOut:
				found[AppTimedOut] = true
			case measure.Ready:
				if result.LastStatus >= 300 {
					found[Redirected] = true
				}
			}
			if result.ExitedAfterReady {
				found[ExitedAfterReady] = true
			}
			if result.CPUUnconfirmed || result.MemoryUnconfirmed {
				found[LimitMismatch] = true
			}
			if result.ClockSuspect() {
				found[ClockSuspect] = true
			}
		}
	}
	return found
}
