---
title: Asynchronous jobs
description: Queue one-shot operations, poll their status or receive a webhook, fetch binary results later and tune workers, retention and callbacks.
sidebar:
  order: 16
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

Send an `Idempotency-Key` header with the submission and a retried `POST` (a timed-out connection, a crashed worker of yours) returns the job that was already created instead of queueing a duplicate; see [Idempotency keys](/api/conventions/#idempotency-keys).

### Scheduling and deadlines

```json
{
  "type": "screenshot",
  "request": { "url": "https://status.example.com/", "fullPage": true },
  "notBefore": "2026-11-16T06:00:00Z",
  "deadline": "2026-11-16T06:10:00Z"
}
```

```json
{ "type": "pdf", "request": { "url": "https://example.com/report" }, "delayMs": 300000, "timeoutMs": 120000 }
```

- `notBefore` keeps a job queued until the given time; `delayMs` is the same relative to now. The delay is capped by `jobs.maxDelay` (24 h). A scheduled job still occupies a queue slot.
- `deadline` fails the job with `deadline_exceeded` if it has not finished by then: a job still queued at its deadline is failed without running, a running one has its browser operation interrupted. `timeoutMs` sets the deadline relative to the start (`notBefore + timeoutMs` for scheduled jobs). Use it for renders whose result is worthless after a cut-off — a dashboard snapshot for a report that goes out at 06:15 — so stale work never consumes a browser slot.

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

Callback URLs are checked against `jobs.allowedCallbacks` (host globs) when configured, otherwise against the [URL policy](/concepts/security-model/#url-policy) — so a webhook cannot be used to reach private addresses unless you allow it explicitly. Every delivery attempt carries a unique `Surfmonkey-Webhook-Id` (`<job id>-<attempt>`) for deduplication on the receiving side.

### Verifying signatures

Configure `jobs.webhookSecret` (or pass a per-job `callbackSecret`) and every webhook is signed:

```http
Surfmonkey-Signature: t=1763251200,v1=5257a869e7ecebeda32affa62cdca3fa51cad7e77a0e56ff536d0ce8e108d8bd
```

`t` is the Unix time of the attempt and `v1` the hex HMAC-SHA256 of `<t>.<raw body>` with the secret. Receivers recompute it over the exact bytes received, compare in constant time and reject timestamps outside a tolerance window to stop replays:

```python
import hashlib, hmac, time

def verify(secret: str, header: str, body: bytes, tolerance=300) -> bool:
    parts = dict(p.split("=", 1) for p in header.split(","))
    ts, sig = int(parts["t"]), parts["v1"]
    if abs(time.time() - ts) > tolerance:
        return False
    expected = hmac.new(secret.encode(), f"{ts}.".encode() + body, hashlib.sha256).hexdigest()
    return hmac.compare_digest(expected, sig)
```

```js
import { createHmac, timingSafeEqual } from 'node:crypto';

export function verify(secret, header, body, tolerance = 300) {
  const { t, v1 } = Object.fromEntries(header.split(',').map((p) => p.split('=')));
  if (Math.abs(Date.now() / 1000 - Number(t)) > tolerance) return false;
  const expected = createHmac('sha256', secret).update(`${t}.`).update(body).digest('hex');
  return expected.length === v1.length && timingSafeEqual(Buffer.from(expected), Buffer.from(v1));
}
```

Rotate secrets by accepting the old and the new one for a while on the receiver (the header can carry several `v1=` entries, and verifiers should accept any match). `transport.signedWebhooks` in `GET /api/v1/capabilities` tells whether a server-wide secret is configured.

## Result storage

Binary results live in the configured result store (`jobs.results.backend`, reported per job as `resultStore` and server-wide in `capabilities.resultStore`):

| Backend | Where results go | When to use |
| --- | --- | --- |
| `memory` (default) | RAM, freed after `jobs.retention` | Single instance, short retention |
| `dir` | Files under `jobs.results.dir`, one per job, removed with the job | Larger results, a restart-tolerant disk, results shared with other processes |
| `s3` | Objects in an S3-compatible bucket (AWS S3, MinIO, Cloudflare R2, Backblaze B2, Ceph, …) | Many instances behind a load balancer, large results, results that a downstream system fetches directly |

`jobs.maxResultBytes` (64 MiB) applies to every backend. With `s3`, `GET /api/v1/jobs/{id}/result` streams the object through the server as usual, `?redirect=true` answers `302` to a pre-signed object URL instead, and the job document carries that URL as `resultUrl` (valid for `jobs.results.presignTtl`, 1 h) — so a consumer can download a 200 MB PDF straight from object storage without the API in the path. Objects are deleted when the job is purged or deleted. See [Jobs configuration](/configuration/jobs/#result-stores) for the bucket settings.

## Workers and throughput

`jobs.workers` (2) jobs run concurrently; each occupies a browser slot while it runs, so workers compete with synchronous requests for `security.maxConcurrentRequests`. A dedicated instance for background work with more workers and slots is a common setup; see [Scaling](/deployment/scaling/).

Jobs live in memory. A restart loses queued and finished jobs — clients should treat a `404 not_found` on a job id as "resubmit". Durable queues belong in your system; Surfmonkey's queue is about smoothing bursts and decoupling slow renders from HTTP timeouts.
