---
title: Threat model
description: The assets Surfmonkey guards, the trust boundaries it draws between callers, pages, the browser, the host and the network, the attackers it assumes, how each threat is mitigated and where residual risk remains — the page to read before exposing a deployment.
sidebar:
  order: 10
keywords: [threat model, trust boundaries, assets, attacker model, ssrf, isolation, residual risk, security review, mitigations]
---

This page is the long form of the [security model](/concepts/security-model/): what is worth protecting, who is assumed to attack it and across which boundaries, what stops them, and what does not. It is written for the person who has to sign off on a deployment and for the reviewer who wants to know where to look. Configuration keys link to their reference; the [hardening checklist](/deployment/hardening/) turns the mitigations into a to-do list.

## Assets

| Asset | Where it lives | Why it matters |
| --- | --- | --- |
| **The network behind the server** | Everything the host can reach: cloud metadata endpoints, internal admin panels, databases with HTTP interfaces, other services on the same VPC | A browser that fetches arbitrary URLs is a server-side request forgery primitive by construction |
| **Callers' credentials and data** | Keys, tokens, the cookies and headers clients hand to sessions, the pages they render and the results they receive | A rendering of an authenticated page is as sensitive as the page |
| **The host** | The Surfmonkey process, its data directory (keys file, job database, snapshots, downloads), the browser's temporary profile | A renderer escape or a path traversal reaches the operator's infrastructure |
| **Availability** | Browser slots, memory, disk, `/dev/shm`, connections | One hostile page or client must not stop the service for the others |
| **The release artefacts** | Binaries, installers, images and the embedded Chromium build | What operators install must be what the repository built |

## Trust boundaries

```text
                 ┌────────────────────────────────────────────────┐
  Internet /     │ host                                           │
  clients ──────▶│  Surfmonkey process ──CDP──▶ Chromium browser  │──▶ target sites
   (1)           │   (keys, policy,            (sandboxed         │     (4)
                 │    limits, audit)   (3)       renderers)       │
                 │        │ (2)                      │            │
                 │   data directory            browser profile    │
                 └────────────────────────────────────────────────┘
                             │ (5)                  │
                      operators, CI            internal network
```

1. **Client ↔ API.** Callers are authenticated but not trusted. Anything a request contains — URLs, HTML, JavaScript, headers, cookies, selectors, file names — is attacker-controlled input.
2. **API ↔ data directory.** Keys (hashed), the job database, snapshots and downloads are the server's state; nothing in a request may name a path in it.
3. **Surfmonkey ↔ Chromium.** The process owns the DevTools connection; pages never see it. Chromium's sandbox separates renderers from the process and the host.
4. **Browser ↔ target sites.** Pages are hostile: they may redirect anywhere, stream forever, open thousands of requests, try to read the client's credentials or to fingerprint the server.
5. **Operators ↔ host.** Configuration, secrets, service definitions and release verification are the operator's responsibility; Surfmonkey makes the safe choice the default and tells `doctor` when it is not in effect.

## Attackers

- **A malicious or compromised client** holding a valid key: wants to reach the internal network, other tenants' sessions, the host's files, or to exhaust the service.
- **An unauthenticated network attacker**: wants a key, a token, an open admin endpoint, or to keep connections and slots busy.
- **A hostile target site**: wants to exfiltrate the credentials a client attached to a render, to abuse the browser as a proxy, to crash or exhaust it, or to attack the renderer process.
- **A supply-chain attacker**: wants operators to run a binary, an image or a browser build that is not what the repository produced.

Out of scope: a compromised host or kernel, a malicious administrator, vulnerabilities in Chromium itself (mitigated only by keeping current — every release embeds a current Chrome for Testing build), and side channels between tenants sharing one browser process.

## Threats and mitigations

### Reaching the internal network (SSRF)

| Threat | Mitigation |
| --- | --- |
| Navigating, redirecting or framing to private, loopback, link-local, CGNAT, multicast, reserved or NAT64-mapped addresses | The [URL policy](/configuration/security/#url-policy) resolves every host and checks every document request in flight — the navigation, each redirect hop, each frame — by intercepting it before it leaves the browser; `blockPrivateNetworks` is on by default and `allowedHosts`/`deniedHosts` narrow it further |
| DNS rebinding between the check and the connection | The policy pins what the browser connects to by checking the request the browser is about to make, not a URL string; `host-resolver-rules` and the circuit breaker see the same host |
| Reaching internal services through webhooks or job callbacks | Callback URLs pass the same policy when the job is submitted, the address of every delivery is judged by it when the connection is opened (a name that moved since is refused), and every redirect of a receiver is checked like the URL |
| `file:` and `data:` documents | Off unless `allowFileUrls`/`allowDataUrls` |
| Per-caller reach | Tenant and per-key `allowedHosts` apply on top of the global policy; [egress controls](/configuration/limits/#egress-controls) cap redirects and response sizes |

### Crossing between callers

| Threat | Mitigation |
| --- | --- |
| Reading another caller's cookies, storage, pages or downloads | Every session is its own browser context; one-shot renders use throwaway contexts; ids are random; tenants' sessions and jobs are invisible to other tenants (`404`); downloads live per session |
| Using a key beyond its purpose | [Scopes](/api/authentication/#scopes) (`capture`, `sessions`, `cdp`, `admin`), expiry, per-key allow-lists, tenant limits and quotas; `403 insufficient_scope` is audited |
| A leaked URL credential | Long-lived keys are refused in URLs; [short-lived tokens](/api/authentication/#short-lived-tokens-for-urls) are scope- and session-bound and die with their key |
| Guessing ids | Session, page, job and download ids are random and unguessable; listings are per owner |

### Attacking the host from a page

| Threat | Mitigation |
| --- | --- |
| Renderer exploit | Chromium's sandbox stays on; the packages run a dedicated user with an AppArmor profile, the images a non-root user with a [seccomp profile](/deployment/docker/#shared-memory-and-the-sandbox); `browser.sandboxFallback` is `false` in the packaged configurations so a host that cannot sandbox fails loudly; `doctor` reports root and sandbox state |
| The page reaching the DevTools connection or the process | The connection is a local pipe owned by the process; pages never receive its address; helper scripts are self-contained; results are data |
| Chromium's own network activity (component updates, field trials, reporting, crash uploads) | [`browser.hardened`](/configuration/browser/#hardening-profile) removes it; the defaults already disable most of it |
| Path traversal through file names | Upload names are reduced to their base name, downloads are served by id from a per-session directory, script ids are validated |

### Leaking a client's credentials to third parties

| Threat | Mitigation |
| --- | --- |
| A page sends the client's `Authorization`/`Cookie` headers or HTTP credentials to a tracker, CDN or redirect target on another domain | [`security.egress.thirdPartyCredentials: false`](/configuration/security/#egress) keeps them with the site the navigation addressed and cancels third-party authentication challenges |
| URLs with embedded credentials | Rejected; use `credentials` |
| Credentials in logs | Keys and tokens are redacted from configuration output and logs; the audit log names keys, never secrets; target URLs are logged as sent (do not put tokens in them) |

### Exhausting the service

| Threat | Mitigation |
| --- | --- |
| Many concurrent renders, long waits, large bodies | Browser slots with fair queuing and per-client caps, session and page caps, timeouts with maxima, body, header, script and HTML limits, rate limits and quotas — see [Resource limits](/concepts/security-model/#resource-limits) |
| Slow-loris clients, stalled stream consumers | `ReadHeaderTimeout`, `readTimeout`, per-write deadlines on streams (`server.streamWriteTimeout`), WebSocket write deadlines |
| Hostile pages: redirect loops, endless responses, giant resources, hosts that hang | `limits.maxRedirects`, `limits.maxResourceBytes`, navigation timeouts, the circuit breaker per host, resource guards on disk, `/dev/shm` and browser memory |
| Memory from captured data | Ring buffers for console and network logs, bounded event subscribers, capped result sizes |

### Abusing powerful features

| Feature | Risk | Switch |
| --- | --- | --- |
| Client JavaScript (`evaluate`, waits, init scripts) | Reads anything the page can, including private pages reachable with the caller's cookies | `security.disableEvaluate`; vetted code stays available as [registered scripts](/configuration/security/#registered-scripts) |
| Raw CDP | Full protocol access; a denylist blocks methods that break isolation, but the surface is large | `security.disableRawCdp`, the `cdp` scope |
| Admin API | Keys, reload, sessions of every caller, restarts | The `admin` scope, loopback-only without keys, `security.disableAdminApi` |

### Supply chain

| Threat | Mitigation |
| --- | --- |
| A tampered binary, installer or image | Sigstore signatures on `SHA256SUMS` and on images, SLSA build provenance for every asset, CycloneDX SBOMs — [Verifying releases](/deployment/verifying-releases/) |
| A tampered or substituted Chromium build | Fetched at build time only, pinned by SHA-256 in `browsers.lock.json`, verified again before every unpack. The repacked archive is reproducible and its hash is pinned too: every release rebuilds it from scratch on four platforms and publishes the hashes in the notes and in the signed lock file asset, so the browser inside a binary can be checked against them with `surfmonkey browser verify` |
| A compromised dependency | `go mod verify` and a tidy check in CI, `govulncheck` and Trivy on every push and daily, Dependabot and dependency review on pull requests |
| A compromised documentation UI | The `/docs` bundle is pinned with Subresource Integrity under a strict Content Security Policy and talks only to this server |

## Residual risks

Be explicit about what the controls do not do:

- **Tenants share browser processes.** Isolation is at the browser-context level — Chromium's own boundary for cookies, storage and permissions — plus policy and accounting. A renderer exploit that defeats Chromium's site isolation could reach another tenant's context in the same process before it reaches the host. Deployments that need operating-system isolation between tenants run one Surfmonkey per tenant.
- **Streamed sub-resources cannot be cut off.** `limits.maxResourceBytes` refuses declared sizes before the body is read and stops a document that streams past the limit; a sub-resource streamed without a length is counted and logged but runs to the end of the navigation's timeout.
- **The policy sees names, not flows.** A host that answers the policy's check with a public address and then redirects *inside its own site* to a path that proxies internal services is the site's problem, not reachable by Surfmonkey — but an allow-listed host that is itself an open proxy opens everything it can reach.
- **Registered scripts are trusted code.** They run with the page's privileges and are not sandboxed; the directory is the operator's responsibility.
- **mTLS covers the API, not target sites.** Chromium's client-certificate selection is not reachable over CDP; sites that require client certificates need a forward proxy.
- **Keys are shared secrets.** They are hashed at rest and never logged, but a key is good for whoever holds it until it expires or is revoked; scopes, expiry and tokens bound the damage, the audit log shows the use.
- **The sandbox depends on the host.** User namespaces and the seccomp profile must be available; with `browser.sandboxFallback: true` the service tells you it is running without the sandbox rather than refusing to run.

## Review status

The controls on this page are covered by the test suite (every mitigation above has a test that exercises it against the embedded browser or a local server) and by the fuzz, static-analysis and vulnerability-scanning workflows that run on every change. An independent third-party security review of the 1.0 release is planned and has not taken place yet; until it has, treat this page as the project's own assessment. Findings — including gaps in this page — are welcome through the [security policy](/project/security/).
