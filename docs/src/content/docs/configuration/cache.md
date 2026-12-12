---
title: Render cache
description: Keeping the answer to a one-shot request for a few minutes, what makes two requests the same, which requests are never kept, what a hit looks like, how clients ask for a fresh answer, how the cache is bounded, purged and observed, and when to leave it off.
sidebar:
  order: 8
keywords: [cache, render cache, cache.enabled, ttl, Cache-Control, no-store, max-age, Surfmonkey-Cache, Age, stale, purge, hit ratio, single flight, screenshot cache, read heavy]
---

```yaml
cache:
  enabled: false           # off until you turn it on
  ttl: 5m                  # how long an answer is given out; a hit does not extend it
  maxEntries: 1000         # answers held at most
  maxBytes: 134217728      # 128 MiB of memory for all of them
  maxEntryBytes: 8388608   # 8 MiB: a larger answer is sent, and not kept
  operations:              # the default is all of these
    [accessibility, content, extract, find, forms, headings, images, info, links, metadata, mhtml, pdf, query, screenshot, seo, structured-data, tables, text]
```

The render cache keeps the answer to a one-shot request (the [API overview](/api/overview/) lists them) in memory and gives it to the next request that is the same, so a page that is asked for again and again is opened once for every `ttl` and not once for every request. It is meant for read-heavy use that tolerates a page that is a few minutes old: the thumbnail that every visitor of a dashboard loads, the link preview of a page that many users paste, the text of a documentation page that many jobs fetch.

It is **off by default**, because what it hands out is the page as it was when it was rendered, and because a hit is only right when the request is one whose answer does not depend on anything but the request. The rest of this page says which requests those are, so that you can decide whether yours are.

The settings reload live (see [Changing it while the server runs](#changing-it-while-the-server-runs)).

## What is kept

**Operations.** Only the operations in `cache.operations`, which can be any of the ones that open a page and report what it shows: the screenshot, the PDF and the MHTML archive, and the extraction and analysis endpoints (`content`, `text`, `extract`, `query`, `find`, `links`, `images`, `metadata`, `tables`, `forms`, `headings`, `seo`, `structured-data`, `info` and `accessibility`). A name is the path after `/api/v1/`, and the `GET` form of an operation is the same operation.

The rest cannot be listed: `evaluate` and `automate` run your code or your steps, `fetch`, `compare`, `render` and `record` report what happened during one load (the timings, the console, the requests), which is what a cache would hide, the cookie, console, HAR and performance reads describe a session, the PDF tools work on files you send, and anything that names a session or a page is state that a stored answer does not capture. Batches and jobs open their pages on their own: they neither read nor fill the cache.

**Requests.** A request is kept only when its answer is the same whenever it is asked for. It has to name a `url` or send `html`, and it must not:

- name a `sessionId` or a `pageId`,
- run `actions` (a click can submit a form),
- send a `method` other than `GET` or a `body` to the page,
- keep its page open with `keepPage`.

Such a request is rendered every time, and the response says `Surfmonkey-Cache: bypass`.

**Answers.** Only a clean answer is kept: a `200` for a page that loaded and that the site did not answer with `400` or above. A request that failed, a page that could not be reached (also when `failOnNetworkError: false` made the browser's error page the answer), a `404` or a `503` from the site: the next request opens the page again, so that a site that comes back is seen at once and not after `ttl`. An answer larger than `maxEntryBytes` is sent whole, as it is made, and not kept.

## What makes two requests the same

Two requests share an answer when all of this is the same:

- the operation and the method (`GET /text` and `POST /text` are two requests),
- the query parameters in any order, except `api_key` and `token`, which only let a request in,
- the JSON body: the order of the keys and the white space do not matter, a list is the same list only in the same order, and numbers are compared as they were written (`4` and `4.0` are not the same),
- the `Accept` header, which can change the format of the answer,
- the tenant, because [a tenant's defaults](/guides/tenants-and-quotas/) fill in what a request leaves out,
- the host restrictions of the key and the tenant (`allowedHosts`), as a set.

Who the caller is does not matter beyond that. Two keys without restrictions get the same answer to the same request; a key that may open only `example.com` and one that may open anything do not share one, because what the browser was allowed to load while it rendered is in the answer. Callers that are not tenants share the cache, which is only a gain when what you want is the same page for everybody; if your callers must not see what others asked for, give them tenants or leave the cache off.

The page itself decides nothing here. Its `Cache-Control`, `ETag` and `Expires` headers are not consulted: this is not an HTTP cache in front of the site, it is a copy of what the server made.

## What a hit looks like

A hit answers with the stored body and the headers that describe it (`Content-Type`, `Content-Disposition`, and the `X-Surfmonkey-*` headers of a screenshot or a PDF such as `X-Surfmonkey-Final-URL`), and says what it is:

```http
HTTP/1.1 200 OK
Surfmonkey-Cache: hit
Age: 41
Content-Type: image/png
Content-Length: 48211
X-Surfmonkey-Final-URL: https://example.com/
```

| Header | Meaning |
| --- | --- |
| `Surfmonkey-Cache` | `hit`: from a stored answer, the page was not opened. `miss`: rendered, and kept for the next request. `refresh`: rendered because the client asked for a fresh answer, and kept. `bypass`: rendered, and not kept, because the request is not one that can be kept or asked not to be. An error carries none, and neither does anything while the cache is off or for an operation that is not listed. |
| `Age` | On a hit, how many seconds ago the answer was rendered. |

The headers that describe the request being answered are the request's own: `X-Request-Id`, `X-Surfmonkey-Duration`, `Server-Timing` and the `RateLimit` figures. A JSON answer is sent again byte for byte, so its `meta` block (`durationMs`, the navigation timings) is the one of the render that made it; `Age` says when that was. Whether the response is compressed is decided by the client that gets it.

A hit is a request like any other as far as the server is concerned:

- It counts against the rate limit and the quota of the key and the tenant. A hit is cheaper than a render, and it is still a request.
- It is held to the URL policy before it is answered. A host that you deny after the answer was kept is refused, not served.
- It is in the audit log with the URL it was for, and the event says `"cache": "hit"` in its fields.
- It does not wait for a browser slot, because it does not need one.

## What clients can ask for

A client steers the cache with the standard `Cache-Control` request header:

| Request | Effect |
| --- | --- |
| `Cache-Control: no-store` | Neither look for a stored answer nor keep this one. The response says `bypass`. |
| `Cache-Control: no-cache` or `max-age=0` | Do not use a stored answer. Render, and keep the new answer in place of the old one (`refresh`). |
| `Cache-Control: max-age=N` | Use a stored answer only if it is at most `N` seconds old; otherwise render and keep it (`miss`). It can only ask for less than `ttl`. |

Other directives, and a `max-age` that is not a number, are ignored.

## One render for many requests

Requests for the same answer that arrive while it is being rendered wait for it and are answered from it. Six clients that ask for the same slow page at the same moment open it once, and one of them is told `miss` and the other five `hit`. If the render fails, one of the waiting requests renders next, and a request that keeps finding the render of another in progress renders for itself after three waits. A client that gives up while it waits leaves the others alone.

## Bounds

The cache is memory of one server process. Nothing is written to disk, nothing is shared between replicas, and a restart empties it.

- `ttl` counts from the time the answer was rendered. A hit does not extend it, so no page is older than `ttl`, however popular it is.
- `maxEntries` and `maxBytes` bound what is held. Past either, the answers that were used longest ago are dropped. Memory counts the body, the headers, the key and a fixed cost for each entry.
- `maxEntryBytes` is the largest answer that is kept. It is never more than `maxBytes`. Larger answers are streamed as before and are not copied.
- Answers that expired are removed at least every 30 seconds, whether anyone asks for them or not.

## Changing it while the server runs

`cache.*` reloads without a restart (`SIGHUP`, `surfmonkey reload`, `POST /api/v1/admin/reload`; see [Reloading the configuration](/operations/reload/)).

- Switching the cache off drops everything it holds. Taking an operation off `cache.operations` drops that operation's answers.
- A new `ttl`, `maxEntries`, `maxBytes` or `maxEntryBytes` applies to what is held at once.
- A reload that changes the URL policy, or a limit that decides what a request may do (viewport sizes, timeouts, the size of HTML and bodies, and so on), drops every answer, because they were made under rules that no longer hold. The thresholds of the resource guards are not such a limit.

## Looking at it and emptying it

```sh
# What it holds and what became of requests; it never lists the pages that were asked for
curl -H "X-API-Key: $ADMIN" http://localhost:9876/api/v1/admin/cache

# Drop everything, or only an operation, or only the pages of a host
curl -X DELETE -H "X-API-Key: $ADMIN" http://localhost:9876/api/v1/admin/cache
curl -X DELETE -H "X-API-Key: $ADMIN" "http://localhost:9876/api/v1/admin/cache?operation=screenshot"
curl -X DELETE -H "X-API-Key: $ADMIN" "http://localhost:9876/api/v1/admin/cache?host=example.com"
```

The host is the host of the page that was asked for, without its port. An answer to HTML that a request sent has no host, and goes with a purge of everything or of its operation. A purge does not touch requests that are being rendered at that moment: what they make is kept when they finish.

[Observability](/operations/observability/) lists the metrics, `surfmonkey_cache_requests_total{operation,result}`, `surfmonkey_cache_entries`, `surfmonkey_cache_bytes` and `surfmonkey_cache_evictions_total{reason}`, and the Grafana dashboard has three panels for them. The share of requests that were answered from the cache is `hit / (hit + miss + refresh)`.

## Deciding whether to turn it on

Turn it on when many requests ask for the same few pages and none of them needs the page as it is this second. Leave it off when:

- a page shows something different to each request and the difference is not in the request (the site decides by the client's address, or by something it keeps on its side),
- your callers must not be able to see what other callers asked for, and they are not [tenants](/guides/tenants-and-quotas/),
- what you want to know is what happened while the page loaded: timings, requests, the console. Those are in the answer of the render that made it.

Start with a short `ttl`, watch the share of hits, and make it longer only when the pages allow it. A client that needs a fresh answer for one request can always ask with `Cache-Control: no-cache`.

## See also

- [Performance tuning](/operations/performance-tuning/) for the other ways to make repeated work cheaper: the warm page pool, resource blocking and connection reuse.
- [Resilience](/concepts/resilience/) for what the server keeps across restarts, which does not include this.
- [Are results cached?](/operations/faq/#are-results-cached)
