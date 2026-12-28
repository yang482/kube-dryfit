// Package cli는 명령과 옵션을 해석해 측정하고, 결과를 출력하고, 종료 코드를 정한다.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/yang482/kube-dryfit/internal/measure"
	"github.com/yang482/kube-dryfit/internal/recommend"
)

const (
	exitOK          = 0
	exitError       = 1
	exitUsage       = 2
	exitNotReady    = 3
	exitInterrupted = 130

	defaultRuns    = 3
	maxRuns        = 100
	defaultMaxWait = 120 * time.Second

	usage = "usage: kube-dryfit measure --image IMAGE --port PORT --path PATH\n" +
		"       [--cpu LIMIT|none] [--memory LIMIT|none] [--network NAME] [--env-file FILE]\n" +
		"       [--runs N] [--max-wait DURATION] [--keep-failed]"
)

type options struct {
	config measure.Config
	runs   int
}

// Run은 명령을 실행하고 종료 코드를 반환한다.
func Run(ctx context.Context, args []string, runtime measure.Runtime, stdout, stderr io.Writer) int {
	opts, err := parseArgs(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(stdout, usage)
		return exitOK
	}
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n%s\n", err, usage)
		return exitUsage
	}

	fmt.Fprintln(stderr, "warning: starting the app can change data; use test databases and message queues only")
	if opts.config.KeepFailed {
		fmt.Fprintln(stderr, "warning: a container kept by --keep-failed can contain environment variables and logs")
	}
	fmt.Fprintf(stderr, "measuring %s (runs %d, max wait %s per run)\n", opts.config.Image, opts.runs, opts.config.MaxWait)

	report, err := measure.Repeat(ctx, runtime, opts.config, opts.runs, func(number int, result measure.StartupResult) {
		fmt.Fprintf(stdout, "run %d/%d: %s\n", number, opts.runs, describe(result))
		if result.ClockSuspect() {
			fmt.Fprintf(stderr, "warning: run %d: container and host clocks may differ; not used in statistics\n", number)
		}
		if result.CPUUnconfirmed {
			fmt.Fprintf(stderr, "warning: run %d: docker settings do not match the requested cpu limit; not used in statistics\n", number)
		}
		if result.MemoryUnconfirmed {
			fmt.Fprintf(stderr, "warning: run %d: docker settings do not match the requested memory limit without swap; not used in statistics\n", number)
		}
	})
	printSummary(stdout, report)

	probe, reasons := recommend.Startup(report)
	code := exitCode(ctx, report, len(reasons) > 0, err)
	// 도구 오류나 중단으로 측정을 마치지 못했으면 추천 여부를 판단하지 않는다.
	if code == exitOK || code == exitNotReady {
		printRecommendation(stdout, probe, reasons)
	}

	if id := report.KeptID(); id != "" {
		fmt.Fprintf(stderr, "kept stopped container %s\n  view logs: docker logs %s\n  remove:    docker rm -v %s\n", id, id, id)
	}

	switch {
	case code == exitInterrupted:
		fmt.Fprintln(stderr, "interrupted; no measurement container was left behind")
	case err != nil:
		fmt.Fprintf(stderr, "error: %v\n", err)
	}
	return code
}

// exitCode는 정리 실패를 중단 신호와 앱 준비 실패보다 먼저 확인한다.
func exitCode(ctx context.Context, report measure.Report, held bool, err error) int {
	var cleanupErr *measure.CleanupError
	switch {
	case errors.As(err, &cleanupErr):
		return exitError
	case report.KeptID() != "":
		// 컨테이너를 남긴 뒤에 온 중단 신호로 정리가 끝났다고 알리지 않는다.
		return exitNotReady
	case ctx.Err() != nil:
		return exitInterrupted
	case err != nil:
		return exitError
	case held:
		return exitNotReady
	default:
		return exitOK
	}
}

func parseArgs(args []string) (options, error) {
	if len(args) == 0 {
		return options{}, errors.New("command is required")
	}
	switch args[0] {
	case "measure":
	case "help", "-h", "-help", "--help":
		return options{}, flag.ErrHelp
	default:
		return options{}, fmt.Errorf("unknown command %q", args[0])
	}

	var opts options
	cfg := &opts.config
	flags := flag.NewFlagSet("measure", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // 오류와 사용법은 호출한 쪽에서 한 번만 출력한다.
	flags.StringVar(&cfg.Image, "image", "", "")
	flags.IntVar(&cfg.Port, "port", 0, "")
	flags.StringVar(&cfg.Path, "path", "", "")
	limitVar := func(name string, target *measure.Limit, parse func(string) (measure.Limit, error)) {
		flags.Func(name, "", func(value string) (err error) {
			*target, err = parse(value)
			return err
		})
	}
	limitVar("cpu", &cfg.Limits.MilliCPU, parseCPU)
	limitVar("memory", &cfg.Limits.MemoryBytes, parseMemory)
	flags.Func("network", "", func(value string) error {
		cfg.Network = value
		return checkNetwork(value)
	})
	flags.Func("env-file", "", func(value string) error {
		cfg.EnvFile = value
		return checkEnvFile(value)
	})
	flags.IntVar(&opts.runs, "runs", defaultRuns, "")
	flags.BoolVar(&cfg.KeepFailed, "keep-failed", false, "")
	flags.DurationVar(&cfg.MaxWait, "max-wait", defaultMaxWait, "")
	if err := flags.Parse(args[1:]); err != nil {
		return options{}, err
	}

	switch {
	case flags.NArg() > 0:
		return options{}, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	case cfg.Image == "":
		return options{}, errors.New("--image is required")
	case strings.HasPrefix(cfg.Image, "-"):
		// docker가 이미지 이름을 옵션으로 해석하지 않게 한다.
		return options{}, errors.New("--image must not start with -")
	case cfg.Port < 1 || cfg.Port > 65535:
		return options{}, errors.New("--port is required and must be between 1 and 65535")
	case !strings.HasPrefix(cfg.Path, "/"):
		return options{}, errors.New("--path is required and must start with /")
	case opts.runs < 1 || opts.runs > maxRuns:
		return options{}, fmt.Errorf("--runs must be between 1 and %d", maxRuns)
	case cfg.MaxWait <= 0:
		return options{}, errors.New("--max-wait must be positive")
	}
	if _, err := url.ParseRequestURI(cfg.Path); err != nil {
		return options{}, fmt.Errorf("invalid --path: %w", err)
	}
	return opts, nil
}

// checkNetwork는 루프백 포트를 연결할 수 없는 네트워크 모드를 거절한다.
// 사용자가 만든 네트워크의 종류는 런타임이 확인한다.
func checkNetwork(name string) error {
	switch {
	case name == "":
		return errors.New("network name is empty")
	case strings.HasPrefix(name, "-"):
		return errors.New("network name must not start with -")
	case name == "host", name == "none", strings.HasPrefix(name, "container:"):
		return errors.New("ports cannot be published on this network; use a bridge network")
	default:
		return nil
	}
}

// checkEnvFile은 파일을 읽을 수 있는지만 확인한다. 내용은 해석하지 않는다.
func checkEnvFile(path string) error {
	info, err := os.Stat(path)
	if err == nil && !info.Mode().IsRegular() {
		// 파이프처럼 한 번만 읽을 수 있는 파일은 회차마다 다시 읽을 수 없다.
		return errors.New("not a regular file")
	}
	if err == nil {
		var file *os.File
		if file, err = os.Open(path); err == nil {
			file.Close()
		}
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrNotExist):
		return errors.New("file does not exist")
	case errors.Is(err, fs.ErrPermission):
		return errors.New("permission denied")
	default:
		return errors.New("file cannot be read")
	}
}

func describe(result measure.StartupResult) string {
	switch result.Outcome {
	case measure.Ready:
		return fmt.Sprintf("ready after %s (HTTP %d, host elapsed %s)",
			seconds(result.ReadyAfter), result.LastStatus, seconds(result.HostElapsed))
	case measure.Exited:
		return fmt.Sprintf("app exited before becoming ready (exit code %d%s)", result.ExitCode, lastProbe(result))
	default:
		return fmt.Sprintf("app did not become ready within the maximum wait%s", lastProbe(result))
	}
}

func lastProbe(result measure.StartupResult) string {
	switch {
	case result.LastError != nil:
		return fmt.Sprintf(", last HTTP error: %v", result.LastError)
	case result.LastStatus != 0:
		return fmt.Sprintf(", last HTTP status: %d", result.LastStatus)
	default:
		return ""
	}
}

func printSummary(w io.Writer, report measure.Report) {
	if report.ImageID == "" {
		return // 측정을 시작하지 못했다.
	}
	fmt.Fprintf(w, "image: %s (%s)\n", report.Image, report.ImageID)
	fmt.Fprintf(w, "requested limits: cpu %s, memory %s\n", formatCPU(report.Limits.MilliCPU), formatMemory(report.Limits.MemoryBytes))
	fmt.Fprintf(w, "runs: %d requested, %d completed, %d ready, %d failed\n",
		report.Requested, len(report.Runs), report.Ready(), report.Failed())
	stats, ok := report.Stats()
	if excluded := report.Ready() - stats.Samples; excluded > 0 {
		fmt.Fprintf(w, "excluded from statistics: %d ready runs with unreliable conditions\n", excluded)
	}
	if ok {
		fmt.Fprintf(w, "startup time: min %s, median %s, max %s (samples: %d)\n",
			seconds(stats.Min), seconds(stats.Median), seconds(stats.Max), stats.Samples)
	} else {
		fmt.Fprintln(w, "startup time: no usable samples")
	}
}

func seconds(d time.Duration) string {
	return fmt.Sprintf("%.2fs", d.Seconds())
}
