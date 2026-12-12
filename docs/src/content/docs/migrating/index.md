---
title: Migrating to Surfmonkey
description: What maps to what when you move from Browserless, Gotenberg, urlbox, ScreenshotOne or your own Playwright or Puppeteer server, with request translations that run and a plain list of what has no counterpart.
sidebar:
  order: 1
keywords: [migrate, migration, browserless alternative, gotenberg alternative, urlbox alternative, screenshotone alternative, playwright server, puppeteer, compare, request translation]
---

These pages are for the day you already have something that turns a URL into a picture, a PDF or HTML, or a browser that your code connects to, and you want Surfmonkey to be it. Each page takes one product, puts a request you send today next to the Surfmonkey request that does the same job, maps the fields one by one, and says what does not carry over.

:::note[Checked in November 2026]
The names, defaults and examples of the other products on these pages were checked against their own documentation in November 2026. Products change; where a page here and the vendor's documentation disagree, the vendor's is right about the vendor's product. The Surfmonkey side is held to the OpenAPI document: the field names in the mapping tables are tested against it, and the Surfmonkey requests are run against a real server on every change to the documentation.
:::

## The products at a glance

| Product | Where it runs | How you call it | What it makes |
| --- | --- | --- | --- |
| Surfmonkey | Your infrastructure: one binary or container | JSON over HTTP; a WebSocket for sessions | PNG, JPEG, WebP, PDF, MHTML, HTML, text, structured JSON, recordings |
| [Browserless](/migrating/browserless/) | Its cloud, or a container you run | JSON over HTTP for one-shot jobs; WebSocket endpoints for Puppeteer and Playwright; BrowserQL | Images, PDFs, rendered HTML, scraped data, files, Lighthouse audits |
| [Gotenberg](/migrating/gotenberg/) | A container you run | `multipart/form-data` over HTTP | PDFs from URLs, HTML, Markdown and Office documents; screenshots; PDF processing |
| [urlbox](/migrating/urlbox/) | Its cloud | JSON or form-encoded POST, or a signed link | Images, PDFs, HTML, Markdown, video |
| [ScreenshotOne](/migrating/screenshotone/) | Its cloud | A GET with query parameters, or a JSON POST | Images, PDFs, HTML |
| [A Playwright or Puppeteer server](/migrating/playwright-puppeteer/) | Your infrastructure | A WebSocket that your own script drives | Whatever your script does |

## What maps to what

Whichever product you leave, the jobs are the same, and so are the Surfmonkey endpoints that do them.

| You want | Surfmonkey |
| --- | --- |
| A screenshot of a URL or of HTML | `POST /api/v1/screenshot` |
| A PDF of a URL or of HTML | `POST /api/v1/pdf` |
| One PDF from several documents | `POST /api/v1/pdf/merge` |
| The HTML after JavaScript ran | `POST /api/v1/content` |
| The visible text | `POST /api/v1/text` |
| Elements, with their text, attributes and position | `POST /api/v1/query` |
| Records out of a repeated structure | `POST /api/v1/extract` |
| The answer of a JavaScript expression run in the page | `POST /api/v1/evaluate` |
| A script of clicks, typing and waits | `POST /api/v1/automate` |
| A browser that stays open between calls | `POST /api/v1/sessions` |
| Work that finishes later and calls you back | `POST /api/v1/jobs` |
| Many URLs in one request | `POST /api/v1/batch` |
| Two renders compared pixel by pixel | `POST /api/v1/compare` |

Every one-shot endpoint takes the same navigation, waiting and emulation fields, so a field you learn on `screenshot` works on `pdf` and `content` too. The [API overview](/api/overview/) lists the rest.

## Moving over without surprises

- **Run both for a while.** Send the same inputs to the old service and to Surfmonkey, and compare what comes back. `POST /api/v1/compare` takes two images, or two pages to render, and reports how many pixels differ; see [Visual comparison](/guides/visual-comparison/).
- **Expect different defaults.** The size of the viewport, whether backgrounds are printed, which event ends a navigation, and whether a time is in seconds or milliseconds all differ between these products. Each page lists the ones that matter for it.
- **Expect different errors.** Surfmonkey answers an error with a problem document that has a stable `code`, and it rejects a field it does not know with `400 invalid_argument` instead of ignoring it. A translated request that still carries a field from the old service fails loudly on the first call; see [Errors](/api/errors/).
- **Move the credentials.** Surfmonkey reads a key from the `X-API-Key` header or from `Authorization: Bearer`, and only when keys are configured on the server; see [Authentication](/api/authentication/). Each page says where the old product wants its credential.

## When Surfmonkey is not the right replacement

- You turn Office documents into PDF, or need PDF/A or PDF/UA output, or stamp, encrypt and sign PDFs. Gotenberg does these; Surfmonkey prints web pages, merges PDFs and reads or writes their document information, and does nothing else to a PDF.
- You need Firefox or WebKit. Surfmonkey drives Chromium only.
- You rely on a vendor's evasion of bot detection, CAPTCHA solving or pool of residential proxies. Surfmonkey has none of them; `proxy` takes a proxy that you run or rent.
- You want a hosted service and no servers of your own. Surfmonkey is software that you run.
- Your code has to run next to the browser with the whole Playwright or Puppeteer API: handles, callbacks, `exposeFunction`. Surfmonkey is requests and steps, not a process that your code attaches to; see [From a Playwright or Puppeteer server](/migrating/playwright-puppeteer/).
- You depend on the service delivering renders from a CDN, or on a cache that is shared by many servers. Surfmonkey can keep answers in the memory of one server (the [render cache](/configuration/cache/), off by default); a CDN or a shared cache in front of it is yours to run.

## The pages

- [From Browserless](/migrating/browserless/): the REST endpoints, field by field.
- [From Gotenberg](/migrating/gotenberg/): the Chromium routes, and what stays behind with LibreOffice.
- [From urlbox](/migrating/urlbox/): render options to request fields.
- [From ScreenshotOne](/migrating/screenshotone/): query parameters to request fields, and seconds to milliseconds.
- [From a Playwright or Puppeteer server](/migrating/playwright-puppeteer/): why a client cannot attach to Surfmonkey, and what each call of a script becomes.
