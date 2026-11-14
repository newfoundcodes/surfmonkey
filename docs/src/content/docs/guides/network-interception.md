---
title: Network interception
description: Block, mock, delay and rewrite requests with glob or regex rules, inspect the request log and response bodies, export HAR files and clear the cache.
sidebar:
  order: 9
keywords: [interception, mock, block requests, rewrite headers, har, network log, response body, fetch domain]
---

Surfmonkey uses the DevTools `Fetch` domain to pause requests before they leave the browser. Rules decide what happens to each paused request. Rules can be supplied on any one-shot request (`interceptRules`), on session or page emulation, or managed live on a page under `…/network/intercept`. The quick alternatives `blockUrls` and `blockResourceTypes` cover the common "do not load this" cases without rules.

## Rules

```json
{
  "rules": [
    { "urlPattern": "*://*.googletagmanager.com/*", "action": "block" },
    { "resourceTypes": ["Image", "Font"], "action": "block", "errorReason": "BlockedByClient" },
    { "urlPattern": "*/api/feature-flags", "action": "fulfill", "status": 200, "contentType": "application/json", "body": "{\"beta\":true}" },
    { "urlRegex": "^https://api\\.example\\.com/v1/.*", "action": "modify", "headers": { "X-Test-Run": "42" }, "removeHeaders": ["If-None-Match"] },
    { "urlPattern": "*/slow-widget.js", "action": "delay", "delayMs": 3000 },
    { "urlPattern": "https://cdn.example.com/app.js", "action": "modify", "url": "https://localhost:8080/app.js" },
    { "methods": ["POST"], "urlPattern": "*/analytics", "action": "fulfill", "status": 204, "once": false },
    { "urlPattern": "*/login", "methods": ["POST"], "action": "modify", "method": "POST", "body": "{\"user\":\"bot\"}", "once": true }
  ]
}
```

| Field | Meaning |
| --- | --- |
| `urlPattern` | Glob with `*` and `?` matched against the full URL. Empty matches everything. |
| `urlRegex` | RE2 regular expression as an alternative to the glob. |
| `resourceTypes` | Only these [resource types](/reference/resource-types/) (`Document`, `Stylesheet`, `Image`, `Media`, `Font`, `Script`, `XHR`, `Fetch`, `WebSocket`, …). |
| `methods` | Only these HTTP methods. |
| `action` | `block`, `fulfill`, `modify`, `continue`, `delay`. |
| `errorReason` | Network error for `block` (default `BlockedByClient`; see [error reasons](/reference/resource-types/#error-reasons)). |
| `status`, `headers`, `contentType`, `body`, `bodyBase64` | The synthetic response of `fulfill`. |
| `headers`, `removeHeaders`, `url`, `method`, `body` | Request changes of `modify`. |
| `delayMs` | Pause before continuing (`delay`, or combined with `modify`/`continue`). |
| `once` | Remove the rule after its first match. |
| `id` | Your identifier (generated when empty); `hits` counts matches. |

Rules are evaluated in order; the first matching rule wins. `continue` is useful as an early "let this through" exception before a broad block, and `delay` for simulating slow third parties.

## Managing rules on a page

```sh
P=localhost:9876/api/v1/sessions/$SID/pages/$PID
curl -s -X POST $P/network/intercept -H 'Content-Type: application/json' -d '{"rules":[{"id":"no-ads","urlPattern":"*://ads.*/*","action":"block"}]}'
curl -s $P/network/intercept | jq '.rules[] | {id, action, hits}'
curl -X DELETE $P/network/intercept/no-ads
curl -X DELETE $P/network/intercept
```

Up to `limits.maxInterceptRules` (100) rules per page. Rules apply to requests issued after they were added; reload to apply them to the current document's resources.

## Mocking APIs

A `fulfill` rule turns the browser into a client of your mock. Bodies can be text or base64 (`bodyBase64: true`), status and headers are yours:

```json
{
  "url": "https://app.example.com/dashboard",
  "interceptRules": [
    { "urlPattern": "*/api/me", "action": "fulfill", "status": 200, "contentType": "application/json", "headers": { "Cache-Control": "no-store" }, "body": "{\"name\":\"Ada\",\"plan\":\"enterprise\"}" },
    { "urlPattern": "*/api/notifications", "action": "fulfill", "status": 500, "body": "boom" }
  ],
  "fullPage": true
}
```

Combine with `injectScripts` to patch `Date` or `Math.random`, and the page renders deterministically — the foundation for [visual comparison](/guides/visual-comparison/).

## The network log

Every request of a page is recorded (while `recordNetwork` is on) in a ring buffer of `sessions.maxNetworkEntries` entries:

```sh
curl -s "$P/network/requests?type=XHR,Fetch&minStatus=400" | jq '.requests[] | {url, status, durationMs}'
curl -s "$P/network/requests?url=*/api/*&method=POST&limit=50"
curl -s "$P/network/requests?failed=true"
curl -s "$P/network/requests?after=120"          # entries with seq > 120, for incremental polling
curl -s $P/network/requests/$REQUEST_ID | jq .
curl -s $P/network/requests/$REQUEST_ID/body     # decoded body with the original Content-Type
curl -X DELETE $P/network/requests
```

Entries hold the method, URL, resource type, request and response headers, POST data, status, MIME type, remote address, protocol, cache and service worker flags, sizes, failure reasons, redirect provenance, which interception rule handled the request, timestamps and detailed resource timing. Bodies are fetched from the browser on demand and limited by `limits.maxResponseBodyBytes` (16 MiB).

For one-shot use, `POST /api/v1/fetch` with `includeNetwork: true` returns the log of a single load.

## HAR export

```sh
curl -s "$P/network/har?includeBodies=true" > page.har
curl -s -X POST localhost:9876/api/v1/har -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","includeBodies":false}' | jq '.har.log.entries | length'
```

The HAR 1.2 document opens in Chrome DevTools, Firefox, Charles, HAR viewers and performance tooling. Bodies are included only on request because they can be large.

## Cache and cookies

```sh
curl -X POST $P/network/cache/clear
```

`disableCache: true` in emulation options bypasses the HTTP cache for the page entirely. Cookies have their own [guide](/guides/cookies-and-storage/).

## Blocking shortcuts

```json
{
  "url": "https://example.com",
  "blockUrls": ["*://*.doubleclick.net/*", "*/gtm.js"],
  "blockResourceTypes": ["Image", "Media", "Font", "Stylesheet"]
}
```

`blockUrls` uses Chromium's own blocklist (`Network.setBlockedURLs` wildcard syntax) and is cheaper than rules; `blockResourceTypes` is a rule under the hood. `browser.blockedUrls` in the configuration blocks patterns for every page of the server. On a page, `PUT …/blocked-urls` replaces the patterns.

## How it works and what it costs

Interception is enabled lazily: a page only enters `Fetch.enable` when rules, a document override, HTML rendering, credentials or the URL policy require it. While active, every request round-trips through Surfmonkey — fast (sub-millisecond decisions in Go) but not free; keep rule sets small on very chatty pages. The URL policy uses the same mechanism to inspect **document** requests of frames and redirects, which is why private-network protection holds even when a public page redirects to an internal address. The [interception concept page](/concepts/interception/) describes the pipeline in detail.
