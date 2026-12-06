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

Templates that are shared between many documents can live on a server of yours: `headerTemplateUrl` and `footerTemplateUrl` fetch the fragment (subject to the [URL policy](/configuration/security/#url-policy)) instead of inlining it, so a template change does not require redeploying every client. The server fetches them by itself, holding every redirect and the address of the connection to the URL policy, and keeps the connection for the next template from the same host.

## Page breaks

Chromium follows the CSS fragmentation properties (`break-before`, `break-after`, `break-inside`), and for documents whose CSS you do not control, the request can inject them:

```json
{
  "url": "https://example.com/report",
  "pageBreakBefore": ["h2.chapter"],
  "pageBreakAfter": [".cover"],
  "avoidBreakInside": ["table", "figure", ".card"]
}
```

Each list takes [selectors](/guides/selectors-and-frames/); the matching elements get `break-before: page`, `break-after: page` or `break-inside: avoid` through a stylesheet injected right before printing, so the page itself is not modified for later captures in a session.

## Metadata and document information

```json
{
  "url": "https://example.com/report",
  "metadata": {
    "title": "Quarterly report",
    "author": "Finance",
    "subject": "Q3 figures",
    "keywords": ["finance", "q3"],
    "creationDate": "2026-11-15T09:00:00Z",
    "custom": { "Department": "Finance", "Classification": "internal" }
  },
  "info": true
}
```

Chromium writes no document information into its PDFs; `metadata` fills the Info dictionary (title, author, subject, keywords, creator, producer, creation and modification dates, plus arbitrary custom entries) in a standards-conforming incremental update, so viewers, search indexes and document management systems see them. `title` defaults to the page's `<title>` and `producer` to `Surfmonkey` whenever metadata is written. With `info: true` the page count is returned as the `X-Surfmonkey-Pages` header on binary responses, and JSON envelopes gain `pages` and an `info` object (version, title, author, page sizes, `tagged`) — the quick way to assert "the invoice is exactly two pages" without parsing the file.

`POST /api/v1/pdf/info` describes an existing PDF (`pdfBase64`) the same way, which is useful for validating uploads or results fetched from a job.

## Merging documents

```sh
curl -X POST localhost:9876/api/v1/pdf/merge -H 'Content-Type: application/json' -d @- -o pack.pdf <<'JSON'
{
  "documents": [
    { "html": "<h1>Cover</h1><p>Prepared for ACME</p>", "format": "A4" },
    { "url": "https://app.example.com/reports/9", "format": "A4", "landscape": true, "waitUntil": "networkidle" }
  ],
  "metadata": { "title": "Report pack" },
  "info": true
}
JSON
```

Every entry is a full PDF request (URL or HTML, its own paper setup, headers and footers, emulation, `actions`), or an existing PDF given as `{ "pdfBase64": "<the PDF, base64 encoded>" }` — a signed appendix, a scanned attachment — included as is. The documents are printed one after another inside the request's browser slot (each with its own fresh context, or inside the given `sessionId`), concatenated in order and returned as one file with the given metadata; `info: true` adds the total page count. Up to `limits.maxActionsPerRequest` documents are accepted per call. This replaces the "render each part, then merge with a PDF library" pipeline most report generators end up with.

## Printing HTML you generate

```sh
curl -X POST localhost:9876/api/v1/pdf -H 'Content-Type: application/json' -d @- -o invoice.pdf <<'JSON'
{
  "html": "<!doctype html><html><head><link rel=stylesheet href=/css/invoice.css></head><body><h1>Invoice #42</h1><table>…</table></body></html>",
  "baseUrl": "https://billing.example.com/",
  "format": "A4",
  "margin": "15mm",
  "waitUntil": "networkidle"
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

### Large documents

A document of less than half a megabyte is sent with its `Content-Length`. A larger one is sent as the browser prints it, in pieces and without a length (`Transfer-Encoding: chunked`), so the server holds a piece of it and not the whole, and the first bytes are on their way before the last are read. A client that has to know the size before it reads has to read to the end, or ask for [a job](/guides/jobs/); `curl`, `fetch` and every HTTP library read a chunked body without help.

A response that is sent in pieces has said `200` before it is complete, so one that fails in the middle (the browser was killed, say) ends the connection without a proper end of the body. A client sees that as an error of the read, such as an unexpected end of the stream; check that yours raises on an incomplete body, as `curl` does with exit code 18 and `fetch` with a rejected `arrayBuffer()`, and discard the file it was writing.

Anything that needs the document as a whole is held in memory instead, up to `limits.maxResponseBodyBytes` (16 MiB by default), and a larger one is refused with `413 capture_too_large`: `encoding: "base64"` and `"json"`, `metadata`, `info`, a merge and a PDF in a batch. [Large documents](/configuration/limits/#large-documents) says what each costs, and the [measurements](/operations/performance-tuning/#large-documents) what a document of 60 MB takes.

## Tips

- Use `emulateMedia: "screen"` when a site's print stylesheet hides what you need, and `media: "print"` on *screenshots* to preview print styles.
- `format: "A4"` with `scale: 0.8` fits wide tables; or set `viewport.width` to the layout width the page expects and let `preferCssPageSize` do the rest.
- Page breaks follow CSS: `break-before: page`, `break-inside: avoid`; use `pageBreakBefore`/`avoidBreakInside` when you cannot edit the CSS.
- Brand fonts that are not installed on the server go in `fonts` (see [Rendering HTML](/guides/rendering-html/#fonts)); the PDF embeds them like any web font.
- Large documents take time; set `timeout` accordingly or use a [job](/guides/jobs/) and fetch the result later.
- `limits.maxPdfPages` is informational and reported by `GET /api/v1/limits`; Chromium itself does not enforce it.
