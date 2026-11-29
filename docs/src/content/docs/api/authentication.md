---
title: Authentication
description: Named API keys with scopes, expiry and rotation, flat keys, tenants, short-lived tokens for browsers and EventSource, client certificates, how to send credentials, loopback defaults and the admin surface.
sidebar:
  order: 3
keywords: [authentication, api key, scopes, bearer token, short-lived token, admin key, mtls, client certificate, key rotation, security]
---

Surfmonkey authenticates with keys it holds, and with two things derived from them: short-lived tokens a key mints for URLs, and client certificates mapped to identities. There are no users or sessions to log into. A request either carries something the server recognises — a named key from `security.keys`, a flat key from `security.apiKeys`/`adminKeys`, a tenant key from `security.tenants`, a token, or a verified client certificate — or it is refused.

## Modes

| Configuration | Regular endpoints | Admin endpoints |
| --- | --- | --- |
| No keys configured (default) | Open to everyone who can reach the port | Only from loopback addresses; remote callers get `403 forbidden` |
| Any keys configured (`keys`, `apiKeys`, `tenants`) and no admin key | Require a key | Require a key with the `admin` scope; with only flat `apiKeys`, any of them is an admin key |
| Admin keys configured too (`adminKeys`, a key with scope `admin`, a tenant with `admin: true`) | Require a key | Require an admin key (`403 insufficient_scope` otherwise) |
| `adminKeys` set, nothing else | Open (no key needed) | Require an admin key |

The defaults make local development frictionless while keeping the admin surface closed. **Configure keys before binding to anything but `127.0.0.1`.** `surfmonkey doctor` and the start-up log (`auth=false`) warn when the server is reachable remotely without keys.

Infrastructure endpoints — `/`, `/health`, `/healthz`, `/readyz`, `/livez`, `/version`, `/openapi.json`, `/openapi.yaml`, `/docs` and `/metrics` — never require a key, except `/metrics` when `metrics.requireAuth` is on. `GET /api/v1/quota`, `/capabilities`, `/system/info`, the reference endpoints and `POST /api/v1/auth/tokens` need a key but no particular scope.

## Named keys

```yaml
security:
  keys:
    - name: ci-renderer
      hash: sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
      scopes: [capture]
      expiresAt: 2027-01-01T00:00:00Z
      allowedHosts: ["*.example.com"]
    - name: ops
      key: ${OPS_KEY}            # plain keys work too; prefer hashes in files you commit
      scopes: [admin]
    - name: acme-app
      key: file:/run/secrets/acme-key
      tenant: acme
      metadata: { owner: platform-team }
```

A named key has a **name** (what the audit log, listings and rate-limit subjects show; the secret never appears anywhere after creation), **scopes**, an optional **expiry**, optional **allowed hosts** (on top of the URL policy and any tenant allow-list), an optional **tenant** it belongs to, and **metadata**. Secrets are stored as SHA-256 hashes: `surfmonkey keys generate` prints a fresh `sm_…` secret together with the YAML entry carrying its hash, `surfmonkey keys hash <key>` hashes one you already have.

Keys in the configuration are read-only: they change on `SIGHUP` or `POST /api/v1/admin/reload`, which re-reads `security.keys` together with the other [settings that reload live](/operations/reload/). A key removed from the file stops working at once. Keys made through the admin API live in `<dataDir>/keys.json` (mode 0600, written atomically) and survive restarts:

```sh
# Create: the secret is returned exactly once.
curl -X POST localhost:9876/api/v1/admin/keys -H "X-API-Key: $ADMIN" -H 'Content-Type: application/json' -d '{"name":"ci-renderer","scopes":["capture"],"expiresIn":"720h","allowedHosts":["*.example.com"]}'
# {"key":{"name":"ci-renderer","scopes":["capture"],...},"secret":"sm_…"}

curl localhost:9876/api/v1/admin/keys -H "X-API-Key: $ADMIN"                    # list (no secrets; last use, expiry, source)
curl -X PATCH localhost:9876/api/v1/admin/keys/ci-renderer -H "X-API-Key: $ADMIN" -H 'Content-Type: application/json' -d '{"disabled":true}'
curl -X POST localhost:9876/api/v1/admin/keys/ci-renderer/rotate -H "X-API-Key: $ADMIN" -H 'Content-Type: application/json' -d '{"grace":"1h"}'  # new secret; the old one works for grace
curl -X DELETE localhost:9876/api/v1/admin/keys/ci-renderer -H "X-API-Key: $ADMIN"
```

Rotation keeps the previous secret valid for `grace` (default `security.keyRotationGrace`, 10 minutes) so clients can be redeployed without a gap; revoking is immediate and also kills every token the key minted. Each key records when, from where and for which operation it was last used (`lastUsedAt`, `lastUsedFrom`, `lastUsedOp`), flushed to the keys file every 30 seconds. An expired or disabled key answers `401 unauthorized` with a detail that says so. Only admins can create or grant the `admin` scope.

## Scopes

| Scope | Grants |
| --- | --- |
| `capture` | One-shot operations (`/api/v1/screenshot`, `/pdf`, `/content`, `/evaluate`, `/batch`, …), jobs |
| `sessions` | Everything under `/api/v1/sessions`: creating sessions and pages and acting on them |
| `cdp` | Raw DevTools access: `POST …/cdp` on pages and sessions and the `cdp` step |
| `admin` | `/api/v1/admin/*` and the right to create admin keys; implies every other scope |

The defaults for a new key are `capture` and `sessions`. Flat keys from `security.apiKeys` behave as before: `capture`, `sessions` and `cdp` (and `admin` when no admin keys exist). A tenant's `scopes` apply to all its keys; a named key that belongs to a tenant uses its own scopes. A request outside a key's scopes gets `403 insufficient_scope` with `details.required` and `details.granted`. `GET /api/v1/capabilities` lists the scopes under `auth.scopes`.

## Flat keys and tenants

`security.apiKeys` and `security.adminKeys` are the original flat lists and keep working; they are what most single-team deployments need. `security.tenants` groups keys under a name and attaches defaults, allowed hosts, limits, quotas and scopes to them: a tenant's sessions and jobs are its own (other tenants get `404`), its navigations stay inside its `allowedHosts`, its requests inherit its defaults, and its usage counts against its quota. `admin: true` makes a tenant's keys admin keys as well. See [Tenants and quotas](/guides/tenants-and-quotas/).

Keys are never returned by the server, not even to admins, and are redacted in `surfmonkey config show`, `GET /api/v1/admin/config` and logs. In listings, audit events, rate limits and quota subjects a flat key appears as `key:<16 hex digits of its hash>`, a named key as `key:<name>`.

## Sending credentials

```sh
curl -H 'X-API-Key: sm_…' localhost:9876/api/v1/metadata -H 'Content-Type: application/json' -d '{"url":"https://example.com"}'
curl -H 'Authorization: Bearer sm_…' localhost:9876/api/v1/metadata -H 'Content-Type: application/json' -d '{"url":"https://example.com"}'
curl 'localhost:9876/api/v1/sessions/ses_x/events?token=smt_…'                  # short-lived token in a URL
```

- The header name defaults to `X-API-Key` and is configurable with `security.apiKeyHeader`; `Authorization: Bearer` is always accepted.
- Keys are compared in constant time. A missing key yields `401 unauthorized` with `WWW-Authenticate: Bearer realm="surfmonkey"`; a wrong, expired or disabled key `401 unauthorized`; a key without the needed scope `403 insufficient_scope`.
- Long-lived keys in URLs (`?api_key=`) are refused unless the deprecated `security.allowQueryKey` is on; use tokens instead.

## Short-lived tokens for URLs

Browsers' `<img src>`, `EventSource` and `<video>` cannot set headers, and a key in a URL ends up in logs, history and referrers. Mint a token instead:

```sh
curl -X POST localhost:9876/api/v1/auth/tokens -H "X-API-Key: $KEY" \
  -H 'Content-Type: application/json' -d '{"ttl":"10m","scopes":["sessions"],"sessionId":"ses_x"}'
# {"token":"smt_…","expiresAt":"…","scopes":["sessions"],"subject":"key:ci-renderer"}
```

```html
<img src="https://render.example.com/api/v1/screenshot?url=https://example.com&token=smt_…">
<script>new EventSource("https://render.example.com/api/v1/sessions/ses_x/events?token=smt_…")</script>
```

A token is an HMAC-signed statement of who minted it, its scopes and its expiry (`security.tokens.defaultTtl`, at most `maxTtl`). It is accepted as `?token=`, in the key header or as a bearer token, carries at most the caller's non-admin scopes, and can be bound to one session (`sessionId`) or one path prefix (`path`) so a leaked token is good for one stream only. Tokens cannot mint tokens and are never admin. A token dies with its key: revoke or disable the key and every token it minted stops working at once. Set `security.tokens.secret` (16+ characters, the same on every node of a cluster); without it the server signs with a secret made at start-up, logs a warning, and tokens stop working at a restart. `security.tokens.enabled: false` turns the endpoint off (`501 tokens_disabled`).

## Client certificates

With `server.tls.clientCAs` set, connections must present a certificate signed by one of those authorities (or may, with `clientAuth: optional`). A certificate by itself is transport security; `security.clientCertificates` maps subjects to identities with scopes and a tenant, so a service mesh or SPIFFE identity can replace keys entirely. A request that also carries a key authenticates with the key. See [Mutual TLS](/configuration/server/#mutual-tls).

## Who did what

Every identity has a kind — `key` (named), `legacy` (flat), `tenant`, `token`, `mtls`, `loopback`, `anonymous` — and a name; both appear in the [audit log](/operations/audit-log/) with the operation, the target URLs, the status and the bytes of each authenticated action, separately from request logs.

## Generating keys

```sh
surfmonkey keys generate --name ci-renderer --scopes capture    # prints the secret and the security.keys entry with its hash
surfmonkey keys hash sm_…                                        # hash a secret you already have
openssl rand -hex 32                                             # any high-entropy string works for flat keys
```

Configure several keys to rotate flat keys without downtime (add the new key, roll out clients, remove the old one); named keys rotate in place with a grace period. Secrets can come from files or commands instead of the configuration: `SURFMONKEY_SECURITY_API_KEYS_FILE=/run/secrets/keys`, `key: file:/run/secrets/ci` or `key: exec:vault kv get -field=key secret/surfmonkey` — see [Secrets](/configuration/security/#secrets).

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

A token bucket per client allows `burst` requests at once and refills at `requestsPerSecond`. Clients are keyed by IP address (respecting `server.trustedProxies`) or, with `perApiKey`, by identity when one is present (`key:<name>`, `tenant:<name>`, never the secret); tenants may carry a bucket of their own. Limited requests receive `429 rate_limited` with `Retry-After`. Authentication happens before rate limiting, so unauthenticated floods are rejected by the cheaper check first; the limiter never applies to the infrastructure endpoints. Rate limits are about bursts; `security.quotas` caps volume per day and month and reports the remaining allowance in `RateLimit` headers ([details](/guides/tenants-and-quotas/#quotas)).

## Browser clients and CORS

To call the API from a web page, enable CORS and list the origins:

```yaml
server:
  cors:
    enabled: true
    allowedOrigins: ["https://app.example.com"]
    allowedHeaders: ["Authorization", "Content-Type", "Idempotency-Key", "X-API-Key", "X-Request-ID"]
    exposedHeaders: ["X-Request-ID", "X-Surfmonkey-Duration", "X-Surfmonkey-Final-URL", "X-Surfmonkey-Status", "X-Surfmonkey-Width", "X-Surfmonkey-Height", "Retry-After", "Location", "Content-Disposition"]
    allowCredentials: false
    maxAge: 10m
```

A key embedded in front-end code is public. Put Surfmonkey behind your own backend, or have the backend mint short-lived, session-bound tokens for the browser, rather than exposing a long-lived key.

## Behind a reverse proxy

When TLS termination and client identity live in a proxy, keep Surfmonkey's own keys as a second factor (the proxy injects `X-API-Key`), or terminate mutual TLS at Surfmonkey and map the proxy's certificate to an identity, and set `server.trustedProxies` so rate limits and logs see the real client address from `X-Forwarded-For`. Bind Surfmonkey to loopback or a private interface in that setup.

## Admin endpoints

`/api/v1/admin/*` exposes the effective configuration, key management, reload, every session (including ephemeral ones), the browser pool, DevTools targets, restart and reap actions, job purging, garbage collection, drain, resource guard and circuit breaker controls, tenant and quota views, session snapshots and an authenticated copy of the metrics. These are operational tools, not something to hand to tenants: they need the `admin` scope. `security.disableAdminApi: true` removes the routes entirely.
