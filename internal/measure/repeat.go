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
	Target    Target
	Requested int
	// Runs는 결과를 얻은 회차를 실행한 순서대로 담는다.
	Runs []StartupResult
}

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
			report.Runs = append(report.Runs, result)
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

// Ready는 앱이 준비된 회차 수를 센다.
func (r Report) Ready() int {
	count := 0
	for _, run := range r.Runs {
		if run.Outcome == Ready {
			count++
		}
	}
	return count
}

// Failed는 앱이 준비되지 않은 회차 수를 센다. 실행하지 않은 회차는 포함하지 않는다.
func (r Report) Failed() int {
	return len(r.Runs) - r.Ready()
}

// KeptID는 남겨 둔 컨테이너의 ID다. 남기지 않았으면 비어 있다.
func (r Report) KeptID() string {
	if len(r.Runs) == 0 {
		return ""
	}
	return r.Runs[len(r.Runs)-1].KeptID
}

// Stats는 준비된 회차의 ReadyAfter로 통계를 낸다. 시계 오차가 의심되거나 자원 제한이 요청과 다른 회차는 제외한다.
// 쓸 수 있는 표본이 없으면 false를 반환한다.
func (r Report) Stats() (Stats, bool) {
	var samples []time.Duration
	for _, run := range r.Runs {
		if run.usable() {
			samples = append(samples, run.ReadyAfter)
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
