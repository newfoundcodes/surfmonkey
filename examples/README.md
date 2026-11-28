# Cookbook

Twenty recipes for the things people most often ask Surfmonkey to do. Each one is a short
shell script that calls the API with `curl` and `jq`: read one, run it, change it. CI runs
every one of them against a real server on each change (see
[`examples.yml`](../.github/workflows/examples.yml)), so they work as written.

<!-- docs:skip-start -->
The documentation shows the same recipes as the
[Cookbook](https://surfmonkey.newfoundcodes.com/cookbook/), with the endpoints each one
uses linked to the reference.
<!-- docs:skip-end -->

## Run one

The recipes are in the `examples/` directory of the
[repository](https://github.com/newfoundcodes/surfmonkey): clone it, or copy the directory
(a recipe needs only `lib.sh` next to it). You need `curl`, `jq` and a running server. The
recipes work on a small fixture site by default (a shop, a login, a feed that loads as you
scroll, a form), so that every one of them runs the same way anywhere and without touching
a site that is not yours.

```sh
# 1. The server. The development profile lets the browser open pages on localhost.
surfmonkey serve --profile development

# 2. The fixture site, in another terminal.
python3 examples/fixture/server.py

# 3. A recipe. What it writes goes to ./out.
examples/screenshot.sh
```

The fixture site also serves what the tests of the server need: `/slow?seconds=30` holds the
connection (at most two minutes), `/status/418` answers with the status in the path, and
`--tls` serves HTTPS with a certificate it makes for the occasion (for `example.com`,
`example.org`, what is under them and `127.0.0.1`; it needs `openssl`). The contract test of
the API maps `example.com` to it, so that nothing leaves the machine.

Point a recipe at a real page with `URL`:

```sh
URL=https://example.com examples/screenshot.sh
```

These variables work in every recipe:

| Variable | Meaning | Default |
| --- | --- | --- |
| `SURFMONKEY_URL` | The server | `http://localhost:9876` |
| `SURFMONKEY_API_KEY` | Sent as `X-API-Key` when set | none |
| `SITE` | The site the recipes work on | the fixture, `http://127.0.0.1:8099` |
| `OUT` | The directory the recipes write to | `./out` |

Each recipe has a header that says what it does and which endpoints it uses, and the
variables that are specific to it (`URL`, `LOGIN_USER`, `MAX_REQUESTS` and so on) sit at
the top of the script with their defaults.

## The recipes

| Group | Recipe | What it does |
| --- | --- | --- |
| Capture | [`screenshot.sh`](screenshot.sh) | The whole page as a PNG at twice the resolution |
| Capture | [`mobile-dark-screenshot.sh`](mobile-dark-screenshot.sh) | What an iPhone sees when its owner prefers a dark theme |
| Capture | [`og-image.sh`](og-image.sh) | A 1200 by 630 social card from a template and a title |
| Documents | [`invoice-pdf.sh`](invoice-pdf.sh) | An HTML template and a JSON document in, a PDF out |
| Documents | [`merge-pdfs.sh`](merge-pdfs.sh) | A cover page, a live page and an appendix in one PDF |
| Documents | [`pdf.sh`](pdf.sh) | A4 with margins, a running header and page numbers |
| Extraction | [`extract-products.sh`](extract-products.sh) | A repeated structure on a page as JSON records |
| Extraction | [`page-to-text.sh`](page-to-text.sh) | The visible text of a page as Markdown, for a language model |
| Extraction | [`wait-for-spa.sh`](wait-for-spa.sh) | Wait for a page that draws itself, then read it |
| Extraction | [`infinite-scroll.sh`](infinite-scroll.sh) | Scroll until nothing new loads, then read everything |
| Sessions and logins | [`download-file.sh`](download-file.sh) | Click a download link and keep the file |
| Sessions and logins | [`fill-form.sh`](fill-form.sh) | Every kind of field, a submit, and what the site says back |
| Sessions and logins | [`login-and-capture.sh`](login-and-capture.sh) | Log in, check it worked, screenshot the page behind it |
| Sessions and logins | [`reuse-login.sh`](reuse-login.sh) | Log in once, save the state, start later sessions logged in |
| Testing and monitoring | [`monitor-changes.sh`](monitor-changes.sh) | Report when one element, such as a price, changes |
| Testing and monitoring | [`record-flow.sh`](record-flow.sh) | Record a flow as a video for a bug report |
| Testing and monitoring | [`visual-regression.sh`](visual-regression.sh) | Compare with a baseline and fail the build on a change |
| Speed and auditing | [`block-trackers.sh`](block-trackers.sh) | Load a page without its ads and trackers, and see what that saved |
| Speed and auditing | [`har-and-audit.sh`](har-and-audit.sh) | A HAR, the heaviest and slowest requests, and a budget |
| Scale | [`batch-and-jobs.sh`](batch-and-jobs.sh) | Many pages in one request, and a PDF as a background job |

## How they are written

- `set -euo pipefail`, then `lib.sh`, which has `post`, `get` and `delete` for the API and
  the environment above. A request that fails stops the script with the reason, so there
  is no error handling to read through.
- JSON is built with `jq -n --arg …` and never by pasting strings together, so a value
  with a quote in it cannot break a request.
- Recipes that are meant to fail a build (`visual-regression.sh`, `har-and-audit.sh`,
  `monitor-changes.sh`) exit with 1 and say why.
- Files are written under `$OUT`, and a recipe never writes anywhere else.

## Test them

```sh
make examples-test
```

builds the server, starts it and the fixture site, runs every recipe and checks what it
produced: the type and size of the files, the fields of the JSON, the exit status of the
recipes that fail a build. It needs `curl`, `jq`, `python3` and a browser. A recipe
without a check in [`smoke.sh`](smoke.sh) fails the run, so a new recipe cannot be added
untested. Add one by writing `examples/name.sh` with the header the others have (title,
group, summary and endpoints), adding a `check_name` function to `smoke.sh` and a row to
the table above.
