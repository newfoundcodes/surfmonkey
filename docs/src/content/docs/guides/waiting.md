---
title: Waiting for pages
description: Choose the lifecycle event that completes a navigation, add explicit waits for selectors, functions, URLs, text, requests and responses, and understand how timeouts compose.
sidebar:
  order: 7
keywords: [waitUntil, networkidle, load event, wait for selector, wait for function, timeouts, navigation]
---

Pages are rarely "done" at a single, obvious moment. Surfmonkey separates **when a navigation completes** (`waitUntil`) from **what else must be true** before an operation runs (explicit waits), and bounds both with timeouts.

## Navigation: `waitUntil`

| Value | Completes when | Use for |
| --- | --- | --- |
| `load` (default) | The `load` event fired | Classic server-rendered pages |
| `domcontentloaded` | HTML parsed, `DOMContentLoaded` fired | Text extraction where images do not matter |
| `networkidle` | No network connections for 500 ms after `load` | Single page applications, dashboards |
| `networkalmostidle` | At most 2 connections for 500 ms | Pages with persistent analytics/long polling |
| `commit` | Response headers received, navigation committed | Fast status checks, redirects, headers |
| `none` | Immediately after the navigation was issued | Combine with explicit waits |

Internally Surfmonkey enables `Page.setLifecycleEventsEnabled` and matches lifecycle events against the **loader id** of the navigation it issued, so an event from the previous document or from a frame cannot be mistaken for the one you are waiting for. For `html` renders and `networkidle` on pages that never go quiet, `timeout` is the safety net.

## Explicit waits on navigation requests

Every navigation (one-shot bodies, `POST …/navigate`, the `navigate` step) accepts:

```json
{
  "url": "https://app.example.com",
  "waitUntil": "domcontentloaded",
  "waitForSelector": "table.results tbody tr",
  "waitForVisible": true,
  "waitForFunction": "document.querySelectorAll('table.results tbody tr').length >= 10",
  "waitForUrl": "https://app.example.com/results*",
  "waitForTimeout": 200,
  "timeout": 30000
}
```

They run after the lifecycle event, in this order: `waitForSelector` (optionally visible), `waitForFunction` (polled until truthy), `waitForUrl` (glob on the current URL), `waitForTimeout` (fixed delay). All of them share the remaining `timeout`.

## The `wait` endpoint and step

For finer control, sessions expose `POST …/pages/{pageId}/wait` and scripts have the `wait` step, both taking `WaitOptions`:

```json
{ "selector": ".toast", "state": "visible", "timeout": 5000 }
{ "selector": ".spinner", "state": "hidden" }
{ "selector": ".modal", "state": "detached" }
{ "text": "Order confirmed" }
{ "function": "window.app && window.app.ready === true", "pollingMs": 50 }
{ "url": "*/checkout/complete*" }
{ "loadState": "networkidle" }
{ "networkIdleMs": 1000 }
{ "requestPattern": "*/api/orders*" }
{ "responsePattern": "*/api/orders*" }
{ "webSocketUrl": "wss://*.example.com/live" }
{ "webSocketMessage": "*\"type\":\"ready\"*", "webSocketDirection": "received", "afterSeq": 1200 }
{ "selector": "#price", "state": "visible", "frameSelector": "iframe.widget" }
{ "delayMs": 750 }
```

| Field | Waits until |
| --- | --- |
| `selector` + `state` | An element matching the selector is `attached` (default), `visible`, `hidden`, `detached`, `enabled`, `disabled`, `selected`, `checked` or `unchecked`; `frameSelector`/`frameId` scope the selector to a frame (see [Selectors and frames](/guides/selectors-and-frames/)) |
| `text` | The visible text of the page contains `text` (case-insensitive) |
| `function` | The expression (or function) is truthy, re-evaluated every `pollingMs` (browser default when omitted) |
| `url` | The page URL matches the glob |
| `loadState` | The current document reached `load`, `domcontentloaded`, `networkidle`, … |
| `networkIdleMs` | No requests in flight and no network activity for this long |
| `requestPattern` / `responsePattern` | The network log contains a request / a completed response whose URL matches the glob |
| `webSocketUrl` | A WebSocket whose URL matches the glob has completed its handshake |
| `webSocketMessage` (+ `webSocketDirection`, `afterSeq`, `webSocketUrl`) | A frame whose payload contains or glob-matches the text was sent or received, optionally on one connection, in one direction and only counting frames newer than `afterSeq` |
| `delayMs` | A fixed delay elapsed |

Several conditions in one object are checked one after another, in the order of the table, and the wait ends when **all** of them have been satisfied. Element and function conditions are polled *inside* the page every 50 ms (one round trip for the whole wait rather than one per poll), the others are evaluated against the page's buffers as events arrive. The result reports the last `condition` that completed, how long the wait took and the current `url`. Waits default to 30 seconds when no `timeout` is given and are capped by `limits.maxWaitTimeout` (2 minutes by default).

## Waiting for navigations caused by input

Clicking a link or submitting a form starts a navigation that your next command may race with. Two tools avoid that:

```json
{ "type": "click", "selector": "a.next", "waitForNavigation": true, "waitUntil": "load" }
```

```sh
P=localhost:9876/api/v1/sessions/$SID/pages/$PID
curl -X POST $P/wait-for-navigation -H 'Content-Type: application/json' -d '{"waitUntil":"networkidle","timeout":10000}'
```

`waitForNavigation` on `click` and `submit` registers the wait *before* dispatching the event, so even very fast navigations are observed. `POST …/wait-for-navigation` waits for the next navigation to complete; call it after an action that you expect to navigate (for example a `press` of `Enter`).

## How timeouts compose

```mermaid
flowchart LR
    R["Request timeout<br/>(timeout field, default server.requestTimeout, max limits.maxOperationTimeout)"] --> N["Navigation + lifecycle event"]
    R --> W["Explicit waits<br/>(each ≤ limits.maxWaitTimeout)"]
    R --> A["Actions<br/>(per step timeout)"]
    R --> O["Operation<br/>(capture, extraction, …)"]
    Q["Browser slot queue<br/>security.queueTimeout"] -.before.-> R
```

- The request first waits for a **browser slot** (up to `security.queueTimeout`, 30 s). A `503 browser_unavailable` means no slot became free; the browser never saw the request.
- The operation then runs under a deadline derived from `timeout` (default `server.requestTimeout`, 60 s; capped by `limits.maxOperationTimeout`, 5 min). Everything — navigation, waits, actions, capture — shares it.
- Exceeding it yields `504 timeout`; the `detail` text names what was being waited for (for example `timed out waiting for selector .chart`).
- Clients that disconnect cancel the operation (`499 canceled` in the logs).

## Patterns that work

- **SPA with a loading spinner:** `waitUntil: "domcontentloaded"`, then `wait` for the spinner to be `hidden` and the content to be `visible`.
- **Infinite scroll:** `scrollToBottom` with `scrollDelayMs`, or a `scroll` step loop with a `wait` on `networkIdleMs`.
- **Charts and canvases:** `waitForFunction` on an application flag, or `waitForTimeout` after `networkidle` as a last resort.
- **Redirect chains and login bounces:** `waitForUrl` with a glob of the final destination.
- **Pages that never go idle:** avoid `networkidle`; use `networkalmostidle` or a `wait` with `requestPattern`/`responsePattern` on the request you actually care about.
