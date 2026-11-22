---
title: Alpine and musl
description: Why the embedded browser does not run on Alpine, what gcompat does and does not fix, and the -alpine image that uses Alpine's own Chromium.
sidebar:
  order: 3.5
keywords: [alpine, musl, glibc, gcompat, chromium, docker, apk, system browser]
---

## The short version

- **Surfmonkey itself runs on Alpine.** It is a static Go binary (CGO is off), so musl makes no difference to it.
- **The embedded browser does not.** It is Chrome for Testing's headless shell, which Google builds against glibc.
- **So on Alpine, use a system browser.** The `-alpine` image does exactly that: Alpine's own `chromium` package plus a Surfmonkey binary without the embedded archive. On an Alpine host without Docker, `apk add chromium` and run the slim build (`go build ./cmd/surfmonkey`, or `make build-slim`); it finds `/usr/bin/chromium` by itself.

```sh
docker run -d --name surfmonkey -p 9876:9876 --shm-size=1g \
  -e SURFMONKEY_SECURITY_API_KEYS="$(openssl rand -hex 24)" \
  ghcr.io/newfoundcodes/surfmonkey:latest-alpine
```

## What happens with the embedded browser

These are the results of running the pinned headless shell (158.0.8127.36, unpacked with `surfmonkey browser install`) in an Alpine 3.24.4 x86_64 root. They come from a chroot, not from a Docker container.

| Setup | Result |
| --- | --- |
| Plain Alpine | `sh: …/chrome-headless-shell: not found`. The file exists; the message is about its interpreter, `/lib64/ld-linux-x86-64.so.2`, which musl does not ship. |
| `apk add gcompat` only | The interpreter is there now, and the start fails on missing libraries: `libglib-2.0.so.0`, `libgobject-2.0.so.0`, `libnspr4.so`, `libnss3.so`, then (after `apk add glib nss nspr`) `libatk-1.0.so.0`, `libatk-bridge-2.0.so.0`, `libdbus-1.so.3`, `libX11.so.6`, `libXcomposite.so.1`, … The browser needs the same long list of libraries any Chromium needs. |
| `gcompat` plus the libraries that Alpine's `chromium` package pulls in | The shell started, printed its version and took a correct screenshot, once. |

The last row is not a recommendation. `gcompat` is a partial compatibility layer: it provides the loader and a subset of glibc's symbols, and what Chrome asks of glibc can change with any release. It was one run in one environment, and Surfmonkey neither tests nor supports that combination. A full glibc on Alpine (a third-party `glibc` package, or a `gcompat` replacement) is further away still, and was not tried.

## The Alpine image

`Dockerfile.alpine` builds `ghcr.io/newfoundcodes/surfmonkey:<tag>-alpine`:

- Alpine 3.24, with `chromium`, `tini`, `ca-certificates`, `tzdata` and fonts: Liberation, DejaVu, Noto (Latin, Greek, Cyrillic), Noto colour emoji, Noto CJK and the Arabic, Hebrew, Thai and Devanagari scripts. Other scripts need their own `font-noto-<script>` package in a derived image.
- A Surfmonkey binary without the embedded browser (about 40 MiB instead of 116 MiB), configured with `browser.source: system` and `browser.path: /usr/bin/chromium` ([`config.system.yaml`](https://github.com/newfoundcodes/surfmonkey/blob/main/packaging/docker/config.system.yaml), the same file the `-slim` image uses).
- The unprivileged `surfmonkey` user (UID 10001), `tini` as PID 1, `HEALTHCHECK`, the same environment variables and volume as the other images.
- A start-up check at build time: `surfmonkey doctor` launches the browser as the runtime user, renders a test document and takes a screenshot, and fails the build if that does not work. It is skipped when the builder emulates the target architecture, because Chromium under emulation is slow and unreliable.

Build it yourself with `make docker-alpine` or `docker build -f Dockerfile.alpine -t surfmonkey:alpine .`. Everything on the [Docker](/deployment/docker/) page applies: `--shm-size`, the seccomp profile, configuration, Compose.

### It is not a small image

Alpine is small; Chromium is not. The `chromium` package alone is 322 MiB installed on Alpine 3.24, `font-noto-cjk` another 88 MiB, and the whole root of the image's package set measured 1044 MiB in 270 packages. With the Surfmonkey binary the image adds about 1.1 GB to the Alpine base, which is more than the default image (about 0.7 GB over its base) and less than `-slim` (about 1.3 GB). These are sizes of root filesystems built from the Dockerfiles' package lists in a chroot, not `docker images` output. Choose the Alpine image because your platform standardises on Alpine or musl, not to save space.

### Pick a recent Alpine release

The Chromium you get is whatever the Alpine branch ships. When this was written: Alpine 3.22 shipped Chromium 142.0.7444.59, 3.23 shipped 149.0.7827.53 and 3.24 shipped 158.0.8127.36, the version `browsers.lock.json` pins for the embedded browser. The image uses 3.24, and Dependabot proposes newer releases.

The age of the branch matters in practice. Screenshots through Alpine 3.22's Chromium 142 came back with part of the page repeated lower in the image in 5 of 16 `surfmonkey shot` runs and 8 of 100 API requests. The same pages were clean in all 76 captures through Alpine 3.24's Chromium 158, in all 60 through Debian bookworm's Chromium 150 and in all 88 through the embedded Chrome 158. The cause was not investigated. Check `chromium --version` inside your image, keep Alpine current, and run `surfmonkey doctor` and a test screenshot after every base image change.

### Sandbox and user namespaces

Alpine's Chromium needs user namespaces for its sandbox, like every Chromium, so the [seccomp profile](/deployment/docker/#shared-memory-and-the-sandbox) applies. Where namespaces are denied, Alpine's build behaves differently from Debian's: Debian's Chromium and the embedded browser refuse to start (`No usable sandbox!`), whereas Alpine's answers the DevTools handshake and aborts about a second later, when it first needs a sandboxed helper process. Surfmonkey handles both: it retries without the sandbox in either case (`browser.sandboxFallback`), says so in the log and reports `sandbox: false`. If the unsandboxed browser dies just as quickly, the sandbox was not the cause and the configured setting is restored.

## What was and was not verified

Verified, on Alpine 3.24.4 x86_64 in a chroot: the package set installs and the font coverage renders (emoji, CJK, Arabic, Hebrew, Thai and Devanagari in one screenshot); the user creation commands work in BusyBox; `surfmonkey doctor` passes as the unprivileged user; the server starts under `tini` as that user and takes screenshots, with the sandbox fallback taking effect where namespaces are denied.

Not verified: a build or run of the image itself (no Docker daemon was available), the `linux/arm64` image, the sandbox working *on* in a container, or the CI workflow that publishes the image. The first pull request that touches a Dockerfile runs a smoke test of every variant, and that is where those get checked.
