# 0003. Stream events over SSE and keep the WebSocket for interactive control

- **Status:** Accepted
- **Date:** 2026-11-28
- **Topic:** SSE or WebSocket
- **Summary:** What a page does is streamed as Server-Sent Events over plain HTTP; one WebSocket per session carries the REST operations and the same events for clients that act many times a second.

## Context

Two kinds of client wait for a browser to do something. One *watches*: a test runner that wants the console and the failed requests of a page, a script that waits for a download, a dashboard that tails the traffic. It only listens, and it has to survive a dropped connection without losing what happened meanwhile. The other *drives*: a remote-control interface, a recorder that replays input, a runner that sends hundreds of small steps. For it a new HTTP request for every click is a cost that it can measure.

The API is REST first. Every operation is an HTTP request with an entry in the OpenAPI document and a `curl` example, and the reference, the client collections and the playground are generated from that. Whatever streams has to fit next to it.

## Decision

**Events are Server-Sent Events.** `GET /api/v1/sessions/{sessionId}/pages/{pageId}/events` is a `text/event-stream` of what the page does: console, requests and responses, navigations, lifecycle, dialogs, frames, downloads, popups and WebSocket traffic. Each event carries the page-wide sequence number as its `id`, so a client that reconnects with `Last-Event-ID` (or `after`) gets what is still in the ring buffers and then the live events. A comment goes out every 15 seconds so that proxies do not close an idle stream, and `X-Accel-Buffering: no` tells nginx not to buffer it. The live view uses the same transport (`GET …/screencast`, as events or as motion JPEG).

**The WebSocket is a second transport for the same operations, not a second API.** `GET /api/v1/sessions/{sessionId}/ws` upgrades to a socket bound to one session. A client sends command frames addressed by the `operationId` of a REST operation, gets result frames that carry the status the REST call would have returned, and can subscribe to the events of a page (with the payloads of the SSE events) and to the screencast on the same connection. The `hello` frame names a protocol revision, and an AsyncAPI document describes the frames.

Neither is how one thing is done. A render, a scrape or a job is a REST call. [Choosing between REST, SSE and the socket](../src/content/docs/guides/websocket-api.md#choosing-between-rest-sse-and-the-socket) says which to use for what.

## Alternatives

- **A WebSocket for everything that streams.** One mechanism, but a stream could no longer be read with `curl -N` or a browser's `EventSource`, it needs every proxy on the way to pass an upgrade, and the resumption that SSE has in `Last-Event-ID` would have to be invented and documented again.
- **SSE only.** It cannot receive. A client that issues many small commands would send each as an HTTP request and wait for the answer, which is the round trip that the socket removes.
- **Polling the logs.** `GET …/console` and `GET …/network/requests` with `after=<seq>` stay as the plain way, and they are the buffers that the stream replays from. Polling means choosing between latency and request volume.

## Consequences

- A watcher needs nothing but HTTP. `curl -N` shows the stream, and any HTTP client that can read a response as it arrives can follow it. What sits in between must not buffer or cut it: the [reverse proxy](../src/content/docs/deployment/reverse-proxy.md) and ingress pages say how for nginx, Caddy, Traefik, HAProxy and Kubernetes.
- The stream is lossy for a client that falls behind. Every subscriber has a buffer (`sessions.eventBufferSize`), and the publisher drops events for a subscriber whose buffer is full instead of slowing the page; at most `sessions.maxEventSubscribers` subscribe to a page. A client that has to see everything reconnects with `Last-Event-ID`, and it gets what the ring buffers still hold.
- A browser cannot set headers on `EventSource` or on `WebSocket`, and long-lived keys are refused in URLs. These clients use short-lived, scoped `?token=` values that `POST /api/v1/auth/tokens` mints.
- The socket does not bypass the limits. Up to eight commands run at once per socket, results arrive as commands finish (so a client uses the correlation `id` or chains steps into one `runActions`), and an operation that takes a browser slot on REST takes one on the socket.
- There are two ways to reach an operation, but one list of them: the socket takes REST `operationId`s instead of defining commands of its own, and the events of both come from the same type (`browser.Event`). A change to an operation or an event type reaches both, and the protocol of the socket evolves by adding frames and fields under a revision number.
- A streaming operation carries `x-surfmonkey-sse` in the OpenAPI document. The reference marks it with a badge and the playground shows it as a stream that it reads while it arrives, instead of a body that it waits for.

## Links

- [Streaming events](../src/content/docs/guides/events.md) and the [WebSocket API](../src/content/docs/guides/websocket-api.md)
- [SSE fan-out](../src/content/docs/concepts/sessions-and-pages.md#sse-fan-out): the subscribers, the buffers and what is dropped.
- [Versioning](../src/content/docs/api/versioning.md#versioning-of-the-websocket-and-sse-protocols) of the two protocols.
- [`internal/api/handlers_events.go`](../../internal/api/handlers_events.go) and [`internal/api/ws.go`](../../internal/api/ws.go)
