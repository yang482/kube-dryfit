# kube-dryfit

[한국어](README.md)

kube-dryfit is an offline CLI, currently under development, that runs your app before deployment to gather evidence for choosing Kubernetes settings. Its first goal is to measure how long a single-container HTTP app takes to become ready, then suggest a `startupProbe` configuration and show how it was calculated.

**The project is at an early stage, and only the CLI entry point exists.** Docker-based measurement, recommendations, and YAML output are planned.

## Run it from source

Development is based on Go 1.27.5, as specified in [go.mod](go.mod). You do not need Docker or Kubernetes to run the current version. From the repository root, in a macOS terminal or Windows PowerShell:

```sh
go version
go run ./cmd/kube-dryfit
```

Expected output:

```text
Hello, kube-dryfit!
```

## Why measure before deploying?

The time an app takes to start accepting requests depends on its CPU limit, the machine, and how many containers start at once. Reusing settings from another environment can cause an app that would have started normally to be restarted. kube-dryfit aims to measure under the conditions you will actually deploy with.

## Planned behavior of the first prototype

1. Run a locally available image through the Docker CLI. Images are never pulled during measurement.
2. Measure the time from container start to the first successful HTTP response several times, under the CPU and memory limits you specify.
3. Show the conditions, individual results, and reasoning. The YAML also carries a warning that the result is based on a single instance.
4. If the app does not become ready or the results vary too much, explain why and withhold the YAML.

Simply starting an app can change data. Use test databases and message queues when measuring.

## Documentation

- [Contributing](CONTRIBUTING.md#contributing) and [security policy](SECURITY.md#security-policy): available in English
- [Design](docs/design.md), [development conventions](docs/convention.md), and [AI agent instructions](AGENTS.md): currently in Korean only

## License

[Apache License 2.0](LICENSE)
