---
title: Security model
description: What Surfmonkey protects against and how — the URL policy against server-side request forgery, authentication, isolation between callers, resource limits, hardened defaults and the parts you must deploy correctly.
sidebar:
  order: 9
keywords: [security, ssrf, url policy, isolation, threat model, hardening, private networks]
---

A browser automation server is an attractive target: it fetches arbitrary URLs from inside your network, executes JavaScript and keeps credentials in cookies. Surfmonkey's design assumes **callers are authenticated but not necessarily trusted** and that **pages are hostile**.

## Threat model

| Threat | Mitigation |
| --- | --- |
| A caller makes the browser reach internal services (cloud metadata, admin panels, databases with HTTP interfaces) | URL policy on every navigation, redirect hop and frame; private, loopback, link-local, CGNAT, multicast, reserved and NAT64-mapped ranges blocked by default; webhook targets checked the same way |
| A caller reads another caller's data | Every request and session runs in its own browser context; ids are random; downloads are per session; one-shot contexts are disposed |
| A page attacks the server | Chromium's sandbox stays on unless disabled; pages never see the DevTools connection; helper scripts are self-contained; results are data |
| Resource exhaustion | Browser slots, session/page caps, body/script/HTML limits, timeouts with maxima, ring buffers, bounded queue, rate limiting, DNS cache bounds |
| Abuse of powerful features | Scoped keys (`capture`, `sessions`, `cdp`, `admin`), switches to disable JavaScript evaluation (with vetted registered scripts as the alternative) and raw protocol access, denylist of destructive CDP methods |
| Credential leakage | Keys hashed at rest, compared in constant time, redacted in config output and logs; long-lived keys refused in URLs in favour of short-lived bound tokens; URLs with embedded credentials rejected (use `credentials`); optional stripping of client credentials from third-party requests |
| Hostile target sites | Redirect and response-size limits, per-host circuit breaker, Chromium hardening profile |
| A kept answer reaches a caller who should not have it, or goes round a rule that changed | The [render cache](/configuration/cache/) is off by default. Its key holds the operation, the whole request, the tenant and the host restrictions of the caller, so callers who may see different things never share an answer; a request with a session, steps or a body is never kept; a hit is checked against the URL policy before it is given out, and a reload that changes the URL policy or the limits drops everything that was kept. Callers who are not tenants share the cache |
| Clickjacking / sniffing of API responses in browsers | `X-Frame-Options: DENY`, `nosniff`, restrictive CSP, `Permissions-Policy`, `no-store` on every response |
| Tampered releases | Signed checksums and images, SLSA provenance, SBOMs, pinned and verified browser builds |

Out of scope: a compromised host, a malicious administrator, and vulnerabilities in Chromium itself (keep Surfmonkey updated — each release embeds a current Chrome for Testing build, and a system browser configured through `browser.path` is yours to update). The [threat model](/concepts/threat-model/) spells out assets, trust boundaries, attackers, every mitigation and the residual risks.

## URL policy

`internal/urlpolicy` evaluates every URL a request wants to load, in this order:

1. **Length** ≤ `maxUrlLength` (8192).
2. **Scheme** in `allowedSchemes` (`http`, `https`). `about:blank` is always fine; `data:` and `file:` need `allowDataUrls`/`allowFileUrls`; `javascript:`, `chrome:`, `devtools:`, `view-source:`, `blob:`, `ws(s):`, `ftp:` are refused unless explicitly allowed.
3. **Host present**; **no credentials** in the URL. The host is then **read the way the browser reads it**, and every later step decides on that reading: names are folded to lower-case ASCII (Unicode names to Punycode, so `ｅｘａｍｐｌｅ.org`, `example。org` and `xn--` spellings are the same host), the trailing dot is stripped, and every spelling of an IPv4 address that the URL standard knows is that address (`2130706433`, `0x7f.1` and `127.000.000.001` are `127.0.0.1`). A host the browser would refuse (a zone identifier, a number that does not fit, a character no host may hold) is denied as malformed.
4. **`deniedHosts`** globs (`*.internal`, `admin.*`, exact names) — a match denies.
5. **`allowedHosts`** globs when configured — no match denies.
6. **Private network blocking** when `blockPrivateNetworks` is on: `localhost` names are denied unless `allowLocalhost`; otherwise the host is **resolved** (A and AAAA) and every address is classified. Any address that is loopback, unspecified, link-local, private (RFC 1918, fc00::/7), multicast, interface-local, shared address space (100.64/10), IETF protocol (192.0.0/24), benchmarking (198.18/15), `0.0.0.0/8`, reserved (240/4), documentation (2001:db8::/32), or a NAT64 (64:ff9b::/96) mapping of such an address denies the URL. An address written in the URL is judged as it is and is never looked up; a name whose lookup fails or returns no address is denied. CIDR ranges in `deniedHosts` and `allowedHosts` match the address in every notation, and a NAT64 address matches the range of the IPv4 address it carries.

Resolution results are cached for 30 seconds (at most 4096 hosts) to keep latency low; the policy is re-evaluated **by the browser-side interception on the actual document request**, so DNS rebinding between the check and the fetch is covered by the redirect/frame check seeing the same host again, and a rebinding to a private address at the TCP level is mitigated by Chromium's own private network access rules. For hard isolation, run the server in a network segment that cannot reach internal services at all.

Where the policy runs:

- in the API layer, on `url`, `baseUrl`, session proxies (loosely — proxies often live on private networks) and job callback URLs (`jobs.allowedCallbacks` overrides);
- in the engine, on every `Document` request paused by interception: main frame, iframes, each redirect hop;
- on the connections that the server opens by itself, which the interception of the browser never sees: webhooks and the templates that a PDF fetches by URL. `CheckCallback` judges a webhook when its job is submitted, the policy judges the address that each connection goes to when it is opened (so a name that moved since is judged again, and a connection that is used a second time is one that was judged), and every redirect is checked like the URL. A host that `jobs.allowedCallbacks` lists is trusted as it is. A reload that changes the policy ends the connections that were judged under the old rules.

Denials are `403 url_denied` with the reason in `detail` (`host resolves to link-local address 169.254.169.254`). Sub-resource requests (images, scripts, XHR) are not policy-checked; see [Interception](/concepts/interception/#the-decision-pipeline).

## Isolation

- **Browser contexts** separate cookies, storage, cache, permissions and service workers. Surfmonkey never reuses a context across callers; even sessions that opt into a shared `sessionId` do so explicitly.
- **Processes**: with `browser.poolSize > 1`, sessions spread over processes, limiting the blast radius of a crash. Contexts within one process still share the renderer sandbox boundaries Chromium provides.
- **Downloads** are stored under a per-session directory with `0750` permissions and deleted with the session; files are only served to callers who can address the session.
- **Uploads** are written to temporary files with `0600` permissions and removed after the operation.
- **Profiles**: the user data directory is temporary by default and removed on shutdown.

## Authentication and authorisation

See [Authentication](/api/authentication/). In short: named keys with scopes, expiry, allowed hosts and rotation (hashed at rest, managed through the admin API or the configuration), flat API and admin keys, tenants, short-lived tokens for URLs, client-certificate identities under mutual TLS, loopback-only admin access when no keys exist, constant-time comparison, optional rate limiting per identity or IP, and an [audit log](/operations/audit-log/) of who did what.

## Resource limits

Every limit is configurable and reported by `GET /api/v1/limits`:

| Category | Settings |
| --- | --- |
| Concurrency | `security.maxConcurrentRequests`, `security.queueTimeout`, `jobs.workers`, `limits.maxConcurrentBatchOps` |
| Time | `server.requestTimeout`, `limits.maxOperationTimeout`, `limits.maxWaitTimeout`, `limits.maxTracingDuration`, `limits.maxRecordingDuration`, `server.readTimeout`, `server.idleTimeout` |
| Size | `server.maxBodyBytes`, `limits.maxScriptLength`, `limits.maxHtmlLength`, `limits.maxResponseBodyBytes`, `limits.maxDownloadBytes`, `limits.maxUploadBytes`, `jobs.maxResultBytes`, `limits.maxImageDiffPixels` |
| Count | `sessions.max`, `sessions.maxPagesPerSession`, `browser.maxPagesPerBrowser`, `limits.maxBatchSize`, `limits.maxActionsPerRequest`, `limits.maxInterceptRules`, `limits.maxCookies`, `limits.maxHeaders`, `jobs.queueSize`, `sessions.maxEventSubscribers`, buffer sizes |
| Geometry | `limits.maxViewportWidth`, `limits.maxViewportHeight`, `limits.maxDeviceScaleFactor` |

## Dangerous features and their switches

| Feature | Risk | Switch |
| --- | --- | --- |
| `evaluate`, `assert`, `waitForFunction`, `function` waits, `injectScripts`, init scripts | Arbitrary JavaScript in the page (not on the server) — can read anything the page can, including private pages reachable with the caller's cookies | `security.disableEvaluate`; vetted code stays runnable by id from `security.scripts.dir` |
| Raw CDP (`…/cdp`) | Full protocol access to the page/browser; a denylist blocks methods that break isolation, but the surface is large | `security.disableRawCdp` |
| Admin API | Configuration dump (redacted), session listing, restarts | `security.disableAdminApi`, admin keys |
| `file:` / `data:` URLs | Reading local files through the browser | `security.urlPolicy.allowFileUrls`, `allowDataUrls` (off) |
| `allowLocalhost`, `blockPrivateNetworks: false` | SSRF into your network | Keep defaults; use `allowedHosts` for allow-lists |
| `browser.noSandbox` | Renderer exploits reach the host user | Run as an unprivileged user with user namespaces instead (the container image does) |
| `browser.sandboxFallback` | The service keeps running without the sandbox when it cannot be set up, instead of failing | `false` in the packaged configurations (the host must sandbox), `true` only in the container image; alert on `sandbox: false` in `/api/v1/system/info` |
| `ignoreHttpsErrors` / `browser.ignoreCertificateErrors` | MITM of the pages you render | Per request only when needed |
| `?api_key=` (`allowQueryKey`, deprecated) | Keys in logs and referrers | Off by default; mint short-lived tokens instead |
| Client credentials reaching third parties | A page's trackers, CDNs and redirect targets receive the headers and HTTP credentials the client meant for one site | `security.egress.thirdPartyCredentials: false` |

## Hardened defaults in the packages

- systemd unit: dedicated user, `ProtectSystem=strict`, `ProtectHome`, `PrivateTmp`, `NoNewPrivileges`, kernel protections, writable only `/var/lib/surfmonkey` and the browser cache `/var/cache/surfmonkey`; an AppArmor profile keeps the sandbox available on Ubuntu 24.04+.
- Embedded browser: downloaded only at build time from Google's Chrome for Testing bucket, pinned by SHA-256, verified again before every unpack, never fetched at run time — see [Embedded browser](/concepts/embedded-browser/#supply-chain).
- Container: non-root (UID 10001, or 65532 in the distroless variant with no shell at all), `tini` init, health check, read-only root filesystem friendly, Chromium sandbox on with the shipped seccomp profile (`packaging/docker/seccomp.json`) and every capability dropped; images signed and attested.
- Releases: signed checksums, SLSA provenance and SBOMs for every asset — [Verifying releases](/deployment/verifying-releases/).
- Windows service: automatic (delayed) start with restart-on-failure; configuration and logs under `ProgramData\Surfmonkey`.
- macOS launch daemon: `KeepAlive`, dedicated log file, configuration under `/usr/local/etc`.

## Reporting

Security issues are handled privately; see the [security policy](/project/security/).
