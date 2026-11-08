---
title: Quick start
description: Install Surfmonkey, start the server and take your first screenshot in about two minutes.
sidebar:
  order: 2
keywords: [quick start, install, first request, screenshot, tutorial]
---


You need a Chromium based browser on the machine (Chromium, Google Chrome, Brave, Microsoft Edge or [`chromedp/headless-shell`](https://hub.docker.com/r/chromedp/headless-shell)). The Docker image ships with Chromium already installed.

## 1. Install

Pick whichever fits; all of them give you the same `surfmonkey` binary.

```sh title="Debian / Ubuntu"
curl -LO https://github.com/newfoundcodes/surfmonkey/releases/latest/download/surfmonkey_1.0.0-1_amd64.deb
sudo dpkg -i surfmonkey_1.0.0-1_amd64.deb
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

```sh title="Go toolchain"
go install github.com/newfoundcodes/surfmonkey/cmd/surfmonkey@latest
```

Replace `1.0.0` with the version shown on the [releases page](https://github.com/newfoundcodes/surfmonkey/releases). The Linux and Windows packages install a system service that is enabled but **not started** until you start it (the macOS package starts its launch daemon when a browser is found); the commands below run the server in the foreground instead so you can see what happens.

## 2. Check the environment

```sh
surfmonkey doctor
```

```text
surfmonkey 1.0.0 (abc1234, 2026-11-18T10:00:00Z, go1.26.0)
[ OK ] config         defaults (no file found)
[ OK ] validate       configuration is valid
[ OK ] browser        /usr/bin/chromium
[ OK ] launch         Chrome/142.0.7444.52 (protocol 1.3, V8 14.2.231.14)
[ OK ] render         rendered a test document
[ OK ] screenshot     1280x800 png, 14216 bytes
```

`doctor` finds the browser, launches it, renders a page and exits. If it cannot find a browser, set `SURFMONKEY_BROWSER_PATH=/path/to/chrome` or `browser.path` in the configuration file. In a container running as root you also need `SURFMONKEY_BROWSER_NO_SANDBOX=true`.

## 3. Start the server

```sh
surfmonkey serve
```

```text
INFO surfmonkey listening url=http://127.0.0.1:9876 version=1.0.0 operations=212 auth=false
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
