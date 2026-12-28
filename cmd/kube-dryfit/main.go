// Command kube-dryfit은 배포 전에 앱의 준비 시간을 잰다.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/yang482/kube-dryfit/internal/docker"
	"github.com/yang482/kube-dryfit/internal/measure"
)

const (
	exitOK          = 0
	exitError       = 1
	exitUsage       = 2
	exitNotReady    = 3
	exitInterrupted = 130

	defaultMaxWait = 120 * time.Second

	usage = "usage: kube-dryfit measure --image IMAGE --port PORT --path PATH [--max-wait DURATION]"
)

func main() {
	os.Exit(run())
}

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return execute(ctx, os.Args[1:], docker.New(), os.Stdout, os.Stderr)
}

func execute(ctx context.Context, args []string, runtime measure.Runtime, stdout, stderr io.Writer) int {
	cfg, err := parseArgs(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(stdout, usage)
		return exitOK
	}
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n%s\n", err, usage)
		return exitUsage
	}

	fmt.Fprintln(stderr, "warning: starting the app can change data; use test databases and message queues only")
	fmt.Fprintf(stderr, "measuring %s (max wait %s)\n", cfg.Image, cfg.MaxWait)

	result, err := measure.Startup(ctx, runtime, cfg)
	printResult(stdout, result)
	if result.ClockSuspect() {
		fmt.Fprintln(stderr, "warning: container and host clocks may differ; check time synchronization and measure again")
	}
	code := exitCode(ctx, result, err)
	switch {
	case code == exitInterrupted:
		fmt.Fprintln(stderr, "interrupted; no measurement container was left behind")
	case err != nil:
		fmt.Fprintf(stderr, "error: %v\n", err)
	}
	return code
}

// exitCode는 정리 실패를 중단 신호와 앱 준비 실패보다 먼저 확인한다.
func exitCode(ctx context.Context, result measure.StartupResult, err error) int {
	var cleanupErr *measure.CleanupError
	switch {
	case errors.As(err, &cleanupErr):
		return exitError
	case ctx.Err() != nil:
		return exitInterrupted
	case err != nil:
		return exitError
	case result.Outcome != measure.Ready:
		return exitNotReady
	default:
		return exitOK
	}
}

func parseArgs(args []string) (measure.Config, error) {
	if len(args) == 0 {
		return measure.Config{}, errors.New("command is required")
	}
	switch args[0] {
	case "measure":
	case "help", "-h", "-help", "--help":
		return measure.Config{}, flag.ErrHelp
	default:
		return measure.Config{}, fmt.Errorf("unknown command %q", args[0])
	}

	var cfg measure.Config
	flags := flag.NewFlagSet("measure", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // 오류와 사용법은 호출한 쪽에서 한 번만 출력한다.
	flags.StringVar(&cfg.Image, "image", "", "")
	flags.IntVar(&cfg.Port, "port", 0, "")
	flags.StringVar(&cfg.Path, "path", "", "")
	flags.DurationVar(&cfg.MaxWait, "max-wait", defaultMaxWait, "")
	if err := flags.Parse(args[1:]); err != nil {
		return measure.Config{}, err
	}

	switch {
	case flags.NArg() > 0:
		return measure.Config{}, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	case cfg.Image == "":
		return measure.Config{}, errors.New("--image is required")
	case strings.HasPrefix(cfg.Image, "-"):
		// docker가 이미지 이름을 옵션으로 해석하지 않게 한다.
		return measure.Config{}, errors.New("--image must not start with -")
	case cfg.Port < 1 || cfg.Port > 65535:
		return measure.Config{}, errors.New("--port is required and must be between 1 and 65535")
	case !strings.HasPrefix(cfg.Path, "/"):
		return measure.Config{}, errors.New("--path is required and must start with /")
	case cfg.MaxWait <= 0:
		return measure.Config{}, errors.New("--max-wait must be positive")
	}
	if _, err := url.ParseRequestURI(cfg.Path); err != nil {
		return measure.Config{}, fmt.Errorf("invalid --path: %w", err)
	}
	return cfg, nil
}

func printResult(w io.Writer, result measure.StartupResult) {
	switch result.Outcome {
	case measure.Ready:
		fmt.Fprintf(w, "ready after %s (HTTP %d)\n", seconds(result.ReadyAfter), result.LastStatus)
		fmt.Fprintf(w, "host elapsed %s, including the start request\n", seconds(result.HostElapsed))
	case measure.Exited:
		fmt.Fprintf(w, "app exited before becoming ready (exit code %d)\n", result.ExitCode)
		printLastProbe(w, result)
	case measure.TimedOut:
		fmt.Fprintln(w, "app did not become ready within the maximum wait")
		printLastProbe(w, result)
	}
}

func printLastProbe(w io.Writer, result measure.StartupResult) {
	switch {
	case result.LastError != nil:
		fmt.Fprintf(w, "last HTTP error: %v\n", result.LastError)
	case result.LastStatus != 0:
		fmt.Fprintf(w, "last HTTP status: %d\n", result.LastStatus)
	}
	fmt.Fprintln(w, "check the port, path, and dependent services")
}

func seconds(d time.Duration) string {
	return fmt.Sprintf("%.2fs", d.Seconds())
}
