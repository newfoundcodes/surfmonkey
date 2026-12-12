---
title: The OpenAPI document
description: Where to get the OpenAPI 3.1 description, how it is generated from the Go types, its extensions, and how to use it with code generators, linters and interactive tools.
sidebar:
  order: 5
keywords: [openapi, swagger, json schema, code generation, scalar, redoc, sdk]
---

Surfmonkey describes itself. The server builds an OpenAPI 3.1 document at start-up from the same Go types that bind requests and render responses, so the document can never drift from the implementation.

## Getting it

| Where | What |
| --- | --- |
| `GET http://<host>:9876/openapi.json` | JSON, describing the running build (its version, its `servers` entry, the configured public URL) |
| `GET http://<host>:9876/openapi.yaml` | Same document as YAML |
| `GET http://<host>:9876/docs` | Interactive reference rendered by [Scalar](https://scalar.com) from the document above; try requests directly in the browser |
| [`/openapi.json`](/openapi.json), [`/openapi.yaml`](/openapi.yaml) on this site | The document of the latest commit, used to generate the [endpoint reference](/api/endpoints/system/) |
| `surfmonkey openapi [-o file] [--yaml]` | Write the document from the command line without starting the server |

`docs.openapi: false` disables the `/openapi.*` routes and `docs.enabled: false` the `/docs` UI; `docs.title`, `docs.description`, `docs.contact*`, `docs.license*` and `docs.externalUrl` customise the `info` block, and `server.publicUrl` sets `servers[0].url`.

## Statistics

```sh
curl -s localhost:9876/openapi.json | jq '{paths: (.paths|length), schemas: (.components.schemas|length), tags: (.tags|length), ops: [.paths[] | to_entries[] | select(.key|IN("get","post","put","patch","delete"))] | length}'
```

```json
{ "paths": 199, "schemas": 296, "tags": 22, "ops": 238 }
```

## How it is generated

```mermaid
flowchart LR
    T["Go request/response types<br/>with json, doc, example, enum,<br/>min, max, default, format tags"] --> G["openapi.Generator<br/>(reflection)"]
    R["Route registrations<br/>r.Handle(method, path, handler, openapi.Op{…})"] --> B["openapi.Builder"]
    G --> B
    B --> S["Spec: paths · components · tags ·<br/>security schemes · standard error responses"]
    S --> J["/openapi.json"]
    S --> Y["/openapi.yaml (ordered keys, block style)"]
    S --> D["/docs (Scalar)"]
```

1. Every handler is registered with an `openapi.Op` describing the summary, description, tags, parameters, request type, responses, examples and flags (`NoAuth`, `Admin`, `SSE`, `Heavy`, `Deprecated`).
2. The generator walks request and response types with reflection. Struct tags become schema properties: `json` for the name and optionality, `doc` for descriptions, `example`, `enum`, `min`/`max`, `default`, `format`, `required`. Nested structs become `components.schemas` entries referenced with `$ref`; a documented field that references a schema is wrapped in `allOf` so its own description survives.
3. Shared pieces are added once: the `Problem` schema and a response for every error status, three security schemes (`apiKey` header, `bearer`, `adminKey`), standard response headers and `x-codeSamples` for the common endpoints.
4. Automation steps register their parameter schemas (`Step<Type>Params` or the option object such as `ClickOptions`) and the `Step.type` enum lists every type.
5. The document is serialised with stable key order so diffs stay readable; YAML is produced from the same tree in block style.

Properties keep **declaration order** of the Go struct, which is why request schemas read top-down like the guides: navigation fields, then emulation, then operation options.

## Extensions

| Extension | Where | Meaning |
| --- | --- | --- |
| `x-surfmonkey-browser-slot: true` | Operation | The operation occupies a browser slot (`security.maxConcurrentRequests`) |
| `x-surfmonkey-sse: true` | Operation | The response is a Server-Sent Events stream |
| `x-surfmonkey-idempotent: true` | Operation | The operation honours an `Idempotency-Key` header (the header parameter and the `409`/`422` responses are added to the operation) |
| `x-surfmonkey-cacheable: "<name>"` | Operation | The [render cache](/configuration/cache/) can keep the answer to this operation under that name in `cache.operations` (the `Cache-Control` request header and the `Surfmonkey-Cache` and `Age` response headers are added to the operation) |
| `x-sunset`, `x-surfmonkey-replacement` | Deprecated operation | Sunset date and the operationId of the successor, matching the `Sunset` and `Link` headers described in [Versioning](/api/versioning/) |
| `x-codeSamples` | Operation | Ready to run examples (`curl`), rendered by Scalar and Redoc |
| `x-surfmonkey-actions` | Document root | The automation step catalogue: type, description, parameter schema name, result |
| `x-surfmonkey-error-codes` | Document root | Every error code with status and description |

## AsyncAPI

The push side of the API — the [SSE event stream](/guides/events/), the [session WebSocket](/guides/websocket-api/) and the [screencast](/guides/events/#live-view-screencast) — is described by an AsyncAPI 3.0 document at `GET /asyncapi.json`. It lists the channels, the command and result frames with their JSON Schemas, every event type with its payload schema, and the `api_key` query parameter browsers must use because they cannot set headers on `EventSource` or `WebSocket`. Generate typed frame handlers with the [AsyncAPI generator](https://www.asyncapi.com/tools/generator) or render it with AsyncAPI Studio.

## JSON Schema of automation steps

`GET /api/v1/reference/actions.schema.json` returns a standalone JSON Schema (draft 2020-12) for the array of steps used by `actions`, `POST …/actions` and `/automate`: the common step fields plus, per `type`, the parameter schema of that step (`if`/`then` branches under `allOf`), with the step catalogue repeated under `x-surfmonkey-actions`. Use it to validate scripts before sending them, to get completion in editors (`"$schema"` in a YAML or JSON script) or to generate step builders.

## Using it

### Generating a client

```sh
# TypeScript (openapi-typescript + fetch)
npx openapi-typescript http://localhost:9876/openapi.json -o surfmonkey.d.ts

# Many languages (OpenAPI Generator)
docker run --rm -v "$PWD:/local" openapitools/openapi-generator-cli generate \
  -i /local/openapi.json -g go -o /local/client-go --additional-properties=packageName=surfmonkey

# Python (openapi-python-client)
openapi-python-client generate --url http://localhost:9876/openapi.json
```

Binary endpoints are declared with several media types (`image/png`, `application/pdf`, `text/plain` for base64, `application/json` for the envelope). Generators handle this differently; if yours struggles, request `encoding=json` and treat every response as JSON.

### Linting and validation

```sh
npx @redocly/cli lint http://localhost:9876/openapi.json
pip install openapi-spec-validator && openapi-spec-validator openapi.json
```

The CI pipeline lints every commit's document with Redocly and `openapi-spec-validator`, and fails when the committed copy under `docs/public/` is stale (`make openapi-check`).

### Mock servers and contract tests

Because requests are strictly validated against the same schemas, tools such as Prism or Schemathesis can generate requests from the document and expect `400 invalid_argument` for anything that violates it. Property based testing against a local server is a good way to catch client bugs early.

### Importing into API tools

Postman, Insomnia, Bruno, Hoppscotch and Paw import the JSON directly. Set the collection's base URL to your server and an `X-API-Key` header variable. For Postman, Insomnia and Bruno there are also [ready-made collections](/api/collections/) with an environment, example bodies and the session and page identifiers chained from one request to the next.

## Keeping clients up to date

The `info.version` equals the server version. Regenerate clients after upgrading; additions are backwards compatible, removals are announced in the [changelog](/project/changelog/) and marked `deprecated` first.
