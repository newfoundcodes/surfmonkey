---
title: Glossary
description: Terms used throughout the documentation and the API, from browser context to slot and loader id.
sidebar:
  order: 30
keywords: [glossary, terminology, definitions]
---

Pages of this documentation link a term to its entry here the first time they use it.

**Action / step** — One element of an automation script (`{ "type": "click", … }`). Scripts run via `actions` on one-shot requests, `POST /api/v1/automate` or `POST …/pages/{pageId}/actions`. <!-- not linked: an everyday word -->

**Admin key** — A key from `security.adminKeys` that unlocks `/api/v1/admin/*`.

**Browser context** — Chromium's isolated profile inside a process (cookies, storage, cache, permissions). A Surfmonkey *session* is exactly one browser context.

**Browser slot** — One unit of the concurrency semaphore (`security.maxConcurrentRequests`) that every browser operation must hold while it runs.

**Capture envelope** — The JSON form of a binary result: base64 `data`, `contentType`, dimensions, size, duration, URL, title and navigation details.

**CDP** — Chrome DevTools Protocol, the wire protocol Surfmonkey speaks to Chromium. Exposed raw through `…/cdp`.

**Device preset** — A named bundle of viewport, scale factor, user agent, client hints and touch settings (`device: "iPhone 14 Pro"`).

**Ephemeral session** — The throwaway session created for a one-shot request and disposed when it completes.

**Fetch domain** — The CDP domain used for request interception. See [Interception](/concepts/interception/).

**Init script** — JavaScript registered to run in every new document before page scripts (`injectScripts`, `POST …/scripts`).

**Instance** — One Chromium process managed by the engine; `browser.poolSize` of them form the pool. <!-- not linked: an everyday word -->

**Interception rule** — A matcher plus an action (`block`, `fulfill`, `modify`, `continue`, `delay`) applied to requests the page makes.

**Lifecycle event** — Chromium's `init`, `DOMContentLoaded`, `load`, `networkIdle`, `networkAlmostIdle` notifications per loader; the basis of `waitUntil`.

**Loader id** — Identifier of one document load in a frame; lifecycle events and navigation results are matched by it.

**Navigation result** — The structure describing a document load: final URL, status, headers, redirects, TLS, timing, error text.

**One-shot request** — An operation that opens a fresh browser context, performs its task and disposes everything (`/api/v1/screenshot`, `/pdf`, `/content`, …).

**Page** — A tab inside a session, addressed as `…/sessions/{sessionId}/pages/{pageId}`. <!-- not linked: an everyday word -->

**Problem document** — The RFC 9457 `application/problem+json` error body with a stable `code`.

**Public URL** — `server.publicUrl`, the address advertised in the OpenAPI document and `Location` headers.

**Reaper** — The goroutine that closes sessions whose idle TTL expired (`sessions.reapInterval`).

**Session** — A long-lived browser context with pages, an idle TTL and optional proxy, created through `POST /api/v1/sessions`. <!-- not linked: an everyday word -->

**SSE** — Server-Sent Events, the streaming format of `GET …/events`.

**TTL** — Idle time after which a session is closed (`ttl` in milliseconds, `sessions.defaultTtl`, `sessions.maxTtl`).

**URL policy** — The SSRF protection evaluating schemes, hosts and resolved addresses of navigations, redirects, frames and webhooks.

**Wait condition** — A predicate the `wait` endpoint/step blocks on: selector state, text, function, URL, load state, network idle, request/response pattern, delay.

**waitUntil** — The lifecycle event that completes a navigation (`load`, `domcontentloaded`, `networkidle`, `networkalmostidle`, `commit`, `none`).
