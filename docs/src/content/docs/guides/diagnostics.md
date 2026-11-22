---
title: Diagnostics and performance
description: Collect navigation and paint timing, runtime metrics, the accessibility tree, console output, HAR files, Chrome traces and screen recordings.
sidebar:
  order: 19
keywords: [performance, web vitals, timing, accessibility tree, tracing, perfetto, console, recording]
---

## Performance metrics

```sh
curl -s -X POST localhost:9876/api/v1/performance -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","waitUntil":"networkidle"}' | jq .performance
```

```json
{
  "timing": {
    "domainLookupMs": 12, "connectMs": 38, "ttfbMs": 91, "responseMs": 102,
    "domInteractiveMs": 240, "domContentLoadedMs": 244, "domCompleteMs": 410, "loadEventMs": 412,
    "firstPaintMs": 180, "firstContentfulPaintMs": 180, "largestContentfulPaintMs": 310,
    "transferSize": 184233, "resourceCount": 23, "resourceBytes": 912334
  },
  "metrics": { "Documents": 3, "Frames": 1, "JSEventListeners": 42, "Nodes": 612, "LayoutCount": 4, "RecalcStyleCount": 6, "ScriptDuration": 0.081, "TaskDuration": 0.221, "JSHeapUsedSize": 3451112, "JSHeapTotalSize": 5242880 },
  "memory": { "usedJSHeapSize": 3451112, "totalJSHeapSize": 5242880, "jsHeapSizeLimit": 2172649472 }
}
```

`timing` comes from the Navigation Timing, Paint Timing and Largest Contentful Paint APIs (an LCP observer is installed before the page loads); `metrics` are Chromium's `Performance.getMetrics` counters. The same data is available on a live page with `GET …/pages/{pageId}/performance` and in `/render` with `include: ["performance"]`.

## Accessibility tree

```sh
curl -s -X POST localhost:9876/api/v1/accessibility -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","interestingOnly":true,"nested":true,"depth":6}' | jq '.nodes[0]'
```

Each `AXNode` has `role`, `name`, `description`, `value`, `properties` (focusable, level, checked, …), `childIds`/`children`, `backendNodeId` and whether it is `ignored`. `interestingOnly` drops ignored and anonymous nodes, `nested` returns a tree instead of a flat list, `depth` limits the traversal. Combine with `GET …/dom/query` to map nodes to selectors.

## Console and exceptions

```sh
curl -s -X POST localhost:9876/api/v1/console -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com"}' | jq '.entries[] | select(.type=="error" or .type=="exception") | {text, url, line, stack}'
```

Console entries include `console.*` calls with serialized arguments, uncaught exceptions with stack traces, and browser log messages (`source`: network, security, deprecation, …). On pages: `GET …/console?type=error&after=<seq>` and the `console`/`exception` SSE events.

## HAR

```sh
curl -s -X POST localhost:9876/api/v1/har -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","includeBodies":true}' | jq '.har.log.entries | length'
```

See [Network interception](/guides/network-interception/#har-export).

## Tracing

Chrome traces capture everything the renderer does — scripting, layout, painting, GC — for deep performance work.

```sh
P=localhost:9876/api/v1/sessions/$SID/pages/$PID
curl -X POST $P/tracing/start -H 'Content-Type: application/json' -d '{"screenshots":true}'
curl -X POST $P/navigate -H 'Content-Type: application/json' -d '{"url":"https://example.com","waitUntil":"networkidle"}'
curl -X POST $P/tracing/stop -o trace.json

# or: start, wait a fixed time, stop, in one call
curl -X POST $P/tracing -H 'Content-Type: application/json' -d '{"durationMs":5000,"categories":["devtools.timeline","v8.execute","blink.user_timing"]}' -o trace.json
```

Load the file in Perfetto (`https://ui.perfetto.dev`) or `chrome://tracing`. `categories` defaults to a sensible set; `screenshots` adds a filmstrip. Traces are limited by `limits.maxTracingDuration` (1 min).

## Code coverage

Which parts of the shipped JavaScript and CSS does a page actually use? Start coverage, drive the page, stop it and read the report:

```sh
curl -X POST $P/coverage/start -H 'Content-Type: application/json' -d '{"js":true,"css":true,"resetOnStart":true}'
curl -X POST $P/navigate -H 'Content-Type: application/json' -d '{"url":"https://app.example.com/","waitUntil":"networkidle"}'
curl -X POST $P/click -H 'Content-Type: application/json' -d '{"selector":"text=Open menu"}'
curl -s -X POST $P/coverage/stop | jq '{usedPercent, totalBytes, worst: [.entries[] | select(.length > 20000) | {url, usedPercent}] | sort_by(.usedPercent)[:5]}'
```

The report lists every script and stylesheet with its length, the covered and uncovered byte counts, `usedPercent` and the covered `ranges` (character offsets, so a bundler's source map can translate them). `callCount: true` collects precise execution counts instead of binary coverage, `detailed: false` turns off block-level granularity for a cheaper run, and `includeSource: true` embeds the sources so a report is self-contained. Inline scripts and styles appear with an empty `url` and their id. Coverage runs until stopped and survives navigations within the page; it is the data behind "unused JavaScript" audits and a good way to find dead CSS before shipping it.

## Heap snapshots and memory

```sh
curl -s $P/heap | jq .                                              # usedBytes, totalBytes, embedder (DOM) heap, backing storage
curl -X POST $P/heap-snapshot -H 'Content-Type: application/json' -d '{"collectGarbage":true}' -o page.heapsnapshot
```

`GET …/heap` is the cheap counter to poll while a scenario runs — a steadily growing `usedBytes` after `collectGarbage` is the classic leak signal. `POST …/heap-snapshot` returns a `.heapsnapshot` document that Chrome DevTools' Memory panel loads (*Load profile…*), with every object, its retainers and sizes. Snapshots of large single-page applications reach tens of megabytes and take several seconds; `includeNumericValues` and `exposeInternals` add detail at the cost of size. Take one after the leak suspect has run a few times and compare with DevTools' comparison view.

## Service workers and CacheStorage

Service workers make pages behave differently on the second load than on the first, and their caches outlive deployments. Inspect and control both:

```sh
curl -s $P/service-workers | jq .                                   # registrations with scope, active/waiting/installing workers, controller
curl -X POST $P/service-workers/update -H 'Content-Type: application/json' -d '{"scope":"https://app.example.com/"}'
curl -X DELETE $P/service-workers                                   # unregister them all and stop the workers

curl -s $P/network/cache-storage | jq '.caches[] | {name, entries}'
curl -s "$P/network/cache-storage/app-shell-v3?path=/assets/&limit=50" | jq '.entries[] | {requestUrl, status, responseType}'
curl -X DELETE $P/network/cache-storage/app-shell-v3
curl -X DELETE $P/network/cache-storage                              # every cache of the origin
```

To test a page *without* its worker, set the emulation option `serviceWorkers: "block"` (registration is refused and installed workers are bypassed) or `bypassServiceWorker: true` (workers stay registered but requests go straight to the network); both are available on one-shot requests, so a screenshot or performance measurement can be taken for the uncached, worker-less first visit on demand. `origin=` on the cache endpoints inspects another origin of the same session.

## Screen recordings

```sh
curl -X POST localhost:9876/api/v1/record -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","durationMs":4000,"frameRate":15,"maxWidth":1280}' -OJ

curl -X POST $P/recording/start -H 'Content-Type: application/json' -d '{"frameRate":10}'
curl -X POST $P/click -H 'Content-Type: application/json' -d '{"selector":".play"}'
curl -X POST $P/recording/stop -OJ
```

`-OJ` saves the video under the name the server suggests in `Content-Disposition`, which carries the right extension: recent Chrome builds write MP4 (AV1) and older ones WebM, and the response says which in its `Content-Type` (`video/mp4` or `video/webm`). Players and `ffmpeg` read either; if you serve the file to a browser's `<video>` element, use the type you were given.

Recording uses Chromium's screen recording protocol feature. It needs a Chromium build that supports the `Page.startScreenRecording` protocol method (recent channels do); older builds fail with a `protocol_error` saying the method was not found, and `GET /api/v1/capabilities` reports the probe result as `browser.recording`. Duration is capped by `limits.maxRecordingDuration` (1 min). For watching a page *live* rather than producing a file, use the [screencast stream](/guides/events/#live-view-screencast).

## Server-side diagnostics

- `GET /api/v1/system/info` — version, uptime, hostname, goroutines, memory, browser version and executable, pool instances, capabilities.
- `GET /api/v1/system/stats` — counters: pages opened, navigations, screenshots, PDFs, evaluations, errors, restarts, bytes captured; session, slot and job statistics.
- `GET /metrics` — Prometheus exposition; see [Observability](/operations/observability/).
- `GET /api/v1/admin/browser/targets` — every DevTools target of every process, for debugging leaks.
- `surfmonkey doctor` — environment check from the command line.
