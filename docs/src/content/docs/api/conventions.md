---
title: Conventions
description: Request and response formats, query parameter decoding, binary encodings, units, pagination of logs, headers and idempotency rules shared by every endpoint.
sidebar:
  order: 2
keywords: [conventions, json, query parameters, encoding, headers, units]
---

## Requests

- Bodies are JSON (`Content-Type: application/json`). Unknown fields are rejected with `400 invalid_argument` — a typo never silently does nothing. Field names are camelCase.
- Bodies are limited to `server.maxBodyBytes` (32 MiB); larger bodies get `413 payload_too_large`.
- The common one-shot endpoints (`screenshot`, `pdf`, `content`, `text`, `metadata`, `links`, …) have **GET variants** that take every field as a query parameter. Nested objects use dots (`viewport.width=800`), maps too (`headers.Authorization=Bearer%20x`), arrays are comma separated (`blockResourceTypes=Image,Font`), booleans accept `true`/`false`/`1`/`0`. When a parameter is repeated the last value wins. `pretty=1` indents JSON responses.
- Optional request bodies (for example `POST …/reload`) may be omitted entirely or sent as `{}`.
- `Accept` is not negotiated; the response format is decided by the endpoint and the `encoding` field.

## Responses

- JSON responses are `application/json; charset=utf-8`. Empty values are usually omitted (`omitempty`), so check for presence rather than `null`.
- Binary endpoints (`screenshot`, `pdf`, `mhtml`, `record`, download files, job results, HAR when requested as a file) return raw bytes with the proper `Content-Type` and `Content-Disposition: inline; filename="…"`. Add `?download=1` to receive `attachment` instead. `encoding=base64` returns the bytes as text; `encoding=json` wraps them in a [`CaptureEnvelope`](/api/endpoints/capture/#schema-captureenvelope).
- Creating a session or page returns `201 Created` with a `Location` header; adding interception rules or init scripts returns `201 Created` with the created objects; job submission returns `202 Accepted` with a `Location` header.
- Every response carries `X-Request-ID` (echoed from the request when present) and `X-Surfmonkey-Duration` (milliseconds); captures add `X-Surfmonkey-Final-URL`, `X-Surfmonkey-Status`, `X-Surfmonkey-Width` and `X-Surfmonkey-Height`. The full list is in the [headers reference](/reference/headers/).
- One-shot JSON responses include a `meta` object with the `navigation` result, the results of `actions`, `sessionId`/`pageId` when applicable and `durationMs`.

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

## Logs and incremental reads

Console entries, network entries and SSE events carry a page-wide monotonic `seq`. List endpoints accept `after=<seq>` to return only newer entries and `limit` to bound the size, which makes incremental polling cheap and lossless as long as the buffers (`sessions.maxConsoleEntries`, `sessions.maxNetworkEntries`) have not wrapped. The SSE stream uses the same numbers as event ids for `Last-Event-ID` resumption.

Lists that can be large (`sessions`, `pages`, `jobs`, `downloads`, `reference/devices`) return their full content with a `count`; filters (`status`, `type`, `category`, `q`) narrow them. There is no cursor pagination — these collections are bounded by configuration.

## Idempotency and retries

- One-shot operations are safe to retry; each attempt uses a fresh context.
- `PUT` endpoints (emulation, cookies, storage, dialog policy, content) replace state and are idempotent. `POST` endpoints that act on a page (`click`, `navigate`, `type`) are not.
- Rate-limited (`429`) and slot-exhausted (`503`) responses carry `Retry-After`; honour it with jittered backoff.
- Jobs are the right tool when retries of expensive renders must be controlled: submit once, poll the id.

## Time budget of a request

The `timeout` field (milliseconds) bounds the browser work of a request: navigation, waits, actions and the operation itself. It defaults to `server.requestTimeout` (60 s) and is capped by `limits.maxOperationTimeout` (5 min). Waiting for a browser slot (`security.queueTimeout`, 30 s) happens before the budget starts. See [Waiting for pages](/guides/waiting/#how-timeouts-compose).

## Compatibility

Fields are added in minor releases without notice in the request shape; clients should ignore unknown response fields. Removals are announced in the changelog and preceded by a deprecation period during which the OpenAPI document marks the operation or field as deprecated.
