---
title: Alerts and runbooks
description: The Prometheus alert rules shipped with Surfmonkey, how to load them, and for every alert what it means, what to check first and how to fix it.
sidebar:
  order: 2
keywords: [alerts, prometheus, alertmanager, runbook, on-call, grafana, monitoring]
---

`packaging/observability/prometheus-alerts.yml` holds 22 alert rules over the [metrics](/reference/metrics/) every instance exposes. They are starting points: each alert has a `severity` label, a one-line summary and a `runbook_url` that points at its section below.

## Load the rules

Copy the file next to your Prometheus configuration (the Linux packages install it under `/usr/share/doc/surfmonkey/observability/`) and reference it:

```yaml
# prometheus.yml
rule_files:
  - /etc/prometheus/rules/surfmonkey-alerts.yml

scrape_configs:
  - job_name: surfmonkey
    static_configs:
      - targets: ["surfmonkey-1:9876", "surfmonkey-2:9876"]
```

```sh
promtool check rules /etc/prometheus/rules/surfmonkey-alerts.yml
```

The rules assume the scrape job is named `surfmonkey` — only `SurfmonkeyDown` and `SurfmonkeyRestartLoop` select on it; rename the job there if yours differs. Every other rule works on the metric names alone and fires per instance. If `/metrics` is protected (`metrics.requireAuth`), give the scrape job a bearer token.

| Severity | Meaning | Suggested route |
| --- | --- | --- |
| `critical` | Nothing can render, or the instance is gone | Page someone |
| `warning` | Degraded or heading for a limit | Ticket or chat, during working hours |
| `info` | Worth a look, rarely urgent | Dashboard or weekly review |

The [Grafana dashboard](/operations/observability/#grafana-dashboard) shows the same series; its annotations mark restarts and drains.

## Availability

### SurfmonkeyDown

`up{job="surfmonkey"} == 0` for 2 minutes. **Critical.**

Prometheus cannot scrape the instance: the process is down, the host is unreachable or `/metrics` needs a key.

- From the Prometheus host, `curl -s http://HOST:9876/livez` tells a dead process from a network problem.
- Read the exit reason: `systemctl status surfmonkey`, `journalctl -u surfmonkey -n 100`, or `docker logs`.
- A `401` from `/metrics` means `metrics.requireAuth` is on: give the scrape job a bearer token.

### SurfmonkeyNoReadyInstances

`sum(surfmonkey_ready) == 0` for 2 minutes. **Critical.**

Every instance answers `/readyz` with 503, so a load balancer has nowhere to send work. `GET /health` on an instance names the cause under `checks`: no healthy browser, a drain in progress, or a [resource guard](/operations/guards-and-breaker/#resource-guards).

- Start with the instance-level alerts that fire alongside this one: `SurfmonkeyNoHealthyBrowser`, `SurfmonkeyResourceGuardTripped`, `SurfmonkeyStuckDraining`.
- After a rolling deploy, check that the new instances finished starting before the old ones began to drain.

### SurfmonkeyNoHealthyBrowser

`surfmonkey_browser_instances_healthy == 0` for 2 minutes. **Critical.**

No Chromium process answers, so new work is refused with `503 browser_unavailable`. The server restarts a dead browser by itself; this alert means it does not stay up.

- `surfmonkey doctor` prints the exact failure (missing libraries, an unwritable profile directory, a blocked sandbox).
- Look for `browser process exited unexpectedly` in the log and `dmesg | grep -i oom` for kernel kills.
- In a container, give `/dev/shm` at least 1 GB (`docker run --shm-size=1g`) or pass `--disable-dev-shm-usage` in `browser.args`.

### SurfmonkeyBrowserRestarting

`increase(surfmonkey_browser_restarts_total[15m]) > 3`. **Warning.**

The browser crashes or is killed repeatedly while the server stays up; requests that were running on it fail with `session_closed` or `browser_unavailable`.

- Out-of-memory kills are the usual cause: compare `surfmonkey_browser_instance_rss_bytes` before each restart and lower `security.maxConcurrentRequests` or set `limits.guards.maxBrowserRssMb`.
- A page that crashes the renderer shows up as `Target crashed` in the log; the request id names the URL.
- If the host is short of memory, lower `browser.poolSize` or `security.maxConcurrentRequests`, or set `browser.recycleAfter` to restart processes before they grow.

### SurfmonkeyRestartLoop

`changes(process_start_time_seconds{job="surfmonkey"}[30m]) >= 3`. **Warning.**

The server process restarted three times in half an hour: a crash loop, a failing health check that makes the orchestrator kill it, or an out-of-memory kill of the whole container.

- `kubectl describe pod` or `docker inspect` shows the last exit code and reason (`OOMKilled`, `Error`).
- The first log lines after each start say what failed; configuration errors exit immediately with the offending key.
- Probes that are too strict kill a busy instance: point liveness at `/livez` only, never at `/readyz`.

### SurfmonkeyResourceGuardTripped

`surfmonkey_resource_guard_tripped == 1` for 5 minutes. **Warning.**

Free disk, `/dev/shm` or browser memory is below its threshold. `/readyz` fails and new browser work answers `503 insufficient_resources` until it recovers. `GET /api/v1/admin/resources` shows which path or limit tripped and the numbers.

- Free space: downloads, recordings and job results accumulate under `browser.downloadDir` and the data directory; `surfmonkey_directory_used_bytes` shows which.
- Raise the threshold only after freeing space; lower it deliberately with `limits.guards.minFreeDiskBytes`.
- See [Guards and breaker](/operations/guards-and-breaker/) for the thresholds.

### SurfmonkeyStuckDraining

`surfmonkey_draining == 1` for 30 minutes. **Warning.**

A drain refuses new work so a node can leave rotation. It should end in a shutdown or a resume.

- `GET /api/v1/admin/drain` shows the reason and how long the grace period has left.
- If the deploy was abandoned, `DELETE /api/v1/admin/drain` turns readiness back on.
- A drain without `shutdown` or `closeSessions` waits for the sessions to end on their own; start it with `closeSessions: true` or `shutdown: true` to bound it. See [Scaling](/deployment/scaling/#draining-a-host).

## Errors and saturation

### SurfmonkeyHighErrorRatio

More than 5% of the requests of an instance answer 5xx over 10 minutes, with at least 0.1 requests per second. **Warning.**

`500` and `503` describe the server; `502` and `504` describe the sites being rendered as much as the server. The error code decides what to do.

- Search the log for `upstream failure` and group by `code`: `navigation_failed` and `timeout` point at targets, `browser_unavailable` at capacity, `internal_error` at a bug.
- Every problem document carries a `runbook` link and a `traceId`; the [error catalogue](/reference/error-codes/) lists what to do per code.
- A single customer's bad URLs can dominate a quiet instance; `surfmonkey_http_requests_total` by `operation` shows where.

### SurfmonkeySlotQueueing

The 95th percentile of `surfmonkey_browser_slot_wait_seconds` is above 2 seconds for 10 minutes. **Warning.**

Requests queue for a browser slot: the instance is saturated. Users see slow responses and, past `security.queueTimeout`, `503 browser_unavailable`.

- Compare `surfmonkey_browser_slots_in_use` with the capacity; if every slot is busy, add instances or raise `security.maxConcurrentRequests` when memory allows.
- A few slow pages can hold all the slots: look at the p95 by operation and at `surfmonkey_navigation_duration_seconds` by `waitUntil`.
- `security.maxConcurrentPerClient` stops one caller from taking every slot. See [concurrency and limits](/concepts/concurrency-and-limits/).

### SurfmonkeySlotsSaturated

Slots in use average above 90% of the capacity for 15 minutes. **Warning.**

There is no headroom for a burst, even if nothing queues yet. Plan capacity before `SurfmonkeySlotQueueing` fires.

- Add an instance behind the load balancer, or raise `security.maxConcurrentRequests` and `browser.poolSize` together on a bigger host.
- Move bulk work to [jobs](/guides/jobs/) so interactive requests keep their slots.

### SurfmonkeyNavigationFailures

More than 30% of the navigations of an instance fail over 15 minutes, with at least 0.05 navigations per second. **Info.**

Pages do not load: the failures are DNS, TLS, a proxy or egress problem, or the sites being rendered are down.

- `surfmonkey_navigations_outcome_total` by `wait_until` and the `details.navigation.errorText` of failing responses name the network error (`net::ERR_NAME_NOT_RESOLVED`, `net::ERR_CERT_AUTHORITY_INVALID`, …).
- From the host, `curl -sI https://example.com` tests DNS and egress without the browser; check `browser.proxy` and the container's resolver.
- See [Troubleshooting](/operations/troubleshooting/#captures).

## Jobs

### SurfmonkeyJobsBacklog

More than 100 jobs are queued for 15 minutes. **Warning.**

Jobs arrive faster than the workers finish them. Latency of jobs grows with the queue.

- `surfmonkey_jobs_running` against `surfmonkey_jobs_workers` says whether every worker is busy; raise `jobs.workers` or add worker nodes with the Redis queue.
- `surfmonkey_jobs_queue_latency_seconds` shows how long jobs wait; a few slow jobs ahead of many fast ones is a reason to submit them with a `priority`.
- See [Jobs](/guides/jobs/).

### SurfmonkeyJobFailures

More than 20% of the finished jobs of an instance failed over 15 minutes, with at least 0.01 jobs per second. **Warning.**

Look at the failures themselves: `GET /api/v1/jobs?status=failed` returns the problem document of each, with its `code`, `runbook` and `traceId`.

- `surfmonkey_jobs_finished_total` by `type` shows whether one kind of job fails.
- A burst after a restart is `interrupted` jobs; resubmit them.

### SurfmonkeyWebhooksAbandoned

At least one webhook delivery gave up in the last hour. **Warning.**

The callback endpoint was unreachable or kept failing until `jobs.callbackRetries` ran out. The result is still available through `GET /api/v1/jobs/{id}`; only the push was lost.

- Check the callback URL and its TLS certificate from the server's network; `surfmonkey_webhook_deliveries_total` by `outcome` shows the failure rate before the give-up.
- Re-deliver by fetching the job result, or resubmit with a working callback.

## Capacity

### SurfmonkeySessionsNearLimit

Sessions in use exceed 90% of `sessions.max` for 10 minutes. **Warning.**

Sessions that are never closed pile up until new ones are refused with `429 limit_exceeded`.

- `GET /api/v1/admin/sessions` lists every session with its pages and expiry; clients that create a session per request and never close it are the usual cause.
- Lower `sessions.defaultTtl` so idle sessions expire sooner; raise `sessions.max` only if the memory is there.
- See [Sessions](/guides/sessions/#lifecycle-and-cleanup).

### SurfmonkeyDiskLow

Less than 10% of a watched filesystem is free for 10 minutes. **Warning.**

Downloads, recordings, job results or Chromium's own files fill the disk; the label `path` says which directory (`downloads`, `data`, `browser`, `shm`). The resource guard starts refusing work at its threshold.

- `surfmonkey_directory_used_bytes` by `path` shows what Surfmonkey itself holds; clear old downloads and job results, or move `jobs.results` to S3.
- A small `shm` is the container's `/dev/shm`: raise `--shm-size`.

### SurfmonkeyFileDescriptorsHigh

An instance uses more than 80% of its open-file limit for 10 minutes. **Warning.**

Many concurrent pages and connections need many descriptors; a leak shows as a climb that never falls.

- Raise `LimitNOFILE` in the systemd unit (the packaged unit sets 65536) or `--ulimit nofile` for containers.
- `process_open_fds` flat at a high level means the limit is too low for the traffic; a steady climb means a leak: report it with a goroutine profile (`surfmonkey profile goroutine`).

## Security and limits

### SurfmonkeyAuthFailures

More than 2 requests per second are rejected for bad credentials for 10 minutes. **Warning.**

A client with a revoked or expired key, or someone guessing keys.

- The [audit log](/operations/audit-log/) records the source address and key name of each failure.
- Rotate the key if it leaked; block the address at the proxy if it is guessing.

### SurfmonkeyRateLimited

More than one request per second is answered with `429 rate_limited` for 15 minutes. **Info.**

One client is over its rate limit for a sustained period.

- `surfmonkey_tenant_requests_total` by `tenant` shows who; give that client a higher limit or ask it to honour `Retry-After`.
- See [Rate limiting](/api/authentication/#rate-limiting).

### SurfmonkeyURLPolicyDenials

More than 20 URLs were refused for one reason in 10 minutes. **Info.**

A client keeps asking for URLs the policy refuses: probing for internal addresses, or an allow-list that is too tight for what it needs.

- The `reason` label says which rule (`private_network`, `scheme`, `not_allowed`, …); the request log has the URL and the key.
- If the traffic is legitimate, add the host to `allowedHosts` for that key or tenant; never turn off `blockPrivateNetworks` to silence it. See the [URL policy](/configuration/security/#url-policy).

### SurfmonkeyHostShortCircuited

At least one target host has an open circuit for 15 minutes. **Info.**

The breaker stopped navigating to hosts that keep failing, so they do not occupy slots.

- `GET /api/v1/admin/breaker` lists the hosts, their failure counts and when each will be tried again.
- `DELETE /api/v1/admin/breaker/{host}` closes a circuit early once the host is back. See [Guards and breaker](/operations/guards-and-breaker/#circuit-breaker).

### SurfmonkeyQuotaExhausted

A tenant used up its daily or monthly quota in the last hour. **Info.**

Its requests answer `429 quota_exceeded` with the reset time.

- `GET /api/v1/admin/quotas/{subject}` shows the counters and when the window resets; raise the quota, or `DELETE` the counters to start a new window.
- See [Tenants and quotas](/guides/tenants-and-quotas/#when-a-window-is-exhausted).
