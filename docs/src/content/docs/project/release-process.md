---
title: Release process and CI
description: What the GitHub Actions workflows do on every push, pull request, nightly and tag, and how a release is cut.
sidebar:
  order: 3
keywords: [ci, github actions, release, workflows, artifacts, installers]
---

## Workflows

| Workflow | Trigger | What it does |
| --- | --- | --- |
| **CI** (`ci.yml`) | push to `main`, pull requests | gofmt, `go mod verify` and a tidy check, `go vet`, golangci-lint; tests on Linux (race + coverage), macOS and Windows against an installed Chrome; an *Embedded browser* job on all three operating systems that fetches the pinned Chromium build, vets and tests with `-tags bundled`, builds the binary and runs `browser info/install/verify`, `doctor` and a screenshot without any system browser; cross-compilation of all six targets with embedded browsers; OpenAPI freshness; a CLI smoke test that starts the server from the embedded browser and checks `/api/v1/system/info` reports `source: bundled` |
| **Build installers** (`build.yml`) | push, pull requests touching packaging, `workflow_call`, manual | Self-contained binaries (`tar.gz`/`zip`) smoke-tested without a system browser, `.deb`/`.rpm` for amd64 and arm64 (installed, service started, system info and a screenshot verified on the runner), `.msi` for x64 and arm64 (installed, service started and verified), `.pkg` for Intel, Apple Silicon and Universal (installed and verified); browser archives are cached per lock file hash; everything uploaded as artifacts |
| **Release** (`release.yml`) | tags `v*.*.*` | Calls the build workflow, collects installers and archives, runs `go mod verify`, generates CycloneDX SBOMs (source and one per binary), writes `SHA256SUMS` and signs it with Sigstore (keyless), attests SLSA build provenance for every asset, extracts the changelog section, names the embedded Chromium version, publishes a GitHub release and the container images; for stable versions it then runs the *Repositories* and *Manifests* workflows below |
| **Embedded browser update** (`browser-update.yml`) | weekly, manual (channel or exact version) | Runs `tools/bundle lock` against Chrome for Testing, pins the hashes of the archives built from the new downloads (`tools/bundle reproduce --update`), builds and tests Linux with the new browser and opens a `chore: update embedded Chromium to …` pull request with the refreshed `browsers.lock.json` |
| **Reproducible bundles** (`reproducible-bundles.yml`) | changes to `tools/bundle` or the lock file, weekly, before every release, manual | Downloads every pinned browser again and rebuilds its archive from scratch on Linux amd64 and arm64, macOS and Windows; each archive has to be the one pinned in `browsers.lock.json`, and the four reports have to be identical |
| **Docker** (`docker.yml`) | push to `main`, release, pull requests that touch a Dockerfile | Tests the image helpers (`make docker-test`), then builds four variants in parallel (default, `-distroless`, `-slim`, `-alpine`): multi-arch images to `ghcr.io/newfoundcodes/surfmonkey` with `latest`, semver, `edge` and `sha-*` tags (each with the variant's suffix) and, for the two that embed the browser, `chromium-<major.minor>` and `chromium-<version>` tags read from `browsers.lock.json`. Every variant is built with BuildKit provenance and SBOM attestations, signed with cosign, with a CycloneDX SBOM attestation and GitHub build provenance pushed to the registry. Pull requests build all four for amd64 and start each one with the seccomp profile (`packaging/docker/smoke-test.sh`) |
| **Chart** (`chart.yml`) | changes to `charts/`, `tools/chartschema/`, the configuration schema or the Dockerfiles; release; manual | Lints the Helm chart with every values set and runs the render tests under Helm 3 and Helm 4, checks the generated `values.schema.json` is current, validates the manifests with kubeconform against Kubernetes 1.25 and 1.33, and installs the chart on kind with images built from the same commit (`scripts/chart-install-test.sh`: `helm test`, a screenshot through the Service, an upgrade that must keep the generated keys). On a release it packages the chart with the release version, pushes it to `ghcr.io/newfoundcodes/charts/surfmonkey`, signs it with cosign and attests its provenance |
| **Repositories** (`repositories.yml`) | changes to `packaging/repos/`; release (stable versions); manual | Builds signed APT and YUM repositories from stand-in packages and checks them with the real `apt`, `rpm` and `dnf` (what they must accept, and what they must refuse: tampered metadata, another key, no signature), the upload to a mock S3 server and the download of a release's packages. On a release, and only when the repository has the variable `PACKAGES_BUCKET`: downloads the packages of the newest stable releases, verifies the Sigstore signature of each `SHA256SUMS` and every package against it, signs the repositories with the key in `PACKAGES_GPG_PRIVATE_KEY`, uploads them to the bucket and installs from the published URL |
| **Manifests** (`manifests.yml`) | changes to the Homebrew, Scoop, winget or AUR templates or to `tools/pkgmanifests/`; release (stable versions); manual | Renders the manifests with made-up checksums and checks them (`ruby -c`, `bash -n`, the Scoop and winget JSON schemas); on a release renders them from the signed `SHA256SUMS`, then updates each of the Homebrew tap (`HOMEBREW_TAP`, after installing the formula on macOS), Scoop bucket (`SCOOP_BUCKET`), AUR package (`AUR_PACKAGE`, built in an Arch container first) and winget (`WINGET_PUBLISH`) that the repository is set up for |
| **Nix** (`nix.yml`) | changes to `flake.nix`, `packaging/nix/`, `go.mod`, `go.sum`, `cmd/` or `internal/` | `nix flake check --all-systems`, checks that `vendorHash` is current, builds the package and takes a screenshot with the Chromium of nixpkgs |
| **Fuzz** (`fuzz.yml`) | nightly, pull requests, manual | Discovers every `Fuzz*` target and runs each in a matrix job (30 s on PRs, 5 min nightly); uploads crashers |
| **Nightly integration** (`integration.yml`) | nightly | Integration suite in system-browser mode against Chrome stable, beta and canary on Linux and macOS, plus a 200-request concurrency soak |
| **CodeQL** (`codeql.yml`) | push, PR, weekly | Static analysis for Go and JavaScript |
| **Vulnerability scan** (`govulncheck.yml`) | push, PR, daily | `govulncheck` and Trivy (filesystem, secrets, misconfigurations) with SARIF upload |
| **OpenAPI** (`openapi.yml`) | changes to the API | Regenerates the document, diffs it against the committed copy, lints with Redocly and `openapi-spec-validator` |
| **Docs** (`docs.yml`) | changes under `docs/` | Builds the site, verifies `llms.txt`, `sitemap.xml`, `robots.txt`, Markdown mirrors and `openapi.json`, deploys to GitHub Pages |
| **Benchmarks** (`bench.yml`) | changes to `internal/` | Runs `go test -bench` and stores the output as an artifact |
| **Markdown** (`markdown.yml`) | Markdown changes | markdownlint and link checking |
| **Dependency review**, **PR title**, **Commit messages**, **Labeler**, **Stale**, **Scorecard** | pull requests / schedule | Supply-chain review, conventional titles and commits, path based labels, stale issue handling, OpenSSF Scorecard |

Dependabot keeps Go modules, npm packages (docs), GitHub Actions and the Docker base image current with grouped weekly pull requests.

## Cutting a release

1. Update `CHANGELOG.md`: move entries from *Unreleased* under a new `## [X.Y.Z] - YYYY-MM-DD` heading and put the line `Embedded browser: chrome-headless-shell 158.0.8127.36` (the name and version in `internal/bundled/browsers.lock.json`, which `surfmonkey browser info` prints) right under it. The release workflow stops when the line is missing or names another build, because the [release feed](#the-release-feed) is built from it.
2. Run `make openapi` and commit if anything changed (`docs: update openapi document`). Check that `internal/bundled/browsers.lock.json` pins the Chromium you want to ship, archive hashes included (merge the latest *Embedded browser update* pull request, or run `make bundle-lock`, which also pins the hashes).
3. Tag and push:

   ```sh
   git tag -a vX.Y.Z -m "vX.Y.Z"
   git push origin main vX.Y.Z
   ```

4. The release workflow builds every artifact, verifies the installers on their platforms, publishes the GitHub release with notes from the changelog, pushes the container images and the Helm chart (the chart carries the release version as its `version` and `appVersion`, so `image.tag` defaults to the release it came with). For a stable version it also calls the *Repositories* and *Manifests* workflows once the release exists; each channel they publish to is skipped unless the repository has its variable, and fails with a message that names what is missing when it has the variable but not a secret ([the table](/deployment/package-managers/#setting-the-channels-up)).
5. Verify the release page: six archives, four Linux packages, two MSIs, three PKGs, the SBOMs, the Helm chart `surfmonkey-X.Y.Z.tgz`, `SHA256SUMS` and `SHA256SUMS.sigstore.json`; `cosign verify-blob` and `gh attestation verify` pass as described in [Verifying releases](/deployment/verifying-releases/); `docker pull ghcr.io/newfoundcodes/surfmonkey:X.Y.Z` works and `cosign verify` accepts it; `helm pull oci://ghcr.io/newfoundcodes/charts/surfmonkey --version X.Y.Z` works; the docs site shows the new version; every channel the repository is set up for is green in the run, and `apt`/`dnf` install the new version from the published repositories (the *Repositories* job does exactly that). After the first release, set the `charts/surfmonkey` package on ghcr.io to public (package settings, change visibility): a package a workflow creates starts private, and until then anonymous `helm pull` fails.

Pre-releases use a hyphenated version (`v1.1.0-rc.1`) and are marked as such automatically.

## The release feed

The docs site publishes `feed.xml`, an Atom feed with one entry per released section of `CHANGELOG.md`; it is what [`surfmonkey upgrade --check`](/reference/cli/#upgrade) reads. The `Embedded browser:` line of a section becomes a category with the scheme `<site>/embedded-browser` on its entry, so the command can print the browser of the latest release next to the one that is installed. Sections without the line still appear, without a browser. Pre-releases (`1.1.0-rc.1`) are listed and are skipped by the command unless `--pre` is given.

## Version information

`scripts/build.sh` and the Makefile inject `Version`, `Commit`, `Date` and `BuiltBy` into `internal/version` with `-ldflags`. `go install` builds report the module version from the Go build info instead. The embedded browser's version comes from its manifest, not from `-ldflags`: `surfmonkey version` prints both.

## The embedded browser in releases

Every release artifact is built from the same `browsers.lock.json`, so all of them embed the same Chromium version. `scripts/build.sh` calls `go run ./tools/bundle fetch` for each target right before compiling it; the downloaded archives are verified against the pinned SHA-256 and cached between workflow runs under a key derived from the lock file. A release therefore needs network access to `storage.googleapis.com` at build time only. See [Embedded browser](/concepts/embedded-browser/).

The archives are [reproducible](/concepts/embedded-browser/#reproducible-archives) and their hashes are pinned in the lock file, next to those of the downloads. `tools/bundle fetch` fails a build whose archive is not the pinned one; the *Reproducible bundles* workflow runs as a job of the release workflow, so a tag is only published after four independent rebuilds agreed with the pins; and the release carries the hashes three ways: a table in the notes (`go run ./tools/bundle hashes --format markdown`), the lock file as `surfmonkey-<version>.browsers.lock.json`, and the `archiveSha256` that `surfmonkey browser verify` prints from the binary. When the packer, the zstd library or the Go toolchain changes the bytes on purpose, `go run ./tools/bundle reproduce --update --accept` pins the new values in the pull request that made the change.
