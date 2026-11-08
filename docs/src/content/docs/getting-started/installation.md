---
title: Installation
description: Packages for Linux, macOS and Windows, the Docker image, building from source and how Surfmonkey finds a browser.
sidebar:
  order: 3
keywords: [installation, deb, rpm, msi, pkg, docker, homebrew, build from source, chromium]
---

Surfmonkey is a single static binary. The release pipeline builds it for six targets and wraps it in native installers; a container image bundles Chromium so you do not have to install a browser yourself.

## Release artifacts

| Platform | Artifact | Installs |
| --- | --- | --- |
| Debian, Ubuntu and derivatives | `surfmonkey_<version>-1_amd64.deb`, `…_arm64.deb` | `/usr/bin/surfmonkey`, `/etc/surfmonkey/config.yaml`, `/etc/default/surfmonkey`, a hardened systemd unit, man page, the `surfmonkey` system user and `/var/lib/surfmonkey` |
| Fedora, RHEL, Rocky, Alma, openSUSE | `surfmonkey-<version>-1.x86_64.rpm`, `…aarch64.rpm` | Same layout as the Debian package |
| Windows 10/11, Server 2019+ | `Surfmonkey-<version>-windows-amd64.msi`, `…arm64.msi` | `C:\Program Files\Surfmonkey\surfmonkey.exe` (added to `PATH`), the **Surfmonkey** Windows service (automatic, delayed start), `C:\ProgramData\Surfmonkey\config.yaml` |
| macOS 12+ | `Surfmonkey-<version>-macos-intel.pkg`, `…apple-silicon.pkg`, `…universal.pkg` | `/usr/local/bin/surfmonkey`, `/usr/local/etc/surfmonkey/config.yaml`, the `io.github.newfoundcodes.surfmonkey` launch daemon |
| Any | `surfmonkey-<version>-<os>-<arch>.tar.gz` / `.zip` | The bare binary plus `LICENSE` and `README.md` |
| Containers | `ghcr.io/newfoundcodes/surfmonkey:<version>`, `:latest`, `:edge` | Debian based image with Chromium, fonts and `tini`; runs as UID 10001 |

Every release ships a `SHA256SUMS` file. Verify downloads with `sha256sum -c SHA256SUMS --ignore-missing`.

## Linux packages

```sh title="Debian / Ubuntu"
sudo apt install ./surfmonkey_1.0.0-1_amd64.deb   # pulls in chromium as a recommended package
sudo systemctl enable --now surfmonkey
```

```sh title="Fedora / RHEL"
sudo dnf install ./surfmonkey-1.0.0-1.x86_64.rpm
sudo dnf install chromium                          # if no browser is installed yet
sudo systemctl enable --now surfmonkey
```

The package declares `chromium | chromium-browser | google-chrome-stable` as a recommendation, so `apt` installs Chromium unless you turned recommendations off. Any Chromium based browser works; set `browser.path` if several are present and auto-detection picks the wrong one.

The service reads `/etc/surfmonkey/config.yaml` and the environment file `/etc/default/surfmonkey`. It runs as the unprivileged `surfmonkey` user with a restricted filesystem view (`ProtectSystem=strict`, `PrivateTmp`, `NoNewPrivileges`); downloads and the browser profile live under `/var/lib/surfmonkey`. See [Linux with systemd](/deployment/linux-systemd/).

## Windows

```powershell
msiexec /i Surfmonkey-1.0.0-windows-amd64.msi /qn      # silent install
sc query Surfmonkey                                     # service state
sc start Surfmonkey
```

The installer registers the service with automatic (delayed) start and restart-on-failure, but leaves it stopped so you can edit `C:\ProgramData\Surfmonkey\config.yaml` first. The packaged configuration sets `logging.file` to `C:\ProgramData\Surfmonkey\logs\surfmonkey.log` because a service has no console. Google Chrome, Chromium, Microsoft Edge and Brave are detected automatically. See [Windows service](/deployment/windows-service/).

## macOS

```sh
sudo installer -pkg Surfmonkey-1.0.0-macos-universal.pkg -target /
sudo launchctl bootstrap system /Library/LaunchDaemons/io.github.newfoundcodes.surfmonkey.plist
```

Three installers are published: **intel** (x86_64), **apple-silicon** (arm64) and **universal** (a fat binary containing both, built with `lipo`). Google Chrome, Chromium, Chrome Canary, Brave and Edge in `/Applications` (and `~/Applications`) are detected. The launch daemon logs to `/usr/local/var/log/surfmonkey.log`. See [macOS](/deployment/macos/).

A Homebrew formula template lives at `packaging/homebrew/surfmonkey.rb` in the repository for anyone maintaining a tap.

## Docker

```sh
docker run -d --name surfmonkey \
  -p 9876:9876 \
  --shm-size=1g \
  -e SURFMONKEY_SECURITY_API_KEYS=$(openssl rand -hex 24) \
  ghcr.io/newfoundcodes/surfmonkey:latest
```

The image:

- is built for `linux/amd64` and `linux/arm64`;
- contains Chromium, common fonts (Liberation, DejaVu, Noto core, Noto CJK and Noto colour emoji) and `tini` as PID 1;
- runs as a non-root user with `browser.noSandbox` **off** — Chromium's sandbox works because the user is unprivileged;
- listens on `0.0.0.0:9876` inside the container and ships a `HEALTHCHECK` that runs `surfmonkey health`;
- reads `/etc/surfmonkey/config.yaml` (mount your own) and honours every `SURFMONKEY_*` variable.

Give the container at least 1 GiB of shared memory (`--shm-size`) or Chromium will crash on large pages. A `docker-compose.yml` with sensible limits is in the repository; see [Docker](/deployment/docker/).

## From source

Requires Go 1.26 or newer.

```sh
git clone https://github.com/newfoundcodes/surfmonkey.git
cd surfmonkey
make build            # bin/surfmonkey with version information from git
make test             # unit and integration tests (needs a browser)
make cross            # dist/surfmonkey-<os>-<arch>/ for all six targets
make deb rpm          # Linux packages (needs nfpm)
```

`go install github.com/newfoundcodes/surfmonkey/cmd/surfmonkey@latest` also works and places the binary in `$GOBIN`. Version information is injected with `-ldflags`; a `go install` build reports its module version from the Go build info instead.

## Browser detection

At start-up Surfmonkey resolves the browser executable in this order and stops at the first match:

1. `browser.path` from the configuration (file, `SURFMONKEY_BROWSER_PATH`, or `--browser.path`).
2. The environment variables `CHROME_PATH`, `CHROMIUM_PATH`, `CHROME_BIN` and `PUPPETEER_EXECUTABLE_PATH`.
3. Executables on `PATH`, in this order: `chromium`, `chromium-browser`, `chrome`, `google-chrome`, `google-chrome-stable`, `google-chrome-beta`, `google-chrome-unstable`, `headless_shell`, `headless-shell`, `brave-browser`, `brave`, `microsoft-edge`, `microsoft-edge-stable`, `msedge`, `thorium`, `vivaldi`.
4. Platform install locations, for example `/Applications/Google Chrome.app/Contents/MacOS/Google Chrome` and the Chromium, Canary, Brave and Edge bundles on macOS; `chrome.exe`, `msedge.exe` and `brave.exe` under `Program Files`, `Program Files (x86)` and `LocalAppData` on Windows; `/usr/bin/chromium`, `/usr/lib/chromium/chromium`, `/snap/bin/chromium`, `/opt/google/chrome/chrome`, `/headless-shell/headless-shell` and friends on Linux.

`surfmonkey doctor` prints which executable was chosen and the browser version it reports over the protocol. Surfmonkey works with any Chromium that speaks the DevTools Protocol version 1.3; the integration suite runs against the current stable, beta and canary channels nightly.

## Upgrading

Packages upgrade in place (`dpkg -i`, `rpm -U`, `msiexec /i`, `installer -pkg`); configuration files marked as `noreplace` are kept. The OpenAPI document version follows the binary version, so clients generated from `/openapi.json` should be regenerated after upgrading. Breaking changes are listed in the [changelog](/project/changelog/).

## Uninstalling

```sh
sudo apt remove surfmonkey          # or: sudo dnf remove surfmonkey
sudo rm -rf /var/lib/surfmonkey /etc/surfmonkey   # optional: state and configuration
```

```powershell
msiexec /x Surfmonkey-1.0.0-windows-amd64.msi /qn
```

```sh
sudo launchctl bootout system/io.github.newfoundcodes.surfmonkey
sudo rm /Library/LaunchDaemons/io.github.newfoundcodes.surfmonkey.plist /usr/local/bin/surfmonkey
sudo rm -rf /usr/local/etc/surfmonkey /usr/local/var/surfmonkey /usr/local/var/log/surfmonkey.log
sudo pkgutil --forget io.github.newfoundcodes.surfmonkey
```
