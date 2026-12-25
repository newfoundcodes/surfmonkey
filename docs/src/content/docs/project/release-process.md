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
| **CI** (`ci.yml`) | push to `main`, pull requests; the release (a gate) | gofmt, `go mod verify` and a tidy check, `go vet`, golangci-lint; tests on Linux (race + coverage, held to the floors of `tools/covergate/floors.json`, with the browser packages and the others sent to Codecov apart), macOS and Windows against an installed Chrome; an *Embedded browser* job on all three operating systems that fetches the pinned Chromium build, vets and tests with `-tags bundled`, builds the binary and runs `browser info/install/verify`, `doctor` and a screenshot without any system browser; cross-compilation of all six targets with embedded browsers; OpenAPI freshness; a CLI smoke test that starts the server from the embedded browser and checks `/api/v1/system/info` reports `source: bundled` |
| **Build installers** (`build.yml`) | push, pull requests touching packaging, `workflow_call`, manual | Self-contained binaries (`tar.gz`/`zip`) smoke-tested without a system browser, `.deb`/`.rpm` for amd64 and arm64 (installed, service started, system info and a screenshot verified on the runner), `.msi` for x64 and arm64 (installed, service started and verified), `.pkg` for Intel, Apple Silicon and Universal (installed and verified); browser archives are cached per lock file hash; everything uploaded as artifacts |
| **Release** (`release.yml`) | tags `v*.*.*` | Checks the tag, then runs the [gates](#the-release-gates) in parallel: CI, the contract tests, the build of the documentation, the installers and the rebuilds of the browser archives. Only when all of them pass does it collect installers and archives, run `go mod verify`, generate CycloneDX SBOMs (source and one per binary), write `SHA256SUMS` and sign it with Sigstore (keyless), attest SLSA build provenance for every asset, write the [release notes](#the-release-notes) from `CHANGELOG.md` with `tools/release`, check the files of the release, upload them as a draft, compare what GitHub holds with what was built and publish the release; the container images and the Helm chart wait for the gates too. For stable versions it then runs the *Repositories*, *Manifests* and *AMI* workflows below |
| **Prepare release** (`release-prepare.yml`) | manual (a version, or `auto`; optionally a date) | Works out the next version from the conventional commits since the last tag with git-cliff ([the rules](#version-numbers)), moves *Unreleased* of `CHANGELOG.md` under it with its `Embedded browser:` line (`go run ./tools/release prepare`), runs `make openapi` and opens the `chore(release): vX.Y.Z` pull request, with the commits since the last tag in its description. It starts the checks of the pull request itself ([what the release workflows need](#what-the-release-workflows-need)) |
| **Tag release** (`release-tag.yml`) | pushes to `main` that touch `CHANGELOG.md` | When the commit is a merged `chore(release): vX.Y.Z` pull request: checks the changelog, and tags the commit when the repository has the secret `RELEASE_TOKEN` and the variable `RELEASE_AUTO_TAG` (the tag starts the Release workflow); otherwise says in its log which commands to run |
| **Release notes** (`release-notes.yml`) | changes to `CHANGELOG.md`, `cliff.toml`, `tools/release/` or the lock file; manual | Checks the layout of the changelog (`go run ./tools/release check`), tests the release tool against git-cliff, including the [version rules](#version-numbers), and writes the version the commits so far would make to the run summary. On `main` it also brings the notes of the ten newest published releases back in step with the changelog ([a correction after the release](#the-release-notes)) |
| **Embedded browser update** (`browser-update.yml`) | weekly, manual (update or preview, exact version or channel) | Two jobs. *update* runs `tools/bundle lock` against Chrome for Testing's Stable channel, pins the hashes of the archives built from the new downloads (`tools/bundle reproduce --update`), adds an *Embedded Chromium updated from … to …* line with links to the Chromium release notes to the changelog, builds and tests Linux with the new browser and opens or refreshes the one `chore: update embedded Chromium to …` pull request (branch `chore/embedded-browser-update`) with the lock file, the changelog line and a test report. A build that fails the tests still gets its pull request, as a draft, and the run fails. The tests include the visual ones, so a new major version of Chromium brings a set of goldens into the pull request, with how far each is from the one before. The pull request's checks (CI, Build installers, Reproducible bundles, Full suite on Windows and macOS) are started by the job when the pull request was made with the default token. *preview* tries the Beta channel the same way without pinning anything, writes the result to the run summary and keeps one `chromium-beta` issue open while that build fails the tests |
| **Go toolchain** (`go-toolchain.yml`) | weekly, manual | Asks go.dev for the newest release of the Go series that `go.mod` needs (`go run ./tools/gotoolchain check`) and, when the `toolchain` line of `go.mod` is behind it or is not there, opens or refreshes the one `chore(deps): bump the go toolchain to …` pull request (branch `chore/go-toolchain`) that changes that line and nothing else. A newer series is reported in the run summary; a series that go.dev no longer lists fails the run ([below](#dependency-updates)). It starts the checks of the pull request itself when it was made with the default token |
| **Dependabot auto-merge** (`dependabot-automerge.yml`) | pull requests of Dependabot, once the repository has the variable `AUTOMERGE_PATCH_UPDATES` | Reads the metadata of the pull request and, when it brings patch updates to Go modules, to the documentation's npm packages or to GitHub Actions and to nothing else, turns on auto-merge. Checks nothing out and runs nothing that the pull request holds ([below](#dependency-updates)) |
| **Canary** (`canary.yml`) | nightly; pull requests that change it; manual | Two jobs that no pull request exercises. *The full Chrome build* fetches the `chrome` flavour that the lock file pins, builds with it, checks that `browser info` says it is the full build, runs `browser verify` and `doctor`, and runs the browser tests of `internal/bundled`, `internal/browser` and `internal/api` against it (without the visual ones, whose goldens are the headless shell's). *Old systems* builds the `.deb` of the commit and installs it in a `debian:11` and an `ubuntu:20.04` container (glibc 2.31) with `scripts/old-system-smoke.sh`: `apt` resolves the dependencies from the release's repositories, the post-install script unpacks and verifies the browser, and `surfmonkey doctor` launches it, renders a page and takes a screenshot as the service user. A failing night opens an issue per job ([below](#the-nightly-canaries)) |
| **Reproducible bundles** (`reproducible-bundles.yml`) | changes to `tools/bundle` or the lock file, weekly, before every release, manual | Downloads every pinned browser again and rebuilds its archive from scratch on Linux amd64 and arm64, macOS and Windows; each archive has to be the one pinned in `browsers.lock.json`, and the four reports have to be identical |
| **Reproducible build** (`reproducible-build.yml`) | changes to `scripts/build.sh`, `scripts/source-date.sh`, `tools/repro`, `internal/version`, `go.mod`, `go.sum` or `.gitattributes`; weekly; manual | Builds the commit and says whether the bytes are the same ([Reproducible builds](#reproducible-builds)). *One commit, built twice* clones it twice into folders that differ in name and depth and builds the six platforms of a release in each, with a build cache, a time zone and a locale of its own and a pause between the builds, and every binary has to be the same in both; *Build on …* builds all six on Linux amd64 and arm64, macOS and Windows, and *Every host built the same binaries* compares the four reports. Weekly and by hand it also builds the Linux amd64 binary twice with the browser embedded. When builds differ it prints where the first byte differs and what is around it, and keeps the binaries for a week. It is not a gate of the release |
| **Docker** (`docker.yml`) | push to `main`, release, pull requests that touch a Dockerfile | Tests the image helpers (`make docker-test`), then builds four variants in parallel (default, `-distroless`, `-slim`, `-alpine`): multi-arch images to `ghcr.io/newfoundcodes/surfmonkey` with `latest`, semver, `edge` and `sha-*` tags (each with the variant's suffix) and, for the two that embed the browser, `chromium-<major.minor>` and `chromium-<version>` tags read from `browsers.lock.json`. Every variant is built with BuildKit provenance and SBOM attestations, signed with cosign, with a CycloneDX SBOM attestation and GitHub build provenance pushed to the registry. Pull requests build all four for amd64 and start each one with the seccomp profile (`packaging/docker/smoke-test.sh`) |
| **Chart** (`chart.yml`) | changes to `charts/`, `tools/chartschema/`, the configuration schema or the Dockerfiles; release; manual | Lints the Helm chart with every values set and runs the render tests under Helm 3 and Helm 4, checks the generated `values.schema.json` is current, validates the manifests with kubeconform against Kubernetes 1.25 and 1.33, and installs the chart on kind with images built from the same commit (`scripts/chart-install-test.sh`: `helm test`, a screenshot through the Service, an upgrade that must keep the generated keys). On a release it packages the chart with the release version, pushes it to `ghcr.io/newfoundcodes/charts/surfmonkey`, signs it with cosign and attests its provenance |
| **Repositories** (`repositories.yml`) | changes to `packaging/repos/`; release (stable versions); manual | Builds signed APT and YUM repositories from stand-in packages and checks them with the real `apt`, `rpm` and `dnf` (what they must accept, and what they must refuse: tampered metadata, another key, no signature), the upload to a mock S3 server and the download of a release's packages. On a release, and only when the repository has the variable `PACKAGES_BUCKET`: downloads the packages of the newest stable releases, verifies the Sigstore signature of each `SHA256SUMS` and every package against it, signs the repositories with the key in `PACKAGES_GPG_PRIVATE_KEY`, uploads them to the bucket and installs from the published URL |
| **Manifests** (`manifests.yml`) | changes to the Homebrew, Scoop, winget or AUR templates or to `tools/pkgmanifests/`; release (stable versions); manual | Renders the manifests with made-up checksums and checks them (`ruby -c`, `bash -n`, the Scoop and winget JSON schemas); on a release renders them from the signed `SHA256SUMS`, then updates each of the Homebrew tap (`HOMEBREW_TAP`, after installing the formula on macOS), Scoop bucket (`SCOOP_BUCKET`), AUR package (`AUR_PACKAGE`, built in an Arch container first) and winget (`WINGET_PUBLISH`) that the repository is set up for |
| **Collections** (`collections.yml`) | changes to `internal/`, `cmd/`, `docs/public/openapi.json` or `tools/apicollections/`; manual | Tests the exporter, builds the Postman, Insomnia and Bruno collections from the OpenAPI document, checks the Postman one against Postman's schema and every Bruno file with Bruno's own parser, and sends *Create a session* and the requests after it to a real server (Chrome from `setup-chrome`, a local page) with newman and the Bruno CLI to check that the identifiers chain. The release workflow builds the same files from the document of the tag and attaches them |
| **Playground** (`playground.yml`) | changes to `docs/`, `internal/`, `cmd/`, `tools/apicollections/` or `tools/docsversions/`; manual | Tests the logic of the "Try it" panels of the documentation and the data they are made from, builds the site and uses the panels in a real browser (`docs/scripts/playground-smoke.sh`): the site on one port, a Surfmonkey server that allows its origin on another, and the browser of that server driving the panels, so that every call is a real cross-origin request with a real preflight. The same server then opens the pages (`docs/scripts/site-smoke.sh`) and presses the [keyboard shortcuts](/project/using-the-documentation/), clicks the link of a heading and the link of a glossary term, switches the language, uses the version list on a site that is put together with a pretend release and asserts what the page did. It publishes nothing; the *Docs* workflow does that |
| **Examples** (`examples.yml`) | changes to `internal/`, `cmd/` or `examples/`; manual | Lints the scripts of the cookbook and runs every recipe against a real server (Chrome from `setup-chrome`, the fixture site of `examples/fixture`) with `examples/smoke.sh`, which checks what each recipe produced: the type and size of the files, the fields of the JSON, and the exit status of the recipes that are meant to fail a build |
| **MCP** (`mcp.yml`) | changes to `internal/mcp/`, `internal/api/`, the `mcp` command or `scripts/mcp-sdk-test.py`; manual (optionally with another version of the SDK) | Tests `internal/mcp` under the race detector, then drives `surfmonkey mcp` with the official MCP Python SDK, an independent client, against a real browser: the stateless revision (2026-07-28) and one that starts with `initialize`, each with a private server in the process of the command, and the stateless one again through `--url` to a `surfmonkey serve` |
| **Developer environment** (`devenv.yml`) | changes to `.devcontainer/`, `.vscode/`, `scripts/hooks/`, `.pre-commit-config.yaml`, `tools/devenv/`, the Makefile, `go.mod` or the docs' `package.json`; weekly; manual | Runs the tests of `tools/devenv` (the editor files, the dev container and the workflows against the Makefile, `go.mod` and each other), tests the git hooks with `make hooks-test` on Linux and on macOS with the bash 3.2 that macOS ships, once as git hooks and once under the pre-commit framework, and builds the dev container, creates it (which runs `make setup`) and uses it: versions, `make build-slim`, `surfmonkey doctor` against its Chromium, `make lint`, `make test-short` and `make hooks-test` |
| **GitHub Action** (`github-action.yml`) | changes to `packaging/github-action/` or the publishing scripts; manual (optionally with the version of a published release) | Tests the action: its unit tests, its install from a mock release, its steps run through a stand-in for the runner, and the action itself (`uses: ./packaging/github-action`) on Linux and macOS with a build of the commit, taking a screenshot and a PDF and checking a page against a baseline, including a change that has to fail. By hand with a version it also installs that published release (real download, checksum and provenance). On `main`, when the secret `ACTION_REPO_TOKEN` exists, publishes the folder to `newfoundcodes/surfmonkey-action` ([below](#the-github-action)) |
| **Nix** (`nix.yml`) | changes to `flake.nix`, `packaging/nix/`, `go.mod`, `go.sum`, `cmd/` or `internal/` | `nix flake check --all-systems`, checks that `vendorHash` is current, builds the package and takes a screenshot with the Chromium of nixpkgs |
| **BSD** (`bsd.yml`) | weekly, manual, pull requests that touch `packaging/bsd/` | Boots FreeBSD 14.3 and OpenBSD 7.8 (x86-64) in virtual machines, installs the system's Chromium, takes a screenshot with the slim binary, starts the server and runs the unit tests there; `ci.yml` has the compile and vet gate for all four BSD targets on every change |
| **Deploy examples** (`deploy.yml`) | changes to `deploy/` and to the files the examples are compared with (the OpenAPI document, the configuration model, the packaged unit and image configuration, the chart's values, the release and manifests workflows) | Terraform `fmt`, `validate` (1.5 and the latest) and offline plans of accepted and refused inputs; Packer `fmt` and `validate` for both architectures; Pulumi type check, mock-engine tests and a preview with the real engine, all with fake credentials; the Go tests that compare the examples with the server, the platform configuration checks and the comparison of the two cloud-init files. Nothing is created in any account |
| **AMI** (`ami.yml`) | pull requests that touch `deploy/packer/`; called by the release (stable versions); manual (with a version) | Validates the Packer template. When the repository has the variable `AMI_ROLE_ARN` (an IAM role that GitHub's OIDC provider can assume), builds the Amazon Machine Image for each architecture from the release's signed `.deb`, with its checksum verified, and copies it to `AMI_COPY_REGIONS`; without the variable only the template is validated |
| **Fuzz** (`fuzz.yml`) | nightly, pull requests, manual | Discovers every `Fuzz*` target and runs each in a matrix job (30 s on PRs, 5 min nightly); uploads crashers |
| **Nightly integration** (`integration.yml`) | nightly | Integration suite in system-browser mode against Chrome stable, beta and dev on Linux and stable and beta on macOS, plus a 200-request concurrency soak |
| **Contract** (`contract.yml`) | pushes to `main` and pull requests that touch `internal/`, `cmd/`, the OpenAPI document, `tools/contract/` or the fixture site; nightly; the release (a gate); manual (with a seed to replay) | Holds a real server with a real browser to `docs/public/openapi.json`: Schemathesis 4.34.2 checks the status, content type, headers and body of every response, and probes make every status that the document lists happen, against the main server and five variants of it (a body limit, a rate limit, one browser slot, a short request timeout, no breaker and no persistence). A status that is documented and never sent, or sent and not documented, fails the run unless `tools/contract/exceptions.json` says why. Pull requests replay a fixed seed; the nightly run draws a new one, prints it and runs the long phases |
| **Full suite on Windows and macOS** (`os-suite.yml`) | nightly; pull requests that touch the browser, the embedded browser, native logging, the upgrade, the configuration, the host check or the commands; started by the browser update; manual | Every package and every test, with no filter, against the embedded browser on both systems and against an installed Chrome on Windows too. A Windows failure fails the run once the repository variable `WINDOWS_SUITE_REQUIRED` is `true`; until then it is reported and does not fail it |
| **Mutation testing** (`mutation.yml`) | weekly; pull requests that touch the four targets or `tools/mutation/`; manual | Runs gremlins on the URL policy, the rate limiter, the quota counters and the query decoder, one job per target. A mutant that survives and is not listed in `tools/mutation/targets.json`, or a target under its floor for efficacy or mutator coverage, fails the run |
| **Load test** (`loadtest.yml`) | version tags; pull requests that touch `tools/loadtest/` (a smoke run); manual | Drives a default install with k6 and a real browser, keeps the numbers as an artifact and, on a tag, opens a pull request that adds the baseline of the release to the Performance tuning page |
| **CodeQL** (`codeql.yml`) | push, PR, weekly | Static analysis for Go and JavaScript |
| **Vulnerability scan** (`govulncheck.yml`) | push, PR, daily | `govulncheck` |
| **OpenAPI** (`openapi.yml`) | changes to the API | Regenerates the document, diffs it against the committed copy, lints with Redocly and `openapi-spec-validator` |
| **Docs** (`docs.yml`) | changes under `docs/`, and to the inputs of the GitHub Action and of `tools/docsversions`; a stable release (which starts it on `main`); manual; the release (a gate that builds and checks the site and deploys nothing) | Plans the [versions of the documentation](/project/versions/) from the tags and builds each release from its tag, runs the tests of the site's scripts (which include one that compares the action's guide with `action.yml`), builds the site, verifies `llms.txt`, `sitemap.xml`, `robots.txt`, Markdown mirrors and `openapi.json`, runs axe-core over every page in both themes (WCAG 2.0 to 2.2 A and AA and best practices; `tools/sitecheck/a11y.json` says what is allowed and why) and holds eight pages to Lighthouse budgets, then puts the site and its releases together and checks that, and only then deploys to GitHub Pages |
| **Docs examples** (`docs-examples.yml`) | pushes to `main` and pull requests that touch a page, the script, the server or the fixture site; weekly; manual | Runs the `curl` blocks of the hand-written pages, in the order of the page, against a real server and the fixture site. An example that fails is a failed check unless `docs/scripts/verify-examples.json` says why it cannot run |
| **Benchmarks** (`bench.yml`) | changes to `internal/`, `cmd/`, `go.mod` and the tool; pushes to `main`; manual | Builds the benchmarks of the commit that a change is based on next to those of the change, runs them in turns, and has benchstat say which hot paths got more than 10 % slower ([below](#benchmark-regressions)). Reads only; keeps the raw output as an artifact |
| **Benchmark comment** (`bench-comment.yml`) | when *Benchmarks* has finished for a pull request | Writes, rewrites or corrects the one comment on the pull request, from the default branch, with the right to comment and no code of the pull request |
| **Docs preview** (`docs-preview.yml`) | when *Docs* has finished for a pull request | Opens the site that *Docs* built for the pull request and has Surfmonkey render the pages that the pull request changes (a desktop in the light theme, a phone in the dark one), keeps the screenshots and a gallery as an artifact and writes, rewrites or corrects the one comment ([below](#documentation-previews)). The first job only reads; the second may comment, and takes nothing from the first but a manifest that it checks |
| **Docs preview tests** (`docs-preview-test.yml`) | changes to `tools/docspreview/`, the comment helper, the two preview workflows, the two page scripts that the views depend on, `cmd/` or `internal/`; manual | Tests the tool, runs `shellcheck` on its script and renders a small fixture site with a real server and a real Chrome: every view has to be taken, the light theme has to be light and the phone view dark, a diagram that is drawn late has to be drawn, and a page of 20000 px has to be cut to its top |
| **Markdown** (`markdown.yml`) | Markdown changes | markdownlint and link checking |
| **Dependency review**, **PR title**, **Commit messages**, **Labeler**, **Stale** | pull requests / schedule | Supply-chain review, conventional titles and commits, path based labels, stale issue handling |

Dependabot keeps every manifest of the repository current with grouped weekly pull requests, and the Go toolchain follows the releases of its series ([how](#dependency-updates)).

### What the browser update workflow needs

- **Settings, Actions, General, "Allow GitHub Actions to create and approve pull requests"** has to be on, or the default token cannot open the update pull request.
- **A pull request made with the default token starts no workflow.** GitHub does this on purpose, with `workflow_dispatch` as the exception, so the *update* job starts `ci.yml`, `build.yml` and `reproducible-bundles.yml` on the pull request's branch itself (their runs show up as checks of the pull request). Add the optional secret **`BROWSER_UPDATE_TOKEN`**, a fine-grained personal access token or a GitHub App token with *Contents* and *Pull requests* write access to this repository, and the pull request is made with it instead: the workflows then start the usual way and the job does not dispatch them.
- **A draft stays a draft.** When a week's build fails the tests the pull request is converted to a draft; when the next one passes it is left as it is, so mark it ready for review after reading the report.
- **The `chromium-beta` issue** (`chromium-dev` and `chromium-canary` for the other channels, created on first use) is opened when the preview build fails the tests, rewritten while it keeps failing and closed when a later build passes. It lists the failing tests with the end of their output, so a change in Chromium is known weeks before it reaches Stable. Run the job by hand for another channel from the *Actions* tab: mode *preview*, channel *Beta*, *Dev* or *Canary*.
- The preview tests Linux only. macOS and Windows meet a new Chromium in the update pull request.

## Dependency updates

Three things keep what the repository is built with current: Dependabot for the dependencies, a weekly workflow for the Go toolchain, and an opt-in workflow that lets Dependabot's patch updates merge themselves.

### Dependabot

`.github/dependabot.yml` has an entry for each place that a package manager reads, and a test (`tools/ciconfig`) fails when a manifest has none or an entry looks where there is nothing to update:

| Ecosystem | Where | Commit prefix |
| --- | --- | --- |
| Go modules | `/` | `chore(deps)` |
| npm | `/docs` (the site), `/tools/sitecheck` (the checks of the built site), `/deploy/pulumi/*` | `chore(deps)`, `chore(deps-dev)` |
| GitHub Actions | the workflows, `/.github/actions/*` and `/packaging/github-action` | `ci(deps)` |
| Docker | the Dockerfiles at the root, `/.devcontainer`, `/deploy/railway` | `build(deps)` |
| Dev container | the features of `.devcontainer/devcontainer.json` | `build(deps)` |
| Terraform | `/deploy/terraform/*` | `chore(deps)` |

Every entry is checked on Mondays and works the same way:

- **Patch and minor updates are grouped, apart from each other.** One pull request of patch updates (`go-patch`, `docs-patch`, …) and one of minor updates (`go-minor`, …) a week and entry, so a week of small updates is two reviews. They are two groups, and not one, so that a pull request of patch updates only holds patch updates: that is what the auto-merge below relies on.
- **A major update is never grouped.** It is a breaking change by definition, gets its own pull request, and is never merged by itself. A test fails when a group takes `major` updates or does not name its update type (a group takes every type that it does not name).
- **A new release waits.** A patch or minor release is proposed three days after it came out, a major one after two weeks (`cooldown`), so that a release that is pulled because it was broken or hijacked is usually gone before it reaches a pull request. Security updates do not wait.
- The pull request titles follow the [commit convention](/project/contributing/#commit-messages), which the commit-message and PR title checks hold them to.

Four manifests have no entry because there is nothing in them to update, and the test checks that this is still so: `docker-compose.yml` (its one image is this project's own, at `latest`), the Helm chart (no dependencies), `.pre-commit-config.yaml` (local hooks only) and `flake.nix` (no lock file is tracked).

### Merging patch updates by themselves

`dependabot-automerge.yml` is off until the repository sets the variable `AUTOMERGE_PATCH_UPDATES` to `true` (*Settings, Secrets and variables, Actions, Variables*). Then, for each pull request of Dependabot, it reads the metadata with `dependabot/fetch-metadata` and, when the highest update in the pull request is a patch one and it is for Go modules, for the npm packages of `/docs` or `/tools/sitecheck`, or for GitHub Actions, turns on auto-merge with the method that the repository allows (squash, else rebase, else a merge commit). The pull request then merges when its required checks pass.

What it leaves for a person, on purpose: every minor and major update; and the Docker images, the dev container, the Terraform modules and the Pulumi programs, because nothing in CI builds an image from them or deploys them, so a green check says little about them. The list is the variable `AUTOMERGE` of the job, and a test keeps it to manifests that Dependabot has an entry for.

It needs three settings that a workflow cannot make for itself:

- **Settings, General, "Allow auto-merge"**, and a branch protection rule or ruleset on `main` that **requires the checks**. Auto-merge waits for the required checks and merges when they pass; with none required there is nothing for it to wait for.
- **Reviews are not given by it.** When the rule requires an approval, the pull request waits for a person to approve it, which is the usual way to work with this: the review is the one click.
- **Optionally, the Dependabot secret `AUTOMERGE_TOKEN`** (a fine-grained personal access token or a GitHub App token that may write contents and pull requests). Without it the default token turns auto-merge on, and what that token does starts no workflows; with it, the merge is made for the token's owner. It has to be a *Dependabot* secret (*Settings, Secrets and variables, Dependabot*), because the runs that Dependabot's pull requests start cannot read the Actions secrets.

The workflow runs on `pull_request`, with no checkout: nothing that the pull request changed is run by a job that may write, and nothing it names (title, branch) is put into a script. To stop merging by themselves, delete the variable.

### The Go toolchain

`go.mod` says the least Go that the module needs (`go 1.26.0`), and nothing about the Go that builds it. Every workflow sets Go up with `go-version-file: go.mod`, which installs exactly that release: the first of the series, without the fixes of the ones after it (the standard library's, which `govulncheck` reports on, go into every binary that is built). The `toolchain` line of `go.mod` names the release to build with, and `setup-go` and the `go` command follow it.

`go-toolchain.yml` keeps that line current. Every week `tools/gotoolchain check` reads the list of releases from `https://go.dev/dl/?mode=json` and, when the line is behind the newest release of the module's series or is not there, `bump` writes the release into it and the workflow opens or refreshes the one pull request (`chore/go-toolchain`), which changes nothing but `go.mod`. A person merges it, after CI, the installers, the reproducible bundles and the suite on Windows and macOS have run on it: the bytes of the browser archives are what a Go release can change, and `TestArchiveGolden` says so when they do (`go run ./tools/bundle reproduce --update --accept` pins the new ones). When nothing is behind, a pull request left over from an earlier week is closed.

- **A newer series is only reported.** When go.dev lists Go 1.27 and `go.mod` needs Go 1.26, the run says so in its summary and with a notice, and does nothing else: the least Go that the module needs, with the images of the Dockerfiles and of the dev container (`golang:1.26`, which take the newest release of the series without a commit), is a decision.
- **A series that Go no longer supports fails the run.** go.dev lists the two newest series; when the module's is not among them there is no release to move to, and the failed run is the report.
- **The pull request is made with the default token** unless the repository has the secret `GO_TOOLCHAIN_TOKEN` (the same kind of token as `BROWSER_UPDATE_TOKEN`); the job then starts the workflows of the pull request itself, like the embedded browser update.

By hand: `go run ./tools/gotoolchain check` says where `go.mod` stands (`-json` and `-output FILE` give it to scripts), `bump` writes the line, and `-releases FILE` reads a list that you saved instead of asking go.dev.

## The GitHub Action

Workflows use the action as `newfoundcodes/surfmonkey-action@v1`. It is developed here, in `packaging/github-action`, so that it is built, tested and versioned with the server, and the *GitHub Action* workflow publishes the folder to the repository of that name.

- **Its version is its own.** `packaging/github-action/VERSION` (for example `1.0.0`) is the version of the action, not of Surfmonkey: by default the action installs the newest Surfmonkey release, and a workflow can pin one. A change to the folder is published only when `VERSION` is new. `scripts/sync-action.sh` commits the folder to the action repository, tags the commit `v1.0.0` and moves the tag of the major version, `v1`, to it, which is the tag workflows use. A change without a new `VERSION` fails the job and says so; a new major version (`2.0.0`) adds `v2` and leaves `v1` on the last 1.x release.
- **One-time setup.** Create the repository `newfoundcodes/surfmonkey-action` (public; it can be empty, the first publication creates `main`), and give this repository the secret `ACTION_REPO_TOKEN`: a fine-grained personal access token, or a GitHub App token, with *Contents* read and write access to that repository only. A fork that publishes elsewhere sets the variable `ACTION_REPOSITORY`. While the secret is missing the *publish* job writes a notice and does nothing, like the other channels a release publishes to.
- **The Marketplace.** Listing the action is done in the web interface of the action repository (*Releases*, *Publish this release to the GitHub Marketplace*), once its first tag exists and the owner has accepted the Marketplace terms. Nothing in a workflow can do it.
- **After a Surfmonkey release** nothing has to change. To check that a published release installs and runs under the action, start the workflow by hand and give it the version: it downloads that release the way a user's workflow does, verifies its checksum and build provenance, and takes a screenshot with it.

## Version numbers

Surfmonkey follows [Semantic Versioning](https://semver.org). The next version is worked out from the [conventional commits](/project/contributing/#commit-messages) since the last tag by git-cliff (`cliff.toml`; `git cliff --bumped-version` prints it), and a test holds the configuration to this table (`make release-tools`, with git-cliff on the `PATH`):

| Commits since the last tag | Before 1.0.0 | From 1.0.0 |
| --- | --- | --- |
| A breaking change: a `!` after the type (`feat(api)!: …`) or a `BREAKING CHANGE` footer | minor (`0.3.1` → `0.4.0`) | major (`1.4.2` → `2.0.0`) |
| A `feat` | minor (`0.3.1` → `0.4.0`) | minor (`1.4.2` → `1.5.0`) |
| Any other type: `fix`, `perf`, `refactor`, `docs`, `test`, `build`, `ci`, `chore`, `style`, `lint`, `revert` | patch (`0.3.1` → `0.3.2`) | patch (`1.4.2` → `1.4.3`) |
| Only the `chore(release)` commit that prepared the last release | nothing new: the version stays | nothing new: the version stays |

- Until 1.0.0 a breaking change is a minor bump, as Semantic Versioning allows for `0.y.z`. Going to 1.0.0 is a decision, not a consequence of the commits: give `1.0.0` to *Prepare release*.
- A repository without a tag starts at `v0.1.0`. Tags that are not versions (`nightly-1`) are ignored.
- A pre-release counts up: after `v1.3.0-rc.1` the next version is `v1.3.0-rc.2`. Start one by giving the version (`1.3.0-rc.1`) and end it by giving the version it was a candidate for (`1.3.0`).
- The bump is a proposal. Any version newer than the last release can be given instead; the tag is what the Release workflow publishes.

## Cutting a release

1. Pin the browser you want to ship: `internal/bundled/browsers.lock.json` says which Chromium every artifact embeds, archive hashes included. Merge the latest *Embedded browser update* pull request, or run `make bundle-lock`, which also pins the hashes.
2. Start **Prepare release** from the *Actions* tab. Give the version, or leave `auto` to take the one that the [table above](#version-numbers) works out. It moves *Unreleased* of `CHANGELOG.md` under `## [X.Y.Z] - YYYY-MM-DD`, puts the line `Embedded browser: chrome-headless-shell 158.0.8127.36` (the name and version in the lock file, which `surfmonkey browser info` prints) right under it, regenerates the OpenAPI document and opens the pull request `chore(release): vX.Y.Z`. The same by hand: `go run ./tools/release prepare -version X.Y.Z`, `make openapi`, and a commit titled `chore(release): vX.Y.Z` in a pull request.
3. Read the notes in the pull request. `CHANGELOG.md` is where they are written, and they are the first part of the release page, so this is where the wording is fixed. `make release-check` holds the file to its layout; the *Release notes* workflow runs it on the pull request. Merge when the notes are right.
4. Tag the merge commit. *Tag release* does it when the repository is set up for it ([below](#what-the-release-workflows-need)); otherwise run what it prints:

   ```sh
   git switch main && git pull
   git tag -a vX.Y.Z -m "vX.Y.Z"
   git push origin vX.Y.Z
   ```

5. The release workflow checks the tag, runs the [gates](#the-release-gates), builds the files of the release and publishes it, then the container images and the Helm chart (the chart carries the release version as its `version` and `appVersion`, so `image.tag` defaults to the release it came with). For a stable version it also runs the *Docs* workflow on `main`, which publishes the documentation of the release as `/vN/` and `/latest/` ([versions](/project/versions/)), and calls the *Repositories* and *Manifests* workflows once the release exists; each channel they publish to is skipped unless the repository has its variable, and fails with a message that names what is missing when it has the variable but not a secret ([the table](/deployment/package-managers/#setting-the-channels-up)).
6. Look at the release page from the outside. The workflow has compared its files with what was built, so what is left is what only a person or another machine can tell: `cosign verify-blob` and `gh attestation verify` pass as described in [Verifying releases](/deployment/verifying-releases/); `docker pull ghcr.io/newfoundcodes/surfmonkey:X.Y.Z` works and `cosign verify` accepts it; `helm pull oci://ghcr.io/newfoundcodes/charts/surfmonkey --version X.Y.Z` works; the docs site shows the new version; every channel the repository is set up for is green in the run, and `apt`/`dnf` install the new version from the published repositories (the *Repositories* job does exactly that). After the first release, set the `charts/surfmonkey` package on ghcr.io to public (package settings, change visibility): a package a workflow creates starts private, and until then anonymous `helm pull` fails.

Pre-releases use a hyphenated version (`v1.1.0-rc.1`) and are marked as such automatically.

### What the release workflows need

- **Settings, Actions, General, "Allow GitHub Actions to create and approve pull requests"** has to be on, or *Prepare release* cannot open its pull request.
- **A pull request made with the default token starts no workflow, and neither does a tag it pushes.** GitHub does this on purpose, with `workflow_dispatch` as the exception, so *Prepare release* starts `ci.yml`, `docs.yml`, `contract.yml` and `build.yml` on the branch itself, as the browser update does.
- **The tag needs a token that can start workflows.** Set the secret **`RELEASE_TOKEN`**, a fine-grained personal access token or a GitHub App token with *Contents* write access to this repository, and the variable **`RELEASE_AUTO_TAG`** to `true`, and *Tag release* pushes the tag of a merged release pull request with it. Without both it only writes the commands to the log, and the tag is made by hand as in step 4.
- **Nothing is published by the pull request.** Until the tag exists a release is a change to `CHANGELOG.md` like any other, and the pull request can be closed to abandon it.

## The release gates

A tag starts the *Release* workflow, and it publishes nothing (not the release, not the container images, not the Helm chart) until the commit that is tagged has passed everything below. The checks that ran on the pull request and on `main` run again on the tagged commit, because a release must not depend on what ran when: a pull request that touched only Markdown, for one, ran no tests at all.

| Gate | What it holds the commit to |
| --- | --- |
| **Check the tag** | The commit is on `main` (or on a `release/*` branch). `CHANGELOG.md` is in order and its newest release is this version, with the `Embedded browser:` line of the lock file. `make openapi-check`: the OpenAPI document is the one the code generates. This fails in a minute what would otherwise fail at the end of an hour |
| **CI** | The whole *CI* workflow: lint, the tests on Linux, macOS and Windows, the embedded browser on all three, the cross-compilation of every target, the OpenAPI document and the CLI smoke test |
| **Contract tests** | The pull request run of the *Contract* workflow: every response of the API matches the document and every status it lists can happen |
| **Build the documentation** | The *Build site* job of *Docs*: the tests of the site's scripts, the build, the generated files, axe-core and the Lighthouse budgets. Nothing is deployed |
| **Build installers** | *Build installers*: every archive, package and installer is built and, on its platform, installed and used (service started, system information, a screenshot) |
| **Rebuild the browser archives** | *Reproducible bundles*: four independent rebuilds of every browser archive agree with the pins of the lock file |

The *Gates* job collects them. A gate that failed, was cancelled or was skipped fails it, its summary lists every gate with its result, and the release, the container images and the Helm chart wait for it.

### What a release holds

Once the gates have passed the files are built, and the release is published only when it holds all of them. It is made as a draft, which nobody sees, with the checksums, their signature and the SBOMs among its files, and `go run ./tools/release assets` checks it twice: the folder before anything is uploaded, and what GitHub holds after the upload (names, sizes and SHA-256 digests against the files that were signed). Only then is the draft published, so the checksums, the signature and the SBOMs appear together with the files they are about, or the release does not appear at all. The check holds a release to exactly this:

- six archives (`tar.gz` for Linux and macOS, `zip` for Windows, each on amd64 and arm64) and four slim ones for FreeBSD and OpenBSD, each with a CycloneDX SBOM named after it, and the SBOM of the source;
- two `.deb` and two `.rpm` packages, two `.msi` installers and three `.pkg` installers (Intel, Apple silicon and universal);
- the Helm chart `surfmonkey-X.Y.Z.tgz`, the lock file as `surfmonkey-X.Y.Z.browsers.lock.json`, the API client collections (`.postman_collection.json`, `.postman_environment.json`, `.insomnia.json` and `.bruno.zip`) and the element picker (`.picker-chrome.zip`, `.picker-firefox.zip` and `.picker-bookmarklet.txt`);
- `SHA256SUMS`, which names every other file with its hash, and `SHA256SUMS.sigstore.json`, its signature.

A file that is missing, that does not belong (the check lists what it does not know) or that is not the one the checksums name stops the release. When a workflow starts to build something else, `assetKinds` in `tools/release/assets.go` changes with it, in the same pull request.

### When a gate fails

- **A job that failed for a reason that is not the commit** (a runner, a download): *Re-run failed jobs* on the run. *Gates* and everything after it run once the gates are green.
- **A defect in the commit**: nothing was published, so the tag can be thrown away. If the run got as far as a draft, delete it first (`gh release delete vX.Y.Z`, or from the *Releases* page); then `git push --delete origin vX.Y.Z`, fix `main` through a pull request and tag again. Prepare a new release only when the changelog has to change.
- **A release that is already published** is never moved or deleted: fix forward with a patch release.

## The release notes

The notes of a release have one author, `CHANGELOG.md`, and `tools/release` builds the page from it, so the release page, the changelog and the [release feed](#the-release-feed) cannot say different things. The body is, in this order:

1. the changelog section of the version, without its `Embedded browser:` line;
2. *Embedded browser*: the browser the binaries embed and the table of archive hashes (`go run ./tools/bundle hashes --format markdown`);
3. *Installation* and *Verifying this release*;
4. *Commits*: the conventional commits since the previous tag, grouped by type with breaking changes first, each with its short hash, as git-cliff lists them (`cliff.toml`; a list too long for a release page is replaced by the link to the comparison);
5. a link to the comparison with the previous release.

GitHub's own generated notes are not added: the list of commits replaces them.

### Highlights

A release is easier to take in when its section opens with what it is for. Put a `### Highlights` list at the top of the section of `CHANGELOG.md`, under the `Embedded browser:` line that `release prepare` writes, and the same words are used in two places: they are the first thing on the release page, since the notes begin with the section, and they are what the [What's new](/project/whats-new/) page of this site shows for the release, newest first, with a link to everything else in the [changelog](/project/changelog/).

```md
## [Unreleased]

### Highlights

- **Screenshots of one element.** `selector` crops to a node and waits for it to be stable.
- A second item, in a line or two.

### Added
```

Write them while the release takes shape: *Unreleased* collects them, and `release prepare` moves them with the rest of the section. They are a flat list of one to eight items, each a line or two of Markdown (a bold lead-in, code and links are fine), with no nested lists, headings or code blocks in it. A section without highlights is not an error: the page then names the areas of its changes (the `####` headings) with the number of entries of each, and the build of the documentation says which release has none. A list that the page cannot show as written (text between the items, a list inside the list) stops that build and names the line to fix; more than eight items, or an item longer than 320 characters, is only a warning. `release check` does not look at them: the layout of the changelog is the release tool's, what a reader sees on the page is the build's.

A correction after the release is a change to `CHANGELOG.md`. When it reaches `main`, the *Release notes* workflow brings the published notes of the ten newest releases back in step: it replaces what comes before *Embedded browser* with the changelog's current words and leaves the hashes, the installation notes and the commits as they were published. A body that the tool did not write is left alone, with a warning. The workflow also runs on every pull request that touches the changelog and fails when it breaks the layout (*Unreleased* first, released versions newest first with valid and non-increasing dates, no empty section, a well-formed browser line, and the newest release naming the browser of the lock file).

`go run ./tools/release` has the commands behind these workflows: `check`, `prepare`, `notes`, `sync` and `versions`, each with `-h`.

## The release feed

The docs site publishes `feed.xml`, an Atom feed with one entry per released section of `CHANGELOG.md`; it is what [`surfmonkey upgrade --check`](/reference/cli/#upgrade) reads. The `Embedded browser:` line of a section becomes a category with the scheme `<site>/embedded-browser` on its entry, so the command can print the browser of the latest release next to the one that is installed. Sections without the line still appear, without a browser. Pre-releases (`1.1.0-rc.1`) are listed and are skipped by the command unless `--pre` is given.

## Version information

`scripts/build.sh` and the Makefile inject `Version`, `Commit`, `Date` and `BuiltBy` into `internal/version` with `-ldflags`. `Commit` is the first 12 characters of the hash and `Date` is the time of the commit (or `SOURCE_DATE_EPOCH`, when it is set), so that one commit is one binary wherever it is built ([Reproducible builds](#reproducible-builds)). `go install` builds report the module version from the Go build info instead. The embedded browser's version comes from its manifest, not from `-ldflags`: `surfmonkey version` prints both.

## The embedded browser in releases

Every release artifact is built from the same `browsers.lock.json`, so all of them embed the same Chromium version. `scripts/build.sh` calls `go run ./tools/bundle fetch` for each target right before compiling it; the downloaded archives are verified against the pinned SHA-256 and cached between workflow runs under a key derived from the lock file. A release therefore needs network access to `storage.googleapis.com` at build time only. See [Embedded browser](/concepts/embedded-browser/).

The archives are [reproducible](/concepts/embedded-browser/#reproducible-archives) and their hashes are pinned in the lock file, next to those of the downloads. `tools/bundle fetch` fails a build whose archive is not the pinned one; the *Reproducible bundles* workflow runs as a job of the release workflow, so a tag is only published after four independent rebuilds agreed with the pins; and the release carries the hashes three ways: a table in the notes (`go run ./tools/bundle hashes --format markdown`), the lock file as `surfmonkey-<version>.browsers.lock.json`, and the `archiveSha256` that `surfmonkey browser verify` prints from the binary. When the packer, the zstd library or the Go toolchain changes the bytes on purpose, `go run ./tools/bundle reproduce --update --accept` pins the new values in the pull request that made the change.

### The browser archives in CI

Every job that downloads a browser (`tools/bundle fetch`, `scripts/build.sh`, `make build`) first restores `.bundle-cache` with the `.github/actions/cache-browsers` action. The key is `browser-<scope>-<hash of browsers.lock.json>`: the scope is the platform the job downloads for (`linux-amd64`, `windows-arm64`; the runner's own when a job does not say, and `all` for the job that builds every target), so a new pin is a new cache, and an older one is never restored in its place (the action has no `restore-keys`). A restored archive is checked against the SHA-256 in the lock file before it is used, like a download, so a cache that was tampered with fails the build instead of reaching a binary.

Two kinds of jobs do not use it on purpose. The weekly browser update downloads builds that no cache holds yet, because the lock file is what it changes. The rebuild of the archives (*Reproducible bundles*) starts from the download, to check what is pinned. Docker builds keep their layers in the GitHub cache (`type=gha`) instead. `make ci-config-test` fails a job that downloads a browser without the action, a cache of `.bundle-cache` made by hand, and a rebuild that restores a cache.

### The nightly canaries

*Canary* tries what the pull requests do not, so that a change underneath is known the next morning:

- **The full Chrome build** (`make build FLAVOR=chrome`) is pinned by the lock file at the version of the headless shell, but only the shell is tested on every change. The canary builds with it every night and holds it to the browser tests. If the flavour stops starting or rendering, it is found here.
- **The oldest systems** (Debian 11 and Ubuntu 20.04, [what is supported](/getting-started/installation/#which-linux-systems)). Google builds Chrome against a system of its choosing; the script prints the glibc of the system and the newest glibc the browser asks for, so a Chrome that moves the floor shows in the log before it breaks a system. The embedded browser asked for glibc 2.25 when this was written.

A night that fails opens one issue per job, labelled `chrome-flavour`, `old-system-debian-11` or `old-system-ubuntu-20.04`, with the report of the run; later failing nights rewrite it instead of opening another, and the first night that passes closes it. The run itself fails too, so the usual notification of a failed scheduled run arrives. Run it by hand from the *Actions* tab to try a change to the workflow or to check a fix; a pull request that changes the workflow runs both jobs and opens nothing. The tests of the branch are the tests of `make ci-config-test`: the canary has to keep its nightly schedule, the `chrome` flavour and both old systems.

## The platforms

`scripts/platforms` is the one list of the platforms that Surfmonkey is built for: an `os/arch` per line, and whether the binary embeds a browser (`embedded`) or runs the one that the system has (`slim`; Chrome for Testing publishes no browser for FreeBSD and OpenBSD). What spells a platform reads the list or is held to it:

- **The build script** builds the embedded platforms when it is given none, and takes `all`, `embedded`, `slim` or the name of an operating system for the platforms that they name (`scripts/build.sh 1.2.3 darwin`). `scripts/build.sh --list darwin` prints them and builds nothing. A slim platform is built without a browser whatever `SLIM` says, and a platform that is not in the list is refused.
- **The matrices of `ci.yml`**, the build of every platform and the slim build, are written from it between `# platforms:start NAME` and `# platforms:end`: `make platforms` writes them and `make platforms-check` fails when one is not what the list says, as `make ci-config-test` does. `build.yml` asks for the BSD archives and the macOS binaries by name (`slim`, `darwin`), and `tools/repro` builds the embedded platforms unless it is told others.
- **What cannot be written** is held to the list by the tests of `tools/ciconfig`, `tools/release` and `tools/pkgmanifests`: the browsers of the lock file and the file that embeds each of them (`internal/bundled`), the architectures of the Windows installers, the platforms of the container images, the two binaries of the universal macOS one, the packaging of each BSD, the assets that a release has to hold and the checksums that the package manifests take.

To support a platform, add a line to `scripts/platforms`, run `make platforms`, and run `go test ./tools/...`: each test that fails says what the platform still lacks, a browser in the lock file, an `embed_<os>_<arch>.go`, an installer, a release asset.

## Reproducible builds

A release is meant to be rebuilt by anyone, from its tag and the Go release that the binary names, to the same bytes. The date in the binary is the time of the commit and not of the build (`scripts/source-date.sh`: `SOURCE_DATE_EPOCH` when it is set, the commit time otherwise), `-trimpath` keeps the folder of the checkout out of the file, the commit is named by its first 12 characters (git's `--short` grows with the size of the repository, so a shallow and a full checkout would name one commit differently), and nothing is compiled with C, so the machine does not matter either. `.gitattributes` makes every checkout use LF line endings, so the sources are the same bytes on Windows as on Linux.

*Reproducible build* checks it, with `go run ./tools/repro`:

- **One commit, built twice.** `check` clones the commit into two folders (`a/surfmonkey` and `b/another/place/for-the-second-checkout`) and runs `scripts/build.sh` for the six platforms in each. The second build has its own build cache and temporary folder, the time zone `Pacific/Kiritimati` (UTC+14) instead of UTC, another locale and starts some seconds later, which is what could put the folder, the clock or the machine into a file. The hash of every binary has to be the same. The version is `0.0.0-repro+` and the first 12 characters of the commit, so that what is built is not mistaken for a release.
- **The same commit on four kinds of runner.** `build` writes the hash of every binary to a report; the workflow runs it on Linux amd64 and arm64, macOS and Windows (the runners that [rebuild the browser archives](#the-browser-archives-in-ci)) and `compare` refuses reports that are not of one commit, version, Go release and flavour, and fails when two hosts disagree about a binary.
- **With the browser embedded**, weekly and by hand: the Linux amd64 binary with the archive of the lock file, built twice. It downloads the browser (through the cache, and checked against the lock file) and packs it twice, which the other jobs do not.

When builds differ, the run lists the platforms, then for each says how many bytes differ and where the first one is, shows the bytes around it in both files (a date, a path, a hash is easy to see), and says whether `go version -m` reports different build settings. The binaries of both builds are kept as an artifact for a week.

It is not one of the [release gates](#the-release-gates): the release builds once, and a failure here is a reason to look before the next release. Weekly runs notice what a new Go release changes. What the check shows is that one commit built twice, here and on the four kinds of runner, gives the same bytes; it does not say that the release was built from the tag it names (the [build provenance](/deployment/verifying-releases/) says that), only that anyone can check it by building. The archives, packages and installers around a binary are not claimed to be reproducible.

### On your machine

`make repro` builds HEAD twice, the six platforms, with the slim binary (a cold build of one platform takes a minute or two, and each of the twelve has a cache of its own); `make repro REPRO_ARGS="-targets linux/amd64"` builds one. `-bundled` embeds the browser, `-keep DIR` keeps the clones, the binaries and the reports, and `-settle` sets the pause between the builds. `go run ./tools/repro build -out DIR` and `go run ./tools/repro compare DIR/report.json OTHER/report.json` do the two halves of the cross-host comparison for builds made on two machines. A checkout with changes that are not committed builds the commit, and says so.

`make ci-config-test` holds the workflow to its rules: it only reads, it runs on the changes that can make a build differ (and on every file that `scripts/build.sh` runs), it builds on the same four kinds of runner as the rebuild of the archives, only the weekly and manual runs embed the browser, and `build.sh` and the Makefile stamp the time and the abbreviation of the commit and not the clock.

## Benchmark regressions

A pull request that makes a hot path slower is told so on the pull request, where it can be answered, and not found later in a graph. *Benchmarks* measures and judges, and *Benchmark comment* writes; the measuring and the judging are `tools/benchgate`.

- **Side by side.** The job checks out the commit that the change is based on next to the change (a pull request is checked out as the merge of its head into the base branch, so its base is the first parent of what is checked out; a push to `main` is compared with where `main` was before it), builds the test binaries of every package that has benchmarks on each side, and runs them in turns on the same machine: the base, then the change, then the change, then the base, ten rounds. Two runs on two runners differ by more than a change does; two runs in one job, taking turns, mostly do not.
- **What counts as slower.** The two files go to [benchstat](https://pkg.go.dev/golang.org/x/perf/cmd/benchstat) (its version is pinned in `tools/benchgate/measure.go`, so that its output does not change under the parser). It compares medians and says `~` for a difference whose p-value is above 0.01. A measurement is slower when it is not noise and its time, memory or allocations per operation are more than 10 % worse; one that starts from nothing (a path that did not allocate and now does) is slower too.
- **Hot and cold.** `tools/benchgate/hotpaths.txt` lists each benchmark as hot (a request, a scrape or a comparison goes through it) or cold (start-up, a document written once). Only hot paths are commented on; the cold ones are in the report. A test fails for a benchmark that is not listed, and for a listed one that has gone, so adding a benchmark means saying which it is.
- **A second look.** A hot path that looks slower is measured again with as many runs before it is believed. The numbers are then those of all the runs, and the report names what was not slower the second time.
- **What is kept.** The summary of the run has every measurement that differs and benchstat's own table. The artifact `benchmarks` has `base.txt` and `head.txt`, the raw output, so that `benchstat base.txt head.txt` can be run by hand (30 days for a pull request, 90 for `main`).
- **The comment.** One comment per pull request, written when a hot path got slower, rewritten by the next run, and corrected by a run that finds nothing, so that it does not go on warning. It is a comment and not a failing check, because a shared runner is noisy, and a slowdown that is worth what it buys is a decision. If it looks like noise, run the job again; if it is what the change is for, say so in the pull request.

### Why there are two workflows

*Benchmarks* runs the code of the pull request, so it can only read, uses no secret, and cannot comment on a pull request from a fork. *Benchmark comment* starts when it has finished, from the default branch, with the right to comment, and for that it never checks out, builds or runs anything that the pull request wrote. It takes `result.json` from the other run and reads it as the untrusted input it is: every row is checked, the text in it is cut down to what is safe to print, the rows are judged again with the rules and the list of hot paths of the default branch, and the pull request is found from the commit that was measured and not from anything in the file. `tools/ciconfig` fails if a workflow that follows another checks out its commit or branch, if one puts a branch name into a script, or if *Benchmarks* may write. A `workflow_run` workflow only runs from the default branch, so the comment appears once the file is on it.

### Measuring by hand

```sh
make bench-compare                          # the working tree against HEAD: did my change slow something down?
make bench-compare BASE=origin/main COUNT=10
```

It prints benchstat's tables and what got slower, and needs nothing but Go: benchstat is fetched at its pinned version the first time (`BENCHSTAT=/path/to/benchstat` uses one you have). `make bench-tools` runs the tests of the tool, and with `BENCHSTAT` set also a run on two small modules with the real `go` and the real benchstat. On a laptop with other work going on the numbers move; close what you can, and trust a result that is there on a second run.

## Documentation previews

A change to a page is judged by how the page looks, so a pull request that changes the documentation is shown the pages it changed, rendered by Surfmonkey itself. *Docs preview* does it when *Docs* has built the site of the pull request.

- **Which pages.** `tools/docspreview` takes the files that the pull request changes from the GitHub API and maps them to the pages of the built site: `docs/src/content/docs/guides/sessions.md` is `/guides/sessions/`, and the project files that the site mirrors (`CHANGELOG.md`, `ROADMAP.md` and the others) are their pages under `/project/`. A change to what every page is made of (components, styles, plugins, the configuration, the generators) shows the front page, a guide and a page of the API reference instead. At most ten pages are rendered, and the comment says how many more changed. A file that the built site has no page for is skipped.
- **What is rendered.** The site that the *Docs* run built for the pull request (its artifact `github-pages`, so nothing is built twice), served on loopback, and a real Surfmonkey server, built from the default branch, that may reach nothing but that. Each page is shown twice, whole: a desktop 1280 px wide in the light theme, and a phone 390 px wide in the dark one. The theme is chosen the way a reader chooses it, in the storage of the browser before the page runs, and a view waits for the diagrams of the page to be drawn. A page that is too tall for one image (over 16384 px) is shown from its top, 10000 px of it, and its size in the comment says `(top)`.
- **What is kept.** The artifact `docs-preview` (14 days) holds the screenshots, `index.html` (a gallery, with no script in it), `manifest.json` and the logs of the two servers, and the summary of the run lists the pages. The comment is one per pull request: written when a page changed, rewritten by the next commit, and corrected by a commit that changes no page, so that it does not go on showing what is no longer there.
- **Not a hosted preview.** The links of the site begin with `/`, so a copy of it works only at the root of a host; a repository has one Pages site, and it is the site of `main`; and a host to deploy to is a token for every pull request, including those from forks. The built site is the artifact `github-pages` of the *Docs* run (GitHub keeps it for a day): unpack it, serve the folder with any static server and click through it.

### Why there are two jobs

The site of a pull request is whatever the pull request builds, and a browser runs the scripts in it. So the job that opens it, *render*, can only read: its token cannot write, git has no credentials left in it, the server that it starts is held by `tools/docspreview/server.yaml` to `127.0.0.1` and `localhost` and still blocks the private networks, and the site comes out of the artifact through `docspreview unpack`, which writes files and folders and nothing else (it refuses links, names that go up, a file that is there twice and an archive over its limits). The job that may comment, *comment*, opens no browser and runs nothing that the pull request wrote. It takes `manifest.json` from the other job, and `docspreview comment` reads it as the untrusted input it is: the paths, the names and the sizes are checked, what the other job wrote about an error is not repeated, and the pull request is found from the commit and not from anything in the file. `tools/ciconfig` fails if the first job may write, keeps credentials or has the token while the browser runs, or if the second has a browser, downloads more than the manifest or runs a command of the first. As with the benchmark comment, a `workflow_run` workflow only runs from the default branch, so the preview appears once the file is on it.

### On your machine

```sh
make docs                              # build the site (docs/dist)
make docs-preview BASE=origin/main     # render the pages that your changes make different
```

It writes the same screenshots and gallery to `tools/docspreview/out` (`OUT=…` for another folder). It needs Python 3 and a Chromium (`SURFMONKEY_BROWSER_PATH`), and builds the server from the working tree. `make docs-preview-tools` runs the tests of the tool, which need neither; with `DOCSPREVIEW_SMOKE=1` and `SURFMONKEY_BROWSER_PATH` set it also renders a small fixture site with a real server, which is what the *Docs preview tests* workflow does on every change to the tool.
