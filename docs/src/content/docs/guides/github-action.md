---
title: GitHub Action
description: Use Surfmonkey in GitHub Actions with newfoundcodes/surfmonkey-action — it starts a server with its embedded Chromium on the runner and takes screenshots, prints PDFs or checks pages against visual baselines, with the results as a job summary and an artifact.
sidebar:
  order: 22
keywords: [github actions, ci, continuous integration, visual regression, baselines, pdf, screenshots, newfoundcodes/surfmonkey-action]
---

[`newfoundcodes/surfmonkey-action`](https://github.com/newfoundcodes/surfmonkey-action) installs a Surfmonkey release on a Linux or macOS runner, starts the server with the Chromium that is embedded in it, and runs a job against it: screenshots, PDFs, or a check of your pages against images you keep in the repository. There is no browser to install, no Docker image to pull and no service to configure.

```yaml
- uses: newfoundcodes/surfmonkey-action@v1
  with:
    task: visual-regression
    pages: |
      home=http://localhost:3000/
      pricing=http://localhost:3000/pricing
    options: '{"fullPage": true, "viewport": {"width": 1280, "height": 800}, "disableAnimations": true}'
```

The action downloads the release, checks it against the `SHA256SUMS` published with it, starts `surfmonkey serve` on `127.0.0.1:9876`, waits until it answers, runs the task and uploads what the task produced. The server keeps running for the rest of the job, so your own steps can use it too, and stops when the job ends.

## Visual regression

A complete workflow for a site that builds to static files:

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

The browser runs on the runner, so `localhost` is the app you started in an earlier step (the server's development profile allows `localhost`; other private addresses stay refused unless you pass `args: --security.url-policy.block-private-networks false`). Wait for the app before the action starts, as above.

Each page is captured and compared with `.surfmonkey/baselines/<name>.png` through the [compare operation](/guides/visual-comparison/). The job fails when

- more than `max-diff-percent` of the pixels differ (default `0`: any pixel more than `threshold` away in colour, with anti-aliasing ignored),
- the page is a different size than its baseline, or
- a page has no baseline (set `fail-on-missing-baseline: false` to skip those instead).

### Creating and accepting baselines

Run the workflow by hand with *update-baselines* switched on. Every page is captured and written as its baseline, and the artifact of the run holds the images in its `updated-baselines` folder: download them and commit them to `.surfmonkey/baselines` (or to the folder `baseline-dir` names). Do the same when a change is on purpose. A workflow that is allowed to push can commit the folder itself in a step after the action.

Captures only compare when the page is the same each time, so freeze what moves: `disableAnimations`, `waitForFonts`, a fixed `viewport`, `hideSelectors` for clocks and ads, `injectScripts` for `Date.now`, `interceptRules` for data that changes. [Making captures stable](/guides/visual-comparison/#making-captures-stable) shows them together. The baselines are made by the same Chromium that checks them, so do not mix baselines from your laptop with a CI run; update them from CI.

### What you get back

Besides the red or green job, the action writes a table to the job summary and uploads `output-dir` (default `surfmonkey-output`) as an artifact, also when the job fails:

| File | What it holds |
| --- | --- |
| `<name>.png` | The capture of the page in this run. |
| `<name>.diff.png` | Where it differs from the baseline: the differing pixels painted over a faded copy of it. Only for pages that differ. |
| `report.json`, `report.md` | Every page with its result, `diffPercent`, `diffPixels` and the HTTP status the page answered with; the same table as the summary. |
| `updated-baselines/` | With `update-baselines`, the baselines that were written. |

The outputs `report` (the path of `report.json`) and `failed` (how many pages failed) are there for steps that want to react, for example to comment on the pull request.

## PDFs and screenshots

```yaml
- uses: newfoundcodes/surfmonkey-action@v1
  with:
    task: pdf
    pages: |
      invoice=http://localhost:3000/invoices/42
    options: '{"format": "A4", "printBackground": true, "margin": "15mm"}'
```

`task: screenshot` takes the same inputs and writes one image per page. `options` is a JSON object merged into the request of every page, so anything the [screenshot](/guides/screenshots/) and [PDF](/guides/pdf/) operations accept works: a device, a viewport, a wait, cookies to log in with, a footer template. A page the server cannot render fails with the reason it gave (`url_denied`, a timeout, a navigation error), and the other pages are still processed.

Pages are listed one per line, as a URL or as `name=URL`, which names the file; blank lines and lines that start with `#` are skipped. A page that answers with an error status is still captured, with a warning, because what an error page looks like is sometimes the point.

## A server for your own steps

Without a `task` the action only starts the server. Later steps find it at `$SURFMONKEY_URL`, and the `surfmonkey` binary is on the `PATH`:

```yaml
- uses: newfoundcodes/surfmonkey-action@v1
- run: npm test    # a suite that takes its screenshots through $SURFMONKEY_URL
- run: |
    curl -s -X POST "$SURFMONKEY_URL/api/v1/extract" \
      -H 'Content-Type: application/json' \
      -d '{"url": "http://localhost:3000/", "root": "article", "fields": [{"name": "title", "selector": "h2"}]}'
```

`api-key` makes the server require a key (masked in the log, exported as `SURFMONKEY_API_KEY`); `config` starts it with a [configuration file](/configuration/overview/) of yours, and `args` adds flags, which win over everything else. When a step fails after the server started, the last lines of its log are printed in the job log, and the file is the `log` output.

## Choosing and trusting the release

`version` is `latest` by default. Pin one (`version: 1.2.0`) when a new Chromium in a new release must not change your baselines unannounced: the Chromium that a release embeds is named in its notes and printed by `surfmonkey version`, and the log of the install step shows it.

The archive is always checked against the `SHA256SUMS` of its release. `verify-attestation: true` additionally runs `gh attestation verify` on it, which checks the signed [build provenance](/deployment/verifying-releases/) that the release workflow published: the archive was built from this repository's workflow, for that tag. Pin the action itself by commit SHA, as you do for other actions, if your policy asks for it.

A fork or an internal mirror that keeps GitHub's URL layout works with `repository` and `server-url`. `binary` skips the download for a Surfmonkey you built yourself in the same job or put on an offline runner; a build from source has no embedded browser, so add `args: --browser.source system` and have Chrome installed.

## Inputs and outputs

| Input | Default | What it does |
| --- | --- | --- |
| `version` | `latest` | The release to install: `latest`, `1.2.0` or `v1.2.0`. |
| `binary` | | A Surfmonkey executable to use instead of a release. |
| `verify-attestation` | `false` | Also verify the build provenance of the archive with `gh`. |
| `token` | `github.token` | The token `gh` uses for that. |
| `repository` | `newfoundcodes/surfmonkey` | Where releases come from. |
| `server-url` | `https://github.com` | The GitHub server that has them. |
| `host` | `127.0.0.1` | The address the server listens on. |
| `port` | `9876` | The port; `0` picks a free one. |
| `api-key` | | Require this key. |
| `config` | | A configuration file for the server. |
| `args` | | More flags for `surfmonkey serve`. |
| `startup-timeout` | `120` | Seconds to wait for the server; the first start unpacks the browser. |
| `task` | `none` | `none`, `screenshot`, `pdf` or `visual-regression`. |
| `pages` | | The pages, one per line. |
| `options` | | A JSON object merged into every request. |
| `output-dir` | `surfmonkey-output` | Where the files and the report go. |
| `baseline-dir` | `.surfmonkey/baselines` | Visual regression: the baseline images. |
| `update-baselines` | `false` | Visual regression: write the baselines instead of comparing. |
| `fail-on-missing-baseline` | `true` | Visual regression: fail on a page without a baseline. |
| `threshold` | `0.1` | Visual regression: how far apart two colours are before a pixel differs (0 to 1). |
| `max-diff-percent` | `0` | Visual regression: how much of a page may differ (0 to 100). |
| `timeout` | `120` | Seconds to wait for each request. |
| `upload` | `true` | Upload `output-dir` as an artifact when a task ran. |
| `artifact-name` | `surfmonkey-output` | Its name; set it when the action runs more than once in a job. |

| Output | What it holds |
| --- | --- |
| `url` | The address of the server (also `SURFMONKEY_URL`). |
| `port` | Its port. |
| `pid` | Its process id. |
| `log` | The file it writes its log to. |
| `version` | The release that was installed (empty with `binary`). |
| `report` | The path of `report.json`. |
| `failed` | How many pages failed. |

## Runners and limits

- The action runs on **Linux and macOS runners, x64 and arm64**. On Windows it stops with a message: install the MSI or the zip from the release page and start the server in a step of your own.
- The embedded browser needs Chromium's shared libraries on Linux, which GitHub-hosted runners have; a minimal self-hosted runner may not ([Installation](/getting-started/installation/)).
- Where a runner does not allow Chromium's sandbox, Surfmonkey starts the browser without it and logs a warning ([the sandbox](/concepts/embedded-browser/#the-sandbox)). `args: --browser.sandbox-fallback false` turns that into an error instead.
- The server listens on `127.0.0.1`, which only the job can reach, and needs no key there. Change `host` only when you know why.
- Python 3 is the only other thing the action needs, and every hosted Linux and macOS runner has it.
- An artifact name is taken once per job: use `artifact-name` when the action runs twice, for example for two viewports.

The action lives in this repository, in [`packaging/github-action`](https://github.com/newfoundcodes/surfmonkey/tree/main/packaging/github-action), and is published from there to `newfoundcodes/surfmonkey-action`; how that works is in [Release process and CI](/project/release-process/#the-github-action).
