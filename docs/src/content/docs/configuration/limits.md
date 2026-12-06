---
title: Limits
description: Per-request caps on viewport size, timeouts, batch and script sizes, response bodies, downloads, uploads, interception rules, cookies, headers, tracing, recording and image comparison, plus the resource guards that refuse new work when disk or memory run short and the circuit breaker for hosts that keep failing.
sidebar:
  order: 6
keywords: [limits, max timeout, viewport limit, batch size, upload size, download size, resource guards, free disk, dev shm, browser memory, circuit breaker]
---

```yaml
limits:
  maxViewportWidth: 10000
  maxViewportHeight: 20000
  maxDeviceScaleFactor: 4
  maxOperationTimeout: 5m
  maxWaitTimeout: 2m
  maxBatchSize: 25
  maxActionsPerRequest: 200
  maxScriptLength: 262144        # 256 KiB
  maxHtmlLength: 8388608         # 8 MiB
  maxResponseBodyBytes: 16777216 # 16 MiB
  maxDownloadBytes: 268435456    # 256 MiB
  maxUploadBytes: 33554432       # 32 MiB
  maxUploadFiles: 50
  maxPdfPages: 500
  maxInterceptRules: 100
  maxCookies: 200
  maxHeaders: 100
  maxTracingDuration: 1m
  maxRecordingDuration: 1m
  maxScrollSteps: 200
  maxImageDiffPixels: 50000000
  maxConcurrentBatchOps: 4
  maxRedirects: 0                # 0 = Chromium's own limit (20)
  maxResourceBytes: 0            # 0 = unlimited
  guards:
    enabled: true
    interval: 5s
    minFreeDiskBytes: 268435456   # 256 MiB
    minFreeDiskPercent: 0
    minFreeShmBytes: 16777216     # 16 MiB (/dev/shm, Linux)
    maxBrowserRssMb: 0            # 0 = no limit
    paths: []                     # extra directories to watch
  breaker:
    enabled: true
    window: 1m
    minRequests: 20
    failureRatio: 0.75
    cooldown: 30s
    maxCooldown: 10m
    halfOpenProbes: 1
    countServerErrors: true
    maxHosts: 10000
    exemptHosts: []
```

Limits are validated **before** any browser work, so a violation costs nothing and returns `400 invalid_argument` with the offending field and the maximum in `detail`. Clients can read the effective values from `GET /api/v1/limits`.

| Limit | Guards | Notes |
| --- | --- | --- |
| `maxViewportWidth`, `maxViewportHeight`, `maxDeviceScaleFactor` | Memory per page (a 10 000 × 20 000 @4 capture is 3.2 GB of pixels) | Chromium itself fails above ~16k pixels per side |
| `maxOperationTimeout` | How long a request can hold a slot | Also the cap for `timeout` of navigations |
| `maxWaitTimeout` | Individual waits and `delayMs` | Inside the operation budget |
| `maxBatchSize`, `maxConcurrentBatchOps` | Work per batch request | See [Batch requests](/guides/batch/) |
| `maxActionsPerRequest` | Steps per script | Scripts are sequential; long scripts hold a slot long |
| `maxScriptLength` | Size of client JavaScript (expressions, functions, init scripts) | |
| `maxHtmlLength` | Inline `html` | Within `server.maxBodyBytes` |
| `maxResponseBodyBytes` | Response bodies fetched from the network log and HAR bodies, and the PDFs that have to be held in memory | Memory in Surfmonkey; see [Large documents](#large-documents) |
| `maxDownloadBytes` | Downloaded files served through the API | Disk under `browser.downloadDir` |
| `maxUploadBytes`, `maxUploadFiles` | Files uploaded into inputs | Temporary disk; count per request |
| `maxPdfPages` | Informational; reported to clients | Chromium does not enforce it |
| `maxInterceptRules` | Rules per page | Linear evaluation |
| `maxCookies`, `maxHeaders` | Items per request | |
| `maxTracingDuration`, `maxRecordingDuration` | Trace and recording length | Traces can reach hundreds of MB per minute |
| `maxScrollSteps` | Auto-scroll iterations | `scrollToBottom` |
| `maxImageDiffPixels` | Area compared by `/compare` | Two images are decoded in memory |
| `maxRedirects`, `maxResourceBytes` | What a target site can make the browser fetch | See [Egress controls](#egress-controls) |

Raise limits deliberately: each one maps to memory, disk or time on the server. Dedicated instances for heavy workloads (huge PDFs, long traces) keep the defaults sane for everyone else.

## Large documents

A PDF can be tens of megabytes, and what Surfmonkey holds while it sends one depends on how it is asked for. The browser prints the document into a stream and Surfmonkey reads it in pieces of 512 KiB:

- **The bytes of the PDF**, which is the default and `encoding: "binary"`, without `metadata` and without `info`: each piece goes to the client as it is read. What the server holds is a piece and not the document, so `maxResponseBodyBytes` does not apply to it. A document of less than half a megabyte is sent with its `Content-Length`; a larger one is sent in chunks, without a length, and a client that has to know the size before it reads has to read it to the end.
- **Anything that needs the document as a whole**: `encoding: "base64"` or `"json"` (the text is made from all of it), `metadata` (written into it), `info` (read from it), [`/pdf/merge`](/guides/pdf/#merging-documents) (the documents are merged in memory, and it is their sum that is bounded) and a PDF in a [batch](/guides/batch/). These are held in memory, up to `maxResponseBodyBytes`; a document that is larger ends with `413 capture_too_large`, whose details carry `limit` and `limitName`. Ask for the bytes without metadata and info, or raise the limit on a deployment that has the memory: at the moment a document is encoded, held and sent it takes about three times its size, and a base64 or JSON response is a third larger than the document.
- **A job** keeps its result in memory until the result store has it, whatever its size, and is not refused for it.
- **MHTML archives** are not read in pieces. The DevTools protocol has no stream for them: the browser sends the archive in one message, which the server has to hold, and `maxResponseBodyBytes` does not bound it. The archive of a page is as large as the page and what it loads, and only the memory of the server bounds it.

What a document of 60 MB costs the server in each of these cases is in [Performance tuning](/operations/performance-tuning/#large-documents).

A response that is sent in pieces has its status sent before its end is known, so a failure in the middle of it (the browser was killed, say) cannot be reported as a problem document. Surfmonkey cuts the connection instead: the client's read ends with an error, such as an unexpected end of the body, and not with a document that is short and looks complete. The cut responses are counted by `surfmonkey_responses_aborted_total` and logged as `response cut off`, and a client that reads slower than `server.streamWriteTimeout` for a piece is cut the same way.

## Egress controls

The caps above bound what a *client* can ask for. Two more bound what a *target site* can make the browser do once a navigation is under way; both are off by default and ride on the same request interception the [URL policy](/configuration/security/#url-policy) uses, so they cost nothing extra.

`maxRedirects` counts the redirects of one document request (the navigation itself and every frame) and stops the chain with `502 too_many_redirects` once it exceeds the limit; the details carry the last URL, the count and the chain so far. Chromium's own ceiling is 20, which is plenty for a redirect loop to burn a slot for seconds; 5 to 10 covers every legitimate login or geo redirect.

`maxResourceBytes` bounds a single response body. A response declaring a larger `Content-Length` is refused before its body is read: an oversized document fails the operation with `502 resource_too_large` (details carry `url`, `bytes` and `limit`), an oversized image, script or download is simply dropped and shows up in the network log as intercepted by `size`, and the page renders without it. A response that streams without a length is counted as it arrives: a document that passes the limit is stopped and the operation fails the same way; a streamed sub-resource cannot be cut off individually once it flows (CDP offers no handle on a body in flight), so it is counted and logged instead. The engine's `oversize` counter and `surfmonkey_egress_oversize_total` keep the tally.

Keeping the client's credentials away from third parties is the third control; it lives under [`security.egress`](/configuration/security/#egress) because it is about who receives what rather than how much.

## Resource guards

`guards` samples the machine every `interval`: free space on the download directory, the data directory and every entry of `paths` (`minFreeDiskBytes`, `minFreeDiskPercent`), free space on `/dev/shm` where Chromium keeps shared memory (`minFreeShmBytes`), and the resident memory of all browser processes together (`maxBrowserRssMb`). While a threshold is crossed:

- `/readyz` answers `503` with `checks.resources` naming the reason, so balancers stop sending new traffic;
- requests that would start new browser work (one-shot renders, session and page creation, navigation, job submission) are refused with `503 insufficient_resources` and `Retry-After`, while reads and work on open pages continue;
- the job workers pause (`paused: true` in `GET /api/v1/jobs/stats`) and resume when the guard clears;
- `surfmonkey_resource_guard_tripped`, `surfmonkey_disk_free_bytes{path}` and `surfmonkey_browser_rss_bytes` show it in Prometheus, `GET /api/v1/admin/resources` shows the last sample and `POST …/resources/sample` takes one now.

The defaults protect against the two things that silently break a render farm — a full disk under downloads and a `/dev/shm` of 64 MiB in a container — without tripping on healthy hosts. See [Guards and circuit breaker](/operations/guards-and-breaker/).

## Circuit breaker

`breaker` keeps a sliding window of navigation outcomes per host (network errors, timeouts and, with `countServerErrors`, HTTP 5xx documents). Once a host has at least `minRequests` navigations in the window and `failureRatio` of them failed, its circuit opens: navigations to it are refused at once with `503 host_circuit_open` and `Retry-After` for `cooldown`, which doubles with each consecutive trip up to `maxCooldown`. After the cooldown `halfOpenProbes` navigations are let through; one success closes the circuit, one failure opens it again. `exemptHosts` (names or `*.suffix` patterns) are never short-circuited, `maxHosts` bounds the table. Rendered HTML (`html` requests) never counts, and a navigation that merely waits for a selector or function does not count against the host once the document has arrived. `GET /api/v1/admin/breaker` lists the tracked hosts, `DELETE …/breaker/{host}` closes one, `POST …/breaker/{host}/trip` opens one by hand (`{"duration": "10m"}`), `DELETE …/breaker` forgets everything; `surfmonkey_breaker_open_hosts`, `…_trips_total`, `…_short_circuits_total` and `surfmonkey_breaker_refused_total` are the metrics. Raise `minRequests` or `failureRatio` for farms that legitimately hit many flaky hosts, or disable the breaker on a deployment that must try every URL every time.

## Reference

| Key | Default |
| --- | --- |
| `limits.maxRedirects` | `0` |
| `limits.maxResourceBytes` | `0` |
| `limits.guards.enabled` | `true` |
| `limits.guards.interval` | `5s` |
| `limits.guards.minFreeDiskBytes` | `268435456` |
| `limits.guards.minFreeDiskPercent` | `0` |
| `limits.guards.minFreeShmBytes` | `16777216` |
| `limits.guards.maxBrowserRssMb` | `0` |
| `limits.guards.paths` | — |
| `limits.breaker.enabled` | `true` |
| `limits.breaker.window` | `1m` |
| `limits.breaker.minRequests` | `20` |
| `limits.breaker.failureRatio` | `0.75` |
| `limits.breaker.cooldown` | `30s` |
| `limits.breaker.maxCooldown` | `10m` |
| `limits.breaker.halfOpenProbes` | `1` |
| `limits.breaker.countServerErrors` | `true` |
| `limits.breaker.maxHosts` | `10000` |
| `limits.breaker.exemptHosts` | — |
