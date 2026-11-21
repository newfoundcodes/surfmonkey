---
title: Upgrading
description: How releases are versioned, what to check before upgrading, zero-downtime strategies and rolling back.
sidebar:
  order: 10
keywords: [upgrade, versioning, semver, rollback, zero downtime]
---

## Versioning

Surfmonkey follows semantic versioning. Within a major version:

- Request fields are only added; existing fields keep their meaning.
- Response fields are only added; clients must ignore unknown fields.
- Removals are announced in the [changelog](/project/changelog/) one minor version ahead and marked `deprecated` in the OpenAPI document.
- Configuration keys follow the same rule; unknown or removed keys fail validation so a stale file never starts silently.
- Error codes are stable; new codes may appear.

The server reports its version in `GET /version`, `GET /health`, the start-up log, `surfmonkey version` and `info.version` of the OpenAPI document.

## Before upgrading

1. Read the changelog entries between your version and the target.
2. Regenerate clients from the new `/openapi.json` if you use generated code (run the new binary with `surfmonkey openapi`).
3. Validate your configuration against the new binary: `surfmonkey config validate --config …` exits non-zero with precise messages when keys changed.
4. Note the Chromium version embedded in the release (release notes, or `surfmonkey version` on the new binary). Rendering can change between Chromium versions, so visual-comparison baselines may need refreshing. If you run a system browser through `browser.path`, check the minimum Chromium version noted in the release instead.

## Performing the upgrade

| Platform | Command | Downtime |
| --- | --- | --- |
| Debian/Ubuntu | `sudo apt install ./surfmonkey_<v>_amd64.deb` | Service restarted by the package (seconds) |
| RHEL family | `sudo dnf upgrade ./surfmonkey-<v>.x86_64.rpm` | Same |
| Windows | `msiexec /i Surfmonkey-<v>.msi /qn` | Service stopped and started by the installer |
| macOS | `sudo installer -pkg Surfmonkey-<v>.pkg -target /` then `launchctl kickstart -k system/io.github.newfoundcodes.surfmonkey` | Seconds |
| Docker/Compose | `docker compose pull && docker compose up -d` | Container replaced |
| Kubernetes | `kubectl set image deploy/surfmonkey surfmonkey=ghcr.io/newfoundcodes/surfmonkey:<v>` | Rolling, none with `maxUnavailable: 0` |

The first start after an upgrade unpacks the new embedded browser next to the previous one (well under a second on Linux and macOS, a few seconds on Windows; the Linux and macOS packages do it during installation). Run `surfmonkey browser clean` afterwards to reclaim the roughly 300 MB used by each old version.

What a restart keeps and loses:

- In-flight requests get `server.shutdownTimeout` to finish.
- Queued and scheduled jobs, running jobs (requeued) and due webhooks survive through the job database (`jobs.persistence`, on by default); binary results survive when the result store is `dir` or `s3`.
- Sessions survive only with `sessions.persistence.enabled: true`, which snapshots cookies, storage, open page URLs and emulation at shutdown and restores them with the same ids at start ([details](/configuration/sessions/#snapshots-across-restarts)); otherwise they end and clients recreate them.
- Quota counters survive when they live in Redis.

For zero downtime run at least two instances behind a load balancer and take them out one at a time: `POST /api/v1/admin/drain` (or `SIGTERM` with `server.drainDelay` set) fails the readiness probe, refuses new sessions and jobs with `503 draining` and keeps existing sessions working for the grace period before the process stops. Behind [`surfmonkey proxy`](/deployment/scaling/#surfmonkey-proxy) a draining node's refusals are replayed on another node automatically. See [Draining a host](/deployment/scaling/#draining-a-host).

## Rolling back

Install the previous package or image. Configuration files are not rewritten by upgrades, so rolling back the binary is sufficient unless you adopted new configuration keys, in which case remove them (older versions reject unknown keys). The previous browser version is still unpacked unless you ran `surfmonkey browser clean`, so the rolled-back binary starts immediately; otherwise it unpacks its own browser again.

## Staying informed

- Watch the GitHub repository for releases, or subscribe to the releases Atom feed.
- The `edge` container tag and `main` branch builds are for testing only; production should pin an exact version (`1.2.3`), with `1.2`/`1` tags for automatic patch updates if you accept the risk.
