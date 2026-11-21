---
title: Concurrency and limits
description: Browser slots, queue timeouts, per-page serialisation, worker pools, timeout composition and how backpressure surfaces to clients.
sidebar:
  order: 10
keywords: [concurrency, slots, backpressure, throughput, timeouts, workers, capacity planning]
---

Chromium is expensive: a page costs tens to hundreds of megabytes and real CPU time. Surfmonkey therefore treats "a browser operation" as a scarce resource and makes every queue, pool and timeout explicit.

## Browser slots

```mermaid
flowchart LR
    R1["request"] --> Q{"slot free?"}
    R2["request"] --> Q
    R3["request"] --> Q
    Q -- yes --> S["slots<br/>(buffered channel of<br/>security.maxConcurrentRequests)"]
    Q -- "no, wait ≤ queueTimeout" --> W["waiting<br/>surfmonkey_browser_slot_wait_seconds"]
    W --> S
    W -- "timeout" --> E503["503 browser_unavailable<br/>Retry-After"]
    W -- "client gone" --> E499["499 canceled"]
    S --> OP["operation"] --> REL["release"]
```

Every operation marked `Heavy` in its route definition (anything that touches a page) acquires a slot before the handler runs and releases it afterwards. `security.maxConcurrentRequests` (8) is the number of simultaneously executing browser operations across one-shot requests, session calls, batch operations and job workers. Waiting is bounded by `security.queueTimeout` (30 s).

Slots are deliberately coarse: a screenshot and a `GET …/title` on a session page cost the same slot, because the bottleneck is Chromium's responsiveness, not the type of command. Lightweight endpoints (health, reference, listing sessions and jobs, reading buffers) do not take slots.

### Fairness between clients

Waiting is not a single FIFO line. Waiters are grouped **per client** (the API key, or the client IP when no keys are configured) and freed slots are offered to the waiting clients in round-robin order, each client's own requests staying in arrival order. A tenant that fires 500 requests at once therefore no longer makes every other tenant wait behind them: with two clients waiting, each gets every second slot. `security.maxConcurrentPerClient` adds a hard cap on the slots one client may hold at the same time; a client at its cap is skipped while others wait, and a request of a capped client that cannot get a slot within `queueTimeout` is answered with `429 too_many_concurrent` instead of `503`, which tells it to wait for its own requests rather than retry blindly.

Fairness is per process. Behind a load balancer each replica shares its own slots fairly; the rate limiter can be shared through Redis (`security.rateLimit.redis`) so that per-client rates hold across replicas, see [Scaling](/deployment/scaling/#limits-across-replicas).

## Per-page serialisation

Operations on the same page are serialised by `Page.Do`. Two clients hammering one page queue behind each other; the second waits as long as its own context allows and then gets `504 timeout` ("waiting for the page to become available"). This is intentional: interleaving commands on a tab produces nonsense (a click during a navigation, a screenshot mid-scroll). For parallelism, open more pages or sessions.

## Process level

Each Chromium process accepts up to `browser.maxPagesPerBrowser` (64) open pages; `browser.poolSize` processes run in parallel and the pool [grows on demand](/concepts/browser-pool/#elasticity) up to `browser.maxPoolSize`. A rule of thumb for sizing: `poolSize × 2–4` concurrent slots per core-pair, 150–300 MB of RAM per open page for typical sites, more for heavy applications. The [performance tuning](/operations/performance-tuning/) page has measurements and recipes.

## Workers and batches

- Job workers (`jobs.workers`, 2) each run one job at a time and compete for slots like any request.
- Batches run up to `concurrency` operations in parallel (capped by `limits.maxConcurrentBatchOps`, 4); each acquires a slot independently.
- SSE subscribers are not browser operations; they are bounded per page by `sessions.maxEventSubscribers`.

## Timeouts

```mermaid
gantt
    dateFormat  X
    axisFormat  %s
    section request
    slot wait (≤ queueTimeout)        :a1, 0, 2
    operation context (timeout)       :a2, 2, 12
    section inside operation
    navigation + lifecycle wait       :b1, 2, 7
    explicit waits (≤ maxWaitTimeout) :b2, 7, 9
    actions (per-step timeout)        :b3, 9, 10
    capture / extraction              :b4, 10, 12
```

- `timeout` on the request (default `server.requestTimeout`, 60 s; capped by `limits.maxOperationTimeout`, 5 min) bounds everything after the slot was acquired.
- Individual waits and steps have their own `timeout` values, each capped by `limits.maxWaitTimeout` (2 min) and by the remaining operation budget.
- The HTTP server's `server.writeTimeout` is **off** by default so long operations and SSE streams are not cut; `server.readTimeout` (30 s) and `server.idleTimeout` (2 min) protect the listener. Proxies in front need matching timeouts.
- Shutdown gives in-flight requests `server.shutdownTimeout` (20 s) to finish.

## Backpressure signals

| Signal | Meaning | Client reaction |
| --- | --- | --- |
| `503 browser_unavailable` + `Retry-After` | No slot within the queue timeout, or no healthy browser | Back off and retry; scale out if persistent |
| `429 rate_limited` + `Retry-After` | Token bucket empty for this client | Respect `Retry-After` |
| `429 too_many_concurrent` | This client holds `security.maxConcurrentPerClient` (or its tenant's `maxConcurrent`) slots already | Wait for one of your own requests to finish |
| `429 limit_exceeded` | Sessions, pages, rules, subscribers or the job queue are full | Close resources or retry later |
| `429 quota_exceeded` + `Retry-After` | The daily or monthly operation quota is used up (`RateLimit` headers say how much is left) | Stop until `resetAt`; see [Tenants and quotas](/guides/tenants-and-quotas/) |
| `503 draining` + `Retry-After` | The node is being taken out of rotation; existing sessions still work | Create sessions and jobs on another node (automatic behind `surfmonkey proxy`) |
| `503 insufficient_resources` + `Retry-After` | A resource guard is tripped (disk, `/dev/shm`, browser memory) | Retry later or elsewhere; the node's `/readyz` says why |
| `503 host_circuit_open` + `Retry-After` | The target host keeps failing and is short-circuited | Wait for the cooldown or ask an admin to reset the host |
| `504 timeout` | The operation outran its budget | Larger `timeout`, cheaper wait strategy, block resources |
| Rising `surfmonkey_browser_slot_wait_seconds` | Saturation before errors appear | Add slots/processes/instances |

## Capacity planning in practice

1. Measure your workload's `durationMs` distribution (headers, logs or the latency histogram).
2. Little's law: concurrency needed ≈ request rate × average duration. With 2 requests/s averaging 3 s you need ~6 slots busy on average; provision 8–12 and a pool of 2–3 processes.
3. Watch memory per process; add `browser.maxRssMb` or `browser.recycleAfter` if it creeps.
4. Scale horizontally behind a load balancer for one-shot workloads; sessions need sticky routing or `surfmonkey proxy`, and quotas and rate limits should move to Redis so N nodes do not mean N allowances (see [Scaling](/deployment/scaling/)).
