---
title: Architecture
description: The layers of Surfmonkey from the TCP listener down to the DevTools wire — packages, responsibilities, data flow and the invariants that hold the system together.
sidebar:
  order: 1
keywords: [architecture, design, internals, packages, chromedp, devtools protocol]
---

Surfmonkey is a single Go process. It owns one or more Chromium child processes and talks to them over the Chrome DevTools Protocol (CDP) through WebSocket connections managed by [chromedp](https://github.com/chromedp/chromedp). Everything else — HTTP, authentication, validation, the OpenAPI document, sessions, interception, jobs — is layered around that core.

## The big picture

```mermaid
flowchart TB
    subgraph client["Clients"]
        c1["curl / SDKs / services"]
    end
    subgraph http["HTTP layer — internal/api"]
        mw["Middleware<br/>request id · secure headers · CORS · body limit · panic recovery · access log"]
        rt["Route handler<br/>auth · rate limit · browser slot"]
        hd["Handlers<br/>bind & validate · policy check · call engine · render JSON/binary/SSE"]
        oa["OpenAPI generator<br/>reflection over Go types"]
        jq["Job queue — internal/jobs"]
        mw --> rt --> hd
        hd <--> jq
    end
    subgraph engine["Browser engine — internal/browser"]
        eg["Engine<br/>pool · health · restarts · stats"]
        inst["Instance<br/>one Chromium process"]
        sess["Session<br/>browser context · TTL · downloads"]
        page["Page<br/>tab · listener · buffers · interception · emulation"]
        js["Embedded JS helpers<br/>internal/browser/js"]
        eg --> inst --> sess --> page --> js
    end
    subgraph support["Support packages"]
        cfg["config"]
        pol["urlpolicy"]
        rl["ratelimit"]
        met["metrics"]
        dev["devices"]
        img["imagediff"]
    end
    c1 -->|HTTP/JSON| mw
    hd --> eg
    page <-->|CDP over WebSocket| chrome[("Chromium processes")]
    hd -.-> pol
    page -.-> pol
    rt -.-> rl
    mw -.-> met
    hd -.-> dev
    hd -.-> img
    cfg -.-> http
    cfg -.-> engine
```

## Packages

| Package | Responsibility |
| --- | --- |
| `cmd/surfmonkey` | CLI: `serve`, `version`, `openapi`, `reference`, `config`, `devices`, `doctor`, `browser`, `health`, `proxy`, `shot`, `pdf`, `extract`, `content`, `har`, `mcp`; Windows service wrapper; wiring, drain and graceful shutdown |
| `internal/api` | HTTP server, middleware (compression, ETags, idempotency, versioning headers), router with OpenAPI registration, request binding and query decoding, every handler, the automation step language and its JSON Schema, SSE, the session WebSocket, AsyncAPI, batch, job runners, response encodings, problem documents, metrics wiring |
| `internal/browser` | Engine with an elastic process pool, instances, sessions, pages and adopted popups; navigation, waits, capture, DOM, input, emulation, frames and selector engines, network and WebSocket capture, storage and storage state, interception and proxy authentication, coverage, heap, screencast, performance, raw CDP; error classification |
| `internal/browser/js` | JavaScript helpers evaluated inside pages (selector engine, extraction, forms, metadata, SEO, waits, scrolling, …) with a shared prelude |
| `internal/bundled` | The embedded Chromium build: pinned lock file, per platform `go:embed` stubs behind the `bundled` tag, checksum verification, atomic unpacking into a versioned directory, clean-up |
| `tools/bundle` | Build-time tool that downloads Chrome for Testing archives, verifies and repacks them into the embeddable format, and refreshes the lock file |
| `internal/openapi` | OpenAPI 3.1 types, ordered maps, reflection based schema generator, builder with tags/security/standard responses, JSON and YAML rendering |
| `internal/config` | Configuration model with defaults, YAML/JSON loading, environment and flag binding via reflection, validation, redaction, documentation output |
| `internal/urlpolicy` | SSRF protection: scheme and host rules, DNS resolution with private range detection and caching |
| `internal/jobs` | Priority queue with workers, scheduling and deadlines, retention, cancellation, signed webhook delivery; persistence through a `Store` interface (memory, SQLite, Redis) with recovery and webhook replay; a `Cluster` that shares the queue between nodes over Redis Streams; pluggable result stores (memory, directory, S3) |
| `internal/fairqueue` | Browser slots handed out round-robin between clients with an optional per-client cap |
| `internal/metrics` | Minimal Prometheus registry (counters, gauges, histograms, gauge functions) and text exposition |
| `internal/ratelimit` | Token buckets keyed by client with bounded memory, optionally shared through Redis |
| `internal/quota` | Daily and monthly operation counters per subject, in memory or in Redis, with the IETF rate-limit header model |
| `internal/breaker` | Per-host circuit breaker with a sliding window, doubling cooldowns and half-open probes |
| `internal/guards` | Samplers for free disk, `/dev/shm` and browser memory with thresholds that gate new work |
| `internal/proxy` | `surfmonkey proxy`: session and job ownership learning, probing, round-robin, refusal replay |
| `internal/redisx` | Redis clients built from configuration, shared by rate limits, quotas and the job cluster |
| `internal/soak` | Traffic generator, process samplers and leak report for the soak and chaos suites |
| `internal/pdfx` | PDF document information, metadata written as incremental updates, merging (pdfcpu) |
| `internal/htmltemplate` | Go `html/template` rendering of request HTML with a helper library and output bounds |
| `internal/outbound` | The connections the server opens by itself, for webhooks and for the header and footer templates of PDFs: one pool for plain and guarded targets, HTTP/2, the URL policy judged when a connection is made, counters |
| `internal/rendercache` | The store behind the render cache: answers kept with a TTL, bounded by entries, bytes and the size of one entry, evicted least recently used first, and one render for many requests for the same key |
| `internal/devices` | Device and network presets |
| `internal/imagediff` | Pixel comparison with anti-aliasing detection and diff rendering |
| `internal/version` | Build information injected with `-ldflags` |

Every package is under `internal/`, on purpose: the supported surface is the HTTP API, the command line and the configuration ([record 0006](/concepts/decisions/0006-internal-go-packages/)). Dependencies point downwards only: `api` imports `browser`, `browser` imports `bundled` for the embedded executable and `breaker` for the circuit breaker, and nothing imports `api`. The engine knows about the URL policy through a small interface so it can enforce it on redirects without depending on configuration types. State that must outlive the process — the job database, session snapshots — lives under `dataDir`; state that must be shared between nodes — rate-limit buckets, quota counters, the job queue — lives in Redis, and everything else stays in memory.

## Three request styles, one engine

```mermaid
flowchart LR
    A["One-shot<br/>POST /api/v1/screenshot"] --> E["ephemeral Session + Page<br/>created and disposed per request"]
    B["Stateful<br/>/api/v1/sessions/{id}/pages/{pid}/…"] --> F["long-lived Session + Pages<br/>idle TTL, explicit close"]
    C["Background<br/>POST /api/v1/jobs"] --> W["worker executes the<br/>one-shot handler in-process"]
    W --> E
    E --> G["browser.Engine"]
    F --> G
```

The one-shot handlers and the job workers share code: a job runner invokes the same handler with a synthetic request and captures its response. Batches do the same in a loop. Sessions use the same `Page` type as ephemeral requests; the only difference is who decides when to close it.

## Invariants

A few rules keep the system predictable. They show up again and again in the following pages:

1. **Every page operation goes through `Page.Do`.** It serialises operations per page with a mutex, refuses closed pages, touches the session TTL, derives a bounded context from the tab context and classifies errors. Nothing talks to a tab outside it.
2. **The tab's lifetime is tied to a long-lived context.** chromedp binds a target to the context of its first command, so pages attach with a context that lives as long as the page, never with a request context.
3. **Events are observed before they can happen.** A page's listener is registered before the first command, lifecycle events are enabled in `init`, and navigation waits are registered before the navigation is issued. Waits key on the loader id of the navigation so stale events are ignored.
4. **Interception is one pipeline with a fixed order**: local HTML fulfilment, URL policy on documents, one-shot document override, user rules, continue. Authentication challenges are answered from the page's credentials.
5. **Bounded everything.** Buffers are ring buffers, slots are a semaphore, timeouts are capped by configuration, queue depth and subscribers are limited, DNS results are cached with a short TTL and the cache has a maximum size.
6. **Errors are classified once.** Browser and protocol failures become `*browser.Error` values with a code; the HTTP layer maps codes to statuses and problem documents, and jobs and batches reuse the same mapping.
7. **The OpenAPI document is derived, never written by hand.** Handlers register their types; the generator produces schemas; tests and CI check that the committed copy matches.

## Design decisions

Six decisions shape how the pieces above fit together. Each has a short record that says what the situation was, what was decided, what else could have been done and what it costs:

- [0001. Embed Chromium in the release binary](/concepts/decisions/0001-embedded-browser/) — why a release carries the browser it runs and nothing is downloaded at run time.
- [0002. Embed the headless shell by default and offer full Chrome as a flavour](/concepts/decisions/0002-headless-shell-by-default/) — which Chromium build goes in, and what the other one is for.
- [0003. Stream events over SSE and keep the WebSocket for interactive control](/concepts/decisions/0003-sse-and-websocket/) — one-way streams over plain HTTP, and a socket for clients that act many times a second.
- [0004. Run jobs in the server, with SQLite behind them and Redis only for clusters](/concepts/decisions/0004-in-memory-jobs/) — where the queue lives, what survives a restart and when a service of its own is needed.
- [0005. Keep the documentation of each release beside the development documentation](/concepts/decisions/0005-versioned-documentation/) — what the root of the site is, how a release gets its pages and why the list reads `versions.json` when a page is opened.
- [0006. Keep every Go package internal and let programs embed Surfmonkey through its HTTP API](/concepts/decisions/0006-internal-go-packages/) — why the packages above are not an API for other Go programs, what is, and what would change that.

The [architecture decision records](/concepts/decisions/) page lists them all and says how a new one is written and how one that no longer holds is replaced.

## Reading order

- [Request lifecycle](/concepts/request-lifecycle/) — what happens between `accept()` and the last byte of a one-shot response.
- [Browser pool](/concepts/browser-pool/) — launching, supervising, restarting and recycling Chromium.
- [Sessions and pages](/concepts/sessions-and-pages/) — contexts, tabs, the event listener, buffers and TTLs.
- [Navigation and waiting](/concepts/navigation/) — lifecycle events, loader ids and the wait machinery.
- [Interception](/concepts/interception/) — the `Fetch` domain pipeline that powers rules, overrides, HTML rendering, auth and the URL policy.
- [JavaScript bridge](/concepts/javascript-bridge/) — the embedded helper library and how client scripts are evaluated.
- [Security model](/concepts/security-model/) — threat model, URL policy, isolation, limits.
- [Concurrency and limits](/concepts/concurrency-and-limits/) — slots, timeouts, backpressure.
- [Resilience](/concepts/resilience/) — crashes, restarts, reaping, shutdown.
- [OpenAPI generation](/concepts/openapi-generation/) — reflection, tags and extensions.
