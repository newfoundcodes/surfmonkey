---
title: Security
description: API and admin keys, header and query key options, feature switches, browser slots and queue timeout, the URL policy and rate limiting.
sidebar:
  order: 5
keywords: [security config, api keys, admin keys, url policy, rate limit, disable evaluate, disable cdp]
---

```yaml
security:
  apiKeys: []
  adminKeys: []
  apiKeyHeader: X-API-Key
  allowQueryKey: false
  disableAdminApi: false
  disableRawCdp: false
  disableEvaluate: false
  secureHeaders: true
  maxConcurrentRequests: 8
  queueTimeout: 30s
  urlPolicy:
    allowedSchemes: [http, https]
    allowedHosts: []
    deniedHosts: []
    blockPrivateNetworks: true
    allowLocalhost: false
    allowFileUrls: false
    allowDataUrls: false
    maxUrlLength: 8192
  rateLimit:
    enabled: false
    requestsPerSecond: 20
    burst: 40
    perApiKey: false
    maxClients: 10000
```

## Keys

`apiKeys` protect everything under `/api/v1`; `adminKeys` protect `/api/v1/admin` (falling back to `apiKeys` when empty, and to loopback-only access when both are empty). Keys must be at least 8 characters; use 32+ random bytes. `apiKeyHeader` renames the header; `Authorization: Bearer` always works; `allowQueryKey` additionally accepts `?api_key=` for clients that cannot set headers. Details in [Authentication](/api/authentication/).

## Feature switches

| Setting | Removes | Use when |
| --- | --- | --- |
| `disableAdminApi` | All `/api/v1/admin` routes (404) | Operators use other tooling; defence in depth |
| `disableRawCdp` | `POST …/cdp` on pages and sessions (501 `cdp_disabled`) and the `cdp` step | Callers are untrusted tenants |
| `disableEvaluate` | `evaluate`, `assert`, `waitForFunction`, `function` waits, `injectScripts`, init scripts (501 `evaluate_disabled`) | Callers must not run code in pages |
| `secureHeaders: false` | `nosniff`, frame denial, referrer policy, `no-store`, CSP on responses | Only if a proxy sets its own |

`GET /api/v1/capabilities` tells clients which switches are on.

## Browser slots

`maxConcurrentRequests` is the number of browser operations running at the same time; `queueTimeout` how long a request waits for a free slot before `503 browser_unavailable`. Size slots to your CPU and memory (roughly 2–4 per core-pair, 200–400 MB each) and keep the queue timeout shorter than your clients' timeouts so they get a clear signal. See [Concurrency and limits](/concepts/concurrency-and-limits/).

## URL policy

The policy decides which URLs the browser may load as documents (navigations, redirects, frames) and which hosts webhooks may call.

- `allowedSchemes`: normally `http` and `https`. Adding `file` or `data` also requires the corresponding `allowFileUrls`/`allowDataUrls`.
- `allowedHosts`: when set, **only** matching hosts are allowed (globs: `example.com`, `*.example.com`, `*.example.*`). Use it for single-purpose deployments.
- `deniedHosts`: always refused, evaluated before the allow-list.
- `blockPrivateNetworks`: resolve each host and refuse private, loopback, link-local, CGNAT, multicast, reserved and NAT64-mapped addresses. Keep it on. `allowLocalhost` punches a hole for `localhost`/loopback only — handy for development against a local app server.
- `maxUrlLength`: defensive cap.

How the policy is enforced inside the browser is described in [Security model](/concepts/security-model/#url-policy).

## Rate limiting

A token bucket per client: `burst` immediate requests, refilled at `requestsPerSecond`. Clients are keyed by IP (honouring `server.trustedProxies`) or, with `perApiKey`, by key when one is present. `maxClients` bounds memory by evicting the least recently seen buckets. Infrastructure endpoints are never limited. Limited requests get `429 rate_limited` with `Retry-After`.

Rate limits protect the server from one noisy client; they are not a quota system. For fair sharing between tenants combine `perApiKey` limits with separate deployments or the slot semaphore.

## Reference

| Key | Default |
| --- | --- |
| `security.apiKeys`, `security.adminKeys` | — |
| `security.apiKeyHeader` | `X-API-Key` |
| `security.allowQueryKey` | `false` |
| `security.disableAdminApi` / `disableRawCdp` / `disableEvaluate` | `false` |
| `security.secureHeaders` | `true` |
| `security.maxConcurrentRequests` | `8` |
| `security.queueTimeout` | `30s` |
| `security.urlPolicy.allowedSchemes` | `http,https` |
| `security.urlPolicy.allowedHosts` / `deniedHosts` | — |
| `security.urlPolicy.blockPrivateNetworks` | `true` |
| `security.urlPolicy.allowLocalhost` / `allowFileUrls` / `allowDataUrls` | `false` |
| `security.urlPolicy.maxUrlLength` | `8192` |
| `security.rateLimit.enabled` | `false` |
| `security.rateLimit.requestsPerSecond` / `burst` | `20` / `40` |
| `security.rateLimit.perApiKey` | `false` |
| `security.rateLimit.maxClients` | `10000` |
