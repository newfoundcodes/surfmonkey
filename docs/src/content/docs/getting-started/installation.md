---
title: Installation
description: Packages for Linux, macOS and Windows, archives for FreeBSD and OpenBSD, package managers, the Docker image and building from source. Apart from the BSD archives, every artifact embeds its own Chromium build, so there is no browser to install.
sidebar:
  order: 3
keywords: [installation, deb, rpm, msi, pkg, freebsd, openbsd, docker, homebrew, scoop, winget, aur, nix, apt, dnf, build from source, embedded browser, chrome for testing, man page, shell completion, bash, zsh, fish]
---

Surfmonkey is a single self-contained binary: the Chromium build it drives — Chrome for Testing's `chrome-headless-shell` — is compiled into the executable and unpacked on first start. **You do not install Chromium or Google Chrome.** The release pipeline builds the binary for six targets and wraps it in native installers; the container image ships the browser already unpacked. The one exception is FreeBSD and OpenBSD, where Chrome for Testing has no builds: those archives run the Chromium that `pkg install chromium` or `pkg_add chromium` provides.

:::note[What "embedded" means]
The executable carries a verified, zstd compressed archive of the browser (about 100 MB). On the first start it is unpacked into a versioned directory — `~/.cache/surfmonkey/browser` by default, a system directory when installed by a package — and reused from then on. [How the embedded browser works](/concepts/embedded-browser/) explains the mechanism, the checksums and the sandbox.
:::

## Release artifacts

| Platform | Artifact | Installs |
| --- | --- | --- |
| Debian, Ubuntu and derivatives | `surfmonkey_<version>-1_amd64.deb`, `…_arm64.deb` | `/usr/bin/surfmonkey`, `/etc/surfmonkey/config.yaml`, `/etc/default/surfmonkey`, a hardened systemd unit, an AppArmor profile for the browser, manual pages and bash, zsh and fish completions, the `surfmonkey` system user, `/var/lib/surfmonkey` and `/var/cache/surfmonkey/browser` (the unpacked browser) |
| Fedora, RHEL, Rocky, Alma, openSUSE | `surfmonkey-<version>-1.x86_64.rpm`, `…aarch64.rpm` | Same layout as the Debian package |
| Windows 10/11, Server 2019+ | `Surfmonkey-<version>-windows-amd64.msi`, `…arm64.msi` | `C:\Program Files\Surfmonkey\surfmonkey.exe` (added to `PATH`), the **Surfmonkey** Windows service (automatic, delayed start), `C:\ProgramData\Surfmonkey\config.yaml`, `…\browser` for the unpacked browser |
| macOS 12+ | `Surfmonkey-<version>-macos-intel.pkg`, `…apple-silicon.pkg`, `…universal.pkg` | `/usr/local/bin/surfmonkey`, `/usr/local/etc/surfmonkey/config.yaml`, `/usr/local/var/surfmonkey/browser`, the `io.github.newfoundcodes.surfmonkey` launch daemon, manual pages and the zsh completion |
| FreeBSD, OpenBSD | `surfmonkey-<version>-freebsd-amd64.tar.gz`, `…freebsd-arm64.tar.gz`, `…openbsd-amd64.tar.gz`, `…openbsd-arm64.tar.gz` | A slim binary **without** an embedded browser (it runs the system's `chromium` package), `rc.d/surfmonkey`, a sample `config.yaml`, `man/` and `completions/`; see [FreeBSD and OpenBSD](/deployment/freebsd-openbsd/) |
| Any | `surfmonkey-<version>-<os>-<arch>.tar.gz` / `.zip` | The self-contained binary plus `LICENSE` and `README.md`; the Linux and macOS archives also carry `man/` and `completions/` |
| Containers | `ghcr.io/newfoundcodes/surfmonkey:<version>`, `:latest`, `:edge` | Debian based image with the browser unpacked, fonts and `tini`; runs as UID 10001 |

Every release ships a `SHA256SUMS` file signed with Sigstore, SLSA build provenance for each asset and CycloneDX SBOMs. `sha256sum -c SHA256SUMS --ignore-missing` checks a download; [Verifying releases](/deployment/verifying-releases/) shows how to check the signature and provenance too. The release notes name the exact Chromium version embedded in that release; `surfmonkey version` prints it too.

## Linux packages

```sh title="Debian / Ubuntu"
sudo apt install ./surfmonkey_1.0.0-1_amd64.deb   # apt resolves the shared libraries the browser needs
sudo systemctl enable --now surfmonkey
```

```sh title="Fedora / RHEL"
sudo dnf install ./surfmonkey-1.0.0-1.x86_64.rpm
sudo systemctl enable --now surfmonkey
```

The packages depend on the shared libraries Chromium links against (`libnss3`, `libatk-bridge2.0-0`, `libgbm1`, `libxkbcommon0`, `libasound2`, …) and recommend the Liberation and Noto fonts. Nothing browser-shaped is pulled in: the browser is inside `/usr/bin/surfmonkey`. During installation it is unpacked into `/var/cache/surfmonkey/browser` as the `surfmonkey` user, so the first `systemctl start` is instant; if that step is skipped (for example in a container without the service user) the service does it on its first start.

The service reads `/etc/surfmonkey/config.yaml` and the environment file `/etc/default/surfmonkey`. It runs as the unprivileged `surfmonkey` user with a restricted filesystem view (`ProtectSystem=strict`, `PrivateTmp`, `NoNewPrivileges`, `CacheDirectory=surfmonkey`); downloads and the browser profile live under `/var/lib/surfmonkey`. On Ubuntu 24.04 and later the shipped AppArmor profile `/etc/apparmor.d/surfmonkey-browser` lets the unpacked browser create the user namespaces its sandbox needs. See [Linux with systemd](/deployment/linux-systemd/).

### Which Linux systems

The packages and the binary are for 64-bit Linux with glibc 2.31 or newer: **Debian 11 and Ubuntu 20.04 are the oldest systems that are tried**, and anything newer is expected to work. The embedded browser itself asks for less (the Chrome for Testing build of this release needs glibc 2.25), but the packages are held to those two systems, because every night the *Canary* workflow installs the `.deb` on both with `apt` resolving its dependencies from the release's own repositories, starts the browser as the service user and renders a page. Ubuntu 18.04, Debian 10 and RHEL 8 and its relatives are older, not tried and not supported. RPM-based systems with glibc 2.31 or newer (RHEL 9 and later, Fedora) have the same libraries; only the `.deb` is installed by the canary, and only on amd64. Alpine and other musl systems run the system's Chromium instead, see [Alpine and musl](/deployment/alpine-musl/).

If a new Chromium raises its glibc requirement above 2.31, the canary fails and opens an issue before a user finds out, and moving the floor is a decision that goes into the changelog. `surfmonkey doctor` shows what a system is missing.

## Package managers

Instead of downloading a file you can install from a package manager, which then keeps Surfmonkey current:

| Package manager | What you get |
| --- | --- |
| apt, dnf | A signed repository with the `.deb` and `.rpm` packages of the newest releases |
| Homebrew, Scoop, winget | A tap, a bucket and the winget community repository, with the checksums of each release |
| AUR, Nix | `surfmonkey-bin` for Arch Linux; a flake that builds from source and uses the Chromium of nixpkgs |

Each is set up by whoever publishes the release; [Package managers](/deployment/package-managers/) has the commands, says what has to be in place for each channel and why there is no Snap or Flatpak.

## Manual pages and shell completion

The `.deb` and `.rpm` packages install a manual page for `surfmonkey` and one for each command (`man surfmonkey`, `man surfmonkey-sessions`) and the completion scripts for bash, zsh and fish, where those shells look for them; the macOS package installs the pages and the zsh completion. A tarball or a source build installs them from the binary itself, which generates them from the same command table that produces `surfmonkey help`:

```sh
sudo surfmonkey man --dir /usr/local/share/man/man1       # every page
source <(surfmonkey completion bash)                      # this shell only; zsh and fish: see the reference
```

[Completion and man](/reference/cli/#completion-and-man) lists the commands for each shell. Windows has neither.

## Windows

```powershell
msiexec /i Surfmonkey-1.0.0-windows-amd64.msi /qn      # silent install
sc query Surfmonkey                                     # service state
sc start Surfmonkey
```

The installer registers the service with automatic (delayed) start and restart-on-failure, but leaves it stopped so you can edit `C:\ProgramData\Surfmonkey\config.yaml` first. The packaged configuration sets `browser.bundleDir` to `C:\ProgramData\Surfmonkey\browser` (the first start unpacks the browser there, which takes a few seconds) and `logging.file` to `C:\ProgramData\Surfmonkey\logs\surfmonkey.log` because a service has no console. The arm64 installer contains the x64 browser, which Windows on Arm runs through its emulation layer; Chrome for Testing publishes no native arm64 headless shell. See [Windows service](/deployment/windows-service/).

## macOS

```sh
sudo installer -pkg Surfmonkey-1.0.0-macos-universal.pkg -target /
```

Three installers are published: **intel** (x86_64), **apple-silicon** (arm64) and **universal** (a fat binary containing both, built with `lipo`; each slice carries the browser for its architecture). The post-install script unpacks the browser into `/usr/local/var/surfmonkey/browser` and loads the launch daemon, which logs to `/usr/local/var/log/surfmonkey.log`. Nothing needs to be present in `/Applications`. See [macOS](/deployment/macos/).

Homebrew installs the release tarball, whose binary embeds the browser as well, together with the manual pages and the bash, zsh and fish completions: see [Package managers](/deployment/package-managers/#homebrew-macos-and-linux).

## FreeBSD and OpenBSD

```sh
pkg install chromium         # OpenBSD: pkg_add chromium
tar xzf surfmonkey-1.0.0-freebsd-amd64.tar.gz
./surfmonkey doctor          # starts the system's Chromium and renders a page
./surfmonkey serve
```

Chrome for Testing has no FreeBSD or OpenBSD builds, so these archives hold a slim binary that uses the Chromium the system's package manager installs (`/usr/local/bin/chrome`), plus an `rc.d` script and a sample configuration. [FreeBSD and OpenBSD](/deployment/freebsd-openbsd/) has the service setup, the pledge and unveil notes for OpenBSD and what differs from Linux.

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
- contains the embedded browser **already unpacked** under `/opt/surfmonkey/browser`, common fonts (Liberation, DejaVu, Noto core, Noto CJK and Noto colour emoji) and `tini` as PID 1 — no browser package from the distribution;
- runs as a non-root user with `browser.noSandbox` **off** — Chromium's sandbox works because the user is unprivileged (when the host forbids user namespaces, Surfmonkey falls back to running without the sandbox and logs it);
- works with a read-only root filesystem (`--read-only` plus `tmpfs` for `/tmp` and `/var/lib/surfmonkey`);
- listens on `0.0.0.0:9876` inside the container and ships a `HEALTHCHECK` that runs `surfmonkey health`;
- reads `/etc/surfmonkey/config.yaml` (mount your own) and honours every `SURFMONKEY_*` variable.

Give the container at least 1 GiB of shared memory (`--shm-size`) or Chromium will crash on large pages. A `docker-compose.yml` with sensible limits is in the repository; see [Docker](/deployment/docker/).

Three more variants exist, each a suffix on every tag: `-distroless` (no shell), `-slim` (Debian's Chromium instead of the embedded one) and `-alpine` (Alpine's Chromium; the embedded browser does not run on musl, see [Alpine and musl](/deployment/alpine-musl/)). The default and `-distroless` images are also tagged by Chromium version, `chromium-158.0` for example; [Docker](/deployment/docker/#four-variants) has the comparison.

## Cloud platforms

To run Surfmonkey on AWS, Google Cloud Run, Fly.io or Railway, the repository has Terraform and Pulumi programs for one EC2 instance and for Cloud Run, a Packer template for an Amazon Machine Image, a `fly.toml` and a Railway configuration in [`deploy/`](https://github.com/newfoundcodes/surfmonkey/tree/main/deploy). [Cloud platforms and infrastructure as code](/deployment/cloud-platforms/) explains each, and what a platform changes for a browser service.

## Bare binary

```sh
tar xzf surfmonkey-1.0.0-linux-amd64.tar.gz
./surfmonkey browser info        # which Chromium build is inside, where it will be unpacked
./surfmonkey browser install     # optional: unpack now (otherwise the first serve does it)
./surfmonkey serve
```

On Linux the browser needs the same shared libraries as any Chromium. Debian and Ubuntu: `apt install libnss3 libnspr4 libatk1.0-0 libatk-bridge2.0-0 libatspi2.0-0 libdbus-1-3 libexpat1 libgbm1 libglib2.0-0 libudev1 libx11-6 libxcb1 libxcomposite1 libxdamage1 libxext6 libxfixes3 libxkbcommon0 libxrandr2 libasound2 fonts-liberation`. When one is missing the browser fails to start and `surfmonkey doctor` prints the list for your distribution. macOS and Windows need nothing else.

## From source

Requires Go 1.26 or newer.

```sh
git clone https://github.com/newfoundcodes/surfmonkey.git
cd surfmonkey
make build            # downloads the pinned browser (~100 MB, cached) and embeds it: bin/surfmonkey
make build-slim       # a binary without the browser that uses an installed Chromium
make test-bundled     # unit and integration tests against the embedded browser
make cross            # dist/surfmonkey-<os>-<arch>/ for all six targets, browsers included
make deb rpm          # Linux packages (needs nfpm)
```

`make build` runs `go run ./tools/bundle fetch`, which downloads the Chrome for Testing archive pinned in `internal/bundled/browsers.lock.json` for your platform, verifies its SHA-256, repacks it as `internal/bundled/assets/<os>-<arch>/bundle.tar.zst` and then compiles with `-tags bundled`. `go install github.com/newfoundcodes/surfmonkey/cmd/surfmonkey@latest` produces a *slim* binary because the archives are not part of the Go module; a slim binary behaves like a release binary once it finds an installed browser (see below). On a machine that cannot reach `storage.googleapis.com`, download the archives elsewhere and build with `--from-dir` or `SURFMONKEY_BUNDLE_FROM_DIR`: [Air-gapped and offline builds](/deployment/air-gapped/).

## Which browser runs

At start-up Surfmonkey resolves the browser executable according to `browser.source`:

1. **`auto`** (default): when `browser.path` is set, that executable is used. Otherwise the embedded browser is unpacked (if needed) and used. A slim binary without an embedded browser falls back to detection (step 3) and logs a warning.
2. **`bundled`**: the embedded browser or nothing — the server refuses to start with a slim binary. Use it when you want to be sure no unexpected system browser is ever launched.
3. **`system`**: `browser.path` if set, then the environment variables `SURFMONKEY_BROWSER_PATH`, `CHROME_PATH`, `CHROMIUM_PATH`, `CHROME_BIN` and `PUPPETEER_EXECUTABLE_PATH`, then executables on `PATH` (`chromium`, `chromium-browser`, `chrome`, `google-chrome`, `google-chrome-stable`, `google-chrome-beta`, `google-chrome-unstable`, `headless_shell`, `headless-shell`, `brave-browser`, `brave`, `microsoft-edge`, `microsoft-edge-stable`, `msedge`, `thorium`, `vivaldi`), then the usual install locations of each operating system (`/Applications/*.app` on macOS, `Program Files` on Windows, `/usr/bin`, `/usr/local/bin`, `/opt/google/chrome`, `/snap/bin` on Linux and the BSDs).

`surfmonkey browser info` prints which browser `serve` would use; `surfmonkey doctor` launches it and renders a test page; `/api/v1/system/info` reports the source (`bundled` or `system`), the executable and the sandbox state at run time. Surfmonkey works with any Chromium that speaks DevTools Protocol 1.3; the integration suite runs nightly against the current stable, beta and dev channels of Google Chrome in system mode (dev on Linux only).

## Upgrading

Packages upgrade in place (`apt install`, `dnf upgrade`, `msiexec /i`, `installer -pkg`); configuration files marked as `noreplace` are kept. A new release usually embeds a newer Chromium, which is unpacked next to the previous one on first start; `surfmonkey browser clean` removes old versions. The OpenAPI document version follows the binary version, so clients generated from `/openapi.json` should be regenerated after upgrading. Breaking changes are listed in the [changelog](/project/changelog/).

## Uninstalling

```sh
sudo apt remove surfmonkey          # or: sudo dnf remove surfmonkey  (removes /var/cache/surfmonkey as well)
sudo rm -rf /var/lib/surfmonkey /etc/surfmonkey   # optional: state and configuration
```

```powershell
msiexec /x Surfmonkey-1.0.0-windows-amd64.msi /qn   # removes the unpacked browser too
```

```sh
sudo launchctl bootout system/io.github.newfoundcodes.surfmonkey
sudo rm /Library/LaunchDaemons/io.github.newfoundcodes.surfmonkey.plist /usr/local/bin/surfmonkey
sudo rm -rf /usr/local/etc/surfmonkey /usr/local/var/surfmonkey /usr/local/var/log/surfmonkey.log
sudo pkgutil --forget io.github.newfoundcodes.surfmonkey
```

For a bare binary, delete the executable and the unpack directory (`surfmonkey browser info` shows it; `~/.cache/surfmonkey/browser` by default).
