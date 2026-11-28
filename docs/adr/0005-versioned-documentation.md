# 0005. Keep the documentation of each release beside the development documentation

- **Status:** Accepted
- **Date:** 2026-11-28
- **Topic:** Versioned docs
- **Summary:** The root of the site is the development documentation; the newest release of each major version has its documentation built from its tag under `/v1/`, `/v2/`, …, `/latest/` goes to the newest, and every page reads `versions.json` to offer them in a list.

## Context

The documentation is one Astro site that GitHub Pages serves from the root of its own domain, built from `main`. Until there is a release that is all that is needed. From the first release on, a reader runs a version of Surfmonkey and needs the pages of that version: an option, a field or an endpoint that `main` has gained since is not there for them, and one that `main` has dropped still is.

A Pages site is one site per repository, so every version has to be in the same deployment. The pages are generated from more than Markdown (the API reference from the OpenAPI document, the cookbook from `examples/`, the social cards and the handbook that Surfmonkey draws and prints), and every link of the site is root-relative, so a copy of the site works under another path only if it was built for it.

What exists today is the root, and every address in the wild, in the sitemap and on the social cards is an address of it.

## Decision

- **The root stays the development documentation.** `https://surfmonkey.newfoundcodes.com/…` is what is on `main`, as it has been. Before the first release it is the only version and the site shows no list.
- **A version for each major version, from the newest release of it.** A stable tag `vMAJOR.MINOR.PATCH` of major 1 or later chooses itself, by number, within its major version, and the three newest majors are kept ([`tools/docsversions`](../../tools/docsversions/)). `/v1/` is the documentation of the newest `1.x.y`: a release of the same major version does not break what a page said, so the page follows it, and a new major version is a new folder.
- **Built from the tag.** A release is built from the commit of its tag, in a worktree, by the `make docs` that the tag has ([`docs/scripts/build-snapshot.sh`](../scripts/build-snapshot.sh)), with `DOCS_VERSION=v1`, which gives the build the base `/v1`. The pages, the generators and the lock file are the ones of that release. The build is kept in the Actions cache by the commit it was built from, so a release is built once.
- **Put together after the build.** `docsversions assemble` copies the root and each release into one folder and writes `/latest/` (a redirect for every page that the newest release has, which keeps the query and the `#fragment`) and `versions.json`; `docsversions check` holds the result to what its pages rely on. That folder is deployed ([`docs.yml`](../../.github/workflows/docs.yml)). A stable release starts the workflow on `main` when it is out.
- **The list is read when a page is opened.** Every page has a hidden *Version* list that reads `versions.json` from the root of the site and shows itself when there is a release in it ([`docs/src/versions/`](../src/versions/)). A choice goes to the same page in the other version, or to its first page when the page is not there. The pages of a release are `noindex`, and so are the redirects of `/latest/`.

## Alternatives

- **The latest release at the root and the development documentation under `/next/`.** What most documentation sites do, and it shows a reader the released behaviour first. It would change what every existing address means, and while there is no release the root would have nothing to show. `/latest/` is the address that stays right for a link that wants the released documentation.
- **A copy of the Markdown at each release, kept in the repository.** The way that some documentation tools version a site. Here it would keep hundreds of pages for every release in git, and the pages that are generated (the API reference, the cookbook, the cards) would have to be copied as well or be wrong. A tag already is the copy.
- **The list written into every page when it is built.** No request for `versions.json`, but a page of `/v1/` would never know of `/v2/`: the old pages would have to be built again at every release.
- **A site or a domain for every version.** Pages has one site per repository, and a domain or a host for each version is more to run for a project that publishes with one workflow.
- **One build of the root with the versions as routes.** The content would have to be loaded from the tags into one Astro build, and every generator would have to know about versions. A build per tag leaves the generators as they are.

## Consequences

- A reader who arrives from a search lands on the development documentation, which may describe something that is not released. The list says *Development*, `/latest/` is there to link to, and the releases are not indexed; a banner on the pages that are not the newest is not done.
- The documentation of a release is what its tag held. A correction reaches `/v1/` with the next release of the same major version, and nothing publishes a page of `/v1/` that no tag has.
- A release is built again when GitHub drops its cache (after a week without use), which needs the tree of the tag to stay buildable: its lock file, its toolchain and the registries that it uses. A tag that no longer builds fails the deployment of the site until it is fixed or dropped from the plan, which is loud on purpose.
- Every release adds a build with the cards and the handbook, some 120 MB of files, to a site that Pages limits to 1 GB, which is a reason for keeping three major versions.
- `/v1/` is the major version of Surfmonkey, not the version of the HTTP API (`/api/v1`), which has [its own policy](../src/content/docs/api/versioning.md).
- The list needs JavaScript and `versions.json`. Without either the pages are the same, and no list is shown.
- Code that builds the pages must not assume that the site is at the root or that a page is the only version of itself: links go through `withBase()`, and a page does not link `/latest/` (a release would make it `/v1/latest/`).

## Links

- [Versions of the documentation](../src/content/docs/project/versions.md#which-releases-have-a-version) and [cutting a release](../src/content/docs/project/release-process.md#cutting-a-release).
- [`tools/docsversions`](../../tools/docsversions/), [`docs/scripts/build-snapshot.sh`](../scripts/build-snapshot.sh) and [`docs/src/versions/`](../src/versions/).
- [`.github/workflows/docs.yml`](../../.github/workflows/docs.yml) and the job `docs-version` of [`release.yml`](../../.github/workflows/release.yml).
- [Embed Chromium in the release binary](0001-embedded-browser.md), whose releases are what these versions are of.
