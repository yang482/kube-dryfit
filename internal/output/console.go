// Package output은 측정 결과와 추천을 선택한 언어의 콘솔 문구와 YAML로 표시한다.
package output

import (
	"fmt"
	"io"
	"slices"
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

// Console은 결과와 그 해석에 필요한 주의를 stdout에, 진행 상황과 실행 환경 경고, 오류를 stderr에 쓴다.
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

// label은 비교 측정에서 조건을 구분하는 머리말이다. 단독으로만 측정하면 비어 있다.
func (c *Console) label(cfg measure.Config, concurrency int) string {
	switch {
	case cfg.Concurrency <= 1 || concurrency == 0:
		return ""
	case concurrency == 1:
		return c.text(singleLabel)
	default:
		return c.text(concurrentLabel, concurrency)
	}
}

// Start는 측정하기 전에 경고와 조건을 알린다.
func (c *Console) Start(cfg measure.Config, runs int) {
	c.notice(warnTestData)
	if cfg.KeepFailed {
		c.notice(warnKeepFailed)
	}
	if cfg.Concurrency <= 1 {
		c.notice(measuring, cfg.Image, runs, cfg.MaxWait)
		return
	}
	c.notice(warnConcurrent, cfg.Concurrency)
	if cfg.Limits.MemoryBytes.Value == 0 {
		c.notice(warnNoMemoryLimit, cfg.Concurrency)
	}
	c.notice(measuringBoth, cfg.Image, runs, cfg.Concurrency, runs*(1+cfg.Concurrency), cfg.MaxWait)
}

// Checked는 함께 시작할 컨테이너의 메모리 제한을 합치면 장비의 메모리를 넘는지 알린다.
func (c *Console) Checked(cfg measure.Config, target measure.Target) {
	if cfg.Concurrency <= 1 || target.HostError != nil {
		return
	}
	// 곱하면 넘칠 수 있으므로 나눠서 비교한다.
	if cfg.Limits.MemoryBytes.Value > target.HostMemory/int64(cfg.Concurrency) {
		c.notice(warnHostMemory, cfg.Concurrency, c.memory(cfg.Limits.MemoryBytes), gibibytes(target.HostMemory))
	}
}

// Round는 끝난 회차의 결과를 표시한다.
func (c *Console) Round(cfg measure.Config, number, total int, round measure.Round) {
	label := c.label(cfg, len(round.Results))
	if len(round.Results) == 1 {
		fmt.Fprintln(c.stdout, label+c.text(runLine, number, total, c.describe(round.Results[0])))
	} else {
		fmt.Fprintln(c.stdout, label+c.text(runLine, number, total, c.describeGroup(round)))
		for i, result := range round.Results {
			switch {
			case result.ExitedAfterReady:
				c.result(containerLine, i+1, c.text(exitedAfterReady, result.ExitCode)+c.oom(result))
			case result.Outcome != measure.Ready:
				c.result(containerLine, i+1, c.describe(result))
			}
		}
	}

	warn := func(k key, position string) { fmt.Fprintln(c.stderr, label+c.text(k, position)) }
	// 여러 개를 함께 시작했으면 어느 컨테이너의 값이 통계에서 빠지는지도 알린다.
	warnExcluded := func(k key, excluded func(measure.StartupResult) bool) {
		var containers []string
		for i, result := range round.Results {
			if excluded(result) {
				containers = append(containers, strconv.Itoa(i+1))
			}
		}
		switch {
		case len(containers) == 0:
		case len(round.Results) == 1:
			warn(k, c.text(runPosition, number))
		default:
			warn(k, c.text(containerPosition, number, strings.Join(containers, ", ")))
		}
	}
	warnExcluded(warnClock, measure.StartupResult.ClockSuspect)
	warnExcluded(warnCPU, func(r measure.StartupResult) bool { return r.CPUUnconfirmed })
	warnExcluded(warnMemory, func(r measure.StartupResult) bool { return r.MemoryUnconfirmed })
	if overlapped, known := round.Overlapped(); len(round.Results) > 1 && known && !overlapped {
		warn(warnStartedApart, c.text(runPosition, number))
	}
}

// describeGroup은 준비된 컨테이너 수와 준비 시간의 범위를 한 줄로 만든다.
func (c *Console) describeGroup(round measure.Round) string {
	ready, fastest, slowest := round.ReadyRange()
	gap := c.seconds(round.StartGap())
	if ready == 0 {
		return c.text(groupNoneReady, len(round.Results), gap)
	}
	return c.text(groupReady, ready, len(round.Results), c.seconds(fastest), c.seconds(slowest), gap)
}

func (c *Console) describe(result measure.StartupResult) string {
	var text string
	switch result.Outcome {
	case measure.Ready:
		text = c.text(runReady, c.seconds(result.ReadyAfter), result.LastStatus, c.seconds(result.HostElapsed))
		if result.ExitedAfterReady {
			text += c.text(runExitedAfterReady, result.ExitCode) + c.oom(result)
		}
		return text
	case measure.Exited:
		text = c.text(runExited, result.ExitCode) + c.oom(result)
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

// oom은 종료된 앱에 덧붙일 메모리 부족 여부다. 런타임의 기록만 옮기고 원인은 판단하지 않는다.
func (c *Console) oom(result measure.StartupResult) string {
	switch {
	case result.OOMKilled:
		return c.text(oomReported)
	case result.OOMUnconfirmed:
		return c.text(oomUnconfirmed)
	default:
		return ""
	}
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
		memory = gibibytes(target.HostMemory)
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
	c.rounds(c.label(report.Config, 1), excludedLine, report.Requested, report.Single)
	if !report.Compares() {
		return
	}
	label := c.label(report.Config, report.Config.Concurrency)
	if report.ConcurrentSkipped() {
		fmt.Fprintln(c.stdout, label+c.text(skippedLine, report.Requested))
		return
	}
	c.rounds(label, excludedContainers, report.Requested, report.Concurrent)
	c.roundSpread(label, report.Concurrent)
	if ratio, ok := report.Slowdown(); ok {
		c.result(slowdownLine, report.Config.Concurrency, ratio)
	}
}

// rounds는 한 조건의 회차 수와 통계를 표시한다.
func (c *Console) rounds(label string, excludedKey key, requested int, rounds measure.Rounds) {
	line := func(k key, args ...any) { fmt.Fprintln(c.stdout, label+c.text(k, args...)) }
	line(runsLine, requested, len(rounds), rounds.Ready(), rounds.Failed())

	ready := 0
	for _, round := range rounds {
		for _, result := range round.Results {
			if result.Outcome == measure.Ready {
				ready++
			}
		}
	}
	stats, ok := rounds.Stats()
	if excluded := ready - stats.Samples; excluded > 0 {
		line(excludedKey, excluded)
	}
	if !ok {
		line(noSamples)
		return
	}
	line(statsLine, c.seconds(stats.Min), c.seconds(stats.Median), c.seconds(stats.Max), stats.Samples)
}

// roundSpread는 함께 시작한 회차마다 가장 느린 값의 범위를 표시하고, 한 회차 안의 편차가 크면 주의를 덧붙인다.
func (c *Console) roundSpread(label string, rounds measure.Rounds) {
	compared, spread := recommend.SlowestSpread(rounds)
	switch compared {
	case 0:
		return
	case 1:
		fmt.Fprintln(c.stdout, label+c.text(slowestOnce, c.seconds(spread.Slowest)))
	default:
		fmt.Fprintln(c.stdout, label+c.text(slowestRange, c.seconds(spread.Fastest), c.seconds(spread.Slowest), compared))
	}
	if uneven := recommend.Uneven(rounds); uneven.Count > 0 {
		fmt.Fprintln(c.stdout, label+c.text(unevenRounds, uneven.Count, uneven.Compared,
			uneven.Number, c.seconds(uneven.Widest.Fastest), c.seconds(uneven.Widest.Slowest)))
	}
}

// Recommendation은 계산 근거와 YAML 조각을 표시한다. YAML은 stdout의 마지막에 쓴다.
// moreRuns는 측정 횟수를 더 늘릴 수 있는지 뜻한다.
func (c *Console) Recommendation(cfg measure.Config, probe recommend.StartupProbe, moreRuns bool) {
	slowest := c.seconds(probe.Slowest)
	scope, basis, yamlSource := c.text(singleInstance), c.text(basisSingle, slowest), c.text(sourceSingle, slowest)
	if probe.Concurrency > 1 {
		scope = c.text(comparedScope, probe.Concurrency)
		switch probe.Basis {
		case recommend.ConcurrentSlowest:
			basis = c.text(sourceConcurrent, probe.Concurrency, slowest)
		case recommend.SingleSlowest:
			basis = c.text(sourceSingleSlower, probe.Concurrency, slowest)
		default:
			basis = c.text(sourceEqual, probe.Concurrency, slowest)
		}
		yamlSource = basis
	}

	fmt.Fprintln(c.stdout)
	c.result(recommendation, scope)
	c.result(basisLine, basis, slowest, probe.Factor, c.seconds(probe.MinWait), c.seconds(probe.Wait),
		wholeSeconds(probe.Period), probe.FailureThreshold, wholeSeconds(probe.Budget()))
	if moreRuns {
		c.result(fewSamplesMoreRuns)
	} else {
		c.result(fewSamples)
	}
	fmt.Fprintln(c.stdout)
	io.WriteString(c.stdout, startupProbeYAML(cfg, probe, scope,
		c.text(yamlBasis, c.cpu(cfg.Limits.MilliCPU), c.memory(cfg.Limits.MemoryBytes), yamlSource),
	))
}

// Held는 추천을 보류한 이유를 표시한다. 편차가 이유이면 판정에 쓴 값도 함께 표시한다.
// 사유는 한 줄로 쓰고 근거와 확인할 내용은 그 아래에 한 줄씩 들여 쓴다.
func (c *Console) Held(cfg measure.Config, holds []recommend.Hold) {
	fmt.Fprintln(c.stdout)
	c.result(held)
	for _, hold := range holds {
		lines := strings.Split(c.reason(hold), "\n")
		// 메모리 부족을 의심할 근거가 있으면 다른 점검보다 먼저 알린다.
		lines = slices.Insert(lines, 1, c.memoryAdvice(cfg, hold.Memory)...)
		fmt.Fprintf(c.stdout, "  - %s%s\n", c.label(cfg, hold.Concurrency), lines[0])
		for _, line := range lines[1:] {
			fmt.Fprintf(c.stdout, "      %s\n", line)
		}
	}
}

// memoryAdvice는 메모리 부족을 의심할 근거와 확인할 내용이다. 근거가 없으면 비어 있다.
func (c *Console) memoryAdvice(cfg measure.Config, evidence recommend.MemoryEvidence) []string {
	var limit string
	if cfg.Limits.MemoryBytes.Value != 0 {
		limit = c.text(memoryLimitNote, c.memory(cfg.Limits.MemoryBytes))
	}
	switch evidence {
	case recommend.OOMReported:
		return strings.Split(c.text(adviseOOM, limit), "\n")
	case recommend.ExitedWith137:
		return strings.Split(c.text(advise137, limit), "\n")
	default:
		return nil
	}
}

func (c *Console) reason(hold recommend.Hold) string {
	text, ok := c.catalog.reasons[hold.Reason]
	if !ok {
		return string(hold.Reason)
	}
	spread, times := hold.Spread, c.text(startupTimes)
	if hold.Concurrency > 1 {
		times = c.text(slowestTimes)
	}
	return strings.NewReplacer(
		"{times}", times,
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

// Error는 오류를 표시한다. 컨테이너가 남아 있을 수 있으면 하나씩 확인하는 방법을 알린다.
// 이 회차의 컨테이너인지 확신할 수 없는 경우도 있으므로 삭제는 안내하지 않는다.
func (c *Console) Error(err error) {
	c.notice(errorLine, err)
	cleanupErrs := measure.CleanupErrors(err)
	if len(cleanupErrs) == 0 {
		return
	}
	c.notice(checkContainer)
	for _, cleanupErr := range cleanupErrs {
		fmt.Fprintf(c.stderr, "  docker ps --all --filter label=%s=%s\n", measure.LabelRunID, cleanupErr.RunID)
	}
}

func gibibytes(bytes int64) string { return fmt.Sprintf("%.1fGiB", float64(bytes)/gibibyte) }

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
