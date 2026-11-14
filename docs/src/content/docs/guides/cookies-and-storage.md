---
title: Cookies and storage
description: Read, set and delete cookies for pages and sessions, work with localStorage and sessionStorage, and clear all storage for an origin.
sidebar:
  order: 10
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
