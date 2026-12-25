/**
 * scripts/handbook.mjs: the chapters that it cuts out of a built site, the links that it makes point into one document,
 * the page that it prints, the bookmarks that it reads the page numbers from and the run itself. Most of it is checked
 * on a small site that a test writes into a folder of its own; the print is checked with a server that answers with a
 * PDF made here, and, when SURFMONKEY names a binary, once with a real one.
 */
import assert from 'node:assert/strict';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync, existsSync } from 'node:fs';
import http from 'node:http';
import { tmpdir } from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { PDFDocument, PDFHexString, PDFName, PDFNumber } from 'pdf-lib';
import * as hb from './handbook.mjs';

const SITE = 'https://surfmonkey.newfoundcodes.com';

/* ---------------------------------------------------------------------------
 * A small built site
 * ------------------------------------------------------------------------ */

const scratch = (t) => {
  const dir = mkdtempSync(path.join(tmpdir(), 'handbook-test-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return dir;
};

const group = (label, inner) => `<li><details><summary><div class="group-label"><span class="large">${label}</span></div></summary><ul>${inner}</ul></details></li>`;
const link = (href, label) => `<li><a href="${href}"><span>${label}</span></a></li>`;
const SIDEBAR =
  group('Getting started', link('/getting-started/introduction/', 'Introduction') + link('/getting-started/quick-start/', 'Quick start')) +
  group('Guides', link('/guides/pdf/', 'PDF generation') + group('Extras', link('/guides/extras/one/', 'Extra one'))) +
  group('API', link('/api/overview/', 'Overview') + group('Endpoints', link('/api/endpoints/system/', 'System <span class="badge">20</span>'))) +
  '<li><a href="https://github.com/newfoundcodes/surfmonkey" target="_blank">GitHub</a></li>';

/** A page as `astro build` writes it: the head, a sidebar, the header of the page and its article. */
function page({ title, lead = '', eyebrow = 'Guides', body = '<p>Nothing.</p>', head = '', sidebar = SIDEBAR }) {
  return `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>${title} | Surfmonkey</title>${head}</head><body>
<nav class="sidebar"><ul class="top-level">${sidebar}</ul></nav>
<main data-pagefind-body><header class="sm-page-header"><div class="sm-page-meta"><span class="sm-eyebrow">${eyebrow}</span></div>
<div class="sm-title-row"><h1 id="_top">${title}</h1><div class="sm-copy-page"><button>Copy page</button></div></div>${lead ? `<p class="sm-lead">${lead}</p>` : ''}</header>
<div class="sl-markdown-content">${body}</div></main></body></html>`;
}

const heading = (level, id, text) => `<div class="sl-heading-wrapper level-h${level}"><h${level} id="${id}">${text}</h${level}><a class="sl-anchor-link" href="#${id}"><span aria-hidden="true">#</span><span class="sr-only">Section titled “${text}”</span></a></div>`;

const FRAME = `<div class="expressive-code"><link rel="stylesheet" href="/_astro/ec.css"><script type="module" src="/_astro/ec.js"></script><figure class="frame is-terminal"><figcaption class="header"><span class="title"></span></figcaption><pre data-language="sh"><code><div class="ec-line"><div class="code">curl localhost</div></div></code></pre><div class="copy"><button title="Copy"></button></div></figure></div>`;

const PAGES = {
  '/getting-started/introduction/': page({
    title: 'Introduction',
    lead: 'What it is.',
    eyebrow: 'Getting started',
    head: '<link rel="stylesheet" href="/_astro/mount.css"><link rel="stylesheet" href="/_astro/common.css"><style>.a{color:red}</style>',
    body: `<p>Start with <a href="/getting-started/quick-start/">the quick start</a>, then <a href="/guides/pdf/#outline">the outline</a> or <a href="/guides/pdf/#nowhere">somewhere that is gone</a> and <a href="/api/endpoints/system/">the endpoints</a>.</p>${heading(2, 'why', 'Why')}<p>Because. See <a href="#why">above</a>.</p>`,
  }),
  '/getting-started/quick-start/': page({
    title: 'Quick start',
    lead: 'Five minutes.',
    eyebrow: 'Getting started',
    head: '<link rel="stylesheet" href="/_astro/common.css"><style>.a{color:red}</style><style>.b{color:blue}</style>',
    body: `${heading(2, 'why', 'Why again')}<p>Two chapters have a heading called <code>why</code>.</p>${FRAME}`,
  }),
  '/guides/pdf/': page({
    title: 'PDF generation',
    lead: 'Paper.',
    body: `${heading(2, 'outline', 'Outline')}${heading(3, 'deeper', 'Deeper')}<details class="sm-details"><summary>More</summary><p>Hidden.</p></details>
<img src="/_astro/x.png" alt="" loading="lazy" decoding="async"><div class="sm-tryit not-content" data-operation="pdf"></div>
<p id="note">Note</p><p aria-labelledby="note">Describes the note.</p>
<p><a href="https://example.com/docs">https://example.com/docs</a> and <a href="https://example.com/">Example</a> and <a href="mailto:me@example.com">mail</a>.</p>`,
  }),
  '/guides/extras/one/': page({
    title: 'Extra one',
    body: `<script>window.x = 1</script><style>.c{color:green}</style><p>Extra.</p>
<starlight-tabs data-sync-key="os"><div class="tablist-wrapper"><ul role="tablist"><li role="presentation" class="tab"><a role="tab" href="#tab-panel-0" id="tab-0" aria-selected="true">macOS</a></li><li role="presentation" class="tab"><a role="tab" href="#tab-panel-1" id="tab-1">Linux</a></li></ul></div><div id="tab-panel-0" role="tabpanel" aria-labelledby="tab-0"><p>brew</p></div><div id="tab-panel-1" role="tabpanel" aria-labelledby="tab-1" hidden><p>apt</p></div><starlight-tabs-restore></starlight-tabs-restore></starlight-tabs>`,
  }),
  '/api/overview/': page({
    title: 'Overview',
    eyebrow: 'API',
    body: `<figure class="sm-mermaid not-content"><pre class="mermaid">flowchart LR; A-->B</pre></figure>`,
    head: '<script type="module" src="/_astro/Draws.js"></script><script type="module" src="/_astro/Other.js"></script>',
  }),
  '/api/endpoints/system/': page({ title: 'System', eyebrow: 'API', body: `${heading(2, 'health', 'Health')}<p>Generated.</p>` }),
};

/** Writes the pages of `pages` (and the files that they name) into `dist`. */
function buildSite(dist, pages = PAGES, extra = {}) {
  for (const [pagePath, html] of Object.entries(pages)) {
    const file = hb.pageFile(dist, pagePath);
    mkdirSync(path.dirname(file), { recursive: true });
    writeFileSync(file, html);
  }
  writeFileSync(path.join(dist, 'index.html'), '<!doctype html><html><head><meta name="description" content="A browser as a service."></head><body></body></html>');
  mkdirSync(path.join(dist, '_astro'), { recursive: true });
  writeFileSync(path.join(dist, '_astro', 'Draws.js'), 'document.querySelectorAll(".sm-mermaid .mermaid");');
  writeFileSync(path.join(dist, '_astro', 'Other.js'), 'console.log("search");');
  writeFileSync(path.join(dist, 'favicon.svg'), '<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"/>');
  for (const [name, text] of Object.entries(extra)) writeFileSync(path.join(dist, name), text);
  return dist;
}

const site = (t, pages, extra) => buildSite(scratch(t), pages, extra);
const plan = (dist, options = {}) => hb.planBook(dist, { site: SITE, base: '', ...options });

/* ---------------------------------------------------------------------------
 * A PDF with the bookmarks that a test says
 * ------------------------------------------------------------------------ */

/** A PDF of `pages` sheets with `outline` (title, page and children of each bookmark), tagged or not. */
async function makePdf({ pages = 40, outline = [], title = hb.TITLE, tagged = true } = {}) {
  const doc = await PDFDocument.create();
  for (let i = 0; i < pages; i += 1) doc.addPage([595, 842]);
  doc.setTitle(title);
  const context = doc.context;
  const sheets = doc.getPages().map((sheet) => sheet.ref);
  const rootRef = context.nextRef();

  function build(items, parent) {
    const refs = items.map(() => context.nextRef());
    items.forEach((item, index) => {
      const entry = context.obj({});
      entry.set(PDFName.of('Title'), PDFHexString.fromText(item.title));
      entry.set(PDFName.of('Parent'), parent);
      entry.set(PDFName.of('Dest'), context.obj([sheets[item.page - 1], PDFName.of('XYZ'), 0, 842, 0]));
      if (index > 0) entry.set(PDFName.of('Prev'), refs[index - 1]);
      if (index < items.length - 1) entry.set(PDFName.of('Next'), refs[index + 1]);
      if (item.children?.length) {
        const inner = build(item.children, refs[index]);
        entry.set(PDFName.of('First'), inner.first);
        entry.set(PDFName.of('Last'), inner.last);
        entry.set(PDFName.of('Count'), PDFNumber.of(item.children.length));
      }
      context.assign(refs[index], entry);
    });
    return { first: refs[0], last: refs.at(-1) };
  }

  if (outline.length > 0) {
    const top = build(outline, rootRef);
    const root = context.obj({ Type: 'Outlines' });
    root.set(PDFName.of('First'), top.first);
    root.set(PDFName.of('Last'), top.last);
    root.set(PDFName.of('Count'), PDFNumber.of(outline.length));
    context.assign(rootRef, root);
    doc.catalog.set(PDFName.of('Outlines'), rootRef);
  }
  if (tagged) {
    doc.catalog.set(PDFName.of('MarkInfo'), context.obj({ Marked: true }));
    doc.catalog.set(PDFName.of('StructTreeRoot'), context.register(context.obj({ Type: 'StructTreeRoot' })));
  }
  return Buffer.from(await doc.save());
}

/** The bookmarks of the book of `book`: Contents, then each part on `start + n` and its chapters one sheet after the other. */
function outlineOf(book, { start = 3, skew = 0 } = {}) {
  let sheet = start;
  const parts = book.parts.map((part) => {
    const partSheet = (sheet += 1);
    return {
      title: part.title,
      page: partSheet,
      children: part.chapters.map((chapter) => ({ title: chapter.title, page: (sheet += 2) + skew, children: [{ title: 'A section', page: sheet + skew, children: [] }] })),
    };
  });
  return [{ title: 'Contents', page: 2, children: [] }, ...parts];
}

/* ---------------------------------------------------------------------------
 * Paths and names
 * ------------------------------------------------------------------------ */

test('sitePath is the path of a page with a slash on both ends, without the base, the query or the anchor', () => {
  assert.equal(hb.sitePath('/guides/pdf/'), '/guides/pdf/');
  assert.equal(hb.sitePath('/guides/pdf'), '/guides/pdf/');
  assert.equal(hb.sitePath('/guides/pdf/#outline'), '/guides/pdf/');
  assert.equal(hb.sitePath('/guides/pdf/?a=1#b'), '/guides/pdf/');
  assert.equal(hb.sitePath('/docs/guides/pdf/', '/docs'), '/guides/pdf/');
  assert.equal(hb.sitePath('/docs', '/docs'), '/');
  assert.equal(hb.sitePath('/documents/pdf/', '/docs'), '/documents/pdf/', 'a path that only starts like the base is not under it');
});

test('chapterId makes an id of a path, and a path of the home page the id "home"', () => {
  assert.equal(hb.chapterId('/guides/pdf/'), 'guides-pdf');
  assert.equal(hb.chapterId('/cookbook/'), 'cookbook');
  assert.equal(hb.chapterId('/api/endpoints/cookies-and-storage/'), 'api-endpoints-cookies-and-storage');
  assert.equal(hb.chapterId('/'), 'home');
});

/* ---------------------------------------------------------------------------
 * The sidebar
 * ------------------------------------------------------------------------ */

test('the sidebar gives the pages in its order, each with its part and the group inside it, and leaves the links out of the site', (t) => {
  const dist = site(t);
  const entries = hb.sidebarOf(dist);
  assert.deepEqual(
    entries.map((entry) => [entry.path, entry.part, entry.group]),
    [
      ['/getting-started/introduction/', 'Getting started', ''],
      ['/getting-started/quick-start/', 'Getting started', ''],
      ['/guides/pdf/', 'Guides', ''],
      ['/guides/extras/one/', 'Guides', 'Extras'],
      ['/api/overview/', 'API', ''],
      ['/api/endpoints/system/', 'API', 'Endpoints'],
    ],
  );
});

test('the sidebar of a site under a base path gives paths without it', (t) => {
  const prefixed = SIDEBAR.replace(/href="\//g, 'href="/docs/');
  const dist = site(t, { '/getting-started/introduction/': page({ title: 'Introduction', sidebar: prefixed }) });
  assert.deepEqual(
    hb.sidebarOf(dist, { base: '/docs' }).map((entry) => entry.path),
    ['/getting-started/introduction/', '/getting-started/quick-start/', '/guides/pdf/', '/guides/extras/one/', '/api/overview/', '/api/endpoints/system/'],
  );
});

test('a page of the sidebar outside every group is refused: the handbook is made of groups', () => {
  const tree = hb.parse(`<ul class="top-level">${link('/loose/', 'Loose')}</ul>`);
  assert.throws(() => hb.readSidebar(tree), /outside its groups \(\/loose\/\)/);
});

test('a page with no sidebar gives no order, and a site without a built introduction says to build it', (t) => {
  assert.throws(() => hb.readSidebar(hb.parse('<main></main>')), /no sidebar/);
  assert.throws(() => hb.sidebarOf(scratch(t)), /run astro build first/);
});

/* ---------------------------------------------------------------------------
 * A chapter
 * ------------------------------------------------------------------------ */

test('a chapter has the title and the lead of its page and the article, and names the styles and scripts of the page', (t) => {
  const dist = site(t);
  const chapter = hb.readChapter(dist, { path: '/getting-started/introduction/', part: 'Getting started', group: '' });
  assert.equal(chapter.id, 'getting-started-introduction');
  assert.equal(chapter.title, 'Introduction');
  assert.equal(chapter.lead, 'What it is.');
  assert.deepEqual(
    chapter.styleSheets.map((sheet) => sheet.href),
    ['/_astro/mount.css', '/_astro/common.css'],
  );
  assert.deepEqual(chapter.styles, ['.a{color:red}']);
  assert.ok(hb.parse('').children, 'the parser is there');
  assert.equal(chapter.article.properties.className.join(' '), 'sl-markdown-content');
});

test('a page that is not an article (a redirect, a landing page) or has no title, or is missing, is refused with its path', (t) => {
  const dist = site(t, { ...PAGES, '/guides/pdf/': '<!doctype html><meta http-equiv="refresh" content="0;url=/x/">', '/guides/extras/one/': page({ title: '' }) });
  assert.throws(() => hb.readChapter(dist, { path: '/guides/pdf/' }), /\/guides\/pdf\/: the page has no header\.sm-page-header/);
  assert.throws(() => hb.readChapter(dist, { path: '/guides/extras/one/' }), /no title/);
  assert.throws(() => hb.readChapter(dist, { path: '/nowhere/' }), /\/nowhere\/: there is no nowhere\/index\.html/);
});

/* ---------------------------------------------------------------------------
 * The article of a chapter
 * ------------------------------------------------------------------------ */

function article(html) {
  const tree = hb.parse(`<div class="sl-markdown-content">${html}</div>`);
  return tree.children[0].children[1].children[0];
}
const render = async (node) => (await import('hast-util-to-html')).toHtml(node.children);

test('the scripts, the styles and the links to style sheets of an article are taken out of it, and handed back', async () => {
  const node = article('<p>a</p><script>1</script><style>.x{}</style><link rel="stylesheet" href="/s.css" media="print"><p>b</p>');
  const carried = hb.prepareArticle(node);
  assert.equal(await render(node), '<p>a</p><p>b</p>');
  assert.deepEqual(carried.styles, ['.x{}']);
  assert.deepEqual(carried.styleSheets, [{ href: '/s.css', media: 'print' }]);
});

test('what only works on a screen is taken out: the anchor icons, the "Try it" panels and the copy buttons', async () => {
  const node = article(`${heading(2, 'a', 'A')}<div class="sm-tryit not-content"></div>${FRAME}`);
  hb.prepareArticle(node);
  const html = await render(node);
  assert.doesNotMatch(html, /sl-anchor-link|sm-tryit|class="copy"|<script|<link/);
  assert.match(html, /<figure class="frame is-terminal">/, 'the code itself stays');
  assert.match(html, /curl localhost/);
});

test('every heading is one level lower, and so is the class of its wrapper, so that the title of a chapter is above them', async () => {
  const node = article(`${heading(2, 'a', 'A')}${heading(3, 'b', 'B')}${heading(4, 'c', 'C')}<h5 id="d">D</h5>`);
  hb.prepareArticle(node);
  const html = await render(node);
  assert.match(html, /<div class="sl-heading-wrapper level-h3"><h3 id="a">A<\/h3>/);
  assert.match(html, /<div class="sl-heading-wrapper level-h4"><h4 id="b">B<\/h4>/);
  assert.match(html, /<div class="sl-heading-wrapper level-h5"><h5 id="c">C<\/h5>/);
  assert.match(html, /<h6 id="d">D<\/h6>/);
});

test('the whitespace in a heading is one space, so that it can be set with pre-wrap', async () => {
  const node = article('<h2 id="a">Many\n   words   <code>and\n code</code></h2>');
  hb.prepareArticle(node);
  assert.equal(await render(node), '<h3 id="a">Many words <code>and code</code></h3>');
});

test('a closed disclosure is open, and an image does not wait to be scrolled to', async () => {
  const node = article('<details class="d"><summary>More</summary><p>x</p></details><img src="/a.png" alt="" loading="lazy" decoding="async">');
  hb.prepareArticle(node);
  const html = await render(node);
  assert.match(html, /<details class="d" open>/);
  assert.match(html, /<img src="\/a\.png" alt="">/);
});

test('tabs are panels one after the other, each under its label, with no tab list', async () => {
  const node = article(PAGES['/guides/extras/one/'].match(/<starlight-tabs[\s\S]*<\/starlight-tabs>/)[0]);
  hb.prepareArticle(node);
  const html = await render(node);
  assert.doesNotMatch(html, /starlight-tabs|role="tab"|tablist|hidden/);
  assert.match(html, /<div class="sm-tabs">/);
  assert.match(html, /<div id="tab-panel-0" role="tabpanel" class="sm-tab-panel"><p class="sm-tab-label">macOS<\/p><p>brew<\/p><\/div>/);
  assert.match(html, /<div id="tab-panel-1" role="tabpanel" class="sm-tab-panel"><p class="sm-tab-label">Linux<\/p><p>apt<\/p><\/div>/);
});

test('long code in a table has places to break at, and short code, and code outside a table, does not', async () => {
  const node = article('<p><code>server.writeTimeout.value</code></p><table><tr><td><code>SURFMONKEY_SERVER_WRITE_TIMEOUT</code></td><td><code>short.one</code></td><th><code>a-b</code></th></tr></table>');
  hb.prepareArticle(node);
  const html = await render(node);
  assert.match(html, /<td><code>SURFMONKEY_<wbr>SERVER_<wbr>WRITE_<wbr>TIMEOUT<\/code><\/td>/);
  assert.match(html, /<td><code>short\.one<\/code><\/td>/);
  assert.match(html, /<p><code>server\.writeTimeout\.value<\/code><\/p>/);
});

test('breakable puts a break after each of . _ - / : and leaves a short text, or one with none, alone', () => {
  assert.deepEqual(hb.breakable('short.name'), [{ type: 'text', value: 'short.name' }]);
  assert.deepEqual(hb.breakable('/api/v1/pages/{pageId}/screenshot').filter((node) => node.type === 'text').map((node) => node.value), ['/', 'api/', 'v1/', 'pages/', '{pageId}/', 'screenshot']);
  assert.deepEqual(hb.breakable('abcdefghijklmnopqrstuvwxyz'), [{ type: 'text', value: 'abcdefghijklmnopqrstuvwxyz' }]);
  const joined = hb.breakable('a.very.long.dotted.name').map((node) => (node.type === 'text' ? node.value : '|')).join('');
  assert.equal(joined, 'a.|very.|long.|dotted.|name');
});

/* ---------------------------------------------------------------------------
 * The ids and the links
 * ------------------------------------------------------------------------ */

function chapterOf(dist, pagePath) {
  const chapters = plan(dist).chapters;
  return chapters.find((chapter) => chapter.path === pagePath);
}

test('every id of a chapter has the id of the chapter for a prefix, and what points at an id (aria, labels, anchors) follows', async (t) => {
  const dist = site(t);
  const pdf = chapterOf(dist, '/guides/pdf/');
  const html = await render(pdf.article);
  assert.match(html, /<p id="guides-pdf--note">Note<\/p>/);
  assert.match(html, /<p aria-labelledby="guides-pdf--note">/);
  assert.match(html, /id="guides-pdf--outline"/);
  assert.match(html, /id="guides-pdf--deeper"/);
});

test('two chapters that have an id of the same name no longer do', async (t) => {
  const dist = site(t);
  const ids = new Set();
  for (const chapter of plan(dist).chapters) {
    for (const id of hb.idsOf(chapter.article)) {
      assert.ok(!ids.has(id), `${id} is in two chapters`);
      ids.add(id);
    }
  }
  const intro = await render(chapterOf(dist, '/getting-started/introduction/').article);
  const quick = await render(chapterOf(dist, '/getting-started/quick-start/').article);
  assert.match(intro, /id="getting-started-introduction--why"/);
  assert.match(quick, /id="getting-started-quick-start--why"/);
});

test('a link to a page of the book is a link to its chapter, to a place on it when there is one, and to its start when there is not', async (t) => {
  const html = await render(chapterOf(site(t), '/getting-started/introduction/').article);
  assert.match(html, /<a href="#getting-started-quick-start">the quick start<\/a>/);
  assert.match(html, /<a href="#guides-pdf--outline">the outline<\/a>/);
  assert.match(html, /<a href="#guides-pdf">somewhere that is gone<\/a>/);
  assert.match(html, /<a href="#getting-started-introduction--why">above<\/a>/);
});

test('a link to a page that the book does not have is the whole address of the page online, and an outside link stays as it is', async (t) => {
  const dist = site(t);
  const left = plan(dist, { include: (pagePath) => !hb.ENDPOINT_PAGES.test(pagePath) });
  const intro = await render(left.chapters.find((chapter) => chapter.path === '/getting-started/introduction/').article);
  assert.match(intro, /<a href="https:\/\/surfmonkey\.newfoundcodes\.com\/api\/endpoints\/system\/">the endpoints<\/a>/);
  const pdf = await render(left.chapters.find((chapter) => chapter.path === '/guides/pdf/').article);
  assert.match(pdf, /<a href="mailto:me@example\.com">mail<\/a>/);
  assert.match(pdf, /<a href="https:\/\/example\.com\/">Example<\/a>/);
});

test('a link whose words are its address says so, and one that says something else does not', async (t) => {
  const html = await render(chapterOf(site(t), '/guides/pdf/').article);
  assert.match(html, /<a href="https:\/\/example\.com\/docs" class="sm-same-url">https:\/\/example\.com\/docs<\/a>/);
  assert.doesNotMatch(html, /class="sm-same-url">Example/);
});

test('under a base path, the links of the pages are read without it', async (t) => {
  const base = '/docs';
  const prefixed = Object.fromEntries(
    Object.entries(PAGES).map(([pagePath, html]) => [pagePath, html.replace(/href="\//g, 'href="/docs/')]),
  );
  const dist = site(t, prefixed);
  const book = hb.planBook(dist, { site: SITE, base, include: (pagePath) => !hb.ENDPOINT_PAGES.test(pagePath) });
  const intro = await render(book.chapters.find((chapter) => chapter.path === '/getting-started/introduction/').article);
  assert.match(intro, /<a href="#getting-started-quick-start">the quick start<\/a>/);
  assert.match(intro, /<a href="https:\/\/surfmonkey\.newfoundcodes\.com\/docs\/api\/endpoints\/system\/">the endpoints<\/a>/);
});

/* ---------------------------------------------------------------------------
 * The plan
 * ------------------------------------------------------------------------ */

test('the plan is the parts of the sidebar with their chapters, in order, with the groups named', (t) => {
  const book = plan(site(t));
  assert.deepEqual(
    book.parts.map((part) => [part.id, part.title, part.chapters.map((chapter) => chapter.title)]),
    [
      ['part-getting-started', 'Getting started', ['Introduction', 'Quick start']],
      ['part-guides', 'Guides', ['PDF generation', 'Extra one']],
      ['part-api', 'API', ['Overview', 'System']],
    ],
  );
  assert.equal(book.parts[1].chapters[1].group, 'Extras');
  assert.equal(book.chapters.length, 6);
});

test('the plan leaves out the pages that it is told to, and the groups that are left empty', (t) => {
  const book = plan(site(t), { include: (pagePath) => !hb.ENDPOINT_PAGES.test(pagePath) });
  assert.deepEqual(book.chapters.map((chapter) => chapter.path).filter((pagePath) => pagePath.startsWith('/api/')), ['/api/overview/']);
  const sizes = book.parts.map((part) => part.chapters.length);
  assert.deepEqual(sizes, [2, 2, 1]);
});

test('the style sheets and styles that the pages need are in the head once, in the order of the pages', (t) => {
  const book = plan(site(t));
  assert.deepEqual(
    book.styleSheets.map((sheet) => sheet.href),
    ['/_astro/mount.css', '/_astro/common.css', '/_astro/ec.css'],
  );
  assert.deepEqual(book.styles, ['.a{color:red}', '.b{color:blue}', '.c{color:green}']);
});

test('only the script that draws the diagrams is wanted, and only from a page that has one', (t) => {
  const dist = site(t);
  const book = plan(dist);
  assert.deepEqual(book.scripts, ['/_astro/Draws.js', '/_astro/Other.js'], 'the plan names the scripts of the pages that have a diagram');
  assert.deepEqual(hb.diagramScripts(dist, book.scripts), ['/_astro/Draws.js'], 'and the one that draws is the one that says so');
  assert.deepEqual(plan(dist, { include: (pagePath) => pagePath.startsWith('/guides/') }).scripts, []);
});

test('two pages that would be the same chapter are refused', (t) => {
  const clash = group('Guides', link('/a-b/', 'One') + link('/a/b/', 'Two'));
  const dist = site(t, {
    '/getting-started/introduction/': page({ title: 'Introduction', sidebar: clash }),
    '/a-b/': page({ title: 'One' }),
    '/a/b/': page({ title: 'Two' }),
  });
  assert.throws(() => plan(dist), /would both be the chapter "a-b"/);
});

/* ---------------------------------------------------------------------------
 * The page that is printed
 * ------------------------------------------------------------------------ */

const BOOK_OPTIONS = {
  style: '.book{}',
  printStyle: '.print{}',
  site: SITE,
  base: '',
  description: 'A browser as a service.',
  cover: hb.coverText({ description: 'A browser as a service.', date: '27 November 2026', url: SITE, withEndpoints: false }),
};

test('the page has the light theme, a cover, the contents and every part and chapter in order', async (t) => {
  const book = plan(site(t));
  const html = hb.bookHtml(book, BOOK_OPTIONS);
  assert.match(html, /<html lang="en" data-theme="light" class="sm-handbook">/);
  assert.match(html, /<meta name="color-scheme" content="light">/);
  assert.match(html, /<section class="sm-cover"/);
  assert.match(html, /<p class="sm-cover-title">Surfmonkey<\/p>/);
  assert.match(html, /A browser as a service\./);
  const at = (needle) => html.indexOf(needle);
  const order = ['sm-cover', 'id="sm-toc-title"', 'id="part-getting-started"', 'id="getting-started-introduction"', 'id="getting-started-quick-start"', 'id="part-guides"', 'id="guides-pdf"', 'id="guides-extras-one"', 'id="part-api"', 'id="api-overview"'];
  const places = order.map(at);
  assert.ok(places.every((place) => place > 0), `every piece is there: ${places}`);
  assert.deepEqual([...places].sort((a, b) => a - b), places, 'in the order of the sidebar');
});

test('the headings that make the bookmarks are the contents, the parts and the chapters, and nothing else on the cover or in the contents', (t) => {
  const html = hb.bookHtml(plan(site(t)), BOOK_OPTIONS);
  const front = html.slice(0, html.indexOf('<main>'));
  assert.deepEqual([...front.matchAll(/<h([1-6])[ >]/g)].map((match) => match[1]), ['1'], 'only "Contents" before the book');
  const body = html.slice(html.indexOf('<main>'));
  assert.equal([...body.matchAll(/<h1[ >]/g)].length, 3, 'a part is a level-one heading');
  assert.equal([...body.matchAll(/<h2[ >]/g)].length >= 6, true, 'a chapter title is a level-two heading');
});

test('the contents have a line for every chapter with the number of its page, and a placeholder of the same width without numbers', (t) => {
  const book = plan(site(t));
  const bare = hb.bookHtml(book, BOOK_OPTIONS);
  assert.equal([...bare.matchAll(/<span class="sm-toc-page">0000<\/span>/g)].length, book.chapters.length * 2 + book.parts.length, 'a chapter is in the contents and on the page of its part; a part is in the contents');
  const pages = new Map([['part-guides', 9], ['guides-pdf', 10], ['guides-extras-one', 12]]);
  const numbered = hb.bookHtml(book, { ...BOOK_OPTIONS, pages });
  assert.match(numbered, /<a href="#guides-pdf"><span class="sm-toc-title">PDF generation<\/span><span class="sm-toc-dots" aria-hidden="true"><\/span><span class="sm-toc-page">10<\/span><\/a>/);
  assert.match(numbered, /<a href="#part-guides"><span class="sm-toc-title">Guides<\/span><span class="sm-toc-dots" aria-hidden="true"><\/span><span class="sm-toc-page">9<\/span><\/a>/);
});

test('the name of an inner group is above its first chapter in the contents, and every chapter says where it is from', (t) => {
  const html = hb.bookHtml(plan(site(t)), BOOK_OPTIONS);
  assert.match(html, /<li class="sm-toc-group">Extras<\/li><li><a href="#guides-extras-one">/);
  assert.match(html, /<p class="sm-chapter-eyebrow">Guides · Extras<\/p>\s*<h2>Extra one<\/h2>/);
  assert.match(html, /<p class="sm-chapter-online">surfmonkey\.newfoundcodes\.com\/guides\/pdf\/<\/p>/);
  assert.match(html, /<p class="sm-chapter-lead">Paper\.<\/p>/);
});

test('the page loads no script of the site but the one that draws the diagrams, and says when the book is ready', (t) => {
  const dist = site(t);
  const book = plan(dist);
  const html = hb.bookHtml(book, { ...BOOK_OPTIONS, diagramScripts: hb.diagramScripts(dist, book.scripts) });
  assert.deepEqual([...html.matchAll(/<script type="module" src="([^"]+)">/g)].map((match) => match[1]), ['/_astro/Draws.js']);
  assert.match(html, /dataset\.ready = state/);
  assert.match(html, /classList\.add\('sm-squeeze'\)/, 'a table that does not fit is marked');
  assert.match(html, /\.sm-mermaid \.mermaid:not\(:has\(> svg\)\)/, 'a diagram is drawn when its svg is the child of its element, and not the one inside the div that Mermaid draws in');
  assert.match(html, /\.sm-mermaid \.error-icon/, 'and it is not one when Mermaid drew its own error in the figure');
  assert.match(html, /\.sm-chapter-online/, 'the page that has it is named by the address of the chapter');
  assert.doesNotMatch(html, /window\.x = 1/, 'the scripts of the articles are not in the book');
});

test('the style sheets, the styles, the print stylesheet and the style of the book are in the head, in that order', (t) => {
  const html = hb.bookHtml(plan(site(t)), BOOK_OPTIONS);
  const head = html.slice(0, html.indexOf('</head>'));
  const places = ['<link rel="stylesheet" href="/_astro/mount.css">', '<style>.a{color:red}</style>', '<style>.print{}</style>', '<style>.book{}</style>'].map((needle) => head.indexOf(needle));
  assert.ok(places.every((place) => place > 0), String(places));
  assert.deepEqual([...places].sort((a, b) => a - b), places);
});

test('the cover says where the endpoint reference is when the book leaves it out, and does not when it has it', () => {
  const left = hb.coverText({ description: 'd', date: 'today', url: SITE, withEndpoints: false });
  const kept = hb.coverText({ description: 'd', date: 'today', url: SITE, withEndpoints: true });
  assert.deepEqual(left.facts.map(([name]) => name), ['Edition', 'Online', 'Licence', 'Endpoint reference']);
  assert.deepEqual(kept.facts.map(([name]) => name), ['Edition', 'Online', 'Licence']);
  assert.equal(left.facts[3][1], `${SITE}/api/endpoints/system/`);
});

test('the date of the edition is SOURCE_DATE_EPOCH when there is one, and a book is the same book on the same day', () => {
  const now = new Date('2026-11-27T10:00:00Z');
  assert.equal(hb.editionDate({}, now).toISOString(), now.toISOString());
  assert.equal(hb.editionDate({ SOURCE_DATE_EPOCH: '1764288000' }, now).toISOString(), '2025-11-28T00:00:00.000Z');
  assert.equal(hb.editionDate({ SOURCE_DATE_EPOCH: 'junk' }, now).toISOString(), now.toISOString());
  assert.equal(hb.longDate(new Date('2026-11-27T23:59:00Z')), '27 November 2026');
});

test('the request that prints the book asks for the bookmarks, the tags, the sheet and the footer, and fits the server that it starts', () => {
  const date = new Date('2026-11-27T00:00:00Z');
  const request = hb.printRequest({ url: 'http://127.0.0.1:1/__handbook__.html', date, keywords: ['a'] });
  assert.equal(request.format, 'A4');
  assert.equal(request.emulateMedia, 'print');
  assert.equal(request.outline, true);
  assert.equal(request.tagged, true, 'the bookmarks need the tags, and a screen reader needs them too');
  assert.equal(request.printBackground, true);
  assert.equal(request.info, true);
  assert.equal(request.viewport.width, hb.SHEET_WIDTH_PX, 'the page is laid out as wide as the text of a sheet');
  assert.equal(hb.SHEET_WIDTH_PX, Math.round(((210 - 32) / 25.4) * 96));
  assert.match(request.footerTemplate, /class="pageNumber"/);
  assert.match(request.footerTemplate, /class="totalPages"/);
  assert.equal(request.metadata.title, hb.TITLE);
  assert.equal(request.metadata.creationDate, '2026-11-27T00:00:00.000Z');
  assert.match(request.waitForFunction, /ready === 'yes'/);
  assert.match(request.waitForFunction, /throw new Error\(.*'the diagrams of the book were not drawn'\)/, 'a book without its diagrams fails instead of printing blank boxes');
  assert.match(request.waitForFunction, /'a diagram could not be drawn in ' \+ page\.broken/, 'and so does one with a diagram that says syntax error');
  const minutes = (text) => Number(/(\d+)m/.exec(text)?.[1]);
  assert.ok(request.timeout <= minutes(/requestTimeout:\s*(\S+)/.exec(hb.SERVER_CONFIG)[1]) * 60_000, 'the time that the request asks for is one that the server gives');
  assert.ok(minutes(/maxOperationTimeout:\s*(\S+)/.exec(hb.SERVER_CONFIG)[1]) >= minutes(/requestTimeout:\s*(\S+)/.exec(hb.SERVER_CONFIG)[1]));
  assert.ok(Number(/maxResponseBodyBytes:\s*(\d+)/.exec(hb.SERVER_CONFIG)?.[1]) >= hb.MAX_BYTES, 'the server sends any book that the check lets through');
});

test('the server that is started may reach this machine and nothing else', () => {
  const config = hb.SERVER_CONFIG;
  assert.match(config, /allowLocalhost: true/);
  assert.match(config, /blockPrivateNetworks: true/);
  assert.deepEqual([...config.matchAll(/^\s+- (\S+)$/gm)].map((match) => match[1]), ['127.0.0.1', 'localhost']);
  assert.match(config, /host: 127\.0\.0\.1/);
});

/* ---------------------------------------------------------------------------
 * The bookmarks of a PDF
 * ------------------------------------------------------------------------ */

test('the bookmarks of a PDF are read as a tree with the page that each goes to', async () => {
  const bytes = await makePdf({
    outline: [
      { title: 'Contents', page: 2, children: [] },
      { title: 'Part', page: 4, children: [{ title: 'Chapter', page: 5, children: [{ title: 'Section ü', page: 6, children: [] }] }, { title: 'Next chapter', page: 8, children: [] }] },
    ],
  });
  const outline = await hb.readOutline(bytes);
  assert.deepEqual(outline, [
    { title: 'Contents', page: 2, children: [] },
    { title: 'Part', page: 4, children: [{ title: 'Chapter', page: 5, children: [{ title: 'Section ü', page: 6, children: [] }] }, { title: 'Next chapter', page: 8, children: [] }] },
  ]);
});

test('a PDF with no bookmarks has none', async () => {
  assert.deepEqual(await hb.readOutline(await makePdf({ outline: [] })), []);
});

test('the page of a chapter and of a part is read from the bookmarks in the order of the plan', async (t) => {
  const book = plan(site(t));
  const pages = hb.pagesFromOutline(await hb.readOutline(await makePdf({ outline: outlineOf(book) })), book);
  assert.equal(pages.size, book.chapters.length + book.parts.length);
  assert.equal(pages.get('part-getting-started'), 4);
  assert.equal(pages.get('getting-started-introduction'), 6);
  assert.equal(pages.get('getting-started-quick-start'), 8);
  assert.equal(pages.get('part-guides'), 9);
});

test('a bookmark that lost the space where its heading wrapped is still the chapter', async (t) => {
  const book = plan(site(t));
  const outline = outlineOf(book);
  outline[2].children[0].title = 'PDFgeneration';
  const pages = hb.pagesFromOutline(await hb.readOutline(await makePdf({ outline })), book);
  assert.equal(pages.get('guides-pdf'), outline[2].children[0].page);
});

test('bookmarks that are not the shape of the plan are refused, not read into the wrong numbers', async (t) => {
  const book = plan(site(t));
  const read = async (outline) => hb.readOutline(await makePdf({ outline }));
  const fewer = outlineOf(book).slice(0, 3);
  await assert.rejects(async () => hb.pagesFromOutline(await read(fewer), book), /the PDF has 2 parts in its bookmarks, the plan has 3/);
  const swapped = outlineOf(book);
  swapped[1].title = 'Something else';
  await assert.rejects(async () => hb.pagesFromOutline(await read(swapped), book), /bookmark 1 is "Something else", the part is "Getting started"/);
  const short = outlineOf(book);
  short[2].children.pop();
  await assert.rejects(async () => hb.pagesFromOutline(await read(short), book), /the part "Guides" has 1 chapters in the bookmarks, 2 in the plan/);
  const renamed = outlineOf(book);
  renamed[1].children[1].title = 'Unexpected';
  await assert.rejects(async () => hb.pagesFromOutline(await read(renamed), book), /the bookmark "Unexpected" is where the chapter "Quick start" should be/);
});

/* ---------------------------------------------------------------------------
 * The check
 * ------------------------------------------------------------------------ */

test('a book that is whole passes the check', async (t) => {
  const book = plan(site(t));
  assert.deepEqual(await hb.checkBook(await makePdf({ outline: outlineOf(book) }), book), []);
});

test('the check says what is wrong with a book in words', async (t) => {
  const book = plan(site(t));
  const outline = outlineOf(book);
  assert.deepEqual(await hb.checkBook(Buffer.from('not a pdf at all'), book), ['it is not a PDF']);
  assert.match((await hb.checkBook(await makePdf({ outline, tagged: false }), book)).join('\n'), /it is not tagged \(MarkInfo\/Marked\)[\s\S]*no structure tree/);
  assert.match((await hb.checkBook(await makePdf({ outline, title: 'Other' }), book)).join('\n'), /its title is "Other", not "Surfmonkey handbook"/);
  assert.match((await hb.checkBook(await makePdf({ outline, pages: 3 }), book)).join('\n'), /it has 3 pages for 6 chapters/);
  assert.match((await hb.checkBook(await makePdf({ outline: [] }), book)).join('\n'), /the PDF has 0 parts in its bookmarks/);
  const backwards = outlineOf(book);
  backwards[2].children[0].page = 3;
  assert.match((await hb.checkBook(await makePdf({ outline: backwards }), book)).join('\n'), /"PDF generation" starts on page 3, before the page \d+ of what comes before it/);
});

/* ---------------------------------------------------------------------------
 * The static server and the request
 * ------------------------------------------------------------------------ */

const get = (origin, pathname, method = 'GET') =>
  new Promise((resolve, reject) => {
    const request = http.request(new URL(pathname, origin), { method, path: pathname }, (response) => {
      const parts = [];
      response.on('data', (part) => parts.push(part));
      response.on('end', () => resolve({ status: response.statusCode, headers: response.headers, body: Buffer.concat(parts).toString() }));
    });
    request.on('error', reject);
    request.end();
  });

test('the static server answers with the book where Chrome asks for it and with the files of the site everywhere else', async (t) => {
  const dist = site(t, PAGES, { 'robots.txt': 'secret' });
  writeFileSync(path.join(dist, '_astro', 'a.woff2'), 'font');
  const files = await hb.serveBook({ dist, book: () => '<p>the book</p>' });
  t.after(files.close);
  const book = await get(files.origin, '/__handbook__.html');
  assert.equal(book.status, 200);
  assert.equal(book.body, '<p>the book</p>');
  assert.match(book.headers['content-type'], /text\/html/);
  assert.equal(book.headers['cache-control'], 'no-store', 'the second print gets the second book');
  const font = await get(files.origin, '/_astro/a.woff2');
  assert.equal(font.headers['content-type'], 'font/woff2');
  assert.match((await get(files.origin, '/_astro/Draws.js')).headers['content-type'], /javascript/);
  assert.match((await get(files.origin, '/guides/pdf/')).body, /PDF generation/, 'a folder is its index.html');
  assert.equal((await get(files.origin, '/nowhere.css')).status, 404);
  assert.equal((await get(files.origin, '/__handbook__.html', 'HEAD')).body, '');
});

test('the static server does not leave the folder of the site, and takes a base path off what it is asked for', async (t) => {
  const dist = site(t);
  writeFileSync(path.join(path.dirname(dist), 'outside.txt'), 'outside');
  t.after(() => rmSync(path.join(path.dirname(dist), 'outside.txt'), { force: true }));
  const files = await hb.serveBook({ dist, base: '/docs', book: () => '' });
  t.after(files.close);
  assert.equal((await get(files.origin, '/../outside.txt')).status === 200, false);
  assert.equal((await get(files.origin, '/%2e%2e/outside.txt')).status === 200, false);
  assert.equal((await get(files.origin, '/%2e%2e%2foutside.txt')).status === 200, false);
  assert.equal((await get(files.origin, '/docs/_astro/Draws.js')).status, 200, 'the base path is where the site thinks that it is');
  assert.equal((await get(files.origin, '/%')).status, 400);
});

test('postJson sends the JSON and the key, and gives back the status, the headers and the body', async (t) => {
  const seen = [];
  const server = http.createServer((request, response) => {
    const parts = [];
    request.on('data', (part) => parts.push(part));
    request.on('end', () => {
      seen.push({ url: request.url, key: request.headers['x-api-key'], type: request.headers['content-type'], body: Buffer.concat(parts).toString() });
      response.writeHead(201, { 'X-Surfmonkey-Pages': '7' }).end('answer');
    });
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => server.close());
  const answer = await hb.postJson(`http://127.0.0.1:${server.address().port}/api/v1/pdf`, { a: 1 }, { apiKey: 'k' });
  assert.equal(answer.status, 201);
  assert.equal(answer.headers['x-surfmonkey-pages'], '7');
  assert.equal(answer.body.toString(), 'answer');
  assert.deepEqual(seen, [{ url: '/api/v1/pdf', key: 'k', type: 'application/json', body: '{"a":1}' }]);
});

test('postJson stops waiting for a server that does not answer, and says for how long it waited', async (t) => {
  const server = http.createServer(() => {});
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => {
    server.closeAllConnections();
    server.close();
  });
  await assert.rejects(hb.postJson(`http://127.0.0.1:${server.address().port}/`, {}, { timeoutMs: 300 }), /did not answer within 0 s|did not answer within 1 s/);
});

test('a failure of the server is a line with its code and what it says', () => {
  const problem = Buffer.from(JSON.stringify({ code: 'javascript_exception', detail: 'the diagrams were not drawn', title: 'Unprocessable' }));
  assert.equal(hb.describeFailure(422, problem), '422 javascript_exception: the diagrams were not drawn');
  const thrown = Buffer.from(JSON.stringify({
    code: 'javascript_exception',
    detail: 'javascript exception: Error: a diagram could not be drawn in example.com/a/: exception "Uncaught (in promise) Error: a diagram could not be drawn in example.com/a/" (3:38): Error: a diagram could not be drawn in example.com/a/\n    at eval (eval at <anonymous> (:395:21), <anonymous>:3:38)\n    at <anonymous>:404:21',
  }));
  assert.equal(hb.describeFailure(422, thrown), '422 javascript_exception: javascript exception: Error: a diagram could not be drawn in example.com/a/', 'what a script threw is said once, without its stack');
  assert.equal(hb.describeFailure(502, Buffer.from('bad gateway\n')), '502 bad gateway');
  assert.equal(hb.describeFailure(500, Buffer.from('x'.repeat(500))).length, 204);
});

/* ---------------------------------------------------------------------------
 * The print
 * ------------------------------------------------------------------------ */

/**
 * A server that prints with a book of its own: it reads the page that it is asked to print (from the static server of the
 * run, as Chrome does) and answers with a PDF whose bookmarks come from `outline(book, calls)`. `calls` keeps what it
 * saw, so that a test can say what the second print was given.
 */
function fakePrinter(book, outline = () => outlineOf(book, { skew: 0 }) && outlineOf(book), status = 200) {
  const calls = [];
  const post = async (address, body) => {
    const page = await get(new URL(body.url).origin, new URL(body.url).pathname);
    calls.push({ address, body, html: page.body });
    if (status !== 200) return { status, headers: {}, body: Buffer.from(JSON.stringify({ code: 'timeout', detail: 'too slow' })) };
    const bytes = await makePdf({ outline: outline(calls), pages: 60 });
    return { status: 200, headers: { 'x-surfmonkey-pages': '60', 'content-type': 'application/pdf' }, body: bytes };
  };
  return { post, calls };
}

const printOptions = (dist) => ({ server: { url: 'http://127.0.0.1:9' }, dist, site: SITE, base: '', env: { SOURCE_DATE_EPOCH: '1764288000' }, maxTries: 3 });

test('the book is printed twice: once without numbers, and once with the pages that the first print put the chapters on', async (t) => {
  const dist = site(t);
  const book = plan(dist);
  const { post, calls } = fakePrinter(book, () => outlineOf(book));
  const result = await hb.printBook(book, { ...printOptions(dist), post });
  assert.equal(result.tries, 2);
  assert.equal(calls.length, 2);
  assert.equal(calls[0].address, 'http://127.0.0.1:9/api/v1/pdf');
  assert.match(calls[0].html, /<span class="sm-toc-page">0000<\/span>/, 'the first print has placeholders');
  assert.doesNotMatch(calls[1].html, /<span class="sm-toc-page">0000<\/span>/, 'the second has numbers');
  assert.match(calls[1].html, /<a href="#guides-pdf"><span class="sm-toc-title">PDF generation<\/span><span class="sm-toc-dots" aria-hidden="true"><\/span><span class="sm-toc-page">\d+<\/span><\/a>/);
  assert.equal(result.pages.get('guides-pdf'), outlineOf(book)[2].children[0].page);
  assert.equal(result.sheets, 60);
  assert.deepEqual(await hb.checkBook(result.bytes, book), []);
  assert.equal(calls[0].body.url, calls[1].body.url);
  assert.match(calls[0].body.metadata.creationDate, /^2025-11-28T00:00:00/, 'SOURCE_DATE_EPOCH is the date of the edition');
});

test('a book whose numbers keep moving is not given out after the tries that it is allowed', async (t) => {
  const dist = site(t);
  const book = plan(dist);
  const { post, calls } = fakePrinter(book, (seen) => outlineOf(book, { skew: seen.length }));
  await assert.rejects(hb.printBook(book, { ...printOptions(dist), post, maxTries: 3 }), /still moving after 3 prints/);
  assert.equal(calls.length, 3);
});

test('a server that does not print, or answers with something that is not a PDF, is a failure with its words', async (t) => {
  const dist = site(t);
  const book = plan(dist);
  await assert.rejects(hb.printBook(book, { ...printOptions(dist), post: fakePrinter(book, undefined, 422).post }), /did not print the book: 422 timeout: too slow/);
  const notPdf = async () => ({ status: 200, headers: { 'content-type': 'text/html' }, body: Buffer.from('<html>') });
  await assert.rejects(hb.printBook(book, { ...printOptions(dist), post: notPdf }), /did not answer with a PDF \(text\/html\)/);
});

test('pages with a diagram and no script that draws one are refused before anything is printed', async (t) => {
  const dist = site(t);
  writeFileSync(path.join(dist, '_astro', 'Draws.js'), 'nothing');
  const book = plan(dist);
  let printed = 0;
  await assert.rejects(hb.printBook(book, { ...printOptions(dist), post: async () => (printed += 1) }), /none of the scripts that they load draws one/);
  assert.equal(printed, 0);
});

/* ---------------------------------------------------------------------------
 * The command
 * ------------------------------------------------------------------------ */

function capture() {
  const out = [];
  const err = [];
  return { io: { out: (line) => out.push(line), err: (line) => err.push(line) }, out, err };
}

test('--list says the parts and the chapters, and --html writes the page that would be printed', async (t) => {
  const dist = site(t);
  const listed = capture();
  assert.equal(await hb.main(['--list', '--dist', dist], { io: listed.io, env: {} }), 0);
  assert.deepEqual(listed.out.slice(0, 3), ['Getting started', '  /getting-started/introduction/  Introduction', '  /getting-started/quick-start/  Quick start']);
  assert.ok(!listed.out.some((line) => line.includes('/api/endpoints/')), 'the endpoint reference is left out');

  const withEndpoints = capture();
  assert.equal(await hb.main(['--list', '--with-endpoints', '--dist', dist], { io: withEndpoints.io, env: {} }), 0);
  assert.ok(withEndpoints.out.some((line) => line.includes('/api/endpoints/system/')));
  const viaEnv = capture();
  assert.equal(await hb.main(['--list', '--dist', dist], { io: viaEnv.io, env: { DOCS_HANDBOOK_ENDPOINTS: '1' } }), 0);
  assert.ok(viaEnv.out.some((line) => line.includes('/api/endpoints/system/')));

  const file = path.join(path.dirname(dist), 'book.html');
  t.after(() => rmSync(file, { force: true }));
  const wrote = capture();
  assert.equal(await hb.main(['--html', file, '--dist', dist], { io: wrote.io, env: {} }), 0);
  assert.match(readFileSync(file, 'utf8'), /<html lang="en" data-theme="light" class="sm-handbook">/);
  assert.match(wrote.out[0], /\(5 chapters\)/);
});

test('without a server, a build goes on and says what it left out, unless it was told that the book is required', async (t) => {
  const dist = site(t);
  const plain = capture();
  assert.equal(await hb.main(['--dist', dist], { io: plain.io, env: {} }), 0);
  assert.match(plain.out[0], /no server to print with .*left out/);
  assert.ok(!existsSync(path.join(dist, hb.FILE_NAME)));

  for (const args of [['--require'], []]) {
    const required = capture();
    const env = args.length === 0 ? { DOCS_HANDBOOK_REQUIRE: '1' } : {};
    assert.equal(await hb.main([...args, '--dist', dist], { io: required.io, env }), 2);
    assert.match(required.err[0], /no server to print with/);
  }
  const off = capture();
  assert.equal(await hb.main(['--dist', dist], { io: off.io, env: { DOCS_HANDBOOK_REQUIRE: '0' } }), 0, 'a switch that is off is off');
});

test('a server at SURFMONKEY_URL prints the book into the site, and --check holds that file to the plan', async (t) => {
  const dist = site(t);
  const server = http.createServer((_request, response) => response.writeHead(200).end('ok'));
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => server.close());
  const env = { SURFMONKEY_URL: `http://127.0.0.1:${server.address().port}`, SOURCE_DATE_EPOCH: '1764288000' };
  const book = plan(dist, { include: (pagePath) => !hb.ENDPOINT_PAGES.test(pagePath) });
  const { post } = fakePrinter(book, () => outlineOf(book));

  const run = capture();
  assert.equal(await hb.main(['--dist', dist], { io: run.io, env, where: { post } }), 0, run.err.join('\n'));
  assert.match(run.out.at(-1), /wrote .*surfmonkey-handbook\.pdf: 60 sheets, .* MB, 5 chapters in 3 parts, numbered in 2 prints/);
  assert.ok(existsSync(path.join(dist, hb.FILE_NAME)));

  const checked = capture();
  assert.equal(await hb.main(['--check', '--dist', dist], { io: checked.io, env: {} }), 0, checked.err.join('\n'));
  assert.match(checked.out[0], /surfmonkey-handbook\.pdf is whole \(5 chapters in 3 parts/);

  writeFileSync(path.join(dist, hb.FILE_NAME), await makePdf({ outline: [], tagged: false }));
  const broken = capture();
  assert.equal(await hb.main(['--check', '--dist', dist], { io: broken.io, env: {} }), 1);
  assert.ok(broken.err.length >= 2, broken.err.join('\n'));
  assert.match(broken.err.join('\n'), /not tagged/);

  rmSync(path.join(dist, hb.FILE_NAME));
  const missing = capture();
  assert.equal(await hb.main(['--check', '--dist', dist], { io: missing.io, env: {} }), 1);
  assert.match(missing.err[0], /does not exist; run node scripts\/handbook\.mjs after astro build/);
});

test('a print that fails fails the run, and leaves no half of a book in the site', async (t) => {
  const dist = site(t);
  const server = http.createServer((_request, response) => response.writeHead(200).end('ok'));
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => server.close());
  const book = plan(dist, { include: (pagePath) => !hb.ENDPOINT_PAGES.test(pagePath) });
  const run = capture();
  const code = await hb.main(['--dist', dist], { io: run.io, env: { SURFMONKEY_URL: `http://127.0.0.1:${server.address().port}` }, where: { post: fakePrinter(book, undefined, 500).post } });
  assert.equal(code, 2);
  assert.match(run.err[0], /did not print the book: 500 timeout/);
  assert.ok(!existsSync(path.join(dist, hb.FILE_NAME)));
  assert.deepEqual(
    (await import('node:fs')).readdirSync(dist).filter((name) => name.endsWith('.tmp')),
    [],
  );
});

test('a bad argument is a failure with the usage', async () => {
  const run = capture();
  assert.equal(await hb.main(['--nonsense'], { io: run.io, env: {} }), 2);
  assert.match(run.err[0], /unknown argument --nonsense[\s\S]*usage: node scripts\/handbook\.mjs/);
  const missing = capture();
  assert.equal(await hb.main(['--html'], { io: missing.io, env: {} }), 2);
  assert.match(missing.err[0], /--html needs a value/);
  const help = capture();
  assert.equal(await hb.main(['--help'], { io: help.io, env: {} }), 0);
  assert.match(help.out[0], /usage: node scripts\/handbook\.mjs/);
});

test('a site that is not built is a failure of the run, not of the code', async (t) => {
  const run = capture();
  assert.equal(await hb.main(['--dist', scratch(t)], { io: run.io, env: {} }), 2);
  assert.match(run.err[0], /run astro build first/);
});

/* ---------------------------------------------------------------------------
 * A real server, when there is one
 * ------------------------------------------------------------------------ */

test(
  'a Surfmonkey server prints the book: it is a tagged PDF whose bookmarks are the chapters, with the numbers that the contents show',
  { skip: process.env.SURFMONKEY || process.env.SURFMONKEY_URL ? false : 'set SURFMONKEY to the binary of a server to run this', timeout: 300_000 },
  async (t) => {
    const dist = site(t, PAGES);
    const run = capture();
    const code = await hb.main(['--dist', dist], { io: run.io, env: process.env });
    assert.equal(code, 0, run.err.join('\n'));
    const file = path.join(dist, hb.FILE_NAME);
    const bytes = readFileSync(file);
    const book = plan(dist, { include: (pagePath) => !hb.ENDPOINT_PAGES.test(pagePath) });
    assert.deepEqual(await hb.checkBook(bytes, book), []);
    const pages = hb.pagesFromOutline(await hb.readOutline(bytes), book);
    assert.ok(pages.get('guides-pdf') > pages.get('getting-started-quick-start'));
    assert.match(run.out.at(-1), /numbered in 2 prints/);
  },
);
