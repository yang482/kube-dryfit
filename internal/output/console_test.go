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

# 단독 실행 기준, 동시 시작 미검증
# CPU 500m, 메모리 768Mi, 단독 실행 최댓값 39.400초
` + fields},
	}

	for _, tt := range tests {
		t.Run(string(tt.language), func(t *testing.T) {
			got := render(t, tt.language, func(c *Console) {
				c.Summary(report)
				c.Recommendation(report.Config, probe)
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
				c.Recommendation(report.Config, probe)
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
	english := render(t, English, func(c *Console) { c.Held(holds) })
	korean := render(t, Korean, func(c *Console) { c.Held(holds) })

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
		"fewer than 3 runs became ready; measure at least 3 runs",
		"5.000s to 12.500s, difference 7.500s, ratio 2.50 (held at 5.000s or more and 2 times or more)",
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
			name:   "exited",
			result: measure.StartupResult{Outcome: measure.Exited, ExitCode: 7, LastError: errors.New("EOF")},
			want:   "run 1/3: app exited before becoming ready (exit code 7), last HTTP error: EOF\n",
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
			New(&stdout, &stderr, English).Run(1, 3, tt.result)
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
