---
title: Rendering HTML and custom requests
description: Render raw HTML with a base URL, fill templates server-side, bring your own fonts, make the browser issue POST requests with bodies and headers, send cookies, answer HTTP authentication and fetch pages through the browser.
sidebar:
  order: 3
keywords: [html rendering, base url, templates, fonts, post request, custom headers, cookies, http auth, fetch through browser]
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

## Templates

Invoices, certificates and reports are usually the same HTML with different data. Instead of string-concatenating HTML on the client (and escaping it correctly), send the template once with the data next to it:

```sh
curl -X POST localhost:9876/api/v1/pdf -H 'Content-Type: application/json' -d @- -o invoice.pdf <<'JSON'
{
  "html": "<h1>Invoice {{ .number }}</h1><p>Billed to {{ .customer.name | upper }}</p><table>{{ range .items }}<tr><td>{{ .sku }}</td><td>{{ money \"€\" .price }}</td></tr>{{ end }}</table><p>Total {{ money \"€\" .total }} · due {{ date \"long\" .due }}</p>",
  "templateData": { "number": 42, "customer": { "name": "Ada <Lovelace>" }, "items": [{ "sku": "A-1", "price": 12.5 }], "total": 12.5, "due": "2026-12-01T00:00:00Z" },
  "templateStrict": true,
  "format": "A4"
}
JSON
```

When `templateData` is present, `html` is executed as a Go [`html/template`](https://pkg.go.dev/html/template) with the JSON as the data (`.`). Output is **contextually escaped**: `Ada <Lovelace>` becomes `Ada &lt;Lovelace&gt;` in text, is URL-encoded inside `href`, and is JavaScript-escaped inside `<script>`, so untrusted values in the data cannot break out of their context. `templateStrict: true` fails the request (`400 invalid_argument`) when the template references a key that is missing from the data, which turns a typo into an error instead of a blank cell.

Helpers available in templates:

| Group | Functions |
| --- | --- |
| Strings | `upper`, `lower`, `title`, `trim`, `replace`, `contains`, `hasPrefix`, `hasSuffix`, `split`, `join`, `repeat`, `truncate` |
| Defaults and data | `default`, `coalesce`, `json`, `dict`, `get`, `keys`, `len`, `first`, `last`, `slice`, `seq` |
| Numbers | `add`, `sub`, `mul`, `div`, `mod`, `round`, `int`, `number decimals v` (grouped thousands), `money symbol v`, `percent` |
| Dates | `now`, `date layout v` (`rfc3339`, `date`, `time`, `datetime`, `long`, `short` or a Go layout), `parseDate`, `duration` |
| Escaping overrides | `safeHTML`, `safeURL`, `safeCSS`, `safeJS` — mark a value as already safe; use them only for HTML you generated yourself |

The rendered document is limited by `server.maxBodyBytes`; the template itself counts against `limits.maxHtmlLength`. A template is a program that runs on the server, so each rendering also has a work budget of its own: about two million steps (every action, loop pass and helper call counts as one, which is about a second of work) and 256 MiB of text built by the helpers in all, and `repeat`, `replace`, `join` and `printf` refuse to build one value of more than 8 MiB. A template that goes past a budget, or whose output goes past `server.maxBodyBytes`, fails the request with `400 invalid_argument` instead of keeping the server busy. Templating applies to every endpoint that accepts `html` (`pdf`, `screenshot`, `content`, `text`, `pdf/merge` documents, …) and to `setContent` on a session page.

## Fonts

Rendering servers rarely have the brand fonts a document needs, and installing fonts into a container image per customer does not scale. Upload them with the request instead:

```json
{
  "html": "<style>body{font-family:'Brand Sans',sans-serif}</style><h1>Hello</h1>",
  "fonts": [
    { "family": "Brand Sans", "contentBase64": "d09GMgABAAAAA…", "weight": "400", "style": "normal" },
    { "family": "Brand Sans", "url": "https://assets.example.com/fonts/brand-bold.woff2", "weight": "700" }
  ],
  "format": "A4"
}
```

Each entry becomes an `@font-face` rule injected into every document of the page before any page script runs: `contentBase64` embeds the file as a `data:` URL (WOFF2, WOFF, TrueType and OpenType; the format is sniffed from the data unless `format` is given), `url` lets the browser fetch it (subject to the URL policy). `weight`, `style`, `display` and `unicodeRange` map to the matching descriptors, so a family can be declared in several weights. `fonts` is an [emulation field](/guides/emulation/), so it works on one-shot requests, on page creation and on `applyEmulation` of an existing page alike, and the fonts are available to `waitForFonts` like any web font. Uploaded fonts count against the request body limit.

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

`blockUrls`, `blockResourceTypes`, `blockPresets` and `interceptRules` shape what the page may load:

```json
{
  "url": "https://example.com",
  "blockResourceTypes": ["Image", "Media", "Font"],
  "blockUrls": ["*://*.googletagmanager.com/*", "*://*.doubleclick.net/*"],
  "blockPresets": ["no-trackers"],
  "interceptRules": [
    { "urlPattern": "*/api/flags", "action": "fulfill", "status": 200, "contentType": "application/json", "body": "{\"beta\":true}" }
  ]
}
```

See [Network interception](/guides/network-interception/) for rules, and for the presets: `no-trackers` already stops the two hosts that `blockUrls` names above, and `fast-text` stands for the three `blockResourceTypes`.

## Proxies

`proxy` routes the throwaway context of a one-shot request through an HTTP, HTTPS, SOCKS4 or SOCKS5 proxy (`http://user:pass@proxy:3128`, `socks5://proxy:1080`). Sessions take a `proxy` at creation. `browser.proxy` in the configuration applies to everything by default, with `browser.proxyBypass` for exceptions.
