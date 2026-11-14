---
title: Configuration examples
description: Ready-to-use configuration files for local development, a hardened internet-facing deployment, a container, a high-throughput scraping worker and a locked-down single-site renderer.
sidebar:
  order: 9
keywords: [configuration examples, production config, docker config, scraping config]
---

## Local development

Loopback only, no keys, localhost pages allowed, verbose logs.

```yaml title="surfmonkey.yaml"
server: { host: 127.0.0.1, port: 9876 }
security:
  urlPolicy: { allowLocalhost: true }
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

## Validating any of these

```sh
surfmonkey config validate --config ./surfmonkey.yaml
surfmonkey config show --config ./surfmonkey.yaml
```
