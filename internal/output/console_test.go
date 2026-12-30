package output

import (
	"bytes"
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yang482/kube-dryfit/internal/measure"
	"github.com/yang482/kube-dryfit/internal/recommend"
)

func ready(after time.Duration) measure.StartupResult {
	return measure.StartupResult{Outcome: measure.Ready, LastStatus: 200, ReadyAfter: after, HostElapsed: after + 100*time.Millisecond}
}

// roundsOf는 컨테이너를 하나씩 시작한 회차들을 만든다.
func roundsOf(results ...measure.StartupResult) measure.Rounds {
	var rounds measure.Rounds
	for _, result := range results {
		rounds = append(rounds, measure.Round{Results: []measure.StartupResult{result}})
	}
	return rounds
}

func reportOf(runs ...measure.StartupResult) measure.Report {
	return measure.Report{
		Config: measure.Config{
			Image: "api:local", Port: 8080, Path: "/ready",
			Limits: measure.Limits{
				MilliCPU:    measure.Limit{Specified: true, Value: 500},
				MemoryBytes: measure.Limit{Specified: true, Value: 768 << 20},
			},
		},
		Target: measure.Target{
			ImageID: "sha256:abc", ImagePlatform: "linux/amd64",
			Runtime: "Docker 29.0.0", HostPlatform: "linux/amd64", HostCPUs: 4, HostMemory: 8 << 30,
		},
		Requested: len(runs),
		Single:    roundsOf(runs...),
	}
}

// render는 stdout에 쓴 내용을 반환하고 stderr가 비어 있는지 확인한다.
func render(t *testing.T, language Language, write func(*Console)) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	write(New(&stdout, &stderr, language))
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want empty", stderr.String())
	}
	return stdout.String()
}

func TestRecommendationOutput(t *testing.T) {
	report := reportOf(ready(38*time.Second), ready(39400*time.Millisecond), ready(39*time.Second))
	probe, reasons := recommend.Startup(report)
	if len(reasons) != 0 {
		t.Fatalf("recommend.Startup() reasons = %v", reasons)
	}
	const fields = `startupProbe:
  httpGet:
    path: /ready
    port: 8080
  periodSeconds: 5
  timeoutSeconds: 1
  failureThreshold: 16
`
	tests := []struct {
		language Language
		want     string
	}{
		{language: English, want: `image: api:local (sha256:abc, linux/amd64)
environment: Docker 29.0.0 on linux/amd64, CPUs 4, memory 8.0GiB
requested limits: cpu 500m, memory 768Mi
runs: 3 requested, 3 completed, 3 ready, 0 failed
startup time: min 38.000s, median 39.000s, max 39.400s (samples: 3)

startupProbe recommendation: Single-instance measurement; concurrent startup not verified
basis: slowest run 39.400s; max(39.400s x 2, 30.000s) = 78.800s; rounded up to 5s x 16 = 80s
note: these runs may have missed an occasional slow start; more --runs make it easier to find

# Single-instance measurement; concurrent startup not verified
# CPU 500m, memory 768Mi, slowest single-instance run 39.400s
` + fields},
		{language: Korean, want: `이미지: api:local (sha256:abc, linux/amd64)
측정 환경: Docker 29.0.0, linux/amd64, CPU 수 4, 메모리 8.0GiB
요청한 제한: CPU 500m, 메모리 768Mi
측정 횟수: 요청 3회, 완료 3회, 준비 성공 3회, 실패 0회
준비 시간: 최솟값 38.000초, 중앙값 39.000초, 최댓값 39.400초 (표본 3개)

startupProbe 추천: 단독 실행 기준, 동시 시작 미검증
계산 근거: 단독 실행 최댓값 39.400초, max(39.400초 x 2, 30.000초) = 78.800초, 올림하여 5초 x 16회 = 80초
참고: 이번 측정에서 드물게 발생하는 느린 시작을 놓쳤을 수 있습니다. --runs를 늘리면 찾을 가능성이 커집니다

# 단독 실행 기준, 동시 시작 미검증
# CPU 500m, 메모리 768Mi, 단독 실행 최댓값 39.400초
` + fields},
	}

	for _, tt := range tests {
		t.Run(string(tt.language), func(t *testing.T) {
			got := render(t, tt.language, func(c *Console) {
				c.Summary(report)
				c.Recommendation(report.Config, probe, true)
			})
			if got != tt.want {
				t.Errorf("output =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

// 표시한 숫자만으로 실패 횟수가 달라진 이유를 설명할 수 있어야 한다.
func TestRecommendationBasisAtBoundary(t *testing.T) {
	tests := []struct {
		name    string
		slowest time.Duration
		want    string
	}{
		{name: "at boundary", slowest: 15 * time.Second, want: "max(15.000s x 2, 30.000s) = 30.000s; rounded up to 5s x 6 = 30s"},
		{name: "one nanosecond above", slowest: 15*time.Second + 1, want: "max(15.001s x 2, 30.000s) = 30.002s; rounded up to 5s x 7 = 35s"},
		{name: "one millisecond above", slowest: 15001 * time.Millisecond, want: "max(15.001s x 2, 30.000s) = 30.002s; rounded up to 5s x 7 = 35s"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report := reportOf(ready(tt.slowest), ready(tt.slowest), ready(tt.slowest))
			probe, _ := recommend.Startup(report)
			got := render(t, English, func(c *Console) {
				c.Summary(report)
				c.Recommendation(report.Config, probe, true)
			})
			if !strings.Contains(got, tt.want) {
				t.Errorf("output =\n%s\nwant %q", got, tt.want)
			}
			// 통계와 YAML 주석에도 계산에 쓴 값과 같은 숫자를 표시한다.
			slowest := tt.want[len("max("):strings.Index(tt.want, " x")]
			for _, want := range []string{"max " + slowest + " (samples", "slowest single-instance run " + slowest} {
				if !strings.Contains(got, want) {
					t.Errorf("output =\n%s\nwant %q", got, want)
				}
			}
		})
	}
}

func TestHeldOutput(t *testing.T) {
	reasons := recommend.Reasons()
	var holds []recommend.Hold
	for _, reason := range reasons {
		hold := recommend.Hold{Reason: reason, Concurrency: 1}
		if reason == recommend.LargeSpread {
			hold.Spread = recommend.Spread{Fastest: 5 * time.Second, Slowest: 12500 * time.Millisecond}
		}
		holds = append(holds, hold)
	}
	english := render(t, English, func(c *Console) { c.Held(measure.Config{}, holds) })
	korean := render(t, Korean, func(c *Console) { c.Held(measure.Config{}, holds) })

	number := regexp.MustCompile(`\d+`)
	englishLines, koreanLines := strings.Split(english, "\n"), strings.Split(korean, "\n")
	if len(englishLines) != len(koreanLines) {
		t.Fatalf("line counts = %d and %d, want equal", len(englishLines), len(koreanLines))
	}
	for i := range englishLines {
		if got, want := number.FindAllString(koreanLines[i], -1), number.FindAllString(englishLines[i], -1); !slices.Equal(got, want) {
			t.Errorf("line %d numbers = %q, want %q", i, got, want)
		}
	}
	for _, output := range []string{english, korean} {
		if strings.Contains(output, "failureThreshold") || strings.Contains(output, "{") {
			t.Errorf("held output = %q, want no yaml or placeholder", output)
		}
	}
	for _, want := range []string{
		"fewer than 3 runs became ready\n      measure at least 3 runs",
		"5.000s to 12.500s\n      difference 7.500s, ratio 2.50 (held at 5.000s or more and 2 times or more)",
	} {
		if !strings.Contains(english, want) {
			t.Errorf("held output = %q, want %q", english, want)
		}
	}
}

func TestSummary(t *testing.T) {
	wrongCPU := ready(500 * time.Millisecond)
	wrongCPU.CPUUnconfirmed = true
	partial := reportOf(ready(time.Second), wrongCPU, measure.StartupResult{Outcome: measure.TimedOut})
	partial.Requested = 5
	partial.Config.Limits = measure.Limits{MemoryBytes: measure.Limit{Specified: true}}
	partial.Config.Network, partial.Config.EnvFile = "test", "secret-path.env"

	want := `image: api:local (sha256:abc, linux/amd64)
environment: Docker 29.0.0 on linux/amd64, CPUs 4, memory 8.0GiB
requested limits: cpu not specified, memory none
network: test
env file: used
runs: 5 requested, 3 completed, 2 ready, 1 failed
ready runs excluded from statistics: 1
startup time: min 1.000s, median 1.000s, max 1.000s (samples: 1)
`
	if got := render(t, English, func(c *Console) { c.Summary(partial) }); got != want {
		t.Errorf("Summary() =\n%s\nwant\n%s", got, want)
	}
	if got := render(t, English, func(c *Console) { c.Summary(measure.Report{Requested: 3}) }); got != "" {
		t.Errorf("Summary() before start = %q, want empty", got)
	}
	if got := render(t, English, func(c *Console) { c.Summary(reportOf()) }); !strings.Contains(got, "no usable samples") {
		t.Errorf("Summary() = %q, want no usable samples", got)
	}
}

func TestSummaryWithoutHostInformation(t *testing.T) {
	report := reportOf(ready(time.Second))
	report.Target.HostCPUs, report.Target.HostMemory = 0, 0
	report.Target.HostError = errors.New("info failed")
	for language, want := range map[Language]string{English: "CPUs unknown, memory unknown", Korean: "CPU 수 알 수 없음, 메모리 알 수 없음"} {
		var stdout, stderr bytes.Buffer
		New(&stdout, &stderr, language).Summary(report)
		if !strings.Contains(stdout.String(), want) || !strings.Contains(stderr.String(), "info failed") {
			t.Errorf("%s: stdout = %q, stderr = %q, want %q and a warning", language, stdout.String(), stderr.String(), want)
		}
	}
}

func TestRunOutput(t *testing.T) {
	exitedLater := ready(1500 * time.Millisecond)
	exitedLater.ExitedAfterReady, exitedLater.ExitCode, exitedLater.OOMKilled = true, 137, true
	suspect := ready(-time.Second)
	suspect.CPUUnconfirmed, suspect.MemoryUnconfirmed = true, true
	tests := []struct {
		name         string
		result       measure.StartupResult
		want         string
		wantWarnings int
	}{
		{name: "ready", result: ready(1500 * time.Millisecond), want: "run 1/3: ready after 1.500s (HTTP 200, host elapsed 1.600s)\n"},
		{
			name: "exited after ready", result: exitedLater,
			want: "run 1/3: ready after 1.500s (HTTP 200, host elapsed 1.600s), but no longer running at the final check (exit code 137), docker reported an out-of-memory kill\n",
		},
		{
			name:   "exited",
			result: measure.StartupResult{Outcome: measure.Exited, ExitCode: 7, LastError: errors.New("EOF")},
			want:   "run 1/3: app exited before becoming ready (exit code 7), last HTTP error: EOF\n",
		},
		{
			name:   "killed for running out of memory",
			result: measure.StartupResult{Outcome: measure.Exited, ExitCode: 137, OOMKilled: true, LastError: errors.New("EOF")},
			want:   "run 1/3: app exited before becoming ready (exit code 137), docker reported an out-of-memory kill, last HTTP error: EOF\n",
		},
		{
			name:   "memory check failed",
			result: measure.StartupResult{Outcome: measure.Exited, ExitCode: 137, OOMUnconfirmed: true},
			want:   "run 1/3: app exited before becoming ready (exit code 137), could not check whether it ran out of memory\n",
		},
		{
			name:   "timed out",
			result: measure.StartupResult{Outcome: measure.TimedOut, LastStatus: 503},
			want:   "run 1/3: app did not become ready within the maximum wait, last HTTP status: 503\n",
		},
		{name: "unreliable", result: suspect, want: "run 1/3: ready after -1.000s (HTTP 200, host elapsed -0.900s)\n", wantWarnings: 3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			New(&stdout, &stderr, English).Round(measure.Config{}, 1, 3, measure.Round{Results: []measure.StartupResult{tt.result}})
			if stdout.String() != tt.want {
				t.Errorf("stdout = %q, want %q", stdout.String(), tt.want)
			}
			if got := strings.Count(stderr.String(), "warning: run 1:"); got != tt.wantWarnings {
				t.Errorf("stderr = %q, want %d warnings", stderr.String(), tt.wantWarnings)
			}
		})
	}
}

func TestErrorSuggestsCheckingContainer(t *testing.T) {
	const hint = "docker ps --all --filter label=io.kube-dryfit.run-id=abc123"
	cleanupErr := &measure.CleanupError{Container: "kube-dryfit-abc123", RunID: "abc123", Err: errors.New("stop failed")}
	for _, language := range []Language{English, Korean} {
		var stdout, stderr bytes.Buffer
		console := New(&stdout, &stderr, language)
		console.Error(errors.New("connection failed"))
		if strings.Contains(stderr.String(), "docker ps") {
			t.Errorf("%s: stderr = %q, want no container hint", language, stderr.String())
		}
		console.Error(errors.Join(errors.New("app failed"), cleanupErr))
		if !strings.Contains(stderr.String(), hint) || strings.Contains(stderr.String(), "docker rm") {
			t.Errorf("%s: stderr = %q, want only a state check", language, stderr.String())
		}
		if stdout.Len() != 0 {
			t.Errorf("%s: stdout = %q, want empty", language, stdout.String())
		}
	}
}

// comparison은 단독과 4개 동시 측정을 3회씩 마친 기록이다. 동시 회차마다 마지막 값이 slowest다.
func comparison(slowest time.Duration) measure.Report {
	report := reportOf(ready(7300*time.Millisecond), ready(7330*time.Millisecond), ready(8170*time.Millisecond))
	report.Config.Concurrency = 4
	for range 3 {
		report.Concurrent = append(report.Concurrent, groupOf(
			ready(slowest-300*time.Millisecond), ready(slowest-200*time.Millisecond), ready(slowest-100*time.Millisecond), ready(slowest)))
	}
	return report
}

// groupOf는 0.05초 간격으로 차례로 시작한 회차를 만든다.
func groupOf(results ...measure.StartupResult) measure.Round {
	started := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range results {
		results[i].StartedAt = started.Add(time.Duration(i) * 50 * time.Millisecond)
	}
	return measure.Round{Results: results}
}

func TestComparisonOutput(t *testing.T) {
	const fields = `startupProbe:
  httpGet:
    path: /ready
    port: 8080
  periodSeconds: 5
  timeoutSeconds: 1
  failureThreshold: 7
`
	tests := []struct {
		name     string
		language Language
		slowest  time.Duration
		want     string
		wantTail string
	}{
		{
			name: "concurrent is slower", language: English, slowest: 15300 * time.Millisecond,
			want: `[single] runs: 3 requested, 3 completed, 3 ready, 0 failed
[single] startup time: min 7.300s, median 7.330s, max 8.170s (samples: 3)
[4 concurrent] runs: 3 requested, 3 completed, 3 ready, 0 failed
[4 concurrent] startup time: min 15.000s, median 15.150s, max 15.300s (samples: 12)
[4 concurrent] slowest time per run: 15.300s to 15.300s (3 runs)
median with 4 started together is 2.1 times the single median (ready runs only)

startupProbe recommendation: Measured single and 4 concurrent starts; other counts not verified
basis: slowest with 4 concurrent starts 15.300s; max(15.300s x 2, 30.000s) = 30.600s; rounded up to 5s x 7 = 35s
note: these runs may have missed an occasional slow start; more --runs make it easier to find

# Measured single and 4 concurrent starts; other counts not verified
# CPU 500m, memory 768Mi, slowest with 4 concurrent starts 15.300s
` + fields,
		},
		{
			name: "concurrent is slower in Korean", language: Korean, slowest: 15300 * time.Millisecond,
			want: `[단독] 측정 횟수: 요청 3회, 완료 3회, 준비 성공 3회, 실패 0회
[단독] 준비 시간: 최솟값 7.300초, 중앙값 7.330초, 최댓값 8.170초 (표본 3개)
[4개 동시] 측정 횟수: 요청 3회, 완료 3회, 준비 성공 3회, 실패 0회
[4개 동시] 준비 시간: 최솟값 15.000초, 중앙값 15.150초, 최댓값 15.300초 (표본 12개)
[4개 동시] 회차별 최댓값: 15.300초~15.300초 (3회)
4개를 함께 시작하면 중앙값이 단독의 2.1배입니다 (준비에 성공한 회차 기준)

startupProbe 추천: 단독 및 4개 동시 시작 측정, 그 외 동시 수 미검증
계산 근거: 4개 동시 시작 최댓값 15.300초, max(15.300초 x 2, 30.000초) = 30.600초, 올림하여 5초 x 7회 = 35초
참고: 이번 측정에서 드물게 발생하는 느린 시작을 놓쳤을 수 있습니다. --runs를 늘리면 찾을 가능성이 커집니다

# 단독 및 4개 동시 시작 측정, 그 외 동시 수 미검증
# CPU 500m, 메모리 768Mi, 4개 동시 시작 최댓값 15.300초
` + fields,
		},
		{name: "single is slower", language: English, slowest: 8 * time.Second, wantTail: "# CPU 500m, memory 768Mi, slowest single-instance run 8.170s (slower than 4 concurrent starts)\n"},
		{name: "single is slower in Korean", language: Korean, slowest: 8 * time.Second, wantTail: "# CPU 500m, 메모리 768Mi, 단독 실행 최댓값 8.170초 (4개 동시 시작보다 느림)\n"},
		{name: "equal", language: English, slowest: 8170 * time.Millisecond, wantTail: "# CPU 500m, memory 768Mi, slowest 8.170s (same for single and 4 concurrent starts)\n"},
		{name: "equal in Korean", language: Korean, slowest: 8170 * time.Millisecond, wantTail: "# CPU 500m, 메모리 768Mi, 최댓값 8.170초 (단독과 4개 동시 시작이 같음)\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report := comparison(tt.slowest)
			probe, holds := recommend.Startup(report)
			if len(holds) != 0 {
				t.Fatalf("recommend.Startup() holds = %+v", holds)
			}
			got := render(t, tt.language, func(c *Console) {
				c.Summary(report)
				c.Recommendation(report.Config, probe, true)
			})
			if tt.want != "" && !strings.HasSuffix(got, tt.want) {
				t.Errorf("output =\n%s\nwant to end with\n%s", got, tt.want)
			}
			if !strings.Contains(got, tt.wantTail) {
				t.Errorf("output =\n%s\nwant %q", got, tt.wantTail)
			}
		})
	}
}

func TestRoundSpreadOutput(t *testing.T) {
	seconds := func(value float64) measure.StartupResult { return ready(time.Duration(value*1000) * time.Millisecond) }
	first, second := groupOf(seconds(15.389), seconds(60.344)), groupOf(seconds(15.4), seconds(60.391))
	failed := groupOf(seconds(1), measure.StartupResult{Outcome: measure.TimedOut})
	tests := []struct {
		name   string
		rounds measure.Rounds
		want   map[Language]string
	}{
		{name: "none compared", rounds: measure.Rounds{failed}, want: map[Language]string{English: "", Korean: ""}},
		{name: "one compared", rounds: measure.Rounds{failed, first}, want: map[Language]string{
			English: `[2 concurrent] slowest time per run: 60.344s (1 run)
[2 concurrent] warning: containers started together became ready at very different times in 1 of 1 runs (run 2: 15.389s to 60.344s)
    startup can take longer when more start together; measure with the number you expect to start together
`,
			Korean: `[2개 동시] 회차별 최댓값: 60.344초 (1회)
[2개 동시] 경고: 1회 중 1회에서 함께 시작한 컨테이너의 준비 시간이 크게 달랐습니다 (2회차 15.389초~60.344초)
    함께 시작하는 수가 늘면 더 오래 걸릴 수 있습니다. 배포할 때 함께 시작할 수로 측정하세요
`,
		}},
		{name: "several compared", rounds: measure.Rounds{first, second, groupOf(seconds(60), seconds(60))}, want: map[Language]string{
			English: `[2 concurrent] slowest time per run: 60.000s to 60.391s (3 runs)
[2 concurrent] warning: containers started together became ready at very different times in 2 of 3 runs (run 2: 15.400s to 60.391s)
    startup can take longer when more start together; measure with the number you expect to start together
`,
			Korean: `[2개 동시] 회차별 최댓값: 60.000초~60.391초 (3회)
[2개 동시] 경고: 3회 중 2회에서 함께 시작한 컨테이너의 준비 시간이 크게 달랐습니다 (2회차 15.400초~60.391초)
    함께 시작하는 수가 늘면 더 오래 걸릴 수 있습니다. 배포할 때 함께 시작할 수로 측정하세요
`,
		}},
	}
	for _, tt := range tests {
		for language, want := range tt.want {
			t.Run(tt.name+"/"+string(language), func(t *testing.T) {
				got := render(t, language, func(c *Console) { c.roundSpread(c.text(concurrentLabel, 2), tt.rounds) })
				if got != want {
					t.Errorf("roundSpread() =\n%s\nwant\n%s", got, want)
				}
			})
		}
	}
}

// 추천을 보류하더라도 결과를 저장한 파일에 경고가 남도록 stdout에 쓴다. render가 stderr가 비어 있는지 확인한다.
func TestHeldOutputKeepsUnevenWarning(t *testing.T) {
	report := reportOf(ready(6*time.Second), ready(6*time.Second), ready(6*time.Second))
	report.Config.Concurrency = 2
	report.Concurrent = measure.Rounds{
		groupOf(ready(6*time.Second), measure.StartupResult{Outcome: measure.TimedOut}),
		groupOf(ready(6*time.Second), ready(24*time.Second)),
		groupOf(ready(23*time.Second), ready(24*time.Second)),
	}
	_, holds := recommend.Startup(report)
	for language, want := range map[Language]struct{ warning, held string }{
		English: {"very different times in 1 of 2 runs (run 2: 6.000s to 24.000s)", "no startupProbe recommendation:"},
		Korean:  {"경고: 2회 중 1회에서 함께 시작한 컨테이너의 준비 시간이 크게 달랐습니다 (2회차 6.000초~24.000초)", "startupProbe 추천을 보류합니다:"},
	} {
		got := render(t, language, func(c *Console) {
			c.Summary(report)
			c.Held(report.Config, holds)
		})
		if strings.Count(got, want.warning) != 1 || !strings.Contains(got, want.held) || strings.Contains(got, "failureThreshold") {
			t.Errorf("%s: output =\n%s\nwant %q once and reasons without yaml", language, got, want.warning)
		}
	}
}

func TestHeldOutputNamesComparedTimes(t *testing.T) {
	spread := recommend.Spread{Fastest: 5 * time.Second, Slowest: 12 * time.Second}
	holds := []recommend.Hold{
		{Reason: recommend.LargeSpread, Concurrency: 1, Spread: spread}, {Reason: recommend.LargeSpread, Concurrency: 4, Spread: spread},
	}
	for language, wants := range map[Language][]string{
		English: {"  - [single] startup times vary too much: 5.000s to 12.000s\n", "  - [4 concurrent] the slowest times of each run vary too much: 5.000s to 12.000s\n"},
		Korean:  {"  - [단독] 준비 시간의 편차가 큽니다: 5.000초~12.000초\n", "  - [4개 동시] 회차별 최댓값의 편차가 큽니다: 5.000초~12.000초\n"},
	} {
		got := render(t, language, func(c *Console) { c.Held(measure.Config{Concurrency: 4}, holds) })
		for _, want := range wants {
			if !strings.Contains(got, want) {
				t.Errorf("%s: Held() =\n%s\nwant %q", language, got, want)
			}
		}
	}
}

// 더 늘릴 수 없으면 횟수를 늘리라고 안내하지 않는다.
func TestFewSamplesNote(t *testing.T) {
	report := reportOf(ready(time.Second), ready(time.Second), ready(time.Second))
	probe, _ := recommend.Startup(report)
	for language, note := range map[Language]string{
		English: "note: these runs may have missed an occasional slow start",
		Korean:  "참고: 이번 측정에서 드물게 발생하는 느린 시작을 놓쳤을 수 있습니다",
	} {
		for _, moreRuns := range []bool{true, false} {
			got := render(t, language, func(c *Console) { c.Recommendation(report.Config, probe, moreRuns) })
			if strings.Count(got, note) != 1 || strings.Contains(got, "--runs") != moreRuns {
				t.Errorf("%s: Recommendation() =\n%s\nwant one note, --runs shown %v", language, got, moreRuns)
			}
		}
	}
}

func TestComparisonSkipped(t *testing.T) {
	timedOut := measure.StartupResult{Outcome: measure.TimedOut}
	report := reportOf(timedOut, timedOut, timedOut)
	report.Config.Concurrency = 4
	for language, want := range map[Language]string{
		English: "[4 concurrent] skipped all 3 runs because no single run succeeded\n",
		Korean:  "[4개 동시] 단독으로 성공한 회차가 없어 3회를 모두 생략했습니다\n",
	} {
		if got := render(t, language, func(c *Console) { c.Summary(report) }); !strings.HasSuffix(got, want) {
			t.Errorf("%s: Summary() =\n%s\nwant to end with %q", language, got, want)
		}
	}
}

func TestRoundOutput(t *testing.T) {
	cfg := measure.Config{Concurrency: 4}
	exitedLater, suspect := ready(2*time.Second), ready(3*time.Second)
	exitedLater.ExitedAfterReady, exitedLater.ExitCode, exitedLater.OOMKilled = true, 137, true
	suspect.ReadyAfter = 10 * time.Second
	timedOut := measure.StartupResult{Outcome: measure.TimedOut, LastStatus: 503}
	exited := measure.StartupResult{Outcome: measure.Exited, ExitCode: 1}

	tests := []struct {
		name       string
		round      measure.Round
		want       string
		wantStderr string
	}{
		{name: "single", round: measure.Round{Results: []measure.StartupResult{ready(time.Second)}}, want: "[single] run 2/3: ready after 1.000s (HTTP 200, host elapsed 1.100s)\n"},
		{
			name: "all ready", round: groupOf(ready(2*time.Second), ready(time.Second), ready(3*time.Second), ready(2*time.Second)),
			want: "[4 concurrent] run 2/3: 4 of 4 ready, 1.000s to 3.000s (start gap 0.150s)\n",
		},
		{
			name: "mixed", round: groupOf(ready(2*time.Second), timedOut, exitedLater, exited),
			want: "[4 concurrent] run 2/3: 2 of 4 ready, 2.000s to 2.000s (start gap 0.150s)\n" +
				"  container 2: app did not become ready within the maximum wait, last HTTP status: 503\n" +
				"  container 3: app became ready but was no longer running at the final check (exit code 137), docker reported an out-of-memory kill\n" +
				"  container 4: app exited before becoming ready (exit code 1)\n",
		},
		{
			name: "none ready", round: groupOf(exited, exited, exited, exited),
			want: "[4 concurrent] run 2/3: 0 of 4 ready (start gap 0.150s)\n" +
				"  container 1: app exited before becoming ready (exit code 1)\n" +
				"  container 2: app exited before becoming ready (exit code 1)\n" +
				"  container 3: app exited before becoming ready (exit code 1)\n" +
				"  container 4: app exited before becoming ready (exit code 1)\n",
		},
		{
			name: "started apart", round: groupOf(ready(100*time.Millisecond), ready(time.Second), ready(time.Second), ready(time.Second)),
			want:       "[4 concurrent] run 2/3: 4 of 4 ready, 0.100s to 1.000s (start gap 0.150s)\n",
			wantStderr: "[4 concurrent] warning: run 2: a container became ready before the last one had started; not counted as ready\n",
		},
		{
			// 같은 원인이면 컨테이너 번호를 묶어 한 번만 알린다.
			name: "clock suspect", round: groupOf(suspect, suspect, ready(time.Second), ready(time.Second)),
			want:       "[4 concurrent] run 2/3: 4 of 4 ready, 1.000s to 10.000s (start gap 0.150s)\n",
			wantStderr: "[4 concurrent] warning: run 2, container 1, 2: container and host clocks may differ; not used in statistics\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			New(&stdout, &stderr, English).Round(cfg, 2, 3, tt.round)
			if stdout.String() != tt.want || stderr.String() != tt.wantStderr {
				t.Errorf("stdout =\n%s\nstderr =\n%s\nwant\n%s\nand\n%s", stdout.String(), stderr.String(), tt.want, tt.wantStderr)
			}
		})
	}
}

// 일부 컨테이너만 통계에서 빠지면 어느 것인지 알리고 나머지는 그대로 쓴다.
func TestExcludedContainerIsNamed(t *testing.T) {
	wrongCPU := ready(2 * time.Second)
	wrongCPU.CPUUnconfirmed = true
	round := groupOf(ready(time.Second), wrongCPU, ready(time.Second), ready(time.Second))
	report := reportOf(ready(time.Second))
	report.Config.Concurrency, report.Concurrent = 4, measure.Rounds{round}

	for language, want := range map[Language][]string{
		English: {"[4 concurrent] warning: run 1, container 2: docker settings do not match the requested cpu limit; not used in statistics\n", "excluded from statistics: 1\n", "(samples: 3)"},
		Korean:  {"[4개 동시] 경고: 1회차 컨테이너 2: Docker 설정이 요청한 CPU 제한과 달라 통계에서 제외합니다\n", "준비 성공 컨테이너: 1개\n", "(표본 3개)"},
	} {
		var stdout, stderr bytes.Buffer
		console := New(&stdout, &stderr, language)
		console.Round(report.Config, 1, 1, round)
		console.Summary(report)
		if stderr.String() != want[0] || !strings.Contains(stdout.String(), want[1]) || !strings.Contains(stdout.String(), want[2]) {
			t.Errorf("%s: stdout =\n%s\nstderr = %q, want %q", language, stdout.String(), stderr.String(), want)
		}
	}
}

// 시작이 겹치지 않은 회차만 있으면 통계는 보여주되 동시 시작의 배수로 표시하지 않는다.
func TestSummaryOmitsRatioWithoutOverlap(t *testing.T) {
	apart := groupOf(ready(100*time.Millisecond), ready(100*time.Millisecond), ready(100*time.Millisecond), ready(100*time.Millisecond))
	report := reportOf(ready(time.Second), ready(time.Second), ready(time.Second))
	report.Config.Concurrency, report.Concurrent = 4, measure.Rounds{apart, apart, apart}
	got := render(t, English, func(c *Console) { c.Summary(report) })
	if !strings.Contains(got, "[4 concurrent] runs: 3 requested, 3 completed, 0 ready, 3 failed") || !strings.Contains(got, "(samples: 12)") || strings.Contains(got, "times the single") {
		t.Errorf("Summary() =\n%s\nwant statistics without a ratio", got)
	}
}

func TestHeldOutputShowsCondition(t *testing.T) {
	holds := []recommend.Hold{
		{Reason: recommend.AppTimedOut, Concurrency: 1}, {Reason: recommend.AppTimedOut, Concurrency: 4}, {Reason: recommend.CPUNotSpecified},
	}
	const want = `
no startupProbe recommendation:
  - [single] the app did not become ready within the maximum wait
      check the port, path, and dependent services; only HTTP GET checks are supported
      if the app starts slowly, measure again with a longer --max-wait
  - [4 concurrent] the app did not become ready within the maximum wait
      check the port, path, and dependent services; only HTTP GET checks are supported
      if the app starts slowly, measure again with a longer --max-wait
  - the cpu condition is unknown
      set --cpu to a limit or none
`
	if got := render(t, English, func(c *Console) { c.Held(measure.Config{Concurrency: 4}, holds) }); got != want {
		t.Errorf("Held() =\n%s\nwant\n%s", got, want)
	}
}

// 메모리 안내는 사유 바로 아래에, 다른 점검보다 먼저 표시한다.
func TestHeldOutputMemoryAdvice(t *testing.T) {
	limited := reportOf().Config
	unlimited := limited
	unlimited.Limits.MemoryBytes.Value = 0
	tests := []struct {
		name     string
		cfg      measure.Config
		evidence recommend.MemoryEvidence
		want     map[Language]string
	}{
		{name: "reported", cfg: limited, evidence: recommend.OOMReported, want: map[Language]string{
			English: `
      docker reported an out-of-memory kill
      check the memory settings of the container (--memory 768Mi) and the available memory of the docker host`,
			Korean: `
      Docker가 메모리 부족에 따른 종료를 보고했습니다
      컨테이너의 메모리 설정(--memory 768Mi)과 장비의 가용 메모리를 확인하세요`,
		}},
		{name: "reported without a limit", cfg: unlimited, evidence: recommend.OOMReported, want: map[Language]string{
			English: `
      docker reported an out-of-memory kill
      check the memory settings of the container and the available memory of the docker host`,
			Korean: `
      Docker가 메모리 부족에 따른 종료를 보고했습니다
      컨테이너의 메모리 설정과 장비의 가용 메모리를 확인하세요`,
		}},
		{name: "exit code only", cfg: limited, evidence: recommend.ExitedWith137, want: map[Language]string{
			English: `
      the exit code is 137
      check whether the app ran out of memory (--memory 768Mi) or was killed from outside`,
			Korean: `
      종료 코드가 137입니다
      메모리 부족(--memory 768Mi)이나 외부 강제 종료가 있었는지 확인하세요`,
		}},
		{name: "no evidence", cfg: limited, want: map[Language]string{English: "", Korean: ""}},
	}
	frame := map[Language][2]string{
		English: {"\nno startupProbe recommendation:\n  - the app exited before becoming ready", "\n      check the port, path, and dependent services\n"},
		Korean:  {"\nstartupProbe 추천을 보류합니다:\n  - 앱이 준비되기 전에 종료됐습니다", "\n      포트, 경로, 의존 서비스를 점검하세요\n"},
	}

	for _, tt := range tests {
		for language, advice := range tt.want {
			t.Run(tt.name+"/"+string(language), func(t *testing.T) {
				holds := []recommend.Hold{{Reason: recommend.AppExited, Concurrency: 1, Memory: tt.evidence}}
				want := frame[language][0] + advice + frame[language][1]
				if got := render(t, language, func(c *Console) { c.Held(tt.cfg, holds) }); got != want {
					t.Errorf("Held() =\n%s\nwant\n%s", got, want)
				}
			})
		}
	}
}

func TestConcurrencyWarnings(t *testing.T) {
	limit := func(value int64) measure.Limits {
		return measure.Limits{MemoryBytes: measure.Limit{Specified: true, Value: value}}
	}
	tests := []struct {
		name        string
		concurrency int
		limits      measure.Limits
		hostMemory  int64
		hostErr     error
		want        []string
		wantNot     []string
	}{
		{name: "single only", concurrency: 1, limits: limit(8 << 30), hostMemory: 4 << 30, want: []string{"measuring api:local (runs 3,"}, wantNot: []string{"concurrent", "memory limit"}},
		{
			name: "fits exactly", concurrency: 4, limits: limit(1 << 30), hostMemory: 4 << 30,
			want: []string{"up to 4 containers", "15 containers in total, at most 4 at once"}, wantNot: []string{"memory limit"},
		},
		{name: "one byte short", concurrency: 4, limits: limit(1 << 30), hostMemory: 4<<30 - 1, want: []string{"4 x 1Gi", "was not checked"}},
		{name: "sum overflows", concurrency: 10, limits: limit(1 << 62), hostMemory: 8 << 30, want: []string{"memory limits add up"}},
		{name: "no limit", concurrency: 4, limits: limit(0), hostMemory: 4 << 30, want: []string{"without a memory limit, 4 containers"}, wantNot: []string{"add up"}},
		{name: "unknown host", concurrency: 4, limits: limit(1 << 40), hostErr: errors.New("info failed"), wantNot: []string{"add up"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := measure.Config{Image: "api:local", Concurrency: tt.concurrency, Limits: tt.limits}
			var stdout, stderr bytes.Buffer
			console := New(&stdout, &stderr, English)
			console.Start(cfg, 3)
			console.Checked(cfg, measure.Target{HostMemory: tt.hostMemory, HostError: tt.hostErr})
			for _, want := range tt.want {
				if !strings.Contains(stderr.String(), want) {
					t.Errorf("stderr = %q, want %q", stderr.String(), want)
				}
			}
			for _, unwanted := range tt.wantNot {
				if strings.Contains(stderr.String(), unwanted) {
					t.Errorf("stderr = %q, want no %q", stderr.String(), unwanted)
				}
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty", stdout.String())
			}
		})
	}
}

func TestErrorListsEveryContainerToCheck(t *testing.T) {
	var stdout, stderr bytes.Buffer
	New(&stdout, &stderr, English).Error(errors.Join(
		&measure.CleanupError{Container: "a", RunID: "run-a", Err: errors.New("failed")},
		&measure.CleanupError{Container: "b", RunID: "run-b", Err: errors.New("failed")},
	))
	const want = `check whether the container remains or is still running:
  docker ps --all --filter label=io.kube-dryfit.run-id=run-a
  docker ps --all --filter label=io.kube-dryfit.run-id=run-b
`
	if !strings.HasSuffix(stderr.String(), want) {
		t.Errorf("stderr = %q, want to end with %q", stderr.String(), want)
	}
}
