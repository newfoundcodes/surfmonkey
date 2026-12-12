---
title: Observability
description: Health and readiness probes, Prometheus metrics with a Grafana dashboard and alert rules, OpenTelemetry tracing, Server-Timing, structured logs with sampled request bodies, profiling a running server and the system endpoints for live inspection.
sidebar:
  order: 1
keywords: [observability, monitoring, prometheus, alerts, logs, health checks, grafana, opentelemetry, tracing, otlp, jaeger, tempo, server-timing, pprof, profiling]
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
| `surfmonkey_http_request_bytes_total`, `surfmonkey_http_response_bytes_total` | Bandwidth in and out per operation |
| `surfmonkey_responses_aborted_total{operation}` | Responses cut off after they had started, because a large document could not be read to its end or the client stopped reading: the client saw an incomplete transfer. The log line `response cut off` says why, and a browser that restarted at the same time (`surfmonkey_browser_restarts_total`) is the usual reason |
| `surfmonkey_browser_slot_wait_seconds` | Queueing before the browser — the saturation signal |
| `surfmonkey_browser_slots_in_use`, `surfmonkey_browser_slots_capacity`, `surfmonkey_browser_slot_queue_length` | Concurrency against what the instance offers, and who is waiting |
| `surfmonkey_navigation_duration_seconds{wait_until}`, `surfmonkey_navigations_outcome_total{wait_until,outcome}` | How long pages take to reach the requested event and how often they do not |
| `surfmonkey_sessions_active`, `surfmonkey_sessions_capacity`, `surfmonkey_browser_pages_open` | Open resources (leaks show as a slow climb) |
| `surfmonkey_browser_instances_healthy` | Pool health |
| `surfmonkey_browser_warm_pages`, `surfmonkey_browser_warm_page_hits_total`, `surfmonkey_browser_warm_page_misses_total` | Ready pages (`browser.warmPages`) and how often a one-shot request found one; a lot of misses means the setting is below what arrives together |
| `surfmonkey_browser_restarts_total` | Crashes / OOM kills |
| `surfmonkey_browser_instance_rss_bytes{browser}`, `surfmonkey_browser_instance_cpu_seconds_total{browser}` | Memory and CPU of each browser process tree (Linux): which process grows |
| `surfmonkey_browser_errors_total` | Failed browser operations |
| `surfmonkey_ready`, `surfmonkey_draining` | Whether `/readyz` answers 200, and whether the node is draining for a rolling deploy |
| `surfmonkey_rate_limited_total`, `surfmonkey_auth_failures_total` | Abuse and misconfiguration |
| `surfmonkey_quota_exceeded_total{tenant}`, `surfmonkey_tenant_requests_total{tenant}` | Which tenant is at its quota, who generates the load |
| `surfmonkey_url_policy_denials_total{reason}` | URLs the policy refused, by rule: probing and too-tight allow-lists show here |
| `surfmonkey_jobs_queued`, `surfmonkey_jobs_running`, `surfmonkey_jobs_workers` | Job backlog against the workers |
| `surfmonkey_jobs_queue_latency_seconds`, `surfmonkey_jobs_run_duration_seconds{type,outcome}`, `surfmonkey_jobs_finished_total{type,outcome}` | How long jobs wait, how long they run, how they end |
| `surfmonkey_webhook_deliveries_total{outcome}` | Callbacks delivered, failing (retried) and abandoned |
| `surfmonkey_outbound_requests_total`, `surfmonkey_outbound_connections_opened_total` | Requests the server sends by itself (webhooks and the header and footer templates of PDFs) and the connections opened for them; the rates should be far apart, and when they are not the receivers close their connection after each answer (see [Connections for webhooks and templates](/operations/performance-tuning/#connections-for-webhooks-and-templates)) |
| `surfmonkey_cache_requests_total{operation,result}`, `surfmonkey_cache_entries`, `surfmonkey_cache_bytes`, `surfmonkey_cache_evictions_total{reason}` | What the [render cache](/configuration/cache/) did with each request (`hit`, `miss`, `refresh`, `bypass`), what it holds and why answers left it; the share of hits is `hit / (hit + miss + refresh)`, and nothing is counted while `cache.enabled` is off |
| `surfmonkey_resource_guard_tripped`, `surfmonkey_disk_free_bytes{path}`, `surfmonkey_directory_used_bytes{path}`, `surfmonkey_browser_rss_bytes` | Disk and memory pressure and what the download and data directories hold; the guard holds work back while tripped |
| `surfmonkey_breaker_open_hosts`, `surfmonkey_breaker_trips_total`, `surfmonkey_breaker_refused_total` | Target hosts that keep failing and are being short-circuited |
| `surfmonkey_egress_url_denied_total`, `surfmonkey_egress_redirects_cut_total`, `surfmonkey_egress_oversize_total`, `surfmonkey_egress_credentials_stripped_total` | What target sites tried to make the browser do and were stopped from: redirects and frames refused by the URL policy, chains cut at `limits.maxRedirects`, responses over `limits.maxResourceBytes`, requests sent to third parties without the client's credentials |
| `go_*`, `process_*` | The Go runtime and the server process, under the names the Prometheus client library uses, so existing Go dashboards apply: goroutines, heap, GC, CPU, resident memory, file descriptors |

Counters are exposed with the counter type and end in `_total`, no label is called `instance` or `job` (Prometheus sets those on every target), and a test keeps it so. The per-process series carry a `browser` label with the index of the Chromium process.

### Alerts

`packaging/observability/prometheus-alerts.yml` has 22 alert rules: availability (down, nothing ready, no healthy browser, restart loops, resource guards, a drain that never ends), errors and saturation (5xx ratio, slot queueing, navigation failures), jobs (backlog, failures, abandoned webhooks), capacity (sessions, disk, file descriptors) and security (authentication failures, rate limiting, URL-policy denials, short-circuited hosts, quotas). Each has a severity and a `runbook_url` that points at its section of [Alerts and runbooks](/operations/alerts/), with what to check first and how to fix it.

```yaml
# prometheus.yml
rule_files:
  - /etc/prometheus/rules/surfmonkey-alerts.yml
```

`502` and `504` describe the sites being rendered as much as the server, so `SurfmonkeyHighErrorRatio` explains how to tell them apart; alert on `navigation_failed` separately if your clients render sites you do not control.

### Grafana dashboard

`packaging/observability/grafana-dashboard.json` is a dashboard for Grafana 10 and later: 51 panels in seven rows — overview, traffic, latency (percentiles, p95 by operation, slot wait, navigation time and a latency heatmap), browser pool (slots, pages, memory and CPU per process, restarts), sessions and jobs (with the webhook deliveries and the connections that they use), limits and security, and host resources. It has three variables (data source, `job`, `instance`), links to these guides and annotations for server restarts and drains. Import it under **Dashboards → New → Import** or provision it from a file; nothing in it needs editing. The Linux packages install it, with the rules, under `/usr/share/doc/surfmonkey/observability/`. A test checks that every query names metrics the server really exposes, so the files do not drift when metrics change.

## Tracing with OpenTelemetry

```yaml
telemetry:
  tracing:
    enabled: true
    exporter: otlp                # otlp (HTTP, :4318), otlp-grpc (:4317), stdout, none
    endpoint: otel-collector:4318 # empty: OTEL_EXPORTER_OTLP_* variables, then the exporter's default
    insecure: true                # plain HTTP/gRPC to a collector on a private network
    sampleRatio: 0.1              # new traces; a caller's sampled trace is always recorded
    serviceName: surfmonkey
    attributes:
      deployment.environment: production
    headers:
      authorization: "Bearer ${OTEL_TOKEN}"
```

With tracing on, every request becomes a trace that Jaeger, Tempo, Honeycomb, Datadog or any other OTLP backend can show:

```text
POST /api/v1/screenshot            (server, 1.84 s)
├─ slot.wait                        0.01 s
├─ browser.navigate                 1.42 s   url=https://example.com/  wait_until=networkidle
└─ browser.screenshot               0.38 s   format=png  bytes=48213
```

| Span | Kind | Attributes |
| --- | --- | --- |
| `<operation id>` (for example `screenshot`) | server | `http.request.method`, `url.path`, `http.response.status_code`, `client.address`, `user_agent.original`, `surfmonkey.request_id`, `surfmonkey.operation`, `surfmonkey.node`, `surfmonkey.caller` and `surfmonkey.caller.kind`, `surfmonkey.tenant`; status `Error` for 5xx |
| `slot.wait` | internal | `surfmonkey.client`, `surfmonkey.slot.wait_ms`: the time spent queueing for a browser slot |
| `browser.navigate` | internal | `url.full` (credentials removed), `surfmonkey.wait_until`, `http.response.status_code`, `surfmonkey.redirects`, `surfmonkey.nav_ms`, `surfmonkey.final_url`, `surfmonkey.page`, `surfmonkey.session` |
| `browser.screenshot`, `browser.pdf` | internal | `surfmonkey.format`, `surfmonkey.bytes` and, for screenshots, `surfmonkey.full_page`, `surfmonkey.width`, `surfmonkey.height` |
| `step.<type>` | internal | One span per automation step: `surfmonkey.step.index`, `surfmonkey.step.name`; a slow script shows which step |
| `job.run` | consumer | `surfmonkey.job`, `surfmonkey.job.type`, `surfmonkey.job.attempt`, `surfmonkey.result_bytes`; a child of the span of the request that submitted the job |

**Propagation.** An incoming [W3C `traceparent`](https://www.w3.org/TR/trace-context/) header is honoured: the request continues the caller's trace and, when the caller sampled it, is always recorded. This works even with tracing disabled — the header is echoed. Every response carries `X-Trace-ID` and a `traceparent` for the server span, problem documents carry `traceId` and every request log line has a `traceId` attribute, so a trace id found in any one of them finds the other three.

**Jobs and webhooks.** A job stores the `traceparent` of the request that submitted it, so the run, even after a restart or on another node, is a span in the same trace, and the webhook that reports the result carries the same trace id in its `traceparent` header.

**Target sites.** `telemetry.tracing.propagateToTargets: true` also sends `traceparent` with the browser's document requests to the site being rendered (the page, its redirects and its same-site frames; never third-party frames), so your own services, when they are the pages being rendered, join the trace of the render. It is off by default because it tells every site you render your trace ids.

`exporter: stdout` prints the spans as JSON on stderr, which is enough to see what a request looks like before a collector exists. `GET /api/v1/capabilities` reports the active exporter in `tracing` and lists `tracing` and `server-timing` under `features`. The [configuration reference](/configuration/logging-metrics-docs/#tracing) has every key.

## Server-Timing

Every response that goes through the browser carries a [`Server-Timing`](https://developer.mozilla.org/docs/Web/HTTP/Headers/Server-Timing) header that splits the time:

```http
Server-Timing: slot;dur=12.4, setup;dur=31.0, nav;dur=1420.7, capture;dur=378.2, total;dur=1842.3
```

| Phase | What it covers |
| --- | --- |
| `slot` | Waiting for a browser slot |
| `setup` | Creating the session and page and applying emulation and request settings |
| `nav` | The navigation, up to the requested wait strategy |
| `steps` | Automation steps and actions after the navigation |
| `capture` | Everything after the navigation that is left: the screenshot, PDF or text extraction itself |
| `total` | The whole request |

Browsers show the phases in the Network panel of their developer tools and `curl -sD- -o /dev/null` prints them, so a slow render can be blamed on the queue, the target site or the capture without a trace backend.

## Slow and failing request samples

A `5xx` or a slow request is hard to reproduce from a log line that has only the path. With sampling, the server keeps the first bytes of each request body and writes them, redacted, when the request turns out slow or fails:

```yaml
logging:
  sampling:
    enabled: true
    slowThreshold: 10s   # requests slower than this are candidates
    slowRate: 1          # fraction of slow requests logged
    failureRate: 1       # fraction of 5xx requests logged
    maxBodyBytes: 4096   # how much of each body is kept
```

```json
{"level":"WARN","msg":"request sample","reason":"failure","method":"POST","path":"/api/v1/screenshot","operation":"POST /api/v1/screenshot","status":503,"durationMs":30012,"requestId":"4d1c8a2f9e7b","ip":"10.0.0.7","traceId":"4bf92f3577b34da6a3ce929d0e0e4736","body":"{\"url\":\"https://example.com/\",\"headers\":{\"Authorization\":\"***\"}}","bodyBytes":212,"bodyTruncated":false}
```

The request line (`method`, `path`, `operation`, `status`, `durationMs`) comes with the `requestId` and `traceId` of the request and, redacted, its query string and the head of its body. Values under keys that hold secrets (`authorization`, `cookie`, `password`, `token`, `apiKey`, `credentials`, `callbackSecret` and keys that end like them) are replaced by `***`, credentials inside URLs are masked and long strings are shortened to their length. A body cut at `maxBodyBytes` has `bodyTruncated: true` and its full size in `bodyBytes`. `surfmonkey_request_samples_total{reason}` counts the samples (`slow` or `failure`), so a flood of them is itself visible.

## Profiling a running server

`/debug/pprof` serves Go's profiling endpoints to callers with the admin scope (the same authentication, audit and logging as any admin route; it is not part of the OpenAPI document). `surfmonkey profile` fetches from it:

```sh
surfmonkey profile cpu --seconds 30 -o cpu.pprof          # where the CPU goes
surfmonkey profile heap --text                            # live allocations, printed
surfmonkey profile goroutine --text                       # a leak shows as a stack that repeats
surfmonkey profile trace --seconds 5 -o run.trace         # scheduler and GC timeline
go tool pprof -http=:8080 cpu.pprof
```

Kinds are `cpu`, `heap`, `allocs`, `goroutine`, `block`, `mutex`, `threadcreate` and `trace`. The command reads the address and the admin key from the configuration, `SURFMONKEY_URL` and `SURFMONKEY_ADMIN_KEY`, or `--url` and `--key`. Turn the endpoints off with `telemetry.pprof.enabled: false`; they are on by default because only admins reach them and a profile is the first thing a bug report needs. These profile the Go server — the browser processes are separate; see the per-process memory and CPU metrics for those.

## Logs

One line per request plus operational events, as text (default) or JSON:

```json
{"time":"2026-11-18T10:00:00Z","level":"INFO","msg":"request","method":"POST","path":"/api/v1/screenshot","status":200,"bytes":23811,"durationMs":611,"ip":"10.0.0.7","requestId":"4d1c8a2f9e7b","traceId":"4bf92f3577b34da6a3ce929d0e0e4736","ua":"curl/8.5.0"}
{"time":"2026-11-18T10:00:03Z","level":"WARN","msg":"upstream failure","requestId":"a1b2…","code":"navigation_failed","status":502,"path":"/api/v1/pdf","detail":"navigation to https://… failed: net::ERR_NAME_NOT_RESOLVED"}
{"time":"2026-11-18T10:05:00Z","level":"ERROR","msg":"browser process exited unexpectedly","instance":0}
{"time":"2026-11-18T10:05:02Z","level":"INFO","msg":"browser process restarted","instance":0,"attempt":1}
{"time":"2026-11-18T10:10:00Z","level":"INFO","msg":"session expired","session":"s_8f1c…","idle":"10m0s"}
```

- Correlate with clients through `requestId` (the `X-Request-ID` header; clients may supply their own) and with traces through `traceId`, which is present whenever the request carried or started a trace.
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
| `GET /debug/pprof/` (admin) | Go profiles; `surfmonkey profile` wraps it |

```sh
watch -n2 'curl -s localhost:9876/api/v1/system/stats | jq "{slots, sessions, engine: .engine | {pagesOpened, navigations, errors, restarts}}"'
```

## Following one request

1. Client sends `X-Request-ID: order-7781-render` (and, if it traces, a `traceparent`).
2. Server logs the request line and any `upstream failure`/`error` entries with that id, and a `traceId` when there is a trace.
3. The response carries `X-Request-ID`, `X-Trace-ID` and `Server-Timing`; problem documents carry `requestId`, `traceId` and a `runbook` link for their code.
4. Jobs reuse the job id as request id for their execution (`job_…`) and continue the trace of the request that submitted them, so a failed job's logs and spans are one search away.
