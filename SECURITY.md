# 보안 정책

[English](#security-policy)

가장 최근 릴리스와 `main` 브랜치의 최신 코드만 지원합니다. 이전 버전은 따로 고치지 않으니 최신 버전에서도 문제가 생기는지 확인해 주세요.

## 취약점 신고

공개 이슈나 PR에 취약점 내용을 올리지 마세요. 저장소의 **Security** 탭에서 **Report a vulnerability**를 눌러 비공개로 알려 주세요. 버튼이 보이지 않으면 취약점 내용은 빼고, 비공개 연락 방법을 요청하는 이슈만 열어 주세요.

영향, 재현 방법, `kube-dryfit --version` 결과, 운영체제, Docker 버전을 함께 적어 주세요. 비밀값과 실제 운영 정보는 지워 주세요. 한국어와 영어 모두 가능합니다. 개인이 관리하는 프로젝트라 답변 기한을 보장하지는 못하지만, 확인한 문제는 수정한 뒤 공개하겠습니다.

## 특히 알려 주었으면 하는 문제

- 도구가 만들지 않은 컨테이너나 볼륨을 중지하거나 삭제하는 문제
- 환경 변수 값이나 앱 로그가 출력에 노출되는 문제
- 입력값으로 의도하지 않은 명령이나 Docker 옵션이 실행되는 문제
- 측정용 포트가 로컬 장비 밖에서 접근되는 문제

이 도구는 지정한 이미지를 실제로 실행합니다. 신뢰하는 이미지만 사용하세요. 이미지 자체의 취약점은 해당 이미지의 관리자에게 알려 주세요.

---

# Security Policy

Only the most recent release and the latest code on `main` are supported. Older versions do not receive separate fixes, so please check whether the problem also occurs in the latest version.

## Reporting a vulnerability

Do not disclose vulnerabilities in public issues or pull requests. Open the repository's **Security** tab and select **Report a vulnerability** to report privately. If the button is not available, open an issue asking for a private contact method without including any details of the vulnerability.

Include the impact, reproduction steps, `kube-dryfit --version` output, operating system, and Docker version. Remove secrets and production details. Korean and English are both welcome. This project is maintained by an individual, so response times are not guaranteed, but confirmed issues will be disclosed after they are fixed.

## Issues of particular interest

- Stopping or deleting containers or volumes the tool did not create
- Exposing environment variable values or application logs in output
- Input that causes unintended commands or Docker options to run
- Measurement ports being reachable from outside the local machine

The tool runs the image you specify. Only use images you trust. Report vulnerabilities in an image itself to that image's maintainers.
