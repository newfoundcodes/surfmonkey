# Changelog

All notable changes to Surfmonkey are documented here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project adheres to [Semantic Versioning](https://semver.org).

## [Unreleased]

### Added

- Embedded browser: release binaries, installers and the container image carry Chrome for Testing's `chrome-headless-shell` inside the Surfmonkey executable (`internal/bundled`, `-tags bundled`). The archive is pinned with SHA-256 checksums in `browsers.lock.json`, verified and unpacked on first start into `browser.bundleDir`, and no Chromium or Google Chrome installation is required any more.
- `browser.source` (`auto`, `bundled`, `system`), `browser.bundleDir` and `browser.sandboxFallback` settings; `/health` and `/api/v1/system/info` report the browser source, sandbox state and embedded build details.
- `surfmonkey browser info|install|path|verify|clean|lock` commands, an `embedded browser` line in `surfmonkey version` and actionable hints when the browser fails to start (missing shared libraries, sandbox restrictions).
- `tools/bundle` (fetch, pack, lock, verify, clean) plus `make bundle`, `make test-bundled` and the weekly *Embedded browser update* workflow that opens a pull request for new Chrome for Testing stable releases.
- Linux packages declare Chromium's shared libraries as dependencies, ship an AppArmor profile that keeps the sandbox working on Ubuntu 24.04+, unpack the browser at installation and give the service `/var/cache/surfmonkey`; the MSI, macOS package and Homebrew formula do the equivalent; the Docker image no longer installs a browser package.
- Browser engine with a Chromium process pool, isolated browser contexts per session, crash detection and automatic restarts.
- One-shot endpoints for screenshots, PDFs, MHTML, screen recordings, content, text, metadata, links, images, tables, forms, headings, fonts, structured data, SEO audit, declarative extraction, DOM queries, JavaScript evaluation, browser driven fetch, cookies, performance, accessibility, HAR export, console capture, visual comparison and combined rendering.
- Stateful sessions with pages: navigation and history, waits, input, DOM, emulation, network interception and recording, cookies and storage, console and dialogs, downloads, init scripts, raw DevTools passthrough, diagnostics and a Server-Sent Events stream.
- Automation step language with 73 step types, batch execution and an asynchronous job queue with webhooks.
- 120+ device presets and network throttling presets.
- Configuration via file, environment variables and flags with validation and a generated reference.
- API keys, admin keys, rate limiting, URL policy with private network blocking on redirects and frames, request limits, secure headers, CORS and TLS.
- Prometheus metrics, health/readiness/liveness probes, structured logging and request ids.
- Generated OpenAPI 3.1 document served at `/openapi.json` and `/openapi.yaml`, interactive reference at `/docs`.
- CLI commands: `serve`, `version`, `openapi`, `reference`, `config`, `devices`, `doctor`, `browser`, `health`, `shot`, `pdf`.
- `logging.file` option and `Location` headers on session and page creation.
- Packaging: `.deb`, `.rpm`, `.msi` with a Windows service, `.pkg` for Intel, Apple Silicon and Universal macOS, Docker image, Homebrew formula template.
- Documentation site built with Astro and Starlight, including `/llms.txt`, `/llms-full.txt`, Markdown versions of every page, sitemap and robots files.
- GitHub Actions workflows for CI, installers, releases, fuzzing, CodeQL, vulnerability scanning, OpenAPI linting, documentation deployment, benchmarks and repository hygiene.

[Unreleased]: https://github.com/newfoundcodes/surfmonkey/compare/main...HEAD
