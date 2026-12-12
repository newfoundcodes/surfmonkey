---
title: Configuration examples
description: Ready-to-use configuration files for local development, a hardened internet-facing deployment, a container, a high-throughput scraping worker, a multi-tenant cluster node and a locked-down single-site renderer.
sidebar:
  order: 10
keywords: [configuration examples, production config, docker config, scraping config]
---

## Local development

Loopback only, no keys, localhost pages allowed, verbose logs.

```yaml title="surfmonkey.yaml"
server: { host: 127.0.0.1, port: 9876 }
security:
  urlPolicy: { allowLocalhost: true }   # what --profile development sets
logging: { level: debug }
```

```sh
surfmonkey serve
```

## Internet-facing render service

Behind a TLS-terminating proxy, keyed, rate limited, sized for a 4-core / 8 GB host.

```yaml title="/etc/surfmonkey/config.yaml"
server:
  host: 127.0.0.1          # only the proxy talks to us
  port: 9876
  publicUrl: https://render.example.com
  trustedProxies: ["127.0.0.1", "10.0.0.0/8"]
  requestTimeout: 90s
browser:
  poolSize: 2
  recycleAfterPages: 1000
  defaultTimezone: UTC
  defaultLocale: en-US
  blockedUrls: ["*://*.doubleclick.net/*", "*://*.googletagmanager.com/*"]
sessions:
  max: 48
  defaultTtl: 5m
  maxTtl: 30m
security:
  apiKeys: ["REPLACE_WITH_RANDOM_KEY_1", "REPLACE_WITH_RANDOM_KEY_2"]
  adminKeys: ["REPLACE_WITH_RANDOM_ADMIN_KEY"]
  maxConcurrentRequests: 10
  queueTimeout: 20s
  disableRawCdp: true
  rateLimit: { enabled: true, requestsPerSecond: 30, burst: 60, perApiKey: true }
limits:
  maxOperationTimeout: 3m
  maxHtmlLength: 4194304
jobs:
  workers: 2
  allowedCallbacks: ["hooks.example.com"]
logging: { level: info, format: json }
metrics: { enabled: true }
```

Keys are better supplied through `/etc/default/surfmonkey`:

```sh title="/etc/default/surfmonkey"
SURFMONKEY_SECURITY_API_KEYS=…,…
SURFMONKEY_SECURITY_ADMIN_KEYS=…
```

## Container

All interfaces inside the container, JSON logs, sandbox on (unprivileged user), tuned for `--shm-size=1g`.

```yaml title="config.yaml (mounted at /etc/surfmonkey/config.yaml)"
server: { host: 0.0.0.0, port: 9876 }
browser:
  noSandbox: false
  args: ["--disable-dev-shm-usage"]
  poolSize: 1
security:
  maxConcurrentRequests: 6
logging: { format: json }
```

```sh
docker run -d -p 9876:9876 --shm-size=1g \
  -v $PWD/config.yaml:/etc/surfmonkey/config.yaml:ro \
  -e SURFMONKEY_SECURITY_API_KEYS=… \
  ghcr.io/newfoundcodes/surfmonkey:latest
```

## High-throughput scraping worker

Background jobs, many slots, minimal buffers, aggressive recycling, resources blocked globally.

```yaml
server: { host: 0.0.0.0, requestTimeout: 45s }
browser:
  poolSize: 4
  maxPagesPerBrowser: 32
  recycleAfterPages: 300
  args: ["--disable-dev-shm-usage"]
  blockedUrls: ["*.png", "*.jpg", "*.gif", "*.webp", "*.woff", "*.woff2", "*.mp4", "*://*.doubleclick.net/*"]
sessions:
  max: 96
  defaultTtl: 2m
  maxConsoleEntries: 50
  maxNetworkEntries: 200
security:
  apiKeys: ["…"]
  maxConcurrentRequests: 24
  queueTimeout: 60s
  disableEvaluate: false
limits:
  maxOperationTimeout: 2m
  maxBatchSize: 25
  maxConcurrentBatchOps: 8
jobs:
  workers: 16
  queueSize: 5000
  retention: 10m
  maxResultBytes: 8388608
logging: { level: warn, format: json }
```

Pair it with a load balancer and several replicas; see [Scaling](/deployment/scaling/).

## Locked-down single-site renderer

Only one host may be rendered, no JavaScript from callers, no raw protocol, no admin API, no docs UI.

```yaml
server: { host: 0.0.0.0 }
security:
  apiKeys: ["…"]
  disableEvaluate: true
  disableRawCdp: true
  disableAdminApi: true
  urlPolicy:
    allowedHosts: ["app.example.com", "*.cdn.example.com"]
    blockPrivateNetworks: true
  maxConcurrentRequests: 4
jobs: { enabled: false }
docs: { enabled: false, openapi: true }
```

## Multi-tenant cluster node

One of several nodes behind `surfmonkey proxy` or a cookie-sticky ingress: named tenants with quotas, limits shared through Redis, a shared job queue with results in S3, sessions that survive a restart and a drain sequence for rolling deploys.

```yaml title="/etc/surfmonkey/config.yaml"
dataDir: /var/lib/surfmonkey
server:
  host: 0.0.0.0
  nodeName: render-2
  trustedProxies: ["10.0.0.0/8"]
  drainDelay: 10s
  sessionHandoff: 2m
  affinity: { cookie: surfmonkey_node }
sessions:
  max: 48
  defaultTtl: 10m
  persistence: { enabled: true, interval: 5m }
security:
  adminKeys: ["${OPS_KEY}"]
  maxConcurrentRequests: 10
  rateLimit:
    enabled: true
    requestsPerSecond: 20
    burst: 40
    perApiKey: true
    redis: { enabled: true, address: redis://cache.internal:6379/0, timeout: 50ms, failOpen: true }
  quotas: { enabled: true, daily: 5000, monthly: 100000 }
  tenants:
    - name: acme
      keys: ["${ACME_KEY}"]
      allowedHosts: ["*.acme.example"]
      defaults: { viewportWidth: 1440, viewportHeight: 900, timeout: 45s }
      limits: { maxConcurrent: 4, maxSessions: 8, daily: 20000 }
    - name: globex
      keys: ["${GLOBEX_KEY}"]
      limits: { maxConcurrent: 2, daily: 1000 }
limits:
  guards: { enabled: true, minFreeDiskBytes: 1073741824 }
  breaker: { enabled: true, minRequests: 10, failureRatio: 0.6 }
jobs:
  workers: 4
  queue: { backend: redis, lease: 1m }      # reuses security.rateLimit.redis
  results:
    backend: s3
    s3: { endpoint: https://s3.eu-central-1.amazonaws.com, region: eu-central-1, bucket: surfmonkey, prefix: results, accessKey: "${S3_KEY}", secretKey: "${S3_SECRET}" }
logging: { format: json }
```

```sh
surfmonkey proxy --listen 0.0.0.0:8080 --affinity-cookie surfmonkey_node \
  --node render-1=http://10.0.0.11:9876 --node render-2=http://10.0.0.12:9876
```

## Validating any of these

```sh
surfmonkey config validate --config ./surfmonkey.yaml
surfmonkey config show --config ./surfmonkey.yaml
```
