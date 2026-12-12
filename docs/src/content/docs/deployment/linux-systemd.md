---
title: Linux with systemd
description: Installing the .deb or .rpm, configuring the service, hardening notes, logs, upgrades and running multiple instances on one host.
sidebar:
  order: 2
keywords: [linux, systemd, deb, rpm, service, journald, hardening]
---

## Install

```sh title="Debian / Ubuntu"
sudo apt install ./surfmonkey_1.0.0-1_amd64.deb
```

```sh title="Fedora / RHEL / Rocky / Alma"
sudo dnf install ./surfmonkey-1.0.0-1.x86_64.rpm
```

Where the project's signed apt and dnf repositories are published, `apt install surfmonkey` and `dnf install surfmonkey` do the same and keep the package current with `apt upgrade` and `dnf upgrade`. [Package managers](/deployment/package-managers/) has the commands, the keys and how the repositories are built, and covers the AUR package for Arch Linux and the Nix flake as well.

The package creates the `surfmonkey` system user and group, `/var/lib/surfmonkey` (home, downloads, the job database and session snapshots — the packaged `dataDir`) and `/var/cache/surfmonkey/browser`, installs `/etc/surfmonkey/config.yaml` (kept on upgrade), `/etc/default/surfmonkey`, the systemd unit, an AppArmor profile, a man page (`man surfmonkey`), unpacks the [embedded browser](/concepts/embedded-browser/) as the service user and enables the service without starting it. Its dependencies are the shared libraries the browser links against and nothing else — no Chromium package is installed.

### What the installer checks

The post-install script does the slow first-run work while the package is being installed, as the service user, and says what happened:

```text title="Output of apt install (dnf prints the same lines)"
Setting up surfmonkey (1.0.0-1) ...
surfmonkey: embedded browser 158.0.8127.36 unpacked and verified
surfmonkey: browser warmed up, the first request will be fast
surfmonkey installed. Start it with: sudo systemctl start surfmonkey
```

1. `fc-cache -f` rebuilds the font cache, which Chromium would otherwise build during the first request.
2. `surfmonkey browser install` unpacks the browser into `/var/cache/surfmonkey/browser`.
3. `surfmonkey browser verify` checks the archive embedded in the executable against its recorded SHA-256 and the unpacked tree against what the archive contains.
4. `surfmonkey browser install --warm` starts the browser once, so the profile, the GPU/shader caches and the fontconfig data exist before the first client.

Nothing here can fail the installation: when a step does not work, the package still installs and the script prints the reason after a `surfmonkey:` prefix (to standard error, so it stands out in the log) — a failed verification as `WARNING: the embedded browser failed verification` followed by the report of `browser verify`, a browser that does not start as a pointer to `surfmonkey doctor`, a browser that cannot be unpacked now as a note that it will be unpacked on the first start. `apt` keeps the output in `/var/log/apt/term.log`. The same checks can be repeated at any time:

```sh
sudo -u surfmonkey surfmonkey browser verify --config /etc/surfmonkey/config.yaml
sudo -u surfmonkey surfmonkey doctor --config /etc/surfmonkey/config.yaml
```

## Configure and start

```sh
sudoedit /etc/surfmonkey/config.yaml       # host, keys, pool size …
sudoedit /etc/default/surfmonkey           # SURFMONKEY_* variables, e.g. keys
sudo surfmonkey config validate --config /etc/surfmonkey/config.yaml
sudo -u surfmonkey surfmonkey doctor --config /etc/surfmonkey/config.yaml
sudo systemctl start surfmonkey
sudo systemctl status surfmonkey
curl -s http://127.0.0.1:9876/health | jq .status
```

`doctor` as the service user proves the browser launches with the service's permissions and sandbox — the most common start-up problem.

`sudo systemctl reload surfmonkey` sends `SIGHUP`, which re-reads the configuration and applies the URL policy, limits, guard thresholds, the render cache settings, log level, request sampling, `security.keys` and the registered scripts under `security.scripts.dir` without dropping sessions; the log says what changed and what still needs `restart` ([Reloading the configuration](/operations/reload/)). The environment comes from `/etc/default/surfmonkey` as it was at start, so a changed `SURFMONKEY_*` variable needs a restart too. The packaged configuration sets `browser.sandboxFallback: false`, so a host that cannot provide the sandbox fails to start instead of rendering without it — `doctor` says why.

## The unit

```ini title="/lib/systemd/system/surfmonkey.service (excerpt)"
[Service]
User=surfmonkey
Group=surfmonkey
EnvironmentFile=-/etc/default/surfmonkey
Environment=SURFMONKEY_CONFIG=/etc/surfmonkey/config.yaml
WorkingDirectory=/var/lib/surfmonkey
CacheDirectory=surfmonkey
CacheDirectoryMode=0750
ExecStart=/usr/bin/surfmonkey serve
Restart=on-failure
RestartSec=3s
TimeoutStopSec=30s
KillMode=mixed
LimitNOFILE=65536
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=/var/lib/surfmonkey /var/cache/surfmonkey /tmp
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictRealtime=true
RestrictSUIDSGID=true
LockPersonality=true
SystemCallArchitectures=native
```

- `KillMode=mixed` sends `SIGTERM` to Surfmonkey first (graceful shutdown) and `SIGKILL` to leftover Chromium processes after `TimeoutStopSec`; keep `TimeoutStopSec` above `server.drainDelay + server.sessionHandoff + server.shutdownTimeout` when you set the drain settings for rolling restarts.
- `CacheDirectory=surfmonkey` creates `/var/cache/surfmonkey` owned by the service user; the packaged configuration points `browser.bundleDir` there, so the unpacked browser survives `ProtectSystem=strict`.
- `RestrictNamespaces` is intentionally **not** set: Chromium's sandbox needs user namespaces. If your kernel disables unprivileged user namespaces (`sysctl kernel.unprivileged_userns_clone=0`, some hardened distributions), Surfmonkey's default `browser.sandboxFallback` starts the browser without the sandbox and logs it; set `browser.noSandbox: true` to make that explicit, `browser.sandboxFallback: false` to refuse, or enable the sysctl.
- Ubuntu 24.04 and later restrict user namespaces to executables with an AppArmor profile (`kernel.apparmor_restrict_unprivileged_userns=1`). The package installs and loads `/etc/apparmor.d/surfmonkey-browser`, which grants `userns` to `/var/cache/surfmonkey/browser/*/chrome-headless-shell`; `sudo aa-status | grep surfmonkey` confirms it is loaded. If you move `browser.bundleDir`, adapt the path in a copy of the profile.
- `MemoryDenyWriteExecute` is off because V8 needs writable executable memory.
- Override settings with a drop-in rather than editing the unit:

```sh
sudo systemctl edit surfmonkey
```

```ini
[Service]
MemoryMax=6G
CPUQuota=400%
Environment=SURFMONKEY_BROWSER_POOL_SIZE=2
```

## Logs

```sh
journalctl -u surfmonkey -f
journalctl -u surfmonkey --since "1 hour ago" -o json | jq 'select(.MESSAGE|contains("status=5"))'
```

The packaged configuration logs text to standard error, which systemd files in the journal as plain lines. Set `logging.format: native` to write to journald directly instead: each record keeps its priority (`journalctl -p warning`) and every attribute becomes a journal field, so no text parsing is needed:

```sh
journalctl -t surfmonkey -p warning --since today
journalctl -t surfmonkey STATUS=502 -o json-pretty
journalctl -t surfmonkey REQUEST_ID=0f3c9a… -o cat
```

See [Native logs](/configuration/logging-metrics-docs/#native-logs). Use `logging.format: json` when a log shipper reads standard output or a file. `logging.file` is unnecessary under systemd.

## Browser

The service runs the Chromium build embedded in `/usr/bin/surfmonkey`, unpacked into `/var/cache/surfmonkey/browser` by the package's post-install script (`sudo -u surfmonkey surfmonkey browser info --config /etc/surfmonkey/config.yaml` shows it). Upgrading the package upgrades the browser; the service unpacks the new version on its next start and `surfmonkey browser clean` removes the previous one.

To run a different browser instead — Google Chrome for a specific channel, Brave, Edge — set `browser.path: /usr/bin/google-chrome-stable` (or `SURFMONKEY_BROWSER_PATH` in `/etc/default/surfmonkey`). Snap-packaged Chromium on Ubuntu confines the browser and may fail to start under a system service; the embedded browser has no such problem.

Fonts matter for rendering fidelity: the package recommends `fonts-liberation`, `fonts-noto-core` and `fonts-noto-color-emoji`; add `fonts-noto-cjk` on servers that render arbitrary sites.

## Upgrades

```sh
sudo apt install ./surfmonkey_1.1.0-1_amd64.deb     # or dnf upgrade ./surfmonkey-1.1.0-1.x86_64.rpm
```

The post-install script restarts a running service. The configuration file is marked `noreplace`; new defaults are documented in the [changelog](/project/changelog/) and the [configuration reference](/reference/configuration/).

## Several instances on one host

Copy the unit as a template to run isolated instances (different ports, keys and pools), for example one per tenant:

```sh
sudo cp /lib/systemd/system/surfmonkey.service /etc/systemd/system/surfmonkey@.service
sudo sed -i 's|SURFMONKEY_CONFIG=/etc/surfmonkey/config.yaml|SURFMONKEY_CONFIG=/etc/surfmonkey/%i.yaml|' /etc/systemd/system/surfmonkey@.service
sudo systemctl enable --now surfmonkey@tenant-a surfmonkey@tenant-b
```

Each instance needs its own `server.port`, its own `dataDir` (the job database and session snapshot live there) and ideally its own `browser.downloadDir` under `/var/lib/surfmonkey`. For several tenants on one deployment, `security.tenants` in a single instance is usually simpler than one process per tenant ([Tenants and quotas](/guides/tenants-and-quotas/)); several instances on one host can be fronted by `surfmonkey proxy` ([Scaling](/deployment/scaling/#surfmonkey-proxy)).

## Uninstall

```sh
sudo apt remove surfmonkey            # keeps /etc/surfmonkey and /var/lib/surfmonkey
sudo apt purge surfmonkey             # removes configuration too
```
