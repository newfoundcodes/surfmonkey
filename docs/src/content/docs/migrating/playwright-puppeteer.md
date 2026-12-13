---
title: From a Playwright or Puppeteer server
description: Move work off a Playwright server, a remote Chromium or a Puppeteer connection. A script becomes a request, a list of steps or a session, and every call has a step to go to.
sidebar:
  order: 6
keywords: [playwright, puppeteer, run-server, connect, connectOverCDP, browserWSEndpoint, migrate, automation, steps, sessions]
---

A Playwright server (`npx playwright run-server`, or its Docker image) and a Chromium that a Puppeteer script reaches with `connect` have one thing in common: your code stays on your side, and drives the browser over a WebSocket, call by call. Surfmonkey is built the other way round. You send what you want done, in one request or in a session, and the server drives the browser and sends back what came out of it. That makes this move different from the others in this section: nothing is repointed. A script is **rewritten** as a request, and most scripts get shorter when it is.

:::note[Checked in November 2026]
The calls and options of Playwright and Puppeteer on this page were checked against the type definitions of `playwright-core` 1.65 and `puppeteer-core` 25.19 in November 2026. Where they disagree with this page, theirs are right about Playwright and Puppeteer. The links are at the [end](#vendor-documentation).
:::

## A client cannot attach

Both libraries speak the DevTools protocol over a WebSocket, and neither can be pointed at Surfmonkey. We tried it with `puppeteer-core` 25.19 and `playwright-core` 1.65 against a running server, in the six ways there are:

- `puppeteer.connect` with `browserURL` fails, because there is no `/json/version` to ask for the address of a browser.
- `puppeteer.connect` with `browserWSEndpoint` set to the session's WebSocket, or to the root of the server, fails: the first never answers the protocol's first command, and the second is not a WebSocket.
- Playwright's `chromium.connectOverCDP` fails with the address of the server and with the session's WebSocket.
- Playwright's `chromium.connect` fails with the session's WebSocket, which does not speak Playwright's protocol.

What Surfmonkey has instead is an HTTP call for every operation, a WebSocket of its own for a session ([WebSocket API](/guides/websocket-api/)), and raw DevTools commands one at a time, as `POST /api/v1/sessions/{sessionId}/cdp` or through the `cdp` step. See [Raw CDP](/guides/raw-cdp/).

If code has to hold the library's objects, and attach to a browser, keep a Playwright server or Browserless for that code. Both can run beside Surfmonkey, and each takes the work it is good at.

## What a script becomes

| Your script | In Surfmonkey |
| --- | --- |
| Opens a page, waits, maybe clicks, and takes a screenshot, a PDF or the HTML | One request to [`/api/v1/screenshot`, `/api/v1/pdf` or `/api/v1/content`](/migrating/#what-maps-to-what), with `actions` for the clicks. |
| Runs a sequence of steps and collects values | One request to `POST /api/v1/automate` with `steps`, as in [A script, translated](#a-script-translated). |
| Keeps a page open between requests, or has a browser for each user | A session: `POST /api/v1/sessions`, then the endpoints of its pages. See [Keeping a page](#keeping-a-page). |
| Decides what to do next from what it finds | Your code, between calls: a request for each decision, in a session, or the session's WebSocket. |

## A script, translated

A Puppeteer script that logs in, checks where it landed, reads a table and takes a picture:

```js title="Puppeteer"
import puppeteer from "puppeteer-core";

const browser = await puppeteer.connect({ browserWSEndpoint: process.env.BROWSER_WS_ENDPOINT });
const page = await browser.newPage();
await page.setViewport({ width: 1280, height: 800 });
await page.goto("https://example.com/login", { waitUntil: "networkidle2" });
await page.type("#username", "demo");
await page.type("#password", "secret");
await Promise.all([page.waitForNavigation(), page.click("#login")]);
if (new URL(page.url()).pathname !== "/account") throw new Error("the login did not reach the account page");
const orders = await page.$$eval("#orders .order", (rows) =>
  rows.map((row) => ({
    id: row.querySelector(".id").textContent,
    total: row.querySelector(".total").textContent,
  })),
);
await page.screenshot({ path: "account.png", fullPage: true });
await browser.close();
```

The same work as one request. The steps run in order in a fresh, isolated page, and a step that fails ends the request with the step named in the error:

```sh
curl -s -X POST localhost:9876/api/v1/automate -H 'Content-Type: application/json' -d '{
  "url": "https://example.com/login",
  "viewport": { "width": 1280, "height": 800 },
  "waitUntil": "networkalmostidle",
  "steps": [
    { "type": "fill", "selector": "#username", "value": "demo" },
    { "type": "fill", "selector": "#password", "value": "secret" },
    { "type": "click", "selector": "#login", "waitForNavigation": true },
    { "type": "assert", "expression": "location.pathname === \"/account\"", "message": "the login did not reach the account page" },
    { "type": "extract", "name": "orders", "root": "#orders .order", "fields": [
      { "name": "id", "selector": ".id" },
      { "name": "total", "selector": ".total" }
    ] }
  ],
  "finalScreenshot": { "fullPage": true }
}' > run.json

jq '.steps[] | select(.name == "orders") | .result.items' run.json
jq -r .screenshot.data run.json | base64 --decode > account.png
```

What did not move: `puppeteer.connect` and `browser.close` are gone, because there is no browser of yours to hold. `page.setViewport` is a field of the request. `page.type` is `fill`, which sets the value in one step; use the `type` step for the keystrokes one at a time. The `if` that checked the address is an `assert` step. The function that read the table is `extract`, which is told the selector of each field and cannot run code of yours.

## Keeping a page

When the page has to outlive the request, create a session. It is a browser context of its own, with cookies, storage and pages that stay until you delete it or its time to live is over. A page of it has an endpoint for most of the steps:

```sh
SESSION=$(curl -s -X POST localhost:9876/api/v1/sessions -H 'Content-Type: application/json' \
  -d '{ "url": "https://example.com/login" }')
SID=$(jq -r .session.id <<<"$SESSION")
PID=$(jq -r .page.id <<<"$SESSION")
PAGE="localhost:9876/api/v1/sessions/$SID/pages/$PID"

curl -s -X POST "$PAGE/fill" -H 'Content-Type: application/json' -d '{ "selector": "#username", "value": "demo" }'
curl -s -X POST "$PAGE/fill" -H 'Content-Type: application/json' -d '{ "selector": "#password", "value": "secret" }'
curl -s -X POST "$PAGE/click" -H 'Content-Type: application/json' -d '{ "selector": "#login", "waitForNavigation": true }'
curl -s -X POST "$PAGE/evaluate" -H 'Content-Type: application/json' -d '{ "expression": "location.pathname" }' | jq -r .result
curl -s -X DELETE "localhost:9876/api/v1/sessions/$SID"
```

Playwright's `storageState()` has a counterpart in the format it uses: `GET /api/v1/sessions/{sessionId}/storage-state` returns the cookies and the local storage of a session as a state that a Playwright suite can load, and a session can start from one. See [Cookies and storage](/guides/cookies-and-storage/). A session is a resource that costs memory until it ends. It closes by itself after the idle time of its `ttl`, in milliseconds, so one that is forgotten does not stay.

## Calls and steps

Each call has a step with the same job. Put the steps in `actions` of a screenshot, a PDF or a content request, to run them before the capture, or in `steps` of `POST /api/v1/automate`, to run them for their results. A session page has an endpoint for most of them, such as `POST …/click` and `POST …/wait`; see [Sessions and pages](/guides/sessions/). The parameters are those of [the actions reference](/reference/actions/).

<!-- steps -->
| Puppeteer | Playwright | Step | Parameters |
| --- | --- | --- | --- |
| `page.goto()` | `page.goto()` | `navigate` | `url`, `waitUntil`, `referer`, `headers`, `timeout` |
| `page.setContent()` | `page.setContent()` | `setContent` | `html` |
| `page.reload()` | `page.reload()` | `reload` | `waitUntil`, `ignoreCache` |
| `page.goBack()`, `page.goForward()` | `page.goBack()`, `page.goForward()` | `back`, `forward` | `waitUntil` |
| `page.waitForSelector()` | `page.waitForSelector()`, `locator.waitFor()` | `wait` | `selector`, `state`, `timeout` |
| `page.waitForFunction()` | `page.waitForFunction()` | `wait` | `function`, `pollingMs` |
| `page.waitForNavigation()` | A click, then `page.waitForURL()` | `waitForNavigation` | `waitUntil` |
| `page.waitForFunction()` on the address | `page.waitForURL()` | `wait` | `url` |
| `page.waitForResponse()` | `page.waitForResponse()` | `wait` | `responsePattern` |
| `page.waitForRequest()` | `page.waitForRequest()` | `wait` | `requestPattern` |
| `page.waitForNetworkIdle()` | `page.waitForLoadState()` | `wait` | `loadState`, `networkIdleMs` |
| A timer in your code | `page.waitForTimeout()` | `sleep` | `ms` |
| `page.click()` | `page.click()` | `click` | `selector`, `button`, `clickCount`, `modifiers`, `x`, `y`, `waitFor`, `waitForNavigation` |
| `page.type()` | `locator.pressSequentially()` | `type` | `selector`, `text`, `delayMs`, `clear` |
| Clear the field, then `page.type()` | `page.fill()` | `fill` | `selector`, `value` |
| `page.keyboard.press()` | `page.press()` | `press` | `selector`, `key`, `count` |
| `page.select()` | `page.selectOption()` | `select` | `selector`, `values`, `labels`, `indexes` |
| `page.hover()` | `page.hover()` | `hover` | `selector`, `x`, `y` |
| `page.focus()` | `page.focus()` | `focus` | `selector` |
| A click on the box | `page.check()`, `page.uncheck()` | `check`, `uncheck` | `selector` |
| `elementHandle.uploadFile()` | `page.setInputFiles()` | `upload` | `selector`, `files` |
| `elementHandle.scrollIntoView()` | `locator.scrollIntoViewIfNeeded()` | `scrollIntoView` | `selector` |
| `page.evaluate()` | `page.evaluate()` | `evaluate` | `expression`, `args`, `awaitPromise` |
| `page.$$eval()` | `locator.evaluateAll()` | `query` | `selector`, `includeHtml`, `attributes`, `limit` |
| `page.$$eval()` for records | `locator.evaluateAll()` for records | `extract` | `root`, `fields`, `limit` |
| `page.content()` | `page.content()` | `content` | `selector` |
| `page.$eval()` to read text | `locator.innerText()` | `text` | `selector` |
| `page.screenshot()` | `page.screenshot()` | `screenshot` | `fullPage`, `format`, `quality`, `clip`, `selector`, `omitBackground` |
| `page.pdf()` | `page.pdf()` | `pdf` | `format`, `margin`, `landscape`, `printBackground`, `pageRanges` |
| `page.setViewport()` | `page.setViewportSize()` | `viewport` | `width`, `height`, `deviceScaleFactor`, `mobile`, `hasTouch`, `landscape` |
| `page.setUserAgent()` | A context option | `userAgent` | `userAgent`, `platform`, `acceptLanguage` |
| `page.setExtraHTTPHeaders()` | `page.setExtraHTTPHeaders()` | `headers` | `headers` |
| `page.setCookie()` | `context.addCookies()` | `setCookies` | `cookies` |
| `page.cookies()` | `context.cookies()` | `cookies` | |
| `page.deleteCookie()` | `context.clearCookies()` | `deleteCookies`, `clearCookies` | `name`, `domain`, `path`, `url` |
| `page.authenticate()` | A context option | `credentials` | `username`, `password` |
| `page.emulate()`, `page.emulateMediaFeatures()` | `page.emulateMedia()` | `emulate` | `device`, `colorScheme`, `reducedMotion`, `media`, `timezone`, `locale`, `geolocation` |
| `page.setRequestInterception()` | `page.route()` | `intercept` | `rules` |
| `page.setRequestInterception()` to block | `page.route()` to abort | `blockUrls` | `patterns` |
| `page.emulateNetworkConditions()` | `context.setOffline()` | `network` | `offline`, `latencyMs`, `downloadThroughput`, `uploadThroughput` |
| `page.evaluateOnNewDocument()` | `page.addInitScript()` | `initScript` | `source` |
| `page.addStyleTag()` | `page.addStyleTag()` | `injectStyle` | `css` |
| `page.on('dialog')` | `page.on('dialog')` | `dialogs` | `action`, `promptText` |
| `page.on('popup')` | `page.waitForEvent('popup')` | `waitForPopup` | `after`, `timeout` |
| `browserContext.overridePermissions()` | `context.grantPermissions()` | `permissions` | `permissions` |
| `page.createCDPSession()` | `context.newCDPSession()` | `cdp` | `method`, `params` |

`page.evaluate(fn, ...args)` carries over when the function stands alone. `expression` can be a function, and `args` are the JSON values it is called with: `{ "type": "evaluate", "expression": "(sel) => document.querySelector(sel).textContent", "args": ["h1"] }`. What the function reaches in your script, such as a variable it closes over, does not exist on the server. See [JavaScript bridge](/concepts/javascript-bridge/).

### Selectors

Surfmonkey's selectors have the engines that Playwright's locators and Puppeteer's selector prefixes have, joined with `>>`:

| Playwright | Puppeteer | Surfmonkey |
| --- | --- | --- |
| `page.getByRole('button', { name: 'Save' })` | `::-p-aria(Save)` | `role=button[name=Save]` |
| `page.getByText('Add to cart')` | `::-p-text(Add to cart)` | `text=Add to cart` |
| `page.getByLabel('Email address')` | `::-p-aria(Email address)` | `label=Email address` |
| `page.getByPlaceholder('Search')` | `[placeholder="Search"]` | `placeholder=Search` |
| `page.getByTestId('checkout-total')` | `[data-testid="checkout-total"]` | `testid=checkout-total` |
| `page.locator('.row').nth(2)` | `(await page.$$('.row'))[2]` | `.row >> nth=2` |
| `page.locator('xpath=//h2')` | `::-p-xpath(//h2)` | `xpath=//h2` |

A selector that matches nothing waits until `timeout`, as a locator does. See [Selectors and frames](/guides/selectors-and-frames/) for the engines and for frames, which a `frameSelector` reaches.

## Context options

What Playwright sets when it makes a context, and Puppeteer sets on a page or when it connects, is a field of the request. For a session that is to last, the same fields go in the `emulation` object of `POST /api/v1/sessions`:

<!-- fields: ScreenshotRequest, PDFRequest, ContentRequest -->
| Playwright `newContext` | Puppeteer | Surfmonkey | Notes |
| --- | --- | --- | --- |
| `viewport`, `deviceScaleFactor`, `isMobile`, `hasTouch` | `page.setViewport()` | `viewport` | `isMobile` is `viewport.mobile`. |
| `userAgent` | `page.setUserAgent()` | `userAgent` | |
| `locale` | A launch argument | `locale` | `acceptLanguage` sets the header of the request. |
| `timezoneId` | `page.emulateTimezone()` | `timezone` | |
| `geolocation` | `page.setGeolocation()` | `geolocation` | `latitude`, `longitude` and `accuracy`. |
| `permissions` | `browserContext.overridePermissions()` | `permissions` | |
| `colorScheme`, `reducedMotion`, `forcedColors` | `page.emulateMediaFeatures()` | `colorScheme`, `reducedMotion`, `forcedColors` | |
| `extraHTTPHeaders` | `page.setExtraHTTPHeaders()` | `extraHeaders` | |
| `httpCredentials` | `page.authenticate()` | `credentials` | |
| `ignoreHTTPSErrors` | `acceptInsecureCerts` | `ignoreHttpsErrors` | |
| `javaScriptEnabled` | `page.setJavaScriptEnabled()` | `javaScriptEnabled` | |
| `bypassCSP` | `page.setBypassCSP()` | `bypassCsp` | |
| `serviceWorkers` | | `serviceWorkers` | `allow` or `block`. |
| `offline` | `page.setOfflineMode()` | `network` | `network.offline`. |
| `proxy` | A launch argument | `proxy` | A URL, such as `http://proxy.internal:3128`. |

## Screenshot options of Playwright

The options of Puppeteer's `page.screenshot()` and `page.pdf()` are the ones that [Browserless](/migrating/browserless/#screenshot-options) passes on, and the tables there apply. Playwright's screenshot adds a few of its own:

<!-- fields: ScreenshotRequest -->
| Playwright | Surfmonkey | Notes |
| --- | --- | --- |
| `type` | `format` | `png`, `jpeg` or `webp`. |
| `quality`, `fullPage`, `clip`, `omitBackground` | `quality`, `fullPage`, `clip`, `omitBackground` | |
| `animations: "disabled"` | `disableAnimations` | Freezes CSS animations and transitions. |
| `caret: "hide"` | `hideCaret` | |
| `mask` | `maskSelectors` | A list of selectors, not locators. |
| `maskColor` | `maskColor` | A CSS color. The default is `#FF00FF` in both. |
| `style` | `injectStyles` | A list of the CSS texts. |
| `locator.screenshot()` | `selector` | `padding` adds space around the element. |

## What does not carry over

- **Objects that live in your process.** `ElementHandle`, `JSHandle` and `Locator`, closures that a function reaches, `page.exposeFunction` and `page.on('response', handler)`. Surfmonkey answers with data. To follow events, read the session's event stream or its WebSocket from your code; see [Events](/guides/events/).
- **Handlers that decide in code.** `page.route` with a function and `page.setRequestInterception` with `request.respond()` run your code for each request. Surfmonkey's interception rules are declarative, so a rule says what to answer for a URL pattern. See [Network interception](/guides/network-interception/).
- **Firefox and WebKit.** Surfmonkey drives Chromium, and nothing else.
- **Playwright's test runner.** `PW_TEST_CONNECT_WS_ENDPOINT` points a suite at a Playwright server, and Surfmonkey is not one. An `assert` step checks once; for the retrying `expect` of a test, use a `wait` step first.
- **Traces in Playwright's format.** A session page has `tracing`, `recording` and `network/har` endpoints, and they write Chromium's trace, a video and a HAR file.

## Differences to know about

- A one-shot request starts from a clean context, and throws it away. Nothing from the last request is in it: not the cookies, not the storage, not the cache.
- Playwright checks that an element can be acted on before it acts. Surfmonkey waits for the state that the step names, `visible` for a click unless `waitFor` says otherwise, and then acts. Add a `wait` step for any other condition.
- The whole script of a request shares one `timeout`, and a request may hold at most `limits.maxActionsPerRequest` steps, 200 by default. Longer work goes in a session.
- A step that fails stops the script and the request answers with the status of the step's error (`422` for a failed assertion or a script exception, `504` for a timeout). `automate` still sends the list of steps, the failed one with its `error` and the later ones `skipped`; `actions` of another endpoint end in a problem document with the code `step_failed`, whose `details` name the step. Mark a step `optional` to go on without it.
- Surfmonkey rejects a field it does not know with `400 invalid_argument`, so a misspelled option is found at once.

To run the server where the Playwright container ran, see [Docker](/deployment/docker/).

## Vendor documentation

- [Playwright: running a server](https://playwright.dev/docs/docker#remote-connection), `connect` and `connectOverCDP` in [BrowserType](https://playwright.dev/docs/api/class-browsertype).
- [Playwright: BrowserContext options](https://playwright.dev/docs/api/class-browser#browser-new-context) and [Page](https://playwright.dev/docs/api/class-page).
- [Puppeteer: `connect` options](https://pptr.dev/api/puppeteer.connectoptions) and [Page](https://pptr.dev/api/puppeteer.page).
