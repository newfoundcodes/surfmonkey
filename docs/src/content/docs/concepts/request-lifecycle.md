---
title: Request lifecycle
description: A one-shot request followed from the TCP connection through middleware, authentication, slot acquisition, validation, the ephemeral session, navigation, actions, the operation and the response.
sidebar:
  order: 2
keywords: [request lifecycle, middleware, pipeline, ephemeral session, internals]
---

This page follows `POST /api/v1/screenshot` end to end. Other one-shot operations differ only in the last step; session endpoints skip the session creation and disposal.

## Sequence

```mermaid
sequenceDiagram
    autonumber
    participant C as Client
    participant M as Middleware
    participant R as Route handler
    participant H as Screenshot handler
    participant S as SessionManager
    participant P as Page
    participant B as Chromium

    C->>M: POST /api/v1/screenshot {json}
    M->>M: request id · secure headers · CORS · body limit · metrics in-flight
    M->>R: next
    R->>R: authenticate (api key) · rate limit · acquire browser slot
    R->>H: handler(ctx)
    H->>H: bind JSON strictly · validate navigate options · URL policy check
    H->>S: Create(ephemeral session)
    S->>B: Target.createBrowserContext
    S->>B: Browser.setDownloadBehavior
    H->>P: NewPage
    P->>B: Target.createTarget + attach (listener registered first)
    P->>B: init: lifecycle events, performance, LCP script, viewport, emulation, Fetch.enable (policy)
    H->>P: Navigate(options)
    P->>B: Page.navigate (overrides armed)
    B-->>P: Fetch.requestPaused → policy / override / rules
    B-->>P: lifecycle events (keyed by loaderId)
    P-->>H: NavigateResult
    H->>P: run actions (steps)
    H->>P: Screenshot(options)
    P->>B: prepare (hide, fonts, scroll) · Page.captureScreenshot
    P-->>H: Capture{data, width, height}
    H-->>C: 200 image/png + X-Surfmonkey-* headers
    H->>S: Close(session) → Target.disposeBrowserContext (deferred)
    R->>R: release slot
    M->>M: access log · metrics (status class, latency)
```

## Step by step

### 1. Middleware (`Server.wrap`)

Runs for every request, including unauthenticated infrastructure routes:

- Picks up `X-Request-ID` from the client (≤ 128 chars) or generates one; sets it on the response immediately so even failures carry it.
- Adds the defensive headers when `security.secureHeaders` is on.
- Increments the in-flight gauge; installs a `recover()` that logs the panic with a stack trace and returns `500 internal_error` if nothing was written yet.
- Handles CORS: preflights are answered here; disallowed origins on preflight get `403`, on normal requests simply receive no CORS headers.
- Rejects declared bodies larger than `server.maxBodyBytes` and wraps the body in `http.MaxBytesReader` for undeclared lengths.
- After the handler: records the request counter and latency histogram per route pattern and writes the access log line (health and metrics endpoints are logged only on failure).

### 2. Route handler (`routeHandler`)

Each route is registered with an `openapi.Op` whose flags drive this stage:

- **Authentication** unless `NoAuth`: extracts the key from the configured header, `Authorization: Bearer`, or `api_key` (if enabled), compares it in constant time, and for `Admin` routes checks the admin keys or the loopback fallback.
- **Rate limiting** when enabled: token bucket keyed by client IP or API key; `429 rate_limited` with `Retry-After`.
- **Browser slot** when `Heavy`: a buffered channel of `security.maxConcurrentRequests` tokens. Waiting is bounded by `security.queueTimeout` and by the client's context; the wait time is observed in a histogram.
- Calls the handler and turns any returned error into a problem document (`writeError`), logging 5xx at error level and 502/504 at warn level.

### 3. Handler (`handleScreenshot` → `withPage`)

- **Binding.** `c.Bind` decodes JSON with `DisallowUnknownFields`; GET variants decode query parameters into the same struct with dotted paths.
- **Validation.** `prepareNavigation` (`internal/api/prepare.go`) checks what the request says about loading the page: a `waitForFunction` is refused when client JavaScript is disabled, `browser.ValidateNavigateOptions` checks URL/HTML exclusivity and shape, the values of `waitUntil` and `method` and lengths and counts against the limits, and the URL policy runs on `url` (and on `baseUrl` for HTML). The timeout is checked against `limits.maxOperationTimeout`, and the emulation (client scripts, registered scripts by id) by `prepareEmulation` in the same file. These checks happen **before** any browser resource is used so bad requests are cheap. Every way of loading a page calls the same two functions (a one-shot request, a new session with a `url`, a new page, the navigate route and the navigate step), so the same input gets the same answer from each.
- **Context.** A context with the request timeout plus a small grace period bounds the whole operation and is cancelled when the client disconnects.

### 4. Ephemeral session

`withPage` asks the session manager for an ephemeral session (not listed to users, counted in admin views). The manager picks the least loaded healthy instance, creates a browser context (`Target.createBrowserContext` with `disposeOnDetach` and the request's proxy if any), sets the download directory and schedules disposal when the handler returns — successful or not.

When the request carries `sessionId`, the existing session is used instead and the page is kept or closed according to `keepPage`/`pageId`.

### 5. Page creation

`NewPage` creates a target in the context, attaches to it with a context derived from the instance context (not the request!), registers the event listener **before** the first command, then runs `init`: lifecycle events on, performance domain on, the LCP observer injected into every new document, default viewport, server defaults → session emulation → page emulation, and `Fetch.enable` when the URL policy is active. Every emulation option maps to one or more CDP commands (`Emulation.*`, `Network.*`, `Browser.setPermission`, `Page.addScriptToEvaluateOnNewDocument`).

### 6. Navigation

`Navigate` arms the one-shot document override (method/body/headers) or the HTML fulfilment, records the expected lifecycle wait, issues `Page.navigate`, and waits for the lifecycle event of the resulting loader id, then runs the explicit waits. The returned `NavigateResult` is assembled from the document's `Network.responseReceived` event (status, headers, remote address, protocol, TLS) and the redirect chain. [Navigation and waiting](/concepts/navigation/) has the details.

### 7. Actions

If the request has `actions`, `runSteps` executes them sequentially with the same per-step dispatch as `/automate`. Results are attached to `meta.actions`; a failing non-optional step aborts the request with `step_failed`, which has the status of the step's own error (`422` for a failed assertion, `504` for a timeout) and the step index in `details`.

### 8. The operation

`Screenshot` runs under `Page.Do`: prepares the page (hide/remove/highlight selectors, disable animations, wait for fonts, scroll to bottom, delay), computes the clip for element captures from the element's rectangle, and calls `Page.captureScreenshot` with `captureBeyondViewport` and the requested format. Image dimensions are read from the PNG/JPEG/WebP header without decoding the whole image.

### 9. Response

`c.Capture` writes the bytes with content type, `Content-Disposition`, the `X-Surfmonkey-*` headers and `Content-Length`; `encoding=base64` and `encoding=json` change the body. Deferred functions then close the ephemeral session (disposing the context and its pages), release the slot and log the request.

## Where time goes

A typical cold request spends a few milliseconds in the HTTP layer, 20–50 ms creating the context and page, the rest navigating and capturing. The `X-Surfmonkey-Duration` header and the `durationMs` fields split the picture; the `surfmonkey_http_request_duration_seconds` and `surfmonkey_browser_slot_wait_seconds` histograms show the aggregate. Slot waits are the first thing to look at when latency climbs under load — see [Concurrency and limits](/concepts/concurrency-and-limits/).
