---
title: Rendering HTML and custom requests
description: Render raw HTML with a base URL, make the browser issue POST requests with bodies and headers, send cookies, answer HTTP authentication and fetch pages through the browser.
sidebar:
  order: 3
keywords: [html rendering, base url, post request, custom headers, cookies, http auth, fetch through browser]
---

Every one-shot request and every page navigation shares the same navigation fields. This guide covers the ones that change *what* is loaded rather than *when* it is considered ready.

## HTML instead of a URL

```json
{ "html": "<h1>Hello</h1><p>Rendered at <script>document.write(new Date().toISOString())</script></p>" }
```

With `html` set, Surfmonkey fulfils the document request itself. Without `baseUrl` the document is served at the placeholder origin `http://surfmonkey.local/`, so relative links point nowhere useful. Add `baseUrl` to give it a real origin:

```json
{
  "html": "<link rel=stylesheet href=/style.css><img src=/logo.svg>",
  "baseUrl": "https://assets.example.com/pages/"
}
```

Relative URLs resolve against `baseUrl`, cookies for that origin apply, and `document.location` reports it. Implementation detail: the page navigates to `baseUrl` and the request is intercepted and answered with your HTML (status 200, `text/html; charset=utf-8`), so the URL policy still applies to `baseUrl`. See [Interception](/concepts/interception/).

Limits: `limits.maxHtmlLength` (8 MiB) for the HTML, and the overall request body limit `server.maxBodyBytes` (32 MiB).

## Method, body and headers

```json
{
  "url": "https://api.example.com/reports/render",
  "method": "POST",
  "headers": { "Content-Type": "application/json", "Authorization": "Bearer t0k3n" },
  "body": "{\"reportId\": 42}",
  "waitUntil": "networkidle"
}
```

The *document request* is modified in flight: Chromium starts a normal navigation and Surfmonkey rewrites the method, body and headers of that single request before it leaves the browser. The response is rendered as the page. This is what makes form-POST results, authenticated dashboards and "print this report" endpoints renderable.

- `bodyBase64: true` sends binary bodies.
- `headers` are also applied to subsequent requests of the page unless `extraHeaders` is set; use `extraHeaders` for headers every sub-resource should carry and `headers` for the document only.
- `referer` sets the Referer of the navigation.
- The override applies once, to the first document request whose URL matches `url`; redirect targets are requested normally.

## Cookies

```json
{
  "url": "https://shop.example.com/account",
  "cookies": [
    { "name": "session", "value": "abc123", "domain": "shop.example.com", "path": "/", "secure": true, "httpOnly": true, "sameSite": "Lax" },
    { "name": "consent", "value": "all", "url": "https://shop.example.com" }
  ]
}
```

Cookies are set in the browser context before navigation. Give either `domain` (and optionally `path`) or `url`. `expires` is a Unix timestamp in seconds; omit it for session cookies. Up to `limits.maxCookies` cookies per request.

To read cookies after a load use `POST /api/v1/cookies` (one-shot) or `GET …/pages/{pageId}/cookies` and `GET /api/v1/sessions/{sessionId}/cookies` in sessions.

## HTTP authentication

```json
{ "url": "https://private.example.com/", "credentials": { "username": "u", "password": "p" } }
```

Basic, Digest and NTLM challenges from any origin are answered with these credentials. Without credentials, challenges are cancelled so pages behind authentication fail fast with a 401 document instead of hanging. In sessions, `PUT …/credentials` changes them at any time.

## Fetching through the browser

`POST /api/v1/fetch` is the general purpose "load this and tell me what happened" endpoint. Beyond the navigation result it can return the rendered HTML, the visible text, cookies, console messages and the complete network log:

```sh
curl -s -X POST localhost:9876/api/v1/fetch -H 'Content-Type: application/json' -d '{
  "url": "https://example.com",
  "includeBody": true,
  "includeText": true,
  "includeCookies": true,
  "includeConsole": true,
  "includeNetwork": true
}' | jq '{status: .navigation.status, finalUrl: .navigation.url, redirects: .navigation.redirects, tls: .navigation.tls.protocol, requests: (.network | length)}'
```

The `navigation` object is the same `NavigateResult` every one-shot response includes in `meta`: final URL, status, headers, MIME type, remote address, protocol, redirect chain, TLS details, timing and the `errorText` when Chromium failed (`net::ERR_NAME_NOT_RESOLVED`, …).

## Error pages

By default a navigation that ends in a network error fails with `502 navigation_failed`. Set `failOnNetworkError: false` to render Chromium's error page instead, and `failOnHttpError: true` to fail on 4xx/5xx document responses (`502 http_error`).

## Blocking and rewriting sub-requests

`blockUrls`, `blockResourceTypes` and `interceptRules` shape what the page may load:

```json
{
  "url": "https://example.com",
  "blockResourceTypes": ["Image", "Media", "Font"],
  "blockUrls": ["*://*.googletagmanager.com/*", "*://*.doubleclick.net/*"],
  "interceptRules": [
    { "urlPattern": "*/api/flags", "action": "fulfill", "status": 200, "contentType": "application/json", "body": "{\"beta\":true}" }
  ]
}
```

See [Network interception](/guides/network-interception/) for rules.

## Proxies

`proxy` routes the throwaway context of a one-shot request through an HTTP, HTTPS, SOCKS4 or SOCKS5 proxy (`http://user:pass@proxy:3128`, `socks5://proxy:1080`). Sessions take a `proxy` at creation. `browser.proxy` in the configuration applies to everything by default, with `browser.proxyBypass` for exceptions.
