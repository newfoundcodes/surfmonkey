---
title: Streaming events
description: Subscribe to everything a page does — console, exceptions, requests, responses, failures, navigations, lifecycle events, dialogs, frames and downloads — over Server-Sent Events.
sidebar:
  order: 11
keywords: [server-sent events, sse, event stream, console, network events, real time]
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

## Polling instead of streaming

The same data is available by polling:

```sh
curl -s "$P/console?after=120&type=error&limit=50"
curl -s "$P/network/requests?after=118"
curl -s "$P/dialogs"
curl -s "$P/downloads"
```

Both buffers are bounded (`sessions.maxConsoleEntries`, `sessions.maxNetworkEntries`); the oldest entries are dropped first.
