---
title: Sessions and pages
description: Keep a browser context alive across requests, open multiple pages, navigate and inspect them, change emulation on the fly and clean up with TTLs.
sidebar:
  order: 8
keywords: [sessions, pages, browser context, stateful, ttl, navigation history, frames]
---

A **session** is an isolated Chromium browser context: its own cookie jar, local and session storage, cache, permissions, optional proxy and download directory. A **page** is a tab inside a session. One-shot requests create and dispose an *ephemeral* session behind the scenes; the sessions API gives you the same machinery with a lifetime you control.

## Creating a session

```sh
curl -s -X POST localhost:9876/api/v1/sessions -H 'Content-Type: application/json' -d '{
  "name": "checkout-smoke-test",
  "ttl": 900000,
  "proxy": "socks5://proxy.internal:1080",
  "emulation": { "device": "Pixel 7", "locale": "en-GB", "timezone": "Europe/London" },
  "dialogPolicy": { "action": "dismiss" },
  "acceptDownloads": true,
  "recordNetwork": true,
  "recordConsole": true,
  "metadata": { "ticket": "SHOP-1234" },
  "url": "https://shop.example.com/"
}' | jq .
```

```json
{
  "session": {
    "id": "s_8f1c2e…", "name": "checkout-smoke-test",
    "createdAt": "…", "lastActivity": "…", "expiresAt": "…", "ttlMs": 900000,
    "pageCount": 1, "pages": ["p_4a9b…"], "instance": 0, "browserContextId": "…",
    "proxy": "socks5://proxy.internal:1080", "metadata": { "ticket": "SHOP-1234" }
  },
  "page": { "id": "p_4a9b…", "sessionId": "s_8f1c2e…", "url": "https://shop.example.com/", "title": "Shop", "viewport": { "width": 412, "height": 915 } },
  "navigation": { "url": "https://shop.example.com/", "status": 200, "…": "…" }
}
```

- `ttl` is the **idle** time in milliseconds before the session is reaped (default `sessions.defaultTtl` = 10 min, capped by `sessions.maxTtl` = 2 h). Every request that touches the session resets it; `POST …/touch` does so without side effects; `PATCH` changes `name`, `ttl` and `metadata`.
- `url` (or `openPage: true`) opens a first page immediately so you get a page id in the same round trip. A `url` that cannot be loaded (not absolute, or refused by the URL policy) is refused with `400` or `403` before the session is created.
- `emulation` applies to every page of the session; pages can add their own.
- `recordNetwork` / `recordConsole` (default on) control the per-page buffers (`sessions.maxNetworkEntries`, `sessions.maxConsoleEntries`).
- The response carries a `Location` header pointing at the new session.

Capacity: `sessions.max` concurrent sessions (32) and `sessions.maxPagesPerSession` pages each (16). Exceeding either returns `429 limit_exceeded`, as does `browser.maxPagesPerBrowser` (64 open pages per Chromium process) once the [pool](/concepts/browser-pool/) cannot grow any further.

### Proxies with authentication

```json
{
  "name": "geo-check",
  "proxy": "http://proxy.vendor.example:8080",
  "proxyCredentials": { "username": "customer-42", "password": "…" },
  "url": "https://whatismyip.example/"
}
```

Per-session proxies accept credentials either in `proxyCredentials` or embedded in the URL (`http://user:pass@host:port`). They are never passed to Chromium on the command line: the user name and password are stripped from the proxy flag and answered to `407 Proxy-Authentication-Required` challenges from inside the session, so they do not appear in process listings, logs or `GET /api/v1/sessions` (the `proxy` field is redacted to `http://user:***@host:port`). This works for HTTP and HTTPS proxies; Chromium does not support authentication for SOCKS proxies, so a SOCKS5 proxy must be reachable without credentials (or through a local authenticated forwarder). Requires the `proxyAuthentication` capability.

### Seeding and exporting state

```sh
S=localhost:9876/api/v1/sessions/$SID

# Log in once, then save everything a later session needs
curl -s "$S/storage-state?origins=https://api.example.com" > state.json
# … days later, start where you left off
curl -s -X POST localhost:9876/api/v1/sessions -H 'Content-Type: application/json' \
  -d "{\"name\": \"resume\", \"storageState\": $(cat state.json), \"url\": \"https://app.example.com/\"}"
```

`storageState` on creation and `PUT …/storage-state` on a live session import cookies and `localStorage`; `GET …/storage-state` exports them. The format is the one Playwright's `storageState()` writes and `browser.newContext({ storageState })` reads, so state files can move between a Playwright test suite and Surfmonkey in both directions. Details and the per-page storage endpoints are in [Cookies and storage](/guides/cookies-and-storage/#storage-state).

## Pages

```sh
S=localhost:9876/api/v1/sessions/$SID

# open another page, with its own emulation and an initial navigation
NEW=$(curl -s -X POST $S/pages -H 'Content-Type: application/json' -d '{
  "emulation": { "colorScheme": "dark" },
  "navigate": { "url": "https://shop.example.com/cart", "waitUntil": "networkidle" }
}' | jq -r .page.id)

curl -s $S/pages | jq '.pages[] | {id, url, title}'
curl -s $S/pages/$NEW | jq .
curl -X POST $S/pages/$NEW/bring-to-front
curl -X DELETE $S/pages/$NEW
```

A page summary (`GET …/pages/{pageId}`) shows the current URL and title, viewport, how many console entries, requests, dialogs and downloads are buffered, whether interception is active and how many rules exist. `GET …/info` goes deeper (document state, counts, user agent, timezone, colour scheme…), `GET …/url` and `GET …/title` return just those values and `GET …/frames` the frame tree with ids you can pass to `evaluate` and to every element operation as `frameId` (see [Selectors and frames](/guides/selectors-and-frames/)).

### Popups and new tabs

Windows that a page opens — `window.open`, `target="_blank"` links, OAuth consent windows — are adopted as pages of the same session the moment they appear, with `openerId` pointing at the page that opened them. They inherit the session's emulation, get their own console and network buffers, and can be driven with every page endpoint:

```sh
BEFORE=$(curl -s $S/pages/$PID | jq .popupCount)
curl -s -X POST $S/pages/$PID/click -H 'Content-Type: application/json' -d '{"selector":"text=Sign in with ACME"}'
POPUP=$(curl -s -X POST $S/pages/$PID/popups/wait -H 'Content-Type: application/json' -d "{\"after\": $BEFORE, \"timeout\": 10000}" | jq -r .id)

curl -s -X POST $S/pages/$POPUP/fill -H 'Content-Type: application/json' -d '{"selector":"#email","value":"ada@example.com"}'
curl -s -X POST $S/pages/$POPUP/click -H 'Content-Type: application/json' -d '{"selector":"button[type=submit]"}'
curl -s $S/pages/$PID/popups          # still open popups of the page, oldest first
```

`popups/wait` returns as soon as more than `after` popups have been opened (use the `popupCount` of the page summary taken before the click, so a window that opens before the wait is issued is not missed), and `GET …/popups` lists the open ones. The same exists as a `waitForPopup` step in automation scripts. Popups count against `sessions.maxPagesPerSession`; a popup that the page closes itself disappears like any closed page. The SSE stream and the WebSocket report each adoption as a `popup` event.

## Navigating

```sh
P=$S/pages/$PID
curl -s -X POST $P/navigate -H 'Content-Type: application/json' \
  -d '{"url":"https://shop.example.com/search?q=lamp","waitUntil":"networkidle","waitForSelector":".results"}' | jq '{url, status, durationMs}'
curl -s -X POST $P/reload -H 'Content-Type: application/json' -d '{"ignoreCache":true}'
curl -s -X POST $P/back
curl -s -X POST $P/forward
curl -s $P/history | jq '{current: (.entries[] | select(.current) | .url), visited}'
curl -s -X POST $P/history/goto -H 'Content-Type: application/json' -d '{"entryId": 3}'
curl -s -X POST $P/stop
```

`navigate` takes every navigation field described in [Rendering HTML and custom requests](/guides/rendering-html/) and [Waiting for pages](/guides/waiting/), returns a `NavigateResult` and records the URL in `visited`. `PUT …/content` with `{"html": …}` replaces the current document in place without a network request; use `navigate` with `html` + `baseUrl` when the document needs a specific origin.

## Working with the page

Everything from the one-shot API exists per page, minus the navigation fields:

| Area | Endpoints |
| --- | --- |
| Capture | `screenshot`, `pdf`, `mhtml`, `content`, `text` |
| DOM | `dom/query`, `dom/extract`, `dom/find`, `dom/rect`, `dom/hide`, `dom/style`, `dom/metadata`, `dom/links`, `dom/images`, `dom/tables`, `dom/forms`, `dom/structured-data`, `dom/seo`, `dom/headings`, `dom/fonts` |
| Input | `click`, `type`, `fill`, `press`, `hover`, `focus`, `blur`, `clear`, `scroll`, `scroll-into-view`, `check`, `uncheck`, `submit`, `select`, `upload`, `drag`, `tap`, `mouse`, `keyboard`, `actions` |
| Waits | `wait`, `wait-for-navigation` |
| Emulation | `emulation`, `viewport`, `device`, `user-agent`, `headers`, `geolocation`, `timezone`, `locale`, `media`, `network-conditions`, `cpu-throttling`, `javascript`, `credentials`, `permissions`, `blocked-urls` |
| Network | `network/requests`, `network/requests/{id}`, `…/body`, `network/har`, `network/intercept`, `network/cache/clear` |
| State | `cookies`, `storage/{area}`, `storage/{area}/{key}`, `storage/clear-origin` |
| Observability | `console`, `dialogs`, `dialogs/policy`, `downloads`, `events` (SSE), `performance`, `accessibility`, `tracing/*`, `recording/*` |
| Scripting | `evaluate`, `scripts`, `cdp` |

The dedicated guides cover each area: [Input](/guides/input/), [Network interception](/guides/network-interception/), [Cookies and storage](/guides/cookies-and-storage/), [Events](/guides/events/), [Diagnostics](/guides/diagnostics/), [Raw DevTools](/guides/raw-cdp/).

## Sessions in one-shot requests

One-shot endpoints accept `sessionId` and `pageId`, which lets you mix styles: use the rich one-shot request bodies while keeping state between calls.

```json
{ "sessionId": "s_8f1c2e…", "url": "https://shop.example.com/orders", "fullPage": true, "keepPage": true }
```

- With `sessionId` only, a new page is opened in that session (sharing cookies and storage), used and closed. `keepPage: true` keeps it and returns its id (`meta.pageId` or the `X-Surfmonkey-Page` header).
- With `sessionId` and `pageId`, the existing page is used in place; `url` becomes optional (omit it to capture the current document).

## Lifecycle and cleanup

```mermaid
stateDiagram-v2
    [*] --> Active: POST /sessions
    Active --> Active: any request / POST touch\n(resets idle timer)
    Active --> Closed: DELETE /sessions/{id}
    Active --> Closed: idle > ttl (reaper)
    Active --> Closed: browser process crashed
    Active --> Closed: server shutdown
    Closed --> [*]: context disposed, pages gone,\ndownloads deleted
```

- The reaper runs every `sessions.reapInterval` (30 s) and closes sessions whose `expiresAt` passed. Requests to a closed session get `404 not_found` (unknown id) or `409 session_closed` (page known but gone).
- Closing a session disposes the browser context: cookies, storage and cache vanish, open pages are closed, and files in its download directory are removed.
- If the Chromium process hosting the session dies, pages are marked dead immediately; the next request returns `409 session_closed` with the reason and the process is relaunched for new sessions.
- `GET /api/v1/sessions` lists live sessions with their expiry; admins can see every session including ephemeral ones via `GET /api/v1/admin/sessions`, close them all with `DELETE`, or trigger the reaper with `POST /api/v1/admin/sessions/reap`.

## Good practices

- Set a `ttl` that matches your workflow and **always `DELETE`** when done; relying on the reaper wastes a browser context for the idle period.
- Keep sessions short-lived. Chromium accumulates memory; the `browser.recycleAfterPages` setting restarts a process after it opened N pages, but only once no page is open on it.
- Use `metadata` to tag sessions with your own identifiers so operators can map them back to tenants or jobs in `GET /api/v1/admin/sessions`.
- One page handles one thing at a time: operations on the same page are serialised by a per-page mutex, so parallel calls queue rather than interleave. Open more pages or sessions for parallelism.
