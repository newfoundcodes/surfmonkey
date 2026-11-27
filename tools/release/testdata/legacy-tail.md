
### Embedded browser

Every binary and installer below embeds Chrome for Testing `chrome-headless-shell 158.0.8127.36`; no Chromium or Google Chrome installation is required. The exceptions are the FreeBSD and OpenBSD archives (`surfmonkey-1.2.3-freebsd-*.tar.gz`, `surfmonkey-1.2.3-openbsd-*.tar.gz`): Chrome for Testing has no build for those systems, so they run the Chromium the system provides (`pkg install chromium` on FreeBSD, `pkg_add chromium` on OpenBSD).

The embedded archive is reproducible. Before this release was published it was rebuilt from scratch on Linux (amd64 and arm64), macOS and Windows, and each platform's archive has to hash to the value below, which is pinned in `surfmonkey-1.2.3.browsers.lock.json` (attached, and covered by the signed `SHA256SUMS`). `surfmonkey browser verify` prints `archiveSha256` and `sourceSha256` for the archive inside your binary; `go run ./tools/bundle reproduce` rebuilds them from source.

| Platform | Archive SHA-256 |
| --- | --- |
| linux-amd64 | `0123456789abcdef` |

### Installation

```sh
# Debian / Ubuntu (apt resolves the shared libraries Chromium needs)
sudo apt install ./surfmonkey_1.2.3-1_amd64.deb
# Fedora / RHEL
sudo dnf install ./surfmonkey-1.2.3-1.x86_64.rpm
# macOS
sudo installer -pkg Surfmonkey-1.2.3-macos-universal.pkg -target /
# Windows (PowerShell, elevated)
msiexec /i Surfmonkey-1.2.3-windows-amd64.msi
# FreeBSD (slim: runs the system's Chromium; the archive holds the rc.d script and a configuration)
pkg install chromium && tar -xzf surfmonkey-1.2.3-freebsd-amd64.tar.gz && install -m 0755 surfmonkey /usr/local/bin/
# OpenBSD (slim, likewise)
pkg_add chromium && tar -xzf surfmonkey-1.2.3-openbsd-amd64.tar.gz && install -m 0755 surfmonkey /usr/local/bin/
# Docker (embedded Chromium; append -distroless for a distroless base)
docker run -p 9876:9876 ghcr.io/newfoundcodes/surfmonkey:1.2.3
# Docker with the distribution's Chromium instead of the embedded one (append -alpine for Alpine)
docker run -p 9876:9876 ghcr.io/newfoundcodes/surfmonkey:1.2.3-slim
# Kubernetes (Helm 3.8 or later)
helm install surfmonkey oci://ghcr.io/newfoundcodes/charts/surfmonkey --version 1.2.3
```

### Verifying this release

`SHA256SUMS` is signed with Sigstore (keyless, `SHA256SUMS.sigstore.json`), every asset carries SLSA build provenance (`gh attestation verify <file> --repo NewFoundCodes/Surfmonkey`) and ships with a CycloneDX SBOM (`*.cdx.json`); the container image is signed and attested the same way. See https://surfmonkey.newfoundcodes.com/deployment/verifying-releases/.
