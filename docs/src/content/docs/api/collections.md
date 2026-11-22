---
title: Postman, Insomnia and Bruno collections
description: Ready-made collections of every Surfmonkey request for Postman, Insomnia and Bruno, built from the OpenAPI document on every change, with the variables, the chaining of session and page identifiers and how to build them yourself.
sidebar:
  order: 7
keywords: [postman, insomnia, bruno, collection, api client, openapi, environment, newman, inso]
---

Every operation of the [OpenAPI document](/api/openapi/) is also available as a request you can send from the API client you already use. The collections are made from the document by `tools/apicollections`, never edited by hand, so they list every endpoint, group them in the folders of the [endpoint reference](/api/endpoints/system/) and are rebuilt whenever the document changes.

## Download

| Client | File | What to do with it |
| --- | --- | --- |
| Postman | [`surfmonkey.postman_collection.json`](/collections/surfmonkey.postman_collection.json) and [`surfmonkey.postman_environment.json`](/collections/surfmonkey.postman_environment.json) | *Import* both files, pick the *Surfmonkey API (local)* environment at the top right and fill in `apiKey` |
| Insomnia | [`surfmonkey.insomnia.json`](/collections/surfmonkey.insomnia.json) | *Import* the file, open *Manage environments* and fill in `apiKey` in the base environment |
| Bruno | [`surfmonkey-bruno.zip`](/collections/surfmonkey-bruno.zip) | Unzip it, *Open collection* on the `surfmonkey-bruno` folder, pick the *Local* environment and fill in `apiKey` |

These are the collections of the latest commit. A release attaches the ones of its tag, named `surfmonkey-X.Y.Z.postman_collection.json`, `surfmonkey-X.Y.Z.postman_environment.json`, `surfmonkey-X.Y.Z.insomnia.json` and `surfmonkey-X.Y.Z.bruno.zip`; they are covered by the signed `SHA256SUMS` and carry build provenance like the other assets ([verifying releases](/deployment/verifying-releases/)).

Hoppscotch, Paw and other tools that read OpenAPI import [`/openapi.json`](/openapi.json) directly.

## What is in them

- **One folder per tag** of the document (System, Capture, Extract, Sessions, Pages, …), in the order of the reference, and **one request per operation**, named like its summary. The operation id is at the end of each description, so a request is easy to find from the reference and back.
- **A request body wherever the operation takes one.** It is the example the document gives for the endpoint; where there is none, it is built from the schema: the required properties, plus the ones the document illustrates with an example. Optional query parameters are listed too, switched off, with their description.
- **Credentials.** Requests send `X-API-Key: {{apiKey}}`. The ones that need an [admin key](/api/authentication/) send `{{adminKey}}` instead, and the health probes send nothing. When the server has no keys configured, leave both empty.
- **A note on responses that are files.** Screenshots, PDFs, recordings and downloads come back as bytes, not JSON. The description of those requests says so, and says where `encoding` offers `base64` or a JSON envelope instead.
- **`Idempotency-Key`** is present, switched off, on the operations that honour it, with a fresh identifier as its value.

## Variables

`baseUrl` is `http://localhost:9876`; change it to where your server listens (the environment holds it in Postman and Bruno, the base environment in Insomnia). The identifiers of a session come from the responses:

| Variable | Set by | Used by |
| --- | --- | --- |
| `sessionId` | *Create a session* | Every request under `/sessions/{sessionId}` |
| `pageId` | *Create a session* (its first page) and *Open a page* | Every request under `…/pages/{pageId}` |
| `jobId` | *Submit a job* | *Get a job*, *Download a job result*, *Cancel or delete a job* |
| `scriptId` | *Add an init script* | *Remove an init script* |

Send *Create a session* first and the requests after it already point at the session and its page. How that happens depends on the client:

- **Postman** runs a test script after each of those requests that stores the identifiers in *collection* variables. Keep the environment to `baseUrl`, `apiKey` and `adminKey`: a value you type for `sessionId` into the environment would take precedence over the one the script stores.
- **Bruno** runs a post-response script that sets them as environment variables, so a request needs the *Local* environment selected.
- **Insomnia** gets no scripts from the export. The base environment's `sessionId`, `pageId`, `jobId` and `scriptId` are instead response tags that read the field from the latest response of the request that creates it, and report *No responses for request* until you have sent that request. Inso, Insomnia's command line, does not keep the responses of a run (at the time of writing, version 13.4), so a run with Inso cannot chain: give it the identifiers with `--env-var sessionId=… --env-var pageId=…`, or use newman or the Bruno CLI.

The identifiers that nothing creates for you stay empty until you fill them in: `ruleId`, `requestId`, `cacheName`, `guid`, `key`, `keyName`, `host` and `subject`, the names and identifiers in the paths of the requests that use them. `area` starts as `local` and can be `session`.

## Running a collection from the command line

The same files run in CI. This is how the repository checks them:

```sh
npm install --global newman@6 @usebruno/cli@4

# Postman collection, with newman
newman run surfmonkey.postman_collection.json -e surfmonkey.postman_environment.json \
  --env-var baseUrl=http://localhost:9876 --folder "Health check" --folder "Create a session"

# Bruno collection, with the Bruno CLI (from inside the unzipped directory)
cd surfmonkey-bruno && bru run system/health.bru sessions/createSession.bru --env Local
```

Neither tool treats an HTTP error as a failure unless the request has an assertion, so a script that relies on the exit status should add its own checks, or read the JSON report (`newman --reporters json`, `bru --reporter-json`).

## Building them yourself

```sh
make collections            # dist/collections: the Postman, Insomnia and Bruno files
go run ./tools/apicollections -spec docs/public/openapi.json -out out \
  -base-url https://surfmonkey.example.com -version 1.4.0 -zip-only
```

| Flag | Meaning |
| --- | --- |
| `-spec` | The OpenAPI document, JSON. Any OpenAPI 3 document works if its operations have an `operationId` |
| `-out` | The directory to write to |
| `-base-url` | The default of `baseUrl`, for a collection that points at your own server |
| `-version` | The version to put on the collections; the default is the document's |
| `-zip-only` | Write the Bruno collection as the archive only, not as a directory as well |

The output is deterministic: the same document gives the same bytes, with `SOURCE_DATE_EPOCH` fixing the dates, so the collections of a release can be rebuilt from its tag and compared. [Development](/project/development/) describes the checks (`make collections-test`) and the *Collections* workflow that runs them.
