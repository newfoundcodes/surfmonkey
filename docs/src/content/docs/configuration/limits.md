---
title: Limits
description: Per-request caps on viewport size, timeouts, batch and script sizes, response bodies, downloads, uploads, interception rules, cookies, headers, tracing, recording and image comparison.
sidebar:
  order: 6
keywords: [limits, max timeout, viewport limit, batch size, upload size, download size]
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
  maxPdfPages: 500
  maxInterceptRules: 100
  maxCookies: 200
  maxHeaders: 100
  maxTracingDuration: 1m
  maxRecordingDuration: 1m
  maxScrollSteps: 200
  maxImageDiffPixels: 50000000
  maxConcurrentBatchOps: 4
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
| `maxResponseBodyBytes` | Response bodies fetched from the network log and HAR bodies | Memory in Surfmonkey |
| `maxDownloadBytes` | Downloaded files served through the API | Disk under `browser.downloadDir` |
| `maxUploadBytes` | Files uploaded into inputs | Temporary disk |
| `maxPdfPages` | Informational; reported to clients | Chromium does not enforce it |
| `maxInterceptRules` | Rules per page | Linear evaluation |
| `maxCookies`, `maxHeaders` | Items per request | |
| `maxTracingDuration`, `maxRecordingDuration` | Trace and recording length | Traces can reach hundreds of MB per minute |
| `maxScrollSteps` | Auto-scroll iterations | `scrollToBottom` |
| `maxImageDiffPixels` | Area compared by `/compare` | Two images are decoded in memory |

Raise limits deliberately: each one maps to memory, disk or time on the server. Dedicated instances for heavy workloads (huge PDFs, long traces) keep the defaults sane for everyone else.
