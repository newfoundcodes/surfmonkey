---
title: Scaling
description: Scaling a single host vertically, draining it cleanly, running several nodes behind a load balancer or surfmonkey proxy, keeping sessions routable, sharing the job queue, rate limits and quotas through Redis, separating synchronous and background traffic and measuring saturation.
sidebar:
  order: 8
keywords: [scaling, load balancing, horizontal scaling, session affinity, surfmonkey proxy, drain, rolling deploy, redis, distributed jobs, throughput, capacity]
---

## Vertical: one host

Three knobs set the ceiling of a single instance:

| Knob | Raises | Costs |
| --- | --- | --- |
| `security.maxConcurrentRequests` | Parallel browser operations | CPU and memory per concurrent page |
| `browser.poolSize` / `browser.maxPoolSize` | Chromium processes (always running / started on demand); isolation; multi-core use | ~150 MB base per process |
| `browser.maxPagesPerBrowser`, `sessions.max` | Pages/sessions kept open | Memory per idle page (50–200 MB) |

A 4-core / 8 GB machine comfortably runs `poolSize: 2` with 8–12 slots for typical pages. Beyond ~16 slots per host, process scheduling and memory bandwidth make additional slots less effective than additional hosts.

Set `browser.maxPoolSize` above `poolSize` to absorb bursts: extra processes are started when every process is full and stopped again after `browser.idleRetireAfter` of inactivity, so the baseline footprint stays small. Use `browser.maxRssMb` and `browser.recycleAfter` (or `recycleAfterPages`) to keep long-running processes lean, block resource types you do not need (`browser.blockedUrls`, per request `blockResourceTypes`), and keep `sessions.defaultTtl` short so idle sessions do not hold pages. `browser.hostRules` maps host names to addresses inside Chromium, which lets a render farm reach staging back-ends under production names without a private DNS zone. The [resource guards](/operations/guards-and-breaker/) stop a host from accepting work it cannot finish when disk or memory run short.

### Draining a host

Taking an instance out of rotation has a protocol, so rolling deployments do not kill in-flight renders or sessions:

```sh
curl -s -X POST -H "X-API-Key: $ADMIN" http://node-3:9876/api/v1/admin/drain \
  -H 'Content-Type: application/json' -d '{"gracePeriod":"5m","reason":"deploy 1.4.0","closeSessions":true,"shutdown":true}'
```

1. **Readiness flips.** `/readyz` answers `503` with `checks.drain` (and the reason), so balancers and Kubernetes stop sending new traffic. `/livez` stays `200`.
2. **New work is refused.** `POST /api/v1/sessions` and `POST /api/v1/jobs` answer `503 draining` with `Retry-After`; one-shot renders and existing sessions keep working, so clients that already hold a session finish their flow.
3. **The grace period runs.** `GET /api/v1/admin/drain` shows the remaining seconds, open sessions, in-flight operations and waiting requests; `DELETE` cancels the drain and turns readiness back on.
4. **End-of-drain actions.** With `closeSessions` the remaining sessions are closed; with `shutdown` the process stops gracefully (in-flight requests get `server.shutdownTimeout`, the job queue is persisted, sessions are snapshotted when `sessions.persistence` is on).

`SIGTERM` runs the same sequence without an API call: `server.drainDelay` is the time readiness fails before the listener closes (set it a little above your probe interval × failure threshold), `server.sessionHandoff` how long open sessions may finish before they are closed, and a second signal skips the waits. `surfmonkey_draining` is `1` throughout. Behind [`surfmonkey proxy`](#surfmonkey-proxy) the `503 draining` refusals are replayed on another node, so clients do not see them at all.

## Horizontal: several nodes

One-shot requests are stateless; put N nodes behind any load balancer (round robin or least connections) with `/readyz` as the health check. **Sessions** are bound to the node (and Chromium process) that created them, and with the default job queue so are **jobs** and their results. Every node tells clients where things live:

- every response carries `Surfmonkey-Node: <server.nodeName>` (default: host name), and session, job and health documents repeat it in `node`;
- `server.affinity.cookie` sets a cookie with the node name on session creation and on every session-scoped response for balancers that route by cookie value;
- `GET /api/v1/sessions/{id}` on the wrong node is a `404`, so a client can probe when in doubt.

Four ways to keep session traffic on the right node, from least to most infrastructure:

1. **`surfmonkey proxy`** (below) — the binary itself fronts a few nodes and routes by session and job id. Right for small clusters without a smart ingress.
2. **Cookie affinity.** Turn on `server.affinity.cookie` and let the balancer stick on it: nginx `sticky route $cookie_surfmonkey_node`, HAProxy `cookie surfmonkey_node`, Traefik `sticky.cookie.name`, the ingress-nginx `affinity: cookie` annotations. Works for browser-side and cookie-keeping clients.
3. **Path-based hashing.** Route `/api/v1/sessions/{id}/…` by hashing the session id (nginx `hash $session_id consistent` with a `map` that extracts the id; HAProxy `balance uri depth 4`; Envoy/Istio hash policies). Creation can go anywhere, but a node leaving the ring moves ids to other nodes that do not have them — fine with short sessions, confusing with long ones.
4. **Client-side routing.** Return each node's own address in `server.publicUrl` and have clients use the `Location` header of the creation response for the session's lifetime.

```mermaid
flowchart LR
    LB["Load balancer or surfmonkey proxy"] -->|"/api/v1/screenshot, /pdf, …<br/>round robin over ready nodes"| A["Render nodes<br/>N stateless instances<br/>(autoscaled)"]
    LB -->|"/api/v1/sessions/{id}/…<br/>to the node named in Surfmonkey-Node"| S["Session nodes<br/>longer TTLs, snapshots"]
    LB -->|"/api/v1/jobs/…<br/>any node with jobs.queue.backend: redis"| J["Job workers<br/>shared Redis queue"]
```

### surfmonkey proxy

```sh
surfmonkey proxy --listen 0.0.0.0:8080 \
  --node render-1=http://10.0.0.11:9876 --node render-2=http://10.0.0.12:9876 --node render-3=http://10.0.0.13:9876 \
  --affinity-cookie surfmonkey_node --health-interval 5s --timeout 3s
```

A single process, no state to manage:

- **Sessions and jobs go home.** The proxy learns `session id → node` and `job id → node` from the creation responses it relays (and from listings), routes `/api/v1/sessions/{id}/…` and `/api/v1/jobs/{id}/…` accordingly, and forgets an id after a successful `DELETE`. An id it does not know — after a proxy restart, or a session created behind its back — is resolved by asking every reachable node (`GET …/{id}` with the caller's credentials); the first `200` wins and is remembered. Nobody owning it means the client gets a node's own `404`.
- **Everything else round-robins over the ready nodes.** A node whose `/readyz` fails (draining, out of resources, browser down) is skipped for new work but still receives requests for the sessions it holds; a node that is unreachable gives its sessions a `503 node_unavailable`. The proxy answers on its own with `503 no_nodes` when no node is reachable or every one refused the request, `502 upstream_unavailable` when the node it chose did not answer, and `404 unknown_node` when `Surfmonkey-Proxy-Node` names a node it does not have; its problem documents say `"source": "surfmonkey-proxy"`.
- **Refusals are replayed.** When a node answers `503 draining`, `insufficient_resources`, `browser_unavailable` or `quota_unavailable` to a request the proxy can replay (bodies up to `--retry-body-limit`, 4 MiB), the next node gets it — so a rolling deploy or a tripped guard is invisible to clients.
- **Streams pass through**: Server-Sent Events, NDJSON, screencasts and the session WebSocket.
- **Pinning**: `Surfmonkey-Proxy-Node: render-2` on a request sends it to that node; the affinity cookie does the same for session requests.
- **Its own endpoints**: `/_proxy/status` (nodes, readiness, tracked ids, probes, retries), `/_proxy/healthz` (`200` while any node is reachable) and `/_proxy/readyz` (`200` while any node is ready) for the balancer in front of the proxy.

The proxy sets `X-Forwarded-For`, `X-Forwarded-Host` and `X-Forwarded-Proto`; list its address in `server.trustedProxies` on the nodes so rate limits, quotas and logs see the real client. It is deliberately small — no TLS termination beyond `--tls-cert/--tls-key`, no authentication of its own (the nodes authenticate), no persistence (ownership is relearned by probing). Run two behind a balancer for availability; they do not need to talk to each other. For large clusters use an ingress with cookie affinity and `jobs.queue.backend: redis` instead.

### Jobs across nodes

With the default queue a job runs on the node that accepted it, which is where its result is served; the proxy handles that routing. With `jobs.queue.backend: redis` ([configuration](/configuration/jobs/#shared-queue-across-nodes)) every node pulls from one queue in Redis: a front door can accept jobs it never runs (`jobs.workers: 0`), workers can be scaled independently, any node answers for any job, a node that dies loses its running jobs to the others after `jobs.queue.lease`, and a node that drains hands them back at once. Results then have to live in `dir` on a shared mount or in `s3`.

### Sessions across restarts

A node that restarts normally ends its sessions. `sessions.persistence.enabled: true` snapshots them at shutdown and restores them with the same ids at start ([details](/configuration/sessions/#snapshots-across-restarts)); combined with `server.sessionHandoff` it makes a rolling restart of a session node a pause rather than a reset for clients.

## Limits across replicas

Browser slots, fair queuing and `security.maxConcurrentPerClient` are enforced **per process** — each replica has its own pool, so N replicas offer N × `maxConcurrentRequests` slots and a client may hold `maxConcurrentPerClient` on each. Size the per-replica values with that multiplication in mind.

The rate limiter and the quota counters are per process by default, which means N replicas allow N times the configured rate and quota for one client. Share both through Redis:

```yaml
security:
  rateLimit:
    enabled: true
    requestsPerSecond: 10
    burst: 20
    redis:
      enabled: true
      address: redis://cache.internal:6379/0
      timeout: 50ms
      failOpen: true
  quotas:
    enabled: true
    daily: 5000
    monthly: 100000
jobs:
  queue:
    backend: redis        # reuses security.rateLimit.redis when queue.redis.address is empty
```

Every rate-limit decision is one round trip (an atomic Lua script per client key), so keep Redis close and `timeout` short; quota counters are one more round trip per counted operation. With `failOpen: true` an unreachable Redis falls back to in-process limiting and counting instead of rejecting traffic; with `false` requests are refused (`429 rate_limited`, `503 quota_unavailable`) until Redis is back, which is the stricter choice for public deployments. Tenants' own limits ([Tenants and quotas](/guides/tenants-and-quotas/)) follow the same rule. The circuit breaker and the resource guards stay per node on purpose: they describe what one node sees.

## Separating workloads

Mixing a 2-minute PDF job with 300 ms metadata lookups on the same slots gives the lookups the job's latency. Run separate deployments with tuned settings:

| Pool | Settings that differ |
| --- | --- |
| Interactive / low latency | Few slots per instance, `requestTimeout: 30s`, `queueTimeout: 5s`, `rateLimit` per key, `jobs.enabled: false` |
| Background / jobs | `jobs.workers` high, `maxOperationTimeout: 5m`, `recycleAfterPages` low, no sessions, `jobs.queue.backend: redis` to scale workers |
| Session tier | Longer TTLs, `sessions.persistence` on, `server.sessionHandoff` for rolling restarts, cookie affinity |
| Scraping | `blockedUrls` for media, small buffers, `disableEvaluate` as policy requires, the circuit breaker tuned for many hosts |

## Measuring saturation

- `surfmonkey_browser_slot_wait_seconds` — the first signal; a p95 above a few hundred milliseconds means requests are queuing.
- `surfmonkey_browser_slots_in_use` versus `security.maxConcurrentRequests`.
- `surfmonkey_http_request_duration_seconds` by operation — separates "slow sites" from "slow server".
- `surfmonkey_browser_rss_bytes` and `surfmonkey_browser_restarts_total` — OOM kills show up here before users notice; `surfmonkey_resource_guard_tripped` when a guard is holding work back.
- `503 browser_unavailable` rate — queue timeouts; scale out or raise the queue timeout. `429 quota_exceeded` and `surfmonkey_quota_exceeded_total{tenant}` tell you which tenant has outgrown its plan.
- `poolGrowths`/`poolShrinks` in `GET /api/v1/system/stats` — a pool that grows on every peak is a `poolSize` that is too small for the steady load.
- With the shared job queue: `queued`, `running` and `cluster.pending` in `GET /api/v1/jobs/stats`, the same on every node.

Autoscale on slot usage or wait time rather than CPU when you can; CPU lags because idle pages use little of it.

## Limits of scale

- Chromium is not thread-safe across tabs in a useful way; a single tab serialises its commands. Parallelism comes from more tabs, contexts, processes and hosts — never from faster calls to the same page.
- Very large single captures (10k × 20k pixels) are bounded by Chromium's memory, not by Surfmonkey; clip and stitch client-side for posters.
- Sessions never migrate between nodes while they live; snapshots move them across a restart of the same node, not to another one.
- The shared job queue is at-least-once: a node that stalls longer than the lease and resumes may run a job another node is also running. Make job side effects idempotent, or keep the per-node queue and route by job id.
