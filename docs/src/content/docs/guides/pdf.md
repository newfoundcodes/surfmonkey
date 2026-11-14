---
title: PDF generation
description: Print URLs or HTML to PDF with paper formats, margins, scale, headers and footers, page ranges, print media emulation, tagged output and outlines.
sidebar:
  order: 2
keywords: [pdf, print, a4, letter, header footer, page numbers, invoice, html to pdf]
---

`POST /api/v1/pdf` renders a page and prints it with Chromium's PDF engine. `GET /api/v1/pdf?url=…` accepts the same fields as query parameters, and `GET`/`POST …/pages/{pageId}/pdf` prints an existing session page.

## Page setup

```json
{
  "url": "https://example.com/report",
  "format": "A4",
  "landscape": false,
  "margin": "20mm",
  "printBackground": true,
  "scale": 0.9,
  "pageRanges": "1-5, 8"
}
```

| Field | Notes |
| --- | --- |
| `format` | One of the [paper formats](/reference/paper-formats/): `Letter`, `Legal`, `Tabloid`, `Ledger`, `A0`–`A6`. Default `Letter`. |
| `width`, `height` | Custom size with units (`210mm`, `8.5in`, `1000px`). Override `format`. |
| `landscape` | Swap width and height. |
| `margin` | Shorthand for all four margins; `marginTop`, `marginRight`, `marginBottom`, `marginLeft` override individually. Units as above. |
| `scale` | 0.1–2. Scales the rendering, not the paper. |
| `pageRanges` | Comma separated ranges, 1-based. |
| `preferCssPageSize` | Use the `@page { size: … }` declared by the document instead of `format`. |
| `printBackground` | Print background colours and images (default `true`). |
| `emulateMedia` | `print` (default) or `screen`. Many sites hide navigation in print styles; use `screen` to print what the user sees. |
| `tagged` | Produce a tagged PDF for accessibility. |
| `outline` | Build a PDF outline (bookmarks) from headings. |
| `delayMs` | Pause right before printing, for charts that animate in. |

## Headers and footers

```json
{
  "url": "https://example.com/report",
  "format": "A4",
  "margin": "25mm 15mm 25mm 15mm",
  "displayHeaderFooter": true,
  "headerTemplate": "<div style='font-size:9px;width:100%;padding:0 15mm;color:#888'><span class='title'></span></div>",
  "footerTemplate": "<div style='font-size:9px;width:100%;padding:0 15mm;text-align:right;color:#888'>Page <span class='pageNumber'></span> of <span class='totalPages'></span> · <span class='date'></span></div>"
}
```

Templates are HTML fragments printed on every page. Chromium injects values into elements with these classes: `date`, `title`, `url`, `pageNumber`, `totalPages`. Templates do not inherit the page's styles, so inline the CSS and set an explicit font size. Leave enough `marginTop`/`marginBottom` for them.

## Printing HTML you generate

```sh
curl -X POST localhost:9876/api/v1/pdf -H 'Content-Type: application/json' -d @- -o invoice.pdf <<'JSON'
{
  "html": "<!doctype html><html><head><link rel=stylesheet href=/css/invoice.css></head><body><h1>Invoice #42</h1><table>…</table></body></html>",
  "baseUrl": "https://billing.example.com/",
  "format": "A4",
  "margin": "15mm",
  "waitUntil": "networkidle",
  "waitForFonts": true
}
JSON
```

`html` is rendered as the document and `baseUrl` becomes its origin, so `/css/invoice.css` resolves to `https://billing.example.com/css/invoice.css`. Up to `limits.maxHtmlLength` bytes (8 MiB by default) are accepted. For fully self-contained documents inline the CSS and embed images as `data:` URLs — no network is needed at all.

## Authentication and private pages

```json
{
  "url": "https://intranet.example.com/report?id=9",
  "headers": { "Authorization": "Bearer eyJhbGci…" },
  "cookies": [{ "name": "session", "value": "s3cr3t", "domain": "intranet.example.com", "secure": true }],
  "credentials": { "username": "report-bot", "password": "…" },
  "format": "A4"
}
```

`headers` are sent with the document request (and, unless `extraHeaders` is set, with every subsequent request), `cookies` are installed before navigating and `credentials` answer HTTP Basic/Digest challenges. For flows that need a login form, use `actions`:

```json
{
  "url": "https://app.example.com/login",
  "actions": [
    { "type": "fill", "selector": "#user", "value": "report-bot" },
    { "type": "fill", "selector": "#pass", "value": "…" },
    { "type": "click", "selector": "button[type=submit]", "waitForNavigation": true },
    { "type": "navigate", "url": "https://app.example.com/reports/9", "waitUntil": "networkidle" }
  ],
  "format": "A4"
}
```

## Response

The body is `application/pdf` with `Content-Disposition: inline; filename="<title>.pdf"`. `encoding: "base64"` returns text and `encoding: "json"` returns a [`CaptureEnvelope`](/api/endpoints/capture/#schema-captureenvelope) whose `data` is the PDF; `width`/`height` are zero for PDFs.

## Tips

- Use `emulateMedia: "screen"` when a site's print stylesheet hides what you need, and `media: "print"` on *screenshots* to preview print styles.
- `format: "A4"` with `scale: 0.8` fits wide tables; or set `viewport.width` to the layout width the page expects and let `preferCssPageSize` do the rest.
- Page breaks follow CSS: `break-before: page`, `break-inside: avoid`.
- Large documents take time; set `timeout` accordingly or use a [job](/guides/jobs/) and fetch the result later.
- `limits.maxPdfPages` is informational and reported by `GET /api/v1/limits`; Chromium itself does not enforce it.
