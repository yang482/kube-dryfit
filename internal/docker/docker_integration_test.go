//go:build integration

package docker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yang482/kube-dryfit/internal/measure"
)

const integrationTimeout = 60 * time.Second

// buildSample은 샘플 앱에 환경 변수를 넣은 테스트용 이미지를 만들고, 끝나면 만든 태그만 지운다.
// golang 이미지가 로컬에 없으면 docker build가 내려받는다.
func buildSample(t *testing.T, env string) string {
	t.Helper()
	source := filepath.Join("..", "..", "testdata", "sample-app")
	dockerfile, err := os.ReadFile(filepath.Join(source, "Dockerfile"))
	if err != nil {
		t.Fatalf("read Dockerfile: %v", err)
	}

	image := fmt.Sprintf("kube-dryfit-test:%d", time.Now().UnixNano())
	path := filepath.Join(t.TempDir(), "Dockerfile")
	if err := os.WriteFile(path, []byte(string(dockerfile)+"\nENV "+env+"\n"), 0o600); err != nil {
		t.Fatalf("write Dockerfile: %v", err)
	}
	if output, err := exec.Command("docker", "build", "--tag", image, "--file", path, source).CombinedOutput(); err != nil {
		t.Fatalf("build sample image: %v\n%s", err, output)
	}
	t.Cleanup(func() {
		if output, err := exec.Command("docker", "image", "rm", image).CombinedOutput(); err != nil {
			t.Errorf("remove sample image: %v\n%s", err, output)
		}
	})
	return image
}

// recorder는 정리 여부를 확인할 수 있도록 회차 정보를 기록한다.
type recorder struct {
	*Client
	run     measure.Run
	started func()
}

func (r *recorder) Create(ctx context.Context, spec measure.Spec) (string, error) {
	r.run = spec.Run
	return r.Client.Create(ctx, spec)
}

func (r *recorder) Start(ctx context.Context, id string) error {
	err := r.Client.Start(ctx, id)
	if err == nil && r.started != nil {
		r.started()
	}
	return err
}

func (r *recorder) assertRemoved(t *testing.T) {
	t.Helper()
	output, err := r.Client.run(context.Background(), "container", "ls", "--all", "--quiet",
		"--filter", "label="+labelRunID+"="+r.run.ID)
	if err != nil {
		t.Fatalf("list containers: %v", err)
	}
	if output != "" {
		t.Errorf("container %s was not removed", r.run.Name)
	}
}

func TestIntegrationStartup(t *testing.T) {
	const delay = time.Second
	tests := []struct {
		name    string
		env     string
		maxWait time.Duration
		check   func(*testing.T, measure.StartupResult)
	}{
		{
			name: "ready", env: "SAMPLE_START_DELAY=1s", maxWait: 30 * time.Second,
			check: func(t *testing.T, result measure.StartupResult) {
				if result.Outcome != measure.Ready || result.HostElapsed < delay {
					t.Errorf("result = %+v, want ready after at least %v", result, delay)
				}
			},
		},
		{
			name: "exited", env: "SAMPLE_MODE=exit SAMPLE_START_DELAY=1s", maxWait: 30 * time.Second,
			check: func(t *testing.T, result measure.StartupResult) {
				if result.Outcome != measure.Exited || result.ExitCode != 1 {
					t.Errorf("result = %+v, want exit code 1", result)
				}
			},
		},
		{
			name: "timed out", env: "SAMPLE_MODE=unready", maxWait: 3 * time.Second,
			check: func(t *testing.T, result measure.StartupResult) {
				if result.Outcome != measure.TimedOut || result.LastStatus != 503 {
					t.Errorf("result = %+v, want timeout with status 503", result)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			image := buildSample(t, tt.env)
			ctx, cancel := context.WithTimeout(t.Context(), integrationTimeout)
			defer cancel()
			runtime := &recorder{Client: New()}

			result, err := measure.Startup(ctx, runtime, measure.Config{
				Image: image, Port: 8080, Path: "/ready", MaxWait: tt.maxWait,
			})
			if err != nil {
				t.Fatalf("Startup() error = %v", err)
			}
			tt.check(t, result)
			runtime.assertRemoved(t)
		})
	}
}

func TestIntegrationInterruptRemovesContainer(t *testing.T) {
	image := buildSample(t, "SAMPLE_MODE=unready")
	ctx, cancel := context.WithTimeout(t.Context(), integrationTimeout)
	defer cancel()
	runtime := &recorder{Client: New(), started: cancel}

	_, err := measure.Startup(ctx, runtime, measure.Config{
		Image: image, Port: 8080, Path: "/ready", MaxWait: 30 * time.Second,
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Startup() error = %v, want %v", err, context.Canceled)
	}
	runtime.assertRemoved(t)
}

func TestIntegrationNameConflictKeepsOtherContainer(t *testing.T) {
	image := buildSample(t, "SAMPLE_MODE=ready")
	ctx, cancel := context.WithTimeout(t.Context(), integrationTimeout)
	defer cancel()
	client := New()
	id := fmt.Sprintf("conflict-%d", time.Now().UnixNano())
	run := measure.Run{ID: id, Name: "kube-dryfit-" + id}

	other, err := client.run(ctx, "create", "--pull", "never", "--name", run.Name, image)
	if err != nil {
		t.Fatalf("create other container: %v", err)
	}
	t.Cleanup(func() {
		if _, err := client.run(context.Background(), "rm", "-f", "-v", other); err != nil {
			t.Errorf("remove other container: %v", err)
		}
	})

	_, err = client.Create(ctx, measure.Spec{Run: run, Image: image, Port: 8080})
	if err == nil || errors.Is(err, measure.ErrCreateUncertain) || !strings.Contains(err.Error(), run.Name) {
		t.Errorf("Create() error = %v, want a name conflict", err)
	}
	if err := client.Remove(ctx, run, false); err != nil {
		t.Errorf("Remove() error = %v", err)
	}
	if _, err := client.run(ctx, "container", "inspect", "--format", "{{.Id}}", other); err != nil {
		t.Errorf("other container was removed: %v", err)
	}
}
