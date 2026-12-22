<div align="center">

<img src="assets/newfoundcodes-surfmonkey.png" alt="Surfmonkey logo" width="128" height="128">

# Surfmonkey

**Headless Chromium as a production-grade HTTP API.**

Screenshots, PDFs, scraping, device emulation, stateful browser sessions, network interception and scripted automation — more than 200 documented endpoints, one static Go binary.

[![CI](https://github.com/newfoundcodes/surfmonkey/actions/workflows/ci.yml/badge.svg)](https://github.com/newfoundcodes/surfmonkey/actions/workflows/ci.yml)
[![Build installers](https://github.com/newfoundcodes/surfmonkey/actions/workflows/build.yml/badge.svg)](https://github.com/newfoundcodes/surfmonkey/actions/workflows/build.yml)
[![Fuzz](https://github.com/newfoundcodes/surfmonkey/actions/workflows/fuzz.yml/badge.svg)](https://github.com/newfoundcodes/surfmonkey/actions/workflows/fuzz.yml)
[![CodeQL](https://github.com/newfoundcodes/surfmonkey/actions/workflows/codeql.yml/badge.svg)](https://github.com/newfoundcodes/surfmonkey/actions/workflows/codeql.yml)
[![Docs](https://github.com/newfoundcodes/surfmonkey/actions/workflows/docs.yml/badge.svg)](https://surfmonkey.newfoundcodes.com)
[![Go Reference](https://pkg.go.dev/badge/github.com/newfoundcodes/surfmonkey.svg)](https://pkg.go.dev/github.com/newfoundcodes/surfmonkey)
[![Go Report Card](https://goreportcard.com/badge/github.com/newfoundcodes/surfmonkey)](https://goreportcard.com/report/github.com/newfoundcodes/surfmonkey)
[![License: AGPL v3](https://img.shields.io/badge/License-AGPL_v3-5e6ad2.svg)](LICENSE)

[Documentation](https://surfmonkey.newfoundcodes.com) · [API reference](https://surfmonkey.newfoundcodes.com/api/overview/) · [OpenAPI document](https://surfmonkey.newfoundcodes.com/openapi.json) · [Changelog](CHANGELOG.md) · [Roadmap](ROADMAP.md)

</div>

---

## Table of contents

- [Why Surfmonkey](#why-surfmonkey)
- [Features](#features)
- [Quick start](#quick-start)
- [Installation](#installation)
- [Usage examples](#usage-examples)
- [API overview](#api-overview)
- [Architecture](#architecture)
- [Configuration](#configuration)
- [Security](#security)
- [Deployment](#deployment)
- [Observability](#observability)
- [CLI](#cli)
- [Development](#development)
- [Project layout](#project-layout)
- [Contributing](#contributing)
- [License](#license)

## Why Surfmonkey

Browser automation libraries make you write code in one language and ship a browser with it. Surfmonkey turns the browser into a service: you run one binary — the browser is inside it — and every language that can speak HTTP can render pages, capture screenshots, print PDFs, scrape structured data, emulate devices and drive multi-step flows. The API is documented by a generated **OpenAPI 3.1** document, errors follow **RFC 9457 problem details**, and the server is built for production from the start: connection pooling, isolated browser contexts, SSRF protection, rate limiting, authentication, metrics, graceful shutdown, native installers and a container image.

## Features

- **Browser included** — release binaries and installers embed [Chrome for Testing](https://developer.chrome.com/blog/chrome-for-testing)'s `chrome-headless-shell`. There is no Chromium or Google Chrome to install, no version to match and no download at run time: the browser is unpacked from the executable itself on first start and verified against a checksum. A separately installed browser can still be used (`browser.path`) when you want one.
- **Capture** — PNG/JPEG/WebP screenshots (viewport, full page, element or clip, with masks for dynamic content and per-capture light/dark and print modes), PDFs with paper formats, margins, headers/footers (inline or from a URL), forced page breaks, document metadata, merging of several documents into one file and a page-count/info response, MHTML archives, screen recordings (MP4 or WebM, as the browser writes them) and a live frame stream (SSE or motion JPEG).
- **Render from anything** — load a URL *or* raw HTML (with an optional base URL), fill Go `html/template`s server-side from a JSON payload with contextual escaping, bring your own web fonts, use custom HTTP methods, bodies and headers for the document request, inject cookies, scripts and styles before the page loads.
- **Extract** — rendered HTML, visible text, metadata (meta tags, Open Graph, Twitter cards, JSON-LD), links, images, tables, forms, headings, fonts, structured data (JSON-LD, microdata, RDFa), an SEO audit and a declarative scraper that turns repeated DOM structures into JSON records — all addressable with CSS, XPath, `text=`, `role=`, `testid=`, `label=` and other selector engines, chained, filtered and scoped to any iframe.
- **Analyze** — navigation and paint timing, runtime metrics, accessibility tree, console/exception capture, request log with response bodies, WebSocket frames, HAR 1.2 export (with socket messages), JavaScript/CSS coverage, heap usage and V8 heap snapshots, performance traces and pixel-level visual comparison with diff images.
- **Emulate** — 120+ device presets (landscape variants included), custom viewports and scale factors, user agent and client hints, locale, timezone, geolocation, color scheme / reduced motion / forced colors / contrast / reduced transparency, touch, network throttling presets (offline, 3G, 4G, …), CPU throttling, vision deficiencies, permissions, service-worker blocking and JavaScript on/off.
- **Sessions** — long-lived isolated browser contexts (own cookies, storage, cache, optional proxy with authentication) with multiple pages, popups adopted automatically, idle TTLs, Playwright-compatible storage state export/import and a full page-level API: navigation and history, input (click, type, fill, press, hover, select, scroll, drag, upload, tap, clipboard, IME, raw mouse/keyboard), waits on element states, text, URLs, network and WebSocket traffic, DOM queries, cookies (with Netscape and browser-export imports), local/session storage, CacheStorage and service workers, console, dialogs, downloads, interception rules, init scripts, raw DevTools protocol passthrough, a **Server-Sent Events** stream of everything the page does and a **WebSocket** channel that multiplexes commands, events and live frames.
- **Automate** — a JSON step language (74 step types, published as a JSON Schema) that runs against a fresh page or an existing one, batches that execute many operations in one request or stream results as NDJSON, and an asynchronous job queue with priorities, scheduling, deadlines, HMAC-signed webhooks and results kept in memory, on disk or in S3-compatible storage with pre-signed links. Job records, queue order and webhook deliveries survive restarts in an embedded SQLite database, and several nodes can share one queue through Redis Streams with leases, heartbeats and take-over of dead nodes.
- **For AI agents** — `surfmonkey mcp` is a [Model Context Protocol](https://surfmonkey.newfoundcodes.com/guides/mcp/) server for Claude Code, Claude Desktop, Cursor, VS Code and other MCP clients. Its tools take a screenshot, read the text of a page, pull records out of it with selectors and run a script of steps; it starts a private browser under the URL policy of your configuration or forwards the calls to a shared server, and speaks both the 2026-07-28 and the earlier protocol revisions.
- **Easy to try** — the [Cookbook](https://surfmonkey.newfoundcodes.com/cookbook/) has twenty runnable recipes, every operation in the documentation has a [Try it](https://surfmonkey.newfoundcodes.com/guides/playground/) panel that talks to your own server, the [collections](https://surfmonkey.newfoundcodes.com/api/collections/) for Postman, Insomnia and Bruno are made from the OpenAPI document, and the [element picker](https://surfmonkey.newfoundcodes.com/guides/element-picker/), a bookmarklet and a browser extension, writes the `/extract` request while you click the things you want on a page.
- **Easy to move to** — [Migrating](https://surfmonkey.newfoundcodes.com/migrating/) puts the requests of Browserless, Gotenberg, urlbox, ScreenshotOne and Playwright or Puppeteer servers next to the Surfmonkey requests that do the same job, maps every option to a field (a test holds the tables to the OpenAPI document) and says plainly what has no counterpart.
- **Production ready** — named API keys with scopes, expiry and rotation, short-lived tokens, mutual TLS, an audit log, named tenants with their own defaults, allowed hosts, limits and daily/monthly quotas (IETF `RateLimit` headers), token-bucket rate limiting and quota counters optionally shared through Redis, fair per-client browser-slot queuing, strict request validation, URL policy with private-network blocking enforced on redirects and frames, idempotency keys, ETags and conditional requests, gzip/Brotli compression, cursor pagination, CBOR/MessagePack responses, body limits, request IDs, structured logging, Prometheus metrics, health/readiness probes, graceful drain for rolling deploys, session snapshots across restarts, resource guards for disk, `/dev/shm` and browser memory, a per-host circuit breaker, crash recovery with automatic browser restarts, an elastic browser pool with memory- and age-based recycling, TLS, CORS, trusted-proxy support and a documented versioning and deprecation policy.
- **Clusters without a control plane** — every response names its node (`Surfmonkey-Node`), an optional affinity cookie keeps sticky balancers simple, and `surfmonkey proxy` fronts a few nodes and routes sessions and jobs to the one that holds them, skipping nodes that drain or run short on resources.
- **Ships everywhere** — `.deb`/`.rpm` with a systemd unit, `.msi` with a Windows service, `.pkg` for Intel, Apple Silicon and Universal macOS with a launchd daemon, a multi-arch Docker image, a Helm chart, signed APT and YUM repositories, Homebrew, Scoop, winget and AUR manifests rendered from each release, a Nix flake, static binaries for Linux, macOS and Windows, and Terraform, Pulumi and Packer examples for AWS, Cloud Run, Fly.io and Railway.

## Quick start

```sh
# 1. install a release package or binary (see Installation); it contains the browser
curl -LO https://github.com/newfoundcodes/surfmonkey/releases/latest/download/surfmonkey-linux-amd64.tar.gz
tar xzf surfmonkey-linux-amd64.tar.gz

# 2. start the server – the embedded Chromium build is unpacked on first start
./surfmonkey serve
# unpacking embedded browser version=158.0.8127.36 ...
# surfmonkey listening url=http://127.0.0.1:9876 operations=268

# 3. take a screenshot
curl -o example.png 'http://localhost:9876/api/v1/screenshot?url=https://example.com&fullPage=true'

# 4. explore the API
open http://localhost:9876/docs          # interactive reference
curl http://localhost:9876/openapi.json  # machine readable
```

`surfmonkey doctor` checks the host (`/dev/shm`, user namespaces, AppArmor, fonts, clock, open-file limit), the configuration and the browser, renders a test page and prints the exact fix for anything that is off; `surfmonkey browser info` shows which Chromium build is embedded and where it is unpacked. For local development `surfmonkey serve --profile development` allows `localhost` pages and logs at debug level.

## Installation

### Packages

Every release on the [releases page](https://github.com/newfoundcodes/surfmonkey/releases) ships the artefacts below. **All of them embed the browser, except the FreeBSD and OpenBSD archives**, for which Chrome for Testing publishes no build and which run the system's `chromium` package instead; the only external requirements are Chromium's shared libraries on Linux (declared as package dependencies) and fonts.

| Platform | Artifact | Notes |
| --- | --- | --- |
| Debian / Ubuntu | `surfmonkey_<version>-1_{amd64,arm64}.deb` | Installs a `surfmonkey` system user, `/etc/surfmonkey/config.yaml`, a hardened systemd unit (`systemctl start surfmonkey`) and an AppArmor profile for the browser; the browser is unpacked into `/var/cache/surfmonkey/browser` during installation. |
| Fedora / RHEL / openSUSE | `surfmonkey-<version>-1.{x86_64,aarch64}.rpm` | Same layout as the Debian package. |
| Windows | `Surfmonkey-<version>-windows-{amd64,arm64}.msi` | Installs to `C:\Program Files\Surfmonkey`, adds it to `PATH`, registers the **Surfmonkey** Windows service and `C:\ProgramData\Surfmonkey\config.yaml`; the browser lives in `C:\ProgramData\Surfmonkey\browser`. The arm64 package runs the x64 browser through Windows' emulation layer. |
| macOS | `Surfmonkey-<version>-macos-{intel,apple-silicon,universal}.pkg` | Installs `/usr/local/bin/surfmonkey`, `/usr/local/etc/surfmonkey/config.yaml` and the `io.github.newfoundcodes.surfmonkey` launch daemon; the browser is unpacked into `/usr/local/var/surfmonkey/browser`. |
| FreeBSD / OpenBSD | `surfmonkey-<version>-{freebsd,openbsd}-{amd64,arm64}.tar.gz` | Slim binaries (no browser inside: `pkg install chromium` / `pkg_add chromium`) with an `rc.d` script and a sample configuration; see the [FreeBSD and OpenBSD guide](https://surfmonkey.newfoundcodes.com/deployment/freebsd-openbsd/). |
| Any | `surfmonkey-<version>-{linux,darwin,windows}-{amd64,arm64}.{tar.gz,zip}` | Self-contained binaries (about 120 MB, browser included). |
| Docker | `ghcr.io/newfoundcodes/surfmonkey:<version>` | Debian based image with the embedded browser already unpacked, fonts, runs unprivileged and works with a read-only root filesystem. Variants by tag suffix: `-distroless` (no shell), `-slim` (Debian's Chromium) and `-alpine` (Alpine's Chromium, for musl platforms); the default and `-distroless` images also carry `chromium-<version>` tags. |

```sh
# Debian / Ubuntu (apt installs the shared libraries the browser needs)
sudo apt install ./surfmonkey_1.0.0-1_amd64.deb && sudo systemctl enable --now surfmonkey

# Fedora / RHEL
sudo dnf install ./surfmonkey-1.0.0-1.x86_64.rpm && sudo systemctl enable --now surfmonkey

# macOS
sudo installer -pkg Surfmonkey-1.0.0-macos-universal.pkg -target /

# Windows (elevated PowerShell)
msiexec /i Surfmonkey-1.0.0-windows-amd64.msi /qn
sc start Surfmonkey

# Docker
docker run -d --name surfmonkey -p 9876:9876 --shm-size=1g \
  -e SURFMONKEY_SECURITY_API_KEYS=change-me-please \
  ghcr.io/newfoundcodes/surfmonkey:latest
```

### Package managers

The release workflow can also publish to package managers, so that `apt upgrade`, `brew upgrade` or `winget upgrade` keep Surfmonkey current:

```sh
# apt and dnf: signed repositories (the address and the key's fingerprint are in the release notes)
sudo curl -fsSL https://<packages host>/apt/surfmonkey.sources -o /etc/apt/sources.list.d/surfmonkey.sources
brew install newfoundcodes/tap/surfmonkey                  # Homebrew
scoop bucket add surfmonkey https://github.com/newfoundcodes/scoop-bucket && scoop install surfmonkey/surfmonkey
winget install NewFoundCodes.Surfmonkey
yay -S surfmonkey-bin                                      # Arch Linux (AUR)
nix run github:newfoundcodes/surfmonkey -- serve           # Nix: builds from source, uses the Chromium of nixpkgs
```

The repository contains the automation, not the accounts: each channel works once whoever publishes the releases has set it up (a bucket and a signing key, a tap, a bucket, an AUR account, the winget package), and the workflow skips the ones that are not. [Package managers](https://surfmonkey.newfoundcodes.com/deployment/package-managers/) has the full commands, what each channel needs, and why there is no Snap or Flatpak. The Nix flake needs nothing but this repository.

### From source

Requires Go 1.26+. `make build` downloads the pinned Chrome for Testing build for your platform (about 100 MB, cached) and compiles it into the binary with the `bundled` build tag.

```sh
git clone https://github.com/newfoundcodes/surfmonkey.git
cd surfmonkey
make build            # bin/surfmonkey with the embedded browser
make build-slim       # bin/surfmonkey without it (uses an installed Chromium)
make test             # unit + integration tests against an installed browser
make test-bundled     # the same suite against the embedded browser
make cross            # dist/ for every platform, browsers included
make deb rpm          # Linux packages (nfpm)
```

`go install github.com/newfoundcodes/surfmonkey/cmd/surfmonkey@latest` produces a *slim* binary because the browser archives are not part of the Go module; it behaves exactly like a release binary once you point it at a browser or install one.

### The embedded browser

Release binaries contain Chrome for Testing's **`chrome-headless-shell`** — the headless-only Chromium distribution Google publishes for automation — as a zstd compressed archive pinned in [`internal/bundled/browsers.lock.json`](internal/bundled/browsers.lock.json) (version, download URLs and SHA-256 per platform, and the SHA-256 of the reproducible archive built from each download; `surfmonkey browser verify` prints the hashes of the archive inside your binary, the release notes list the published ones). On first start the archive is verified and unpacked into a versioned directory (`~/.cache/surfmonkey/browser` by default, `browser.bundleDir` to change it); later starts reuse it instantly, upgrades unpack the new version next to the old one, and `surfmonkey browser clean` removes leftovers.

| Command | Purpose |
| --- | --- |
| `surfmonkey browser info` | Embedded version, integrity, unpack location and which browser `serve` would use. |
| `surfmonkey browser install [--force]` | Unpack now (package installers do this for you). |
| `surfmonkey browser path` | Print the executable `serve` would run. |
| `surfmonkey browser verify` | Check the archive and the unpacked files. |
| `surfmonkey browser clean` | Remove unpacked browsers of other versions. |
| `surfmonkey browser lock` | Show the pinned versions for every platform. |

`browser.source` decides what runs: `auto` (default) prefers the embedded browser and falls back to an installed one, `bundled` insists on the embedded browser, `system` only uses `browser.path` or an installed browser found through `SURFMONKEY_BROWSER_PATH`, `CHROME_PATH`, `CHROMIUM_PATH`, `CHROME_BIN`, `PUPPETEER_EXECUTABLE_PATH`, well known executable names on `PATH` and the usual install locations. Setting `browser.path` always selects that executable.

On Linux the embedded browser needs the same shared libraries as any Chromium (`libnss3`, `libatk`, `libgbm1`, `libxkbcommon0`, …); the `.deb`/`.rpm` packages and the Docker image bring them in. Chromium's sandbox requires unprivileged user namespaces: the Debian package installs an AppArmor profile for Ubuntu 24.04+, and when the sandbox cannot be set up (for example as root) Surfmonkey starts the browser without it, logs a warning and reports `sandbox: false` in `/api/v1/system/info` (`browser.sandboxFallback: false` turns that into a hard error).

## Usage examples

All examples assume `http://localhost:9876` and no API key. Add `-H 'X-API-Key: …'` when `security.apiKeys` is configured.

### Screenshots

```sh
# full page JPEG with a mobile device profile, dark mode and a German locale
curl -X POST localhost:9876/api/v1/screenshot \
  -H 'Content-Type: application/json' \
  -d '{
        "url": "https://example.com",
        "device": "iPhone 14 Pro",
        "colorScheme": "dark",
        "locale": "de-DE",
        "fullPage": true,
        "format": "jpeg",
        "quality": 85,
        "waitUntil": "networkidle",
        "hideSelectors": [".cookie-banner"]
      }' -o example.jpg

# element screenshot as a JSON envelope (base64 data + navigation details)
curl -X POST localhost:9876/api/v1/screenshot -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","selector":"h1","encoding":"json"}'

# GET variant, handy in <img src="…">
<img src="http://localhost:9876/api/v1/screenshot?url=https://example.com&viewport.width=1440&viewport.height=900">
```

### PDFs

```sh
curl -X POST localhost:9876/api/v1/pdf -H 'Content-Type: application/json' \
  -d '{
        "url": "https://example.com",
        "format": "A4",
        "margin": "15mm",
        "printBackground": true,
        "displayHeaderFooter": true,
        "footerTemplate": "<div style=\"font-size:8px;text-align:center;width:100%\"><span class=\"pageNumber\"></span> / <span class=\"totalPages\"></span></div>"
      }' -o example.pdf

# render raw HTML instead of a URL
curl -X POST localhost:9876/api/v1/pdf -H 'Content-Type: application/json' \
  -d '{"html":"<h1>Invoice #42</h1><p>Thanks!</p>","format":"Letter"}' -o invoice.pdf
```

### Scraping

```sh
# declarative extraction: a root selector per record, fields relative to it
curl -X POST localhost:9876/api/v1/extract -H 'Content-Type: application/json' \
  -d '{
        "url": "https://news.ycombinator.com",
        "root": ".athing",
        "fields": [
          {"name": "title", "selector": ".titleline a"},
          {"name": "url", "selector": ".titleline a", "attribute": "href"},
          {"name": "rank", "selector": ".rank", "regex": "(\\d+)"}
        ],
        "limit": 10
      }'

# everything at once
curl -X POST localhost:9876/api/v1/render -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","include":["screenshot","metadata","text","links","seo"]}'
```

### Browser-driven fetch with POST body and headers

```sh
curl -X POST localhost:9876/api/v1/fetch -H 'Content-Type: application/json' \
  -d '{
        "url": "https://httpbin.org/post",
        "method": "POST",
        "body": "{\"hello\":\"world\"}",
        "headers": {"Content-Type": "application/json", "Authorization": "Bearer token"},
        "cookies": [{"name": "session", "value": "abc", "domain": "httpbin.org"}],
        "includeBody": true
      }'
```

### Automation script

```sh
curl -X POST localhost:9876/api/v1/automate -H 'Content-Type: application/json' \
  -d '{
        "url": "https://example.com/login",
        "steps": [
          {"type": "fill", "selector": "#email", "value": "demo@example.com"},
          {"type": "fill", "selector": "#password", "value": "secret"},
          {"type": "click", "selector": "button[type=submit]", "waitForNavigation": true},
          {"type": "wait", "selector": ".dashboard", "state": "visible", "timeout": 10000},
          {"type": "assert", "expression": "document.title.includes(\"Dashboard\")"},
          {"type": "extract", "root": ".order", "fields": [{"name": "id", "selector": ".id"}]},
          {"type": "screenshot", "fullPage": true}
        ]
      }'
```

### Stateful session

```sh
# create a session with an isolated browser context and open a page
SESSION=$(curl -s -X POST localhost:9876/api/v1/sessions -H 'Content-Type: application/json' \
  -d '{"name":"checkout","ttl":600000,"url":"https://shop.example.com"}')
SID=$(echo "$SESSION" | jq -r .session.id)
PID=$(echo "$SESSION" | jq -r .page.id)
P=localhost:9876/api/v1/sessions/$SID/pages/$PID

curl -X POST $P/click  -H 'Content-Type: application/json' -d '{"selector":".add-to-cart"}'
curl -X POST $P/wait   -H 'Content-Type: application/json' -d '{"selector":".cart-count","text":"1"}'
curl -X PUT  $P/device -H 'Content-Type: application/json' -d '{"device":"Pixel 7"}'
curl $P/cookies
curl $P/network/requests?type=XHR
curl -N $P/events?types=request,response,console      # Server-Sent Events
curl -o cart.png "$P/screenshot?fullPage=true"
curl -X DELETE localhost:9876/api/v1/sessions/$SID
```

### Network interception

```sh
curl -X POST $P/network/intercept -H 'Content-Type: application/json' \
  -d '{"rules":[
        {"urlPattern":"*://*.googletagmanager.com/*","action":"block"},
        {"resourceTypes":["Image","Font"],"action":"block"},
        {"urlPattern":"*/api/feature-flags","action":"fulfill","status":200,"contentType":"application/json","body":"{\"beta\":true}"},
        {"urlPattern":"*/api/*","action":"modify","headers":{"X-Test":"1"}}
      ]}'
```

### Asynchronous jobs

```sh
JOB=$(curl -s -X POST localhost:9876/api/v1/jobs -H 'Content-Type: application/json' \
  -d '{"type":"pdf","request":{"url":"https://example.com","format":"A4"},"callbackUrl":"https://hooks.example.com/surfmonkey"}')
JID=$(echo "$JOB" | jq -r .id)
curl localhost:9876/api/v1/jobs/$JID            # status, timings, errors
curl -o out.pdf localhost:9876/api/v1/jobs/$JID/result
```

### Visual comparison

```sh
curl -X POST localhost:9876/api/v1/compare -H 'Content-Type: application/json' \
  -d '{"before":{"url":"https://example.com"},"after":{"url":"https://staging.example.com"},"threshold":0.1,"includeDiffImage":true}'
# → {"diffPixels":1532,"diffPercent":0.42,"match":false,"boundingBox":{...},"diffImage":"iVBORw0..."}
```

### In CI

```yaml
- uses: newfoundcodes/surfmonkey-action@v1
  with:
    task: visual-regression
    pages: |
      home=http://localhost:3000/
    options: '{"fullPage": true, "viewport": {"width": 1280, "height": 800}}'
```

The [GitHub Action](https://surfmonkey.newfoundcodes.com/guides/github-action/) installs a release on the runner, starts the server with its embedded Chromium and takes screenshots, prints PDFs or checks pages against baselines kept in the repository.

### With an AI agent

```sh
claude mcp add surfmonkey -- surfmonkey mcp
```

The agent can then see a page (`screenshot`), read it (`page_text`), pull records out of it (`extract`) and drive it through a script (`automate`) in a real Chromium that lives and dies with the process. Pages on localhost and private networks stay closed unless you open them (`surfmonkey mcp --profile development`). The [MCP guide](https://surfmonkey.newfoundcodes.com/guides/mcp/) has the configuration of Claude Desktop, Cursor and VS Code, the shared-server mode and the security notes.

## API overview

268 operations across 219 paths, grouped by tag. The complete, always current reference is generated from the code and served at `/openapi.json`, `/openapi.yaml` and `/docs`.

| Tag | Ops | What it covers |
| --- | ---: | --- |
| System | 16 | `/health`, `/readyz`, `/livez`, `/version`, `/metrics`, `/openapi.json`, `/docs`, capabilities, limits, routes |
| Capture | 6 | `POST/GET /api/v1/screenshot`, `/pdf`, `/mhtml`, `/record` |
| Extract | 21 | `/content`, `/text`, `/evaluate`, `/extract`, `/query`, `/links`, `/images`, `/metadata`, `/tables`, `/forms`, `/structured-data`, `/seo`, `/headings`, `/find`, `/info`, `/fetch`, `/cookies`, `/render` |
| Analyze | 5 | `/performance`, `/accessibility`, `/har`, `/console`, `/compare` |
| Automate | 2 | `/automate` (step scripts), `/batch` |
| Sessions | 9 | create / list / get / patch / delete / touch sessions, session cookies, browser-level CDP |
| Pages | 5 | open / list / get / close pages, bring to front |
| Navigation | 13 | navigate, reload, back, forward, history, stop, wait, wait-for-navigation, url, title, info, frames |
| Page Capture | 8 | screenshot, pdf, mhtml, content, text, set content |
| DOM | 15 | query, extract, find, rect, hide/remove/highlight, inject CSS, metadata, links, images, tables, forms, structured data, SEO, headings, fonts |
| Input | 20 | click, type, fill, press, hover, focus, blur, clear, scroll, scroll-into-view, check, uncheck, submit, select, upload, drag, tap, mouse, keyboard, actions |
| Emulation | 19 | emulation state/apply/reset, viewport, device, user agent, headers, geolocation, timezone, locale, media, network conditions, CPU, JavaScript, credentials, permissions, blocked URLs |
| Network | 10 | request log, single request, response body, HAR, interception rules, cache |
| Cookies & Storage | 9 | cookies, localStorage / sessionStorage items, clear origin |
| Console & Dialogs | 5 | console log, dialogs and dialog policy |
| Downloads | 4 | list, get, fetch file, delete |
| Scripting | 6 | evaluate, init scripts, raw DevTools protocol (page and browser level) |
| Events | 1 | `GET …/events` Server-Sent Events stream |
| Diagnostics | 8 | performance metrics, accessibility tree, tracing, screen recording |
| Jobs | 7 | submit, list, get, result, cancel/delete, types, stats |
| Reference | 13 | devices, network presets, keys, resource types, error reasons, paper formats, wait strategies, actions, denied CDP methods, error codes, permissions |
| Admin | 10 | config, all sessions, reap, browser pool, restart, targets, purge jobs, GC, metrics |

Conventions:

- JSON in, JSON out. Binary endpoints return raw bytes by default; `encoding=base64` or `encoding=json` (body field or query parameter) switches to text or a JSON envelope.
- Errors are `application/problem+json` with a stable `code` (`invalid_argument`, `url_denied`, `navigation_failed`, `timeout`, `javascript_exception`, …) and the `X-Request-ID` for correlation.
- Durations in request bodies are milliseconds.
- GET variants of the common one-shot endpoints accept every field as a query parameter, with dots for nested objects (`viewport.width=800`).
- Every response carries `X-Request-ID` and `X-Surfmonkey-Duration`; browser work adds `Server-Timing`, traced requests `X-Trace-ID` and `traceparent`; captures add `X-Surfmonkey-Final-URL`, `X-Surfmonkey-Status`, `X-Surfmonkey-Width` and `X-Surfmonkey-Height`.

## Architecture

```mermaid
flowchart LR
    Client["HTTP client"] -->|JSON / query| MW["Middleware<br/>request id · logging · CORS · body limit"]
    MW --> Route["Route handler<br/>auth · rate limit · browser slot"]
    Route --> OneShot["One-shot ops<br/>ephemeral session + page"]
    Route --> Sessions["Session & page API"]
    Route --> Jobs["Job queue<br/>workers · webhooks"]
    Jobs --> OneShot
    OneShot --> Engine
    Sessions --> Engine
    subgraph Engine["Browser engine"]
        Pool["Instance pool<br/>N Chromium processes"]
        Pool --> Ctx1["Browser context<br/>(session) cookies · storage"]
        Ctx1 --> Page1["Page (tab)<br/>listener · buffers · interception"]
        Ctx1 --> Page2["Page (tab)"]
    end
    Page1 <-->|DevTools Protocol| Chromium["Chromium"]
    Policy["URL policy<br/>SSRF protection"] -.-> Page1
    Page1 -->|SSE| Client
```

**Request lifecycle of a one-shot operation.** The route handler validates the body, checks the URL policy, acquires a browser slot (`security.maxConcurrentRequests`), creates an *ephemeral* session — a fresh Chromium browser context with its own cookie jar, storage and cache — opens a page, applies emulation, navigates while waiting for the requested lifecycle event (`load`, `domcontentloaded`, `networkidle`, …), runs optional actions, performs the operation and disposes the context. Nothing leaks between requests.

**Pages** attach a DevTools listener before the first command, so every console message, exception, request, response, lifecycle event, dialog and download is captured in bounded ring buffers and fanned out to SSE subscribers. Request interception (`Fetch` domain) powers blocking, mocking and header rewriting rules, HTTP authentication, document-request overrides (method/body/headers) and the URL policy enforcement on redirects and frames.

**Resilience.** Each Chromium process is watched; if it crashes, its pages are marked dead, clients receive `409 session_closed`, and the process is relaunched with exponential backoff. Processes can also be recycled after N pages. Sessions expire after an idle TTL. Every operation runs under a context deadline derived from the request timeout, bounded by `limits.maxOperationTimeout`.

Read the full [architecture documentation](https://surfmonkey.newfoundcodes.com/concepts/architecture/) for sequence diagrams of navigation, interception and the session lifecycle.

## Configuration

Configuration is layered: built-in defaults → a profile (`--profile production|development`) → a YAML/JSON file → environment variables (`SURFMONKEY_<SECTION>_<KEY>`) → command line flags (`--<section>.<key>`). The file is discovered at `./surfmonkey.yaml`, `$XDG_CONFIG_HOME/surfmonkey/config.yaml`, `~/.config/surfmonkey/config.yaml` or `/etc/surfmonkey/config.yaml`, or given with `--config` / `SURFMONKEY_CONFIG`.

```sh
surfmonkey config init -o surfmonkey.yaml   # fully commented defaults, with the schema line for your editor
surfmonkey config env                       # every flag, variable, type, default and description
surfmonkey config show                      # effective configuration (secrets masked)
surfmonkey config validate
surfmonkey config profiles production       # what --profile production sets
surfmonkey config schema -o config.schema.json   # JSON Schema for editor validation (also at /config.schema.json)
surfmonkey reload                           # apply the URL policy, limits, log level and keys without a restart
```

The most important settings:

| Key | Env | Default | Description |
| --- | --- | --- | --- |
| `server.host` / `server.port` | `SURFMONKEY_SERVER_HOST` / `_PORT` | `127.0.0.1` / `9876` | Listen address. Bind `0.0.0.0` only together with API keys. |
| `server.requestTimeout` | `SURFMONKEY_SERVER_REQUEST_TIMEOUT` | `60s` | Default time budget of a browser operation. |
| `server.tls.*` | `SURFMONKEY_SERVER_TLS_*` | off | Serve HTTPS with a certificate and key. |
| `server.cors.*` | `SURFMONKEY_SERVER_CORS_*` | off | Allowed origins, methods, headers. |
| `browser.source` | `SURFMONKEY_BROWSER_SOURCE` | `auto` | `auto`, `bundled` (embedded browser only) or `system`. |
| `browser.path` | `SURFMONKEY_BROWSER_PATH` | – | Executable of a separately installed browser; selects it over the embedded one. |
| `browser.bundleDir` | `SURFMONKEY_BROWSER_BUNDLE_DIR` | user cache dir | Where the embedded browser is unpacked. |
| `browser.sandboxFallback` | `SURFMONKEY_BROWSER_SANDBOX_FALLBACK` | `true` | Linux: retry without the sandbox when it cannot be set up. |
| `browser.headless` / `noSandbox` / `disableGpu` | `SURFMONKEY_BROWSER_*` | `true` / `false` / `true` | Process flags. Containers running as root need `noSandbox`. |
| `browser.poolSize` | `SURFMONKEY_BROWSER_POOL_SIZE` | `1` | Number of Chromium processes. |
| `browser.recycleAfterPages` | `SURFMONKEY_BROWSER_RECYCLE_AFTER_PAGES` | `0` | Restart a process after N pages. |
| `browser.defaultViewport.*` | `SURFMONKEY_BROWSER_DEFAULT_VIEWPORT_*` | `1280×800@1` | Viewport of new pages. |
| `browser.proxy` | `SURFMONKEY_BROWSER_PROXY` | — | Default proxy for all processes (sessions can set their own). |
| `sessions.max` / `defaultTtl` / `maxTtl` | `SURFMONKEY_SESSIONS_*` | `32` / `10m` / `2h` | Session limits. |
| `security.apiKeys` / `adminKeys` | `SURFMONKEY_SECURITY_API_KEYS` / `_ADMIN_KEYS` | — | Comma separated keys (`_FILE` twins read them from a file). Without keys the API is open and admin endpoints only answer on loopback. |
| `security.keys` | YAML only | — | Named keys with scopes, expiry, allowed hosts, tenant and hashed secrets; managed at run time through `/api/v1/admin/keys`. |
| `security.maxConcurrentRequests` | `SURFMONKEY_SECURITY_MAX_CONCURRENT_REQUESTS` | `8` | Browser slots. |
| `security.rateLimit.*` | `SURFMONKEY_SECURITY_RATE_LIMIT_*` | off | Token bucket per client IP or API key. |
| `security.urlPolicy.*` | `SURFMONKEY_SECURITY_URL_POLICY_*` | block private | Allowed schemes, host allow/deny globs, private network blocking, file/data URLs. |
| `security.disableEvaluate` / `disableRawCdp` / `disableAdminApi` | `SURFMONKEY_SECURITY_DISABLE_*` | `false` | Turn off client supplied JavaScript, raw protocol access or admin routes. |
| `limits.*` | `SURFMONKEY_LIMITS_*` | sensible | Viewport, timeout, batch, script, HTML, body, upload and download caps. |
| `jobs.*` | `SURFMONKEY_JOBS_*` | on, 2 workers | Queue size, retention, webhook retries. |
| `logging.level` / `format` / `file` | `SURFMONKEY_LOGGING_LEVEL` / `_FORMAT` / `_FILE` | `info` / `text` / stderr | `json` format; `file` appends to a path (used by the Windows service). |
| `metrics.enabled` / `path` | `SURFMONKEY_METRICS_*` | on, `/metrics` | Prometheus exposition. |
| `telemetry.tracing.*` | `SURFMONKEY_TELEMETRY_TRACING_*` | off | OpenTelemetry exporter, endpoint, sampling ratio and propagation to rendered sites. |
| `telemetry.pprof.enabled` | `SURFMONKEY_TELEMETRY_PPROF_ENABLED` | on | `/debug/pprof` for admin callers. |
| `logging.sampling.*` | `SURFMONKEY_LOGGING_SAMPLING_*` | off | Log the redacted body of slow and failing requests. |

The [configuration reference](https://surfmonkey.newfoundcodes.com/reference/configuration/) documents every key.

## Security

- **Authentication.** Named keys with scopes (`capture`, `sessions`, `cdp`, `admin`), expiry, allowed hosts and in-place rotation, stored as hashes and managed through the admin API or the configuration (`surfmonkey keys generate`); flat `security.apiKeys`/`adminKeys` and tenants keep working. Clients send `X-API-Key: <key>` (header name configurable) or `Authorization: Bearer <key>`; browsers get short-lived, session-bound tokens from `POST /api/v1/auth/tokens` instead of keys in URLs. Mutual TLS maps client certificates to identities. Comparison is constant time, every authenticated action lands in an audit log, and secrets can come from files or commands (`SURFMONKEY_*_FILE`, `file:`, `exec:`).
- **SSRF protection and egress controls.** The URL policy rejects non-HTTP(S) schemes, credentials in URLs, denied hosts and any host that resolves to loopback, link-local, private, carrier-NAT, multicast or reserved ranges — on the initial request *and* on every redirect and frame, because Surfmonkey intercepts document requests inside the browser. Allow-lists, deny-lists, per-tenant and per-key host lists and localhost exceptions are configurable; `limits.maxRedirects`, `limits.maxResourceBytes` and `security.egress.thirdPartyCredentials: false` bound what a hostile page can make the browser do and keep a client's credentials with the site it addressed.
- **Isolation.** Every request or session runs in its own browser context. Raw DevTools access refuses methods that could close the browser, escape the context or alter download behaviour. Chromium's sandbox stays on; the packages refuse to run without it, the container image falls back with a logged, visible warning and ships a seccomp profile that keeps the sandbox working under a syscall filter. `browser.hardened: true` removes every network activity Chromium starts on its own and the device and advertising web APIs; `security.disableEvaluate` turns client JavaScript off while vetted scripts under `security.scripts.dir` stay runnable by id.
- **Supply chain.** Releases sign `SHA256SUMS` with Sigstore, attest SLSA build provenance for every asset and ship CycloneDX SBOMs; images are signed and attested. The embedded browser is downloaded at build time from Google's Chrome for Testing bucket, verified against the SHA-256 pinned in `browsers.lock.json`, repacked and verified again when it is unpacked; the binary never downloads anything at run time.
- **Resource limits.** Browser slots, session and page caps, body size, script and HTML length, viewport size, timeouts, buffer sizes, job queue size and download size are all bounded and reported by `GET /api/v1/limits`.
- **Hardened responses.** `nosniff`, `DENY` framing, `no-referrer`, `no-store`, a locked down CSP, `Permissions-Policy` and `Cross-Origin-Opener-Policy` on every response; the `/docs` UI pins its bundle with Subresource Integrity; request header size and count, upload counts and stalled stream consumers are bounded; RFC 9457 error documents never leak stack traces.
- **Deployment.** The systemd unit runs as an unprivileged user with `ProtectSystem=strict`, `NoNewPrivileges` and a minimal writable set; the container runs as UID 10001, the distroless variant (`-distroless` tags, no shell) as UID 65532. The [threat model](https://surfmonkey.newfoundcodes.com/concepts/threat-model/) lists assets, trust boundaries, mitigations and residual risks; see [SECURITY.md](SECURITY.md) for reporting vulnerabilities.

## Deployment

### systemd (Debian/Ubuntu/RHEL packages)

```sh
sudo editor /etc/surfmonkey/config.yaml        # set security.apiKeys, server.host
sudo systemctl enable --now surfmonkey
sudo journalctl -u surfmonkey -f
sudo -u surfmonkey surfmonkey browser info --config /etc/surfmonkey/config.yaml   # embedded browser status
```

The unit grants the service `/var/cache/surfmonkey` (`CacheDirectory=`) for the unpacked browser and keeps namespaces available so Chromium's sandbox works; the package's AppArmor profile (`/etc/apparmor.d/surfmonkey-browser`) allows user namespaces for the unpacked browser on Ubuntu 24.04 and later.

### Bare binary

```sh
tar xzf surfmonkey-1.0.0-linux-amd64.tar.gz
./surfmonkey browser install                   # optional: unpack now instead of on first start
./surfmonkey serve --server.host 0.0.0.0 --security.api-keys "$(openssl rand -hex 24)"
```

On Linux install Chromium's shared libraries once — on Debian and Ubuntu: `apt install libnss3 libnspr4 libatk1.0-0 libatk-bridge2.0-0 libatspi2.0-0 libdbus-1-3 libexpat1 libgbm1 libglib2.0-0 libudev1 libx11-6 libxcb1 libxcomposite1 libxdamage1 libxext6 libxfixes3 libxkbcommon0 libxrandr2 libasound2 fonts-liberation` (`surfmonkey doctor` tells you when one is missing). macOS and Windows need nothing else.

### Docker / Compose

```sh
docker compose up -d                            # uses docker-compose.yml
docker run -d -p 9876:9876 --shm-size=1g \
  -e SURFMONKEY_SECURITY_API_KEYS=$(openssl rand -hex 24) \
  -e SURFMONKEY_SECURITY_MAX_CONCURRENT_REQUESTS=8 \
  ghcr.io/newfoundcodes/surfmonkey:latest
```

Give the container at least 1 GiB of `/dev/shm` or keep the default `--disable-dev-shm-usage` flag, 2 GiB of memory and two CPUs for comfortable concurrency. The image contains the browser already unpacked under `/opt/surfmonkey/browser`, so it starts in well under a second and runs with `--read-only` (mount `tmpfs` on `/tmp` and `/var/lib/surfmonkey`, as `docker-compose.yml` does).

### Kubernetes

The official Helm chart installs a Deployment with a readiness probe on `/readyz`, a liveness probe on `/livez`, generated API keys in a Secret, a read-only root file system and the Pod Security *restricted* profile, with optional autoscaling on busy browser slots, an Ingress, a network policy and a ServiceMonitor:

```sh
helm install surfmonkey oci://ghcr.io/newfoundcodes/charts/surfmonkey \
  --version 1.0.0 --namespace surfmonkey --create-namespace --set slots=8
helm test surfmonkey --namespace surfmonkey
```

See the [Helm chart guide](https://surfmonkey.newfoundcodes.com/deployment/helm/), or the plain manifests in the [Kubernetes guide](https://surfmonkey.newfoundcodes.com/deployment/kubernetes/) (roughly 1 CPU / 1.5 GiB per 4 concurrent browser slots works well).

### Cloud platforms

[`deploy/`](deploy) holds working starting points, each with its own README: Terraform and Pulumi for one EC2 instance and for a Cloud Run service, a Packer template for an Amazon Machine Image whose instances each make their own API key, a `fly.toml` for Fly.io, and a `railway.json` with the steps to publish a Railway template. CI validates, plans and previews them against nothing and compares them with the server's own configuration; none of them has been applied to a real account, so read the plan first. See [Cloud platforms and infrastructure as code](https://surfmonkey.newfoundcodes.com/deployment/cloud-platforms/).

### Behind a reverse proxy

Set `server.publicUrl` so the OpenAPI document and job `Location` headers advertise the right address, `server.trustedProxies` so rate limiting and logs see the real client IP, and disable response buffering for the SSE endpoint (`X-Accel-Buffering: no` is already sent).

### Several nodes

```sh
surfmonkey proxy --listen 0.0.0.0:8080 --node render-1=http://10.0.0.11:9876 --node render-2=http://10.0.0.12:9876
```

One-shot requests balance over any number of nodes; sessions and jobs live on the node that created them, which every response names in `Surfmonkey-Node`. `surfmonkey proxy` routes them there, probes nodes for ids it does not know and replays requests a draining node refused. Share rate limits, quotas and the job queue through Redis (`security.rateLimit.redis`, `security.quotas`, `jobs.queue.backend: redis`) when the nodes should act as one, and drain a node before a deploy with `POST /api/v1/admin/drain` or `SIGTERM` plus `server.drainDelay`. See the [scaling guide](https://surfmonkey.newfoundcodes.com/deployment/scaling/).

## Observability

- `GET /health` (503 when no browser answers), `GET /readyz` (also 503 while draining or while a resource guard is tripped, with the reason), `GET /livez`.
- `GET /metrics` — Prometheus text format: request counts, bytes and latencies per operation, in-flight requests, auth failures, rate limited and quota-refused requests per tenant, URL-policy denials by reason, browser slot wait time and capacity, navigations by wait strategy and outcome, sessions, open pages, browser restarts, per-process memory and CPU, free disk and directory usage, drain, readiness and guard state, circuit breaker trips, job queue depth, queue latency, run time and outcomes, webhook deliveries, plus the Go runtime and process collectors.
- A **Grafana dashboard** and 22 **Prometheus alert rules**, each with a runbook, under [`packaging/observability`](packaging/observability) (installed with the Linux packages); a test keeps them in step with the metrics the server really exposes.
- **OpenTelemetry tracing** (`telemetry.tracing`): OTLP over HTTP or gRPC, a span per request, slot wait, navigation, capture, automation step and job, W3C `traceparent` in and out (also through jobs and webhooks, and optionally to the sites being rendered), `X-Trace-ID` in responses, problem documents and logs.
- `Server-Timing` on every response that did browser work: slot, setup, navigation, steps, capture and total.
- `logging.sampling` writes the redacted body of slow and failing requests to the log; `GET /debug/pprof` and `surfmonkey profile` capture CPU, heap and trace profiles from a running server.
- Error codes carry retry advice and a runbook link, in `GET /api/v1/reference/error-codes` and in every problem document.
- `GET /api/v1/system/info` and `/api/v1/system/stats` — versions, memory, pool state, counters.
- Structured logs (`text` or `json`) with request ids and trace ids; `logging.level=debug` forwards Chromium's own output.
- `X-Request-ID` is accepted from clients and echoed on every response.

## CLI

```text
surfmonkey [serve] [flags]          start the server (default); --profile production|development
surfmonkey version                  build information
surfmonkey upgrade --check          is a newer release out? (reads the release feed; exit 3 when it is)
surfmonkey openapi [-o file] [--yaml]
surfmonkey reference [--json] [-o file]
                                    every catalogue (devices, steps, error codes, config, metrics)
surfmonkey config init|show|validate|env|profiles|schema
surfmonkey devices [query]          device presets
surfmonkey doctor [--json] [--strict]
                                    check the host, configuration and browser, with the fix for each finding
surfmonkey browser <info|install|path|verify|clean|lock|flags>
                                    inspect or unpack the Chromium build embedded in the binary
surfmonkey health [--url URL]       probe a running server (used by the Docker healthcheck)
surfmonkey keys generate|hash       mint and hash API keys offline
surfmonkey keys list|get|create|update|enable|disable|rotate|revoke
                                    manage the named keys of a running server
surfmonkey sessions list|kill       list and close the sessions of a running server
surfmonkey jobs list|get|cancel|delete|stats
                                    inspect and cancel the asynchronous jobs of a running server
surfmonkey reload [--dry-run]       re-read the configuration of a running server
surfmonkey profile <kind>           capture a CPU, heap, goroutine or trace profile from a running server
surfmonkey proxy --node URL ...     front several nodes, routing sessions and jobs to their node
surfmonkey shot <url> [-o file] [--full] [--device NAME] [--width W --height H]
surfmonkey pdf <url> [-o file] [--format A4]
surfmonkey extract <url> --field NAME=SELECTOR ... [--root SEL] [--format json|jsonl|csv]
surfmonkey content <url> [--text] [--selector SEL]
surfmonkey har <url> [-o file] [--include-bodies]
surfmonkey mcp [--url URL]          MCP server for AI agents on standard input and output
surfmonkey completion bash|zsh|fish shell completion script
surfmonkey man [command] [--dir DIR]
                                    manual pages
```

The commands that talk to a running server (`keys`, `sessions`, `jobs`, `reload`, `profile`) take `--url`, `--key`, `--timeout` and `--insecure`; on the host that runs the server they read the address and a plain key from the configuration. Usage, completions and manual pages are generated from one command table, so `surfmonkey help <command>` is always what the command does.

`shot` and `pdf` start a private browser, capture and exit — no server required. `extract`, `content` and `har` do the same for the one-shot operations that return data (records, the rendered HTML or text, a HAR): they run the API's own handler inside the command, so a request means what it means over HTTP, and they print the answer on standard output for a pipe. `mcp` does the same for an AI agent: it starts a private browser on the first tool call and serves the Model Context Protocol on standard input and output until the client leaves.

## Development

```sh
make setup           # golangci-lint, nfpm, actionlint, the git hooks and the docs toolchain
make help            # list targets
make build           # bin/surfmonkey
make run             # debug server allowing localhost URLs
make test            # go test -race ./... (integration tests skip without a browser)
make test-short      # fast tests only
make fuzz FUZZTIME=1m
make lint            # gofmt, go vet, golangci-lint
make openapi         # regenerate docs/public/openapi.{json,yaml}
make soak            # hours of mixed traffic with leak detection (SURFMONKEY_SOAK_DURATION=4h)
make chaos           # fault injection: browser kills, hanging upstreams, Redis outages
make hooks-test      # test the git hooks that `make setup` installs
make docs-dev        # documentation site with live reload
```

A dev container (`.devcontainer/`, for VS Code and GitHub Codespaces), shared VS Code tasks and launch configurations (`.vscode/`) and git hooks that run what CI runs (`scripts/hooks/`, installed by `make setup`) are in the repository; [CONTRIBUTING.md](CONTRIBUTING.md) describes them.

Tests cover configuration loading, the OpenAPI generator, URL policy, rate limiting, quotas, metrics, image diffing, the job queue (single node and shared through Redis, against miniredis), the proxy, the circuit breaker, the HTTP layer (with and without a browser) and the browser engine against a real Chromium. Fuzz targets exercise the configuration parsers, URL policy, query decoder, step parser, glob matcher, image header parser and more; CI runs them on every pull request and nightly. The opt-in soak and chaos suites (`-tags soak`, `-tags chaos`) watch goroutines, file descriptors, browser processes and memory while traffic runs and faults are injected.

## Project layout

```text
cmd/surfmonkey/        CLI entry point, Windows service wrapper
internal/api/          HTTP server, middleware, routes, handlers, automation steps
internal/browser/      browser engine: pool, sessions, pages, navigation, capture, input, emulation, interception
internal/browser/js/   JavaScript helpers evaluated inside pages
internal/bundled/      the embedded Chromium build: lock file, go:embed stubs, verified unpacking
tools/bundle/          downloads and repacks Chrome for Testing builds into embeddable archives
tools/chartschema/     generates the Helm chart's values.schema.json from the configuration model
tools/pkgmanifests/    renders the Homebrew, Scoop, winget and AUR manifests of a release from its SHA256SUMS
tools/apicollections/  makes the Postman, Insomnia and Bruno collections from the OpenAPI document
tools/picker/          builds the element picker: a bookmarklet and Chrome and Firefox extensions that write /extract requests from clicks
tools/devenv/          tests that keep the dev container, the VS Code tasks, the hooks and the workflows' make targets in step with the repository
internal/config/       configuration model and layered loading
internal/devices/      device and network presets
internal/openapi/      OpenAPI 3.1 builder and reflection based schema generator
internal/urlpolicy/    SSRF protection
internal/mcp/          the Model Context Protocol server of surfmonkey mcp: tools, both protocol families, the callers that reach the API
internal/jobs/         asynchronous job queue, persistence (SQLite, Redis), the Redis Streams cluster, signed webhooks, result stores (memory, directory, S3)
internal/fairqueue/    per-client fair queuing of browser slots
internal/quota/        daily and monthly operation counters, in memory or in Redis
internal/breaker/      per-host circuit breaker
internal/guards/       free disk, /dev/shm and browser memory guards
internal/proxy/        the surfmonkey proxy: session and job routing for small clusters
internal/soak/         traffic generator and leak samplers for the soak and chaos suites
internal/redisx/       Redis clients from configuration, shared by rate limits, quotas and jobs
internal/metrics/      Prometheus exposition
internal/imagediff/    visual comparison
internal/pdfx/         PDF metadata, merging and inspection
internal/htmltemplate/ server-side HTML templating with contextual escaping
internal/ratelimit/    token buckets, in-process or shared through Redis
internal/outbound/     the connections the server opens for webhooks and PDF header and footer templates, shared and judged by the URL policy
internal/rendercache/  the bounded in-memory store behind the render cache: answers with a TTL, least recently used eviction, one render per key
packaging/             nfpm, systemd, WiX, launchd, Docker assets; Homebrew, Scoop, winget, AUR and Nix templates; the APT/YUM repository scripts; the GitHub Action
charts/                the Helm chart and its render tests
deploy/                Terraform, Pulumi, Packer, Fly.io and Railway examples for AWS and Cloud Run, and the tests that compare them with the server
examples/              the cookbook: twenty shell recipes, the fixture site they work on and the script that tests them
.devcontainer/         the dev container: Dockerfile and devcontainer.json
.vscode/               shared editor files: tasks, launch configurations, settings, recommended extensions
flake.nix              Nix flake
scripts/               cross compilation, the chart's install test, the git hooks (scripts/hooks)
assets/                the logo shown at the top of this README (a copy of docs/src/assets/icon.png, which every other icon is made from)
docs/                  Astro/Starlight documentation site (theme measured on linear.app and polar.sh)
.github/workflows/     CI, builds, releases, fuzzing, security scanning, docs deployment, browser updates
```

## Contributing

Bug reports, feature requests and pull requests are welcome. Please read [CONTRIBUTING.md](CONTRIBUTING.md) for the workflow, commit conventions (`feat:`, `fix:`, `docs:`, … one line each) and the testing checklist. [ROADMAP.md](ROADMAP.md) lists what is known to be missing or rough, with priorities — a good place to pick something up.

## License

Surfmonkey is released under the [GNU Affero General Public License, version 3](LICENSE) (`AGPL-3.0-only`). Copyright © 2026 Nathanne Isip.
