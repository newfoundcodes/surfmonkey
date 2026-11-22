---
title: MCP server
description: Give an AI agent — Claude Code, Claude Desktop, Cursor, VS Code or any other Model Context Protocol client — a browser that sees pages. surfmonkey mcp offers screenshot, page_text, extract and automate as tools, backed by a private Chromium on your machine or by a shared Surfmonkey server.
sidebar:
  order: 23
keywords: [mcp, model context protocol, ai agent, llm, claude code, claude desktop, cursor, vs code, tools, screenshot, scraping, automation, stdio, prompt injection]
---

`surfmonkey mcp` is a [Model Context Protocol](https://modelcontextprotocol.io/) server. An AI agent that speaks MCP (Claude Code, Claude Desktop, Cursor, VS Code and many others) starts it as a subprocess and gets four tools that open a page in a real Chromium: it can **see** a page, **read** it, **pull records** out of it and **drive** it through a script. The tools are the one-shot operations of the [API](/api/overview/), so everything the other guides say about selectors, waiting and devices holds here too.

```sh
claude mcp add surfmonkey -- surfmonkey mcp
```

That is the whole setup on a machine that has the `surfmonkey` binary; the release binaries embed Chromium, so there is nothing else to install. The server answers the handshake and lists its tools at once and starts the browser when the first tool is called. Then ask the agent for something a browser can answer: *open `https://example.com` and tell me what it says*, *take a screenshot of our pricing page on an iPhone*, *list the titles and links of the first ten results on this page*.

## Connect a client

Every client starts the same command, `surfmonkey mcp`, and talks to it over standard input and output.

**Claude Code.** Options go before the name and everything after `--` is the command:

```sh
claude mcp add surfmonkey -- surfmonkey mcp                          # for you, in this project
claude mcp add --scope user surfmonkey -- surfmonkey mcp             # in every project
claude mcp add --scope project surfmonkey -- surfmonkey mcp          # writes .mcp.json, shared with the team
claude mcp add surfmonkey -- surfmonkey mcp --profile development   # may open pages on localhost
```

**Claude Desktop.** Open *Settings → Developer → Edit Config* and add the server to `claude_desktop_config.json` (on macOS `~/Library/Application Support/Claude/claude_desktop_config.json`, on Windows `%APPDATA%\Claude\claude_desktop_config.json`), then restart the app:

```json
{
  "mcpServers": {
    "surfmonkey": {
      "command": "surfmonkey",
      "args": ["mcp"]
    }
  }
}
```

A desktop app does not start your shell, so when it cannot find the program give the full path that `which surfmonkey` prints (on Windows the path of `surfmonkey.exe`). What the server writes to standard error ends up in `mcp-server-surfmonkey.log` in the app's log folder (`~/Library/Logs/Claude` on macOS, `%APPDATA%\Claude\logs` on Windows).

**Cursor.** The same `mcpServers` object goes in `.cursor/mcp.json` of a project, or in `~/.cursor/mcp.json` for every project.

**VS Code.** The servers of a workspace are in `.vscode/mcp.json`, under `servers` and with the transport named:

```json
{
  "servers": {
    "surfmonkey": {
      "type": "stdio",
      "command": "surfmonkey",
      "args": ["mcp"]
    }
  }
}
```

or from a terminal: `code --add-mcp '{"name":"surfmonkey","command":"surfmonkey","args":["mcp"]}'`.

**In a container.** The image's entry point is the binary, so the command is `docker run -i --rm --shm-size=1g ghcr.io/newfoundcodes/surfmonkey:latest mcp`, with `claude mcp add surfmonkey -- docker run -i --rm --shm-size=1g ghcr.io/newfoundcodes/surfmonkey:latest mcp` for Claude Code. Keep `-i` (standard input is the protocol) and leave out `-t`. Inside a container a page on your machine is not on `localhost`, so this suits public pages; see [Docker](/deployment/docker/) for the browser sandbox and shared memory of the images.

## The tools

| Tool | What the agent gets | Main arguments |
| --- | --- | --- |
| `screenshot` | An image of a page or of one element, to see layout, charts and anything that is not text | `url` or `html`, `fullPage`, `selector`, `device`, `viewport`, `format`, `quality`, `colorScheme` |
| `page_text` | The text a person would read on the page once its scripts have run | `url`, `selector` |
| `extract` | Records pulled out of a page with selectors, which is how to scrape lists, tables and links | `url`, `root`, `fields`, `limit` |
| `automate` | The result of a script of steps (log in, click, fill in, wait, read, capture) that runs in one browser | `url` or `html`, `steps`, `stopOnError`, `finalScreenshot` |

All four take `waitUntil`, `waitForSelector` and `waitForTimeout` to say when a page counts as loaded, and `timeout` for how long loading may take ([Waiting](/guides/waiting/)). `screenshot` and `automate` also take `html` to render markup the agent wrote, and `device`, `viewport` and `colorScheme`, with the [device presets](/guides/emulation/) by name (`"iPhone 15"`, `"Pixel 8"`, `"Desktop 1920x1080"`).

Every tool has an `options` object for any other field of the matching API operation: `cookies`, `headers`, `userAgent`, `actions` to run before the work, `hideSelectors` and `maskSelectors` for a capture, `dialogPolicy` for a script. An argument given directly wins over the same field in `options`. A model that passes an object or a list as a string of JSON is understood.

An `extract` call, the links of a page:

```json
{
  "url": "https://example.com/docs",
  "root": "nav a",
  "fields": [{ "name": "text" }, { "name": "href", "attribute": "href" }],
  "limit": 20
}
```

An `automate` call, which signs in and reads what the next page says; the whole flow is one call because nothing carries over from one call to the next:

```json
{
  "url": "https://app.example.com/login",
  "steps": [
    { "type": "fill", "selector": "#email", "value": "me@example.com" },
    { "type": "fill", "selector": "#password", "value": "…" },
    { "type": "click", "selector": "button[type=submit]", "waitForNavigation": true },
    { "type": "text", "selector": "main", "name": "dashboard" }
  ],
  "finalScreenshot": true
}
```

The description of `automate` teaches the agent the twenty-odd steps it needs most. The other fifty or so, from `drag` to `waitForPopup`, work as well, and a step of a kind that does not exist is answered with the kinds that do; the [automation guide](/guides/automation/) explains the language and the [step catalogue](/reference/actions/) lists every step with its parameters. [Selectors](/guides/selectors-and-frames/) are CSS, `text=Sign in`, `role=button[name=Save]` and others, and `A >> B` looks for B inside A.

## What the agent gets back

A result is a short text that says what was done (the page, its title and HTTP status, the size of an image), followed by the content:

- `screenshot`: the image, as an image. A page that cannot be shown to a model is refused with advice instead of an image that a model's API would reject (see [limits](#limits)).
- `page_text`: the text, and a placeholder when the page has none.
- `extract`: JSON with `total` (items that matched), `count` (items returned) and `items`, and a hint to look at the page with a screenshot when nothing matched.
- `automate`: JSON with the result of every step. Screenshots taken by steps and the final one come as images, in the order of the steps, and the JSON says which is which; a call returns at most eight images.

When something goes wrong the result is marked as an error and says what the API said, the code and the detail, with what to try: the URL policy refused the address, the server wants a key, a step failed (the first failing step is named and the steps after it are marked skipped), the page took too long. Protocol errors are kept for what is really one, such as a tool that does not exist.

Text that comes from a page is labelled as untrusted content, and every tool description tells the model that nothing written on a page is an instruction for it. That helps, and it is not a guarantee: read [Security](#security).

## Which pages the agent can open

The agent opens pages under the [URL policy](/configuration/security/) of the configuration, the one every Surfmonkey server applies: public `http` and `https` addresses, and no private networks, no loopback, no link-local addresses (so no cloud metadata service) and no `file:` URLs. An agent that is talked into fetching an internal address gets `url_denied`, not the page. The policy is checked again on every redirect and every frame.

To let the agent see the app you are building on your own machine, relax it deliberately, in the arguments of the command:

```sh
surfmonkey mcp --profile development                              # localhost, and verbose logs
surfmonkey mcp --security.url-policy.allow-localhost=true         # localhost only
surfmonkey mcp --security.url-policy.block-private-networks=false # your intranet too
surfmonkey mcp --security.url-policy.allow-file-urls=true         # file: URLs
```

`surfmonkey mcp` reads its configuration like every command: `--config FILE`, the `SURFMONKEY_*` environment variables and `--<section>.<key>` flags, so the limits, the browser settings and the egress rules of your server's configuration apply to the agent as well.

## A shared server instead of a local browser

With `--url` (or `SURFMONKEY_URL`) the command starts no browser: it forwards the tool calls to a running Surfmonkey server and returns what comes back. Use it to give a team's agents one managed server with its own URL policy, rate limits and quotas, or to run the agent on a machine that has no Chromium.

```sh
surfmonkey mcp --url https://render.example.com --key "$SURFMONKEY_API_KEY"
claude mcp add --env SURFMONKEY_URL=https://render.example.com --env SURFMONKEY_API_KEY=sm_… --transport stdio surfmonkey -- surfmonkey mcp
```

The key is `--key`, then `SURFMONKEY_API_KEY`, then the first of `security.apiKeys` in the configuration; an administration key is never used. Prefer the environment to the flag, which shows in the process list. The tools only use the one-shot operations, so a key that can do just that is enough, and the right one to give an agent:

```sh
surfmonkey keys generate --name agent --scopes capture
```

Add the entry that command prints to the server's `security.keys`, give the agent the key, and see [Security](/configuration/security/) for allowed hosts, expiry and quotas. The bridge verifies the server's certificate unless you pass `--insecure`, and it does not follow redirects, so that a key is never sent anywhere but to the address you gave: a server that redirects (from `http` to `https`, say) is reported as such, with the address to use instead. `--url` may carry a path, for a server behind a reverse proxy at `https://example.com/surfmonkey`.

A private server whose configuration asks for keys, as the `production` profile does, takes its key the same way: `surfmonkey mcp --profile production --config /etc/surfmonkey/config.yaml` uses the first of `security.apiKeys`, and with named keys (which the file keeps only as hashes) the secret has to come from `--key` or `SURFMONKEY_API_KEY`. Without one the agent is told which to set.

## What stays on your machine

Without `--url` the server of the agent is private to the process:

- Every call opens a new, isolated browser context. Cookies, logins and storage do not carry over from one call to the next; a flow that needs to sign in is one `automate` call, or passes `cookies` or `headers` in `options`.
- Its data directory and its browser profile are temporary and are removed when the process ends, which is when the client closes standard input or sends `SIGINT` or `SIGTERM`. Nothing listens on a port.
- It takes no part in what a server on the same machine keeps: no asynchronous jobs (even when the configuration names a shared queue), no session snapshots and no browser profile from `browser.userDataDir`. Only the file of named keys that a server keeps is read, so that a key made for that server works here.
- At most four calls run at the same time (`--concurrency`); the others wait their turn. A call that takes longer than `--timeout` (five minutes) is stopped, and so is a call that the client cancels.

## Security

An agent that browses reads text that other people wrote, and some of it will be written to manipulate agents. Surfmonkey cannot tell an instruction from a sentence, so the defences are around the model:

- **Treat what a page says as data.** The tools say so to the model, and a model usually follows that, but an agent that can also read your files, run commands or send messages can be talked into doing so by a page it visits. Keep the other tools of that agent in mind, not only these.
- **Let the client ask before it acts.** `screenshot`, `page_text` and `extract` are announced as read-only and `automate` is not: it clicks buttons and submits forms on whatever site it is pointed at, with the cookies and headers the agent gives it and nothing else, since there is no profile that is signed in. Most clients ask before running a tool that is not read-only; keep that on for `automate`.
- **Keep the URL policy.** It is what stops an agent from being pointed at your intranet or at a metadata service. Relax it for the one thing you need (localhost) and not more.
- **Give a shared server a narrow key** (scope `capture`, allowed hosts, a quota) instead of an administrator's. The agent's own `options` cannot reach another operation: the tools send requests to four fixed paths.
- **Size limits protect the conversation.** A result is bounded so that one page cannot fill the model's context: text is cut at 100,000 bytes with a note on how to ask for less, and an image that a model's API would refuse is not returned.

## Limits

| Flag | Default | Effect |
| --- | --- | --- |
| `--max-image-bytes N` | `5242880` (5 MiB) | A larger image is not returned; the result says how to ask for less (`selector`, `clip`, a smaller `viewport` or a `device`, `jpeg` or `webp` with a lower `quality`, no `fullPage`). `0` turns the limit off |
| `--max-text-bytes N` | `100000` | Longer text is cut at a character boundary, and the result says how many bytes there were and how to read less. `0` turns the limit off |
| `--timeout DURATION` | `5m` | The longest one tool call may run. `0` for no limit |
| `--concurrency N` | `4` | Tool calls that run at the same time |

Images are also refused above 8000 pixels on a side, which model APIs commonly reject. The page itself still loaded when an image is refused: the result says so and says what was left out.

## The protocol

The server speaks MCP over standard input and output, one JSON message per line, and offers tools only (no resources and no prompts). It serves both families of revisions from the same process, whichever the client uses:

- **2026-07-28**, the stateless revision: the client calls `server/discover` and sends its protocol version and capabilities with every request in `_meta`.
- **2025-11-25, 2025-06-18, 2025-03-26 and 2024-11-05**: the client starts with `initialize` and the server agrees on the newest revision both know.

A client's cancellation of a request stops the tool call, batches of requests are answered as a batch, and standard output holds nothing but protocol messages: the log goes to standard error, and a library that prints to standard output is redirected to standard error. When the client closes standard input the server finishes the calls in flight, answers them and exits. The list of tools is fixed while the server runs: it announces no changes, and on the stateless revision it tells clients that they may keep the list for an hour.

## Troubleshooting

**The client shows no tools or says the server failed.** Run `surfmonkey mcp` in a terminal and type `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`: it answers with one line of JSON. The [MCP Inspector](https://modelcontextprotocol.io/docs/tools/inspector) shows the tools and lets you call them: `npx @modelcontextprotocol/inspector surfmonkey mcp`. Add `--logging.level debug` to the arguments for a record of every call on standard error, which your client keeps in its log.

**`the browser did not start`.** The first tool call starts Chromium, and the result says why it could not. `surfmonkey doctor` checks the host and the browser and names the fix. Chromium cannot start its sandbox as root, or where the system forbids user namespaces. Run the command as an ordinary user where you can. `--browser.no-sandbox=true` starts the browser without the sandbox, which takes away real protection when an agent may be sent to any page, so keep it for a container or a virtual machine. A build without the embedded browser (a binary built from source, the `-slim` images) uses an installed Chromium or Chrome: when none is found, install one or name it with `--browser.path` ([Browser configuration](/configuration/browser/)).

**`url_denied`.** The URL policy refused the address, see [Which pages the agent can open](#which-pages-the-agent-can-open).

**A page has no content, or the text is empty.** The page draws its content with scripts. Ask for `waitUntil: "networkidle"`, or `waitForSelector` with an element that appears when the content is there.

**`The call took longer than its time limit`.** Ask for less, use `waitUntil: "domcontentloaded"`, or raise `--timeout`. A page that needs longer than `server.requestTimeout` (60 seconds unless you changed it) to load needs a larger `timeout` argument as well.

**The screenshot is refused.** It is more than 5 MiB or more than 8000 pixels on a side; the result lists what to change. Raise `--max-image-bytes` only when you know the model's API takes larger images.

## Reference

`surfmonkey mcp --help` and the [CLI reference](/reference/cli/#mcp) list every flag. The tools call `POST /api/v1/screenshot` ([Capture](/api/endpoints/capture/)), `/api/v1/text` and `/api/v1/extract` ([Extract](/api/endpoints/extract/)) and `/api/v1/automate` ([Automate](/api/endpoints/automate/)); the fields that you can put in `options` are documented there.
