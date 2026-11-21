---
title: Tenants and quotas
description: Give each client its own named keys, defaults, allowed hosts, rate and concurrency caps and daily or monthly quotas, keep tenants' sessions and jobs apart, and read usage from the RateLimit headers and the admin API.
sidebar:
  order: 18
keywords: [tenants, multi-tenancy, quotas, daily limit, monthly limit, RateLimit header, per-key defaults, allowed hosts, hosted offering]
---

A flat list of API keys is enough for one team. When several teams, customers or products share a Surfmonkey deployment, two things are missing: settings that differ per client, and a limit on how much each client may consume over a day or a month. Tenants and quotas provide both without a second service.

## Tenants

A tenant is a named set of keys with its own defaults, host allow-list and limits ([configuration](/configuration/security/#tenants)):

```yaml
security:
  apiKeys: ["${INTERNAL_KEY}"]          # plain keys keep working as before
  quotas: { enabled: true, daily: 2000, monthly: 40000 }
  tenants:
    - name: acme
      keys: ["${ACME_KEY}"]
      allowedHosts: ["*.acme.example"]
      defaults: { viewportWidth: 1440, viewportHeight: 900, locale: en-GB, timezone: Europe/London, timeout: 45s }
      limits: { requestsPerSecond: 10, burst: 20, maxConcurrent: 4, maxSessions: 8, daily: 10000 }
      metadata: { plan: pro }
    - name: globex
      keys: ["${GLOBEX_KEY}"]
      limits: { maxConcurrent: 1, daily: 200 }
    - name: ops
      keys: ["${OPS_KEY}"]
      admin: true
```

What changes for a request that carries a tenant's key:

| Concern | Behaviour |
| --- | --- |
| Defaults | `viewport`, `deviceScaleFactor`, `userAgent`, `locale`, `timezone`, `timeout` and `waitUntil` are filled in when the request does not set them, on one-shots, sessions and pages alike |
| Hosts | Navigations, redirects, frames and intercepted requests must match `allowedHosts` (in addition to the global URL policy); anything else is `403 url_denied` |
| Rate | `limits.requestsPerSecond`/`burst` is a token bucket of the tenant's own, next to the global limiter |
| Slots | `limits.maxConcurrent` caps the browser slots the tenant holds at once (`429 too_many_concurrent`); the fair queue still rotates between waiting tenants |
| Sessions | `limits.maxSessions` and `maxPagesPerSession` cap what it keeps open; its sessions and jobs are invisible to other tenants (`404`) and carry `owner`; downloads land under `tenants/<name>/<session>` |
| Quota | `limits.daily`/`monthly` override the global quotas (`-1` = unlimited for this tenant) |
| Accounting | `surfmonkey_tenant_requests_total{tenant}` counts requests, `surfmonkey_quota_exceeded_total{tenant}` refusals |

Admins (`adminKeys` or tenants with `admin: true`) see every session and job and are never counted against quotas. `GET /api/v1/admin/tenants` lists the tenants with their live sessions, held slots and quota windows (never their keys):

```sh
curl -s -H "X-API-Key: $OPS_KEY" localhost:9876/api/v1/admin/tenants | jq '.tenants[] | {name, sessions, slotsHeld, quota: .quota.windows}'
```

Tenants share the same browser processes. Isolation is at the level of browser contexts (cookies, storage, cache), the URL policy and accounting; it is not an operating-system boundary, and tenants do not get their own profile directories.

## Quotas

Quotas count **operations** per subject in the UTC day and the calendar month. An operation is anything that makes the browser work for the caller: a one-shot render, creating a session or page, acting on a page, submitting a job, and every entry of a batch (a batch that does not fit the remaining allowance is refused whole, so a client never pays for half a batch). Reads — listing sessions or jobs, polling a job, health, capabilities — are free. The subject is the tenant name, else `key:<api key>`, else `ip:<client address>`.

### Reading usage

Every counted response carries the IETF rate-limit headers:

```http
HTTP/1.1 200 OK
RateLimit-Policy: "daily";q=2000;w=86400, "monthly";q=40000;w=2592000
RateLimit: "daily";r=1412;t=31870
```

`RateLimit-Policy` lists every window with its allowance (`q`) and length in seconds (`w`); `RateLimit` names the window with the smallest share left, its remaining operations (`r`) and the seconds until it resets (`t`). Clients can also ask without spending anything:

```sh
curl -s -H "X-API-Key: $ACME_KEY" localhost:9876/api/v1/quota
```

```json
{
  "enabled": true,
  "store": "redis",
  "subject": "acme",
  "windows": [
    { "name": "daily", "limit": 10000, "used": 588, "remaining": 9412, "resetAt": "2026-11-22T00:00:00Z", "windowSeconds": 86400 },
    { "name": "monthly", "limit": 40000, "used": 12050, "remaining": 27950, "resetAt": "2026-12-01T00:00:00Z", "windowSeconds": 2592000 }
  ]
}
```

### When a window is exhausted

```http
HTTP/1.1 429 Too Many Requests
Retry-After: 31870
RateLimit-Policy: "daily";q=2000;w=86400, "monthly";q=40000;w=2592000
RateLimit: "daily";r=0;t=31870
Content-Type: application/problem+json

{
  "type": "https://newfoundcodes.github.io/surfmonkey/errors/quota_exceeded",
  "title": "Too Many Requests", "status": 429, "code": "quota_exceeded",
  "detail": "daily quota of 2000 operations exhausted; resets at 2026-11-22T00:00:00Z",
  "details": { "window": "daily", "limit": 2000, "used": 2000, "resetAt": "2026-11-22T00:00:00Z", "retryAfterSeconds": 31870 }
}
```

Nothing is counted for a refused operation and the browser is never touched. A client that receives `quota_exceeded` should stop until `resetAt` rather than retry; a client that receives `rate_limited` (the token bucket) retries after `Retry-After`, which is seconds, not hours.

### Where the counters live

With a single node the counters live in memory (bounded by `security.rateLimit.maxClients` subjects; a restart starts the day over). With `security.rateLimit.redis` enabled, quotas use the same Redis under `<prefix>quota:<subject>:d:<yyyymmdd>` and `…:m:<yyyymm>` keys that expire with their window, so every replica counts the same usage and restarts lose nothing. An unreachable Redis counts locally when `failOpen` is on and refuses operations with `503 quota_unavailable` otherwise.

### Operating quotas

```sh
# usage of every subject this month
curl -s -H "X-API-Key: $OPS_KEY" localhost:9876/api/v1/admin/quotas | jq '.subjects[] | {subject, windows}'
# one subject
curl -s -H "X-API-Key: $OPS_KEY" localhost:9876/api/v1/admin/quotas/acme
# reset after a plan upgrade
curl -s -X DELETE -H "X-API-Key: $OPS_KEY" localhost:9876/api/v1/admin/quotas/acme
```

`GET /api/v1/capabilities` tells clients whether quotas are on (`quotas.store`, `quotas.daily`, `quotas.monthly`, feature flag `quotas`). Quotas and rate limits are independent: a tenant may have a generous monthly quota and a tight per-second rate, or the other way round.
