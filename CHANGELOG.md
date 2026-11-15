# Changelog

All notable changes to Surfmonkey are documented here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project adheres to [Semantic Versioning](https://semver.org).

## [Unreleased]

### Added

#### Browser engine and rendering

- Selector engines shared by DOM queries, waits, input, extraction and automation steps: `text=`, `role=` (with `[name=…]`), `testid=`, `aria=`, `label=`, `id=`, `name=`, `placeholder=`, `alt=`, `title=` and `xpath=` next to CSS, chained with ` >> `, filtered with `nth=` and `visible=`, piercing shadow roots with `>>>`. Element waits know the states `attached`, `visible`, `hidden`, `detached`, `enabled`, `disabled`, `selected`, `checked` and `unchecked`; clicks wait for `visible`/`enabled`/`attached` (`waitFor`) inside the page. `GET /api/v1/capabilities` lists `selectorEngines` and `elementStates`.
- Frame-scoped operations: `frameId` or `frameSelector` (chainable for nested iframes) on DOM, input, wait, evaluate, screenshot, content and text requests and on the matching steps; element boxes are translated to main-frame coordinates for mouse input and element captures.
- Popups and new tabs (`window.open`, `target="_blank"`) are adopted as pages of their session with `openerId`; `GET …/popups`, `POST …/popups/wait`, a `waitForPopup` step and a `popup` event.
- WebSocket capture: handshakes, state, counters and frames per connection (`GET …/network/websockets[/{requestId}]` with direction, text and sequence filters), `websocket`/`websocketFrame` events, `webSocketUrl`/`webSocketMessage` wait conditions, `_webSocketMessages` in HAR exports and `sessions.maxWebSocketFrames`/`maxWebSocketPayloadBytes` buffers.
- Storage state export and import in Playwright's `storageState` format: `GET`/`PUT …/sessions/{id}/storage-state` (cookies, `localStorage` per origin, optional `sessionStorage`, `replace` and extra `origins`) and `storageState` on session creation.
- Per-session proxy authentication: `proxyCredentials` or `user:pass@` in the session `proxy` URL, answered to `407` challenges inside the session, never passed on the command line and redacted in listings.
- Screenshot options `padding`, `maskSelectors`/`maskColor`, `hideCaret` and per-capture `media`/`colorScheme` that restore the page's emulation afterwards; `reducedTransparency` emulation.
- Service worker and cache controls: `serviceWorkers: block` and `bypassServiceWorker` emulation options, `GET`/`DELETE …/service-workers`, `POST …/service-workers/update`, CacheStorage inspection and deletion (`…/network/cache-storage`) and an HTTP cache toggle.
- PDF: document metadata written as a standards-conforming incremental update (`metadata`, title defaulting to the page title), `pageBreakBefore`/`pageBreakAfter`/`avoidBreakInside` selectors, `headerTemplateUrl`/`footerTemplateUrl`, `info: true` for page count and document information (`X-Surfmonkey-Pages` on binary responses), `POST /api/v1/pdf/merge` to print several URLs, HTML documents and existing PDFs into one file and `POST /api/v1/pdf/info` to describe a PDF.
- HTML templating: `templateData` renders `html` as a Go `html/template` with contextual escaping and helpers for strings, numbers, money, dates and defaults; `templateStrict` rejects missing keys. Available on every endpoint that accepts `html` and on `PUT …/content`.
- Font uploads: `fonts` (base64 data or URL, with weight, style, display and unicode-range descriptors) registers `@font-face` rules in every document, on one-shot requests, sessions and pages.
- JavaScript and CSS coverage (`POST …/coverage/start|stop` with ranges, used/unused bytes, optional call counts and sources), `GET …/heap` usage counters and `POST …/heap-snapshot` producing DevTools-loadable `.heapsnapshot` files.
- Clipboard read and write (`GET`/`PUT …/clipboard`, text, HTML and image flavours) and `type` modes `insert` (paste-like, any script) and `ime` (composition events) next to `keys`.
- Browser pool elasticity: `browser.maxPoolSize` starts processes on demand when every process is full, `browser.idleRetireAfter` retires them when idle; `browser.recycleAfter` (age) and `browser.maxRssMb` (resident memory of the process tree, Linux) drain processes in addition to `recycleAfterPages`; `poolGrowths`/`poolShrinks` statistics and `onDemand`, `draining`, `rssBytes` per instance in the admin view.
- `browser.hostRules` passes Chromium host resolver rules (`MAP`, `EXCLUDE`) to every page.
- Live view: `GET …/screencast` streams viewport frames as Server-Sent Events or motion JPEG (`mode=mjpeg`) with format, quality, size and frame-rate controls; frames are acknowledged automatically and slow consumers skip frames.
- Embedded browser: the lock file pins the full `chrome` build as a second flavour and `make build FLAVOR=chrome` embeds it (new headless mode, visible windows, extensions, WebGPU); `tools/bundle lock` switches Windows on Arm to a native build as soon as Chrome for Testing publishes one. `browser.headless: false` falls back to a system browser with `source: auto` and is refused with `source: bundled`; `surfmonkey browser install --warm` starts the browser once to build its caches; `browser.cleanOnStart` prunes stale `.tmp-*` unpack directories; `browser info`/`verify` reuse the checksum recorded at unpack time; `/health` carries the embedded build summary including `emulated`.

#### API surface

- Session WebSocket at `GET /api/v1/sessions/{id}/ws`: command frames addressed by REST operationId, result frames with the HTTP status and problem document, `subscribe`/`unsubscribe` for page events and `screencast.start`/`screencast.stop` for live frames on one connection; described by an AsyncAPI 3.0 document at `/asyncapi.json` together with the SSE and NDJSON channels.
- `Idempotency-Key` on session, page, job and batch creation with a bounded replay store (`server.idempotency`), `Idempotency-Replayed` on replays and the error codes `idempotency_key_reused` (422) and `idempotency_in_progress` (409).
- Weak `ETag`s with `If-None-Match`/`304` on GET responses, `Cache-Control: public, max-age=3600` on the reference documents, and gzip/Brotli compression of text and JSON bodies (`server.compression`).
- Cursor pagination (`limit`, `cursor`, `nextCursor`, `hasMore`) on `GET /api/v1/sessions`, `GET /api/v1/jobs`, `…/network/requests` and `…/console`, with text, type, status, method and time-range filters.
- Jobs: `notBefore`/`delayMs` scheduling (capped by `jobs.maxDelay`), `deadline`/`timeoutMs` that interrupt running operations (`deadline_exceeded`), HMAC-SHA256 signed webhooks (`Surfmonkey-Signature: t=…,v1=…` with `jobs.webhookSecret` or a per-job `callbackSecret`, `Surfmonkey-Webhook-Id` per attempt), `Idempotency-Key` on submission and result stores: `memory`, `dir` and S3-compatible object storage with pre-signed download links (`resultUrl`, `GET …/result?redirect=true`).
- Response formats: CBOR and MessagePack via `Accept` or `?response=` (capture payloads as native byte strings), `fields=` projection on JSON responses and NDJSON streaming of batch results (`POST /api/v1/batch?stream=true`).
- Cookie imports in Netscape `cookies.txt`, browser-extension/Playwright JSON and raw `Cookie` header form on `PUT …/cookies`.
- `GET /api/v1/reference/actions.schema.json`, a standalone JSON Schema (draft 2020-12) of the automation step array.
- `GET /api/v1/capabilities` reports `apiVersion`, `browser` (flavour, recording probe, screencast, tagged PDF, WebGPU, extensions, proxy authentication, …), `transport` (compression, response formats, WebSocket, idempotency, ETags, pagination, signed webhooks, projection), `features` flags and the result store.
- `Surfmonkey-API-Version` on every response; deprecated operations carry `Deprecation`, `Sunset` and `Link` headers and are marked in the OpenAPI document (`x-sunset`, `x-surfmonkey-replacement`); `x-surfmonkey-idempotent` marks operations that honour idempotency keys. The versioning and deprecation policy is documented.

#### Fixes and rough edges

- Fair browser-slot queuing per client (API key or IP) with round-robin service between waiting clients, an optional per-client cap (`security.maxConcurrentPerClient`, `429 too_many_concurrent`) and a Redis-backed rate limiter (`security.rateLimit.redis`) that applies limits across replicas.
- Linux images and packages run `fc-cache -f` so the first browser launch is fast.
- Documentation: the sidebar scrolls the current page into view on cold loads, the diagram lightbox zooms and pans (pinch, wheel, drag, fit/100 %), the code copy button is quieter on touch devices, and guides for selectors and frames, the WebSocket API and API versioning were added.

#### Initial release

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
