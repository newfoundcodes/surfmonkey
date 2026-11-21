---
title: Docker
description: Running the official image, shared memory and sandbox considerations, configuration through files and variables, Compose, health checks, resource limits and building your own image.
sidebar:
  order: 3
keywords: [docker, container, compose, shm size, sandbox, ghcr]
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

Tags: `latest` (latest release), `1`, `1.0`, `1.0.0` (immutable), `edge` (main branch), `sha-<commit>`. Images are published for `linux/amd64` and `linux/arm64` and signed through GitHub's OIDC provenance.

## What is inside

- Debian bookworm-slim with only the shared libraries Chromium needs (no browser package), fonts (Liberation, DejaVu, Noto core/CJK/colour emoji), `tini`, `tzdata`, CA certificates.
- `/usr/local/bin/surfmonkey` with the [embedded browser](/concepts/embedded-browser/), already unpacked into `/opt/surfmonkey/browser` at image build time so containers start instantly and the root filesystem can be read-only.
- `/etc/surfmonkey/config.yaml` (binds `0.0.0.0:9876`, JSON logs, `browser.bundleDir: /opt/surfmonkey/browser`), `/var/lib/surfmonkey` owned by UID 10001.
- `ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/surfmonkey"]`, `CMD ["serve"]`, `HEALTHCHECK` running `surfmonkey health` every 30 s.
- Runs as the unprivileged `surfmonkey` user; the Chromium sandbox stays on when the runtime allows user namespaces.

## Shared memory and the sandbox

Chromium uses `/dev/shm` for rendering buffers; Docker's default 64 MB is too small for large pages and leads to crashes (`session_closed`, "browser process exited"). Either pass `--shm-size=1g` or set `browser.args: ["--disable-dev-shm-usage"]` (the packaged `docker-compose.yml` does both).

The sandbox needs user namespaces. On Docker with the default seccomp profile, `clone` with `CLONE_NEWUSER` is blocked, so either:

- run with a Chromium-aware seccomp profile or `--security-opt seccomp=unconfined` (keeps the sandbox, drops Docker's syscall filter), or
- set `SURFMONKEY_BROWSER_NO_SANDBOX=true` (drops Chromium's sandbox, keeps Docker's filter).

Both are common; the first is preferable when the pages you render are untrusted. When neither is configured, the browser fails to sandbox on the first launch and Surfmonkey's `browser.sandboxFallback` relaunches it without the sandbox, logging a warning and reporting `sandbox: false` in `/api/v1/system/info` — so the container works out of the box, but check that field before relying on the sandbox. Set `SURFMONKEY_BROWSER_SANDBOX_FALLBACK=false` to fail instead.

## Configuration

Mount a file and/or pass variables:

```sh
docker run -d -p 9876:9876 --shm-size=1g \
  -v "$PWD/surfmonkey.yaml:/etc/surfmonkey/config.yaml:ro" \
  -e SURFMONKEY_SECURITY_API_KEYS=… \
  -e SURFMONKEY_SECURITY_MAX_CONCURRENT_REQUESTS=12 \
  ghcr.io/newfoundcodes/surfmonkey:1.0.0
```

Downloads, the job database (`jobs.persistence`) and session snapshots (`sessions.persistence`) live in `/var/lib/surfmonkey`, the image's `dataDir` and declared volume. With a `tmpfs` there (the compose file below) the container is fully disposable and a restart starts with an empty queue; mount a named volume instead when queued jobs or sessions should survive a container replacement, or point the job queue at Redis (`jobs.queue.backend: redis`) and keep results in S3. Everything else is stateless, and the image runs with `--read-only` when `/tmp` and `/var/lib/surfmonkey` are writable mounts.

## Compose

```yaml title="docker-compose.yml"
services:
  surfmonkey:
    image: ghcr.io/newfoundcodes/surfmonkey:latest
    restart: unless-stopped
    ports: ["9876:9876"]
    environment:
      SURFMONKEY_SECURITY_API_KEYS: ${SURFMONKEY_API_KEY:?set SURFMONKEY_API_KEY}
      SURFMONKEY_SECURITY_MAX_CONCURRENT_REQUESTS: "8"
      SURFMONKEY_SESSIONS_MAX: "32"
      SURFMONKEY_LOGGING_FORMAT: json
    shm_size: 1gb
    read_only: true            # the browser is pre-unpacked in the image; only /tmp and the state dir need to be writable
    tmpfs:
      - /tmp:size=1g
      - /var/lib/surfmonkey:uid=10001,gid=10001,size=1g
    security_opt: ["seccomp=unconfined"]
    cap_drop: [ALL]
    cap_add: [SYS_ADMIN]       # only needed by the Chromium sandbox on some runtimes; drop it with noSandbox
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
```

The guards keep an eye on the `tmpfs` sizes: a `/dev/shm` or state mount below `limits.guards.minFreeShmBytes`/`minFreeDiskBytes` fails `/readyz` with the reason instead of crashing tabs mid-render.

```sh
SURFMONKEY_API_KEY=$(openssl rand -hex 24) docker compose up -d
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

## Building your own image

The repository `Dockerfile` is a two-stage build (Go builder → Debian runtime). Build args `VERSION`, `COMMIT` and `DATE` stamp the binary:

```sh
docker build -t surfmonkey:dev --build-arg VERSION=dev .
```

The build stage runs `go run ./tools/bundle fetch` for the target architecture and compiles with `-tags bundled`, so the image never depends on a distribution browser; the runtime stage then runs `surfmonkey browser install --browser.bundle-dir /opt/surfmonkey/browser` to unpack it into the image. Multi-arch builds cross-compile Go on the build platform and only run the unpack step under emulation.

For a different base, keep three things: glibc (the embedded browser is Google's build; Alpine's musl does not work), the shared libraries listed in the repository `Dockerfile`, and fonts. A minimal custom image is:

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
