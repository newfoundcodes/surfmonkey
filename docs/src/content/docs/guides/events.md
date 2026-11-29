---
title: Streaming events
description: Subscribe to everything a page does — console, exceptions, requests, responses, failures, navigations, lifecycle events, dialogs, frames, downloads, popups and WebSocket traffic — over Server-Sent Events, and watch the page live as a frame stream.
sidebar:
  order: 12
keywords: [server-sent events, sse, event stream, console, network events, real time, screencast, live view, mjpeg]
---

`GET /api/v1/sessions/{sessionId}/pages/{pageId}/events` is a `text/event-stream` that stays open until the page closes or the client disconnects. It is the real-time counterpart of the console and network logs.

```sh
curl -N "localhost:9876/api/v1/sessions/$SID/pages/$PID/events?types=console,request,response,navigation"
```

```text
event: hello
data: {"id":"p_4a9b…","url":"https://shop.example.com/","title":"Shop","consoleCount":3,"networkCount":41}

id: 118
event: request
data: {"seq":118,"requestId":"3F2A…","url":"https://shop.example.com/api/cart","method":"GET","resourceType":"Fetch","startedAt":"…"}

id: 119
event: response
data: {"seq":119,"requestId":"3F2A…","url":"https://shop.example.com/api/cart","status":200,"mimeType":"application/json","fromCache":false}

id: 120
event: console
data: {"seq":120,"type":"error","text":"Uncaught TypeError: x is undefined","url":"https://shop.example.com/app.js","line":12,"column":8}

: keep-alive

event: closed
data: {"reason":"page closed"}
```

## Event types

| `event` | When | Payload |
| --- | --- | --- |
| `hello` | Immediately on connect | Page summary |
| `console` | `console.*` call or browser log message | `ConsoleEntry` |
| `exception` | Uncaught JavaScript exception | `ConsoleEntry` with `type: "exception"` and a stack |
| `request` | A request was issued | `NetworkEntry` (request part) |
| `response` | Response headers arrived | `NetworkEntry` with status, headers, MIME type |
| `requestFinished` | Body fully received | `NetworkEntry` with sizes and timing |
| `requestFailed` | Request failed or was blocked | `NetworkEntry` with `errorText`/`blockedReason` |
| `navigation` | Main frame navigated | `{ url, loaderId, type }`, or `{ url, sameDocument: true }` for history/hash navigations |
| `lifecycle` | `init`, `DOMContentLoaded`, `load`, `networkIdle`, … | `{ name, loaderId, frameId }` |
| `dialog` | A dialog appeared and was handled | `DialogEntry` |
| `frame` | A child frame attached or detached | `{ event, frameId, parentFrameId }` or `{ event, frameId, reason }` |
| `download` | A download started or finished | `DownloadEntry` |
| `popup` | The page opened a new window or tab, which was adopted as a page of the session | `{ pageId, targetId, url }` |
| `websocket` | A WebSocket was created, finished its handshake, closed or failed | `{ event: "created" \| "open" \| "closed" \| "error", requestId, url, … }` |
| `websocketFrame` | A frame was sent or received on a WebSocket | `WebSocketFrame` (`direction`, `opcode`, `payload`, `size`, `truncated`) |
| `closed` | The page is gone | `{ reason }` |

Filter with `types=a,b,c`. Each event carries an `id` (the page-wide sequence number), so SSE clients reconnect with `Last-Event-ID` and miss nothing that is still in the buffers: the server replays console and network entries with a larger sequence number before streaming live events. The `after` query parameter does the same explicitly.

Comments (`: keep-alive`) are sent every 15 seconds to keep proxies from closing idle connections.

## Clients

```js
const es = new EventSource(`http://localhost:9876/api/v1/sessions/${sid}/pages/${pid}/events?types=console,requestFailed`);
es.addEventListener('console', (e) => console.log('page:', JSON.parse(e.data).text));
es.addEventListener('requestFailed', (e) => console.warn('failed:', JSON.parse(e.data).url));
es.addEventListener('closed', () => es.close());
```

```python
import json, requests, sseclient  # pip install sseclient-py

r = requests.get(f"http://localhost:9876/api/v1/sessions/{sid}/pages/{pid}/events", stream=True, headers={"X-API-Key": key})
for ev in sseclient.SSEClient(r).events():
    if ev.event == "closed":
        break
    print(ev.event, json.loads(ev.data).get("url"))
```

`EventSource` cannot set headers; when authentication is on, enable `security.allowQueryKey` and pass `?api_key=…`, or put the server behind a proxy that injects the header.

## Limits and behaviour

- `sessions.maxEventSubscribers` (8) concurrent streams per page; more get `429 limit_exceeded`.
- Each subscriber has a buffer of `sessions.eventBufferSize` (256) events. A client that cannot keep up loses events (they remain in the console/network buffers for polling).
- Streams end when the page is closed, the session expires, the browser process dies or the server shuts down. Reconnect with `Last-Event-ID` if the page still exists.
- Behind nginx or another buffering proxy, disable response buffering for this path; Surfmonkey sends `X-Accel-Buffering: no` and `Cache-Control: no-cache` to help.

## Live view (screencast)

`GET …/pages/{pageId}/screencast` streams the viewport as it renders, for watching an automation run, building a remote-control UI or debugging a flaky step:

```sh
P=localhost:9876/api/v1/sessions/$SID/pages/$PID

# Server-Sent Events: one `frame` event per rendered frame, JSON with base64 image data
curl -N "$P/screencast?quality=60&maxWidth=800&everyNthFrame=2&durationMs=10000"

# Motion JPEG: point an <img> at it and it plays
curl -s "$P/screencast?mode=mjpeg&quality=70" --output - | head -c 1000000 > frames.mjpeg
```

```html
<img src="http://localhost:9876/api/v1/sessions/s_…/pages/p_…/screencast?mode=mjpeg&api_key=…" alt="live page">
```

Each SSE frame carries `seq`, `timestamp`, `data` (base64 JPEG or PNG), the viewport and device dimensions, the scroll offsets and the content size, so a viewer can draw overlays in page coordinates. `format=png` gives lossless frames, `quality` sets JPEG quality (default 70), `maxWidth`/`maxHeight` scale frames down in the browser and `everyNthFrame` thins the stream. `maxFrames` and `durationMs` end it; otherwise it ends when the client disconnects or the page closes. Frames are acknowledged to the browser automatically and a consumer that falls behind skips frames instead of stalling rendering, so a slow viewer never slows the automation it is watching.

The same frames are available over the [session WebSocket](/guides/websocket-api/) (`screencast.start`), where commands and frames share one connection. Rendering only happens while a stream is open; an idle page costs nothing.

## Polling instead of streaming

The same data is available by polling:

```sh
P=localhost:9876/api/v1/sessions/$SID/pages/$PID
curl -s "$P/console?after=120&type=error&limit=50"
curl -s "$P/network/requests?after=118"
curl -s "$P/dialogs"
curl -s "$P/downloads"
```

Both buffers are bounded (`sessions.maxConsoleEntries`, `sessions.maxNetworkEntries`); the oldest entries are dropped first.
