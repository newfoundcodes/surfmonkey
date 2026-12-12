---
title: Reloading the configuration
description: Change the URL policy, limits, resource guard thresholds, render cache settings, log level, request sampling, named keys and registered scripts on a running server with SIGHUP, surfmonkey reload or POST /api/v1/admin/reload, preview a change with dryRun, and see which settings still need a restart.
sidebar:
  order: 7
keywords: [reload, hot reload, SIGHUP, systemctl reload, surfmonkey reload, kubernetes, admin reload, dryRun, restart required, profile, log level, url policy, limits, sampling, configuration change]
---

A running server applies the settings an operator changes most often **without a restart and without dropping a session**: who may be navigated to, how big a request may be, when the resource guards trip, whether and how long answers are kept, how chatty the log is. Everything else still needs a restart, and the server tells you which is which instead of leaving you to guess.

| Reloads live | Takes effect |
| --- | --- |
| [`security.urlPolicy`](/configuration/security/) | The next URL check: navigations, redirects and frames (in pages that are already open too), render and webhook URLs. A page that is already loaded keeps its content. |
| [`limits`](/configuration/limits/), except the circuit breaker and the guard's switch and interval | The next request. A request in flight finishes with the limits it started with. |
| `limits.guards` thresholds (`minFreeDiskBytes`, `minFreeDiskPercent`, `minFreeShmBytes`, `maxBrowserRssMb`, `paths`) | At once: the reload takes a sample, so a guard that a new threshold trips (or clears) shows in `/readyz` immediately, not at the next interval. |
| [`cache`](/configuration/cache/) | At once. A new TTL or bound applies to the answers that are held, switching the cache off or taking an operation off its list drops the answers that are no longer allowed, and a reload that changes the URL policy or the limits drops every answer. |
| `logging.level` | At once, for every log line that follows. |
| `logging.sampling` | The next request. |
| `security.keys` and the keys file | At once. A key removed from the file stops working; a key added starts working. |
| Registered scripts in `security.scripts.dir` | At once: the directory is read again on every reload. |

These need a restart, and a reload reports them under `restartRequired` without applying them: `limits.breaker`, `limits.guards.enabled`, `limits.guards.interval` (the circuit breaker and the guard's sampler are built when the server starts), and every setting outside the table: listen address, TLS, `browser.*`, `sessions.*`, `jobs.*`, tenants, quotas, rate limits, telemetry, `logging.format`, `logging.file` and the audit log. The [configuration reference](/reference/configuration/) marks each setting that **reloads live**.

## Triggering a reload

| How | Where |
| --- | --- |
| `systemctl reload surfmonkey`, `kill -HUP <pid>` | Linux and macOS: the process receives `SIGHUP` |
| `surfmonkey reload` | Any platform, including containers, Kubernetes and Windows; needs an admin key from `--key`, `SURFMONKEY_ADMIN_KEY` or, for a plain key in the configuration (`security.adminKeys`, else `security.apiKeys`), nothing at all |
| `POST /api/v1/admin/reload` | Any platform; needs an admin key. This is the request `surfmonkey reload` sends |
| `sc control Surfmonkey paramchange` | The Windows service, which has no signals: a parameter change is its `SIGHUP` |

```sh
surfmonkey reload                                                   # on the host that runs the server
surfmonkey reload --url https://render.example.com --key "$ADMIN"   # from anywhere
curl -s -X POST -H "X-API-Key: $ADMIN" localhost:9876/api/v1/admin/reload | jq .   # what the command sends
```

The command prints the same lists as a table (`--json` for the server's own document) and exits `1` when the server refuses the request. On the host that runs the server it finds the address and a plain key in the configuration it would start with, so it needs no flags; keys that exist only as hashes (`security.keys`) cannot be recovered, so give it `--key` or `SURFMONKEY_ADMIN_KEY` for those. It is the one to use in a container, where there is no host shell to send `SIGHUP` from.

```json
{
  "keys": 3,
  "scripts": 5,
  "config": "/etc/surfmonkey/config.yaml",
  "applied": [
    { "path": "limits.maxBatchSize", "old": 25, "new": 50 },
    { "path": "logging.level", "old": "info", "new": "debug" },
    { "path": "security.urlPolicy.allowedHosts", "old": ["*.example.com"], "new": ["*.example.com", "*.example.org"] }
  ],
  "restartRequired": [
    { "path": "server.shutdownTimeout", "old": "20s", "new": "60s" }
  ],
  "warnings": ["server.shutdownTimeout changed in the configuration and needs a restart to take effect"]
}
```

`applied` lists the settings that changed and are in force now; `restartRequired` lists the ones in the file that differ from what the server runs with, which keeps running with its old values until the next restart (and is listed again by every reload until then). Lists of objects and secrets (`security.keys`, `security.tenants`, passwords, webhook secrets) are reported as changed without their values.

The same information is in the log, one line per reload, and the audit log records a `reload` event with the key that made the request and the paths that changed:

```text
level=INFO msg=reloaded keys=3 scripts=5 config=/etc/surfmonkey/config.yaml applied=3 restartRequired=1 settings=limits.maxBatchSize,logging.level,security.urlPolicy.allowedHosts
level=WARN msg="server.shutdownTimeout changed in the configuration and needs a restart to take effect"
```

## Preview a change first

`surfmonkey reload --dry-run`, or `POST /api/v1/admin/reload?dryRun=true`, loads and validates the configuration and answers exactly as a reload would, but applies nothing. Use it as the last step of a deployment pipeline, or to see what a half-edited file would do:

```sh
surfmonkey reload --dry-run
curl -s -X POST -H "X-API-Key: $ADMIN" 'localhost:9876/api/v1/admin/reload?dryRun=true' | jq '{dryRun, applied: [.applied[].path], restartRequired: [.restartRequired[].path]}'
```

`surfmonkey config validate` checks a file offline before it reaches the server; the preview adds what only the running server knows: the environment it started with and what it runs with now.

## A bad configuration changes nothing

The server builds the new configuration and checks all of it, the scripts directory and the keys included, before it swaps anything. A file with a YAML error, a value that fails validation (`logging.level: loud`), an unreadable secret reference, a script that does not fit `limits.maxScriptLength` or a key in the file that clashes with one made through the API answers `400 invalid_argument` with the reason, logs it, and leaves every running setting as it was: a configuration is applied whole or not at all. `dryRun` runs the same checks.

```text
level=ERROR msg="reload refused" source=SIGHUP error="the configuration was not reloaded and nothing was changed: invalid configuration: logging.level must be one of debug, info, warn, error; got \"loud\""
```

A signal has no response to carry the error, so watch the log (or send the API request instead) when a reload matters.

## What a reload reads

The configuration is built the way it was at start: the same file (`--config`, `SURFMONKEY_CONFIG` or the discovered one), then environment variables, then command line flags, then `file:` and `exec:` secret references, which are resolved again. Two consequences follow:

- **The environment is the one the process started with.** A new value in `/etc/default/surfmonkey` or a changed Kubernetes `env` entry is not seen by a running process; only a restart picks it up. Edit the configuration file for changes you want to reload.
- **A setting given as a flag or environment variable wins over the file, as it always does.** Changing the same key in the file then makes no difference, and the reload shows no change for it.

- **A profile is chosen at start.** Changing `profile` in the file needs a restart, and a reload lists it under `restartRequired`. The settings the new profile would change that reload live (`logging.level`, `security.urlPolicy`, `limits`) are applied meanwhile, and the others wait, so preview a profile switch with `surfmonkey reload --dry-run` and roll the deployment rather than reload it.

`GET /api/v1/admin/config` shows the configuration the server runs with now, secrets masked: the start-up configuration plus every reload applied since. Compare it with the file to see what is waiting for a restart.

## Containers and Kubernetes

A mounted ConfigMap or Secret is updated on disk by the kubelet after a delay; nothing in the pod re-reads it by itself. Reload from outside once the file has changed:

```sh
# the command is in the image (the distroless one has no shell, so `kill -HUP 1` is not an option there)
kubectl exec deploy/surfmonkey -- surfmonkey reload --dry-run
kubectl exec deploy/surfmonkey -- surfmonkey reload --key "$ADMIN"   # or let it read a plain key from the pod's environment
docker exec surfmonkey surfmonkey reload
# or, from anywhere that can reach the admin port
surfmonkey reload --url https://surfmonkey.example.com --key "$ADMIN"
# the signal still works where the image runs surfmonkey under tini
docker kill --signal=HUP surfmonkey
```

With several replicas, send the reload to each one (a headless service or the pod list gives the addresses); a reload is local to the node that receives it, and a node that has not been reloaded keeps running with its old settings, which `GET /api/v1/admin/config` on that node shows. For settings that need a restart, roll the deployment as usual: [rolling restarts drain sessions](/deployment/upgrading/) first.

## What a reload does not do

- It does not close or touch sessions, pages, jobs or webhook deliveries. A session created under an old URL policy keeps its pages; its next navigation is checked against the new policy.
- It does not restart the browser. Settings under `browser` and `sessions` need a restart, and so do anything that shapes the listener or TLS.
- It does not undo anything: reloading an older file puts the older values back, the way it applied the newer ones.
