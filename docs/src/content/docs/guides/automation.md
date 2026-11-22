---
title: Automation scripts
description: Describe multi-step browser flows as JSON — navigate, interact, wait, assert, extract and capture — and run them on a fresh page or an existing one.
sidebar:
  order: 14
keywords: [automation, steps, script, dsl, workflow, assert, login flow, end to end]
---

The step language expresses a browser flow as an ordered list of JSON objects. It is used in three places:

- `actions` on any one-shot request — steps that run after the page loaded and before the operation (dismiss a banner, log in, scroll).
- `POST /api/v1/automate` — run a complete script on a fresh page and return every step's result, optionally with a final screenshot.
- `POST …/sessions/{sessionId}/pages/{pageId}/actions` — run a script against an existing page.

## A script

```json
{
  "url": "https://shop.example.com/login",
  "device": "Pixel 7",
  "steps": [
    { "type": "click", "selector": "#accept-cookies", "optional": true, "timeout": 2000 },
    { "type": "fill", "selector": "#email", "value": "demo@example.com" },
    { "type": "fill", "selector": "#password", "value": "secret" },
    { "type": "click", "selector": "button[type=submit]", "waitForNavigation": true, "waitUntil": "networkidle" },
    { "type": "assert", "expression": "location.pathname === '/account'", "message": "login did not land on the account page" },
    { "type": "navigate", "url": "https://shop.example.com/orders", "waitForSelector": ".order" },
    { "type": "extract", "name": "orders", "root": ".order", "fields": [
      { "name": "id", "selector": ".order-id" },
      { "name": "total", "selector": ".total", "regex": "([0-9.]+)" }
    ] },
    { "type": "screenshot", "name": "orders", "fullPage": true, "format": "jpeg", "quality": 70 }
  ],
  "finalScreenshot": { "fullPage": true },
  "timeout": 60000
}
```

```json
{
  "ok": true,
  "steps": [
    { "index": 0, "type": "click", "ok": false, "durationMs": 2004, "error": { "code": "element_not_found", "status": 404, "detail": "…" } },
    { "index": 1, "type": "fill", "ok": true, "durationMs": 31, "result": { "ok": true, "url": "https://shop.example.com/login" } },
    { "index": 3, "type": "click", "ok": true, "durationMs": 1210, "result": { "ok": true, "navigation": { "url": "https://shop.example.com/account", "status": 200 } } },
    { "index": 4, "type": "assert", "ok": true, "durationMs": 9, "result": { "result": true } },
    { "index": 6, "type": "extract", "name": "orders", "ok": true, "result": { "count": 3, "items": [ { "id": "A-1001", "total": "59.00" } ] } },
    { "index": 7, "type": "screenshot", "name": "orders", "ok": true, "result": { "contentType": "image/jpeg", "data": "/9j/4AAQ…", "width": 412, "height": 2210 } }
  ],
  "screenshot": { "contentType": "image/png", "data": "iVBOR…" },
  "navigation": { "url": "https://shop.example.com/login", "status": 200 },
  "finalUrl": "https://shop.example.com/orders",
  "durationMs": 6420
}
```

Rules of execution:

- Steps run **sequentially**. A failing step stops the script unless it is `optional`; later steps are reported with `skipped: true`. `ok` at the top level is true when every non-optional step succeeded.
- Each step has `type`, optional `name` (echoed in the result), `optional` and `timeout` (milliseconds; defaults to the request timeout). The remaining fields are the parameters of the step type — the same fields as the corresponding endpoint.
- Binary results (`screenshot`, `pdf`, `mhtml`) are embedded as base64 envelopes.
- `limits.maxActionsPerRequest` (200) caps the number of steps; the whole script shares the request `timeout`.
- `automate` accepts `sessionId`/`pageId`/`keepPage` like other one-shot requests, so a script can continue a session or leave its page open for inspection.

## Step types

The catalogue below is generated from the server; `GET /api/v1/reference/actions` returns the same list with the schema name of each step's parameters, and the [actions reference](/reference/actions/) links every parameter schema.

### Navigation

| Step | Does | Key parameters |
| --- | --- | --- |
| `navigate` | Load a URL or HTML | every navigation field: `url`, `html`, `baseUrl`, `method`, `body`, `headers`, `waitUntil`, `waitFor*`, `timeout` |
| `reload` | Reload | `ignoreCache` |
| `back`, `forward` | History navigation | `waitUntil` |
| `waitForNavigation` | Wait for the next navigation to finish | `waitUntil`, `timeout` |
| `setContent` | Replace the document HTML | `html` |

### Waiting and control flow

| Step | Does | Key parameters |
| --- | --- | --- |
| `wait` | Wait for a condition | `selector` + `state`, `text`, `function`, `url`, `loadState`, `networkIdleMs`, `requestPattern`, `responsePattern`, `webSocketUrl`, `webSocketMessage`, `delayMs` |
| `waitForPopup` | Wait for a window the page opened and return its summary | `after`, `timeout` |
| `sleep` | Fixed pause | `ms` |
| `assert` | Fail unless an expression is truthy | `expression`, `message` |

### Input

`click`, `dblclick`, `type`, `fill`, `press`, `hover`, `focus`, `blur`, `clear`, `check`, `uncheck`, `select`, `submit`, `scroll`, `scrollIntoView`, `scrollToBottom`, `upload`, `drag`, `tap`, `mouse`, `keyboard` — parameters as described in [Input and interaction](/guides/input/). Every `selector` accepts the [selector engines](/guides/selectors-and-frames/) (`text=`, `role=`, `testid=`, chains with `>>`), and steps that take an element also take `frameSelector`/`frameId` to act inside an iframe.

### DOM and extraction

| Step | Returns |
| --- | --- |
| `query` | Elements matching `selector`/`xpath`/`text` |
| `extract` | Records for `root` + `fields` |
| `find` | Text matches with context |
| `content`, `text` | HTML / visible text (optionally of `selector`) |
| `metadata`, `links`, `images`, `tables`, `forms`, `headings`, `structuredData`, `seo`, `info` | Same payloads as the one-shot endpoints |
| `hide`, `remove`, `highlight` | Count of affected elements for `selectors` |
| `injectStyle` | Appends a `<style>` with `css` |

### Capture and diagnostics

`screenshot` (`ScreenshotOptions`), `pdf` (`PDFOptions`), `mhtml`, `performance`, `accessibility`, `har` (`includeBodies`).

### Environment and state

| Step | Does |
| --- | --- |
| `emulate` | Apply any `EmulationOptions` |
| `viewport`, `userAgent`, `headers`, `network`, `permissions`, `credentials`, `blockUrls`, `dialogs` | Change one aspect |
| `cookies`, `setCookies`, `deleteCookies`, `clearCookies` | Cookie management |
| `storage` | `op` = `list`, `get`, `set`, `remove`, `clear` on `area` `local`/`session` with `key`, `value` or `items` |
| `intercept`, `clearIntercept` | Interception rules |
| `initScript` | Register a script for every new document (`source`, or `scriptId` of a [registered script](/configuration/security/#registered-scripts)) |
| `evaluate` | Run JavaScript (`expression`, or `scriptId` of a registered script with `args`); result in `result` |
| `cdp` | Raw DevTools command (`method`, `params`) |

## Patterns

**Pagination loop.** The language has no loops by design (scripts stay declarative and bounded); unroll a known number of iterations, or drive the loop from your client with a session: `click next → wait → extract`, repeat while `count > 0`.

**Conditional steps.** Mark steps that may legitimately fail as `optional` (cookie banners, A/B variants) and inspect `steps[i].ok` afterwards. Use `assert` to turn business expectations into explicit failures with your own `message`.

**Deterministic captures.** Start with `emulate` (fixed viewport, locale, timezone, `reducedMotion`), `initScript` to freeze `Date.now`, `intercept` rules to mock volatile APIs, then capture.

**Reusing a logged-in state.** Run the login script once with `keepPage: true` and a `sessionId`; subsequent one-shot requests pass the same `sessionId` and reuse the cookies.

**JavaScript on a locked-down server.** When `security.disableEvaluate` is on, `evaluate`, `assert`, function waits, `initScript` and `injectScripts` refuse client code — but scripts the operator placed under `security.scripts.dir` still run: `{"type": "evaluate", "scriptId": "sum", "args": [40, 2]}`, `{"type": "wait", "scriptId": "app-ready"}`, `{"type": "initScript", "scriptId": "freeze-time"}`, `{"type": "emulate", "injectScriptIds": ["cookie-banner"]}`. `GET /api/v1/scripts` lists what is registered. See [Registered scripts](/configuration/security/#registered-scripts).

## Validation

Scripts are validated before anything runs: unknown step types, unknown fields inside a step and type mismatches are rejected with `400 invalid_argument` and a message pointing at the offending step index. The parameter schema of each type is in the OpenAPI document (`Step<Type>Params` or the option object such as `ClickOptions`), and `GET /api/v1/reference/actions.schema.json` publishes the whole step array as one standalone JSON Schema, so client-side validation — in CI, in an editor, in a form builder — needs no more than a JSON Schema library:

```sh
curl -s localhost:9876/api/v1/reference/actions.schema.json > actions.schema.json
npx ajv-cli validate -s actions.schema.json -d script.json --spec=draft2020
```
