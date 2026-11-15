---
title: Raw DevTools protocol
description: Send any Chrome DevTools Protocol command to a page or to the browser when the high-level API does not cover your case, within the limits that keep the server consistent.
sidebar:
  order: 20
keywords: [chrome devtools protocol, cdp, raw command, escape hatch]
---

Everything Surfmonkey does is built on the [Chrome DevTools Protocol](https://chromedevtools.github.io/devtools-protocol/). Two endpoints expose it directly for the long tail of features that have no dedicated endpoint yet.

## Page level

```sh
P=localhost:9876/api/v1/sessions/$SID/pages/$PID
curl -s -X POST $P/cdp -H 'Content-Type: application/json' -d '{
  "method": "Page.getLayoutMetrics",
  "params": {},
  "timeout": 5000
}' | jq .
```

```json
{
  "method": "Page.getLayoutMetrics",
  "result": { "cssLayoutViewport": { "pageX": 0, "pageY": 0, "clientWidth": 1280, "clientHeight": 800 }, "cssContentSize": { "x": 0, "y": 0, "width": 1280, "height": 3410 }, "…": "…" },
  "durationMs": 3
}
```

The command runs on the page's target with the page lock held, so it never interleaves with another operation on the same page. Domains such as `DOM`, `CSS`, `Runtime`, `Emulation`, `Network`, `Performance`, `Accessibility`, `Animation`, `Overlay`, `Input`, `IndexedDB`, `ServiceWorker` are all available. Protocol errors come back as `500 protocol_error` with Chromium's message.

The same call exists as the `cdp` automation step.

## Browser level

```sh
curl -s -X POST localhost:9876/api/v1/sessions/$SID/cdp -H 'Content-Type: application/json' \
  -d '{"method":"Storage.getUsageAndQuota","params":{"origin":"https://example.com"}}'
```

Browser-level commands (`Browser.*`, `Target.*`, `Storage.*`, `SystemInfo.*`) run on the Chromium process hosting the session.

## Refused methods

A handful of methods would break the isolation between sessions or the server's bookkeeping and are rejected with `400 invalid_argument` regardless of the key used — closing the browser, creating or disposing contexts and targets, changing download behaviour or enabling the `Fetch` domain behind Surfmonkey's back. `GET /api/v1/reference/cdp-denied` lists them with reasons; see also the [reference page](/reference/cdp-denied/).

## Turning it off

Raw protocol access is powerful: it can read any page state and alter emulation in ways the server does not track. Set `security.disableRawCdp: true` to remove both endpoints (requests get `501 cdp_disabled`), and `security.disableEvaluate: true` to remove JavaScript evaluation as well. Admin keys do not bypass these switches.

## Events

Raw protocol *events* are not exposed; subscribe to the [event stream](/guides/events/) for the curated set (console, network, navigation, lifecycle, dialogs, frames, downloads). If you need another event, open an issue — adding it to the page listener is straightforward.
