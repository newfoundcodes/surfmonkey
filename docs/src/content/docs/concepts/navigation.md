---
title: Navigation and waiting
description: How a navigation is issued, how lifecycle events are matched to the right loader, how the navigation result is assembled and how explicit waits and timeouts are implemented.
sidebar:
  order: 5
keywords: [navigation, lifecycle events, loader id, networkidle, waits, internals]
---

Browsers do not have a single "page is ready" signal. Surfmonkey implements readiness as a small state machine fed by DevTools events, and exposes it through `waitUntil` and the explicit wait conditions.

## Issuing a navigation

```mermaid
sequenceDiagram
    participant H as Handler
    participant P as Page
    participant L as Listener
    participant B as Chromium
    H->>P: Navigate(options)
    P->>P: validate · policy check · arm override / HTML fulfil
    P->>B: Page.navigate(url, referrer)
    B-->>P: {frameId, loaderId, errorText?}
    Note over P: errorText → 502 navigation_failed<br/>(unless failOnNetworkError=false)
    B-->>L: Fetch.requestPaused (document) → interception pipeline
    B-->>L: Network.requestWillBeSent / responseReceived (document)
    B-->>L: Page.lifecycleEvent {loaderId, init|DOMContentLoaded|load|networkIdle}
    L->>L: record (loaderId, name)
    P->>P: poll lifecycleReached(loaderId, waitUntil)
    P->>P: explicit waits (selector, function, url, timeout)
    P->>P: fill NavigateResult from the document response
    P-->>H: NavigateResult
```

`Page.navigate` returns the **loader id** of the new document. Lifecycle events carry the same id, so the page records them per loader and `waitLifecycle` polls (every 15 ms) until `(loaderId, name)` was seen. Events of the previous document, of iframes, or of a navigation that was superseded cannot satisfy the wait. Chromium guarantees `load` implies `DOMContentLoaded` and `networkIdle` implies `load`, so one event name is enough per wait.

Special cases:

- `commit` is satisfied as soon as the navigation committed (headers received) — useful for status checks.
- `none` skips the lifecycle wait entirely; only the explicit waits run.
- A navigation that turns into a download or a same-document navigation never emits `load`; such cases fall back to the response data and to explicit waits.
- `errorText` set on the `Page.navigate` result (DNS failure, connection refused, blocked by policy → `net::ERR_BLOCKED_BY_CLIENT`) fails the request with `502 navigation_failed` unless `failOnNetworkError: false`, in which case Chromium's error page is rendered and the error text is returned in the result.

## The navigation result

While the page loads, the listener stores the `Network.responseReceived` event whose request is the document of the loader. `fillNavigateResult` turns it into:

| Field | Source |
| --- | --- |
| `url`, `requestedUrl`, `title` | Current frame URL, the URL asked for, `document.title` |
| `status`, `statusText`, `headers`, `mimeType`, `charset` | Document response |
| `remoteIp`, `remotePort`, `protocol` (`h2`, `http/1.1`, `h3`), `fromCache` | Document response |
| `redirects[]` | Every `requestWillBeSent` with a `redirectResponse` for the document request, in order, with status and location |
| `tls` | `securityDetails` of the response: protocol, cipher, issuer, subject, validity, SAN list |
| `errorText` | Network error of the navigation when it failed |
| `timing` | `performance.getEntriesByType('navigation')`, paint entries and the LCP observer, collected by a helper script after the wait |
| `loaderId`, `durationMs` | Bookkeeping |

The same structure appears in `meta.navigation` of every one-shot response, in `CaptureEnvelope.navigation`, in `NavigateResult` responses of session navigations, and in the `details` of navigation errors.

## Explicit waits

After the lifecycle event, `applyPostNavigationWaits` runs `waitForSelector` (attached or visible), `waitForFunction`, `waitForUrl` and `waitForTimeout` in that order. All of them, and the `wait` endpoint/step, go through `waitForResult`:

| Condition | Implementation |
| --- | --- |
| `selector` + `state` | chromedp `WaitReady`/`WaitVisible`/`WaitNotVisible`/`WaitNotPresent`/`WaitEnabled`/`WaitSelected`, which poll the DOM via `DOM.querySelector` and computed styles |
| `function` | `Runtime.evaluate` polled until truthy (`chromedp.Poll`); functions are called, expressions evaluated; `pollingMs` sets the interval |
| `url` | Glob match against the URL maintained by the listener, polled every 50 ms |
| `loadState` | `lifecycleReached` for the **current** loader |
| `text` | A helper script checks `document.body.innerText` |
| `networkIdleMs` | No in-flight requests and no network activity for the duration (listener bookkeeping) |
| `requestPattern` / `responsePattern` | Glob match over the network buffer; the response variant needs a status or failure |
| `delayMs` | A timer |

Conditions are evaluated in that order and the wait completes when all have been met. Each wait is bounded by its `timeout` (default 30 s when the caller gives none), by `limits.maxWaitTimeout`, and by the enclosing operation context.

## Navigation triggered by input

`click`/`submit` with `waitForNavigation` register the expectation before dispatching the event: the page records the current loader id, performs the action, then waits until a **different** loader reaches the requested lifecycle state. `POST …/wait-for-navigation` does the second half for actions you triggered separately (for example a `press` of `Enter`).

## Same-document navigations

History API pushes and hash changes fire `Page.navigatedWithinDocument`, not a new loader. The listener updates the URL and `visited` and publishes a `navigation` event with `sameDocument: true`; `waitForUrl` and the `url` wait condition see the new URL immediately.

## Timeouts

The operation context created in `Page.Do` is the single deadline for a navigation and everything after it. `timeout` on the request (default `server.requestTimeout`, capped by `limits.maxOperationTimeout`) sets it. When it expires, chromedp calls in flight return context errors which are classified as `504 timeout` with a `detail` describing the stage (`timed out waiting for the load event`, `timed out waiting for selector …`). The browser side is not left hanging: the context cancellation sends `Page.stopLoading`-equivalent teardown when the page is disposed, and for sessions the next operation starts from the current state.
