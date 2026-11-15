---
title: Sessions
description: Caps on sessions and pages, idle TTLs, the reaper interval, per-page console, network and WebSocket buffers and Server-Sent Events subscriber limits.
sidebar:
  order: 4
keywords: [sessions config, ttl, reaper, buffers, event subscribers]
---

```yaml
sessions:
  max: 32
  defaultTtl: 10m
  maxTtl: 2h
  maxPagesPerSession: 16
  reapInterval: 30s
  maxConsoleEntries: 500
  maxNetworkEntries: 1000
  maxDialogEntries: 100
  maxEventSubscribers: 8
  eventBufferSize: 256
  maxWebSocketFrames: 1000
  maxWebSocketPayloadBytes: 65536
```

## Capacity

`max` counts every live session, including the ephemeral ones created for one-shot requests. It must therefore be at least as large as the number of concurrent browser operations you expect (`security.maxConcurrentRequests` plus the explicit sessions your clients keep open). Exceeding it returns `429 limit_exceeded`.

`maxPagesPerSession` bounds tabs per session. Each page costs memory in Chromium and a goroutine or two in Surfmonkey; 16 is generous for most flows.

## Lifetime

`defaultTtl` is the idle time after which a session is closed when the client did not pass `ttl`; `maxTtl` caps what clients may ask for. Both are about **idle** time — every request to the session resets the clock. The reaper runs every `reapInterval`; a session can therefore outlive its TTL by up to one interval.

Short TTLs protect against leaked sessions from crashed clients; long TTLs suit interactive tools. The admin endpoints (`GET /api/v1/admin/sessions`, `POST /api/v1/admin/sessions/reap`, `DELETE /api/v1/admin/sessions`) help when something leaks anyway.

## Buffers

Console, network and dialog records are kept per page in ring buffers of `maxConsoleEntries`, `maxNetworkEntries` and `maxDialogEntries`. Larger buffers mean more memory per page (a network entry with headers is roughly 1–3 KB) but longer history for `after=` polling and HAR exports. Pages created with `recordNetwork: false` / `recordConsole: false` skip the buffers entirely, which is a good idea for sessions that only navigate and capture.

WebSocket frames are buffered per connection: `maxWebSocketFrames` frames, each cut to `maxWebSocketPayloadBytes` (`truncated: true` marks cut payloads, `droppedFrames` counts evicted ones). A chatty socket can fill a page's memory quickly — size the two together, 1000 × 64 KiB is 64 MiB worst case per connection — and lower them on pages that keep many sockets open.

## Event streams

`maxEventSubscribers` limits concurrent SSE connections per page; `eventBufferSize` is the per-subscriber queue. A subscriber that falls behind by more than the buffer loses events (they remain in the ring buffers). Raise the buffer for bursty pages, keep the subscriber count small — every subscriber receives every event.

## Reference

| Key | Default |
| --- | --- |
| `sessions.max` | `32` |
| `sessions.defaultTtl` | `10m` |
| `sessions.maxTtl` | `2h` |
| `sessions.maxPagesPerSession` | `16` |
| `sessions.reapInterval` | `30s` |
| `sessions.maxConsoleEntries` | `500` |
| `sessions.maxNetworkEntries` | `1000` |
| `sessions.maxDialogEntries` | `100` |
| `sessions.maxEventSubscribers` | `8` |
| `sessions.eventBufferSize` | `256` |
| `sessions.maxWebSocketFrames` | `1000` |
| `sessions.maxWebSocketPayloadBytes` | `65536` |
