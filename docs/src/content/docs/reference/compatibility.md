---
title: Compatibility
description: Supported operating systems, architectures, browsers, Go versions and protocol features.
sidebar:
  order: 31
keywords: [compatibility, supported platforms, browsers, requirements]
---

## Operating systems and architectures

| OS | Architectures | Packages |
| --- | --- | --- |
| Linux (glibc 2.31+ distributions; the embedded browser needs glibc and Chromium's shared libraries, so musl systems need a system browser) | amd64, arm64 | `.deb`, `.rpm`, `tar.gz`, container image |
| macOS 12 Monterey or newer | Intel (x86_64), Apple Silicon (arm64), Universal | `.pkg`, `tar.gz` |
| Windows 10 / 11, Windows Server 2019 or newer | amd64 (x64), arm64 (runs the x64 browser through emulation) | `.msi`, `zip` |

Other platforms Go supports (FreeBSD, OpenBSD, Linux on other architectures) build from source with `go build ./cmd/surfmonkey` as slim binaries and work wherever a Chromium build exists; they are not tested in CI.

## Browsers

**Embedded (default).** Every release embeds Chrome for Testing's `chrome-headless-shell` for `linux64`, `linux-arm64`, `mac-x64`, `mac-arm64` and `win64`; the exact version is pinned in `internal/bundled/browsers.lock.json`, printed by `surfmonkey version` and listed in the release notes. It is the configuration the test suite runs against in CI on all three operating systems. See [Embedded browser](/concepts/embedded-browser/).

**System browsers.** Any Chromium based browser speaking DevTools Protocol 1.3 works through `browser.path`. Tested nightly against Google Chrome **stable, beta and dev** on Linux and **stable and beta** on macOS. Known to work: Chromium, Google Chrome, Brave, Microsoft Edge, Thorium, Vivaldi.

Features that depend on the browser version:

| Feature | Requirement |
| --- | --- |
| Screen recording (`/record`, `…/recording/*`) | A build with the `Page.startScreenRecording` protocol method (recent channels) |
| Tagged PDFs and outlines | Chromium builds whose `Page.printToPDF` accepts `generateTaggedPDF`/`generateDocumentOutline` (current stable does) |
| Everything else | Any supported version; older builds silently ignore emulation parameters they do not know |

Firefox and WebKit are **not** supported.

## Go

Building requires Go 1.26 or newer. Dependencies: chromedp and cdproto, `github.com/klauspost/compress` (zstd for the embedded browser archive), `gopkg.in/yaml.v3`, `golang.org/x/image`, `golang.org/x/sys`, `golang.org/x/time`. Release builds additionally need network access at build time to download the pinned browser archives (`go run ./tools/bundle fetch`).

## API and protocol

- HTTP/1.1 and HTTP/2 (with TLS) for the API; HTTP/3 is not served.
- OpenAPI 3.1.0; JSON Schema 2020-12 vocabulary in schemas.
- RFC 9457 problem details; RFC 3339 timestamps; HAR 1.2 exports; Chrome trace JSON for traces; MP4 or WebM for recordings, as the browser writes them; MHTML for archives.
- Server-Sent Events per the WHATWG specification with `Last-Event-ID` resumption.

## Documentation

Every page is available as Markdown (`<path>.md`), the site ships `llms.txt`, `llms-full.txt`, `llms-small.txt`, `sitemap.xml`, `robots.txt`, `humans.txt`, `/.well-known/security.txt`, a web manifest and structured data (schema.org JSON-LD).
