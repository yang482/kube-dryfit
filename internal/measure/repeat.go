package measure

import (
	"context"
	"fmt"
	"slices"
	"time"
)

// Report는 반복 측정의 기록이다. 중간에 멈추면 그때까지 끝난 회차만 담는다.
type Report struct {
	// Config는 요청한 조건이다. 이미지와 네트워크는 입력한 이름 그대로다.
	Config Config
	// Target은 확인한 대상과 환경이다. 측정을 시작하지 못했으면 비어 있다.
	Target Target
	// Requested는 조건마다 요청한 회차 수다.
	Requested int
	// Single은 컨테이너를 하나씩 시작한 회차다.
	Single Rounds
	// Concurrency는 함께 시작하도록 요청한 컨테이너 수다. 2보다 작으면 단독으로만 측정한 기록이다.
	Concurrency int
	// Concurrent는 Concurrency개를 함께 시작한 회차다.
	Concurrent Rounds
}

// Rounds는 같은 조건으로 잰 회차를 실행한 순서대로 담는다. 결과를 얻지 못한 회차는 없다.
type Rounds []Round

// Stats는 준비 시간의 통계다.
type Stats struct {
	Samples          int
	Min, Median, Max time.Duration
}

// Repeat은 같은 이미지로 runs회를 차례로 측정한다. 앱이 준비되지 않은 회차가 있어도 계속하고,
// 런타임 오류나 정리 실패, 중단이 발생하면 그때까지의 기록과 오류를 반환한다.
// 실패한 컨테이너를 남겼으면 오류 없이 멈춘다.
// onRun은 회차의 결과를 얻을 때마다 1부터 센 회차 번호와 함께 호출된다.
func Repeat(ctx context.Context, runtime Runtime, cfg Config, runs int, onRun func(int, StartupResult)) (Report, error) {
	report := Report{Config: cfg, Requested: runs}
	target, err := runtime.Check(ctx, cfg)
	if err != nil {
		return report, fmt.Errorf("check runtime: %w", err)
	}
	// 도중에 이름이 다른 대상으로 바뀌어도 결과가 섞이지 않도록 ID로 실행한다.
	report.Target = target
	cfg.Image, cfg.Network = target.ImageID, target.NetworkID

	for number := 1; number <= runs; number++ {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		result, err := Startup(ctx, runtime, cfg)
		if result.Outcome != "" {
			report.Single = append(report.Single, Round{Results: []StartupResult{result}})
			onRun(number, result)
		}
		if err != nil {
			return report, fmt.Errorf("run %d: %w", number, err)
		}
		if result.KeptID != "" {
			return report, nil
		}
	}
	return report, nil
}

// CeilMillisecond는 밀리초로 올림한다. 추천 계산과 화면 표시가 같은 숫자를 쓰게 한다.
func CeilMillisecond(d time.Duration) time.Duration {
	rounded := d.Truncate(time.Millisecond) // 0에 가까운 쪽으로 버리므로 음수는 이미 올림이다.
	if rounded < d {
		rounded += time.Millisecond
	}
	return rounded
}

// KeptID는 남겨 둔 컨테이너의 ID다. 남기지 않았으면 비어 있다.
func (r Report) KeptID() string {
	for _, rounds := range []Rounds{r.Single, r.Concurrent} {
		for _, round := range rounds {
			for _, result := range round.Results {
				if result.KeptID != "" {
					return result.KeptID
				}
			}
		}
	}
	return ""
}

// Ready는 성공한 회차 수를 센다. 컨테이너 수와 관계없이 회차 하나를 한 번으로 센다.
// 여러 개를 함께 시작한 회차는 시작이 겹쳤다고 확인된 것만 센다.
func (r Rounds) Ready() int {
	count := 0
	for _, round := range r {
		overlapped, _ := round.Overlapped()
		if round.Ready() && (len(round.Results) == 1 || overlapped) {
			count++
		}
	}
	return count
}

// Failed는 성공하지 못한 회차 수를 센다. 실행하지 않은 회차는 포함하지 않는다.
func (r Rounds) Failed() int {
	return len(r) - r.Ready()
}

// Stats는 준비된 컨테이너들의 ReadyAfter로 통계를 낸다. 시계 오차가 의심되거나 자원 제한이 요청과 다른 값은 제외한다.
// 일부 컨테이너만 준비된 회차의 값도 포함한다. 쓸 수 있는 표본이 없으면 false를 반환한다.
func (r Rounds) Stats() (Stats, bool) {
	var samples []time.Duration
	for _, round := range r {
		for _, result := range round.Results {
			if result.usable() {
				samples = append(samples, result.ReadyAfter)
			}
		}
	}
	if len(samples) == 0 {
		return Stats{}, false
	}

	slices.Sort(samples)
	middle := len(samples) / 2
	median := samples[middle]
	if len(samples)%2 == 0 {
		median = samples[middle-1] + (samples[middle]-samples[middle-1])/2
	}
	return Stats{Samples: len(samples), Min: samples[0], Median: median, Max: samples[len(samples)-1]}, true
}
