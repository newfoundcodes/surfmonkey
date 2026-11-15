---
title: API overview
description: How the Surfmonkey HTTP API is organised — base URL, one-shot versus session endpoints, the 22 groups of operations and where to find the generated reference for each.
sidebar:
  order: 1
keywords: [api overview, endpoints, rest, base url, versioning]
---

The API is served from one base URL — `http://127.0.0.1:9876` by default — and consists of 212 operations on 178 paths. Everything except a few infrastructure routes lives under `/api/v1`.

## Shape of the API

```mermaid
flowchart TB
    subgraph infra["Infrastructure (no auth)"]
        H["/health · /readyz · /livez · /version"]
        D["/openapi.json · /openapi.yaml · /docs"]
        M["/metrics"]
    end
    subgraph oneshot["One-shot operations  /api/v1/*"]
        C["Capture: screenshot, pdf, mhtml, record"]
        X["Extract: content, text, metadata, links, …, extract, evaluate, fetch, render"]
        A["Analyze: performance, accessibility, har, console, compare"]
        U["Automate: automate, batch"]
    end
    subgraph stateful["Stateful  /api/v1/sessions"]
        S["Sessions"] --> P["Pages"] --> PE["Navigation · Capture · DOM · Input · Emulation · Network · Storage · Console · Downloads · Scripting · Events · Diagnostics"]
    end
    subgraph async["Background  /api/v1/jobs"]
        J["Jobs → run any one-shot operation later"]
    end
    subgraph meta["Discovery and administration"]
        R["/api/v1/reference/* · /capabilities · /limits · /routes · /system/*"]
        AD["/api/v1/admin/* (admin key)"]
    end
```

**One-shot operations** take a `url` (or `html`), open an isolated browser context, do their job and dispose everything. They share a common request shape: navigation fields, emulation fields, optional `actions`, then operation-specific options.

**Sessions** keep a browser context and its pages alive between requests. Every one-shot capability exists per page, plus input, waits, history, interception, storage, events and raw protocol access.

**Jobs** run one-shot operations asynchronously; **batch** runs several in one request.

## Groups

| Group | Base paths | Reference |
| --- | --- | --- |
| System | `/`, `/health`, `/readyz`, `/livez`, `/version`, `/metrics`, `/openapi.*`, `/docs`, `/api/v1/system/*`, `/api/v1/capabilities`, `/api/v1/limits`, `/api/v1/routes` | [System](/api/endpoints/system/) |
| Capture | `/api/v1/screenshot`, `/pdf`, `/mhtml`, `/record` | [Capture](/api/endpoints/capture/) |
| Extract | `/api/v1/content`, `/text`, `/evaluate`, `/extract`, `/query`, `/links`, `/images`, `/metadata`, `/tables`, `/forms`, `/structured-data`, `/seo`, `/headings`, `/find`, `/info`, `/fetch`, `/cookies`, `/render` | [Extract](/api/endpoints/extract/) |
| Analyze | `/api/v1/performance`, `/accessibility`, `/har`, `/console`, `/compare` | [Analyze](/api/endpoints/analyze/) |
| Automate | `/api/v1/automate`, `/batch` | [Automate](/api/endpoints/automate/) |
| Sessions | `/api/v1/sessions`, `/sessions/{id}`, `…/touch`, `…/cookies`, `…/cdp` | [Sessions](/api/endpoints/sessions/) |
| Pages | `/api/v1/sessions/{id}/pages`, `…/pages/{pageId}`, `…/bring-to-front` | [Pages](/api/endpoints/pages/) |
| Navigation | `…/navigate`, `/reload`, `/back`, `/forward`, `/history`, `/stop`, `/wait`, `/wait-for-navigation`, `/url`, `/title`, `/info`, `/frames` | [Navigation](/api/endpoints/navigation/) |
| Page Capture | `…/screenshot`, `/pdf`, `/mhtml`, `/content`, `/text` | [Page Capture](/api/endpoints/page-capture/) |
| DOM | `…/dom/*` | [DOM](/api/endpoints/dom/) |
| Input | `…/click`, `/type`, `/fill`, `/press`, … `/actions` | [Input](/api/endpoints/input/) |
| Emulation | `…/emulation`, `/viewport`, `/device`, … `/blocked-urls` | [Emulation](/api/endpoints/emulation/) |
| Network | `…/network/*` | [Network](/api/endpoints/network/) |
| Cookies & Storage | `…/cookies`, `…/storage/*` | [Cookies & Storage](/api/endpoints/cookies-and-storage/) |
| Console & Dialogs | `…/console`, `…/dialogs`, `…/dialogs/policy` | [Console & Dialogs](/api/endpoints/console-and-dialogs/) |
| Downloads | `…/downloads/*` | [Downloads](/api/endpoints/downloads/) |
| Scripting | `…/evaluate`, `…/scripts/*`, `…/cdp` | [Scripting](/api/endpoints/scripting/) |
| Events | `…/events` | [Events](/api/endpoints/events/) |
| Diagnostics | `…/performance`, `…/accessibility`, `…/tracing/*`, `…/recording/*` | [Diagnostics](/api/endpoints/diagnostics/) |
| Jobs | `/api/v1/jobs`, `/jobs/{id}`, `/jobs/{id}/result`, `/jobs/types`, `/jobs/stats` | [Jobs](/api/endpoints/jobs/) |
| Reference | `/api/v1/reference/*` | [Reference](/api/endpoints/reference/) |
| Admin | `/api/v1/admin/*` | [Admin](/api/endpoints/admin/) |

## Discovering the API at runtime

| Endpoint | Returns |
| --- | --- |
| `GET /` | Service descriptor with links to documentation, health and the OpenAPI document |
| `GET /openapi.json`, `GET /openapi.yaml` | The OpenAPI 3.1 document describing this exact build |
| `GET /docs` | Interactive reference (Scalar) |
| `GET /api/v1/routes` | Every registered route with method, path, operation id and tags |
| `GET /api/v1/capabilities` | What is enabled (jobs, evaluate, raw CDP, admin, metrics, file/data URLs, private networks) and supported values (image formats, wait strategies, step types, job types) |
| `GET /api/v1/limits` | Effective limits: timeouts, sizes, sessions, slots, rate limits |
| `GET /api/v1/reference/*` | Catalogues: devices, network presets, keys, resource types, error reasons, paper formats, wait strategies, actions, denied CDP methods, error codes, permissions |

## Versioning

The path prefix `/api/v1` changes only for incompatible redesigns. Within v1, fields are added but not removed or repurposed; removed features go through a deprecation period during which the OpenAPI document marks operations as `deprecated`. The `info.version` of the OpenAPI document equals the server version (`GET /version`). The [changelog](/project/changelog/) records every change that affects clients.

## Conventions in brief

- JSON request bodies with strict validation — unknown fields are rejected.
- GET variants of the common one-shot endpoints accept the same fields as query parameters with dots for nested objects.
- Binary responses by default for captures; `encoding=base64` or `encoding=json` for text.
- Durations in milliseconds; sizes in bytes; timestamps in RFC 3339.
- Errors are RFC 9457 problem documents with a stable `code`.
- Every response carries `X-Request-ID` and `X-Surfmonkey-Duration`.

The [conventions](/api/conventions/), [versioning](/api/versioning/), [authentication](/api/authentication/) and [errors](/api/errors/) pages go into detail.
