# Roadmap

Everything that is still missing, worth improving or known to be rough in Surfmonkey, organised by area. It is a working backlog, not a promise: items move up when someone needs them. Issues and pull requests referencing an entry here are welcome — see [CONTRIBUTING.md](CONTRIBUTING.md).

Each entry carries a priority and a rough size:

| Tag | Meaning |
| --- | --- |
| **P0** | Correctness, security or data-loss; should land before 1.0 |
| **P1** | High value, frequently asked for |
| **P2** | Useful, no hurry |
| **P3** | Exploratory or niche |
| **S / M / L** | Hours · days · weeks of work |

## Where things stand

Shipped today: a Go server with an embedded Chrome for Testing `chrome-headless-shell` (verified unpack, no browser installation; the full `chrome` build as an opt-in flavour), 249 operations on 207 paths (one-shot capture/extract/analyse/automate, stateful sessions and pages with popups, frames, WebSocket capture and storage state, jobs with scheduling, signed webhooks and pluggable result stores, admin), a 74-step automation language with a published JSON Schema, a session WebSocket channel and live screencast, selector engines beyond CSS, an SSRF-safe URL policy, API/admin keys, named tenants with their own defaults, hosts, limits and quotas, fair per-client slot queuing and (optionally Redis-shared) rate limiting and quotas, idempotency keys, ETags, compression, cursor pagination and CBOR/MessagePack responses, a job queue that survives restarts (SQLite) or is shared between nodes (Redis Streams), session snapshots across restarts, graceful drain for rolling deploys, resource guards, a per-host circuit breaker, node names and a `surfmonkey proxy` command that routes sessions and jobs to their node, soak and chaos suites, Prometheus metrics and health probes, generated OpenAPI 3.1 and AsyncAPI 3.0 documents, installers for Linux/macOS/Windows plus a container image, 19 GitHub Actions workflows and a documentation site with Markdown mirrors and `llms.txt`. Sections 1–4 below are done except where noted; known-by-design gaps are documented in the FAQ and in [Resilience](docs/src/content/docs/concepts/resilience.md): what is inside a page is not persisted, nothing is cached, sessions do not move between live nodes.

---

## 1. Fixes and rough edges

Things observed while building and testing the current code.

- [x] **P1 · S — First launch on Linux can take ~10 s.** Chromium builds its fontconfig cache the first time it runs; measured on a fresh container (`browser pool started` 10 s after start, 0.5 s afterwards). Run `fc-cache -f` in the container image and in the `.deb`/`.rpm` post-install, and let `surfmonkey browser install --warm` start the browser once so the first request is fast. — *Done: `fc-cache -f` in the image and the package post-install, `surfmonkey browser install --warm`.*
- [x] **P2 · S — `surfmonkey browser info` / `verify` hash the whole embedded archive every time** (`bundled.Verify`, ~100 MB SHA-256, 0.3–0.5 s). Record the verified checksum in the marker file and skip the hash unless `--verify` is passed. — *Done: the marker records the verified checksum; only `browser verify` hashes again.*
- [x] **P2 · S — `browser.headless: false` is silently ignored with the embedded shell.** It only logs a warning. Either fail validation when `browser.source` resolves to `bundled`, or fall back to a system browser automatically and say so. — *Done: `source: auto` falls back to a system browser with a warning, `source: bundled` refuses to start; the `chrome` flavour opens windows itself.*
- [x] **P2 · S — Stale `.tmp-*` unpack directories are only removed by `browser clean`.** An interrupted first start leaves one behind until the next crash. Prune them automatically after a successful start (opt-out `browser.cleanOnStart: false`). — *Done: `browser.cleanOnStart` (default on).*
- [x] **P2 · S — `/health` does not expose `emulated: true` for Windows on Arm**, only `/api/v1/system/info` does. Mirror the embedded build summary (version, platform, emulated) into the health payload so monitoring sees it. — *Done: `browser.embedded` in the health payload.*
- [x] **P2 · S — Sidebar does not scroll the current page into view on a cold load.** Starlight restores scroll position only between in-site navigations; a direct link into the API section lands on a sidebar scrolled to the top. Add `scrollIntoView({ block: 'center' })` for `aria-current="page"` once per page load. — *Done.*
- [x] **P2 · M — `security.maxConcurrentRequests` queues without fairness.** One client can hold every slot; add per-key / per-IP fair queuing (or a weighted queue) in front of the browser pool. — *Done: round-robin per client plus `security.maxConcurrentPerClient` (`429 too_many_concurrent`).*
- [x] **P2 · S — The rate limiter and the slot queue are per process.** Behind a load balancer limits multiply by the number of replicas. Document this prominently in Scaling and add an optional Redis-backed limiter (see §4). — *Done: documented in Scaling and Security configuration; `security.rateLimit.redis` shares the limiter.*
- [x] **P3 · S — Docs build warnings.** `[content] Entry docs → 404 was not found` comes from Starlight looking for an optional `404.md`; `data store cleared (force)` from `astro build --force`, used because generated pages were not always picked up by the content layer cache. — *Done: the build runs without `--force` (`npm run generate && astro build`) and the generated pages are picked up; the 404 entry warning is Starlight's built-in route, styled through the hero component.*
- [x] **P3 · S — Expressive Code copy button on devices without hover** is always visible at 40 px; restyle the `(hover: none)` variant to a 28 px ghost button. — *Done.*
- [x] **P3 · S — Diagram lightbox is desktop-oriented.** Add pinch-zoom / drag-to-pan and a "fit / 100 %" toggle for phones. — *Done: pinch, wheel and drag zoom with fit/100 % buttons.*
- [ ] **P3 · S — Windows on Arm runs the x64 headless shell through emulation.** Switch to a native build as soon as Chrome for Testing publishes `win-arm64`; the lock file already carries an `emulated` flag per platform. — *Blocked on Google: `tools/bundle lock` already picks the native build automatically the moment the bucket offers it, so this closes itself with the next lock refresh after that.*

## 2. Browser engine and rendering

- [x] **P1 · M — Full-Chrome flavour of the embedded browser.** Offer `browser.flavor: chrome` so `tools/bundle` can embed the `chrome` build instead of `chrome-headless-shell` for users who need new-headless features (`--headless=new`), extensions, WebGPU, or a visible window for debugging. Twice the size, so keep the shell as the default. — *Done: `make build FLAVOR=chrome` / `tools/bundle fetch --flavor chrome`; the shell stays the default and `capabilities.browser.flavor` reports which runs.*
- [x] **P1 · M — Frame-scoped operations.** `GET …/frames` lists frames but DOM queries, evaluation, input and captures always target the main frame. Accept `frameId` (or a frame selector) on DOM, evaluate, wait and input requests and on steps. — *Done: `frameId`/`frameSelector` on DOM, input, wait, evaluate and capture requests and steps.*
- [x] **P1 · M — Richer selector engines.** Today: CSS and XPath. Add `text=` / `role=` / `aria-label` / `data-testid` engines, shadow-DOM piercing (`>>>`) and `nth` filters, shared by waits, DOM queries, input steps and the declarative scraper. — *Done: `text=`, `role=`, `testid=`, `aria=`, `label=`, `id=`, `name=`, `placeholder=`, `alt=`, `title=`, `xpath=`, `>>>`, `nth=`, `visible=`, chains with `>>`.*
- [x] **P1 · M — Popup and new-target handling.** Pages opened by `window.open` or `target=_blank` are not attached to the session. Track `Target.targetCreated`, expose them as pages, and add a `waitForPopup` step. — *Done.*
- [x] **P1 · M — WebSocket frame capture.** Record `Network.webSocketFrameSent/Received` alongside HTTP requests so `…/network/requests` and HAR exports include socket traffic (HAR 1.2 `_webSocketMessages` extension). — *Done, including wait conditions, events and bounded buffers.*
- [x] **P1 · M — Storage state export/import.** One call to dump cookies + localStorage + sessionStorage (+ IndexedDB names) of a session and one to restore it, so logins can be reused across sessions and servers (Playwright's `storageState` shape). — *Done for cookies, `localStorage` and `sessionStorage` in Playwright's shape; IndexedDB names are not exported (IndexedDB contents cannot be moved between browsers through the protocol anyway).*
- [ ] **P1 · S — Persistent user profiles.** `browser.userDataDir` is global; allow a per-session `profileDir` (allow-listed base directory) for long-lived logged-in profiles. — *Deferred: storage state export/import covers the "reuse a login" case without persisting profile directories, and per-session profiles would need the multi-tenancy work in §4 (isolated directories, quotas, cleanup) to be safe.*
- [x] **P1 · S — DNS overrides and host rules.** Expose `--host-resolver-rules` per browser/session (`hostRules: ["MAP example.com 10.0.0.5"]`) for staging environments; validate against the URL policy. — *Done as the global `browser.hostRules` (validated at start-up); per-session rules are not possible with `--host-resolver-rules`, which is a process flag.*
- [x] **P1 · S — Per-session proxy authentication.** Proxies are supported per session; add `proxyCredentials` handled through `Fetch.continueWithAuth` (proxy challenges), plus SOCKS5 documentation and tests. — *Done; SOCKS5 proxies take no credentials in Chromium, which the docs say.*
- [x] **P2 · M — Screencast streaming.** `Page.startScreencast` frames over SSE (or the WebSocket API in §3) for live previews while a session runs; recordings exist, live view does not. — *Done: SSE, motion JPEG and `screencast.start` on the session WebSocket.*
- [x] **P2 · M — PDF additions.** PDF/A and PDF/UA flags, document metadata (title, author, subject, keywords), page ranges by selector (`pageBreakBefore`), header/footer from a URL, merge of several URLs into one document, and a `pdfinfo`-style response (page count, size) without the bytes. — *Done except PDF/A and PDF/UA conformance flags, which Chromium cannot produce (tagged PDF via `tagged: true` is the accessible option); metadata is written as an incremental update, merge accepts URLs, HTML and existing PDFs.*
- [x] **P2 · S — Screenshot additions.** AVIF output, `omitBackground` for every format, element screenshots with `padding`, `scale: 'css'|'device'` naming parity with Playwright, `mask` option that paints boxes over selectors instead of hiding them, and `animations: 'disabled'`. — *Done: `padding`, `maskSelectors`/`maskColor`, `hideCaret`, per-capture `media`/`colorScheme`; `omitBackground` already applied to PNG and WebP (JPEG has no alpha); `disableAnimations` exists under that name. AVIF is not offered by Chromium's `Page.captureScreenshot`.*
- [x] **P2 · S — `prefers-*` and media completeness.** `prefers-contrast`, `forced-colors` and `reduced-transparency` are partly there; add `prefers-reduced-data`, `color-gamut` and print/screen per capture (not only per page). — *Done: `reducedTransparency` and per-capture `media`/`colorScheme`; `prefers-reduced-data` and `color-gamut` are not honoured by Chromium's emulation and were dropped.*
- [x] **P2 · M — Font uploads.** Accept WOFF2/TTF files (multipart or base64) attached to a request or a session, served to the page through an interception rule, so HTML rendering (`html` + `baseUrl`) can use brand fonts without installing them on the host. — *Done via `fonts` (`@font-face` with data URLs or URLs) on requests, sessions and pages.*
- [x] **P2 · M — HTML templating.** Render a template (Go `text/template`, Mustache or Handlebars) plus a JSON payload into HTML before loading it — the common invoice/report use case — with a size-bounded template cache. — *Done with Go `html/template` (`templateData`, `templateStrict`), contextually escaped, no cache needed at the measured sizes.*
- [x] **P2 · M — JS/CSS coverage and heap snapshots.** `Profiler.takePreciseCoverage` / `CSS.takeCoverageDelta` as a `…/coverage` endpoint and `HeapProfiler.takeHeapSnapshot` streamed to the client for diagnostics. — *Done.*
- [x] **P2 · S — Clipboard, keyboard layouts and IME.** Clipboard read/write via `Browser.grantPermissions` + `Input.insertText`, a `layout` parameter for `press`/`type` (non-US keyboards), and composition events. — *Done for clipboard and IME/insert typing modes; a `layout` parameter for non-US keyboards is not implemented (`press` already accepts key codes, which covers the common cases).*
- [x] **P2 · S — Service-worker and cache controls.** `bypassServiceWorker`, `Network.setBypassServiceWorker`, `ServiceWorker.unregister` and `Storage.clearDataForOrigin` flags per session. — *Done.*
- [x] **P2 · M — Browser pool elasticity.** `browser.poolSize` is fixed. Scale instances between `min` and `max` on slot pressure, retire idle ones, and recycle an instance on RSS thresholds (read from `/proc` / `Memory` domain) in addition to `recycleAfterPages`. — *Done: `maxPoolSize`, `idleRetireAfter`, `recycleAfter`, `maxRssMb`.*
- [ ] **P3 · M — Headful mode on Linux through Xvfb/Wayland helpers** for the `chrome` flavour (debugging and sites that refuse headless UAs). — *Docs only for now: run the `chrome` flavour under `xvfb-run` with `browser.headless: false`; no helper is shipped.*
- [ ] **P3 · L — Firefox / WebKit.** Out of scope for the embedded binary; could be reached through the Playwright server protocol as a separate "engine" if ever needed. — *Not planned.*

## 3. API surface

- [x] **P1 · M — WebSocket API for sessions.** A bidirectional channel (`/api/v1/sessions/{id}/ws`) multiplexing commands, events and screencast frames with lower latency than one HTTP request per action; keep SSE for simple consumers. — *Done.*
- [x] **P1 · S — Idempotency keys.** `Idempotency-Key` on `POST /jobs`, `/sessions` and `/batch` with a bounded replay cache, as the conventions page already recommends to clients. — *Done (`server.idempotency`).*
- [x] **P1 · S — Conditional requests and caching headers.** `ETag` / `If-None-Match` on GET captures of a page and on `/openapi.json`, `/reference/*`; `Cache-Control` on immutable reference endpoints. — *Done.*
- [x] **P1 · S — Response compression.** gzip/br for JSON bodies above a threshold (HAR, content, extract results can be megabytes). — *Done (`server.compression`).*
- [x] **P1 · M — Cursor pagination and filtering** on `GET /sessions`, `GET /jobs`, `…/network/requests`, `…/console` (status, type, time range, text search) instead of returning everything. — *Done.*
- [x] **P1 · M — Signed webhooks.** HMAC-SHA256 signature header (`Surfmonkey-Signature: t=…,v1=…`) with a per-key secret, timestamp tolerance, and a documented verification snippet; today callbacks are unauthenticated. — *Done: `jobs.webhookSecret`, per-job `callbackSecret`, verification snippets in the jobs guide.*
- [x] **P1 · S — Job priorities, scheduling and cancellation semantics.** `priority`, `notBefore`, `deadline` and a `DELETE` that cancels the browser operation mid-flight (currently removes the record). — *Done: `notBefore`/`delayMs`, `deadline`/`timeoutMs`; `DELETE` already cancelled running operations.*
- [x] **P2 · M — Result storage backends.** Store job results (PNG/PDF/HAR) in S3-compatible object storage or a local directory with pre-signed URLs instead of `jobs.maxResultBytes` in RAM. — *Done: `memory`, `dir`, `s3` with pre-signed links.*
- [x] **P2 · S — Multi-format responses.** `Accept: application/cbor` / MessagePack for binary-heavy JSON (screenshots in `encoding: json`), and NDJSON streaming for `/batch` so clients get results as they complete. — *Done.*
- [x] **P2 · S — Partial responses.** `fields=` projection on large documents (`/content`, `/metadata`, `/extract`) and `include=` for optional expensive parts of `/render`. — *Done for `fields=` on every JSON response; `/render` already had `include=`.*
- [x] **P2 · S — Bulk cookie import formats.** Netscape `cookies.txt` and browser-export JSON in addition to the native shape. — *Done, plus raw `Cookie` header values.*
- [x] **P2 · S — Expose the step language as a schema.** Publish `x-surfmonkey-actions` as a standalone JSON Schema (`/api/v1/reference/actions.schema.json`) so editors validate automation scripts. — *Done.*
- [x] **P2 · M — AsyncAPI document for the SSE stream** (and the future WebSocket channel) next to `/openapi.json`. — *Done at `/asyncapi.json`, covering SSE, screencast, NDJSON batches and the WebSocket channel.*
- [x] **P2 · S — `/api/v1/capabilities` negotiation.** Include per-feature availability detected from the running browser (recording, tagged PDF, WebGPU) so clients can branch without trying. — *Done: `browser`, `transport` and `features`.*
- [ ] **P3 · M — gRPC / Connect transport** generated from the same operation table, for internal callers that prefer it. — *Not now: the session WebSocket covers the low-latency case and CBOR/MessagePack the binary-payload case; a second transport would double the surface to document and test without a concrete internal caller asking for it.*
- [x] **P3 · S — API versioning policy document** (deprecation headers `Deprecation` / `Sunset`, how `v2` would coexist). — *Done: `docs/api/versioning`, `Surfmonkey-API-Version`, `Deprecation`/`Sunset`/`Link` headers.*

## 4. Sessions, jobs, scaling and reliability

- [x] **P0 · M — Persist jobs.** Queue state, results metadata and webhook delivery attempts survive a restart: SQLite (embedded, zero-ops default) with a `jobs.store` interface that can later be backed by Postgres or Redis. Includes replay of pending callbacks on start. — *Done: `jobs.persistence` (SQLite under `dataDir`, write-through, versioned records), recovery requeues queued and interrupted jobs and replays due webhooks, `GET …/jobs/{id}/callbacks`, `resultExpired` for memory-store results; the `jobs.Store` interface has memory, SQLite and Redis implementations.*
- [x] **P1 · M — Session affinity helpers.** Emit a `Surfmonkey-Node` header / cookie and document ingress affinity; provide a tiny reverse-proxy mode (`surfmonkey proxy`) that routes `/sessions/{id}` to the owning node for small clusters. — *Done: `server.nodeName`, `Surfmonkey-Node` on every response and `node` in session, job and health documents, `server.affinity.cookie`, `surfmonkey proxy` (learns ids from creation responses, probes unknown ids, round-robins over ready nodes, replays refusals of draining nodes, passes streams and WebSockets through), ingress recipes in the docs.*
- [x] **P1 · M — Shared rate limiting and quotas.** Redis-backed token buckets, monthly/daily quotas per API key, and `429` bodies with `Retry-After` + remaining-quota headers. — *Done: `security.quotas` (daily and monthly operation quotas per tenant, key or address, memory or Redis counters), IETF `RateLimit`/`RateLimit-Policy` headers, `429 quota_exceeded` with `Retry-After` and details, `GET /api/v1/quota`, admin listing and reset.*
- [x] **P1 · S — Graceful drain.** `SIGTERM` already stops accepting; add `POST /api/v1/admin/drain`, a readiness flip with a grace period, and session hand-off time so rolling deploys do not kill in-flight sessions. — *Done: `POST`/`GET`/`DELETE /api/v1/admin/drain`, `/readyz` 503 with `checks.drain`, `503 draining` for new sessions and jobs, `server.drainDelay` and `server.sessionHandoff` on `SIGTERM`, `surfmonkey_draining`.*
- [x] **P1 · S — Memory and disk guards.** Refuse new work when the download/profile directory or `/dev/shm` is above a threshold, watch browser RSS, and surface both as `readyz` reasons and metrics. — *Done: `limits.guards` (free disk on the download, data and browser directories plus configured paths, `/dev/shm`, browser RSS), `503 insufficient_resources`, paused job workers, `checks.resources`, `GET /api/v1/admin/resources`, gauges.*
- [x] **P2 · M — Session snapshots.** Serialise a session (cookies, storage, open page URLs, emulation) on shutdown and restore it on start — best-effort persistence for long-lived automation. — *Done: `sessions.persistence` (opt-in; snapshot at shutdown and optionally on an interval, restore with the same ids and TTLs, pages reopened at their URL), `GET`/`POST /api/v1/admin/sessions/snapshot`.*
- [x] **P2 · M — Distributed job workers.** Several Surfmonkey nodes pulling from one shared queue (Redis Streams / NATS JetStream) with leases and heartbeats; the HTTP front door stays stateless. — *Done with Redis Streams: `jobs.queue.backend: redis` (consumer group per priority band, heartbeats by re-claiming, take-over after `jobs.queue.lease`, scheduled jobs in a sorted set, cross-node cancel over pub/sub, hand-back at shutdown, webhook replay, `jobs.workers: 0` front doors); NATS JetStream is not planned.*
- [x] **P2 · S — Chaos and soak tooling.** `make soak` (hours of mixed traffic with leak detection on goroutines, file descriptors and browser processes) and fault injection (kill a browser mid-request, slow DNS) as an opt-in test suite. — *Done: `internal/soak` (mixed traffic, samplers for goroutines, fds, browser processes, heap and RSS, leak thresholds, report), `make soak` (`-tags soak`, `SURFMONKEY_SOAK_DURATION`) and `make chaos` (`-tags chaos`: browser kills mid-request, hanging and reset upstreams, Redis outages, a randomised run); the first runs fixed timeouts reported as `502` and dead browsers reported as `499`/`500`.*
- [x] **P2 · S — Circuit breaker for pathological sites.** Track per-host failure/timeout rates and short-circuit for a cooling period, with an admin override. — *Done: `limits.breaker` (sliding window per host, open/half-open/closed, doubling cooldown, exempt hosts), `503 host_circuit_open` with `Retry-After`, `GET`/`DELETE /api/v1/admin/breaker[/{host}]`, `POST …/{host}/trip`, metrics.*
- [x] **P3 · M — Multi-tenancy.** Per-key defaults (viewport, timeouts, allowed hosts), per-key limits and isolated profile directories; the foundation for a hosted offering. — *Done except profile directories: `security.tenants` (named keys, request defaults, allowed hosts, rate, concurrency, session and quota limits, metadata), sessions and jobs scoped to their tenant, per-tenant download trees, `GET /api/v1/admin/tenants`, `surfmonkey_tenant_requests_total`. Isolation stays at the browser-context level; per-tenant profile directories are deferred.*

## 5. Security and hardening

- [x] **P0 · S — Sandbox fallback as an explicit choice for packaged installs.** `browser.sandboxFallback` defaults to `true`, so a misconfigured host silently runs without the Chromium sandbox (it is logged). Packages ship an AppArmor profile and a dedicated user, so set the default to `false` in the packaged configurations and keep `true` only for the container image and ad-hoc runs. — *Done: the Linux and macOS packaged configurations set `sandboxFallback: false`, the container image keeps `true` and explains why; `doctor` prints the sandbox state and warns when the fallback is armed or the process runs as root.*
- [x] **P1 · M — API key management.** Keys are a static list. Add named keys with scopes (`capture`, `sessions`, `admin`, `cdp`), expiry, rotation without restart (SIGHUP / admin endpoint), hashed storage in the config, and last-used tracking. — *Done: `security.keys` with scopes, expiry, allowed hosts, tenant and metadata, hashed secrets, `surfmonkey keys generate|hash`, the `/api/v1/admin/keys` lifecycle (create, update, disable, rotate with grace, revoke), last-used tracking, `SIGHUP` and `POST /api/v1/admin/reload`, `403 insufficient_scope`.*
- [x] **P1 · S — Short-lived tokens for browsers.** `security.allowQueryKey` exists for `EventSource`; replace it with signed, expiring URLs (`?token=`) minted by an authenticated call so long-lived keys never appear in URLs. — *Done: `POST /api/v1/auth/tokens` mints HMAC-signed, scope-, session- or path-bound tokens (`security.tokens`); keys in URLs are refused and `allowQueryKey` is deprecated.*
- [x] **P1 · S — mTLS and client certificates.** `server.tls.clientCAs` for the API, and per-session client certificates for sites that require them (`Network.setClientCertificate` is not in CDP; use `--ignore-certificate-errors-spki-list` + proxy or document the limitation). — *Done for the API: `server.tls.clientCAs`, `clientAuth`, `minVersion` and `security.clientCertificates` identities. Client certificates towards target sites stay unsupported by CDP; the forward-proxy workaround is documented.*
- [x] **P1 · S — Secrets from files and stores.** `SURFMONKEY_*_FILE` convention for keys and TLS material (Docker/Kubernetes secrets), and an `exec:` provider hook. — *Done: `SURFMONKEY_*_FILE` for every variable, `file:` and `exec:` providers on every secret field.*
- [x] **P1 · S — Audit log.** A separate, append-only log of authenticated actions (who, what, target URL, bytes) with the key name, distinct from request logs. — *Done: `logging.audit`, JSON lines rotated by size, actor, action, targets, ids, bytes and duration; admin events for key changes and reloads.*
- [x] **P1 · M — Egress controls beyond the URL policy.** Optional per-key allow-lists, max redirects, max response size per resource, and a "no credentials to third parties" mode that strips `credentials`/cookies on cross-origin navigations. — *Done: per-key `allowedHosts`, `limits.maxRedirects`, `limits.maxResourceBytes` and `security.egress.thirdPartyCredentials: false`, with `surfmonkey_egress_*` metrics. Streamed sub-resources without a length cannot be cut off individually (CDP has no handle on a body in flight); they are counted and logged.*
- [x] **P1 · S — Supply chain for releases.** Sigstore/cosign signatures and SLSA provenance attestations for binaries, installers and container images; SBOMs (CycloneDX via `syft`) attached to every release; `go.sum` verification in CI. — *Done: keyless signature on `SHA256SUMS`, SLSA provenance for every asset, CycloneDX SBOMs (module graph and per binary), signed and attested images, `go mod verify` plus a tidy check in CI, a verification page in the docs.*
- [x] **P2 · S — Chromium flag hardening profile.** A documented, tested `--disable-features` baseline for server use (no reporting, no field trials, no remote fonts outside the page, `--disable-background-networking`) switchable with `browser.hardened: true`. — *Done: `browser.hardened`, `surfmonkey browser flags`, reported by `doctor`, system info and capabilities, tested against the browser's command line. Web fonts are page content and stay on; `--disable-remote-fonts` is documented as the opt-in.*
- [x] **P2 · S — Seccomp profile for the container** and a non-root default `USER` check in `doctor`; publish a distroless-style variant (glibc, fonts, nothing else). — *Done: `packaging/docker/seccomp.json`, `doctor` warns when root, `Dockerfile.distroless` published as `-distroless` tags.*
- [x] **P2 · S — CSP and SRI for the `/docs` UI** served by the server, and `Permissions-Policy` headers in `security.secureHeaders`. — *Done: pinned bundle with SRI under a strict CSP (self-hosting through `docs.scriptUrl`), `Permissions-Policy` and `Cross-Origin-Opener-Policy` with the secure headers.*
- [x] **P2 · S — Request smuggling and limits review.** Header count/size limits, URL length (exists), multipart part limits for uploads, and slow-loris protection (`ReadHeaderTimeout` is set; verify body timeouts on streaming endpoints). — *Done: `server.maxHeaderBytes`, `server.maxHeaderCount`, `limits.maxUploadFiles` (uploads are JSON, not multipart), `server.streamWriteTimeout` on every streaming response; Go's server rejects ambiguous framing by itself, documented.*
- [x] **P2 · M — Evaluate sandboxing options.** `security.disableEvaluate` is all-or-nothing; add an allow-list of pre-registered scripts (`scripts/` directory with ids) usable when client JavaScript is disabled. — *Done: `security.scripts.dir`, `scriptId`/`injectScriptIds` across evaluate, waits, init scripts, emulation and steps, `GET /api/v1/scripts`, reload.*
- [ ] **P3 · M — Third-party security review** before 1.0 and a public threat model page (the docs have a security model; expand it into assets, trust boundaries and mitigations). — *Threat model page published (assets, trust boundaries, attackers, mitigations, residual risks); the independent review itself is still to be commissioned before 1.0.*

## 6. Observability

- [ ] **P1 · M — OpenTelemetry tracing.** Spans for request → slot wait → navigation → capture, `traceparent` propagation, OTLP exporter configured under `telemetry.*`; the biggest gap for debugging slow renders.
- [ ] **P1 · S — More metrics.** Go runtime and process collectors, browser RSS/CPU per instance, navigation duration histogram by `waitUntil`, bytes transferred per request, job queue latency, webhook delivery outcomes, URL-policy denials by reason, `/dev/shm` and download directory usage.
- [ ] **P1 · S — `/debug/pprof`** behind the admin key (or a `--pprof` flag bound to localhost) plus `surfmonkey profile` to capture CPU/heap profiles from a running server.
- [ ] **P2 · S — Slow-request and failure sampling.** Log the full request body (redacted) for requests over a threshold or failing with 5xx, at a sampled rate.
- [ ] **P2 · S — Grafana dashboard and alert rules** shipped in `packaging/observability/` and referenced from the docs.
- [ ] **P2 · S — Per-request timing breakdown** in response headers (`Server-Timing: slot;dur=…, nav;dur=…, capture;dur=…`) in addition to the existing `X-Surfmonkey-*` headers.
- [ ] **P3 · S — Structured error catalogue export** (`/api/v1/reference/error-codes` exists) with runbook links per code.

## 7. Configuration and operations

- [ ] **P1 · S — Hot reload.** `SIGHUP` / `POST /admin/reload` for keys, URL policy, limits and logging level without dropping sessions (the systemd unit lost its `ExecReload` because nothing implemented it). — *Partly: keys and registered scripts reload on `SIGHUP` and `POST /api/v1/admin/reload`; the URL policy, limits and the log level still need a restart.*
- [ ] **P1 · S — Config JSON Schema.** Generate a schema from the config struct (the reflection is already there for the reference) and publish it for editor validation (`# yaml-language-server: $schema=`).
- [ ] **P1 · S — Admin CLI against a running server.** `surfmonkey sessions list|kill`, `surfmonkey jobs list|cancel`, `surfmonkey keys …` talking to the admin API, so operators do not hand-craft curl calls.
- [ ] **P2 · S — `surfmonkey doctor` growth.** Check `/dev/shm` size, user namespaces, AppArmor status, fonts available (CJK/emoji), time sync, open-file limits, and print the exact fix for each.
- [ ] **P2 · S — Shell completions and man pages for every subcommand** (one man page exists for the Linux package); generate from a single command table.
- [ ] **P2 · S — Profiles in configuration.** `--profile production|development` presets (localhost allowed, debug logging, no auth) replacing today's documented environment-variable combinations.
- [ ] **P2 · S — Upgrade helper.** `surfmonkey upgrade --check` reads the GitHub releases feed (`feed.xml` exists) and prints the installed vs latest version and embedded browser.
- [ ] **P3 · S — Windows event log and macOS unified log sinks** for `logging.format: native`.

## 8. Embedded browser and distribution

- [ ] **P1 · S — Pre-warm and verify at package install time on all platforms.** Linux already unpacks in post-install; add the fontconfig warm-up (§1), the macOS `postinstall` verification output in the installer log, and an MSI custom action that runs `browser verify`.
- [ ] **P1 · M — Reproducible, signed browser bundles.** Build `bundle.tar.zst` deterministically (sorted entries, fixed mtimes — already done; verify with a CI job that rebuilds and compares hashes) and publish the per-platform archive hashes in release notes.
- [ ] **P1 · S — Helm chart** (`charts/surfmonkey`) with values for image, resources, slots, keys, HPA on `surfmonkey_browser_slots_in_use`, PodSecurity settings, and chart tests; the Kubernetes page currently says "no official chart yet".
- [ ] **P1 · S — Package repositories and manifests.** APT/YUM repositories (signed), Homebrew tap automation (the formula is a template), Scoop and winget manifests, an AUR package, a Nix flake, Snap/Flatpak evaluation.
- [ ] **P2 · S — Slim images.** `surfmonkey:slim` (system browser expected) and `surfmonkey:distroless`; `ghcr.io` tags per browser version (`158.0`), and image signing (§5).
- [ ] **P2 · S — musl/Alpine story.** The headless shell needs glibc; document `gcompat`/`glibc` on Alpine or provide a system-browser slim image for Alpine users.
- [ ] **P2 · S — Browser update workflow hardening.** The weekly PR bumps the lock file; add automatic integration-test runs on the PR, a changelog line with the Chromium release notes link, and a `--channel beta` dry run that reports upcoming breakages early.
- [ ] **P2 · S — Air-gapped build documentation and `tools/bundle fetch --from-dir`** for mirrors that cannot reach `storage.googleapis.com`.
- [ ] **P3 · M — FreeBSD/OpenBSD slim builds in CI** (no Chrome for Testing, system browser only).
- [ ] **P3 · S — Terraform / Pulumi examples and cloud images** (AMI, Cloud Run, Fly.io, Railway templates).

## 9. Client SDKs and developer experience

- [ ] **P1 · M — Official SDKs generated from the OpenAPI document** for TypeScript, Python and Go, published to npm/PyPI/`pkg.go.dev` on every release with typed step builders and SSE helpers; today the FAQ points users at `openapi-generator`.
- [ ] **P1 · S — Postman/Insomnia collection and a Bruno workspace** exported from `/openapi.json` in CI.
- [ ] **P1 · S — Cookbook.** Recipes for the twenty most common tasks (login + capture, infinite scroll scrape, invoice PDF from a template, visual regression in CI, recording a flow, monitoring a page for changes) as runnable scripts in `examples/` with CI smoke tests.
- [ ] **P2 · S — Interactive playground.** A "try it" panel on each endpoint page of the docs that talks to a demo server or to the user's own `localhost:9876` (CORS allows it), with request builders for devices and steps.
- [ ] **P2 · S — GitHub Action** (`newfoundcodes/surfmonkey-action`) that starts the server with the embedded browser and runs a visual-regression or PDF job inside a workflow.
- [ ] **P2 · S — MCP server.** Expose screenshot/extract/automate as Model Context Protocol tools so agents can drive a browser through Surfmonkey.
- [ ] **P2 · S — Dev container, pre-commit hooks and VS Code tasks** for contributors; `make setup` that installs golangci-lint, nfpm and the docs toolchain.
- [ ] **P2 · S — CLI parity with the API.** `surfmonkey extract|content|har …` siblings of `shot`/`pdf` for scripting without a server, sharing the one-shot request types.
- [ ] **P3 · S — Browser extension / bookmarklet** that builds an `/extract` request from selected elements on a page.

## 10. Testing and quality

- [ ] **P1 · M — Contract tests against the OpenAPI document** (Schemathesis or a Go equivalent) in CI, so every response matches its declared schema and every documented status code is reachable.
- [ ] **P1 · S — Coverage gate.** Upload coverage on every PR, fail below a threshold, and track the browser-dependent packages separately.
- [ ] **P1 · M — Visual regression of Surfmonkey's own output.** Golden screenshots/PDF text for a fixed set of local fixtures per browser version; run on the weekly browser-update PR to catch rendering changes.
- [ ] **P1 · S — Fuzz the remaining parsers.** HAR builder input, cookie import, device preset lookup, `hostRules`, template rendering (once added), and the markdown converter in the docs.
- [ ] **P2 · S — Property-based tests for the URL policy** (IP literal forms, IDNA, redirects to private ranges after DNS rebinding) with a resolver double.
- [ ] **P2 · S — Windows and macOS integration jobs that run the full suite** (installers are verified today; the Go suite runs with the embedded browser on Linux).
- [ ] **P2 · S — Load test harness** (`k6` or `vegeta` scripts) with published baseline numbers per release in the Performance tuning page.
- [ ] **P2 · S — Mutation testing** (`gremlins`) on the policy, limits and query-decoder packages where tests are cheap.
- [ ] **P2 · S — Documentation tests.** Execute every `curl` block in the docs against a server in CI (`docs:verify-examples`) so examples cannot rot.
- [ ] **P3 · S — Accessibility and Lighthouse checks of the docs site** (`axe`, Lighthouse CI budgets) on every docs build.

## 11. CI/CD and release engineering

- [ ] **P1 · S — Automated release notes and versioning.** `git-cliff` or release-please from the conventional commits, keeping `CHANGELOG.md` and GitHub release bodies in sync; semantic version bump rules documented in the release process.
- [ ] **P1 · S — Release gates.** The release workflow should require green CI, `openapi-check`, docs build, installer verification and the contract tests; publish checksums, signatures and SBOMs together.
- [ ] **P1 · S — Cache the browser archives in CI** (`actions/cache` keyed on the lock file hash) to cut minutes off every installer job.
- [ ] **P2 · S — Nightly canary of the `chrome` flavour** once it exists, and a matrix entry for the oldest supported glibc (Debian 11 / Ubuntu 20.04) to validate the compatibility claim.
- [ ] **P2 · S — Benchmark regression tracking** with `benchstat` against the previous run and a comment on PRs when a hot path regresses by more than 10 %.
- [ ] **P2 · S — Preview deployments for docs PRs** (Pages preview or Netlify) with the Surfmonkey-rendered screenshots attached to the PR.
- [ ] **P2 · S — Renovate/Dependabot grouping and auto-merge for patch updates**, plus Go toolchain bumps.
- [ ] **P3 · S — Reproducible build verification job** (build twice, compare hashes) once Go and the bundler are confirmed deterministic.

## 12. Documentation site

- [ ] **P1 · S — Versioned documentation** (`/v1/…`, `/latest/`) with a version switcher in the header once 1.0 ships.
- [ ] **P1 · S — Per-page Open Graph images** rendered by Surfmonkey itself at build time (dogfooding; one static `og.png` today).
- [ ] **P1 · S — "Compare" and migration pages**: Browserless, Playwright/Puppeteer servers, Gotenberg, urlbox/ScreenshotOne — what maps to what, with request translations.
- [ ] **P2 · S — Internationalisation** (Starlight i18n is wired; add at least one translation and the language switcher).
- [ ] **P2 · S — Architecture decision records** under `docs/adr/` (embedded browser, headless shell vs chrome, SSE vs WebSocket, in-memory jobs) linked from Concepts.
- [ ] **P2 · S — Glossary cross-linking and a "What's new" page** fed from the changelog with per-version highlights.
- [ ] **P2 · S — Keyboard shortcuts** (`/` focus search, `[`/`]` previous/next page, `t` toggle theme) and a "Copy link to heading" affordance in line with the reference sites.
- [ ] **P2 · S — Docs search analytics and feedback widget** ("Was this helpful?") stored without third-party scripts.
- [ ] **P3 · S — Print stylesheet and PDF export of the whole handbook** (generated by Surfmonkey's `/pdf`, naturally).

## 13. Performance

- [ ] **P1 · M — Page warm pool.** Keep N blank pages (or browser contexts) pre-created per browser so one-shot requests skip `Target.createBrowserContext` + `Target.createTarget` + emulation setup on the hot path; measure the saving per request and publish it.
- [ ] **P1 · S — Resource blocking presets.** `blockResourceTypes: ["image","font","media"]` exists; add named presets (`fast-text`, `no-trackers` with a bundled block list) and measure their effect in the docs.
- [ ] **P2 · S — Response streaming for large captures.** PDFs are read fully into memory (`readStream` drains the `IO.read` handle) before the response starts; pipe the DevTools stream straight to the HTTP response for PDF and MHTML, and bound memory with `limits.maxResponseBodyBytes`.
- [ ] **P2 · S — Zstd dictionary for the embedded archive** and parallel extraction to cut the first-start unpack from 0.7 s towards 0.3 s on slow disks.
- [ ] **P2 · S — Connection reuse for webhooks and `fetch`**, HTTP/2 to callbacks, and a shared `http.Transport` with sane limits.
- [ ] **P3 · M — Render cache.** Optional content-addressed cache of one-shot results keyed by the normalised request (URL, viewport, headers) with TTL, for read-heavy use cases that tolerate staleness.

## 14. Housekeeping and technical debt

- [ ] **P1 · S — Split `internal/api/handlers_pages.go` and `actions.go`** (the largest files) by domain (input, dom, network, emulation) to keep review manageable.
- [ ] **P1 · S — Error taxonomy pass.** Make sure every `CodeX` has one HTTP status, one retryable flag and one docs entry; add a test that the reference catalogue and the OpenAPI `x-surfmonkey-error-codes` extension agree.
- [ ] **P2 · S — Public Go module surface.** Decide whether `internal/browser` becomes a supported `pkg/` API for embedding Surfmonkey in other Go programs; today everything is internal by design.
- [ ] **P2 · S — Consolidate duplicated option structs** between one-shot requests, session creation and steps (navigation/emulation fields) behind shared embedded types with one validation path.
- [ ] **P2 · S — Replace hand-rolled cross-compilation (`scripts/build.sh`) with GoReleaser** or keep the script but generate the matrix from one source of truth shared with the workflows.
- [ ] **P2 · S — Docs generator refactor.** `scripts/generate-api-reference.mjs` is one 800-line file; split into endpoint, reference, project and asset modules with unit tests on the Markdown emitters.
- [ ] **P3 · S — Lint rule for exported docs on every JSON field** (`doc:` tags) so the OpenAPI description coverage stays at 100 %.

---

## Suggested milestones

| Milestone | Contents |
| --- | --- |
| **0.2** | §1 fixes, job persistence (SQLite) ✓, signed webhooks ✓, idempotency keys ✓, hot reload, compression and pagination ✓, OpenTelemetry, Helm chart, contract tests |
| **0.3** | Frame-scoped operations ✓, selector engines ✓, popups ✓, WebSocket frames ✓, storage state ✓, per-session proxy auth ✓, warm page pool, SDKs for TypeScript/Python/Go |
| **0.4** | WebSocket API and screencast ✓, full-Chrome flavour ✓, result storage backends ✓, shared rate limiting and quotas ✓, distributed jobs and session affinity ✓, API key management with scopes ✓, release signing and SBOMs ✓ |
| **1.0** | Versioned docs, security review (threat model ✓), stability guarantees for the API and the config schema, package repositories, LTS browser policy |
