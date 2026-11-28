---
title: Introduction
description: What Surfmonkey is, the problems it solves and how its pieces fit together.
sidebar:
  order: 1
keywords: [introduction, overview, headless browser, chromium, rest api]
---

Surfmonkey is a server written in Go that launches and supervises headless Chromium and exposes everything the browser can do as an HTTP API. You run one binary (or one container) — the browser is embedded in it, nothing else has to be installed — and talk to it with plain JSON requests from any language.

## What it does

| You want to… | Call |
| --- | --- |
| Turn a URL or an HTML string into a PNG, JPEG, WebP, PDF, MHTML archive or video recording | `POST /api/v1/screenshot`, `/pdf`, `/mhtml`, `/record` |
| Read a rendered page: HTML, text, metadata, links, images, tables, forms, headings, fonts, JSON-LD, SEO signals | `POST /api/v1/content`, `/text`, `/metadata`, `/links`, … |
| Scrape repeated structures into JSON records with CSS or XPath selectors | `POST /api/v1/extract` |
| Run JavaScript inside the page and get the result back | `POST /api/v1/evaluate` |
| Fetch a URL *through the browser* with a custom method, body, headers and cookies | `POST /api/v1/fetch` |
| Look like a phone, a tablet, a TV, a crawler, a user in Tokyo on a slow 3G link with dark mode on | the `device`, `viewport`, `locale`, `timezone`, `networkPreset`, `colorScheme`… fields on any request |
| Keep a browser open, log in, click around, inspect cookies, storage, console and network, and stream events | `POST /api/v1/sessions` and the page endpoints |
| Block, mock, delay or rewrite requests the page makes | interception rules |
| Describe a multi-step flow as data instead of code | `POST /api/v1/automate` and the step language |
| Run many operations in one request, or in the background with a webhook | `POST /api/v1/batch`, `POST /api/v1/jobs` |
| Compare two renders pixel by pixel | `POST /api/v1/compare` |

The full list is 266 operations across 22 groups; see the [API overview](/api/overview/).

## Why a server instead of a library

Browser automation libraries such as Puppeteer and Playwright are excellent when the code that needs a browser is written in JavaScript or Python and runs on a machine that can host Chromium. Surfmonkey is for the other cases:

- **Polyglot stacks.** A Go, Rust, PHP, Elixir, Java or shell program gets the same capabilities as a Node service, with no bindings to maintain.
- **Shared infrastructure.** One pool of browsers serves many callers with authentication, rate limiting, concurrency control and metrics, instead of every service bundling its own Chromium.
- **Operational boundaries.** Chromium is a large, memory hungry, occasionally crashing process. Running it behind a supervised service with health checks, bounded resources and automatic restarts keeps it out of your application's process space.
- **Declarative use.** Most rendering and scraping tasks fit in a single JSON document. Surfmonkey's request model (navigate, emulate, wait, act, capture) covers them without writing code.
- **No browser to manage.** Release binaries embed a pinned Chrome for Testing build that is unpacked on first start and verified against a checksum. There is no version to match, no package to install on the host and no download at run time; see [Embedded browser](/concepts/embedded-browser/).

Already running another service for this, such as Browserless, Gotenberg, urlbox, ScreenshotOne or a Playwright server? [Migrating](/migrating/) puts its requests next to Surfmonkey's and says what does not carry over.

## How it is built

```mermaid
flowchart LR
    C[HTTP clients] -->|JSON| API[HTTP layer<br/>auth · limits · validation]
    API --> E[Browser engine]
    subgraph E[Browser engine]
        direction TB
        P[Chromium pool] --> S1[Session = browser context]
        S1 --> P1[Page]
        S1 --> P2[Page]
    end
    P1 <-->|DevTools Protocol| CH[(Chromium)]
    API --> J[Job queue]
    J --> E
```

- The **HTTP layer** (`internal/api`) binds JSON strictly, checks API keys, applies rate limits, acquires a *browser slot*, and turns Go errors into RFC 9457 problem documents. It also generates the OpenAPI document from the Go types at start-up.
- The **browser engine** (`internal/browser`) launches one or more Chromium processes, watches them, and models *sessions* (isolated browser contexts) and *pages* (tabs). A page owns an ordered event listener, bounded buffers for console and network activity, interception rules and a small embedded JavaScript helper library.
- **Supporting packages** implement the URL policy that prevents server-side request forgery, token-bucket rate limiting, Prometheus metrics, pixel comparison, device catalogues, configuration loading and the asynchronous job queue.

The [Concepts](/concepts/architecture/) section walks through every layer from the TCP listener down to the DevTools wire, and back up again from a Chromium event to a Server-Sent Event on the client.

## Where to go next

- [Quick start](/getting-started/quick-start/) — install, run, make the first request in two minutes.
- [Installation](/getting-started/installation/) — packages for every platform, Docker, building from source, which browser runs.
- [Guides](/guides/screenshots/) — one guide per capability, with complete request bodies.
- [Configuration](/configuration/overview/) — every option, how settings are layered and validated.
- [Deployment](/deployment/overview/) — systemd, Docker, Kubernetes and Helm, Windows, macOS, reverse proxies, hardening.
- [API reference](/api/overview/) — generated from the OpenAPI document, one page per group.
