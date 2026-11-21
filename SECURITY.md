# Security policy

## Supported versions

Security fixes are applied to the most recent minor release. Older releases do not receive patches; upgrade to the latest version.

## Reporting a vulnerability

Please do **not** open public issues for security problems. Report them privately through [GitHub security advisories](https://github.com/newfoundcodes/surfmonkey/security/advisories/new) or by e-mail to <nathanne@nthnn.dev>. Include a description, reproduction steps, the affected version and, if you have one, a suggested fix.

You will receive an acknowledgement within 72 hours and a status update at least every week until the issue is resolved. Fixes are released as soon as they are ready, followed by an advisory that credits the reporter unless anonymity is requested.

## Scope

In scope:

- Bypasses of the URL policy (reaching private networks, link-local metadata endpoints, `file://` or other denied schemes, through redirects, frames, DNS rebinding or protocol tricks).
- Authentication or authorisation bypasses, including access to admin endpoints without an admin key.
- Escaping the per-session browser context (reading another session's cookies, storage or pages).
- Raw DevTools protocol methods that should be denied but are reachable.
- Denial of service that bypasses the documented limits (body size, concurrency, timeouts, buffers).
- Issues in the installers and service definitions (privilege escalation, insecure file permissions).
- Weaknesses in the release pipeline: artefacts that verify against the published signatures, provenance or SBOMs but do not match the tagged source.

Out of scope:

- Deployments that disable protections (`security.urlPolicy.blockPrivateNetworks=false`, `allowLocalhost`, `browser.noSandbox`, running without API keys on a public interface) — these are documented trade-offs.
- Vulnerabilities in Chromium itself; report those to the Chromium project and keep your browser updated.
- Missing best-practice headers on documentation pages.

## Hardening checklist

- Set `security.apiKeys` and `security.adminKeys` before exposing the server beyond loopback.
- Keep `security.urlPolicy.blockPrivateNetworks` on; use `allowedHosts` for an allow-list when the set of targets is known.
- Set `security.disableEvaluate` and `security.disableRawCdp` if clients do not need arbitrary JavaScript or protocol access.
- Run behind TLS (`server.tls` or a reverse proxy) and set `server.trustedProxies` so rate limits apply to real client addresses.
- Use the packaged systemd unit, launchd daemon or Windows service rather than running as root/Administrator.
- Keep up with releases: every binary embeds its own Chromium build, so a Surfmonkey update is also a browser update. Verify downloads with the Sigstore signature on `SHA256SUMS`, the SLSA provenance (`gh attestation verify`) and the SBOMs; see [Verifying releases](https://newfoundcodes.github.io/surfmonkey/deployment/verifying-releases/).
