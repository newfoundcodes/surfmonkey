---
title: Security
description: Named keys with scopes, expiry and rotation, flat API and admin keys, short-lived tokens, client-certificate identities, secrets from files and commands, feature switches and registered scripts, browser slots and queue timeout, the URL policy and egress controls, rate limiting, daily and monthly quotas, and tenants with their own keys, defaults, allowed hosts and limits.
sidebar:
  order: 5
keywords: [security config, api keys, scopes, key rotation, tokens, client certificates, secrets, url policy, egress, rate limit, quotas, tenants, multi-tenancy, disable evaluate, registered scripts, disable cdp]
---

```yaml
security:
  keys: []                  # named keys with scopes, see below
  keysFile: ""              # admin-created keys; default <dataDir>/keys.json
  keyRotationGrace: 10m
  apiKeys: []
  adminKeys: []
  apiKeyHeader: X-API-Key
  allowQueryKey: false      # deprecated; use tokens
  tokens:
    enabled: true
    secret: ""              # set it: 16+ characters, shared by every node
    maxTtl: 1h
    defaultTtl: 10m
  clientCertificates: []    # identities for mutual TLS, see server.tls
  disableAdminApi: false
  disableRawCdp: false
  disableEvaluate: false
  scripts:
    dir: ""                 # pre-registered scripts, see below
  secureHeaders: true
  maxConcurrentRequests: 8
  maxConcurrentPerClient: 0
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
    redis:
      enabled: false
      address: ""
      username: ""
      password: ""
      db: 0
      keyPrefix: "surfmonkey:ratelimit:"
      tls: false
      timeout: 200ms
      failOpen: true
  quotas:
    enabled: false
    daily: 0        # operations per subject per UTC day (0 = unlimited)
    monthly: 0      # operations per subject per calendar month
  egress:
    thirdPartyCredentials: true
  tenants: []       # see below
```

## Keys

Three ways to hand out access, usable together:

- **Named keys** (`keys`): a name, scopes, an optional expiry, allowed hosts, a tenant and metadata, with the secret stored as a hash. Keys in the file reload on `SIGHUP`/`POST /api/v1/admin/reload` together with the URL policy and the other [live settings](/operations/reload/); keys created through `POST /api/v1/admin/keys` are kept in `keysFile` and can be rotated in place (`keyRotationGrace` keeps the old secret valid meanwhile), disabled and revoked. `surfmonkey keys generate` prints a secret with its configuration entry.
- **Flat keys** (`apiKeys`, `adminKeys`): the original lists. `apiKeys` protect everything under `/api/v1` with the scopes `capture`, `sessions` and `cdp`; `adminKeys` protect `/api/v1/admin` (falling back to `apiKeys` when empty, and to loopback-only access when nothing is configured). Keys must be at least 8 characters; use 32+ random bytes.
- **Tenants** (`tenants`): keys grouped under a name with their own defaults, limits, quotas and `scopes`.

`apiKeyHeader` renames the header; `Authorization: Bearer` always works. Keys in URLs are refused: `tokens` lets an authenticated caller mint short-lived, scope- and session-bound `?token=` values for `<img>` and `EventSource` clients instead (`allowQueryKey` still accepts `?api_key=` for a transition, and is deprecated). `clientCertificates` maps verified client certificates to identities when `server.tls.clientCAs` is set. Scopes, tokens, certificates and the lifecycle of a key are described in [Authentication](/api/authentication/).

### Scopes

`capture` (one-shot renders and jobs), `sessions` (everything under `/api/v1/sessions`), `cdp` (raw DevTools access) and `admin` (the admin API; implies the rest). Named keys default to `capture` and `sessions`; flat keys carry `capture`, `sessions` and `cdp`; a tenant's `scopes` apply to its keys. A request outside the caller's scopes answers `403 insufficient_scope` naming the scope it needed.

### Secrets

Any secret in the configuration — keys, tenant keys, `tokens.secret`, Redis passwords, `jobs.webhookSecret`, S3 credentials, the browser proxy URL — can be read from somewhere else than the file:

```yaml
security:
  apiKeys: ["file:/run/secrets/surfmonkey-keys"]            # one secret per line (or comma separated)
  tokens:
    secret: "exec:vault kv get -field=token secret/surfmonkey"
  keys:
    - name: acme
      key: file:/run/secrets/acme-key
```

```sh
SURFMONKEY_SECURITY_API_KEYS_FILE=/run/secrets/surfmonkey-keys surfmonkey serve    # every SURFMONKEY_* variable has a _FILE twin
```

`file:<path>` reads the file (environment variables in the path are expanded, the content trimmed; a list field takes one value per line), `exec:<command args>` runs the command with a 10-second timeout and uses its standard output. Providers are resolved once at start, after environment variables and flags, and a provider that fails stops the server with the field name in the error. The `_FILE` convention is what Docker and Kubernetes secrets mount: point the variable at the mounted file and the key never appears in `docker inspect`, a pod spec or a shell history.

## Feature switches

| Setting | Removes | Use when |
| --- | --- | --- |
| `disableAdminApi` | All `/api/v1/admin` routes (404) | Operators use other tooling; defence in depth |
| `disableRawCdp` | `POST …/cdp` on pages and sessions (501 `cdp_disabled`) and the `cdp` step | Callers are untrusted tenants |
| `disableEvaluate` | `evaluate`, `assert`, `waitForFunction`, `function` waits, `injectScripts`, init scripts (501 `evaluate_disabled`); scripts under `security.scripts.dir` stay runnable by id | Callers must not run code of their own in pages |
| `secureHeaders: false` | `nosniff`, frame denial, referrer policy, `no-store`, CSP on responses | Only if a proxy sets its own |

`GET /api/v1/capabilities` tells clients which switches are on.

### Registered scripts

`disableEvaluate` is all or nothing for *client* code. For the JavaScript a deployment does need — dismissing a cookie banner, freezing `Date.now`, reading an app's ready flag — register it on the server once and let clients call it by id:

```yaml
security:
  disableEvaluate: true
  scripts:
    dir: /etc/surfmonkey/scripts
```

```js title="/etc/surfmonkey/scripts/cookie-banner.js"
// Dismisses the consent dialog of our sites
(() => { document.querySelector('#consent .accept')?.click(); return true })()
```

Every `*.js` file in the directory is a script; the file name without `.js` is its id (letters, digits, `.`, `_`, `-`), the first comment line its description. A file may hold an expression, statements or a function; a function receives the request's `args`. Clients use `scriptId` where they would send code — `POST /api/v1/evaluate` and `…/pages/{id}/evaluate` (`{"scriptId": "sum", "args": [40, 2]}`), waits (`{"scriptId": "app-ready"}`), init scripts (`POST …/scripts` with `scriptId`), the `evaluate`, `wait`, `initScript` and `emulate` steps — and `injectScriptIds` in emulation options, all of which work whether or not `disableEvaluate` is set. `GET /api/v1/scripts` lists ids, descriptions and hashes (never sources), `GET /api/v1/capabilities` reports the count under `scripts`, an unknown id answers `404 script_not_found`. Files are read at start and again on `SIGHUP` or `POST /api/v1/admin/reload`; a directory with an invalid file name, an empty file or a file above `limits.maxScriptLength` fails the reload and keeps the previous set, so a typo never drops a script clients rely on. Registered scripts run with the same privileges as client code would (the page's main world); they are vetted code, not a sandbox.

## Browser slots

`maxConcurrentRequests` is the number of browser operations running at the same time; `queueTimeout` how long a request waits for a free slot before `503 browser_unavailable`. Size slots to your CPU and memory (roughly 2–4 per core-pair, 200–400 MB each) and keep the queue timeout shorter than your clients' timeouts so they get a clear signal.

Waiting requests are served **fairly per client** (API key, or IP without keys): freed slots rotate between the clients that are waiting, so one tenant's burst does not block the others. `maxConcurrentPerClient` additionally caps the slots a single client may hold at once (`0` = no cap); a client at its cap that cannot get a slot in time receives `429 too_many_concurrent`. Set it to a fraction of `maxConcurrentRequests` on shared deployments — `maxConcurrentRequests: 16` with `maxConcurrentPerClient: 6` keeps three tenants responsive under any one tenant's load. See [Concurrency and limits](/concepts/concurrency-and-limits/).

## URL policy

The policy decides which URLs the browser may load as documents (navigations, redirects, frames) and which hosts webhooks may call.

- `allowedSchemes`: normally `http` and `https`. Adding `file` or `data` also requires the corresponding `allowFileUrls`/`allowDataUrls`.
- `allowedHosts`: when set, **only** matching hosts are allowed (globs: `example.com`, `*.example.com`, `*.example.*`). Use it for single-purpose deployments.
- `deniedHosts`: always refused, evaluated before the allow-list.
- `blockPrivateNetworks`: resolve each host and refuse private, loopback, link-local, CGNAT, multicast, reserved and NAT64-mapped addresses. Keep it on. `allowLocalhost` punches a hole for `localhost`/loopback only — handy for development against a local app server (`--profile development` sets it).
- `maxUrlLength`: defensive cap.

How the policy is enforced inside the browser is described in [Security model](/concepts/security-model/#url-policy).

## Egress

The URL policy decides *where* the browser may go. `egress` decides *what it takes along*:

```yaml
security:
  egress:
    thirdPartyCredentials: false
```

A client that renders `https://app.example.com/report` with `headers: {Authorization: "Bearer …"}` or `credentials: {username, password}` means those for `app.example.com`. Chromium, however, sends extra headers with every request a page makes and answers every authentication challenge with the page's credentials, so a tracking pixel, a CDN or a redirect to another domain receives them too. With `thirdPartyCredentials: false` the engine strips the client's `Authorization`, `Proxy-Authorization` and `Cookie` headers from requests and redirects to any other registrable domain than the one the navigation was addressed to (`app.example.com`, `api.example.com` and `example.com` are one site; `cdn.other.net` is not), and cancels authentication challenges from third parties instead of answering them. Proxy challenges and Chromium's own cookie jar are unaffected: the jar scopes cookies by domain already. Stripped requests show in the network log as intercepted by `credentials`; `surfmonkey_egress_credentials_stripped_total` counts them.

The default is `true` for compatibility with clients that rely on cross-domain headers; turn it off on any deployment that renders pages it does not control. The two size-shaped controls, `limits.maxRedirects` and `limits.maxResourceBytes`, are described under [Limits](/configuration/limits/#egress-controls).

## Rate limiting

A token bucket per client: `burst` immediate requests, refilled at `requestsPerSecond`. Clients are keyed by IP (honouring `server.trustedProxies`) or, with `perApiKey`, by key when one is present. `maxClients` bounds memory by evicting the least recently seen buckets. Infrastructure endpoints are never limited. Limited requests get `429 rate_limited` with `Retry-After`.

Rate limits protect the server from one noisy client; they are not a quota system. For fair sharing between tenants combine `perApiKey` limits with `maxConcurrentPerClient`.

### Sharing the limiter between replicas

The buckets live in the process, so N replicas behind a load balancer allow N times the configured rate for one client. `rateLimit.redis` moves them to Redis: every decision runs an atomic Lua script against one key per client (`keyPrefix` + client), one round trip per request, with `timeout` bounding the wait. `address` takes `host:port` or a `redis://` / `rediss://` URL (TLS is implied by `rediss://` or `tls: true`); `username`/`password` are for Redis ACLs. With `failOpen: true` (default) an unreachable Redis falls back to the in-process limiter, so a cache outage degrades to per-replica limiting instead of an outage of your own; `failOpen: false` rejects requests with `429 rate_limited` while Redis is down. The number of failed decisions is logged and counted. See [Limits across replicas](/deployment/scaling/#limits-across-replicas).

## Quotas

Rate limits smooth bursts; quotas cap volume. `quotas` counts **operations** — one-shot renders, session and page creation, page actions, job submissions and every entry of a batch; reads (listings, status, health) are free — per subject in the UTC day and the calendar month. The subject is the tenant when the key belongs to one, else `key:<api key>`, else `ip:<address>`; admins are never counted. Every counted response carries the IETF headers `RateLimit-Policy: "daily";q=1000;w=86400, "monthly";q=20000;w=2592000` and `RateLimit: "daily";r=412;t=31870` (the tightest window: remaining operations and seconds until it resets), and an exhausted window answers `429 quota_exceeded` with `Retry-After` and details naming the window, limit, usage and reset time; a batch that would exceed the window is refused whole. Counters live in memory, or in Redis when `rateLimit.redis` is enabled (sharing its connection under `<keyPrefix minus ratelimit:>quota:`), so every replica sees the same usage; with `failOpen` an unreachable Redis counts locally meanwhile, without it operations are refused with `503 quota_unavailable`. `GET /api/v1/quota` shows a caller its own usage, `GET /api/v1/admin/quotas[/{subject}]` lists usage and `DELETE /api/v1/admin/quotas/{subject}` resets a subject after a plan change. Tenants override the limits below. See [Tenants and quotas](/guides/tenants-and-quotas/).

## Tenants

`tenants` turns a flat key list into named clients with their own settings, the foundation for a hosted offering. It is a YAML/JSON-only list (environment variables and flags cannot express it):

```yaml
security:
  tenants:
    - name: acme
      keys: ["${ACME_KEY}"]
      allowedHosts: ["*.acme.example", "cdn.acme.example"]
      defaults:
        viewportWidth: 1440
        viewportHeight: 900
        deviceScaleFactor: 1
        userAgent: ""
        locale: en-GB
        timezone: Europe/London
        timeout: 45s
        waitUntil: networkidle
      limits:
        requestsPerSecond: 10
        burst: 20
        maxConcurrent: 4
        maxSessions: 8
        maxPagesPerSession: 4
        daily: 5000
        monthly: 0           # 0 = security.quotas.monthly, -1 = unlimited
      metadata: { plan: pro }
    - name: ops
      keys: ["${OPS_KEY}"]
      admin: true
```

- `keys` are accepted exactly like `apiKeys` (compared in constant time); a tenant with `admin: true` is also an admin. Names are 1–64 characters of letters, digits, dots, underscores and hyphens and must be unique.
- `allowedHosts` restricts every navigation, redirect, frame and intercepted request of the tenant's sessions and one-shot renders to the listed hosts (globs as in the URL policy), on top of the global policy.
- `defaults` fill in viewport, scale factor, user agent, locale, time zone, timeout and wait strategy when a request does not set them; the response is exactly what the client would get had it sent them.
- `limits.requestsPerSecond`/`burst` are a token bucket of the tenant's own, `maxConcurrent` caps its browser slots (`429 too_many_concurrent`), `maxSessions` and `maxPagesPerSession` cap what it may keep open (`429 limit_exceeded`), `daily`/`monthly` override the quotas.
- Sessions and jobs belong to the tenant that created them: other tenants cannot see, use or delete them (`404`), admins see everything, plain `apiKeys` are unchanged. Session and job documents carry `owner`, downloads are stored under `tenants/<name>/<session>`, and `surfmonkey_tenant_requests_total{tenant}` counts traffic.
- `GET /api/v1/admin/tenants` lists tenants with their live sessions, held slots and quota usage; keys are never returned.

Tenants share browser processes; isolation is at the browser-context, policy and accounting level, not at the operating-system level. Dedicated profile directories per tenant are not provided.

## Reference

| Key | Default |
| --- | --- |
| `security.keys` | — |
| `security.keysFile` | `<dataDir>/keys.json` |
| `security.keyRotationGrace` | `10m` |
| `security.apiKeys`, `security.adminKeys` | — |
| `security.apiKeyHeader` | `X-API-Key` |
| `security.allowQueryKey` | `false` (deprecated) |
| `security.tokens.enabled` | `true` |
| `security.tokens.secret` | — (per-process secret with a warning) |
| `security.tokens.maxTtl` / `defaultTtl` | `1h` / `10m` |
| `security.clientCertificates` | — |
| `security.disableAdminApi` / `disableRawCdp` / `disableEvaluate` | `false` |
| `security.scripts.dir` | — |
| `security.secureHeaders` | `true` |
| `security.maxConcurrentRequests` | `8` |
| `security.maxConcurrentPerClient` | `0` |
| `security.queueTimeout` | `30s` |
| `security.urlPolicy.allowedSchemes` | `http,https` |
| `security.urlPolicy.allowedHosts` / `deniedHosts` | — |
| `security.urlPolicy.blockPrivateNetworks` | `true` |
| `security.urlPolicy.allowLocalhost` / `allowFileUrls` / `allowDataUrls` | `false` |
| `security.urlPolicy.maxUrlLength` | `8192` |
| `security.egress.thirdPartyCredentials` | `true` |
| `security.rateLimit.enabled` | `false` |
| `security.rateLimit.requestsPerSecond` / `burst` | `20` / `40` |
| `security.rateLimit.perApiKey` | `false` |
| `security.rateLimit.maxClients` | `10000` |
| `security.rateLimit.redis.enabled` | `false` |
| `security.rateLimit.redis.address` / `username` / `password` | — |
| `security.rateLimit.redis.db` | `0` |
| `security.rateLimit.redis.keyPrefix` | `surfmonkey:ratelimit:` |
| `security.rateLimit.redis.tls` | `false` |
| `security.rateLimit.redis.timeout` | `200ms` |
| `security.rateLimit.redis.failOpen` | `true` |
| `security.quotas.enabled` | `false` |
| `security.quotas.daily` / `monthly` | `0` (unlimited) |
| `security.tenants` | — |
| `security.tenants[].name` / `keys` / `admin` | — / — / `false` |
| `security.tenants[].allowedHosts` | — |
| `security.tenants[].defaults.*` | unset (request or global defaults apply) |
| `security.tenants[].limits.*` | `0` (inherit) |
| `security.tenants[].metadata` | — |
