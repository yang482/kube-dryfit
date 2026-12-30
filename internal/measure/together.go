package measure

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

// Round는 함께 시작한 컨테이너들의 기록이다.
type Round struct {
	// Results는 컨테이너 번호 순서다. 결과를 얻기 전에 측정이 끝난 컨테이너의 Outcome은 비어 있다.
	Results []StartupResult
	// complete는 모든 결과를 얻고 필요한 재확인까지 마쳤음을 뜻한다. 정리에 실패해도 바뀌지 않는다.
	complete bool
}

// Ready는 회차가 성공했는지 알려준다. 모두 준비되고, 이후 상태를 다시 확인했을 때 종료된 앱이 없어야 성공이다.
func (r Round) Ready() bool {
	for _, result := range r.Results {
		if result.Outcome != Ready || result.ExitedAfterReady {
			return false
		}
	}
	return len(r.Results) > 0
}

// Comparable은 가장 느린 값을 다른 회차와 비교할 수 있는지 알려준다. 회차가 성공했고 모든 컨테이너의 값을 통계에 쓸 수 있어야 한다.
func (r Round) Comparable() bool {
	for _, result := range r.Results {
		if !result.usable() {
			return false
		}
	}
	return r.succeeded()
}

// succeeded는 회차를 성공으로 셀지 알려준다. 여러 개를 함께 시작했으면 시작이 겹쳤다고 확인돼야 한다.
func (r Round) succeeded() bool {
	overlapped, _ := r.Overlapped()
	return r.Ready() && (len(r.Results) == 1 || overlapped)
}

// ReadyRange는 준비된 컨테이너의 수와 가장 빠른 준비 시간, 가장 느린 준비 시간이다.
func (r Round) ReadyRange() (ready int, fastest, slowest time.Duration) {
	for _, result := range r.Results {
		if result.Outcome != Ready {
			continue
		}
		if ready == 0 || result.ReadyAfter < fastest {
			fastest = result.ReadyAfter
		}
		if ready == 0 || result.ReadyAfter > slowest {
			slowest = result.ReadyAfter
		}
		ready++
	}
	return ready, fastest, slowest
}

// StartGap은 첫 컨테이너와 마지막 컨테이너의 시작 시각 차이다.
func (r Round) StartGap() time.Duration {
	first, last := r.startRange()
	return last.Sub(first)
}

// Overlapped는 첫 컨테이너가 준비되기 전에 모든 컨테이너가 시작했는지 알려준다. 같은 시각이면 겹치지 않은 것으로 본다.
// 준비된 컨테이너나 시작 시각이 없거나 시계 오차가 의심되어 비교할 수 없으면 known이 false다.
func (r Round) Overlapped() (overlapped, known bool) {
	for _, result := range r.Results {
		if result.StartedAt.IsZero() || result.ClockSuspect() {
			return false, false
		}
	}
	_, lastStart := r.startRange()
	for _, result := range r.Results {
		if result.Outcome != Ready {
			continue
		}
		if !lastStart.Before(result.StartedAt.Add(result.ReadyAfter)) {
			return false, true
		}
		overlapped, known = true, true
	}
	return overlapped, known
}

func (r Round) startRange() (first, last time.Time) {
	for _, result := range r.Results {
		if result.StartedAt.IsZero() {
			continue
		}
		if first.IsZero() || result.StartedAt.Before(first) {
			first = result.StartedAt
		}
		if result.StartedAt.After(last) {
			last = result.StartedAt
		}
	}
	return first, last
}

func (r Round) keptID() string {
	for _, result := range r.Results {
		if result.KeptID != "" {
			return result.KeptID
		}
	}
	return ""
}

// firstFailed는 앱이 실패한 컨테이너 중 가장 앞선 번호다. 없으면 -1이다.
func (r Round) firstFailed() int {
	for i, result := range r.Results {
		if result.Outcome == Exited || result.Outcome == TimedOut || result.ExitedAfterReady {
			return i
		}
	}
	return -1
}

// member는 한 회차에 속한 컨테이너다.
type member struct {
	run Run
	id  string
	// uncertain은 생성 요청의 결과를 확인하지 못했음을 뜻한다.
	uncertain bool
}

// Together는 컨테이너 count개를 모두 만든 뒤 함께 시작해 준비 시간을 재고, 모두 정리한다.
// 먼저 준비된 컨테이너도 나머지의 결과가 나올 때까지 켜 두고, 그동안 종료됐는지 정리하기 전에 확인한다.
// 앱의 종료와 시간 초과는 오류가 아니라 결과로 반환한다. 오류가 있으면 일부 결과가 비어 있을 수 있다.
// cfg.KeepFailed이면 실패한 컨테이너 중 번호가 가장 앞선 하나만 중지한 뒤 남긴다.
func Together(ctx context.Context, runtime Runtime, cfg Config, count int) (round Round, err error) {
	if count < 1 {
		return Round{}, fmt.Errorf("container count must be at least 1, got %d", count)
	}
	round.Results = make([]StartupResult, count)
	var members []*member
	defer func() {
		keep := -1
		if cfg.KeepFailed && err == nil && ctx.Err() == nil {
			keep = round.firstFailed()
		}
		keptID, cleanupErr := cleanUp(ctx, runtime, members, keep)
		if keptID != "" {
			round.Results[keep].KeptID = keptID
		}
		if cleanupErr != nil {
			err = errors.Join(err, cleanupErr)
		}
	}()

	for i := range count {
		m := &member{run: newRun()}
		members = append(members, m) // 생성 결과가 불확실해도 정리하도록 요청하기 전에 등록한다.
		m.id, err = runtime.Create(ctx, Spec{
			Run:     m.run,
			Image:   cfg.Image,
			Port:    cfg.Port,
			Limits:  cfg.Limits,
			Network: cfg.Network,
			EnvFile: cfg.EnvFile,
		})
		if err != nil {
			m.uncertain = errors.Is(err, ErrCreateUncertain)
			return round, numbered(i, count, fmt.Errorf("create container: %w", err))
		}
	}
	if err := observeAll(ctx, runtime, cfg, members, round.Results); err != nil {
		return round, err
	}
	if err := checkStillRunning(ctx, runtime, cfg, members, round.Results); err != nil {
		return round, err
	}
	round.complete = true
	return round, nil
}

// observeAll은 컨테이너들을 함께 시작하고 각각의 결과를 results에 담는다.
func observeAll(ctx context.Context, runtime Runtime, cfg Config, members []*member, results []StartupResult) error {
	return forEach(ctx, len(members), func(ctx context.Context, i int) error {
		result, err := observe(ctx, runtime, members[i].id, cfg)
		if err == nil {
			results[i] = result
		}
		return err
	})
}

// checkStillRunning은 cfg.ObserveAfterReady만큼 기다린 뒤 준비됐던 컨테이너가 아직 실행 중인지 확인한다.
// 컨테이너는 자동으로 재시작하지 않으므로 그 사이에 종료됐으면 한 번의 조회로 알 수 있다.
// 런타임과 도구의 시계가 다를 수 있으므로 종료 시각을 비교하지 않는다.
// 마지막 결과와 확인 사이에 종료된 앱도 실패로 보아 추천을 보류하는 쪽을 택한다.
func checkStillRunning(ctx context.Context, runtime Runtime, cfg Config, members []*member, results []StartupResult) error {
	if !slices.ContainsFunc(results, func(r StartupResult) bool { return r.Outcome == Ready }) {
		return nil
	}
	select {
	case <-time.After(cfg.ObserveAfterReady):
	case <-ctx.Done():
		return ctx.Err()
	}
	return forEach(ctx, len(members), func(ctx context.Context, i int) error {
		if results[i].Outcome != Ready {
			return nil
		}
		state, err := runtime.Inspect(ctx, members[i].id, cfg.Port)
		if err != nil {
			return fmt.Errorf("inspect container after ready: %w", err)
		}
		if !state.Running {
			results[i].ExitedAfterReady, results[i].ExitCode, results[i].OOMKilled = true, state.ExitCode, state.OOMKilled
		}
		return nil
	})
}

// forEach는 0부터 count-1까지의 작업을 동시에 시작하고 모두 끝날 때까지 기다린다.
// 하나라도 실패하면 나머지를 취소하고 처음 발생한 오류를 반환한다.
func forEach(ctx context.Context, count int, task func(ctx context.Context, index int) error) error {
	taskCtx, fail := context.WithCancelCause(ctx)
	defer fail(nil)

	release := make(chan struct{})
	var tasks sync.WaitGroup
	for i := range count {
		tasks.Go(func() {
			<-release
			if err := task(taskCtx, i); err != nil {
				fail(numbered(i, count, err))
			}
		})
	}
	close(release)
	tasks.Wait()

	if cause := context.Cause(taskCtx); cause != nil && ctx.Err() == nil {
		return cause
	}
	return ctx.Err()
}

// numbered는 컨테이너가 여러 개일 때 몇 번째의 오류인지 덧붙인다.
func numbered(index, count int, err error) error {
	if count == 1 {
		return err
	}
	return fmt.Errorf("container %d: %w", index+1, err)
}

// cleanUp은 keep번째만 남기고 나머지를 동시에 지운다. 일부가 실패해도 모두 끝날 때까지 기다린다.
func cleanUp(ctx context.Context, runtime Runtime, members []*member, keep int) (keptID string, err error) {
	errs := make([]error, len(members))
	var tasks sync.WaitGroup
	for i, m := range members {
		tasks.Go(func() {
			if i == keep {
				id, err := preserve(ctx, runtime, m.run)
				if ctx.Err() == nil {
					keptID, errs[i] = id, err
					return
				}
				// 남기는 도중에 중단되면 일반 정리로 바꾼다.
			}
			errs[i] = remove(runtime, m)
		})
	}
	tasks.Wait()
	return keptID, errors.Join(errs...)
}

func remove(runtime Runtime, m *member) error {
	// 중단 신호를 받은 뒤에도 정리할 수 있도록 측정의 컨텍스트와 분리한다.
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	if err := runtime.Remove(ctx, m.run, m.uncertain); err != nil {
		return &CleanupError{Container: m.run.Name, RunID: m.run.ID, Err: err}
	}
	return nil
}

func preserve(ctx context.Context, runtime Runtime, run Run) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, preserveTimeout)
	defer cancel()
	id, err := runtime.Preserve(ctx, run)
	if err != nil {
		return "", &CleanupError{Container: run.Name, RunID: run.ID, Err: err}
	}
	return id, nil
}
