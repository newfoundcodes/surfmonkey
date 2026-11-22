---
title: Element picker
description: Click the things you want on a page and get the /extract request that reads them, as JSON, as a curl command and as a surfmonkey extract command. A bookmarklet for any browser, and an extension for Chrome and Firefox that can also send the request to your server.
sidebar:
  order: 24
keywords: [element picker, bookmarklet, browser extension, chrome extension, firefox extension, css selectors, selector builder, extract, scraping, no code]
---

Most of the work of scraping a page is finding the selectors: you open the developer tools, look for what repeats, guess a selector, check it, and do it again for every value. The **element picker** does that with the mouse. You click one product, result or row, then click the values inside it (a title, a price, a link), and it writes the request of [`/extract`](/guides/scraping/#declarative-extraction) that reads them, shows what that gives on the page in front of you, and offers it as JSON, as a `curl` command and as a [`surfmonkey extract`](/reference/cli/#extract-content-and-har) command.

It reads the page and changes nothing in it. Nothing is sent anywhere, unless you press **Run on my server** in the extension.

## Get it

<p><a class="sm-button sm-button-primary sm-bookmarklet" href="/picker/bookmarklet.txt">Surfmonkey picker</a></p>

**The bookmarklet** works in any browser, with nothing to install and no permission to grant. Drag the button above to your bookmarks bar, open the page you want to read and click the bookmark; clicking the button here starts the picker on this page, which is a way to try it. The bookmark's address is the whole picker, so it is long (under 60,000 characters). Firefox keeps bookmark addresses up to 65,536 characters; a browser or a bookmark manager that cuts them shorter breaks the picker, and the extension is the answer there. If the button only opens a text file, the script of this page did not run: make a bookmark by hand and paste the text of [that file](/picker/bookmarklet.txt) as its address.

**The extension** is for Chrome and the browsers built on it, and for Firefox 140 or later. It does what the bookmarklet does, and it works on pages that [refuse bookmarklets](#what-it-cannot-do), and it adds [**Run on my server**](#run-it-on-your-server), which sends the request to your server and shows what comes back.

- [`surfmonkey-picker-chrome.zip`](/picker/surfmonkey-picker-chrome.zip)
- [`surfmonkey-picker-firefox.zip`](/picker/surfmonkey-picker-firefox.zip)

A release attaches the ones of its tag, as `surfmonkey-X.Y.Z.picker-chrome.zip`, `.picker-firefox.zip` and `.picker-bookmarklet.txt`. [`surfmonkey-picker.js`](/picker/surfmonkey-picker.js) is the script of the bookmarklet with its comments, to read before you run it. It is plain JavaScript with no dependency, and it makes no network request of its own: the one thing in it that leaves the page is the text that **Copy** puts on your clipboard.

The extensions are not signed or published in a store, so they are installed from the files.

- **Chrome, Edge, Brave.** Unzip the archive. Open `chrome://extensions` (`edge://extensions`, `brave://extensions`) and turn on *Developer mode*. Choose *Load unpacked* and pick the folder that holds `manifest.json`. Pin the button of the extension to the toolbar.
- **Firefox.** Open `about:debugging#/runtime/this-firefox`, choose *Load Temporary Add-on…* and pick the archive. Firefox forgets a temporary add-on when it quits, because it keeps only signed ones for good. Firefox Developer Edition, Nightly and ESR keep an unsigned one when `xpinstall.signatures.required` is `false` in `about:config`.

The extension asks for little. The button gives it access to the tab you pressed it in and nothing else, until you leave the page. It has no access to the sites you visit otherwise. The browser asks you once to let it reach your server, when you [save the address](#run-it-on-your-server).

## Pick

Open the page and press the button. A panel opens at the side of the page, and while it is picking, the page does not get your clicks: a link you click is picked, not followed.

1. **Click one of the things that repeat**: a product, a search result, a row. The items that look like it are outlined in green. The **Items** menu says which ones: the ones around your click, or all that look like it on the page. If nothing on the page repeats, press **The page is one item**.
2. **Click the values to read inside the item**: a title, a price, a tag. Each becomes a value with a name that the picker makes up from the page (`title`, `price`; type another one) and a note of how many items have it. `in 12 of 12 items` is what you want. A red count, `in 9 of 12 items`, means that three items do not have it, and those three give nothing. Click a value a second time to also read where it links to: that adds `url` (or `<name>_url`) with the `href`. The menu of a value says what to read: the text, `href`, `src`, `alt`, `title`, `content`, `value`, `datetime`, or the HTML. A value that appears several times in an item, like tags, offers **all N** to collect every match as a list.
3. **Look at what it gives.** The panel shows the first records that the request reads on this page.
4. **Take the request.** **Copy** copies what the tab shows.

| Tab | What it is |
| --- | --- |
| **Request** | The JSON body of `POST /api/v1/extract`. **Page** is the address the server will load (the one in your address bar, without its `#fragment`), **Limit** the most records to return, and *wait for the items* adds `waitForSelector`, so the server waits for the items to appear before it reads. |
| **curl** | The `curl` command that sends it to **Server**. With *key* ticked it sends `X-API-Key: $SURFMONKEY_API_KEY`: the key is read from your environment and is never written into the command. |
| **surfmonkey** | The [`surfmonkey extract`](/reference/cli/#extract-content-and-har) command that does the same without a server. |

For a list of books, the three tabs read:

```json
{
  "url": "https://books.example.com/catalogue/",
  "root": "article.product",
  "fields": [
    { "name": "title", "selector": "h3 a", "attribute": "title" },
    { "name": "price", "selector": "p.price_color" },
    { "name": "url", "selector": "h3 a", "attribute": "href" }
  ],
  "limit": 20,
  "waitForSelector": "article.product"
}
```

```sh
curl -sS -X POST 'http://localhost:9876/api/v1/extract' \
  -H 'Content-Type: application/json' \
  -H "X-API-Key: $SURFMONKEY_API_KEY" \
  -d '{"url":"https://books.example.com/catalogue/","root":"article.product","fields":[{"name":"title","selector":"h3 a","attribute":"title"},{"name":"price","selector":"p.price_color"},{"name":"url","selector":"h3 a","attribute":"href"}],"limit":20,"waitForSelector":"article.product"}'
```

```sh
surfmonkey extract 'https://books.example.com/catalogue/' \
  --root 'article.product' \
  --field 'title=h3 a@title' \
  --field 'price=p.price_color' \
  --field 'url=h3 a@href' \
  --wait-for-selector 'article.product' \
  --limit 20
```

The other controls:

- **Pause** hands the page back to you, to scroll, to open a menu or to go to the next tab of a list, and **Pick** picks again. `Esc` pauses, and pressing it again puts the panel away.
- **Wider** takes the item that holds the one you have. A table cell is what you click first, and **Wider** gives the row it is in.
- **Remove** drops a value, and **Start again** drops everything.
- **Move** puts the panel on the other side of the page. **Close** puts it away, and so does pressing the button again.

## Run it on your server

The extension has a page of options: right-click its button in Chrome and choose *Options*, or open *Add-ons and themes* in Firefox and the *Preferences* of the extension. Type the address of your server (`http://localhost:9876` if it runs on your machine) and, if the server wants one, an [API key](/api/authentication/). The browser asks you to let the extension reach that address when you save, and that address is the only one the extension sends anything to.

**Run on my server** then sends the request and shows the status and the first records. The extension sends it, not the page, so the page never sees the address or the key. The key stays in this browser's storage for the extension; it is not synced.

The preview of the panel is what *your* browser reads from the page you are looking at. The server loads the address itself, with its own browser and none of your cookies, so the two differ where a page depends on who is looking at it, on a login, or on something that took longer than the server waited. Run it to see what the server gets, and add a [session or cookies](/guides/sessions/) to the request when the page needs them.

## How it chooses selectors

For the items it takes the nearest element, at or above your click, that has siblings that look like it, and describes them by what a person chose to put there: a hook for tests and scripts (`data-testid`, `data-test`, `data-qa`, `data-cy`, `itemprop`), then their classes, then their tag. The list that you clicked in is the first choice, and every item on the page that looks like them the second.

For a value it lists the ways to tell the element apart inside its item on its own: its `id`, a hook, its classes, its tag and, last, the place it has among its siblings (`:nth-of-type`). It takes the first selector that finds only that element in your item and finds something in every item, and if none does, the one that finds something in the most items.

It leaves out the names that a build tool generates, which change with the next deployment (`css-1x2y3z`, `sc-…`, `jsx-…`, `emotion-…`, `svelte-…`, `astro-…`, the hash that CSS modules add as in `Card_title__3xK9Z`, other short random strings) and the classes that say what state something is in (`active`, `selected`, `is-open`). A selector made of those would work today and fail after the next release of the site. When a page offers nothing better than position, the selector is made of position, and the count under the value says how well it fits the other items. Look at that count before you trust a selector.

## What it cannot do

- **It reads your page, not the server's.** See [above](#run-it-on-your-server). The request has the address of the page, so a page that is only the way it is for you (after you logged in, after you clicked through three filters) has to be reached by the server in the same way.
- **It does not go into iframes or shadow roots.** Elements inside them cannot be picked. The request can read inside an iframe with `frameSelector`; write that part by hand.
- **Some pages refuse bookmarklets.** A page that sends a `Content-Security-Policy` that forbids inline script can stop a bookmarklet from running; Chrome does. The extension is not subject to that policy.
- **It writes selectors, not scripts.** It makes the simple form of `/extract`: a selector, an attribute and "all of them". Regular expressions, defaults, XPath and the rest of what [declarative extraction](/guides/scraping/#declarative-extraction) offers are for you to add to the request.
- **The extension is unsigned and untested outside Chrome.** The tests load it into Chrome for Testing and use it with a mouse. The Firefox build is checked with Mozilla's linter and has not been run in Firefox by the project's tests. Safari is not covered by the extension, and the bookmarklet has not been tried there.

## Building it

The picker lives in `tools/picker`: two scripts, `js/core.js` (selectors, requests, commands) and `js/ui.js` (the panel), that the bookmarklet and the extension share, and the files of the extension. `make picker` builds the bookmarklet and both extensions into `dist/picker`, with the unpacked folders to load while you change them. `make picker-test` runs the tests, which need a browser. [Development](/project/development/#the-element-picker) says how they work.
