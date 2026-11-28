---
title: Using this site
description: What the documentation site does for a reader — the keyboard shortcuts, the link of every heading, the glossary links, what's new in each release, the Markdown of every page — and how each of them is built and tested.
sidebar:
  order: 5
keywords: [documentation, keyboard shortcuts, copy link, glossary, what's new, search, theme, markdown]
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

## How it is built

The decisions are in `docs/src/shortcuts/logic.js`, as functions of plain values, and tested without a browser (`npm test` in `docs/`). `mount.js` is what touches the page, and `Shortcuts.astro` renders what it works with: the dialog that lists the shortcuts and the live region, in the words of the language of the page.

`docs/scripts/site-smoke.sh` is the test of the real thing, and it is Surfmonkey testing its own documentation: the built site is served, a Surfmonkey server opens it in its browser and presses the keys (`press` steps), clicks the link of a heading and the link of a glossary term, switches the language and asserts what the page did, the same way `playground-smoke.sh` checks the *Try it* panels. The *Playground* workflow runs both on every change to the site, and `docs/scripts/site-smoke.test.mjs` checks without a browser that every request in the script is valid JSON of steps the server has.

The glossary links come from a plugin of the Markdown processor, `docs/src/plugins/glossary-links.mjs`, and `docs/src/glossary.mjs`, which reads the glossary page into the list of terms it works from; the tests run without Astro, and one holds every term of the real glossary to being found in its own words. `docs/src/changelog.mjs` and `docs/scripts/whats-new.mjs` read the changelog and write the *What's new* page, with tests of their own and one of the repository's real changelog. The release feed reads the changelog through the same module, so the page and the feed cannot disagree about a release.
