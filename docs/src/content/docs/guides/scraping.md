---
title: Scraping and extraction
description: Read rendered HTML and text, pull metadata, links, images, tables, forms, headings, fonts and structured data, run an SEO audit, query elements and extract repeated structures into JSON.
sidebar:
  order: 4
keywords: [scraping, extraction, metadata, open graph, json-ld, tables, links, css selectors, xpath, evaluate javascript]
---

All extraction endpoints are one-shot `POST /api/v1/<name>` operations that take the common navigation and emulation fields plus a few options, and return JSON. Inside a session the same operations live under `…/pages/{pageId}/dom/<name>` and operate on the current document without navigating.

Most of them respond with `{ "data": …, "meta": … }`; `content`, `text`, `extract`, `query`, `cookies`, `console`, `har`, `accessibility`, `performance` and `info` use named fields instead. `meta.navigation` always carries the final URL, status, redirects and timing.

## Rendered HTML and text

```sh
curl -s -X POST localhost:9876/api/v1/content -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","selector":"main"}' | jq -r .content

curl -s -X POST localhost:9876/api/v1/text -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","textContent":false}' | jq -r .content
```

`/content` returns `outerHTML` of the document (or of `selector`) *after* JavaScript ran — what the DOM looks like, not what the server sent. `/text` returns `innerText` (visible text with layout-aware line breaks); `textContent: true` switches to raw `textContent`.

## Metadata

```sh
curl -s -X POST localhost:9876/api/v1/metadata -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com"}' | jq .data
```

```json
{
  "url": "https://example.com/",
  "title": "Example Domain",
  "description": "…",
  "lang": "en",
  "charset": "UTF-8",
  "canonical": "https://example.com/",
  "robots": "", "viewport": "width=device-width", "themeColor": "", "generator": "", "author": "", "keywords": "",
  "meta": { "description": "…", "viewport": "…" },
  "openGraph": { "title": "…", "image": "…" },
  "twitter": { "card": "summary_large_image" },
  "links": { "canonical": "…", "manifest": "…" },
  "icons": [{ "rel": "icon", "href": "https://example.com/favicon.ico" }],
  "alternates": [{ "href": "…", "hreflang": "de" }],
  "jsonLd": [{ "@context": "https://schema.org", "@type": "Organization" }],
  "headings": { "h1": ["Example Domain"], "h2": [], "h3": [] },
  "feeds": [{ "href": "https://example.com/feed.xml", "type": "application/rss+xml" }]
}
```

## Links and images

```sh
curl -s -X POST localhost:9876/api/v1/links -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com","unique":true,"limit":500}' | jq '.data.links[] | select(.internal==false) | .href'

curl -s -X POST localhost:9876/api/v1/images -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com"}' | jq '.data.images[] | select(.alt==null or .alt=="") | .src'
```

Each link carries `href` (absolute), `text`, `title`, `rel`, `target`, `scheme`, `host`, `internal`, `nofollow` and `visible`. Images include `<img>`, `<picture>` sources and CSS background images with natural and displayed dimensions and lazy-loading hints.

## Tables and forms

```sh
curl -s -X POST localhost:9876/api/v1/tables -H 'Content-Type: application/json' \
  -d '{"url":"https://en.wikipedia.org/wiki/List_of_countries_by_population","selector":"table.wikitable","limit":1,"maxRows":300}' \
  | jq '.data.tables[0].records[:3]'
```

Tables come back as `headers`, `rows` (arrays) and — when a header row exists — `records` (objects keyed by header). Forms list every control with `type`, `name`, `value` (passwords excluded), `options`, `label`, a stable `selector` and visibility, which is exactly what you need to drive the form with [input actions](/guides/input/).

## Structured data and SEO

```sh
curl -s -X POST localhost:9876/api/v1/structured-data -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com"}' | jq '.data | {jsonLd: (.jsonLd|length), microdata: (.microdata|length), rdfa: (.rdfa|length)}'

curl -s -X POST localhost:9876/api/v1/seo -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com"}' | jq '.data | {score, titleLength, descriptionLength, wordCount, issues}'
```

The SEO audit scores the page (100 minus weighted issues) and lists findings such as `missing-description`, `title-too-long`, `multiple-h1`, `images-without-alt`, `heading-skip`, `missing-canonical`, `not-https`, `thin-content`, `missing-og`, `missing-structured-data`, each with a severity. `/headings` returns the outline and `/fonts` the declared `@font-face` families and the families actually used.

## Querying elements

```sh
curl -s -X POST localhost:9876/api/v1/query -H 'Content-Type: application/json' -d '{
  "url": "https://example.com",
  "selector": "a[href]",
  "text": "More",
  "visibleOnly": true,
  "attributes": ["href", "class"],
  "includeHtml": false,
  "limit": 20
}' | jq '.elements[] | {tag, text, href, rect}'
```

`selector` or `xpath` selects elements; `text` filters by contained text. `selector` is not limited to CSS — `text=Add to cart`, `role=link[name='Next']`, `testid=price`, `label=Email`, chained with `>>` and refined with `nth=` or `visible=`, see [Selectors and frames](/guides/selectors-and-frames/) — and `frameSelector`/`frameId` run the query inside an iframe, with element boxes translated to main-frame coordinates. Each element reports its tag, id, classes, attributes, text, value, `href`/`src`, bounding `rect`, visibility, an XPath and a generated CSS path you can feed back into other endpoints. `/find` searches visible text and returns the matching elements with context.

## Declarative extraction

`/extract` turns repeated structures into records. `root` selects the item containers; each field is resolved relative to its container.

The [element picker](/guides/element-picker/) writes the `root` and the selectors for you: you click an item and the values in it on the page, and it hands you this request.

```json
{
  "url": "https://books.example.com/catalogue",
  "root": "article.product",
  "fields": [
    { "name": "title", "selector": "h3 a", "attribute": "title" },
    { "name": "url", "selector": "h3 a", "attribute": "href" },
    { "name": "price", "selector": ".price_color", "regex": "([0-9.]+)" },
    { "name": "rating", "selector": ".star-rating", "attribute": "class", "regex": "star-rating (\\w+)" },
    { "name": "tags", "selector": ".tag", "multiple": true },
    { "name": "image", "xpath": ".//img/@src" },
    { "name": "stock", "selector": ".availability", "default": "unknown" }
  ],
  "limit": 100
}
```

```json
{
  "total": 20,
  "count": 20,
  "items": [
    { "title": "A Light in the Attic", "url": "https://…", "price": "51.77", "rating": "Three", "tags": ["poetry"], "image": "https://…", "stock": "In stock" }
  ],
  "meta": { "navigation": { "…": "…" }, "durationMs": 702 }
}
```

Field rules:

- `selector` (CSS) or `xpath`, relative to the item root. Without `root` the whole document is one item.
- `attribute` reads an attribute; `html` returns `innerHTML`, `outerHTML` the element markup. Relative `href`/`src` values are made absolute.
- `multiple` collects every match into an array.
- `regex` is applied to the value; the first capture group (or the whole match) is returned.
- `trim` defaults to `true`; `default` is used when nothing matched.

Combine with `actions` to paginate or load more before extracting, or with `waitForSelector` so client-rendered lists are complete.

The same extraction runs from a shell, with no server, as `surfmonkey extract`; a field is written `NAME=SELECTOR`, with `@attribute` after the selector to read an attribute and `[]` after the name to collect every match, and the records can be printed as JSON, JSON Lines or CSV:

```sh
surfmonkey extract https://books.example.com/catalogue --root article.product \
  --field 'title=h3 a@title' --field 'price=.price_color' --field 'tags[]=.tag' \
  --limit 100 --format csv -o books.csv
```

`--data` takes the whole request of the endpoint (with `actions`, a `proxy`, fields with a `regex`) from a file or from standard input; see [the command](/reference/cli/#extract-content-and-har).

## Running your own JavaScript

```sh
curl -s -X POST localhost:9876/api/v1/evaluate -H 'Content-Type: application/json' -d '{
  "url": "https://example.com",
  "expression": "(selector) => Array.from(document.querySelectorAll(selector)).map(a => a.href)",
  "args": ["a[href]"]
}' | jq .result
```

`expression` may be an expression (`document.title`), a function (`() => …`, `function () { … }`, `async () => …`) or statements. Functions are called with `args`; promises are awaited unless `awaitPromise: false`. Results are serialized to JSON (`returnByValue`); set it to `false` to receive a remote object description instead. `world` evaluates in an isolated world (your code cannot be seen or altered by the page), `frameId` targets a child frame (see `…/frames`), and `includeCommandLineApi` exposes `$`, `$$` and friends.

A thrown exception becomes `422 javascript_exception` with the message and stack in `details`. `limits.maxScriptLength` bounds the source size and `security.disableEvaluate` turns the endpoint off entirely (`501 evaluate_disabled`).

## Everything in one request

```sh
curl -s -X POST localhost:9876/api/v1/render -H 'Content-Type: application/json' -d '{
  "url": "https://example.com",
  "include": ["html", "text", "metadata", "links", "images", "seo", "structuredData", "headings", "tables", "forms", "cookies", "console", "network", "performance", "info", "screenshot"],
  "screenshot": { "fullPage": true, "format": "webp", "quality": 70 }
}' | jq 'keys'
```

`/render` loads the page once and returns whichever sections you ask for (default `html`, `text`, `metadata`, `info`). It is the cheapest way to collect several artefacts from the same load.

## Practical advice

- **Prefer selectors that mean something.** Class names generated by build tools change; `data-*` attributes, ARIA roles and structural selectors survive deployments.
- **Wait for the data, not for time.** `waitForSelector` with `waitForVisible`, `waitForFunction` (`document.querySelectorAll('.row').length >= 20`) or `waitUntil: "networkidle"` are more reliable than `waitForTimeout`.
- **Block what you do not need.** `blockPresets: ["fast-text"]` (images, media and fonts) speeds up extraction considerably, and `"no-trackers"` stops the advertising and analytics hosts that a page waits for; see [Block presets](/guides/network-interception/#block-presets).
- **Respect robots and rate limits of the sites you scrape.** Surfmonkey's own rate limiter protects *your* server; be a good citizen towards others.
- **Scale out with batches and jobs.** `/batch` runs up to `limits.maxBatchSize` operations per request with `limits.maxConcurrentBatchOps` in parallel; `/jobs` queues work and calls a webhook when done.
