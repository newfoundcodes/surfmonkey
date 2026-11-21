---
title: Hardening
description: A layered checklist for running Surfmonkey safely — network isolation, authentication, feature switches, browser sandboxing, resource limits, secrets, logging and updates.
sidebar:
  order: 9
keywords: [hardening, security checklist, sandbox, network policy, secrets]
---

Follow the layers from the outside in; each one assumes the previous may fail.

## 1. Network placement

- Bind to loopback or a private interface; expose through a [reverse proxy](/deployment/reverse-proxy/) with TLS.
- Put the server in a network segment that **cannot reach** internal services, cloud metadata (`169.254.169.254`), databases or admin panels. The URL policy blocks these on navigations, but defence in depth matters when a page can still fetch sub-resources.
- Egress allow-lists (firewall, Kubernetes `NetworkPolicy`, security groups) to the internet only.

## 2. Authentication

- `security.apiKeys` always; `security.adminKeys` distinct from user keys.
- Rotate keys by overlapping old and new; keys live in environment files or secret stores, not in the YAML committed to a repository.
- Edge authentication (OAuth proxy, mTLS, signed JWTs) in front, with the proxy injecting the Surfmonkey key.
- `security.allowQueryKey` off unless `EventSource` clients need it; then only over TLS.

## 3. URL policy

- `blockPrivateNetworks: true`, `allowLocalhost: false`, `allowFileUrls: false`, `allowDataUrls: false` (all defaults).
- `allowedHosts` for single-purpose deployments; `deniedHosts` for known internal domains (`*.corp.example.com`, `*.internal`).
- `jobs.allowedCallbacks` restricted to your webhook receivers.

## 4. Feature switches

- `disableRawCdp: true` unless you need it.
- `disableEvaluate: true` when callers are not fully trusted (removes `evaluate`, `assert`, `waitForFunction`, `function` waits, `injectScripts`, init scripts).
- `disableAdminApi: true` on instances exposed to tenants; manage through a separate admin instance or the CLI on the host.
- `docs.enabled: false` if you do not want the interactive UI public (it loads assets from a CDN in the viewer's browser).

## 5. Browser sandboxing

- Run as an unprivileged user with the Chromium sandbox **on** (`browser.noSandbox: false`): system user on Linux, UID 10001 in the Debian image, UID 65532 in the distroless image, a service account on Windows. Chromium cannot sandbox as root, and `surfmonkey doctor` warns when it runs as root.
- Where user namespaces are blocked, prefer enabling them (`sysctl kernel.unprivileged_userns_clone=1`, the packaged AppArmor profile on Ubuntu 24.04+, the shipped [seccomp profile](/deployment/docker/#shared-memory-and-the-sandbox) for containers) over disabling the sandbox.
- Decide what should happen when the sandbox is unavailable. The packaged configurations for Linux and macOS set `browser.sandboxFallback: false`, so a host that cannot sandbox refuses to start instead of running quietly without it; only the container image keeps the fallback on, because runtimes differ, and it reports `sandbox: false` in `/api/v1/system/info` and `[WARN] sandbox off` in `doctor` when it fired. Turn the fallback off in containers too once the seccomp profile is in place, and alert on `sandbox: false` either way.
- Keep `ignoreCertificateErrors` off; use per request `ignoreHttpsErrors` for known test hosts only.
- Keep the browser current by keeping Surfmonkey current: each release embeds a pinned Chrome for Testing build (`surfmonkey version` prints it) and the weekly update workflow tracks Chrome's stable channel. If you run a system browser through `browser.path`, its updates are your responsibility (the nightly CI tests against stable, beta and canary).
- Prefer `browser.source: bundled` on hardened hosts so a stray system Chrome can never be picked up.

## 6. Resource limits

- Size `security.maxConcurrentRequests`, `sessions.max`, `browser.poolSize` to the host and set `MemoryMax`/container memory limits with headroom.
- Lower `limits.maxOperationTimeout`, `limits.maxHtmlLength`, `limits.maxUploadBytes` and `limits.maxDownloadBytes` to what your use case needs.
- `security.rateLimit` on, `perApiKey: true` for multi-tenant keys.
- Short `sessions.defaultTtl`/`maxTtl`; `jobs.retention` and `jobs.maxResultBytes` sized to memory.

## 7. Secrets and logs

- Keys are redacted in `config show`, the admin config endpoint and logs; still, avoid putting secrets in URLs (`?api_key`) and in `metadata` of sessions and jobs, which is echoed back and logged at debug level.
- Request logs contain URLs rendered by clients; treat them as sensitive if the URLs carry tokens.
- `logging.format: json` to a central store with retention; alert on `url_denied` spikes (someone is probing) and `unauthorized` bursts.

## 8. Host and service

- The systemd unit's hardening directives stay on; add `MemoryMax`, `CPUQuota`, `TasksMax` drop-ins.
- Containers: the `-distroless` image (no shell, no package manager, non-root), `cap_drop: [ALL]`, the shipped seccomp profile, read-only root filesystem with `tmpfs` for `/tmp`, `/dev/shm` and `/var/lib/surfmonkey`, no privileged mode. Verify what you pull: images and release assets are signed and attested ([Verifying releases](/deployment/verifying-releases/)).
- Keep the binary current; subscribe to releases and the security advisories of the repository.

## 9. Verify

```sh
# from a host that should NOT be able to reach internal services through Surfmonkey
curl -s -X POST https://render.example.com/api/v1/text -H "X-API-Key: $KEY" \
  -d '{"url":"http://169.254.169.254/latest/meta-data/"}' | jq .code        # "url_denied"
curl -s -X POST https://render.example.com/api/v1/text -H "X-API-Key: $KEY" \
  -d '{"url":"http://10.0.0.5:8080/"}' | jq .code                            # "url_denied"
curl -s https://render.example.com/api/v1/admin/config | jq .status          # 401 / 403
curl -s https://render.example.com/api/v1/capabilities -H "X-API-Key: $KEY" | jq '{evaluate, rawCdp, admin, fileUrls, privateNetworks}'
```

Report anything that gets through: see the [security policy](/project/security/).
