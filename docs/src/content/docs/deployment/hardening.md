---
title: Hardening
description: A layered checklist for running Surfmonkey safely — network isolation, scoped keys and tokens, URL policy and egress controls, feature switches and registered scripts, browser sandboxing and the hardening profile, resource limits, secrets, the audit log, host and container settings, verified releases.
sidebar:
  order: 9
keywords: [hardening, security checklist, scopes, tokens, egress, sandbox, seccomp, distroless, audit log, secrets, network policy]
---

Follow the layers from the outside in; each one assumes the previous may fail.

`--profile production` (or `profile: production` in the file) applies most of the settings below at once: `browser.hardened`, no sandbox fallback, no raw CDP, no third-party credentials, per-key rate limits, a redirect cap, JSON logs and the audit log. It also refuses to start, and to answer anonymous requests, without an API key or required client certificates. Anything you set yourself overrides it, and `surfmonkey doctor` reports it ([Profiles](/configuration/overview/#profiles)); the layers below still apply, because a profile cannot choose your network, your key scopes or your allow-lists.

## 1. Network placement

- Bind to loopback or a private interface; expose through a [reverse proxy](/deployment/reverse-proxy/) with TLS.
- Put the server in a network segment that **cannot reach** internal services, cloud metadata (`169.254.169.254`), databases or admin panels. The URL policy blocks these on navigations, but defence in depth matters when a page can still fetch sub-resources.
- Egress allow-lists (firewall, Kubernetes `NetworkPolicy`, security groups) to the internet only.

## 2. Authentication

- Keys always. Prefer [named keys](/api/authentication/#named-keys) with the smallest scopes that do the job (`capture` alone for a renderer, no `cdp` unless needed), an expiry, and `allowedHosts` where the targets are known; keep `admin` on one or two keys that clients never see.
- Store hashes, not secrets, in configuration you commit (`surfmonkey keys generate`); feed secrets from files or a secret store ([Secrets](/configuration/security/#secrets)); rotate named keys in place with a grace period, flat keys by overlapping old and new; revoke what is not used (`lastUsedAt` in `GET /api/v1/admin/keys`).
- Set `security.tokens.secret` and let browser clients use [short-lived, session-bound tokens](/api/authentication/#short-lived-tokens-for-urls); leave `security.allowQueryKey` off.
- Edge authentication (OAuth proxy, signed JWTs) in front with the proxy injecting the Surfmonkey key, or terminate [mutual TLS](/configuration/server/#mutual-tls) at Surfmonkey and map client certificates to identities.

## 3. URL policy and egress

- `blockPrivateNetworks: true`, `allowLocalhost: false`, `allowFileUrls: false`, `allowDataUrls: false` (all defaults).
- `allowedHosts` for single-purpose deployments; `deniedHosts` for known internal domains (`*.corp.example.com`, `*.internal`); per-tenant and per-key `allowedHosts` for shared deployments.
- `jobs.allowedCallbacks` restricted to your webhook receivers.
- `security.egress.thirdPartyCredentials: false` so a page cannot forward the credentials a client attached to a render; `limits.maxRedirects: 10` and a `limits.maxResourceBytes` sized to your pages ([Egress controls](/configuration/limits/#egress-controls)).

## 4. Feature switches

- `disableRawCdp: true` unless you need it (or grant the `cdp` scope to the one key that does).
- `disableEvaluate: true` when callers are not fully trusted (removes `evaluate`, `assert`, `waitForFunction`, `function` waits, `injectScripts`, init scripts); put the JavaScript your use case needs under `security.scripts.dir` and let clients run it by id ([Registered scripts](/configuration/security/#registered-scripts)).
- `disableAdminApi: true` on instances exposed to tenants; manage through a separate admin instance or the CLI on the host.
- `docs.enabled: false` if you do not want the interactive UI public, or `docs.scriptUrl` to serve its pinned bundle from your own origin.

## 5. Browser sandboxing

- Run as an unprivileged user with the Chromium sandbox **on** (`browser.noSandbox: false`): system user on Linux, UID 10001 in the Debian image, UID 65532 in the distroless image, a service account on Windows. Chromium cannot sandbox as root, and `surfmonkey doctor` warns when it runs as root.
- Where user namespaces are blocked, prefer enabling them (`sysctl kernel.unprivileged_userns_clone=1`, the packaged AppArmor profile on Ubuntu 24.04+, the shipped [seccomp profile](/deployment/docker/#shared-memory-and-the-sandbox) for containers) over disabling the sandbox.
- Decide what should happen when the sandbox is unavailable. The packaged configurations for Linux and macOS set `browser.sandboxFallback: false`, so a host that cannot sandbox refuses to start instead of running quietly without it; only the container image keeps the fallback on, because runtimes differ, and it reports `sandbox: false` in `/api/v1/system/info` and `[WARN] sandbox off` in `doctor` when it fired. Turn the fallback off in containers too once the seccomp profile is in place, and alert on `sandbox: false` either way.
- `browser.hardened: true` on anything that renders pages you do not control: no traffic Chromium starts on its own, no device or advertising APIs in pages ([Hardening profile](/configuration/browser/#hardening-profile)).
- Keep `ignoreCertificateErrors` off; use per request `ignoreHttpsErrors` for known test hosts only.
- Keep the browser current by keeping Surfmonkey current: each release embeds a pinned Chrome for Testing build (`surfmonkey version` prints it) and the weekly update workflow tracks Chrome's stable channel. If you run a system browser through `browser.path`, its updates are your responsibility (the nightly CI tests against stable, beta and, on Linux, dev).
- Prefer `browser.source: bundled` on hardened hosts so a stray system Chrome can never be picked up.

## 6. Resource limits

- Size `security.maxConcurrentRequests`, `sessions.max`, `browser.poolSize` to the host and set `MemoryMax`/container memory limits with headroom.
- Lower `limits.maxOperationTimeout`, `limits.maxHtmlLength`, `limits.maxUploadBytes` and `limits.maxDownloadBytes` to what your use case needs.
- `security.rateLimit` on, `perApiKey: true` for multi-tenant keys.
- Short `sessions.defaultTtl`/`maxTtl`; `jobs.retention` and `jobs.maxResultBytes` sized to memory.

## 7. Secrets and logs

- Secrets come from mounted files or a secret store (`SURFMONKEY_*_FILE`, `file:`, `exec:`), never from a committed YAML or a process list; keys are redacted in `config show`, the admin config endpoint and logs; still, avoid putting secrets in URLs and in `metadata` of sessions and jobs, which is echoed back and logged at debug level.
- Request logs contain URLs rendered by clients; treat them as sensitive if the URLs carry tokens.
- `logging.format: json` to a central store with retention; alert on `url_denied` spikes (someone is probing), `unauthorized` bursts and `insufficient_scope` (a key used beyond its grant).
- `logging.audit.enabled: true` with the file shipped off the host and kept longer than request logs: it is the record of who rendered what and who changed which key ([Audit log](/operations/audit-log/)).

## 8. Host and service

- The systemd unit's hardening directives stay on; add `MemoryMax`, `CPUQuota`, `TasksMax` drop-ins.
- Containers: the `-distroless` image (no shell, no package manager, non-root), `cap_drop: [ALL]`, the shipped seccomp profile, read-only root filesystem with `tmpfs` for `/tmp`, `/dev/shm` and `/var/lib/surfmonkey`, no privileged mode. Verify what you pull: images and release assets are signed and attested ([Verifying releases](/deployment/verifying-releases/)).
- Keep the binary current; subscribe to releases and the security advisories of the repository.

## 9. Verify

```sh
# from a host that should NOT be able to reach internal services through Surfmonkey
curl -s -X POST https://render.example.com/api/v1/text -H "X-API-Key: $KEY" \
  -H 'Content-Type: application/json' -d '{"url":"http://169.254.169.254/latest/meta-data/"}' | jq .code  # "url_denied"
curl -s -X POST https://render.example.com/api/v1/text -H "X-API-Key: $KEY" \
  -H 'Content-Type: application/json' -d '{"url":"http://10.0.0.5:8080/"}' | jq .code  # "url_denied"
curl -s https://render.example.com/api/v1/admin/config | jq .status          # 401 / 403
curl -s https://render.example.com/api/v1/capabilities -H "X-API-Key: $KEY" | jq '{evaluate, scripts, rawCdp, admin, fileUrls, privateNetworks, auth, browser: {hardened: .browser.hardened}}'
curl -s https://render.example.com/api/v1/system/info -H "X-API-Key: $ADMIN" | jq '.browserRuntime | {sandbox, sandboxFallback, hardened}'   # true, false, true
curl -s -X POST https://render.example.com/api/v1/sessions -H "X-API-Key: $CAPTURE_ONLY_KEY" -H 'Content-Type: application/json' -d '{}' | jq .code  # "insufficient_scope"
surfmonkey doctor                                                              # [ OK ] sandbox, user, hardened; no [WARN]
```

Report anything that gets through: see the [security policy](/project/security/).
