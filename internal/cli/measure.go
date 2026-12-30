// Package cli는 명령과 옵션을 해석하고, 측정과 추천, 출력을 차례로 실행해 종료 코드를 정한다.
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
	"runtime/debug"
	"strings"
	"time"

	"github.com/yang482/kube-dryfit/internal/measure"
	"github.com/yang482/kube-dryfit/internal/output"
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
	// maxConcurrency는 장비의 자원을 지나치게 쓰지 않도록 둔 초기 정책이며 안전을 보장하는 값은 아니다.
	maxConcurrency = 10

	usage = "usage: kube-dryfit measure --image IMAGE --port PORT --path PATH\n" +
		"       [--cpu LIMIT|none] [--memory LIMIT|none] [--network NAME] [--env-file FILE]\n" +
		"       [--runs N] [--concurrency N] [--max-wait DURATION] [--keep-failed] [--lang en|ko]\n" +
		"       kube-dryfit --version"
)

// observeTime은 테스트에서만 줄인다.
var observeTime = measure.ObserveTime

type options struct {
	config   measure.Config
	runs     int
	language output.Language
}

// Run은 명령을 실행하고 종료 코드를 반환한다.
func Run(ctx context.Context, args []string, runtime measure.Runtime, stdout, stderr io.Writer) int {
	opts, err := parseArgs(args)
	if errors.Is(err, flag.ErrHelp) || errors.Is(err, errVersion) {
		text := usage
		if errors.Is(err, errVersion) {
			info, _ := debug.ReadBuildInfo()
			text = versionLine(info)
		}
		if _, err := fmt.Fprintln(stdout, text); err != nil {
			return exitError
		}
		return exitOK
	}
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n%s\n", err, usage)
		return exitUsage
	}

	console := output.New(stdout, stderr, opts.language)
	console.Start(opts.config, opts.runs)
	// 결과를 쓸 수 없으면 정리한 뒤 남은 회차를 측정하지 않는다.
	repeatCtx, stopRepeat := context.WithCancel(ctx)
	defer stopRepeat()
	report, err := measure.Repeat(repeatCtx, runtime, opts.config, opts.runs, measure.Progress{
		Checked: func(target measure.Target) { console.Checked(opts.config, target) },
		Round: func(number int, round measure.Round) {
			console.Round(opts.config, number, opts.runs, round)
			if console.OutputError() != nil {
				stopRepeat()
			}
		},
	})
	if console.OutputError() != nil && err == context.Canceled {
		err = nil // 출력 실패로 직접 멈춘 것이므로 아래에서 출력 오류로 알린다.
	}
	console.Summary(report)
	if id := report.KeptID(); id != "" {
		console.Kept(id)
	}

	// 측정을 마치지 못한 기록으로는 추천 여부를 판단하지 않는다.
	code := measurementCode(ctx, report, err)
	switch code {
	case exitOK:
		if console.OutputError() == nil {
			code = printRecommendation(console, report)
		}
	case exitInterrupted:
		console.Interrupted()
	default:
		console.Error(err)
	}

	if err := console.OutputError(); err != nil {
		console.Error(fmt.Errorf("write output: %w", err))
		if code != exitInterrupted {
			code = exitError
		}
	}
	return code
}

func printRecommendation(console *output.Console, report measure.Report) int {
	probe, holds := recommend.Startup(report)
	if len(holds) > 0 {
		console.Held(report.Config, holds)
		return exitNotReady
	}
	console.Recommendation(report.Config, probe, report.Requested < maxRuns)
	return exitOK
}

// measurementCode는 측정을 끝까지 마쳤으면 exitOK를 반환한다. 앱이 준비되지 않은 것은 측정 결과로 본다.
// 정리 실패를 중단 신호보다 먼저 확인한다.
func measurementCode(ctx context.Context, report measure.Report, err error) int {
	var cleanupErr *measure.CleanupError
	switch {
	case errors.As(err, &cleanupErr):
		return exitError
	case ctx.Err() != nil && report.KeptID() == "":
		// 컨테이너를 남긴 뒤에 온 중단 신호로 정리가 끝났다고 알리지 않는다.
		return exitInterrupted
	case err != nil:
		return exitError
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
	case "version", "-version", "--version":
		return options{}, errVersion
	default:
		return options{}, fmt.Errorf("unknown command %q", args[0])
	}

	opts := options{language: output.English}
	cfg := &opts.config
	cfg.ObserveAfterReady = observeTime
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
	flags.IntVar(&cfg.Concurrency, "concurrency", 1, "")
	flags.Func("lang", "", func(value string) (err error) {
		opts.language, err = output.ParseLanguage(value)
		return err
	})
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
	case strings.HasPrefix(cfg.Path, "//"):
		// Kubernetes는 경로를 URL로 해석하므로 첫 부분을 호스트로 보고 버린다.
		return options{}, errors.New("--path must not start with //")
	case strings.Contains(cfg.Path, "#"):
		return options{}, errors.New("--path must not contain #; use %23 if it is part of the path")
	case opts.runs < 1 || opts.runs > maxRuns:
		return options{}, fmt.Errorf("--runs must be between 1 and %d", maxRuns)
	case cfg.Concurrency < 1 || cfg.Concurrency > maxConcurrency:
		return options{}, fmt.Errorf("--concurrency must be between 1 and %d", maxConcurrency)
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
