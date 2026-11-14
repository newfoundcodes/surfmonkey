---
title: Diagnostics and performance
description: Collect navigation and paint timing, runtime metrics, the accessibility tree, console output, HAR files, Chrome traces and screen recordings.
sidebar:
  order: 17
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

## Screen recordings

```sh
curl -X POST localhost:9876/api/v1/record -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","durationMs":4000,"frameRate":15,"maxWidth":1280}' -o example.webm

curl -X POST $P/recording/start -H 'Content-Type: application/json' -d '{"frameRate":10}'
curl -X POST $P/click -H 'Content-Type: application/json' -d '{"selector":".play"}'
curl -X POST $P/recording/stop -o session.webm
```

Recording uses Chromium's screen recording protocol feature and produces WebM. It needs a Chromium build that supports the `Page.startScreenRecording` protocol method (recent channels do); older builds fail with a `protocol_error` saying the method was not found. Duration is capped by `limits.maxRecordingDuration` (1 min).

## Server-side diagnostics

- `GET /api/v1/system/info` — version, uptime, hostname, goroutines, memory, browser version and executable, pool instances, capabilities.
- `GET /api/v1/system/stats` — counters: pages opened, navigations, screenshots, PDFs, evaluations, errors, restarts, bytes captured; session, slot and job statistics.
- `GET /metrics` — Prometheus exposition; see [Observability](/operations/observability/).
- `GET /api/v1/admin/browser/targets` — every DevTools target of every process, for debugging leaks.
- `surfmonkey doctor` — environment check from the command line.
