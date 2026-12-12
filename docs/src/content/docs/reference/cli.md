---
title: CLI
description: Every command and flag of the surfmonkey binary — serve, version, upgrade, openapi, reference, config, devices, doctor, browser, keys, sessions, jobs, reload, health, profile, proxy, shot, pdf, mcp, completion and man.
sidebar:
  order: 2
keywords: [cli, command line, serve, upgrade, update, doctor, browser, keys, sessions, jobs, reload, health, profile, pprof, proxy, shot, pdf, mcp, model context protocol, config, completion, man page, bash, zsh, fish]
---

```text
surfmonkey [serve] [flags]              Start the HTTP server (the default command)
surfmonkey version                      Print build information
surfmonkey upgrade --check              Check whether a newer release exists (reads the release feed)
surfmonkey openapi [-o file] [--yaml]   Print the OpenAPI document
surfmonkey reference [--json] [-o file] Print every catalogue (devices, actions, error codes, config, …)
surfmonkey config <command>             init, show, validate, env, profiles, schema
surfmonkey devices [query]              List device presets
surfmonkey doctor                       Check the configuration, host, browser and a test render
surfmonkey browser <subcommand>         Inspect or unpack the Chromium build embedded in the binary
surfmonkey health [--url URL]           Probe a running server (exit code 0 when healthy)
surfmonkey proxy --node URL ...         Front several nodes, routing sessions and jobs to the node that holds them
surfmonkey keys <command>               Mint and hash API keys offline, or manage the named keys of a running server
surfmonkey sessions list|kill           List and close the browser sessions of a running server
surfmonkey jobs <command>               List, show, cancel and delete the asynchronous jobs of a running server
surfmonkey reload [--dry-run]           Ask a running server to re-read its configuration
surfmonkey profile <kind> [flags]       Capture a CPU, heap, goroutine or trace profile from a running server
surfmonkey shot <url> [-o file]         Take a screenshot without starting the server
surfmonkey pdf <url> [-o file]          Print a page to PDF without starting the server
surfmonkey extract [url] --field …      Scrape records from a page without starting the server
surfmonkey content [url] [--text]       Print the rendered HTML or the text of a page without starting the server
surfmonkey har [url] [-o file]          Export a HAR of a page load without starting the server
surfmonkey mcp [--url URL]              Run an MCP server for AI agents on standard input and output
surfmonkey completion bash|zsh|fish     Print the shell completion script
surfmonkey man [command] [--dir DIR]    Print or write the manual pages
surfmonkey help [command]               Show help
```

Every command that loads configuration accepts `--config <path>`, `--profile <name>` and any `--<section>.<key>` override, and honours `SURFMONKEY_*` environment variables; the layers are the built-in defaults, the [profile](/configuration/overview/#profiles), the file, the environment and the flags, later ones winning. Exit codes: `0` success, `1` runtime error, `2` usage or configuration error; `upgrade --check` adds `3` for "a newer release exists".

The text of `surfmonkey help <command>` and `surfmonkey <command> -h` (usage, flags, examples, exit status), the [manual pages](#completion-and-man) and the shell completions are all generated from one command table inside the binary, so they cannot disagree with what the command does.

## serve

```sh
surfmonkey serve
surfmonkey serve --config /etc/surfmonkey/config.yaml
surfmonkey serve --server.host 0.0.0.0 --server.port 8080 --security.api-keys key1,key2 --browser.pool-size 2
surfmonkey serve --profile production --config /etc/surfmonkey/config.yaml
```

Starts the browser pool and the HTTP server, logs `surfmonkey listening url=… operations=… auth=…`, and shuts down gracefully on `SIGINT`/`SIGTERM`; `SIGHUP` (or [`surfmonkey reload`](#reload)) re-reads the configuration. On Windows it detects the Service Control Manager and runs as a service when started by it. Aliases: `server`, `run`, `start`.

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
           https://surfmonkey.newfoundcodes.com/project/changelog/#110---2026-12-01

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
surfmonkey config profiles production         # the values --profile production sets
surfmonkey config schema -o config.schema.json
```

`show` (the default without a subcommand) prints the effective configuration after the profile, the file, the environment and the flags, with secrets masked. `env` prints a table with the flag, environment variable, type, default and description of every setting. `profiles [NAME]` lists the [profiles](/configuration/overview/#profiles) with the values each sets and why (`--json` for scripts). `schema` prints the JSON Schema of the configuration file for [editors](/configuration/overview/#editor-support), and `init` writes the `# yaml-language-server: $schema=` line that points them at it.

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
surfmonkey doctor --json --strict       # for CI: machine readable, warnings fail too
surfmonkey doctor --skip-browser        # the host and the configuration only; start nothing
```

```text
[ OK ] config         defaults (no file found)
[ OK ] validate       configuration is valid
[INFO] platform       linux/amd64, Debian GNU/Linux 12 (bookworm), kernel 6.1.0, docker container, 4 CPUs
[WARN] shm            /dev/shm has 64 MiB, 60 MiB free; large pages and several tabs crash renderers when it runs out (use 512 MiB or more)
       fix: start the container with --shm-size=1g (Compose: shm_size: 1gb)
            or set browser.args: ["--disable-dev-shm-usage"] so Chromium keeps its buffers in /tmp instead
[WARN] fonts          2 fonts, but none for Chinese, Japanese, Korean and emoji; those characters render as empty boxes in screenshots and PDFs
       fix: sudo apt-get update && sudo apt-get install -y --no-install-recommends fonts-noto-cjk fonts-noto-color-emoji
[ OK ] embedded       chrome-headless-shell 158.0.8127.36 (linux64), unpacks into /root/.cache/surfmonkey/browser
…
```

Checks, in the order they run:

- the configuration: its source, its validation, the [profile](/configuration/overview/#profiles) in use (for `production`, whether the server would start) and, when `logging.format` is `native`, whether the platform's log can be reached;
- the host: platform and kernel, whether the process runs as root, `/dev/shm` size and free space, whether a test process can create user namespaces (what Chromium's sandbox needs, so a container's seccomp filter or an AppArmor restriction shows up here), AppArmor, the open-file limit, whether the clock follows NTP time, and the fonts available for Latin, Chinese, Japanese, Korean and emoji text;
- the job store: the SQLite database and how many jobs it holds, or the Redis connection and consumer group of a shared queue;
- the browser: the embedded build and where it unpacks (a warning for slim builds, which carry none), the executable that will run and whether it is the bundled or a system one, the launch with its protocol and V8 versions, the sandbox state, whether `browser.hardened` is on, a test render and a test screenshot; when the launch fails a hint names the common causes (missing shared libraries and the packages to install, sandbox restrictions, permissions);
- the exposure: whether API keys are configured, and whether the server binds to a non-loopback address without authentication.

Every `[WARN]` and `[FAIL]` line is followed by `fix:` with the exact command or setting that resolves it. Exit status `1` when a check fails (also on a warning with `--strict`), `0` otherwise; `--json` prints `{"version", "status", "checks": [{"name", "status", "detail", "fix"}]}` instead of the report. Run it as the service user to reproduce the service's environment.

## browser

```sh
surfmonkey browser info                 # embedded version, integrity, unpack directory, what serve would use
surfmonkey browser install [--force]    # unpack now (--force re-unpacks over a valid installation)
surfmonkey browser path                 # print the executable serve would run, unpacking if necessary
surfmonkey browser verify               # check the embedded archive and the unpacked installation, print the archive hashes
surfmonkey browser clean                # remove other unpacked versions and leftover temporary directories
surfmonkey browser lock                 # the pinned version, size and checksums (download and archive) per platform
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

Captures a Go profile from a running server through `/debug/pprof`, which needs the admin scope and `telemetry.pprof.enabled`. Kinds: `cpu`, `heap`, `allocs`, `goroutine`, `block`, `mutex`, `threadcreate`, `trace`. `-o` names the file (default `surfmonkey-<kind>-<time>.pprof`, `-` for stdout), `--text` prints the text form of the non-CPU profiles. It takes the [connection flags](#connection-flags): `--url`, `--key`, `--timeout` and `--insecure`. See [Observability](/operations/observability/#profiling-a-running-server).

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

Secrets are 32 random bytes with the `sm_` prefix; the configuration keeps only the SHA-256 hash. Keys created this way are read-only in the file and reload on `SIGHUP`, `POST /api/v1/admin/reload` or `surfmonkey reload`; keys that should be rotated or revoked at run time are better created on the running server:

```sh
surfmonkey keys list                                          # names, scopes, expiry, last use
surfmonkey keys create reports --scopes capture --expires-in 720h
surfmonkey keys create ci --scopes capture,sessions --hosts "*.example.com" --meta team=qa --quiet   # only the secret
surfmonkey keys update reports --scopes capture --no-expiry
surfmonkey keys rotate reports --grace 1h --quiet             # new secret; the old one works for another hour
surfmonkey keys disable ci                                    # refuse it without deleting it (enable undoes it)
surfmonkey keys revoke ci
```

`list`, `get NAME…`, `create`, `update`, `enable`, `disable`, `rotate` and `revoke` call `/api/v1/admin/keys` with an admin key (see [the connection flags](#connection-flags)); a secret is printed once, when a key is created or rotated. Keys named in `security.keys` belong to the configuration file and are changed there. `surfmonkey keys` without a subcommand shows the help. See [Authentication](/api/authentication/#named-keys).

## sessions

```sh
surfmonkey sessions list                  # open sessions with age, idle time and pages
surfmonkey sessions list --all            # including the short-lived sessions of one-shot requests
surfmonkey sessions kill 3f9a1c 77b2e0    # close sessions by id
surfmonkey sessions kill --all --yes      # close every session
```

Calls `/api/v1/sessions` with an admin key. `kill --all` asks for `--yes` so a stray command cannot close everyone's sessions.

## jobs

```sh
surfmonkey jobs list --status failed --limit 10     # newest first; --type screenshot,pdf; -q text; --limit 0 for all
surfmonkey jobs get 7f3a9c
surfmonkey jobs cancel 7f3a9c 81d2b4                # queued or running jobs
surfmonkey jobs delete 7f3a9c                       # finished jobs and their results
surfmonkey jobs stats                               # queued, running, workers and outcomes
```

Calls `/api/v1/jobs` with an admin key; `list` shows the status, type, age and error of each job, `--json` the server's own documents.

## reload

```sh
surfmonkey reload --dry-run     # validate the configuration and show what would change
surfmonkey reload               # apply it
```

Does what `SIGHUP` does, through `POST /api/v1/admin/reload`, so it works in containers, Kubernetes and on Windows where there is no signal to send: the URL policy, limits, guard thresholds, render cache settings, log level, request sampling, named keys and registered scripts change without dropping sessions, and the answer lists what was applied and what still needs a restart (the profile, the listen address, `browser.poolSize`, …). `--dry-run` applies nothing. See [Reloading the configuration](/operations/reload/).

## Connection flags

`keys` (the run-time verbs), `sessions`, `jobs`, `reload` and `profile` talk to a running server and share these flags:

| Flag | Meaning |
| --- | --- |
| `--url URL` | Server base URL (default `SURFMONKEY_URL`, then the configured listen address) |
| `--key KEY` | Admin API key (default `SURFMONKEY_ADMIN_KEY`, `SURFMONKEY_API_KEY`, then the configuration) |
| `--timeout DURATION` | Request timeout (default `30s`) |
| `--insecure` | Skip TLS certificate verification |
| `--json` | Print the server's JSON instead of a table (not for `profile`, which saves a file) |

On the host that runs the server no flag is needed: the address comes from the configuration (`--config`, `SURFMONKEY_CONFIG` or the discovered file) and so does a plain key, `security.adminKeys` or else `security.apiKeys`, in the file or the environment. A key that exists only as a hash in `security.keys` cannot be recovered, so give those commands `--key` or `SURFMONKEY_ADMIN_KEY`. Exit status `1` when the server refuses the request or cannot be reached.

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
surfmonkey shot http://localhost:3000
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

Both start a private browser, perform the capture, print a summary line (`url -> file (WxH, bytes, HTTP status, title)`) and exit — handy for cron jobs and quick checks without the server. Because they run on your own machine they do not apply the URL policy's private-network block, so `localhost`, private addresses and local files can be captured without a setting.

## extract, content and har

```sh
surfmonkey extract https://example.com --field title=h1 --field 'links[]=a@href'
surfmonkey extract https://example.com/blog --root article --field title=h2 --field 'url=h2 a@href' --limit 10
surfmonkey extract table.html --root tr --field 'name=td:first-child' --field 'n=td:last-child' --format csv -o rows.csv
surfmonkey content https://example.com --wait networkidle -o page.html
surfmonkey content https://example.com --text --selector article
cat page.html | surfmonkey content --html - --text
surfmonkey har https://example.com -o example.har
surfmonkey extract --data @spec.json
```

The one-shot operations of the API as commands, for scripts and pipelines that have no server to call: `extract` is `POST /api/v1/extract` and `content` is `POST /api/v1/content` (`/api/v1/text` with `--text`), both on the [extract endpoints](/api/endpoints/extract/) page, and `har` is `POST /api/v1/har` on the [analyze endpoints](/api/endpoints/analyze/) page. Each starts a private browser and a copy of the API inside the command, sends it the request that its flags describe, prints the answer and exits; nothing listens on a port and nothing is kept afterwards. Because the code of the API is what runs, the request is validated, defaulted and answered as the endpoint does it, error codes included. What the request of an endpoint can say and a flag cannot (`actions`, `cookies`, `proxy`, `templateData`, the other waits) goes in `--data`.

The page is a URL, a host name or the path of a file; `--html FILE` (`-` for standard input) renders HTML instead, and `--base-url` is what its relative links resolve against. `--data JSON` is the whole request, as the endpoint takes it; `--data @FILE` reads it from a file and `--data -` from standard input. The flags override its fields: `--field` replaces `fields` as a whole, `-H` adds to `headers`, and a flag that was not written leaves the field alone. `--data` is read as strictly as the endpoint reads a body, so a field that the request does not have is an error and not a typo that is ignored.

| Flag | Meaning |
| --- | --- |
| `--field SPEC` | `extract`: a value to read from each item, repeatable (see below) |
| `--root SELECTOR` | `extract`: selector of the repeated items; without it the page is one item |
| `--limit N` | `extract`: most items to return |
| `--format FORMAT` | `extract`: `json` (default), `jsonl` or `csv` |
| `--selector SELECTOR` | `content`: print only this element |
| `--text` | `content`: print the visible text instead of the HTML |
| `--text-content` | `content --text`: the `textContent` of the elements, not what is visible |
| `--include-bodies` | `har`: include the bodies of the responses (the HAR can get large) |
| `--frame-selector SELECTOR` | `extract`, `content`: read inside the iframe that the selector matches |
| `-o FILE` | Write the answer to a file instead of standard output |
| `--data JSON`, `--html FILE`, `--base-url URL` | The request, the HTML to render and its base address, as described above |
| `--wait STRATEGY` | `load` (default), `domcontentloaded`, `networkidle`, `networkalmostidle`, `commit` or `none` |
| `--wait-for-selector SELECTOR`, `--delay DURATION` | Wait for an element; wait a little longer after the load |
| `--timeout DURATION` | Navigation timeout (default `server.requestTimeout`) |
| `--device NAME`, `--width PIXELS --height PIXELS` | Device preset; viewport |
| `-H "Name: value"` | Header of the request for the page, repeatable |
| `--fail-on-http-error` | Fail when the page answers with a status of 400 or more |
| `--json` | Print the whole response of the API, with its `meta` (the navigation and the timing), instead of the records, the content or the HAR |

A field is written `NAME=SELECTOR` to read the text of the first match, with the name of an attribute after an `@` to read that instead (`link=a@href`; `html` and `outerHTML` give the markup; relative addresses are made absolute). `NAME[]=SELECTOR` collects every match into a list, and `NAME=xpath:EXPRESSION` takes an XPath, whose attributes are written in the expression (`img=xpath:.//img/@src`). The last `@` that is followed by an attribute name is the separator, so one inside the quotes of an attribute selector (`a[href$="@example.com"]`) is left alone. A field with options (`regex`, `default`, `trim`) is the JSON object of the API, `--field '{"name":"price","selector":".price","regex":"([0-9.]+)","default":"n/a"}'`, and so is a selector with an `@` that you do not mean as a separator.

`extract` prints the records as a JSON array, or with `--format jsonl` one record per line, or with `--format csv` a header row with the fields followed by a row per record, in the order of the fields (lists and objects are written as JSON). `content` prints the content exactly as it is, and adds a final newline only when the output is a terminal. `har` prints the HAR document that tools such as the browsers' developer tools open. With `-o FILE` the data goes to the file and one line to standard output, `url -> file (2 records, 53 bytes, HTTP 200)`, in the manner of `shot` and `pdf`; a page that was rendered from HTML is named by where the HTML came from. Standard output carries the answer and nothing else, so `surfmonkey extract … | jq` is safe; whatever else the process writes goes to standard error.

Like `shot` and `pdf` the commands run on your own machine, so the private-network block of the URL policy is lifted and `localhost`, private addresses and local files can be opened without a setting; the allowed and denied hosts of the configuration still apply. They load the configuration like every command (`--config`, `--profile`, `SURFMONKEY_*`, any `--<section>.<key>`). A configuration that requires keys, as the production profile does, does not lock them out of their own copy of the API: the command makes a key for it that exists as long as the process does.

Exit status: `0` on success; `1` when the page does not load, the browser does not start or the operation fails (including `--fail-on-http-error` on a page that answers `404`); `2` for a mistake in the command line, an invalid configuration, or a request that the API refuses as invalid (`400` or `422`). A failure is printed as `command: detail (code)`, with the page of the [troubleshooting guide](/operations/troubleshooting/) that explains the code on the next line.

## mcp

```sh
surfmonkey mcp
surfmonkey mcp --profile development
surfmonkey mcp --url https://render.example.com --key "$SURFMONKEY_API_KEY"
claude mcp add surfmonkey -- surfmonkey mcp
```

Runs a [Model Context Protocol server](/guides/mcp/) on standard input and output, for an AI agent that starts it as a subprocess (Claude Code, Claude Desktop, Cursor, VS Code and other MCP clients). It offers four tools that are the one-shot operations of the API: `screenshot`, `page_text`, `extract` and `automate`. Without `--url` the command starts a private browser of its own when the first tool call needs it, under the URL policy of the configuration (`--profile development` or `--security.url-policy.allow-localhost=true` opens pages on your machine); nothing listens on a port and nothing is kept after the process ends. With `--url` it is a bridge to a running server and starts no browser. Standard output carries the protocol and nothing else, the log goes to standard error, and the command runs until the client closes standard input or it receives `SIGINT` or `SIGTERM`.

| Flag | Meaning |
| --- | --- |
| `--url URL` | Send the tool calls to the server at `URL` and start no browser (default `SURFMONKEY_URL`) |
| `--key KEY` | API key for that server (default `SURFMONKEY_API_KEY`, then the first of `security.apiKeys`); an admin key is never used |
| `--timeout DURATION` | Longest a single tool call may run, `0` for no limit (`5m`) |
| `--insecure` | Skip TLS certificate verification of the server at `--url` |
| `--max-image-bytes N` | Largest screenshot handed to the agent, `0` for no limit (`5242880`) |
| `--max-text-bytes N` | Longest text handed to the agent in one result, `0` for no limit (`100000`) |
| `--concurrency N` | Tool calls that run at the same time (`4`) |

It also takes `--config`, `--profile` and every `--<section>.<key>` override, which configure the private browser. Exit status `0` when the client closed standard input, `1` when the server could not run, `2` on a usage error. The [MCP guide](/guides/mcp/) shows how to connect each client, what the tools take and return, and what the agent can reach.

## completion and man

```sh
source <(surfmonkey completion bash)                                    # the current bash
surfmonkey completion zsh > "${fpath[1]}/_surfmonkey"                   # zsh, once
surfmonkey completion fish > ~/.config/fish/completions/surfmonkey.fish # fish, once
surfmonkey man sessions | man -l -                                      # read one page
sudo surfmonkey man --dir /usr/local/share/man/man1                     # install every page
```

`completion bash|zsh|fish` prints a script that completes commands, subcommands, flags, the accepted values of enumerated flags (`--profile`, `--format`, …), the paths of file and directory flags, and every `--<section>.<key>` setting once you type more than the dashes; `-o FILE` writes it instead of printing it. `man [command]` prints the manual page of `surfmonkey` or of one command in roff, and `man --dir DIR` writes them all (`surfmonkey.1` and `surfmonkey-<command>.1`).

The `.deb` and `.rpm` packages install the pages and the completions for bash, zsh and fish, and so does the Homebrew formula; the macOS package installs the pages and the zsh completion; the Unix release archives carry `man/` and `completions/` directories for a manual install.
