---
title: Verifying releases
description: How every Surfmonkey release is signed and attested — Sigstore signatures on the checksums and images, SLSA build provenance for each asset, CycloneDX SBOMs — and the commands that check them before you install.
sidebar:
  order: 11
keywords: [verify, signature, cosign, sigstore, slsa, provenance, attestation, sbom, cyclonedx, supply chain, checksums]
---

Every asset of a release can be traced back to the tagged commit and the workflow run that built it, without trusting the download location. Three mechanisms, all produced by the [release workflow](/project/release-process/) and all verifiable offline against public transparency logs:

| What | Where | Proves |
| --- | --- | --- |
| **Sigstore signature** on `SHA256SUMS` | `SHA256SUMS.sigstore.json` next to the assets | The checksum file was produced by `release.yml` in `newfoundcodes/surfmonkey` for that tag; together with `sha256sum -c` it covers every asset |
| **SLSA build provenance** | GitHub attestations for each archive, package, installer, SBOM and the checksum file; for images, pushed to the registry next to the image | Which commit, workflow and runner built the file, and that nothing touched it afterwards |
| **CycloneDX SBOM** | `surfmonkey-<version>.source.cdx.json` (the module graph) and `surfmonkey-<version>-<os>-<arch>.cdx.json` (one per binary, read from the executable's build information) | The exact Go modules and embedded browser in each artefact, for vulnerability matching |

Container images carry the same guarantees, for every variant (default, `-distroless`, `-slim` and `-alpine` are built and signed separately, so verify the tag you pull): the image index is signed with cosign, a CycloneDX SBOM is attached as an attestation, BuildKit's own SBOM and provenance attestations are included, and a GitHub attestation is pushed to the registry.

Keyless signing means there is no key to leak or rotate: the signing certificate is bound to the workflow's OIDC identity and recorded in the Rekor transparency log. Verification therefore checks the identity, not a key.

## Archives and installers

```sh title="Download, verify, install"
V=1.2.0
R=https://github.com/newfoundcodes/surfmonkey/releases/download/v$V
curl -fsSLO $R/surfmonkey_${V}-1_amd64.deb
curl -fsSLO $R/SHA256SUMS
curl -fsSLO $R/SHA256SUMS.sigstore.json

# 1. The checksum file comes from the release workflow of this repository, for this tag.
cosign verify-blob SHA256SUMS --bundle SHA256SUMS.sigstore.json \
  --certificate-identity "https://github.com/newfoundcodes/surfmonkey/.github/workflows/release.yml@refs/tags/v$V" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

# 2. The download matches the checksum file.
sha256sum -c SHA256SUMS --ignore-missing

# 3. Optionally, the asset's own provenance (needs the GitHub CLI).
gh attestation verify surfmonkey_${V}-1_amd64.deb --repo newfoundcodes/surfmonkey
```

`cosign verify-blob` prints `Verified OK` and the identity it checked; anything else, including a certificate for a different workflow or a signature made outside a tag, fails. `gh attestation verify` shows the SLSA predicate: repository, commit, workflow file and run. Pin `--certificate-identity` to the tag you are installing; `--certificate-identity-regexp '^https://github.com/newfoundcodes/surfmonkey/.github/workflows/release.yml@refs/tags/v'` accepts any release when scripting.

## Helm chart

The chart is a signed OCI artifact next to the images, and the same package is a release asset:

```sh
CHART=ghcr.io/newfoundcodes/charts/surfmonkey:1.2.0

cosign verify $CHART \
  --certificate-identity-regexp '^https://github.com/newfoundcodes/surfmonkey/.github/workflows/chart.yml@' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
gh attestation verify oci://$CHART --repo newfoundcodes/surfmonkey

# The release asset is in SHA256SUMS (verify that as above) and has its own provenance:
gh attestation verify surfmonkey-1.2.0.tgz --repo newfoundcodes/surfmonkey
```

The images the chart installs are the ones above; `image.digest` pins one by digest once you have verified it.

## Container images

```sh
IMAGE=ghcr.io/newfoundcodes/surfmonkey:1.2.0

# Signature on the image index (covers both architectures).
cosign verify $IMAGE \
  --certificate-identity-regexp '^https://github.com/newfoundcodes/surfmonkey/.github/workflows/docker.yml@' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

# The SBOM attestation, as CycloneDX JSON.
cosign verify-attestation $IMAGE --type cyclonedx \
  --certificate-identity-regexp '^https://github.com/newfoundcodes/surfmonkey/.github/workflows/docker.yml@' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  | jq -r .payload | base64 -d | jq .predicate > sbom.cdx.json

# GitHub's build provenance for the image digest.
gh attestation verify oci://$IMAGE --repo newfoundcodes/surfmonkey
```

Deploy by digest once verified (`ghcr.io/newfoundcodes/surfmonkey@sha256:…`); an admission controller such as Sigstore's policy-controller or Kyverno can enforce the same identity check cluster-wide. The `edge` and `sha-*` tags built from `main` are signed the same way, with the identity of the `docker.yml` workflow on `refs/heads/main`.

## Software bills of materials

The SBOMs are plain CycloneDX 1.5 JSON. Feed the one for the artefact you run to your scanner:

```sh
grype sbom:surfmonkey-1.2.0-linux-amd64.cdx.json
trivy sbom surfmonkey-1.2.0-linux-amd64.cdx.json
```

A binary's SBOM lists the Go modules compiled into it (from the Go build information) and the embedded Chrome for Testing build with its version, so a browser CVE is matched as readily as a Go one. The browser's own third-party components are not enumerated; the [release notes](https://github.com/newfoundcodes/surfmonkey/releases) name the exact Chromium version and the [embedded browser update](/concepts/embedded-browser/) workflow tracks new builds weekly.

## The embedded browser

Each binary carries a browser archive that is reproducible: the same Chrome for Testing download always becomes the same bytes. The release notes list, for every platform, the SHA-256 of the download and of the archive that was embedded, `surfmonkey-<version>.browsers.lock.json` carries the same values (it is one of the release assets, so the signed `SHA256SUMS` and the build provenance cover it), and the binary prints the hashes of its own archive:

```sh
surfmonkey browser verify --json | jq -r '.archiveSha256, .sourceSha256'
jq -r '.platforms["linux-amd64"] | .archiveSha256, .sha256' surfmonkey-1.2.0.browsers.lock.json
```

The first command is what is inside the binary you run, the second what the release pinned: both lists must be equal. The release workflow does this comparison itself for the Linux amd64 binary, rebuilds every archive from scratch on Linux (amd64 and arm64), macOS and Windows before it publishes anything, and builds all other platforms with `tools/bundle fetch`, which fails on an archive that is not the pinned one. [Reproducible archives](/concepts/embedded-browser/#reproducible-archives) explains what makes the archive reproducible and how to rebuild it yourself.

## Rebuilding a binary

The signatures and the attestations say who built a file. Rebuilding says what is in it: the same commit built with the same Go release gives the same bytes, so a binary that differs from the one that its source gives has something in it that the source does not say. The date inside it is the time of the commit and not of the build, `-trimpath` keeps the folder out of it and nothing is compiled with C, so the folder, the time zone and the machine (a Mac, a Windows PC, an arm64 server) do not matter, and any platform can be built on any of them.

```sh
git clone https://github.com/newfoundcodes/surfmonkey && cd surfmonkey
git checkout v1.2.0
# The Go release that built the binary: the line of `surfmonkey version`, or `go version surfmonkey`.
BUILT_BY=github-actions scripts/build.sh 1.2.0 linux/amd64
tar -xzf surfmonkey-1.2.0-linux-amd64.tar.gz surfmonkey
sha256sum surfmonkey dist/surfmonkey-linux-amd64/surfmonkey
```

The two hashes have to be the same. The script downloads the browser and checks it against the hash of the lock file, as the release does; the version (`1.2.0`) and `BUILT_BY` are stamped into the binary and so have to be the ones of the release, and `SLIM=1`, which leaves the browser out, makes a different binary from the one that the release ships. When `SOURCE_DATE_EPOCH` is set, as the build systems of the distributions do, its value is the date of the binary. If the hashes differ, `go version -m` on both says which build settings do (a Go release other than the one that the binary names is the usual cause).

The project checks this itself: the [*Reproducible build* workflow](/project/release-process/#reproducible-builds) builds every commit that touches the build twice, in two folders, and on Linux, macOS and Windows, and fails when two builds are not the same. `make repro` does the first of these on your machine. The archives, packages and installers around a binary are not claimed to be reproducible, the binary inside them is.

## What is checked before a release is cut

- `go mod verify` confirms that every module in the module cache matches `go.sum` on the runner that cuts the release, and CI fails on an untidy `go.mod`.
- [govulncheck](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck) and Trivy run on every push and daily; Dependabot and dependency review gate pull requests.
- The embedded browser archive is verified against the SHA-256 pinned in `browsers.lock.json` at build time and again at unpack time on every start, and every archive is rebuilt from scratch on four operating system and CPU combinations, which must all produce the pinned bytes, before a release is published.
- The binaries are [reproducible](#rebuilding-a-binary): every change to the build is built twice, and on four kinds of machine, and the hashes have to be the same.
- Workflows run with the least permissions they need; the release job alone holds `id-token: write` (for Sigstore) and `attestations: write`.

The [threat model](/concepts/threat-model/) places these controls among the others; report a supply-chain concern as described in the [security policy](/project/security/).
