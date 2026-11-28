# docsfeedback

The collector behind the *Was this page helpful?* buttons and the search statistics of the documentation site, and the command that reads what it kept. The site is static, so something has to take the votes; this is that something, and it is made to keep as little as it can. It loads no script of anybody else's and it is not deployed by this repository: you run it, and you point the site at it.

## What it keeps

| Event | What is kept | Where it comes from |
| --- | --- | --- |
| A vote | the day (UTC, no time of day), the path of the page, `helpful` yes or no, the language of the page, and a comment of up to 500 characters if the reader wrote one | the *Yes* and *No* buttons at the foot of a page |
| A search | the day, the words that were searched for (lower case, spaces collapsed), the language, and how many results the search showed (0 when it showed none) | the search of the site, after the reader has stopped typing |

What it does **not** keep: an address, a user agent, a cookie, a session, an identifier of any kind, or a time. Nothing in the database can tell one reader from another, or link a vote to a search. The rate limit that every public endpoint needs holds a hash of the address of the client in memory (salted with a value that is made when the process starts and is never written down), and a restart forgets it.

It also does not keep what a reader asked it not to:

- A request that carries `DNT: 1` or `Sec-GPC: 1` is answered with `204` and nothing is stored. The page does not send an event at all for such a browser; the header is a second lock.
- A search that looks like an address of e-mail, a number of six digits or more, or a key or token (a word of twenty characters or more with letters and digits in it) is answered with `204` and dropped, because the documentation tells how to use API keys and a reader may paste a real one into the search box. A comment that looks like that is dropped and the vote is kept.
- Rows older than the retention (180 days by default) are deleted when the server starts and once a day.

## Running it

```sh
go build -o docsfeedback ./tools/docsfeedback
./docsfeedback serve \
  -addr 127.0.0.1:8088 \
  -db /var/lib/docsfeedback/feedback.db \
  -origin https://surfmonkey.newfoundcodes.com
```

| Flag | Default | Meaning |
| --- | --- | --- |
| `-addr` | `127.0.0.1:8088` | Where to listen. |
| `-db` | `docsfeedback.db` | The SQLite file. It is made with the permissions of its owner alone. |
| `-origin` | `https://surfmonkey.newfoundcodes.com` | The sites whose pages may send, separated by commas (a scheme and a host, no path). A request from any other origin, or from none, is refused with `403`. |
| `-retention` | `180` | Days to keep what was sent. |
| `-rate` | `30` | Events that one client may send in a minute (it may send a third of that at once). |
| `-ip-header` | none | The header in which a proxy in front of the server puts the address of the client, for the rate limit only, for example `X-Forwarded-For` (its last value is used). Without it, the address of the connection is used, which behind a proxy is the proxy. |

Put it behind something that does TLS, since the site is served over HTTPS and a browser will not let it send to a plain address. With Caddy:

```text
feedback.example.com {
    reverse_proxy 127.0.0.1:8088
}
```

and start the server with `-ip-header X-Forwarded-For`. `GET /healthz` answers `200` when the database does.

## The API

Both endpoints take one JSON object of at most 4 KiB and answer `204`. They are for the pages of the documentation, so they answer the preflight of a browser (`OPTIONS`) for an allowed origin and set no cookie.

| Endpoint | Body |
| --- | --- |
| `POST /v1/feedback` | `{"page": "/guides/pdf/", "helpful": false, "lang": "en", "comment": "optional"}` |
| `POST /v1/search` | `{"query": "pdf margins", "results": 0, "lang": "en"}` |

A body that is not what the endpoint takes (an unknown field, a page with a query string in it, a comment of more than 500 characters) is answered with `400`, a body of more than 4 KiB with `413`, and a client that sends too much with `429` and `Retry-After`.

## Reading what was kept

```sh
./docsfeedback report -db /var/lib/docsfeedback/feedback.db -days 30
```

It lists the pages that readers found least helpful (with at least `-min-votes` votes, 3 by default), what they wrote, what they searched for most, and what they searched for and did not find. `-json` writes the same as JSON, and `-limit` is the number of lines in each list. The searches that found nothing are the most useful part: each of them is a page that is missing, or a word that the page that exists does not use.

The numbers are what the reader was shown, not what the index holds. A search counts as having found something when the results list had something in it once the search had settled, and the search box of the site (Pagefind's) can end up showing the results of a shorter word, under a message about the whole word, after fast typing. So a list of searches that found nothing is complete for what readers saw, and a lower bound for what the index would answer.

## Pointing the site at it

The page sends to the address that the site was built with. Set `DOCS_FEEDBACK_URL` for the build (in the workflow, the repository variable of the same name) to the address of the collector, for example `https://feedback.example.com`. Without it the site has no buttons and sends nothing, and nothing in the page refers to the collector. The page then sends to `${DOCS_FEEDBACK_URL}/v1/feedback` and `${DOCS_FEEDBACK_URL}/v1/search`.

The checks that use it in a browser are in `docs/scripts/site-smoke.sh`: the playground workflow builds the site with `DOCS_FEEDBACK_URL=http://127.0.0.1:39199`, builds this tool, and the script starts it on that port, uses the buttons and the search, and reads back what was kept with `report -json`. The same script drives a site that was built for another collector with a browser that says Global Privacy Control, so it sends nothing to it.

The page tells the reader what it does, and so does [the privacy page of the documentation](../../docs/src/content/docs/project/privacy.md). A change to what this tool keeps changes that page in the same commit.
