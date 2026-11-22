---
title: Air-gapped and offline builds
description: Running Surfmonkey with no network, and building it on a machine that cannot reach storage.googleapis.com, from a directory of pre-downloaded Chrome for Testing archives.
sidebar:
  order: 3.7
keywords: [air-gapped, offline, build from source, mirror, vendor, GOTOOLCHAIN, from-dir, download-only, chrome for testing, storage.googleapis.com, distro packaging, reproducible]
---

## The short version

- **Running needs no network.** The browser is inside the executable and is unpacked on first start; nothing is downloaded at run time.
- **Building needs three things from outside:** the Go toolchain, the Go modules and the pinned Chrome for Testing archives. `go mod vendor` takes care of the modules, and `tools/bundle fetch --download-only` and `--from-dir` take care of the archives.
- **Every archive is checked against `internal/bundled/browsers.lock.json`.** A mirror, a file share or a USB stick cannot change what ends up in the binary, and the archive built offline has the hash that the lock file pins, which is what release builds are held to as well.

## Running without a network

A binary that carries the browser starts, unpacks it into `browser.bundleDir` and renders pages without reaching out. The checks below ran with the network namespace of the machine cut down to a loopback interface:

```sh
surfmonkey browser install   # unpacks and verifies the embedded browser
surfmonkey doctor            # launches it and renders a test page
surfmonkey shot file:///srv/pages/report.html -o report.png
```

What Surfmonkey itself connects to is only what a request or a setting asks for: the pages you render (and the resources they load), `callbackUrl` webhooks, an S3 or MinIO endpoint for job results, an OTLP endpoint for traces, other nodes behind `surfmonkey proxy`, and the release feed when you run `surfmonkey upgrade --check`. There is no telemetry and the server does not look for updates on its own.

For container images the usual air-gap route applies: pull the signed image on a connected machine ([Verifying releases](/deployment/verifying-releases/)), `docker save` it, move the archive and `docker load` it into your registry. The Dockerfiles in the repository download Go modules and the browser while they build, so they are not set up for builds without network access; build the binary as described below and use it where you need it.

## What a build needs

| Needs | Why | Where it comes from |
|---|---|---|
| **Go 1.26 or newer, installed locally** | `go.mod` requires it. With the default `GOTOOLCHAIN=auto` Go tries to download a newer toolchain when the installed one is older. | Your own mirror of go.dev/dl. Set `GOTOOLCHAIN=local` so that a too old toolchain stops with a clear message instead of a network error. |
| **Go modules** | `tools/bundle` and the server use a few third-party modules. | `go mod vendor` on a connected machine: a `vendor/` directory of about 180 MB that travels with the source. A module proxy mirror (`GOPROXY=https://…`) works the way it does for any Go project but was not tried here. |
| **The pinned Chrome for Testing archives** | They become the embedded `bundle.tar.zst`. One zip per platform and build, 105 to 132 MB each for the headless shell. | `go run ./tools/bundle fetch --download-only` on a connected machine, read back with `--from-dir`. |

## Step by step

### On a machine that can reach the internet

```sh
git clone https://github.com/newfoundcodes/surfmonkey.git
cd surfmonkey
go mod vendor

# Every platform in the lock file; add --flavor chrome for the full Chrome build too.
go run ./tools/bundle fetch --all --download-only --cache ./browser-mirror
```

`--download-only` downloads each archive into `./browser-mirror/<version>/`, checks its SHA-256 against the lock file and stops; nothing is built. The last line it prints is the command to run on the other side. Copy the checkout (with `vendor/`) and `browser-mirror/` over.

Download only the platforms you build: leave out `--all` for the host platform, or use `--os` and `--arch`.

### On the machine without network access

```sh
export GOTOOLCHAIN=local
export GOPROXY=off
export GOFLAGS="-mod=vendor -trimpath"
export SURFMONKEY_BUNDLE_FROM_DIR="$PWD/browser-mirror"

make build VERSION=1.0.0      # bin/surfmonkey with the embedded browser
```

- `GOFLAGS` replaces the Makefile's default `-trimpath`, so keep it in the value as above.
- `SURFMONKEY_BUNDLE_FROM_DIR` is the environment form of `--from-dir`. Every `tools/bundle` command that reads archives (`fetch`, `reproduce`) honours it, so `make bundle`, `make bundle-all`, `make cross` and `make test-bundled` need no further change.
- Outside a git checkout `make build` cannot work out a version and uses `0.0.0-dev`; pass `VERSION=` as above.

Then check what you built:

```sh
go run ./tools/bundle verify       # the archives against the lock file
bin/surfmonkey browser verify      # the unpacked browser against the manifest
bin/surfmonkey doctor
```

## `--from-dir`

```sh
go run ./tools/bundle fetch --all --from-dir /srv/mirror/chrome-for-testing
```

`--from-dir` never opens a network connection. For each lock entry it looks for the archive under three names, in this order, and takes the first one whose SHA-256 is the one in the lock file:

| Layout | Path | Typical source |
|---|---|---|
| Flat | `<dir>/chrome-headless-shell-linux64.zip` | files copied by hand |
| Download cache | `<dir>/<version>/chrome-headless-shell-linux64.zip` | `fetch --download-only --cache <dir>` |
| Storage bucket | `<dir>/<version>/<platform>/chrome-headless-shell-linux64.zip` | a mirror of Google's `chrome-for-testing-public` bucket (`gsutil rsync`, `wget -m`) |

A file with another checksum is skipped, so one directory can hold the archives of several versions next to each other. When no file qualifies, the error says what is wrong:

- **`… is not in <dir> (looked for …); download <URL> on a machine that can reach it`**: the file is missing. The message names the exact URL in the lock file.
- **`checksum mismatch for …`**: the file is damaged or belongs to another version. Both checksums are in the message.
- **`--from-dir … is not a directory`**: the path is wrong.
- **`go.mod requires go >= 1.26.0 (running go 1.24.7; GOTOOLCHAIN=local)`**: the installed Go is too old; install Go 1.26 or newer.

The manifest inside an archive keeps the canonical download URL as its source, wherever the zip came from, so the archive is the same bytes as one built online.

## Refreshing the pin

`go run ./tools/bundle lock` asks Chrome for Testing for the current version and downloads every archive to hash it, so it needs the network. Run it on a connected machine (or let the weekly [update workflow](/project/release-process/) do it), commit the lock file, and fetch the new archives with `--download-only` again. The pinned archive hashes in the lock file are what an offline build is held to, so the lock file is also the thing to review before you carry it across.

`go run ./tools/bundle reproduce --from-dir <dir>` rebuilds every archive from a directory of downloads and compares it with the lock file's pins, which makes an independent offline check of the reproducibility promise possible ([Embedded browser](/concepts/embedded-browser/)).

## What was tried

The sequence above was run on Linux amd64 with Go 1.26.0 in a network namespace that had a loopback interface and nothing else, so that every outgoing connection failed at once. `fetch --all --from-dir` rebuilt the archives for all six platforms and every one matched the hash pinned in `browsers.lock.json`; `reproduce --from-dir` agreed for two of them; `tools/bundle verify` passed; and `make build` from vendored modules, in a tree without git metadata, produced a binary whose `browser install`, `browser verify`, `doctor` and `shot` ran with the network down.

Not tried: macOS and Windows build hosts, a Go module proxy mirror, `make cross` and the package targets offline, and the Dockerfiles.
