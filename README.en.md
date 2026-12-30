# kube-dryfit

[한국어](README.md)

kube-dryfit is a CLI that runs your app before deployment, measures how long it takes to become ready, and recommends a Kubernetes `startupProbe` as YAML along with the calculation behind it. It never pulls images while measuring, so it also works in air-gapped environments.

**This is an early version.** It covers only the `startupProbe` of single-container HTTP apps. Verify the recommendation under your own deployment conditions. See [tested environments and limitations](#tested-environments-and-limitations) below.

## Why measure before deploying?

The time an app takes to start accepting requests depends on its CPU limit, the machine, and how many containers start at once. Reusing settings from another environment can cause an app that would have started normally to be restarted.

Here is what happened with one real Spring Boot app. Each recommendation came from 5 runs per condition in Docker. Pods using that recommendation were then started 5 times on k3s.

| Recommendation based on | Median time to ready in Docker | Recommended wait | Pods per k3s run | Pods restarted at least once / total |
|---|---:|---:|---:|---:|
| 4 concurrent starts | 21.2s | 45s | 4 | 0/20 |
| 8 concurrent starts | 44.0s | 90s | 8 | 0/40 |
| Single starts | 7.3s | 30s | 8 | **40/40** |

With the 30s derived from single starts, only 8 of 40 Pods became ready within 4 minutes when 8 started together. These results are from WSL2 with 4 CPUs, no CPU limit, and 768Mi of memory. The slowdown varies by app and machine, so measure your own app instead of reusing these ratios.

## Quick start

Measuring requires the `docker` CLI and a local Docker daemon, and building requires Go 1.27.5, as specified in [go.mod](go.mod). You can also [download the binary](#1-download-the-binary-and-copy-it-over) instead of building it. Remote Docker daemons are not supported.

You can try it with the sample app in this repository. Building its image pulls the `golang` image if you do not have it locally.

```sh
git clone https://github.com/yang482/kube-dryfit.git
cd kube-dryfit
docker build -t sample-app:local testdata/sample-app
go run ./cmd/kube-dryfit measure --image sample-app:local --port 8080 --path /ready --cpu 500m --memory 64Mi
```

This is the output from a run on a Mac. The starting message and warnings about the environment go to standard error separately.

```text
run 1/3: ready after 0.078s (HTTP 200, host elapsed 0.094s)
run 2/3: ready after 0.070s (HTTP 200, host elapsed 0.095s)
run 3/3: ready after 0.086s (HTTP 200, host elapsed 0.103s)
image: sample-app:local (sha256:536c9986c113848e34e9bbf1d828367f752ce022c3489c67e6bb09f7eea39262, linux/arm64)
environment: Docker 29.10.2 on linux/arm64, CPUs 10, memory 3.8GiB
requested limits: cpu 500m, memory 64Mi
runs: 3 requested, 3 completed, 3 ready, 0 failed
startup time: min 0.070s, median 0.078s, max 0.086s (samples: 3)

startupProbe recommendation: Single-instance measurement; concurrent startup not verified
basis: slowest run 0.086s; max(0.086s x 2, 30.000s) = 30.000s; rounded up to 1s x 30 = 30s
note: these runs may have missed an occasional slow start; more --runs make it easier to find

# Single-instance measurement; concurrent startup not verified
# CPU 500m, memory 64Mi, slowest single-instance run 0.086s
startupProbe:
  httpGet:
    path: /ready
    port: 8080
  periodSeconds: 1
  timeoutSeconds: 1
  failureThreshold: 30
```

The recommendation waits twice as long as the slowest run, and never less than 30 seconds. It probes every second if the slowest run is under 5 seconds, and every 5 seconds otherwise. Add the YAML to the matching container under `spec.template.spec.containers[]` in your Deployment.

## Measure your own app

**Use only test databases and message queues.** Simply starting an app can change data.

### 1. Download the binary and copy it over

Download the Linux archive and `SHA256SUMS` from [Releases](https://github.com/yang482/kube-dryfit/releases). Set `VERSION` to a version listed there, and set `ARCH` to `arm64` for an ARM64 server.

```sh
VERSION=v0.1.1
ARCH=amd64
URL=https://github.com/yang482/kube-dryfit/releases/download/$VERSION
curl -fLO "$URL/kube-dryfit_${VERSION}_linux_${ARCH}.tar.gz"
curl -fLO "$URL/SHA256SUMS"
```

For an air-gapped server, download both files on a machine with internet access and copy them over. On the server, the commands below extract the archive and print the version only if the file's checksum and name are listed in `SHA256SUMS`. Use the same `VERSION` and `ARCH` as in the download. If the version is not printed, download both files again.

```sh
VERSION=v0.1.1
ARCH=amd64
FILE="kube-dryfit_${VERSION}_linux_${ARCH}.tar.gz"

sha256sum "$FILE" | grep -Fx -f - SHA256SUMS &&
  tar -xzf "$FILE" &&
  ./kube-dryfit --version
```

To build it yourself, run the following from the repository root. For an ARM64 server, replace `amd64` with `arm64`.

```sh
mkdir -p dist
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o dist/kube-dryfit ./cmd/kube-dryfit
```

For Windows PowerShell, see the commands in the [development conventions](docs/convention.md#linux-반입용-빌드) (in Korean).

The server needs the following. Go does not have to be installed.

- The kube-dryfit binary you downloaded or built above
- The `docker` CLI and a local Docker daemon
- Your app image, already loaded into Docker; you can transfer it with `docker save` and `docker load`

### 2. Measure under your deployment conditions

```sh
./kube-dryfit measure --image my-app:1.0 --port 8080 --path /health/ready \
  --cpu 500m --memory 768Mi --env-file test.env --network my-test-network
```

Each run uses a new container. Two seconds after all results are in, the tool checks that apps that became ready are still running. Containers used for the measurement are removed automatically. A recommendation requires `--cpu`, `--memory`, and at least 3 runs. If the app does not become ready, exits soon after becoming ready, or the results vary too much, you get the reasons instead of the YAML.

### 3. Compare with starting together

Containers can start more slowly when several start together, for example after a server reboots or when you scale up. Set `--concurrency` to the number that may start together on one node to compare it with single starts and base the recommendation on the slower condition.

```sh
./kube-dryfit measure --image my-app:1.0 --port 8080 --path /health/ready \
  --cpu 500m --memory 768Mi --env-file test.env --network my-test-network \
  --concurrency 4 --runs 3
```

If every run completes, this creates 15 containers in total: 3 for the single runs and 12 for the concurrent runs. At most 4 run at the same time.

For concurrent runs, the slowest time to ready in each run is compared, and the recommendation is withheld if it varies too much from run to run. If containers within the same run differ widely, a warning is shown. If something in startup runs one container at a time, such as a database lock, starting more together can take longer, so measure with the number you expect to start together when you deploy.

If the measuring machine has more CPUs than the target node, the slowdown from starting together may appear smaller than it really is. Compare the CPU count and resource limits shown in the output with your deployment environment.

## Options

`--image`, `--port`, and `--path` are required. Run `kube-dryfit --version` to check the version of your binary.

Set `--path` to an endpoint that returns a success response only when the app has finished initializing and can handle requests. An endpoint that returns 200 during initialization makes the measured time shorter than it really is. 3xx responses are not followed, and the recommendation is withheld.

| Option | Default | Meaning |
|---|---|---|
| `--cpu` | Not specified | CPU limit such as `500m` or `0.5`, or `none` for no limit |
| `--memory` | Not specified | Memory limit such as `768Mi` or `1Gi`, which also disables swap for the container; if omitted or `none`, neither a memory limit nor a swap limit is set |
| `--network` | Docker default network | Existing bridge network; `host`, `none`, and `--internal` networks are not supported |
| `--env-file` | None | Environment variable file for testing; its contents are never printed |
| `--runs` | `3` | Number of runs, from 1 to 100 |
| `--concurrency` | `1` | Containers to start together, from 1 to 10; with 2 or more, measures `--runs` single runs, then `--runs` runs started together, and bases the recommendation on the slower condition |
| `--max-wait` | `120s` | Maximum time to wait for the app to become ready, counted separately for each container after its start command completes |
| `--keep-failed` | Off | Stop measuring after the first run where an app does not become ready or exits after becoming ready; only the lowest-numbered failed container is kept, in a stopped state, and it can contain environment variables and logs |
| `--lang` | `en` | Language for results and guidance: `en` or `ko` |

| Exit code | Meaning |
|---|---|
| 0 | Recommendation completed |
| 1 | Tool error, such as failing to connect to Docker or to clean up a container |
| 2 | Invalid input |
| 3 | The app did not become ready, or the recommendation was withheld |
| 130 | Interrupted, for example with Ctrl+C, and cleaned up |

The exit code may look different when you use `go run`.

## Tested environments and limitations

These environments were verified as of December 2026.

| Environment | What was verified |
|---|---|
| Ubuntu 24.04, Docker 28.0.4, x86-64 | Unit tests, Docker integration tests, and exit codes in CI on each code change |
| Ubuntu 26.04 on WSL2, Docker 29.10.2, x86-64 | Measurements of a real app, with the recommendations applied to Pods on k3s v1.37.4 |
| macOS, Docker Desktop (Docker 29.10.2), ARM64 | Unit and integration tests during development |

The real app was a single Spring Boot app. A small Next.js test app was also measured on WSL2 and macOS, but not run in Pods.

- **Running directly on Windows has not been verified yet.** Use WSL2 on Windows.
- Production servers and other Docker versions have not been verified. Measure on a machine similar to your target node.
- Only Linux container images and HTTP GET checks are supported. The image's default command is used; overriding `command` or `args` and mounting configuration files are not supported.
- Concurrent comparisons use a single image. Different apps starting together are not measured.
- Only `startupProbe` is recommended, not `readinessProbe`, `livenessProbe`, or resource limits.
- Apps that exit after the final status check are not detected.
- The longer the wait, the later you find out that an app failed to start.

## Recent changes

- **v0.2.0** — Recommends probing every second for apps that become ready in under 5 seconds. The spread of concurrent runs is judged by comparing the slowest container of each run, so apps that become ready one after another also get a recommendation if that time is consistent. Withholds the recommendation for apps that exit soon after becoming ready.
- **v0.1.1** — Improved the guidance for running out of memory and for timeouts.

See [Releases](https://github.com/yang482/kube-dryfit/releases) for details.

## Documentation

- [Contributing](CONTRIBUTING.md#contributing) and [security policy](SECURITY.md#security-policy): available in English
- [Design](docs/design.md), [development conventions](docs/convention.md), and [AI agent instructions](AGENTS.md): currently in Korean only

## License

[Apache License 2.0](LICENSE)
