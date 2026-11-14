---
title: Input and interaction
description: Click, type, fill, press keys, hover, scroll, select options, check boxes, upload files, drag, tap and send raw mouse or keyboard events to a page.
sidebar:
  order: 8
keywords: [click, type, fill, keyboard, mouse, hover, scroll, select, upload, drag, tap, forms]
---

Input endpoints live under `…/sessions/{sessionId}/pages/{pageId}/` and are also available as [automation steps](/guides/automation/) of the same name with the same parameters. Elements are addressed with CSS selectors; when several match, the first is used. Every action waits for the element to exist (within `timeout`), scrolls it into view when needed and returns an `ActionResult` with the new URL and, when a navigation was awaited, its `NavigateResult`.

```sh
P=localhost:9876/api/v1/sessions/$SID/pages/$PID
```

## Clicking

```sh
curl -X POST $P/click -H 'Content-Type: application/json' -d '{"selector":"button.buy"}'
curl -X POST $P/click -H 'Content-Type: application/json' -d '{"selector":"a.next","waitForNavigation":true,"waitUntil":"networkidle"}'
curl -X POST $P/click -H 'Content-Type: application/json' -d '{"x":120,"y":340,"button":"right"}'
curl -X POST $P/click -H 'Content-Type: application/json' -d '{"selector":".row","clickCount":2,"modifiers":["Shift"]}'
```

| Field | Notes |
| --- | --- |
| `selector` or `x`/`y` | Element, or viewport coordinates in CSS pixels |
| `button` | `left` (default), `right`, `middle` |
| `clickCount` | `2` for a double click |
| `modifiers` | Any of `Alt`, `Control`, `Meta`, `Shift` |
| `waitFor` | Selector that must appear after the click |
| `waitForNavigation` + `waitUntil` | Wait for the navigation the click triggers, registered before the click so nothing is missed |
| `timeout` | Milliseconds to find the element and complete the waits |

Clicks are real mouse events dispatched at the centre of the element (after scrolling it into view), so they trigger hover states, `mousedown`/`mouseup` and framework event handlers exactly like a user.

## Typing and filling

```sh
# type character by character (fires keydown/keypress/input/keyup)
curl -X POST $P/type -H 'Content-Type: application/json' -d '{"selector":"#search","text":"standing desk","delayMs":30,"clear":true}'

# set the value directly and dispatch input/change events (fast, works for date/color/hidden inputs and contenteditable)
curl -X POST $P/fill -H 'Content-Type: application/json' -d '{"selector":"#email","value":"demo@example.com"}'

# press keys
curl -X POST $P/press -H 'Content-Type: application/json' -d '{"key":"Enter","selector":"#search"}'
curl -X POST $P/press -H 'Content-Type: application/json' -d '{"key":"Control+a"}'
curl -X POST $P/press -H 'Content-Type: application/json' -d '{"key":"Tab","count":3,"delayMs":50}'

# focus management and clearing
curl -X POST $P/focus -H 'Content-Type: application/json' -d '{"selector":"#notes"}'
curl -X POST $P/clear -H 'Content-Type: application/json' -d '{"selector":"#notes"}'
curl -X POST $P/blur  -H 'Content-Type: application/json' -d '{"selector":"#notes"}'
```

Use `type` when the page reacts to individual key events (autocomplete, masked inputs) and `fill` for everything else. Key names follow the [key reference](/reference/keys/); combine modifiers with `+`.

## Checkboxes, radios, selects and forms

```sh
curl -X POST $P/check   -H 'Content-Type: application/json' -d '{"selector":"#terms"}'
curl -X POST $P/uncheck -H 'Content-Type: application/json' -d '{"selector":"#newsletter"}'
curl -X POST $P/select  -H 'Content-Type: application/json' -d '{"selector":"#country","values":["DE"]}'
curl -X POST $P/select  -H 'Content-Type: application/json' -d '{"selector":"#size","labels":["Large"]}'
curl -X POST $P/select  -H 'Content-Type: application/json' -d '{"selector":"#tags","indexes":[0,2]}'
curl -X POST $P/submit  -H 'Content-Type: application/json' -d '{"selector":"#checkout-form","waitForNavigation":true}'
```

`check`/`uncheck` click the control only when its state needs to change, so handlers fire exactly once. `select` accepts `values`, `labels` or `indexes` and handles `multiple` selects. `submit` submits the form containing `selector` (submit handlers run) and can wait for the resulting navigation. `GET …/dom/forms` describes every form and control, including generated selectors to feed into these calls.

## Hovering and scrolling

```sh
curl -X POST $P/hover -H 'Content-Type: application/json' -d '{"selector":".menu > li:nth-child(2)"}'
curl -X POST $P/scroll -H 'Content-Type: application/json' -d '{"selector":"#reviews","block":"center"}'
curl -X POST $P/scroll -H 'Content-Type: application/json' -d '{"to":"bottom"}'
curl -X POST $P/scroll -H 'Content-Type: application/json' -d '{"x":0,"y":1200}'
curl -X POST $P/scroll -H 'Content-Type: application/json' -d '{"deltaY":600,"wheel":true}'
curl -X POST $P/scroll -H 'Content-Type: application/json' -d '{"scrollToBottom":true,"stepDelayMs":200}'
curl -X POST $P/scroll-into-view -H 'Content-Type: application/json' -d '{"selector":"footer"}'
```

`scroll` either scrolls an element into view (`selector` + `block`), jumps to `top`/`bottom`, to absolute coordinates, by a delta (`wheel: true` dispatches real wheel events so infinite-scroll listeners fire), or walks the page step by step to trigger lazy loading.

## Uploading files

```sh
curl -X POST $P/upload -H 'Content-Type: application/json' -d '{
  "selector": "input[type=file]",
  "files": [
    { "name": "report.pdf", "contentType": "application/pdf", "contentBase64": "JVBERi0xLjQK…" }
  ]
}'
```

Files are written to a temporary directory on the server and attached to the input through the DevTools protocol, so `change` events and previews work. The total size is limited by `limits.maxUploadBytes` (32 MiB) and `server.maxBodyBytes`.

## Drag and drop, touch

```sh
curl -X POST $P/drag -H 'Content-Type: application/json' -d '{"fromSelector":".card:first-child","toSelector":".column.done","steps":12}'
curl -X POST $P/drag -H 'Content-Type: application/json' -d '{"fromX":100,"fromY":200,"toX":400,"toY":220}'
curl -X POST $P/tap  -H 'Content-Type: application/json' -d '{"selector":".fab"}'
```

`drag` presses the mouse at the source, moves through `steps` intermediate positions (default 10) to the target and releases; libraries that listen for `mousemove`/`pointermove` see a natural gesture. HTML5 `dragstart`/`drop` based libraries may need the page to be driven with `evaluate` instead. `tap` dispatches touch events; enable touch emulation first (any mobile device preset, or `touchEmulation: true`) so the page listens for them.

## Raw mouse and keyboard

```sh
curl -X POST $P/mouse -H 'Content-Type: application/json' -d '{"type":"move","x":300,"y":200,"steps":10}'
curl -X POST $P/mouse -H 'Content-Type: application/json' -d '{"type":"down","x":300,"y":200,"button":"left"}'
curl -X POST $P/mouse -H 'Content-Type: application/json' -d '{"type":"up","x":300,"y":200,"button":"left"}'
curl -X POST $P/mouse -H 'Content-Type: application/json' -d '{"type":"wheel","x":300,"y":200,"deltaY":-300}'
curl -X POST $P/keyboard -H 'Content-Type: application/json' -d '{"type":"down","key":"Shift"}'
curl -X POST $P/keyboard -H 'Content-Type: application/json' -d '{"type":"press","key":"ArrowRight","modifiers":["Shift"]}'
curl -X POST $P/keyboard -H 'Content-Type: application/json' -d '{"type":"up","key":"Shift"}'
curl -X POST $P/keyboard -H 'Content-Type: application/json' -d '{"type":"insertText","text":"ünïcødé 🐒"}'
```

These map directly onto `Input.dispatchMouseEvent` and `Input.dispatchKeyEvent`, for gestures the high-level endpoints do not cover (canvas apps, games, custom widgets). `insertText` inserts text without key events, the fastest way to enter long strings.

## Running several inputs at once

`POST …/actions` executes an automation script against the page and returns per-step results — the same step language as `/api/v1/automate`:

```json
{
  "steps": [
    { "type": "fill", "selector": "#q", "value": "lamp" },
    { "type": "press", "key": "Enter" },
    { "type": "waitForNavigation", "waitUntil": "networkidle" },
    { "type": "extract", "root": ".result", "fields": [{ "name": "title", "selector": "h2" }] }
  ],
  "timeout": 20000
}
```

## Dialogs

`alert`, `confirm`, `prompt` and `beforeunload` dialogs block the page until handled. Surfmonkey handles them automatically according to the dialog policy (`accept` by default) and records them:

```sh
curl -X PUT $P/dialogs/policy -H 'Content-Type: application/json' -d '{"action":"accept","promptText":"yes"}'
curl -s $P/dialogs | jq '.dialogs[] | {type, message, accepted}'
curl -X DELETE $P/dialogs
```

## Errors you will meet

| Code | Meaning | Fix |
| --- | --- | --- |
| `element_not_found` (404) | No element matched within `timeout` | Check the selector with `dom/query`; wait for it with `wait` first |
| `timeout` (504) | The element never became interactable or the awaited navigation did not happen | Increase `timeout`, make sure overlays are gone (`hide`), verify the click actually navigates |
| `invalid_argument` (400) | Missing `selector`/coordinates, unknown key name, bad option values | Compare with the schema in the [API reference](/api/endpoints/input/) |
| `session_closed` (409) | The page or session is gone | Create a new one |
