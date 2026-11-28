---
title: From Gotenberg
description: Translate Gotenberg's Chromium routes (URL, HTML, screenshots) and its PDF merge to Surfmonkey requests, field by field, and see what stays behind with LibreOffice and the PDF engines.
sidebar:
  order: 3
keywords: [gotenberg, migrate, html to pdf, url to pdf, multipart, form fields, chromium routes, merge pdf]
---

Gotenberg is a container that converts files to PDF over `multipart/form-data`. Its Chromium routes print a web page, an HTML file or Markdown, and take screenshots; its other routes convert Office documents with LibreOffice and process PDFs. Surfmonkey replaces the Chromium routes, and takes JSON instead of form fields.

:::note[Checked in November 2026]
The names, defaults and examples of Gotenberg on this page were checked against its documentation in November 2026. Where they disagree with this page, theirs are right about Gotenberg. The links are at the [end](#vendor-documentation).
:::

## Routes

| Gotenberg | Surfmonkey | Notes |
| --- | --- | --- |
| `POST /forms/chromium/convert/url` | `POST /api/v1/pdf` | With `url`. |
| `POST /forms/chromium/convert/html` | `POST /api/v1/pdf` | With `html`. |
| `POST /forms/chromium/convert/markdown` | None | Turn the Markdown into HTML yourself and send it as `html`. |
| `POST /forms/chromium/screenshot/url` | `POST /api/v1/screenshot` | With `url`. |
| `POST /forms/chromium/screenshot/html` | `POST /api/v1/screenshot` | With `html`. |
| `POST /forms/chromium/screenshot/markdown` | None | As for Markdown to PDF. |
| `POST /forms/pdf/merge` | `POST /api/v1/pdf/merge` | See [Merging](#merging). |
| `POST /forms/libreoffice/convert` and the other `/forms/pdf/…` routes | None | See [What has no counterpart](#what-has-no-counterpart). |
| `GET /health` | `GET /health` | |
| `GET /version` | `GET /version` | |

## A URL to a PDF

```text title="Gotenberg"
curl --request POST http://localhost:3000/forms/chromium/convert/url \
  --form url=https://example.com/ \
  --form paperWidth=8.27 --form paperHeight=11.7 \
  --form marginTop=0.5 --form marginBottom=0.5 --form marginLeft=0.4 --form marginRight=0.4 \
  --form printBackground=true \
  --form emulatedMediaType=screen \
  --form waitForExpression="document.readyState === 'complete'" \
  -o page.pdf
```

The same request for Surfmonkey. The numbers of Gotenberg are inches unless they carry a unit, and the lengths of Surfmonkey always carry one:

```sh
curl -X POST localhost:9876/api/v1/pdf -H 'Content-Type: application/json' -d '{
  "url": "https://example.com/",
  "width": "8.27in", "height": "11.7in",
  "marginTop": "0.5in", "marginBottom": "0.5in", "marginLeft": "0.4in", "marginRight": "0.4in",
  "printBackground": true,
  "emulateMedia": "screen",
  "waitForFunction": "document.readyState === \"complete\""
}' -o page.pdf
```

## HTML to a PDF

Gotenberg takes the document as a file named `index.html`, with the files it needs next to it, and takes the header and the footer as files too:

```text title="Gotenberg"
curl --request POST http://localhost:3000/forms/chromium/convert/html \
  --form files=@index.html --form files=@header.html --form files=@footer.html \
  --form files=@logo.png \
  --form paperWidth=8.27 --form paperHeight=11.7 \
  -o invoice.pdf
```

Surfmonkey takes the HTML as a string. It has nowhere to upload `logo.png` to: the file has to be a URL the browser can reach, which `baseUrl` makes relative links resolve against, or part of the HTML as a `data:` URL. Web fonts can be sent with the request as `fonts`; see [Rendering HTML](/guides/rendering-html/). The header and the footer are the fragments that Chromium prints in the margin:

```sh
curl -X POST localhost:9876/api/v1/pdf -H 'Content-Type: application/json' -d '{
  "html": "<!doctype html><html><body><h1>Invoice 42</h1><p>Thank you.</p></body></html>",
  "format": "A4",
  "margin": "20mm",
  "displayHeaderFooter": true,
  "headerTemplate": "<div style=\"font-size:9px;width:100%;text-align:center\"><span class=\"title\"></span></div>",
  "footerTemplate": "<div style=\"font-size:9px;width:100%;text-align:center\">Page <span class=\"pageNumber\"></span> of <span class=\"totalPages\"></span></div>"
}' -o invoice.pdf
```

Gotenberg asks for a complete HTML document for the header and the footer. Surfmonkey wants the fragment, with its CSS inline, because Chromium does not give a template the styles of the page.

### PDF fields

<!-- fields: PDFRequest -->
| Gotenberg | Surfmonkey | Notes |
| --- | --- | --- |
| `url` | `url` | |
| `index.html` | `html`, `baseUrl` | A string, not a file. `baseUrl` is what relative links resolve against. |
| `paperWidth`, `paperHeight` | `width`, `height` | Gotenberg: inches, or a number with a unit. Surfmonkey: a string with a unit, such as `8.27in` or `210mm`. Or send `format: "A4"`. |
| `marginTop`, `marginBottom`, `marginLeft`, `marginRight` | `marginTop`, `marginBottom`, `marginLeft`, `marginRight`, `margin` | The same names. Surfmonkey's need a unit, and `margin` sets all four. |
| `preferCssPageSize` | `preferCssPageSize` | |
| `printBackground` | `printBackground` | Gotenberg prints no backgrounds unless asked; Surfmonkey prints them unless told not to. |
| `landscape` | `landscape` | |
| `scale` | `scale` | 1 in both by default. 0.1 to 2 in Surfmonkey. |
| `nativePageRanges` | `pageRanges` | `1-5, 8, 11-13` in both. |
| `header.html`, `footer.html` | `displayHeaderFooter`, `headerTemplate`, `footerTemplate` | Strings of HTML, and `displayHeaderFooter: true` to print them. |
| `waitDelay` | `waitForTimeout` | Gotenberg takes a duration such as `5s` or `500ms`; Surfmonkey takes milliseconds. `delayMs` pauses right before printing. |
| `waitForExpression` | `waitForFunction` | A JavaScript expression that is polled until it is truthy. |
| `emulatedMediaType` | `emulateMedia` | `print` by default in both. `emulateMedia: "screen"` prints what a reader sees on the screen. |
| `emulatedMediaFeatures` | `colorScheme`, `reducedMotion`, `forcedColors`, `contrast` | A JSON array of `name` and `value` pairs becomes one field for each feature: `prefers-color-scheme` is `colorScheme: "dark"` and `prefers-reduced-motion` is `reducedMotion: "reduce"`. |
| `cookies` | `cookies` | A JSON array in a form field becomes an array in the body. The keys are the same: `name`, `value`, `domain`, `path`, `secure`, `httpOnly`, `sameSite`. |
| `userAgent` | `userAgent` | |
| `extraHttpHeaders` | `extraHeaders` | A JSON object in a form field becomes an object in the body. |
| `failOnHttpStatusCodes` | `failOnHttpError` | Gotenberg takes a list of statuses and fails on 499 and 599 by default. Surfmonkey fails on any status from 400 up when `failOnHttpError` is `true`, and by default prints the error page it gets. |
| `skipNetworkIdleEvent` | `waitUntil` | `waitUntil` chooses the event that ends the navigation. It is `load` by default; `waitUntil: "networkidle"` waits for a quiet network. |
| `metadata` | `metadata` | A JSON object in both; Surfmonkey's keys are `title`, `author`, `subject`, `keywords`, `creationDate` and a few more; see [PDF generation](/guides/pdf/). |

### Screenshot fields

The Chromium screenshot routes take the same waits, cookies and headers as the PDF routes, with the same translations. What is particular to them:

<!-- fields: ScreenshotRequest -->
| Gotenberg | Surfmonkey | Notes |
| --- | --- | --- |
| `width`, `height` | `viewport.width`, `viewport.height` | The size of the page that is photographed. 800 by 600 in Gotenberg by default, 1280 by 800 in Surfmonkey. |
| `format` | `format` | `png`, `jpeg` or `webp`. |
| `quality` | `quality` | 0 to 100, for JPEG and WebP. |
| `optimizeForSpeed` | `optimizeForSpeed` | |
| `omitBackground` | `omitBackground` | |

```text title="Gotenberg"
curl --request POST http://localhost:3000/forms/chromium/screenshot/url \
  --form url=https://example.com/ \
  --form width=1280 --form height=720 \
  --form format=jpeg --form quality=85 \
  -o page.jpg
```

```sh
curl -X POST localhost:9876/api/v1/screenshot -H 'Content-Type: application/json' -d '{
  "url": "https://example.com/",
  "viewport": { "width": 1280, "height": 720 },
  "format": "jpeg",
  "quality": 85
}' -o page.jpg
```

## One page, whatever the length

Gotenberg's `singlePage` prints the whole document on one page. Surfmonkey has no option for it; measure the document, and give the paper that height:

```sh
HEIGHT=$(curl -s -X POST localhost:9876/api/v1/evaluate -H 'Content-Type: application/json' \
  -d '{ "url": "https://example.com/", "expression": "document.documentElement.scrollHeight" }' | jq -r .result)

curl -X POST localhost:9876/api/v1/pdf -H 'Content-Type: application/json' \
  -d "{ \"url\": \"https://example.com/\", \"width\": \"1280px\", \"height\": \"${HEIGHT}px\", \"margin\": \"0\" }" \
  -o one-page.pdf
```

## Merging

```text title="Gotenberg"
curl --request POST http://localhost:3000/forms/pdf/merge \
  --form files=@cover.pdf --form files=@report.pdf \
  -o pack.pdf
```

Surfmonkey merges the PDFs it prints in the same request, so a document that you would have printed first and merged after is one call:

```sh
curl -X POST localhost:9876/api/v1/pdf/merge -H 'Content-Type: application/json' -d '{
  "documents": [
    { "html": "<h1>Cover</h1><p>Prepared for ACME</p>", "format": "A4" },
    { "url": "https://example.com/", "format": "A4" }
  ]
}' -o pack.pdf
```

A PDF that you already have goes in as `{ "pdfBase64": "<the file, base64 encoded>" }` in place of a request. See [PDF generation](/guides/pdf/#merging-documents).

## What has no counterpart

- **Office documents.** `/forms/libreoffice/convert` turns Word, Excel and PowerPoint files into PDF. Surfmonkey drives a browser and has no office suite.
- **PDF/A, PDF/UA and the PDF engines.** `pdfa` and `pdfua` convert the output to an archival or accessible profile, and the PDF stages behind `/forms/pdf/` rotate, split, flatten, encrypt, watermark, stamp and more. Surfmonkey writes tagged PDFs (`tagged`) and document information, merges, and reads the page count; it does nothing else to a PDF.
- **Markdown.** Convert it to HTML in your own code.
- **`failOnConsoleExceptions`.** A request cannot be made to fail on an error that the page logs. Read the console of a page of a session through [the events and console endpoints](/guides/events/), or check for the error with an `assert` step.
- **`Gotenberg-Output-Filename`.** Surfmonkey suggests a name in `Content-Disposition`, taken from the title of the page; save the answer under the name you want.
- **`Gotenberg-Trace`.** Send an `X-Request-ID` header instead. Surfmonkey echoes it in the answer, and as the `requestId` of an error document.
- **Webhooks.** Run the request as a job and give it a callback; see [Jobs](/guides/jobs/) and `POST /api/v1/jobs`.
- **`files` uploads.** There is no upload; see [HTML to a PDF](#html-to-a-pdf).

## Differences to know about

- Without margins, both print with Chromium's own margin of about 1 cm (0.39 in), so a document that fits in one fits in the other.
- An error comes back from Surfmonkey as a problem document with a stable `code`; see [Errors](/api/errors/).
- Gotenberg is a container for converting documents. Surfmonkey is a server for screenshots, extraction, sessions and scripts as well, with settings for each; see [Configuration](/configuration/overview/).

## Vendor documentation

- [Routes](https://gotenberg.dev/docs/routes) and [routes of the whole API](https://gotenberg.dev/docs/getting-started/routes): every route, and the form fields of each.
- [Convert a URL to PDF](https://gotenberg.dev/docs/convert-with-chromium/convert-url-to-pdf) and [screenshot a URL](https://gotenberg.dev/docs/convert-with-chromium/screenshot-url): the Chromium routes in detail.
- [Screenshot HTML](https://gotenberg.dev/docs/convert-with-chromium/screenshot-html): sending files with the HTML.
