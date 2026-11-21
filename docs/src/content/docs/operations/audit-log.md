---
title: Audit log
description: The append-only record of authenticated actions — who rendered which site, created or revoked which key, downloaded what — separate from request logs, with its format, what is and is not recorded, rotation, shipping and example queries.
sidebar:
  order: 6
keywords: [audit log, audit trail, who did what, compliance, json lines, key usage, security logging]
---

Request logs answer *what happened to the server*; the audit log answers *who did what with it*. It is a separate, append-only file of JSON lines, one per authenticated action, written after the response was sent so it never slows a request down, and it never contains a secret. Turn it on with [`logging.audit`](/configuration/logging-metrics-docs/#audit-log):

```yaml
logging:
  audit:
    enabled: true
    path: /var/log/surfmonkey/audit.log
```

## What a line looks like

```json
{"time":"2026-11-21T09:12:33.418Z","node":"render-1","requestId":"2b1f378a28043b89",
 "actor":{"name":"ci-renderer","kind":"key","tenant":"acme","scopes":["capture"]},
 "client":"10.20.0.7","action":"screenshot","method":"POST","path":"/api/v1/screenshot",
 "status":200,"targets":["https://example.com/pricing"],"bytesIn":184,"bytesOut":48213,"durationMs":1830}
```

| Field | Meaning |
| --- | --- |
| `time`, `node`, `requestId` | When, on which instance (`server.nodeName`), correlating with the request log and the `X-Request-ID` header |
| `actor.name`, `actor.kind` | Who: a named key (`key`), a flat key (`legacy`, named `key:<digest>`), a tenant key (`tenant`), a short-lived token (`token`, with `token: true` and the minting key's name), a client certificate identity (`mtls`), a loopback admin (`loopback`) or nobody (`anonymous`, only on servers without keys) |
| `actor.tenant`, `actor.scopes`, `actor.admin` | The tenant the caller belongs to and what it was allowed to do |
| `client` | The client address, honouring `server.trustedProxies` |
| `action` | The operation id from the OpenAPI document (`screenshot`, `createSession`, `pageNavigate`, `jobResult`, …) or an administrative event: `key.create`, `key.update`, `key.rotate`, `key.revoke`, `reload` |
| `method`, `path`, `status`, `error` | The HTTP shape of the request and the error code when it failed (`url_denied`, `insufficient_scope`, …) |
| `targets` | Every URL the request asked the browser to load: navigations, redirect targets, pages opened with a session, job requests, webhook callbacks |
| `session`, `page`, `job` | The objects acted on |
| `bytesIn`, `bytesOut`, `durationMs` | Size of the request and of what left the server, and how long it took |
| `fields` | Event-specific details, such as the key name and scopes of a `key.create` |

Refused requests are recorded too: a `401` with `actor.kind: anonymous` and `error: unauthorized` is a probe, a `403 insufficient_scope` is a key used beyond its grant, a `403 url_denied` is someone reaching for an address the policy forbids. Spikes of any of them are worth an alert.

## What is recorded

Every administrative action, every browser operation (one-shot renders, session and page actions, jobs), every request that is not a `GET`, and downloads of results and files. Plain reads — listings, status, health, the reference endpoints — are left out so the log stays a record of actions rather than of traffic; `includeReads: true` records them as well. Unauthenticated infrastructure endpoints (`/health`, `/metrics`, `/docs`, …) are never recorded.

Secrets never appear: keys are named, tokens are marked, request bodies are not copied. Target URLs are copied as sent, so a client that puts a token in a URL it asks the browser to visit has put it in the audit log as well — the same caveat as for request logs.

## Rotation, shipping, retention

The file is created with mode 0600 and rotated by size (`maxSizeMb`, keeping `maxFiles` numbered copies `audit.log.1 … .N`); no external rotation is needed and no signal is understood. With `stdout: true` lines also go to standard output (or only there, with no `path`), which is how a container hands them to its log driver — mixed with the request log, distinguishable by the `actor` field. Ship the file with whatever collects your logs (Vector, Fluent Bit, Promtail, an agent of your SIEM): it is newline-delimited JSON, flushed per line, and `Dropped` write failures are counted and logged as a warning rather than blocking requests.

On a cluster every node writes its own file with its `node` name; the `requestId` ties a line to the node's request log. Keep audit files longer than request logs — a year is a common requirement — and off the rendering host when the host itself is in scope of an incident.

## Example queries

```sh
# Which sites did key ci-renderer render today?
jq -r 'select(.actor.name=="ci-renderer" and .targets) | .targets[]' audit.log | sort | uniq -c | sort -rn

# Every administrative change, with who made it
jq -c 'select(.action | startswith("key.") or . == "reload") | {time, actor: .actor.name, action, fields}' audit.log

# Keys used from an address they never used before (join with yesterday's set)
jq -r '[.actor.name, .client] | @tsv' audit.log | sort -u

# Refused requests by reason
jq -r 'select(.status >= 400) | .error' audit.log | sort | uniq -c

# Bytes served per tenant
jq -r 'select(.actor.tenant) | [.actor.tenant, .bytesOut] | @tsv' audit.log | awk '{b[$1]+=$2} END {for (t in b) print t, b[t]}'
```

The key records themselves keep the last use (`lastUsedAt`, `lastUsedFrom`, `lastUsedOp`) and are listed by `GET /api/v1/admin/keys`; the audit log is where the history before that lives.
