---
title: Conventions
description: Request and response formats, query parameter decoding, binary encodings, compression, conditional requests, response formats, field projection, cursor pagination, idempotency keys and feature detection shared by every endpoint.
sidebar:
  order: 2
keywords: [conventions, json, query parameters, encoding, headers, units, pagination, idempotency, etag, compression, cbor, messagepack, ndjson]
---

## Requests

- Bodies are JSON (`Content-Type: application/json`). Unknown fields are rejected with `400 invalid_argument` — a typo never silently does nothing. Field names are camelCase.
- Bodies are limited to `server.maxBodyBytes` (32 MiB); larger bodies get `413 payload_too_large`. Any other content type than JSON (or `text/plain`) gets `415 unsupported_media_type`.
- The common one-shot endpoints (`screenshot`, `pdf`, `content`, `text`, `metadata`, `links`, …) have **GET variants** that take every field as a query parameter. Nested objects use dots (`viewport.width=800`), maps too (`headers.Authorization=Bearer%20x`), arrays are comma separated (`blockResourceTypes=Image,Font`), booleans accept `true`/`false`/`1`/`0`. When a parameter is repeated the last value wins. `pretty=1` indents JSON responses.
- Optional request bodies (for example `POST …/reload`) may be omitted entirely or sent as `{}`.
- Binary responses are decided by the endpoint and the `encoding` field, not by `Accept`. For JSON responses `Accept` (or `?response=`) may select CBOR or MessagePack instead of JSON, see [Response formats](#response-formats).
- The query keys `fields`, `response`, `stream`, `pretty`, `download` and `encoding` are reserved for the transport and are never request fields.

## Responses

- JSON responses are `application/json; charset=utf-8`. Empty values are usually omitted (`omitempty`), so check for presence rather than `null`.
- Binary endpoints (`screenshot`, `pdf`, `mhtml`, `record`, download files, job results, HAR when requested as a file) return raw bytes with the proper `Content-Type` and `Content-Disposition: inline; filename="…"`. Add `?download=1` to receive `attachment` instead. `encoding=base64` returns the bytes as text; `encoding=json` wraps them in a [`CaptureEnvelope`](/api/endpoints/capture/#schema-captureenvelope).
- Creating a session or page returns `201 Created` with a `Location` header; adding interception rules or init scripts returns `201 Created` with the created objects; job submission returns `202 Accepted` with a `Location` header.
- Every response carries `X-Request-ID` (echoed from the request when present) and `X-Surfmonkey-Duration` (milliseconds); responses that did browser work add a [`Server-Timing`](/operations/observability/#server-timing) breakdown, and requests that carry or start a trace add `X-Trace-ID` and `traceparent`; captures add `X-Surfmonkey-Final-URL`, `X-Surfmonkey-Status`, `X-Surfmonkey-Width` and `X-Surfmonkey-Height`. The full list is in the [headers reference](/reference/headers/).
- With the [render cache](/configuration/cache/) on, the operations whose answers it can keep add `Surfmonkey-Cache` (`hit`, `miss`, `refresh` or `bypass`), and `Age` on a hit. A request steers it with `Cache-Control: no-store`, `no-cache` or `max-age=N`.
- One-shot JSON responses include a `meta` object with the `navigation` result, the results of `actions`, `sessionId`/`pageId` when applicable and `durationMs`.
- Every response carries `Surfmonkey-API-Version: 1`, the major version of the contract; see [Versioning](/api/versioning/).

## Compression

Text and JSON bodies of at least `server.compression.minBytes` (1 KiB) are compressed with Brotli or gzip when the request's `Accept-Encoding` allows it (`br` is preferred at equal quality; `q=0` is honoured). Images, PDFs, archives, SSE streams and multipart streams are never compressed; already encoded responses pass through. Compressed responses carry `Content-Encoding` and `Vary: Accept-Encoding`. `server.compression.level` trades CPU for size (default 5) and `server.compression.enabled: false` turns the feature off, which is the right choice behind a proxy that compresses itself.

## Conditional requests

`GET` responses of up to 8 MiB carry a weak `ETag` derived from the body. Send it back as `If-None-Match` and the server answers `304 Not Modified` with an empty body when the representation is unchanged — the browser work still happens for page endpoints (the page must be read to know whether it changed), so the saving is bandwidth, not time, unless the [render cache](/configuration/cache/) is on and holds the answer, which is then given without opening the page. The reference documents (`/openapi.json`, `/openapi.yaml`, `/api/v1/reference/*`) are served with `Cache-Control: public, max-age=3600` and are always tagged. Other `GET` responses are tagged with `Cache-Control: private, no-cache` (intermediaries revalidate instead of caching) unless `security.secureHeaders` is on — the default — in which case they stay `no-store` and untagged; switch it off, or front the server with a proxy that sets its own policy, when you want conditional requests on page data.

## Response formats

JSON responses can be delivered as CBOR or MessagePack for clients that prefer a binary encoding or that receive many captures in JSON envelopes:

```sh
curl -s -H 'Accept: application/cbor' 'localhost:9876/api/v1/metadata?url=https://example.com' --output metadata.cbor
```

```sh
curl -s 'localhost:9876/api/v1/screenshot?url=https://example.com&encoding=json&response=msgpack' | msgpack-cli decode
```

`?response=cbor|msgpack` overrides `Accept`. Field names, omission rules and number types are identical to the JSON output; the one difference is that the `data` field of capture envelopes (`CaptureEnvelope`, batch results, job results) is emitted as a native byte string instead of base64, flagged by `dataEncoding: "binary"`. Responses carry `Content-Type: application/cbor` or `application/msgpack` and `Vary: Accept`. `GET /api/v1/capabilities` lists the negotiable formats under `transport.responseFormats` (`ndjson` there refers to the streamed batch, below).

### Field projection

`?fields=a,b.c` keeps only the named top-level fields (dotted paths select members of nested objects) of any JSON, CBOR or MessagePack response. Unknown names are ignored. It is a transport feature, so it also applies to list responses — `fields=sessions.id,sessions.name,nextCursor,hasMore` trims a session listing to the essentials — and it never changes what the server computes, only what it sends.

### Streaming batches

`POST /api/v1/batch?stream=true` (or `Accept: application/x-ndjson`) returns results as newline delimited JSON in completion order instead of one document at the end: one `{"kind":"result","result":{…}}` line per operation followed by a final `{"kind":"summary",…}` line. Long batches become consumable incrementally and a slow operation no longer delays the others. The NDJSON stream is compressed like other text responses and flushed after every line.

## Units and formats

| Kind | Convention | Examples |
| --- | --- | --- |
| Durations and timeouts | Milliseconds, integers | `"timeout": 30000`, `"delayMs": 250` |
| Sizes | Bytes | `"resultSize": 184233` |
| Throughput | Bytes per second | `"downloadThroughput": 187500` |
| Timestamps | RFC 3339 in UTC | `"createdAt": "2026-11-18T10:00:00Z"` |
| Cookie expiry | Unix seconds | `"expires": 1767225600` |
| Coordinates and sizes | CSS pixels (not device pixels) | `"clip": {"x": 0, "y": 0, "width": 600, "height": 300}` |
| Colours | `{ r, g, b, a }` with 0–255 channels and 0–1 alpha | `"diffColor": {"r": 255, "g": 0, "b": 128, "a": 1}` |
| URL patterns | Globs with `*` and `?` unless the field says regex | `"urlPattern": "*://*.example.com/*"` |
| Identifiers | Opaque strings with a type prefix | `s_…` sessions, `p_…` pages, `job_…` jobs |

## Pagination and incremental reads

Collections that grow (`GET /api/v1/sessions`, `GET /api/v1/jobs`, a page's `network/requests` and `console`) are paginated with opaque cursors:

```sh
curl -s "localhost:9876/api/v1/jobs?status=succeeded,failed&limit=200"
# {"jobs":[…],"count":200,"hasMore":true,"nextCursor":"MTc2MzE5…"}
curl -s "localhost:9876/api/v1/jobs?status=succeeded,failed&limit=200&cursor=MTc2MzE5…"
```

- `limit` defaults to 100 and is capped at 1000; `nextCursor` is present while `hasMore` is true. Keep the same filters while walking a cursor.
- Cursors are stable under concurrent inserts and deletes: a session created or a job finished while you page is simply included or skipped, never duplicated. A cursor is bound to the ordering of its list (sessions oldest first, jobs newest first, logs by sequence) and expires with the data it points into — a `400 invalid_argument` on a stale cursor means start over.
- Filters narrow before paging: sessions by `q`, `name`, `metadata.<key>`, `createdAfter`/`createdBefore`; jobs by `status`, `type`, `q`, `createdAfter`/`createdBefore`; requests by `url`, `q`, `type`, `method`, `minStatus`/`maxStatus`, `failed`, `since`/`until`; console by `type`, `q`, `since`/`until`.

Console entries, network entries and SSE events also carry a page-wide monotonic `seq`. `after=<seq>` returns only newer entries (the oldest first), which is the cheap way to tail a log, and without `after` or `cursor` the newest `limit` entries are returned. The buffers are bounded (`sessions.maxConsoleEntries`, `sessions.maxNetworkEntries`), so polling is lossless only while they have not wrapped; the SSE stream uses the same numbers as event ids for `Last-Event-ID` resumption.

Bounded lists (`pages`, `downloads`, `reference/*`) return their full content with a `count`.

## Idempotency and retries

- One-shot operations are safe to retry; each attempt uses a fresh context.
- `PUT` endpoints (emulation, cookies, storage, dialog policy, content) replace state and are idempotent. `POST` endpoints that act on a page (`click`, `navigate`, `type`) are not.
- Rate-limited (`429 rate_limited`), quota-exhausted (`429 quota_exceeded`), slot-exhausted, draining, resource-guarded and short-circuited (`503`) responses carry `Retry-After`; honour it with jittered backoff — and note that a quota's `Retry-After` can be hours, so treat `quota_exceeded` as "stop" rather than "retry".
- Every counted operation returns `RateLimit` and `RateLimit-Policy` headers when quotas are on, so a client can pace itself before the `429` ([details](/guides/tenants-and-quotas/#quotas)).
- Every response names the node that produced it in `Surfmonkey-Node`; requests for a session or a job must reach that node in a cluster (a balancer with affinity or `surfmonkey proxy` does it for you, see [Scaling](/deployment/scaling/)).
- Jobs are the right tool when retries of expensive renders must be controlled: submit once, poll the id.

### Idempotency keys

The creating operations — `POST /api/v1/sessions`, `POST …/pages`, `POST /api/v1/jobs` and `POST /api/v1/batch` — accept an `Idempotency-Key` header (any string up to 255 characters, a UUID is customary). A retry with the same key and the same request returns the stored response with `Idempotency-Replayed: true` instead of creating a second session or job:

```sh
curl -s -X POST localhost:9876/api/v1/jobs -H 'Idempotency-Key: 6c0d0d2e-…' -H 'Content-Type: application/json' \
  -d '{"type":"pdf","request":{"url":"https://example.com"}}'
# → 202, Location: /api/v1/jobs/job_…, Idempotency-Key: 6c0d0d2e-…
# same call again → 202, the same job document, Idempotency-Replayed: true
```

Keys are scoped to the API key (or the client IP without authentication) and kept for `server.idempotency.ttl` (24 h). Reusing a key with a different method, path or body is refused with `422 idempotency_key_reused`; a retry that arrives while the first attempt is still running gets `409 idempotency_in_progress` — wait and retry. Only responses up to `server.idempotency.maxBodyBytes` are stored, and `5xx` failures are not stored so that a retry can succeed. Operations marked `x-surfmonkey-idempotent` in the OpenAPI document support the header.

## Time budget of a request

The `timeout` field (milliseconds) bounds the browser work of a request: navigation, waits, actions and the operation itself. It defaults to `server.requestTimeout` (60 s) and is capped by `limits.maxOperationTimeout` (5 min). Waiting for a browser slot (`security.queueTimeout`, 30 s) happens before the budget starts. See [Waiting for pages](/guides/waiting/#how-timeouts-compose).

## Feature detection

Deployments differ: an operator may disable `evaluate`, raw CDP, jobs or the admin API, run without compression, or bundle the headless shell instead of full Chrome. `GET /api/v1/capabilities` (no browser slot, cheap to call once at start-up) describes the running server so a client can adapt instead of failing at the first request:

```json
{
  "apiVersion": 1,
  "jobs": true, "evaluate": true, "rawCdp": false, "admin": true, "events": true,
  "imageFormats": ["png", "jpeg", "webp"],
  "selectorEngines": ["css", "xpath", "text", "role", "testid", "aria", "label", "id", "name", "placeholder", "alt", "title", "nth", "visible"],
  "elementStates": ["attached", "visible", "hidden", "detached", "enabled", "disabled", "selected", "checked", "unchecked"],
  "browser": { "product": "HeadlessChrome/142.0.7444.59", "source": "embedded", "flavor": "chrome-headless-shell", "headless": true, "recording": false, "screencast": true, "taggedPdf": true, "webgpu": false, "extensions": false, "proxyAuthentication": true, "popups": true, "clipboard": true, "coverage": true, "heapSnapshots": true, "storageState": true, "frames": true, "webSocketCapture": true },
  "transport": { "compression": ["gzip", "br"], "responseFormats": ["json", "cbor", "msgpack", "ndjson"], "webSocket": true, "sse": true, "idempotencyKeys": true, "etags": true, "pagination": "cursor", "signedWebhooks": false, "fieldsProjection": true },
  "features": ["selector-engines", "frames", "popups", "websocket-capture", "storage-state", "proxy-auth", "screenshot-mask", "pdf-metadata", "pdf-merge", "html-templates", "font-upload", "coverage", "heap-snapshot", "clipboard", "ime", "service-workers", "cache-storage", "pool-elasticity", "host-rules", "screencast", "websocket-api", "idempotency-keys", "etags", "compression", "cursor-pagination", "signed-webhooks", "job-scheduling", "result-store", "job-persistence", "distributed-jobs", "session-snapshots", "quotas", "circuit-breaker", "cbor", "msgpack", "ndjson-batch", "fields-projection", "cookie-import", "actions-schema", "asyncapi"],
  "resultStore": "memory",
  "jobStore": "sqlite",
  "quotas": { "store": "redis", "daily": 5000, "monthly": 100000 },
  "node": "render-2",
  "affinityCookie": "surfmonkey_node"
}
```

`features` is the list to test by name: a client that needs frame-scoped clicks checks for `"frames"`, one that wants to verify webhooks checks for `"signed-webhooks"`. New flags are added as features ship; a missing flag means the server predates the feature or has it disabled.

## Compatibility

Fields are added in minor releases without notice in the request shape; clients should ignore unknown response fields. Removals are announced in the changelog and preceded by a deprecation period during which the OpenAPI document marks the operation deprecated and its responses carry `Deprecation`, `Sunset` and `Link` headers. The full policy is in [Versioning and deprecation](/api/versioning/).
