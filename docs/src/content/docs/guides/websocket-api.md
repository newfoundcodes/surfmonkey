---
title: WebSocket API
description: Drive a session over one bidirectional WebSocket — every REST operation as a command frame, page events and live frames pushed on the same connection — for interactive clients that cannot afford an HTTP round trip per action.
sidebar:
  order: 13
keywords: [websocket, real time, interactive, remote control, commands, live view, asyncapi]
---

`GET /api/v1/sessions/{sessionId}/ws` upgrades to a WebSocket bound to one session. Over it a client sends **command frames** — any REST operation of the session or its pages, addressed by operationId — and receives **result frames**, plus **event frames** and **screencast frames** for the pages it subscribes to. One connection replaces a stream of HTTP requests and a separate SSE stream, which matters for interactive uses: a remote-control UI, a recorder that replays user input, a test runner that issues hundreds of small steps.

```js
const ws = new WebSocket(`ws://localhost:9876/api/v1/sessions/${sid}/ws?api_key=${key}`);
ws.onmessage = ({ data }) => {
  const msg = JSON.parse(data);
  if (msg.kind === 'hello') console.log('bound to', msg.hello.session.id, msg.hello.operations.length, 'operations');
  if (msg.kind === 'result') console.log(msg.id, msg.op, msg.status, msg.result ?? msg.error);
  if (msg.kind === 'event') console.log('event', msg.event.type, msg.event.data);
};
ws.onopen = () => {
  ws.send(JSON.stringify({ id: '1', op: 'navigate', pageId: pid, params: { url: 'https://example.com', waitUntil: 'networkidle' } }));
  ws.send(JSON.stringify({ id: '2', op: 'click', pageId: pid, params: { selector: 'text=More information' } }));
  ws.send(JSON.stringify({ id: '3', op: 'getText', pageId: pid, params: { selector: 'h1' } }));
  ws.send(JSON.stringify({ op: 'subscribe', pageId: pid, types: ['console', 'navigation', 'requestFailed'] }));
};
```

Browsers cannot set headers on a `WebSocket`, so when authentication is on either enable `security.allowQueryKey` and pass `api_key`, or connect from a backend that sends `X-API-Key` during the handshake. Origins are checked against `server.cors.origins` when CORS is configured.

## Frames

The server speaks JSON text frames. The first frame is always `hello`:

```json
{ "kind": "hello", "hello": { "session": { "id": "s_…", "name": "checkout", "pages": 1 }, "operations": ["click", "navigate", "…"], "protocol": 1 } }
```

### Commands

```json
{ "id": "42", "op": "fill", "pageId": "p_…", "params": { "selector": "label=Email", "value": "ada@example.com" } }
```

| Field | Meaning |
| --- | --- |
| `id` | Optional correlation id, echoed in the result. Results can arrive out of order (see concurrency below), so use one. |
| `op` | A REST `operationId` from the OpenAPI document (`click`, `navigate`, `pageScreenshot`, `getConsole`, `setViewport`, `addInterceptRules`, …) or one of the channel operations below. The `hello` frame lists everything the socket accepts. |
| `pageId` | The page the operation targets; fills `{pageId}` in the route. Session-level operations (`getSessionCookies`, `updateSession`, `createPage`) do not need it. |
| `params` | The request body of the operation. For `GET` routes the members become query parameters; path parameters other than the session and page (`requestId`, `guid`, `area`, `key`, `ruleId`, `scriptId`, `cacheName`) are taken from `params` too. |
| `types` | Event types for `subscribe`; all when empty. |

Commands run in-process through the same handlers as the HTTP routes, so validation, limits, browser slots and error codes are identical. The session's idle timer is touched on every frame.

### Results

```json
{ "kind": "result", "id": "42", "op": "fill", "status": 200, "ok": true, "result": { "selector": "label=Email", "value": "ada@example.com" }, "durationMs": 61 }
{ "kind": "result", "id": "43", "op": "click", "status": 404, "ok": false, "error": { "code": "element_not_found", "detail": "no element matches text=Checkout", "status": 404 }, "durationMs": 5012 }
```

`status` is the HTTP status the REST call would have produced and `error` the same problem document the REST API returns. Binary results (`pageScreenshot`, `pagePdf`, `pageMhtml`, `getDownloadFile`) come back as `{ "data": "<base64>", "contentType": "image/png" }` inside `result`.

### Channel operations

| `op` | Effect |
| --- | --- |
| `ping` | Replies with a `{ "kind": "pong" }` frame and a result. Use it as an application-level keep-alive through proxies. |
| `subscribe` | Streams the events of `pageId` as `{ "kind": "event", "pageId", "event": { … } }` frames, filtered by `types`. The payloads are those of the [SSE stream](/guides/events/#event-types). Subscribing again replaces the filter. |
| `unsubscribe` | Stops the event stream of `pageId`. |
| `screencast.start` | Streams live frames of `pageId` as `{ "kind": "frame", "pageId", "frame": { "seq", "data", "format", "width", "height", … } }`; `params` takes the [screencast options](/guides/events/#live-view-screencast) (`format`, `quality`, `maxWidth`, `maxHeight`, `everyNthFrame`). |
| `screencast.stop` | Ends the frame stream of `pageId`. |

Subscriptions and screencasts end with the socket; a page that closes ends its own streams.

## Concurrency and ordering

Up to eight commands run concurrently per socket; the ninth waits for a slot. Results are sent as commands finish, so a `getText` sent after a slow `navigate` can answer first. Serialise in the client when order matters (send the next command when the previous result arrives), or chain dependent steps into one `runActions` command, which executes its steps in order inside a single slot:

```json
{ "id": "7", "op": "runActions", "pageId": "p_…", "params": { "steps": [
  { "type": "click", "selector": "text=Sign in" },
  { "type": "fill", "selector": "#email", "value": "ada@example.com" },
  { "type": "press", "key": "Enter" },
  { "type": "waitForNavigation", "waitUntil": "networkidle" }
] } }
```

Operations marked as browser-slot operations in the OpenAPI document (`x-surfmonkey-browser-slot`) still take a slot from `security.maxConcurrentRequests`; the socket does not bypass the limiter, it only removes HTTP overhead.

## Lifecycle

- The socket closes with status `1001` (going away) and reason `session closed` when the session expires or is deleted. Touch the session (any command does) to keep it alive, or raise its `ttl`.
- Frames larger than `server.maxBodyBytes` are rejected and close the connection.
- A malformed command frame yields a `result` with `status: 400` and no `id`; the socket stays open.
- Per-message compression (`permessage-deflate`) is negotiated when the client offers it; screencast frames are already JPEG and gain little, event and result frames gain a lot.

## Choosing between REST, SSE and the socket

| Need | Use |
| --- | --- |
| One render, one scrape, a job | REST one-shot endpoints or [jobs](/guides/jobs/) |
| A scripted multi-step flow | REST `actions`/`runActions` or [`/automate`](/guides/automation/) |
| Tail events of a page from a server | [SSE](/guides/events/) with `Last-Event-ID` resumption |
| Human-in-the-loop control, a live viewer, many small steps with low latency | The session WebSocket |

[0003](/concepts/decisions/0003-sse-and-websocket/) records why the events are SSE and the socket is a second transport of the same operations.

The frames are described formally in the [AsyncAPI document](/api/openapi/#asyncapi) at `/asyncapi.json`, including the JSON Schemas of command, result and event frames.
