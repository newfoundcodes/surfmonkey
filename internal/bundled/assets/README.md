# Embedded browser archives

This directory receives the Chrome for Testing `chrome-headless-shell` builds
that get compiled into release binaries. Each platform lives in its own
sub-directory containing `bundle.tar.zst` and `manifest.json`:

```text
assets/linux-amd64/bundle.tar.zst
assets/linux-amd64/manifest.json
assets/darwin-arm64/...
```

Populate it with `go run ./tools/bundle fetch --os <goos> --arch <goarch>`
(or `make bundle` for the host platform / `make bundle-all` for every
release target) and build with `-tags bundled`. The archives are large and
are therefore ignored by git; `../browsers.lock.json` pins the version, the
checksum of each download and the checksum of the archive built from it. The
archives are reproducible: `fetch` fails when the archive it built is not the
pinned one, and `go run ./tools/bundle reproduce` rebuilds all of them from
scratch and compares (`make bundle-reproduce`).
