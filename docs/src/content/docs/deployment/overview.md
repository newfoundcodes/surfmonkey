---
title: Deployment overview
description: Choosing a deployment model, sizing a host, the production checklist and what each platform package sets up.
sidebar:
  order: 1
keywords: [deployment, production, sizing, checklist, systemd, docker, kubernetes, helm, freebsd, openbsd, aws, cloud run, terraform, pulumi]
---

Surfmonkey is one process plus the Chromium processes it spawns from the browser build embedded in its own binary. It has no external dependencies — no database, no message broker, and (except on FreeBSD and OpenBSD, which run the system's Chromium) no browser to install — which keeps deployment simple: run the binary, give it a configuration, and put a reverse proxy in front if the internet can reach it. On Linux the host needs Chromium's shared libraries (the packages and the image declare them); macOS and Windows need nothing; FreeBSD and OpenBSD need the `chromium` package.

## Models

| Model | Best for | Page |
| --- | --- | --- |
| Native package + systemd | Linux servers and VMs; lowest overhead; the embedded browser is unpacked into `/var/cache/surfmonkey` | [Linux with systemd](/deployment/linux-systemd/); from a signed apt or dnf repository, the AUR or Nix: [Package managers](/deployment/package-managers/) |
| Container | Reproducible builds, orchestration, nothing on the host; the image ships the browser unpacked (variants: distroless, slim with Debian's Chromium, Alpine) | [Docker](/deployment/docker/), [Alpine and musl](/deployment/alpine-musl/) |
| Kubernetes | Autoscaling render fleets, per-tenant isolation with namespaces | [Kubernetes](/deployment/kubernetes/); the official [Helm chart](/deployment/helm/) installs it from values |
| Windows service | Windows-only environments | [Windows service](/deployment/windows-service/); `winget` and Scoop: [Package managers](/deployment/package-managers/) |
| macOS launch daemon | Build machines and design tooling on Macs | [macOS](/deployment/macos/); Homebrew: [Package managers](/deployment/package-managers/) |
| FreeBSD or OpenBSD `rc.d` service | BSD servers; a slim build that runs the system's own Chromium, because Chrome for Testing has no BSD builds | [FreeBSD and OpenBSD](/deployment/freebsd-openbsd/) |
| Cloud platforms | One EC2 instance or an AMI, Cloud Run, Fly.io and Railway; Terraform, Pulumi and Packer examples to copy | [Cloud platforms and infrastructure as code](/deployment/cloud-platforms/) |
| Air-gapped host or build | No network at run time (the browser is inside the executable); building from a directory of pre-downloaded browser archives | [Air-gapped and offline builds](/deployment/air-gapped/) |

In every model the recommendations are the same: terminate TLS and authenticate at a [reverse proxy](/deployment/reverse-proxy/) or with API keys, keep the URL policy on, and size by concurrent browser slots.

## Sizing

| Workload | Slots (`security.maxConcurrentRequests`) | `browser.poolSize` | Memory | CPU |
| --- | --- | --- | --- | --- |
| Occasional screenshots and PDFs | 2–4 | 1 | 1–2 GB | 1–2 cores |
| Steady API traffic (~2 req/s, 2–4 s each) | 8–12 | 2 | 4–6 GB | 4 cores |
| Scraping worker with blocked media | 16–32 | 4 | 8–12 GB | 8 cores |
| Heavy pages (SPAs, maps, dashboards) | halve the slot count per core and add memory | | | |

Rules of thumb: 150–400 MB per open page depending on the sites, 100–200 MB base per Chromium process, under 100 MB for Surfmonkey itself. Give `/dev/shm` at least 1 GB in containers or add `--disable-dev-shm-usage`. Measure with the `surfmonkey_browser_slot_wait_seconds` histogram and process memory; details in [Performance tuning](/operations/performance-tuning/) and [Scaling](/deployment/scaling/).

## Production checklist

- [ ] `security.apiKeys` set (and `adminKeys` if operators differ from users); server bound to loopback or a private interface, or behind a proxy.
- [ ] `security.urlPolicy.blockPrivateNetworks: true` (default) and, where possible, `allowedHosts` or `deniedHosts` matching your use case.
- [ ] `server.trustedProxies` set when a proxy forwards traffic; `server.publicUrl` set.
- [ ] Timeouts aligned: client timeout > proxy timeout > `server.requestTimeout`/`limits.maxOperationTimeout` + `security.queueTimeout`.
- [ ] `browser.poolSize`, `security.maxConcurrentRequests`, `sessions.max` sized to the host; memory limits in the service manager leave headroom for Chromium.
- [ ] Surfmonkey kept up to date — each release embeds a current Chromium (`surfmonkey version` shows which); run `surfmonkey browser clean` after upgrades to drop old unpacked versions.
- [ ] `/metrics` scraped; alerts on restarts, slot waits, 5xx rate and health (see [Observability](/operations/observability/)).
- [ ] Logs shipped (`logging.format: json`), log rotation configured when `logging.file` is used.
- [ ] Features not needed disabled: `disableRawCdp`, `disableEvaluate`, `disableAdminApi`, `docs.enabled: false`.
- [ ] A fresh `surfmonkey doctor` run on the host confirms the browser launches under the service user.

## What the packages set up

| Aspect | Linux (.deb/.rpm) | Windows (.msi) | macOS (.pkg) | Container |
| --- | --- | --- | --- | --- |
| Binary | `/usr/bin/surfmonkey` | `C:\Program Files\Surfmonkey\surfmonkey.exe` (on `PATH`) | `/usr/local/bin/surfmonkey` | `/usr/local/bin/surfmonkey` |
| Configuration | `/etc/surfmonkey/config.yaml`, `/etc/default/surfmonkey` | `C:\ProgramData\Surfmonkey\config.yaml` | `/usr/local/etc/surfmonkey/config.yaml` | `/etc/surfmonkey/config.yaml` + env |
| Service | `surfmonkey.service` (user `surfmonkey`, hardened) | `Surfmonkey` service, delayed auto start, restart on failure | `io.github.newfoundcodes.surfmonkey` launch daemon, `KeepAlive` | `tini` + `HEALTHCHECK` |
| State | `/var/lib/surfmonkey` (downloads, profile) | `C:\ProgramData\Surfmonkey\downloads`, `…\logs` | `/usr/local/var/surfmonkey` | `/var/lib/surfmonkey` |
| Logs | journald | `C:\ProgramData\Surfmonkey\logs\surfmonkey.log` | `/usr/local/var/log/surfmonkey.log` | stdout/stderr |
| Browser | Embedded, unpacked to `/var/cache/surfmonkey/browser` | Embedded, unpacked to `C:\ProgramData\Surfmonkey\browser` | Embedded, unpacked to `/usr/local/var/surfmonkey/browser` | Embedded, pre-unpacked in `/opt/surfmonkey/browser` |
