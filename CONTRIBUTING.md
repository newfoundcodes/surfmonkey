# Contributing to Surfmonkey

Thanks for taking the time to contribute. This document explains how the project is organised, how to get a development environment running and what a good pull request looks like.

## Development environment

- Go 1.26 or newer (`go version`).
- A browser for the integration tests: `make build` / `make test-bundled` download the pinned Chrome for Testing build (about 100 MB, cached under your user cache directory) and embed it, so nothing has to be installed. `make test` and `make build-slim` use an installed Chromium/Chrome/Brave/Edge instead; set `SURFMONKEY_BROWSER_PATH` if it is not on `PATH`.
- Node.js 22 for the documentation site in `docs/`.
- Optional: [`golangci-lint`](https://golangci-lint.run), [`nfpm`](https://nfpm.goreleaser.com) for Linux packages, [`actionlint`](https://github.com/rhysd/actionlint) for the workflows, [`shellcheck`](https://www.shellcheck.net) for the scripts, [`markdownlint-cli2`](https://github.com/DavidAnson/markdownlint-cli2) for the Markdown, WiX 5 for the Windows installer. `make setup` installs the first three.

```sh
git clone https://github.com/newfoundcodes/surfmonkey.git
cd surfmonkey
make setup                              # the tools above, the git hooks and the documentation toolchain
make build && ./bin/surfmonkey doctor   # downloads and embeds the browser on first run
make test-bundled                       # whole suite against the embedded browser
```

`make help` lists every target. Builds without the `bundled` tag (plain `go build ./cmd/surfmonkey`) are "slim" and look for an installed browser; `surfmonkey browser info` tells you which kind of binary you have.

### Setup, git hooks and editors

`make setup` installs `golangci-lint`, `nfpm` and `actionlint` with `go install` (the latest of each: `make setup GOLANGCI_LINT_VERSION=v2.15.0` pins one), the git hooks below and the documentation toolchain (`npm ci` in `docs/`; `make setup WITH_DOCS=0` leaves out Node.js). Run it again to upgrade the tools. It needs Go and git, and Node.js 22 for the documentation. Two tools it cannot install for you, because neither comes from `go install`: `shellcheck` (`apt install shellcheck`, `brew install shellcheck`) and `markdownlint-cli2` (`npm install --global markdownlint-cli2`); the hooks say so when they skip what they would have checked.

The git hooks run what CI runs, on your machine, before CI has to say it:

| Hook | What it checks |
| --- | --- |
| `pre-commit` | the staged files: `gofmt`, `go vet` and `golangci-lint` for the packages of Go files, `shellcheck` for shell scripts, `actionlint` for workflows, `markdownlint` for Markdown, and git's own check for conflict markers and whitespace errors |
| `commit-msg` | the rules of [Commit messages](#commit-messages): one line, Conventional Commits, lower case, 100 characters at most, no trailing period |
| `pre-push` | the subjects of the commits that are about to leave, and, when they change Go code, `go.mod` or the generated documents, `make lint cli-docs-check schema-check openapi-check` |

A tool that is not installed is skipped with a note, and `git commit --no-verify` or `git push --no-verify` skips the hooks and leaves CI to say it. `scripts/hooks/install.sh --remove` takes them out. They run through the [pre-commit framework](https://pre-commit.com) when it is installed (`.pre-commit-config.yaml`) and as plain git hooks (`core.hooksPath`) when it is not; both call `scripts/hooks/hooks.sh`, and `make hooks-test` tests them. `SURFMONKEY_PREPUSH_TARGETS` names the make targets of the `pre-push` hook, and an empty value runs none.

The dev container is the other way to get all of this. In VS Code run *Dev Containers: Reopen in Container*, or start a codespace on GitHub. `.devcontainer/` gives it Go at the version of `go.mod`, Node.js 22, Debian's Chromium and `shellcheck`, sets `SLIM=1` so that `make build` and `make run` use that Chromium instead of downloading the pinned one, and runs `make setup` when the container is created. The ports of the server (9876) and of the documentation (4321) are forwarded.

`.vscode/` has the settings and the extensions that go with the project (the linters of `.golangci.yml` on save, `gofmt` and import ordering, `shellcheck`, `markdownlint`), launch configurations for `serve`, `mcp`, `doctor` and the tests of the open file, and tasks. Every task is a make target: *Run Build Task* is `make build-slim`, *Run Test Task* is `make test-short`, and *Run Task* lists the rest.

### Updating the embedded browser

`internal/bundled/browsers.lock.json` pins the Chrome for Testing version with per platform URLs and SHA-256 checksums, and the SHA-256 of the reproducible archive built from each download. `make bundle-lock` (or the *Embedded browser update* workflow, which runs weekly and opens one pull request that also carries the changelog line with the Chromium release notes and a test report) refreshes it to the current stable release and pins the archive hashes; `go run ./tools/bundle lock --version 158.0.8127.36` pins a specific version. `make bundle-reproduce` rebuilds every archive from scratch and compares it with the pins. A change to `tools/bundle`, to the zstd dependency or to the Go toolchain that alters the archive bytes fails `TestArchiveGolden` and `reproduce`; if that is intended, run `go run ./tools/bundle reproduce --update --accept` and commit the new hashes with the change. Never edit checksums by hand. The same workflow tries the Beta channel every week without pinning it and keeps a `chromium-beta` issue open while that build fails the tests.

### Dependency updates

Dependabot opens its pull requests on Mondays: one of patch updates and one of minor updates per ecosystem, and every major update on its own. `go-toolchain.yml` opens one every week that moves the `toolchain` line of `go.mod` to the newest release of the Go series (`go run ./tools/gotoolchain check` says where `go.mod` stands, and `bump` writes the line). Review them like any change. When you add a manifest (a `package.json`, a Dockerfile, a Terraform folder, a composite action), give it an entry in `.github/dependabot.yml`: `go test ./tools/ciconfig/` fails until you do. Patch updates can merge themselves once the repository opts in; the *Dependency updates* section of the Release process page says how.

## Workflow

1. Open an issue first for anything larger than a small fix so the design can be discussed. [ROADMAP.md](ROADMAP.md) lists known gaps with priorities if you are looking for something to work on; mention the entry in the issue.
2. Fork and create a branch from `main`.
3. Make focused commits (see below) with tests.
4. Run `make lint test` and, if endpoints or request/response types changed, `make openapi` and commit the regenerated `docs/public/openapi.json` and `openapi.yaml`.
5. Update `docs/` when behaviour, configuration or deployment changes, and add a line under *Unreleased* in `CHANGELOG.md`: it becomes part of the [release notes](docs/src/content/docs/project/release-process.md#the-release-notes).
6. Open a pull request. CI runs linting, unit and integration tests on Linux, macOS and Windows, the coverage floors of `tools/covergate` (`make cover` runs them; `make cover-ratchet` raises them after you add tests), mutation tests of the URL policy, the rate limiter, the quota counters and the query decoder when one of them changes (`make mutation-test`: a change to the code that no test notices fails the run, and the fix is the test), the curl examples of the documentation against a real server when a page changes (`make docs-verify-examples`), the accessibility (axe-core, both themes) and the Lighthouse budgets of the built documentation site (`make docs-a11y`, `make docs-lighthouse`), screenshots of the pages that a documentation change touches, on the pull request (`make docs-preview` makes them on your machine), fuzzing, CodeQL, vulnerability scanning, OpenAPI linting, package builds and the documentation build.

## Commit messages

Commits use a single line in [Conventional Commits](https://www.conventionalcommits.org) form, without a body:

```text
feat: add tap input endpoint
fix: honour timeout when waiting for navigation
docs: describe interception rules
test: cover har export
ci: run fuzz targets nightly
build: bump base image
chore: update dependencies
refactor: split page listener
perf: avoid allocation in glob matcher
lint: satisfy errcheck
```

Allowed types: `feat`, `fix`, `docs`, `style`, `refactor`, `perf`, `test`, `build`, `ci`, `chore`, `revert`, `lint`. Keep the subject under 100 characters, lower case, no trailing period. Do not add trailers such as `Co-authored-by`. The `commit-msg` hook ([Setup, git hooks and editors](#setup-git-hooks-and-editors)) checks these rules when you commit, the `commitlint` workflow checks every commit in a pull request, and `pr-title` checks the title.

The types decide the next version and the commit list of the release notes: a `feat` makes the next release a minor one, a `!` after the type marks a breaking change (`feat(api)!: remove the legacy endpoint`; a major version from 1.0.0, a minor one before it), and every other type is a patch. [Version numbers](docs/src/content/docs/project/release-process.md#version-numbers) has the table. Write the subject for someone reading the release page.

## Code guidelines

- Run `gofmt`; CI fails on unformatted code.
- Keep the public HTTP surface documented: every request and response type carries `json`, `doc`, `example` and (where useful) `enum`, `min`, `max`, `default` and `format` struct tags. The OpenAPI document is generated from them, and it describes every property: a field without a `doc` tag fails `go test ./internal/api` with the file and line where the field is declared, and so does an operation without a summary or a parameter, response or tag without a description.
- Errors returned to clients are `*browser.Error` or `api.Problem` values with a stable `code`; never leak raw Go errors into responses.
- Everything that talks to the browser goes through `Page.Do` so operations are serialised per page and bounded by a deadline.
- Add a reference entry (`/api/v1/reference/...`) when introducing a new enumeration that clients need to discover.
- Prefer table driven tests. Integration tests must call `requireBrowser(t)` so they skip cleanly when no browser is installed.
- New parsers or matchers should come with a fuzz target.
- A build is a function of the commit: nothing that `scripts/build.sh` or the Makefile stamps into a binary or reads while building may come from the clock, the folder or the machine (`scripts/source-date.sh` gives the date, `-trimpath` stays, no C). `make repro` builds HEAD twice in different folders and compares the hashes; the *Reproducible build* workflow does it on four kinds of runner for every change to the build and every week.
- The platforms that are built are listed once, in `scripts/platforms`. `scripts/build.sh` reads it, `make platforms` writes the matrices of the workflows from it, and the tests of `tools/ciconfig` hold what cannot be written to it, so a platform is added there and the tests say what else it needs ([the platforms](docs/src/content/docs/project/release-process.md#the-platforms)).
- Code that decides what is allowed or how much (the URL policy, the limits, the decoder of parameters) is tested at the edges: the length at which a limit starts, the number at which an address stops being one. Those are the tests that `make mutation-test` asks for.

### The Helm chart

`charts/surfmonkey` is the Helm chart. With `helm` installed, `make chart-lint` lints it with every values set and `make chart-test` renders it and checks the manifests (the pods against the Pod Security *restricted* profile, the schema, keys, autoscaling, the notes, the package; each rendered `config.yaml` is loaded by the server's own configuration loader); `HELM_BIN` selects a binary, and CI runs both under Helm 3 and Helm 4. `make chart-install-test` installs every `charts/surfmonkey/ci/*-values.yaml` into the cluster `kubectl` points at (build and load the images first, as the script's header shows). `values.schema.json` is generated from `tools/chartschema/values.schema.tmpl.json` and the configuration schema: edit the template and run `make chart-schema`, and run `make schema` after changing a configuration key. A new value in `values.yaml` has to be named in `docs/src/content/docs/deployment/helm.md`; a test checks it.

### Package manager manifests, repositories and the Nix flake

The Homebrew, Scoop, winget and AUR files under `packaging/` are templates: `@VERSION@`, `@RELEASE_DATE@` and `@SHA256_…@` are filled in from the signed `SHA256SUMS` of a release by `tools/pkgmanifests`. `make manifests-test` tests that tool and the script that pushes the result to a tap or a bucket, and renders the templates with made-up checksums and validates them against the Scoop and winget schemas (it needs `python3` with `jsonschema` and `pyyaml`, and network access to fetch the schemas). A new placeholder or asset goes into the table at the top of `tools/pkgmanifests/main.go`, and a template that names a release asset the build does not produce fails the tests.

`packaging/repos/` builds the signed APT and YUM repositories. `make repos-test` builds them from stand-in packages with throwaway keys and checks them with the real `apt`, `rpm` and `dnf` (including what they must refuse), the upload against a mock S3 server and the download and verification of a release's packages; it needs `nfpm`, `apt-utils`, `createrepo-c`, `rpm`, `gnupg`, `dnf`, `aws` and `moto_server` (`pip install awscli 'moto[server]'`). Without `dnf` or the upload tools those parts are skipped with a message; `REQUIRE_DNF=1` and `REQUIRE_S3=1` turn the skip into a failure, as in CI.

`flake.nix` and `packaging/nix/` package the slim binary for Nix. After changing `go.mod` or `go.sum`, run `packaging/nix/update-vendor-hash.sh` (needs `nix`) and commit the new `vendorHash`; the *Nix* workflow fails when it is stale.

## Adding an endpoint

1. Add request/response types to `internal/api` (or reuse `internal/browser/types.go`).
2. Implement the browser side in `internal/browser` as a `Page` method.
3. Register the route in the relevant `register*` function with an `openapi.Op` (summary, description, tags, request, responses, `Heavy` when it uses a browser slot). The routes of a page are registered next to their handlers, in `handlers_pages_<domain>.go` (navigation, capture, dom, input, emulation, network, storage, console, downloads, scripting, diagnostics).
4. If it makes sense as an automation step, add it to the `actions_<domain>.go` file of its domain (`internal/api/actions.go` holds the model and the runner).
5. Write tests, run `make openapi`, and document it in `docs/`.

## Documentation

The site lives in `docs/` (Astro + Starlight). `make docs-dev` starts a live server, `make docs` builds it. API reference pages are generated from `docs/public/openapi.json` during the build. Mermaid code blocks render on the client.

The `curl` blocks of the pages that are written by hand are run against a real server by `make docs-verify-examples`, in the order of the page, so write them to work when pasted: send JSON with `-H 'Content-Type: application/json'`, set a variable such as `P` in the block that first uses it, and use only fields that the endpoint has. An example that cannot run on the fixture site (the elements of your own page, an id that only you have, a site on the internet) goes in `docs/scripts/verify-examples.json` with the reason, and only for the status that it gets.

Every page of the built site is held to axe-core in the dark and in the light theme, and eight of them to Lighthouse budgets, by `make docs-a11y` and `make docs-lighthouse` (after `make docs`; both need a Chrome). Text has to be 4.5:1 against its background in both themes, so take its colour from the tokens of `docs/src/styles/theme.css` (`--sm-text-*`, and `--sm-success-text` and its kin for text on a tint) and not from a colour of your own; a control, a checkbox and a table header need a name; and what scrolls sideways has to be reachable with the keyboard (the site does that for tables). What cannot be fixed goes in `tools/sitecheck/a11y.json` with the reason, and a page that has to get heavier changes its budget in `tools/sitecheck/lighthouserc.cjs` in the commit that makes it so.

Every page has a social card, the image that a link to it shows where it is shared: the section, the title and the description of the page, drawn by Surfmonkey itself from `docs/scripts/og-card.html` while the site is built (`docs/scripts/og-images.mjs`). `make docs` draws them with a server built from your checkout and `make docs-og` draws them alone; both need a Chrome, and a build without a server goes on and says that the pages show the one image of the site, `og.png`. The build that is published fails when a card cannot be drawn (`DOCS_OG_REQUIRE=1`), and `node scripts/og-images.mjs --check dist --strict` holds the built site to its cards. The name of a card holds a digest of everything on it, so a page whose title changes gets a card at a new address, which is what makes the platforms that keep a card for a long time fetch it again. Keep titles under a hundred characters and give every page a description: they are what a card says.

The site keeps the documentation of each stable release next to the development documentation: `/v1/`, `/v2/`, … built from the tags, `/latest/` going to the newest, and a *Version* list in the header once there is a release. `tools/docsversions` chooses the releases and puts the site together, `docs/scripts/build-snapshot.sh` builds a release from its tag with the `make docs` that the tag has, `docs/src/versions/` is the list, and `.github/workflows/docs.yml` runs them in that order. A change to any of them is tested with `go test ./tools/docsversions/ ./tools/ciconfig/` and `npm test` in `docs/`, and `docs/scripts/site-smoke.sh` uses the list in a browser on a site that is put together with a pretend release; [Versions of the documentation](docs/src/content/docs/project/versions.md) says what a reader sees and what each part does. Code that builds the pages must not assume that the site is at the root of its domain or that a page is the only version of itself: write links through `withBase()` and in content as root-relative paths, and do not link `/latest/` from a page (a release would turn it into `/v1/latest/`; use its full address).

The whole documentation is also one PDF, the handbook, which `docs/scripts/handbook.mjs` makes from the pages that the build wrote and Surfmonkey prints with its own `/pdf`: the pages in the order of the sidebar behind a cover and a table of contents, some 600 sheets without the generated endpoint reference. `make docs` prints it (it needs a Chrome; without one the build says that the handbook is left out) and `make docs-handbook` prints it again from the site that is built. The build that is published fails when it cannot be printed (`DOCS_HANDBOOK_REQUIRE=1`) and when a diagram of any page cannot be drawn, so look at the diagrams of a page you change, and `node scripts/handbook.mjs --check` holds the file to what the build promises. Paper has its own stylesheet, `docs/src/styles/print.css`, with a copy of the light palette: a light token of `theme.css` is changed in both, and `npm test` says when they differ. A change to how a page looks should also be looked at with `Ctrl+P`; [Using this site](docs/src/content/docs/project/using-the-documentation.md#printing-and-the-handbook) says what paper gets.

The site has "Was this page helpful?" buttons and statistics of what is searched for, which send to a collector of the project's own (`tools/docsfeedback`, a Go program with SQLite) and only when the site is built for one: `DOCS_FEEDBACK_URL` is the address, and without it nothing is rendered or sent. What they send and keep is written down on the [privacy page](docs/src/content/docs/project/privacy.md), and a change to what the page sends or the collector keeps changes that page in the same commit. The collector keeps no address, cookie or time of day, drops a search or a comment that looks like a key or an address of e-mail, and keeps nothing from a browser that sends Do Not Track or Global Privacy Control; keep it that way, and run `go test ./tools/docsfeedback/` and `npm test` in `docs/` after a change to either side.

The site is translated into Spanish, a page at a time, and a page that is not translated yet is shown in English under `/es/`. A change to an English page that has a translation makes it stale, which is a warning and not a failure: [Translating the documentation](docs/src/content/docs/project/translating.md) says how a page is brought up to date and how a language is added.

A decision that is expensive to reverse, or that the code alone does not explain, gets a record in `docs/adr/`: copy `docs/adr/template.md`, and [docs/adr/README.md](docs/adr/README.md) says how it is written, numbered and replaced. The site shows the records in the Concepts section, and `node scripts/adr.mjs --check` in `docs/` holds them to their format and their links.

A term that readers meet on several pages belongs in the [glossary](docs/src/content/docs/reference/glossary.md), one paragraph in the form `**Term** — what it means.`: the site links the first use of it on every page. A word that is too common to link, such as page or session, ends its entry with `<!-- not linked: an everyday word -->` and is defined without being linked. The highlights of a release go in a `### Highlights` list at the top of its section of `CHANGELOG.md`, and the *What's new* page is made from them ([how they are written](docs/src/content/docs/project/release-process.md#highlights)).

## Reporting bugs

Use the bug report template and include `surfmonkey version`, the request that fails, the `application/problem+json` response and relevant log lines (`logging.level=debug` is verbose but helpful). Security issues are handled privately, see [SECURITY.md](SECURITY.md).

## License

By contributing you agree that your contributions are licensed under the [GNU Affero General Public License, version 3](LICENSE).
