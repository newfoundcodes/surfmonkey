---
title: Errors
description: The problem+json error format, every error code with its HTTP status, what is retryable and how to handle failures in clients.
sidebar:
  order: 4
keywords: [errors, problem details, rfc 9457, status codes, retry, troubleshooting]
---

Every error is an [RFC 9457](https://www.rfc-editor.org/rfc/rfc9457) problem details document with `Content-Type: application/problem+json`:

```json
{
  "type": "https://surfmonkey.newfoundcodes.com/errors/navigation_failed",
  "title": "Bad Gateway",
  "status": 502,
  "detail": "navigation to https://does-not-exist.invalid/ failed: net::ERR_NAME_NOT_RESOLVED",
  "instance": "/api/v1/screenshot",
  "code": "navigation_failed",
  "requestId": "4d1c8a2f9e7b",
  "traceId": "4bf92f3577b34da6a3ce929d0e0e4736",
  "runbook": "https://surfmonkey.newfoundcodes.com/operations/troubleshooting/#captures",
  "details": {
    "url": "https://does-not-exist.invalid/",
    "requestedUrl": "https://does-not-exist.invalid/",
    "errorText": "net::ERR_NAME_NOT_RESOLVED",
    "durationMs": 48
  }
}
```

| Field | Meaning |
| --- | --- |
| `type` | URI identifying the error class: `https://surfmonkey.newfoundcodes.com/errors/<code>`, which resolves to the code's row in the [error code reference](/reference/error-codes/) |
| `title` | The HTTP status text |
| `status` | HTTP status code |
| `detail` | Human readable explanation of this occurrence — for logs, not for matching |
| `instance` | Request path |
| `code` | **Stable machine readable code** — match on this |
| `requestId` | Same value as the `X-Request-ID` header; quote it when asking for help |
| `traceId` | The OpenTelemetry trace id of the request, the same value as the `X-Trace-ID` header. Present when [tracing](/operations/observability/#tracing-with-opentelemetry) is enabled or the caller sent a sampled `traceparent` |
| `runbook` | A link to the page that explains the code and what to do about it |
| `details` | Optional structured data: the navigation result, a JavaScript exception with stack, the step index that failed, limit values |

Stack traces of the server are never included. The browser's own error text (`net::ERR_*`) is.

## Codes

| Code | Status | Meaning | Retry? |
| --- | --- | --- | --- |
| `invalid_argument` | 400 | Malformed JSON, unknown field, value out of range, missing required field, unknown step type | No — fix the request |
| `unauthorized` | 401 | API key missing or invalid | No |
| `forbidden` | 403 | Admin key required, or a disallowed raw method | No |
| `url_denied` | 403 | The URL policy refused the URL: scheme, host, private network, credentials in URL, length | No — see [URL policy](/concepts/security-model/#url-policy) |
| `not_found` | 404 | Unknown session, page, job, rule, download or route | No |
| `element_not_found` | 404 | No element matched the selector within the timeout | Maybe — wait for it first |
| `conflict` | 409 | Resource in a conflicting state (recording already running, …) | Depends |
| `session_closed` | 409 | The page or session was closed (TTL, explicit close, browser crash) | Create a new session |
| `payload_too_large` | 413 | Body exceeds `server.maxBodyBytes` | No |
| `capture_too_large` | 413 | A PDF that has to be held in memory (base64 or JSON output, `metadata`, `info`, a merge, a batch) is larger than `limits.maxResponseBodyBytes`; `details` has `limit` | No — ask for the bytes without metadata and info, or raise the limit: see [Large documents](/configuration/limits/#large-documents) |
| `javascript_exception` | 422 | Client supplied JavaScript threw; `details` has the message and stack | No |
| `assertion_failed` | 422 | An `assert` step was falsy | No |
| `step_failed` | 422 | An automation step failed; `details` has the step index and its error | Depends |
| `rate_limited` | 429 | Token bucket exhausted; `Retry-After` set | Yes, after `Retry-After` |
| `too_many_concurrent` | 429 | The client already holds `security.maxConcurrentPerClient` browser slots | Yes, when one of its requests finishes |
| `limit_exceeded` | 429 | A capacity limit was hit: sessions, pages, rules, job queue, subscribers | Yes, later |
| `internal_error` | 500 | Unexpected failure; check the server log with the request id | Maybe |
| `protocol_error` | 500 | The DevTools protocol returned an error for a raw or internal command | Depends |
| `unsupported` | 501 | Feature disabled or unsupported by the browser build | No |
| `evaluate_disabled` | 501 | `security.disableEvaluate` is set | No |
| `cdp_disabled` | 501 | `security.disableRawCdp` is set | No |
| `navigation_failed` | 502 | The browser could not load the page: DNS, TLS, connection reset, blocked | Maybe — transient network errors |
| `http_error` | 502 | The document responded 4xx/5xx and `failOnHttpError` was set | Depends |
| `browser_unavailable` | 503 | No browser process is healthy, or no slot became free within `security.queueTimeout` | Yes, after `Retry-After` |
| `timeout` | 504 | The operation exceeded its time budget | Maybe — with a larger `timeout` or a different wait strategy |
| `canceled` | 499 | The client disconnected before the operation finished (only visible in logs and batch results) | — |

The live list is at `GET /api/v1/reference/error-codes` and in the [error code reference](/reference/error-codes/): each entry carries the code, the usual status, `retry` (`no`, `yes`, `later`, `maybe`), a one-line `action` and a `runbook` link to the page with the fix. Problem documents include the same `runbook` link, plus `traceId` when the request carried or started a trace, so an alert can quote both the request id and the trace id and point straight at the runbook.

## Handling errors in clients

```js
const res = await fetch(url, { method: 'POST', headers, body });
if (!res.ok) {
  const problem = await res.json();
  switch (problem.code) {
    case 'rate_limited':
    case 'browser_unavailable':
      await sleep(Number(res.headers.get('Retry-After') ?? 1) * 1000);
      return retry();
    case 'timeout':
      return retryWith({ timeout: 90000, waitUntil: 'domcontentloaded' });
    case 'url_denied':
    case 'invalid_argument':
      throw new Error(`bad request ${problem.requestId}: ${problem.detail}`);
    case 'session_closed':
      return recreateSessionAndRetry();
    default:
      throw new Error(`${problem.code} (${problem.status}) ${problem.detail} [${problem.requestId}]`);
  }
}
```

- Match on `code`; `detail` wording may change between versions.
- Log `requestId` and search for it in the server logs (`requestId=` attribute) to see the full story of a request.
- `details.navigation` on `navigation_failed`, `http_error` and `timeout` tells you how far the page got (final URL, status, redirects, `errorText`).
- Batch results and automation steps embed the same problem documents under `error`, so one error handler serves all three styles.

## Where errors come from

```mermaid
flowchart LR
    A[Middleware] -->|413 payload_too_large<br/>500 internal_error| E((problem+json))
    B[Route handler] -->|401 · 403 · 429 rate_limited<br/>503 browser_unavailable| E
    C[Binding & validation] -->|400 invalid_argument| E
    D[URL policy] -->|403 url_denied| E
    F[Browser engine] -->|404 element_not_found · 409 session_closed<br/>422 javascript_exception · 502 navigation_failed<br/>504 timeout · 500 protocol_error| E
    G[Jobs & limits] -->|429 limit_exceeded · 404 not_found| E
```

Browser errors are classified by `AsError`: chromedp and protocol errors are mapped to the codes above by inspecting their type and message (`net::ERR_*` → `navigation_failed`, context deadline → `timeout`, "could not find node" → `element_not_found`, exception details → `javascript_exception`). Anything unrecognised becomes `protocol_error` or `internal_error` and is logged at error level with the request id.
