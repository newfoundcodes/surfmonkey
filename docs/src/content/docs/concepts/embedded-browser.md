---
title: Embedded browser
description: How a complete Chromium build lives inside the Surfmonkey binary - the lock file, the build tag, the archive format, verified unpacking, upgrades and the sandbox fallback.
sidebar:
  order: 4
keywords: [embedded browser, bundled chromium, chrome for testing, chrome-headless-shell, browsers.lock.json, go:embed, sandbox fallback, apparmor]
---

Surfmonkey does not depend on a browser being installed. Release binaries contain Chrome for Testing's **`chrome-headless-shell`** — the headless-only Chromium distribution that Google builds for automation tooling — and unpack it themselves. This page explains the whole mechanism, from the pinned download to the process that eventually renders your pages.

## Why chrome-headless-shell

The decisions behind this page are recorded in [0001](/concepts/decisions/0001-embedded-browser/), for putting a browser into the binary at all, and [0002](/concepts/decisions/0002-headless-shell-by-default/), for the shell as the default and the full Chrome as a flavour.

Google publishes two automation-oriented Chromium builds per version under the [Chrome for Testing](https://developer.chrome.com/blog/chrome-for-testing) programme: the full `chrome` binary (what Puppeteer and Playwright call "new headless") and `chrome-headless-shell`, the dedicated headless implementation. Surfmonkey embeds the shell because it

- is what a rendering server needs: screenshots, PDFs, DOM access, emulation, interception and the complete DevTools Protocol 1.3, without any desktop integration;
- is smaller (about 100 MB compressed per platform) and links against fewer system libraries (no GTK, no Wayland, no desktop services);
- is built, signed and versioned by Google for every platform Surfmonkey ships: `linux64`, `linux-arm64`, `mac-x64`, `mac-arm64` and `win64`;
- behaves identically everywhere, so a screenshot produced on a developer's Mac matches the one produced by the Debian package.

The trade-off is that the shell is headless only. With the default build, `browser.headless: false` makes `serve` fall back to an installed system browser when `browser.source` is `auto` (with a warning), and refuse to start when `source: bundled` insists on the embedded one.

### The full Chrome flavour

The lock file also pins the full `chrome` build of the same version under `flavors`, and `make build FLAVOR=chrome` (or `tools/bundle fetch --flavor chrome`) embeds it instead of the shell. That binary is about 60 % larger and needs the desktop libraries, but it runs Chrome's *new headless* mode (`--headless=new`), opens visible windows with `browser.headless: false`, supports extensions and WebGPU where a GPU stack exists, and renders a few things the shell does not (some platform video codecs, system dialogs). `GET /api/v1/capabilities` reports which flavour is running as `browser.flavor`, together with `extensions` and `webgpu`, so clients can tell. For a rendering API the shell remains the recommended default; build the Chrome flavour when a visible browser or an extension is part of the job.

## The lock file

`internal/bundled/browsers.lock.json` pins exactly which build goes into a release:

```json title="internal/bundled/browsers.lock.json (abbreviated)"
{
  "name": "chrome-headless-shell",
  "channel": "Stable",
  "version": "158.0.8127.36",
  "revision": "1727472",
  "platforms": {
    "linux-amd64":   { "platform": "linux64",     "url": "https://storage.googleapis.com/chrome-for-testing-public/158.0.8127.36/linux64/chrome-headless-shell-linux64.zip", "sha256": "2d3a2301…", "size": 132087165, "archiveSha256": "7283404a…", "archiveSize": 103475922 },
    "linux-arm64":   { "platform": "linux-arm64", "url": "…", "sha256": "…", "size": 129938239 },
    "darwin-amd64":  { "platform": "mac-x64",     "url": "…", "sha256": "…", "size": 112306247 },
    "darwin-arm64":  { "platform": "mac-arm64",   "url": "…", "sha256": "…", "size": 105057133 },
    "windows-amd64": { "platform": "win64",       "url": "…", "sha256": "…", "size": 127876264 },
    "windows-arm64": { "platform": "win64",       "url": "…", "sha256": "…", "size": 127876264, "emulated": true }
  }
}
```

The lock is embedded in every binary — slim ones included — so `surfmonkey browser lock` can always tell you which browser a release build would contain. `go run ./tools/bundle lock` refreshes it from Chrome for Testing's `last-known-good-versions-with-downloads.json` feed, downloading each archive to compute the checksums, and `go run ./tools/bundle reproduce --update` then builds every embeddable archive once and pins its hash (`archiveSha256`, see [Reproducible archives](#reproducible-archives)); the weekly *Embedded browser update* workflow does both and opens a pull request, which CI then builds and tests on every platform before it can be merged. Checksums are never edited by hand.

Windows on Arm has no native headless shell, so the arm64 Windows build carries the x64 browser; Windows runs it through its x64 emulation layer, and the manifest marks it `emulated` so `surfmonkey browser info` can say so.

FreeBSD and OpenBSD have no entry at all: Chrome for Testing publishes no build for them, and `bundled.Supported` (checked against the lock file by a test) says so. A binary built for them is always slim, and the release archives for those systems are slim builds that run the Chromium from the system's package manager — see [FreeBSD and OpenBSD](/deployment/freebsd-openbsd/).

## Build time

```mermaid
flowchart LR
    L["browsers.lock.json<br/>version · URL · sha256"] --> F["tools/bundle fetch<br/>download, verify sha256"]
    F --> R["repack<br/>zip → tar.zst (zstd best, 16 MiB frames)"]
    R --> A["internal/bundled/assets/&lt;os&gt;-&lt;arch&gt;/<br/>bundle.tar.zst + manifest.json"]
    A --> G["go build -tags bundled<br/>//go:embed per platform"]
    G --> B["surfmonkey binary<br/>≈ 20 MB Go + ≈ 100 MB browser"]
```

`tools/bundle fetch --os linux --arch amd64` downloads the pinned zip (cached under your user cache directory; on a machine without access to Google's storage, `--from-dir` reads zips that `--download-only` fetched elsewhere, see [Air-gapped and offline builds](/deployment/air-gapped/)), checks it against the lock, strips the top-level directory, normalises permissions (the executable and `.exe` files keep their execute bit, everything else becomes read-only data) and writes a [reproducible](#reproducible-archives) tar archive compressed with zstd in [independent frames](#frames). Next to it goes `manifest.json`:

```json title="internal/bundled/assets/linux-amd64/manifest.json"
{
  "name": "chrome-headless-shell",
  "version": "158.0.8127.36",
  "platform": "linux64",
  "os": "linux",
  "arch": "amd64",
  "executable": "chrome-headless-shell",
  "source": "https://storage.googleapis.com/…/chrome-headless-shell-linux64.zip",
  "sourceSha256": "2d3a2301…",
  "archive": "bundle.tar.zst",
  "archiveSha256": "ed96f4c3…",
  "archiveSize": 105670861,
  "unpackedSize": 295584662,
  "files": 287
}
```

The package `internal/bundled` has one tiny file per platform (`embed_linux_amd64.go`, `embed_darwin_arm64.go`, …) guarded by the `bundled` build tag and Go's file name constraints, each holding a `//go:embed` directive for its own archive and manifest. Cross-compiling therefore picks the right browser automatically, and all six archives can sit in `assets/` at the same time — `scripts/build.sh` fetches each target's archive right before building it. Without the tag (`make build-slim`, `go install …@latest`) the variables are empty and the binary is *slim*: it looks for an installed browser instead.

Archives are never committed; `assets/.gitignore` excludes them and the `.deb`, `.rpm`, `.msi`, `.pkg`, tarballs and the container image are all produced from the same lock file in CI, so every artifact of a release embeds the same Chromium.

## Frames

A zstd stream is decoded on one core, because every block of it may refer to what came before. The archive is therefore written as a series of independent *frames*, each holding 16 MiB of the tar stream (18 frames for the Linux amd64 shell), and the first start decodes them on several cores at once while the checksum is computed alongside. A table at the end of the file, in a zstd skippable frame, records the compressed and the decoded size of every frame. It is part of the archive and covered by the archive's checksum like everything else. Any zstd decoder skips a skippable frame and joins the frames, so the archive is still an ordinary zstd stream, and a person with nothing but `zstd` can look inside it:

```sh
zstd -dc bundle.tar.zst | tar -t | head
```

What it costs is compression. A frame cannot refer to the ones before it, so the archive grows by about two per cent: the Linux amd64 shell went from 103.5 to 105.7 MB, and the binary with it. What it buys is time (measured on two CPUs, the unpack of the whole archive from a clean directory):

| Measure | One frame (first releases) | 16 MiB frames |
| --- | --- | --- |
| Unpack, `surfmonkey browser install` | 714–770 ms | 408–490 ms |
| Peak heap of the unpack | 83 MiB | 58 MiB |

The reader runs up to four decoders, at least two; the figures above were measured on two CPUs. The unpack never writes before the checksum of the archive matched, in either layout: the checksum and the first frames are computed at the same time, and what is decoded waits in memory until the hash is known. A reader accepts an archive without a table (one frame, as the first releases wrote them) and unpacks it on one core.

`tools/bundle fetch --frame-mib 32` (or `pack --frame-mib 32`) makes larger frames, which compress better and decode on fewer cores; it gives other bytes than the pinned archive and skips the comparison with the pin, like `--level`. A table lists at most 16384 frames and a frame decodes to at most 64 MiB, which keeps a damaged table from asking for more than that.

**No dictionary.** A zstd dictionary helps with many small inputs that resemble each other, and this archive hardly has any: of its 287 files, 213 are smaller than 64 KiB, and together they are 0.58 MB of 296 MB, about 0.3 MB compressed. Measured with the `zstd` tool at level 19, a dictionary of 110 KiB trained on exactly those files (the best case, since it has seen what it is tested on) made them 62 KB smaller as a tar stream and would have to be stored too, which costs more than it saves; one of 16 KiB saved 6 KB. A dictionary trained on the browser binary to start every frame with, which would have given back part of what the frames cost, made six sampled frames 1 % larger at level 9. The rest of the archive is one 217 MB executable, an ICU data file and resource packs: large files that compress against themselves, which is what a dictionary cannot add to.

## Reproducible archives

The archive is a function of the pinned download and of nothing else. `tools/bundle` sorts the entries by name, gives every header the same modification time (2000-01-01 UTC) and no owner, uses one tar layout (PAX), keeps the permission bits that matter and compresses with zstd at its best level, in frames of 16 MiB, with an encoder configuration that does not depend on the machine. Each frame is a function of its own input, so how many of them are compressed at a time cannot change a byte. So the same download gives the same `bundle.tar.zst` on a laptop, on a CI runner and on another CPU architecture, whatever the time, the number of CPUs or the order of the entries in the zip. Only `createdAt` in the manifest records when the archive was made, and it is not part of the archive.

The lock file pins the result: next to the `sha256` of every download it holds the `archiveSha256` and `archiveSize` of the archive made from it, for all six platforms and both flavours. Three things enforce the pin:

- **Every build.** `tools/bundle fetch` compares the archive it just built with the pin and fails when they differ, so a release never embeds bytes that nobody pinned. A lower zstd level (`--level 1`) or another frame size (`--frame-mib 32`), for quick experiments, gives other bytes and skips the comparison. `tools/bundle verify` and the test of the embedded build check the archive on disk and the one inside the test binary the same way.
- **Independent rebuilds.** `go run ./tools/bundle reproduce` downloads every pinned build again, repacks it in a scratch directory and compares it with the pin; `--format json` prints a report without times or machine details. The [*Reproducible bundles* workflow](https://github.com/newfoundcodes/surfmonkey/blob/main/.github/workflows/reproducible-bundles.yml) runs it on Linux amd64 and arm64, macOS and Windows when the packer or the lock file changes, every week and before every release, and requires the four reports to be byte-identical.
- **Published hashes.** The release notes list the pinned hashes of every platform, `surfmonkey-<version>.browsers.lock.json` is attached to the release and covered by its signed `SHA256SUMS`, and `surfmonkey browser verify` prints the hashes of the archive inside the binary in front of you:

```sh
surfmonkey browser verify
```

```text
embedded      true
archive       ok
version       158.0.8127.36
archiveSha256 ed96f4c37e716f9675ba2a5c5cbfcc0d23ee3278da8f3a8bdfe0371725175b90
sourceSha256  2d3a23017323c54fd457a678e4351f895c4076d8050e39d5aa6247f93448b73a
installation  ok
executable    /var/cache/surfmonkey/browser/chrome-headless-shell-158.0.8127.36-linux-amd64/chrome-headless-shell
```

`sourceSha256` is the hash of Google's download, so it can be compared with the file at the URL in the lock; `archiveSha256` is the hash of what was embedded. To rebuild an archive yourself, check out the release's tag and run `go run ./tools/bundle reproduce --platforms linux-amd64`.

A change that alters the bytes shows up twice: the golden test `TestArchiveGolden` fails (a new zstd release, a different tar layout, a different encoder setting or frame size) and so does `reproduce`. When the change is intended, `go run ./tools/bundle reproduce --update --accept` pins the new hashes in the same pull request, where they can be reviewed.

This covers the browser archive. The executable around it is reproducible too: the date it carries is the time of its commit and not of its build, so the same commit built with the same Go release is the same bytes, and the [*Reproducible build* workflow](/project/release-process/#reproducible-builds) checks it. [Rebuilding a binary](/deployment/verifying-releases/#rebuilding-a-binary) shows how to compare a release with a build of your own; who built the release is what the SLSA attestation described in [Verifying releases](/deployment/verifying-releases/) says.

## Run time

```mermaid
sequenceDiagram
    participant S as surfmonkey serve
    participant B as internal/bundled
    participant FS as bundleDir
    participant C as chrome-headless-shell
    S->>B: ResolveExecutable(browser.source, browser.path)
    B->>FS: read <dir>/.surfmonkey-bundle.json
    alt marker matches archive sha256 and executable exists
        B-->>S: executable path (fast path, ~1 ms)
    else first start, upgrade or damaged installation
        B->>B: sha256(embedded archive) == manifest.archiveSha256
        B->>FS: unpack into .tmp-<name>-<random>/ (zstd → tar, path checks)
        B->>FS: write marker, rename .tmp-… → <name>-<version>-<os>-<arch>/
        B-->>S: executable path
    end
    S->>C: launch with hardened flags (see Browser pool)
    C-->>S: DevTools websocket
```

1. **Resolution.** `browser.source` decides between the embedded browser and a system installation (`auto` prefers the embedded one, `bundled` requires it, `system` ignores it; an explicit `browser.path` always wins). Resolution happens once in `Engine.Start`, before any process is launched.
2. **Fast path.** The installation directory is `<bundleDir>/<name>-<version>-<os>-<arch>`, for example `/var/cache/surfmonkey/browser/chrome-headless-shell-158.0.8127.36-linux-amd64`. It contains a marker file, `.surfmonkey-bundle.json`, recording the manifest and when and by which Surfmonkey version it was unpacked. When the marker's `archiveSha256` matches the embedded archive and the executable exists, the browser is used as is.
3. **Verified unpacking.** Otherwise the embedded bytes are hashed and compared with the manifest — a mismatch means a corrupt or tampered executable and is a hard error (`embedded browser archive does not match its manifest`), reported before a single file is written. The hash is computed while the [frames](#frames) are decoded, so it takes no time of its own; the decoded archive is then streamed through the tar reader into a temporary sibling directory. Entry names are cleaned and confined to that directory (absolute paths, `..` segments and symbolic links escaping the tree are rejected), device nodes and other exotic entry types are refused, and the total size is bounded by the manifest. Executable bits are restored; on macOS no quarantine attribute is involved because the files are written by Surfmonkey itself, not downloaded by a browser.
4. **Atomic publication.** The marker is written last and the temporary directory is renamed into place. Concurrent starts (several instances sharing a cache, a package post-install racing a service start) each unpack into their own temporary directory; whoever renames first wins and the others discard their copy after checking the winner's marker. An interrupted unpack leaves only a `.tmp-…` directory that the next start replaces and `surfmonkey browser clean` removes.
5. **Launch.** From here on the embedded browser is an ordinary executable for the [browser pool](/concepts/browser-pool/): the same flags, supervision, restarts and recycling apply.

Unpacking the 280 MB tree takes about 0.4 s on two CPUs and an SSD (0.7 s when the archive is a single frame) and about 60 MB of memory for the decoder buffers; it happens once per version. Package post-install scripts (`.deb`, `.rpm`, `.pkg`) run `surfmonkey browser install` as the service user so even the first start is instant, and the container image ships the tree already unpacked so containers can run with a read-only root filesystem.

### Where it is unpacked

| Context | Directory | Set by |
| --- | --- | --- |
| Default (bare binary, Homebrew, developers) | `os.UserCacheDir()/surfmonkey/browser` — `~/.cache/surfmonkey/browser` on Linux, `~/Library/Caches/surfmonkey/browser` on macOS, `%LocalAppData%\surfmonkey\browser` on Windows; `$TMPDIR/surfmonkey-browser-<uid>` when no home directory exists | built in |
| Debian / RPM packages | `/var/cache/surfmonkey/browser` (systemd `CacheDirectory=surfmonkey`) | packaged `config.yaml` |
| Windows service | `C:\ProgramData\Surfmonkey\browser` | packaged `config.yaml` |
| macOS daemon | `/usr/local/var/surfmonkey/browser` | packaged `config.yaml` |
| Container image | `/opt/surfmonkey/browser` (read-only, unpacked at image build) | `packaging/docker/config.yaml` |

`browser.bundleDir` (`SURFMONKEY_BROWSER_BUNDLE_DIR`, `--browser.bundle-dir`) changes it. The directory must be writable by the user that runs Surfmonkey unless the browser was unpacked there beforehand, and it must be on a filesystem that allows executables (`noexec` mounts such as some `/tmp` configurations do not work).

## Upgrades and clean-up

A new Surfmonkey release normally embeds a newer Chromium. Because installation directories are versioned, the new browser is unpacked next to the old one on first start and the old one stays until `surfmonkey browser clean` deletes it (the Debian and RPM packages remove `/var/cache/surfmonkey` entirely when the package is removed, the MSI removes `C:\ProgramData\Surfmonkey\browser` on uninstall). Downgrading works the same way in reverse. `surfmonkey browser info` lists other unpacked versions.

Interrupted starts (a container killed while unpacking) leave `.tmp-*` directories behind; with `browser.cleanOnStart` (default `true`) the server removes those older than an hour after it has started successfully. Other versions are never removed automatically.

First requests after an unpack are slower than the rest because Chromium builds its font and shader caches on the first launch. `surfmonkey browser install --warm` unpacks and then starts the browser once so the caches exist before the service takes traffic — the right thing to run in an image build step or a pre-start hook.

## The sandbox

Chromium's multi-process sandbox is kept on whenever possible. On Linux it relies on unprivileged user namespaces, and three situations prevent that:

- **Running as root.** Chromium refuses to start its sandbox as root. Surfmonkey detects this up front, starts the browser with `--no-sandbox`, logs a warning and reports `sandbox: false`, `sandboxFallback: true` in `/api/v1/system/info`. Run the server as an unprivileged user (the packages and the container do) to keep the sandbox.
- **User namespaces disabled** (`kernel.unprivileged_userns_clone=0`, `user.max_user_namespaces=0`, hardened container runtimes). The browser fails to start, or starts and aborts a moment later (Alpine's Chromium does that); with `browser.sandboxFallback: true` (the default) Surfmonkey retries once without the sandbox and logs why. Set `browser.sandboxFallback: false` to fail hard instead, or `browser.noSandbox: true` to opt out explicitly and silence the warning.
- **AppArmor restrictions on Ubuntu 24.04 and later** (`kernel.apparmor_restrict_unprivileged_userns=1`), which only allow user namespaces for executables covered by a profile. The Debian package installs `/etc/apparmor.d/surfmonkey-browser`, an unconfined profile that grants `userns` to `/var/cache/surfmonkey/browser/*/chrome-headless-shell`, and reloads it on install — the same approach Ubuntu uses for browsers it ships. For a bare binary on such a system either add an equivalent profile for your `bundleDir` or rely on the fallback.

macOS and Windows have no such requirement; the embedded browser is sandboxed there without configuration.

## Supply chain

- Downloads come only from `https://storage.googleapis.com/chrome-for-testing-public/`, Google's bucket for Chrome for Testing, and must match the SHA-256 in the lock file before they are repacked.
- The repacked archive's SHA-256 is recorded in the manifest and pinned in the lock file; `fetch` refuses an archive that is not the pinned one, `go run ./tools/bundle verify` checks it before a build and the binary itself before every unpack. The pins are rebuilt from scratch on four platforms in CI ([Reproducible archives](#reproducible-archives)).
- The binary never downloads anything at run time; air-gapped deployments work out of the box.
- `surfmonkey browser verify` re-checks the embedded archive and the unpacked installation on demand; `surfmonkey version` and `/api/v1/system/info` name the exact Chromium version so fleets can be audited.
- Chrome for Testing builds are regular Chromium releases and carry its security fixes; the weekly update workflow keeps the pin close to the current stable channel and opens one pull request per new build, with the changelog line and the test results; a second job tries the Beta channel in the same way and opens an issue when that build breaks the tests, long before it becomes the stable one.

## Commands

```sh
surfmonkey browser info            # version, integrity, unpack directory, what serve would use
surfmonkey browser install         # unpack now (--force to redo it, --warm to pre-build the browser caches)
surfmonkey browser path            # print the executable serve would run
surfmonkey browser verify          # check archive and installation
surfmonkey browser clean           # remove other versions and leftovers
surfmonkey browser lock            # the pinned versions for every platform
```

All of them honour `--config`, `--browser.bundle-dir` and `--json`. The [CLI reference](/reference/cli/) lists every flag.

## Using a system browser anyway

Set `browser.path` to an executable (or `browser.source: system` to use detection) when you need features the headless shell lacks and the Chrome flavour is not an option — a specific Chrome channel, Brave or Edge, an enterprise-patched build. [Installation](/getting-started/installation/#which-browser-runs) describes the detection order. The rest of Surfmonkey is unaffected: the embedded archive simply stays unused.
