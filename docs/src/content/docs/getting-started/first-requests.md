---
title: First requests
description: A guided tour through the main request shapes — one-shot captures, emulation, extraction, sessions, automation scripts and jobs.
sidebar:
  order: 4
keywords: [tutorial, examples, curl, sessions, automation, jobs]
---

This page assumes a server on `localhost:9876` without API keys. With keys, add `-H 'X-API-Key: <key>'` to every call. Responses are abbreviated.

## One-shot requests

Every endpoint under `/api/v1/` that takes a `url` is a *one-shot* operation: Surfmonkey opens an isolated browser context, loads the page, performs the operation and throws the context away. The request body always starts with the same navigation fields (`url` or `html`, `waitUntil`, `timeout`, `headers`, `cookies`, …) and the same emulation fields (`device`, `viewport`, `locale`, …), followed by the fields specific to the endpoint.

```sh
curl -s -X POST localhost:9876/api/v1/text \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","waitUntil":"networkidle"}' | jq .
```

```json
{
  "content": "Example Domain\nThis domain is for use in illustrative examples in documents. …",
  "length": 192,
  "meta": {
    "navigation": { "url": "https://example.com/", "status": 200, "protocol": "h2", "durationMs": 412, "redirects": [] },
    "durationMs": 530
  }
}
```

Every one-shot JSON response carries a `meta` object with the navigation result, the results of any `actions`, and the total processing time. Endpoints that return a single document put it in `data` (`/metadata`, `/links`, `/seo`, …); the others use a named field (`content`, `items`, `cookies`, `har`, …).

### Emulation on any request

Emulation fields are shared by all one-shot endpoints and by sessions:

```sh
curl -X POST localhost:9876/api/v1/screenshot -H 'Content-Type: application/json' -d '{
  "url": "https://example.com",
  "device": "Pixel 7",
  "locale": "ja-JP",
  "timezone": "Asia/Tokyo",
  "geolocation": {"latitude": 35.6762, "longitude": 139.6503},
  "colorScheme": "dark",
  "reducedMotion": "reduce",
  "networkPreset": "slow-3g",
  "cpuThrottlingRate": 4,
  "extraHeaders": {"X-Debug": "1"},
  "blockResourceTypes": ["Font", "Media"],
  "injectStyles": [".ad, .cookie-banner { display: none !important }"],
  "fullPage": true
}' -o tokyo.png
```

### Rendering HTML instead of a URL

```sh
curl -X POST localhost:9876/api/v1/pdf -H 'Content-Type: application/json' -d '{
  "html": "<!doctype html><h1>Invoice #42</h1><img src=\"/logo.png\"><p>Thanks!</p>",
  "baseUrl": "https://assets.example.com/",
  "format": "A4",
  "margin": "15mm"
}' -o invoice.pdf
```

`baseUrl` makes relative URLs in the HTML resolve against a real origin, so stylesheets and images load.

### Custom document requests

The document request itself can use any method, body and headers — the browser does the fetch, so the result is a rendered page, not a raw response:

```sh
curl -s -X POST localhost:9876/api/v1/fetch -H 'Content-Type: application/json' -d '{
  "url": "https://httpbin.org/post",
  "method": "POST",
  "headers": {"Content-Type": "application/json", "Authorization": "Bearer t0k3n"},
  "body": "{\"hello\":\"world\"}",
  "cookies": [{"name": "session", "value": "abc", "domain": "httpbin.org"}],
  "includeBody": true,
  "includeNetwork": true
}' | jq '.navigation.status, .body[:200]'
```

### Structured extraction

```sh
curl -s -X POST localhost:9876/api/v1/extract -H 'Content-Type: application/json' -d '{
  "url": "https://news.ycombinator.com",
  "root": ".athing",
  "fields": [
    {"name": "rank", "selector": ".rank", "regex": "(\\d+)"},
    {"name": "title", "selector": ".titleline a"},
    {"name": "url", "selector": ".titleline a", "attribute": "href"},
    {"name": "site", "selector": ".sitestr", "default": "news.ycombinator.com"}
  ],
  "limit": 5
}' | jq '.items[0]'
```

```json
{ "rank": "1", "title": "…", "url": "https://…", "site": "…" }
```

### Everything at once

`/render` combines several extractions in a single page load:

```sh
curl -s -X POST localhost:9876/api/v1/render -H 'Content-Type: application/json' -d '{
  "url": "https://example.com",
  "include": ["screenshot", "metadata", "text", "links", "seo", "performance"],
  "screenshot": {"fullPage": true, "format": "webp"}
}' | jq 'keys'
```

## Actions before the capture

Any one-shot request accepts `actions`, a list of steps executed after the page loaded and before the operation. Use it to dismiss banners, log in, scroll or wait for content:

```sh
curl -X POST localhost:9876/api/v1/screenshot -H 'Content-Type: application/json' -d '{
  "url": "https://example.com/dashboard",
  "actions": [
    {"type": "click", "selector": "#accept-cookies", "optional": true},
    {"type": "fill", "selector": "#email", "value": "demo@example.com"},
    {"type": "fill", "selector": "#password", "value": "secret"},
    {"type": "click", "selector": "button[type=submit]", "waitForNavigation": true},
    {"type": "wait", "selector": ".chart", "state": "visible"},
    {"type": "scrollToBottom"}
  ],
  "fullPage": true
}' -o dashboard.png
```

The [automation guide](/guides/automation/) lists all 74 step types; `POST /api/v1/automate` runs a script and returns every step's result.

## Sessions

When one request is not enough — multi-page flows, inspecting state between steps, streaming events — create a session. A session is an isolated browser context with its own cookies, storage and cache, and it holds pages.

```sh
# create a session, open a page and navigate in one call
SESSION=$(curl -s -X POST localhost:9876/api/v1/sessions -H 'Content-Type: application/json' \
  -d '{"name":"checkout","ttl":600000,"url":"https://shop.example.com","emulation":{"device":"iPad Pro 11"}}')
SID=$(echo "$SESSION" | jq -r .session.id)
PID=$(echo "$SESSION" | jq -r .page.id)
P="localhost:9876/api/v1/sessions/$SID/pages/$PID"

curl -s -X POST $P/click  -H 'Content-Type: application/json' -d '{"selector":".add-to-cart"}'
curl -s -X POST $P/wait   -H 'Content-Type: application/json' -d '{"selector":".cart-count","text":"1"}'
curl -s $P/cookies | jq '.cookies | length'
curl -s "$P/network/requests?type=XHR" | jq '.requests[].url'
curl -s "$P/console" | jq '.entries[] | select(.level=="error")'
curl -o cart.png "$P/screenshot?fullPage=true"

# stream everything the page does
curl -N "$P/events?types=request,response,console,navigation"

# done
curl -X DELETE localhost:9876/api/v1/sessions/$SID
```

Sessions expire after an idle TTL (`sessions.defaultTtl`, 10 minutes by default); any request touching the session resets the clock, and `POST …/touch` does so explicitly. The [sessions guide](/guides/sessions/) covers pages, history, emulation changes, interception and raw DevTools access.

## Batches and jobs

Run several one-shot operations in a single request:

```sh
curl -s -X POST localhost:9876/api/v1/batch -H 'Content-Type: application/json' -d '{
  "concurrency": 3,
  "operations": [
    {"id": "home", "type": "screenshot", "request": {"url": "https://example.com", "encoding": "base64"}},
    {"id": "meta", "type": "metadata",   "request": {"url": "https://example.com"}},
    {"id": "pdf",  "type": "pdf",        "request": {"url": "https://example.com", "encoding": "base64"}}
  ]
}' | jq '.succeeded, .failed, [.results[] | {id, ok, status}]'
```

Or submit a job and come back later (or get a webhook):

```sh
JOB=$(curl -s -X POST localhost:9876/api/v1/jobs -H 'Content-Type: application/json' -d '{
  "type": "pdf",
  "request": {"url": "https://example.com", "format": "A4"},
  "callbackUrl": "https://hooks.example.com/surfmonkey",
  "metadata": {"invoice": "42"}
}')
JID=$(echo "$JOB" | jq -r .id)
curl -s localhost:9876/api/v1/jobs/$JID | jq .status        # queued → running → succeeded
curl -o out.pdf localhost:9876/api/v1/jobs/$JID/result       # 409 conflict until the job has succeeded
```

## Errors

Errors are `application/problem+json` documents with a stable `code`:

```sh
curl -s -X POST localhost:9876/api/v1/screenshot -H 'Content-Type: application/json' \
  -d '{"url":"http://169.254.169.254/latest/meta-data/"}' | jq .
```

```json
{
  "type": "https://surfmonkey.newfoundcodes.com/errors/url_denied",
  "title": "Forbidden",
  "status": 403,
  "detail": "host 169.254.169.254 resolves to a link-local address",
  "instance": "/api/v1/screenshot",
  "code": "url_denied",
  "requestId": "4d1c…"
}
```

Match on `code`, not on `detail`. The [errors page](/api/errors/) explains each code and when retrying makes sense.
