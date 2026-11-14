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
4. Check the browser requirement (minimum Chromium version) noted in the release if one exists.

## Performing the upgrade

| Platform | Command | Downtime |
| --- | --- | --- |
| Debian/Ubuntu | `sudo apt install ./surfmonkey_<v>_amd64.deb` | Service restarted by the package (seconds) |
| RHEL family | `sudo dnf upgrade ./surfmonkey-<v>.x86_64.rpm` | Same |
| Windows | `msiexec /i Surfmonkey-<v>.msi /qn` | Service stopped and started by the installer |
| macOS | `sudo installer -pkg Surfmonkey-<v>.pkg -target /` then `launchctl kickstart -k system/io.github.newfoundcodes.surfmonkey` | Seconds |
| Docker/Compose | `docker compose pull && docker compose up -d` | Container replaced |
| Kubernetes | `kubectl set image deploy/surfmonkey surfmonkey=ghcr.io/newfoundcodes/surfmonkey:<v>` | Rolling, none with `maxUnavailable: 0` |

In-flight requests get `server.shutdownTimeout` to finish; sessions and jobs are lost on restart. For zero downtime run at least two instances behind a load balancer and upgrade one at a time; drain sessions by lowering `sessions.maxTtl` ahead of the maintenance window or by routing new sessions elsewhere.

## Rolling back

Install the previous package or image. Configuration files are not rewritten by upgrades, so rolling back the binary is sufficient unless you adopted new configuration keys, in which case remove them (older versions reject unknown keys).

## Staying informed

- Watch the GitHub repository for releases, or subscribe to the releases Atom feed.
- The `edge` container tag and `main` branch builds are for testing only; production should pin an exact version (`1.2.3`), with `1.2`/`1` tags for automatic patch updates if you accept the risk.
