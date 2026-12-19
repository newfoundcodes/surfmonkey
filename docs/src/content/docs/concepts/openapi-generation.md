---
title: OpenAPI generation
description: How the OpenAPI 3.1 document is derived from Go types and route registrations at start-up — struct tags, schema naming, standard responses, security and vendor extensions.
sidebar:
  order: 12
keywords: [openapi, code generation, reflection, struct tags, schema, internals]
---

The API has 268 operations and 354 schemas. Keeping a hand-written description in sync with that would fail within a week; instead the document is a by-product of registering routes.

## Registration

Every route is registered through the router with an `openapi.Op`:

```go
r.Handle("POST", "/api/v1/screenshot", s.handleScreenshot, openapi.Op{
    ID: "screenshot", Summary: "Screenshot a URL or HTML",
    Description: "Opens the page in a fresh isolated context, …",
    Tags: []string{"Capture"},
    Request: ScreenshotRequest{}, RequestExample: map[string]any{…},
    Responses: []openapi.Resp{{Status: 200, Description: "The image.",
        Binary: true, BinaryTypes: []string{"image/png", "image/jpeg", "image/webp"},
        Body: CaptureEnvelope{}, Headers: captureHeaders}},
    Heavy: true,
    CodeSamples: []openapi.CodeSample{{Lang: "shell", Label: "curl", Source: "curl -X POST …"}},
})
```

The router wraps the handler with the auth/rate-limit/slot logic described in [Request lifecycle](/concepts/request-lifecycle/) and hands the `Op` to the builder. Go's `net/http` patterns (`GET /path/{param}`) double as OpenAPI paths; `/{$}` registers the exact root.

## Schema generation

`openapi.Generator` walks request and response types with reflection:

| Struct tag | Effect |
| --- | --- |
| `json:"name,omitempty"` | Property name. Scalar fields without `omitempty` are listed as `required`; pointers, slices, maps and interfaces are optional |
| `required:"true"` / `required:"false"` | Overrides the rule above |
| `doc:"…"` | `description` |
| `example:"…"` | `example`, parsed according to the field type |
| `enum:"a,b,c"` | `enum` for strings and string slices |
| `min:"0" max:"100"` | `minimum` / `maximum` |
| `default:"…"` | `default` |
| `format:"date-time"`, `pattern:"…"` | `format`, `pattern` |
| `deprecated:"true"` | `deprecated` |

Types map as expected (`int64` → `integer/int64`, `float64` → `number/double`, `bool`, `string`, slices → arrays, maps → objects with `additionalProperties`, `json.RawMessage`/`any` → free-form). Named structs become `components.schemas/<TypeName>` and are referenced; anonymous structs are inlined. When a referencing field carries its own `doc`, the reference is wrapped in `allOf` so JSON Schema keeps the description. Special types: `browser.Millis` → integer milliseconds, `config.Duration` → string, `time.Time` → `date-time`.

Field order follows declaration order thanks to an ordered map implementation; the document is deterministic across runs, which makes `make openapi-check` meaningful.

## Builder

The builder assembles the document:

- `info` from the `docs.*` configuration and the build version; `servers[0]` from `server.publicUrl` or the bound address.
- Tags with descriptions in the order they are first used, matching the sidebar of this documentation.
- Standard error responses (`400`, `401`, `403`, `404`, `409`, `413`, `415`, `422`, `429`, `500`, `501`, `502`, `503`, `504`) as `components.responses`, attached to operations according to their flags (admin routes get `403`, slot users get `503`/`504`, …).
- Security schemes `apiKey`, `bearer`, `adminKey`; `NoAuth` operations get `security: [{}]`, `Admin` ones `[{adminKey: []}]`.
- Standard response headers (`X-Request-ID`, `X-Surfmonkey-Duration`) on every success response, plus capture headers where declared.
- Binary responses as multiple media types including `text/plain` (base64) and `application/json` (envelope).
- Request examples, `x-codeSamples`, `x-surfmonkey-browser-slot`, `x-surfmonkey-sse`, `deprecated`.
- Document-level `x-surfmonkey-actions` (the step catalogue) and `x-surfmonkey-error-codes`.

Automation steps register their parameter types after the routes. A step that takes what its request takes shares the Go type with it (declared once in `internal/api/params.go`), and the schema of a step is named after the step, `Step<Type>Params`, whenever the Go type's name is empty or ends in `Params`, which is why those types are named that way: sharing a type does not change the name the document gives it. Other steps reuse an option object such as `ClickOptions`. The `Step.type` enum is filled from the catalogue.

## Rendering

`Spec.JSON()` produces indented JSON; `Spec.YAML()` converts the same tree to YAML with block style and preserved ordering. Both are rendered once at start-up and served from memory. The CLI (`surfmonkey openapi`) builds an offline server (no browser) to produce the document.

## Guarantees and checks

- Unit tests check that every registered route has an operation id, summary, tags and responses, that the step catalogue matches the step definitions, that the document declares OpenAPI 3.1.0 with the expected paths, and that the YAML rendering works.
- CI lints the document with Redocly and `openapi-spec-validator`, and fails when `docs/public/openapi.json` is stale.
- The documentation site's endpoint reference and the actions/error catalogues are generated from the committed document at build time, so docs, server and spec cannot disagree.

## Extending

Adding an endpoint is: add types with tags → implement → register with an `Op` → run `make openapi` → the reference pages regenerate. The [contributing guide](/project/contributing/) walks through it.
