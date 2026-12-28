package docker

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yang482/kube-dryfit/internal/measure"
)

var testRun = measure.Run{ID: "abc123", Name: "kube-dryfit-abc123"}

const ownedContainer = `{"id":"full-id","name":"/kube-dryfit-abc123",` +
	`"labels":{"io.kube-dryfit.managed":"true","io.kube-dryfit.run-id":"abc123"},` +
	`"state":{"running":true,"exitCode":0,"startedAt":"2026-01-02T03:04:05.123456789Z"},` +
	`"ports":{"8080/tcp":[{"HostIp":"127.0.0.1","HostPort":"49153"}]}}`

func TestCreateArguments(t *testing.T) {
	var got []string
	client := &Client{run: func(_ context.Context, args ...string) (string, error) {
		got = args
		return "full-id", nil
	}}

	id, err := client.Create(t.Context(), measure.Spec{Run: testRun, Image: "api:local", Port: 8080})
	if err != nil || id != "full-id" {
		t.Fatalf("Create() = %q, %v", id, err)
	}
	want := []string{
		"create", "--pull", "never", "--name", "kube-dryfit-abc123",
		"--label", "io.kube-dryfit.managed=true",
		"--label", "io.kube-dryfit.run-id=abc123",
		"--publish", "127.0.0.1::8080", "api:local",
	}
	if !slices.Equal(got, want) {
		t.Errorf("docker arguments = %q, want %q", got, want)
	}
}

func TestCreateUncertain(t *testing.T) {
	tests := []struct {
		name      string
		cancelled bool
		output    string
		err       error
		want      bool
	}{
		{name: "rejected", err: errors.New("name conflict")},
		{name: "cancelled", cancelled: true, err: context.Canceled, want: true},
		{name: "no id", want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			client := &Client{run: func(context.Context, ...string) (string, error) {
				if tt.cancelled {
					cancel()
				}
				return tt.output, tt.err
			}}
			_, err := client.Create(ctx, measure.Spec{Run: testRun, Image: "api:local", Port: 8080})
			if err == nil {
				t.Fatal("Create() error = nil, want an error")
			}
			if got := errors.Is(err, measure.ErrCreateUncertain); got != tt.want {
				t.Errorf("uncertain = %v, want %v (error: %v)", got, tt.want, err)
			}
		})
	}
}

func TestInspect(t *testing.T) {
	startedAt := time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)
	tests := []struct {
		name   string
		output string
		want   measure.State
	}{
		{
			name:   "running",
			output: ownedContainer,
			want:   measure.State{Running: true, StartedAt: startedAt, Address: "127.0.0.1:49153"},
		},
		{
			name:   "exited",
			output: `{"state":{"running":false,"exitCode":1,"startedAt":"2026-01-02T03:04:05.123456789Z"},"ports":{}}`,
			want:   measure.State{ExitCode: 1, StartedAt: startedAt},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &Client{run: func(context.Context, ...string) (string, error) { return tt.output, nil }}
			got, err := client.Inspect(t.Context(), "full-id", 8080)
			if err != nil {
				t.Fatalf("Inspect() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("Inspect() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// fakeDaemon은 정리에 쓰는 조회와 삭제 명령에만 답한다.
type fakeDaemon struct {
	container   string    // 조회 결과. 비어 있으면 컨테이너가 없다.
	appearsAt   time.Time // 이 시각 전에는 목록에 나타나지 않는다.
	removeFails int
	removed     []string
}

func (d *fakeDaemon) run(_ context.Context, args ...string) (string, error) {
	switch command := strings.Join(args[:2], " "); command {
	case "container ls":
		if d.container == "" || len(d.removed) > 0 || time.Now().Before(d.appearsAt) {
			return "", nil
		}
		return "full-id", nil
	case "container inspect":
		return d.container, nil
	case "rm -f":
		if d.removeFails > 0 {
			d.removeFails--
			return "", errors.New("remove failed")
		}
		d.removed = append(d.removed, args[len(args)-1])
		return "", nil
	default:
		return "", errors.New("unexpected command: " + command)
	}
}

// synctest의 가상 시계를 쓰므로 실제로 기다리지 않는다.
func TestRemove(t *testing.T) {
	const timeout = 10 * time.Second
	tests := []struct {
		name         string
		container    string
		appearsAfter time.Duration
		removeFails  int
		uncertain    bool
		wantRemoved  bool
		wantErr      bool
		wantElapsed  time.Duration
	}{
		{name: "owned", container: ownedContainer, wantRemoved: true},
		{name: "not created"},
		{
			name:      "different name",
			container: strings.Replace(ownedContainer, "/kube-dryfit-abc123", "/other", 1),
		},
		{
			name:      "different run",
			container: strings.Replace(ownedContainer, `"io.kube-dryfit.run-id":"abc123"`, `"io.kube-dryfit.run-id":"other"`, 1),
		},
		{
			name:      "not managed",
			container: strings.Replace(ownedContainer, `"io.kube-dryfit.managed":"true",`, "", 1),
		},
		{
			name: "retry", container: ownedContainer, removeFails: 2,
			wantRemoved: true, wantElapsed: 2 * removeInterval,
		},
		{
			name: "created late", container: ownedContainer, appearsAfter: time.Second, uncertain: true,
			wantRemoved: true, wantElapsed: time.Second,
		},
		{name: "still uncertain", uncertain: true, wantErr: true, wantElapsed: timeout},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), timeout)
				defer cancel()
				start := time.Now()
				daemon := &fakeDaemon{
					container:   tt.container,
					appearsAt:   start.Add(tt.appearsAfter),
					removeFails: tt.removeFails,
				}

				err := (&Client{run: daemon.run}).Remove(ctx, testRun, tt.uncertain)
				if (err != nil) != tt.wantErr {
					t.Errorf("Remove() error = %v, wantErr %v", err, tt.wantErr)
				}
				var want []string
				if tt.wantRemoved {
					want = []string{"full-id"}
				}
				if !slices.Equal(daemon.removed, want) {
					t.Errorf("removed = %q, want %q", daemon.removed, want)
				}
				if elapsed := time.Since(start); elapsed != tt.wantElapsed {
					t.Errorf("elapsed = %v, want %v", elapsed, tt.wantElapsed)
				}
			})
		})
	}
}
