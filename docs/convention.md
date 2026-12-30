# kube-dryfit 개발 규칙

프로젝트 루트는 `go.mod`가 있는 디렉터리다. Mac과 Windows에서 같은 소스와 명령을 사용한다.

## 실행과 확인

루트에서 다음 명령으로 실행한다. `./cmd/kube-dryfit`은 실행할 패키지의 경로다.

```sh
go run ./cmd/kube-dryfit
```

변경 후에는 아래 순서로 코드 형식, 정적 분석, 테스트를 확인한다.

```sh
go fmt ./...
go vet ./...
go test ./...
```

## 최종 프로젝트 구조

아래는 후속 기능까지 고려한 목표 구조다. `예정`으로 표시한 디렉터리와 그 안의 파일은 해당 기능을 구현할 때 만든다.

```text
kube-dryfit/
├── .github/                      # 이슈와 PR 양식
├── cmd/
│   └── kube-dryfit/
│       └── main.go
├── internal/
│   ├── cli/
│   │   ├── limits.go             # 자원 제한 입력
│   │   ├── limits_test.go
│   │   ├── measure.go
│   │   ├── measure_test.go
│   │   ├── version.go            # 실행 파일의 버전
│   │   └── version_test.go
│   ├── docker/
│   │   ├── docker.go
│   │   ├── docker_test.go
│   │   └── docker_integration_test.go
│   ├── podman/                   # 지원 결정 시
│   │   └── podman.go
│   ├── measure/
│   │   ├── limits.go
│   │   ├── limits_test.go
│   │   ├── repeat.go             # 반복 측정과 통계
│   │   ├── repeat_test.go
│   │   ├── startup.go
│   │   ├── startup_test.go
│   │   ├── together.go           # 함께 시작한 컨테이너의 측정과 정리
│   │   ├── together_test.go
│   │   └── shutdown.go           # 종료 측정 단계
│   ├── recommend/
│   │   ├── startup.go
│   │   └── startup_test.go
│   └── output/
│       ├── console.go
│       ├── console_test.go
│       ├── language.go
│       ├── messages.go           # 언어별 문구
│       ├── messages_test.go
│       ├── yaml.go
│       ├── yaml_test.go
│       └── testdata/             # YAML 출력 비교용 데이터가 필요할 때
├── docs/
│   ├── convention.md
│   └── design.md
├── testdata/
│   └── sample-app/               # 시작 지연과 실패를 재현하는 HTTP 앱
│       ├── Dockerfile
│       ├── main.go
│       └── main_test.go
├── .gitattributes
├── .gitignore
├── AGENTS.md
├── CLAUDE.md                     # AGENTS.md를 불러온다
├── CONTRIBUTING.md
├── go.mod
├── go.sum                        # 모듈 체크섬이 필요할 때 Go가 생성
├── LICENSE
├── README.en.md
├── README.md
└── SECURITY.md
```

## 패키지와 의존 방향

현재 실행 진입점은 `cmd/kube-dryfit/main.go`다.

| 경로 | 책임 |
|---|---|
| `cmd/kube-dryfit` | 중단 신호를 받고 실행에 필요한 구현을 연결한다. |
| `internal/cli` | 명령과 옵션을 해석하고 측정, 추천, 출력 순서를 조율하며 종료 코드를 결정한다. |
| `internal/docker` | Docker CLI로 컨테이너를 생성, 시작, 중지, 삭제한다. |
| `internal/measure` | HTTP 준비 시간을 관측하고 회차별 결과와 통계를 기록한다. |
| `internal/recommend` | 측정값과 조건으로 추천 후보 또는 보류 사유를 계산한다. |
| `internal/output` | 결과를 선택한 언어의 콘솔 문구나 YAML로 표현한다. 보류 시 YAML을 출력하지 않는다. |

- 측정 코드는 Docker 명령을 조립하지 않는다. 추천 계산은 컨테이너나 네트워크 없이 실행할 수 있게 한다. 출력 단계에서 추천값을 다시 계산하지 않는다.
- 테스트 대역이나 다른 런타임이 필요해지면 동작을 사용하는 패키지에 작은 인터페이스를 정의한다. 예를 들어 `measure`가 필요한 실행 동작을 정의하고 `docker`가 구현한다. 진입점에서 구현을 연결한다.
- 화살표는 import 방향이다. 공통 타입이 필요하면 `docker → measure`를 허용하고 `measure → docker`는 금지한다. `recommend`와 `output`도 `docker`를 import하지 않는다.
- 외부 공개용 패키지나 공통 유틸리티 디렉터리는 미리 만들지 않는다.

## 이름과 코드 형식

- 패키지명은 짧은 영문 소문자로 쓴다. 호출하는 쪽에서 `measure.Together`, `recommend.Startup`처럼 읽히도록 패키지명과 함수명의 중복을 피한다.
- 파일명은 소문자로 쓰고 여러 단어는 `http_probe.go`처럼 구분한다. 관련된 타입과 함수는 한 파일에 함께 둘 수 있다.
- 패키지 밖에 공개할 이름은 `StartupResult`, 내부 이름은 `waitForReady`처럼 쓴다. 약어는 `HTTPClient`, `containerID`처럼 표기를 유지한다.
- 시간 간격은 `time.Duration`으로 다루고 CLI 입력과 YAML 출력 경계에서 단위를 변환한다.

## 실행과 오류 처리

- 표준 라이브러리를 우선한다. 파일 경로는 `path/filepath`로 조립한다. 외부 명령은 `os/exec`로 실행하고 명령과 인자를 분리해 셸에 의존하지 않는다.
- 취소와 시간 제한이 필요한 함수는 첫 인자로 `ctx context.Context`를 받는다.
- Docker 명령은 하나당 30초 안에 끝나야 하며, 넘기면 도구 실행 오류로 처리한다. 앱 종료를 기다리는 `docker wait`는 측정 컨텍스트만 따른다.
- 오류는 즉시 확인한다. 원인을 보존할 때는 `fmt.Errorf("measure startup: %w", err)`처럼 작업 맥락을 붙인다. 내부 오류 문구는 영문 소문자로 시작하고 끝에 마침표를 붙이지 않는다.
- 오류는 CLI 경계에서 한 번만 표준 오류로 출력한다. 환경 변수 값과 앱 원본 로그를 기본 출력에 포함하지 않는다. `--env-file`을 쓰면 컨테이너 생성부터 정리까지 Docker의 오류 원문도 출력하지 않는다.
- 일반 실행 오류는 반환값으로 전달한다. `main`은 `os.Exit(run())`으로 종료한다. 모든 `defer`는 `run`이나 그 하위 함수에 둔다. `log.Fatal` 계열은 사용하지 않는다.

### 중단 신호와 컨테이너 정리

1. 진입점의 `run`에서 `signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)`으로 Ctrl+C와 SIGTERM을 받는다. `defer stop()`으로 신호 등록을 해제한다. 취소되면 새 회차를 시작하지 않는다. 두 신호는 구분하지 않고 같은 종료 코드를 쓴다.
2. 컨테이너마다 고유 ID와 이름을 정한다. **`docker create` 호출 전에** 회차 함수에서 `defer`로 정리를 등록한다. 한 회차에 컨테이너가 여러 개면 진행 중인 작업이 모두 끝난 뒤 동시에 정리하고, 일부가 실패해도 나머지를 끝까지 기다린다. 생성 요청에는 이미지를 내려받지 않도록 `--pull never`를 붙이고, `--name`과 라벨 `io.kube-dryfit.managed=true`, `io.kube-dryfit.run-id=<회차 ID>`를 지정한다.
3. 정리를 시작할 때 `context.WithTimeout(context.Background(), timeout)`으로 독립된 컨텍스트를 만들고 정리가 끝나면 해제한다. 아래 기한에는 조회와 재확인 시간도 포함한다.
4. 두 라벨로 컨테이너를 조회한다. **이름과 두 라벨이 모두 일치할 때만** 확인한 컨테이너 ID로 중지하거나 삭제한다. 라벨은 일치하지만 이름이 다르면 건드리지 않고 바로 정리 오류로 보고한다.
5. 이름 충돌, 이미지 없음, 허용 범위를 벗어난 자원 제한, 잘못된 환경 변수 파일처럼 생성되지 않은 것이 분명한 경우를 빼면 생성 오류는 결과가 불확실한 것으로 본다. 이때는 정리 기한까지 재확인하고, 끝내 찾지 못하면 정리 오류로 보고한다.

| 상황 | 처리 | 정리 기한 |
|---|---|---|
| 일반 정리 또는 SIGINT·SIGTERM 수신 | `docker rm -f -v <ID>`로 컨테이너와 익명 볼륨 삭제 | 10초 |
| `--keep-failed`로 보존할 앱이 실행 중 | `docker stop -t 10 <ID>`로 중지 후 보존 | 20초 |
| `--keep-failed`로 보존할 앱이 이미 종료됨 | 상태 확인 후 그대로 보존 | 20초 |

`--keep-failed`는 앱이 준비되지 않거나 준비 후 종료된 첫 회차에만 적용한다. 함께 시작한 컨테이너가 여러 개 실패하면 번호가 가장 앞선 하나만 보존하고 나머지는 일반 정리한다. 보존하는 도중을 포함해 중단 신호를 받으면 보존 옵션과 관계없이 일반 정리를 수행한다. 보존할 컨테이너를 중지하지 못하면 지우지 않고 정리 오류로 보고한다. 정리 오류에는 회차 라벨로 컨테이너 상태를 조회하는 명령을 함께 안내하고, 삭제는 권하지 않는다. 로그 확인과 수동 삭제 안내는 [측정 안전 수칙](design.md#측정-안전-수칙)을 따른다. 향후 정상 종료 시간을 측정할 때는 강제 삭제에 걸린 시간을 측정값에 포함하지 않는다.

회차 함수는 이름 있는 오류 반환값 `err`를 사용한다. 정리가 실패하거나 완료 여부가 불확실하면 `defer` 안에서 정리 오류를 별도 타입으로 감싸고 `err = errors.Join(err, cleanupErr)`로 기존 오류와 함께 반환한다. CLI는 정리 오류를 먼저 확인하고 컨테이너마다 이름과 실패 원인, 조회 명령을 표준 오류에 남긴다. 강제 종료나 전원 차단 시에는 자동 정리를 보장할 수 없다.

### 출력과 종료 코드

측정 결과와 추천, 그 해석에 필요한 주의는 표준 출력으로, 진행 상황과 실행 환경 경고, 오류는 표준 오류로 보낸다. 결과를 파일로 저장해도 주의가 함께 남아야 한다. 회차 안의 편차 경고와 표본이 적다는 안내가 여기에 해당한다. 추천을 보류하면 측정 기록과 보류 사유를 보여주고 YAML은 생략한다. YAML은 표준 출력의 마지막에 쓰며 YAML만 출력하는 옵션은 두지 않는다. 도구 오류나 정리 실패, 중단으로 측정을 마치지 못하면 그때까지 끝난 회차만 보여주고 추천 여부를 판단하지 않는다. 진행 중이던 회차는 일부 컨테이너의 준비 시간을 얻었더라도 표시하지 않고, 실패한 컨테이너 번호와 작업을 오류로 알린다. 결과를 쓰지 못하면 진행 중인 회차를 정리한 뒤 남은 회차를 측정하지 않고 표준 오류로 알린다.

| 코드 | 의미 | 예시 |
|---|---|---|
| 0 | 요청한 작업 완료 | 추천 완료. 추천 기능이 없는 개발 1~2단계에서는 측정 성공 |
| 1 | 도구 실행 오류 | Docker 연결 실패, 로컬에 이미지 없음, 컨테이너 정리 실패, 결과 출력 실패 |
| 2 | 잘못된 입력 | 필수 옵션 누락, 지원하지 않는 단위 |
| 3 | 앱 준비 실패 또는 추천 보류 | 한 회차라도 앱 종료(준비 후 포함)나 준비 시간 초과, 시계 오차나 자원 제한 불일치로 쓸 수 있는 표본 없음, 성공 3회 미만, 편차 과다 |
| 130 | 중단 신호 수신 | Ctrl+C(SIGINT) 또는 CI 작업 취소(SIGTERM) 후 정리 완료 |

추천 기능이 들어가는 개발 3단계부터는 측정에 성공해도 추천을 내지 못하면 항상 코드 3을 반환한다. `--runs 1`로 동작만 확인한 경우도 같다.

**정리 실패가 최우선이다.** 앱 준비 실패나 중단 신호가 먼저 발생했더라도 정리에 실패하면 코드 1을 반환하고 두 원인을 모두 알린다.

[CI](../.github/workflows/ci.yml)는 Linux에서 형식 검사, 정적 분석, 단위 테스트, 빌드, Docker 통합 테스트를 실행한다. macOS와 Windows에서는 단위 테스트만 실행하며, Docker를 쓰는 측정은 확인하지 않는다. CI에서는 빌드한 실행 파일을 직접 호출해 종료 코드를 확인한다. `go run`의 종료 코드는 실행 파일의 종료 코드와 다를 수 있다.

## 테스트와 의존성

- 테스트는 대상 파일 옆에 `startup_test.go`처럼 둔다. 입력 파일이 필요하면 해당 패키지의 `testdata/`에 둔다.
- 샘플 앱은 `testdata/sample-app/`에 둔다. Go는 `testdata`를 `./...` 대상에서 제외하므로 샘플 앱을 바꾸면 `go vet ./testdata/sample-app`과 `go test ./testdata/sample-app`을 따로 실행한다.
- 추천 규칙은 실제 측정값과 경계값을 이용한 테이블 기반 테스트로 확인한다. 예를 들어 10초, 30초, 30초는 편차로 추천을 보류하는 사례다.
- `go test ./...`는 Docker 없이 실행할 수 있게 유지한다. 실제 Docker가 필요한 테스트는 `*_integration_test.go` 첫 줄에 `//go:build integration`을 쓰고 한 줄을 비운 뒤 패키지를 선언한다.
- 준비 후 2초를 기다리는 시간은 `measure.Config`로 전달한다. 단위 테스트는 짧은 값을 쓰고, 준비 후 종료를 확인하는 통합 테스트는 실제 값인 `measure.ObserveTime`을 쓴다. 통합 테스트에서 종료를 따로 기다리면 제품이 기다리지 않아도 통과하므로 넣지 않는다.
- 통합 테스트를 추가하면 `go vet -tags=integration ./...`으로 태그가 붙은 파일도 정적 분석한다.
- `go test -count=1 -tags=integration ./...`으로 단위 테스트와 통합 테스트를 캐시 없이 실행한다. 생성 중 취소, 이름 충돌 시 다른 컨테이너 보호, 실패 보존과 사용자 중단, 동시 시작과 준비 후 종료를 확인한다.
- 외부 모듈을 추가하거나 제거한 뒤 `go mod tidy`를 실행한다. `go.mod`와 생성된 `go.sum`의 변경을 함께 검토하고 커밋한다.

## Linux 반입용 빌드

아래 예시는 Linux x86-64 서버용이다. ARM64 서버라면 `amd64`를 `arm64`로 바꾼다. 빌드 결과는 `dist/kube-dryfit`이다.

### macOS 셸

```sh
mkdir -p dist
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o dist/kube-dryfit ./cmd/kube-dryfit
```

### Windows PowerShell

현재 세션의 환경 변수를 저장해 두고 빌드 실패 시에도 복원한다.

```powershell
New-Item -ItemType Directory -Force -Path dist | Out-Null
$previous = @($env:CGO_ENABLED, $env:GOOS, $env:GOARCH)
try {
    $env:CGO_ENABLED = "0"
    $env:GOOS = "linux"
    $env:GOARCH = "amd64"
    go build -o dist/kube-dryfit ./cmd/kube-dryfit
    if ($LASTEXITCODE -ne 0) { throw "Linux 빌드 실패" }
} finally {
    $env:CGO_ENABLED = $previous[0]
    $env:GOOS = $previous[1]
    $env:GOARCH = $previous[2]
}
```

## Git 설정

줄바꿈은 루트의 [`.gitattributes`](../.gitattributes), 파일 제외는 [`.gitignore`](../.gitignore)를 따른다. 텍스트는 LF로 통일하고 Windows 배치 파일은 CRLF를 사용한다.

`test.env` 같은 로컬 환경 파일은 커밋하지 않는다. 공유하는 `.env.example`에는 실제 비밀값을 넣지 않는다.

## 커밋 메시지

변경 목적에 따라 `feat`, `fix`, `refactor`, `test`, `docs`, `chore` 중 하나를 고르고 한국어나 영어로 변경 내용을 짧게 적는다.

```text
feat: HTTP 준비 시간 측정 추가
test: 시작 시간 편차에 따른 추천 보류 검증
docs: Docker 측정 조건 정리
fix: clean up container on interrupt
```

## 버전과 배포

**버전은 Git 태그로만 정한다.** 코드나 문서에 현재 버전을 따로 적지 않는다. Go가 빌드할 때 태그를 읽어 실행 파일에 넣고 `--version`이 그대로 보여준다.

### 번호를 정하는 기준

`v주.부.수정` 형식을 쓴다. `v1.0.0` 전까지는 아래 기준을 따른다.

| 바뀐 내용 | 올리는 자리 | 예시 |
|---|---|---|
| 버그 수정, 안내 문구 개선 | 수정 | `v0.1.0` → `v0.1.1` |
| 기능 추가 | 부 | `v0.1.1` → `v0.2.0` |
| 옵션, 종료 코드, 출력 형식처럼 기존 사용법이 달라짐 | 부. 릴리스 노트에 바뀐 점과 대처 방법을 적는다 | `v0.2.0` → `v0.3.0` |
| 추천 계산식이나 보류 기준 변경 | 부. 버그 수정이어도 같다. 같은 측정값에서 다른 추천이 나오기 때문이다 | `v0.3.0` → `v0.4.0` |
| 문서나 테스트만 변경 | 올리지 않음 | - |

`v1.0.0`은 옵션, 종료 코드, 추천 규칙을 쉽게 바꾸지 않겠다고 약속할 수 있을 때 붙인다.

### 배포 순서

1. 배포할 커밋을 `main`에 푸시하고 CI 통과를 확인한다.
2. 그 커밋에 태그를 붙여 올린다.

   ```sh
   git tag -a v0.1.0 -m "v0.1.0"
   git push origin v0.1.0
   ```

3. [릴리스 작업](../.github/workflows/release.yml)이 CI와 같은 검사를 다시 실행하고, Linux x86-64와 ARM64 압축 파일과 `SHA256SUMS`를 GitHub Releases에 초안으로 올린다. 태그가 `main`에 없거나 실행 파일의 버전이 태그와 다르면 멈춘다.
4. 초안의 파일을 내려받아 체크섬과 `--version`을 확인한다. 자동으로 채운 커밋 목록을 사용자가 알아야 할 변경 위주로 다듬고 공개한다.

### 지킬 것

- **공개한 태그와 파일은 옮기거나 바꾸지 않는다.** 문제가 있으면 새 버전을 낸다. 내려받은 파일의 체크섬이 달라지고, 이미 옮겨 간 서버에서는 어느 파일인지 구분할 수 없기 때문이다.
- 공개하기 전에 작업이 실패했다면 원인을 고친다. 커밋을 바꿔야 하면 그 번호를 건너뛰고 다음 번호를 쓴다.
- 배포 파일은 릴리스 작업으로만 만든다. 개인 PC에서 빌드한 파일을 올리지 않는다.
- 변경 내용은 GitHub Releases에 적고 `CHANGELOG.md`는 두지 않는다. README 두 개의 "최근 변경"에는 최근 2~3개 버전만 한 줄씩 적는다.
- 배포용 브랜치는 만들지 않는다. 이전 버전을 따로 고쳐야 할 때 검토한다.
- CI에서 Docker 측정까지 확인하지 않은 운영체제의 실행 파일은 배포하지 않는다.
