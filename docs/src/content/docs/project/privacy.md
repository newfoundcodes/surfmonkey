---
title: Privacy
description: What the documentation site collects — nothing, unless it was built for a feedback collector — what the "Was this page helpful?" buttons and the search statistics send then, what is kept and for how long, and how a browser that says not to track is treated.
sidebar:
  order: 7
keywords: [privacy, analytics, feedback, cookies, do not track, global privacy control, search statistics, tracking]
---

The documentation sets no cookie, runs no analytics and loads no script, font, image or style from anybody else: every file of a page comes from the site. The search runs in your browser, on an index that is one of the files of the site, so what you search for does not leave it. Your browser's own storage keeps a few things for you, and nothing but the page that wrote them reads them: the theme you chose, the scroll position of the sidebar and, in the *Try it* panel of an endpoint page, the address of the server you typed, your API key (for that tab only) and the ids of the session and page it opened. The panel sends a request when you press *Send*, to the server you entered, and the site does not see it. A few links go to other sites, such as *Open in ChatGPT*, *Open in Claude* and GitHub, and do nothing until you follow them.

The site is hosted on GitHub Pages, so GitHub sees the requests for its pages as any host does and keeps what [its privacy statement](https://docs.github.com/en/site-policy/privacy-policies/github-general-privacy-statement) says. Nothing here changes that.

## Feedback and search statistics

The maintainers want to know which pages do not help and what readers look for and do not find, and a static site cannot tell them. So a build of the site can be pointed at a small collector of its own, [`tools/docsfeedback`](https://github.com/newfoundcodes/surfmonkey/tree/main/tools/docsfeedback), by setting `DOCS_FEEDBACK_URL` for the build. A site that was built without it, which is every build until someone sets it, has no buttons and sends nothing; you can tell by the foot of a page, which has no *Was this page helpful?* in it.

When it was built for a collector, two things happen, and only then:

- **The buttons.** At the foot of a page, *Yes* and *No* send the path of the page, the answer and the language of the page. A *No* asks what was missing or wrong, which you may leave empty; what you write is sent only when you press *Send*. If you press *No* and leave the page without answering, the *No* is sent and what you had typed is not.
- **The search.** When you have stopped typing in the search box for a moment and the results have appeared, the words you searched for and the number of results that were shown are sent, so that a search that shows nothing can be told from one that does. At most five searches are sent from a visit to a page, never the same words twice.

Each goes to the collector in one request, with no cookie and no `Referer` header. The collector keeps, for each, the **day** (not the time), what was sent, and nothing about who sent it: no address, no user agent, no identifier, nothing that tells one reader from another or a vote from a search. The server does see the address of your connection, as every server does; it uses it for one thing, to stop a client from sending more than thirty events a minute, and for that it holds a salted hash of it in its memory, which a restart forgets. It is never written to the database or to a log.

The collector drops what it should not have been sent. A search that has an address of e-mail in it, a number of six digits or more, or a long word that mixes letters and digits, which is what a key or a token looks like (the documentation talks about API keys, and a real one can be pasted into a search box by mistake), is not kept, and neither is a comment like that; the vote it came with is. Please do not write personal data in a comment. Everything is deleted when it is 180 days old, which is the default of the collector; whoever runs one can change it.

### If your browser says not to track

A browser that sends **Do Not Track** or **Global Privacy Control** gets no buttons, and the search sends nothing: the page checks before it shows or sends anything. The collector looks at the same two headers on every request and keeps nothing from one that has either, so a page that was changed to send anyway would still not be kept. If you would like to tell the maintainers that a page did not help and you have asked your browser not to track you, [an issue](https://github.com/newfoundcodes/surfmonkey/issues/new/choose) does the same.

### What the maintainers see

A list, from the command that reads the collector's file: the pages with the lowest share of *Yes*, the comments, the searches that were made most, and the searches that showed nothing. There is no per-reader view because there is no reader in the data.

## Running your own

A fork that publishes its own copy of the site can run the collector itself or leave it out. [The collector's README](https://github.com/newfoundcodes/surfmonkey/tree/main/tools/docsfeedback#readme) says how to run it, what to put in front of it and how to read it, and `DOCS_FEEDBACK_URL` is the only setting of the site. This page and the collector are changed together: a change to what the collector keeps changes this page in the same commit.
