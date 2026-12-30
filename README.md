# kube-dryfit

[English](README.en.md)

kube-dryfit은 배포하기 전에 앱을 직접 실행해 준비 시간을 재고, Kubernetes `startupProbe` 설정을 계산 근거와 함께 YAML로 추천하는 CLI입니다. 측정 중에는 외부에서 이미지를 받지 않으므로 폐쇄망에서도 쓸 수 있습니다.

**아직 초기 버전입니다.** 단일 컨테이너 HTTP 앱의 `startupProbe`만 다룹니다. 추천값은 배포할 조건에서 다시 확인하세요. 확인한 환경과 한계는 [아래](#확인한-환경과-한계)에 적었습니다.

## 왜 배포 전에 측정할까요?

같은 앱이라도 CPU 제한, 장비, 동시에 시작하는 컨테이너 수에 따라 요청을 받기까지 걸리는 시간이 달라집니다. 다른 환경의 설정값을 그대로 쓰면 정상적으로 시작하던 앱이 재시작될 수 있습니다.

실제 Spring Boot 앱 하나로 확인한 결과입니다. 조건마다 Docker에서 5회씩 재서 추천값을 구하고, 그 값을 넣은 Pod를 k3s에 5회씩 띄웠습니다.

| 추천 기준 | Docker 준비 시간 중앙값 | 추천 대기 시간 | k3s 회차당 Pod 수 | 재시작한 Pod / 전체 Pod |
|---|---:|---:|---:|---:|
| 4개 동시 시작 | 21.2초 | 45초 | 4개 | 0/20 |
| 8개 동시 시작 | 44.0초 | 90초 | 8개 | 0/40 |
| 단독 실행 | 7.3초 | 30초 | 8개 | **40/40** |

단독 실행으로 구한 30초를 넣고 8개를 함께 띄우면, 4분 안에 준비된 Pod는 40개 중 8개뿐이었습니다. WSL2(CPU 4개), CPU 제한 없음, 메모리 768Mi에서 얻은 결과입니다. 느려지는 정도는 앱과 장비에 따라 다르므로 이 배수를 다른 앱에 적용하지 말고 직접 재세요.

## 빠른 시작

측정하려면 `docker` CLI와 로컬 Docker 데몬이 필요하고, 빌드하려면 [go.mod](go.mod)에 지정된 Go 1.27.5가 필요합니다. 빌드하지 않고 [실행 파일을 받을](#1-실행-파일을-받아-옮기기) 수도 있습니다. 원격 Docker 데몬은 지원하지 않습니다.

저장소의 샘플 앱으로 동작을 확인할 수 있습니다. 이미지를 만들 때 `golang` 이미지가 로컬에 없으면 내려받습니다.

```sh
git clone https://github.com/yang482/kube-dryfit.git
cd kube-dryfit
docker build -t sample-app:local testdata/sample-app
go run ./cmd/kube-dryfit measure --image sample-app:local --port 8080 --path /ready --cpu 500m --memory 64Mi --lang ko
```

Mac에서 실행해 얻은 결과입니다. 시작 안내와 실행 환경에 대한 경고는 표준 오류로 따로 나옵니다.

```text
1/3회: 0.103초 만에 준비됨 (HTTP 200, 호스트 기준 0.121초)
2/3회: 0.095초 만에 준비됨 (HTTP 200, 호스트 기준 0.117초)
3/3회: 0.076초 만에 준비됨 (HTTP 200, 호스트 기준 0.092초)
이미지: sample-app:local (sha256:536c9986c113848e34e9bbf1d828367f752ce022c3489c67e6bb09f7eea39262, linux/arm64)
측정 환경: Docker 29.10.2, linux/arm64, CPU 수 10, 메모리 3.8GiB
요청한 제한: CPU 500m, 메모리 64Mi
측정 횟수: 요청 3회, 완료 3회, 준비 성공 3회, 실패 0회
준비 시간: 최솟값 0.076초, 중앙값 0.095초, 최댓값 0.103초 (표본 3개)

startupProbe 추천: 단독 실행 기준, 동시 시작 미검증
계산 근거: 단독 실행 최댓값 0.103초, max(0.103초 x 2, 30.000초) = 30.000초, 올림하여 1초 x 30회 = 30초
참고: 이번 측정에서 드물게 발생하는 느린 시작을 놓쳤을 수 있습니다. --runs를 늘리면 찾을 가능성이 커집니다

# 단독 실행 기준, 동시 시작 미검증
# CPU 500m, 메모리 64Mi, 단독 실행 최댓값 0.103초
startupProbe:
  httpGet:
    path: /ready
    port: 8080
  periodSeconds: 1
  timeoutSeconds: 1
  failureThreshold: 30
```

가장 느린 값의 2배를 기다리도록 추천하며 30초보다 짧게 잡지는 않습니다. 검사 간격은 가장 느린 값이 5초보다 짧으면 1초, 아니면 5초입니다. YAML은 Deployment의 `spec.template.spec.containers[]`에서 해당 컨테이너에 넣습니다.

## 내 앱 측정하기

**테스트용 DB와 메시지 큐만 사용하세요.** 앱을 시작하는 것만으로도 데이터가 바뀔 수 있습니다.

### 1. 실행 파일을 받아 옮기기

[Releases](https://github.com/yang482/kube-dryfit/releases)에서 Linux용 압축 파일과 `SHA256SUMS`를 받습니다. `VERSION`에는 Releases에 있는 버전을 적고, ARM64 서버라면 `ARCH`를 `arm64`로 바꾸세요.

```sh
VERSION=v0.1.1
ARCH=amd64
URL=https://github.com/yang482/kube-dryfit/releases/download/$VERSION
curl -fLO "$URL/kube-dryfit_${VERSION}_linux_${ARCH}.tar.gz"
curl -fLO "$URL/SHA256SUMS"
```

폐쇄망 서버라면 인터넷이 되는 PC에서 두 파일을 받아 옮기세요. 서버에서 아래 명령을 실행하면 받은 파일의 체크섬과 이름이 `SHA256SUMS`에 있을 때만 압축을 풀고 버전을 출력합니다. `VERSION`과 `ARCH`는 받을 때와 같게 적습니다. 버전이 출력되지 않으면 두 파일을 다시 받으세요.

```sh
VERSION=v0.1.1
ARCH=amd64
FILE="kube-dryfit_${VERSION}_linux_${ARCH}.tar.gz"

sha256sum "$FILE" | grep -Fx -f - SHA256SUMS &&
  tar -xzf "$FILE" &&
  ./kube-dryfit --version
```

직접 빌드하려면 저장소 루트에서 다음을 실행합니다. ARM64 서버라면 `amd64`를 `arm64`로 바꾸세요.

```sh
mkdir -p dist
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o dist/kube-dryfit ./cmd/kube-dryfit
```

Windows PowerShell에서 빌드하는 명령은 [개발 규칙](docs/convention.md#linux-반입용-빌드)에 있습니다.

서버에는 다음이 필요합니다. Go는 설치하지 않아도 됩니다.

- 위에서 받거나 빌드한 kube-dryfit 실행 파일
- `docker` CLI와 로컬 Docker 데몬
- Docker에 미리 넣어 둔 앱 이미지. `docker save`와 `docker load`로 옮길 수 있습니다

### 2. 배포할 조건으로 측정하기

```sh
./kube-dryfit measure --image my-app:1.0 --port 8080 --path /health/ready \
  --cpu 500m --memory 768Mi --env-file test.env --network my-test-network --lang ko
```

회차마다 새 컨테이너로 재고, 모든 결과가 나오면 2초 뒤에 준비된 앱이 아직 실행 중인지 확인합니다. 사용한 컨테이너는 자동으로 정리합니다. 추천을 받으려면 `--cpu`와 `--memory`를 지정하고 3회 이상 측정해야 합니다. 앱이 준비되지 않거나, 준비된 뒤 곧 종료되거나, 측정 편차가 크면 YAML 대신 이유를 보여줍니다.

### 3. 함께 시작할 때와 비교하기

서버를 재부팅하거나 Pod를 여러 개 늘리면 컨테이너가 함께 시작해 더 느려질 수 있습니다. 한 노드에서 함께 뜰 수를 `--concurrency`에 넣으면 단독과 비교하고 더 느린 쪽으로 추천합니다.

```sh
./kube-dryfit measure --image my-app:1.0 --port 8080 --path /health/ready \
  --cpu 500m --memory 768Mi --env-file test.env --network my-test-network \
  --concurrency 4 --runs 3 --lang ko
```

모든 회차를 완료하면 단독 3개와 동시 측정 12개를 합쳐 총 15개의 컨테이너를 만듭니다. 동시에 실행되는 컨테이너는 최대 4개입니다.

동시 측정에서는 회차마다 가장 느린 준비 시간을 골라 비교하고, 그 값이 회차마다 크게 다르면 추천을 보류합니다. 같은 회차 안에서 컨테이너끼리 차이가 크면 경고를 표시합니다. DB 락처럼 한 번에 하나씩 진행하는 작업이 있으면 함께 시작하는 수가 늘수록 더 오래 걸릴 수 있으니, 배포할 때 함께 시작할 수로 측정하세요.

측정 장비의 CPU가 배포할 노드보다 많으면 동시 시작으로 인한 지연이 실제보다 작게 측정될 수 있습니다. 결과에 표시되는 CPU 수와 자원 제한을 배포 환경과 비교하세요.

## 옵션

`--image`, `--port`, `--path`는 반드시 지정합니다. `kube-dryfit --version`으로 실행 파일의 버전을 확인할 수 있습니다.

`--path`에는 앱이 초기화를 마치고 요청을 처리할 수 있을 때 성공 응답을 반환하는 경로를 지정하세요. 초기화 중에도 200을 반환하는 경로를 쓰면 준비 시간이 실제보다 짧게 측정됩니다. 3xx 응답은 따라가지 않으며 추천을 보류합니다.

| 옵션 | 기본값 | 의미 |
|---|---|---|
| `--cpu` | 지정 안 함 | CPU 제한. `500m`이나 `0.5`, 제한이 없으면 `none` |
| `--memory` | 지정 안 함 | 메모리 제한. `768Mi`나 `1Gi`처럼 지정하면 스왑도 쓰지 않음. 생략하거나 `none`이면 메모리와 스왑 한도를 지정하지 않음 |
| `--network` | Docker 기본 네트워크 | 이미 만들어 둔 bridge 네트워크. `host`, `none`, `--internal` 네트워크는 지원하지 않음 |
| `--env-file` | 없음 | 테스트용 환경 변수 파일. 내용은 출력하지 않음 |
| `--runs` | `3` | 측정 횟수. 1~100 |
| `--concurrency` | `1` | 함께 시작할 컨테이너 수. 1~10. 2 이상이면 단독으로 `--runs`회, 이어서 함께 시작해 `--runs`회 재고 더 느린 쪽으로 추천 |
| `--max-wait` | `120s` | 컨테이너마다 시작 명령이 완료된 뒤 앱이 준비되기를 기다릴 최대 시간 |
| `--keep-failed` | 꺼짐 | 앱이 준비되지 않거나 준비 후 종료된 첫 회차에 측정을 멈춤. 실패한 컨테이너 중 번호가 가장 앞선 하나만 중지된 상태로 남김. 환경 변수와 로그가 남을 수 있음 |
| `--lang` | `en` | 결과와 안내의 언어. `en` 또는 `ko` |

| 종료 코드 | 의미 |
|---|---|
| 0 | 추천 완료 |
| 1 | Docker 연결 실패나 컨테이너 정리 실패 같은 도구 오류 |
| 2 | 잘못된 입력 |
| 3 | 앱이 준비되지 않았거나 추천을 보류함 |
| 130 | Ctrl+C 등으로 중단하고 정리를 마침 |

`go run`으로 실행하면 종료 코드가 다르게 보일 수 있습니다.

## 확인한 환경과 한계

2026년 12월 기준으로 동작을 확인한 환경입니다.

| 환경 | 확인한 것 |
|---|---|
| Ubuntu 24.04, Docker 28.0.4, x86-64 | 코드를 바꿀 때마다 CI에서 단위 테스트, Docker 통합 테스트, 종료 코드 확인 |
| WSL2의 Ubuntu 26.04, Docker 29.10.2, x86-64 | 실제 앱 측정. 추천값을 k3s v1.37.4의 Pod에 넣어 확인 |
| macOS, Docker Desktop(Docker 29.10.2), ARM64 | 개발하면서 단위 테스트와 통합 테스트 실행 |

실제 앱은 Spring Boot 앱 하나로 확인했습니다. 작은 Next.js 시험용 앱도 WSL2와 macOS에서 측정했고, Pod에는 넣어 보지 않았습니다.

- **Windows에서 직접 실행하는 것은 아직 확인하지 않았습니다.** Windows에서는 WSL2를 쓰세요.
- 실제 운영 서버와 다른 Docker 버전에서는 확인하지 않았습니다. 배포할 노드와 비슷한 장비에서 재는 것이 좋습니다.
- Linux 컨테이너 이미지와 HTTP GET 검사만 지원합니다. 이미지의 기본 실행 명령을 쓰며, `command`와 `args` 변경이나 설정 파일 연결은 지원하지 않습니다.
- 함께 시작하는 비교는 같은 이미지로만 합니다. 서로 다른 앱이 함께 뜨는 상황은 재지 않습니다.
- `startupProbe`만 추천합니다. `readinessProbe`, `livenessProbe`, 자원 제한 값은 추천하지 않습니다.
- 마지막 상태 확인 이후에 종료되는 앱은 감지하지 못합니다.
- 대기 시간을 넉넉히 잡을수록 시작에 실패한 앱을 늦게 발견합니다.

## 최근 변경

- **v0.2.0** — 5초 미만에 준비되는 앱은 검사 간격을 1초로 추천합니다. 동시 측정의 편차는 회차별로 가장 느린 값끼리 비교해, 차례로 준비되는 앱도 그 값이 일정하면 추천합니다. 준비된 뒤 곧 종료되는 앱은 추천을 보류합니다.
- **v0.1.1** — 메모리 부족과 시간 초과 안내를 개선했습니다.

전체 내용은 [Releases](https://github.com/yang482/kube-dryfit/releases)에 있습니다.

## 문서

- [설계](docs/design.md) — 명령과 입력, 측정 절차, 추천 규칙과 보류 조건, 개발 단계
- [개발 규칙](docs/convention.md) — 패키지 구조, 오류 처리, 테스트, Linux 빌드, 버전과 배포
- [AI 작업 지침](AGENTS.md) — 변경 범위, 제품 개발 원칙, 안전 수칙과 검증 절차
- [기여 안내](CONTRIBUTING.md) — 이슈와 PR 절차, 한국어와 영어 모두 가능
- [보안 정책](SECURITY.md) — 취약점을 비공개로 알리는 방법

## 라이선스

[Apache License 2.0](LICENSE)
