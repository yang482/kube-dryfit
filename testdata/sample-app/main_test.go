package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"
)

func TestLoadConfig(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    config
		wantErr bool
	}{
		{name: "defaults", want: config{mode: modeReady}},
		{
			name: "delayed exit",
			env:  map[string]string{envStartDelay: "1500ms", envMode: modeExit},
			want: config{startDelay: 1500 * time.Millisecond, mode: modeExit},
		},
		{name: "unready", env: map[string]string{envMode: modeUnready}, want: config{mode: modeUnready}},
		{name: "exit after ready", env: map[string]string{envMode: modeExitAfterReady}, want: config{mode: modeExitAfterReady}},
		{
			name: "delayed exit after ready",
			env:  map[string]string{envMode: modeExitAfterReady, envExitDelay: "1s"},
			want: config{exitDelay: time.Second, mode: modeExitAfterReady},
		},
		{name: "negative exit delay", env: map[string]string{envExitDelay: "-1s"}, wantErr: true},
		{name: "out of memory", env: map[string]string{envMode: modeOOM}, want: config{mode: modeOOM}},
		{name: "delay without unit", env: map[string]string{envStartDelay: "3"}, wantErr: true},
		{name: "negative delay", env: map[string]string{envStartDelay: "-1s"}, wantErr: true},
		{name: "unknown mode", env: map[string]string{envMode: "unknown"}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := loadConfig(func(key string) string { return tt.env[key] })
			if (err != nil) != tt.wantErr {
				t.Fatalf("loadConfig() error = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("loadConfig() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestReadyHandler(t *testing.T) {
	tests := []struct {
		mode string
		want int
	}{
		{mode: modeReady, want: http.StatusOK},
		{mode: modeUnready, want: http.StatusServiceUnavailable},
	}

	for _, tt := range tests {
		t.Run(tt.mode, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/ready", nil)
			ready := 0
			newHandler(tt.mode, func() { ready++ }).ServeHTTP(recorder, request)
			if recorder.Code != tt.want {
				t.Errorf("GET /ready status = %d, want %d", recorder.Code, tt.want)
			}
			if got := ready == 1; got != (tt.want == http.StatusOK) {
				t.Errorf("onReady calls = %d after status %d", ready, recorder.Code)
			}
		})
	}
}

// synctest의 가상 시계를 쓰므로 실제로 기다리지 않는다.
func TestServeListensAfterDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const delay = 3 * time.Second
		errListen := errors.New("listen failed")
		start := time.Now()
		var listenedAfter time.Duration

		err := serve(t.Context(), config{startDelay: delay, mode: modeReady}, func() (net.Listener, error) {
			listenedAfter = time.Since(start)
			return nil, errListen
		})
		if !errors.Is(err, errListen) {
			t.Errorf("serve() error = %v, want %v", err, errListen)
		}
		if listenedAfter != delay {
			t.Errorf("listened after %v, want %v", listenedAfter, delay)
		}
	})
}

func TestServeExitsAfterDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const delay = 3 * time.Second
		start := time.Now()

		err := serve(t.Context(), config{startDelay: delay, mode: modeExit}, unexpectedListen(t))
		if !errors.Is(err, errStartupFailed) {
			t.Errorf("serve() error = %v, want %v", err, errStartupFailed)
		}
		if elapsed := time.Since(start); elapsed != delay {
			t.Errorf("exited after %v, want %v", elapsed, delay)
		}
	})
}

func TestServeStopsDuringDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const timeout = time.Second
		ctx, cancel := context.WithTimeout(t.Context(), timeout)
		defer cancel()
		start := time.Now()

		err := serve(ctx, config{startDelay: time.Hour, mode: modeReady}, unexpectedListen(t))
		if err != nil {
			t.Errorf("serve() error = %v, want nil", err)
		}
		if elapsed := time.Since(start); elapsed != timeout {
			t.Errorf("stopped after %v, want %v", elapsed, timeout)
		}
	})
}

func TestServeRespondsAndShutsDown(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer listener.Close()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, config{mode: modeReady}, func() (net.Listener, error) {
			return listener, nil
		})
	}()

	client := &http.Client{Timeout: 5 * time.Second}
	response, err := client.Get("http://" + listener.Addr().String() + "/ready")
	if err != nil {
		t.Fatalf("GET /ready: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Errorf("GET /ready status = %d, want %d", response.StatusCode, http.StatusOK)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("serve() error = %v, want nil", err)
		}
	case <-time.After(2 * shutdownTimeout):
		t.Fatal("serve() did not stop after cancellation")
	}
}

// 첫 성공 응답은 끝까지 전달하고, 그 요청부터 지연을 세어 스스로 종료한다.
func TestServeExitsAfterReady(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer listener.Close()
	const exitDelay = 100 * time.Millisecond
	done := make(chan error, 1)
	go func() {
		done <- serve(t.Context(), config{mode: modeExitAfterReady, exitDelay: exitDelay}, func() (net.Listener, error) { return listener, nil })
	}()
	// 요청이 없으면 지연보다 오래 지나도 종료하지 않는다.
	select {
	case err := <-done:
		t.Fatalf("serve() = %v before the first request", err)
	case <-time.After(exitDelay + 50*time.Millisecond):
	}

	client := &http.Client{Timeout: 5 * time.Second}
	requested := time.Now()
	response, err := client.Get("http://" + listener.Addr().String() + "/ready")
	if err != nil {
		t.Fatalf("GET /ready: %v", err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || string(body) != "ready\n" {
		t.Errorf("GET /ready body = %q, %v, want %q", body, err, "ready\n")
	}
	if response.StatusCode != http.StatusOK {
		t.Errorf("GET /ready status = %d, want %d", response.StatusCode, http.StatusOK)
	}
	select {
	case err := <-done:
		if !errors.Is(err, errExitedAfterReady) {
			t.Errorf("serve() error = %v, want %v", err, errExitedAfterReady)
		}
		if elapsed := time.Since(requested); elapsed < exitDelay {
			t.Errorf("exited %v after the first request, want at least %v", elapsed, exitDelay)
		}
	case <-time.After(2 * shutdownTimeout):
		t.Fatal("serve() did not exit after becoming ready")
	}
}

func unexpectedListen(t *testing.T) func() (net.Listener, error) {
	return func() (net.Listener, error) {
		t.Error("listen called unexpectedly")
		return nil, errors.New("unexpected listen")
	}
}
