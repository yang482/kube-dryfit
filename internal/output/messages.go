package output

import "github.com/yang482/kube-dryfit/internal/recommend"

type key int

const (
	secondsFormat key = iota
	warnTestData
	warnKeepFailed
	measuring
	runLine
	runReady
	runExited
	runTimedOut
	lastError
	lastStatus
	warnClock
	warnCPU
	warnMemory
	imageLine
	hostLine
	limitsLine
	networkLine
	envFileLine
	runsLine
	excludedLine
	statsLine
	noSamples
	notSpecified
	unlimited
	singleInstance
	recommendation
	basisLine
	yamlBasis
	held
	keptContainer
	interrupted
	errorLine
	checkContainer
	keyCount
)

// minRunsPlaceholder는 보류 사유 문구에서 최소 성공 횟수로 바뀐다.
const minRunsPlaceholder = "{minReadyRuns}"

type catalog struct {
	text    map[key]string
	reasons map[recommend.Reason]string
}

var catalogs = map[Language]catalog{
	English: {
		text: map[key]string{
			secondsFormat:  "%.3fs",
			warnTestData:   "warning: starting the app can change data; use test databases and message queues only",
			warnKeepFailed: "warning: a container kept by --keep-failed can contain environment variables and logs",
			measuring:      "measuring %s (runs %d, max wait %s per run)",
			runLine:        "run %d/%d: %s",
			runReady:       "ready after %s (HTTP %d, host elapsed %s)",
			runExited:      "app exited before becoming ready (exit code %d)",
			runTimedOut:    "app did not become ready within the maximum wait",
			lastError:      ", last HTTP error: %v",
			lastStatus:     ", last HTTP status: %d",
			warnClock:      "warning: run %d: container and host clocks may differ; not used in statistics",
			warnCPU:        "warning: run %d: docker settings do not match the requested cpu limit; not used in statistics",
			warnMemory:     "warning: run %d: docker settings do not match the requested memory limit without swap; not used in statistics",
			imageLine:      "image: %s (%s, %s)",
			hostLine:       "environment: %s on %s, %d CPUs, %s memory",
			limitsLine:     "requested limits: cpu %s, memory %s",
			networkLine:    "network: %s",
			envFileLine:    "env file: used",
			runsLine:       "runs: %d requested, %d completed, %d ready, %d failed",
			excludedLine:   "ready runs excluded from statistics: %d",
			statsLine:      "startup time: min %s, median %s, max %s (samples: %d)",
			noSamples:      "startup time: no usable samples",
			notSpecified:   "not specified",
			unlimited:      "none",
			singleInstance: "Single-instance measurement; concurrent startup not verified",
			recommendation: "startupProbe recommendation: %s",
			basisLine:      "basis: slowest run %[1]s; max(%[1]s x %[2]d, %[3]s) = %[4]s; rounded up to %[5]ds x %[6]d = %[7]ds",
			yamlBasis:      "CPU %s, memory %s, slowest single-instance run %s",
			held:           "no startupProbe recommendation:",
			keptContainer:  "kept stopped container %[1]s\n  view logs: docker logs %[1]s\n  remove:    docker rm -v %[1]s",
			interrupted:    "interrupted; no measurement container was left behind",
			errorLine:      "error: %v",
			checkContainer: "check whether the container remains or is still running:\n  docker ps --all --filter label=%s=%s",
		},
		reasons: map[recommend.Reason]string{
			recommend.AppExited:          "the app exited before becoming ready; check the port, path, and dependent services",
			recommend.AppTimedOut:        "the app did not become ready within the maximum wait; check the port, path, and dependent services",
			recommend.Redirected:         "the path returned a redirect; check whether it leads elsewhere, such as a login page",
			recommend.CPUNotSpecified:    "the cpu condition is unknown; set --cpu to a limit or none",
			recommend.MemoryNotSpecified: "the memory condition is unknown; set --memory to a limit or none",
			recommend.TooFewReadyRuns:    "fewer than {minReadyRuns} runs became ready; measure at least {minReadyRuns} runs",
			recommend.LargeSpread:        "startup times vary too much; compare the first run with later runs and check for resource contention",
			recommend.LimitMismatch:      "docker settings did not match the requested limits; check the environment and measure again",
			recommend.ClockSuspect:       "container and host clocks may differ; check time synchronization and measure again",
		},
	},
	Korean: {
		text: map[key]string{
			secondsFormat:  "%.3f초",
			warnTestData:   "경고: 앱을 시작하는 것만으로 데이터가 바뀔 수 있습니다. 테스트용 DB와 메시지 큐만 사용하세요",
			warnKeepFailed: "경고: --keep-failed로 남긴 컨테이너에는 환경 변수와 로그가 남을 수 있습니다",
			measuring:      "%s 측정 중 (%d회, 회차마다 최대 %s 대기)",
			runLine:        "%d/%d회: %s",
			runReady:       "%s 만에 준비됨 (HTTP %d, 호스트 기준 %s)",
			runExited:      "앱이 준비되기 전에 종료됨 (종료 코드 %d)",
			runTimedOut:    "앱이 최대 대기 시간 안에 준비되지 않음",
			lastError:      ", 마지막 HTTP 오류: %v",
			lastStatus:     ", 마지막 HTTP 상태: %d",
			warnClock:      "경고: %d회차: 컨테이너와 호스트의 시계가 어긋난 것으로 보여 통계에서 제외합니다",
			warnCPU:        "경고: %d회차: Docker 설정이 요청한 CPU 제한과 달라 통계에서 제외합니다",
			warnMemory:     "경고: %d회차: Docker 설정이 요청한 메모리 제한(스왑 없음)과 달라 통계에서 제외합니다",
			imageLine:      "이미지: %s (%s, %s)",
			hostLine:       "측정 환경: %s, %s, CPU %d개, 메모리 %s",
			limitsLine:     "요청한 제한: CPU %s, 메모리 %s",
			networkLine:    "네트워크: %s",
			envFileLine:    "환경 변수 파일: 사용함",
			runsLine:       "측정 횟수: 요청 %d회, 완료 %d회, 준비 성공 %d회, 실패 %d회",
			excludedLine:   "통계에서 제외한 준비 성공 회차: %d회",
			statsLine:      "준비 시간: 최솟값 %s, 중앙값 %s, 최댓값 %s (표본 %d개)",
			noSamples:      "준비 시간: 쓸 수 있는 표본 없음",
			notSpecified:   "지정 안 함",
			unlimited:      "제한 없음",
			singleInstance: "단독 실행 기준, 동시 시작 미검증",
			recommendation: "startupProbe 추천: %s",
			basisLine:      "계산 근거: 단독 실행 최댓값 %[1]s, max(%[1]s x %[2]d, %[3]s) = %[4]s, 올림하여 %[5]d초 x %[6]d회 = %[7]d초",
			yamlBasis:      "CPU %s, 메모리 %s, 단독 실행 최댓값 %s",
			held:           "startupProbe 추천을 보류합니다:",
			keptContainer:  "중지한 컨테이너를 남겼습니다: %[1]s\n  로그 확인: docker logs %[1]s\n  삭제:      docker rm -v %[1]s",
			interrupted:    "중단했습니다. 측정용 컨테이너는 남아 있지 않습니다",
			errorLine:      "오류: %v",
			checkContainer: "컨테이너가 남아 있거나 실행 중인지 확인하세요:\n  docker ps --all --filter label=%s=%s",
		},
		reasons: map[recommend.Reason]string{
			recommend.AppExited:          "앱이 준비되기 전에 종료됐습니다. 포트, 경로, 의존 서비스를 점검하세요",
			recommend.AppTimedOut:        "앱이 최대 대기 시간 안에 준비되지 않았습니다. 포트, 경로, 의존 서비스를 점검하세요",
			recommend.Redirected:         "경로가 리다이렉트를 반환했습니다. 로그인 등 다른 경로로 이동하는지 확인하세요",
			recommend.CPUNotSpecified:    "CPU 조건을 알 수 없습니다. --cpu에 제한값이나 none을 지정하세요",
			recommend.MemoryNotSpecified: "메모리 조건을 알 수 없습니다. --memory에 제한값이나 none을 지정하세요",
			recommend.TooFewReadyRuns:    "준비에 성공한 회차가 {minReadyRuns}회보다 적습니다. {minReadyRuns}회 이상 측정하세요",
			recommend.LargeSpread:        "준비 시간의 편차가 큽니다. 첫 실행과 이후 실행을 비교하고 자원 경합을 확인하세요",
			recommend.LimitMismatch:      "Docker 설정이 요청한 자원 제한과 다릅니다. 실행 환경을 확인한 뒤 다시 측정하세요",
			recommend.ClockSuspect:       "컨테이너와 호스트의 시계가 어긋난 것으로 보입니다. 시각 동기화를 확인한 뒤 다시 측정하세요",
		},
	},
}
