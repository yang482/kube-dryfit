# 기여 안내

[English](#contributing)

이슈, PR, 커밋 메시지는 **한국어와 영어 중 편한 언어**로 작성하세요. 아직 초기 버전이므로, 작업 전에 [설계](docs/design.md)의 범위와 개발 단계를 확인해 주세요.

## 이슈를 먼저 열어야 하는 변경

- 새 기능이나 CLI 옵션, 출력 형식, 종료 코드 변경
- 추천 계수, 최솟값, 보류 기준 변경
- 외부 의존성 추가, 새로운 컨테이너 런타임 지원

오타, 문서 보완, 명확한 버그 수정은 바로 PR을 보내도 됩니다. 보안 취약점은 이슈로 올리지 말고 [보안 정책](SECURITY.md)을 따라 주세요.

## 작업과 PR

1. 저장소를 포크하고 `main`에서 브랜치를 만듭니다.
2. [개발 규칙](docs/convention.md)에 맞춰 한 가지 목적만 담아 변경합니다. 동작을 바꾸면 테스트와 문서도 함께 고칩니다.
3. 저장소 루트에서 확인합니다.

   ```sh
   go fmt ./... ./testdata/sample-app
   go vet ./... ./testdata/sample-app
   go test ./... ./testdata/sample-app
   ```

4. PR에 바꾼 이유, 확인한 방법, 확인하지 못한 환경을 적습니다.

커밋 메시지는 `feat`, `fix`, `refactor`, `test`, `docs`, `chore` 중 하나로 시작합니다. 예: `fix: 중단 시 컨테이너 정리`

## 추천 규칙을 바꿀 때

바꾸려는 이유와 함께 장비, Docker 버전, 이미지 아키텍처, CPU와 메모리 제한, 동시 실행 수, 개별 측정값을 제시하고 경계값 테스트를 고쳐 주세요.

## 안전과 AI 도구

- 운영 DB, 메시지 큐, 운영 Pod로 시험하지 마세요. 비밀값, 내부 주소, 앱 원본 로그는 이슈, PR, 테스트 데이터에 넣지 마세요.
- AI 도구를 써도 됩니다. [AI 작업 지침](AGENTS.md)을 적용하고, 제출하기 전에 변경 내용을 직접 이해하고 확인해 주세요.

제출한 기여에는 이 프로젝트의 [Apache License 2.0](LICENSE)이 적용됩니다.

---

# Contributing

Write issues, pull requests, and commit messages in **Korean or English**, whichever you prefer. The project is still at an early stage, so check the scope and development stages in the design before you start. The [design](docs/design.md) and [development conventions](docs/convention.md) are currently in Korean only; if anything is unclear, ask in an issue in English.

## Open an issue first for

- New features, or changes to CLI options, output format, or exit codes
- Changes to recommendation factors, minimums, or the conditions for withholding a recommendation
- New dependencies or container runtimes

Typos, documentation improvements, and clear bug fixes can go straight to a pull request. Do not report vulnerabilities in public issues; follow the [security policy](SECURITY.md).

## Making a change

1. Fork the repository and create a branch from `main`.
2. Keep each pull request to one purpose. Update tests and documentation when behavior changes.
3. Run these from the repository root:

   ```sh
   go fmt ./... ./testdata/sample-app
   go vet ./... ./testdata/sample-app
   go test ./... ./testdata/sample-app
   ```

4. In the pull request, explain why the change is needed, how you verified it, and which environments you could not test.

Start commit messages with `feat`, `fix`, `refactor`, `test`, `docs`, or `chore`. Example: `fix: clean up container on interrupt`

## Changing recommendation rules

Explain the reason and include the machine, Docker version, image architecture, CPU and memory limits, number of concurrent containers, and individual measurements. Update the boundary tests as well.

## Safety and AI tools

- Never test against production databases, message queues, or Pods. Keep secrets, internal addresses, and raw application logs out of issues, pull requests, and test data.
- AI tools are welcome. Have them follow [AGENTS.md](AGENTS.md), and make sure you understand and have checked the changes before submitting.

Contributions are licensed under the project's [Apache License 2.0](LICENSE).
