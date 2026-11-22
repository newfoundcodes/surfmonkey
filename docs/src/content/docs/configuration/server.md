---
title: Server
description: Listener address, public URL, HTTP timeouts, body limit, trusted proxies, TLS and mutual TLS, CORS, response compression, the Idempotency-Key store, the node name and affinity cookie that make sessions routable in a cluster, and how a stop or drain unwinds.
sidebar:
  order: 2
keywords: [server, host, port, tls, mtls, client certificates, cors, timeouts, trusted proxies, public url, node name, affinity cookie, drain, graceful shutdown, session handoff]
---

## Listener

```yaml
server:
  host: 127.0.0.1     # 0.0.0.0 for all interfaces, or a specific address
  port: 9876
  publicUrl: ""       # e.g. https://render.example.com
```

The default binds to loopback. Expose the server to other hosts only together with `security.apiKeys`. `publicUrl` is the externally reachable base URL; it is written into `servers[0].url` of the OpenAPI document and used for absolute links in job `Location` headers when the server sits behind a proxy.

## Timeouts

```yaml
server:
  readTimeout: 30s      # whole request (headers + body) must arrive within
  writeTimeout: 0s      # 0 = disabled; keep disabled for long renders and SSE
  idleTimeout: 2m       # keep-alive idle time
  shutdownTimeout: 20s  # grace period for in-flight requests on stop
  requestTimeout: 60s   # default browser time budget when a request sends no timeout
  streamWriteTimeout: 30s  # per-write deadline on event streams, screencasts and NDJSON batches
```

`requestTimeout` is the one clients notice: it is the default `timeout` of every browser operation. Raise it for slow sites, lower it to fail fast. The hard cap a client can request is `limits.maxOperationTimeout`. Keep `writeTimeout` at zero unless you also keep every request shorter than it — a write timeout cuts SSE streams and large PDFs.

Slow clients are handled without a global write timeout: request headers must arrive within 15 s (a fixed `ReadHeaderTimeout`), the whole request within `readTimeout`, and every write of a streaming response (`/events`, `/screencast`, `/jobs/{id}/events`, NDJSON batches) gets its own `streamWriteTimeout` — a consumer that opens a stream and stops reading is disconnected after that long, releasing the connection and the goroutine, instead of holding them for as long as it keeps the socket open. WebSocket writes carry a fixed 15 s deadline.

## Stopping and draining

```yaml
server:
  drainDelay: 0s          # keep serving after readiness fails, so balancers notice
  sessionHandoff: 0s      # after the delay, wait this long for sessions to end
  drainGracePeriod: 30s   # default grace period of POST /api/v1/admin/drain
  shutdownTimeout: 20s    # in-flight requests on the final stop
```

On `SIGTERM` the server first turns readiness off (`/readyz` answers `503` with `checks.drain: draining`) and refuses new sessions and jobs with `503 draining` while it keeps serving everything else for `drainDelay`; a load balancer that probes readiness stops sending traffic in that window. It then waits up to `sessionHandoff` for open sessions to be closed by their clients (a second signal skips the wait), stops the listener with `shutdownTimeout` for in-flight requests, snapshots sessions when [`sessions.persistence`](/configuration/sessions/#snapshots-across-restarts) is on, persists the job queue and stops the browsers. Rolling deployments usually set `drainDelay` to a few seconds above the probe interval and `sessionHandoff` to the longest session they are willing to wait for. `POST /api/v1/admin/drain` starts the same sequence by hand with an explicit grace period and an action (`closeSessions` or `shutdown`) when it ends; `DELETE` cancels it. See [Scaling › Draining](/deployment/scaling/#draining-a-host).

## Node name and session affinity

```yaml
server:
  nodeName: render-2          # default: host name
  affinity:
    cookie: surfmonkey_node   # empty = no cookie
    path: /
    secure: true
    sameSite: lax
    maxAge: 0s                # 0 = browser-session cookie
```

Every response carries `Surfmonkey-Node: <nodeName>`, and session, job and health documents repeat it in a `node` field, so a client, a balancer or [`surfmonkey proxy`](/deployment/scaling/#surfmonkey-proxy) can tell which instance holds a session. `affinity.cookie` additionally sets a cookie with the node name on session creation and on every session-scoped response, for balancers that route by cookie value (nginx `sticky route`, HAProxy `cookie`, Traefik `sticky.cookie`, ingress session-cookie annotations). API clients that do not keep cookies use the header instead. Node names are 1–63 characters of letters, digits, dots, underscores and hyphens.

## Body and header limits

```yaml
server:
  maxBodyBytes: 33554432   # 32 MiB
  maxHeaderBytes: 262144   # request line and headers together, 256 KiB
  maxHeaderCount: 100      # header fields per request
```

`maxBodyBytes` applies to every request body (JSON, uploaded file content as base64, inline HTML). Requests above it get `413 payload_too_large` before any parsing. `maxHeaderBytes` bounds the request line and all headers together (`431` from the HTTP server before a handler runs; long URLs count here too), `maxHeaderCount` the number of header fields (`431 headers_too_large`). Both leave ample room for cookies and bearer tokens while keeping a hostile client from spending the server's memory on headers. Request smuggling is not a concern of configuration: Go's HTTP server rejects requests that carry both `Content-Length` and `Transfer-Encoding`, conflicting lengths or malformed chunk sizes, and normalises nothing a proxy might interpret differently.

## Trusted proxies

```yaml
server:
  trustedProxies: ["10.0.0.0/8", "172.16.0.0/12", "127.0.0.1"]
```

When the immediate peer is in this list, the client address is taken from `X-Forwarded-For` (right-most untrusted hop) or `X-Real-IP`. The client address feeds rate limiting, the admin loopback rule and access logs. Leave the list empty when clients connect directly, otherwise anyone could spoof their address.

## TLS

```yaml
server:
  tls:
    enabled: true
    certFile: /etc/surfmonkey/tls/fullchain.pem
    keyFile: /etc/surfmonkey/tls/privkey.pem
```

Serves HTTPS directly with Go's TLS stack (TLS 1.2+, modern cipher suites, HTTP/2). Files are read at start-up; rotate by restarting. Most deployments terminate TLS in a reverse proxy instead — see [Reverse proxy](/deployment/reverse-proxy/). `minVersion: "1.3"` refuses TLS 1.2 clients.

### Mutual TLS

```yaml
server:
  tls:
    enabled: true
    certFile: /etc/surfmonkey/tls/fullchain.pem
    keyFile: /etc/surfmonkey/tls/privkey.pem
    clientCAs: [/etc/surfmonkey/tls/clients-ca.pem]
    clientAuth: require          # or optional
security:
  clientCertificates:
    - name: renderer
      subjects: ["spiffe://cluster.local/ns/render/*"]
      scopes: [capture]
      tenant: render
    - name: operator
      subjects: [ops.internal]
      scopes: [admin]
```

`clientCAs` lists PEM files (bundles allowed) and turns on client-certificate verification for every connection: with `clientAuth: require` (the default once `clientCAs` is set) a connection without a certificate chaining to one of those authorities is closed during the handshake, before a request is read; with `optional` a certificate is verified when presented and connections without one are still accepted. A certificate from an unknown authority always fails the handshake.

A verified certificate is transport security on its own: the request still needs an API key, unless `security.clientCertificates` maps the certificate to an identity. Each entry matches the certificate's subject common name, DNS and URI subject alternative names against `subjects` globs (`*` and `?`), and gives the caller the entry's scopes (`capture` and `sessions` when empty, see [Scopes](/configuration/security/#scopes)) and tenant, including the tenant's allowed hosts and quotas. The identity appears in the [audit log](/operations/audit-log/) as kind `mtls` with the entry's name. A request that carries an API key authenticates with the key and the certificate is ignored. A valid certificate that matches no entry gets `401 unauthorized` naming the common name, so an unmapped workload is visible rather than silently anonymous.

Mutual TLS covers the connection *to* Surfmonkey. It cannot make the browser present a client certificate to the sites it visits: Chromium's certificate selection is not reachable over CDP in headless mode. For targets that require client certificates, put a forward proxy that holds the certificate in front of the browser (`browser.proxy`, or a per-session proxy) and let it perform the mTLS handshake.

## CORS

```yaml
server:
  cors:
    enabled: true
    allowedOrigins: ["https://app.example.com", "*.staging.example.com"]
    allowedMethods: ["GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"]
    allowedHeaders: ["Authorization", "Content-Type", "Idempotency-Key", "X-API-Key", "X-Request-ID"]
    exposedHeaders: ["X-Request-ID", "X-Surfmonkey-Duration", "X-Surfmonkey-Final-URL", "X-Surfmonkey-Status", "X-Surfmonkey-Width", "X-Surfmonkey-Height", "Retry-After", "Location", "Content-Disposition"]
    allowCredentials: false
    maxAge: 10m
```

Origins match exactly or by `*.suffix`; `*` allows any origin (then `Access-Control-Allow-Origin: *` is sent unless credentials are allowed, in which case the request origin is echoed with `Vary: Origin`). Preflight requests are answered by the middleware with `204`, including `Access-Control-Allow-Private-Network: true` when the browser asks for it, which it does when a page served from a public address, such as the [playground](/guides/playground/) on this site, calls a server on a private one such as `localhost`. Disallowed origins receive no CORS headers (`403` on preflight). A header list you set replaces the default one, so keep `Idempotency-Key` in `allowedHeaders` and `Retry-After`, `Location` and `Content-Disposition` in `exposedHeaders` when browser code uses them. Remember that a browser-side caller needs an API key, which it cannot hide; prefer calling Surfmonkey from your backend.

## Compression

```yaml
server:
  compression:
    enabled: true
    minBytes: 1024
    level: 5
```

JSON, text, YAML, NDJSON and SVG responses of at least `minBytes` are compressed with Brotli or gzip according to the client's `Accept-Encoding`; binary captures, SSE and multipart streams are left alone. `level` runs from 1 (fastest) to 9 (smallest) and applies to gzip and, scaled, to Brotli. Disable it when a reverse proxy or CDN compresses for you, so bodies are not compressed twice.

## Idempotency keys

```yaml
server:
  idempotency:
    enabled: true
    ttl: 24h
    maxEntries: 10000
    maxBodyBytes: 1048576   # 1 MiB
```

Stores the responses of `POST /api/v1/sessions`, `POST …/pages`, `POST /api/v1/jobs` and `POST /api/v1/batch` that carried an `Idempotency-Key`, per client, for `ttl`, so a retried request returns the original response instead of creating a second session or job. `maxEntries` bounds memory (oldest evicted first) and responses above `maxBodyBytes` are not stored — a retry of those runs again. The store is per process; behind a load balancer, route retries to the same replica (hash on the client) or accept that a replay only works on the replica that served the original. See [Idempotency keys](/api/conventions/#idempotency-keys).

## Reference

| Key | Default |
| --- | --- |
| `server.host` | `127.0.0.1` |
| `server.port` | `9876` |
| `server.publicUrl` | — |
| `server.readTimeout` | `30s` |
| `server.writeTimeout` | `0s` |
| `server.idleTimeout` | `2m` |
| `server.shutdownTimeout` | `20s` |
| `server.drainDelay` | `0s` |
| `server.sessionHandoff` | `0s` |
| `server.drainGracePeriod` | `30s` |
| `server.requestTimeout` | `1m` |
| `server.nodeName` | host name |
| `server.affinity.cookie` | — |
| `server.affinity.path` | `/` |
| `server.affinity.secure` | `false` |
| `server.affinity.sameSite` | `lax` |
| `server.affinity.maxAge` | `0s` |
| `server.maxBodyBytes` | `33554432` |
| `server.maxHeaderBytes` | `262144` |
| `server.maxHeaderCount` | `100` |
| `server.streamWriteTimeout` | `30s` |
| `server.trustedProxies` | — |
| `server.tls.enabled` / `certFile` / `keyFile` | `false` / — / — |
| `server.tls.minVersion` | `1.2` |
| `server.tls.clientCAs` / `clientAuth` | — / `require` |
| `server.cors.enabled` | `false` |
| `server.cors.allowedOrigins` | `*` |
| `server.cors.allowedMethods` | `GET,POST,PUT,PATCH,DELETE,OPTIONS` |
| `server.cors.allowedHeaders` | `Authorization,Content-Type,Idempotency-Key,X-API-Key,X-Request-ID` |
| `server.cors.exposedHeaders` | `X-Request-ID,X-Surfmonkey-Duration,…` |
| `server.cors.allowCredentials` | `false` |
| `server.cors.maxAge` | `10m` |
| `server.compression.enabled` | `true` |
| `server.compression.minBytes` | `1024` |
| `server.compression.level` | `5` |
| `server.idempotency.enabled` | `true` |
| `server.idempotency.ttl` | `24h` |
| `server.idempotency.maxEntries` | `10000` |
| `server.idempotency.maxBodyBytes` | `1048576` |
