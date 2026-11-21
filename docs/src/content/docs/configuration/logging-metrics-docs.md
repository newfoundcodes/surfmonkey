---
title: Logging, metrics and docs
description: Log level, format and destination, request and browser logging, the audit log of authenticated actions, Prometheus metrics exposure and the OpenAPI and interactive documentation endpoints.
sidebar:
  order: 8
keywords: [logging, json logs, log file, audit log, prometheus, metrics, docs endpoint, openapi settings]
---

## Logging

```yaml
logging:
  level: info          # debug, info, warn, error
  format: text         # or json
  requestLogging: true
  browserLogging: false
  addSource: false
  file: ""             # append to a file instead of stderr
```

Logs use Go's structured `slog`. `text` is readable in a terminal and journald; `json` is for log pipelines. Every request produces one line at `info` (`warn` for 4xx, `error` for 5xx) with method, path, status, bytes, duration, client IP, request id and user agent — except health and metrics probes, which are logged only when they fail. `debug` adds browser launch details, interception decisions and protocol errors; `browserLogging` forwards Chromium's own stderr (noisy, but invaluable when the browser will not start).

`file` appends to a path; the directory is created when missing. Rotation is left to `logrotate`/`newsyslog` (send no signal — the file is reopened on restart only), or keep logging to stderr and let the service manager handle it. The Windows package sets `file` because services have no console.

### Audit log

```yaml
logging:
  audit:
    enabled: true
    path: /var/log/surfmonkey/audit.log   # JSON lines; rotated by size
    stdout: false                         # also (or only, with no path) to stdout
    maxSizeMb: 64
    maxFiles: 5
    includeReads: false
```

A second, append-only log answers *who did what to which site*: one JSON line per authenticated action with the actor (key name and kind, tenant, scopes, whether a token was used), the client address, the operation, method, path, status, error code, the target URLs, session, page and job ids, bytes in and out and the duration — never a secret. Admin actions (`key.create`, `key.rotate`, `key.revoke`, `reload`, …), browser operations and every non-GET request are recorded; plain reads are not unless `includeReads` is on. Files are rotated at `maxSizeMb` into `path.1 … path.N` and created with mode 0600. Shipping, retention and queries are described in [Audit log](/operations/audit-log/).

## Metrics

```yaml
metrics:
  enabled: true
  path: /metrics
  requireAuth: false
```

Prometheus text exposition at `path`, unauthenticated by default so scrapers need no key. `requireAuth: true` protects it with the API keys; `GET /api/v1/admin/metrics` always serves the same data behind the admin key. The [metrics reference](/reference/metrics/) lists every series and [Observability](/operations/observability/) suggests alerts.

## Docs and OpenAPI

```yaml
docs:
  enabled: true                 # /docs interactive reference
  openapi: true                 # /openapi.json and /openapi.yaml
  title: Surfmonkey API
  description: HTTP API for driving headless Chromium…
  contactName: Surfmonkey
  contactUrl: https://github.com/newfoundcodes/surfmonkey
  licenseName: MIT
  licenseUrl: https://opensource.org/licenses/MIT
  externalUrl: https://newfoundcodes.github.io/surfmonkey
```

The `info` block of the generated document comes from these values; `externalUrl` is linked as `externalDocs`.

### What the reference page loads

`/docs` is one HTML page that loads [Scalar](https://github.com/scalar/scalar)'s standalone bundle in the browser of whoever opens it. The bundle is pinned to one version and one file on jsDelivr and carries a Subresource Integrity hash, so a changed or tampered file is refused by the browser rather than run; the page's `Content-Security-Policy` allows scripts from exactly that URL (no inline script, no `eval`), styles from the page itself, images and fonts from the page itself and `data:` URLs, and connections only to this server — Scalar is configured without its request proxy (`proxy.scalar.com`) and without Google Fonts, so nothing about your API or your visitors leaves your origin. `Cross-Origin-Opener-Policy: same-origin` and `Referrer-Policy: no-referrer` complete the page's headers.

```yaml
docs:
  scriptUrl: https://assets.internal/scalar/standalone.js   # self-hosted copy for air-gapped deployments
  scriptIntegrity: sha384-…                                  # its SRI hash; the policy and the tag follow the URL
```

Air-gapped deployments set `docs.scriptUrl` to a copy of `@scalar/api-reference/dist/browser/standalone.js` served from their own origin (and `docs.scriptIntegrity` to its hash, `openssl dgst -sha384 -binary standalone.js | base64`); the policy then allows that URL instead of the CDN. Disable `docs.enabled` on hardened deployments that do not want the UI exposed at all; the API and `/openapi.json` are unaffected.

## Reference

| Key | Default |
| --- | --- |
| `logging.level` | `info` |
| `logging.format` | `text` |
| `logging.requestLogging` | `true` |
| `logging.browserLogging` | `false` |
| `logging.addSource` | `false` |
| `logging.file` | — |
| `logging.audit.enabled` | `false` |
| `logging.audit.path` / `stdout` | — / `false` |
| `logging.audit.maxSizeMb` / `maxFiles` | `64` / `5` |
| `logging.audit.includeReads` | `false` |
| `metrics.enabled` | `true` |
| `metrics.path` | `/metrics` |
| `metrics.requireAuth` | `false` |
| `docs.enabled` | `true` |
| `docs.openapi` | `true` |
| `docs.title` … `docs.externalUrl` | see above |
| `docs.scriptUrl`, `docs.scriptIntegrity` | — (pinned CDN bundle with its hash) |
