// Package measure는 컨테이너가 시작된 뒤 HTTP 요청에 응답하기까지 걸린 시간을 잰다.
package measure

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

const (
	requestTimeout = time.Second
	retryInterval  = 200 * time.Millisecond
	cleanupTimeout = 10 * time.Second
	// preserveTimeout에는 앱이 종료 신호를 처리할 시간도 포함한다.
	preserveTimeout = 20 * time.Second
	// oomCheckTimeout은 종료된 앱의 메모리 부족 여부를 조회할 기한이다. 안내에만 쓰므로 짧게 둔다.
	oomCheckTimeout = 5 * time.Second
)

// ObserveTime은 모든 결과가 나온 뒤 준비된 앱이 바로 종료되지 않는지 지켜볼 시간이다. 준비 1초 뒤 종료하는 앱을 찾으려고 정한 값이다.
const ObserveTime = 2 * time.Second

// LabelRunID는 컨테이너에 회차 ID를 남기는 라벨이다.
const LabelRunID = "io.kube-dryfit.run-id"

// ErrCreateUncertain은 컨테이너가 만들어졌는지 확인하지 못한 채 생성 요청이 끊겼음을 뜻한다.
var ErrCreateUncertain = errors.New("container creation result is uncertain")

// Runtime은 한 회차를 측정하는 데 필요한 컨테이너 동작이다.
type Runtime interface {
	// Check는 런타임에 접근할 수 있는지 확인하고 측정 대상과 환경을 조회한다.
	// 다른 동작보다 먼저 한 번 호출한다.
	Check(ctx context.Context, cfg Config) (Target, error)
	// Create는 컨테이너 ID를 반환한다. 생성 여부를 알 수 없으면 ErrCreateUncertain을 감싼다.
	Create(ctx context.Context, spec Spec) (string, error)
	Start(ctx context.Context, id string) error
	Inspect(ctx context.Context, id string, port int) (State, error)
	// Wait는 컨테이너가 종료될 때까지 기다려 종료 코드를 반환한다.
	Wait(ctx context.Context, id string) (int, error)
	// Remove는 이 회차가 만든 컨테이너만 지운다. uncertain이면 뒤늦게 생기는지 기한까지 확인한다.
	Remove(ctx context.Context, run Run, uncertain bool) error
	// Preserve는 이 회차가 만든 컨테이너를 지우지 않고 중지된 상태로 남긴 뒤 ID를 반환한다.
	Preserve(ctx context.Context, run Run) (string, error)
}

// Run은 한 회차가 만든 컨테이너를 구분하는 값이다.
type Run struct {
	ID   string
	Name string
}

// Target은 이름 대신 쓸 이미지와 네트워크의 ID, 그리고 측정 환경이다.
type Target struct {
	ImageID string
	// ImagePlatform과 HostPlatform은 linux/amd64 같은 운영체제와 아키텍처다.
	ImagePlatform string
	// NetworkID가 비어 있으면 기본 네트워크를 쓴다.
	NetworkID string

	// Runtime은 런타임의 이름과 버전이다. 아래 값은 런타임이 실행되는 장비나 가상 머신의 것이다.
	Runtime      string
	HostPlatform string
	HostCPUs     int
	HostMemory   int64
	// HostError는 장비의 CPU와 메모리를 조회하지 못한 이유다. 이때 HostCPUs와 HostMemory는 쓰지 않는다.
	HostError error
}

// Spec은 컨테이너 생성 조건이다.
type Spec struct {
	Run    Run
	Image  string
	Port   int
	Limits Limits
	// Network와 EnvFile은 비어 있으면 쓰지 않는다.
	Network string
	EnvFile string
}

// State는 시작 요청 이후의 컨테이너 상태다.
type State struct {
	Running  bool
	ExitCode int
	// OOMKilled는 메모리 부족으로 종료됐다고 런타임이 기록했음을 뜻한다. 거짓이어도 메모리 부족이 아니라고 단정할 수 없다.
	OOMKilled bool
	StartedAt time.Time
	// Address는 컨테이너 포트에 연결된 호스트 주소다. 연결이 없으면 비어 있다.
	Address string
	Limits  AppliedLimits
}

// Config는 측정 대상과 최대 대기 시간이다.
type Config struct {
	Image  string
	Port   int
	Path   string
	Limits Limits
	// Network와 EnvFile은 비어 있으면 쓰지 않는다.
	Network string
	EnvFile string
	// KeepFailed는 앱이 실패한 회차의 컨테이너 하나를 남긴다.
	KeepFailed bool
	// MaxWait는 시작 요청이 정상 반환한 뒤부터 센다.
	MaxWait time.Duration
	// ObserveAfterReady는 모든 결과가 나온 뒤 준비된 컨테이너의 상태를 다시 조회하기까지 기다릴 시간이다.
	// 준비 시간과 MaxWait에는 넣지 않는다. 실제 측정에는 ObserveTime을 쓴다.
	ObserveAfterReady time.Duration
	// Concurrency가 2 이상이면 단독 측정에 이어 그 수만큼 함께 시작해 잰다.
	Concurrency int
}

// Outcome은 한 회차의 결과다. 빈 값은 결과를 얻기 전에 측정이 끝났음을 뜻한다.
type Outcome string

const (
	Ready    Outcome = "ready"
	Exited   Outcome = "exited"
	TimedOut Outcome = "timed out"
)

// StartupResult는 한 회차의 측정 기록이다.
type StartupResult struct {
	Outcome Outcome

	// StartedAt은 런타임이 기록한 컨테이너 시작 시각이다.
	StartedAt time.Time
	// ReadyAfter는 런타임이 기록한 시작 시각부터 첫 성공 응답의 헤더를 받은 시각까지다. Ready일 때만 쓴다.
	ReadyAfter time.Duration
	// HostElapsed는 시작 요청 직전부터 같은 응답까지를 호스트의 단조 시계로 잰 값이다. Ready일 때만 쓴다.
	HostElapsed time.Duration

	// ExitCode는 Exited이거나 ExitedAfterReady일 때만 쓴다.
	ExitCode int
	// ExitedAfterReady는 준비됐지만 모든 결과가 나오고 ObserveAfterReady가 지난 뒤 확인하니 종료돼 있었음을 뜻한다.
	// Outcome은 Ready다.
	ExitedAfterReady bool
	// OOMKilled는 메모리 부족으로 종료됐다고 런타임이 기록했음을 뜻한다. ExitCode와 같은 때만 쓴다.
	OOMKilled bool
	// OOMUnconfirmed는 종료된 뒤의 상태를 조회하지 못해 OOMKilled를 알 수 없음을 뜻한다.
	OOMUnconfirmed bool
	// LastStatus와 LastError는 마지막으로 끝난 HTTP 요청의 결과다. 둘 중 하나만 채운다.
	LastStatus int
	LastError  error

	// CPUUnconfirmed와 MemoryUnconfirmed는 런타임의 설정이 요청한 제한과 다름을 뜻한다.
	CPUUnconfirmed    bool
	MemoryUnconfirmed bool

	// KeptID는 중지된 상태로 남긴 컨테이너의 ID다. 남기지 않았으면 비어 있다.
	KeptID string
}

// ClockSuspect는 런타임과 호스트의 시계가 어긋난 것으로 보이는지 알려준다.
// HostElapsed가 시작 요청까지 포함하므로 정상이라면 ReadyAfter는 0 이상 HostElapsed 이하다.
func (r StartupResult) ClockSuspect() bool {
	return r.Outcome == Ready && (r.ReadyAfter < 0 || r.ReadyAfter > r.HostElapsed)
}

// usable은 요청한 조건에서 잰 믿을 수 있는 준비 시간인지 알려준다.
func (r StartupResult) usable() bool {
	return r.Outcome == Ready && !r.ClockSuspect() && !r.CPUUnconfirmed && !r.MemoryUnconfirmed
}

// CleanupError는 컨테이너가 남아 있을 수 있음을 뜻한다.
type CleanupError struct {
	Container string
	RunID     string
	Err       error
}

func (e *CleanupError) Error() string {
	return fmt.Sprintf("clean up container %s: %v", e.Container, e.Err)
}

func (e *CleanupError) Unwrap() error { return e.Err }

// CleanupErrors는 err에 담긴 정리 실패를 모두 순서대로 반환한다.
func CleanupErrors(err error) []*CleanupError {
	switch err := err.(type) {
	case *CleanupError:
		return []*CleanupError{err}
	case interface{ Unwrap() []error }:
		var found []*CleanupError
		for _, wrapped := range err.Unwrap() {
			found = append(found, CleanupErrors(wrapped)...)
		}
		return found
	case interface{ Unwrap() error }:
		return CleanupErrors(err.Unwrap())
	default:
		return nil
	}
}

func newRun() Run {
	var value [8]byte
	rand.Read(value[:]) // 실패하면 오류를 반환하지 않고 프로그램을 종료한다.
	id := hex.EncodeToString(value[:])
	return Run{ID: id, Name: "kube-dryfit-" + id}
}

// observe는 컨테이너를 시작하고 준비, 종료, 시간 초과 중 먼저 일어난 일을 기록한다.
func observe(ctx context.Context, runtime Runtime, id string, cfg Config) (StartupResult, error) {
	requestedAt := time.Now()
	if err := runtime.Start(ctx, id); err != nil {
		return StartupResult{}, fmt.Errorf("start container: %w", err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, cfg.MaxWait)
	defer cancel()

	state, err := runtime.Inspect(ctx, id, cfg.Port)
	if err != nil {
		return StartupResult{}, fmt.Errorf("inspect container: %w", err)
	}
	result := StartupResult{
		StartedAt:         state.StartedAt,
		CPUUnconfirmed:    !cfg.Limits.cpuMatches(state.Limits),
		MemoryUnconfirmed: !cfg.Limits.memoryMatches(state.Limits),
	}
	if !state.Running {
		result.Outcome, result.ExitCode, result.OOMKilled = Exited, state.ExitCode, state.OOMKilled
		return result, nil
	}
	if state.Address == "" {
		return StartupResult{}, fmt.Errorf("container port %d is not published", cfg.Port)
	}

	var (
		exitCode int
		exitErr  error
	)
	exited := make(chan struct{})
	go func() {
		exitCode, exitErr = runtime.Wait(waitCtx, id)
		close(exited)
		cancel() // 진행 중인 HTTP 요청도 바로 끝낸다.
	}()
	// 종료 감시가 끝난 뒤에 컨테이너를 정리한다.
	defer func() {
		cancel()
		<-exited
	}()

	client, closeClient := newHTTPClient()
	defer closeClient()

	for {
		status, err := probe(waitCtx, client, "http://"+state.Address+cfg.Path)
		now := time.Now()
		if err == nil && status >= 200 && status < 400 {
			result.Outcome = Ready
			result.LastStatus, result.LastError = status, nil
			result.ReadyAfter = now.Sub(state.StartedAt)
			result.HostElapsed = now.Sub(requestedAt)
			return result, nil
		}
		// 측정이 끝나면서 끊긴 요청은 앱의 응답이 아니므로 기록하지 않는다.
		if waitCtx.Err() == nil {
			result.LastStatus, result.LastError = status, err
		}

		select {
		case <-time.After(retryInterval):
			continue
		case <-waitCtx.Done():
		}

		<-exited
		switch {
		case ctx.Err() != nil:
			return StartupResult{}, ctx.Err()
		case exitErr == nil:
			result.Outcome, result.ExitCode = Exited, exitCode
			result.OOMKilled, result.OOMUnconfirmed = oomKilled(ctx, runtime, id, cfg.Port)
			if ctx.Err() != nil {
				return StartupResult{}, ctx.Err()
			}
			return result, nil
		case errors.Is(waitCtx.Err(), context.DeadlineExceeded):
			result.Outcome = TimedOut
			return result, nil
		default:
			return StartupResult{}, fmt.Errorf("wait for container: %w", exitErr)
		}
	}
}

// oomKilled는 종료 코드만으로 알 수 없는 메모리 부족 여부를 조회한다.
// 앱이 종료된 것은 이미 확인했으므로 조회에 실패해도 오류로 보지 않고 확인하지 못했다고만 알린다.
func oomKilled(ctx context.Context, runtime Runtime, id string, port int) (killed, unconfirmed bool) {
	ctx, cancel := context.WithTimeout(ctx, oomCheckTimeout)
	defer cancel()
	state, err := runtime.Inspect(ctx, id, port)
	if err != nil {
		return false, true
	}
	return state.OOMKilled, false
}

func newHTTPClient() (*http.Client, func()) {
	// 회차 안에서도 매번 새로 연결하고, 환경 변수의 프록시 설정은 따르지 않는다.
	transport := &http.Transport{DisableKeepAlives: true}
	client := &http.Client{
		Transport: transport,
		Timeout:   requestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return client, transport.CloseIdleConnections
}

// probe는 응답 헤더를 받으면 본문을 기다리지 않고 상태 코드를 반환한다.
func probe(ctx context.Context, client *http.Client, target string) (int, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, fmt.Errorf("create request: %w", err)
	}
	response, err := client.Do(request)
	if err != nil {
		// 임시 포트가 든 주소는 진단에 도움이 되지 않으므로 원인만 남긴다.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return 0, err
	}
	response.Body.Close()
	return response.StatusCode, nil
}
