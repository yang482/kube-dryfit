package output

import "github.com/yang482/kube-dryfit/internal/recommend"

type key int

const (
	secondsFormat key = iota
	warnTestData
	warnKeepFailed
	warnConcurrent
	warnNoMemoryLimit
	warnHostMemory
	measuring
	measuringBoth
	singleLabel
	concurrentLabel
	runLine
	runReady
	runExitedAfterReady
	runExited
	runTimedOut
	groupReady
	groupNoneReady
	containerLine
	exitedAfterReady
	oomReported
	oomUnconfirmed
	lastError
	lastStatus
	runPosition
	containerPosition
	warnClock
	warnCPU
	warnMemory
	warnStartedApart
	warnHost
	imageLine
	hostLine
	limitsLine
	networkLine
	envFileLine
	runsLine
	excludedLine
	excludedContainers
	skippedLine
	slowdownLine
	statsLine
	noSamples
	slowestOnce
	slowestRange
	unevenRounds
	startupTimes
	slowestTimes
	notSpecified
	unknown
	unlimited
	singleInstance
	comparedScope
	recommendation
	basisLine
	fewSamples
	fewSamplesMoreRuns
	basisSingle
	sourceSingle
	sourceConcurrent
	sourceSingleSlower
	sourceEqual
	yamlBasis
	held
	adviseOOM
	advise137
	memoryLimitNote
	keptContainer
	interrupted
	errorLine
	checkContainer
	keyCount
)

type catalog struct {
	text map[key]string
	// reasons의 첫 줄은 사유이고, 나머지 줄은 근거와 확인할 내용이다.
	// reasons의 {이름}은 표시할 때 추천 패키지의 기준과 측정값으로 바뀐다.
	reasons map[recommend.Reason]string
}

var catalogs = map[Language]catalog{
	English: {
		text: map[key]string{
			secondsFormat:       "%.3fs",
			warnTestData:        "warning: starting the app can change data; use test databases and message queues only",
			warnKeepFailed:      "warning: a container kept by --keep-failed can contain environment variables and logs",
			warnConcurrent:      "warning: up to %d containers connect to the same test services at once",
			warnNoMemoryLimit:   "warning: without a memory limit, %d containers together can use all memory of the docker host",
			warnHostMemory:      "warning: memory limits add up to %d x %s, more than the total memory of the docker host (%s); memory currently in use was not checked",
			measuringBoth:       "measuring %[1]s: %[2]d single runs, then %[2]d runs of %[3]d containers started together (%[4]d containers in total, at most %[3]d at once, max wait %[5]s per container)",
			singleLabel:         "[single] ",
			concurrentLabel:     "[%d concurrent] ",
			groupReady:          "%d of %d ready, %s to %s (start gap %s)",
			groupNoneReady:      "0 of %d ready (start gap %s)",
			containerLine:       "  container %d: %s",
			exitedAfterReady:    "app became ready but was no longer running at the final check (exit code %d)",
			warnStartedApart:    "warning: %s: a container became ready before the last one had started; not counted as ready",
			excludedContainers:  "ready containers excluded from statistics: %d",
			skippedLine:         "skipped all %d runs because no single run succeeded",
			slowdownLine:        "median with %d started together is %.1f times the single median (ready runs only)",
			comparedScope:       "Measured single and %d concurrent starts; other counts not verified",
			basisSingle:         "slowest run %s",
			sourceSingle:        "slowest single-instance run %s",
			sourceConcurrent:    "slowest with %d concurrent starts %s",
			sourceSingleSlower:  "slowest single-instance run %[2]s (slower than %[1]d concurrent starts)",
			sourceEqual:         "slowest %[2]s (same for single and %[1]d concurrent starts)",
			oomReported:         ", docker reported an out-of-memory kill",
			oomUnconfirmed:      ", could not check whether it ran out of memory",
			adviseOOM:           "docker reported an out-of-memory kill\ncheck the memory settings of the container%s and the available memory of the docker host",
			advise137:           "the exit code is 137\ncheck whether the app ran out of memory%s or was killed from outside",
			memoryLimitNote:     " (--memory %s)",
			measuring:           "measuring %s (runs %d, max wait %s per run)",
			runLine:             "run %d/%d: %s",
			runReady:            "ready after %s (HTTP %d, host elapsed %s)",
			runExitedAfterReady: ", but no longer running at the final check (exit code %d)",
			runExited:           "app exited before becoming ready (exit code %d)",
			runTimedOut:         "app did not become ready within the maximum wait",
			lastError:           ", last HTTP error: %v",
			lastStatus:          ", last HTTP status: %d",
			runPosition:         "run %d",
			containerPosition:   "run %d, container %s",
			warnClock:           "warning: %s: container and host clocks may differ; not used in statistics",
			warnCPU:             "warning: %s: docker settings do not match the requested cpu limit; not used in statistics",
			warnMemory:          "warning: %s: docker settings do not match the requested memory limit without swap; not used in statistics",
			imageLine:           "image: %s (%s, %s)",
			hostLine:            "environment: %s on %s, CPUs %s, memory %s",
			limitsLine:          "requested limits: cpu %s, memory %s",
			networkLine:         "network: %s",
			envFileLine:         "env file: used",
			runsLine:            "runs: %d requested, %d completed, %d ready, %d failed",
			excludedLine:        "ready runs excluded from statistics: %d",
			statsLine:           "startup time: min %s, median %s, max %s (samples: %d)",
			noSamples:           "startup time: no usable samples",
			slowestOnce:         "slowest time per run: %s (1 run)",
			slowestRange:        "slowest time per run: %s to %s (%d runs)",
			unevenRounds:        "warning: containers started together became ready at very different times in %d of %d runs (run %d: %s to %s)\n    startup can take longer when more start together; measure with the number you expect to start together",
			startupTimes:        "startup times",
			slowestTimes:        "the slowest times of each run",
			fewSamples:          "note: these runs may have missed an occasional slow start",
			fewSamplesMoreRuns:  "note: these runs may have missed an occasional slow start; more --runs make it easier to find",
			notSpecified:        "not specified",
			unknown:             "unknown",
			warnHost:            "warning: could not read the cpu count and memory of the docker host: %v",
			unlimited:           "none",
			singleInstance:      "Single-instance measurement; concurrent startup not verified",
			recommendation:      "startupProbe recommendation: %s",
			basisLine:           "basis: %s; max(%s x %d, %s) = %s; rounded up to %ds x %d = %ds",
			yamlBasis:           "CPU %s, memory %s, %s",
			held:                "no startupProbe recommendation:",
			keptContainer:       "kept stopped container %[1]s\n  view logs: docker logs %[1]s\n  remove:    docker rm -v %[1]s",
			interrupted:         "interrupted; no measurement container was left behind",
			errorLine:           "error: %v",
			checkContainer:      "check whether the container remains or is still running:",
		},
		reasons: map[recommend.Reason]string{
			recommend.AppExited:          "the app exited before becoming ready\ncheck the port, path, and dependent services",
			recommend.AppTimedOut:        "the app did not become ready within the maximum wait\ncheck the port, path, and dependent services; only HTTP GET checks are supported\nif the app starts slowly, measure again with a longer --max-wait",
			recommend.ExitedAfterReady:   "the app became ready but was no longer running at the final check\ncheck memory and the connection limits of dependent services",
			recommend.StartedApart:       "a container became ready before the last one had started, so the starts did not overlap\ncheck the load on the docker host and measure again",
			recommend.Redirected:         "the path returned a redirect\ncheck whether it leads elsewhere, such as a login page",
			recommend.CPUNotSpecified:    "the cpu condition is unknown\nset --cpu to a limit or none",
			recommend.MemoryNotSpecified: "the memory condition is unknown\nset --memory to a limit or none",
			recommend.TooFewReadyRuns:    "fewer than {minReadyRuns} runs became ready\nmeasure at least {minReadyRuns} runs",
			recommend.LargeSpread:        "{times} vary too much: {fastest} to {slowest}\ndifference {difference}, ratio {ratio} (held at {heldDifference} or more and {heldRatio} times or more)\ncompare the first run with later runs and check for resource contention",
			recommend.LimitMismatch:      "docker settings did not match the requested limits\ncheck the environment and measure again",
			recommend.ClockSuspect:       "container and host clocks may differ\ncheck time synchronization and measure again",
		},
	},
	Korean: {
		text: map[key]string{
			secondsFormat:       "%.3f초",
			warnTestData:        "경고: 앱을 시작하는 것만으로 데이터가 바뀔 수 있습니다. 테스트용 DB와 메시지 큐만 사용하세요",
			warnKeepFailed:      "경고: --keep-failed로 남긴 컨테이너에는 환경 변수와 로그가 남을 수 있습니다",
			warnConcurrent:      "경고: 같은 테스트 서비스에 컨테이너 최대 %d개가 함께 접속합니다",
			warnNoMemoryLimit:   "경고: 메모리 제한이 없어 컨테이너 %d개가 Docker 장비의 메모리를 모두 쓸 수 있습니다",
			warnHostMemory:      "경고: 메모리 제한의 합(%d개 x %s)이 Docker 장비의 전체 메모리(%s)보다 큽니다. 지금 쓰고 있는 메모리는 확인하지 않았습니다",
			measuringBoth:       "%[1]s 측정 중: 단독 %[2]d회, 이어서 %[3]d개 동시 %[2]d회 (컨테이너 모두 %[4]d개, 동시에 최대 %[3]d개, 컨테이너마다 최대 %[5]s 대기)",
			singleLabel:         "[단독] ",
			concurrentLabel:     "[%d개 동시] ",
			groupReady:          "%[2]d개 중 %[1]d개 준비됨, %[3]s~%[4]s (시작 간격 %[5]s)",
			groupNoneReady:      "%d개 중 0개 준비됨 (시작 간격 %s)",
			containerLine:       "  컨테이너 %d: %s",
			exitedAfterReady:    "앱이 준비됐지만 마지막 상태 확인 때는 종료돼 있었음 (종료 코드 %d)",
			warnStartedApart:    "경고: %s: 마지막 컨테이너가 시작하기 전에 먼저 준비된 컨테이너가 있어 성공으로 세지 않습니다",
			excludedContainers:  "통계에서 제외한 준비 성공 컨테이너: %d개",
			skippedLine:         "단독으로 성공한 회차가 없어 %d회를 모두 생략했습니다",
			slowdownLine:        "%d개를 함께 시작하면 중앙값이 단독의 %.1f배입니다 (준비에 성공한 회차 기준)",
			comparedScope:       "단독 및 %d개 동시 시작 측정, 그 외 동시 수 미검증",
			basisSingle:         "단독 실행 최댓값 %s",
			sourceSingle:        "단독 실행 최댓값 %s",
			sourceConcurrent:    "%d개 동시 시작 최댓값 %s",
			sourceSingleSlower:  "단독 실행 최댓값 %[2]s (%[1]d개 동시 시작보다 느림)",
			sourceEqual:         "최댓값 %[2]s (단독과 %[1]d개 동시 시작이 같음)",
			oomReported:         ", Docker가 메모리 부족을 보고함",
			oomUnconfirmed:      ", 메모리 부족 여부는 확인하지 못함",
			adviseOOM:           "Docker가 메모리 부족에 따른 종료를 보고했습니다\n컨테이너의 메모리 설정%s과 장비의 가용 메모리를 확인하세요",
			advise137:           "종료 코드가 137입니다\n메모리 부족%s이나 외부 강제 종료가 있었는지 확인하세요",
			memoryLimitNote:     "(--memory %s)",
			measuring:           "%s 측정 중 (%d회, 회차마다 최대 %s 대기)",
			runLine:             "%d/%d회: %s",
			runReady:            "%s 만에 준비됨 (HTTP %d, 호스트 기준 %s)",
			runExitedAfterReady: ", 마지막 상태 확인 때는 종료돼 있었음 (종료 코드 %d)",
			runExited:           "앱이 준비되기 전에 종료됨 (종료 코드 %d)",
			runTimedOut:         "앱이 최대 대기 시간 안에 준비되지 않음",
			lastError:           ", 마지막 HTTP 오류: %v",
			lastStatus:          ", 마지막 HTTP 상태: %d",
			runPosition:         "%d회차",
			containerPosition:   "%d회차 컨테이너 %s",
			warnClock:           "경고: %s: 컨테이너와 호스트의 시계가 어긋난 것으로 보여 통계에서 제외합니다",
			warnCPU:             "경고: %s: Docker 설정이 요청한 CPU 제한과 달라 통계에서 제외합니다",
			warnMemory:          "경고: %s: Docker 설정이 요청한 메모리 제한(스왑 없음)과 달라 통계에서 제외합니다",
			imageLine:           "이미지: %s (%s, %s)",
			hostLine:            "측정 환경: %s, %s, CPU 수 %s, 메모리 %s",
			limitsLine:          "요청한 제한: CPU %s, 메모리 %s",
			networkLine:         "네트워크: %s",
			envFileLine:         "환경 변수 파일: 사용함",
			runsLine:            "측정 횟수: 요청 %d회, 완료 %d회, 준비 성공 %d회, 실패 %d회",
			excludedLine:        "통계에서 제외한 준비 성공 회차: %d회",
			statsLine:           "준비 시간: 최솟값 %s, 중앙값 %s, 최댓값 %s (표본 %d개)",
			noSamples:           "준비 시간: 쓸 수 있는 표본 없음",
			slowestOnce:         "회차별 최댓값: %s (1회)",
			slowestRange:        "회차별 최댓값: %s~%s (%d회)",
			unevenRounds:        "경고: %[2]d회 중 %[1]d회에서 함께 시작한 컨테이너의 준비 시간이 크게 달랐습니다 (%[3]d회차 %[4]s~%[5]s)\n    함께 시작하는 수가 늘면 더 오래 걸릴 수 있습니다. 배포할 때 함께 시작할 수로 측정하세요",
			startupTimes:        "준비 시간",
			slowestTimes:        "회차별 최댓값",
			fewSamples:          "참고: 이번 측정에서 드물게 발생하는 느린 시작을 놓쳤을 수 있습니다",
			fewSamplesMoreRuns:  "참고: 이번 측정에서 드물게 발생하는 느린 시작을 놓쳤을 수 있습니다. --runs를 늘리면 찾을 가능성이 커집니다",
			notSpecified:        "지정 안 함",
			unknown:             "알 수 없음",
			warnHost:            "경고: Docker가 실행되는 장비의 CPU 수와 메모리를 조회하지 못했습니다: %v",
			unlimited:           "제한 없음",
			singleInstance:      "단독 실행 기준, 동시 시작 미검증",
			recommendation:      "startupProbe 추천: %s",
			basisLine:           "계산 근거: %s, max(%s x %d, %s) = %s, 올림하여 %d초 x %d회 = %d초",
			yamlBasis:           "CPU %s, 메모리 %s, %s",
			held:                "startupProbe 추천을 보류합니다:",
			keptContainer:       "중지한 컨테이너를 남겼습니다: %[1]s\n  로그 확인: docker logs %[1]s\n  삭제:      docker rm -v %[1]s",
			interrupted:         "중단했습니다. 측정용 컨테이너는 남아 있지 않습니다",
			errorLine:           "오류: %v",
			checkContainer:      "컨테이너가 남아 있거나 실행 중인지 확인하세요:",
		},
		reasons: map[recommend.Reason]string{
			recommend.AppExited:          "앱이 준비되기 전에 종료됐습니다\n포트, 경로, 의존 서비스를 점검하세요",
			recommend.AppTimedOut:        "앱이 최대 대기 시간 안에 준비되지 않았습니다\n포트, 경로, 의존 서비스를 점검하세요. HTTP GET 검사만 지원합니다\n시작이 느린 앱이면 --max-wait를 늘려 다시 측정하세요",
			recommend.ExitedAfterReady:   "앱이 준비됐지만 마지막 상태 확인 때는 종료돼 있었습니다\n메모리와 의존 서비스의 연결 수 제한을 확인하세요",
			recommend.StartedApart:       "마지막 컨테이너가 시작하기 전에 먼저 준비된 컨테이너가 있어 시작이 겹치지 않았습니다\nDocker 장비의 부하를 확인한 뒤 다시 측정하세요",
			recommend.Redirected:         "경로가 리다이렉트를 반환했습니다\n로그인 등 다른 경로로 이동하는지 확인하세요",
			recommend.CPUNotSpecified:    "CPU 조건을 알 수 없습니다\n--cpu에 제한값이나 none을 지정하세요",
			recommend.MemoryNotSpecified: "메모리 조건을 알 수 없습니다\n--memory에 제한값이나 none을 지정하세요",
			recommend.TooFewReadyRuns:    "준비에 성공한 회차가 {minReadyRuns}회보다 적습니다\n{minReadyRuns}회 이상 측정하세요",
			recommend.LargeSpread:        "{times}의 편차가 큽니다: {fastest}~{slowest}\n차이 {difference}, 비율 {ratio}배 (차이 {heldDifference} 이상이면서 {heldRatio}배 이상이면 보류)\n첫 실행과 이후 실행을 비교하고 자원 경합을 확인하세요",
			recommend.LimitMismatch:      "Docker 설정이 요청한 자원 제한과 다릅니다\n실행 환경을 확인한 뒤 다시 측정하세요",
			recommend.ClockSuspect:       "컨테이너와 호스트의 시계가 어긋난 것으로 보입니다\n시각 동기화를 확인한 뒤 다시 측정하세요",
		},
	},
}
