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
	// Concurrent는 Config.Concurrency개를 함께 시작한 회차다.
	Concurrent Rounds
}

// Compares는 단독과 동시 시작을 비교하도록 요청했는지 알려준다.
func (r Report) Compares() bool { return r.Config.Concurrency > 1 }

// ConcurrentSkipped는 단독 측정이 한 번도 성공하지 못해 동시 측정을 생략했는지 알려준다.
func (r Report) ConcurrentSkipped() bool {
	return r.Compares() && len(r.Single) == r.Requested && r.Single.Ready() == 0
}

// Slowdown은 동시 시작의 중앙값이 단독의 몇 배인지 성공한 회차만으로 계산한다.
// 실패한 회차는 함께 실행된 시간이 짧거나 시작이 겹치지 않아 동시 시작의 영향을 보여주지 못한다.
// 비교할 값이 없으면 false를 반환한다.
func (r Report) Slowdown() (float64, bool) {
	single, ok := r.Single.succeeded().Stats()
	concurrent, concurrentOK := r.Concurrent.succeeded().Stats()
	if !ok || !concurrentOK || single.Median <= 0 {
		return 0, false
	}
	return float64(concurrent.Median) / float64(single.Median), true
}

// Progress는 측정하는 동안 호출할 함수를 담는다. 비어 있으면 호출하지 않는다.
type Progress struct {
	// Checked는 대상과 환경을 확인한 뒤, 컨테이너를 만들기 전에 호출된다.
	Checked func(Target)
	// Round는 회차를 끝까지 마칠 때마다 조건별로 1부터 센 회차 번호와 함께 호출된다.
	Round func(number int, round Round)
}

// Rounds는 같은 조건으로 잰 회차를 실행한 순서대로 담는다. 도구 오류나 중단으로 끝까지 마치지 못한 회차는 없다.
type Rounds []Round

// Stats는 준비 시간의 통계다.
type Stats struct {
	Samples          int
	Min, Median, Max time.Duration
}

// Repeat은 같은 이미지로 단독 runs회를 차례로 측정하고, cfg.Concurrency가 2 이상이면 이어서 함께 시작해 runs회를 측정한다.
// 앱이 준비되지 않은 회차가 있어도 계속하지만, 단독으로 한 번도 준비되지 않으면 동시 측정은 생략한다.
// 런타임 오류나 정리 실패, 중단이 발생하면 그때까지의 기록과 오류를 반환한다.
// 실패한 컨테이너를 남겼으면 오류 없이 멈춘다.
func Repeat(ctx context.Context, runtime Runtime, cfg Config, runs int, progress Progress) (Report, error) {
	report := Report{Config: cfg, Requested: runs}
	target, err := runtime.Check(ctx, cfg)
	if err != nil {
		return report, fmt.Errorf("check runtime: %w", err)
	}
	// 도중에 이름이 다른 대상으로 바뀌어도 결과가 섞이지 않도록 ID로 실행한다.
	report.Target = target
	cfg.Image, cfg.Network = target.ImageID, target.NetworkID
	if progress.Checked != nil {
		progress.Checked(target)
	}

	if err := repeat(ctx, runtime, cfg, 1, runs, &report.Single, progress); err != nil {
		return report, err
	}
	if !report.Compares() || report.ConcurrentSkipped() || report.KeptID() != "" {
		return report, nil
	}
	err = repeat(ctx, runtime, cfg, cfg.Concurrency, runs, &report.Concurrent, progress)
	return report, err
}

// repeat은 count개를 함께 시작하는 회차를 runs번 측정해 rounds에 담는다. 컨테이너를 남겼으면 멈춘다.
func repeat(ctx context.Context, runtime Runtime, cfg Config, count, runs int, rounds *Rounds, progress Progress) error {
	for number := 1; number <= runs; number++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		round, err := Together(ctx, runtime, cfg, count)
		if round.complete {
			*rounds = append(*rounds, round)
			if progress.Round != nil {
				progress.Round(number, round)
			}
		}
		if err != nil {
			if count > 1 {
				return fmt.Errorf("%d concurrent, run %d: %w", count, number, err)
			}
			return fmt.Errorf("run %d: %w", number, err)
		}
		if round.keptID() != "" {
			return nil
		}
	}
	return nil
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
			if id := round.keptID(); id != "" {
				return id
			}
		}
	}
	return ""
}

// Ready는 성공한 회차 수를 센다. 컨테이너 수와 관계없이 회차 하나를 한 번으로 센다.
func (r Rounds) Ready() int { return len(r.succeeded()) }

// succeeded는 성공한 회차만 고른다. 여러 개를 함께 시작한 회차는 시작이 겹쳤다고 확인된 것만 성공이다.
func (r Rounds) succeeded() Rounds {
	var found Rounds
	for _, round := range r {
		overlapped, _ := round.Overlapped()
		if round.Ready() && (len(round.Results) == 1 || overlapped) {
			found = append(found, round)
		}
	}
	return found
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
