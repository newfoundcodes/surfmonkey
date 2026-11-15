---
title: Jobs
description: Enabling the asynchronous job queue, worker count, queue size, result retention and size, scheduling limits, webhook timeouts, retries, signing secret and allowed callback hosts, and where binary results are stored.
sidebar:
  order: 7
keywords: [jobs config, workers, queue size, retention, webhook, callbacks, webhook secret, result store, s3]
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
  webhookSecret: ""
  maxDelay: 24h
  results:
    backend: memory          # memory | dir | s3
    dir: ""
    presignTtl: 1h
    s3:
      endpoint: ""
      region: us-east-1
      bucket: ""
      prefix: ""
      accessKey: ""
      secretKey: ""
      sessionToken: ""
      pathStyle: false
      publicBase: ""
```

- `enabled: false` removes the `/api/v1/jobs` routes and the `jobs` capability.
- `workers` run jobs concurrently; each takes a browser slot while running, so they share `security.maxConcurrentRequests` with synchronous requests. A background-only instance might use `workers: 8` with `maxConcurrentRequests: 8`.
- `queueSize` bounds waiting jobs; submissions beyond it get `429 limit_exceeded`.
- `retention` keeps finished jobs and their results for polling; `maxResultBytes` fails jobs whose result would exceed it (`result_too_large`). Memory use is roughly the sum of retained results — size accordingly or fetch and delete results promptly.
- `callbackTimeout` and `callbackRetries` control webhook delivery (exponential backoff starting at 1 s).
- `allowedCallbacks` is a list of host globs permitted as `callbackUrl`. When empty, callbacks are checked against the [URL policy](/configuration/security/#url-policy), which blocks private networks by default; list your internal webhook receivers here to allow them explicitly.
- `webhookSecret` signs every webhook with `Surfmonkey-Signature: t=…,v1=…` (HMAC-SHA256); jobs may override it with their own `callbackSecret`. Set it from the environment (`SURFMONKEY_JOBS_WEBHOOK_SECRET`) rather than in a file that is checked in; the admin configuration view redacts it.
- `maxDelay` caps how far in the future `notBefore`/`delayMs` may schedule a job.

See the [jobs guide](/guides/jobs/) for the client side.

## Result stores

`results.backend` decides where binary results (images, PDFs, archives, videos) are kept between a job finishing and its result being fetched or purged. JSON results always stay in the job record.

- `memory` — in the process, the default. Memory use is roughly the sum of retained results.
- `dir` — one file per job under `results.dir` (created if missing, must be writable by the service user). Files are removed with their job and leftovers from a previous run are ignored; put the directory on a local disk, not on the network.
- `s3` — objects at `results.s3.prefix/<job id>` in `results.s3.bucket`, written with SigV4 using `accessKey`/`secretKey` (and `sessionToken` for temporary credentials). `endpoint` is the service URL (`https://s3.eu-central-1.amazonaws.com`, `http://minio:9000`), `region` the signing region, `pathStyle: true` is needed by most self-hosted services (MinIO, Ceph, LocalStack). Pre-signed download links are valid for `presignTtl`; when clients reach the storage through another address than the server does (a public MinIO hostname, a CDN), set `publicBase` and it is substituted into the links. The only bucket permissions needed are `PutObject`, `GetObject` and `DeleteObject` on the prefix.

```yaml
jobs:
  results:
    backend: s3
    presignTtl: 30m
    s3:
      endpoint: http://minio:9000
      region: us-east-1
      bucket: surfmonkey
      prefix: results
      accessKey: surfmonkey
      secretKey: ${MINIO_SECRET}
      pathStyle: true
      publicBase: https://files.example.com
```

Several Surfmonkey instances can share one bucket (job ids are unique per instance and random), but jobs themselves are still per instance: a job must be polled on the instance that accepted it unless the result link is used.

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
| `jobs.webhookSecret` | — |
| `jobs.maxDelay` | `24h` |
| `jobs.results.backend` | `memory` |
| `jobs.results.dir` | — |
| `jobs.results.presignTtl` | `1h` |
| `jobs.results.s3.endpoint` | — |
| `jobs.results.s3.region` | `us-east-1` |
| `jobs.results.s3.bucket` | — |
| `jobs.results.s3.prefix` | — |
| `jobs.results.s3.accessKey` / `secretKey` / `sessionToken` | — |
| `jobs.results.s3.pathStyle` | `false` |
| `jobs.results.s3.publicBase` | — |
