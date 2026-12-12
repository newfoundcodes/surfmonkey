---
title: Configuration overview
description: Where configuration comes from, how the layers combine, profiles, file discovery, environment variable and flag naming, value syntax, validation and the config CLI.
sidebar:
  order: 1
keywords: [configuration, yaml, environment variables, flags, precedence, validation, profile, production, development, json schema]
---

Surfmonkey runs with sensible defaults and no configuration file. Everything can be changed through a file, environment variables or command line flags, and every setting is documented in the [configuration reference](/reference/configuration/) — generated from the same struct tags the binary uses.

## Layers and precedence

```mermaid
flowchart LR
    D["Built-in defaults<br/>config.Default()"] --> P["Profile<br/>--profile / SURFMONKEY_PROFILE"]
    P --> F["File<br/>--config / SURFMONKEY_CONFIG / discovered"]
    F --> E["Environment<br/>SURFMONKEY_SECTION_KEY"]
    E --> C["Flags<br/>--section.key"]
    C --> V["Validate()"]
    V --> R["Effective configuration<br/>surfmonkey config show"]
```

Later layers override earlier ones **per setting**, so a file can set the browser path while an environment variable adds API keys and a flag changes the port. The profile is optional; see [Profiles](#profiles).

## Profiles

A profile is a named preset of settings that sits **under** the file, the environment and the flags, so it gives a deployment a safe starting point without taking anything away from you. Two exist:

| Setting | `development` | `production` |
| --- | --- | --- |
| `security.urlPolicy.allowLocalhost` | `true` | |
| `logging.level` | `debug` | |
| `browser.hardened` | | `true` |
| `browser.sandboxFallback` | | `false` |
| `security.disableRawCdp` | | `true` |
| `security.egress.thirdPartyCredentials` | | `false` |
| `security.rateLimit.enabled`, `security.rateLimit.perApiKey` | | `true` |
| `limits.maxRedirects` | | `10` |
| `logging.format` | | `json` |
| `logging.audit.enabled` | | `true` |

`development` is for working on your own machine: pages on `localhost` can be opened and the log is verbose. It keeps the default loopback address, so only that machine can use the server, and it needs no API key. `production` is the [hardening checklist](/deployment/hardening/) as one setting, with structured logs and an audit trail, and it **needs authentication**: the server refuses to start without an API key (`security.apiKeys`, `security.keys`, `security.tenants` or a key made with `surfmonkey keys create`) or required client certificates (`server.tls.clientCAs`), and never answers a request that carries no credentials. Whatever the profile sets, the file, the environment and the flags override.

```sh
surfmonkey serve --profile development
SURFMONKEY_PROFILE=production surfmonkey serve --config /etc/surfmonkey/config.yaml
```

```yaml
profile: production        # in the configuration file
logging: { level: warn }   # the file overrides the profile's values
```

The name comes from `--profile`, else `SURFMONKEY_PROFILE`, else the `profile` key of the file. `surfmonkey config profiles [NAME]` lists the profiles with the values each sets and why (`--json` for scripts), `surfmonkey config show` prints the effective result, and `surfmonkey doctor` reports the profile in use and, for `production`, whether the server would start. A profile is read at start: changing it needs a restart, and a [reload](/operations/reload/#what-a-reload-reads) lists it under `restartRequired`.

## The configuration file

YAML or JSON; the extension decides the parser. Sections and keys use camelCase, exactly as in the reference:

```yaml title="surfmonkey.yaml"
server:
  host: 0.0.0.0
  port: 9876
  publicUrl: https://render.example.com
  requestTimeout: 90s
browser:
  path: /usr/bin/chromium
  poolSize: 2
  recycleAfterPages: 500
  defaultViewport: { width: 1366, height: 768, deviceScaleFactor: 1 }
  blockedUrls: ["*://*.doubleclick.net/*"]
sessions:
  max: 64
  defaultTtl: 5m
security:
  apiKeys: ["${SURFMONKEY_KEY_A}", "${SURFMONKEY_KEY_B}"]
  adminKeys: ["${SURFMONKEY_ADMIN_KEY}"]
  maxConcurrentRequests: 12
  urlPolicy:
    blockPrivateNetworks: true
    deniedHosts: ["*.corp.example.com"]
  rateLimit: { enabled: true, requestsPerSecond: 50, burst: 100, perApiKey: true }
limits:
  maxOperationTimeout: 3m
jobs:
  workers: 4
  allowedCallbacks: ["hooks.example.com", "*.internal.example.com"]
logging: { level: info, format: json }
metrics: { enabled: true, path: /metrics }
```

Unknown keys are rejected so typos surface immediately. `${VAR}` expansion is **not** performed by the file loader; put secrets in the environment instead (see below) or in a file with restricted permissions.

### Editor support

The configuration has a [JSON Schema](https://surfmonkey.newfoundcodes.com/config.schema.json), generated from the same structs as the [reference](/reference/configuration/), so it lists every setting with its type, default, allowed values, range and description, flags unknown keys and wrong types as you type, and completes section and key names. Put this comment on the first line of a YAML file and editors with the YAML language server (VS Code with the YAML extension, IntelliJ, Neovim, Helix) pick it up:

```yaml
# yaml-language-server: $schema=https://surfmonkey.newfoundcodes.com/config.schema.json
server:
  port: 9876
```

`surfmonkey config init` writes the line for you, and so do the packaged configuration files. A JSON configuration can name the schema with a `"$schema"` member in editors that support it, or through the editor's own association setting (VS Code: `json.schemas`). Two other sources give the same document:

- `surfmonkey config schema` prints the schema of the binary you are running (`-o config.schema.json` writes it to a file), which is what to use when the installed version is older than the published documentation.
- `GET /config.schema.json` on a running server serves it too, for a server reachable from the editor: `# yaml-language-server: $schema=http://localhost:9876/config.schema.json`.

The schema checks structure, types, enumerated values and numeric ranges; it cannot check what depends on other settings (a TLS certificate path when TLS is on, a key that names a tenant). `surfmonkey config validate` runs the full validation, with the same rules the server applies at start.

### Discovery

With no `--config` flag and no `SURFMONKEY_CONFIG` variable, the server looks for the first existing file among:

1. `./surfmonkey.yaml`, `./surfmonkey.yml`, `./surfmonkey.json`
2. `$XDG_CONFIG_HOME/surfmonkey/config.yaml`
3. `~/.config/surfmonkey/config.yaml`, `~/.surfmonkey.yaml`
4. `/etc/surfmonkey/config.yaml`, `/etc/surfmonkey/config.yml`, `/etc/surfmonkey/config.json`

The packages install their defaults at `/etc/surfmonkey/config.yaml` (Linux), `/usr/local/etc/surfmonkey/config.yaml` (macOS, passed with `--config` by the launch daemon) and `C:\ProgramData\Surfmonkey\config.yaml` (Windows, passed by the service). The start-up log prints which file was used.

`surfmonkey config init` writes a fully commented file with every default:

```sh
surfmonkey config init -o surfmonkey.yaml
```

## Data directory

A few features keep state between restarts: the job database (`jobs.persistence`), the session snapshot file (`sessions.persistence`) and anything else that must outlive the process. They live under `dataDir` (top level, `SURFMONKEY_DATA_DIR`, `--data-dir`), which defaults to the platform's state directory: `$XDG_STATE_HOME/surfmonkey` or `~/.local/state/surfmonkey` on Linux, `~/Library/Application Support/surfmonkey` on macOS and `%LOCALAPPDATA%\surfmonkey\state` on Windows. The packages set it to `/var/lib/surfmonkey` (Linux), `/usr/local/var/lib/surfmonkey` (macOS) and `C:\ProgramData\Surfmonkey\state` (Windows), the container image to `/var/lib/surfmonkey` (declared as a volume). The directory is created with mode `0700`; files in it may contain cookies and other secrets. Each feature can point at its own path instead (`jobs.persistence.path`, `sessions.persistence.path`).

## Environment variables

Every setting maps to `SURFMONKEY_` + the path in upper snake case:

| Path | Variable |
| --- | --- |
| `server.port` | `SURFMONKEY_SERVER_PORT` |
| `browser.defaultViewport.width` | `SURFMONKEY_BROWSER_DEFAULT_VIEWPORT_WIDTH` |
| `security.urlPolicy.blockPrivateNetworks` | `SURFMONKEY_SECURITY_URL_POLICY_BLOCK_PRIVATE_NETWORKS` |
| `security.apiKeys` | `SURFMONKEY_SECURITY_API_KEYS` |

Plus `SURFMONKEY_CONFIG` for the file path. Lists are comma (or semicolon/newline) separated; an empty value clears the list.

```sh
export SURFMONKEY_SERVER_HOST=0.0.0.0
export SURFMONKEY_SECURITY_API_KEYS="$(openssl rand -hex 24),$(openssl rand -hex 24)"
export SURFMONKEY_BROWSER_NO_SANDBOX=true
surfmonkey serve
```

## Flags

Every setting is also a flag: `--` + the path with kebab-case segments. Flags are accepted by every command that loads configuration (`serve`, `doctor`, `openapi`, `shot`, `pdf`, `config show|validate`, and the commands that talk to a running server, which read its address and admin key from it), together with `--config FILE` and `--profile NAME`.

```sh
surfmonkey serve --server.port 8080 --browser.pool-size 2 --security.api-keys key1,key2 --logging.format json
surfmonkey serve --profile development --logging.level info   # a flag beats the profile
```

Boolean flags accept `--flag` or `--flag=false`. `surfmonkey config env` prints the complete table of flags and variables.

## Value syntax

| Type | Accepted values |
| --- | --- |
| duration | Go syntax `30s`, `2m`, `1h30m`, `250ms`; a bare number is milliseconds; JSON files may use numbers (milliseconds) |
| bool | `true`/`false`, `1`/`0`, `yes`/`no`, `on`/`off` |
| int, float | Decimal numbers |
| list | YAML/JSON arrays; comma, semicolon or newline separated strings in env and flags |
| string | As is; quote in YAML when it contains `:` or `#` |

## Validation

Configuration is validated after all layers are applied, and the server refuses to start on errors. Rules include port range, non-empty host, positive timeouts and sizes, `poolSize` between 1 and 64, TTL ordering (`defaultTtl ≤ maxTtl`), TLS cert and key present together, trusted proxies as IPs or CIDRs, API keys at least 8 characters, non-empty allowed schemes, and rate limit values positive when enabled. Check without starting:

```sh
surfmonkey config validate --config /etc/surfmonkey/config.yaml
```

## Inspecting the effective configuration

```sh
surfmonkey config show                # merged result, secrets masked
curl -H "X-API-Key: $ADMIN" localhost:9876/api/v1/admin/config   # same, from a running server
```

API keys, admin keys and proxy credentials are redacted in both.

## Reloading

Configuration is read at start-up. A running server applies the URL policy, the limits, the resource guard thresholds, the render cache settings (`cache.*`), the log level, request sampling, named keys and registered scripts when it receives `SIGHUP` (or a service parameter change on Windows) or `POST /api/v1/admin/reload`, without dropping sessions; `dryRun=true` shows what a reload would change first, and the answer lists the settings that differ but need a restart. `surfmonkey reload [--dry-run]` does the same from a shell, a container or Windows, where there is no signal to send. The [configuration reference](/reference/configuration/) marks every setting that **reloads live**, and [Reloading the configuration](/operations/reload/) has the details.

Everything else requires a restart (`systemctl restart surfmonkey`, `sc stop/start`, `launchctl kickstart -k`, or a rolling restart of containers). In-flight requests get `server.shutdownTimeout` to finish; see [Resilience](/concepts/resilience/#graceful-shutdown).

## Sections

| Section | Covers | Page |
| --- | --- | --- |
| `server` | Listener, timeouts, body limit, proxies, TLS, CORS, public URL, node name, affinity cookie, drain | [Server](/configuration/server/) |
| `browser` | Executable, flags, pool, profile, proxy, defaults for new pages | [Browser](/configuration/browser/) |
| `sessions` | Session and page caps, TTLs, buffers, event subscribers, snapshots across restarts | [Sessions](/configuration/sessions/) |
| `security` | Keys, admin, feature switches, concurrency, URL policy, rate limits, quotas, tenants | [Security](/configuration/security/) |
| `limits` | Sizes, counts, durations enforced per request, resource guards, circuit breaker | [Limits](/configuration/limits/) |
| `jobs` | Job queue, workers, retention, webhooks, persistence, shared queue | [Jobs](/configuration/jobs/) |
| `cache` | The render cache: how long the answers to one-shot requests are kept, how much, and for which operations | [Render cache](/configuration/cache/) |
| `logging`, `metrics`, `docs` | Logs, Prometheus, OpenAPI/docs serving | [Logging, metrics and docs](/configuration/logging-metrics-docs/) |

Each page explains the trade-offs; the [complete reference](/reference/configuration/) lists defaults and descriptions, and [Examples](/configuration/examples/) has ready-made files for common deployments.
