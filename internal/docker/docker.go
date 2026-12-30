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
	labelRunID   = measure.LabelRunID

	loopback = "127.0.0.1"

	// commandTimeout은 wait를 제외한 docker 명령 하나의 기한이다.
	commandTimeout = 30 * time.Second
	// 취소된 명령의 출력이 닫히기를 기다리는 시간이다.
	commandWaitDelay = time.Second
	removeInterval   = 250 * time.Millisecond

	// stopGraceSeconds는 앱이 종료 신호를 처리하도록 기다리는 시간이다.
	stopGraceSeconds = "10"

	// 전체 조회 결과에는 환경 변수 값이 있으므로 필요한 필드만 받는다.
	inspectFormat = `{"id":{{json .Id}},"name":{{json .Name}},"labels":{{json .Config.Labels}},` +
		`"state":{"running":{{json .State.Running}},"exitCode":{{json .State.ExitCode}},"oomKilled":{{json .State.OOMKilled}},"startedAt":{{json .State.StartedAt}}},` +
		`"limits":{"nanoCpu":{{json .HostConfig.NanoCpus}},"memory":{{json .HostConfig.Memory}},"memorySwap":{{json .HostConfig.MemorySwap}}},` +
		`"ports":{{json .NetworkSettings.Ports}}}`
)

// Client는 docker 명령을 실행하는 measure.Runtime 구현이다.
// host와 showStderr는 Check에서만 바뀌고 정리가 끝날 때까지 유지된다.
type Client struct {
	// run은 host의 데몬에 docker 명령을 실행한다. host가 비어 있으면 docker가 연결 대상을 고른다.
	run func(ctx context.Context, host string, args ...string) (string, error)
	// host는 Check에서 확인한 연결 주소다. 도중에 docker 설정이 바뀌어도 같은 데몬에서 생성하고 정리한다.
	host string
	// showStderr가 거짓이면 docker의 오류 원문을 숨긴다.
	// 원문에 환경 변수 파일의 내용이 섞일 수 있으므로 그 파일을 쓰지 않는 것을 확인했을 때만 참이다.
	showStderr bool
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
	// notStarted는 docker 프로세스를 시작하지도 못했음을 뜻한다.
	notStarted bool
	// hidden이면 stderr 대신 reason만 표시한다.
	hidden bool
	// reason은 미리 정해 둔 문구이며 docker의 출력을 담지 않는다. 원인을 모르면 비어 있다.
	reason string
	err    error
}

func (e *commandError) Error() string {
	if e.hidden && e.stderr != "" {
		reason := e.reason
		if reason == "" {
			reason = "docker output is hidden because --env-file is used"
		}
		return fmt.Sprintf("docker %s: %v: %s", e.command, e.err, reason)
	}
	if e.stderr == "" {
		return fmt.Sprintf("docker %s: %v", e.command, e.err)
	}
	return fmt.Sprintf("docker %s: %v: %s", e.command, e.err, e.stderr)
}

func (e *commandError) Unwrap() error { return e.err }

func runDocker(ctx context.Context, host string, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmdArgs := args
	if host != "" {
		cmdArgs = append([]string{"--host", host}, args...)
	}
	cmd := exec.CommandContext(ctx, "docker", cmdArgs...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = commandWaitDelay

	if err := cmd.Start(); err != nil {
		return "", &commandError{command: args[0], notStarted: true, err: err}
	}
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return "", &commandError{command: args[0], stderr: strings.TrimSpace(stderr.String()), err: err}
	}
	return strings.TrimSpace(stdout.String()), nil
}

// execute는 docker 명령을 실행하고, 필요하면 오류에서 docker의 출력을 숨긴다.
func (c *Client) execute(ctx context.Context, args ...string) (string, error) {
	output, err := c.run(ctx, c.host, args...)
	var commandErr *commandError
	if !c.showStderr && errors.As(err, &commandErr) {
		commandErr.hidden = true
	}
	return output, err
}

// command는 docker 명령을 기한 안에 실행한다. ctx의 취소와 더 짧은 기한도 따른다.
func (c *Client) command(ctx context.Context, args ...string) (string, error) {
	commandCtx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()

	output, err := c.execute(commandCtx, args...)
	if err != nil && ctx.Err() == nil && commandCtx.Err() != nil {
		return "", fmt.Errorf("no response within %s: %w", commandTimeout, err)
	}
	return output, err
}

// Check는 로컬 데몬에 연결되는지 확인하고 로컬 이미지와 네트워크, 데몬의 환경을 조회한다.
// 이미지를 내려받거나 네트워크를 만들지 않는다.
func (c *Client) Check(ctx context.Context, cfg measure.Config) (measure.Target, error) {
	// 사전 확인은 환경 변수 파일을 읽지 않으므로 원문을 보여줄 수 있다.
	c.host, c.showStderr = "", true
	defer func() { c.showStderr = cfg.EnvFile == "" }()

	if err := c.checkEndpoint(ctx); err != nil {
		return measure.Target{}, err
	}
	var server struct {
		Version string `json:"version"`
		OS      string `json:"os"`
		Arch    string `json:"arch"`
	}
	if err := c.query(ctx, &server, "version",
		"--format", `{"version":{{json .Server.Version}},"os":{{json .Server.Os}},"arch":{{json .Server.Arch}}}`); err != nil {
		return measure.Target{}, fmt.Errorf("connect to docker daemon: %w", err)
	}
	var host struct {
		CPUs   int   `json:"cpus"`
		Memory int64 `json:"memory"`
	}
	// 표시용 정보이므로 조회하지 못해도 측정은 계속한다.
	hostErr := c.query(ctx, &host, "info", "--format", `{"cpus":{{json .NCPU}},"memory":{{json .MemTotal}}}`)
	if ctx.Err() != nil {
		return measure.Target{}, ctx.Err()
	}
	if hostErr == nil && (host.CPUs < 1 || host.Memory < 1) {
		hostErr = errors.New("docker returned no cpu count or memory")
	}
	var image struct {
		ID   string `json:"id"`
		OS   string `json:"os"`
		Arch string `json:"arch"`
	}
	if err := c.query(ctx, &image, "image", "inspect",
		"--format", `{"id":{{json .Id}},"os":{{json .Os}},"arch":{{json .Architecture}}}`, cfg.Image); err != nil {
		return measure.Target{}, fmt.Errorf("find local image %q: %w", cfg.Image, err)
	}
	if image.ID == "" {
		return measure.Target{}, fmt.Errorf("find local image %q: docker returned no image id", cfg.Image)
	}
	if image.OS != "linux" {
		return measure.Target{}, fmt.Errorf("image %q is for %q; only linux container images are supported", cfg.Image, image.OS)
	}

	target := measure.Target{
		ImageID:       image.ID,
		ImagePlatform: image.OS + "/" + image.Arch,
		Runtime:       "Docker " + server.Version,
		HostPlatform:  server.OS + "/" + server.Arch,
		HostCPUs:      host.CPUs,
		HostMemory:    host.Memory,
		HostError:     hostErr,
	}
	if cfg.Network != "" {
		id, err := c.findNetwork(ctx, cfg.Network)
		if err != nil {
			return measure.Target{}, fmt.Errorf("find network %q: %w", cfg.Network, err)
		}
		target.NetworkID = id
	}
	return target, nil
}

// query는 JSON을 출력하는 docker 명령의 결과를 result에 담는다.
func (c *Client) query(ctx context.Context, result any, args ...string) error {
	output, err := c.command(ctx, args...)
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(output), result); err != nil {
		return fmt.Errorf("parse docker %s output: %w", args[0], err)
	}
	return nil
}

// findNetwork는 루프백 포트를 연결할 수 있는 네트워크인지 확인하고 ID를 반환한다.
func (c *Client) findNetwork(ctx context.Context, name string) (string, error) {
	var network struct {
		ID       string `json:"id"`
		Driver   string `json:"driver"`
		Internal bool   `json:"internal"`
	}
	if err := c.query(ctx, &network, "network", "inspect",
		"--format", `{"id":{{json .Id}},"driver":{{json .Driver}},"internal":{{json .Internal}}}`, name); err != nil {
		return "", err
	}
	switch {
	case network.ID == "":
		return "", errors.New("docker returned no network id")
	case network.Driver != "bridge":
		return "", fmt.Errorf("driver %q is not supported: use a bridge network", network.Driver)
	case network.Internal:
		return "", errors.New("internal networks are not supported: docker does not publish their ports")
	}
	return network.ID, nil
}

// checkEndpoint는 로컬 소켓이나 파이프로 연결하는지 확인한다.
// 원격 데몬이면 앱은 다른 장비에서 실행되고 HTTP 요청은 이 장비로 가기 때문이다.
// 환경 변수와 컨텍스트의 우선순위는 docker 명령에 맡기고, 확인한 주소를 이후 명령에 고정한다.
func (c *Client) checkEndpoint(ctx context.Context) error {
	host, err := c.command(ctx, "context", "inspect", "--format", "{{.Endpoints.docker.Host}}")
	if err != nil {
		return fmt.Errorf("find docker endpoint: %w", err)
	}
	if !localEndpoint(host) {
		// 주소에 사용자 이름 등이 있을 수 있으므로 연결 방식만 알린다.
		scheme, _, found := strings.Cut(host, "://")
		if !found {
			scheme = "unknown"
		}
		return fmt.Errorf("docker endpoint type %q is not supported: use a local unix socket or named pipe", scheme)
	}
	c.host = host
	return nil
}

func localEndpoint(host string) bool {
	for _, prefix := range []string{"unix:///", "npipe:////./pipe/"} {
		if path, found := strings.CutPrefix(host, prefix); found {
			return path != ""
		}
	}
	return false
}

// Create는 컨테이너 포트를 호스트의 루프백 임시 포트에 연결해 컨테이너를 만든다.
func (c *Client) Create(ctx context.Context, spec measure.Spec) (string, error) {
	args := []string{"create",
		"--pull", "never",
		"--name", spec.Run.Name,
		"--label", labelManaged + "=true",
		"--label", labelRunID + "=" + spec.Run.ID,
		"--publish", loopback + "::" + strconv.Itoa(spec.Port),
	}
	args = append(args, limitArgs(spec.Limits)...)
	if spec.Network != "" {
		args = append(args, "--network", spec.Network)
	}
	if spec.EnvFile != "" {
		args = append(args, "--env-file", spec.EnvFile)
	}
	id, err := c.command(ctx, append(args, spec.Image)...)
	if err != nil {
		if createRejected(err, spec.Run.Name) {
			return "", err
		}
		return "", fmt.Errorf("%w: %w", measure.ErrCreateUncertain, err)
	}
	if id == "" {
		return "", fmt.Errorf("%w: docker returned no container id", measure.ErrCreateUncertain)
	}
	return id, nil
}

// limitArgs는 제한이 없는 항목의 옵션을 생략한다.
func limitArgs(limits measure.Limits) []string {
	var args []string
	if milli := limits.MilliCPU.Value; milli > 0 {
		args = append(args, "--cpus", fmt.Sprintf("%d.%03d", milli/1000, milli%1000))
	}
	if bytes := limits.MemoryBytes.Value; bytes > 0 {
		// 합산 한도를 메모리 제한과 같게 둬 스왑을 쓰지 않게 한다.
		value := strconv.FormatInt(bytes, 10) + "b"
		args = append(args, "--memory", value, "--memory-swap", value)
	}
	return args
}

// createRejected는 컨테이너가 만들어지지 않았다는 근거가 분명한지 확인한다.
// 아는 문구가 아니면 거짓이므로, docker의 문구가 바뀌면 생성 여부를 더 오래 확인하게 된다.
func createRejected(err error, name string) bool {
	var commandErr *commandError
	if !errors.As(err, &commandErr) {
		return false
	}
	if commandErr.notStarted {
		return true
	}
	commandErr.reason = rejectionReason(commandErr.stderr, name)
	return commandErr.reason != ""
}

// rejectionReason은 docker의 출력 대신 표시할 문구를 고른다. 모르는 오류면 비어 있다.
func rejectionReason(stderr, name string) string {
	stderr = strings.ToLower(stderr) // docker 버전에 따라 첫 글자의 대소문자가 다르다.
	const daemon = "error response from daemon: "
	// docker 명령은 생성 요청을 보내기 전에 환경 변수 파일을 읽는다. 문구는 docker 버전마다 다르다.
	for _, prefix := range []string{
		"--env-file: ",                  // 29
		"invalid env file (",            // 27, 28
		"poorly formatted environment:", // 26 이하
		"env file ",                     // 26 이하, 잘못된 UTF-8
		"open ",                         // 28 이하, 파일을 열 수 없음
	} {
		if strings.HasPrefix(strings.TrimPrefix(stderr, "docker: "), prefix) {
			return "the env file could not be read or has an invalid format"
		}
	}
	switch {
	case strings.Contains(stderr, daemon+`conflict. the container name "/`+name+`" is already in use`):
		return "the container name is already in use"
	case strings.Contains(stderr, daemon+"no such image: "):
		return "the image no longer exists"
	case strings.Contains(stderr, daemon+"range of cpus is from "):
		return "the cpu limit is out of the range this machine supports"
	case strings.Contains(stderr, daemon+"minimum memory limit allowed is "):
		return "the memory limit is too low"
	default:
		return ""
	}
}

// Start는 컨테이너를 시작한다.
func (c *Client) Start(ctx context.Context, id string) error {
	_, err := c.command(ctx, "start", id)
	return err
}

type container struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels"`
	State  struct {
		Running   bool      `json:"running"`
		ExitCode  int       `json:"exitCode"`
		OOMKilled bool      `json:"oomKilled"`
		StartedAt time.Time `json:"startedAt"`
	} `json:"state"`
	Limits struct {
		NanoCPU    int64 `json:"nanoCpu"`
		Memory     int64 `json:"memory"`
		MemorySwap int64 `json:"memorySwap"`
	} `json:"limits"`
	Ports map[string][]struct {
		HostPort string `json:"HostPort"`
	} `json:"ports"`
}

func (c *Client) inspect(ctx context.Context, id string) (container, error) {
	output, err := c.command(ctx, "container", "inspect", "--format", inspectFormat, id)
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
		OOMKilled: found.State.OOMKilled,
		StartedAt: found.State.StartedAt,
		Limits: measure.AppliedLimits{
			NanoCPU:         found.Limits.NanoCPU,
			MemoryBytes:     found.Limits.Memory,
			MemorySwapBytes: found.Limits.MemorySwap,
		},
	}
	if bindings := found.Ports[strconv.Itoa(port)+"/tcp"]; len(bindings) > 0 {
		state.Address = net.JoinHostPort(loopback, bindings[0].HostPort)
	}
	return state, nil
}

// Wait는 컨테이너가 종료될 때까지 기다려 종료 코드를 반환한다.
// 앱이 실행되는 동안 계속 기다려야 하므로 명령 기한 없이 ctx만 따른다.
func (c *Client) Wait(ctx context.Context, id string) (int, error) {
	output, err := c.execute(ctx, "wait", id)
	if err != nil {
		return 0, err
	}
	code, err := strconv.Atoi(output)
	if err != nil {
		return 0, fmt.Errorf("parse exit code: %w", err)
	}
	return code, nil
}

// errRenamed는 이 회차의 라벨이 있는 컨테이너의 이름이 달라 지우지 않았음을 뜻한다.
var errRenamed = errors.New("container was renamed and not removed")

// Remove는 이름과 두 라벨이 모두 일치하는 컨테이너와 익명 볼륨을 지운다.
// 라벨만 일치하면 지우지 않고 바로 오류를 반환한다. 그 밖의 이유로 실패하면 ctx의 기한까지 다시 시도한다. uncertain이면 컨테이너를 찾지 못해도 기한까지 확인하고,
// 끝내 찾지 못하면 뒤늦게 만들어질 가능성이 있으므로 오류를 반환한다.
func (c *Client) Remove(ctx context.Context, run measure.Run, uncertain bool) error {
	for {
		removed, err := c.removeOwned(ctx, run)
		if err == nil && (removed || !uncertain) {
			return nil
		}
		if errors.Is(err, errRenamed) {
			return err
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
	found, ok, err := c.findOwned(ctx, run)
	if err != nil || !ok {
		return false, err
	}
	if _, err := c.command(ctx, "rm", "-f", "-v", found.ID); err != nil {
		return false, err
	}
	return true, nil
}

// Preserve는 이름과 두 라벨이 모두 일치하는 컨테이너를 중지하고, 중지된 것을 확인한 뒤 ID를 반환한다.
// 이미 종료됐으면 그대로 둔다. 실패하면 ctx의 기한까지 다시 시도하고 컨테이너를 지우지 않는다.
func (c *Client) Preserve(ctx context.Context, run measure.Run) (string, error) {
	for {
		found, ok, err := c.findOwned(ctx, run)
		switch {
		case errors.Is(err, errRenamed):
			return "", err
		case err == nil && !ok:
			return "", errors.New("container to keep was not found")
		case err == nil && !found.State.Running:
			return found.ID, nil
		case err == nil:
			if _, err = c.command(ctx, "stop", "-t", stopGraceSeconds, found.ID); err != nil {
				err = fmt.Errorf("stop container %s: %w", found.ID, err)
			} else {
				err = fmt.Errorf("container %s is still running", found.ID)
			}
		}

		select {
		case <-ctx.Done():
			return "", fmt.Errorf("container was not removed and may still be running: %w", err)
		case <-time.After(removeInterval):
		}
	}
}

// findOwned는 이 회차의 컨테이너를 찾는다. 라벨만 일치하면 errRenamed를 반환한다.
func (c *Client) findOwned(ctx context.Context, run measure.Run) (container, bool, error) {
	output, err := c.command(ctx, "container", "ls", "--all", "--no-trunc", "--quiet",
		"--filter", "label="+labelManaged+"=true",
		"--filter", "label="+labelRunID+"="+run.ID,
	)
	if err != nil {
		return container{}, false, err
	}

	for _, id := range strings.Fields(output) {
		found, err := c.inspect(ctx, id)
		if err != nil {
			return container{}, false, err
		}
		// 라벨은 생성 후 바뀌지 않으므로 다르면 다른 회차의 컨테이너다.
		if found.Labels[labelManaged] != "true" || found.Labels[labelRunID] != run.ID {
			continue
		}
		if strings.TrimPrefix(found.Name, "/") != run.Name {
			return container{}, false, fmt.Errorf("%w: id %s", errRenamed, found.ID)
		}
		return found, true, nil
	}
	return container{}, false, nil
}
