---
title: FreeBSD and OpenBSD
description: The slim FreeBSD and OpenBSD archives, installing the system's Chromium, the rc.d scripts, logs, and what differs from Linux.
sidebar:
  order: 6.5
keywords: [freebsd, openbsd, bsd, rc.d, rcctl, pkg, pkg_add, pledge, unveil, chromium, slim, system browser]
---

## The short version

- **Surfmonkey itself runs on FreeBSD and OpenBSD**, on amd64 and arm64. It is a static Go binary (CGO is off), cross-compiled on Linux.
- **No browser is embedded.** Chrome for Testing publishes no FreeBSD or OpenBSD build, so these are *slim* builds: they run the Chromium that the system's package manager installs, at `/usr/local/bin/chrome`.
- **Every release attaches four archives**, signed and attested like the others, each with the binary, the manual pages, the shell completions, an `rc.d` script and a configuration file:

| System | Archive |
| --- | --- |
| FreeBSD amd64 / arm64 | `surfmonkey-<version>-freebsd-amd64.tar.gz`, `surfmonkey-<version>-freebsd-arm64.tar.gz` |
| OpenBSD amd64 / arm64 | `surfmonkey-<version>-openbsd-amd64.tar.gz`, `surfmonkey-<version>-openbsd-arm64.tar.gz` |

NetBSD and DragonFly BSD are not built or tested: the code that reads free disk space does not compile there.

## What is checked

- **Every change** has to compile and pass `go vet` for all four targets (the *Slim build* jobs of the CI workflow). The *Build installers* workflow, which the release runs, builds the archives and checks that each holds the binary, the configuration and the `rc.d` script, and that the binary is an ELF file for the right system.
- **Every week**, and when the BSD packaging changes, the [*BSD* workflow](https://github.com/newfoundcodes/surfmonkey/blob/main/.github/workflows/bsd.yml) boots FreeBSD 14.3 and OpenBSD 7.8 (x86-64) in virtual machines, installs Chromium from the system's packages, takes a screenshot with the binary, starts the server and runs the unit tests there, with test binaries cross-compiled on Linux.
- **Not checked:** the arm64 archives are compiled and vetted but not run, and the `rc.d` scripts are written from the manual pages (`rc.subr(8)`, `daemon(8)` and `rc.d(8)`) and syntax-checked, not run by CI. Report what differs on your system.

## Install the browser

```sh
# FreeBSD
pkg install chromium

# OpenBSD
pkg_add chromium
```

Both packages put the executable at `/usr/local/bin/chrome`, which Surfmonkey finds by itself (it looks for `chrome` and `chromium` on `PATH`, then in `/usr/local/bin`). Name another browser with `browser.path` or `SURFMONKEY_BROWSER_PATH`. Then check the host:

```sh
surfmonkey browser info     # the browser it found and why
surfmonkey doctor           # starts it and renders a page
surfmonkey shot https://example.com -o example.png
```

`doctor` reports the missing embedded browser as information, not as a warning: no release build can carry one here.

## FreeBSD service

The archive holds `rc.d/surfmonkey` and `config.yaml`. As root:

```sh
tar -xzf surfmonkey-<version>-freebsd-amd64.tar.gz
pw useradd surfmonkey -c Surfmonkey -d /var/db/surfmonkey -s /usr/sbin/nologin
install -m 0755 surfmonkey /usr/local/bin/surfmonkey
install -d /usr/local/etc/surfmonkey
install -m 0640 -o root -g surfmonkey config.yaml /usr/local/etc/surfmonkey/config.yaml
install -m 0555 rc.d/surfmonkey /usr/local/etc/rc.d/surfmonkey
sysrc surfmonkey_enable=YES
service surfmonkey start
```

Add API keys to `/usr/local/etc/surfmonkey/config.yaml` (`surfmonkey keys generate`) before the server listens beyond `127.0.0.1`. The script starts the server under [`daemon(8)`](https://man.freebsd.org/daemon/8) as the `surfmonkey` account, creates `/var/db/surfmonkey` (the data directory and `HOME`) when it is missing, and records the server's process ID, so `service surfmonkey stop`, `status` and `reload` act on the server itself. `reload` sends SIGHUP, which re-reads the configuration without dropping sessions.

| `rc.conf` setting | Default | What it does |
| --- | --- | --- |
| `surfmonkey_enable` | `NO` | Starts the service at boot |
| `surfmonkey_user` | `surfmonkey` | The account that runs the server |
| `surfmonkey_config` | `/usr/local/etc/surfmonkey/config.yaml` | The configuration file |
| `surfmonkey_home` | `/var/db/surfmonkey` | `HOME` of the server and its browser; also `dataDir` in the sample configuration |
| `surfmonkey_args` | empty | More arguments for `surfmonkey serve` |
| `surfmonkey_env` | empty | More environment, for example `SURFMONKEY_SERVER_PORT=9000` |

Use `surfmonkey_args` and `surfmonkey_env`, not `surfmonkey_flags`: `rc.subr` puts the flags in front of the `daemon(8)` options.

What the server prints goes to syslog with the tag `surfmonkey` (`/var/log/messages` unless `syslog.conf` says otherwise). The script does not restart a server that dies; watch `GET /health` (or `surfmonkey health`) from your monitoring.

## OpenBSD service

```sh
tar -xzf surfmonkey-<version>-openbsd-amd64.tar.gz
useradd -m -d /var/surfmonkey -s /sbin/nologin -g =uid -c Surfmonkey _surfmonkey
install -m 0755 surfmonkey /usr/local/bin/surfmonkey
install -d /etc/surfmonkey
install -m 0640 -o root -g _surfmonkey config.yaml /etc/surfmonkey/config.yaml
install -m 0555 rc.d/surfmonkey /etc/rc.d/surfmonkey
rcctl enable surfmonkey
rcctl start surfmonkey
```

`rcctl reload surfmonkey` re-reads the configuration. The script runs `surfmonkey serve --config /etc/surfmonkey/config.yaml` as `_surfmonkey` and sends its output to syslog (`daemon.info`); `rcctl set surfmonkey flags "serve --config /other/path"` changes the arguments.

[`rc.d(8)`](https://man.openbsd.org/rc.d) runs a daemon in the login class named like its script when `login.conf` has one, and in `daemon` otherwise. Chromium and the pages it renders hold many files open, so give the service a class of its own with a higher open-file limit:

```text
surfmonkey:\
	:openfiles-cur=4096:\
	:openfiles-max=4096:\
	:tc=daemon:
```

Raise `datasize` there too if Chromium reports that it ran out of memory.

### pledge and unveil

The OpenBSD `chromium` package confines every Chromium process with pledge(2) and unveil(2), and its notes call disabling either not recommended. Two consequences:

- **Leave `browser.noSandbox` off.** It adds `--no-sandbox`, which for this package is the knob that turns pledge off, and the notes list it under debugging.
- **The browser sees only the paths the package unveils.** A path that is not listed in `/etc/chromium/unveil.main` looks nonexistent to it, so a directory Surfmonkey wants the browser to use, such as `browser.downloadDir`, has to be added there, as the package's notes say; merge the package's example files when you upgrade it. A pledge violation is different: it ends up in `/var/log/messages` as `chromium[...]: pledge "...", syscall ...`.

## What differs from Linux

| Aspect | Linux, macOS, Windows | FreeBSD, OpenBSD |
| --- | --- | --- |
| Browser | Embedded in release builds, unpacked on first start | The system's `chromium` package; its version follows the package |
| `browser install`, `verify`, `clean` | Unpack, hash and remove the embedded browser | Nothing to unpack: `browser verify` reports `not embedded`, `browser info` names the system browser |
| Sandbox | Chromium's own, on Linux through user namespaces, with `browser.sandboxFallback` | The package's own (pledge and unveil on OpenBSD); `browser.sandboxFallback` is Linux only, so a browser that does not start with its sandbox is not retried without it |
| `browser.maxRssMb`, `limits.guards.maxBrowserRssMb` | Recycle or refuse by resident memory | Inactive: they read `/proc`, which exists on Linux only |
| `logging.format: native` | journald, the Windows event log, the macOS unified log | Falls back to text on stderr, which the `rc.d` scripts send to syslog |
| `doctor` | Checks user namespaces, `/dev/shm`, fonts and the clock on Linux | Starts the browser and renders a page; the Linux-only checks are skipped |
| Process metrics (`process_*`) | Full on Linux | Go runtime figures only, as on macOS |

## Things to watch

- **The browser version comes from the package.** Surfmonkey is developed and tested against the Chromium build in its [lock file](/concepts/embedded-browser/), and `surfmonkey browser info` shows which version it found. When this page was written, the FreeBSD port and the OpenBSD package both carried the build the lock file pins (158.0.8127.36), but they follow Chromium's stable releases on their own schedule, so `pkg upgrade` can move the browser ahead of or behind the one Surfmonkey was tested with. The weekly [beta check](/project/release-process/) tells the project about breakage before a Chromium release reaches the pin, not before it reaches your package.
- **Headless mode has failed in some FreeBSD port releases** (for example [bug 278413](https://bugs.freebsd.org/bugzilla/show_bug.cgi?id=278413)). Run `surfmonkey doctor` after each `pkg upgrade`: it starts the browser and renders a page, so a broken headless mode shows up there and not in your first request.
- **Fonts.** Pages in scripts the installed fonts do not cover render as empty boxes; install the fonts your pages need.
- **Memory.** Without the resident-memory limits (see the table above) nothing recycles a browser that has grown; size `browser.poolSize` and `security.maxConcurrentRequests` as the [overview](/deployment/overview/) describes and restart the service on a schedule if your pages leak.

## Building from source

Go 1.26 or later, no C compiler:

```sh
# Anywhere, for the BSDs
CGO_ENABLED=0 GOOS=freebsd GOARCH=amd64 go build -trimpath -o surfmonkey ./cmd/surfmonkey
CGO_ENABLED=0 GOOS=openbsd GOARCH=amd64 go build -trimpath -o surfmonkey ./cmd/surfmonkey

# The release archives' binaries, with the version stamped in (needs bash)
SLIM=1 scripts/build.sh 1.2.3 freebsd/amd64 freebsd/arm64 openbsd/amd64 openbsd/arm64
```

The `Makefile` needs GNU make and bash, which the BSDs do not ship by default; `go build` does not need them. Verify a downloaded archive as described in [Verifying releases](/deployment/verifying-releases/).
