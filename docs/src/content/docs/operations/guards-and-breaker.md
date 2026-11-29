---
title: Guards and circuit breaker
description: How the resource guards turn a full disk, an exhausted /dev/shm or bloated browser processes into a readiness failure and clean 503s instead of broken renders, and how the per-host circuit breaker stops a render farm from hammering a site that keeps failing.
sidebar:
  order: 5
keywords: [resource guards, free disk, dev shm, browser rss, readiness, insufficient_resources, circuit breaker, host_circuit_open, half-open, cooldown]
---

Two protections run inside the server. The **resource guards** watch the machine and refuse new browser work while disk, shared memory or browser memory are short, so a render farm fails fast and visibly instead of producing half-written PDFs and crashing tabs. The **circuit breaker** watches the hosts the browser navigates to and short-circuits one that keeps failing, so a dead partner site costs a few milliseconds per request instead of a full timeout and a browser slot. Both are on by default with conservative thresholds and both have admin endpoints and metrics.

## Resource guards

```yaml
limits:
  guards:
    enabled: true
    interval: 5s
    minFreeDiskBytes: 268435456    # 256 MiB on every watched directory
    minFreeDiskPercent: 0          # or a share of the filesystem
    minFreeShmBytes: 16777216      # /dev/shm (Linux), where Chromium keeps shared memory
    maxBrowserRssMb: 0             # resident memory of all browser processes together
    paths: ["/var/lib/surfmonkey/uploads"]
```

Every `interval` a sampler measures free space on the download directory, the [data directory](/configuration/overview/#data-directory), the directory the embedded browser is unpacked into and each extra path, free space on `/dev/shm` (Linux, when it exists), and the summed RSS of the browser process trees. Crossing a threshold trips the guard; dropping back below clears it (there is no hysteresis beyond the interval, so leave some margin between the threshold and the level your workload normally reaches). While tripped:

| Signal | Behaviour |
| --- | --- |
| `GET /readyz` | `503` with `checks.resources` naming the reason (`data: 120.0 MiB free on /var/lib/surfmonkey, minimum 256.0 MiB`); `/livez` stays `200`, so orchestrators stop routing but do not restart the process |
| New browser work | One-shot renders, session and page creation, navigation and job submission answer `503 insufficient_resources` with `Retry-After` and the reasons in `details`; requests that only read state, close things or act on an already open page still work |
| Job workers | Pause (`paused: true` in `GET /api/v1/jobs/stats`); queued jobs stay queued and start when the guard clears |
| Metrics | `surfmonkey_resource_guard_tripped` is `1`, `surfmonkey_disk_free_bytes{path}` / `surfmonkey_disk_total_bytes{path}` and `surfmonkey_browser_rss_bytes` carry the numbers |
| Health | `GET /health` reports `checks.resources` and `status: degraded` |

```sh
curl -s -H "X-API-Key: $ADMIN" localhost:9876/api/v1/admin/resources          # last sample, thresholds, reasons
curl -s -X POST -H "X-API-Key: $ADMIN" localhost:9876/api/v1/admin/resources/sample   # take a sample now
```

Why these three: downloads and job results fill disks quietly; containers ship a 64 MiB `/dev/shm` by default and Chromium crashes tabs when it is full (run with `--shm-size` or `browser.flags: [--disable-dev-shm-usage]` as well); and browser memory grows with leaky pages until the kernel kills a process mid-render. The guards do not fix any of that — `browser.recycleAfterPages`, `browser.maxRssMb` and short session TTLs do — but they make it visible and keep the failure clean. Where there is no `/dev/shm` (Windows, macOS) that check is simply absent.

## Circuit breaker

```yaml
limits:
  breaker:
    enabled: true
    window: 1m              # sliding window of outcomes per host
    minRequests: 20         # navigations in the window before a host may trip
    failureRatio: 0.75      # share of failures that trips it
    cooldown: 30s           # first open period; doubles per consecutive trip
    maxCooldown: 10m
    halfOpenProbes: 1       # trial navigations after the cooldown
    countServerErrors: true # HTTP 5xx documents count as failures
    exemptHosts: ["*.internal.example"]
```

Every navigation reports its outcome to the breaker: a network error (`net::ERR_NAME_NOT_RESOLVED`, `ERR_CONNECTION_REFUSED`, …), a timeout before the document arrived, or a document answered with HTTP 5xx counts as a failure; anything after the document arrived — a selector that never shows up, a `waitForFunction` that stays false — does not, nor do rendered `html` documents or requests the URL policy rejected. Once a host has `minRequests` navigations in the window and `failureRatio` of them failed, its circuit **opens**:

```mermaid
stateDiagram-v2
    [*] --> closed
    closed --> open: failures / requests ≥ failureRatio<br/>(≥ minRequests in window)
    open --> halfopen: cooldown elapsed
    halfopen --> closed: probe succeeded
    halfopen --> open: probe failed<br/>(cooldown × 2, ≤ maxCooldown)
    open --> closed: DELETE /admin/breaker/{host}
    closed --> open: POST /admin/breaker/{host}/trip
```

While open, navigations to the host are refused before the browser is involved:

```http
HTTP/1.1 503 Service Unavailable
Retry-After: 27
Content-Type: application/problem+json

{
  "code": "host_circuit_open",
  "detail": "navigations to api.partner.example are short-circuited after repeated failures; retry in 27s",
  "details": { "host": "api.partner.example", "retryAfterMs": 26410, "since": "2026-11-21T09:12:03Z", "trips": 2, "manual": false, "lastFailure": "net::ERR_CONNECTION_TIMED_OUT" }
}
```

After the cooldown the circuit is **half-open**: `halfOpenProbes` navigations are let through while the others are still refused; one success closes the circuit and clears the history, one failure opens it again with twice the cooldown (capped at `maxCooldown`). Hosts are keyed by name and port (`:80` and `:443` are dropped), so `shop.example` and `shop.example:8443` are tracked apart.

### Operating it

```sh
curl -s -H "X-API-Key: $ADMIN" localhost:9876/api/v1/admin/breaker | jq '.hosts[] | {host, state, failureRate, trips, until, lastFailure}'
curl -s -X DELETE -H "X-API-Key: $ADMIN" localhost:9876/api/v1/admin/breaker/api.partner.example        # close now
curl -s -X POST -H "X-API-Key: $ADMIN" localhost:9876/api/v1/admin/breaker/shop.example/trip -H 'Content-Type: application/json' -d '{"duration":"15m"}'  # spare a site during its incident
curl -s -X DELETE -H "X-API-Key: $ADMIN" localhost:9876/api/v1/admin/breaker                            # forget every host
```

`surfmonkey_breaker_open_hosts` (gauge), `surfmonkey_breaker_trips_total`, `surfmonkey_breaker_short_circuits_total` (navigations refused) and `surfmonkey_breaker_refused_total` (requests answered `host_circuit_open`) are the metrics; a trip is logged with the host and the reason of the last failure.

### Tuning

- A crawler that visits thousands of distinct, often dead hosts: raise `minRequests` so a handful of failures on a rarely visited host does not trip it, or disable the breaker — it only saves time when the same host is hit again within the cooldown.
- A render farm that hits a few partner APIs: lower `minRequests` (5–10) and `failureRatio` (0.5) so an outage is detected within seconds, and list hosts that must always be tried under `exemptHosts`.
- Sites that answer `503` while they warm caches: set `countServerErrors: false` so only network errors and timeouts count.
- Short client timeouts inflate the failure rate of slow but healthy sites; a `timeout` of a few seconds against a site that needs ten will open its circuit. Give such hosts a realistic timeout or exempt them.

The breaker is per node; a cluster's nodes trip independently (they see different samples). `GET /api/v1/capabilities` lists `circuit-breaker` in `features` when it is enabled.
