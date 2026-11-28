---
title: Translating the documentation
description: How the documentation is translated (Spanish is the first language), what a translator keeps and changes, what the checks hold a translation to, and how to add a page or a language.
sidebar:
  order: 6
keywords: [translation, i18n, internationalisation, spanish, español, localisation, language switcher]
---

The documentation is written in English. Spanish is the first translation, and the site is built so that adding a page, or another language, is a change to files rather than to code. The language switcher in the header (the translate icon, and the menu of a narrow screen) goes from a page to the same page in the other language.

## How the languages are served

English is at the root of the domain (`/guides/screenshots/`) and each translation under its code (`/es/guides/screenshots/`). A translated page is a file of `docs/src/content/docs/<code>/` with the path and the name of the English page it translates: `docs/src/content/docs/es/getting-started/quick-start.md` is the Spanish `getting-started/quick-start.md`.

A page that is not translated yet is still there under the language. Starlight serves the English text at `/es/…`, in a page whose header, sidebar and footer are in Spanish, with a notice on top that says the page is not available in the language yet, so every link of a translated page works and a reader never lands on a 404 for being Spanish. Such a page is, for everything that reads the head of the page, the English page: its canonical address is the English one, it lists no alternate languages, its Markdown alternate is the English Markdown and its structured data says `en`. A translated page and its English page list each other as alternates (`hreflang`), and the sitemap (`/sitemap.xml`) says it for the pairs that exist. Search has one index per language, so a search made on a Spanish page finds the Spanish pages and, where there is none, the English text under `/es/`.

What is not in the translation, and why:

| What | Why |
| --- | --- |
| The API reference, the reference catalogues, the cookbook and the project pages | They are generated from `openapi.json`, `reference.json`, the examples and the files of the repository; their words are the ones of the API. They are served under `/es/` as pages that are not translated. |
| The *Try it* panels | Their labels are the names of the fields of the API. |
| `llms.txt`, `llms-full.txt` and the OpenAPI document | They are for programs, in English. The Spanish pages are still mirrored as Markdown (`/es/getting-started/quick-start.md`). |
| The 404 page | There is one, in English, because the host serves one file for every address. |
| The changelog and the release notes | They are the repository's files. |

## Translating a page

1. Copy the English page to the same path under the language: `docs/src/content/docs/getting-started/first-requests.md` → `docs/src/content/docs/es/getting-started/first-requests.md`. Keep the front matter keys, translate `title` and `description`, and keep `sidebar` as it is, so the page stands where the English one does. A value with a colon or a `#` in it has to be in quotes, because YAML takes them for syntax.
2. Translate the prose. Leave the code as it is: a request, a response, a command, a file name, the name of a field or of an error code is what the program says, and a reader copies it.
3. Write the links to pages of the site with the language in them: `/es/guides/sessions/`, not `/guides/sessions/`. A link to a page that is not translated yet is right all the same, since the page is there in English. A link to a file (`/openapi.json`) has no language.
4. Run the check and record that the translation is made from the current English page:

   ```sh
   cd docs
   node scripts/i18n.mjs --check
   node scripts/i18n.mjs --sync es/getting-started/first-requests
   ```

The check, which `npm test` runs too, fails a translation when:

- a code block is missing, added, in another language, or is not the code of the English page. The comments of a block are the translator's, and so is the title of its frame; a diagram (`mermaid`) may be relabelled but not dropped. This is also why `docs/scripts/verify-examples.mjs` runs the English pages only: the examples of a translation are the examples it runs;
- there are not as many headings of each level, so a section is not dropped;
- the `sidebar` or the `template` of the front matter is not the English one, or the title or the description is missing or is not valid YAML;
- a link to a page of the site leaves the language;
- the translation has no English page.

It only warns when the English page has changed since the translation was made from it. A translation records that in `sourceDigest`, the digest of the title, the description and the body of the English page it was made from; `--sync` writes it, and the *Playground* workflow, which builds the site for every change to it, prints the state of the translations (how many pages, which are stale) in the summary of its run. A warning is for a person to read, not for a build to fail on, so that a change to an English page does not stop on a language its author may not read; `--strict` makes the warnings failures for whoever wants them to be.

## The words of the components

The words of the header, the footer, the page menu, the landing page and the rest of what the site draws itself are in `docs/src/content/i18n/<code>.json`, as `sm.*` keys, next to the words that Starlight brings for its own components (the search box, the table of contents, the notice of a page that is not translated), which it has in Spanish. `en.json` is the list of keys. A component asks for a word with `Astro.locals.t('sm.nav.documentation')`, so a key that is not in `en.json` is a type error; the check holds `es.json` to the same keys, the same `{{placeholders}}` and the same markup, refuses a translation that is the English text unless the word is the same in every language (`API`), and fails on a key that no component uses. The labels of the sidebar groups are read from the same file by `astro.config.mjs`.

## Adding a language

1. Add the language to `TRANSLATIONS` in `docs/src/i18n.mjs`: the code that is the first segment of its addresses, the name of the language in itself for the switcher, and its `lang`.
2. Write `docs/src/content/i18n/<code>.json` with every key of `en.json`.
3. Translate pages as above. Start with the landing page (`index.mdx`, whose components and figures are shared) and the pages of *Getting started*.
4. Look at the pages in a browser. `docs/scripts/site-smoke.sh` checks the language that exists, and a check for a new one is a few lines of its `language` request.

Nothing else is a list of languages: the Starlight configuration, the header, the sitemap, the Markdown mirror, the route data, the example verifier and the checks read `i18n.mjs`.

## Vocabulary of the Spanish translation

A term is translated the same way on every page, so that a reader who searches for one finds the others.

| English | Spanish | Note |
| --- | --- | --- |
| browser pool | grupo de navegadores | |
| browser context, session, page | contexto de navegador, sesión, página | a page is a tab |
| slot (of the pool) | hueco | |
| request, response | petición, respuesta | |
| header (HTTP) | cabecera | an element `<h1>` is an *encabezado* |
| screenshot | captura de pantalla | |
| scraping, scraper | extracción de datos, extractor | |
| job | trabajo | |
| rate limit | límite de tasa | |
| tenant | inquilino (*tenant*) | the first time on a page |
| endpoint, webhook, token, viewport, user agent | not translated | |
| (binary) *slim* | ligero (*slim*) | the first time on a page |
