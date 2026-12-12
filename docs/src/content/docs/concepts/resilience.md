---
title: Resilience
description: How Surfmonkey copes with crashing browsers, stuck pages, slow clients, leaked sessions, failing hosts, full disks, panics, restarts and shutdown — and what survives each.
sidebar:
  order: 11
keywords: [resilience, crash recovery, restart, graceful shutdown, drain, reaper, panic recovery, circuit breaker, resource guards, persistence]
---

## Failure modes and responses

| What fails | Detection | Response |
| --- | --- | --- |
| Chromium process exits (crash, OOM kill, `kill`) | Instance context ends → `watch` goroutine | Operations in flight on it fail with `503 browser_unavailable`; the instance is marked unhealthy and its pages dead (`409 session_closed`, reason "browser process exited"); restart with exponential backoff (2 s → 1 min); `surfmonkey_browser_restarts_total` increments; `/health` is 503 while no instance is healthy |
| A renderer (tab) crashes | `Target.targetCrashed` | Only that page is marked dead; the session keeps its other pages |
| A page stops responding to commands | Operation context deadline | `504 timeout`; the page remains usable for the next operation; sessions can `DELETE` the page |
| A client disconnects mid-operation | Request context cancelled | Operation aborted (`499 canceled` in logs); ephemeral session disposed; slot released |
| A client never closes its session | Idle TTL | Reaper closes the session after `ttl` (default 10 min) |
| A handler panics | `recover` in the middleware | `500 internal_error` with the request id; stack logged; server keeps running |
| The job queue fills up | `jobs.queueSize` | `429 limit_exceeded` on submit; existing jobs unaffected |
| A webhook endpoint is down | Delivery errors | Retries with backoff (`jobs.callbackRetries`); every attempt recorded (`GET …/jobs/{id}/callbacks`); deliveries still due after a restart are replayed |
| DNS is slow or flaky | Policy resolution | 30 s cache; failures deny the URL rather than fail open |
| A target host keeps failing (down, timing out, answering 5xx) | Per-host sliding window ([circuit breaker](/operations/guards-and-breaker/#circuit-breaker)) | Navigations short-circuited with `503 host_circuit_open` and `Retry-After` for a cooldown that doubles per trip; probes reopen it; admins can reset or trip hosts |
| Disk, `/dev/shm` or browser memory run short | [Resource guards](/operations/guards-and-breaker/#resource-guards) sample every 5 s | `/readyz` 503 with the reason; new browser work refused with `503 insufficient_resources`; job workers pause; open pages keep working |
| Disk fills with downloads | Per-session directories | Removed with the session; `limits.maxDownloadBytes` keeps single files bounded |
| A node is taken out of rotation | `POST /api/v1/admin/drain`, `SIGTERM` with `server.drainDelay` | Readiness off, new sessions and jobs refused with `503 draining`, existing sessions keep working for the grace period |
| The process restarts | Job database, session snapshots | Queued, scheduled and interrupted jobs come back and due webhooks are replayed (`jobs.persistence`); sessions come back with their ids when `sessions.persistence` is on |
| A node of a shared job queue dies | Lease expires in Redis (`jobs.queue.lease`) | Another node takes its running jobs over (`interruptions` counts it) and replays their webhooks |
| The server is asked to stop | `SIGINT`/`SIGTERM`, service control | Graceful shutdown (below) |

## Restart behaviour in detail

```mermaid
sequenceDiagram
    participant W as watch()
    participant E as Engine
    participant C as Clients
    participant B as new Chromium
    Note over W: instance ctx done
    W->>E: healthy=false, Restarts++
    W->>E: closePages() → pages dead
    C->>E: request on dead page
    E-->>C: 409 session_closed
    C->>E: new one-shot request
    E-->>C: 503 browser_unavailable (if no healthy instance)
    W->>E: go restart(dead)
    loop until launched
        E->>E: sleep(backoff), then backoff×2 (at most 1 min)
        E->>B: launch
    end
    E->>E: replace instance in pool
    C->>E: new request
    E-->>C: 200
```

Sessions do not migrate between processes: the state of a crashed context is gone. Clients should treat `session_closed` as "start over", which is also why long-lived sessions are discouraged for anything that cannot be recreated.

## Graceful shutdown

```mermaid
flowchart TD
    S["SIGTERM / SIGINT / service stop<br/>or POST /api/v1/admin/drain {shutdown: true}"] --> D["readiness off: /readyz 503, new sessions and jobs 503 draining<br/>(server.drainDelay, or the drain's grace period)"]
    D --> H["wait for open sessions to end<br/>(server.sessionHandoff; a second signal skips it)"]
    H --> L["stop accepting connections<br/>(http.Server.Shutdown, ≤ server.shutdownTimeout)"]
    L --> I["in-flight requests finish or hit the deadline"]
    I --> J["job queue stops: running jobs are interrupted and stay persisted as queued,<br/>queued jobs stay in the database (or are handed back to the shared queue)"]
    J --> P["sessions snapshotted when sessions.persistence is on"]
    P --> E["engine stops: sessions closed (contexts disposed),<br/>Chromium processes terminated, temp dirs removed"]
    E --> X["exit 0"]
```

SSE streams end with a `closed` event when their pages close. On Windows the service control manager's stop request triggers the same sequence; on systemd, `TimeoutStopSec` should exceed `drainDelay + sessionHandoff + server.shutdownTimeout`. Kubernetes `terminationGracePeriodSeconds` likewise. See [Draining a host](/deployment/scaling/#draining-a-host).

## Health signals

- `/livez` answers 200 as long as the process serves HTTP (use it for liveness so a browser restart or a tripped guard does not get the pod killed).
- `/readyz` answers 503 when no browser instance is healthy, while a drain is in progress (`checks.drain`) or while a resource guard is tripped (`checks.resources`) — use it for readiness and load balancer checks. `/health` reports the same checks with `status` `ok`, `degraded` or `draining`.
- `GET /api/v1/system/stats` exposes restart and error counters; alert on `surfmonkey_browser_restarts_total` increasing, on `surfmonkey_resource_guard_tripped` staying at 1 and on `surfmonkey_breaker_open_hosts` for hosts you depend on.

## What survives a restart

| State | Survives | How |
| --- | --- | --- |
| Job records, queue order, webhook delivery log | Yes (default) | `jobs.persistence` (SQLite under the data directory), or Redis with the shared queue |
| Binary job results | With `jobs.results.backend` `dir` or `s3` | Results in the `memory` store are reported as `resultExpired` afterwards |
| Sessions, their cookies, storage, open page URLs and emulation | When `sessions.persistence.enabled` | Snapshot at shutdown (optionally periodic), restore at start with the same ids and TTLs |
| What is inside a page (scroll, typed input, JavaScript state, in-flight requests) | No | Pages are reopened at their URL |
| Rate-limit buckets and quota counters | With Redis | Otherwise per process |
| Idempotency keys, page buffers (console, network, dialogs), metrics | No | Per process by design |
| The [render cache](/configuration/cache/) | No | Memory of one process, empty after a restart and refilled by the requests that follow; replicas do not share it |

Surfmonkey still behaves as a worker from the perspective of your architecture — nothing it keeps is a system of record — but a deploy or a crash no longer costs the jobs that were queued or the sessions a long automation depends on.
