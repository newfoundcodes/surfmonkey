---
title: Observability
description: Health and readiness probes, the Prometheus metrics that matter, alert suggestions, structured logs with request ids, and the system endpoints for live inspection.
sidebar:
  order: 1
keywords: [observability, monitoring, prometheus, alerts, logs, health checks, grafana]
---

## Probes

| Endpoint | 200 when | Use |
| --- | --- | --- |
| `GET /livez` | The process serves HTTP | Liveness (never restart on browser trouble) |
| `GET /readyz` | At least one Chromium instance is healthy, no drain is in progress and no resource guard is tripped | Readiness, load balancer health checks |
| `GET /health`, `/healthz` | Same as `/readyz`, with a JSON body: version, uptime, browser health, sessions, slots, checks | Dashboards, humans, `surfmonkey health` |

```sh
curl -s localhost:9876/health | jq .
```

```json
{
  "status": "ok",
  "version": "1.0.0",
  "uptimeSeconds": 86400,
  "browser": { "healthy": true, "instances": 2, "alive": 2, "product": "Chrome/142.0.7444.52", "protocolVersion": "1.3", "openPages": 3 },
  "sessions": 2,
  "slots": { "used": 1, "total": 8 },
  "checks": { "browser": "ok", "sessions": "ok", "slots": "ok" },
  "node": "render-2",
  "time": "2026-11-18T10:00:00Z"
}
```

`checks.resources` appears while a [resource guard](/operations/guards-and-breaker/) holds new work back (and `status` is `degraded`), `checks.drain` while the node is [draining](/deployment/scaling/#draining-a-host) (`status: draining`); `node` is `server.nodeName`, the same value every response carries in `Surfmonkey-Node`.

`status` is `degraded` (still HTTP 200) when some but not all processes are alive, the session limit is reached or every slot is busy; the `checks` map says which. It is `503` only when no browser process answers.

The CLI `surfmonkey health [--url URL]` exits 0/1 accordingly and is what the container `HEALTHCHECK` runs.

## Metrics

`GET /metrics` (Prometheus text format). The complete list is in the [metrics reference](/reference/metrics/); the ones to watch:

| Metric | Why |
| --- | --- |
| `surfmonkey_http_requests_total{operation,status}` | Traffic and error rates per route pattern |
| `surfmonkey_http_request_duration_seconds` | Latency per operation (histogram) |
| `surfmonkey_browser_slot_wait_seconds` | Queueing before the browser — the saturation signal |
| `surfmonkey_browser_slots_in_use` | Instantaneous concurrency |
| `surfmonkey_sessions_active`, `surfmonkey_browser_pages_open` | Open resources (leaks show as a slow climb) |
| `surfmonkey_browser_instances_healthy` | Pool health |
| `surfmonkey_browser_restarts_total` | Crashes / OOM kills |
| `surfmonkey_browser_errors_total` | Failed browser operations |
| `surfmonkey_rate_limited_total`, `surfmonkey_auth_failures_total` | Abuse and misconfiguration |
| `surfmonkey_quota_exceeded_total{tenant}`, `surfmonkey_tenant_requests_total{tenant}` | Which tenant is at its quota, who generates the load |
| `surfmonkey_jobs_queued`, `surfmonkey_jobs_running` | Job backlog |
| `surfmonkey_draining` | 1 while the node refuses new work for a rolling deploy |
| `surfmonkey_resource_guard_tripped`, `surfmonkey_disk_free_bytes{path}`, `surfmonkey_browser_rss_bytes` | Disk and memory pressure; the guard holds work back while tripped |
| `surfmonkey_breaker_open_hosts`, `surfmonkey_breaker_trips_total`, `surfmonkey_breaker_refused_total` | Target hosts that keep failing and are being short-circuited |
| `surfmonkey_egress_url_denied_total`, `surfmonkey_egress_redirects_cut_total`, `surfmonkey_egress_oversize_total`, `surfmonkey_egress_credentials_stripped_total` | What target sites tried to make the browser do and were stopped from: redirects and frames refused by the URL policy, chains cut at `limits.maxRedirects`, responses over `limits.maxResourceBytes`, requests sent to third parties without the client's credentials |

### Alert suggestions

```yaml
groups:
  - name: surfmonkey
    rules:
      - alert: SurfmonkeyNoHealthyBrowser
        expr: surfmonkey_browser_instances_healthy == 0
        for: 2m
        labels: { severity: critical }
      - alert: SurfmonkeyBrowserRestarting
        expr: increase(surfmonkey_browser_restarts_total[15m]) > 3
        labels: { severity: warning }
      - alert: SurfmonkeySlotQueueing
        expr: histogram_quantile(0.95, sum(rate(surfmonkey_browser_slot_wait_seconds_bucket[5m])) by (le)) > 2
        for: 10m
        labels: { severity: warning }
      - alert: SurfmonkeyErrorRate
        expr: sum(rate(surfmonkey_http_requests_total{status="5xx"}[5m])) / sum(rate(surfmonkey_http_requests_total[5m])) > 0.05
        for: 10m
        labels: { severity: warning }
      - alert: SurfmonkeySessionsNearLimit
        expr: surfmonkey_sessions_active > 28     # 90% of sessions.max (32 by default)
        for: 10m
        labels: { severity: warning }
      - alert: SurfmonkeyResourceGuardTripped
        expr: surfmonkey_resource_guard_tripped == 1
        for: 5m
        labels: { severity: warning }
      - alert: SurfmonkeyHostShortCircuited
        expr: surfmonkey_breaker_open_hosts > 0
        for: 15m
        labels: { severity: info }
      - alert: SurfmonkeyStuckDraining
        expr: surfmonkey_draining == 1
        for: 30m
        labels: { severity: warning }
```

Note that `502`s include upstream failures of the *rendered sites*; alert on them separately from `500`/`503`.

### Grafana

A useful starter dashboard has rows for traffic (requests/s by operation, error ratio), latency (p50/p95/p99 by operation), browser (slots in use vs total, slot wait p95, pages open, restarts), sessions (active vs max, TTL expirations from logs) and jobs (queued, running, succeeded/failed rates). Every panel is a direct query on the metrics above.

## Logs

One line per request plus operational events, as text (default) or JSON:

```json
{"time":"2026-11-18T10:00:00Z","level":"INFO","msg":"request","method":"POST","path":"/api/v1/screenshot","status":200,"bytes":23811,"durationMs":611,"ip":"10.0.0.7","requestId":"4d1c8a2f9e7b","ua":"curl/8.5.0"}
{"time":"2026-11-18T10:00:03Z","level":"WARN","msg":"upstream failure","requestId":"a1b2…","code":"navigation_failed","status":502,"path":"/api/v1/pdf","detail":"navigation to https://… failed: net::ERR_NAME_NOT_RESOLVED"}
{"time":"2026-11-18T10:05:00Z","level":"ERROR","msg":"browser process exited unexpectedly","instance":0}
{"time":"2026-11-18T10:05:02Z","level":"INFO","msg":"browser process restarted","instance":0,"attempt":1}
{"time":"2026-11-18T10:10:00Z","level":"INFO","msg":"session expired","session":"s_8f1c…","idle":"10m0s"}
```

- Correlate with clients through `requestId` (the `X-Request-ID` header; clients may supply their own).
- 4xx are `WARN`, 5xx `ERROR`, except 502/504 which are `WARN` because they usually describe the target site rather than the server.
- `logging.level: debug` adds interception decisions, protocol errors, page lifecycle and job scheduling; `logging.browserLogging: true` streams Chromium's stderr.
- Health and metrics probes are logged only when they fail.

## Live inspection

| Endpoint | Shows |
| --- | --- |
| `GET /api/v1/system/info` | Version, start time, uptime, hostname, goroutines, memory, browser version and path, pool instances, auth mode, operation count, capabilities |
| `GET /api/v1/system/stats` | Engine counters (pages opened, navigations, screenshots, PDFs, evaluations, errors, restarts, bytes), session, slot and job statistics |
| `GET /api/v1/sessions` | Live sessions with expiry |
| `GET /api/v1/jobs?status=running` | What the workers are doing |
| `GET /api/v1/admin/sessions` (admin) | Every session including ephemeral ones, with pages |
| `GET /api/v1/admin/browser`, `…/targets` (admin) | Instances and every DevTools target — the place to spot leaked tabs |
| `GET /api/v1/admin/config` (admin) | Effective configuration, redacted |

```sh
watch -n2 'curl -s localhost:9876/api/v1/system/stats | jq "{slots, sessions, engine: .engine | {pagesOpened, navigations, errors, restarts}}"'
```

## Tracing requests end to end

1. Client sends `X-Request-ID: order-7781-render`.
2. Server logs the request line and any `upstream failure`/`error` entries with that id.
3. Problem documents carry the same `requestId`.
4. Jobs reuse the job id as request id for their execution (`job_…`), so a failed job's logs are one grep away.
