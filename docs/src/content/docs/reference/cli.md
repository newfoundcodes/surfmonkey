---
title: CLI
description: Every command and flag of the surfmonkey binary — serve, version, upgrade, openapi, reference, config, devices, doctor, browser, keys, health, profile, proxy, shot and pdf.
sidebar:
  order: 2
keywords: [cli, command line, serve, upgrade, update, doctor, browser, keys, health, profile, pprof, proxy, shot, pdf, config]
---

```text
surfmonkey [serve] [flags]              Start the HTTP server (default command)
surfmonkey version                      Print build information
surfmonkey upgrade --check              Check whether a newer release exists (reads the release feed)
surfmonkey openapi [-o file] [--yaml]   Print the OpenAPI document
surfmonkey reference [--json] [-o file] Print every catalogue (devices, actions, error codes, config, …)
surfmonkey config init [-o file]        Write a commented default configuration file
surfmonkey config show                  Print the effective configuration (secrets masked)
surfmonkey config validate              Validate the configuration and exit
surfmonkey config env                   List environment variables and flags
surfmonkey devices [query]              List device presets
surfmonkey doctor                       Check the environment (browser, configuration, job store, test render)
surfmonkey browser <subcommand>         Inspect or unpack the Chromium build embedded in the binary
surfmonkey keys generate|hash           Generate a named API key with its hash, or hash an existing one
surfmonkey health [--url URL]           Probe a running server (exit code 0 when healthy)
surfmonkey profile <kind> [flags]       Capture a CPU, heap, goroutine or trace profile from a running server
surfmonkey proxy --node URL ...         Front several nodes, routing sessions and jobs to the node that holds them
surfmonkey shot <url> [-o file]         Take a screenshot without starting the server
surfmonkey pdf <url> [-o file]          Print a page to PDF without starting the server
surfmonkey help                         Show help
```

Every command that loads configuration accepts `--config <path>` and any `--<section>.<key>` override, and honours `SURFMONKEY_*` environment variables. Exit codes: `0` success, `1` runtime error, `2` usage or configuration error.

## serve

```sh
surfmonkey serve
surfmonkey serve --config /etc/surfmonkey/config.yaml
surfmonkey serve --server.host 0.0.0.0 --server.port 8080 --security.api-keys key1,key2 --browser.pool-size 2
```

Starts the browser pool and the HTTP server, logs `surfmonkey listening url=… operations=… auth=…`, and shuts down gracefully on `SIGINT`/`SIGTERM`. On Windows it detects the Service Control Manager and runs as a service when started by it. Aliases: `server`, `run`, `start`.

## version

```text
surfmonkey 1.0.0 (abc1234) built 2026-11-18T10:00:00Z with go1.26.0 for linux/amd64
embedded browser: chrome-headless-shell 158.0.8127.36 (linux64)
```

The second line reads `embedded browser: none (uses a system installation)` for slim builds.

## upgrade

```sh
surfmonkey upgrade --check                       # is there a newer release?
surfmonkey upgrade --check --json | jq .status   # for scripts
surfmonkey upgrade --check --feed ./feed.xml     # an offline copy of the feed
surfmonkey upgrade --check --pre                 # count release candidates
```

```text
installed  surfmonkey 1.0.0, embedded browser chrome-headless-shell 158.0.8127.36
latest     surfmonkey 1.1.0 (2026-12-01), embedded browser chrome-headless-shell 159.0.8200.4
           https://newfoundcodes.github.io/surfmonkey/project/changelog/#110-2026-12-01

A newer release is available.
To update: sudo apt install --only-upgrade surfmonkey (Debian, Ubuntu) or sudo dnf upgrade surfmonkey (Fedora, RHEL), after fetching the new package from https://github.com/newfoundcodes/surfmonkey/releases
```

Compares the installed version and its embedded browser with the latest release in the project's [release feed](/project/release-process/#the-release-feed). It makes one request for `feed.xml` (through `HTTPS_PROXY` when that is set, with a `User-Agent` of `Surfmonkey/<version>`); it downloads nothing, replaces nothing and is never run by the server, so a host that must not call out simply never runs it. Updating stays with whatever installed the binary, and the output says how for the way this copy appears to have been installed: a Debian or RPM package, Homebrew, a macOS package, the Windows installer, `go install` or a container image.

Versions compare by the rules of [semver.org](https://semver.org). Release candidates are left out unless `--pre` is given or the installed version is one itself. A build from source (`0.0.0-dev` or a Go pseudo-version) has no release to compare with: the report shows the latest release and the command exits `0`. `--feed` takes an `http(s)` address or a file, so a mirror inside a closed network works, and `--timeout` (default `10s`) bounds the request.

| Exit status | Meaning |
| --- | --- |
| `0` | This copy is the latest release, is newer than every release in the feed, is a build from source, or no release exists yet |
| `3` | A newer release exists |
| `1` | The feed could not be read: unreachable, a non-200 answer, too large (over 4 MiB), not an Atom feed, or the timeout passed |
| `2` | Usage error, including `upgrade` without `--check` |

`--json` prints `installed` (`version`, `commit`, `browser`), `status` (`current`, `available`, `ahead`, `development` or `none`), `latest` (`version`, `title`, `date`, `url`, `browser`, `prerelease`), `behind` (the releases newer than this copy, oldest first), `howTo` (only when a newer release exists) and `feed`.

## openapi

```sh
surfmonkey openapi                          # JSON to stdout
surfmonkey openapi --yaml                   # YAML to stdout
surfmonkey openapi -o openapi.json          # write a file; .yaml/.yml extension selects YAML
surfmonkey openapi --docs.title "My Render API" --server.public-url https://render.example.com
```

Builds the document without launching a browser; configuration affects `info`, `servers` and which optional routes (admin, jobs, raw CDP, docs) are present.

## reference

```sh
surfmonkey reference            # summary table with entry counts
surfmonkey reference --json     # the full catalogue as JSON
surfmonkey reference -o docs/public/reference.json
```

The JSON contains devices, network presets, keys, resource types, error reasons, paper formats, wait strategies, automation steps, denied CDP methods, error codes, permissions, configuration fields, API tags, metrics and response headers — the same data the `/api/v1/reference/*` endpoints serve. This documentation is generated from it.

## config

```sh
surfmonkey config init -o surfmonkey.yaml     # refuses to overwrite an existing file
surfmonkey config show --config surfmonkey.yaml
surfmonkey config validate --config surfmonkey.yaml
surfmonkey config env | column -t -s $'\t'
```

`env` prints a table with the flag, environment variable, type, default and description of every setting.

## devices

```sh
surfmonkey devices              # every preset
surfmonkey devices pixel        # filter by name
```

Columns: name, category, viewport, scale factor, touch.

## doctor

```sh
surfmonkey doctor
surfmonkey doctor --config /etc/surfmonkey/config.yaml --browser.no-sandbox=true
```

Prints the version, the configuration source, validation result, the job store (the SQLite database and how many jobs it holds, or the Redis connection and consumer group of a shared queue), the embedded browser (version and unpack directory) or a warning for slim builds, the browser executable that will run and whether it is `bundled` or `system`, the launched browser version, the sandbox state (`[ OK ] sandbox on`, or a warning when the browser runs without it or when the process runs as root), whether the hardening profile is on, a test render and a test screenshot. When the launch fails it adds a hint for the common causes (missing shared libraries with the packages to install, sandbox restrictions, permissions). Exit code 1 when any check fails. Run it as the service user to reproduce the service's environment.

## browser

```sh
surfmonkey browser info                 # embedded version, integrity, unpack directory, what serve would use
surfmonkey browser install [--force]    # unpack now (--force re-unpacks over a valid installation)
surfmonkey browser path                 # print the executable serve would run, unpacking if necessary
surfmonkey browser verify               # check the embedded archive and the unpacked installation
surfmonkey browser clean                # remove other unpacked versions and leftover temporary directories
surfmonkey browser lock                 # the pinned version, URL, size and checksum per platform
surfmonkey browser flags                # the Chromium switches browser.hardened adds, and whether it is on
```

All subcommands accept `--config`, `--browser.bundle-dir <dir>` (the unpack directory; defaults to the user cache directory or the value in the configuration) and `--json` for machine readable output. `install` and `path` honour `browser.source`/`browser.path` the same way `serve` does. Exit codes: `0` success, `1` the binary embeds no browser (`install`) or verification failed (`verify`), `2` usage error. Aliases: `chromium`, `chrome`; `status` for `info`, `unpack` for `install`, `which` for `path`, `prune` for `clean`, `versions` for `lock`, `hardened` for `flags`.

```text title="surfmonkey browser info"
surfmonkey 1.0.0 (linux/amd64)
embedded browser  chrome-headless-shell 158.0.8127.36 (linux64, stable channel)
archive           98 MB compressed, 281 MB unpacked, 287 files
source            https://storage.googleapis.com/chrome-for-testing-public/158.0.8127.36/linux64/chrome-headless-shell-linux64.zip
integrity         ok
install dir       /var/cache/surfmonkey/browser
installation      unpacked at /var/cache/surfmonkey/browser/chrome-headless-shell-158.0.8127.36-linux-amd64/chrome-headless-shell
system browser    /usr/bin/google-chrome
serve would use   bundled
```

See [Embedded browser](/concepts/embedded-browser/) for what happens behind these commands.

## health

```sh
surfmonkey health                                   # http://127.0.0.1:9876/health
surfmonkey health --url https://render.example.com  # any base URL
```

Used by the container `HEALTHCHECK`; prints the status line and exits 0 when healthy.

## profile

```sh
surfmonkey profile cpu --seconds 30 -o cpu.pprof     # CPU profile over 30 seconds
surfmonkey profile heap --text                       # live allocations, as text
surfmonkey profile goroutine --text                  # goroutine stacks
surfmonkey profile trace --seconds 5 -o run.trace    # execution trace
go tool pprof -http=:8080 cpu.pprof
```

Captures a Go profile from a running server through `/debug/pprof`, which needs the admin scope and `telemetry.pprof.enabled`. Kinds: `cpu`, `heap`, `allocs`, `goroutine`, `block`, `mutex`, `threadcreate`, `trace`. `-o` names the file (default `surfmonkey-<kind>-<time>.pprof`, `-` for stdout), `--text` prints the text form of the non-CPU profiles. The address and the admin key come from `--url` and `--key`, `SURFMONKEY_URL` and `SURFMONKEY_ADMIN_KEY`, or the configuration file (`--config`); `--insecure` skips certificate verification. See [Observability](/operations/observability/#profiling-a-running-server).

## keys

```sh
surfmonkey keys generate                              # a new secret and the security.keys entry carrying its hash
surfmonkey keys generate --name ci --scopes capture   # with a name and scopes filled in
surfmonkey keys generate --json                       # {"key": "sm_…", "hash": "sha256:…", "entry": {...}}
surfmonkey keys hash sm_…                             # hash a secret you already have (or `-` to read it from stdin)
```

```text title="surfmonkey keys generate --name ci --scopes capture"
# API key (shown once; give it to the client, do not store it):
sm_Ls0V-_FmySiot1zx0zz723AgCM4gtlfbRskbR0rwrlI

# security.keys entry for the configuration file:
  - name: ci
    hash: sha256:b66ae0ab999cd765ee86750593dd8e922e6f0edfba6be22e549a54adfc96fafe
    scopes: [capture]
```

Secrets are 32 random bytes with the `sm_` prefix; the configuration keeps only the SHA-256 hash. Keys created this way are read-only in the file and reload on `SIGHUP` or `POST /api/v1/admin/reload`; keys that should be rotated or revoked at run time are better created through `POST /api/v1/admin/keys`. See [Authentication](/api/authentication/#named-keys).

## proxy

```sh
surfmonkey proxy --listen 0.0.0.0:8080 --node render-1=http://10.0.0.11:9876 --node http://10.0.0.12:9876
SURFMONKEY_PROXY_NODES=http://a:9876,http://b:9876 surfmonkey proxy --affinity-cookie surfmonkey_node
```

A small reverse proxy for clusters of a few nodes. Sessions and jobs are routed to the node that holds them (learned from creation responses, or found by asking the nodes), everything else is spread over the ready nodes, and a node that is draining or out of resources is skipped — its refusals are replayed on the next node. Streams and WebSockets pass through.

| Flag | Meaning |
| --- | --- |
| `--listen ADDR` | Address to listen on (default `127.0.0.1:8080`) |
| `--node URL` | A node base URL, repeatable or comma separated; `name=URL` fixes the name, otherwise it is learned from `Surfmonkey-Node`. Also `SURFMONKEY_PROXY_NODES` |
| `--health-interval DUR` | How often `/readyz` of every node is checked (`5s`) |
| `--timeout DUR` | Health check, ownership probe and connect timeout (`3s`) |
| `--affinity-cookie NAME` | Route requests carrying this cookie (the nodes' `server.affinity.cookie`) to the node it names |
| `--retry-body-limit BYTES` | Largest request body kept for a replay on another node (`4194304`) |
| `--tls-cert FILE`, `--tls-key FILE` | Serve TLS |
| `--log-level`, `--log-format` | `info`/`debug`/`warn`/`error`, `text`/`json`/`native` (the platform's own log, see [Native logs](/configuration/logging-metrics-docs/#native-logs)) |

The proxy answers `/_proxy/status` (JSON: nodes, readiness, tracked ids, probes, retries), `/_proxy/healthz` (`200` while any node is reachable) and `/_proxy/readyz` (`200` while any node is ready); `Surfmonkey-Proxy-Node: <name>` on a request pins it to one node. It stops gracefully on `SIGINT`/`SIGTERM`. See [Scaling](/deployment/scaling/#surfmonkey-proxy).

## shot and pdf

```sh
surfmonkey shot https://example.com -o example.png --full --device "iPhone 14 Pro" --wait networkidle
surfmonkey shot https://example.com --width 1440 --height 900 --format jpeg --quality 80 --selector main
surfmonkey pdf https://example.com -o example.pdf --format A4
surfmonkey shot http://localhost:3000 --security.url-policy.allow-localhost=true
```

| Flag | Meaning |
| --- | --- |
| `-o` | Output file (default `screenshot.png` / `page.pdf`) |
| `--device` | Device preset |
| `--wait` | `load` (default), `domcontentloaded`, `networkidle`, … |
| `--format` | Image format (`png`, `jpeg`, `webp`) or paper format (`A4`, `Letter`, …) |
| `--selector` | Capture only this element |
| `--full` | Full page |
| `--width`, `--height` | Viewport |
| `--quality` | JPEG/WebP quality |

Both start a private browser, perform the capture, print a summary line (`url -> file (WxH, bytes, HTTP status, title)`) and exit — handy for cron jobs and quick checks without the server.
