---
title: Interception
description: The Fetch-domain pipeline behind rules, document overrides, HTML rendering, HTTP authentication and the URL policy — in the order decisions are made, and what it costs.
sidebar:
  order: 7
keywords: [interception, fetch domain, request paused, rules, override, html fulfil, auth, internals]
---

All request manipulation in Surfmonkey is built on one DevTools feature: `Fetch.enable` with request patterns, which pauses matching requests inside Chromium until the client decides what to do. Surfmonkey keeps a single per-page interception state and one handler, so the features that rely on it compose predictably.

## When interception is active

`interceptState.needsEnable()` is true when any of these hold:

- the page has interception **rules**;
- a one-shot **document override** (method/body/headers) is armed for the next navigation;
- a one-shot **HTML fulfilment** is armed (`html` rendering);
- **credentials** are set (to answer `Fetch.authRequired`);
- the **URL policy** is active (anything but a permissive policy) — which is the default.

`syncIntercept` enables or disables the domain accordingly with `patterns: [{ urlPattern: "*", requestStage: Request }]` and `handleAuthRequests` when credentials exist. In the common configuration interception is therefore always on for documents; the cost is one round trip per request between Chromium and Surfmonkey.

## The decision pipeline

Every `Fetch.requestPaused` event is handled on its own goroutine with a 30-second budget:

```mermaid
flowchart TD
    E["Fetch.requestPaused"] --> Z{"main document and<br/>HTML fulfil armed for this URL?"}
    Z -- yes --> F["Fetch.fulfillRequest 200 text/html<br/>(local, never hits the network)"]
    Z -- no --> A{"Document request and<br/>policy active?"}
    A -- denied --> X["Fetch.failRequest BlockedByClient<br/>→ net::ERR_BLOCKED_BY_CLIENT"]
    A -- allowed / not a document --> O{"main document and<br/>override armed?"}
    O -- yes --> OC["Fetch.continueRequest with<br/>method · postData · headers (once)"]
    O -- no --> R{"first matching rule?"}
    R -- block --> RB["failRequest(errorReason)"]
    R -- fulfill --> RF["fulfillRequest(status, headers, body)"]
    R -- modify --> RM["continueRequest(url, method, headers, postData)<br/>after optional delay"]
    R -- delay --> RD["sleep(delayMs) → continueRequest"]
    R -- continue --> RC["continueRequest"]
    R -- none --> RC
```

1. **HTML fulfilment.** When a navigation was started with `html`, the main document request for the base URL is answered locally with status 200, `text/html; charset=utf-8` and `Cache-Control: no-store`. It is one-shot (`used` flag) and matched by frame id and URL, so reloads fetch the real base URL. Because nothing leaves the browser, this step runs before the policy; the base URL itself was validated against the policy when the navigation was requested.
2. **URL policy.** For every `Document` request — the main frame, iframes, and each hop of a redirect chain — the policy is consulted with the request URL. Denied requests fail with `BlockedByClient`, which the navigation reports as `net::ERR_BLOCKED_BY_CLIENT`. This is what makes `blockPrivateNetworks` hold against public pages that redirect to `169.254.169.254` or embed an iframe pointing at an internal host. Sub-resources (images, scripts, XHR) are not policy-checked; they cannot navigate the page, and checking all of them would double the cost of every request. Pages that must not reach internal hosts at all should run in a network-isolated deployment, see [Security model](/concepts/security-model/).
3. **Document override.** `method`, `body`/`bodyBase64` and `headers` of a navigation are applied to the first main-document request matching the navigation URL via `continueRequest`. Headers are merged over the browser's own headers (so `Host`, `Accept`, cookies stay intact unless you override them). Redirect targets are requested normally.
4. **Rules.** `matchRule` walks the rules in order and returns the first whose `urlPattern` (glob) or `urlRegex`, `resourceTypes` and `methods` all match. Rules with `once` are removed after matching; `hits` is incremented. Then the action runs. `modify` can rewrite the URL (Chromium follows it as if the page had requested that URL), method, headers (`headers` set, `removeHeaders` drop) and body, with an optional `delayMs`. `fulfill` builds the synthetic response, decoding `bodyBase64` and adding `Content-Type` from `contentType`.
5. **Default.** Anything else continues untouched.

`markIntercepted` tags the matching `NetworkEntry` with the rule id (or `policy`, `override`, `html`) so the network log shows what happened to each request.

## Authentication

With `handleAuthRequests` on, Chromium emits `Fetch.authRequired` for 401/407 challenges. The handler answers `ProvideCredentials` with the page's credentials or `CancelAuth` when none are set, so pages behind authentication never hang on a prompt. Credentials come from the `credentials` request field, session/page emulation, the `credentials` step, or `PUT …/credentials`.

## Blocked URLs

`blockUrls`/`blockResourceTypes` and the presets of `blockPresets` take a cheaper path where possible: URL patterns use `Network.setBlockedURLs`, which Chromium evaluates natively without pausing requests. Resource type blocking and glob patterns the native matcher cannot express become `block` rules; the `fast-text` preset is one, named `preset-fast-text`, so it shows in the rule list with its hits.

`Network.setBlockedURLs` replaces the whole set each time it is called, so a page never sends one source of patterns alone. What it sends is the union of the `browser.blockedUrls` of the configuration, the patterns of the page (the `blockUrls` of the request and what `PUT …/blocked-urls` sets) and the patterns of its presets, and it sends it again when any of them changes. That is why a request that names its own `blockUrls` does not lift the server's list, and why resetting the emulation of a page clears the presets and the page's own patterns and leaves the list of the server. The patterns of `no-trackers` are matched in the browser one after the other, so the list is kept short; [Performance tuning](/operations/performance-tuning/#blocking-what-a-page-does-not-need) has what a request pays for it.

## Costs and limits

- Each paused request costs a WebSocket round trip and a goroutine; pages with hundreds of requests pay a few milliseconds in total.
- `limits.maxInterceptRules` (100) caps the rule list; rule evaluation is linear.
- Rule bodies live in memory; large `fulfill` payloads are limited by the request body size.
- Interception continues across navigations within a page; one-shot items (`override`, HTML fulfil) are cleared when a navigation finishes.
- Raw CDP cannot enable or disable the `Fetch` domain (it is a denied method) because that would desynchronise this state machine.

## Reading the result

The network log (`GET …/network/requests`) is the observability surface: `intercepted` and `interceptRuleId` on entries, `blockedReason` for blocked requests, `redirectedFrom` for redirect hops, and the `requestFailed` SSE event in real time. HAR exports include the synthetic responses of `fulfill` rules as ordinary entries.
