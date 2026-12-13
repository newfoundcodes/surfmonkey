# Architecture decision records

A record is a short document about one decision that shaped Surfmonkey and that a contributor is likely to ask about: what the situation was, what was decided, what else could have been done and what follows from it. The format is the one that Michael Nygard described when he proposed records of this kind, with a section for the alternatives.

The records are the files of `docs/adr/`, one each. The documentation site shows them in its Concepts section, and the pages of Concepts that they explain link to them.

## The records

<!-- adr-index:start -->
| Record | Topic | Status | What was decided |
| --- | --- | --- | --- |
| [0001. Embed Chromium in the release binary](0001-embedded-browser.md) | Embedded browser | Accepted | Release binaries carry the browser they run, verified and unpacked on the first start, so that nothing has to be installed and nothing is downloaded at run time. |
| [0002. Embed the headless shell by default and offer full Chrome as a flavour](0002-headless-shell-by-default.md) | Headless shell or Chrome | Accepted | The embedded browser is Chrome for Testing's `chrome-headless-shell`; the full `chrome` build is a second flavour that is chosen when the binary is built. |
| [0003. Stream events over SSE and keep the WebSocket for interactive control](0003-sse-and-websocket.md) | SSE or WebSocket | Accepted | What a page does is streamed as Server-Sent Events over plain HTTP; one WebSocket per session carries the REST operations and the same events for clients that act many times a second. |
| [0004. Run jobs in the server, with SQLite behind them and Redis only for clusters](0004-in-memory-jobs.md) | In-memory jobs | Accepted | The job queue lives in the memory of the server process and is written through to an embedded SQLite database; a Redis queue is an option for several nodes, and nothing needs either to run jobs. |
| [0005. Keep the documentation of each release beside the development documentation](0005-versioned-documentation.md) | Versioned docs | Accepted | The root of the site is the development documentation; the newest release of each major version has its documentation built from its tag under `/v1/`, `/v2/`, …, `/latest/` goes to the newest, and every page reads `versions.json` to offer them in a list. |
| [0006. Keep every Go package internal and let programs embed Surfmonkey through its HTTP API](0006-internal-go-packages.md) | Go API | Accepted | Every Go package of Surfmonkey stays under `internal/`, so the HTTP API, the command line and the configuration are the supported surface; a Go program that wants a browser starts the server and calls it. |
<!-- adr-index:end -->

0001 to 0005 were written after the decisions had been implemented, and their date is the day they were written. They say what the code does and the reasons that the code and its documentation support. The alternatives are the ones a reader would ask about, not a transcript of what was discussed.

## What gets a record

A decision gets a record when it is expensive to reverse, when somebody could reasonably have chosen otherwise, or when the code alone does not say why it is the way it is: a dependency of consequence, a protocol, a storage format, something that is left out on purpose.

A record is not a design document, a how-to or a changelog. Those are pages of the documentation, and a record links to them for the details and says why.

## Writing a record

1. Copy [template.md](template.md) to `NNNN-short-name.md` with the next number (four digits, in order, no gaps) and fill it in. Say what is true now, name the alternatives that a reader would ask about, and name the costs.
2. Write the links so that they work here on GitHub: a page of the documentation is a file (`../src/content/docs/concepts/architecture.md#design-decisions`), a file or a directory of the repository is a relative path (`../../internal/jobs/`) and another record is its file name. The site turns them into its own addresses. A page that is made at build time (the API reference, the cookbook) is not a file, so link to what it is made from.
3. Update the index, check the records and look at the result:

   ```sh
   cd docs
   node scripts/adr.mjs --write-index   # rewrites the table above
   node scripts/adr.mjs --check         # what the tests and the build hold the records to
   npm run dev                          # http://localhost:4321/concepts/decisions/
   ```

4. Open a pull request. A record is accepted by merging it as `Accepted`. One that is still being discussed is merged as `Proposed`, or stays in the pull request.

The check fails a record that is missing a section, a field or a number, that has a status it does not know, that links to a file or a heading that is not there, or whose `Supersedes` and `Superseded by` do not match. The build runs it too, so a page of the site is never made from a record that fails.

## Changing a decision

An accepted record is not rewritten to say what the code became. When a decision changes, write a new record that says why and add `- **Supersedes:** NNNN` under its status, and change the status of the old record to `Superseded by NNNN` in the same pull request. The old record stays with its reasoning, which is what somebody will want when they ask why it was ever done that way. A typo, a broken link or a fact that was wrong is corrected in place.

The statuses are `Proposed`, `Accepted`, `Rejected` (considered and turned down, with the reasons), `Deprecated` (it no longer applies and nothing replaces it) and `Superseded by NNNN`.
