---
title: Performance tuning
description: Where time and memory go, settings that change throughput and latency, request-level optimisations and a method for measuring.
sidebar:
  order: 3
keywords: [performance, tuning, latency, throughput, memory, chromium flags, blocking resources]
---

## Where time goes

A one-shot request spends time in four places; the `X-Surfmonkey-Duration` header and `meta.durationMs` versus `meta.navigation.durationMs` separate them:

| Stage | Typical | Driven by |
| --- | --- | --- |
| Slot wait | 0 under load; seconds when saturated | Concurrency vs slots |
| Context + page creation | 20–60 ms; under 1 ms from a [ready page](#ready-pages) | Chromium responsiveness, emulation options (each is a protocol call) |
| Navigation and waiting | 300 ms – many seconds | The site, `waitUntil`, network throttling, blocked resources |
| Operation | 50–500 ms for screenshots, more for full-page and PDFs | Viewport/page size, format, `scale` |

Memory is Chromium's: 100–200 MB per process baseline, 50–400 MB per open page depending on the site.

## Server settings

| Setting | Effect |
| --- | --- |
| `security.maxConcurrentRequests` | More parallel work until CPU/memory saturate; too high increases latency for everyone |
| `browser.poolSize` | Spreads pages over processes; 2–4 on multi-core hosts |
| `browser.warmPages` | Keeps blank pages ready so that a one-shot request skips its setup (about 40 ms with the embedded browser) for 12–35 MB per page; see [Ready pages](#ready-pages) |
| `browser.recycleAfterPages` | Keeps memory flat for long-running processes (500–2000) |
| `browser.blockedUrls` | Globally skip trackers, ads, media — often the single biggest win for scraping |
| `browser.defaultViewport` | Smaller viewports render faster; keep the size your consumers need |
| `browser.disableGpu` | Leave on for servers; off only with a working GPU stack |
| `browser.args: ["--disable-dev-shm-usage"]` | Avoids `/dev/shm` pressure in containers |
| `sessions.maxNetworkEntries`, `maxConsoleEntries` | Lower buffers reduce per-page memory on chatty sites |
| `server.requestTimeout`, `limits.maxOperationTimeout` | Shorter budgets free slots from hopeless pages sooner |
| `logging.level: warn` | Request logging at `info` costs a little under very high rates |

## Request-level optimisations

- **Block what you do not render**: `blockResourceTypes: ["Image","Media","Font"]` for text extraction; `blockUrls` for analytics/ads.
- **Pick the cheapest wait**: `domcontentloaded` for static HTML, `load` as default, `networkidle` only for SPAs; prefer `waitForSelector` over `waitForTimeout`.
- **Right-size captures**: viewport screenshots instead of full page; JPEG/WebP with `quality: 70–85` instead of PNG; `scale: 1` unless retina is required; `optimizeForSpeed: true` for previews.
- **Reuse state**: a session with `keepPage` avoids re-authentication and warm caches when rendering many pages of one site; `/render` with several `include` sections avoids loading the page several times.
- **Batch with care**: `/batch` with `concurrency` saves HTTP round trips, not browser time.
- **Jobs for long work**: free your client from waiting and let `jobs.workers` pace the load.
- **`disableCache: false`** (default) lets repeat renders of the same site reuse cached assets within a process.

## Ready pages

A one-shot request starts from a throwaway browser context with one page in it, and makes both before it can load its URL. With `browser.warmPages` above zero each browser process keeps that many blank pages ready, every one in a browser context of its own, and a request takes one instead. The page is used once and the context is thrown away with the request, so nothing carries over from one request to the next; [Browser pool](/concepts/browser-pool/#ready-pages) says which requests take one and what they bring along.

What it saves, measured with the embedded headless shell (Chrome/158.0.8127.36) on a machine with 2 vCPU and 7.8 GiB, as the median of three runs of 40 requests, each sent after the pool had made its next page:

| What is timed | Without | With `warmPages: 1` |
| --- | --- | --- |
| Making the context and the page | 41 ms | 0.1 ms |
| Making them and loading a small page from the same machine | 70 ms | 38 ms |
| `POST /api/v1/content` for that page, over HTTP | 89 ms | 69 ms |
| `POST /api/v1/screenshot` (JPEG, quality 70) of it | 121 ms | 102 ms |

The setup goes from about 40 ms to nothing, and a whole request gets about 20 ms shorter, not 40, on this machine. The page that takes the place of the one taken is made at once, and on this machine that slows the load of the request that is under way: the first load of the small page takes 38 ms with a replacement being made next to it and 27 ms when the replacement waits for the load to finish (`warm-held` in the benchmark), against 29 ms in a page that was just created. The replacement is about 40 ms of work whatever the page is, so a page that takes a second to load loses a small share of its time to it. A server that is already saturated gains nothing in throughput, because the same work is done earlier and not less of it. With a full Chromium the setup is longer (125–140 ms on the same machine), and so is what a ready page takes off a request.

A ready page is a renderer process and costs memory for as long as it waits: about 12 MB with the embedded headless shell and about 35 MB with a full Chromium, measured as the proportional memory of the browser's processes with 0, 1, 2 and 4 pages ready. They come on top of `maxPagesPerBrowser`, and `warmPages: 4` on a pool of two processes keeps eight of them.

When to turn it on:

- **For**: a server that answers one-shot requests that arrive with gaps between them and that people wait for, such as a screenshot or link-preview endpoint or a button that downloads a PDF. Set `warmPages` to how many of those typically arrive together; a request that finds none ready makes its own, so too little only means less saving.
- **Against**: batch work that keeps the server saturated, where the setup is a small part of a request that takes seconds; sessions, which keep their page; and memory-bound hosts, where 12–35 MB per page per process is better spent on open pages.
- **Check it works** with `surfmonkey_browser_warm_page_hits_total` against `surfmonkey_browser_warm_page_misses_total`: the share of hits is how many requests skipped their setup, and misses that stay high mean that requests arrive faster than the pool makes pages (about 40 ms each, one at a time) or in larger groups than `warmPages`.

To measure it on your own hardware, from a source checkout and with `SURFMONKEY_BROWSER_PATH` pointing at the browser you run in production:

```sh
go test ./internal/browser -run '^$' -bench OneShotSetup -benchtime 40x -count 3
go test ./internal/api -run '^$' -bench OneShotRequest -benchtime 40x -count 3
```

## Measuring

```sh
# latency distribution per operation, last 5 minutes
curl -s localhost:9876/metrics | grep surfmonkey_http_request_duration_seconds_bucket | grep 'operation="POST /api/v1/screenshot"'

# a quick load test with hey (https://github.com/rakyll/hey)
hey -z 60s -c 8 -m POST -T application/json -H "X-API-Key: $KEY" \
  -d '{"url":"https://example.com","format":"jpeg","quality":70}' http://localhost:9876/api/v1/screenshot

# watch slots and memory while it runs
watch -n1 'curl -s localhost:9876/api/v1/system/stats | jq .slots; ps -o rss,cmd -C chromium | sort -n | tail -3'
```

Increase `-c` until p95 latency rises faster than throughput; that is your slot ceiling for this host and page mix. Set `security.maxConcurrentRequests` slightly below it and `queueTimeout` to the latency your clients tolerate.

## Reference numbers

These are measured, not estimated. `make loadtest` ([`tools/loadtest`](https://github.com/newfoundcodes/surfmonkey/tree/main/tools/loadtest)) starts a default install of the server with the browser that is embedded in the binary, a fixture site on the same machine and [k6](https://k6.io), and runs one kind of work at a time for 30 seconds after a warm-up: a health check offered at 500 requests per second; then, for screenshots, PDFs, the content of a page and a session flow (create a session, open a page, evaluate a script, delete the session), four callers that each send the next request when the last one is answered; and last the mix of 60 % screenshots, 20 % PDFs and 20 % content with eight callers. Nothing is tuned (the pool and the slots are the defaults) and nothing leaves the machine. The load generator, the fixture site, the server and the browser share the CPUs of the machine, so every group of rows says which machine it was measured on, and a release is to be compared with the one before it on the same kind of machine and not with yours.

<!-- baselines:start -->

### Unreleased

Chrome/158.0.8127.36 (bundled), linux/amd64, 2 vCPU, 7.8 GiB; measured on 2026-11-26.

| Scenario | Throughput | p50 | p95 | p99 | Failed |
| --- | --- | --- | --- | --- | --- |
| `GET /health`, offered at 500 requests/s | 500/s | 0 ms | 0 ms | 1 ms | 0.0 % |
| `POST /api/v1/screenshot`, JPEG of the fixture article, 4 callers | 12.9/s | 310 ms | 374 ms | 400 ms | 0.0 % |
| `POST /api/v1/pdf`, A4 of the fixture article, 4 callers | 14.0/s | 282 ms | 350 ms | 388 ms | 0.0 % |
| `POST /api/v1/content`, HTML of the fixture product list, 4 callers | 14.8/s | 263 ms | 337 ms | 400 ms | 0.0 % |
| A session flow: create the session, open a page, evaluate, delete the session, 4 callers | 15.0/s | 265 ms | 327 ms | 351 ms | 0.0 % |
| Mixed: 60 % screenshots, 20 % PDFs, 20 % content, 8 callers | 13.9/s | 567 ms | 742 ms | 827 ms | 0.0 % |

Measured with k6 v1.4.0 (commit/a9f9e3b28a, go1.25.4, linux/amd64): baseline profile, each scenario on its own for 30 seconds after a warm-up, the server a default install (pool of 1), k6 on the same machine. Throughput counts what a row names (a flow for the session row), latency is of the request (of the flow for the session row).

<!-- baselines:end -->

A row is what that kind of work costs at that number of callers. Latency is that of one request (of the whole flow for the session row), so at four callers on a pool of one browser it includes the wait for the others. For the numbers of your own host, run `make loadtest` (it needs k6 and a Chromium; `CONCURRENCY=8 make loadtest` sends more callers, and `make loadtest PROFILE=smoke` only shows that the harness runs) or point `hey` at your server with your own pages, as above. The *Load test* workflow measures a release when its tag is pushed and opens a pull request that adds its table here.
