---
title: Versions of the documentation
description: How the site keeps the documentation of each release next to the development documentation, what the version list in the header does, what /latest/ is, and how the versions are built, put together and checked.
sidebar:
  order: 8
keywords: [versions, release, latest, version switcher, snapshot, documentation, docs.yml, versions.json]
---

The documentation you read at the root of the site is the **development documentation**: it is built from `main`, so it can describe something that no release has yet. From the first release on, the site also keeps the documentation of each release, as it was when that release was made, and the header has a list that moves you between them.

## What a reader sees

- **The list.** A *Version* list in the header (in the menu, under the sections, on a phone) names the development documentation (*Development*) and each release (`v2 (latest)`, `v1`, …). Choosing a version takes you to the same page in it, and to the same place in the page.
- **A page that is not there.** A version that did not have the page yet, or no longer has it, takes you to its first page instead, in your language. The page is looked for before you are sent, so you are never sent to a page that says it is missing.
- **The address of a release.** `/v1/` is the documentation of the newest `1.x.y` release, and `/v2/` of the newest `2.x.y`: the page of a version keeps being the page of its release until a newer release of the same major version replaces it. Every file of the site is in it (`/v1/openapi.json`, the handbook, the Markdown of each page), so the OpenAPI document and the PDF that you open from a release are the ones of that release.
- **`/latest/`.** `/latest/guides/pdf/` goes to the page of the newest release, whichever that is today, with the `#section` you named, so a link to it stays right when a new release comes out. `/latest/` alone goes to its first page. These addresses are redirects and are not indexed.
- **Search engines.** The pages of a release are copies, so they say `noindex`; the root is the one that is found. The search box of the site finds what is in the version you are reading.
- **Before the first release** there is only the development documentation, and no list. The list is also not shown to a reader without JavaScript, and when the site cannot say which versions it has.

## Which releases have a version

A version is a **stable release tag**, `vMAJOR.MINOR.PATCH`, of a major version from 1 on. For each major version the newest release (by number: 1.10.0 is newer than 1.9.0) is the one that is built, and of those the three newest majors are kept. A pre-release (`v1.1.0-rc.1`), a `v0.x.y` tag and any other tag have none. A version exists as soon as its tag does; the site shows it after the next run of the *Docs* workflow, which the release workflow starts.

`versions.json`, in the root of the site, lists what there is. The pages read it when they are opened, so a page that was built before a release offers that release:

```json
{
  "schema": 1,
  "latest": "v2",
  "versions": [
    { "id": "next", "kind": "development", "path": "/" },
    { "id": "v2", "kind": "release", "path": "/v2/", "release": "2.0.1" },
    { "id": "v1", "kind": "release", "path": "/v1/", "release": "1.4.2" }
  ]
}
```

## How the site is put together

Three tools, in this order, in the *Docs* workflow (`.github/workflows/docs.yml`):

1. **Plan.** `go run ./tools/docsversions plan` reads the tags of the checkout and writes the versions above as JSON. Only a run that publishes (a push to `main`, a manual run) plans any: a pull request and the gate of a release build the root alone, as the site was built before there were versions, and have no list.
2. **Build.** Each planned version is built in a job of its own, in parallel, by `docs/scripts/build-snapshot.sh ID COMMIT OUT`: the commit of its tag is checked out as a worktree and built with the `make docs` that the tag has, with `DOCS_VERSION=v1`, which gives the build the base `/v1`. A release is built the way that release builds its documentation, with its own generators and its own lock file, and with the social cards and the handbook (the build fails without them, as the root does). It is not given the accessibility and Lighthouse checks again: the release gate ran them on that commit when the release was made. What was built is kept in the cache of GitHub Actions under the version, the commit it was built from, the build script and the address of the feedback collector, so a release is built once, and built again when its tag moves to a newer release of the same major version, when the script changes or when GitHub has dropped the cache (it does after a week without use).
3. **Assemble and check.** The root build (the development documentation, built with `DOCS_VERSIONS=1`, which puts the list in its pages) is checked as before; then `docsversions assemble` copies it and every release into one folder, writes `versions.json` and the `/latest/` redirects, and `docsversions check` holds the result to what the pages rely on: the manifest says what the folders hold, the newest release is the one that `latest` names, and `/latest/` goes to it. That folder is what is deployed.

A stable release starts the *Docs* workflow on `main` itself (the job `docs-version` of `release.yml`, which needs the permission `actions: write` and nothing else), so its version appears when the release is out. Without that job it would appear with the next push that touches the documentation; *Actions, Docs, Run workflow* does it by hand.

### On your machine

```sh
go run ./tools/docsversions plan                                   # what would be published, from your tags
printf 'v1.0.0 %s\n' "$(git rev-parse HEAD)" |
  go run ./tools/docsversions plan -tags - > plan.json             # or from "tag commit" lines, to try it out

(cd docs && DOCS_VERSIONS=1 npx astro build --outDir /tmp/site/root)   # the development documentation, with the list
docs/scripts/build-snapshot.sh v1 "$(git rev-parse 'v1.0.0^{commit}')" /tmp/site/builds/v1   # a release, from its tag (a full make docs)
go run ./tools/docsversions assemble -root /tmp/site/root -plan plan.json -snapshots /tmp/site/builds -out /tmp/site/out
go run ./tools/docsversions check -site /tmp/site/out
python3 -m http.server --directory /tmp/site/out 8080              # and click through it
```

`(cd docs && DOCS_VERSION=v1 npx astro build --outDir /tmp/site/builds/v1)` builds the same pages as a release without the cards and the handbook, from the working tree, which is what the browser checks of CI do. The build reads three variables:

| Variable | Meaning |
| --- | --- |
| `DOCS_VERSION` | `v1`, `v2`, … The documentation of a release: served under `/v1/` (the base of the build, which `SITE_BASE` may place under a base of its own, as in `/fork/v1`), not indexed, with the list in its pages. Empty for the development documentation. |
| `DOCS_VERSIONS` | `1` puts the list in the pages of the development documentation, which the workflow does for a site that it publishes. Without it, and without `DOCS_VERSION`, the pages have no list and ask for no `versions.json`, so a preview or a fork never looks for one that is not there. |
| `SITE_BASE` | Where the site is served. For a release it ends with the id. For a fork published as a project site it is the base of the whole site (`/fork`), and the releases are under it. |

## What is checked

- **Unit tests.** `go test ./tools/docsversions/` (which tags are chosen, how the site is put together and what `check` finds), `npm test` in `docs/` (the settings of a build, what the list shows and where a choice goes, the build script against a repository of its own with a make that only writes down how it was called) and `tools/ciconfig` (only a run that publishes plans versions, a release is cached by its commit, and a stable release starts the *Docs* workflow).
- **A browser.** *Playground* builds the pages twice, as the development documentation and as a pretend `v1`, puts them together with the tool and uses the site with `docs/scripts/site-smoke.sh`: the list offers both and a choice goes to the same page, a page that is not there goes to the first page of the version, in Spanish for a Spanish reader, a release is not indexed, `/latest/` keeps the page and the `#section`, the menu of a phone has the list, and a site with no manifest or with no release shows none. axe-core looks at the pages with the list shown, in both themes.

## What it does not do

- **It does not carry fixes back.** The documentation of a release is what the tag held. A correction to an old page reaches `/v1/` with the next release of the same major version, since that moves the tag that `/v1/` is built from; there is no way to publish a page of `/v1/` that no tag has.
- **A page that moved is not followed.** The list looks for the same path in the other version. A page that was renamed between two releases is found by the first page of the version and the search.
- **Translations are the ones that the release had.** A version has the pages that were translated when it was made, and the English text under `/es/` for the rest, as the development documentation does.
- **`/v1/` is not the version of the HTTP API.** The folder is the major version of Surfmonkey; the API is `/api/v1` and has [its own policy](/api/versioning/), so `/v2/` can document a server whose API is still `/api/v1`.
- **`/latest/` has the pages of the newest release only.** An address that the release does not have is a page that is not found, as it is anywhere else on the site.
