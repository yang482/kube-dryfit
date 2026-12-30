// Command sample-app은 kube-dryfit 측정을 검증하기 위한 HTTP 앱이다.
// 시작 지연, 시작 중 종료, 계속 준비되지 않는 상태, 준비된 뒤 종료, 메모리 초과를 환경 변수로 재현한다.
//
//	SAMPLE_START_DELAY  포트를 열거나 종료하기 전에 기다릴 시간. 예: 3s (기본 0s)
//	SAMPLE_MODE         ready(기본), exit(코드 1로 종료), unready(/ready가 계속 503),
//	                    exit-after-ready(/ready에 처음 성공 응답한 뒤 코드 1로 종료),
//	                    oom(메모리를 256MiB까지 사용. 제한이 더 작으면 강제로 종료된다)
//	SAMPLE_EXIT_DELAY   exit-after-ready에서 첫 성공 응답부터 종료하기까지 기다릴 시간 (기본 0s)
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"sync"
	"syscall"
	"time"
)

const (
	listenAddr      = ":8080"
	shutdownTimeout = 5 * time.Second

	envStartDelay = "SAMPLE_START_DELAY"
	envMode       = "SAMPLE_MODE"
	envExitDelay  = "SAMPLE_EXIT_DELAY"

	modeReady   = "ready"
	modeExit    = "exit"
	modeUnready = "unready"

	modeExitAfterReady = "exit-after-ready"
	modeOOM            = "oom"

	// maxAllocation은 메모리 제한 없이 실행해도 장비의 메모리를 다 쓰지 않게 하는 상한이다.
	maxAllocation = 256 << 20
)

var (
	errStartupFailed    = errors.New("startup failed as requested")
	errExitedAfterReady = errors.New("exited after ready as requested")
	errNotKilled        = errors.New("memory limit is too high to be exceeded")
)

type config struct {
	startDelay time.Duration
	exitDelay  time.Duration
	mode       string
}

func main() {
	os.Exit(run())
}

// run은 정상 종료 시 0, 시작 또는 실행 실패 시 1, 잘못된 설정이면 2를 반환한다.
func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}

	listen := func() (net.Listener, error) {
		return net.Listen("tcp", listenAddr)
	}
	if err := serve(ctx, cfg, listen); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func loadConfig(getenv func(string) string) (config, error) {
	cfg := config{mode: modeReady}

	for name, target := range map[string]*time.Duration{envStartDelay: &cfg.startDelay, envExitDelay: &cfg.exitDelay} {
		value := getenv(name)
		if value == "" {
			continue
		}
		delay, err := time.ParseDuration(value)
		if err != nil {
			return config{}, fmt.Errorf("parse %s: %w", name, err)
		}
		if delay < 0 {
			return config{}, fmt.Errorf("%s must not be negative", name)
		}
		*target = delay
	}

	if value := getenv(envMode); value != "" {
		switch value {
		case modeReady, modeExit, modeUnready, modeExitAfterReady, modeOOM:
			cfg.mode = value
		default:
			return config{}, fmt.Errorf("%s must be one of %s, %s, %s, %s, %s", envMode, modeReady, modeExit, modeUnready, modeExitAfterReady, modeOOM)
		}
	}
	return cfg, nil
}

// serve는 시작 지연이 끝난 뒤에 포트를 연다. 그 전의 요청은 연결 단계에서 실패한다.
// ctx가 취소되면 서버를 정상 종료하고 nil을 반환한다.
func serve(ctx context.Context, cfg config, listen func() (net.Listener, error)) error {
	select {
	case <-ctx.Done():
		return nil
	case <-time.After(cfg.startDelay):
	}

	switch cfg.mode {
	case modeExit:
		return errStartupFailed
	case modeOOM:
		allocate(maxAllocation)
		return errNotKilled
	}

	listener, err := listen()
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}

	exit := make(chan struct{})
	var once sync.Once
	onReady := func() {
		if cfg.mode == modeExitAfterReady {
			once.Do(func() { time.AfterFunc(cfg.exitDelay, func() { close(exit) }) })
		}
	}
	server := &http.Server{
		Handler:           newHandler(cfg.mode, onReady),
		ReadHeaderTimeout: 5 * time.Second,
	}
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- server.Serve(listener)
	}()

	var result error
	select {
	case err := <-serveErr:
		return fmt.Errorf("serve http: %w", err)
	case <-exit:
		result = errExitedAfterReady
	case <-ctx.Done():
	}
	// 진행 중인 응답을 마친 뒤 끝낸다.

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shut down http server: %w", err)
	}
	return result
}

// allocate는 total바이트를 나눠 할당하고 실제로 쓴다. 메모리 제한을 넘으면 돌아오지 않는다.
func allocate(total int) {
	const chunk = 8 << 20
	var held [][]byte
	for used := 0; used < total; used += chunk {
		block := make([]byte, chunk)
		for i := 0; i < len(block); i += os.Getpagesize() {
			block[i] = 1
		}
		held = append(held, block)
	}
	runtime.KeepAlive(held)
}

// newHandler는 /ready에 성공으로 응답할 때마다 onReady를 호출한다.
func newHandler(mode string, onReady func()) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, _ *http.Request) {
		if mode == modeUnready {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintln(w, "ready")
		onReady()
	})
	return mux
}
