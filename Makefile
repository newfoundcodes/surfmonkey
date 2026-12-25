# Surfmonkey build automation. Run `make help` for the available targets.
SHELL := /bin/bash
MODULE := github.com/newfoundcodes/surfmonkey
BINARY := surfmonkey
# VERSION comes from git; a source tree without git metadata (a release
# tarball, a vendored copy, an air-gapped build) gets 0.0.0-dev unless
# VERSION=1.2.3 is passed. The `|| echo` after `sed` could never run: a
# pipeline reports the status of its last command, so the version was empty.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null | sed 's/^v//')
ifeq ($(strip $(VERSION)),)
VERSION := 0.0.0-dev
endif
# The first 12 characters of the hash, as in scripts/build.sh (git's --short grows with the size of the repository).
COMMIT  ?= $(shell git rev-parse HEAD 2>/dev/null | cut -c1-12)
ifeq ($(strip $(COMMIT)),)
COMMIT := unknown
endif
# The time of the commit and not of the build, so that one commit built twice is one binary (scripts/source-date.sh).
DATE    ?= $(shell scripts/source-date.sh)
LDFLAGS := -s -w -X $(MODULE)/internal/version.Version=$(VERSION) -X $(MODULE)/internal/version.Commit=$(COMMIT) -X $(MODULE)/internal/version.Date=$(DATE) -X $(MODULE)/internal/version.BuiltBy=make
GOFLAGS ?= -trimpath
FUZZTIME ?= 30s
BASE ?= HEAD
COUNT ?= 10
DIST := dist
GOOS ?= $(shell go env GOOS)
GOARCH ?= $(shell go env GOARCH)
# Release builds embed Chrome for Testing's chrome-headless-shell (see
# internal/bundled). Set SLIM=1 to build a binary that uses a system browser,
# or FLAVOR=chrome to embed the full Chrome build (new headless mode, visible
# windows with browser.headless=false; about 60% larger).
TAGS := $(if $(SLIM),,-tags bundled)
FLAVOR ?= chrome-headless-shell
# The tools that make setup installs with go install. CI takes the latest of each; pin one on the
# command line (make setup GOLANGCI_LINT_VERSION=v2.15.0) to reproduce a result. WITH_DOCS=0 leaves
# the documentation toolchain, and so Node.js, out. A tool's newest release can ask for a newer Go than
# this one, which GOTOOLCHAIN=auto fetches; the dev container and some machines have it set to local.
GOLANGCI_LINT_VERSION ?= latest
NFPM_VERSION ?= latest
ACTIONLINT_VERSION ?= latest
WITH_DOCS ?= 1
GOBIN_DIR = $(or $(shell go env GOBIN),$(shell go env GOPATH)/bin)

.DEFAULT_GOAL := help

## help: Show this help.
help:
	@grep -E '^## ' $(MAKEFILE_LIST) | sed -e 's/^## //' -e 's/: /\t/' | column -t -s $$'\t'

## bundle: Download the pinned Chromium build (FLAVOR=chrome-headless-shell|chrome) for the host platform into internal/bundled/assets.
bundle:
	go run ./tools/bundle fetch --os $(GOOS) --arch $(GOARCH) --flavor $(FLAVOR)

## bundle-all: Download the pinned Chromium build for every release platform.
bundle-all:
	go run ./tools/bundle fetch --all --flavor $(FLAVOR)

## bundle-lock: Refresh browsers.lock.json with the current Chrome for Testing stable release and pin the hashes of the archives built from it.
bundle-lock:
	go run ./tools/bundle lock
	go run ./tools/bundle reproduce --update --only-unpinned

## bundle-reproduce: Rebuild every browser archive from scratch and compare it with the hash pinned in browsers.lock.json.
bundle-reproduce:
	go run ./tools/bundle reproduce

## build: Build the binary with the embedded browser for the current platform into bin/ (SLIM=1 skips the browser).
build: $(if $(SLIM),,bundle)
	CGO_ENABLED=0 go build $(GOFLAGS) $(TAGS) -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/$(BINARY)

## build-slim: Build a binary without the embedded browser (uses a system Chromium).
build-slim:
	$(MAKE) build SLIM=1

## install: Install the binary with the embedded browser into GOPATH/bin.
install: $(if $(SLIM),,bundle)
	CGO_ENABLED=0 go install $(GOFLAGS) $(TAGS) -ldflags "$(LDFLAGS)" ./cmd/$(BINARY)

## run: Build and start the server with a developer friendly configuration.
run: build
	./bin/$(BINARY) serve --profile development

## cross: Cross-compile every supported platform (with embedded browsers) into dist/.
cross:
	BUILT_BY=make SLIM=$(SLIM) FLAVOR=$(FLAVOR) scripts/build.sh $(VERSION)

## test: Run unit and integration tests (integration tests skip without a browser).
test:
	go test -race -count=1 -timeout 15m ./...

## test-bundled: Run the whole test suite against the embedded browser.
test-bundled: bundle
	go test -race -tags bundled -count=1 -timeout 20m ./...

## test-short: Run the fast tests only.
test-short:
	SURFMONKEY_SKIP_BROWSER_TESTS=1 go test -count=1 -short ./...

## soak: Hours of mixed traffic against a real browser with leak detection (SURFMONKEY_SOAK_DURATION, default 10m).
soak: bundle
	go test -tags 'bundled soak' -run '^TestSoak$$' -count=1 -timeout $(or $(SOAK_TIMEOUT),12h) -v ./internal/api/

## chaos: Fault injection (browser kills, hanging upstreams, Redis outages, randomised runs; SURFMONKEY_CHAOS_DURATION).
chaos: bundle
	go test -tags 'bundled chaos' -run '^TestChaos' -count=1 -timeout $(or $(CHAOS_TIMEOUT),2h) -v ./internal/api/

## contract-test: Hold the server to docs/public/openapi.json (Schemathesis and probes against a real server; PROFILE=nightly for the long run). Needs schemathesis and a Chromium.
contract-test:
	tools/contract/run.sh $(or $(PROFILE),pr)

## contract-test-tools: Test the scripts of the contract run and the routes of the fixture site it uses (no server needed).
contract-test-tools:
	python3 -I -W error::ResourceWarning -m unittest discover -s tools/contract -p 'test_*.py'
	python3 -I -W error::ResourceWarning -m unittest discover -s examples/fixture -p 'test_*.py'

## loadtest: Measure a default install with k6 (PROFILE=baseline for the numbers of the Performance tuning page, smoke to see that the harness works). Needs k6 and a Chromium.
loadtest:
	tools/loadtest/run.sh $(or $(PROFILE),baseline)

## loadtest-tools: Test the report script of the load test (no server, no k6).
loadtest-tools:
	python3 -I -W error::ResourceWarning -m unittest discover -s tools/loadtest -p 'test_*.py'

## mutation-test: Change the URL policy, the rate limiter, the quota counters and the query decoder one operator at a time and hold the tests to what tools/mutation/targets.json accepts (TARGETS="urlpolicy quota" for some). Needs gremlins and jq.
mutation-test:
	tools/mutation/run.sh $(TARGETS)

## ci-config-test: Hold the workflows to the rules of the CI (every job that downloads a browser caches it, and so on).
ci-config-test:
	go test -count=1 ./tools/ciconfig/

## platforms: Write the matrices of the workflows from scripts/platforms, the one list of the platforms that are built.
platforms:
	go run ./tools/platforms sync

## platforms-check: Fail when a matrix of a workflow is not what scripts/platforms says (make platforms writes it).
platforms-check:
	go run ./tools/platforms check

## repro: Build every platform twice from two clones of HEAD in different folders and compare the hashes (REPRO_ARGS="-targets linux/amd64" for fewer platforms, "-bundled" for the browser embedded).
repro:
	go run ./tools/repro check $(REPRO_ARGS)

## release-tools: Test the release tool (put git-cliff on the PATH to run the version bump rules as well).
release-tools:
	go test -count=1 ./tools/release/

## release-check: Hold CHANGELOG.md to its layout and to the browser that the lock file pins.
release-check:
	go run ./tools/release check

## mutation-tools: Test the scripts of the mutation run (no gremlins, no Go).
mutation-tools:
	python3 -I -W error::ResourceWarning -m unittest discover -s tools/mutation -p 'test_*.py'

## cover: Run tests with coverage, write coverage.html and hold the result to the floors (needs a browser for the full numbers).
cover:
	go test -race -count=1 -timeout 15m -coverprofile=coverage.txt -covermode=atomic ./...
	go tool cover -html=coverage.txt -o coverage.html
	go run ./tools/covergate -profile coverage.txt

## cover-gate: Hold an existing coverage.txt to the floors in tools/covergate/floors.json.
cover-gate:
	go run ./tools/covergate -profile coverage.txt

## cover-ratchet: Raise the floors to what coverage.txt reached (never lowers one); commit the file with the tests that earned it.
cover-ratchet:
	go run ./tools/covergate -profile coverage.txt -ratchet

## visual-test: Hold the screenshots and printed documents of the fixture pages to the goldens of the embedded browser's major version (needs TAGS=bundled: other browsers draw text their own way and are skipped).
visual-test:
	go test -count=1 ./internal/golden
	go test $(if $(TAGS),-tags '$(TAGS)') -count=1 -run '^TestVisual' -v ./internal/browser

## visual-update: Write the goldens for the major version of the embedded browser (TAGS=bundled), with how far each is from the version before (look at the pictures before committing them).
visual-update:
	SURFMONKEY_VISUAL=update go test $(if $(TAGS),-tags '$(TAGS)') -count=1 -run '^TestVisual' -v ./internal/browser

## fuzz: Run every fuzz target for FUZZTIME (default 30s) each.
fuzz:
	@set -e; for pkg in $$(go list ./...); do \
	  for fn in $$(go test -list 'Fuzz.*' $$pkg 2>/dev/null | grep '^Fuzz'); do \
	    echo "==> $$pkg $$fn"; \
	    go test $$pkg -run '^$$' -fuzz "^$$fn$$" -fuzztime $(FUZZTIME); \
	  done; \
	done

## bench: Run the benchmarks.
bench:
	SURFMONKEY_SKIP_BROWSER_TESTS=1 go test -run '^$$' -bench . -benchmem ./internal/openapi/ ./internal/urlpolicy/ ./internal/metrics/ ./internal/imagediff/ ./internal/api/ ./internal/browser/

## bench-compare: Hold the benchmarks of the working tree to those of another commit, as a pull request is (BASE=HEAD, COUNT=10).
bench-compare:
	@set -e; dir=$$(mktemp -d); trap 'git worktree remove --force "$$dir/base" >/dev/null 2>&1 || true; rm -rf "$$dir"' EXIT; \
	git worktree add --detach "$$dir/base" $(BASE) >/dev/null 2>&1; \
	go run ./tools/benchgate check -base "$$dir/base" -head . -out "$$dir/out" -count $(COUNT) -base-label "$(BASE)"

## bench-tools: Test the tool that compares benchmarks (BENCHSTAT=/path/to/benchstat also runs it on two real modules).
bench-tools:
	go test -count=1 ./tools/benchgate/

## lint: Run gofmt, go vet and golangci-lint.
lint:
	@test -z "$$(gofmt -l . | grep -v '^docs/')" || (gofmt -l . && echo "run gofmt" && exit 1)
	go vet ./...
	@test -f internal/bundled/assets/$(GOOS)-$(GOARCH)/manifest.json && go vet -tags bundled ./... || true
	@command -v golangci-lint >/dev/null && golangci-lint run ./... || echo "golangci-lint not installed; skipping"

## vuln: Run govulncheck.
vuln:
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...

## openapi: Regenerate docs/public/openapi.json, openapi.yaml, reference.json and config.schema.json.
openapi: schema
	go run ./cmd/$(BINARY) openapi -o docs/public/openapi.json
	go run ./cmd/$(BINARY) openapi --yaml -o docs/public/openapi.yaml
	go run ./cmd/$(BINARY) reference -o docs/public/reference.json

## schema: Regenerate the JSON Schema of the configuration file (docs/public/config.schema.json) and the Helm chart's values schema that embeds it.
schema:
	go run ./cmd/$(BINARY) config schema -o docs/public/config.schema.json
	go run ./tools/chartschema

## repos-test: Build signed APT and YUM repositories from stand-in packages and check them with apt, rpm and dnf (and the upload with a mock S3 server), and test the download of a release's packages.
repos-test:
	packaging/repos/test.sh
	packaging/repos/test-fetch.sh

## manifests: Render the Homebrew, Scoop, winget and AUR manifests of a release into dist/manifests (VERSION=1.2.3 SUMS=path/to/SHA256SUMS).
manifests:
	@test -n "$(SUMS)" || { echo "usage: make manifests VERSION=1.2.3 SUMS=path/to/SHA256SUMS"; exit 1; }
	go run ./tools/pkgmanifests -version $(VERSION) -sums $(SUMS) -out $(DIST)/manifests

## manifests-test: Test the manifest generator and the script that pushes them to the tap and the bucket, and check an example rendering against the schemas of Scoop and winget (needs python3 with jsonschema and pyyaml, and network access for the schemas).
manifests-test:
	go test ./tools/pkgmanifests
	packaging/manifests/test-push.sh
	rm -rf $(DIST)/manifests-example
	go run ./tools/pkgmanifests -version 1.2.3 -example -out $(DIST)/manifests-example >/dev/null
	python3 -I packaging/manifests/validate.py $(DIST)/manifests-example 1.2.3 --schemas $(DIST)/manifests-schemas

## collections: Build the Postman collection and environment, the Insomnia export and the Bruno collection from docs/public/openapi.json into dist/collections.
collections:
	SOURCE_DATE_EPOCH="$$(git log -1 --format=%ct 2>/dev/null || echo 0)" go run ./tools/apicollections -spec docs/public/openapi.json -out $(DIST)/collections

## collections-docs: Build the downloads of the docs site into docs/public/collections (ignored by git; run it before building the docs, like make openapi).
collections-docs:
	rm -rf docs/public/collections
	SOURCE_DATE_EPOCH="$$(git log -1 --format=%ct 2>/dev/null || echo 0)" go run ./tools/apicollections -spec docs/public/openapi.json -out docs/public/collections -zip-only

## collections-test: Test the exporter, then check the collections with the tools that read them: Postman's schema, Bruno's parser, and newman and bru against a real server (needs python3 with jsonschema, newman and the Bruno CLI installed globally with npm install --global newman@6 @usebruno/cli@4, network access for the schema, and a browser).
collections-test:
	go test ./tools/apicollections
	$(MAKE) collections
	python3 -I tools/apicollections/ci/validate-postman.py $(DIST)/collections/surfmonkey.postman_collection.json
	NODE_PATH="$$(npm root --global)" node tools/apicollections/ci/parse-bruno.js $(DIST)/collections/surfmonkey-bruno
	go build -o $(DIST)/surfmonkey-collections-test ./cmd/$(BINARY)
	tools/apicollections/ci/smoke.sh $(DIST)/collections $(DIST)/surfmonkey-collections-test

## picker: Build the element picker (the bookmarklet, and the Chrome and Firefox extensions as archives and as folders to load unpacked) into dist/picker.
picker:
	SOURCE_DATE_EPOCH="$$(git log -1 --format=%ct 2>/dev/null || echo 0)" go run ./tools/picker -out $(DIST)/picker -unpacked

## picker-docs: Build the downloads of the docs site into docs/public/picker (ignored by git; run it before building the docs, like make collections-docs).
picker-docs:
	rm -rf docs/public/picker
	SOURCE_DATE_EPOCH="$$(git log -1 --format=%ct 2>/dev/null || echo 0)" go run ./tools/picker -out docs/public/picker

## picker-test: Test the element picker in a real browser, then check that the commands it writes are the ones the CLI reads (needs a browser; the test of the extension loads it into the Chromium or Chrome for Testing that SURFMONKEY_PICKER_CHROMIUM names, and skips itself without one).
picker-test:
	go test ./tools/picker
	go test ./cmd/$(BINARY) -run TestCommandsOfTheElementPicker

## chart-schema: Regenerate charts/surfmonkey/values.schema.json from tools/chartschema/values.schema.tmpl.json and the configuration schema.
chart-schema:
	go run ./tools/chartschema

## examples-test: Run every recipe of the cookbook in examples/ against a real server and check what each produced (needs curl, jq, python3 and a browser; shellcheck is used when it is installed).
examples-test:
	@if command -v shellcheck >/dev/null 2>&1; then shellcheck -x examples/*.sh; else echo "shellcheck not installed: skipping the lint"; fi
	python3 -m py_compile examples/fixture/server.py
	go build -o $(DIST)/surfmonkey-examples-test ./cmd/$(BINARY)
	examples/smoke.sh $(DIST)/surfmonkey-examples-test

## playground-test: Test the "Try it" panels of the documentation: the unit tests of the panel and its data, then the built site in a real browser against a real server (needs the docs toolchain, curl, jq, python3 and a browser; shellcheck is used when it is installed).
playground-test: docs
	cd docs && npm test
	@if command -v shellcheck >/dev/null 2>&1; then shellcheck -x docs/scripts/playground-smoke.sh; else echo "shellcheck not installed: skipping the lint"; fi
	go build -o $(DIST)/surfmonkey-playground-test ./cmd/$(BINARY)
	docs/scripts/playground-smoke.sh $(DIST)/surfmonkey-playground-test docs/dist

## setup: Prepare a checkout for contributing: golangci-lint, nfpm and actionlint (go install), the git hooks that run what CI runs, and the documentation toolchain (npm ci in docs/; WITH_DOCS=0 skips it). Run it again to upgrade the tools.
setup: setup-tools setup-hooks $(if $(filter 0,$(WITH_DOCS)),,setup-docs)
	@echo
	@echo "Ready. make build, make test-short, make lint and make docs-dev come next; make help lists the rest."

## setup-tools: Install golangci-lint, nfpm and actionlint with go install (GOLANGCI_LINT_VERSION, NFPM_VERSION and ACTIONLINT_VERSION pin a version).
setup-tools:
	GOTOOLCHAIN=auto go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	GOTOOLCHAIN=auto go install github.com/goreleaser/nfpm/v2/cmd/nfpm@$(NFPM_VERSION)
	GOTOOLCHAIN=auto go install github.com/rhysd/actionlint/cmd/actionlint@$(ACTIONLINT_VERSION)
	@case ":$$PATH:" in *":$(GOBIN_DIR):"*) ;; *) echo "note: $(GOBIN_DIR) is not on your PATH, so golangci-lint, nfpm and actionlint will not be found until it is";; esac

## setup-docs: Install the documentation toolchain: npm ci in docs/ (needs Node.js 22 or newer).
setup-docs:
	@command -v node >/dev/null 2>&1 && command -v npm >/dev/null 2>&1 || { echo "Node.js 22 or newer is needed for the documentation (https://nodejs.org); everything else is installed, and make setup WITH_DOCS=0 skips this step"; exit 1; }
	@node -e 'process.exit(Number(process.versions.node.split(".")[0]) >= 22 ? 0 : 1)' || { echo "Node.js $$(node --version) is too old for the documentation, which needs 22 or newer"; exit 1; }
	cd docs && npm ci

## setup-hooks: Install the git hooks (scripts/hooks): with the pre-commit framework when it is installed, otherwise as plain git hooks. scripts/hooks/install.sh --remove takes them out.
setup-hooks:
	scripts/hooks/install.sh

## hooks-test: Test the git hooks in repositories on disk (needs git and go; shellcheck and the pre-commit framework are used when installed).
hooks-test:
	@if command -v shellcheck >/dev/null 2>&1; then shellcheck -x scripts/hooks/*.sh scripts/hooks/pre-commit scripts/hooks/commit-msg scripts/hooks/pre-push; else echo "shellcheck not installed: skipping the lint"; fi
	scripts/hooks/test.sh

## mcp-test: Drive surfmonkey mcp with the official MCP Python SDK, an independent client, in both families of protocol revisions and through --url, against a real browser (needs python3 with `pip install "mcp==2.3.0"` and a browser).
mcp-test:
	python3 -m py_compile scripts/mcp-sdk-test.py
	go build -o $(DIST)/surfmonkey-mcp-test ./cmd/$(BINARY)
	python3 scripts/mcp-sdk-test.py $(DIST)/surfmonkey-mcp-test

## action-test: Test the GitHub Action (packaging/github-action): the script that publishes it, then its unit tests and its steps end to end with a build of this tree against a mock release (needs python3 with PyYAML and a browser; shellcheck is used when it is installed).
action-test:
	@if command -v shellcheck >/dev/null 2>&1; then shellcheck -x scripts/sync-action.sh scripts/sync-action-test.sh; else echo "shellcheck not installed: skipping the lint"; fi
	scripts/sync-action-test.sh
	go build -o $(DIST)/surfmonkey-action-test ./cmd/$(BINARY)
	SURFMONKEY_E2E_BINARY="$(CURDIR)/$(DIST)/surfmonkey-action-test" SURFMONKEY_E2E_ARGS="--browser.source system" python3 -m unittest discover -s packaging/github-action/test

## cli-docs: Regenerate the man pages and shell completions from the command table (packaging/linux).
cli-docs:
	rm -f packaging/linux/man/*.1
	go run ./cmd/$(BINARY) man --dir packaging/linux/man
	go run ./cmd/$(BINARY) completion bash -o packaging/linux/completions/surfmonkey.bash
	go run ./cmd/$(BINARY) completion zsh -o packaging/linux/completions/_surfmonkey
	go run ./cmd/$(BINARY) completion fish -o packaging/linux/completions/surfmonkey.fish

## cli-docs-check: Fail when the committed man pages or completions are stale.
cli-docs-check:
	@go test ./cmd/$(BINARY) -run TestCommittedCLIDocsAreFresh -count=1

## schema-check: Fail when the committed configuration schema or the chart's values schema is stale.
schema-check:
	@go run ./cmd/$(BINARY) config schema > /tmp/config.schema.json
	@diff -q /tmp/config.schema.json docs/public/config.schema.json >/dev/null || (echo "docs/public/config.schema.json is stale; run make schema" && exit 1)
	@go run ./tools/chartschema -check
	@echo "configuration schema is up to date"

## chart-lint: Lint the Helm chart with every values set (needs helm).
chart-lint:
	helm lint charts/surfmonkey --strict
	@for f in charts/surfmonkey/ci/*.yaml charts/testdata/*.yaml; do helm lint charts/surfmonkey --strict -f $$f || exit 1; done

## chart-test: Render the chart and check the manifests with the server's config loader (needs helm; HELM_BIN picks the binary).
chart-test:
	go run ./tools/chartschema -check
	go test -count=1 ./charts/... ./tools/chartschema/...

## chart-install-test: Install the chart with every CI values set into the cluster kubectl points at (images loaded first; see the script).
chart-install-test:
	scripts/chart-install-test.sh

## openapi-check: Fail when the committed OpenAPI document is stale.
openapi-check: schema-check
	@go run ./cmd/$(BINARY) openapi > /tmp/openapi.json
	@diff -q /tmp/openapi.json docs/public/openapi.json >/dev/null || (echo "docs/public/openapi.json is stale; run make openapi" && exit 1)
	@go run ./cmd/$(BINARY) reference --json > /tmp/reference.json
	@diff -q /tmp/reference.json docs/public/reference.json >/dev/null || (echo "docs/public/reference.json is stale; run make openapi" && exit 1)
	@echo "openapi document and reference catalogue are up to date"

## deb: Build the Debian package for ARCH (default amd64) with nfpm.
deb: ARCH ?= amd64
deb:
	scripts/build.sh $(VERSION) linux/$(ARCH)
	@command -v nfpm >/dev/null || GOTOOLCHAIN=auto go install github.com/goreleaser/nfpm/v2/cmd/nfpm@latest
	mkdir -p $(DIST)
	sed -e 's/$${VERSION}/$(VERSION)/g' -e 's/$${ARCH}/$(ARCH)/g' -e 's/$${RELEASE}/1/g' packaging/nfpm.yaml > $(DIST)/nfpm-$(ARCH).yaml
	nfpm package --config $(DIST)/nfpm-$(ARCH).yaml --packager deb --target $(DIST)/

## rpm: Build the RPM package for ARCH (default amd64) with nfpm.
rpm: ARCH ?= amd64
rpm:
	scripts/build.sh $(VERSION) linux/$(ARCH)
	@command -v nfpm >/dev/null || GOTOOLCHAIN=auto go install github.com/goreleaser/nfpm/v2/cmd/nfpm@latest
	mkdir -p $(DIST)
	sed -e 's/$${VERSION}/$(VERSION)/g' -e 's/$${ARCH}/$(ARCH)/g' -e 's/$${RELEASE}/1/g' packaging/nfpm.yaml > $(DIST)/nfpm-$(ARCH).yaml
	nfpm package --config $(DIST)/nfpm-$(ARCH).yaml --packager rpm --target $(DIST)/

## pkg: Build the macOS installer (run on macOS) for ARCH (amd64, arm64 or universal).
pkg: ARCH ?= universal
pkg:
	scripts/build.sh $(VERSION) darwin
	@if [ "$(ARCH)" = "universal" ]; then mkdir -p $(DIST)/surfmonkey-darwin-universal && lipo -create -output $(DIST)/surfmonkey-darwin-universal/surfmonkey $(DIST)/surfmonkey-darwin-amd64/surfmonkey $(DIST)/surfmonkey-darwin-arm64/surfmonkey; fi
	packaging/macos/build-pkg.sh $(VERSION) $(ARCH) $(DIST)/surfmonkey-darwin-$(ARCH)/surfmonkey $(DIST)/Surfmonkey-$(VERSION)-macos-$(ARCH).pkg

## msi: Build the Windows installer (run on Windows with PowerShell).
msi:
	scripts/build.sh $(VERSION) windows/amd64
	pwsh -File packaging/windows/build-msi.ps1 -Version $(VERSION) -Arch x64 -BinDir $(DIST)/surfmonkey-windows-amd64 -Output $(DIST)/Surfmonkey-$(VERSION)-windows-amd64.msi

## docker: Build the container image (embedded Chromium, Debian).
docker:
	docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --build-arg DATE=$(DATE) -t ghcr.io/newfoundcodes/surfmonkey:$(VERSION) -t ghcr.io/newfoundcodes/surfmonkey:latest .

## docker-slim: Build the slim image (no embedded browser, Debian's Chromium).
docker-slim:
	docker build -f Dockerfile.slim --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --build-arg DATE=$(DATE) -t ghcr.io/newfoundcodes/surfmonkey:$(VERSION)-slim .

## docker-alpine: Build the Alpine image (no embedded browser, Alpine's Chromium).
docker-alpine:
	docker build -f Dockerfile.alpine --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --build-arg DATE=$(DATE) -t ghcr.io/newfoundcodes/surfmonkey:$(VERSION)-alpine .

## docker-test: Test the image helpers (browser version tags, the smoke test, the Dockerfiles' invariants); needs no Docker daemon.
docker-test:
	packaging/docker/test.sh

## docs: Build the documentation site. A server built from this checkout draws the social card of every page and prints the handbook, the whole documentation as one PDF (both need a Chrome; without one the pages show the one image of the site, the handbook is left out, and the build says so).
docs: collections-docs picker-docs
	go build -o $(DIST)/surfmonkey-docs ./cmd/surfmonkey
	cd docs && npm ci && SURFMONKEY="$(CURDIR)/$(DIST)/surfmonkey-docs" npm run build

## docs-og: Draw the social cards of the pages of the docs again (docs/public/og) with a server built from this checkout; needs a Chrome. ARGS=--list shows the plan, ARGS=--require makes a card that cannot be drawn a failure.
docs-og:
	go build -o $(DIST)/surfmonkey-docs ./cmd/surfmonkey
	cd docs && npm run generate && SURFMONKEY="$(CURDIR)/$(DIST)/surfmonkey-docs" node scripts/og-images.mjs $(ARGS)

## docs-handbook: Print the handbook (docs/dist/surfmonkey-handbook.pdf) from the site that make docs built, with a server built from this checkout; needs a Chrome. ARGS=--list shows the chapters, ARGS=--check holds the PDF to what the build promises, ARGS="--html book.html" writes the page that is printed.
docs-handbook:
	go build -o $(DIST)/surfmonkey-docs ./cmd/surfmonkey
	cd docs && SURFMONKEY="$(CURDIR)/$(DIST)/surfmonkey-docs" node scripts/handbook.mjs $(ARGS)

## docs-dev: Start the documentation site in development mode.
docs-dev:
	cd docs && npm install && npm run dev

## docs-verify-examples: Run the curl examples of the hand-written docs pages against a real server and the fixture site (ARGS="--only guides/pdf.md" for one page, ARGS=--list for the plan). Needs node, jq and a Chromium.
docs-verify-examples:
	tools/docsverify/run.sh $(ARGS)

## docs-verify-examples-tools: Test the script that runs the examples of the docs (no server needed).
docs-verify-examples-tools:
	cd docs && node --test scripts/verify-examples.test.mjs

## docs-preview: Render the pages that your changes make different (the working tree against BASE, default HEAD) from the built site docs/dist, as a pull request is shown them: screenshots and a gallery in tools/docspreview/out (OUT=...). Needs `make docs` first, Python 3 and a Chromium (SURFMONKEY_BROWSER_PATH).
docs-preview:
	@set -e; test -f docs/dist/index.html || { echo "build the site first: make docs" >&2; exit 1; }; \
	dir=$$(mktemp -d); trap 'rm -rf "$$dir"' EXIT; \
	git diff --name-only $(BASE) > "$$dir/changed.txt"; \
	go run ./tools/docspreview pages -site docs/dist -files "$$dir/changed.txt" > "$$dir/pages.json"; \
	cat "$$dir/pages.json"; \
	tools/docspreview/run.sh docs/dist "$$dir/pages.json" "$(or $(OUT),tools/docspreview/out)"

## docs-preview-tools: Test the tool that renders the pages of a pull request (no server, no browser needed).
docs-preview-tools:
	go test -count=1 ./tools/docspreview/ ./tools/internal/prcomment/

## docs-a11y: Hold every page of the built site (docs/dist, made by `make docs`) to axe-core in the dark and the light theme (ARGS="--only /guides/pdf/" for one page, ARGS=--list for the plan). Needs node and a Chrome (CHROME_PATH).
docs-a11y:
	cd tools/sitecheck && (test -d node_modules || npm ci) && node a11y.mjs $(ARGS)

## docs-lighthouse: Hold eight pages of the built site to the Lighthouse budgets of tools/sitecheck/lighthouserc.cjs. Needs node and a Chrome (CHROME_PATH).
docs-lighthouse:
	cd tools/sitecheck && (test -d node_modules || npm ci) && npm run lighthouse

## docs-sitecheck-tools: Test the scripts of the two checks above (no browser needed).
docs-sitecheck-tools:
	cd tools/sitecheck && node --test "*.test.mjs"

## clean: Remove build artefacts (keeps downloaded browser archives; run `go run ./tools/bundle clean` for those).
clean:
	rm -rf bin dist coverage.txt coverage.html docs/dist docs/.astro

.PHONY: help repos-test manifests manifests-test collections collections-docs collections-test picker picker-docs picker-test examples-test playground-test mcp-test action-test setup setup-tools setup-docs setup-hooks hooks-test cli-docs cli-docs-check schema schema-check chart-schema chart-lint chart-test chart-install-test bundle bundle-all bundle-lock bundle-reproduce build build-slim install run cross test test-bundled test-short soak chaos cover cover-gate cover-ratchet contract-test contract-test-tools loadtest loadtest-tools mutation-test mutation-tools visual-test visual-update fuzz bench bench-compare bench-tools lint vuln openapi openapi-check deb rpm pkg msi docker docker-slim docker-alpine docker-test docs docs-og docs-handbook docs-dev docs-verify-examples docs-verify-examples-tools docs-preview docs-preview-tools docs-a11y docs-lighthouse docs-sitecheck-tools clean release-tools release-check ci-config-test platforms platforms-check repro
