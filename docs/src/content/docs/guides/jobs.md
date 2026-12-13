---
title: Asynchronous jobs
description: Queue one-shot operations, poll their status or receive a webhook, fetch binary results later, tune workers, retention and callbacks, and understand what survives a restart and how several nodes share one queue.
sidebar:
  order: 16
keywords: [jobs, queue, async, webhook, callback, background, polling, persistence, restart, distributed, redis]
---

Long renders, big PDFs and bulk work do not fit a synchronous HTTP request well. The jobs API accepts an operation, returns immediately with `202 Accepted`, runs it on a worker and keeps the result for a while.

## Submitting

```sh
curl -s -X POST localhost:9876/api/v1/jobs -H 'Content-Type: application/json' -d '{
  "type": "pdf",
  "request": { "url": "https://example.com/annual-report", "format": "A4", "printBackground": true, "timeout": 120000 },
  "callbackUrl": "https://hooks.example.com/surfmonkey",
  "metadata": { "tenant": "acme", "document": "7781" },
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
  "metadata": { "tenant": "acme", "document": "7781" },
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
- `failed` jobs carry `error` with the same `code`/`message`/`details` the synchronous endpoint would have returned; `result_too_large` means the result exceeded `jobs.maxResultBytes` (64 MiB), `result_store_error` that the [result store](#result-storage) could not keep it, and `deadline_exceeded` that the `deadline` passed. A job that ran steps (`automate`) fails with `step_failed`, and `details` name the step and its own error. A result that is gone when it is fetched (retention ended, deleted, kept in memory by a process that restarted) answers `410 result_missing`.
- `GET /api/v1/jobs?status=running&type=pdf&limit=50` lists jobs and includes queue `stats`; `GET /api/v1/jobs/stats` returns just the counters (`submitted`, `succeeded`, `failed`, `canceled`, `queued`, `running`, `retained`, `workers`).
- `DELETE /api/v1/jobs/{id}` cancels a queued or running job (the browser operation is aborted) and deletes a finished one together with its result.
- Every job document names the instance that accepted it in `node` (the same value as the `Surfmonkey-Node` response header); with the default per-node queue that is where the job runs and where its result is served, so a client talking to a cluster polls that node or goes through [`surfmonkey proxy`](/deployment/scaling/#surfmonkey-proxy), which routes by job id.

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

{ "id": "job_7f3c9a1e2b4d", "type": "pdf", "status": "succeeded", "resultContentType": "application/pdf", "resultSize": 184233, "durationMs": 4120, "metadata": { "tenant": "acme", "document": "7781" }, "…": "…" }
```

Binary results are **not** included in the webhook body; fetch them from `/result`. Delivery is attempted `jobs.callbackRetries + 1` times with exponential backoff starting at one second and a per-attempt timeout of `jobs.callbackTimeout` (15 s). Any 2xx response counts as delivered; the `callback` object on the job records `attempts`, `delivered`, `lastStatus`, `lastError` and `lastAt`.

Callback URLs are checked against `jobs.allowedCallbacks` (host globs) when configured, otherwise against the [URL policy](/concepts/security-model/#url-policy) — so a webhook cannot be used to reach private addresses unless you allow it explicitly. Every delivery attempt carries a unique `Surfmonkey-Webhook-Id` (`<job id>-<attempt>`) for deduplication on the receiving side.

The check is made again where it counts. Without `allowedCallbacks`, the URL policy judges the address that each delivery connects to, so a name that pointed at a public address when the job was submitted and points at a private one when it is delivered is refused (and the attempt records why); a host that you listed is trusted as it is. A receiver that answers with a redirect is followed for up to ten hops, and each hop is checked like the callback URL: one that leaves the list, or that the policy refuses, fails the attempt and is not asked.

Connections to a receiver are kept for the next delivery, for 45 seconds, and a receiver that speaks HTTP/2 over TLS is spoken to in it, so a burst of webhooks does not pay for a handshake each. The answer of the receiver is read up to 64 KiB and otherwise ignored; only its status counts. How much this saves, and how to see that it works, is under [Connections for webhooks and templates](/operations/performance-tuning/#connections-for-webhooks-and-templates).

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

`GET /api/v1/jobs/{id}/callbacks` returns the delivery log — one entry per attempt with its time, HTTP status, error, round-trip time and whether it was replayed after a restart — which is the first place to look when a receiver claims it was never called.

## Result storage

Binary results live in the configured result store (`jobs.results.backend`, reported per job as `resultStore` and server-wide in `capabilities.resultStore`):

| Backend | Where results go | When to use |
| --- | --- | --- |
| `memory` (default) | RAM, freed after `jobs.retention` | Single instance, short retention |
| `dir` | Files under `jobs.results.dir`, one per job, removed with the job | Larger results, a restart-tolerant disk, results shared with other processes |
| `s3` | Objects in an S3-compatible bucket (AWS S3, MinIO, Cloudflare R2, Backblaze B2, Ceph, …) | Many instances behind a load balancer, large results, results that a downstream system fetches directly |

`jobs.maxResultBytes` (64 MiB) applies to every backend. With `s3`, `GET /api/v1/jobs/{id}/result` streams the object through the server as usual, `?redirect=true` answers `302` to a pre-signed object URL instead, and the job document carries that URL as `resultUrl` (valid for `jobs.results.presignTtl`, 1 h) — so a consumer can download a 200 MB PDF straight from object storage without the API in the path. Objects are deleted when the job is purged or deleted. See [Jobs configuration](/configuration/jobs/#result-stores) for the bucket settings.

## Workers and throughput

`jobs.workers` (2) jobs run concurrently; each occupies a browser slot while it runs, so workers compete with synchronous requests for `security.maxConcurrentRequests`. A dedicated instance for background work with more workers and slots is a common setup; see [Scaling](/deployment/scaling/). While a [resource guard](/operations/guards-and-breaker/) is tripped the workers pause (`paused: true` in the stats) rather than start renders that would fail on a full disk.

## What survives a restart

Job records, their place in the queue and the webhook delivery log are written to an embedded SQLite database as they change (`jobs.persistence`, on by default, under the [data directory](/configuration/overview/#data-directory)). After a restart:

- queued and scheduled jobs are still queued, in order;
- a job that was running is put back on the queue and runs again (`interruptions` counts how often this happened; after two interruptions it fails with `interrupted` instead, and `jobs.persistence.requeueInterrupted: false` fails it right away);
- webhooks that were still due are delivered, with attempt numbers and `Surfmonkey-Webhook-Id` continuing where they stopped;
- finished jobs are listed until their retention ends. A succeeded job whose binary result lived in the `memory` result store of the old process is marked `resultExpired: true` and its `/result` answers `410 result_missing` — keep results in `dir` or `s3` when they must outlive the process.

`GET /api/v1/jobs/stats` reports the `store`, write failures (`persistErrors`) and what the last start recovered (`recovered.loaded`, `requeued`, `interrupted`, `replayed`, `expired`, `resultsLost`). Idempotency keys on submission are still per process, so a retried submission after a restart creates a second job; make receivers tolerate duplicates.

## Several nodes, one queue

By default each node runs the jobs it accepted. With `jobs.queue.backend: redis` every node pointed at the same Redis shares one queue: a job submitted anywhere is run by whichever node has a free worker, can be polled, cancelled or deleted through any node, and `GET /api/v1/jobs` lists the whole cluster. The `node` field then names the node that ran the job. Results must live in a shared store (`dir` on a shared mount or `s3`). A node that dies mid-job loses it to another node after `jobs.queue.lease` (1 min; `interruptions` counts it); a node that stops cleanly hands its running jobs back at once. Jobs are at-least-once in this mode, so make side effects idempotent. The stats document gains a `cluster` object (consumer name, pending entries, scheduled jobs, take-overs). Setup is in [Jobs configuration](/configuration/jobs/#shared-queue-across-nodes).
