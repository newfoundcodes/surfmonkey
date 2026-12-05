---
title: Device and environment emulation
description: Pretend to be any device, locale, timezone, location, colour scheme, network or CPU — on one-shot requests, for whole sessions, or changed on the fly for a page.
sidebar:
  order: 6
keywords: [emulation, device presets, viewport, user agent, client hints, geolocation, timezone, locale, dark mode, network throttling, cpu throttling]
---

Emulation options are a single object (`EmulationOptions`) that appears in three places:

1. Flattened into every one-shot request body (`{"url": …, "device": "Pixel 7", "colorScheme": "dark"}`).
2. As `emulation` when creating a session or a page — applied to every page of the session.
3. Through the per-page endpoints `PUT …/emulation` (whole object), `PUT …/viewport`, `…/device`, `…/user-agent`, `…/headers`, `…/geolocation`, `…/timezone`, `…/locale`, `…/media`, `…/network-conditions`, `…/cpu-throttling`, `…/javascript`, `…/credentials`, `…/permissions` and `…/blocked-urls`, which change one aspect of a live page. `GET …/emulation` shows the current state and `DELETE …/emulation` resets it to the defaults.

Settings layer in this order: server defaults (`browser.defaultViewport`, `browser.defaultTimezone`, `browser.defaultLocale`, `browser.userAgent`, `browser.language`) → session emulation → page emulation → request fields.

## Devices

```json
{ "url": "https://example.com", "device": "iPhone 14 Pro" }
```

A preset sets `viewport` (width, height, device scale factor, `mobile`, `hasTouch`), the user agent and client hints. 143 presets cover phones, tablets, foldables, laptops, desktops, TVs, watches and crawlers, each also available as `<name> landscape`. Browse them in the [device reference](/reference/devices/) or `GET /api/v1/reference/devices?category=tablet&q=ipad`. Names are matched case-insensitively and by slug (`iphone-14-pro`).

Fields given alongside a device override parts of it:

```json
{ "url": "https://example.com", "device": "Pixel 7", "viewport": { "width": 412, "height": 1200 }, "userAgent": "custom/1.0" }
```

## Viewport and screen

```json
{
  "viewport": { "width": 1440, "height": 900, "deviceScaleFactor": 2, "mobile": false, "hasTouch": false, "landscape": false },
  "hideScrollbars": true,
  "backgroundColor": { "r": 0, "g": 0, "b": 0, "a": 0 }
}
```

`mobile: true` enables the mobile viewport model (meta viewport honoured, overlay scrollbars, 980 px fallback layout width for pages without a viewport meta tag). `backgroundColor` with `a: 0` makes transparent screenshots possible when the page has no background. Limits: `limits.maxViewportWidth` (10 000), `limits.maxViewportHeight` (20 000), `limits.maxDeviceScaleFactor` (4).

## Identity: user agent, client hints, platform, language

```json
{
  "userAgent": "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36",
  "userAgentMetadata": { "platform": "macOS", "platformVersion": "14.5.0", "architecture": "arm", "mobile": false, "brands": [{ "brand": "Chromium", "version": "142" }] },
  "platform": "MacIntel",
  "acceptLanguage": "en-GB,en;q=0.9",
  "locale": "en-GB",
  "hardwareConcurrency": 8
}
```

Client hints (`Sec-CH-UA-*` headers and `navigator.userAgentData`) are what modern sites use for device detection; set them together with `userAgent` for a consistent story. `locale` affects `Intl`, `navigator.language` and number/date formatting; `acceptLanguage` the HTTP header.

## Time and place

```json
{
  "timezone": "Asia/Tokyo",
  "locale": "ja-JP",
  "geolocation": { "latitude": 35.6762, "longitude": 139.6503, "accuracy": 20 },
  "permissions": ["geolocation", "notifications"]
}
```

`geolocation` also grants the geolocation permission. Other [permissions](/reference/permissions/) are granted to the page origin so prompts never block.

## Appearance and media features

```json
{
  "colorScheme": "dark",
  "reducedMotion": "reduce",
  "forcedColors": "active",
  "contrast": "more",
  "reducedTransparency": "reduce",
  "media": "print",
  "autoDarkMode": false,
  "visionDeficiency": "deuteranopia"
}
```

- `colorScheme`, `reducedMotion`, `forcedColors`, `contrast` and `reducedTransparency` drive the corresponding CSS media features.
- `media: "print"` applies print stylesheets to screenshots (PDFs default to print; see `emulateMedia` there).
- `autoDarkMode` forces Chromium's automatic dark theme for pages without a dark variant.
- `visionDeficiency` renders the page as users with the given deficiency see it — useful for accessibility reviews.

## Network and CPU

```json
{ "networkPreset": "slow-3g", "cpuThrottlingRate": 4, "disableCache": true }
```

```json
{ "network": { "latencyMs": 150, "downloadThroughput": 187500, "uploadThroughput": 93750, "connectionType": "cellular3g" } }
```

Throughput is in **bytes** per second (`187500` is 1.5 Mbit/s). `offline: true` simulates no connectivity. The [presets](/reference/network-presets/) mirror the DevTools profiles. `cpuThrottlingRate: 4` makes the renderer four times slower, which surfaces race conditions and layout shifts.

## Headers, blocking, scripts and styles

```json
{
  "extraHeaders": { "X-Env": "staging", "Accept-Language": "de" },
  "blockPresets": ["no-trackers"],
  "blockUrls": ["*://*.example-ads.test/*", "*://*/analytics.js"],
  "blockResourceTypes": ["Media", "Font"],
  "injectScripts": ["window.__TEST__ = true; Date.now = () => 1700000000000;"],
  "injectStyles": ["* { animation: none !important } .banner { display: none }"],
  "bypassCsp": true,
  "javaScriptEnabled": true,
  "ignoreHttpsErrors": true,
  "focusEmulation": true,
  "touchEmulation": true,
  "documentCookieDisabled": false
}
```

- `extraHeaders` go on every request the page makes; the navigation `headers` field only affects the document request.
- `blockPresets` names sets of requests to stop, `fast-text` (images, media and fonts) and `no-trackers` (advertising, analytics and tracking hosts), and adds them to `blockUrls`, `blockResourceTypes` and the server's `browser.blockedUrls`; see [Block presets](/guides/network-interception/#block-presets). On a page, a second `POST …/emulation` adds to the presets it has, and `DELETE …/emulation` takes them off.
- `injectScripts` run in every new document before the page's own scripts (ideal for mocking `Date`, `Math.random` or feature flags); `injectStyles` are inserted as the first stylesheet. In sessions, `POST …/scripts` manages such init scripts by id.
- `bypassCsp` is needed when a strict Content-Security-Policy would block injected scripts.
- `ignoreHttpsErrors` accepts invalid certificates for this request only; `browser.ignoreCertificateErrors` does it globally.
- `fonts` makes web fonts available to every document as `@font-face` rules, uploaded as base64 or referenced by URL — see [Rendering HTML](/guides/rendering-html/#fonts).

## Service workers

```json
{ "serviceWorkers": "block" }
{ "bypassServiceWorker": true }
```

`serviceWorkers: "block"` makes `navigator.serviceWorker.register()` reject and bypasses workers already installed for the origin, so a page renders as on a first visit; `bypassServiceWorker: true` keeps registrations intact but routes the page's requests straight to the network. Both are per page, available on one-shot requests, and the [diagnostics guide](/guides/diagnostics/#service-workers-and-cachestorage) covers inspecting and unregistering workers in a session.

## Changing a live page

```sh
P=localhost:9876/api/v1/sessions/$SID/pages/$PID
curl -X PUT $P/device -H 'Content-Type: application/json' -d '{"device":"iPad Pro 11 landscape"}'
curl -X PUT $P/viewport -H 'Content-Type: application/json' -d '{"width":1024,"height":768,"deviceScaleFactor":2}'
curl -X PUT $P/geolocation -H 'Content-Type: application/json' -d '{"latitude":48.85,"longitude":2.35}'
curl -X PUT $P/media -H 'Content-Type: application/json' -d '{"colorScheme":"dark","reducedMotion":"reduce"}'
curl -X PUT $P/network-conditions -H 'Content-Type: application/json' -d '{"preset":"offline"}'
curl -X PUT $P/cpu-throttling -H 'Content-Type: application/json' -d '{"rate":2}'
curl -X PUT $P/javascript -H 'Content-Type: application/json' -d '{"enabled":false}'
curl -X PUT $P/permissions -H 'Content-Type: application/json' -d '{"permissions":["clipboard-read","clipboard-write"]}'
curl -X PUT $P/blocked-urls -H 'Content-Type: application/json' -d '{"patterns":["*.gif"]}'
curl -X POST $P/reload
curl $P/emulation | jq .
curl -X DELETE $P/emulation
```

Most changes apply immediately; viewport and media changes trigger a re-layout, user agent, headers and client hints affect the *next* requests, so reload when the server-rendered content depends on them.

## Inspecting what the page sees

`POST /api/v1/info` (or `GET …/pages/{pageId}/info`) reports the environment from the page's point of view — viewport, device pixel ratio, user agent, language, timezone, colour scheme, online state and element counts — which makes it the quickest way to verify an emulation setup.
