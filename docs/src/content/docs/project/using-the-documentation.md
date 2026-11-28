---
title: Using this site
description: What the documentation site does for a reader — the keyboard shortcuts, the link of every heading, the glossary links, what's new in each release, the version list, the feedback buttons, printing and the PDF of the whole documentation, the Markdown of every page — and how each of them is built and tested.
sidebar:
  order: 5
keywords: [documentation, keyboard shortcuts, copy link, glossary, what's new, versions, search, theme, markdown, print, pdf, handbook, feedback, privacy]
---

The pages are plain HTML with a little script on top. Everything below works without an account, without cookies and without a request to a third party; each part has a test that runs in CI.

## Keyboard shortcuts

| Key | What it does |
| --- | --- |
| <kbd>/</kbd> | Opens the search and puts the cursor in its field |
| <kbd>[</kbd> | Goes to the previous page of the section, the one that the *Previous* link at the foot of the page names |
| <kbd>]</kbd> | Goes to the next page, the *Next* link |
| <kbd>t</kbd> | Switches between the light and the dark theme, and remembers it |
| <kbd>?</kbd> | Lists these shortcuts |
| <kbd>Ctrl</kbd> + <kbd>K</kbd> (<kbd>⌘</kbd> + <kbd>K</kbd> on a Mac) | Opens the search, as it does on every Starlight site |

A shortcut is not taken when a modifier key is held (the browser has <kbd>Ctrl</kbd> + <kbd>T</kbd> for a tab), while you type in a field, a text area or anything that takes text, while a dialog is open (the search and the list of shortcuts are dialogs), or while a key is held down. <kbd>AltGr</kbd> is not a modifier here, because some keyboard layouts type <kbd>[</kbd> and <kbd>]</kbd> with it. Screen readers are told which theme <kbd>t</kbd> chose, and the search button announces <kbd>/</kbd> as its shortcut.

## Copying the link of a heading

Every heading has a small link icon that shows when you point at it or tab to it. Following it goes to the heading, as it always did, and now the address (the page and the heading, without a query string that a campaign may have added) is also on the clipboard, with *Link copied* beside the icon and in the live region that screen readers read. When the browser does not let the page write to the clipboard, which it does not on an unencrypted address that is not `localhost`, the page falls back to the old way of copying, and says *Could not copy the link* when that fails as well.

## Language

The translate icon in the header (in the menu of a narrow screen) changes a page into the same page in the other language; Spanish is the first. A page that is not translated yet is shown in English under the language, with a notice, so no link of a translated page is dead. The keyboard shortcuts, the page menu and the other words that the site draws itself follow the language. [Translating the documentation](/project/translating/) says which pages are translated and how to add one.

## Glossary links

The first time a page uses a term of the [glossary](/reference/glossary/) (browser slot, TTL, `waitUntil`), the words are a link to its entry. The link has a dotted underline and the colour of the text around it, so that a page with several of them still reads as prose, and the entry it lands on is marked while it is the target of the address. Only the first use on a page is linked. Code, headings and the header cells of tables are never linked, and neither is a term that a heading of the page names, the page being about it. A word that is common but means something particular here (page, session) is defined in the glossary and is not linked from anywhere.

## What's new

[What's new](/project/whats-new/) lists the highlights of each release, newest first, with its date, the browser it embeds and links to its notes and to the [changelog](/project/changelog/) for everything else. The page is made from `CHANGELOG.md` at every build, so no one has to keep it up to date; [how highlights are written](/project/release-process/#highlights) is in the release process. To hear of a release when it ships, follow the [release feed](/feed.xml).

## Versions

From the first release on, the header has a *Version* list (the menu has it on a phone): the root of the site is the development documentation, built from `main`, and each release has its documentation at `/v1/`, `/v2/`, … as it was when the release was made. Choosing a version takes you to the same page in it, or to its first page when it does not have that page, and `/latest/…` always goes to the newest release. Until there is a release the list is not shown. [Versions of the documentation](/project/versions/) says which releases get a version and how the site is put together.

## Feedback

When the site is built for a collector (`DOCS_FEEDBACK_URL`), the foot of a page asks *Was this page helpful?*, and the search reports what it was asked for and whether it showed anything. Both are first-party: one request to the collector of the project, no script of anybody else's, no cookie, no address kept, and nothing at all for a browser that says Do Not Track or Global Privacy Control. A build without the setting has neither buttons nor requests. [Privacy](/project/privacy/) says exactly what is sent, what is kept and for how long.

## Printing and the handbook

A page prints as a page of paper, not as a picture of the screen. Paper gets the light palette whatever theme the screen is in, and leaves out what only works on a screen: the header, the sidebar, the footer, the copy buttons and the link of a heading. A closed disclosure is open, because a reader of paper cannot open it. A link that leaves the site is followed by its address, because a reader of paper cannot click it. A table is as wide as the sheet and says its columns again on the next sheet, a diagram stays on one sheet (a tall one is drawn smaller to do so), and a heading stays with what follows it. Code keeps its dark panels, also when the print dialog has *Background graphics* switched off.

The whole documentation is also one book, the <a href="/surfmonkey-handbook.pdf" data-astro-prefetch="false">handbook</a>: a PDF of some 600 A4 sheets and 30 MB, in English. It has a cover, a table of contents with page numbers, the parts and chapters of the sidebar in their order (and as bookmarks), links between chapters that stay inside the file, and the tags that a screen reader needs. The generated reference of each endpoint (the pages that start at [System](/api/endpoints/system/)) is not in it, because it is the [OpenAPI document](/openapi.json) in another form, and a link to one of those pages goes to the site. The handbook is made at every build of the site from the pages of that build, and its cover says when. Surfmonkey prints it, as [Generate a PDF](/guides/pdf/) shows for any page.

## How it is built

The decisions are in `docs/src/shortcuts/logic.js`, as functions of plain values, and tested without a browser (`npm test` in `docs/`). `mount.js` is what touches the page, and `Shortcuts.astro` renders what it works with: the dialog that lists the shortcuts and the live region, in the words of the language of the page.

`docs/scripts/site-smoke.sh` is the test of the real thing, and it is Surfmonkey testing its own documentation: the built site is served, a Surfmonkey server opens it in its browser and presses the keys (`press` steps), clicks the link of a heading and the link of a glossary term, switches the language and asserts what the page did, the same way `playground-smoke.sh` checks the *Try it* panels. The *Playground* workflow runs both on every change to the site, and `docs/scripts/site-smoke.test.mjs` checks without a browser that every request in the script is valid JSON of steps the server has.

The glossary links come from a plugin of the Markdown processor, `docs/src/plugins/glossary-links.mjs`, and `docs/src/glossary.mjs`, which reads the glossary page into the list of terms it works from; the tests run without Astro, and one holds every term of the real glossary to being found in its own words. `docs/src/changelog.mjs` and `docs/scripts/whats-new.mjs` read the changelog and write the *What's new* page, with tests of their own and one of the repository's real changelog. The release feed reads the changelog through the same module, so the page and the feed cannot disagree about a release.

The version list is `src/components/VersionSwitcher.astro`, which renders the list of the version of the build (hidden), and `src/versions/`: `config.mjs` (which version a build is, from `DOCS_VERSION`, `DOCS_VERSIONS` and `SITE_BASE`), `logic.js` (what a manifest has to look like, what the list shows and where a choice goes, as functions of plain values with `logic.test.mjs`) and `mount.js` (reads `versions.json`, fills the lists, looks for the page in the other version and goes). `tools/docsversions` puts the site together, and `docs/scripts/site-smoke.sh` uses the list on an assembled site; [Versions of the documentation](/project/versions/#what-is-checked) has the rest.

The feedback buttons and the search statistics are `src/components/Feedback.astro`, `src/feedback/logic.js` (what is sent, to whom and when: the address of the collector, Do Not Track, the rules about what looks private, the steps of the buttons, when a search has settled) and `mount.js`, which sends. Like the shortcuts, the decisions are tested without a browser (`logic.test.mjs`). The collector is `tools/docsfeedback`, a Go program with its own tests that keeps a SQLite file and applies the privacy rules a second time, so a page that was changed to send more would not get it kept; its README says how to run it and read it. Nothing in `Feedback.astro` renders unless `DOCS_FEEDBACK_URL` is a valid address, so the default site has no trace of it. What the page does with the search box of the site (Pagefind's) depends on its markup, so `docs/scripts/site-smoke.sh` is where it is held: the playground workflow builds the site for a collector on the machine, starts the real collector, uses the buttons and a search in a real browser and reads back what the collector kept, and a browser that says Global Privacy Control is shown nothing and sends nothing.

The handbook is made after `astro build` by `docs/scripts/handbook.mjs`, from the HTML that the build wrote and not from the Markdown, so that it has what the site has: the code frames, the tables, the diagrams and the colours. It cuts the article of every page out of its HTML, gives the ids of each chapter a prefix so that the ids of two chapters cannot meet, makes the links between chapters point into the one file, and puts the chapters in the order of the sidebar behind a cover and a contents page. A static server on the machine gives Chrome that page and the files of the site, and a Surfmonkey server prints it with `/pdf`, with `outline` and `tagged` on (Chrome writes the bookmarks only for a tagged PDF). `SURFMONKEY` is the binary of a server to start for the run and `SURFMONKEY_URL` one that already runs on the machine; with neither, the build goes on and says that the handbook is left out, and with `DOCS_HANDBOOK_REQUIRE=1`, which the published build sets, it fails instead.

Chrome does not do `target-counter`, so a contents page cannot know its page numbers. The book is printed, its bookmarks say on which page each chapter starts, and it is printed again with those numbers on the contents page; the numbers are held to the bookmarks of the second print. The print waits until every diagram is drawn, and a diagram that Mermaid could not read, which it shows as a message about its own error, fails the build with the address of the page that has it. `node scripts/handbook.mjs --check` holds the file to what a build promises (the title, the tags, a bookmark for every chapter in order, a size under 60 MB). `docs/src/styles/print.css` is the stylesheet of paper. It keeps a copy of the light palette, because a stylesheet of the print media has no theme attribute to read, and `docs/src/print.test.mjs` fails when a token is not the same as in `theme.css`. `handbook.test.mjs` and `print.test.mjs` run without a browser (`npm test`); the one test that prints a real book runs when `SURFMONKEY` or `SURFMONKEY_URL` is set.
