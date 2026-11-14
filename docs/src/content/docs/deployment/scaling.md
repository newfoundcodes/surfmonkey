---
title: Scaling
description: Scaling a single host vertically, running several instances behind a load balancer, routing sessions, separating synchronous and background traffic and measuring saturation.
sidebar:
  order: 8
keywords: [scaling, load balancing, horizontal scaling, sessions affinity, throughput, capacity]
---

## Vertical: one host

Three knobs set the ceiling of a single instance:

| Knob | Raises | Costs |
| --- | --- | --- |
| `security.maxConcurrentRequests` | Parallel browser operations | CPU and memory per concurrent page |
| `browser.poolSize` | Chromium processes; isolation; multi-core use | ~150 MB base per process |
| `browser.maxPagesPerBrowser`, `sessions.max` | Pages/sessions kept open | Memory per idle page (50–200 MB) |

A 4-core / 8 GB machine comfortably runs `poolSize: 2` with 8–12 slots for typical pages. Beyond ~16 slots per host, process scheduling and memory bandwidth make additional slots less effective than additional hosts.

Use `browser.recycleAfterPages` to keep long-running processes lean, block resource types you do not need (`browser.blockedUrls`, per request `blockResourceTypes`), and keep `sessions.defaultTtl` short so idle sessions do not hold pages.

## Horizontal: several instances

One-shot requests are stateless; put N instances behind any load balancer (round robin or least connections) with `/readyz` as the health check. Jobs are per instance — a client must poll the instance that accepted the job (sticky routing on the job id, or route all job traffic to a dedicated instance).

**Sessions** are bound to the instance (and Chromium process) that created them. Options:

1. **Path-based affinity.** Route `/api/v1/sessions/{id}/…` by hashing the session id; most balancers can hash on a URL path segment (nginx `hash $session_id consistent` with a `map` extracting the id; HAProxy `balance uri depth 4`; Envoy/Istio hash policies). Session creation (`POST /api/v1/sessions`) can go anywhere.
2. **Client-side routing.** Return the instance's address in `server.publicUrl` and have clients talk to that URL for the session's lifetime (the `Location` header on creation already carries the public URL).
3. **Dedicated session tier.** Keep interactive sessions on a small pool of instances with longer TTLs and route one-shot traffic to an autoscaled pool.

```mermaid
flowchart LR
    LB["Load balancer"] -->|"/api/v1/screenshot, /pdf, …<br/>round robin"| A["Render pool<br/>N stateless instances<br/>(autoscaled)"]
    LB -->|"/api/v1/sessions/{id}/…<br/>hash(id)"| S["Session pool<br/>sticky instances"]
    LB -->|"/api/v1/jobs/…<br/>sticky or single"| J["Job workers<br/>many workers, long timeouts"]
```

## Separating workloads

Mixing a 2-minute PDF job with 300 ms metadata lookups on the same slots gives the lookups the job's latency. Run separate deployments with tuned settings:

| Pool | Settings that differ |
| --- | --- |
| Interactive / low latency | Few slots per instance, `requestTimeout: 30s`, `queueTimeout: 5s`, `rateLimit` per key, `jobs.enabled: false` |
| Background / jobs | `jobs.workers` high, `maxOperationTimeout: 5m`, `recycleAfterPages` low, no sessions |
| Scraping | `blockedUrls` for media, small buffers, `disableEvaluate` as policy requires |

## Measuring saturation

- `surfmonkey_browser_slot_wait_seconds` — the first signal; a p95 above a few hundred milliseconds means requests are queuing.
- `surfmonkey_browser_slots_in_use` versus `security.maxConcurrentRequests`.
- `surfmonkey_http_request_duration_seconds` by operation — separates "slow sites" from "slow server".
- Process RSS of Chromium (per instance) and `surfmonkey_browser_restarts_total` — OOM kills show up here before users notice.
- `503 browser_unavailable` rate — queue timeouts; scale out or raise the queue timeout.

Autoscale on slot usage or wait time rather than CPU when you can; CPU lags because idle pages use little of it.

## Limits of scale

- Chromium is not thread-safe across tabs in a useful way; a single tab serialises its commands. Parallelism comes from more tabs, contexts, processes and hosts — never from faster calls to the same page.
- Very large single captures (10k × 20k pixels) are bounded by Chromium's memory, not by Surfmonkey; clip and stitch client-side for posters.
- The in-memory job queue is per instance; for durable, multi-instance queues put your own broker in front and let workers call `/api/v1/*` synchronously.
