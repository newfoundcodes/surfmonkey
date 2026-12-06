---
title: Jobs
description: Enabling the asynchronous job queue, worker count, queue size, result retention and size, scheduling limits, webhook timeouts, retries, signing secret and allowed callback hosts, where binary results are stored, how job records survive restarts and how several nodes share one queue through Redis.
sidebar:
  order: 7
keywords: [jobs config, workers, queue size, retention, webhook, callbacks, webhook secret, result store, s3, sqlite, persistence, redis streams, distributed queue]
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
  persistence:
    backend: sqlite          # sqlite | memory
    path: ""                 # default <dataDir>/jobs.db
    requeueInterrupted: true
  queue:
    backend: memory          # memory | redis
    redis:
      address: ""            # falls back to security.rateLimit.redis
      username: ""
      password: ""
      db: 0
      tls: false
      timeout: 2s
    keyPrefix: "surfmonkey:jobs:"
    group: workers
    lease: 1m
```

- `enabled: false` removes the `/api/v1/jobs` routes and the `jobs` capability.
- `workers` run jobs concurrently; each takes a browser slot while running, so they share `security.maxConcurrentRequests` with synchronous requests. A background-only instance might use `workers: 8` with `maxConcurrentRequests: 8`; with the shared Redis queue, `workers: 0` makes a node that accepts and serves jobs but runs none.
- `queueSize` bounds waiting jobs; submissions beyond it get `429 limit_exceeded`.
- `retention` keeps finished jobs and their results for polling; `maxResultBytes` fails jobs whose result would exceed it (`result_too_large`). Memory use is roughly the sum of retained results — size accordingly or fetch and delete results promptly.
- `callbackTimeout` and `callbackRetries` control webhook delivery (exponential backoff starting at 1 s).
- `allowedCallbacks` is a list of host globs permitted as `callbackUrl`. When empty, callbacks are checked against the [URL policy](/configuration/security/#url-policy), which blocks private networks by default; list your internal webhook receivers here to allow them explicitly. A listed host is trusted as it is: the connection goes where its name leads, and the URL policy does not judge the address. Without the list the policy judges the address of every delivery, and every redirect of a receiver is checked like the URL.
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

Several Surfmonkey instances can share one bucket (job ids are unique per instance and random). With the default `queue.backend: memory` a job is still owned by the instance that accepted it — poll it there (the `node` field and the `Surfmonkey-Node` header name it, and [`surfmonkey proxy`](/deployment/scaling/#surfmonkey-proxy) routes by it) or use the result link. With `queue.backend: redis` any node answers for any job, which is why that mode requires `dir` or `s3`.

## Persistence

[0004](/concepts/decisions/0004-in-memory-jobs/) records why the queue lives in the server's memory, with SQLite behind it and Redis only for a cluster.

`persistence.backend: sqlite` (the default) writes every job record, its queue position and every webhook delivery attempt to an embedded database at `persistence.path` (default `<dataDir>/jobs.db`, see [`dataDir`](/configuration/overview/#data-directory)). After a restart:

- queued and scheduled jobs are back on the queue in their original order;
- jobs that were running are put back on the queue (`requeueInterrupted: true`, at most twice — the job document counts `interruptions`) or fail with `interrupted` when `requeueInterrupted` is `false` or the limit is reached;
- webhooks that were still due are delivered, continuing the attempt numbering so `Surfmonkey-Webhook-Id` stays unique;
- finished jobs are listed until their retention ends. A succeeded job whose binary result lived in the `memory` result store of the previous process is marked `resultExpired: true` and its `/result` answers `410 result_missing`; use the `dir` or `s3` store when results must survive restarts too.

`GET /api/v1/jobs/{id}/callbacks` lists the recorded delivery attempts, `GET /api/v1/jobs/stats` reports the store, write failures (`persistErrors`) and what the last start recovered. `backend: memory` restores the previous behaviour where a restart forgets every job. When the default database location is not writable and neither `dataDir` nor `persistence.path` is set, the server logs a warning and runs with the memory store rather than refusing to start; an explicit path that cannot be opened is an error.

## Shared queue across nodes

`queue.backend: redis` makes every node pointed at the same Redis pull from one queue:

- job records live in Redis (the `jobs.persistence` settings are not used), so a job submitted to one node can be polled, cancelled or deleted through any other, and `GET /api/v1/jobs` lists the whole cluster;
- queued jobs wait in Redis Streams (one per priority band: positive, zero, negative `priority`) behind a consumer group named `queue.group`; scheduled jobs (`notBefore`) wait in a sorted set and are promoted when due;
- a running job is a pending stream entry that its node keeps claiming every third of `queue.lease`; a node that stops heartbeating (crash, network partition, SIGKILL) loses the job after the lease, another node runs it again (`interruptions` counts this, `persistence.requeueInterrupted` and the same limit of two apply) or fails it with `interrupted`;
- a node that shuts down cleanly hands its running jobs straight back to the queue instead of waiting for the lease to expire;
- cancelling a job running on another node is relayed over Redis pub/sub; a webhook interrupted by a crash is replayed by the node that takes the job over.

Results must be reachable from every node, so `results.backend` has to be `dir` on a shared mount or `s3` (`memory` is refused by validation). `queue.redis` names the connection; when `address` is empty the `security.rateLimit.redis` settings are reused, so one Redis serves rate limits, quotas and jobs. Keep `queue.lease` longer than any pause a healthy node may take (garbage collection, Redis failover) and shorter than the delay you accept before a dead node's jobs restart elsewhere. Jobs are at-least-once in this mode: a node that stalls longer than the lease and then resumes runs a job another node may also be running; make job side effects (webhook receivers, downstream writes) idempotent. `GET /api/v1/jobs/stats` returns a `cluster` object with the consumer name, pending entries, scheduled jobs and the reclaim counters; `surfmonkey doctor` checks the Redis connection and reports the stored job count.

```yaml
jobs:
  queue:
    backend: redis
    redis:
      address: redis://cache.internal:6379/1
    lease: 1m
  results:
    backend: s3
    s3: { endpoint: https://s3.eu-central-1.amazonaws.com, bucket: surfmonkey, prefix: results, accessKey: …, secretKey: … }
```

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
| `jobs.persistence.backend` | `sqlite` |
| `jobs.persistence.path` | `<dataDir>/jobs.db` |
| `jobs.persistence.requeueInterrupted` | `true` |
| `jobs.queue.backend` | `memory` |
| `jobs.queue.redis.address` / `username` / `password` / `db` / `tls` | — (falls back to `security.rateLimit.redis`) |
| `jobs.queue.redis.timeout` | `2s` |
| `jobs.queue.keyPrefix` | `surfmonkey:jobs:` |
| `jobs.queue.group` | `workers` |
| `jobs.queue.lease` | `1m` |
