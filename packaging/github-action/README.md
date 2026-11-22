# Surfmonkey action

Start a [Surfmonkey](https://surfmonkey.newfoundcodes.com) server on the runner and use its embedded Chromium to take screenshots, print PDFs or check pages against visual baselines. There is no browser to install: the release binary carries its own Chromium.

```yaml
- uses: newfoundcodes/surfmonkey-action@v1
  with:
    task: visual-regression
    pages: |
      home=http://localhost:3000/
      pricing=http://localhost:3000/pricing
    options: '{"fullPage": true, "viewport": {"width": 1280, "height": 800}, "disableAnimations": true}'
```

The action downloads the release, checks it against the `SHA256SUMS` of that release, starts `surfmonkey serve` on `127.0.0.1:9876`, waits until it answers, runs the task, and uploads what it produced as an artifact. The server keeps running for the rest of the job and stops with it.

Runs on Linux and macOS runners, x64 and arm64 (not Windows). On Linux the browser needs the shared libraries that GitHub-hosted runners already have.

## Visual regression

Each page is captured and compared with `baseline-dir/<name>.png`. The job fails when more than `max-diff-percent` of the pixels differ, when a page is a different size than its baseline, or when a page has no baseline. The files and a table go to the job summary and to the artifact: the capture of every page, `<name>.diff.png` for the pages that changed, and `report.json`.

```yaml
name: Visual regression
on:
  pull_request:
  workflow_dispatch:
    inputs:
      update-baselines:
        description: Capture the pages again and use them as the baselines
        type: boolean
        default: false

jobs:
  visual:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - run: npm ci && npm run build
      - run: npx serve --listen 3000 dist &
      - run: npx wait-on http://localhost:3000
      - uses: newfoundcodes/surfmonkey-action@v1
        with:
          task: visual-regression
          update-baselines: ${{ inputs.update-baselines || 'false' }}
          pages: |
            home=http://localhost:3000/
            pricing=http://localhost:3000/pricing
          options: |
            {
              "fullPage": true,
              "viewport": {"width": 1280, "height": 800},
              "disableAnimations": true,
              "waitForFonts": true,
              "hideSelectors": [".live-clock"]
            }
```

To create the baselines, run the workflow by hand with *update-baselines* on, download the artifact, and commit the PNGs from its `updated-baselines` folder to `.surfmonkey/baselines` (or to the folder `baseline-dir` names). To accept a change on purpose, do the same. A workflow that is allowed to push can commit the folder itself in a step after the action.

`threshold` (0 to 1, default 0.1) sets how far apart two colours are before a pixel counts as different, and anti-aliasing is ignored. `max-diff-percent` sets how much of the page may differ (default 0). The [visual comparison guide](https://surfmonkey.newfoundcodes.com/guides/visual-comparison/) lists the options that make captures stable: animations, fonts, clocks, random content.

The pages are opened by the browser on the runner, so `http://localhost:3000` is the app you started in an earlier step. The server uses the development profile, which allows `localhost`; other private addresses are still refused (see `args`).

## PDF and screenshots

```yaml
- uses: newfoundcodes/surfmonkey-action@v1
  with:
    task: pdf
    pages: |
      invoice=http://localhost:3000/invoices/42
    options: '{"format": "A4", "printBackground": true, "margin": "15mm"}'
```

`task: screenshot` works the same and writes one image per page. `options` is merged into the request of every page: anything the [screenshot](https://surfmonkey.newfoundcodes.com/guides/screenshots/) and [PDF](https://surfmonkey.newfoundcodes.com/guides/pdf/) operations accept. Files are named after the page (`name=URL`, or the URL when there is no name) and written to `output-dir`.

## The server for your own steps

With `task: none` (the default) the action only starts the server. Later steps reach it at `$SURFMONKEY_URL`, and the `surfmonkey` binary is on the `PATH`:

```yaml
- uses: newfoundcodes/surfmonkey-action@v1
- run: |
    curl -s -X POST "$SURFMONKEY_URL/api/v1/extract" \
      -H 'Content-Type: application/json' \
      -d '{"url": "http://localhost:3000/", "root": "article", "fields": [{"name": "title", "selector": "h2"}]}'
- run: npm test    # a test suite that screenshots through $SURFMONKEY_URL
```

## Inputs

| Input | Default | |
| --- | --- | --- |
| `version` | `latest` | The release to install: `latest`, or `1.2.0` / `v1.2.0`. Pin one for reproducible builds. |
| `binary` | | A Surfmonkey executable to use instead of a release. |
| `verify-attestation` | `false` | Also run `gh attestation verify` on the archive (SLSA build provenance). |
| `repository`, `server-url`, `token` | `newfoundcodes/surfmonkey`, `https://github.com`, `github.token` | Where releases come from (a fork, a mirror) and the token `gh` uses. |
| `host`, `port` | `127.0.0.1`, `9876` | Where the server listens. Port `0` picks a free one. |
| `api-key` | | Require a key. It is masked and exported as `SURFMONKEY_API_KEY`. |
| `config` | | A Surfmonkey configuration file for the server. |
| `args` | | More flags for `surfmonkey serve`. They come last and win. |
| `startup-timeout` | `120` | Seconds to wait for the server. |
| `task` | `none` | `none`, `screenshot`, `pdf` or `visual-regression`. |
| `pages` | | One page per line: a URL, or `name=URL`. Blank lines and lines starting with `#` are skipped. |
| `options` | | A JSON object merged into every request. |
| `output-dir` | `surfmonkey-output` | Where the files and `report.json` / `report.md` go. |
| `baseline-dir` | `.surfmonkey/baselines` | Visual regression: one `<name>.png` per page. |
| `update-baselines` | `false` | Visual regression: write the baselines instead of comparing. |
| `fail-on-missing-baseline` | `true` | Visual regression: with `false` a page without a baseline is skipped. |
| `threshold`, `max-diff-percent` | `0.1`, `0` | Visual regression: pixel tolerance and page tolerance. |
| `timeout` | `120` | Seconds to wait for each request. |
| `upload`, `artifact-name` | `true`, `surfmonkey-output` | Upload `output-dir` when a task ran. Name it when the action runs twice in a job. |

## Outputs

| Output | |
| --- | --- |
| `url`, `port`, `pid`, `log` | The server's address (also `SURFMONKEY_URL`), port, process id and log file. |
| `version` | The release that was installed (empty with `binary`). |
| `report`, `failed` | The path of `report.json` and the number of pages that failed. |

## Notes

- **Supply chain.** The archive is checked against `SHA256SUMS` from the same release, and with `verify-attestation: true` against its signed build provenance as well. Pin the action by commit SHA if you pin the rest of your workflow that way.
- **The server is for the runner.** It listens on `127.0.0.1`, which only the job can reach, and needs no key there. Change `host` only when you know why.
- **The browser sandbox.** On a runner that does not allow Chromium's sandbox, Surfmonkey starts the browser without it and logs a warning. `args: --browser.sandbox-fallback false` makes that an error.
- **System browser.** To use a Chrome that is installed instead of the embedded one: `args: --browser.source system`.
- **A server log on failure.** When a step fails, the last lines of the server's log are printed in the job log.

## Development

The action is one Python file without dependencies. From this folder:

```sh
python3 -m unittest discover -s test                       # unit tests
SURFMONKEY_E2E_BINARY=/path/to/surfmonkey python3 -m unittest discover -s test   # and the end-to-end test
```

The end-to-end test serves a release archive of the binary from a stand-in for GitHub, then installs, starts and runs the action's tasks against a page it changes. A binary built from source has no embedded browser: add `SURFMONKEY_E2E_ARGS="--browser.source system"`.

This repository is published from [`packaging/github-action`](https://github.com/newfoundcodes/surfmonkey/tree/main/packaging/github-action) of the Surfmonkey repository; open issues and pull requests there.
