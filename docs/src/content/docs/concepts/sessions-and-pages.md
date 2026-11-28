---
title: Sessions and pages
description: Browser contexts as sessions, tabs as pages, the event listener and ring buffers behind the console, network, dialog and download logs, SSE fan-out, TTLs and the reaper.
sidebar:
  order: 5
keywords: [sessions, pages, browser context, event listener, ring buffer, sse, ttl, reaper, internals]
---

## Sessions are browser contexts

A Chromium **browser context** is an isolated profile inside one process: separate cookies, cache, storage, permissions, and optionally its own proxy. Surfmonkey's `Session` wraps exactly one context:

```mermaid
flowchart LR
    SM["SessionManager<br/>map[id]*Session · reaper"] --> S1["Session s_…<br/>contextId · TTL · options · metadata · download dir"]
    SM --> S2["Session (ephemeral)"]
    S1 --> P1["Page p_…"]
    S1 --> P2["Page p_…"]
    S2 --> P3["Page"]
    P1 --> T1[("target / tab")]
    P2 --> T2[("target / tab")]
    P3 --> T3[("target / tab")]
```

`SessionManager.Create`:

1. Enforces `sessions.max` (counting ephemeral sessions too) and clamps the TTL to `sessions.maxTtl`.
2. Picks an instance and calls `Target.createBrowserContext` with `disposeOnDetach: true` and `proxyServer`/`proxyBypassList` when the session has its own proxy.
3. Creates the per-session download directory and sets `Browser.setDownloadBehavior` (`allowAndName`, events on) for the context.
4. Registers the session with `createdAt`, `lastActivity` and `expiresAt`.

`Session.Close` marks the session closed, closes each page, disposes the context (`Target.disposeBrowserContext`) and removes the download directory. Closing is idempotent and safe to call from the reaper, from a crash handler and from the API concurrently.

### TTL and the reaper

Every call that reaches a session through the API calls `Touch`, which moves `expiresAt` to now + TTL. The reaper goroutine wakes every `sessions.reapInterval`, closes expired sessions and logs them. `PATCH /sessions/{id}` with `ttl` changes the window; `POST …/touch` only resets it. Ephemeral sessions use the default TTL as a safety net and are normally disposed by the request that created them long before it expires.

## Pages are tabs with a listener

A `Page` wraps one CDP target (a tab) and everything the server knows about it.

### Attaching

```go
pctx, cancel := chromedp.NewContext(instanceCtx,
    chromedp.WithExistingBrowserContext(session.contextID),
    chromedp.WithNewWindow(false),
    chromedp.WithListener(page.onEvent))
go func() { attached <- chromedp.Do(pctx) }()   // first command binds the tab to pctx
select { case err := <-attached: … case <-timer: … case <-ctx.Done(): … }
```

Two details matter. The listener is registered **in the context options**, so no event is missed between target creation and the first command. And the first command runs with the page's own long-lived context; the *request* only bounds how long we wait for it. Binding the tab to a request context would tear the tab down when the request ends — a bug that manifested as every later command hanging, and the reason this is an invariant.

### `init`

Enables lifecycle events and the `Performance` domain, injects the LCP observer script into every new document, applies the default viewport, then layers emulation (server defaults, session, page) and finally enables `Fetch` interception when the URL policy is active. See [Request lifecycle](/concepts/request-lifecycle/#5-page-creation).

### The event listener

`onEvent` receives every CDP event of the target on chromedp's event goroutine. It must never block or panic (a deferred `recover` logs and continues) and does only bookkeeping:

| Event | Effect |
| --- | --- |
| `Runtime.consoleAPICalled`, `Runtime.exceptionThrown`, `Log.entryAdded` | Append a `ConsoleEntry` to the console ring buffer; publish `console`/`exception` |
| `Network.requestWillBeSent` | Create/replace a `NetworkEntry` (handles redirects by linking `redirectedFrom`); track in-flight requests; publish `request` |
| `Network.responseReceived` | Fill status, headers, MIME type, remote address, protocol, cache flags; remember the **document response** for the navigation result; publish `response` |
| `Network.loadingFinished`, `Network.loadingFailed` | Sizes, timing, `failed`/`canceled`/`blockedReason`; remove from in-flight; publish `requestFinished`/`requestFailed` |
| `Page.lifecycleEvent` | Record `(loaderId, name)`; wake waiters; publish `lifecycle` |
| `Page.frameNavigated`, `Page.navigatedWithinDocument` | Update the current URL and loader id; append to `visited`; publish `navigation` |
| `Page.frameAttached`, `Page.frameDetached` | Maintain the frame tree; publish `frame` |
| `Page.javascriptDialogOpening` | Answer according to the dialog policy (accept/dismiss, prompt text) **asynchronously**; record a `DialogEntry`; publish `dialog` |
| `Fetch.requestPaused`, `Fetch.authRequired` | Hand off to the interception pipeline on a new goroutine |
| `Browser.downloadWillBegin`, `Browser.downloadProgress` (browser level, routed by context) | Track `DownloadEntry` state; publish `download` |
| `Target.targetCrashed` | Mark the page dead with reason "target crashed" |
| `Tracing.dataCollected`, `Tracing.tracingComplete` | Collect trace chunks |

### Buffers

Console, network and dialog records live in fixed-size ring buffers (`sessions.maxConsoleEntries`, `sessions.maxNetworkEntries`, `sessions.maxDialogEntries`). Each record carries a monotonic `seq` from a page-wide counter, which is what `after=` filters and SSE ids use. Network entries are also indexed by request id so later events update the right record in O(1). `DELETE …/console` and `DELETE …/network/requests` clear the buffers without touching sequence numbers, so `after` cursors stay valid.

### SSE fan-out

[0003](/concepts/decisions/0003-sse-and-websocket/) records why events are Server-Sent Events and what the session WebSocket is for.

`Subscribe` returns a buffered channel (`sessions.eventBufferSize`); at most `sessions.maxEventSubscribers` per page. `publish` does a non-blocking send to every subscriber and drops events for slow consumers rather than slowing the listener. When the page closes, channels are closed and the handler emits the `closed` event. The HTTP handler adds a `hello` event, optional replay from the buffers and 15-second keep-alive comments. [Streaming events](/guides/events/) covers the client side.

### Serialising operations

`Page.Do(ctx, timeout, fn)`:

1. Returns `409 session_closed` immediately if the page is dead.
2. Acquires the page mutex, but gives up when the caller's context ends while waiting (`504 timeout` with "waiting for the page to become available").
3. Re-checks liveness, touches the session, derives an operation context bounded by the timeout *and* the tab context, runs `fn`, counts errors, and converts a cancellation that happened because the caller gave up into `timeout`/`canceled` codes.

Because of (2), a slow operation on a page never blocks the server — only other callers of that page, and only as long as they are willing to wait.

### Death

`markDead(reason)` flips an atomic flag, records the reason, closes subscribers and removes the page from its instance. Dead pages are reported with `closed: true` and the reason, and remain addressable (so clients can read the reason) until the session is closed.

## Ephemeral versus explicit

| Aspect | Ephemeral (one-shot) | Explicit (`/sessions`) |
| --- | --- | --- |
| Created by | `withPage` for each request | `POST /api/v1/sessions` |
| Listed in `GET /sessions` | No (admin sees them) | Yes |
| TTL | `sessions.defaultTtl` (safety net) | `ttl` / `sessions.defaultTtl` |
| Closed by | Deferred call at the end of the handler | `DELETE`, TTL, crash, shutdown |
| Pages | One, closed with the session (unless `keepPage`) | Up to `sessions.maxPagesPerSession` |
| Counted in `sessions.max` | Yes | Yes |

Both share every mechanism above, which is why a bug fix or a feature in the page layer lands in all request styles at once.
