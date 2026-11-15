---
title: Resilience
description: How Surfmonkey copes with crashing browsers, stuck pages, slow clients, leaked sessions, panics and shutdown.
sidebar:
  order: 11
keywords: [resilience, crash recovery, restart, graceful shutdown, reaper, panic recovery]
---

## Failure modes and responses

| What fails | Detection | Response |
| --- | --- | --- |
| Chromium process exits (crash, OOM kill, `kill`) | Instance context ends → `watch` goroutine | Instance marked unhealthy; its pages marked dead (`409 session_closed`, reason "browser process exited"); restart with exponential backoff (2 s → 1 min); `surfmonkey_browser_restarts_total` increments; `/health` is 503 while no instance is healthy |
| A renderer (tab) crashes | `Target.targetCrashed` | Only that page is marked dead; the session keeps its other pages |
| A page stops responding to commands | Operation context deadline | `504 timeout`; the page remains usable for the next operation; sessions can `DELETE` the page |
| A client disconnects mid-operation | Request context cancelled | Operation aborted (`499 canceled` in logs); ephemeral session disposed; slot released |
| A client never closes its session | Idle TTL | Reaper closes the session after `ttl` (default 10 min) |
| A handler panics | `recover` in the middleware | `500 internal_error` with the request id; stack logged; server keeps running |
| The job queue fills up | `jobs.queueSize` | `429 limit_exceeded` on submit; existing jobs unaffected |
| A webhook endpoint is down | Delivery errors | Retries with backoff (`jobs.callbackRetries`); state recorded on the job |
| DNS is slow or flaky | Policy resolution | 30 s cache; failures deny the URL rather than fail open |
| Disk fills with downloads | Per-session directories | Removed with the session; `limits.maxDownloadBytes` keeps single files bounded |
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
        E->>E: sleep(backoff); backoff×2 ≤ 1 min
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
    S["SIGTERM / SIGINT / service stop"] --> L["stop accepting connections<br/>(http.Server.Shutdown, ≤ server.shutdownTimeout)"]
    L --> I["in-flight requests finish or hit the deadline"]
    I --> J["job queue stops: running jobs are cancelled,<br/>queued jobs are dropped"]
    J --> E["engine stops: sessions closed (contexts disposed),<br/>Chromium processes terminated, temp dirs removed"]
    E --> X["exit 0"]
```

SSE streams end with a `closed` event when their pages close. On Windows the service control manager's stop request triggers the same sequence; on systemd, `TimeoutStopSec` should exceed `server.shutdownTimeout`. Kubernetes `terminationGracePeriodSeconds` likewise.

## Health signals

- `/livez` answers 200 as long as the process serves HTTP (use it for liveness so a browser restart does not get the pod killed).
- `/readyz` and `/health` answer 503 when no browser instance is healthy — use them for readiness and load balancer checks.
- `GET /api/v1/system/stats` exposes restart and error counters; alert on `surfmonkey_browser_restarts_total` increasing.

## What is not persisted

Sessions, pages, jobs, results, buffers and metrics are in memory. A restart of the process loses them. This is deliberate: Surfmonkey is a stateless worker from the perspective of your architecture; durable queues and stores belong to the systems around it.
