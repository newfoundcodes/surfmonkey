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
| Context + page creation | 20–60 ms | Chromium responsiveness, emulation options (each is a protocol call) |
| Navigation and waiting | 300 ms – many seconds | The site, `waitUntil`, network throttling, blocked resources |
| Operation | 50–500 ms for screenshots, more for full-page and PDFs | Viewport/page size, format, `scale` |

Memory is Chromium's: 100–200 MB per process baseline, 50–400 MB per open page depending on the site.

## Server settings

| Setting | Effect |
| --- | --- |
| `security.maxConcurrentRequests` | More parallel work until CPU/memory saturate; too high increases latency for everyone |
| `browser.poolSize` | Spreads pages over processes; 2–4 on multi-core hosts |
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

On a 4 vCPU / 8 GB VM with Chromium 142, `poolSize: 2`, 10 slots, rendering `https://example.com`-class pages: ~25 screenshots/s at p95 ≈ 600 ms; heavy news sites with media blocked: ~6/s at p95 ≈ 2.5 s; A4 PDFs of 10-page documents: ~4/s. Your mileage varies with the sites; measure.
