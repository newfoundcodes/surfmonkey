---
title: Selectors and frames
description: Target elements with CSS, XPath, text, role, test id, label and other selector engines, chain and filter them, pierce shadow roots, wait for element states and run any operation inside an iframe.
sidebar:
  order: 5
keywords: [selectors, text selector, role selector, data-testid, xpath, shadow dom, iframe, frameId, frameSelector, element states]
---

Every field that names an element — `selector` on clicks, waits, fills, queries, screenshots, the scraper's `root` and `fields`, `hideSelectors` and the rest — accepts the same selector language. A selector is a chain of **steps** separated by ` >> `; each step is `engine=body`, and a step without an engine prefix is CSS.

```json
{ "selector": "role=dialog[name=Checkout] >> text=Pay now" }
```

## Engines

| Prefix | Matches | Example |
| --- | --- | --- |
| *(none)* / `css=` | CSS selector. `>>>` pierces open shadow roots (`my-app >>> .item`); when a plain CSS selector finds nothing in the light DOM, open shadow roots are searched too. | `button[type=submit]` |
| `xpath=` | XPath 1.0. Bodies starting with `//`, `(//` or `./` are detected automatically. | `xpath=//h2[contains(., 'Pricing')]` |
| `text=` | The smallest element whose text contains the value, case insensitive and whitespace normalised; quote the value (`text="Sign in"`) for an exact match. | `text=Add to cart` |
| `role=` | ARIA role, explicit or implicit (`button` matches `<button>`, `<input type=submit>` and `role=button`), with optional attribute filters: `name`, `level`, `checked`, `pressed`, `expanded`, `selected`, `disabled`. `name` supports `=`, `*=`, `^=` and `$=`. | `role=button[name=Save]`, `role=heading[level=2]` |
| `testid=` | `data-testid` or `data-test-id` (substring, quote for exact). | `testid=checkout-total` |
| `aria=` | Accessible name of any element (aria-label, aria-labelledby, label, alt, title, text). | `aria=Close dialog` |
| `label=` | Form control by its `<label>` text or accessible name. | `label=Email address` |
| `id=`, `name=`, `placeholder=`, `alt=`, `title=` | The attribute of that name (substring, quote for exact). | `placeholder=Search` |
| `nth=` | Keeps one element of the previous step's results (0-based; negative counts from the end). | `.row >> nth=2`, `li >> nth=-1` |
| `visible=` | Keeps only visible (`true`) or hidden (`false`) elements of the previous step. | `button >> visible=true` |

Steps run left to right: every step searches **inside** the elements produced by the previous one, so `section.cart >> role=button[name=Remove] >> nth=0` finds the first remove button inside the cart. Results keep document order across all roots.

Selectors are evaluated inside the page by Surfmonkey's own helper code in an isolated JavaScript world, so page scripts cannot redefine `querySelector` or `getBoundingClientRect` under them.

## Element states

Waits (`POST …/wait` with `selector` and `state`), clicks (`waitFor`) and every input operation poll for a state before acting:

| State | Means |
| --- | --- |
| `attached` | Present in the DOM (the default for most operations). |
| `visible` | Attached, rendered with a non-empty box, `visibility` not hidden, `opacity` above zero (default for clicks). |
| `hidden` | Not attached or not visible. |
| `detached` | Not present. |
| `enabled` / `disabled` | Not disabled through the `disabled` attribute, `aria-disabled` or a disabled `<fieldset>`. |
| `checked` / `unchecked` | Checkbox, radio or `aria-checked`. |
| `selected` | Option selected or `aria-selected`. |

The polling runs inside the page every 50 ms, so a selector that appears after a client side render is picked up without a fixed delay. The request `timeout` bounds the wait; on expiry the error code is `timeout`, an unknown engine or malformed selector returns `invalid_argument` immediately, and a selector that matches nothing when a single element is required returns `element_not_found`.

## Frames

Operations run in the main frame unless a **frame reference** is given. Two forms exist, on DOM, input, wait, evaluate and capture requests alike, and on the matching automation steps:

```json
{ "selector": "#card-number", "frameSelector": "iframe[name=payment]" }
{ "selector": "#card-number", "frameId": "D8A3…" }
```

* `frameSelector` names the `<iframe>` (or `<frame>`) element, resolved in the main frame. Chain with ` >> ` to walk into nested frames: `iframe#outer >> iframe#inner`. Filters such as `nth=1` refine before descending (`iframe >> nth=1`).
* `frameId` is the identifier reported by `GET …/frames` and by `frame` events on the event stream.

Inside a frame the full selector language is available, mouse and touch coordinates are translated into the main viewport automatically (so clicks land where the element is drawn even in nested, offset iframes), and `GET …/content`, `GET …/text`, `POST …/query`, `POST …/extract`, `POST …/wait`, `POST …/evaluate` and element screenshots all accept the same reference. Frames rendered by another process (site isolation) can still be queried and typed into; only coordinate based input needs the frame to be in the page's process, which headless Chromium guarantees for same-site frames.

Query parameters do the same for GET endpoints: `GET …/text?selector=h1&frameSelector=iframe%23help`.

## Popups

Pages opened by `window.open`, `target="_blank"` links and form targets are adopted into the session automatically. They appear in `GET …/pages` with `openerId` set, the opener's summary counts them in `popupCount`, `GET …/popups` lists them and `POST …/popups/wait` (or the `waitForPopup` step) blocks until one appears:

```json
POST /api/v1/sessions/{id}/pages/{pageId}/actions
[
  { "type": "click", "selector": "text=Open preview" },
  { "type": "waitForPopup", "after": 0, "timeout": 10000 }
]
```

Read `popupCount` from the opener before the click and pass it as `after` to wait for exactly the popup that click opens.

## Choosing a selector

* Prefer what a person sees or a test engineer owns: `role=`, `text=`, `label=` and `testid=` survive styling changes.
* Use `>>>` or a chained step rather than brittle long CSS paths when components live in shadow roots.
* Add `visible=true` when a page keeps hidden duplicates (mobile and desktop menus, modal templates).
* `POST …/dom/query` returns a stable CSS path for every match, which is handy while writing scripts.
