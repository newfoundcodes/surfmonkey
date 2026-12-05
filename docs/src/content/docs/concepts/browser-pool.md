---
title: Browser pool
description: How Chromium processes are located, launched with hardened flags, supervised, restarted with backoff, grown and shrunk on demand, kept stocked with ready pages, recycled by age or memory and shared between sessions.
sidebar:
  order: 3
keywords: [browser pool, chromium process, launch flags, restart, recycle, supervision, elasticity, ready pages, warm pool, memory budget, host rules]
---

The engine (`internal/browser.Engine`) owns a pool of Chromium processes called **instances**: `browser.poolSize` of them always, and up to `browser.maxPoolSize` when demand requires it. Sessions are placed on the least loaded healthy instance; pages belong to sessions. The pool exists for isolation and resilience as much as for throughput — a crash in one process only affects the sessions on it.

## Start-up

```mermaid
flowchart LR
    A["ResolveExecutable<br/>embedded browser (unpacked on demand)<br/>or browser.path / system detection"] --> B["for i in poolSize: launch(i)"]
    B --> C["chromedp.NewExecAllocator<br/>flags + profile dir"]
    C --> D["chromedp.NewContext + first command<br/>(binds browser lifetime)"]
    D --> E["Browser.getVersion<br/>record product, protocol, V8"]
    E --> F["listen for Browser.downloadProgress"]
    F --> G["go watch(instance)"]
```

The executable comes from the [embedded browser](/concepts/embedded-browser/) unless `browser.path` or `browser.source: system` selects an installed one; `Engine.Runtime()` records the choice (`source`, executable, sandbox state) for `/api/v1/system/info`. `Engine.Start` fails fast when no instance comes up within `browser.startupTimeout` (45 s); the CLI reports that as a start-up error together with a hint for the common causes (missing shared libraries, sandbox restrictions) and the browser's stderr in the log when `logging.level` is `debug`.

On Linux the first launch doubles as a sandbox probe: when the process cannot set up Chromium's sandbox (running as root, user namespaces unavailable) and `browser.sandboxFallback` is on, the engine relaunches once with `--no-sandbox`, logs a warning and flags `sandboxFallback: true` in the runtime information. The same happens when a browser answers the start-up handshake and then exits within ten seconds, which is how builds that only discover the problem when they spawn their first helper process (Alpine's Chromium) fail; if the unsandboxed process dies just as fast, the configured setting is restored.

## Launch flags

Each process is started with chromedp's defaults plus:

| Flag | Why |
| --- | --- |
| `--headless` (unless `browser.headless: false`; the embedded browser is always headless) | No display needed |
| `--window-size=<defaultViewport>` | Initial window matches the default viewport |
| `--mute-audio`, `--autoplay-policy=no-user-gesture-required` | Media plays silently without blocking |
| `--no-default-browser-check`, `--disable-search-engine-choice-screen`, `--disable-component-update`, `--disable-domain-reliability`, `--no-pings`, `--disable-notifications` | No first-run UI, background traffic or prompts |
| `--font-render-hinting=none` | Consistent text rendering across machines (important for visual comparison) |
| `--hide-scrollbars=false` | Scrollbars stay unless a request hides them |
| `--no-sandbox` when `browser.noSandbox`, when running as root, or after the sandbox fallback | Chromium cannot sandbox as root or without user namespaces |
| `--disable-gpu` when `browser.disableGpu` (default) | Software rendering is the stable choice on servers |
| `--ignore-certificate-errors` when `browser.ignoreCertificateErrors` | Global TLS leniency (prefer per-request `ignoreHttpsErrors`) |
| `--user-agent`, `--lang`, `--accept-lang` | From `browser.userAgent` and `browser.language` |
| `--proxy-server`, `--proxy-bypass-list` | From `browser.proxy` and `browser.proxyBypass` |
| `--user-data-dir` | `browser.userDataDir` or a temporary directory per instance |
| `--host-resolver-rules` | From `browser.hostRules`: `MAP staging.example.com 10.0.0.5`, `MAP *.test 127.0.0.1:8080`, `EXCLUDE localhost` — pages resolve names without DNS changes, which is how a staging deployment is rendered under its production host name or a test harness is pointed at a local server |
| `browser.args` | Anything else you need, verbatim |

`browser.env` adds environment variables (for example `TZ`, or `CHROME_DEVEL_SANDBOX`).

## Health and supervision

Each instance has a `watch` goroutine blocked on the chromedp context. When the process exits — crash, OOM kill, manual kill — the context ends, the instance is marked unhealthy, every page on it is marked dead with the reason "browser process exited" (clients get `409 session_closed`), the restart counter increments, and a restart goroutine starts:

```mermaid
stateDiagram-v2
    [*] --> Launching
    Launching --> Healthy: first command ok
    Launching --> Backoff: timeout / exec error
    Healthy --> Dead: process exited
    Dead --> Backoff: pages marked dead
    Backoff --> Launching: sleep(backoff), backoff ×2 up to 1 min
    Healthy --> Recycling: pagesOpened ≥ recycleAfterPages and no open pages
    Recycling --> Launching: replacement started, old process closed
    Healthy --> [*]: engine stopped
```

The restart loop starts at `browser.restartBackoff` (2 s), doubles on each failed attempt up to one minute, and gives up only when the engine is shutting down. During the gap, requests that need a browser get `503 browser_unavailable` from `pick()` unless another instance is healthy; `/health` returns `503` when **no** instance is healthy and `/readyz` reflects the same.

`GET /api/v1/admin/browser` shows each instance with its version, health, pages opened and currently open; `POST /api/v1/admin/browser/restart` closes every session and replaces each process with a fresh one (the replacement is launched before the old process is terminated).

## Placement

`pick()` chooses the healthy instance with the fewest open pages that is not draining, subject to `browser.maxPagesPerBrowser` (64). A session stays on its instance for its lifetime; all of its pages share that process. Ephemeral sessions therefore spread evenly, while long-lived sessions can make an instance "heavier" — the admin endpoints make that visible.

## Elasticity

When every instance is at `maxPagesPerBrowser` and `browser.maxPoolSize` is larger than `poolSize`, `pick()` launches another process **on demand** instead of failing, up to `maxPoolSize`; launches are serialised so that a burst of requests does not overshoot. On-demand instances are **retired** again by the housekeeping loop once they have had no open page for `browser.idleRetireAfter` (5 min), so a nightly batch grows the pool and the quiet hours shrink it back to `poolSize`. `poolGrowths`/`poolShrinks` in `GET /api/v1/system/stats` count it happening, and `GET /api/v1/admin/browser` marks instances started on demand (`onDemand`), draining ones (`draining`) and their resident memory (`rssBytes`).

```mermaid
flowchart LR
    R["request needs a page"] --> P{"healthy instance<br/>below maxPagesPerBrowser?"}
    P -- yes --> U["use the least loaded"]
    P -- no --> G{"instances < maxPoolSize?"}
    G -- yes --> L["launch on demand<br/>(poolGrowths++)"] --> U
    G -- no --> E["429 limit_exceeded"]
    H["housekeeping, every 5 s"] --> I{"on-demand instance idle<br/>> idleRetireAfter?"}
    I -- yes --> S["stop it (poolShrinks++)"]
```

## Ready pages

A one-shot request runs in a throwaway browser context with one page in it, and it makes both before it can load its URL: a context, a tab, the protocol domains of the tab, the viewport and the default emulation. That is about 40 ms with the embedded browser. With `browser.warmPages` above zero each instance keeps that many blank pages ready, every one in a browser context of its own, and a request takes one instead.

```mermaid
flowchart LR
    M["maintainer<br/>one page at a time"] --> Q[("ready pages<br/>of the instance")]
    Q -- "taken by a request" --> R["the request's session<br/>(+ its emulation, dialog policy,<br/>host restriction, owner)"]
    R --> N["navigate, capture"] --> D["page closed,<br/>context disposed"]
    Q -. "empty" .-> C["context + page made<br/>on the spot, as without the pool"]
    Q -- "taken" --> M
```

What keeps it safe is that a ready page is used once. It is blank, in a context nobody has used, so it has no cookies, storage, history or permissions; the request that takes it brings it to the state it asked for, and the context is disposed with the session as any other is. Nothing is put back, so nothing carries over from one request to the next.

- **Who takes one.** The throwaway session of a one-shot request, which is also the one a batch item or a job makes. A request with its own `proxy` makes its context as before, because a proxy belongs to the context, and so does everything that is not a one-shot request: a session made with `POST /api/v1/sessions` has its options set before its first page exists and keeps that page for as long as the client wants it.
- **What the request applies.** The emulation of the request, the dialog policy, the restriction to hosts (the page gets the URL policy of the session before anything loads), the name and owner of the session, and for an owner the download directory under `tenants/`.
- **What it does not count against.** A ready page is not a session, so it is not listed and does not count against `sessions.max`; it is not an open page, so it does not count against `maxPagesPerBrowser`, `pagesOpened` or `recycleAfterPages` until a request takes it. Memory is its cost, see [Performance tuning](/operations/performance-tuning/#ready-pages).
- **When there is none.** After a burst, right after a start or while the browser is struggling, the request makes its own context and page as it does without the pool and the miss is counted. One page is made at a time, so the work after a burst is spread out and never competes with the requests for more than one page being made.
- **Life cycle.** The pool starts with its instance and ends with it. An instance that starts draining (for its age, its pages or its memory) lets go of its ready pages and makes no more, one that crashed or is retired or recycled disposes of them (its replacement has its own), and shutdown disposes of the rest. Instances started on demand beyond `poolSize` keep none, because they exist for a burst and are retired when it is over.
- **When it cannot make one.** The pool logs one warning for a run of failures and tries again after 250 ms, doubling up to 30 s; requests are not held up by it.

`surfmonkey_browser_warm_pages` is how many are ready now, and `surfmonkey_browser_warm_page_hits_total` and `surfmonkey_browser_warm_page_misses_total` count the requests that took one and the ones that found none. The same are `warmPages` in `GET /api/v1/admin/browser` and `warmPageHits` and `warmPageMisses` in `GET /api/v1/system/stats`.

## Draining and recycling

Chromium slowly accumulates memory, and some pages leak more than others. Three policies mark an instance as **draining** — it stops receiving new sessions and is replaced (or, when it was started on demand and the pool is above `poolSize`, simply stopped) as soon as its last page closes, so no request observes the swap:

| Setting | Drains an instance when | Default |
| --- | --- | --- |
| `browser.recycleAfterPages` | It has opened that many pages | off |
| `browser.recycleAfter` | It is older than this duration | off |
| `browser.maxRssMb` | Its process tree (browser, renderers, GPU process) uses more resident memory than this many MiB, measured from `/proc` every 5 s (Linux; a no-op elsewhere) | off |

The replacement is launched before the old process is terminated. Memory pressure and recycling are discussed under [Performance tuning](/operations/performance-tuning/); a sensible production baseline is `maxRssMb` at a third of the container's memory limit plus `recycleAfter: 6h`.

## Statistics

`Engine.Stats` counts pages opened, navigations, screenshots, PDFs, evaluations, errors, restarts, pool growths and shrinks and bytes captured. They feed `GET /api/v1/system/stats` and the `surfmonkey_browser_*` metrics.

## Shutdown

`Engine.Stop` closes every session (disposing contexts), cancels the instance contexts (which terminates the Chromium processes), removes temporary profile and download directories and waits for the watch goroutines. It is called from the server's `Shutdown` after the HTTP listener has drained in-flight requests, see [Resilience](/concepts/resilience/).
