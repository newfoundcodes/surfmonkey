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

Sorted by status. The status of an answer is the one in the table, except for `step_failed`, which has the status of the step that failed.

| Code | Status | Meaning | Retry? |
| --- | --- | --- | --- |
| `invalid_argument` | 400 | Malformed JSON, unknown field, value out of range, missing required field, unknown step type | No — fix the request |
| `unauthorized` | 401 | API key missing or invalid | No |
| `forbidden` | 403 | Admin key required, or a disallowed raw method | No |
| `insufficient_scope` | 403 | The key or token does not hold the scope the operation needs (`capture`, `sessions`, `cdp` or `admin`); `details` name the required and the granted scopes | No — use a key with the scope |
| `url_denied` | 403 | The URL policy refused the URL: scheme, host, private network, credentials in URL, length | No — see [URL policy](/concepts/security-model/#url-policy) |
| `not_found` | 404 | Unknown session, page, job, rule, download or route | No |
| `element_not_found` | 404 | No element matched the selector within the timeout | Maybe — wait for it first |
| `script_not_found` | 404 | No script with that id is registered under `security.scripts.dir`; `GET /api/v1/scripts` lists them | No |
| `unknown_node` | 404 | Answered by [`surfmonkey proxy`](/deployment/scaling/#surfmonkey-proxy): `Surfmonkey-Proxy-Node` names a node it does not have | No |
| `conflict` | 409 | Resource in a conflicting state (recording already running, …) | Maybe — stop the conflicting activity first |
| `session_closed` | 409 | The page or session was closed (TTL, explicit close, browser crash) | Maybe — create a new session |
| `idempotency_in_progress` | 409 | A request with the same `Idempotency-Key` is still running | Yes — after it has finished |
| `result_missing` | 410 | The stored result of a finished job is gone: deleted, its retention ended, or kept in memory by a process that restarted | No — submit the job again |
| `payload_too_large` | 413 | Body exceeds `server.maxBodyBytes` | No |
| `capture_too_large` | 413 | A PDF that has to be held in memory (base64 or JSON output, `metadata`, `info`, a merge, a batch) is larger than `limits.maxResponseBodyBytes`; `details` has `limit` | No — ask for the bytes without metadata and info, or raise the limit: see [Large documents](/configuration/limits/#large-documents) |
| `download_too_large` | 413 | A downloaded file is larger than `limits.maxDownloadBytes` | No — raise the limit, or fetch the file from its own URL |
| `image_too_large` | 413 | The area that the two images of a [comparison](/guides/visual-comparison/) are compared over exceeds `limits.maxImageDiffPixels` | No — compare smaller captures |
| `result_too_large` | 413 | A job's result is larger than `jobs.maxResultBytes`; only in the job document | No |
| `unsupported_media_type` | 415 | The body has another content type than `application/json` (a `+json` type and `text/plain` are accepted too) | No — send `application/json` |
| `javascript_exception` | 422 | Client supplied JavaScript threw; `details` has the message and stack | No |
| `assertion_failed` | 422 | An `assert` step was falsy | No |
| `step_failed` | 422, or the step's | An automation step failed; the answer has the status of the step's own error (422 for a failed `assert` or a script exception, 504 for a timeout, 404 for an element that is not there) and `details` has the step index and that error | Maybe — as the step's error says |
| `idempotency_key_reused` | 422 | The `Idempotency-Key` was already used with a different request body or path | No — use a new key |
| `rate_limited` | 429 | Token bucket exhausted; `Retry-After` set | Yes — after `Retry-After` |
| `too_many_concurrent` | 429 | The client already holds `security.maxConcurrentPerClient` browser slots | Later — when one of its requests finishes |
| `limit_exceeded` | 429 | A capacity limit was hit: sessions, pages, rules, event subscribers, job queue | Later |
| `quota_exceeded` | 429 | The tenant's daily or monthly quota is used up; `details` name the window and `resetAt`, `Retry-After` the seconds until it resets | Later — after `resetAt` |
| `headers_too_large` | 431 | More header fields than `server.maxHeaderCount` allows (the HTTP server itself answers 431 when the headers together exceed `server.maxHeaderBytes`) | No |
| `canceled` | 499 | The client disconnected before the operation finished, or a job was canceled; only visible in logs, batch results and job documents | No — nothing to retry |
| `internal_error` | 500 | Unexpected failure; check the server log with the request id | Maybe |
| `protocol_error` | 500 | The DevTools protocol returned an error for a raw or internal command | Maybe |
| `interrupted` | 500 | A restart cut off a running job that was not put back on the queue; only in the job document | Maybe — submit it again |
| `result_store_error` | 500 | The result store could not keep a job's result; only in the job document | Maybe — check the store, then submit it again |
| `unsupported` | 501 | Feature disabled or unsupported by the browser build | No |
| `evaluate_disabled` | 501 | `security.disableEvaluate` is set | No |
| `cdp_disabled` | 501 | `security.disableRawCdp` is set | No |
| `tokens_disabled` | 501 | Short-lived tokens are off (`security.tokens.enabled`) | No |
| `navigation_failed` | 502 | The browser could not load the page: DNS, TLS, connection reset, blocked | Maybe — transient network errors |
| `http_error` | 502 | The document responded 4xx/5xx and `failOnHttpError` was set | Maybe — when the page is fixed |
| `too_many_redirects` | 502 | The document followed more redirects than `limits.maxRedirects`; `details` carry the chain | No |
| `resource_too_large` | 502 | The document is larger than `limits.maxResourceBytes`; `details` carry `url`, `bytes` and `limit` | No |
| `upstream_unavailable` | 502 | Answered by [`surfmonkey proxy`](/deployment/scaling/#surfmonkey-proxy): the node it chose did not answer | Maybe — look first when the request created something |
| `browser_unavailable` | 503 | No browser process is healthy, or no slot became free within `security.queueTimeout` | Yes — after `Retry-After` |
| `host_circuit_open` | 503 | The circuit breaker holds the target host (`limits.breaker`) after repeated failures, or an administrator closed it; `details` carry `retryAfterMs` | Yes — after `Retry-After` |
| `draining` | 503 | The instance is draining: readiness is off and no new sessions or jobs are accepted | Yes — on another node, or after `Retry-After` |
| `insufficient_resources` | 503 | A resource guard is tripped: free disk, shared memory or browser memory is below its threshold | Yes — after `Retry-After` |
| `quota_unavailable` | 503 | The quota counter (Redis) is unreachable and the server fails closed | Yes — shortly |
| `queue_unavailable` | 503 | The shared job queue (Redis) is unreachable | Yes — shortly |
| `no_nodes` | 503 | Answered by [`surfmonkey proxy`](/deployment/scaling/#surfmonkey-proxy): no node is reachable, or every one refused the request | Yes — after a short wait |
| `node_unavailable` | 503 | Answered by [`surfmonkey proxy`](/deployment/scaling/#surfmonkey-proxy): the node that holds the session or job is unreachable | Maybe — when the node is back, or with a new session on another |
| `timeout` | 504 | The operation exceeded its time budget | Maybe — with a larger `timeout` or a different wait strategy |
| `deadline_exceeded` | 504 | A job's `deadline` passed before it finished; only in the job document | Maybe — with a later deadline |

Some codes never come as the status of an answer. A job that fails carries its code in `error` (`deadline_exceeded`, `interrupted`, `result_too_large`, `result_store_error`, and the codes of the operation it ran), and the proxy sets `"source": "surfmonkey-proxy"` on the problems it answers itself.

The live list is at `GET /api/v1/reference/error-codes` and in the [error code reference](/reference/error-codes/): each entry carries the code, the usual status, `retry` (`no`, `yes`, `later`, `maybe`), a one-line `action` and a `runbook` link to the page with the fix. It lists every code the server and the proxy can answer with, the same ones as this table. Problem documents include the same `runbook` link, plus `traceId` when the request carried or started a trace, so an alert can quote both the request id and the trace id and point straight at the runbook.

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
    G[Jobs & limits] -->|429 limit_exceeded · 404 not_found · 410 result_missing| E
    H[Proxy] -->|502 upstream_unavailable · 503 no_nodes| E
```

Browser errors are classified by `AsError`: chromedp and protocol errors are mapped to the codes above by inspecting their type and message (`net::ERR_*` → `navigation_failed`, context deadline → `timeout`, "could not find node" → `element_not_found`, exception details → `javascript_exception`). Anything unrecognised becomes `protocol_error` or `internal_error` and is logged at error level with the request id.
