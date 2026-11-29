---
title: Batch requests
description: Execute many one-shot operations in a single HTTP request, sequentially or with bounded parallelism, and get per-operation results.
sidebar:
  order: 15
keywords: [batch, bulk, parallel, many urls, throughput]
---

`POST /api/v1/batch` bundles several one-shot operations. Each operation is executed exactly as if it had been sent to its own endpoint, in its own isolated browser context.

```sh
curl -s -X POST localhost:9876/api/v1/batch -H 'Content-Type: application/json' -d '{
  "concurrency": 4,
  "stopOnError": false,
  "operations": [
    { "id": "home-shot",  "type": "screenshot", "request": { "url": "https://example.com", "fullPage": true } },
    { "id": "home-meta",  "type": "metadata",   "request": { "url": "https://example.com" } },
    { "id": "home-links", "type": "links",      "request": { "url": "https://example.com", "unique": true } },
    { "id": "pricing",    "type": "pdf",        "request": { "url": "https://example.com/pricing", "format": "A4" } },
    { "id": "broken",     "type": "text",       "request": { "url": "https://does-not-exist.invalid/" } }
  ]
}' | jq '{succeeded, failed, durationMs, results: [.results[] | {id, type, ok, status, error: .error.code}]}'
```

```json
{
  "succeeded": 4,
  "failed": 1,
  "durationMs": 3120,
  "results": [
    { "id": "home-shot", "type": "screenshot", "ok": true, "status": 200 },
    { "id": "home-meta", "type": "metadata", "ok": true, "status": 200 },
    { "id": "home-links", "type": "links", "ok": true, "status": 200 },
    { "id": "pricing", "type": "pdf", "ok": true, "status": 200 },
    { "id": "broken", "type": "text", "ok": false, "status": 502, "error": "navigation_failed" }
  ]
}
```

## Request

| Field | Meaning |
| --- | --- |
| `operations[]` | Up to `limits.maxBatchSize` (25) operations. |
| `operations[].id` | Your identifier, echoed in the result (optional). |
| `operations[].type` | One of `screenshot`, `pdf`, `mhtml`, `content`, `text`, `evaluate`, `extract`, `query`, `links`, `images`, `metadata`, `tables`, `forms`, `structuredData`, `seo`, `headings`, `find`, `info`, `fetch`, `cookies`, `render`, `performance`, `accessibility`, `har`, `console`, `automate` — any one-shot endpoint name. |
| `operations[].request` | The body that endpoint would accept. |
| `concurrency` | Operations executed in parallel, bounded by `limits.maxConcurrentBatchOps` (4). `1` or omitted means sequential. |
| `stopOnError` | In sequential mode, skip the remaining operations after the first failure (`skipped: true`). |

## Response

Results come back in request order. Each has `ok`, the HTTP `status` the operation would have returned, `durationMs`, either `result` or an `error` problem document, and `skipped` when applicable. Binary operations return the JSON envelope (`{ "data": "<base64>", "contentType": …, "width": …, "height": … }`) regardless of the `encoding` they asked for.

## Streaming results

With `?stream=true` (or `Accept: application/x-ndjson`) the response is newline delimited JSON, one line per operation **in completion order** and a final summary line, so a consumer can start processing the quick metadata lookups while the PDFs are still rendering:

```sh
curl -sN "localhost:9876/api/v1/batch?stream=true" -H 'Content-Type: application/json' -d '{
  "concurrency": 2,
  "operations": [
    {"id": "meta", "type": "metadata", "request": {"url": "https://example.com"}},
    {"id": "pdf",  "type": "pdf",      "request": {"url": "https://example.com", "encoding": "base64"}}
  ]
}'
```

```json
{"kind":"result","result":{"id":"home-meta","type":"metadata","ok":true,"status":200,"durationMs":412,"result":{…}}}
{"kind":"result","result":{"id":"home-links","type":"links","ok":true,"status":200,"durationMs":455,"result":{…}}}
{"kind":"result","result":{"id":"pricing","type":"pdf","ok":true,"status":200,"durationMs":2890,"result":{"data":"JVBERi0…","contentType":"application/pdf"}}}
{"kind":"summary","summary":{"succeeded":4,"failed":1,"total":5,"durationMs":3120}}
```

Lines are flushed as soon as they are complete and the stream is compressed like any text response. Send an `Idempotency-Key` with large batches so a dropped connection can be retried without rendering everything twice (the replay returns the complete, non-streamed response).

## Behaviour to know

- Each operation acquires its own **browser slot** when it starts, exactly like a standalone request, so a batch with `concurrency: 4` can hold up to four of the `security.maxConcurrentRequests` slots at once. An operation that cannot get a slot within `security.queueTimeout` fails with `503 browser_unavailable` while the rest of the batch continues.
- The request body is limited by `server.maxBodyBytes` (32 MiB) — plenty for URLs, less so for inline HTML; render large HTML in separate requests.
- The whole batch shares the request timeout. Give each operation a `timeout` in its `request` so a slow site cannot starve the others, and set the outer timeout to cover the sum (sequential) or the slowest (parallel).
- For hundreds of URLs, prefer [jobs](/guides/jobs/) — they queue, survive client disconnects and can call you back.
