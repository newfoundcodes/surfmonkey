---
title: Performance tuning
description: Where time and memory go, settings that change throughput and latency, request-level optimisations, ready pages, blocking, large documents, connections, the render cache and a method for measuring.
sidebar:
  order: 3
keywords: [performance, tuning, latency, throughput, memory, chromium flags, blocking resources, render cache, cache hit]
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
| `cache.enabled`, `cache.ttl` | Keeps the answer to a one-shot request and gives it to the next request that is the same: a hit opens no page and takes no slot (about 0.3 to 1 ms where a render takes 180 to 240 ms); no answer is older than `ttl`. Off by default; see [Answers that are kept](#answers-that-are-kept) |
| `browser.recycleAfterPages` | Keeps memory flat for long-running processes (500–2000) |
| `browser.blockedUrls` | Globally skip trackers, ads, media — often the single biggest win for scraping |
| `limits.maxResponseBodyBytes` | Bounds the PDFs that have to be held in memory (base64, JSON, metadata, info); PDFs sent as bytes are not held, see [Large documents](#large-documents) |
| `browser.defaultViewport` | Smaller viewports render faster; keep the size your consumers need |
| `browser.disableGpu` | Leave on for servers; off only with a working GPU stack |
| `browser.args: ["--disable-dev-shm-usage"]` | Avoids `/dev/shm` pressure in containers |
| `sessions.maxNetworkEntries`, `maxConsoleEntries` | Lower buffers reduce per-page memory on chatty sites |
| `server.requestTimeout`, `limits.maxOperationTimeout` | Shorter budgets free slots from hopeless pages sooner |
| `logging.level: warn` | Request logging at `info` costs a little under very high rates |

## Request-level optimisations

- **Block what you do not render**: `blockPresets: ["fast-text"]` for text extraction (images, media and fonts), `["no-trackers"]` for pages that wait for advertising and analytics hosts, and `blockUrls` for what neither covers; [Blocking what a page does not need](#blocking-what-a-page-does-not-need) has the numbers.
- **Do not open a page twice**: when many requests ask for the same few pages and a copy that is a few minutes old will do, [`cache.enabled`](/configuration/cache/) gives the answer that was made for the first one to the others; a client that needs a fresh one sends `Cache-Control: no-cache`.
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

## Blocking what a page does not need

Two presets of `blockPresets` stop requests that most captures have no use for: `fast-text` the images, media and fonts, and `no-trackers` the hosts of advertising, analytics, tag manager and tracking services ([Block presets](/guides/network-interception/#block-presets) says what is on the list). The browser refuses a blocked request itself, so it costs the page no connection and no wait for an answer, and costs the network nothing.

What they save depends on the page, and the third parties of a real site are not on the machine of the browser, so these are numbers for two pages made for the purpose, not a promise. "ads" is an article with a style sheet, a script, two fonts and twelve pictures of its own and nineteen requests to tracking hosts, each of which takes 80 ms to answer, as a host that is not next to the browser would; "plain" makes 150 requests, all of them to its own host. Each load is into a new session, until the load event, with the embedded headless shell (Chrome/158.0.8127.36) on a machine with 2 vCPU and 7.8 GiB. Load times are medians of three runs of 25 loads, and the requests and the data are what reached the server:

| Page | Presets | Load | Requests to the site | Requests to trackers | Data served |
| --- | --- | --- | --- | --- | --- |
| ads | none | 256 ms | 17 | 19 | 683 kB |
| ads | `fast-text` | 238 ms | 3 | 13 | 522 kB |
| ads | `no-trackers` | 74 ms | 17 | 0 | 162 kB |
| ads | both | 63 ms | 3 | 0 | 2 kB |
| plain | none | 328 ms | 151 | 0 | 1311 kB |
| plain | `fast-text` | 150 ms | 11 | 0 | 7 kB |
| plain | `no-trackers` | 346 ms | 151 | 0 | 1311 kB |
| plain | both | 182 ms | 11 | 0 | 7 kB |

What to take from them:

- **`no-trackers` pays when a page waits for third parties.** The article waits for its trackers twice, once for the scripts in its head and once for what the body asks for, and each wait is the answer time of the slowest of them. Without them it loads in about a third of the time (74 to 91 ms in the three runs, against 255). The tracker scripts here do nothing; the ones of a real site also run, and ask for more, so the real saving is larger than the fetching that is measured here.
- **`fast-text` pays when a page is heavy, and it does not help a page whose slowest part is a tracker.** The article barely changes (256 to 238 ms), because what it waits for are the trackers. "plain", whose weight is its pictures, loads in under half the time and serves 7 kB instead of 1.3 MB. For the text of a page that is what you want; for a screenshot it is not, because the page then has no pictures.
- **The list is not free when it has nothing to stop.** The browser compares every request with every pattern, and `no-trackers` brings 930 of them. That costs about 0.2 µs for a pattern and a request, 0.1 to 0.2 ms for a request: on "plain" 19 ms more in 328 ms, and 32 ms more in the 150 ms that it takes with `fast-text`, which leaves the browser nothing else to wait for. Patterns that match nothing cost the same in proportion to their number (100 of them 1 ms, 900 of them 30 ms), so the list is kept to what advertises, measures and watches, and a long `blockUrls` is not free either. Name `no-trackers` for the pages that have trackers, not for every request of a server whose pages are all your own.

The machine is shared and its speed drifts by up to a fifth over minutes: the article loaded in 74 to 91 ms with `no-trackers` in the three runs, and the sequential runs of "plain" disagreed about what the list costs, which is why that is measured by a benchmark that loads the variants in turn, in a different order every round. To measure it on your own hardware, from a source checkout and with `SURFMONKEY_BROWSER_PATH` pointing at the browser you run in production:

```sh
go test ./internal/browser -run '^$' -bench BlockPresets -benchtime 25x -count 3
go test ./internal/browser -run '^$' -bench BlockPatternCost -benchtime 25x -count 3
```

## Large documents

A PDF can be tens of megabytes, and what the server holds while it prints one need not be its size. The browser prints into a stream and Surfmonkey reads it in pieces of 512 KiB; a PDF that goes out as its bytes, which is what you get unless you ask for base64, JSON, `metadata` or `info`, is sent as it is read, and the server holds a piece of it. Before, the browser answered the print command with the whole document in one message, in base64, and the server decoded it and held it to send it: four to five times the size of the document, whatever was done with it. [Large documents](/configuration/limits/#large-documents) says which requests are which and what the limit does to them.

The table is a document of 62 MB, forty pictures of random pixels, which a document cannot make smaller, printed from a page that was open, with the embedded headless shell (Chrome/158.0.8127.36) on a machine with 2 vCPU and 7.8 GiB. "Heap" is the most that the Go heap of the server held above what it held before the print, sampled every 2 ms. It counts what the collector had not taken back yet, which is what the process takes from the machine, and it is shown at the default setting of the collector and with `GOGC=25`, which is how a deployment that is short of memory runs. The browser's own memory is another process and does not change. Two sets of three runs of three prints; the time is the lowest and the highest of the six:

| How the document is asked for | Time | Heap | Heap with `GOGC=25` |
| --- | --- | --- | --- |
| Before: in one message, held to be sent | 2.7 to 3.3 s | 313 MB | 250 MB |
| Held in memory: base64, JSON, `metadata`, `info` | 2.6 to 3.2 s | 235 to 349 MB | 160 to 166 MB |
| As its bytes, sent as it is read | 2.5 to 3.0 s | 141 to 145 MB | 37 to 40 MB |

What to take from it:

- **The bytes of a PDF cost the server less than half of what they did** at the default setting of the collector, and about a sixth with `GOGC=25`. Memory does not grow with the document any more: what is left at the default setting is the garbage of the pieces and the heap that the rest of the process holds, which the collector takes back when it needs it.
- **The time is the browser's.** In one run, printing the 62 MB took the browser about 1.7 s and reading them from the stream about 0.9 s, whether the pieces were sent or held. A client that reads slower than the browser prints makes the request slower, as it did before, and has `server.streamWriteTimeout` for each piece.
- **A document that is held is not much better than before**, which is why it has a limit (`limits.maxResponseBodyBytes`, 16 MiB) and the bytes do not. It is held once, grown by appending the pieces, which took 2.6 times its size here with `GOGC=25`; base64 or JSON output then makes a copy of it as text, a third larger.
- **A small document costs a little more.** The browser used to send a document of 15 kB in the answer to the print command. It is now read, then read again, because the browser says that a stream has ended by sending nothing, and then closed: three round trips to the browser, 0.6 to 0.9 ms (2.7 to 3.1 ms before, 3.3 to 3.7 ms after, on this machine), which is under one per cent of a request that loads a page.

The machine is shared and its speed drifts by up to a fifth over minutes, as above. The heap does not: the runs of each row agree to within a few megabytes, but for the "held" row at the default setting, whose peak depends on when the collector runs against the growing buffer. To measure it on your own hardware, from a source checkout and with `SURFMONKEY_BROWSER_PATH` pointing at the browser you run in production:

```sh
go test ./internal/browser -run '^$' -bench LargePDF -benchtime 3x -count 3
GOGC=25 go test ./internal/browser -run '^$' -bench LargePDF -benchtime 3x -count 3
go test ./internal/browser -run '^$' -bench SmallPDF -benchtime 300x -count 3
```

## Connections for webhooks and templates

The server opens connections of its own for two things: the webhooks that report a job, and the header and footer templates that a PDF fetches from a URL (`headerTemplateUrl`, `footerTemplateUrl`). The browser's connections are its own and are not part of this. Both were wasteful. A template fetch built a transport, used it once and closed it, so each template paid for a connection and its handshake. A webhook delivery closed the answer of the receiver without reading it, and a connection that is closed with its answer unread is closed with it: a receiver that answers with a body, which most do, cost a new connection for every delivery.

Both go through one pool now. A connection stays for the next request; an answer is read, up to 64 KiB, so that it can; an HTTPS receiver that speaks HTTP/2 is spoken to in it and many deliveries ride one connection. The limits are set and are not options:

| What | Limit |
| --- | --- |
| Idle connections kept | 64 in all, 16 for one host (the standard library keeps two) |
| How long an idle connection is kept | 45 seconds, less than the 60 after which load balancers close theirs, so the server is the one that closes it and never sends on a connection that the other side has just closed |
| Opening a connection, and the TLS handshake after it | 10 seconds each |
| The headers of an answer | 256 KiB |
| A silent HTTP/2 connection | asked whether it is still there after 30 seconds, and dropped when it does not answer within 15, so a connection that a firewall forgot does not hold its requests until their own timeout |

The pool does not take away what the URL policy decides: see [Where the policy runs](/concepts/security-model/#url-policy). The address of every connection that is opened for a template, or for a webhook when `jobs.allowedCallbacks` is empty, is judged when the connection is made, a connection is only used again if it was judged, and a reload that changes `security.urlPolicy` ends the ones that were judged under the old rules. A request that goes through the proxy of the environment (`HTTPS_PROXY`) is sent as it was before, since the proxy resolves the names.

What a delivery costs, on the loopback of a machine with 2 vCPU and 7.8 GiB (Go 1.26): a POST of 2 KiB that the receiver answers with 17 bytes. "Kept" reads the answer and keeps the connection, which is what the pool does. "Dropped" closes the answer unread, which is what the webhooks did. Three runs of 1,500 requests, lowest and highest:

| Receiver | Kept | Dropped | Connections opened per request, dropped |
| --- | --- | --- | --- |
| HTTP | 32 to 34 µs | 101 to 105 µs | 1 |
| HTTPS, HTTP/1.1 | 40 to 44 µs | 2.03 to 2.05 ms | 1 |
| HTTPS, HTTP/2 | 62 to 64 µs | 56 to 61 µs | 0.0007 |

What to take from it:

- **A new TLS connection cost 2 ms here, 50 times a request on a kept one.** Both ends run on this machine, so that is the CPU of the handshake on both sides, most of it the RSA-2048 signature of the key of the test server (an ECDSA certificate costs much less). The loopback has no round trips. Across a network a new connection also costs the round trips of TCP and of TLS, one for the first and one to two for the second, and that is where the time of a delivery to a receiver far away goes.
- **HTTP/2 does not need the answer to be read**: closing it resets the stream and the connection stays, so the two rows are the same. A request costs more in it than on a kept HTTP/1.1 connection (62 µs against 40), because of the framing; what it saves is connections when many deliveries go at once.
- **Only a delivery that comes within 45 seconds of the last one finds a connection.** A queue that delivers one webhook a minute opens a connection for each, as before.

To see it on a running server, compare `rate(surfmonkey_outbound_requests_total[5m])` with `rate(surfmonkey_outbound_connections_opened_total[5m])` (the *Webhook and template connections* panel of the dashboard draws both). When the two run together, deliveries are sparser than 45 seconds or the receiver closes its connection after each answer, and there is nothing to reuse. To measure it on your own hardware, from a source checkout:

```sh
go test ./internal/outbound -run '^$' -bench Webhook -benchtime 1500x -count 3
```

## Answers that are kept

The largest saving there is for a page that is asked for again and again is not to open it. With [`cache.enabled`](/configuration/cache/) the server keeps the answer to a one-shot request for `cache.ttl` (five minutes) and gives it to the next request that is the same: no browser slot, no page, no navigation. It is off by default, because what it hands out is the page as it was when it was rendered. The [cache page](/configuration/cache/) says which requests are kept and what to decide before turning it on.

What a hit costs, on a machine with 2 vCPU and 7.8 GiB (Go 1.26, the system Chrome): the same request sent over HTTP to a small page on the same machine, one at a time. "Render" is the request with `Cache-Control: no-store`, which opens the page the way a server with the cache off does for every request; "hit" is the answer of the cache. Five runs of 40 requests, lowest and highest:

| Operation | Answer | Render | Hit | Heap of a hit |
| --- | --- | --- | --- | --- |
| `POST /api/v1/content` | 1,051 bytes of JSON | 177 to 204 ms | 0.23 to 0.45 ms | 50 KB, 271 allocations |
| `POST /api/v1/screenshot` (JPEG, quality 70) | 9,788 bytes | 228 to 274 ms | 0.80 to 1.28 ms | 65 KB, 289 allocations |

What to take from it:

- **A hit costs what any request costs the server, and does not depend on the page.** Here that is a fraction of a millisecond for a small JSON answer and about a millisecond for a screenshot. A page that takes three seconds to load answers as fast once it is kept; a render of this small page took 180 to 270 ms, and across a network it takes what the site takes.
- **A hit holds no slot.** `security.maxConcurrentRequests` bounds renders, and a dashboard whose visitors all ask for the same thumbnails stops costing browser time after the first of them. The requests are still counted by the rate limit and the quota, and the URL policy still applies.
- **What it costs is memory and age.** `cache.maxBytes` (128 MiB by default) holds the answers, and a screenshot of a long page is megabytes, so look at `surfmonkey_cache_bytes` before raising `maxEntries`. No answer is older than `ttl`, and a hit does not extend it.
- **Measure the share before the time.** `sum(rate(surfmonkey_cache_requests_total{result="hit"}[5m])) / sum(rate(surfmonkey_cache_requests_total{result=~"hit|miss|refresh"}[5m]))` is the fraction of requests that did not open a page; the *Render cache answers* panel of the dashboard draws the four results. When it is low, the requests are not the same: look for something that changes on every call, such as a timestamp in the URL or a query parameter that is there to defeat a cache.

To measure it on your own hardware (it needs a browser):

```sh
go test ./internal/api -run '^$' -bench RenderCache -benchtime 40x -count 5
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
