---
title: From ScreenshotOne
description: Translate ScreenshotOne take requests (screenshots, PDFs, HTML) to Surfmonkey, option by option, with the units, defaults and names that change.
sidebar:
  order: 5
keywords: [screenshotone, migrate, screenshot api, take, access_key, viewport_width, image_quality, wait_until, pdf, webhook]
---

ScreenshotOne is a hosted screenshot service with one endpoint, `/take`, that makes an image, a PDF or HTML depending on `format`. Surfmonkey has an endpoint for each of those, and the options keep their meaning. What changes is spelling (`snake_case` becomes `camelCase`), the unit of every duration (seconds become milliseconds), and the options that group several values (`viewport_width` and `viewport_height` become `viewport`).

:::note[Checked in November 2026]
The names, defaults and examples of ScreenshotOne on this page were checked against its documentation in November 2026. Where they disagree with this page, theirs are right about ScreenshotOne. The links are at the [end](#vendor-documentation).
:::

## Calls

| ScreenshotOne | Surfmonkey | Notes |
| --- | --- | --- |
| `/take`, image `format` | `POST /api/v1/screenshot` | `png`, `jpeg` or `webp`. PNG is the default here; ScreenshotOne's is JPEG. |
| `/take`, `format=pdf` | `POST /api/v1/pdf` | |
| `/take`, `format=html` | `POST /api/v1/content` | The HTML is the `content` of a JSON document. |
| `/take`, `format=markdown` | None | Convert the HTML, or take the plain text from `POST /api/v1/text`. |
| `/take`, `async=true` and `webhook_url` | `POST /api/v1/jobs` with `callbackUrl` | See [Asynchronous requests](#asynchronous-requests). |
| `/take` as a `GET` link | `GET /api/v1/screenshot` with a short-lived token | See [Authenticating](#authenticating). |
| `format=gif`, `jp2`, `tiff`, `avif` or `heif` | None | Convert a PNG after the capture. |

## Authenticating

ScreenshotOne takes `access_key` as a query parameter, or `X-Access-Key` as a header. Surfmonkey takes a key in a header only: `X-API-Key: <key>` or `Authorization: Bearer <key>`. It refuses a long-lived key in a URL, because URLs are logged, kept in histories and sent in referrers; see [Authentication](/api/authentication/).

ScreenshotOne's `signature` exists so that a link can sit in a page without the key. Mint a short-lived token for that (`POST /api/v1/auth/tokens`), and give it a path prefix to be good for, so a link that leaks is good for one thing only. See [Short-lived tokens for URLs](/api/authentication/#short-lived-tokens-for-urls). The `GET` form of the screenshot takes the common options as query parameters: `url`, `fullPage`, `format`, `quality`, `viewport.width`, `viewport.height`, `device`, `waitUntil`, `selector` and `encoding`. Anything else is a `POST`.

## A screenshot

```text title="ScreenshotOne"
curl -X POST https://api.screenshotone.com/take \
  -H 'Content-Type: application/json' \
  -H 'X-Access-Key: YOUR_ACCESS_KEY' \
  -d '{
    "url": "https://example.com/",
    "format": "webp",
    "image_quality": 80,
    "viewport_width": 1440,
    "viewport_height": 900,
    "device_scale_factor": 2,
    "full_page": true,
    "dark_mode": true,
    "hide_selectors": [".cookie-banner", ".chat-widget"],
    "delay": 2,
    "timeout": 30,
    "wait_until": ["networkidle2"],
    "wait_for_selector": "h1"
  }' -o page.webp
```

The same request for Surfmonkey. The viewport is one object, and `delay` and `timeout` are now in milliseconds:

```sh
curl -X POST localhost:9876/api/v1/screenshot -H 'Content-Type: application/json' -d '{
  "url": "https://example.com/",
  "format": "webp",
  "quality": 80,
  "viewport": { "width": 1440, "height": 900, "deviceScaleFactor": 2 },
  "fullPage": true,
  "colorScheme": "dark",
  "hideSelectors": [".cookie-banner", ".chat-widget"],
  "delayMs": 2000,
  "timeout": 30000,
  "waitUntil": "networkalmostidle",
  "waitForSelector": "h1"
}' -o page.webp
```

### Screenshot options

<!-- fields: ScreenshotRequest -->
| ScreenshotOne | Surfmonkey | Notes |
| --- | --- | --- |
| `url`, `html` | `url`, `html` | The same names. With `html`, relative URLs resolve against `baseUrl`. `markdown` has no counterpart. |
| `format` | `format` | `png`, `jpeg` or `webp`. `jpg` is spelled `jpeg`. |
| `image_quality` | `quality` | 0 to 100, for JPEG and WebP. |
| `viewport_width`, `viewport_height` | `viewport.width`, `viewport.height` | Both are 1280 wide; ScreenshotOne is 1024 high and Surfmonkey is 800. |
| `device_scale_factor` | `viewport.deviceScaleFactor` | |
| `viewport_device` | `device` | The names differ: ScreenshotOne's `galaxy_s9+_landscape` is a device name such as `iPhone 14 Pro` here. `GET /api/v1/reference/devices` lists them. |
| `full_page` | `fullPage` | |
| `full_page_scroll` | `scrollToBottom` | Scrolls through the page first, so that lazy-loaded content is there. `scrollDelayMs` sets the pause between the scrolls. |
| `selector` | `selector` | The element is captured instead of the page. An element that never shows up ends in `504 timeout`. |
| `clip_x`, `clip_y`, `clip_width`, `clip_height` | `clip` | One object with `x`, `y`, `width` and `height`. |
| `omit_background` | `omitBackground` | For PNG. |
| `delay` | `delayMs` | ScreenshotOne counts seconds; Surfmonkey counts milliseconds. |
| `timeout` | `timeout` | Seconds become milliseconds. ScreenshotOne's default is 60 seconds and its limit 90; Surfmonkey's default is the server's `requestTimeout`, 60 seconds unless you changed it. |
| `wait_until` | `waitUntil` | An array becomes one value: `load` and `domcontentloaded` keep their names, `networkidle0` is `networkidle` and `networkidle2` is `networkalmostidle`. |
| `wait_for_selector` | `waitForSelector` | One selector. Use a selector list (`a, b`) for either of two. |
| `dark_mode` | `colorScheme` | `colorScheme: "dark"`. |
| `reduced_motion` | `reducedMotion` | `reducedMotion: "reduce"`. |
| `media_type` | `media` | `screen` or `print`. |
| `hide_selectors` | `hideSelectors` | The elements keep their space on the page. `removeSelectors` takes them out of the page, so the rest moves up. |
| `block_requests` | `blockUrls` | Patterns with `*`. |
| `block_ads`, `block_trackers` | `blockPresets` | `"blockPresets": ["no-trackers"]` does both, because the list has advertising and tracking hosts together. It is Surfmonkey's list, not ScreenshotOne's; [Block presets](/guides/network-interception/#block-presets) says what is on it. |
| `styles` | `injectStyles` | An array of the CSS texts. |
| `click` | `actions` | A step: `{ "type": "click", "selector": ".accept" }`. It runs after the page loaded and before the capture. |
| `scripts` | `actions` | An `evaluate` step: `{ "type": "evaluate", "expression": "document.title" }`. A script that has to run before the scripts of the page goes in `injectScripts`. |
| `user_agent` | `userAgent` | |
| `headers` | `extraHeaders` | A list of `Name:Value` strings becomes an object of names and values. `headers` is for the request of the document only. |
| `cookies` | `cookies` | A list of `name=value; Domain=…` strings becomes a list of objects with `name`, `value`, `domain` and the flags `secure` and `httpOnly`. |
| `authorization` | `headers` | An `Authorization` header for the request of the document: `{ "Authorization": "Basic …" }`. For HTTP authentication that the server asks for, use `credentials`. |
| `time_zone` | `timezone` | An IANA name, such as `Europe/Madrid`. |
| `geolocation_latitude`, `geolocation_longitude`, `geolocation_accuracy` | `geolocation` | One object with `latitude`, `longitude` and `accuracy`. |
| `ignore_host_errors` | `failOnNetworkError` | `failOnNetworkError: false` captures the error page that Chromium shows when a connection fails. A host that cannot be found is refused first, by the URL policy, with `403 url_denied`. |
| `error_on_selector_not_found` | `selector` | Always the case in Surfmonkey: a `selector` or a `waitForSelector` that is not found in time ends the request with `504 timeout`. |
| `response_type` | `encoding` | `by_format` is `binary`. `json` is `encoding: "json"`, which wraps the image as base64 in an envelope with its size. `empty` has no counterpart. |

### Failing on what the page says

`fail_if_content_contains` and `fail_if_content_missing` stop a request when a text is on the page, or is not. Surfmonkey has `assert` steps, which stop when an expression is false, and put your message in the error:

```sh
curl -X POST localhost:9876/api/v1/screenshot -H 'Content-Type: application/json' -d '{
  "url": "https://example.com/",
  "actions": [
    { "type": "assert", "expression": "document.querySelector(\"h1\") !== null", "message": "the page has no heading" },
    { "type": "assert", "expression": "!document.body.innerText.includes(\"Access denied\")", "message": "the site blocked the request" }
  ]
}' -o page.png
```

A failed `assert` ends the request with `422 step_failed`, and your `message` in its detail. See [Automation](/guides/automation/).

## A PDF

```text title="ScreenshotOne"
curl -X POST https://api.screenshotone.com/take \
  -H 'Content-Type: application/json' \
  -H 'X-Access-Key: YOUR_ACCESS_KEY' \
  -d '{
    "url": "https://example.com/",
    "format": "pdf",
    "pdf_paper_format": "a4",
    "pdf_margin": "20px",
    "pdf_print_background": true,
    "pdf_landscape": true
  }' -o page.pdf
```

```sh
curl -X POST localhost:9876/api/v1/pdf -H 'Content-Type: application/json' -d '{
  "url": "https://example.com/",
  "format": "A4",
  "margin": "20px",
  "printBackground": true,
  "landscape": true
}' -o page.pdf
```

<!-- fields: PDFRequest -->
| ScreenshotOne | Surfmonkey | Notes |
| --- | --- | --- |
| `pdf_paper_format` | `format` | `a0` to `a6`, `legal`, `letter` and `tabloid` are written `A0` to `A6`, `Legal`, `Letter` and `Tabloid`. Both default to Letter. |
| `pdf_margin` | `margin` | A length with a unit, such as `20px` or `10mm`. ScreenshotOne's default is no margin; Surfmonkey leaves it to Chromium, about 1 cm. Send `margin: "0"` to keep the old output. |
| `pdf_margin_top`, `pdf_margin_right`, `pdf_margin_bottom`, `pdf_margin_left` | `marginTop`, `marginRight`, `marginBottom`, `marginLeft` | One side each, with a unit. |
| `pdf_print_background` | `printBackground` | ScreenshotOne's default is false; Surfmonkey's is true. Send `printBackground: false` if you relied on it. |
| `pdf_landscape` | `landscape` | |
| `media_type` | `emulateMedia` | `print` by default in Surfmonkey's PDFs. |
| `pdf_fit_one_page` | None | See [One page, whatever the length](/migrating/gotenberg/#one-page-whatever-the-length). |

The waits, the cookies and the headers of the screenshot table work for PDFs too.

## Asynchronous requests

`async=true` makes ScreenshotOne answer at once and send the result to `webhook_url`. Surfmonkey's jobs queue the request, run it, and send the finished job to `callbackUrl`, signed with a secret if you give one. The webhook carries the job, not the file: fetch the file from `GET /api/v1/jobs/{jobId}/result`.

```sh
curl -X POST localhost:9876/api/v1/jobs -H 'Content-Type: application/json' -d '{
  "type": "pdf",
  "request": { "url": "https://example.com/", "format": "A4" },
  "callbackUrl": "https://hooks.example.com/render"
}'
```

`type` is the name of any one-shot endpoint, and `request` is the body that endpoint takes. See [Jobs](/guides/jobs/).

## What has no counterpart

- **The `cache` and `cache_ttl` options.** They are not request parameters here. The [render cache](/configuration/cache/) is a server setting, off by default: with `cache.enabled` the server keeps the answer to the same request for `cache.ttl`, and a client asks for a fresh one with `Cache-Control: no-cache`. It keeps answers in the memory of one server and does not store files; for a copy that outlives a restart or is shared, put a cache or your own storage in front of it, keyed on a hash of the request. See [Are results cached?](/operations/faq/#are-results-cached).
- **`block_cookie_banners`, `block_chats` and `block_banners_by_heuristics`.** Surfmonkey keeps no lists of consent dialogs or chat widgets. Name what you want gone in `blockUrls`, `hideSelectors` or `removeSelectors`, or click the accept button with an `actions` step.
- **`ip_country_code` and the proxy network.** Surfmonkey does not bring proxies. `proxy` takes one that you run or rent.
- **Storage of the result.** There is no hosted copy of a result and no upload to your bucket. Write the bytes where you want them.
- **`format=markdown`, `gif`, `jp2`, `tiff`, `avif` and `heif`.** Chromium's screenshot call does not make them. Convert a PNG, or the HTML from `POST /api/v1/content`.
- **`pdf_fit_one_page`.** See [the PDF table](#a-pdf).

## Differences to know about

- Surfmonkey rejects a field it does not know with `400 invalid_argument`, so a leftover ScreenshotOne option is found at once, not ignored.
- A failed request comes back from Surfmonkey as a problem document with a stable `code`; see [Errors](/api/errors/).
- What a plan of ScreenshotOne limits, Surfmonkey limits with settings you choose: `limits` for the server, and rates and quotas for each key or tenant. See [Tenants and quotas](/guides/tenants-and-quotas/).

## Vendor documentation

- [Options](https://screenshotone.com/docs/options/): every option, with its default and unit.
- [Getting started](https://screenshotone.com/docs/getting-started/): the `/take` endpoint and the access key.
- [PDF generation](https://screenshotone.com/docs/pdf-generation-api/): the options of a PDF.
