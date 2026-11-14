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
| Linux (glibc 2.31+ distributions; static binary runs on musl too) | amd64, arm64 | `.deb`, `.rpm`, `tar.gz`, container image |
| macOS 12 Monterey or newer | Intel (x86_64), Apple Silicon (arm64), Universal | `.pkg`, `tar.gz` |
| Windows 10 / 11, Windows Server 2019 or newer | amd64 (x64), arm64 | `.msi`, `zip` |

Other platforms Go supports (FreeBSD, OpenBSD, Linux on other architectures) build from source with `go build ./cmd/surfmonkey` and work wherever a Chromium build exists; they are not tested in CI.

## Browsers

Any Chromium based browser speaking DevTools Protocol 1.3. Tested nightly against Google Chrome **stable, beta and canary** on Linux and macOS and against the current `chromedp/headless-shell` image. Known to work: Chromium, Google Chrome, Brave, Microsoft Edge, Thorium, Vivaldi.

Features that depend on the browser version:

| Feature | Requirement |
| --- | --- |
| Screen recording (`/record`, `…/recording/*`) | A build with the `Page.startScreenRecording` protocol method (recent channels) |
| Tagged PDFs and outlines | Chromium builds whose `Page.printToPDF` accepts `generateTaggedPDF`/`generateDocumentOutline` (current stable does) |
| Everything else | Any supported version; older builds silently ignore emulation parameters they do not know |

Firefox and WebKit are **not** supported.

## Go

Building requires Go 1.26 or newer. Dependencies: chromedp and cdproto, `gopkg.in/yaml.v3`, `golang.org/x/image`, `golang.org/x/sys`, `golang.org/x/time`.

## API and protocol

- HTTP/1.1 and HTTP/2 (with TLS) for the API; HTTP/3 is not served.
- OpenAPI 3.1.0; JSON Schema 2020-12 vocabulary in schemas.
- RFC 9457 problem details; RFC 3339 timestamps; HAR 1.2 exports; Chrome trace JSON for traces; WebM for recordings; MHTML for archives.
- Server-Sent Events per the WHATWG specification with `Last-Event-ID` resumption.

## Documentation

Every page is available as Markdown (`<path>.md`), the site ships `llms.txt`, `llms-full.txt`, `llms-small.txt`, `sitemap.xml`, `robots.txt`, `humans.txt`, `/.well-known/security.txt`, a web manifest and structured data (schema.org JSON-LD).
