---
title: Playground
description: Try any operation from its page in this documentation — pick a server and a key, build the request with the device picker and the step builder, send it from your browser and read the response, with a curl command to copy.
sidebar:
  order: 21
keywords: [playground, try it, interactive, request builder, device picker, step builder, cors, localhost, curl]
---

Under the description of each operation on the [endpoint pages](/api/overview/) there is a **Try it** button. It opens a panel that sends the request from your browser to a Surfmonkey server you choose — usually the one on your own machine — and shows what comes back. It is the quickest way to see what an option does before you write code, and what a failing request looks like before it fails in production.

Nothing passes through this site. The documentation is static files; the panel talks to the server you name, directly, from your browser.

## Start a server that allows this site

A page may only read the answers of another address when that address says so. Surfmonkey says so for the origins it is told about (CORS), so start a server and tell it where this documentation is served from:

```sh
surfmonkey serve --server.cors.enabled true --server.cors.allowed-origins https://surfmonkey.newfoundcodes.com
```

The same in the configuration file:

```yaml
server:
  cors:
    enabled: true
    allowedOrigins: ["https://surfmonkey.newfoundcodes.com"]
```

Name the origin you actually use, not `*`. CORS is what stops any other site you visit from calling a server on your machine, and a server without keys, the default on your own machine, answers everyone it lets in. The origin of a documentation you run yourself (`make docs-dev`, see [Development](/project/development/)) is `http://localhost:4321`; several origins are separated by commas. The [CORS settings](/configuration/server/#cors) list the rest, among them the headers a browser may send and read, whose defaults already cover every operation in the panel.

Then open an operation, press **Try it**, and press **Test connection**. It asks the server for `/health`, which needs no key. If the connection fails, the panel tells you why and prints the command above for the address of the page you are on.

## The panel

- **Server and API key.** The server starts as `http://localhost:9876`, the address `surfmonkey serve` listens on, and is remembered by the browser. The key is sent as a `Bearer` token and is kept for the tab only: close the tab and it is gone. Both are shared by every panel on the site, so you enter them once. An operation that needs no key, such as `/health`, sends none, and an operation under `/api/v1/admin` says that it needs an admin key.
- **Parameters.** Path and query parameters, with the description of each on hover. Path parameters that name something an earlier response created are filled in for you (see below).
- **Request body.** A JSON editor that starts from the example of the OpenAPI document. Edit it freely: the builders above it follow what you type, and while the JSON is not valid they are off and the panel says what is wrong. A body that is not valid JSON is never sent. **Reset** goes back to the starting example.
- **Device picker.** Operations that take a `device` (or `emulation.device`) offer a field with every device of the [catalogue](/guides/emulation/) to pick from or type into. A name the catalogue does not know is passed on as typed, and the server says whether it knows it.
- **Step builder.** Operations that take steps (`/automate`, `actions` on the one-shot requests, the page `actions` operation) offer every step of the [automation language](/guides/automation/), grouped by what it does. Choose one and press **Add step**: it appears with its main fields, the rest under *More options*, and can be moved up or down or removed, or all of them cleared.
- **Send request** sends it (so does `Ctrl+Enter`, or `⌘+Enter`, inside the editor), **Stop** ends a request that is still running, including an event stream. Operations that change the server — every `DELETE` and everything under the admin API — say so on the button.
- **Copy as curl** turns the request into a command. It reads the key from `$SURFMONKEY_API_KEY`, so the command never carries it, and it ends in `-o response.png` or the like when the response is a file.

## The response

The panel shows the status, the time, the content type, the size and the request id, then the body:

- JSON is formatted, with very long strings (the base64 of a screenshot, say) shortened. A problem document is summarised in one line above it.
- A capture returned as JSON with its file in `data` shows the image and offers it as a download. Images and video are shown; PDFs, archives and other files are offered as a download.
- An event stream (the page events and the screencast) is read as it arrives and stops when you press **Stop**, or after 64 KB.
- **Response headers** lists the headers the server exposes to browsers (`server.cors.exposedHeaders`). The others are sent, but a page cannot read them.

Everything the server sends is shown as text. A response is never inserted into the page as markup, and no cookies are sent or stored: the panel sends its requests without credentials.

## Ids carry over

A session, a page, a job, a registered script or an interception rule has an id that later operations take in their path. When a response hands one out, the panel remembers it for the tab and fills the matching path parameter on every other operation. Create a session on [Sessions](/api/endpoints/sessions/), open [Navigation](/api/endpoints/navigation/) and the `sessionId` and `pageId` are already there; type another value to use that one instead.

## When it does not work

The browser tells a page nothing but "failed to fetch" when a request does not go through, so the panel works out the likely reason from where this page and the server are, and from whether the server answers at all.

| The panel says | What it means | What to do |
| --- | --- | --- |
| *The request did not reach the server* | Nothing answered at that address. | Start `surfmonkey serve`, and check the address and the port in **Server**. If the browser asked whether this site may connect to other apps or devices on your computer or network, the answer has to be yes: browsers keep that permission in the site settings. |
| *The server answered, but the browser kept the answer from this page* | The server is running but does not allow this origin: CORS is off, or it lists another origin. | Start it with the command the panel prints. The origin is the scheme, host and port of the address bar. |
| *The browser blocks this request* | This page is served over `https` and the server is plain `http` on another machine, which a browser refuses as mixed content. | Put the server behind `https` (a reverse proxy, or [`server.tls`](/configuration/server/#tls)), or run the documentation from a plain `http` address. An address on your own machine is exempt, because browsers treat `localhost` as a secure place. |
| *401* or *403* | No key, a wrong key, or a key without the scope of the operation. | Enter a key that has it. [Authentication](/api/authentication/) lists the scopes. |
| *422* with a step report | A step of a script failed: the response says which one and why. | Fix that step. [Errors](/api/errors/) has every code. |
| *429* | The rate limit or a quota. | Wait for `Retry-After`. |

## What to keep in mind

- A key typed into any web page can be read by whatever runs in that page. Use a key you made for trying things out and can revoke, never an admin key of a server you care about, and prefer no key at all on a server that only listens on your own machine.
- The panel is a real client. A `DELETE`, a session close or a call to the admin API does what it says.
- The URL policy and the other limits of the server apply as they do to any client: a server that blocks private networks refuses `localhost` pages, which is what you want from a shared server. [`--profile development`](/configuration/overview/) allows them for working on your own machine.
- The WebSocket of a session cannot be opened by a request sent from a page, so it has no panel. [WebSocket API](/guides/websocket-api/) shows how to connect.

## Offering a server to try

This site is built without a server of its own, so **Server** starts at `localhost:9876` and nobody's key is ever sent to an address the project operates. If you build the documentation yourself and want visitors to start from a server you run, set `PUBLIC_DEMO_SERVER_URL` when you build:

```sh
cd docs
PUBLIC_DEMO_SERVER_URL=https://demo.example.com npm run build
```

The address becomes the first one in **Server** (a visitor who has chosen another keeps theirs). Whoever opens the page can read the key you give them, so treat the server as one that anybody on the internet may use, and limit what that can cost you. A configuration for it, with the key read from a file, the admin API, raw DevTools access and client JavaScript switched off, one request at a time per client, and rendering restricted to the pages the examples use:

```yaml
server:
  host: 0.0.0.0
  cors:
    enabled: true
    allowedOrigins: ["https://surfmonkey.newfoundcodes.com"]   # the site that offers the demo
security:
  apiKeys: ["file:/run/secrets/surfmonkey-demo-key"]           # shown on the page; it tells the demo from other traffic
  disableAdminApi: true
  disableRawCdp: true
  disableEvaluate: true
  maxConcurrentRequests: 2
  maxConcurrentPerClient: 1
  urlPolicy:
    allowedHosts: ["example.com", "*.example.com"]
  rateLimit:
    enabled: true
    requestsPerSecond: 1
    burst: 5
  quotas:
    enabled: true
    daily: 500                                                  # counted for the key, so for everybody together
```

Run it with `surfmonkey serve --config surfmonkey.yaml --profile production` behind `https`, and check the file with `surfmonkey config validate` first. [Hardening](/deployment/hardening/) covers the rest of what a server on the internet needs, and [Tenants and quotas](/guides/tenants-and-quotas/) how to give each user a limit of their own instead of a shared one.
