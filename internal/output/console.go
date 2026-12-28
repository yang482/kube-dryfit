// Package output은 측정 결과와 추천을 선택한 언어의 콘솔 문구와 YAML로 표시한다.
package output

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/yang482/kube-dryfit/internal/measure"
	"github.com/yang482/kube-dryfit/internal/recommend"
)

const (
	mebibyte = 1 << 20
	gibibyte = 1 << 30
)

// Console은 결과를 stdout에, 진행 상황과 경고, 오류를 stderr에 쓴다.
type Console struct {
	stdout  *resultWriter
	stderr  io.Writer
	catalog catalog
}

// resultWriter는 처음 발생한 쓰기 오류를 기억하고 그 뒤로는 쓰지 않는다.
type resultWriter struct {
	writer io.Writer
	err    error
}

func (w *resultWriter) Write(data []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	var written int
	written, w.err = w.writer.Write(data)
	return written, w.err
}

// New는 ParseLanguage가 반환한 언어로 표시하는 Console을 만든다.
func New(stdout, stderr io.Writer, language Language) *Console {
	return &Console{stdout: &resultWriter{writer: stdout}, stderr: stderr, catalog: catalogs[language]}
}

// OutputError는 결과를 쓰다가 처음 발생한 오류를 반환한다.
func (c *Console) OutputError() error { return c.stdout.err }

func (c *Console) text(k key, args ...any) string {
	return fmt.Sprintf(c.catalog.text[k], args...)
}

func (c *Console) result(k key, args ...any) { fmt.Fprintln(c.stdout, c.text(k, args...)) }
func (c *Console) notice(k key, args ...any) { fmt.Fprintln(c.stderr, c.text(k, args...)) }

func (c *Console) seconds(d time.Duration) string {
	return c.text(secondsFormat, measure.CeilMillisecond(d).Seconds())
}

// Start는 측정하기 전에 경고와 조건을 알린다.
func (c *Console) Start(cfg measure.Config, runs int) {
	c.notice(warnTestData)
	if cfg.KeepFailed {
		c.notice(warnKeepFailed)
	}
	c.notice(measuring, cfg.Image, runs, cfg.MaxWait)
}

// Run은 끝난 회차의 결과를 표시한다.
func (c *Console) Run(number, total int, result measure.StartupResult) {
	c.result(runLine, number, total, c.describe(result))
	if result.ClockSuspect() {
		c.notice(warnClock, number)
	}
	if result.CPUUnconfirmed {
		c.notice(warnCPU, number)
	}
	if result.MemoryUnconfirmed {
		c.notice(warnMemory, number)
	}
}

func (c *Console) describe(result measure.StartupResult) string {
	var text string
	switch result.Outcome {
	case measure.Ready:
		return c.text(runReady, c.seconds(result.ReadyAfter), result.LastStatus, c.seconds(result.HostElapsed))
	case measure.Exited:
		text = c.text(runExited, result.ExitCode)
	default:
		text = c.text(runTimedOut)
	}
	switch {
	case result.LastError != nil:
		text += c.text(lastError, result.LastError)
	case result.LastStatus != 0:
		text += c.text(lastStatus, result.LastStatus)
	}
	return text
}

// Summary는 측정 조건과 통계를 표시한다. 측정을 시작하지 못했으면 아무것도 쓰지 않는다.
func (c *Console) Summary(report measure.Report) {
	target := report.Target
	if target.ImageID == "" {
		return
	}
	c.result(imageLine, report.Config.Image, target.ImageID, target.ImagePlatform)
	cpus, memory := c.text(unknown), c.text(unknown)
	if target.HostError == nil {
		cpus = strconv.Itoa(target.HostCPUs)
		memory = fmt.Sprintf("%.1fGiB", float64(target.HostMemory)/gibibyte)
	} else {
		c.notice(warnHost, target.HostError)
	}
	c.result(hostLine, target.Runtime, target.HostPlatform, cpus, memory)
	c.result(limitsLine, c.cpu(report.Config.Limits.MilliCPU), c.memory(report.Config.Limits.MemoryBytes))
	if report.Config.Network != "" {
		c.result(networkLine, report.Config.Network)
	}
	if report.Config.EnvFile != "" {
		c.result(envFileLine)
	}
	c.result(runsLine, report.Requested, len(report.Runs), report.Ready(), report.Failed())

	stats, ok := report.Stats()
	if excluded := report.Ready() - stats.Samples; excluded > 0 {
		c.result(excludedLine, excluded)
	}
	if !ok {
		c.result(noSamples)
		return
	}
	c.result(statsLine, c.seconds(stats.Min), c.seconds(stats.Median), c.seconds(stats.Max), stats.Samples)
}

// Recommendation은 계산 근거와 YAML 조각을 표시한다. YAML은 stdout의 마지막에 쓴다.
func (c *Console) Recommendation(cfg measure.Config, probe recommend.StartupProbe) {
	fmt.Fprintln(c.stdout)
	c.result(recommendation, c.text(singleInstance))
	c.result(basisLine, c.seconds(probe.Slowest), probe.Factor, c.seconds(probe.MinWait), c.seconds(probe.Wait),
		wholeSeconds(probe.Period), probe.FailureThreshold, wholeSeconds(probe.Budget()))
	fmt.Fprintln(c.stdout)
	io.WriteString(c.stdout, startupProbeYAML(cfg, probe,
		c.text(singleInstance),
		c.text(yamlBasis, c.cpu(cfg.Limits.MilliCPU), c.memory(cfg.Limits.MemoryBytes), c.seconds(probe.Slowest)),
	))
}

// Held는 추천을 보류한 이유를 표시한다. 편차가 이유이면 판정에 쓴 값도 함께 표시한다.
func (c *Console) Held(reasons []recommend.Reason, spread recommend.Spread) {
	fmt.Fprintln(c.stdout)
	c.result(held)
	for _, reason := range reasons {
		fmt.Fprintf(c.stdout, "  - %s\n", c.reason(reason, spread))
	}
}

func (c *Console) reason(reason recommend.Reason, spread recommend.Spread) string {
	text, ok := c.catalog.reasons[reason]
	if !ok {
		return string(reason)
	}
	return strings.NewReplacer(
		"{minReadyRuns}", strconv.Itoa(recommend.MinReadyRuns),
		"{fastest}", c.seconds(spread.Fastest),
		"{slowest}", c.seconds(spread.Slowest),
		"{difference}", c.seconds(spread.Difference()),
		"{ratio}", fmt.Sprintf("%.2f", spread.Ratio()),
		"{heldDifference}", c.seconds(recommend.HeldDifference),
		"{heldRatio}", strconv.Itoa(recommend.HeldRatio),
	).Replace(text)
}

// Kept는 남겨 둔 컨테이너를 확인하고 지우는 방법을 알린다.
func (c *Console) Kept(id string) { c.notice(keptContainer, id) }

// Interrupted는 중단된 뒤 정리까지 끝났음을 알린다.
func (c *Console) Interrupted() { c.notice(interrupted) }

// Error는 오류를 표시한다. 컨테이너가 남아 있을 수 있으면 확인하는 방법을 알린다.
// 이 회차의 컨테이너인지 확신할 수 없는 경우도 있으므로 삭제는 안내하지 않는다.
func (c *Console) Error(err error) {
	c.notice(errorLine, err)
	var cleanupErr *measure.CleanupError
	if errors.As(err, &cleanupErr) {
		c.notice(checkContainer, measure.LabelRunID, cleanupErr.RunID)
	}
}

func (c *Console) cpu(limit measure.Limit) string {
	return c.limit(limit, strconv.FormatInt(limit.Value, 10)+"m")
}

func (c *Console) memory(limit measure.Limit) string {
	if limit.Value%gibibyte == 0 {
		return c.limit(limit, strconv.FormatInt(limit.Value/gibibyte, 10)+"Gi")
	}
	return c.limit(limit, strconv.FormatInt(limit.Value/mebibyte, 10)+"Mi")
}

func (c *Console) limit(limit measure.Limit, value string) string {
	switch {
	case !limit.Specified:
		return c.text(notSpecified)
	case limit.Value == 0:
		return c.text(unlimited)
	default:
		return value
	}
}

func wholeSeconds(d time.Duration) int {
	return int(d / time.Second)
}
