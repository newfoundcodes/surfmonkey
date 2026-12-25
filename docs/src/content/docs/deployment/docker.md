---
title: Docker
description: Running the official image and choosing between its four variants, tags per Chromium version, shared memory and sandbox considerations, configuration through files and variables, Compose, health checks, resource limits and building your own image.
sidebar:
  order: 3
keywords: [docker, container, compose, shm size, sandbox, ghcr, slim, distroless, alpine, musl, chromium version tags]
---

## Run

```sh
docker run -d --name surfmonkey \
  -p 9876:9876 \
  --shm-size=1g \
  -e SURFMONKEY_SECURITY_API_KEYS="$(openssl rand -hex 24)" \
  ghcr.io/newfoundcodes/surfmonkey:latest
curl -s localhost:9876/health | jq .status
```

Tags: `latest` (latest release), `1`, `1.0`, `1.0.0` (immutable), `edge` (main branch), `sha-<commit>`. Every variant below has its own suffix on all of them: `1.0.0-distroless`, `latest-slim`, `edge-alpine`, … Images are published for `linux/amd64` and `linux/arm64`, signed with cosign and carry SBOM and build-provenance attestations for every variant — see [Verifying releases](/deployment/verifying-releases/).

### Four variants

| Aspect | `<tag>` | `<tag>-distroless` | `<tag>-slim` | `<tag>-alpine` |
| --- | --- | --- | --- | --- |
| Base | Debian bookworm-slim | `gcr.io/distroless/cc-debian12:nonroot` | Debian bookworm-slim | Alpine 3.24 |
| Browser | the [embedded](/concepts/embedded-browser/) Chrome for Testing headless shell, pinned in `browsers.lock.json` | the same | Debian's `chromium` package | Alpine's `chromium` package |
| Browser updates | with Surfmonkey: a new release | with Surfmonkey: a new release | rebuild, or `apt-get upgrade` in a derived image | rebuild, or `apk upgrade` in a derived image |
| Shell | yes | **no**, and no package manager | yes | yes (BusyBox) |
| User | `surfmonkey` (UID 10001) | `nonroot` (UID 65532) | `surfmonkey` (UID 10001) | `surfmonkey` (UID 10001) |
| Added to the base image | about 0.7 GB | about 100 MB less than the default | about 1.3 GB | about 1.1 GB |

All four read the same configuration (`slim` and `alpine` with `browser.source: system`) and behave identically over the API. How to choose:

- **Default** unless you have a reason not to: the browser is the one Surfmonkey is tested against, and it moves with Surfmonkey.
- **`-distroless`** when your images are scanned or when the pages you render are untrusted: far fewer packages for scanners to flag, no shell for an attacker to use. Prefer the Debian variants when operators expect to shell into containers.
- **`-slim`** when the distribution should own the browser: security updates arrive through Debian's channel, your policy forbids binaries downloaded from Google's storage, or the browser has to be one your security team has already reviewed. The name describes the Surfmonkey binary (40 MiB instead of 116 MiB, because it carries no browser archive), not the image: Chromium's dependency tree comes with the package, so this is the *largest* variant.
- **`-alpine`** when your platform standardises on Alpine or musl. The embedded browser is built against glibc and does not start there; see [Alpine and musl](/deployment/alpine-musl/) for what was tried and what the image contains.

The sizes are root-filesystem growth over each base, measured on `linux/amd64` in chroots built from the Dockerfiles' package lists; Docker was not available for the measurement, so `docker images` will differ somewhat. The distroless figure is carried over from this page's earlier text and was not remeasured.

### Tags per Chromium version

The variants that embed the browser (the default and `-distroless`) are also tagged with the Chromium they carry, on every release: `chromium-158.0` and `chromium-158.0.8127.36`, and with the suffix `chromium-158.0-distroless` and `chromium-158.0.8127.36-distroless`. The version comes from `internal/bundled/browsers.lock.json` when the release is built. `158.0` is Chrome's major and minor version; the minor is always `0`, so it identifies the major version.

Both tags move: `chromium-158.0` points to the newest Surfmonkey release that embeds Chromium 158, `chromium-158.0.8127.36` to the newest one that embeds that exact build, and a later Surfmonkey release built with the same Chromium takes them over. Use them to stay on a Chromium major while Surfmonkey updates; pin `1.0.0` (or a digest) to stop everything from moving. The prefix keeps them apart from Surfmonkey's own `1.0` tags.

`-slim` and `-alpine` get no such tag, because their Chromium is whatever the distribution packaged when the image was built. Ask the image: `docker run --rm --entrypoint chromium ghcr.io/newfoundcodes/surfmonkey:latest-slim --version`, or `surfmonkey doctor` in the running container.

## What is inside

The default image; the others differ as the table above says.

- Debian bookworm-slim with only the shared libraries Chromium needs (no browser package), fonts (Liberation, DejaVu, Noto core/CJK/colour emoji), `tini`, `tzdata`, CA certificates.
- `/usr/local/bin/surfmonkey` with the [embedded browser](/concepts/embedded-browser/), already unpacked into `/opt/surfmonkey/browser` at image build time so containers start instantly and the root filesystem can be read-only.
- `/etc/surfmonkey/config.yaml` (binds `0.0.0.0:9876`, JSON logs, `browser.bundleDir: /opt/surfmonkey/browser`), `/var/lib/surfmonkey` owned by UID 10001.
- `ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/surfmonkey"]`, `CMD ["serve"]`, `HEALTHCHECK` running `surfmonkey health` every 30 s.
- Runs as the unprivileged `surfmonkey` user; the Chromium sandbox stays on when the runtime allows user namespaces.

## Shared memory and the sandbox

Chromium uses `/dev/shm` for rendering buffers; Docker's default 64 MB is too small for large pages and leads to crashes (`session_closed`, "browser process exited"). Either pass `--shm-size=1g` or set `browser.args: ["--disable-dev-shm-usage"]` (the packaged `docker-compose.yml` does both).

The sandbox needs user namespaces. Docker's default seccomp profile blocks `clone` with `CLONE_NEWUSER` and `unshare`, so the browser cannot build its sandbox under it. The repository ships a profile written for this image, [`packaging/docker/seccomp.json`](https://github.com/newfoundcodes/surfmonkey/blob/main/packaging/docker/seccomp.json): Docker's allow-list minus the administrative syscalls (`mount`, `bpf`, `ptrace`, module loading, …) plus the four the sandbox needs (`clone`/`clone3` with namespace flags, `unshare`, `chroot`). Use it:

```sh
curl -fsSLO https://raw.githubusercontent.com/newfoundcodes/surfmonkey/main/packaging/docker/seccomp.json
docker run -d -p 9876:9876 --shm-size=1g \
  --security-opt seccomp=seccomp.json --cap-drop ALL \
  ghcr.io/newfoundcodes/surfmonkey:latest
```

That keeps Chromium's sandbox *and* a syscall filter around the whole container, with no capabilities at all. The alternatives are weaker: `--security-opt seccomp=unconfined` keeps the sandbox but drops Docker's filter; `SURFMONKEY_BROWSER_NO_SANDBOX=true` keeps Docker's filter but drops the sandbox. When nothing is configured, the browser fails to sandbox on the first launch and the image's `browser.sandboxFallback: true` relaunches it without the sandbox, logging a warning and reporting `sandbox: false` in `/api/v1/system/info` and `[WARN] sandbox off` in `doctor` — the container works out of the box, but check before relying on the sandbox. Set `SURFMONKEY_BROWSER_SANDBOX_FALLBACK=false` once the profile is in place so a regression fails loudly instead. `doctor` also warns when the process runs as root: none of the images does, and a custom image should not either. Where user namespaces are denied, the Debian images' browsers refuse to start and Alpine's starts and then aborts; the fallback covers both ([Alpine and musl](/deployment/alpine-musl/#sandbox-and-user-namespaces)).

## Configuration

Mount a file and/or pass variables:

```sh
docker run -d -p 9876:9876 --shm-size=1g \
  -v "$PWD/surfmonkey.yaml:/etc/surfmonkey/config.yaml:ro" \
  -e SURFMONKEY_SECURITY_API_KEYS=… \
  -e SURFMONKEY_SECURITY_MAX_CONCURRENT_REQUESTS=12 \
  ghcr.io/newfoundcodes/surfmonkey:1.0.0
```

A change to the mounted file reaches the running container with `docker kill --signal=HUP surfmonkey` (the image runs under `tini`, which hands the signal on) or `POST /api/v1/admin/reload`; it applies what can change without a restart and reports the rest ([Reloading the configuration](/operations/reload/)). Environment variables are fixed when the container starts, so changing one means recreating it.

Downloads, the job database (`jobs.persistence`) and session snapshots (`sessions.persistence`) live in `/var/lib/surfmonkey`, the image's `dataDir` and declared volume. With a `tmpfs` there (the compose file below) the container is fully disposable and a restart starts with an empty queue; mount a named volume instead when queued jobs or sessions should survive a container replacement, or point the job queue at Redis (`jobs.queue.backend: redis`) and keep results in S3. Everything else is stateless, and the image runs with `--read-only` when `/tmp` and `/var/lib/surfmonkey` are writable mounts.

## Compose

```yaml title="docker-compose.yml"
services:
  surfmonkey:
    image: ghcr.io/newfoundcodes/surfmonkey:latest
    restart: unless-stopped
    ports: ["9876:9876"]
    environment:
      SURFMONKEY_SECURITY_API_KEYS_FILE: /run/secrets/surfmonkey_api_key   # Compose secret, never in `docker inspect`
      SURFMONKEY_SECURITY_MAX_CONCURRENT_REQUESTS: "8"
      SURFMONKEY_SESSIONS_MAX: "32"
      SURFMONKEY_LOGGING_FORMAT: json
    shm_size: 1gb
    read_only: true            # the browser is pre-unpacked in the image; only /tmp and the state dir need to be writable
    tmpfs:
      - /tmp:size=1g
      - /var/lib/surfmonkey:uid=10001,gid=10001,size=1g
    security_opt: ["seccomp=./seccomp.json"]   # packaging/docker/seccomp.json: Docker's filter plus the sandbox's namespaces
    cap_drop: [ALL]
    healthcheck:
      test: ["CMD", "/usr/local/bin/surfmonkey", "health"]
      interval: 30s
      timeout: 5s
      retries: 3
      start_period: 20s
    stop_grace_period: 45s     # > drainDelay + sessionHandoff + shutdownTimeout
    deploy:
      resources:
        limits: { memory: 2g, cpus: "2" }
    secrets: [surfmonkey_api_key]
secrets:
  surfmonkey_api_key:
    file: ./surfmonkey_api_key.txt   # or `external: true` for a swarm/compose managed secret
```

Every `SURFMONKEY_*` variable has a `_FILE` twin that reads the value from a file, which is how Compose and Kubernetes secrets reach the process without appearing in the container's environment ([Secrets](/configuration/security/#secrets)).

The guards keep an eye on the `tmpfs` sizes: a `/dev/shm` or state mount below `limits.guards.minFreeShmBytes`/`minFreeDiskBytes` fails `/readyz` with the reason instead of crashing tabs mid-render.

```sh
openssl rand -hex 24 > surfmonkey_api_key.txt && chmod 600 surfmonkey_api_key.txt
curl -fsSLO https://raw.githubusercontent.com/newfoundcodes/surfmonkey/main/packaging/docker/seccomp.json
docker compose up -d
docker compose logs -f surfmonkey
```

## Resource limits

Set a memory limit with headroom for Chromium (2 GB for 4–6 slots, 4 GB for 8–12) and expect the OOM killer to hit Chromium first — Surfmonkey restarts it. CPU limits throttle rendering; two cores for eight slots is a floor, not a target. `pids-limit` must allow a few hundred processes/threads per Chromium instance.

## Debugging inside the container

```sh
docker exec -it surfmonkey surfmonkey doctor
docker exec -it surfmonkey surfmonkey config show
docker exec -it surfmonkey surfmonkey browser info
docker logs surfmonkey 2>&1 | jq -r 'select(.level=="ERROR")'
```

The distroless variant has no shell, so `docker exec` only runs the binary itself (`docker exec surfmonkey /usr/local/bin/surfmonkey doctor`); for a shell, attach a debugging container to its namespaces (`docker run --rm -it --pid container:surfmonkey --network container:surfmonkey busybox`, or `kubectl debug` on Kubernetes).

## Building your own image

The repository `Dockerfile` is a two-stage build (Go builder → Debian runtime); `Dockerfile.distroless` adds a staging step that collects Chromium's dependencies and copies them onto the distroless base; `Dockerfile.slim` and `Dockerfile.alpine` build the binary without the browser and install the distribution's Chromium. Build args `VERSION`, `COMMIT` and `DATE` stamp the binary:

```sh
docker build -t surfmonkey:dev --build-arg VERSION=dev .
docker build -t surfmonkey:dev-distroless -f Dockerfile.distroless .
docker build -t surfmonkey:dev-slim -f Dockerfile.slim .
docker build -t surfmonkey:dev-alpine -f Dockerfile.alpine .
```

`make docker`, `make docker-slim` and `make docker-alpine` do the same with the version stamped. The two system-browser Dockerfiles end their build by running `surfmonkey doctor` as the runtime user, so a broken browser package fails the build rather than the first request. After a build, `packaging/docker/smoke-test.sh <image>` starts it with the seccomp profile, waits for `/health` and checks that a screenshot comes back as a PNG; the pull request workflow runs it for every variant.

The build stage runs `go run ./tools/bundle fetch` for the target architecture and compiles with `-tags bundled`, so the image never depends on a distribution browser; the runtime stage then runs `surfmonkey browser install --browser.bundle-dir /opt/surfmonkey/browser` to unpack it into the image. Multi-arch builds cross-compile Go on the build platform and only run the unpack step under emulation. Chromium does not run there, so the browser is started once at build time only in the image of the builder's own architecture; the other one builds its font and shader caches on its first launch.

For a different base that keeps the embedded browser, keep three things: glibc (the embedded browser is Google's build and does not start on musl, see [Alpine and musl](/deployment/alpine-musl/)), the shared libraries listed in the repository `Dockerfile`, and fonts. A minimal custom image is:

```dockerfile
FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates libasound2 libatk-bridge2.0-0 libatk1.0-0 libatspi2.0-0 libdbus-1-3 libexpat1 \
      libgbm1 libglib2.0-0 libnspr4 libnss3 libudev1 libx11-6 libxcb1 libxcomposite1 libxdamage1 \
      libxext6 libxfixes3 libxkbcommon0 libxrandr2 fonts-liberation \
    && rm -rf /var/lib/apt/lists/*
COPY surfmonkey /usr/local/bin/surfmonkey            # a release binary, browser included
RUN surfmonkey browser install --browser.bundle-dir /opt/surfmonkey/browser
USER 10001
ENTRYPOINT ["/usr/local/bin/surfmonkey", "serve", "--server.host", "0.0.0.0", "--browser.bundle-dir", "/opt/surfmonkey/browser"]
```
