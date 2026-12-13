---
title: FAQ
description: Short answers to common questions about Surfmonkey's scope, behaviour, limits and comparison with other tools.
sidebar:
  order: 4
keywords: [faq, questions, comparison, puppeteer, playwright, browserless]
---

## Is Surfmonkey a replacement for Puppeteer or Playwright?

For many tasks, yes: rendering, capturing, scraping, emulation and scripted flows are covered by HTTP calls from any language. Puppeteer and Playwright remain better when you need to write intricate, highly dynamic automation in JavaScript/Python with full access to every browser API in-process. Surfmonkey's raw CDP endpoint closes much of the gap for one-off needs.

A Playwright or Puppeteer client cannot attach to Surfmonkey, though: a script is rewritten as a request, as a list of steps or as a session. [From a Playwright or Puppeteer server](/migrating/playwright-puppeteer/) maps each call to its step.

## Can I move over from Browserless, Gotenberg, urlbox or ScreenshotOne?

Yes, and [Migrating](/migrating/) is for that. There is a page for each product with its request next to the Surfmonkey request that does the same job, a table that maps every option to a field (held to the OpenAPI document by a test), the defaults and units that differ, and a plain list of what has no counterpart, such as Office documents, PDF/A and CAPTCHA solving.

## Do I need to install Chrome?

No. Release binaries, installers and the container image embed Chrome for Testing's `chrome-headless-shell`, which is unpacked from the executable on first start and verified against a pinned checksum. On Linux the host only needs Chromium's shared libraries and fonts (the packages declare them). See [Embedded browser](/concepts/embedded-browser/). Only a *slim* build (`go install …@latest`, `make build-slim`) relies on an installed browser.

## Which browsers work?

The embedded one, or any Chromium based browser that speaks DevTools Protocol 1.3 through `browser.path`: Chromium, Google Chrome (stable/beta/dev/canary), Brave, Microsoft Edge, Thorium, Vivaldi and `chromedp/headless-shell`. Firefox and WebKit are not supported.

## How big is the binary, and why?

About 120 MB: roughly 20 MB of Go and 100 MB of zstd compressed Chromium. Unpacked, the browser takes around 300 MB on disk, once per version. A slim build without the browser is about 20 MB.

## Does it run on ARM?

Yes: Linux arm64 (`.deb`/`.rpm`, container image) and Apple Silicon (`.pkg`) with native embedded browsers, and Windows on ARM (`.msi`) where the embedded x64 browser runs through Windows' emulation layer because Chrome for Testing publishes no native arm64 headless shell.

## Can I render pages that need a login?

Yes — pass `cookies`, `headers` (bearer tokens) or `credentials` (HTTP auth) on a one-shot request, run a login flow with `actions`/`automate`, or keep a session logged in and reuse it with `sessionId`.

## Can it render localhost or internal URLs?

By default no (SSRF protection). Run with `--profile development` (which sets `security.urlPolicy.allowLocalhost: true`) for local development, or add internal hosts to `allowedHosts` with `blockPrivateNetworks: false` on an isolated deployment — read the [security model](/concepts/security-model/) first.

## Why does my request return 502 `navigation_failed`?

The browser could not load the page: DNS, TLS, connection refused, or a redirect/frame blocked by the URL policy (`net::ERR_BLOCKED_BY_CLIENT`). The `details` contain Chromium's error text. 4xx/5xx responses from the site are *not* failures unless `failOnHttpError: true`.

## How do I get a screenshot and the HTML in one request?

`POST /api/v1/render` with `include: ["screenshot","html"]` loads the page once and returns both.

## Are results cached?

Not unless you turn it on. By default every request renders fresh (Chromium's HTTP cache may serve assets within a process unless `disableCache: true`). With `cache.enabled: true` the server keeps the answer to a plain one-shot request, such as a screenshot or the text of a page, for `cache.ttl` (five minutes by default) and gives it to the next request that is the same without opening the page again; a response says `Surfmonkey-Cache: hit` and how old it is in `Age`, and a client can ask for a fresh one with `Cache-Control: no-cache`. Requests that use a session, run steps or send a body to the page are never kept. See [Render cache](/configuration/cache/).

## Is there persistence across restarts?

Some, where it matters for operations. Job records, queue order and webhook deliveries survive through an embedded SQLite database (on by default), binary results survive in the `dir` and `s3` result stores, and sessions can be snapshotted at shutdown and restored with their ids when `sessions.persistence` is on. What is inside a page (scroll, typed input, JavaScript state) is never persisted, and Surfmonkey is still not a system of record. See [What survives a restart](/concepts/resilience/#what-survives-a-restart).

## Can I run more than one instance?

Yes. One-shot requests balance freely; sessions and (with the default queue) jobs live on the node that created them, which every response names in `Surfmonkey-Node`. Use cookie or path affinity on your balancer, or `surfmonkey proxy`, which routes sessions and jobs by id; share rate limits, quotas and the job queue through Redis when several nodes should act as one. See [Scaling](/deployment/scaling/).

## A site keeps failing and now every request to it returns 503 `host_circuit_open` — why?

The per-host circuit breaker opened after most navigations to that host failed within a minute; it reopens after a cooldown or at once with `DELETE /api/v1/admin/breaker/{host}`. See [Guards and circuit breaker](/operations/guards-and-breaker/).

## How many requests per second can it do?

It depends on the pages. Simple pages: tens per second on a 4-core host; heavy sites: a few per second. See [Performance tuning](/operations/performance-tuning/) for a measuring method.

## Can I run it on a machine without a display?

Yes, it is headless by default. On Linux no X server or Xvfb is needed.

## Does it support HTTP/2, WebSockets, service workers, WebGL?

Whatever Chromium supports works inside pages: HTTP/2 and HTTP/3, WebSockets, service workers, WebGL via software rendering (`disableGpu`). The API itself is HTTP/1.1 (and HTTP/2 when TLS is enabled on the server).

## How are client-supplied scripts sandboxed?

They run inside the page like any page script — no server access. `security.disableEvaluate` turns them off entirely.

## Can I import Surfmonkey's Go packages in my own program?

No: every package is under `internal/`, which Go keeps other modules from importing, and the Go packages are not part of what Surfmonkey promises to keep working. A Go program uses it as any other does: it runs the server beside it (or as a child process) and calls the API, with [a few lines of `net/http`](/api/clients/#go) or a client generated from the OpenAPI document. The reasons, the alternatives and what would change the answer are in [record 0006](/concepts/decisions/0006-internal-go-packages/).

## Can I generate a client library?

Yes, from `/openapi.json`; see [OpenAPI document](/api/openapi/).

## How do I report a bug or a security issue?

Bugs: GitHub issues with the template. Security: privately, see the [security policy](/project/security/).

## What does the name mean?

A monkey that surfs. It was free, it was short, and it makes the logs friendlier.
