#!/usr/bin/env node
/**
 * The handbook: the documentation in the order of its sidebar, as one PDF that Surfmonkey's own /pdf prints.
 *
 *   node scripts/handbook.mjs                 print dist/surfmonkey-handbook.pdf from the built site (run it after `astro build`)
 *   node scripts/handbook.mjs --list          list the chapters in order and stop
 *   node scripts/handbook.mjs --html FILE     write the page that would be printed to FILE and stop
 *   node scripts/handbook.mjs --check         hold dist/surfmonkey-handbook.pdf to what the build promises
 *   node scripts/handbook.mjs --require       fail when there is no server to print with (DOCS_HANDBOOK_REQUIRE=1 does the same)
 *   node scripts/handbook.mjs --with-endpoints  put the generated endpoint reference in too (DOCS_HANDBOOK_ENDPOINTS=1)
 *
 * What it prints is made from the pages that `astro build` wrote, not from the Markdown: the page of every chapter (the
 * title, the lead and the article, with the diagrams, the code frames, the tables and the colours of the site) is cut
 * out of its HTML, the ids and the links of the chapters are made to point into the one document, and the pieces are
 * put behind a cover and a table of contents. A static server on this machine gives Chrome that page and the files of
 * the site (the style sheets, the fonts, the images, the script that draws the diagrams), and a Surfmonkey server prints
 * it with `outline` and `tagged` on, so that the bookmarks of the PDF are the headings of the book and the file is
 * readable by a screen reader.
 *
 * The table of contents has page numbers, which a page cannot know (Chrome does not do `target-counter`). So the book
 * is printed, the bookmarks of that PDF say on which page each chapter starts, and it is printed again with those
 * numbers; the bookmarks of the second PDF are held to the numbers that it shows, and a book whose numbers moved is
 * printed once more (the contents page does not change in length, so that is not expected).
 *
 * The generated endpoint reference (/api/endpoints/…, some 1,200 sheets of tables that /openapi.json says better) is
 * left out unless --with-endpoints says otherwise; links to it point to the page online.
 *
 * Which server prints: SURFMONKEY_URL (one that runs on this machine and may reach 127.0.0.1) or SURFMONKEY, the binary
 * of one to start for the run (see surfmonkey-server.mjs). With neither, the run says so and leaves the book out, unless
 * a server is required, because a build on a machine without Surfmonkey is still a build of the site.
 *
 * Exit status: 0 when there is nothing to fail, 1 when --check fails, 2 when the run could not be made.
 */
import { existsSync, mkdirSync, readFileSync, renameSync, rmSync, statSync, writeFileSync } from 'node:fs';
import http from 'node:http';
import https from 'node:https';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { select, selectAll } from 'hast-util-select';
import { toHtml } from 'hast-util-to-html';
import { toString } from 'hast-util-to-string';
import { PDFArray, PDFDict, PDFDocument, PDFHexString, PDFName, PDFRef, PDFString } from 'pdf-lib';
import rehypeParse from 'rehype-parse';
import { unified } from 'unified';
import { SKIP, visit } from 'unist-util-visit';
import { siteOf } from './og-images.mjs';
import { withServer } from './surfmonkey-server.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const docs = path.resolve(here, '..');
export const DIST_DIR = path.join(docs, 'dist');
export const FILE_NAME = 'surfmonkey-handbook.pdf';
export const STYLE_FILE = path.join(here, 'handbook.css');
export const PRINT_STYLE_FILE = path.join(docs, 'src', 'styles', 'print.css');

/** The page that the static server answers to Chrome with; no page of the site has this name. */
const BOOK_PATH = '/__handbook__.html';

/** The pages that the book leaves out unless it is asked for: the generated reference of every endpoint. */
export const ENDPOINT_PAGES = /^\/api\/endpoints\//;

/** The name that the book goes by on its cover and in the properties of the PDF. */
export const TITLE = 'Surfmonkey handbook';
const AUTHOR = 'Nathanne Isip';

/**
 * The server that a run starts: it opens the book from this machine and nothing else, so that loopback is the one
 * address of its policy, and a page of a book that is thousands of sheets long is given the time that it takes.
 */
export const SERVER_CONFIG = `# The server that scripts/handbook.mjs starts to print the handbook.
server:
  host: 127.0.0.1
  requestTimeout: 15m # a book of a thousand sheets is some minutes of work
limits:
  maxOperationTimeout: 20m
  maxResponseBodyBytes: 67108864 # the book is held in memory for its page count and metadata, and may be 60 MiB
browser:
  noSandbox: true # the runners do not let Chrome make its own sandbox, and the book is made of this site's own pages
  proxy: direct:// # no proxy of this machine reaches the static server, which is on it
security:
  urlPolicy:
    allowLocalhost: true
    blockPrivateNetworks: true
    allowedHosts:
      - 127.0.0.1
      - localhost
`;

/** How long a print may go without an answer, in the same unit as the server's own limit. */
const PRINT_BUDGET_MS = 15 * 60_000;

/** How long the diagrams of the book have to be drawn before the page calls the book failed. */
const DIAGRAM_BUDGET_MS = 120_000;

/** The width of the text of a sheet: A4 less 16 mm on each side is 178 mm, 673 CSS pixels. The page is laid out at it before it is printed, so that what is measured (the diagrams) is what is printed. */
export const SHEET_WIDTH_PX = 673;

/** Whether a variable of the environment is on: set, and not `0`, `false`, `no` or empty. */
const switchedOn = (value) => value !== undefined && !['', '0', 'false', 'no'].includes(String(value).trim().toLowerCase());

/* ---------------------------------------------------------------------------
 * Paths, names and the HTML of a page
 * ------------------------------------------------------------------------ */

const parser = unified().use(rehypeParse);
export const parse = (html) => parser.parse(html);

/**
 * A text without its spaces. Chrome writes the bookmark of a heading from the lines that it was set in, and the space at
 * which a line broke is not on either of them, so "with JavaScript" can be a bookmark of "withJavaScript".
 */
const squash = (text) => String(text).replace(/\s+/g, '');

/** The words of a node, on one line. */
const words = (node) => (node ? toString(node).replace(/\s+/g, ' ').trim() : '');

const classes = (node) => [].concat(node?.properties?.className ?? []).map(String);
const hasClass = (node, name) => classes(node).includes(name);

/** The path of a page of the site, without the base path, with a slash on both ends: `/guides/pdf/`. */
export function sitePath(pathname, base = '') {
  let p = pathname.split(/[?#]/, 1)[0];
  if (base && (p === base || p.startsWith(`${base}/`))) p = p.slice(base.length);
  if (!p.startsWith('/')) p = `/${p}`;
  return p.endsWith('/') ? p : `${p}/`;
}

/** The id of the chapter of a page: `/guides/pdf/` is `guides-pdf`. */
export const chapterId = (pagePath) => pagePath.replace(/^\/+|\/+$/g, '').replace(/[^A-Za-z0-9]+/g, '-').toLowerCase() || 'home';

const escapeHtml = (text) => String(text).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

/* ---------------------------------------------------------------------------
 * The sidebar: which pages, and in which order
 * ------------------------------------------------------------------------ */

/**
 * The pages of the sidebar of a built page, in its order, each with the group that it is in (`part`: a top-level group
 * of the sidebar) and the one inside that (`group`, when there is one). A link that leaves the site is not a page.
 */
export function readSidebar(tree, { base = '' } = {}) {
  const list = select('ul.top-level', tree);
  if (!list) throw new Error('the page has no sidebar (ul.top-level), so there is no order for the chapters');
  const out = [];
  const items = (ul) => (ul.children ?? []).filter((child) => child.type === 'element' && child.tagName === 'li');

  function walk(ul, part, group) {
    for (const li of items(ul)) {
      const details = (li.children ?? []).find((child) => child.type === 'element' && child.tagName === 'details');
      if (details) {
        const label = words(select('summary', details));
        const inner = (details.children ?? []).find((child) => child.type === 'element' && child.tagName === 'ul');
        if (!inner) continue;
        if (!part) walk(inner, label, '');
        else walk(inner, part, group ? `${group} · ${label}` : label);
        continue;
      }
      const link = (li.children ?? []).find((child) => child.type === 'element' && child.tagName === 'a');
      const href = link?.properties?.href;
      if (typeof href !== 'string' || !href.startsWith('/') || href.startsWith('//')) continue;
      if (!part) throw new Error(`the sidebar has a page outside its groups (${href}); the handbook is made of groups`);
      out.push({ path: sitePath(href, base), part, group });
    }
  }
  walk(list, '', '');
  return out;
}

/** A built page to read the sidebar from: any page of the documentation has the same one. */
export function sidebarOf(dist, { base = '' } = {}) {
  for (const candidate of ['/getting-started/introduction/', '/guides/screenshots/']) {
    const file = pageFile(dist, candidate);
    if (existsSync(file)) return readSidebar(parse(readFileSync(file, 'utf8')), { base });
  }
  throw new Error(`there is no page to read the sidebar from in ${dist}; run astro build first`);
}

export const pageFile = (dist, pagePath) => path.join(dist, ...pagePath.split('/').filter(Boolean), 'index.html');

/* ---------------------------------------------------------------------------
 * A chapter: what is cut out of a page
 * ------------------------------------------------------------------------ */

/**
 * What a built page gives the book: its title and lead, its article as a tree, the style sheets and the styles that the
 * page needs and the scripts of its own that draw something (a module with `.sm-mermaid .mermaid` in it).
 */
export function readChapter(dist, entry) {
  const file = pageFile(dist, entry.path);
  if (!existsSync(file)) throw new Error(`${entry.path}: there is no ${path.relative(dist, file)}; the sidebar names a page that was not built`);
  const tree = parse(readFileSync(file, 'utf8'));
  const header = select('header.sm-page-header', tree);
  const article = select('.sl-markdown-content', tree);
  if (!header || !article) throw new Error(`${entry.path}: the page has no header.sm-page-header or no .sl-markdown-content, so it is not an article`);
  const title = words(select('h1', header));
  if (!title) throw new Error(`${entry.path}: the page has no title`);

  const styleSheets = selectAll('link[rel~="stylesheet"]', tree).map((link) => ({ href: String(link.properties.href), media: link.properties.media ? String(link.properties.media) : '' }));
  const styles = selectAll('style', tree).map((style) => toString(style));
  const scripts = selectAll('script[type="module"][src]', tree).map((script) => String(script.properties.src));
  return { ...entry, id: chapterId(entry.path), title, lead: words(select('p.sm-lead', header)), article, styleSheets, styles, scripts };
}

/** Takes every node of `tree` for which `test(node)` holds out of it, and gives them back. */
function takeOut(tree, test) {
  const taken = [];
  visit(tree, 'element', (node, index, parent) => {
    if (!parent || index === undefined || !test(node, parent)) return undefined;
    parent.children.splice(index, 1);
    taken.push(node);
    return [SKIP, index];
  });
  return taken;
}

/** Code in a table cell that is longer than this gets places to break at (see `breakable`). */
const LONG_CODE = 14;

/**
 * The text nodes of `value` with a `<wbr>` after every dot, underscore, hyphen, slash and colon, so that a long name in a
 * narrow column wraps at its parts (`SURFMONKEY_SERVER_` and `WRITE_TIMEOUT`) and not at any letter. A short text stays one node.
 */
export function breakable(value) {
  if (value.length <= LONG_CODE) return [{ type: 'text', value }];
  const nodes = [];
  for (const part of value.split(/(?<=[._\-/:])/)) {
    if (part === '') continue;
    if (nodes.length > 0) nodes.push({ type: 'element', tagName: 'wbr', properties: {}, children: [] });
    nodes.push({ type: 'text', value: part });
  }
  return nodes;
}

/** The tabs of a page are one panel after the other on paper, each with its label above it. */
function openTabs(article) {
  visit(article, 'element', (node) => {
    if (node.tagName !== 'starlight-tabs') return;
    const labels = new Map();
    for (const tab of selectAll('[role="tab"]', node)) labels.set(String(tab.properties.id ?? ''), words(tab));
    const panels = selectAll('[role="tabpanel"]', node);
    takeOut(node, (child) => child.tagName === 'starlight-tabs-restore' || hasClass(child, 'tablist-wrapper'));
    node.tagName = 'div';
    node.properties = { className: ['sm-tabs'] };
    for (const panel of panels) {
      const label = labels.get(String(panel.properties.ariaLabelledBy ?? ''));
      delete panel.properties.hidden;
      delete panel.properties.ariaLabelledBy;
      panel.properties.className = [...classes(panel), 'sm-tab-panel'];
      if (label) panel.children.unshift({ type: 'element', tagName: 'p', properties: { className: ['sm-tab-label'] }, children: [{ type: 'text', value: label }] });
    }
  });
}

/**
 * Makes the article of a chapter fit a book: what only works on a screen goes (the scripts, the anchor icons of the
 * headings, the copy buttons, the "Try it" panels), every heading is one level lower so that the title of the chapter
 * is the heading above them, a closed disclosure is open and an image does not wait to be scrolled to. Returns the
 * style sheets and the styles that the article carried with it, which the book needs once.
 */
export function prepareArticle(article) {
  const carried = takeOut(article, (node) => ['script', 'style', 'link'].includes(node.tagName));
  takeOut(article, (node) => hasClass(node, 'sl-anchor-link') || hasClass(node, 'sm-tryit') || (node.tagName === 'div' && hasClass(node, 'copy')));
  openTabs(article);
  for (const code of selectAll('td code, th code', article)) {
    code.children = code.children.flatMap((child) => (child.type === 'text' ? breakable(child.value) : [child]));
  }

  visit(article, 'element', (node) => {
    const level = /^h([1-5])$/.exec(node.tagName)?.[1];
    if (level) node.tagName = `h${Number(level) + 1}`;
    const wrapper = classes(node).find((name) => /^level-h[1-5]$/.test(name));
    if (wrapper) node.properties.className = classes(node).map((name) => (name === wrapper ? `level-h${Number(wrapper.slice(7)) + 1}` : name));
    if (/^h[1-6]$/.test(node.tagName)) {
      visit(node, 'text', (text) => {
        text.value = text.value.replace(/\s+/g, ' ');
      });
    }
    if (node.tagName === 'details') node.properties.open = true;
    if (node.tagName === 'img') {
      delete node.properties.loading;
      delete node.properties.decoding;
    }
  });
  return {
    styleSheets: carried.filter((node) => node.tagName === 'link' && /stylesheet/.test([].concat(node.properties.rel ?? []).join(' '))).map((link) => ({ href: String(link.properties.href), media: link.properties.media ? String(link.properties.media) : '' })),
    styles: carried.filter((node) => node.tagName === 'style').map((style) => toString(style)),
  };
}

/** The ids that an article defines. */
export const idsOf = (article) => new Set(selectAll('[id]', article).map((node) => String(node.properties.id)));

/* ---------------------------------------------------------------------------
 * The links and the ids of a chapter, made to point into the one document
 * ------------------------------------------------------------------------ */

const ID_LISTS = ['ariaLabelledBy', 'ariaDescribedBy', 'ariaControls', 'htmlFor', 'headers'];

/**
 * Gives every id of the chapter the chapter's id for a prefix (`guides-pdf--outline`) and points every link that stays
 * inside the book to where it goes now: a page that is a chapter becomes `#guides-pdf`, a place on it `#guides-pdf--outline`,
 * a place that is not there the start of the chapter. A link to a page that the book does not have becomes the whole
 * address of that page, so that it is a link out of the PDF and not a dead one. `chapters` maps a path to its chapter.
 */
export function relink(chapter, chapters, { site, base }) {
  const own = chapter.ids;
  const prefix = (id) => `${chapter.id}--${id}`;
  const origin = new URL(site).origin;
  const pageUrl = new URL(`${base}${chapter.path}`, `${origin}/`);

  visit(chapter.article, 'element', (node) => {
    const properties = node.properties ?? {};
    if (typeof properties.id === 'string' && properties.id) properties.id = prefix(properties.id);
    for (const name of ID_LISTS) {
      if (properties[name] === undefined) continue;
      const list = Array.isArray(properties[name]) ? properties[name] : String(properties[name]).split(/\s+/);
      properties[name] = list.map((id) => (own.has(id) ? prefix(id) : id));
    }
    if (node.tagName !== 'a' || typeof properties.href !== 'string') return;

    const href = properties.href;
    if (href.startsWith('#')) {
      const id = decodeURIComponent(href.slice(1));
      properties.href = id && own.has(id) ? `#${prefix(id)}` : `#${chapter.id}`;
      return;
    }
    let target;
    try {
      target = new URL(href, pageUrl);
    } catch {
      return;
    }
    if (!/^https?:$/.test(target.protocol)) return;
    if (target.origin === origin) {
      const found = chapters.get(sitePath(target.pathname, base));
      if (found) {
        const id = decodeURIComponent(target.hash.slice(1));
        properties.href = id && found.ids.has(id) ? `#${found.id}--${id}` : `#${found.id}`;
        return;
      }
      properties.href = target.href;
    }
    // A link that is its own address needs no address after it on paper.
    if (/^https?:/.test(String(properties.href)) && words(node).replace(/\/$/, '') === String(properties.href).replace(/\/$/, '')) {
      properties.className = [...classes(node), 'sm-same-url'];
    }
  });
}

/* ---------------------------------------------------------------------------
 * The plan: every chapter that the book has, in order
 * ------------------------------------------------------------------------ */

/**
 * Reads the pages of the sidebar, in its order, and makes them chapters (see `readChapter`, `prepareArticle`, `relink`).
 * `include` says whether a page belongs to the book. Returns `{ chapters, parts, styleSheets, styles, scripts }`: the
 * parts are the top-level groups with their chapters, and the rest is what the head of the book needs.
 */
export function planBook(dist, { site, base = '', include = () => true } = {}) {
  const entries = sidebarOf(dist, { base }).filter((entry) => include(entry.path));
  const chapters = entries.map((entry) => readChapter(dist, entry));
  const byId = new Map();
  for (const chapter of chapters) {
    if (byId.has(chapter.id)) throw new Error(`${chapter.path} and ${byId.get(chapter.id).path} would both be the chapter "${chapter.id}"`);
    byId.set(chapter.id, chapter);
  }

  const styleSheets = [];
  const styles = [];
  const scripts = [];
  const add = (list, item, key = (x) => x) => {
    if (!list.some((known) => key(known) === key(item))) list.push(item);
  };
  for (const chapter of chapters) {
    const carried = prepareArticle(chapter.article);
    chapter.ids = idsOf(chapter.article);
    for (const sheet of [...chapter.styleSheets, ...carried.styleSheets]) add(styleSheets, sheet, (x) => x.href);
    for (const style of [...chapter.styles, ...carried.styles]) add(styles, style);
    // Only a script that draws a diagram is wanted; the site's others are for a person at a screen.
    if (select('.sm-mermaid', chapter.article)) for (const script of chapter.scripts) add(scripts, script);
  }
  const byPath = new Map(chapters.map((chapter) => [chapter.path, chapter]));
  for (const chapter of chapters) relink(chapter, byPath, { site, base });

  const parts = [];
  for (const chapter of chapters) {
    let part = parts.at(-1);
    if (!part || part.title !== chapter.part) parts.push((part = { id: `part-${chapterId(chapter.part)}`, title: chapter.part, chapters: [] }));
    part.chapters.push(chapter);
  }
  return { chapters, parts, styleSheets, styles, scripts };
}

/** The scripts of the site that draw the diagrams: the ones, of those that a page loads, that name the diagrams. */
export function diagramScripts(dist, candidates, { base = '' } = {}) {
  return candidates.filter((src) => {
    const file = path.join(dist, ...sitePath(src, base).split('/').filter(Boolean)).replace(/\/$/, '');
    try {
      return readFileSync(file, 'utf8').includes('.sm-mermaid .mermaid');
    } catch {
      return false;
    }
  });
}

/* ---------------------------------------------------------------------------
 * The page that is printed
 * ------------------------------------------------------------------------ */

/** What the cover and the contents say, apart from the chapters. */
export function coverText({ description, date, url, withEndpoints }) {
  return {
    lede: description,
    facts: [
      ['Edition', date],
      ['Online', url],
      ['Licence', 'AGPL-3.0-only'],
      ...(withEndpoints ? [] : [['Endpoint reference', `${url}/api/endpoints/system/`]]),
    ],
  };
}

const NUMBER_WIDTH = 4;

/** One line of the contents, or of the list of a part: the title of a chapter and the page that it starts on. */
function contentsLine(chapter, pages) {
  const number = pages?.get(chapter.id);
  return `<li><a href="#${chapter.id}"><span class="sm-toc-title">${escapeHtml(chapter.title)}</span><span class="sm-toc-dots" aria-hidden="true"></span><span class="sm-toc-page">${number ?? '0'.repeat(NUMBER_WIDTH)}</span></a></li>`;
}

/** The chapters of a part as lines, with the name of an inner group above the first chapter of each. */
function contentsList(part, pages) {
  const lines = [];
  let group;
  for (const chapter of part.chapters) {
    if (chapter.group !== group) {
      group = chapter.group;
      if (group) lines.push(`<li class="sm-toc-group">${escapeHtml(group)}</li>`);
    }
    lines.push(contentsLine(chapter, pages));
  }
  return `<ol class="sm-toc-list">${lines.join('')}</ol>`;
}

/**
 * The whole page: the head (the style sheets and styles of the site, the print stylesheet, the style of the book), the
 * cover, the contents, and for every part a title page and its chapters. `pages` maps the id of a chapter or of a part
 * to the page that it starts on; without it the numbers are placeholders as wide as the real ones.
 */
export function bookHtml(plan, { pages, style, printStyle, site, base = '', cover, diagramScripts: modules = [], description }) {
  const head = [
    '<meta charset="utf-8">',
    `<title>${escapeHtml(TITLE)}</title>`,
    '<meta name="color-scheme" content="light">',
    `<meta name="author" content="${escapeHtml(AUTHOR)}">`,
    `<meta name="description" content="${escapeHtml(description ?? '')}">`,
    ...plan.styleSheets.map((sheet) => `<link rel="stylesheet" href="${escapeHtml(sheet.href)}"${sheet.media ? ` media="${escapeHtml(sheet.media)}"` : ''}>`),
    ...plan.styles.map((css) => `<style>${css}</style>`),
    `<style>${printStyle}</style>`,
    `<style>${style}</style>`,
  ].join('\n');

  const facts = cover.facts.map(([name, value]) => `<div><dt>${escapeHtml(name)}</dt><dd>${/^https?:/.test(value) ? `<a href="${escapeHtml(value)}">${escapeHtml(value.replace(/^https?:\/\//, ''))}</a>` : escapeHtml(value)}</dd></div>`).join('');
  const front = `<section class="sm-cover" aria-label="Cover">
<img class="sm-cover-mark" src="${escapeHtml(`${base}/favicon.svg`)}" alt="" width="72" height="72">
<p class="sm-cover-kicker">Handbook</p>
<p class="sm-cover-title">Surfmonkey</p>
<p class="sm-cover-lede">${escapeHtml(cover.lede)}</p>
<dl class="sm-cover-facts">${facts}</dl>
</section>
<nav class="sm-toc" aria-labelledby="sm-toc-title">
<h1 id="sm-toc-title">Contents</h1>
${plan.parts.map((part) => `<section class="sm-toc-part"><p class="sm-toc-part-title"><a href="#${part.id}"><span class="sm-toc-title">${escapeHtml(part.title)}</span><span class="sm-toc-dots" aria-hidden="true"></span><span class="sm-toc-page">${pages?.get(part.id) ?? '0'.repeat(NUMBER_WIDTH)}</span></a></p>${contentsList(part, pages)}</section>`).join('\n')}
</nav>`;

  const body = plan.parts
    .map((part) => {
      const chapters = part.chapters
        .map(
          (chapter) => `<article class="sm-chapter" id="${chapter.id}">
<header class="sm-chapter-head">
<p class="sm-chapter-eyebrow">${escapeHtml([chapter.part, chapter.group].filter(Boolean).join(' · '))}</p>
<h2>${escapeHtml(chapter.title)}</h2>
${chapter.lead ? `<p class="sm-chapter-lead">${escapeHtml(chapter.lead)}</p>` : ''}
<p class="sm-chapter-online">${escapeHtml(`${site}${base}${chapter.path}`.replace(/^https?:\/\//, ''))}</p>
</header>
<div class="sl-markdown-content">${toHtml(chapter.article.children)}</div>
</article>`,
        )
        .join('\n');
      return `<section class="sm-part" id="${part.id}">
<h1>${escapeHtml(part.title)}</h1>
${contentsList(part, pages)}
</section>
${chapters}`;
    })
    .join('\n');

  // The book is ready when the fonts are there, the tables fit and every diagram has been drawn. A diagram is drawn when the svg
  // is the child of its element: Mermaid draws in an svg of its own in a div in the element, which is one that is not drawn yet. A
  // book whose diagrams are not drawn within two minutes is a failed one: printRequest's waitForFunction throws on it. So is a
  // book with a diagram that Mermaid could not read: it draws a message about its own error in the figure, and that is an svg too,
  // so the page says which chapters have one (by the address that the chapter says it is from) and the request fails with it.
  const ready = `<script>
(() => {
  const set = (state) => { document.documentElement.dataset.ready = state; };
  const open = () => document.querySelectorAll('.sm-mermaid .mermaid:not(:has(> svg))').length;
  const broken = () => [...new Set([...document.querySelectorAll('.sm-mermaid .error-icon')].map((icon) => icon.closest('.sm-chapter')?.querySelector('.sm-chapter-online')?.textContent ?? 'a chapter'))];
  const room = (box) => { const style = getComputedStyle(box); return box.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight); };
  // A table that is wider than its room even with its code broken at the dots lets every word break anywhere.
  const squeeze = () => {
    for (const table of document.querySelectorAll('.sl-markdown-content table')) {
      if (table.offsetWidth > room(table.parentElement) + 1) table.classList.add('sm-squeeze');
    }
  };
  addEventListener('load', async () => {
    try { await document.fonts.ready; } catch {}
    squeeze();
    const started = Date.now();
    const tick = () => {
      if (open() > 0) {
        if (Date.now() - started > ${DIAGRAM_BUDGET_MS}) set('failed');
        else setTimeout(tick, 200);
        return;
      }
      const pages = broken();
      if (pages.length > 0) document.documentElement.dataset.broken = pages.join(', ');
      set(pages.length > 0 ? 'failed' : 'yes');
    };
    tick();
  });
})();
</script>`;

  return `<!doctype html>
<html lang="en" data-theme="light" class="sm-handbook">
<head>
${head}
</head>
<body>
${front}
<main>
${body}
</main>
${modules.map((src) => `<script type="module" src="${escapeHtml(src)}"></script>`).join('\n')}
${ready}
</body>
</html>
`;
}

/* ---------------------------------------------------------------------------
 * The bookmarks of a PDF
 * ------------------------------------------------------------------------ */

/**
 * The bookmarks of a PDF as a tree, `{ title, page, children }`, with the page that each one goes to (counted from 1).
 * Chrome writes a bookmark for every heading of a page that it prints with `outline`; the book is made of those.
 */
export async function readOutline(bytes) {
  const document = await PDFDocument.load(bytes, { updateMetadata: false, throwOnInvalidObject: false });
  const pageOf = new Map(document.getPages().map((page, index) => [page.ref.objectNumber, index + 1]));
  const context = document.context;
  const dict = (value) => (value instanceof PDFRef ? context.lookup(value) : value);

  function pageOfItem(item) {
    let destination = dict(item.get(PDFName.of('Dest')));
    if (!destination) {
      const action = dict(item.get(PDFName.of('A')));
      if (action instanceof PDFDict) destination = dict(action.get(PDFName.of('D')));
    }
    if (!(destination instanceof PDFArray)) return undefined;
    const target = destination.get(0);
    return target instanceof PDFRef ? pageOf.get(target.objectNumber) : undefined;
  }

  function children(parent) {
    const out = [];
    let ref = parent.get(PDFName.of('First'));
    for (let guard = 0; ref && guard < 100_000; guard += 1) {
      const item = dict(ref);
      if (!(item instanceof PDFDict)) break;
      const title = dict(item.get(PDFName.of('Title')));
      out.push({
        title: title instanceof PDFHexString || title instanceof PDFString ? title.decodeText() : '',
        page: pageOfItem(item),
        children: children(item),
      });
      ref = item.get(PDFName.of('Next'));
    }
    return out;
  }

  const root = dict(document.catalog.get(PDFName.of('Outlines')));
  return root instanceof PDFDict ? children(root) : [];
}

/**
 * The page that each chapter and each part of `plan` starts on, from the bookmarks of the PDF: the bookmarks at the top
 * are "Contents" and then the parts, and under a part are its chapters, in the order of the plan. Throws when the
 * bookmarks are not that, because numbers read from some other shape would be wrong without anyone seeing it.
 */
export function pagesFromOutline(outline, plan) {
  const parts = outline.filter((item) => squash(item.title) !== 'Contents');
  if (parts.length !== plan.parts.length) throw new Error(`the PDF has ${parts.length} parts in its bookmarks, the plan has ${plan.parts.length}`);
  const pages = new Map();
  plan.parts.forEach((part, index) => {
    const bookmark = parts[index];
    if (squash(bookmark.title) !== squash(part.title)) throw new Error(`bookmark ${index + 1} is "${bookmark.title}", the part is "${part.title}"`);
    if (!bookmark.page) throw new Error(`the bookmark of the part "${part.title}" goes to no page`);
    pages.set(part.id, bookmark.page);
    if (bookmark.children.length !== part.chapters.length) throw new Error(`the part "${part.title}" has ${bookmark.children.length} chapters in the bookmarks, ${part.chapters.length} in the plan`);
    part.chapters.forEach((chapter, at) => {
      const item = bookmark.children[at];
      if (squash(item.title) !== squash(chapter.title)) throw new Error(`the bookmark "${item.title}" is where the chapter "${chapter.title}" should be`);
      if (!item.page) throw new Error(`the bookmark of the chapter "${chapter.title}" goes to no page`);
      pages.set(chapter.id, item.page);
    });
  });
  return pages;
}

/* ---------------------------------------------------------------------------
 * The server of the page and the print
 * ------------------------------------------------------------------------ */

const TYPES = {
  '.html': 'text/html; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.mjs': 'text/javascript; charset=utf-8',
  '.json': 'application/json',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.jpg': 'image/jpeg',
  '.jpeg': 'image/jpeg',
  '.webp': 'image/webp',
  '.gif': 'image/gif',
  '.avif': 'image/avif',
  '.woff2': 'font/woff2',
  '.woff': 'font/woff',
  '.ico': 'image/x-icon',
};

/**
 * A server of this machine that answers with the files of the built site and, at BOOK_PATH, with `book()`. It is the
 * address that Chrome opens, so that the book finds its style sheets, fonts, images and scripts where it expects them.
 * Returns `{ origin, close }`.
 */
export async function serveBook({ dist, base = '', book }) {
  const root = path.resolve(dist);
  const server = http.createServer((request, response) => {
    let pathname;
    try {
      pathname = decodeURIComponent(new URL(request.url ?? '/', 'http://127.0.0.1').pathname);
    } catch {
      response.writeHead(400).end();
      return;
    }
    if (pathname === BOOK_PATH) {
      const body = Buffer.from(book());
      response.writeHead(200, { 'Content-Type': TYPES['.html'], 'Content-Length': body.length, 'Cache-Control': 'no-store' });
      response.end(request.method === 'HEAD' ? undefined : body);
      return;
    }
    if (base && (pathname === base || pathname.startsWith(`${base}/`))) pathname = pathname.slice(base.length) || '/';
    let file = path.resolve(root, `.${pathname}`);
    if (file !== root && !file.startsWith(`${root}${path.sep}`)) {
      response.writeHead(403).end();
      return;
    }
    try {
      if (statSync(file).isDirectory()) file = path.join(file, 'index.html');
      const body = readFileSync(file);
      response.writeHead(200, { 'Content-Type': TYPES[path.extname(file).toLowerCase()] ?? 'application/octet-stream', 'Content-Length': body.length });
      response.end(request.method === 'HEAD' ? undefined : body);
    } catch {
      response.writeHead(404, { 'Content-Type': 'text/plain' }).end('not found');
    }
  });
  await new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', resolve);
  });
  const { port } = server.address();
  return {
    origin: `http://127.0.0.1:${port}`,
    close: () => new Promise((resolve) => (server.closeAllConnections?.(), server.close(() => resolve()))),
  };
}

/**
 * POSTs `body` as JSON and gives back the whole answer. This is not `fetch` because a print of a thousand sheets takes
 * longer than the five minutes that fetch waits for the first byte of an answer.
 */
export function postJson(address, body, { apiKey, timeoutMs = PRINT_BUDGET_MS } = {}) {
  return new Promise((resolve, reject) => {
    const url = new URL(address);
    const payload = Buffer.from(JSON.stringify(body));
    const client = url.protocol === 'https:' ? https : http;
    const request = client.request(
      url,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'Content-Length': payload.length, ...(apiKey ? { 'X-API-Key': apiKey } : {}) },
        timeout: timeoutMs,
      },
      (response) => {
        const parts = [];
        response.on('data', (part) => parts.push(part));
        response.on('error', reject);
        response.on('end', () => resolve({ status: response.statusCode ?? 0, headers: response.headers, body: Buffer.concat(parts) }));
      },
    );
    request.on('timeout', () => request.destroy(new Error(`the server did not answer within ${Math.round(timeoutMs / 1000)} s`)));
    request.on('error', reject);
    request.end(payload);
  });
}

/** What went wrong with a request, in a line: the problem document that the server answered with, or the start of its body. */
export function describeFailure(status, body) {
  const text = Buffer.from(body).toString('utf8');
  try {
    const problem = JSON.parse(text);
    // The detail of a script that threw is the message, the same message again as the server saw it, and a stack: the first of them is enough.
    const detail = (problem.detail ?? problem.title)?.split('\n')[0].replace(/: exception ".*$/, '');
    return `${status} ${[problem.code, detail].filter(Boolean).join(': ')}`.trim();
  } catch {
    return `${status} ${text.slice(0, 200).trim()}`.trim();
  }
}

/** The footer of every sheet: the name of the book on the left, the page and the number of pages on the right. */
export const FOOTER = `<div style="width:100%;box-sizing:border-box;padding:0 16mm;font:8px Helvetica,Arial,sans-serif;color:#707070;display:flex;justify-content:space-between">
<span>${TITLE}</span><span><span class="pageNumber"></span> / <span class="totalPages"></span></span>
</div>`;

/**
 * What the print waits for: the page says it is ready, or that it failed, and then the request fails with the reason (a
 * script that throws fails the request at once, and its message is in the answer).
 */
export const WAIT_FOR_BOOK = `(() => {
  const page = document.documentElement.dataset;
  if (page.ready === 'failed') throw new Error(page.broken ? 'a diagram could not be drawn in ' + page.broken : 'the diagrams of the book were not drawn');
  return page.ready === 'yes';
})()`;

/** The request that prints the book at `url`. */
export function printRequest({ url, date, keywords = [] }) {
  return {
    url,
    format: 'A4',
    emulateMedia: 'print',
    colorScheme: 'light',
    printBackground: true,
    marginTop: '16mm',
    marginBottom: '20mm',
    marginLeft: '16mm',
    marginRight: '16mm',
    displayHeaderFooter: true,
    headerTemplate: '<span></span>',
    footerTemplate: FOOTER,
    outline: true,
    tagged: true,
    info: true,
    viewport: { width: SHEET_WIDTH_PX, height: 900 },
    waitUntil: 'networkidle',
    waitForFunction: WAIT_FOR_BOOK,
    timeout: PRINT_BUDGET_MS,
    metadata: {
      title: TITLE,
      author: AUTHOR,
      subject: 'The Surfmonkey documentation, in the order of its sidebar',
      keywords,
      creator: 'surfmonkey docs (scripts/handbook.mjs)',
      creationDate: date.toISOString(),
      modDate: date.toISOString(),
    },
  };
}

/** The date of the edition: SOURCE_DATE_EPOCH when it is set (a build that is to be the same twice), else now. */
export function editionDate(env = process.env, now = new Date()) {
  const epoch = Number(env.SOURCE_DATE_EPOCH);
  return env.SOURCE_DATE_EPOCH && Number.isFinite(epoch) ? new Date(epoch * 1000) : now;
}

export const longDate = (date) => date.toLocaleDateString('en-GB', { day: 'numeric', month: 'long', year: 'numeric', timeZone: 'UTC' });

/* ---------------------------------------------------------------------------
 * The run
 * ------------------------------------------------------------------------ */

/** What the head of the site says about it: the description that its front page gives. */
export function siteDescription(dist) {
  try {
    const tree = parse(readFileSync(path.join(dist, 'index.html'), 'utf8'));
    return String(select('meta[name="description"]', tree)?.properties?.content ?? '');
  } catch {
    return '';
  }
}

/**
 * Prints the book of `plan` with the server `{ url, apiKey }` and returns `{ bytes, pages, sheets, tries }`: the PDF, the
 * page of each chapter and part, the number of sheets and how many prints it took to have the numbers of the contents
 * agree with the bookmarks (two, unless something moved).
 */
export async function printBook(plan, { server, dist, site, base, env = process.env, log = () => {}, maxTries = 3, post = postJson }) {
  const date = editionDate(env);
  const style = readFileSync(STYLE_FILE, 'utf8');
  const printStyle = readFileSync(PRINT_STYLE_FILE, 'utf8');
  const description = siteDescription(dist);
  const scripts = diagramScripts(dist, plan.scripts, { base });
  if (plan.scripts.length > 0 && scripts.length === 0) throw new Error('the pages have diagrams, but none of the scripts that they load draws one');
  const withEndpoints = plan.chapters.some((chapter) => ENDPOINT_PAGES.test(chapter.path));
  const cover = coverText({ description, date: longDate(date), url: `${site}${base}`, withEndpoints });
  const keywords = ['Surfmonkey', 'headless Chromium', 'REST API', 'screenshots', 'PDF'];

  let pages;
  let current = '';
  const render = () => {
    current = bookHtml(plan, { pages, style, printStyle, site, base, cover, diagramScripts: scripts, description });
    return current;
  };
  const files = await serveBook({ dist, base, book: () => current });
  try {
    for (let tries = 1; tries <= maxTries; tries += 1) {
      render();
      log(`printing ${plan.chapters.length} chapters (${Math.round(current.length / 1024)} KiB of HTML, ${pages ? 'with' : 'without'} page numbers)…`);
      const started = Date.now();
      const response = await post(`${server.url}/api/v1/pdf`, printRequest({ url: `${files.origin}${BOOK_PATH}`, date, keywords }), { apiKey: server.apiKey });
      if (response.status !== 200) throw new Error(`the server did not print the book: ${describeFailure(response.status, response.body)}`);
      if (response.body.subarray(0, 5).toString('latin1') !== '%PDF-') throw new Error(`the server did not answer with a PDF (${response.headers['content-type'] ?? 'no content type'})`);
      const sheets = Number(response.headers['x-surfmonkey-pages']);
      log(`  ${Number.isFinite(sheets) ? `${sheets} sheets, ` : ''}${(response.body.length / 1048576).toFixed(1)} MB in ${Math.round((Date.now() - started) / 1000)} s`);

      const found = pagesFromOutline(await readOutline(response.body), plan);
      if (pages && [...found].every(([id, page]) => pages.get(id) === page)) return { bytes: response.body, pages: found, sheets, tries };
      pages = found;
    }
  } finally {
    await files.close();
  }
  throw new Error(`the page numbers of the contents were still moving after ${maxTries} prints`);
}

/* ---------------------------------------------------------------------------
 * The check
 * ------------------------------------------------------------------------ */

/** The largest PDF that the check lets through: a site on GitHub Pages is 1 GB and a file of it 100 MB. */
export const MAX_BYTES = 60 * 1024 * 1024;

/**
 * Holds a PDF to what a build promises: it is a PDF of the right size with the title of the book, it is tagged, it has
 * a bookmark for every chapter of `plan` in the order of the plan, and the chapters start on pages that go up.
 * Returns the problems, in words; none means that it passes.
 */
export async function checkBook(bytes, plan) {
  const problems = [];
  if (bytes.subarray(0, 5).toString('latin1') !== '%PDF-') return ['it is not a PDF'];
  if (bytes.length > MAX_BYTES) problems.push(`it is ${(bytes.length / 1048576).toFixed(1)} MB, more than the ${MAX_BYTES / 1048576} MB that a book may be`);
  const document = await PDFDocument.load(bytes, { updateMetadata: false, throwOnInvalidObject: false });
  if (document.getTitle() !== TITLE) problems.push(`its title is "${document.getTitle() ?? ''}", not "${TITLE}"`);
  const marked = document.catalog.lookup(PDFName.of('MarkInfo'));
  if (!(marked instanceof PDFDict) || String(marked.get(PDFName.of('Marked'))) !== 'true') problems.push('it is not tagged (MarkInfo/Marked), so a screen reader gets no structure from it');
  if (!document.catalog.get(PDFName.of('StructTreeRoot'))) problems.push('it has no structure tree');
  if (document.getPageCount() < plan.chapters.length) problems.push(`it has ${document.getPageCount()} pages for ${plan.chapters.length} chapters`);
  try {
    const pages = pagesFromOutline(await readOutline(bytes), plan);
    let last = 0;
    for (const part of plan.parts) {
      for (const chapter of [{ id: part.id, title: part.title }, ...part.chapters]) {
        const page = pages.get(chapter.id);
        if (page < last) problems.push(`"${chapter.title}" starts on page ${page}, before the page ${last} of what comes before it`);
        last = Math.max(last, page);
      }
    }
  } catch (error) {
    problems.push(error.message);
  }
  return problems;
}

/* ---------------------------------------------------------------------------
 * The command
 * ------------------------------------------------------------------------ */

const USAGE = `usage: node scripts/handbook.mjs [--list] [--html FILE] [--check] [--require] [--with-endpoints] [--dist DIR]

Prints the documentation as one PDF (dist/${FILE_NAME}) with Surfmonkey's /pdf. Run it after astro build.
The server comes from SURFMONKEY_URL (one on this machine that may reach 127.0.0.1) or SURFMONKEY (the binary of one to start).
`;

function parseArgs(argv, env) {
  const options = {
    list: false,
    html: '',
    check: false,
    require: switchedOn(env.DOCS_HANDBOOK_REQUIRE),
    withEndpoints: switchedOn(env.DOCS_HANDBOOK_ENDPOINTS),
    dist: DIST_DIR,
  };
  const rest = [...argv];
  const value = (name) => {
    const next = rest.shift();
    if (next === undefined) throw new Error(`${name} needs a value`);
    return next;
  };
  for (let arg = rest.shift(); arg !== undefined; arg = rest.shift()) {
    if (arg === '--list') options.list = true;
    else if (arg === '--html') options.html = value(arg);
    else if (arg === '--check') options.check = true;
    else if (arg === '--require') options.require = true;
    else if (arg === '--with-endpoints') options.withEndpoints = true;
    else if (arg === '--dist') options.dist = path.resolve(value(arg));
    else if (arg === '-h' || arg === '--help') options.help = true;
    else throw new Error(`unknown argument ${arg}`);
  }
  return options;
}

/** Writes a file as a whole or not at all: to a name of its own first, then renamed. */
function writeAtomic(file, data) {
  mkdirSync(path.dirname(file), { recursive: true });
  const temporary = `${file}.${process.pid}.tmp`;
  writeFileSync(temporary, data);
  renameSync(temporary, file);
}

export async function main(argv, { io = { out: (line) => console.log(line), err: (line) => console.error(line) }, env = process.env, where = {} } = {}) {
  let options;
  try {
    options = parseArgs(argv, env);
  } catch (error) {
    io.err(`handbook: ${error.message}\n${USAGE}`);
    return 2;
  }
  if (options.help) {
    io.out(USAGE);
    return 0;
  }

  const { site, base } = siteOf(env);
  const output = path.join(options.dist, FILE_NAME);
  let plan;
  try {
    plan = planBook(options.dist, { site, base, include: (pagePath) => options.withEndpoints || !ENDPOINT_PAGES.test(pagePath) });
  } catch (error) {
    io.err(`handbook: ${error.message}`);
    return 2;
  }

  if (options.list) {
    for (const part of plan.parts) {
      io.out(part.title);
      for (const chapter of part.chapters) io.out(`  ${chapter.path}  ${chapter.title}`);
    }
    return 0;
  }

  if (options.html) {
    const style = readFileSync(STYLE_FILE, 'utf8');
    const printStyle = readFileSync(PRINT_STYLE_FILE, 'utf8');
    const date = editionDate(env);
    const description = siteDescription(options.dist);
    const scripts = diagramScripts(options.dist, plan.scripts, { base });
    writeAtomic(path.resolve(options.html), bookHtml(plan, { style, printStyle, site, base, description, diagramScripts: scripts, cover: coverText({ description, date: longDate(date), url: `${site}${base}`, withEndpoints: options.withEndpoints }) }));
    io.out(`handbook: wrote ${options.html} (${plan.chapters.length} chapters)`);
    return 0;
  }

  if (options.check) {
    if (!existsSync(output)) {
      io.err(`handbook: ${output} does not exist; run node scripts/handbook.mjs after astro build`);
      return 1;
    }
    let problems;
    try {
      problems = await checkBook(readFileSync(output), plan);
    } catch (error) {
      problems = [error.message];
    }
    if (problems.length > 0) {
      for (const problem of problems) io.err(`handbook: ${path.relative(options.dist, output)}: ${problem}`);
      return 1;
    }
    io.out(`handbook: ${path.relative(options.dist, output)} is whole (${plan.chapters.length} chapters in ${plan.parts.length} parts, ${(statSync(output).size / 1048576).toFixed(1)} MB)`);
    return 0;
  }

  const log = (line) => io.out(`handbook: ${line}`);
  let result;
  try {
    result = await withServer(env, (server) => printBook(plan, { server, dist: options.dist, site, base, env, log, post: where.post }), {
      config: SERVER_CONFIG,
      name: 'handbook',
      healthTimeoutMs: where.healthTimeoutMs,
    });
  } catch (error) {
    result = { error: error.message };
  }
  if (result === undefined) {
    const line = 'handbook: no server to print with (set SURFMONKEY to the binary of one, or SURFMONKEY_URL to one that runs on this machine); the handbook is left out';
    if (options.require) {
      io.err(line);
      return 2;
    }
    io.out(line);
    return 0;
  }
  if (result.error) {
    io.err(`handbook: ${result.error}`);
    return 2;
  }
  if (existsSync(output)) rmSync(output);
  writeAtomic(output, result.bytes);
  log(`wrote ${path.relative(docs, output)}: ${result.sheets} sheets, ${(result.bytes.length / 1048576).toFixed(1)} MB, ${plan.chapters.length} chapters in ${plan.parts.length} parts, numbered in ${result.tries} prints`);
  return 0;
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  process.exitCode = await main(process.argv.slice(2));
}
