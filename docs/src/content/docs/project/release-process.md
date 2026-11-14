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
| **CI** (`ci.yml`) | push to `main`, pull requests | gofmt, `go vet`, golangci-lint; tests on Linux (race + coverage), macOS and Windows with a real Chrome; cross-compilation for six targets; OpenAPI freshness; a CLI smoke test that starts the server and takes a screenshot |
| **Build installers** (`build.yml`) | push, pull requests touching packaging, `workflow_call`, manual | Static binaries (`tar.gz`/`zip`), `.deb`/`.rpm` for amd64 and arm64 (installed and started on the runner), `.msi` for x64 and arm64 (installed and verified), `.pkg` for Intel, Apple Silicon and Universal (installed and verified); everything uploaded as artifacts |
| **Release** (`release.yml`) | tags `v*.*.*` | Calls the build workflow, collects installers and archives, writes `SHA256SUMS`, extracts the changelog section, publishes a GitHub release and the container image |
| **Docker** (`docker.yml`) | push to `main`, release | Multi-arch image to `ghcr.io/newfoundcodes/surfmonkey` with `latest`, semver, `edge` and `sha-*` tags; smoke test on pull requests |
| **Fuzz** (`fuzz.yml`) | nightly, pull requests, manual | Discovers every `Fuzz*` target and runs each in a matrix job (30 s on PRs, 5 min nightly); uploads crashers |
| **Nightly integration** (`integration.yml`) | nightly | Integration suite against Chrome stable, beta and canary on Linux and macOS, against `chromedp/headless-shell`, plus a 200-request concurrency soak |
| **CodeQL** (`codeql.yml`) | push, PR, weekly | Static analysis for Go and JavaScript |
| **Vulnerability scan** (`govulncheck.yml`) | push, PR, daily | `govulncheck` and Trivy (filesystem, secrets, misconfigurations) with SARIF upload |
| **OpenAPI** (`openapi.yml`) | changes to the API | Regenerates the document, diffs it against the committed copy, lints with Redocly and `openapi-spec-validator` |
| **Docs** (`docs.yml`) | changes under `docs/` | Builds the site, verifies `llms.txt`, `sitemap.xml`, `robots.txt`, Markdown mirrors and `openapi.json`, deploys to GitHub Pages |
| **Benchmarks** (`bench.yml`) | changes to `internal/` | Runs `go test -bench` and stores the output as an artifact |
| **Markdown** (`markdown.yml`) | Markdown changes | markdownlint and link checking |
| **Dependency review**, **PR title**, **Commit messages**, **Labeler**, **Stale**, **Scorecard** | pull requests / schedule | Supply-chain review, conventional titles and commits, path based labels, stale issue handling, OpenSSF Scorecard |

Dependabot keeps Go modules, npm packages (docs), GitHub Actions and the Docker base image current with grouped weekly pull requests.

## Cutting a release

1. Update `CHANGELOG.md`: move entries from *Unreleased* under a new `## [X.Y.Z] - YYYY-MM-DD` heading.
2. Run `make openapi` and commit if anything changed (`docs: update openapi document`).
3. Tag and push:

   ```sh
   git tag -a vX.Y.Z -m "vX.Y.Z"
   git push origin main vX.Y.Z
   ```

4. The release workflow builds every artifact, verifies the installers on their platforms, publishes the GitHub release with notes from the changelog and pushes the container image.
5. Verify the release page: six archives, four Linux packages, two MSIs, three PKGs, `SHA256SUMS`; `docker pull ghcr.io/newfoundcodes/surfmonkey:X.Y.Z` works; the docs site shows the new version.

Pre-releases use a hyphenated version (`v1.1.0-rc.1`) and are marked as such automatically.

## Version information

`scripts/build.sh` and the Makefile inject `Version`, `Commit`, `Date` and `BuiltBy` into `internal/version` with `-ldflags`. `go install` builds report the module version from the Go build info instead.
