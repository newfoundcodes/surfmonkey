---
title: Versioning and deprecation
description: How the API version is expressed, what may change inside a major version, how deprecations are announced with Deprecation, Sunset and Link headers, and how a future /api/v2 would coexist with v1.
sidebar:
  order: 3
keywords: [versioning, deprecation, sunset, api version, compatibility, breaking changes]
---

The API has one major version, served under `/api/v1`. The version is part of the path so that a second major version can be served by the same binary, and it is echoed on every response so that clients can assert the contract they were written against:

```http
HTTP/1.1 200 OK
Surfmonkey-API-Version: 1
X-Request-ID: 7f3a…
```

`GET /api/v1/capabilities` returns the same number as `apiVersion`, together with the [feature flags](/api/conventions/#feature-detection) that tell a client which optional parts of the surface are enabled on a particular deployment.

## What can change within v1

Minor and patch releases of Surfmonkey keep every documented request working. Within a major version the following are **additive** and happen without a version bump:

- New endpoints, new optional request fields, new query parameters and new automation step types.
- New fields in responses, new event types on the SSE and WebSocket streams, new enum values in responses (a new `state` of a WebSocket entry, a new job status). Clients must ignore unknown fields and treat unknown enum values as "other".
- New response headers, new error codes (`code` values) and new problem types. The HTTP status of an existing error stays the same.
- Relaxed validation (accepting a value that was previously rejected) and tighter defaults announced in the changelog.

The following are **breaking** and only happen in a new major version, after a deprecation period:

- Removing or renaming an endpoint, a request field, a query parameter, a response field or a step type.
- Changing the type or meaning of a field, the HTTP status of a success response, or the shape of an error.
- Requiring a field that was optional.

Unknown request fields are rejected with `400 invalid_argument`, so a client that sends a field only a newer server knows about fails loudly rather than silently losing it. Check `capabilities` before relying on a feature that was added after your client was written.

## Deprecation signals

When an operation is scheduled for removal it stays functional and gains three things:

1. The OpenAPI document marks it `deprecated: true`, with the replacement named in its description. Generated clients surface this as a compiler or linter warning.
2. Every response of the operation carries RFC 9745 and RFC 8594 headers:

   ```http
   Deprecation: @1763164800
   Sunset: Sat, 15 May 2027 00:00:00 GMT
   Link: <https://newfoundcodes.github.io/surfmonkey/api/versioning/>; rel="deprecation"; type="text/html", <https://newfoundcodes.github.io/surfmonkey/openapi.json#/operations/newOperation>; rel="successor-version"
   ```

   `Deprecation` is the date the deprecation was announced (as `@` followed by Unix seconds), `Sunset` is the earliest date the operation may stop working and the `successor-version` link names the operation to migrate to.
3. The changelog and this page list the deprecation with its replacement.

Nothing is removed before its `Sunset` date, and the sunset of an operation is at least six months after its announcement. Log a warning in your client whenever a `Deprecation` header appears; a 2xx response with a `Sunset` header is the last quiet notice you get.

## Current deprecations

None. No operation of v1 is deprecated at the moment; this list is updated together with the changelog when that changes.

## How v2 would coexist with v1

A second major version is introduced only when enough breaking changes have accumulated to justify it. When it arrives:

- `/api/v2/…` is served by the same binary next to `/api/v1/…`; both versions share sessions, jobs, authentication, limits and the browser pool, so a v1 client and a v2 client can operate on the same session.
- `Surfmonkey-API-Version` reports the version of the path that was called, and `GET /api/v2/capabilities` gains `supportedApiVersions` so a client can discover whether the older path still exists.
- Every v1 operation is marked deprecated and gains `Deprecation`, `Sunset` and `Link` headers pointing at the v2 successor, as described above; the OpenAPI document is published per version (`/openapi.json?version=1`).
- v1 keeps working for at least twelve months after the v2 release, and its removal is a configuration choice (`server.apiVersions`) before it becomes the default, so an operator can keep v1 alive for internal clients past the public sunset.

The version prefix does not cover the operational endpoints (`/health`, `/readyz`, `/metrics`, `/version`, `/openapi.json`, `/asyncapi.json`): those are considered stable and additive-only.

## Versioning of the WebSocket and SSE protocols

The session WebSocket announces its protocol revision in the `hello` frame (`protocol: 1`); new frame kinds and new fields are additive, and a new revision is only introduced for a breaking change to existing frames. The SSE stream is versioned with the HTTP API it belongs to. The [AsyncAPI document](/api/openapi/#asyncapi) describes both.

## Checking the server version

`GET /version` returns the build (`version`, `commit`, `date`, `goVersion`, `os`, `arch`) and `GET /api/v1/system/info` the embedded browser build; those are the right places to pin deployments. `Surfmonkey-API-Version` is about the contract, not the build. The changelog lists, per release, which fields and endpoints were added so that a client's minimum server version can be stated precisely.
