---
title: Authentication
description: API keys and admin keys, how to send them, loopback defaults, rate limiting and what to do for browsers and EventSource clients.
sidebar:
  order: 3
keywords: [authentication, api key, bearer token, admin key, rate limit, security]
---

Surfmonkey authenticates with shared keys. There are no users, scopes or tokens to refresh — a key either is in `security.apiKeys`, in `security.adminKeys`, belongs to a named tenant in `security.tenants`, or it is not accepted.

## Modes

| Configuration | Regular endpoints | Admin endpoints |
| --- | --- | --- |
| No keys configured (default) | Open to everyone who can reach the port | Only from loopback addresses; remote callers get `403 forbidden` |
| `apiKeys` set, `adminKeys` empty | Require an API key | Require an API key (any API key is also an admin key) |
| `apiKeys` and `adminKeys` set | Require an API key or an admin key | Require an admin key (`403 forbidden` with a plain API key) |
| `adminKeys` set, `apiKeys` empty | Open (no key needed) | Require an admin key |

The defaults make local development frictionless while keeping the admin surface closed. **Set `security.apiKeys` before binding to anything but `127.0.0.1`.** `surfmonkey doctor` and the start-up log (`auth=false`) warn when the server is reachable remotely without keys.

Infrastructure endpoints — `/`, `/health`, `/healthz`, `/readyz`, `/livez`, `/version`, `/openapi.json`, `/openapi.yaml`, `/docs` and `/metrics` — never require a key, except `/metrics` when `metrics.requireAuth` is on.

## Sending the key

```sh
curl -H 'X-API-Key: sk_live_…' localhost:9876/api/v1/metadata -d '{"url":"https://example.com"}'
curl -H 'Authorization: Bearer sk_live_…' localhost:9876/api/v1/metadata -d '{"url":"https://example.com"}'
curl 'localhost:9876/api/v1/screenshot?url=https://example.com&api_key=sk_live_…'   # only with security.allowQueryKey
```

- The header name defaults to `X-API-Key` and is configurable with `security.apiKeyHeader`.
- `Authorization: Bearer <key>` is always accepted.
- `?api_key=` is accepted only when `security.allowQueryKey` is true. It exists for `<img src>` and `EventSource` clients that cannot set headers; keys in URLs end up in logs and browser history, so prefer a proxy that injects the header when you can.
- Keys are compared in constant time. A missing key yields `401 unauthorized` with `WWW-Authenticate: Bearer realm="surfmonkey"`; a wrong key `401 unauthorized`; a non-admin key on an admin route `403 forbidden`.

## Tenants

`security.tenants` groups keys under a name and attaches defaults, allowed hosts, limits and quotas to them. A tenant's key is sent exactly like any other key; what changes is what the request may do and sees: its sessions and jobs are its own (other tenants get `404`), its navigations are confined to its `allowedHosts`, its requests inherit its defaults, and its usage is counted against its quota. `admin: true` makes a tenant's keys admin keys as well. The server never returns keys, not even to admins (`GET /api/v1/admin/tenants` lists names and usage only). See [Tenants and quotas](/guides/tenants-and-quotas/).

## Generating keys

Any high-entropy string works. 32 random bytes in hex or base64url is plenty:

```sh
openssl rand -hex 32
python3 -c 'import secrets; print(secrets.token_urlsafe(32))'
```

Configure several keys to rotate without downtime: add the new key, roll out clients, remove the old key.

```yaml
security:
  apiKeys: ["sk_live_a1b2…", "sk_live_c3d4…"]
  adminKeys: ["sk_admin_e5f6…"]
```

```sh
SURFMONKEY_SECURITY_API_KEYS="sk_live_a1b2…,sk_live_c3d4…" SURFMONKEY_SECURITY_ADMIN_KEYS="sk_admin_e5f6…" surfmonkey serve
```

Keys are redacted in `surfmonkey config show`, `GET /api/v1/admin/config` and in logs.

## Rate limiting

```yaml
security:
  rateLimit:
    enabled: true
    requestsPerSecond: 20
    burst: 40
    perApiKey: true
    maxClients: 10000
```

A token bucket per client allows `burst` requests at once and refills at `requestsPerSecond`. Clients are keyed by IP address (respecting `server.trustedProxies`) or, with `perApiKey`, by API key when one is present; tenants may carry a bucket of their own. Limited requests receive `429 rate_limited` with `Retry-After`. Authentication happens before rate limiting, so unauthenticated floods are rejected by the cheaper check first; the limiter never applies to the infrastructure endpoints. Rate limits are about bursts; `security.quotas` caps volume per day and month and reports the remaining allowance in `RateLimit` headers ([details](/guides/tenants-and-quotas/#quotas)).

## Browser clients and CORS

To call the API from a web page, enable CORS and list the origins:

```yaml
server:
  cors:
    enabled: true
    allowedOrigins: ["https://app.example.com"]
    allowedHeaders: ["Authorization", "Content-Type", "X-API-Key", "X-Request-ID"]
    exposedHeaders: ["X-Request-ID", "X-Surfmonkey-Duration", "X-Surfmonkey-Final-URL", "X-Surfmonkey-Status", "X-Surfmonkey-Width", "X-Surfmonkey-Height"]
    allowCredentials: false
    maxAge: 10m
```

Remember that a key embedded in front-end code is public. Put Surfmonkey behind your own backend, or issue short-lived keys and rotate them, rather than exposing a long-lived key to browsers.

## Behind a reverse proxy

When TLS termination and client identity live in a proxy, keep Surfmonkey's own keys as a second factor (the proxy injects `X-API-Key`) and set `server.trustedProxies` so rate limits and logs see the real client address from `X-Forwarded-For`. Bind Surfmonkey to loopback or a private interface in that setup.

## Admin endpoints

`/api/v1/admin/*` exposes the effective configuration, every session (including ephemeral ones), the browser pool, DevTools targets, restart and reap actions, job purging, garbage collection, drain, resource guard and circuit breaker controls, tenant and quota views, session snapshots and an authenticated copy of the metrics. These are operational tools, not something to hand to tenants. `security.disableAdminApi: true` removes the routes entirely.
