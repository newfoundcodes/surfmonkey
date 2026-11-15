---
title: Server
description: Listener address, public URL, HTTP timeouts, body limit, trusted proxies, TLS, CORS, response compression and the Idempotency-Key store.
sidebar:
  order: 2
keywords: [server, host, port, tls, cors, timeouts, trusted proxies, public url]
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
```

`requestTimeout` is the one clients notice: it is the default `timeout` of every browser operation. Raise it for slow sites, lower it to fail fast. The hard cap a client can request is `limits.maxOperationTimeout`. Keep `writeTimeout` at zero unless you also keep every request shorter than it — a write timeout cuts SSE streams and large PDFs.

## Body limit

```yaml
server:
  maxBodyBytes: 33554432   # 32 MiB
```

Applies to every request body (JSON, uploaded file content as base64, inline HTML). Requests above it get `413 payload_too_large` before any parsing.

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

Serves HTTPS directly with Go's TLS stack (TLS 1.2+, modern cipher suites, HTTP/2). Files are read at start-up; rotate by restarting. Most deployments terminate TLS in a reverse proxy instead — see [Reverse proxy](/deployment/reverse-proxy/).

## CORS

```yaml
server:
  cors:
    enabled: true
    allowedOrigins: ["https://app.example.com", "*.staging.example.com"]
    allowedMethods: ["GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"]
    allowedHeaders: ["Authorization", "Content-Type", "X-API-Key", "X-Request-ID"]
    exposedHeaders: ["X-Request-ID", "X-Surfmonkey-Duration", "X-Surfmonkey-Final-URL", "X-Surfmonkey-Status", "X-Surfmonkey-Width", "X-Surfmonkey-Height"]
    allowCredentials: false
    maxAge: 10m
```

Origins match exactly or by `*.suffix`; `*` allows any origin (then `Access-Control-Allow-Origin: *` is sent unless credentials are allowed, in which case the request origin is echoed with `Vary: Origin`). Preflight requests are answered by the middleware with `204`. Disallowed origins receive no CORS headers (`403` on preflight). Remember that a browser-side caller needs an API key, which it cannot hide; prefer calling Surfmonkey from your backend.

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
| `server.requestTimeout` | `1m` |
| `server.maxBodyBytes` | `33554432` |
| `server.trustedProxies` | — |
| `server.tls.enabled` / `certFile` / `keyFile` | `false` / — / — |
| `server.cors.enabled` | `false` |
| `server.cors.allowedOrigins` | `*` |
| `server.cors.allowedMethods` | `GET,POST,PUT,PATCH,DELETE,OPTIONS` |
| `server.cors.allowedHeaders` | `Authorization,Content-Type,X-API-Key,X-Request-ID` |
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
