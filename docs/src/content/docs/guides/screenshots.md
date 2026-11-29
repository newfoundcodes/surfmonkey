---
title: Screenshots
description: Capture the viewport, the full page, a single element or a clip as PNG, JPEG or WebP, with control over scale, backgrounds, animations, lazy content and encoding.
sidebar:
  order: 1
keywords: [screenshot, png, jpeg, webp, full page, element screenshot, clip, transparent, retina]
---

`POST /api/v1/screenshot` opens a URL (or renders HTML), waits for the page, optionally runs actions and returns an image. The GET variant accepts the same fields as query parameters. Inside a session, `GET`/`POST …/pages/{pageId}/screenshot` captures an existing page without navigating.

## Basic captures

```sh
# viewport only (1280×800 by default)
curl -X POST localhost:9876/api/v1/screenshot -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com"}' -o viewport.png

# the whole scrollable document
curl -X POST localhost:9876/api/v1/screenshot -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","fullPage":true}' -o full.png

# a single element, scrolled into view and tightly cropped
curl -X POST localhost:9876/api/v1/screenshot -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","selector":"main h1"}' -o heading.png

# an arbitrary region in CSS pixels
curl -X POST localhost:9876/api/v1/screenshot -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","clip":{"x":0,"y":0,"width":600,"height":300}}' -o clip.png
```

## Formats and quality

| Field | Values | Notes |
| --- | --- | --- |
| `format` | `png` (default), `jpeg`, `webp` | PNG is lossless; JPEG and WebP take `quality`. |
| `quality` | 0–100 | Ignored for PNG. 80–85 is a good default for JPEG and WebP. |
| `omitBackground` | boolean | Transparent background where the page has none (PNG and WebP). |
| `scale` | 0.1–`limits.maxDeviceScaleFactor` | Device scale factor of the capture. `2` produces a retina image twice the CSS size. |
| `optimizeForSpeed` | boolean | Faster encoding at the cost of file size. |

```json
{ "url": "https://example.com", "format": "jpeg", "quality": 80, "scale": 2 }
```

Image dimensions are reported in the `X-Surfmonkey-Width` and `X-Surfmonkey-Height` headers and in the JSON envelope.

## Hiding, removing and highlighting elements

```json
{
  "url": "https://example.com",
  "hideSelectors": [".cookie-banner", "#chat-widget"],
  "removeSelectors": ["iframe[src*='ads']"],
  "highlightSelector": ".cta-button",
  "disableAnimations": true,
  "waitForFonts": true
}
```

- `hideSelectors` sets `visibility: hidden` so the layout is preserved; `removeSelectors` deletes the elements.
- `highlightSelector` draws an outline around matching elements, handy for review tooling.
- `disableAnimations` freezes CSS animations and transitions and stops smooth scrolling.
- `waitForFonts` waits for `document.fonts.ready` before capturing.
- `injectStyles` (an emulation field) adds arbitrary CSS before any page script runs.

### Masking dynamic content

```json
{
  "url": "https://app.example.com/dashboard",
  "maskSelectors": [".avatar", "time", "[data-testid=chart]"],
  "maskColor": "#FF00FF",
  "hideCaret": true
}
```

`maskSelectors` covers every matching element with a solid box of `maskColor` (magenta by default, easy to spot) without changing the layout, which is what you want for visual regression baselines that contain avatars, timestamps or live charts. `hideCaret` hides the blinking text cursor of a focused input, another classic source of flaky diffs. Both are applied for the capture only and removed afterwards, so a session page is left as it was.

### Element captures with padding

```json
{ "url": "https://example.com/pricing", "selector": "role=region[name='Pro plan']", "padding": 24, "scale": 2 }
```

`selector` accepts every [selector engine](/guides/selectors-and-frames/) and `padding` adds CSS pixels of context around the element (or around a `clip` region). To capture an element inside an iframe, add `frameSelector` or `frameId`; the element box is translated into main-frame coordinates automatically.

## Lazy loaded content

Full-page captures of pages that load images on scroll need the page to actually scroll:

```json
{
  "url": "https://example.com/gallery",
  "fullPage": true,
  "scrollToBottom": true,
  "scrollDelayMs": 150,
  "delayMs": 500,
  "waitUntil": "networkidle"
}
```

`scrollToBottom` scrolls in viewport-sized steps (at most `limits.maxScrollSteps`) pausing `scrollDelayMs` between them, then returns to the top so fixed headers end up where they belong. `delayMs` pauses right before the capture. `captureBeyondViewport` (on by default for full-page, element and clip captures) lets Chromium render content outside the visible area without resizing the window.

## Waiting for the right moment

The navigation fields decide when the page is "ready":

```json
{
  "url": "https://app.example.com",
  "waitUntil": "networkidle",
  "waitForSelector": ".chart canvas",
  "waitForVisible": true,
  "waitForFunction": "window.__chartsRendered === true",
  "waitForTimeout": 250,
  "timeout": 45000
}
```

See [Waiting for pages](/guides/waiting/) for the semantics of each strategy and the trade-offs.

## Devices, viewports and themes

```json
{
  "url": "https://example.com",
  "device": "iPhone 14 Pro",
  "colorScheme": "dark",
  "fullPage": true
}
```

```json
{
  "url": "https://example.com",
  "viewport": { "width": 1920, "height": 1080, "deviceScaleFactor": 1 },
  "userAgent": "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/142.0 Safari/537.36",
  "locale": "fr-FR",
  "timezone": "Europe/Paris",
  "media": "print"
}
```

Every [emulation option](/guides/emulation/) is available on screenshot requests. The `device` preset sets the viewport, scale factor, user agent, touch and mobile flags; `viewport` applied afterwards overrides parts of it.

Inside a session, `media` and `colorScheme` on the screenshot request itself override the page's emulation **for that capture only** and restore it afterwards — take the light and the dark variant of the same page state back to back without touching the page's settings:

```sh
P=localhost:9876/api/v1/sessions/$SID/pages/$PID
curl -s -X POST "$P/screenshot" -H 'Content-Type: application/json' -d '{"colorScheme":"light"}' -o light.png
curl -s -X POST "$P/screenshot" -H 'Content-Type: application/json' -d '{"colorScheme":"dark"}'  -o dark.png
curl -s -X POST "$P/screenshot" -H 'Content-Type: application/json' -d '{"media":"print","fullPage":true}' -o print.png
```

## Response encodings

By default the response body is the image with the matching `Content-Type` and a `Content-Disposition` suggesting a file name. Two alternatives exist:

```sh
# base64 text
curl -X POST localhost:9876/api/v1/screenshot -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","encoding":"base64"}'

# JSON envelope with metadata
curl -s -X POST localhost:9876/api/v1/screenshot -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","encoding":"json"}' | jq 'del(.data)'
```

```json
{
  "contentType": "image/png",
  "extension": "png",
  "width": 1280,
  "height": 800,
  "size": 23811,
  "durationMs": 611,
  "url": "https://example.com/",
  "title": "Example Domain",
  "navigation": { "url": "https://example.com/", "status": 200, "protocol": "h2", "redirects": [], "timing": { "ttfbMs": 92, "loadEventMs": 311 } }
}
```

The envelope is what batches, jobs and automation scripts return for binary results.

## Headers on binary responses

| Header | Meaning |
| --- | --- |
| `X-Surfmonkey-Final-URL` | URL after redirects |
| `X-Surfmonkey-Status` | HTTP status of the document |
| `X-Surfmonkey-Width`, `X-Surfmonkey-Height` | Image size in pixels |
| `X-Surfmonkey-Duration` | Processing time in milliseconds |
| `X-Request-ID` | Correlation id, also present in problem documents |

## Using GET

The GET variant exists so an `<img>` tag or a spreadsheet `IMAGE()` function can embed a live capture. Nested fields use dots:

```html
<img src="http://localhost:9876/api/v1/screenshot?url=https://example.com&viewport.width=800&viewport.height=600&format=jpeg&quality=70">
```

Only enable `security.allowQueryKey` if such clients need to authenticate; the key then travels in the URL as `api_key`.

## Inside a session

```sh
curl -o page.png "localhost:9876/api/v1/sessions/$SID/pages/$PID/screenshot?fullPage=true&format=webp"
curl -X POST "localhost:9876/api/v1/sessions/$SID/pages/$PID/screenshot" \
  -H 'Content-Type: application/json' -d '{"selector":"#invoice","omitBackground":true}' -o invoice.png
```

Page captures take the same `ScreenshotOptions` without the navigation and emulation fields, because the page already exists and keeps its emulation state.

## Common problems

- **Blank or partially rendered page.** Use `waitUntil: "networkidle"` or a `waitForSelector`; increase `delayMs` for animation heavy pages.
- **Huge full-page images.** Chromium limits the size of a single capture (around 16 000 pixels on a side depending on the GPU backend); extremely long pages come back cut or fail. Capture in `clip`s or reduce `scale`.
- **Fonts look wrong in containers.** Install fonts in the image (the official image ships Noto, DejaVu and Liberation) and set `waitForFonts`.
- **Cookie banners.** `hideSelectors`, `removeSelectors`, an `actions` step clicking the accept button, or `cookies` that pre-set the consent cookie.
- **Timeouts.** The whole request is bounded by `timeout` (navigation) plus the capture, within `server.requestTimeout` and `limits.maxOperationTimeout`. A `504 timeout` problem means the page never reached the requested state.
