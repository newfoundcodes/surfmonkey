---
title: Cookies and storage
description: Read, set and delete cookies for pages and sessions, work with localStorage and sessionStorage, and clear all storage for an origin.
sidebar:
  order: 11
keywords: [cookies, localstorage, sessionstorage, storage, clear site data, consent]
---

Cookies and web storage live in the browser context, so they are shared by all pages of a session and gone when the session ends. One-shot requests can pre-set cookies and read them back after the load; sessions expose full CRUD.

## Cookies on one-shot requests

```json
{
  "url": "https://shop.example.com/",
  "cookies": [
    { "name": "consent", "value": "accepted", "domain": "shop.example.com", "path": "/", "expires": 1767225600, "secure": true, "sameSite": "Lax" },
    { "name": "ab", "value": "variant-b", "url": "https://shop.example.com" }
  ]
}
```

```sh
curl -s -X POST localhost:9876/api/v1/cookies -H 'Content-Type: application/json' \
  -d '{"url":"https://shop.example.com/"}' | jq '.cookies[] | {name, domain, httpOnly, expires}'
```

The `cookies` endpoint loads the page and returns the jar afterwards — including cookies set by JavaScript and by redirects along the way.

## Page and session cookies

```sh
P=localhost:9876/api/v1/sessions/$SID/pages/$PID
curl -s $P/cookies | jq .
curl -s "$P/cookies?url=https://api.example.com/" | jq .           # cookies that would be sent to this URL
curl -X PUT $P/cookies -H 'Content-Type: application/json' -d '{"cookies":[{"name":"token","value":"abc","domain":"example.com","httpOnly":true,"secure":true}]}'
curl -X DELETE "$P/cookies?name=token&domain=example.com"
curl -X DELETE $P/cookies                                          # clear everything

S=localhost:9876/api/v1/sessions/$SID
curl -s $S/cookies | jq '.count'                                   # all cookies of the context
curl -X PUT $S/cookies -H 'Content-Type: application/json' -d '{"cookies":[…]}'
curl -X DELETE $S/cookies
```

Cookie objects follow the DevTools `Network.Cookie` shape: `name`, `value`, `domain`, `path`, `expires` (Unix seconds, `-1` for session cookies in responses), `size`, `httpOnly`, `secure`, `session`, `sameSite` (`Strict`, `Lax`, `None`), `priority`. When setting, give `url` or `domain`.

### Importing cookies from other tools

`PUT …/cookies` (page and session) accepts, next to the native `cookies` array, the formats cookies usually arrive in, and merges whatever is given:

```sh
# a Netscape cookies.txt written by curl -c, wget, yt-dlp or a browser extension
jq -Rs '{netscape: .}' cookies.txt | curl -X PUT $S/cookies -H 'Content-Type: application/json' -d @-

# the JSON array exported by EditThisCookie / Cookie-Editor, or Playwright's and Puppeteer's cookie arrays
curl -X PUT $S/cookies -H 'Content-Type: application/json' -d "{\"browserExport\": $(cat export.json)}"

# a raw Cookie request header value, stored for one URL
curl -X PUT $S/cookies -H 'Content-Type: application/json' -d '{"header":"session=abc123; theme=dark","url":"https://app.example.com/"}'
```

The Netscape parser understands curl's `#HttpOnly_` domain prefix. Browser exports may be a bare array or an object with a `cookies` array (a Playwright storage state file), may carry the expiry as `expirationDate` or `expires` (Unix seconds), and may spell `sameSite` the way the extensions do (`lax`, `no_restriction`, …); unknown spellings leave the attribute unset.

## Local and session storage

Storage endpoints operate on the **current origin of the page**:

```sh
curl -s $P/storage/local | jq .                                     # {"key": "value", …}
curl -s $P/storage/local/theme                                      # {"key":"theme","value":"dark","exists":true}
curl -X PUT $P/storage/local -H 'Content-Type: application/json' -d '{"items":{"theme":"dark","onboarding":"done"}}'
curl -X DELETE $P/storage/local/onboarding
curl -X DELETE $P/storage/session                                   # clear sessionStorage
```

`area` is `local` or `session`. Values are strings, as in the browser. Because storage is per origin, navigate to the origin first (or render HTML with a `baseUrl` on that origin) before reading or writing. To seed storage **before** the page's scripts run, use an init script instead:

```json
{ "url": "https://app.example.com", "injectScripts": ["localStorage.setItem('featureFlags', JSON.stringify({beta: true}))"] }
```

## Storage state

A **storage state** bundles the cookies of a session with the `localStorage` of chosen origins, in the format Playwright uses for `storageState()` files, so one login can be captured once and replayed many times — in Surfmonkey or in a Playwright suite:

```sh
curl -s "$S/storage-state?origins=https://api.example.com&includeSessionStorage=true" | tee state.json | jq '{cookies: (.cookies|length), origins: [.origins[].origin]}'
```

```json
{
  "cookies": [{ "name": "session", "value": "…", "domain": "app.example.com", "path": "/", "expires": 1767225600, "httpOnly": true, "secure": true, "sameSite": "Lax" }],
  "origins": [{ "origin": "https://app.example.com", "localStorage": [{ "name": "theme", "value": "dark" }] }]
}
```

The export includes every origin an open page is on plus those passed as `origins` (repeatable); `includeSessionStorage` adds the `sessionStorage` of the open pages. Import it into a live session or at creation time:

```sh
curl -X PUT "$S/storage-state?replace=true" -H 'Content-Type: application/json' -d @state.json
curl -X POST localhost:9876/api/v1/sessions -H 'Content-Type: application/json' -d "{\"storageState\": $(cat state.json)}"
```

`replace=true` clears the existing cookies and the listed origins' `localStorage` first; otherwise the import merges. Origins that no page has visited are written through a hidden page that Surfmonkey opens on the origin and closes again (the request to `origin/` is answered locally, nothing is fetched), so seeding works before the first navigation. `sessionStorage` entries are only imported into the page that performs the import, since the browser scopes them per tab. Treat exported state files as credentials.

## Clearing an origin

```sh
curl -X POST $P/storage/clear-origin -H 'Content-Type: application/json' \
  -d '{"origin":"https://app.example.com","types":"cookies,local_storage,indexeddb,cache_storage,service_workers"}'
```

`types` is a comma separated list from `cookies`, `local_storage`, `session_storage`, `indexeddb`, `websql`, `cache_storage`, `service_workers`, `shader_cache`, `interest_groups`, `shared_storage`, or `all` (the default). `origin` defaults to the page origin.

## Isolation guarantees

- Every session is a separate browser context; cookies and storage never leak between sessions or into one-shot requests.
- One-shot requests run in a fresh context that is disposed afterwards, even on failure.
- The browser profile (`browser.userDataDir`) is temporary by default and removed on shutdown. Persisting it keeps nothing useful because contexts are disposed; it mainly keeps caches warm.
- `documentCookieDisabled: true` hides `document.cookie` from page scripts while cookies are still sent on requests.
