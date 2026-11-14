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

- Debian bookworm-slim, Chromium from Debian with the matching sandbox helper, fonts (Liberation, DejaVu, Noto core/CJK/colour emoji), `tini`, `tzdata`, CA certificates.
- `/usr/local/bin/surfmonkey`, `/etc/surfmonkey/config.yaml` (binds `0.0.0.0:9876`, JSON logs), `/var/lib/surfmonkey` owned by UID 10001.
- `ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/surfmonkey"]`, `CMD ["serve"]`, `HEALTHCHECK` running `surfmonkey health` every 30 s.
- Runs as the unprivileged `surfmonkey` user; the Chromium sandbox stays on when the runtime allows user namespaces.

## Shared memory and the sandbox

Chromium uses `/dev/shm` for rendering buffers; Docker's default 64 MB is too small for large pages and leads to crashes (`session_closed`, "browser process exited"). Either pass `--shm-size=1g` or set `browser.args: ["--disable-dev-shm-usage"]` (the packaged `docker-compose.yml` does both).

The sandbox needs user namespaces. On Docker with the default seccomp profile, `clone` with `CLONE_NEWUSER` is blocked, so either:

- run with a Chromium-aware seccomp profile or `--security-opt seccomp=unconfined` (keeps the sandbox, drops Docker's syscall filter), or
- set `SURFMONKEY_BROWSER_NO_SANDBOX=true` (drops Chromium's sandbox, keeps Docker's filter).

Both are common; the first is preferable when the pages you render are untrusted.

## Configuration

Mount a file and/or pass variables:

```sh
docker run -d -p 9876:9876 --shm-size=1g \
  -v "$PWD/surfmonkey.yaml:/etc/surfmonkey/config.yaml:ro" \
  -e SURFMONKEY_SECURITY_API_KEYS=… \
  -e SURFMONKEY_SECURITY_MAX_CONCURRENT_REQUESTS=12 \
  ghcr.io/newfoundcodes/surfmonkey:1.0.0
```

Downloads and the browser profile live in `/var/lib/surfmonkey`; mount a volume there if sessions download large files. Everything else is stateless.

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
    security_opt: ["seccomp=unconfined"]
    cap_drop: [ALL]
    cap_add: [SYS_ADMIN]       # only needed by the Chromium sandbox on some runtimes; drop it with noSandbox
    healthcheck:
      test: ["CMD", "/usr/local/bin/surfmonkey", "health"]
      interval: 30s
      timeout: 5s
      retries: 3
      start_period: 20s
    deploy:
      resources:
        limits: { memory: 2g, cpus: "2" }
```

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
docker exec -it surfmonkey sh -c 'chromium --version'
docker logs surfmonkey 2>&1 | jq -r 'select(.level=="ERROR")'
```

## Building your own image

The repository `Dockerfile` is a two-stage build (Go builder → Debian runtime). Build args `VERSION`, `COMMIT` and `DATE` stamp the binary:

```sh
docker build -t surfmonkey:dev --build-arg VERSION=dev .
```

For a different base (Alpine, distroless) note that Chromium needs glibc-compatible builds, fonts and a sandbox helper; `chromedp/headless-shell` is a lean alternative base whose binary Surfmonkey auto-detects at `/headless-shell/headless-shell`:

```dockerfile
FROM chromedp/headless-shell:latest
COPY surfmonkey /usr/local/bin/surfmonkey
ENTRYPOINT ["/usr/local/bin/surfmonkey", "serve", "--server.host", "0.0.0.0"]
```
