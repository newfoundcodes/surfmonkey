---
title: JavaScript bridge
description: The embedded helper library that runs inside pages, how it is injected and called, how client-supplied expressions are wrapped and evaluated, and what the sandboxing rules are.
sidebar:
  order: 8
keywords: [javascript, evaluate, helpers, embedded scripts, runtime, isolated world, internals]
---

Many features — text extraction, metadata, SEO audits, form descriptions, scrolling, waits, element queries — are easier to implement in the page than over the protocol. Surfmonkey ships a small JavaScript library for that and calls it through `Runtime.evaluate`.

## The helper library

The files under `internal/browser/js/` are embedded into the binary at build time (`//go:embed js/*.js`). Each file is a single function expression; `_common.js` defines a prelude object `__sm` with utilities shared by all of them:

| Helper | Purpose |
| --- | --- |
| `__sm.abs(url)` | Resolve a URL against `document.baseURI` |
| `__sm.isVisible(el)` | Display, visibility, opacity and box size checks |
| `__sm.rect(el)` | Document-relative bounding rectangle |
| `__sm.attrs(el, only)` | Attribute map, optionally filtered |
| `__sm.cssPath(el)` | A stable CSS selector (unique id when possible, otherwise `nth-of-type` path) |
| `__sm.text(el)` | Normalised visible text |
| `__sm.sleep(ms)` | Promise based delay |

Calling a helper builds a self-contained expression:

```js
(async () => {
  <prelude defining __sm>
  return await (<helper function>)(<JSON-encoded arguments>);
})()
```

and evaluates it with `awaitPromise: true` and `returnByValue: true`. Arguments are JSON encoded on the Go side, results are decoded into Go structs or `json.RawMessage`. The prelude is re-sent with every call; it is a few kilobytes and keeps every evaluation independent of page state (a page cannot "poison" a later call by redefining globals — the helper binds everything it uses in its own scope, except the DOM APIs themselves).

| Helper file | Used by |
| --- | --- |
| `pageinfo.js`, `timing.js`, `lcp_observer.js` | `info`, performance and navigation timing; the LCP observer is injected into every new document via `Page.addScriptToEvaluateOnNewDocument` |
| `metadata.js`, `seo.js`, `structured.js`, `headings.js`, `fonts.js` | Metadata, SEO audit, structured data, headings, fonts |
| `links.js`, `images.js`, `tables.js`, `forms.js`, `query.js`, `extract.js`, `find_text.js`, `element_rect.js` | DOM extraction and queries |
| `text.js` | Visible text (`innerText`) or `textContent` of the document or an element |
| `fill.js`, `select.js`, `scroll.js`, `scroll_to_bottom.js` | Input helpers that need DOM semantics (value setters that trigger framework listeners, option selection, scrolling with lazy-load pacing) |
| `hide.js`, `inject_style.js`, `disable_animations.js`, `new_document_style.js` | Capture preparation and style injection |
| `storage.js` | `localStorage`/`sessionStorage` access |
| `wait_text.js` | The `text` wait condition |

## Client-supplied JavaScript

`evaluate` (endpoint, step, `waitForFunction`, `assert`) accepts an **expression**, a **function** or **statements**. `wrapUserExpression` normalises them:

- A function (`function …`, `async function …`, arrow functions) is called — with `args` when given — so `(sel) => document.querySelector(sel).textContent` works with `"args": ["h1"]`.
- Anything else is wrapped in `(async () => { return await (<expr>); })()` so promises resolve and the last expression is the result.
- `awaitPromise` (default true) and `returnByValue` (default true) map to the `Runtime.evaluate` parameters. With `returnByValue: false` the response describes the remote object (`type`, `subtype`, `description`, `className`) instead of serialising it.
- `world` evaluates in an isolated world created with `Page.createIsolatedWorld`: it sees the same DOM but none of the page's JavaScript globals, and the page cannot see or tamper with it. Use it when the page may define hostile globals.
- `frameId` targets a child frame's execution context; `GET …/frames` lists ids.
- `includeCommandLineApi` exposes `$`, `$$`, `$x`, `copy`, `getEventListeners` and friends.

Exceptions become `422 javascript_exception` with `details` carrying `text`, `description` (which includes the stack), `lineNumber`, `columnNumber` and `url`. `limits.maxScriptLength` caps the source; `security.disableEvaluate` closes every entry point for client JavaScript — `evaluate`, `assert`, `waitForFunction`, `function` waits, `injectScripts` and init scripts all return `501 evaluate_disabled`.

## Init scripts

`injectScripts` (emulation), the `initScript` step and `POST …/scripts` register sources with `Page.addScriptToEvaluateOnNewDocument`. They run in every new document of the page **before** any page script, in the main world, which is why they can patch `Date`, `Math.random`, `navigator` properties or feature flags before the application reads them. Each registration gets an id; `DELETE …/scripts/{id}` calls `Page.removeScriptToEvaluateOnNewDocument`. `injectStyles` uses the same mechanism with a tiny script that inserts a `<style>` element as early as possible.

## Safety notes

- Helper scripts run in the page's main world because they need `innerText`, computed styles and real event dispatch. A hostile page could in theory interfere with them (for example by overriding `querySelectorAll`); results of extraction endpoints are therefore data from an untrusted source — validate them like any other scraped input.
- Client scripts run with the privileges of the page, not of the server: there is no file system, no network beyond what the page origin allows, and the DevTools protocol is not exposed to page JavaScript.
- `bypassCsp` is needed for `injectScripts` on sites with a strict Content Security Policy; it relaxes the page's CSP for the whole page, so use it only when required.
