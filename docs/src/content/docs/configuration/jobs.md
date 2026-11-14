---
title: Jobs
description: Enabling the asynchronous job queue, worker count, queue size, result retention and size, webhook timeouts, retries and allowed callback hosts.
sidebar:
  order: 7
keywords: [jobs config, workers, queue size, retention, webhook, callbacks]
---

```yaml
jobs:
  enabled: true
  workers: 2
  queueSize: 256
  retention: 30m
  maxResultBytes: 67108864   # 64 MiB
  callbackTimeout: 15s
  callbackRetries: 3
  allowedCallbacks: []
```

- `enabled: false` removes the `/api/v1/jobs` routes and the `jobs` capability.
- `workers` run jobs concurrently; each takes a browser slot while running, so they share `security.maxConcurrentRequests` with synchronous requests. A background-only instance might use `workers: 8` with `maxConcurrentRequests: 8`.
- `queueSize` bounds waiting jobs; submissions beyond it get `429 limit_exceeded`.
- `retention` keeps finished jobs and their results for polling; `maxResultBytes` fails jobs whose result would exceed it (`result_too_large`). Memory use is roughly the sum of retained results — size accordingly or fetch and delete results promptly.
- `callbackTimeout` and `callbackRetries` control webhook delivery (exponential backoff starting at 1 s).
- `allowedCallbacks` is a list of host globs permitted as `callbackUrl`. When empty, callbacks are checked against the [URL policy](/configuration/security/#url-policy), which blocks private networks by default; list your internal webhook receivers here to allow them explicitly.

See the [jobs guide](/guides/jobs/) for the client side.

## Reference

| Key | Default |
| --- | --- |
| `jobs.enabled` | `true` |
| `jobs.workers` | `2` |
| `jobs.queueSize` | `256` |
| `jobs.retention` | `30m` |
| `jobs.maxResultBytes` | `67108864` |
| `jobs.callbackTimeout` | `15s` |
| `jobs.callbackRetries` | `3` |
| `jobs.allowedCallbacks` | — |
