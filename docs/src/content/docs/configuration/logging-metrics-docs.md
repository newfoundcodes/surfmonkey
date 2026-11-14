---
title: Logging, metrics and docs
description: Log level, format and destination, request and browser logging, Prometheus metrics exposure and the OpenAPI and interactive documentation endpoints.
sidebar:
  order: 8
keywords: [logging, json logs, log file, prometheus, metrics, docs endpoint, openapi settings]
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

The `info` block of the generated document comes from these values; `externalUrl` is linked as `externalDocs`. Disable `docs.enabled` on hardened deployments if you do not want the interactive UI exposed (it loads Scalar's assets from a CDN in the browser of whoever opens it); the API itself is unaffected.

## Reference

| Key | Default |
| --- | --- |
| `logging.level` | `info` |
| `logging.format` | `text` |
| `logging.requestLogging` | `true` |
| `logging.browserLogging` | `false` |
| `logging.addSource` | `false` |
| `logging.file` | — |
| `metrics.enabled` | `true` |
| `metrics.path` | `/metrics` |
| `metrics.requireAuth` | `false` |
| `docs.enabled` | `true` |
| `docs.openapi` | `true` |
| `docs.title` … `docs.externalUrl` | see above |
