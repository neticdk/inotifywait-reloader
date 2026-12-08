# inotifywait-reloader

[![CI](https://github.com/neticdk/inotifywait-reloader/actions/workflows/ci.yaml/badge.svg)](https://github.com/neticdk/inotifywait-reloader/actions/workflows/ci.yaml)
[![License](https://img.shields.io/github/license/neticdk/inotifywait-reloader)](LICENSE)

inotifywait-reloader is a sidecar container that watches files and directories and reloads a service when they change.
It reloads the service either with an HTTP request or with a SIGHUP signal.

## How it works

Run the container in the same pod as the service, and mount the volume that holds the service configuration into both containers.
The reloader watches the paths in `WATCH_PATHS` with inotify.
It watches directories recursively, including directories that are created later.

A change is a file or directory that is created, written, removed or renamed.
One update of a mounted ConfigMap or Secret produces several changes within milliseconds.
The reloader waits until the paths have been unchanged for one second, and then reloads the service once.
Paths that never stop changing get a reload ten seconds after the first change.

The reloader sends the reload in one of two ways:

- With `RELOAD_METHOD` set to `HTTP`, it sends a request to `REQ_URL` and retries until the service answers with `REQ_STATUS_CODE`.
- With `RELOAD_METHOD` set to `SIGHUP`, it sends SIGHUP to every process whose command line starts with `SERVICE_NAME`.

A failed reload is logged, and the reloader goes on watching.
An invalid configuration stops the container with exit code 1.
So does a watched path that does not exist, at start or after a change, and Kubernetes then restarts the container.

## Configuration

The reloader reads its configuration from environment variables.

| Name              | Description                                                                                            | Default |
| ----------------- | ------------------------------------------------------------------------------------------------------ | ------- |
| `WATCH_PATHS`     | Files and directories to watch, separated by commas or whitespace. Required.                           |         |
| `RELOAD_METHOD`   | `HTTP` or `SIGHUP`.                                                                                    | `HTTP`  |
| `REQ_URL`         | URL of the reload endpoint. Without a scheme, `http://` is assumed. Required with `HTTP`.              |         |
| `REQ_METHOD`      | HTTP method of the reload request, `GET` or `POST`.                                                    | `GET`   |
| `REQ_RETRY_COUNT` | Number of attempts for each reload request, at least 1.                                                | `5`     |
| `REQ_RETRY_DELAY` | Seconds to wait between attempts, from 0 to 3600.                                                      | `5`     |
| `REQ_TIMEOUT`     | Seconds to wait for an answer to each attempt, from 1 to 3600.                                         | `10`    |
| `REQ_STATUS_CODE` | Status code that marks the reload as successful, from 100 to 599.                                      | `200`   |
| `SERVICE_NAME`    | Regular expression that the start of the service command line must match. Required with `SIGHUP`.     |         |

A path can hold the wildcards `*`, `?` and `[...]`.
As in a shell, a wildcard does not match a name that starts with a dot, so `/etc/config/*` leaves out `..data` and other hidden names.
The reloader expands them at start and again before each reload.
A file that starts to match later is watched from the next reload on, so watch its directory to see new files at once.
The reloader does not follow redirects, so a `3xx` answer is compared with `REQ_STATUS_CODE` as it is.
Many services, such as Prometheus and Alertmanager, accept reload requests only with `POST`.

## Reload with an HTTP request

```yaml
spec:
  containers:
    - name: alertmanager
      image: quay.io/prometheus/alertmanager
      volumeMounts:
        - name: config
          mountPath: /etc/alertmanager
    - name: config-reloader
      image: ghcr.io/neticdk/inotifywait-reloader:latest
      env:
        - name: WATCH_PATHS
          value: /etc/alertmanager
        - name: REQ_URL
          value: http://localhost:9093/-/reload
        - name: REQ_METHOD
          value: POST
      securityContext:
        allowPrivilegeEscalation: false
        readOnlyRootFilesystem: true
        capabilities:
          drop:
            - ALL
      volumeMounts:
        - name: config
          mountPath: /etc/alertmanager
          readOnly: true
  volumes:
    - name: config
      configMap:
        name: alertmanager-config
```

## Reload with SIGHUP

A container can signal a process in another container only when the pod shares one process namespace.
Set `shareProcessNamespace: true` on the pod.
The reloader checks this at start and stops when the pod does not share its process namespace.

The kernel lets a process signal another process only when both run as the same user, or when the sender has the `KILL` capability.
Run the reloader as the user of the service, for example with `runAsUser` in the pod security context.

```yaml
spec:
  shareProcessNamespace: true
  securityContext:
    runAsUser: 65534
    runAsNonRoot: true
  containers:
    - name: service
      image: example.org/service
      command: ["/bin/service", "--config=/etc/service/config.yaml"]
      volumeMounts:
        - name: config
          mountPath: /etc/service
    - name: config-reloader
      image: ghcr.io/neticdk/inotifywait-reloader:latest
      env:
        - name: RELOAD_METHOD
          value: SIGHUP
        - name: SERVICE_NAME
          value: /bin/service
        - name: WATCH_PATHS
          value: /etc/service
      volumeMounts:
        - name: config
          mountPath: /etc/service
          readOnly: true
  volumes:
    - name: config
      configMap:
        name: service-config
```

## Image

The image is published to `ghcr.io/neticdk/inotifywait-reloader` for `linux/amd64` and `linux/arm64`.
Each release is tagged with its version, such as `v0.1.0`, and the latest release is also tagged `latest`.
A release candidate, such as `v0.2.0-rc.1`, gets only its own tag.

GoReleaser builds the image with ko, which puts the reloader binary on the distroless static image.
It runs as user and group 65534 (`nobody`).

Every release image carries a signed build provenance attestation.
Verify it with the GitHub CLI:

```bash
gh attestation verify oci://ghcr.io/neticdk/inotifywait-reloader:v0.1.0 \
  --repo neticdk/inotifywait-reloader \
  --signer-workflow neticdk/shared-github-actions/.github/workflows/go-cd.yaml \
  --source-ref refs/tags/v0.1.0
```

## Development

| Command         | Effect                                                         |
| --------------- | -------------------------------------------------------------- |
| `make build`    | Builds the binary.                                             |
| `make test`     | Runs the tests with the race detector.                         |
| `make lint`     | Runs golangci-lint.                                            |
| `make snapshot` | Builds the release archives and the image without publishing them. |
| `make scan`     | Scans the image from `make snapshot` with Trivy.               |

The watch tests also pass on macOS, but the reloader targets Linux and its inotify interface.

## Releases

[RELEASING.md](RELEASING.md) describes how to tag releases and release candidates, and how to write release notes.

## License

[MIT](LICENSE)
