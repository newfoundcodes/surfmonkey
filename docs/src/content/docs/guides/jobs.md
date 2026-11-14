---
title: Asynchronous jobs
description: Queue one-shot operations, poll their status or receive a webhook, fetch binary results later and tune workers, retention and callbacks.
sidebar:
  order: 14
keywords: [jobs, queue, async, webhook, callback, background, polling]
---

Long renders, big PDFs and bulk work do not fit a synchronous HTTP request well. The jobs API accepts an operation, returns immediately with `202 Accepted`, runs it on a worker and keeps the result for a while.

## Submitting

```sh
curl -s -X POST localhost:9876/api/v1/jobs -H 'Content-Type: application/json' -d '{
  "type": "pdf",
  "request": { "url": "https://example.com/annual-report", "format": "A4", "printBackground": true, "timeout": 120000 },
  "callbackUrl": "https://hooks.example.com/surfmonkey",
  "metadata": { "tenant": "acme", "document": 7781 },
  "priority": 5
}'
```

```json
{
  "id": "job_7f3c9a1e2b4d",
  "type": "pdf",
  "status": "queued",
  "request": { "url": "https://example.com/annual-report", "format": "A4", "…": "…" },
  "callbackUrl": "https://hooks.example.com/surfmonkey",
  "metadata": { "tenant": "acme", "document": 7781 },
  "priority": 5,
  "createdAt": "2026-11-18T10:00:00Z"
}
```

The response has a `Location: /api/v1/jobs/job_7f3c…` header. `type` is any one-shot endpoint name (`GET /api/v1/jobs/types` lists them); `request` is that endpoint's body. Higher `priority` runs first; equal priorities run in submission order. When the queue is full (`jobs.queueSize`, 256) you get `429 limit_exceeded` — back off and retry.

## Polling

```sh
curl -s localhost:9876/api/v1/jobs/job_7f3c9a1e2b4d | jq '{status, startedAt, finishedAt, durationMs, resultContentType, resultSize, error}'
```

```mermaid
stateDiagram-v2
    [*] --> queued: POST /jobs (202)
    queued --> running: worker picks it up
    queued --> canceled: DELETE /jobs/{id}
    running --> succeeded: operation ok
    running --> failed: error / result too large
    running --> canceled: DELETE /jobs/{id}
    succeeded --> [*]: purged after jobs.retention
    failed --> [*]: purged after jobs.retention
    canceled --> [*]: purged after jobs.retention
```

- `succeeded` jobs expose the result: JSON results inline in `result`, binary results (images, PDFs, archives) via `GET /api/v1/jobs/{id}/result` with the original `Content-Type` and a `Content-Disposition` file name. `resultContentType` and `resultSize` tell you which.
- `failed` jobs carry `error` with the same `code`/`message`/`details` the synchronous endpoint would have returned; `result_too_large` means the result exceeded `jobs.maxResultBytes` (64 MiB).
- `GET /api/v1/jobs?status=running&type=pdf&limit=50` lists jobs and includes queue `stats`; `GET /api/v1/jobs/stats` returns just the counters (`submitted`, `succeeded`, `failed`, `canceled`, `queued`, `running`, `retained`, `workers`).
- `DELETE /api/v1/jobs/{id}` cancels a queued or running job (the browser operation is aborted) and deletes a finished one together with its result.

Finished jobs and their results are kept for `jobs.retention` (30 min) and then purged; `expiresAt` says when. Admins can purge early with `POST /api/v1/admin/jobs/purge`.

## Webhooks

When `callbackUrl` is set, the finished job document is `POST`ed to it:

```http
POST /surfmonkey HTTP/1.1
Host: hooks.example.com
Content-Type: application/json
User-Agent: Surfmonkey/1.0.0
X-Surfmonkey-Job: job_7f3c9a1e2b4d
X-Surfmonkey-Event: job.succeeded

{ "id": "job_7f3c9a1e2b4d", "type": "pdf", "status": "succeeded", "resultContentType": "application/pdf", "resultSize": 184233, "durationMs": 4120, "metadata": { "tenant": "acme", "document": 7781 }, "…": "…" }
```

Binary results are **not** included in the webhook body; fetch them from `/result`. Delivery is attempted `jobs.callbackRetries + 1` times with exponential backoff starting at one second and a per-attempt timeout of `jobs.callbackTimeout` (15 s). Any 2xx response counts as delivered; the `callback` object on the job records `attempts`, `delivered`, `lastStatus`, `lastError` and `lastAt`.

Callback URLs are checked against `jobs.allowedCallbacks` (host globs) when configured, otherwise against the [URL policy](/concepts/security-model/#url-policy) — so a webhook cannot be used to reach private addresses unless you allow it explicitly. Verify webhooks on your side by checking `X-Surfmonkey-Job` against the ids you submitted, or put a secret in the callback URL path.

## Workers and throughput

`jobs.workers` (2) jobs run concurrently; each occupies a browser slot while it runs, so workers compete with synchronous requests for `security.maxConcurrentRequests`. A dedicated instance for background work with more workers and slots is a common setup; see [Scaling](/deployment/scaling/).

Jobs live in memory. A restart loses queued and finished jobs — clients should treat a `404 not_found` on a job id as "resubmit". Durable queues belong in your system; Surfmonkey's queue is about smoothing bursts and decoupling slow renders from HTTP timeouts.
