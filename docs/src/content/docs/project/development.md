---
title: Development
description: Repository layout, build and test targets, how the integration tests use a real browser, fuzzing, benchmarks, linting and regenerating the OpenAPI document and these docs.
sidebar:
  order: 2
keywords: [development, build, tests, fuzzing, make targets, repository layout]
---

## Layout

```text
cmd/surfmonkey/         CLI entry point and Windows service wrapper
internal/api/           HTTP server, middleware, handlers, step language, SSE, jobs wiring
internal/browser/       browser engine (pool, sessions, pages, navigation, capture, input, emulation, interception)
internal/browser/js/    JavaScript helpers embedded into the binary
internal/openapi/       OpenAPI builder and schema generator
internal/config/        configuration model, loading, validation
internal/urlpolicy/     SSRF protection
internal/jobs/          job queue, scheduling, signed webhooks, result stores
internal/fairqueue/     per-client fair queuing of browser slots
internal/metrics/       Prometheus registry
internal/imagediff/     pixel comparison
internal/pdfx/          PDF metadata, merging and inspection
internal/htmltemplate/  server-side HTML templating
internal/ratelimit/     token buckets, in-process or Redis-backed
internal/devices/       device and network presets
internal/version/       build information
packaging/              nfpm (deb/rpm), systemd, WiX (msi), macOS pkg, Homebrew, Docker assets
tools/                  generators and their checks: API client collections, the element picker, package manifests, browser bundles, chart schema; devenv, the tests of the files below
examples/               the cookbook: twenty shell recipes, the fixture site they work on and the script that tests them
scripts/                cross compilation, the git hooks (scripts/hooks), the scripts that workflows and make targets run
.devcontainer/         the dev container: Dockerfile and devcontainer.json
.vscode/               shared editor files: tasks, launch configurations, settings, recommended extensions
docs/                   this site (Astro + Starlight)
.github/workflows/      CI, builds, releases, fuzzing, security, docs
```

## Prerequisites

Go 1.26+, a Chromium based browser for integration tests, Node.js 22 for the docs, optionally `golangci-lint`, `nfpm`, `actionlint`, `shellcheck`, WiX 5 and Docker. `make setup` installs the Go tools, the git hooks and the documentation toolchain ([below](#developer-environment)); the dev container has all of it.

## Make targets

```sh
make setup            # golangci-lint, nfpm and actionlint, the git hooks, the documentation toolchain (WITH_DOCS=0 skips Node.js)
make build            # bin/surfmonkey with version info from git
make run              # debug server that allows localhost URLs
make test             # go test -race ./... (integration tests skip without a browser)
make test-short       # unit tests only (-short)
make cover            # coverage report (coverage.html), held to the floors of tools/covergate/floors.json (needs a browser for the full numbers)
make cover-gate       # hold an existing coverage.txt to the floors
make cover-ratchet    # raise the floors to what coverage.txt reached
make contract-test    # the OpenAPI document against a real server: Schemathesis, probes and the reachability of every status (PROFILE=nightly for the long run)
make visual-test      # the screenshots and printed documents of fixed pages against the goldens of the browser's major version (TAGS=bundled: the embedded browser)
make visual-update    # write the goldens of the browser in use, with how far each is from the version before
make loadtest         # k6 against a default install with a real browser: the baseline of the Performance tuning page (PROFILE=smoke only shows that it runs)
make loadtest-tools   # test the report script of the load test (no server, no k6)
make fuzz FUZZTIME=1m # every Fuzz* target
make bench            # benchmarks
make soak             # hours of mixed traffic with leak detection (-tags soak, SURFMONKEY_SOAK_DURATION)
make chaos            # fault injection: browser kills, hanging upstreams, Redis outages (-tags chaos)
make lint             # gofmt, go vet, golangci-lint
make vuln             # govulncheck
make openapi          # regenerate docs/public/openapi.{json,yaml} and reference.json
make openapi-check    # fail when the committed documents are stale
make collections      # dist/collections: Postman, Insomnia and Bruno collections made from the OpenAPI document
make collections-test # test the exporter, then check the collections with Postman's schema, Bruno's parser, newman and bru
make picker           # dist/picker: the bookmarklet and the Chrome and Firefox extensions, as files and as folders to load unpacked
make picker-test      # test the element picker in a browser, the extension loaded into Chrome for Testing, and the commands it writes against the CLI
make examples-test    # run every recipe of the cookbook against a real server and check what each one produced
make playground-test  # test the "Try it" panels: the unit tests, then the built site in a browser against a real server
make action-test      # test the GitHub Action: its unit tests, its steps end to end against a mock release, the script that publishes it
make mcp-test         # drive surfmonkey mcp with the official MCP Python SDK: both protocol families and --url, against a real browser
make hooks-test       # test the git hooks in repositories on disk: as git hooks and under the pre-commit framework
make cross            # dist/ binaries for linux, darwin, windows × amd64, arm64
make deb rpm          # Linux packages via nfpm
make docker           # container image
make docs             # build the documentation site
make docs-dev         # documentation with live reload
```

## Developer environment

`make setup` prepares a checkout, and each of its parts runs alone. `make setup-tools` runs `go install` for `golangci-lint`, `nfpm` and `actionlint` into `GOBIN` (the latest of each, or the version in `GOLANGCI_LINT_VERSION`, `NFPM_VERSION` and `ACTIONLINT_VERSION`) and says so when `GOBIN` is not on the `PATH`, `make setup-hooks` installs the git hooks, and `make setup-docs` runs `npm ci` in `docs/` after checking that Node.js is 22 or newer, with a message that names the problem when it is not. `make setup WITH_DOCS=0` leaves the last one out. Running it again upgrades the tools.

### Git hooks

`scripts/hooks/hooks.sh` is the only implementation, with three entry points: `pre-commit` (what is staged: `gofmt`, `go vet` and `golangci-lint` on the packages of the Go files, `shellcheck`, `actionlint`, `markdownlint-cli2`, and git's own whitespace and conflict-marker check), `commit-msg FILE` (one line, Conventional Commits, the types and the limits of the *Commit messages* workflow) and `pre-push` (the subjects of the commits that are about to leave, no `fixup!` among them, and then `make lint cli-docs-check schema-check openapi-check` when the push changes Go code, `go.mod` or `docs/public/`). A tool that is missing is skipped with a note, never failed on.

There are two ways in, and `scripts/hooks/install.sh` picks one: the files `pre-commit`, `commit-msg` and `pre-push` next to the script are three-line git hooks, used by pointing `core.hooksPath` at the folder, and `.pre-commit-config.yaml` runs the same entry points as local hooks of the [pre-commit framework](https://pre-commit.com), which the installer uses when it finds it (`SURFMONKEY_HOOKS_WITH=git` or `pre-commit` chooses instead). A `core.hooksPath` that somebody else set is left alone, and `install.sh --remove` takes both out. The framework hands a pre-push hook the names of the branches and nothing else on a first push, so `pre_push` reads the commits from the branch itself in that case.

The scripts are written for the bash of macOS, 3.2: no `mapfile`, no associative arrays, and an empty array is never expanded under `set -u` without a guard. `scripts/hooks/test.sh` (`make hooks-test`) runs the hooks in repositories it makes on disk: the subjects that are accepted and refused; the checks of the pre-commit hook on staged files (a file that is not formatted, one that `go vet` refuses, a conflict marker, a shell script that `shellcheck` refuses, and a tool that is missing); the pre-push hook for a push of good commits, of a bad subject, of a fixup, of Go code (`make lint` runs) and of documentation only (it does not), of a failing target, of a new branch and of a deleted one; the installer, twice, both ways, and a `core.hooksPath` that is not ours; and, when `pre-commit` is installed, the framework with a first push, the commits of a later one and the subject check. `tools/devenv` checks that the subject pattern of the hook is the one in `.github/workflows/commitlint.yml`.

### The dev container

`.devcontainer/Dockerfile` starts from `mcr.microsoft.com/devcontainers/go` at the Go version of `go.mod` (`GO_VARIANT`, on Debian trixie) and adds Debian's Chromium, two font packages, `make`, `shellcheck`, `zip` and Python 3. `devcontainer.json` adds the Node.js feature at the version the workflows use, sets `SLIM=1` (so `make build` and `make run` use the Chromium of the image and download nothing) and `SURFMONKEY_BROWSER_NO_SANDBOX`, forwards the ports of the server and of the documentation, installs the extensions of `.vscode/extensions.json`, and runs `make setup` once the container exists. When `go.mod` moves to a new Go version, `GO_VARIANT` moves with it: a test fails until it does.

Nothing in `go test` can build a container, so the *Developer environment* workflow does: it builds the image with `devcontainers/ci`, creates the container (which runs `make setup`, so the install of the tools and of the documentation toolchain is tested on every run), and in it prints the versions, builds, runs `surfmonkey doctor` against Debian's Chromium, runs `make lint`, `make test-short` and `make hooks-test`. It runs weekly as well, because an image, a Chromium and tools installed at their latest change without a commit here.

### Editor files

`.vscode/` is the only part of an editor's folder that is committed (`.gitignore` ignores the rest of it): `tasks.json`, `launch.json`, `settings.json` and `extensions.json`. Every task runs a make target, so the editor and the terminal do the same thing and a task cannot drift from `CONTRIBUTING.md`; the default build task is `make build-slim` and the default test task `make test-short`. The settings run `golangci-lint` on save with `--fast-only`, because the slow linters freeze an editor, and `make lint` and the pre-push hook run all of them.

`tools/devenv` holds the tests of this section, in `go test ./...`: that the files are JSON with comments; that every task, and every `make` in a workflow, names a target the Makefile has; that the launch configurations start a command that exists; that the dev container and `.vscode/extensions.json` list the same extensions, the container's Go is the one of `go.mod`, its Node.js is the one of the workflows, the server's port is forwarded and the `SURFMONKEY_*` variables it sets are settings that exist; that `.pre-commit-config.yaml`, the git hooks and `hooks.sh` agree and are executable; and that the hook and the *Commit messages* workflow share one pattern. What it cannot see, a real container and a real macOS, is what the workflow runs, and the hooks job of that workflow puts the 3.2 bash of the macOS runner first on the `PATH` so that it is the one the hooks run in. Git for Windows is not tested: the hooks are expected to work in its bash, and a contributor on Windows can use the dev container or WSL.

## Tests

- **Unit tests** cover configuration, the OpenAPI generator, URL policy, rate limiting, quotas, the circuit breaker, the resource guards, the proxy (against fake nodes), the job queue (memory, SQLite and, against an embedded [miniredis](https://github.com/alicebob/miniredis), the Redis store and the Redis Streams cluster), metrics, image diffing, query decoding, problem mapping and step parsing. They run everywhere.
- **Integration tests** (`internal/browser`, `internal/api`) launch a real browser against a local HTTP test server. With `-tags bundled` (`make test-bundled`) they use the embedded browser — this is what CI runs on Linux, macOS and Windows; without the tag they use an installed browser (`SURFMONKEY_BROWSER_PATH` points them at a specific one) and skip automatically when none is found or `SURFMONKEY_SKIP_BROWSER_TESTS=1` is set. They pass with `-race`. `internal/bundled` has its own tests for verified unpacking, concurrency, corrupt archives and path traversal, plus `TestEmbeddedArchive` (tag `bundled`) that unpacks and starts the real archive.
- **Fuzz targets** (`Fuzz*` functions) exercise the configuration parsers (`browser.hostRules` among them), URL policy, query decoder, step parser, glob matcher, image header parser, YAML rendering, the HAR builder, the import of cookie files and header values, the device lookup and the rendering of templates, and more. `make fuzz` runs each for `FUZZTIME`; CI runs them on pull requests briefly and nightly for longer, and finds every target under `internal/` by itself, so a new one needs no entry anywhere. An input that found a defect stays in `testdata/fuzz` next to the test and runs with every `go test`. The converter that mirrors the documentation as Markdown (`docs/src/markdown-mirror.mjs`) has its own tests, run by `npm test` in `docs`, which hold it to a time that grows in step with the length of a page.
- **Property tests of the URL policy** (`internal/urlpolicy/property_test.go`, `dial_test.go`) state what the policy holds for every spelling of a host and every answer of a resolver, and check it on a few thousand generated cases per run (the generator is seeded, so a failure replays): every written form of an IPv4 address (decimal, hex, octal, short, fullwidth) is judged as the address that the browser would connect to, a name in Unicode is judged as its Punycode, an address in IPv6 that carries an IPv4 address is judged by that one, a resolver that answers with a private address after the check (DNS rebinding) is refused when the connection is opened, and every hop of a redirect chain is judged on its own. `internal/browser/hostparse_test.go` asks the URL parser of a real browser how it reads a corpus of hosts in the same spellings and holds the policy to the answer, host by host.
- **Benchmarks** exist for hot paths (schema generation, URL checks, metrics, glob matching, query decoding, image comparison).
- **Soak and chaos suites** (`internal/api/soak_test.go`, `chaos_test.go`, behind the `soak` and `chaos` build tags; `internal/soak` holds the traffic mix and the samplers). `make soak` drives a real server with screenshots, PDFs, content extraction, sessions with page work, jobs and batches for `SURFMONKEY_SOAK_DURATION` (default 10 min) and fails when goroutines, file descriptors, browser processes, heap or resident memory grow past the thresholds between a baseline taken after warm-up and a final sample taken at rest, or when more than 2 % of requests fail. `make chaos` kills browser processes mid-request, points the browser at hanging and connection-resetting upstreams, takes the Redis behind a shared job queue away and brings it back, and runs a randomised mix of those faults under traffic for `SURFMONKEY_CHAOS_DURATION`; it checks that requests fail fast with the right status, that the server recovers on its own and that nothing leaks. A six-second smoke run of the soak harness (`TestSoakSmoke`) is part of the regular suite.
- **The load test** (`tools/loadtest`, `make loadtest`). [k6](https://k6.io) drives a default install of the server, with a real browser and a fixture site on the same machine, through a health check, screenshots, PDFs, page content, a session flow and a mix of them, and `report.py` turns what k6 measured into the table of [Reference numbers](/operations/performance-tuning/#reference-numbers) with the machine it ran on. `make loadtest PROFILE=smoke` runs five seconds per scenario to show that the harness works, and a pull request that touches it runs that. The *Load test* workflow runs the baseline when a version tag is pushed, keeps the files it measured from as an artifact for 90 days and opens a pull request that adds the table of the release to the page (`report.py --update-docs` replaces the table of a release that is already there, drops the numbers of an unreleased build when a release comes, and keeps the last six releases). `make loadtest-tools` tests the script that makes the report; it needs neither k6 nor a server. A baseline compares one release with the next on the same kind of machine: a GitHub runner is shared, and its numbers move more than those of a machine of your own.

- **The full suite on Windows and macOS** (`.github/workflows/os-suite.yml`). `ci.yml` runs the suite on all three systems on every push but skips the browser tests on Windows. This workflow runs every package and every test with no filter on macOS and on Windows, against the browser embedded in the binary (`-tags bundled`) and, on Windows, against an installed Chrome as well. It starts for a change to the browser, the embedded browser, native logging, the upgrade, the configuration or the commands, every night, on the weekly browser update and on request, and the job summary lists what failed. A Windows failure does not fail the workflow until the repository variable `WINDOWS_SUITE_REQUIRED` is `true`, because the suite was written on Linux (it vets clean for both systems with `GOOS=windows go vet ./...` and `GOOS=darwin go vet ./...`, and a green run on a Windows runner is what proves the rest): set the variable once a run is green. Text is checked out with LF on every system (`.gitattributes`), since the goldens are compared byte for byte, and a test of a permission bit or an executable bit skips that check on Windows, which has none.

### The contract test

`make contract-test` holds the OpenAPI document to a real server with a real browser. It needs [Schemathesis](https://schemathesis.readthedocs.io) (`pip install schemathesis==4.34.2`) and a Chromium. Nothing leaves the machine: the server runs with `tools/contract/server.yaml`, its browser has no proxy, and the host names the run uses (`example.com`, `example.org` and what is under them) are mapped to the fixture site of the cookbook (`examples/fixture/server.py --tls`), with `down.example.com` and what is under it pointing at a port where nothing listens. The run checks two things.

- **Every response matches what the document says about it.** Schemathesis writes requests from the document in four phases (the examples, a stateful walk that uses what one response returns in the next request, fuzzing, and on the nightly run coverage of each constraint) and fails a response whose status, content type, headers or body the document does not declare, a server error, an operation that ignores authentication, and a deleted resource that is still there. The probes hold the bodies that they get to the schema of the answer in the same way (they use the validator that comes with Schemathesis, so the interpreter that runs them has to import `jsonschema_rs`: set `CONTRACT_PYTHON` to the one that has it).
- **Every status the document lists can happen.** Schemathesis cannot make most of the answers that an operation documents, so `tools/contract/probe.py` makes each of them happen on every operation that documents it: a missing key and a key with too narrow a scope (`auth`), a missing session or page and an input the server refuses (`missing`, `input`), a page that cannot be reached or that takes too long (`upstream`), a page that closed on its own or a popup that calls `window.close()` (`closed`), a browser that died (`unhealthy`), scripts that fail (`script`), a repeated or reused `Idempotency-Key` (`idempotency`), the answers of a healthy page that Schemathesis does not get to (`happy`), one working request for each operation that has to be asked something real before it answers 200, such as an element on a form, a request in the log, a popup, a job that has run or a key by its name (`sweep`), the streams (`stream`) and the admin operations that change the server for everything after them (`admin`). It runs against the main server and against variants of it: a body limit of 1 KiB (`body-limit`), a one-request rate limit (`rate-limit`), a single browser slot (`slots`), a request timeout of one second with a page that a script keeps busy (`busy`), and a server without the circuit breaker and without persistence (`switched-off`). `tools/contract/reachability.py` then compares what the document lists with everything the run saw.

A status that the document lists and the run never sent fails the run unless `tools/contract/exceptions.json` says why it cannot be sent, and a status that the run saw and the document does not list fails it too. An entry of the file that covers nothing any more fails the run (so does an operation in the list of an entry that has been reached since), which is how the file can only get shorter. It is also the list of what is known and not yet shown by a run: the 500 of the handlers that nothing is meant to provoke, answers that need what the run does not have (a result store in S3, a WebSocket on the fixture site, a browser without screen recording), answers that a Go test covers instead, and the places where the server does not do what the document says. The last ones are defects: operations that wait for a busy page without a budget of their own and never send the 504 that the document lists for them, optional query parameters that are read leniently where the document lists a 400, and the history operations that answer 200 with the error page of the browser where a failed load is a 502. Fix the handler, run `make openapi` and take the entry out.

Pull requests replay a fixed seed (`CONTRACT_SEED=1`), so the same requests run every time. What the examples and the probes send counts towards the statuses reached. The stateful and fuzzing phases run for a time, so how much they get done depends on the machine: what they see is held to the document but does not count, and a status that only they ever reached is in `exceptions.json` like any other that no probe sends. The nightly run draws a new seed, prints it, and adds a longer stateful and fuzzing phase and the coverage phase, which are held to the document in the same way, so a night cannot fail because its seed was less lucky than the one of the pull requests. Replay a failed night with `CONTRACT_SEED=<seed> make contract-test PROFILE=nightly`. The scripts have their own tests (`make contract-test-tools`), which need no server. A failure usually means the document or the handler is wrong, not the test: fix it in `internal/openapi` (the generator documents the standard error statuses for every operation, and an operation that loads a URL says so with `Upstream`) or in the handler, then run `make openapi`.

### The coverage gate

A percentage for the whole module hides where the tests stopped, and it moves when someone with a browser runs the suite and someone without one does. `tools/covergate` reads the profile that `go test -coverprofile` writes and holds it to `tools/covergate/floors.json`: a floor for every package with 50 statements or more, a floor for each of the two groups, and one for everything together. The test job of CI runs it on every push and pull request after the suite (with the stable Chrome and the race detector), writes the table into the job summary, and fails when anything is below its floor.

The groups are the reason the file lists packages. `internal/api` and `internal/browser` are the packages whose tests need Chromium, and are the *browser* group; with no browser they reach 31 % and 8 % instead of 70 % and 62 %. Every other package is *core* and measures the same with or without one. The two groups are uploaded to Codecov separately, with the flags `core` and `browser` (`codecov.yml` sets the statuses and the comment of a pull request), so a drop in one is not hidden by the other, and a Codecov outage cannot hide a drop from the gate, which does not depend on it. `internal/soak`, the traffic mix of the soak test, is not measured.

A floor is the coverage that was reached less a margin, so that a small change does not trip it: the first floors leave two points, because they were measured on one machine. `make cover` runs the suite and the gate; `make cover-gate` holds a `coverage.txt` that you already have to the floors (without a browser the browser group fails, which is the point). When a change adds tests, `make cover-ratchet` raises every floor to what the profile reached less one point and never lowers one: commit `floors.json` with the tests that earned it. A change that really removes tested code lowers a floor by hand, and says why in the pull request. A floor for a package that is not in the profile fails the gate, because the package was renamed or its tests did not run.

### The visual tests

`make visual-test` holds what Surfmonkey makes of fixed pages to goldens kept in the repository: the pixels of twelve screenshots (the viewport, the full page, an element at twice the scale, a clip with padding, masked and highlighted elements, print media, JPEG and WebP, `omitBackground`, and the light and dark colour schemes) and the text and the breaks of six printed documents (A4 and Letter, landscape with a scale and a page range, a header and a footer, a page that is printed with `emulateMedia: print`, forced and avoided page breaks, and a tagged document with an outline and metadata). A browser update changes this output without anyone touching Surfmonkey, and so can a change to the capture code. The pages are in `internal/browser/testdata/visual/site`, and the tests are `TestVisualScreenshots` and `TestVisualDocuments` in `internal/browser`.

The pages draw only from the files beside them, so every machine gets the same picture: the fonts are subsets of DejaVu (their license is in the folder), nothing is animated, nothing comes from the network and no date or random value is drawn. A screenshot is compared with its golden pixel by pixel with a tolerance (`golden.Default`: a channel may be 12 levels off in 0.15 % of the pixels, which is the rounding of antialiasing, and `golden.Lossy` for JPEG and WebP). A printed document is read from the PDF itself, with the text of every page, the place where each line starts in whole points, the size of the pages and the structure the options asked for (tagged, outline, title, author), and compared as text. The header and the footer are drawn by the browser with the fonts of the system, word by word, so for those the test holds each page to what the template says and leaves their positions out of the golden. A failure writes what the browser made, and for a screenshot a picture of the difference (the golden faded, the pixels that differ in red), to `internal/browser/testdata/visual/_out`, and the output of the test names the files.

The goldens of a browser are in the directory of its major version, `chrome-158` for 158.0.8127.36: a new patch of a version is held to the goldens of that version, and a new major version needs a set of its own. A browser that has no set is skipped, so a machine with another Chrome installed runs everything else; `SURFMONKEY_VISUAL=require` fails instead, and `SURFMONKEY_VISUAL=update` (`make visual-update`) writes the set and says how far each golden is from the one of the version before it. The goldens are for Linux, because the fonts and the smoothing of edges are the system's elsewhere, and the tests skip on macOS and Windows. They are made with the embedded browser of the pinned version (`make visual-update TAGS=bundled`), the one that CI runs: the *Embedded browser* job of CI runs the tests in `require` mode on Linux, so a pin that moves to a major version without goldens fails there. The weekly *Embedded browser update* runs them in `SURFMONKEY_VISUAL=auto` mode, which holds a patch to the goldens that exist and writes the set for a new major version into the pull request, with the drift of each golden in its description (the Beta preview puts the same table in the run's summary) and the pictures of a failed comparison as an artifact. Look at the pictures of a new set before you merge it: the table says which of them moved and by how much.

`internal/golden` holds the comparison (`Compare`, `DiffImage`, the tolerances), the reader of the text of a PDF (`PDFText`, which follows the text operators of the pages and the forms they draw, through the matrices that place them and the ToUnicode map and the widths of the fonts, and is meant for what a browser prints and not for every PDF) and the store of the goldens. Its tests need no browser.

```sh
go test ./internal/urlpolicy/ -run TestPolicy -v
go test ./internal/api/ -run TestAPISessions -count=1 -v
go test ./internal/browser/ -run '^$' -fuzz FuzzGlobMatch -fuzztime 30s
```

## Conventions

- `gofmt`; `golangci-lint` configuration in `.golangci.yml`.
- Every type that appears in the API carries `json`, `doc` and usually `example`/`enum` tags — the OpenAPI document depends on them.
- Browser work goes through `Page.Do`; errors are `*browser.Error` with a code.
- One-line conventional commits: `feat:`, `fix:`, `docs:`, `test:`, `ci:`, `build:`, `chore:`, `refactor:`, `perf:`, `lint:`.

## Adding an endpoint

1. Define request/response types (`internal/api` or `internal/browser/types.go`).
2. Implement the page method in `internal/browser`.
3. Register the route with an `openapi.Op` in the matching `register*` function; set `Heavy: true` if it uses the browser.
4. Add it as an automation step if it makes sense (`internal/api/actions.go`).
5. Tests, `make openapi`, docs.

## Documentation site

```sh
cd docs
npm ci
npm run dev        # http://localhost:4321 with live reload (runs the generator first)
npm run build      # dist/
npm run check      # astro check
npm test           # unit tests of the generators and of the playground's logic
```

The generator (`docs/scripts/generate-api-reference.mjs`) turns `public/openapi.json` and `public/reference.json` into the endpoint reference, the catalogue pages and the project pages; `make openapi` refreshes those inputs from the Go code. Generated pages are gitignored. So are the downloads that the [collections page](/api/collections/) links to, `docs/public/collections/`: run `make collections-docs` before `npm run build` (the *Docs* workflow and `make docs` do).

### API client collections

`tools/apicollections` reads `docs/public/openapi.json` with its keys in document order and writes the Postman collection and environment, the Insomnia export and the Bruno collection. Nothing in the collections is edited by hand, and nothing generated is committed. The tests (`go test ./tools/apicollections`) pin the three formats for a small document in `testdata/golden` (`-update` rewrites it), read the real document and check that every operation becomes a request in each format with the right credentials, that every identifier a request stores for the next one exists in the response schema, and that two runs give the same bytes. `make collections-test` adds the checks that need other tools: the collection against [Postman's schema](https://schema.postman.com/json/collection/v2.1.0/collection.json), every Bruno file with Bruno's own parser, and `ci/smoke.sh`, which starts the server and a local page and sends *Create a session* and the requests after it with newman and bru. The *Collections* workflow runs the same. The Insomnia export is imported by Insomnia and Inso rather than checked in CI: after a change to it, run `inso run collection` over a few requests by hand (the identifiers come from `--env-var`, because Inso does not chain).

### The cookbook

`examples/` holds twenty recipes, each a shell script with a header (`title`, `group`, `summary`, `endpoints` and the prose that explains it), and `examples/fixture/server.py`, the small site they work on by default: a shop, a login, a feed that loads as you scroll, a form, a page that draws itself, a page full of trackers. `examples/smoke.sh` starts the fixture and a server, runs every recipe in its own output directory and checks the files (their type and size, the fields of the JSON) and the exit status of the recipes that are meant to fail a build; a recipe without a `check_<name>` function in it, or without a row in `examples/README.md`, fails the run. `make examples-test` does that with a fresh build, and the *Examples* workflow runs it with Chrome from `setup-chrome`.

The docs turn the same files into the Cookbook section: `docs/scripts/generate-cookbook.mjs` writes a page per recipe (the header's prose, the endpoints linked to the reference, the script) and makes the index from `examples/README.md`, and the sidebar reads the same headers, so adding a recipe adds its page. A header with an endpoint that is not in `openapi.json`, or a README that does not list a recipe, fails `npm run generate`.

Content lives in `docs/src/content/docs/` as Markdown (Mermaid fences are rendered on the client); design in `docs/src/styles/theme.css` and the component overrides under `docs/src/components/` — see [Documentation design](/project/documentation-design/) for where every token comes from.

### The playground

Each operation of the endpoint reference ends its description with an empty `<div class="sm-tryit">` that `generate-api-reference.mjs` writes (the WebSocket of a session has none: a request from a page cannot switch protocols). `src/playground/mount.js` turns it into the **Try it** button of the [playground](/guides/playground/) on the pages that have one, and fetches `public/playground.json` only when somebody opens a panel; the Markdown mirrors leave the placeholder out. `npm run generate` writes that file with `scripts/generate-playground.mjs` from `openapi.json` and `reference.json`: for every operation its parameters, a body to start from, the ids its response hands out and whether it streams, then the catalogue of steps with the fields of each, and the devices. A step that `stepCategories` in `scripts/playground-data.mjs` does not list fails the build, so a new step cannot be left out of the builder.

`src/playground/logic.js` holds what needs no page (building the request, the curl command, learning ids, explaining a failure) and `panel.js` draws. Both are plain JavaScript with no dependency, and the panel writes what a server sent with `textContent` or as a blob, never as markup. `npm test` runs their unit tests, and the generator's, with `node --test`. `make playground-test` adds what only a browser shows: `docs/scripts/playground-smoke.sh` serves the built site and starts a server that allows its origin, and the browser of that server opens the site and uses the panels, so every call is a real cross-origin request with a real preflight. It checks that a screenshot sent from a panel comes back and is shown, that the device picker and the step builder write the body, that the ids of a session reach the page of another operation, that an event stream is read and stopped, and that a server that is not running and one that does not allow the page are told apart. The *Playground* workflow runs it with Chrome from `setup-chrome`; the *Docs* workflow runs `npm test` before it builds.

### The GitHub Action

`packaging/github-action` is the action that workflows use as `newfoundcodes/surfmonkey-action@v1`: `action.yml` (a composite action with the steps install, start, run and upload), `surfmonkey_action.py` (all of its logic, standard library only, so the only thing a runner needs is Python 3), `VERSION`, `README.md` (the front page of the action's own repository) and `test/`. The [GitHub Action guide](/guides/github-action/) is the user's view; this is the maintainer's.

The tests do not need GitHub. `test_action.py` covers the logic against a stand-in for GitHub's releases and a stand-in for Surfmonkey, and checks that `action.yml` and the script agree about every input and output. `composite.py` plays the runner (expressions, per-step output files, the environment that one step hands to the next) so that `test_composite.py` can run the steps of `action.yml` in order. `test_e2e.py` wraps a real binary in a release archive, serves it from the stand-in and runs install, start and the three tasks against a page it changes, with a real browser. `make action-test` runs all of it, and `scripts/sync-action-test.sh` tests the publishing script on repositories on disk; by hand: `SURFMONKEY_E2E_BINARY=/path/to/surfmonkey python3 -m unittest discover -s packaging/github-action/test` (a binary built from source also needs `SURFMONKEY_E2E_ARGS="--browser.source system"`). What only GitHub can show, the real runner and the real download, is what the *GitHub Action* workflow does with `uses: ./packaging/github-action`, and by hand with a published version; [Release process and CI](/project/release-process/#the-github-action) says how the folder reaches its own repository.

### The element picker

`tools/picker` builds the [element picker](/guides/element-picker/): `js/core.js` (selectors, requests, the commands) and `js/ui.js` (the panel, in a shadow root) are plain ES5 that the bookmarklet and the extension share, and `extension/` holds what only the extension has: the manifest, a background script that sends the request of the Run button to the server that the options name, the script that starts the picker in the page, and the options page. `go run ./tools/picker -out DIR` writes the bookmarklet (`bookmarklet.txt`, one line of ASCII, and `surfmonkey-picker.js` with its comments), and the Chrome and Firefox extensions as archives; `-unpacked` also writes them as folders for *Load unpacked*, and `-version` sets the version in their manifests. The archives are the same bytes every time (`SOURCE_DATE_EPOCH` sets the dates in them), and the docs site (`make picker-docs`) and the release (`release.yml`) offer the ones that it makes. The Chrome and Firefox manifests differ in a few keys, and the tool writes both from the one manifest; Firefox's linter reads the result in the *Picker* workflow.

The scripts are written to survive being made into a `javascript:` address, which the generator does by stripping the comments and putting the lines in one: ASCII only, no template literals, arrow functions, spread, `let` or `const`, every statement ends with `;`, no line starts with `(` or `[` (which would continue the line before it), and the generator refuses what it cannot strip safely. The tests check it, and they check more than text: `go test ./tools/picker` loads the bookmarklet into pages served from the test, in the browser of a real Surfmonkey server, and clicks as a person does. What the picker says it would extract has to be what `POST /api/v1/extract` extracts, for every page of the tests (tables, lists, generated class names, shifting positions, nested items), and the commands it writes are run, the `curl` by a shell against a recording server and the `surfmonkey extract` ones by the CLI itself (`cmd/surfmonkey`'s `TestCommandsOfTheElementPickerSendTheirRequest`, from `tools/picker/testdata/commands.json`). `TestTheExtensionInChromium` loads the extension, unpacked, into a Chrome for Testing or Chromium (`SURFMONKEY_PICKER_CHROMIUM` names it), puts the picker into a page with the call that the button's handler makes, picks with the mouse, runs the request through the background script against the server, and saves the options with a real click. Google Chrome from version 137 does not load unpacked extensions from the command line, so with that as the only browser the test skips itself, unless `SURFMONKEY_PICKER_REQUIRE_EXTENSION` is set, as the *Picker* workflow does. The button of the toolbar is the one thing that no test presses: a browser keeps it for the person.

### The MCP server

`internal/mcp` is the Model Context Protocol server behind `surfmonkey mcp`; `cmd/surfmonkey/mcp_cmd.go` is the command that wires it to a `Caller`. It has no dependency of its own and no SDK: the protocol is a few JSON-RPC methods, written out. `protocol.go` holds the messages and error codes, `server.go` the loop (reading lines, batches, the two families of revisions, cancellation, a limit on the calls in flight, a timeout per call, draining on end of input), `tools.go` the four tools with their schemas, and `results.go` what the agent is given back: the limits on images and text, the hints for the errors an agent meets, the label that marks page content as untrusted. A `Caller` sends a tool's request to the API: `HTTPCaller` to the server of `--url` (it never follows a redirect, which would carry the key elsewhere), `HandlerCaller` straight into the handler of a server that lives in the process, started by the first call, in a temporary data directory with jobs and snapshots off (`isolated` in the command says what it changes).

Two tests keep the tools honest about the API. `drift_test.go` checks every property of every tool schema against the request schemas of the generated OpenAPI document (names, types, enums, ranges) and every step that the description of `automate` teaches against the step catalogue, so a field renamed in the API fails here and not in front of an agent. The protocol tests in `server_test.go` run the server over pipes in both families, with batches, cancellation, malformed input and the stand-in answers of a fake `Caller`; `cmd/surfmonkey/mcp_cmd_test.go` runs the command itself, with a real browser where one is installed, and checks the things only a process shows: standard output holds nothing but protocol messages, the data directory is gone at the end, localhost stays closed by default and the key of the configuration is used. `scripts/mcp-sdk-test.py` (`make mcp-test`, the *MCP* workflow) is an independent client, the official Python SDK, in the stateless revision, in the one that starts with `initialize` and through `--url` to a real `surfmonkey serve`; the version it was written against is pinned in the workflow and the Makefile comment, and when a new revision of the protocol appears this is where it shows first.

A new tool is a `Tool` in `DefaultTools`: a name, a description that tells the model when to use it and what is untrusted, an input schema, annotations that say whether it changes anything (a client asks before it runs one that does), and a `run` that builds the request and shapes the answer. Add it to the table of `TestToolsFollowTheAPI`, which names the operation and the request schema to hold it to. What an agent reads is the product: keep results short, say what was done before showing what came back, and have every error say what to try.

### Where the site is served

The *Docs* workflow publishes the site to GitHub Pages, served from the root of its own domain, `https://surfmonkey.newfoundcodes.com`, so Astro builds it with `site: https://surfmonkey.newfoundcodes.com` and `base: /`. The domain is set up once: a `CNAME` DNS record for `surfmonkey` pointing at `newfoundcodes.github.io`, the same name under *Settings, Pages, Custom domain* (then *Enforce HTTPS*), and `docs/public/CNAME` for deployments that publish from a branch. GitHub redirects the former project-site address, `newfoundcodes.github.io/surfmonkey`, to the domain, so links published earlier keep working. Write links in content as root-relative paths (`[Waiting](/guides/waiting/)`): the `base-links` mdast plugin prefixes a base when there is one, the components go through `withBase()` from `src/site.ts`, and the Markdown mirrors, sitemap, feed and `llms.txt` use the absolute URL. `npm run dev` serves the site at `http://localhost:4321/`.

To build for another location set both variables: `SITE_URL=https://docs.example.com npm run build` for a domain of your own at the root, or `SITE_URL=https://user.github.io SITE_BASE=/fork npm run build` for a fork's project site, which lives under a base path. The error-type URIs in problem documents (`/errors/<code>`) are static redirects to the error code reference and follow the same base.
