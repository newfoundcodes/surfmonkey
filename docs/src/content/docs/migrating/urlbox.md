---
title: From urlbox
description: Translate urlbox render requests (screenshots, PDFs, HTML) to Surfmonkey, option by option, and see what a hosted service does that a server you run does not.
sidebar:
  order: 4
keywords: [urlbox, migrate, screenshot api, render sync, render async, retina, hide_selector, pdf options, render link]
---

urlbox is a hosted service. You send it a URL and options, it renders the page in its own browsers, stores the result and, by default, answers with the address of the stored file. Surfmonkey replaces the rendering. It does not store anything, so the parts of urlbox that are storage and delivery (the cache, the CDN address, the signed links) are yours to put back, as [the end of this page](#what-has-no-counterpart) says.

:::note[Checked in November 2026]
The names, defaults and examples of urlbox on this page were checked against its documentation in November 2026. Where they disagree with this page, theirs are right about urlbox. The links are at the [end](#vendor-documentation).
:::

## Calls

| urlbox | Surfmonkey | Notes |
| --- | --- | --- |
| `POST /v1/render/sync`, image `format` | `POST /api/v1/screenshot` | `png`, `jpeg` or `webp`. |
| `POST /v1/render/sync`, `format: pdf` | `POST /api/v1/pdf` | |
| `POST /v1/render/sync`, `format: html` | `POST /api/v1/content` | The HTML is the `content` of a JSON document. |
| `POST /v1/render/sync`, `format: mp4` or `webm` | `POST /api/v1/record` | The closest. It records the viewport for the time you give it. |
| `POST /v1/render/async` with `webhook_url` | `POST /api/v1/jobs` with `callbackUrl` | See [Asynchronous renders](#asynchronous-renders). |
| `GET /v1/render/{renderId}` | `GET /api/v1/jobs/{jobId}` | The status of a job, and `GET /api/v1/jobs/{jobId}/result` for its result. |
| A signed render link | `GET /api/v1/screenshot` with a short-lived token | See [Links in a page](#links-in-a-page). |
| `format: avif`, `svg` or `md` | None | |

## Authenticating

urlbox wants the secret key as a bearer token: `Authorization: Bearer YOUR_URLBOX_SECRET`. Surfmonkey accepts the same header with one of its own keys, and `X-API-Key: <key>` as well. A server that has no keys configured needs neither. See [Authentication](/api/authentication/).

## A screenshot

```text title="urlbox"
curl -X POST https://api.urlbox.com/v1/render/sync \
  -H 'Authorization: Bearer YOUR_URLBOX_SECRET' \
  -H 'Content-Type: application/json' \
  -d '{
    "url": "https://example.com/",
    "format": "png",
    "width": 1440,
    "height": 900,
    "retina": true,
    "full_page": true,
    "dark_mode": true,
    "hide_selector": ".cookie-banner, .chat-widget",
    "delay": 500,
    "wait_for": "h1",
    "response_type": "binary"
  }' -o page.png
```

The same request for Surfmonkey. The size and the pixel density go into one object, and a list of selectors is a list:

```sh
curl -X POST localhost:9876/api/v1/screenshot -H 'Content-Type: application/json' -d '{
  "url": "https://example.com/",
  "format": "png",
  "viewport": { "width": 1440, "height": 900, "deviceScaleFactor": 2 },
  "fullPage": true,
  "colorScheme": "dark",
  "hideSelectors": [".cookie-banner", ".chat-widget"],
  "delayMs": 500,
  "waitForSelector": "h1"
}' -o page.png
```

### What comes back

Left to its default, urlbox answers with JSON: `renderUrl`, the address of the stored image, which lives for 30 days, and its `size`. `response_type: "binary"` answers with the image instead, and that is what Surfmonkey does always. If your code reads `renderUrl` and hands it to a browser or an email, it needs a place for the file now: write the bytes to your object storage, and put your own URL where urlbox's was.

When the code wants a JSON document and not a file, `encoding: "json"` wraps the image, as base64, in an envelope with its width, height and size:

```sh
curl -s -X POST localhost:9876/api/v1/screenshot -H 'Content-Type: application/json' \
  -d '{ "url": "https://example.com/", "encoding": "json" }' \
  | jq '{ contentType, width, height, size }'
```

### Screenshot options

<!-- fields: ScreenshotRequest -->
| urlbox | Surfmonkey | Notes |
| --- | --- | --- |
| `url`, `html` | `url`, `html` | The same names. With `html`, relative URLs resolve against `baseUrl`. |
| `format` | `format` | `png`, `jpeg` or `webp`. PNG is Surfmonkey's default. |
| `full_page` | `fullPage` | |
| `width`, `height` | `viewport.width`, `viewport.height` | urlbox's default is 1280 by 1024; Surfmonkey's is 1280 by 800. Set both if the crop of a page that is not full-page must be the same. |
| `retina` | `viewport.deviceScaleFactor` | `retina: true` is `viewport.deviceScaleFactor: 2`. |
| `selector` | `selector` | The element is captured instead of the page. |
| `clip` | `clip` | `"x,y,width,height"` as a string becomes an object with `x`, `y`, `width` and `height`. |
| `quality` | `quality` | 0 to 100, for JPEG and WebP. |
| `transparent` | `omitBackground` | For PNG. |
| `bg_color` | `backgroundColor` | An object with `r`, `g`, `b` and `a`, not a CSS color. |
| `dark_mode` | `colorScheme` | `colorScheme: "dark"`. |
| `reduced_motion` | `reducedMotion` | `reducedMotion: "reduce"`. |
| `media` | `media` | `screen` or `print`. |
| `hide_selector` | `hideSelectors` | A comma-separated string becomes an array. The elements keep their space on the page; `removeSelectors` takes them out of the page, so the rest moves up. |
| `delay` | `delayMs` | Milliseconds in both. |
| `wait_for` | `waitForSelector` | |
| `wait_until` | `waitUntil` | `loaded` is `load` and `domloaded` is `domcontentloaded`. The closest to `requestsfinished` is `networkidle`, and to `mostrequestsfinished` it is `networkalmostidle`. |
| `timeout` | `timeout` | Milliseconds in both. urlbox's default is 30 seconds; Surfmonkey's is the server's `requestTimeout`, 60 seconds unless you changed it. |
| `block_urls` | `blockUrls` | Patterns with `*`, as in urlbox. |
| `block_ads` | `blockPresets` | `"blockPresets": ["no-trackers"]` blocks advertising, analytics and tracking hosts from a list that comes with Surfmonkey. It is not urlbox's list; [Block presets](/guides/network-interception/#block-presets) says what is on it. |
| `css` | `injectStyles` | The text of a stylesheet. |
| `js` | `actions` | An `evaluate` step, `{ "type": "evaluate", "expression": "document.title = 'Report'" }`, runs after the page loaded and before the capture. A script that has to run before the scripts of the page goes in `injectScripts`. |
| `click`, `hover` | `actions` | One step each: `{ "type": "click", "selector": ".accept" }` and `{ "type": "hover", "selector": ".menu" }`. The steps run after the page loaded and before the capture. |
| `cookie` | `cookies` | A list of `name=value` strings becomes a list of objects with `name`, `value` and either `domain` or `url`. |
| `header` | `extraHeaders` | A list of strings becomes an object of names and values. `headers` is for the request of the document only. |
| `user_agent` | `userAgent` | The full string. `device` applies the user agent and the screen of a known device at once, such as `iPhone 14 Pro`. |
| `accept_lang` | `acceptLanguage` | |
| `platform` | `platform` | |
| `proxy` | `proxy` | The address of a proxy, as a URL such as `http://proxy.internal:3128`. |
| `disable_js` | `javaScriptEnabled` | Inverted: `disable_js: true` is `javaScriptEnabled: false`. |
| `fail_on_4xx`, `fail_on_5xx` | `failOnHttpError` | One switch for both: it fails when the document's status is 400 or higher. |

## A PDF

```text title="urlbox"
curl -X POST https://api.urlbox.com/v1/render/sync \
  -H 'Authorization: Bearer YOUR_URLBOX_SECRET' \
  -H 'Content-Type: application/json' \
  -d '{
    "url": "https://example.com/",
    "format": "pdf",
    "pdf_page_size": "A4",
    "pdf_margin": "none",
    "pdf_orientation": "landscape",
    "response_type": "binary"
  }' -o page.pdf
```

```sh
curl -X POST localhost:9876/api/v1/pdf -H 'Content-Type: application/json' -d '{
  "url": "https://example.com/",
  "format": "A4",
  "margin": "0",
  "landscape": true
}' -o page.pdf
```

<!-- fields: PDFRequest; also: pageNumber, totalPages -->
| urlbox | Surfmonkey | Notes |
| --- | --- | --- |
| `pdf_page_size` | `format` | urlbox's default is A4; Surfmonkey's is `Letter`. Send `format: "A4"` to keep A4. |
| `pdf_page_width`, `pdf_page_height` | `width`, `height` | urlbox takes pixels as numbers. Surfmonkey takes a string with a unit, such as `794px` or `210mm`. |
| `pdf_page_range` | `pageRanges` | `1-5, 8` in both. |
| `pdf_orientation` | `landscape` | `pdf_orientation: "landscape"` is `landscape: true`. |
| `pdf_margin` | `margin` | urlbox prints with no margin unless told to, and `none` is `margin: "0"`. Surfmonkey leaves the margin to Chromium, about 1 cm, so send `margin: "0"` to keep the old output. For `default` and `minimum`, choose the size: Surfmonkey has no names for them. |
| `pdf_margin_top`, `pdf_margin_right`, `pdf_margin_bottom`, `pdf_margin_left` | `marginTop`, `marginRight`, `marginBottom`, `marginLeft` | Pixels as numbers become strings with a unit. |
| `pdf_background` | `printBackground` | True by default in both. |
| `pdf_show_header`, `pdf_header` | `displayHeaderFooter`, `headerTemplate` | The template is an HTML fragment with the classes `date`, `title`, `url`, `pageNumber` and `totalPages`. |
| `pdf_show_footer`, `pdf_footer` | `displayHeaderFooter`, `footerTemplate` | |
| `pdf_scale` | `scale` | 0.1 to 2 in both. |
| `media` | `emulateMedia` | `print` by default in both for PDFs. |

The waits, the cookies and the headers of the screenshot table work for PDFs too.

## Asynchronous renders

urlbox's `/v1/render/async` answers at once with an id, and tells `webhook_url` when the render is done. Surfmonkey's jobs do the same: the request is queued, a worker runs it, and the finished job is sent to `callbackUrl`, signed with a secret if you give one.

```text title="urlbox"
curl -X POST https://api.urlbox.com/v1/render/async \
  -H 'Authorization: Bearer YOUR_URLBOX_SECRET' \
  -H 'Content-Type: application/json' \
  -d '{ "url": "https://example.com/", "format": "png", "webhook_url": "https://hooks.example.com/render" }'
```

```sh
curl -X POST localhost:9876/api/v1/jobs -H 'Content-Type: application/json' -d '{
  "type": "screenshot",
  "request": { "url": "https://example.com/", "format": "png" },
  "callbackUrl": "https://hooks.example.com/render"
}'
```

The webhook of Surfmonkey carries the job document and a `Surfmonkey-Signature` header, not the render. Fetch the file from `GET /api/v1/jobs/{jobId}/result`. See [Jobs](/guides/jobs/).

## Links in a page

A urlbox render link is an address that renders when it is opened, signed with a token computed from the options, so it can sit in an `<img>` tag. Surfmonkey has the same shape with a different guard. The `GET` form of the screenshot takes the common options as query parameters, and a short-lived token that you mint (`POST /api/v1/auth/tokens`) lets a page call it without showing a key:

```sh
curl -G localhost:9876/api/v1/screenshot \
  --data-urlencode 'url=https://example.com/' \
  -d fullPage=true -d format=webp -d viewport.width=1280 -d viewport.height=800 \
  -o page.webp
```

The token expires, and can be limited to one path prefix. See [Short-lived tokens for URLs](/api/authentication/#short-lived-tokens-for-urls). A link that must stay valid for months cannot be made this way: render once, store the file, and link to the file.

## What has no counterpart

- **Storage, the cache and the CDN.** `ttl`, `renderUrl`, the urlbox storage options and the stored copy do not exist, because Surfmonkey keeps no stored copies: put the file in your own storage, or put a cache in front of the server and key it on a hash of the request. What it can do is keep the answer to the same request in memory for a few minutes, the [render cache](/configuration/cache/) that is off by default; see [Are results cached?](/operations/faq/#are-results-cached).
- **`hide_cookie_banners` and `click_accept`.** Surfmonkey keeps no list of consent dialogs. Name what you want gone in `hideSelectors` or `removeSelectors`, or click the accept button with an `actions` step.
- **`solve_captchas` and the proxy network.** Surfmonkey does not get past a CAPTCHA, and does not bring proxies. `proxy` takes one that you run or rent.
- **`thumb_width`, `thumb_height`, `img_fit` and `max_height`.** Surfmonkey makes the image the page makes. Resize it in your image pipeline.
- **`avif`, `svg` and `md`.** Chromium's screenshot call does not make AVIF; convert a PNG. For Markdown, convert the HTML from `POST /api/v1/content`, or take the plain text from `POST /api/v1/text`.
- **Signed links that never expire.** See [Links in a page](#links-in-a-page).

## Differences to know about

- urlbox accepts its options in `snake_case` or `camelCase`. Surfmonkey accepts `camelCase` only, and rejects a field it does not know with `400 invalid_argument`, so a leftover urlbox option is found at once, not ignored.
- urlbox's options may come in a query string. Surfmonkey's `GET` forms take a short list of them; everything else is `POST` with a JSON body.
- A render that fails comes back from urlbox with an `error` object. Surfmonkey answers with a problem document and a stable `code`; see [Errors](/api/errors/).
- urlbox limits what a plan may do. Surfmonkey's limits are yours to set, for the server as `limits` and for each key or tenant as rates and quotas; see [Tenants and quotas](/guides/tenants-and-quotas/).

## Vendor documentation

- [API reference](https://urlbox.com/docs/api): the endpoints, the authentication and the responses.
- [Render options](https://urlbox.com/docs/options): every option, with its default.
- [Render links](https://urlbox.com/docs/render-links): signed links, and the `response_type` of a link.
- [Sync and async](https://urlbox.com/docs/guides/sync-vs-async): webhooks and polling.
