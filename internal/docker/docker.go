// Package docker는 Docker CLI로 측정용 컨테이너를 만들고 정리한다.
package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/yang482/kube-dryfit/internal/measure"
)

const (
	labelManaged = "io.kube-dryfit.managed"
	labelRunID   = "io.kube-dryfit.run-id"

	loopback = "127.0.0.1"

	// 취소된 명령의 출력이 닫히기를 기다리는 시간이다.
	commandWaitDelay = time.Second
	removeInterval   = 250 * time.Millisecond

	// 전체 조회 결과에는 환경 변수 값이 있으므로 필요한 필드만 받는다.
	inspectFormat = `{"id":{{json .Id}},"name":{{json .Name}},"labels":{{json .Config.Labels}},` +
		`"state":{"running":{{json .State.Running}},"exitCode":{{json .State.ExitCode}},"startedAt":{{json .State.StartedAt}}},` +
		`"ports":{{json .NetworkSettings.Ports}}}`
)

// Client는 docker 명령을 실행하는 measure.Runtime 구현이다.
type Client struct {
	run func(ctx context.Context, args ...string) (string, error)
}

var _ measure.Runtime = (*Client)(nil)

// New는 PATH에 있는 docker 명령을 쓰는 Client를 만든다.
func New() *Client {
	return &Client{run: runDocker}
}

// commandError는 docker가 0이 아닌 코드로 끝났거나 실행되지 못했음을 뜻한다.
type commandError struct {
	command string
	stderr  string
	err     error
}

func (e *commandError) Error() string {
	if e.stderr == "" {
		return fmt.Sprintf("docker %s: %v", e.command, e.err)
	}
	return fmt.Sprintf("docker %s: %v: %s", e.command, e.err, e.stderr)
}

func (e *commandError) Unwrap() error { return e.err }

func runDocker(ctx context.Context, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = commandWaitDelay

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return "", &commandError{command: args[0], stderr: strings.TrimSpace(stderr.String()), err: err}
	}
	return strings.TrimSpace(stdout.String()), nil
}

// Check는 데몬에 연결되고 이미지가 로컬에 있는지 확인한다. 이미지를 내려받지 않는다.
func (c *Client) Check(ctx context.Context, image string) error {
	if _, err := c.run(ctx, "version", "--format", "{{.Server.Version}}"); err != nil {
		return fmt.Errorf("connect to docker daemon: %w", err)
	}
	if _, err := c.run(ctx, "image", "inspect", "--format", "{{.Id}}", image); err != nil {
		return fmt.Errorf("find local image %q: %w", image, err)
	}
	return nil
}

// Create는 컨테이너 포트를 호스트의 루프백 임시 포트에 연결해 컨테이너를 만든다.
func (c *Client) Create(ctx context.Context, spec measure.Spec) (string, error) {
	id, err := c.run(ctx, "create",
		"--pull", "never",
		"--name", spec.Run.Name,
		"--label", labelManaged+"=true",
		"--label", labelRunID+"="+spec.Run.ID,
		"--publish", loopback+"::"+strconv.Itoa(spec.Port),
		spec.Image,
	)
	if err != nil {
		if ctx.Err() != nil || interrupted(err) {
			return "", fmt.Errorf("%w: %w", measure.ErrCreateUncertain, err)
		}
		return "", err
	}
	if id == "" {
		return "", fmt.Errorf("%w: docker returned no container id", measure.ErrCreateUncertain)
	}
	return id, nil
}

// interrupted는 docker 명령이 신호로 끝났는지 확인한다.
// 터미널의 Ctrl+C는 docker 명령에도 전달돼 ctx가 취소되기 전에 명령이 먼저 끝날 수 있다.
func interrupted(err error) bool {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return false
	}
	code := exitErr.ExitCode()
	return code == -1 || code == 130 || code == 143
}

// Start는 컨테이너를 시작한다.
func (c *Client) Start(ctx context.Context, id string) error {
	_, err := c.run(ctx, "start", id)
	return err
}

type container struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels"`
	State  struct {
		Running   bool      `json:"running"`
		ExitCode  int       `json:"exitCode"`
		StartedAt time.Time `json:"startedAt"`
	} `json:"state"`
	Ports map[string][]struct {
		HostPort string `json:"HostPort"`
	} `json:"ports"`
}

func (c *Client) inspect(ctx context.Context, id string) (container, error) {
	output, err := c.run(ctx, "container", "inspect", "--format", inspectFormat, id)
	if err != nil {
		return container{}, err
	}
	var found container
	if err := json.Unmarshal([]byte(output), &found); err != nil {
		return container{}, fmt.Errorf("parse container state: %w", err)
	}
	return found, nil
}

// Inspect는 실행 상태와 시작 시각, 컨테이너 포트에 연결된 호스트 주소를 조회한다.
func (c *Client) Inspect(ctx context.Context, id string, port int) (measure.State, error) {
	found, err := c.inspect(ctx, id)
	if err != nil {
		return measure.State{}, err
	}
	state := measure.State{
		Running:   found.State.Running,
		ExitCode:  found.State.ExitCode,
		StartedAt: found.State.StartedAt,
	}
	if bindings := found.Ports[strconv.Itoa(port)+"/tcp"]; len(bindings) > 0 {
		state.Address = net.JoinHostPort(loopback, bindings[0].HostPort)
	}
	return state, nil
}

// Wait는 컨테이너가 종료될 때까지 기다려 종료 코드를 반환한다.
func (c *Client) Wait(ctx context.Context, id string) (int, error) {
	output, err := c.run(ctx, "wait", id)
	if err != nil {
		return 0, err
	}
	code, err := strconv.Atoi(output)
	if err != nil {
		return 0, fmt.Errorf("parse exit code: %w", err)
	}
	return code, nil
}

// Remove는 이름과 두 라벨이 모두 일치하는 컨테이너와 익명 볼륨을 지운다.
// 실패하면 ctx의 기한까지 다시 시도한다. uncertain이면 컨테이너를 찾지 못해도 기한까지 확인하고,
// 끝내 찾지 못하면 뒤늦게 만들어질 가능성이 있으므로 오류를 반환한다.
func (c *Client) Remove(ctx context.Context, run measure.Run, uncertain bool) error {
	for {
		removed, err := c.removeOwned(ctx, run)
		if err == nil && (removed || !uncertain) {
			return nil
		}
		if err == nil {
			err = measure.ErrCreateUncertain
		}

		select {
		case <-ctx.Done():
			return err
		case <-time.After(removeInterval):
		}
	}
}

func (c *Client) removeOwned(ctx context.Context, run measure.Run) (bool, error) {
	output, err := c.run(ctx, "container", "ls", "--all", "--no-trunc", "--quiet",
		"--filter", "label="+labelManaged+"=true",
		"--filter", "label="+labelRunID+"="+run.ID,
	)
	if err != nil {
		return false, err
	}

	removed := false
	for _, id := range strings.Fields(output) {
		found, err := c.inspect(ctx, id)
		if err != nil {
			return removed, err
		}
		if !owned(found, run) {
			continue
		}
		if _, err := c.run(ctx, "rm", "-f", "-v", found.ID); err != nil {
			return removed, err
		}
		removed = true
	}
	return removed, nil
}

func owned(found container, run measure.Run) bool {
	return found.ID != "" &&
		strings.TrimPrefix(found.Name, "/") == run.Name &&
		found.Labels[labelManaged] == "true" &&
		found.Labels[labelRunID] == run.ID
}
