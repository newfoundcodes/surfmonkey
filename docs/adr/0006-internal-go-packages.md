# 0006. Keep every Go package internal and let programs embed Surfmonkey through its HTTP API

- **Status:** Accepted
- **Date:** 2026-12-18
- **Topic:** Go API
- **Summary:** Every Go package of Surfmonkey stays under `internal/`, so the HTTP API, the command line and the configuration are the supported surface; a Go program that wants a browser starts the server and calls it.

## Context

Surfmonkey is a program. The module has one `main` package that people run, `cmd/surfmonkey`, and everything that it is made of is under `internal/`, which the Go toolchain keeps other modules from importing. The roadmap asked whether the browser engine, [`internal/browser`](../../internal/browser/), should become a supported `pkg/` API for Go programs that want to embed Surfmonkey instead of running it.

What the engine is, today:

- A large package. It has 33 files and 13,600 lines of Go without its tests, and its exported surface is 118 types, 215 methods, 16 functions and 20 constants. Only [`internal/api`](../../internal/api/) and `cmd/surfmonkey` import it.
- A package that is made of other internal packages. Its options and results use eleven types of six of them: the browser, limits, sessions and egress settings of [`internal/config`](../../internal/config/) (the model of more than 260 settings, each with its environment variable and flag), the URL policy, the circuit breaker, the shared connection pool, the PDF types and the description of the embedded browser. Exporting the engine exports them, or means designing the engine's options again.
- A package that is not the server. The rate limits, the quotas, the fair queue for browser slots, the resource guards, the drain and the audit log are packages and files of their own that the API puts in front of the engine; what the engine itself has is the pool, the sessions, the URL policy and the breaker.
- A package that moves. The warm pool, the block presets, the streaming of PDFs and the shared connections, all of the performance section of the roadmap, each added or changed types of the engine.

What is promised today is the HTTP API. Within a major version it only grows, and what would break a client waits for a new major version and is announced first ([versioning and deprecation](../src/content/docs/api/versioning.md)). The OpenAPI document describes it, and a client for any language can be generated from that ([generating a client](../src/content/docs/api/openapi.md#generating-a-client)).

## Decision

- **Every Go package stays under `internal/`.** Nothing in the module is meant to be imported: there is no `pkg/`, and a directory outside `internal/` has programs (`package main`), tests, and nothing else that declares anything. A test holds the module to it ([`cmd/surfmonkey/layout_test.go`](../../cmd/surfmonkey/layout_test.go)).
- **The supported surface is what a client can reach without Go.** The HTTP API under `/api/v1`, the command line (`surfmonkey serve` and the one-shot commands), the Model Context Protocol server of `surfmonkey mcp` and the configuration file are the contract, and the compatibility policy is the one of the API. A change to a Go signature, a field of a struct or the layout of a package is not a change of the contract and needs no announcement.
- **A Go program uses Surfmonkey the way any other program does.** It runs the server (the usual binary carries its browser) beside it or as a child process and calls it, with the calls of [a Go client](../src/content/docs/api/clients.md#go) or a client generated from the OpenAPI document. What needs a handle on a page is there as the session WebSocket ([0003](0003-sse-and-websocket.md)) and as [raw DevTools commands](../src/content/docs/guides/raw-cdp.md).

## Alternatives

- **Promote `internal/browser` to `pkg/browser`.** It would give embedders the engine as it is. It would also turn 118 types and 215 methods into a promise that the next release has to keep or break with a new major version of the Go module, next to the major version of the API that already exists, and it would drag the configuration model and five more packages along, or force the options of the engine to be designed again before anyone has said what they need.
- **A narrow facade in `pkg/`**, such as a few functions that capture a URL as an image, a PDF or text. A small surface can be kept, so this is the alternative that is nearest. It is not the decision because nobody has asked for a shape yet, and any shape would have to choose which of the protections that the server puts in front of the engine (the rate limits, the quotas, the guards and the fair queue) an embedded engine keeps, and what it does without them. It is what would be written first if the decision changes.
- **Mount the server in another Go program** by exporting the constructor of the API and its `http.Handler`. The surface is the problem again, since the constructor takes the configuration model and the engine. The browser pool, the captures and the results that the server keeps in memory would be the host's, and so would its goroutines and its shutdown.
- **An official Go client generated from the OpenAPI document**, which is a separate item of the roadmap ([client SDKs](../../ROADMAP.md#9-client-sdks-and-developer-experience)). It sits on the HTTP API, and a client is not a reason to open the engine.
- **Say nothing and leave it as it is.** It is how it was, and the question came back. A record means that the next person who asks finds the reasons and what would change them.

## Consequences

- The engine, the configuration and the other packages can be split, renamed and rebuilt without a deprecation period, as the housekeeping of the roadmap does ([the split of the handlers by domain, the table of error codes](../../ROADMAP.md#14-housekeeping-and-technical-debt)). Surfmonkey has one compatibility story to keep, the one of the API.
- A Go program has to run a second process and speak HTTP to it. The hop is cheap next to the work: a request that is answered from memory, over HTTP on the same machine, takes 0.3 to 1 ms, and a render takes 180 to 240 ms ([measurements](../src/content/docs/operations/performance-tuning.md#answers-that-are-kept)). What it cannot have is a Go value for a page, a callback inside its own process or a browser that it starts without the server in front of it.
- Someone who needs that today forks the module, since the packages cannot be imported from another one. The license (AGPL-3.0-only) allows it, and the fork carries its own risk.
- Every ability of the engine has to be reachable through the API, because there is no other way in. That is a reason to add an operation, or a step, when a use is missing, and not to open a package.
- **What would change it.** A new record that supersedes this one, when one of these is true: people with a use that the HTTP API cannot serve ask for an in-process library, and say what they would call; a narrow surface (the facade above, or the engine behind a small interface of its own) can be named, and the project is ready to keep it under semantic versioning, with a check in CI that a release does not break it (`apidiff` or `gorelease`); the engine no longer needs the configuration model and the other internal types in its signatures, so that publishing it does not publish them too. The first of the three is the one that cannot be argued from inside the project, and until somebody brings it the answer is the API.

## Links

- [Versioning and deprecation](../src/content/docs/api/versioning.md): what the compatibility promise covers.
- [Clients](../src/content/docs/api/clients.md#go) and the [OpenAPI document](../src/content/docs/api/openapi.md#generating-a-client): calling the server from Go, or generating a client.
- [Architecture](../src/content/docs/concepts/architecture.md#packages): the packages and the direction of their imports.
- [`internal/browser`](../../internal/browser/) and [`internal/config`](../../internal/config/)
- [0003. Stream events over SSE and keep the WebSocket for interactive control](0003-sse-and-websocket.md)
