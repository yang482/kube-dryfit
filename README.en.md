# kube-dryfit

[한국어](README.md)

kube-dryfit is an offline CLI, currently under development, that runs your app before deployment to gather evidence for choosing Kubernetes settings. Its first goal is to measure how long a single-container HTTP app takes to become ready, then suggest a `startupProbe` configuration and show how it was calculated.

**The project is at an early stage, and the first prototype takes repeated HTTP readiness measurements and recommends a `startupProbe` configuration as YAML.** It can also compare how the app behaves when several containers start together.

## Run it from source

Development is based on Go 1.27.5, as specified in [go.mod](go.mod). Measuring requires the `docker` CLI and a local Docker daemon; remote daemons are not supported. The example below uses the sample app in this repository. Building its image pulls the `golang` image if you do not have it locally.

From the repository root, in a macOS terminal or Windows PowerShell:

```sh
docker build -t sample-app:local testdata/sample-app
go run ./cmd/kube-dryfit measure --image sample-app:local --port 8080 --path /ready --cpu 500m --memory 64Mi
```

Each run measures the time to readiness in a new container. The output shows individual results along with the minimum, median, and maximum, followed by the calculation and a `startupProbe` YAML snippet, or the reasons for withholding one. Add the snippet to the matching container under `spec.template.spec.containers[]` in your Deployment. A recommendation requires `--cpu`, `--memory`, and at least 3 runs. Containers used for the measurement are removed automatically.

Containers can start more slowly when several start together, for example after a server reboots or when you scale up. Set `--concurrency` to the number that may start together on one node to compare it with single starts and base the recommendation on the slower condition. If the measuring machine has more CPUs than the target node, the slowdown from starting together may appear smaller than it really is. Compare the CPU count and resource limits shown in the output with your deployment environment.

| Option | Default | Meaning |
|---|---|---|
| `--cpu` | Not specified | CPU limit such as `500m` or `0.5`, or `none` for no limit |
| `--memory` | Not specified | Memory limit such as `768Mi` or `1Gi`, or `none` for no limit; swap is disabled |
| `--network` | Docker default network | Existing bridge network; `host`, `none`, and `--internal` networks are not supported |
| `--env-file` | None | Environment variable file for testing; its contents are never printed |
| `--runs` | `3` | Number of runs, from 1 to 100 |
| `--concurrency` | `1` | Containers to start together, from 1 to 10; with 2 or more, measures `--runs` single runs, then `--runs` runs started together, and bases the recommendation on the slower condition |
| `--max-wait` | `120s` | Maximum time to wait for the app to become ready in each run |
| `--keep-failed` | Off | Stop measuring at the first run where the app does not become ready and keep that container stopped; it can contain environment variables and logs |
| `--lang` | `en` | Language for results and guidance: `en` or `ko` |

Exit codes follow the [development conventions](docs/convention.md#출력과-종료-코드) (in Korean).

## Why measure before deploying?

The time an app takes to start accepting requests depends on its CPU limit, the machine, and how many containers start at once. Reusing settings from another environment can cause an app that would have started normally to be restarted. kube-dryfit aims to measure under the conditions you will actually deploy with.

## How the first prototype works

1. Run a locally available image through the Docker CLI. Images are never pulled during measurement.
2. Measure the time from container start to the first successful HTTP response several times, under the CPU and memory limits you specify.
3. Show the conditions, individual results, and reasoning. The YAML also states how many concurrent starts were verified.
4. If the app does not become ready or the results vary too much, explain why and withhold the YAML.

Simply starting an app can change data. Use test databases and message queues when measuring.

## Documentation

- [Contributing](CONTRIBUTING.md#contributing) and [security policy](SECURITY.md#security-policy): available in English
- [Design](docs/design.md), [development conventions](docs/convention.md), and [AI agent instructions](AGENTS.md): currently in Korean only

## License

[Apache License 2.0](LICENSE)
