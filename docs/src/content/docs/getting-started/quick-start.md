---
title: Quick start
description: Install Surfmonkey, start the server and take your first screenshot in about two minutes.
sidebar:
  order: 2
keywords: [quick start, install, first request, screenshot, tutorial]
---


There is nothing to install besides Surfmonkey itself: every release binary, installer and the Docker image contains its own Chromium build ([how that works](/concepts/embedded-browser/)). On Linux the browser needs Chromium's shared libraries, which the packages and the image bring along.

## 1. Install

Pick whichever fits; all of them give you the same `surfmonkey` binary.

```sh title="Debian / Ubuntu"
curl -LO https://github.com/newfoundcodes/surfmonkey/releases/latest/download/surfmonkey_1.0.0-1_amd64.deb
sudo apt install ./surfmonkey_1.0.0-1_amd64.deb
```

```sh title="macOS"
curl -LO https://github.com/newfoundcodes/surfmonkey/releases/latest/download/Surfmonkey-1.0.0-macos-universal.pkg
sudo installer -pkg Surfmonkey-1.0.0-macos-universal.pkg -target /
```

```powershell title="Windows (elevated PowerShell)"
Invoke-WebRequest https://github.com/newfoundcodes/surfmonkey/releases/latest/download/Surfmonkey-1.0.0-windows-amd64.msi -OutFile surfmonkey.msi
msiexec /i surfmonkey.msi /qn
```

```sh title="Docker"
docker run -d --name surfmonkey -p 9876:9876 --shm-size=1g ghcr.io/newfoundcodes/surfmonkey:latest
```

```sh title="Bare binary (any platform)"
curl -LO https://github.com/newfoundcodes/surfmonkey/releases/latest/download/surfmonkey-1.0.0-linux-amd64.tar.gz
tar xzf surfmonkey-1.0.0-linux-amd64.tar.gz && sudo mv surfmonkey /usr/local/bin/
```

Replace `1.0.0` with the version shown on the [releases page](https://github.com/newfoundcodes/surfmonkey/releases). The Linux and Windows packages install a system service that is enabled but **not started** until you start it (the macOS package starts its launch daemon right away); the commands below run the server in the foreground instead so you can see what happens.

:::tip[Building from source?]
`make build` downloads the pinned browser and embeds it. A plain `go install github.com/newfoundcodes/surfmonkey/cmd/surfmonkey@latest` gives you a *slim* binary that uses an installed Chromium, Chrome, Brave or Edge instead — see [Installation](/getting-started/installation/#from-source).
:::

## 2. Check the environment

```sh
surfmonkey doctor
```

```text
surfmonkey 1.0.0 (abc1234) built 2026-11-18T10:00:00Z with go1.26.0 for linux/amd64
[ OK ] config         defaults (no file found)
[ OK ] validate       configuration is valid
[ OK ] embedded       chrome-headless-shell 158.0.8127.36 (linux64), unpacks into /home/you/.cache/surfmonkey/browser
[ OK ] browser        /home/you/.cache/surfmonkey/browser/chrome-headless-shell-158.0.8127.36-linux-amd64/chrome-headless-shell (bundled)
[ OK ] launch         HeadlessChrome/158.0.8127.36 (protocol 1.3, V8 15.8.62.31)
[ OK ] render         rendered a test document
[ OK ] screenshot     1280x800 png, 8514 bytes
```

`doctor` verifies the embedded browser, unpacks it on the first run (under a second), launches it, renders a page and exits. When something is missing — typically a shared library on a minimal Linux — it prints the exact package list to install. Running as root (for example inside a plain container) is fine: Chromium cannot use its sandbox as root, so Surfmonkey starts it without the sandbox and says so with a `[WARN] sandbox` line.

## 3. Start the server

```sh
surfmonkey serve
```

```text
INFO browser pool started executable=…/chrome-headless-shell source=bundled instances=1 version=HeadlessChrome/158.0.8127.36 sandbox=true
INFO surfmonkey listening url=http://127.0.0.1:9876 version=1.0.0 operations=268 auth=false
```

By default the server listens on `127.0.0.1:9876` without authentication. Both are configuration values: `--server.host 0.0.0.0 --server.port 8080` or the equivalent environment variables change them. Never expose the server beyond loopback without setting `security.apiKeys`; see [Authentication](/api/authentication/).

## 4. Make requests

```sh
# health
curl -s localhost:9876/health | jq .status
# "ok"

# full page screenshot via GET (great for <img src>)
curl -o example.png 'localhost:9876/api/v1/screenshot?url=https://example.com&fullPage=true'

# PDF with a JSON body
curl -X POST localhost:9876/api/v1/pdf \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","format":"A4","printBackground":true}' \
  -o example.pdf

# metadata, Open Graph and JSON-LD
curl -s -X POST localhost:9876/api/v1/metadata \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com"}' | jq .

# emulate a phone in dark mode with a German locale
curl -X POST localhost:9876/api/v1/screenshot \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","device":"iPhone 14 Pro","colorScheme":"dark","locale":"de-DE"}' \
  -o phone.png
```

Every binary endpoint can return JSON instead: add `"encoding":"json"` to get a [`CaptureEnvelope`](/api/endpoints/capture/#schema-captureenvelope) with the base64 data, dimensions and the navigation result (final URL, status, headers, redirects, timing).

## 5. Explore the API

- `http://localhost:9876/docs` — interactive reference served by the server itself.
- `http://localhost:9876/openapi.json` — the OpenAPI 3.1 document, ready for code generators.
- `GET /api/v1/routes`, `/api/v1/capabilities`, `/api/v1/limits` — what this instance offers and the limits it enforces.
- [First requests](/getting-started/first-requests/) continues the tour with sessions, automation scripts and jobs.

## Running as a service

The packages register a service you can enable once you have written a configuration file:

```sh title="Linux"
sudo editor /etc/surfmonkey/config.yaml
sudo systemctl enable --now surfmonkey
```

```sh title="macOS"
sudo editor /usr/local/etc/surfmonkey/config.yaml
sudo launchctl bootstrap system /Library/LaunchDaemons/io.github.newfoundcodes.surfmonkey.plist
```

```powershell title="Windows"
notepad C:\ProgramData\Surfmonkey\config.yaml
sc start Surfmonkey
```

See [Deployment](/deployment/overview/) for details on each platform.
