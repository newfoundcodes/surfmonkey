# 0001. Embed Chromium in the release binary

- **Status:** Accepted
- **Date:** 2026-11-28
- **Topic:** Embedded browser
- **Summary:** Release binaries carry the browser they run, verified and unpacked on the first start, so that nothing has to be installed and nothing is downloaded at run time.

## Context

Surfmonkey is a server that drives a real browser, and the browser is the part of the system that people trip over: a Chromium that is missing, too old or too new for the DevTools commands in use, a package that brings half a desktop with it, a distribution that renders a page differently from the next one. A rendering API whose output depends on the machine it runs on is hard to test and harder to trust.

It is also meant to run where a download at start-up is not an option: container images with a read-only root filesystem, hosts without internet access, and fleets that have to audit what they run.

Chrome for Testing, the programme under which Google builds Chromium for automation, publishes every version for Linux, macOS and Windows at a stable address, which makes the browser something that can be pinned and checked.

## Decision

The release binaries contain the browser.

- [`internal/bundled/browsers.lock.json`](../../internal/bundled/browsers.lock.json) pins one Chrome for Testing version, with the URL and the SHA-256 of the download for every platform.
- [`tools/bundle`](../../tools/bundle/) downloads the build, checks it against the lock, repacks it into a reproducible zstd-compressed tar archive and writes it next to a manifest. A `//go:embed` file for each platform, behind the `bundled` build tag, puts the archive into the binary, so cross-compiling picks the right browser.
- At run time the binary hashes the embedded archive, unpacks it into a versioned directory of the cache (a temporary sibling that is renamed into place, with every entry confined to the directory) and starts the browser from there. A marker file makes every later start a lookup. Nothing is downloaded.

The same code builds without the tag. A *slim* binary embeds nothing and runs the browser that it finds on the system. FreeBSD and OpenBSD get slim builds only, because Chrome for Testing has no build for them. In a binary that has both, `browser.source` (`auto`, `bundled` or `system`) and `browser.path` choose.

## Alternatives

- **Use the browser of the system only.** Nothing to pin, nothing to pack, no size. It stays as the slim build and as `browser.path`. As the only way it leaves the rendering to whatever the host has, and every difference in version, fonts or libraries becomes a question to the maintainers.
- **Download the browser at installation or on the first start.** A small binary, but the first start needs a network, an image cannot have a read-only root filesystem, a host without internet cannot start at all, and what runs is decided on the day of the download instead of on the day of the release.
- **Ship the browser next to the binary** in the package or the archive. It works, but a binary that is copied alone does not run. Embedded, every artifact of a release (the packages, the tarballs and the container image) carries the same Chromium, made from the same lock file.

## Consequences

- A release binary starts on a host with no browser and no network, and an air-gapped deployment needs nothing special.
- The browser is auditable. `surfmonkey browser verify` prints the hashes of the archive inside the binary in front of you, the lock file is attached to every release and `GET /api/v1/system/info` names the exact Chromium.
- A binary is about 120 MB: roughly 20 MB of Go and 100 MB of browser.
- A fix in Chromium reaches users with a new Surfmonkey release. A weekly workflow keeps the pin near the stable channel and opens one pull request per build, with the tests of every platform, so the pace is a decision of the project, and it is the project's to keep.
- The build has a step that a plain `go build` does not: the archive of the target has to exist first (`scripts/build.sh` fetches it). The archive is a function of the pinned download and nothing else, which CI checks by rebuilding it on four platforms and comparing the bytes. Hashes in the lock file are never edited by hand.
- The first start unpacks about 280 MB into a directory that the service user can write and that allows executing files (a `noexec` mount does not work). It takes well under a second on an SSD and happens once per version; the packages and the container image do it ahead of time.
- Several versions can sit in the cache at once. `surfmonkey browser clean` removes the ones that are not in use.

## Links

- [Embedded browser](../src/content/docs/concepts/embedded-browser.md): the lock file, the archive, the unpacking, the sandbox and the supply chain in detail.
- [Air-gapped and offline builds](../src/content/docs/deployment/air-gapped.md)
- [Verifying releases](../src/content/docs/deployment/verifying-releases.md)
- [0002](0002-headless-shell-by-default.md) says which Chromium build is embedded.
