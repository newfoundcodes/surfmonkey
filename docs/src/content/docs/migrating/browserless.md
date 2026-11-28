---
title: From Browserless
description: Translate Browserless REST requests (screenshot, PDF, content, scrape and function) to Surfmonkey field by field, and see what has no counterpart.
sidebar:
  order: 2
keywords: [browserless, migrate, rest api, screenshot, pdf, content, scrape, function, puppeteer options]
---

Browserless has two ways in: REST endpoints that do one job per request, and WebSocket endpoints that a Puppeteer or Playwright script connects to. This page translates the REST endpoints. A script that connects over a WebSocket is a different move, covered in [From a Playwright or Puppeteer server](/migrating/playwright-puppeteer/).

:::note[Checked in November 2026]
The names and examples of Browserless on this page were checked against its REST API documentation and its OpenAPI document in November 2026. Where they disagree with this page, theirs are right about Browserless. The links are at the [end](#vendor-documentation).
:::

## Endpoints

| Browserless | Surfmonkey | Notes |
| --- | --- | --- |
| `/screenshot` | `POST /api/v1/screenshot` | An image in the response body, as in Browserless. |
| `/pdf` | `POST /api/v1/pdf` | A PDF in the response body. |
| `/content` | `POST /api/v1/content` | Browserless answers with the HTML itself. Surfmonkey wraps it in JSON; `jq -r .content` gives the HTML. |
| `/scrape` | `POST /api/v1/query` | One selector per request. Several selectors from one page load are several `query` steps of `POST /api/v1/automate`. |
| `/function` | `POST /api/v1/evaluate` | Surfmonkey runs an expression in the page, or the steps of `POST /api/v1/automate`. It does not run Node code that holds a `page` object. |
| `/download` | `GET /api/v1/sessions/{sessionId}/pages/{pageId}/downloads` | Downloads belong to a page of a session; see [Downloads and uploads](/guides/downloads-and-uploads/). |
| `/export` | `POST /api/v1/fetch` | The closest. Browserless streams the resource with its content type; `fetch` returns the document response (status, headers and, if asked, the body) as JSON. |
| `/performance` | `POST /api/v1/performance` | Not the same output. Browserless runs Lighthouse audits; Surfmonkey returns navigation timing, paint timing, resource counts and browser metrics. |
| `/unblock`, `/search`, `/map`, `/crawl`, `/smart-scrape`, `/scrapers`, BrowserQL | None | See [What has no counterpart](#what-has-no-counterpart). |

## Connecting and authenticating

Browserless wants a token in the query string of every request: `https://production-sfo.browserless.io/screenshot?token=YOUR_API_TOKEN` for its cloud, or the address of a container you run. Surfmonkey listens where you start it (`localhost:9876` by default), and a key travels in a header, so it is not part of the URL that proxies and access logs record: `X-API-Key: <key>`, or `Authorization: Bearer <key>`. A server that has no keys configured needs none; see [Authentication](/api/authentication/).

## Screenshots

A Browserless request that sets a viewport, waits for an element and sends a header:

```text title="Browserless"
curl -X POST 'https://production-sfo.browserless.io/screenshot?token=YOUR_API_TOKEN' \
  -H 'Content-Type: application/json' \
  -d '{
    "url": "https://example.com/",
    "options": { "fullPage": true, "type": "jpeg", "quality": 80 },
    "viewport": { "width": 1440, "height": 900, "deviceScaleFactor": 2 },
    "gotoOptions": { "waitUntil": "networkidle2", "timeout": 20000 },
    "waitForSelector": { "selector": "h1", "timeout": 5000 },
    "setExtraHTTPHeaders": { "Accept-Language": "de-DE,de;q=0.9" }
  }' -o page.jpg
```

The same request for Surfmonkey. Options move out of `options` to the top level, and the wait for the network is one field:

```sh
curl -X POST localhost:9876/api/v1/screenshot -H 'Content-Type: application/json' -d '{
  "url": "https://example.com/",
  "format": "jpeg",
  "quality": 80,
  "fullPage": true,
  "viewport": { "width": 1440, "height": 900, "deviceScaleFactor": 2 },
  "waitUntil": "networkalmostidle",
  "timeout": 20000,
  "waitForSelector": "h1",
  "extraHeaders": { "Accept-Language": "de-DE,de;q=0.9" }
}' -o page.jpg
```

### Fields every endpoint shares

These are the fields that Browserless shares between its endpoints. They work the same on `screenshot`, `pdf` and `content`.

<!-- fields: ScreenshotRequest, PDFRequest, ContentRequest -->
| Browserless | Surfmonkey | Notes |
| --- | --- | --- |
| `url`, `html` | `url`, `html` | The same names. With `html`, relative URLs resolve against `baseUrl`. |
| `gotoOptions.waitUntil` | `waitUntil` | `load` and `domcontentloaded` keep their names. `networkidle0` is `waitUntil: "networkidle"` and `networkidle2` is `waitUntil: "networkalmostidle"`. |
| `gotoOptions.timeout` | `timeout` | Milliseconds in both. In Surfmonkey it is the budget of the whole request: navigation, waits and capture share it. |
| `waitForSelector.selector` | `waitForSelector` | A string here, not an object. |
| `waitForSelector.visible` | `waitForVisible` | Set `waitForVisible: true` to wait for the element to be visible, not only present. |
| `waitForSelector.timeout`, `waitForFunction.timeout`, `waitForEvent.timeout` | `timeout` | One budget for everything, not one per wait. |
| `waitForFunction.fn` | `waitForFunction` | A JavaScript expression that is polled until it is truthy. |
| `waitForTimeout` | `waitForTimeout` | Milliseconds, after the page loaded. |
| `viewport`, with `isMobile` and `isLandscape` | `viewport` | `width`, `height`, `deviceScaleFactor` and `hasTouch` keep their names. `isMobile` is `viewport.mobile` and `isLandscape` is `viewport.landscape`. |
| `cookies` | `cookies` | The same keys: `name`, `value`, `domain`, `path`, `secure`, `httpOnly`, `sameSite`, `expires`, `url`. |
| `setExtraHTTPHeaders` | `extraHeaders` | Sent with every request the page makes. `headers` is for the request of the document only. |
| `userAgent.userAgent`, `userAgent.userAgentMetadata`, `userAgent.platform` | `userAgent`, `userAgentMetadata`, `platform` | Browserless takes one object; Surfmonkey has three fields at the top level. |
| `authenticate` | `credentials` | `credentials.username` and `credentials.password`, for HTTP authentication. |
| `setJavaScriptEnabled` | `javaScriptEnabled` | |
| `addScriptTag` | `injectScripts` | Sources of script, evaluated in every new document before the scripts of the page. To run one after the page loaded, use an `evaluate` step in `actions`. Browserless can also load a script from a URL; fetch it and send the source. |
| `addStyleTag` | `injectStyles` | Sources of CSS. Send the text of a stylesheet that you loaded from a URL. |
| `rejectResourceTypes` | `blockResourceTypes` | Surfmonkey names the types the way DevTools does (`Image`, `Stylesheet`, `Font`, …); `GET /api/v1/reference/resource-types` lists them. |
| `rejectRequestPattern` | `blockUrls` | Browserless patterns are regular expressions; Surfmonkey's are Chromium URL patterns with `*`, such as `*.google-analytics.com*`. |
| `requestInterceptors` | `interceptRules` | Both answer matching requests themselves. The shape of a rule differs; see [Network interception](/guides/network-interception/). |

### Screenshot options

<!-- fields: ScreenshotRequest -->
| Browserless | Surfmonkey | Notes |
| --- | --- | --- |
| `options.type` | `format` | `png`, `jpeg` or `webp`; PNG is the default in both. |
| `options.quality` | `quality` | 0–100, for JPEG and WebP. |
| `options.fullPage` | `fullPage` | |
| `options.clip` | `clip` | `x`, `y`, `width`, `height` and `scale`, at the top level instead of under `options`. |
| `options.omitBackground` | `omitBackground` | |
| `options.optimizeForSpeed` | `optimizeForSpeed` | |
| `emulateMediaType` | `media` | `screen` or `print`. Chromium takes `screen` for screenshots unless told otherwise. |
| `options.captureBeyondViewport` | `captureBeyondViewport` | On by default in Surfmonkey for full-page, element and clip captures. |
| `options.encoding` | `encoding` | `binary` or `base64` in both. Surfmonkey adds `encoding: "json"`, an envelope with the image and its size. |
| `selector` | `selector` | At the top level in both. Surfmonkey also takes `text=` and `role=` selectors; see [Selectors and frames](/guides/selectors-and-frames/). |
| `scrollPage` | `scrollToBottom` | `scrollDelayMs` sets the pause between the steps of the scroll. |

## PDFs

```text title="Browserless"
curl -X POST 'https://production-sfo.browserless.io/pdf?token=YOUR_API_TOKEN' \
  -H 'Content-Type: application/json' \
  -d '{
    "html": "<h1>Invoice 42</h1>",
    "options": {
      "format": "A4",
      "printBackground": true,
      "displayHeaderFooter": true,
      "footerTemplate": "<div style=\"font-size:9px;width:100%;text-align:center\"><span class=\"pageNumber\"></span></div>",
      "margin": { "top": "20mm", "bottom": "20mm", "left": "15mm", "right": "15mm" }
    }
  }' -o invoice.pdf
```

```sh
curl -X POST localhost:9876/api/v1/pdf -H 'Content-Type: application/json' -d '{
  "html": "<h1>Invoice 42</h1>",
  "format": "A4",
  "printBackground": true,
  "displayHeaderFooter": true,
  "footerTemplate": "<div style=\"font-size:9px;width:100%;text-align:center\"><span class=\"pageNumber\"></span></div>",
  "marginTop": "20mm", "marginBottom": "20mm", "marginLeft": "15mm", "marginRight": "15mm"
}' -o invoice.pdf
```

The `options` of Browserless's `/pdf` are the options of Puppeteer's `page.pdf()`, and almost all of them have a field of the same name:

<!-- fields: PDFRequest; also: pageNumber, totalPages -->
| Browserless | Surfmonkey | Notes |
| --- | --- | --- |
| `options.format` | `format` | `Letter`, `Legal`, `Tabloid`, `Ledger` and `A0` to `A6`: `format: "A4"`. |
| `options.width`, `options.height` | `width`, `height` | A length with a unit: `210mm`, `8.5in`. Either overrides `format`. |
| `options.landscape` | `landscape` | |
| `options.printBackground` | `printBackground` | Puppeteer's default is `false`; Surfmonkey's is `true`. Set `printBackground: false` if you relied on the default. |
| `options.displayHeaderFooter` | `displayHeaderFooter` | |
| `options.headerTemplate`, `options.footerTemplate` | `headerTemplate`, `footerTemplate` | The same templates, with the classes `date`, `title`, `url`, `pageNumber` and `totalPages`. |
| `options.margin` | `margin`, `marginTop`, `marginRight`, `marginBottom`, `marginLeft` | An object with `top`, `right`, `bottom` and `left` becomes the shorthand `margin`, or four fields. Puppeteer prints with no margin unless you give one; Surfmonkey leaves it to Chromium, about 1 cm. Send `margin: "0"` to keep the old output. |
| `options.scale` | `scale` | 0.1 to 2 in both. |
| `options.pageRanges` | `pageRanges` | `1-5, 8, 11-13` in both. |
| `options.preferCSSPageSize` | `preferCssPageSize` | Mind the case of `Css`. |
| `options.tagged` | `tagged` | |
| `options.outline` | `outline` | |
| `emulateMediaType` | `emulateMedia` | `print` by default; `emulateMedia: "screen"` prints what a reader sees on the screen. |

## Rendered HTML and scraping

`/content` takes a URL or HTML and returns the DOM after JavaScript ran:

```text title="Browserless"
curl -X POST 'https://production-sfo.browserless.io/content?token=YOUR_API_TOKEN' \
  -H 'Content-Type: application/json' \
  -d '{ "url": "https://example.com/", "waitForSelector": { "selector": "h1" } }'
```

```sh
curl -s -X POST localhost:9876/api/v1/content -H 'Content-Type: application/json' \
  -d '{ "url": "https://example.com/", "waitForSelector": "h1" }' | jq -r .content
```

`/scrape` takes a list of selectors and returns, for each, the elements with their text, HTML, attributes and size. Surfmonkey's `query` does that for one selector, with the position of each element as `rect`:

```text title="Browserless"
curl -X POST 'https://production-sfo.browserless.io/scrape?token=YOUR_API_TOKEN' \
  -H 'Content-Type: application/json' \
  -d '{ "url": "https://example.com/", "elements": [{ "selector": "h1" }, { "selector": "a" }] }'
```

```sh
curl -s -X POST localhost:9876/api/v1/automate -H 'Content-Type: application/json' -d '{
  "url": "https://example.com/",
  "steps": [
    { "type": "query", "name": "h1", "selector": "h1", "includeHtml": true },
    { "type": "query", "name": "a", "selector": "a" }
  ]
}' | jq '.steps[] | { name, count: .result.count, elements: [.result.elements[] | { text, attributes, rect }] }'
```

Each `query` step answers under its `name`, so the shape is one object per selector, as in Browserless. If you scraped a repeated structure, `POST /api/v1/extract` gives one record per item with the fields you name; see [Scraping and extraction](/guides/scraping/).

## Functions

`/function` runs a Node module that receives a Puppeteer `page`:

```text title="Browserless"
curl -X POST 'https://production-sfo.browserless.io/function?token=YOUR_API_TOKEN' \
  -H 'Content-Type: application/javascript' \
  -d 'export default async function ({ page }) {
  await page.goto("https://example.com/");
  return { data: { title: await page.title() }, type: "application/json" };
}'
```

Surfmonkey does not run code of yours on its side. What a short function does is a request, and a longer one is a list of steps. The title of a page is one expression:

```sh
curl -s -X POST localhost:9876/api/v1/evaluate -H 'Content-Type: application/json' \
  -d '{ "url": "https://example.com/", "expression": "document.title" }' | jq -c '{ result }'
```

A function that logs in, clicks and reads becomes the `steps` of `POST /api/v1/automate`; [From a Playwright or Puppeteer server](/migrating/playwright-puppeteer/) shows the translation call by call.

## What has no counterpart

- **`/unblock`, stealth and CAPTCHA solving.** Surfmonkey does not try to look like a person or solve what a site puts in front of a robot. `proxy` takes a proxy that you run or rent.
- **`/search`, `/map`, `/crawl`, `/smart-scrape`, `/scrapers` and BrowserQL.** Surfmonkey has no crawler and no query language of its own. `POST /api/v1/links` lists the links of a page and `POST /api/v1/batch` or `POST /api/v1/jobs` runs many requests, so a crawler can be built on them.
- **Lighthouse audits.** `POST /api/v1/performance` measures; it does not score.
- **`bestAttempt`.** A wait that runs out of time fails the request with `504 timeout`. Mark a step `optional` in `actions` to go on without it.
- **`waitForEvent`.** Wait for a flag that your page sets when the event fires, with `waitForFunction`.
- **`blockConsentModals`.** Surfmonkey keeps no list of consent dialogs. Hide the ones you meet with `hideSelectors`.
- **Regions and units of usage.** Where it runs, and how much it can do at once, is yours to decide; see [Scaling](/deployment/scaling/).

## Differences to know about

- Browserless starts a browser for each REST request and closes it at the end. Surfmonkey keeps its browsers running and gives each request an isolated context that is discarded afterwards; a `sessionId` makes a request use a context that lives on.
- A PDF without margins is printed edge to edge by Puppeteer, and with Chromium's margin of about 1 cm by Surfmonkey. Backgrounds are the other default that differs: see `printBackground` above.
- Surfmonkey rejects a field it does not know with `400 invalid_argument`, so a field that is left from the Browserless request is found at once, not ignored.
- A binary answer carries `Content-Disposition: inline` with a suggested file name. Add `?download=1` to ask for `attachment`.

## Vendor documentation

- [REST APIs](https://docs.browserless.io/rest-apis/intro): the endpoints and the token.
- [Request configuration](https://docs.browserless.io/rest-apis/request-configuration): the options that every endpoint shares.
- [OpenAPI document](https://docs.browserless.io/openapi.json): the body of each request.
- [Screenshot API](https://docs.browserless.io/docs/screenshot.html), [PDF API](https://docs.browserless.io/rest-apis/pdf), [Content API](https://docs.browserless.io/rest-apis/content), [Scrape API](https://docs.browserless.io/docs/scrape.html) and [Function API](https://docs.browserless.io/rest-apis/function).
