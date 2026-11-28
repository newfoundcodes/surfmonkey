import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import * as og from './og-images.mjs';

const script = fileURLToPath(new URL('./og-images.mjs', import.meta.url));

/** A folder that is removed when the test is over. */
function scratch(t) {
  const dir = mkdtempSync(path.join(tmpdir(), 'og-test-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return dir;
}

function put(root, name, text) {
  const file = path.join(root, name);
  mkdirSync(path.dirname(file), { recursive: true });
  writeFileSync(file, text);
}

/** The first bytes of a PNG of the given size: all that anything here reads of one. */
function pngHeader(width, height) {
  const bytes = Buffer.alloc(64);
  Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]).copy(bytes, 0);
  bytes.writeUInt32BE(13, 8);
  bytes.write('IHDR', 12, 'latin1');
  bytes.writeUInt32BE(width, 16);
  bytes.writeUInt32BE(height, 20);
  return bytes;
}

const card = pngHeader(1200, 630);
const keep = async (bytes) => bytes;

const words = {
  en: { 'sm.nav.documentation': 'Documentation', 'sm.section.default': 'Documentation', 'sm.section.guides': 'Guides', 'sm.section.getting-started': 'Getting started' },
  es: { 'sm.nav.documentation': 'Documentación', 'sm.section.default': 'Documentación', 'sm.section.guides': 'Guías', 'sm.section.getting-started': 'Primeros pasos' },
};
const fonts = [{ family: 'Inter', base64: 'AAAA', digest: 'aaaa' }, { family: 'Geist Mono', base64: 'BBBB', digest: 'bbbb' }];
const template = '<h1>{{ .title }}</h1>';
const where = { host: 'surfmonkey.example', base: '' };

const page = (route, title = 'Title', description = 'Description', locale = 'en') => ({ file: `${route}.md`, route, path: route ? `/${route}/` : '/', locale, title, description });

/* ---------------------------------------------------------------------------
 * The text of the pages
 * ------------------------------------------------------------------------ */

test('a scalar of the front matter is read as YAML reads it, on one line', () => {
  assert.equal(og.yamlText('Screenshots'), 'Screenshots');
  assert.equal(og.yamlText('  C# for Surfmonkey  '), 'C# for Surfmonkey', 'a # that no space comes before is part of the text');
  assert.equal(og.yamlText('Screenshots # not a title'), 'Screenshots', 'a comment is not text');
  assert.equal(og.yamlText('"A4 with margins and \\"page 1 of 3\\" in the footer."'), 'A4 with margins and "page 1 of 3" in the footer.');
  assert.equal(og.yamlText('"caf\\u00e9 \\\\ ok"'), 'café \\ ok');
  assert.equal(og.yamlText('"Error codes" # the page'), 'Error codes');
  assert.equal(og.yamlText("'it''s here'"), "it's here");
  assert.equal(og.yamlText('two   spaces\tand a tab'), 'two spaces and a tab');
});

test('a scalar over several lines, or with quotes that do not close, is refused and not half read', () => {
  assert.throws(() => og.yamlText('>-', 'guides/x.md: description'), /guides\/x\.md: description: a value over several lines/);
  assert.throws(() => og.yamlText('|'), /several lines/);
  assert.throws(() => og.yamlText(''), /several lines/);
  assert.throws(() => og.yamlText('"never closed'), /do not close/);
  assert.throws(() => og.yamlText("'never closed"), /do not close/);
});

test('the pages are the Markdown and MDX of the content folder that Starlight would build', (t) => {
  const dir = scratch(t);
  put(dir, 'index.mdx', '---\ntitle: Surfmonkey\ndescription: A long description of the site.\ntemplate: splash\nhero:\n  title: Headless Chromium, as an HTTP API.\n  tagline: One binary.\n  actions:\n    - text: Get started\n      link: /getting-started/\n---\n\nimport X from "x";\n');
  put(dir, 'guides/screenshots.md', '---\ntitle: Screenshots\ndescription: "Capture the page."\n---\n\nBody\n');
  put(dir, 'migrating/index.md', "---\ntitle: 'Moving to Surfmonkey'\ndescription: Where to start.\n---\n");
  put(dir, 'es/index.mdx', '---\ntitle: Surfmonkey\ndescription: Una descripción.\nhero:\n  title: Chromium sin interfaz, como una API HTTP.\n  tagline: Un solo binario.\n---\n');
  put(dir, 'es/getting-started/introduction.md', '---\r\ntitle: Introducción\r\ndescription: Qué es Surfmonkey.\r\n---\r\nTexto\r\n');
  put(dir, 'guides/_partial.md', '---\ntitle: Not a page\ndescription: Underscore.\n---\n');
  put(dir, '_hidden/page.md', '---\ntitle: Not a page\ndescription: Underscore.\n---\n');
  put(dir, 'guides/draft.md', '---\ntitle: Draft\ndescription: Not yet.\ndraft: true\n---\n');
  put(dir, 'guides/notes.txt', 'not a page');

  const pages = og.readPages(dir);
  assert.deepEqual(
    pages.map((p) => [p.path, p.route, p.locale, p.title, p.description]),
    [
      ['/', '', 'en', 'Headless Chromium, as an HTTP API.', 'One binary.'],
      ['/es/', 'es', 'es', 'Chromium sin interfaz, como una API HTTP.', 'Un solo binario.'],
      ['/es/getting-started/introduction/', 'es/getting-started/introduction', 'es', 'Introducción', 'Qué es Surfmonkey.'],
      ['/guides/screenshots/', 'guides/screenshots', 'en', 'Screenshots', 'Capture the page.'],
      ['/migrating/', 'migrating', 'en', 'Moving to Surfmonkey', 'Where to start.'],
    ],
    'in the order of their addresses; a landing page says what its hero says, a page called index is the address of its folder, and the language is the folder',
  );
});

test('a page without a title stops the run and says which, and a page without a description says what the site says', (t) => {
  const dir = scratch(t);
  put(dir, 'a.md', '---\ndescription: No title.\n---\n');
  assert.throws(() => og.readPages(dir), /a\.md: the page has no title/);
  put(dir, 'a.md', '---\ntitle: No description\n---\n');
  const [bare] = og.readPages(dir);
  assert.equal(bare.description, '');
  assert.equal(og.cardData(bare, { words: { ...words, en: { ...words.en, 'sm.site.description': 'The site.' } }, host: 'h', base: '' }).description, 'The site.');
  put(dir, 'a.md', '---\ntitle: T\ndescription: >-\n  over\n  lines\n---\n');
  assert.throws(() => og.readPages(dir), /a\.md: description: a value over several lines/);
});

test('a page that has a slug stands where the slug says', (t) => {
  const dir = scratch(t);
  put(dir, 'guides/long-file-name.md', '---\ntitle: T\ndescription: D\nslug: guides/short\n---\n');
  put(dir, 'start.md', '---\ntitle: Start\ndescription: D\nslug: ""\n---\n');
  assert.deepEqual(og.readPages(dir).map((p) => [p.path, p.route]), [['/', ''], ['/guides/short/', 'guides/short']]);
});

test('every page of the site can have a card', () => {
  const pages = og.readPages();
  assert.ok(pages.length > 100, `${pages.length} pages`);
  assert.equal(new Set(pages.map((p) => p.path)).size, pages.length, 'two files are the same page');
  for (const p of pages) {
    assert.match(p.file, /^[a-z0-9._/-]+$/, `${p.file}: Starlight makes the address of a page from its name and would change it`);
    assert.ok(p.title.length <= 100, `${p.file}: a title of ${p.title.length} characters does not go on a card`);
    assert.ok(p.description.length > 0, `${p.file}: a card says what the page says it is about, so give the page a description`);
  }
  const home = pages.find((p) => p.path === '/');
  assert.equal(home.title, 'Headless Chromium, as an HTTP API.', 'the card of the home page says its headline');
  assert.ok(pages.some((p) => p.path === '/es/'), 'the Spanish home page');
});

/* ---------------------------------------------------------------------------
 * The cards
 * ------------------------------------------------------------------------ */

test('a card says the section, the title, the description and the address of its page', () => {
  const data = (p, extra = {}) => og.cardData(p, { words, host: 'surfmonkey.example', base: '', ...extra });
  assert.deepEqual(data(page('guides/screenshots', 'Screenshots', 'Capture.')), {
    lang: 'en',
    section: 'Guides',
    title: 'Screenshots',
    description: 'Capture.',
    url: 'surfmonkey.example/guides/screenshots/',
  });
  assert.equal(data(page('')).section, 'Documentation', 'the home page is the documentation');
  assert.equal(data(page('')).url, 'surfmonkey.example', 'and its address is the host');
  assert.equal(data(page('tools/x')).section, 'Documentation', 'a section that has no word is the documentation');
  const es = data(page('es/getting-started/introduction', 'Introducción', 'Qué es.', 'es'));
  assert.equal(es.lang, 'es');
  assert.equal(es.section, 'Primeros pasos', 'in the language of the page, not of the section of the English page');
  assert.equal(data(page('es', 'Inicio', 'x', 'es')).section, 'Documentación');
  assert.equal(data(page('guides/x'), { base: '/docs' }).url, 'surfmonkey.example/docs/guides/x/', 'a site under a base path says so');
  assert.equal(data(page(''), { base: '/docs' }).url, 'surfmonkey.example/docs');
});

test('the names of cards are the names of pages and a digest of everything that is in the card', () => {
  const a = page('guides/screenshots');
  const [plan] = og.planCards([a], { template, fonts, words, ...where });
  assert.match(plan.file, /^guides-screenshots-[0-9a-f]{10}\.png$/);
  assert.equal(plan.path, '/guides/screenshots/');
  assert.deepEqual(og.planCards([a], { template, fonts, words, ...where }), [plan], 'the same card is the same name');
  const named = (p, extra = {}) => og.planCards([p], { template, fonts, words, ...where, ...extra })[0].file;
  const base = named(a);
  assert.notEqual(named({ ...a, title: 'Screenshot' }), base, 'a title');
  assert.notEqual(named({ ...a, description: 'Other.' }), base, 'a description');
  assert.notEqual(named(a, { template: `${template} ` }), base, 'the template');
  assert.notEqual(named(a, { fonts: [{ ...fonts[0], digest: 'cccc' }, fonts[1]] }), base, 'a typeface');
  assert.notEqual(named(a, { host: 'other.example' }), base, 'the address that it shows');
  assert.notEqual(named(a, { words: { ...words, en: { ...words.en, 'sm.section.guides': 'Handbook' } } }), base, 'the section');
  assert.equal(named({ ...a, file: 'other.md' }), base, 'what the card does not say is not in its name');
  assert.equal(og.planCards([page('es', 'x', 'y', 'es'), page('')], { template, fonts, words, ...where }).map((c) => c.file.split('-')[0]).join(), 'index,es', 'the home pages have names of their own, in the order of their addresses');
});

test('two files that are one page are refused, and two pages that make one name are not', () => {
  assert.throws(() => og.planCards([page('guides/x'), page('guides/x')], { template, fonts, words, ...where }), /two pages have the card guides-x-[0-9a-f]{10}\.png: \/guides\/x\//, 'x.md and x.mdx are the same address');
  // `a-b` and `a/b` make the same name, and the digest is what tells their cards apart: the address is on the card.
  const files = og.planCards([page('a-b'), page('a/b')], { template, fonts, words, ...where }).map((c) => c.file);
  assert.equal(new Set(files).size, 2);
  assert.ok(files.every((f) => f.startsWith('a-b-')));
});

test('the name of a page, without its digest', () => {
  assert.equal(og.slugOf('/'), 'index');
  assert.equal(og.slugOf('/es/'), 'es');
  assert.equal(og.slugOf('/guides/screenshots/'), 'guides-screenshots');
  assert.equal(og.slugOf('/concepts/decisions/0004-in-memory-jobs/'), 'concepts-decisions-0004-in-memory-jobs');
});

test('the request that draws a card is a screenshot of the template, as big as a card, with the typefaces', () => {
  const [plan] = og.planCards([page('guides/x', 'Title', 'Words & <b>markup</b>')], { template, fonts, words, ...where });
  const request = og.renderRequest(plan, { template, fonts });
  assert.equal(request.html, template);
  assert.deepEqual(request.templateData, plan.data, 'the words go in as data, which the server escapes');
  assert.deepEqual(request.viewport, { width: 1200, height: 630 });
  assert.equal(request.format, 'png');
  assert.deepEqual(
    request.fonts.map((f) => [f.family, f.contentBase64, f.format, f.weight, f.display]),
    [['Inter', 'AAAA', 'woff2', '100 900', 'block'], ['Geist Mono', 'BBBB', 'woff2', '100 900', 'block']],
  );
  assert.deepEqual(JSON.parse(JSON.stringify(request)), request);
});

test('the template asks for what a card says, reaches nothing, and the typefaces are the ones of the site', () => {
  const template = readFileSync(og.TEMPLATE_FILE, 'utf8');
  const asked = [...template.matchAll(/\{\{\s*\.(\w+)\s*\}\}/g)].map((m) => m[1]);
  const said = Object.keys(og.cardData(page('x'), { words, host: 'h', base: '' }));
  assert.deepEqual([...new Set(asked)].sort(), said.sort(), 'every word of a card is in the template and every word of the template is in a card');
  assert.equal(template.replaceAll(/\{\{\s*\.\w+\s*\}\}/g, '').includes('{{'), false, 'the template has no other action');
  const addresses = template.match(/https?:\/\/[^\s"')]+/g) ?? [];
  assert.deepEqual(addresses, ['http://www.w3.org/2000/svg'], 'it names no address to fetch: a card draws the same without a network');
  assert.doesNotMatch(template, /<script[^>]*\ssrc=|<link\b|@import|url\(/i, 'and loads nothing');
  assert.match(template, /font-family:\s*'Inter'/);
  assert.match(template, /font-family:\s*'Geist Mono'/);
  for (const { family } of og.FONT_FILES) assert.ok(template.includes(`'${family}'`), family);
  const loaded = og.loadFonts();
  assert.deepEqual(loaded.map((f) => f.family), og.FONT_FILES.map((f) => f.family));
  for (const f of loaded) {
    assert.match(f.digest, /^[0-9a-f]{64}$/);
    assert.equal(Buffer.from(f.base64, 'base64').toString('latin1', 0, 4), 'wOF2', `${f.family} is a woff2 file`);
  }
});

test('the words of the languages of the site are the ones that the components read', () => {
  const loaded = og.loadWords();
  assert.deepEqual(Object.keys(loaded).sort(), ['en', 'es']);
  for (const code of ['en', 'es']) {
    assert.ok(loaded[code]['sm.nav.documentation'], code);
    assert.ok(loaded[code]['sm.section.default'], code);
  }
  assert.equal(loaded.en['sm.section.guides'], 'Guides');
  assert.equal(loaded.es['sm.section.guides'], 'Guías');
});

test('the host and the base of the site are the ones that astro.config.mjs reads', () => {
  assert.deepEqual(og.siteOf({}), { site: 'https://surfmonkey.newfoundcodes.com', base: '', host: 'surfmonkey.newfoundcodes.com', url: 'https://surfmonkey.newfoundcodes.com' });
  assert.deepEqual(og.siteOf({ SITE_URL: 'https://me.github.io/', SITE_BASE: '/surfmonkey/' }), { site: 'https://me.github.io', base: '/surfmonkey', host: 'me.github.io', url: 'https://me.github.io/surfmonkey' });
  assert.equal(og.siteOf({ SITE_BASE: '/' }).base, '');
  // The documentation of a release is served under its id, and its cards and its handbook say so.
  assert.deepEqual(og.siteOf({ DOCS_VERSION: 'v1' }), { site: 'https://surfmonkey.newfoundcodes.com', base: '/v1', host: 'surfmonkey.newfoundcodes.com', url: 'https://surfmonkey.newfoundcodes.com/v1' });
  assert.equal(og.siteOf({ DOCS_VERSION: 'v2', SITE_BASE: '/surfmonkey/v2' }).base, '/surfmonkey/v2');
});

test('the size of a PNG is read from its header, and what is not one has none', () => {
  assert.deepEqual(og.pngSize(pngHeader(1200, 630)), { width: 1200, height: 630 });
  assert.equal(og.pngSize(Buffer.from('<!doctype html>'.repeat(5))), undefined);
  assert.equal(og.pngSize(Buffer.alloc(10)), undefined);
  const wrong = pngHeader(1, 1);
  wrong.write('IDAT', 12, 'latin1');
  assert.equal(og.pngSize(wrong), undefined, 'the first chunk of a PNG is its header');
});

test('a card is made smaller and is the same card', async (t) => {
  const sharp = await import('sharp').then((m) => m.default, () => undefined);
  if (!sharp) return t.skip('sharp is not installed');
  // A card as a browser makes it, a few flat colours and a glow, saved with no compression at all.
  const svg = '<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="630"><defs><radialGradient id="g" cx="50%" cy="0%" r="80%"><stop offset="0" stop-color="#5E6AD2" stop-opacity=".5"/><stop offset="1" stop-color="#5E6AD2" stop-opacity="0"/></radialGradient></defs><rect width="1200" height="630" fill="#08090a"/><rect width="1200" height="630" fill="url(#g)"/><rect x="80" y="80" width="300" height="72" rx="18" fill="#5E6AD2"/></svg>';
  const png = await sharp(Buffer.from(svg)).png({ compressionLevel: 0 }).toBuffer();
  const smaller = await og.palette(png);
  assert.ok(smaller.length < png.length / 4, `${smaller.length} bytes against ${png.length}`);
  assert.deepEqual(og.pngSize(smaller), { width: 1200, height: 630 });
  const kept = await sharp(Buffer.from(svg)).png({ palette: true, colours: 2, effort: 10 }).toBuffer();
  assert.ok((await og.palette(kept)).length <= kept.length, 'a card is never made bigger');
  await assert.rejects(og.palette(Buffer.from('not a picture')), 'what is not a picture is not made up');
});

/* ---------------------------------------------------------------------------
 * Drawing
 * ------------------------------------------------------------------------ */

/** A server that draws every card as a PNG header of `size`, or fails as `fail` says, and keeps what it was asked. */
async function fakeServer(t, { size = [1200, 630], fail = () => undefined, contentType = 'image/png', body } = {}) {
  const seen = { requests: [], inFlight: 0, maxInFlight: 0, health: 0 };
  const server = createServer((req, res) => {
    if (req.url === '/health') {
      seen.health += 1;
      res.writeHead(200, { 'Content-Type': 'application/json' }).end('{"status":"ok"}');
      return;
    }
    const chunks = [];
    req.on('data', (c) => chunks.push(c));
    req.on('end', () => {
      seen.inFlight += 1;
      seen.maxInFlight = Math.max(seen.maxInFlight, seen.inFlight);
      const request = JSON.parse(Buffer.concat(chunks).toString('utf8'));
      seen.requests.push({ method: req.method, url: req.url, key: req.headers['x-api-key'], request });
      const failure = fail(seen.requests.length, request);
      setTimeout(() => {
        seen.inFlight -= 1;
        if (failure) {
          res.writeHead(failure.status, { 'Content-Type': 'application/problem+json' }).end(JSON.stringify(failure.problem));
          return;
        }
        res.writeHead(200, { 'Content-Type': contentType }).end(body ?? pngHeader(...size));
      }, 15);
    });
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => new Promise((resolve) => server.close(resolve)));
  return { url: `http://127.0.0.1:${server.address().port}`, seen };
}

const plans = (n) => og.planCards(Array.from({ length: n }, (_, i) => page(`guides/p${i}`, `Page ${i}`)), { template, fonts, words, ...where });

test('cards are drawn by the server, a few at a time, and kept as whole files', async (t) => {
  const out = scratch(t);
  const server = await fakeServer(t);
  const cards = plans(9);
  const { drawn, failed } = await og.drawCards(cards, { url: server.url, apiKey: 'k', template, fonts, outDir: out, concurrency: 3, optimize: keep });
  assert.equal(drawn.length, 9);
  assert.deepEqual(failed, []);
  assert.deepEqual(readdirSync(out).sort(), cards.map((c) => c.file).sort(), 'a file for each card and nothing else');
  assert.ok(server.seen.maxInFlight <= 3 && server.seen.maxInFlight > 1, `${server.seen.maxInFlight} at a time`);
  const [first] = server.seen.requests;
  assert.equal(first.method, 'POST');
  assert.equal(first.url, '/api/v1/screenshot');
  assert.equal(first.key, 'k');
  assert.equal(first.request.html, template);
  assert.deepEqual(first.request.viewport, { width: 1200, height: 630 });
  assert.deepEqual(og.pngSize(readFileSync(path.join(out, cards[0].file))), { width: 1200, height: 630 });
});

test('a card that fails is drawn once more, and then it is reported', async (t) => {
  const out = scratch(t);
  // The first request of every card fails, the second does not; one card fails always.
  const calls = new Map();
  const server = await fakeServer(t, {
    fail: (_n, request) => {
      const title = request.templateData.title;
      calls.set(title, (calls.get(title) ?? 0) + 1);
      if (title === 'Page 1') return { status: 503, problem: { code: 'browser_unavailable', detail: 'no browser' } };
      return calls.get(title) === 1 ? { status: 500, problem: { code: 'internal', detail: 'try again' } } : undefined;
    },
  });
  const cards = plans(3);
  const { drawn, failed } = await og.drawCards(cards, { url: server.url, template, fonts, outDir: out, optimize: keep });
  assert.deepEqual(drawn.map((c) => c.data.title).sort(), ['Page 0', 'Page 2']);
  assert.equal(failed.length, 1);
  assert.equal(failed[0].card.data.title, 'Page 1');
  assert.equal(failed[0].error, '503 browser_unavailable: no browser');
  assert.equal(calls.get('Page 1'), 2, 'one more try');
  assert.equal(readdirSync(out).length, 2, 'no file of the card that failed, and no leftover');
});

test('what the server answers is held to what a card is', async (t) => {
  for (const [what, options, message] of [
    ['a picture of another size', { size: [800, 600] }, /the card is 800 by 600, not 1200 by 630/],
    ['a page that is not a picture', { contentType: 'text/html', body: Buffer.from('<html>oops</html>') }, /did not answer with a PNG \(text\/html\)/],
  ]) {
    const out = scratch(t);
    const server = await fakeServer(t, options);
    const { drawn, failed } = await og.drawCards(plans(1), { url: server.url, template, fonts, outDir: out, optimize: keep });
    assert.equal(drawn.length, 0, what);
    assert.match(failed[0].error, message, what);
    assert.deepEqual(readdirSync(out), [], what);
  }
});

test('a server that does not answer is a failure of each card and not a hang', async (t) => {
  const out = scratch(t);
  const { drawn, failed } = await og.drawCards(plans(2), { url: 'http://127.0.0.1:1', template, fonts, outDir: out, optimize: keep, timeoutMs: 2000 });
  assert.equal(drawn.length, 0);
  assert.equal(failed.length, 2);
});

test('cards that no page has are removed, and nothing else in the folder is', (t) => {
  const out = scratch(t);
  const names = ['guides-x-0123456789.png', 'guides-y-abcdef0123.png', 'old-title-1111111111.png', '.guides-z-2222222222.png.4242.tmp', 'logo.png', 'readme.txt', 'guides-x-0123.png'];
  for (const name of names) put(out, name, 'x');
  const removed = og.prune(out, new Set(['guides-x-0123456789.png', 'guides-y-abcdef0123.png']));
  assert.deepEqual(removed.sort(), ['.guides-z-2222222222.png.4242.tmp', 'old-title-1111111111.png']);
  assert.deepEqual(readdirSync(out).sort(), ['guides-x-0123.png', 'guides-x-0123456789.png', 'guides-y-abcdef0123.png', 'logo.png', 'readme.txt'].sort());
  assert.deepEqual(og.prune(path.join(out, 'nowhere'), new Set()), [], 'no folder, nothing to remove');
});

test('the list of the cards says, for each page, which card is its card and what is on it', () => {
  const cards = og.planCards([page('guides/b', 'Bee'), page('guides/a', 'Ay'), page('')], { template, fonts, words, ...where });
  const text = og.manifestOf(cards);
  assert.ok(text.endsWith('}\n'));
  const parsed = JSON.parse(text);
  assert.equal(parsed.width, 1200);
  assert.equal(parsed.height, 630);
  assert.deepEqual(Object.keys(parsed.pages), ['/', '/guides/a/', '/guides/b/'], 'in the order of the addresses, so that the file does not change when nothing did');
  assert.deepEqual(parsed.pages['/guides/a/'], { image: `/og/${cards[1].file}`, title: 'Ay' });
});

/* ---------------------------------------------------------------------------
 * A server that this script starts
 * ------------------------------------------------------------------------ */

/**
 * A stand-in for the server: a program that listens where SURFMONKEY_SERVER_PORT says, answers /health and the
 * screenshot, and tells what it was started with on /env. `body` is what it does when it starts.
 */
function fakeBinary(t, body = '') {
  const dir = scratch(t);
  const file = path.join(dir, 'surfmonkey');
  writeFileSync(
    file,
    `#!/usr/bin/env node
const http = require('node:http');
const fs = require('node:fs');
${body}
const png = Buffer.alloc(64);
Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]).copy(png, 0);
png.writeUInt32BE(13, 8); png.write('IHDR', 12, 'latin1'); png.writeUInt32BE(1200, 16); png.writeUInt32BE(630, 20);
const server = http.createServer((req, res) => {
  if (req.url === '/health') return res.writeHead(200).end('{"status":"ok"}');
  if (req.url === '/env') {
    const config = process.argv[4] ? fs.readFileSync(process.argv[4], 'utf8') : '';
    return res.writeHead(200).end(JSON.stringify({ argv: process.argv.slice(2), config, env: process.env }));
  }
  req.resume();
  req.on('end', () => res.writeHead(200, { 'Content-Type': 'image/png' }).end(png));
});
server.listen(Number(process.env.SURFMONKEY_SERVER_PORT), '127.0.0.1');
process.on('SIGTERM', () => server.close(() => process.exit(0)));
`,
  );
  chmodSync(file, 0o755);
  return file;
}

test('a server that this script starts is on a port of its own, with nothing of the person who runs it', async (t) => {
  const binary = fakeBinary(t);
  const env = { ...process.env, HTTPS_PROXY: 'http://proxy.invalid:3128', http_proxy: 'http://proxy.invalid:3128', ALL_PROXY: 'socks5://x', SURFMONKEY_BROWSER_PATH: '/opt/chrome', XDG_STATE_HOME: '/home/someone/.local/state' };
  const server = await og.startServer(binary, { env });
  let stopped = false;
  t.after(async () => {
    if (!stopped) await server.stop();
  });
  const seen = await (await fetch(`${server.url}/env`)).json();
  assert.equal(seen.argv[0], 'serve');
  assert.equal(seen.argv[1], '--config');
  assert.match(seen.config, /noSandbox: true/);
  assert.match(seen.config, /host: 127\.0\.0\.1/);
  assert.equal(new URL(server.url).hostname, '127.0.0.1');
  for (const name of ['HTTPS_PROXY', 'http_proxy', 'ALL_PROXY']) assert.equal(seen.env[name], undefined, `${name} does not reach the server`);
  assert.equal(seen.env.SURFMONKEY_BROWSER_PATH, '/opt/chrome', 'the Chrome that was asked for is the one it uses');
  assert.equal(seen.env.SURFMONKEY_LOGGING_LEVEL, 'warn');
  const work = path.dirname(seen.argv[2]);
  for (const name of ['XDG_STATE_HOME', 'XDG_CONFIG_HOME', 'XDG_DATA_HOME', 'SURFMONKEY_DATA_DIR']) {
    assert.ok(seen.env[name].startsWith(work), `${name} is in the folder of this run, not ${seen.env[name]}`);
  }
  assert.ok(existsSync(work));
  await server.stop();
  stopped = true;
  assert.equal(existsSync(work), false, 'its folder goes with it');
  await assert.rejects(fetch(`${server.url}/health`, { signal: AbortSignal.timeout(1000) }), 'and it does not answer any more');
});

test('a server that stops before it is ready, or cannot be started, fails the start and says why', async (t) => {
  const dies = fakeBinary(t, "console.error('no browser found'); process.exit(3);");
  await assert.rejects(og.startServer(dies, { timeoutMs: 20_000 }), /stopped before it was ready\nno browser found/);
  await assert.rejects(og.startServer(path.join(scratch(t), 'missing'), { timeoutMs: 20_000 }), /stopped before it was ready/);
  const silent = fakeBinary(t, 'setInterval(() => {}, 1000); process.on("SIGTERM", () => process.exit(0)); return;');
  await assert.rejects(og.startServer(silent, { timeoutMs: 600 }), /was not ready after/);
});

/* ---------------------------------------------------------------------------
 * The command
 * ------------------------------------------------------------------------ */

/** A content folder of three pages, a folder for the cards and for the list, and what `main` needs to run on them. */
function site(t) {
  const root = scratch(t);
  put(root, 'pages/index.mdx', '---\ntitle: Surfmonkey\ndescription: Site.\nhero:\n  title: Headless Chromium.\n  tagline: As an API.\n---\n');
  put(root, 'pages/guides/screenshots.md', '---\ntitle: Screenshots\ndescription: Capture the page.\n---\n');
  put(root, 'pages/es/index.mdx', '---\ntitle: Surfmonkey\ndescription: Sitio.\nhero:\n  title: Chromium sin interfaz.\n  tagline: Como una API.\n---\n');
  const out = [];
  const err = [];
  return {
    root,
    out,
    err,
    run: (argv, { env = {}, drawOptions = { optimize: keep }, extra = {} } = {}) =>
      og.main(argv, {
        io: { out: (s) => out.push(s), err: (s) => err.push(s) },
        env: { PATH: process.env.PATH, ...env },
        where: { pagesDir: path.join(root, 'pages'), outDir: path.join(root, 'og'), manifestFile: path.join(root, 'generated', 'og-cards.json'), distDir: path.join(root, 'dist'), words, fonts, drawOptions, ...extra },
      }),
    cards: () => (existsSync(path.join(root, 'og')) ? readdirSync(path.join(root, 'og')).sort() : []),
    manifest: () => JSON.parse(readFileSync(path.join(root, 'generated', 'og-cards.json'), 'utf8')),
    texts: () => ({ out: out.join(''), err: err.join('') }),
  };
}

test('a run draws the cards that are missing, writes the list, and the next run draws nothing', async (t) => {
  const s = site(t);
  const server = await fakeServer(t);
  const env = { SURFMONKEY_URL: server.url };
  assert.equal(await s.run([], { env }), 0);
  assert.equal(s.cards().length, 3);
  assert.equal(s.texts().out, 'og: 3 of 3 cards: 3 drawn, 0 kept\n');
  const list = s.manifest();
  assert.deepEqual(Object.keys(list.pages), ['/', '/es/', '/guides/screenshots/']);
  assert.equal(list.pages['/'].title, 'Headless Chromium.');
  assert.deepEqual(Object.values(list.pages).map((p) => p.image.slice('/og/'.length)).sort(), s.cards(), 'every card of the list is a file');
  const asked = server.seen.requests.length;

  s.out.length = 0;
  assert.equal(await s.run([], { env }), 0);
  assert.equal(server.seen.requests.length, asked, 'nothing was drawn again');
  assert.equal(s.texts().out, 'og: 3 of 3 cards: 0 drawn, 3 kept\n');
});

test('a page whose words change gets a new card under a new name, and the old card goes', async (t) => {
  const s = site(t);
  const server = await fakeServer(t);
  const env = { SURFMONKEY_URL: server.url };
  await s.run([], { env });
  const before = s.manifest().pages['/guides/screenshots/'].image;
  put(s.root, 'pages/guides/screenshots.md', '---\ntitle: Screenshots and PDFs\ndescription: Capture the page.\n---\n');
  s.out.length = 0;
  assert.equal(await s.run([], { env }), 0);
  const after = s.manifest().pages['/guides/screenshots/'];
  assert.notEqual(after.image, before);
  assert.equal(after.title, 'Screenshots and PDFs');
  assert.equal(s.cards().length, 3, 'one card of the page, not two');
  assert.ok(!s.cards().includes(before.slice('/og/'.length)));
  assert.equal(s.texts().out, 'og: 3 of 3 cards: 1 drawn, 2 kept, 1 removed\n');
  assert.equal(server.seen.requests.length, 4);
});

test('a page that is taken away loses its card and its place in the list', async (t) => {
  const s = site(t);
  const server = await fakeServer(t);
  await s.run([], { env: { SURFMONKEY_URL: server.url } });
  rmSync(path.join(s.root, 'pages', 'guides'), { recursive: true });
  assert.equal(await s.run([], { env: { SURFMONKEY_URL: server.url } }), 0);
  assert.equal(s.cards().length, 2);
  assert.deepEqual(Object.keys(s.manifest().pages), ['/', '/es/']);
});

test('--list tells what would be drawn and draws nothing', async (t) => {
  const s = site(t);
  assert.equal(await s.run(['--list']), 0);
  const lines = s.texts().out.trim().split('\n');
  assert.equal(lines.length, 4);
  assert.match(lines[0], /^\/\tindex-[0-9a-f]{10}\.png\tHeadless Chromium\.$/);
  assert.equal(lines[3], 'og: 3 cards');
  assert.deepEqual(s.cards(), []);
  assert.equal(existsSync(path.join(s.root, 'generated')), false, 'and writes no list');
});

test('without a server a build goes on with the cards it has, and says what is missing', async (t) => {
  const s = site(t);
  assert.equal(await s.run([]), 0, 'it is not a failure');
  assert.match(s.texts().err, /3 of 3 cards are missing, and no server draws them: set SURFMONKEY to a built server .* or SURFMONKEY_URL/);
  assert.match(s.texts().err, /the pages without a card show \/og\.png/);
  assert.deepEqual(s.manifest().pages, {}, 'the list is empty and the pages show the one image');
  assert.equal(await s.run(['--require']), 1, 'the build that is published is stopped by it');
  assert.equal(await s.run([], { env: { DOCS_OG_REQUIRE: '1' } }), 1, 'and so is what the variable asks for');
  for (const off of ['', '0', 'false', 'No']) assert.equal(await s.run([], { env: { DOCS_OG_REQUIRE: off } }), 0, `DOCS_OG_REQUIRE=${off} is off`);
});

test('the cards that exist are kept when no server is there to draw the rest', async (t) => {
  const s = site(t);
  const server = await fakeServer(t);
  await s.run([], { env: { SURFMONKEY_URL: server.url } });
  put(s.root, 'pages/guides/new.md', '---\ntitle: New\ndescription: A new page.\n---\n');
  assert.equal(await s.run([]), 0);
  assert.deepEqual(Object.keys(s.manifest().pages), ['/', '/es/', '/guides/screenshots/'], 'the page that has no card is not in the list');
  assert.match(s.texts().err, /1 of 4 cards are missing/);
  assert.equal(await s.run(['--require']), 1);
});

test('nothing is missing, nothing needs a server, and a published build passes', async (t) => {
  const s = site(t);
  const server = await fakeServer(t);
  await s.run([], { env: { SURFMONKEY_URL: server.url } });
  s.out.length = 0;
  s.err.length = 0;
  assert.equal(await s.run(['--require']), 0);
  assert.equal(s.texts().err, '');
});

test('a card that cannot be drawn is reported, and a published build stops on it', async (t) => {
  const s = site(t);
  const server = await fakeServer(t, { fail: (_n, request) => (request.templateData.title === 'Screenshots' ? { status: 500, problem: { code: 'internal', detail: 'the page crashed' } } : undefined) });
  const env = { SURFMONKEY_URL: server.url };
  assert.equal(await s.run([], { env }), 0);
  assert.match(s.texts().err, /og: \/guides\/screenshots\/: 500 internal: the page crashed/);
  assert.match(s.texts().err, /1 cards could not be drawn; the pages without a card show \/og\.png/);
  assert.match(s.texts().out, /2 of 3 cards: 2 drawn, 0 kept/);
  assert.deepEqual(Object.keys(s.manifest().pages), ['/', '/es/']);
  assert.equal(await s.run(['--require'], { env }), 1);
});

test('a server that is not there is a note, and for a published build a failure', async (t) => {
  const s = site(t);
  const env = { SURFMONKEY_URL: 'http://127.0.0.1:1' };
  assert.equal(await s.run([], { env, extra: { healthTimeoutMs: 400 } }), 0);
  assert.match(s.texts().err, /the server could not draw 3 cards: the server was not ready after/);
  assert.equal(await s.run(['--require'], { env, extra: { healthTimeoutMs: 400 } }), 1);
});

test('a server that the run starts draws the cards and is gone afterwards', async (t) => {
  const s = site(t);
  const binary = fakeBinary(t);
  assert.equal(await s.run([], { env: { SURFMONKEY: binary } }), 0);
  assert.equal(s.cards().length, 3);
  assert.match(s.texts().out, /3 drawn/);
});

test('--clean removes the cards and the list', async (t) => {
  const s = site(t);
  const server = await fakeServer(t);
  await s.run([], { env: { SURFMONKEY_URL: server.url } });
  put(s.root, 'og/logo.png', 'not a card');
  assert.equal(await s.run(['--clean']), 0);
  assert.deepEqual(s.cards(), ['logo.png']);
  assert.equal(existsSync(path.join(s.root, 'generated', 'og-cards.json')), false);
});

test('the arguments are checked', async (t) => {
  const s = site(t);
  assert.equal(await s.run(['--frobnicate']), 2);
  assert.match(s.texts().err, /unknown argument --frobnicate\nusage:/);
  assert.equal(await s.run(['--concurrency', 'many']), 2);
  assert.equal(await s.run(['--concurrency', '0']), 2);
  const bad = site(t);
  put(bad.root, 'pages/broken.md', '---\ndescription: Broken\n---\n');
  assert.equal(await bad.run([]), 2, 'a page without a title is not drawn around');
  assert.match(bad.texts().err, /broken\.md: the page has no title/);
});

test('the command is a program', () => {
  const run = (...args) => spawnSync(process.execPath, [script, ...args], { encoding: 'utf8', env: { PATH: process.env.PATH } });
  const listed = run('--list');
  assert.equal(listed.status, 0, listed.stderr);
  assert.match(listed.stdout, /^\/\tindex-[0-9a-f]{10}\.png\tHeadless Chromium, as an HTTP API\./m);
  assert.match(listed.stdout, /^og: \d+ cards$/m);
  const bad = run('--nope');
  assert.equal(bad.status, 2);
  assert.match(bad.stderr, /usage: node scripts\/og-images\.mjs/);
});

/* ---------------------------------------------------------------------------
 * A built site
 * ------------------------------------------------------------------------ */

const SITE = 'https://surfmonkey.example';

/** A page of a built site: the head that routeData.ts makes, with the tags that this check reads (`null` leaves a tag out). */
function built(dist, file, { og = null, twitter = og, mirrored = true } = {}) {
  const tags = [
    mirrored ? '<meta name="markdown-url" content="https://surfmonkey.example/x.md"/>' : '',
    og === null ? '' : `<meta property="og:image" content="${og}"/>`,
    twitter === null ? '' : `<meta name="twitter:image" content="${twitter}"/>`,
  ];
  put(dist, file, `<!doctype html><html><head>${tags.join('')}</head><body></body></html>`);
}

function cardFile(dist, name, size = [1200, 630]) {
  mkdirSync(path.join(dist, 'og'), { recursive: true });
  writeFileSync(path.join(dist, 'og', name), pngHeader(...size));
}

const list = { pages: { '/': { image: '/og/index-aaaaaaaaaa.png', title: 'Home' }, '/guides/x/': { image: '/og/guides-x-bbbbbbbbbb.png', title: 'X' }, '/es/': { image: '/og/es-cccccccccc.png', title: 'Inicio' } } };

function goodSite(t) {
  const dist = scratch(t);
  cardFile(dist, 'index-aaaaaaaaaa.png');
  cardFile(dist, 'guides-x-bbbbbbbbbb.png');
  cardFile(dist, 'es-cccccccccc.png');
  writeFileSync(path.join(dist, 'og.png'), pngHeader(1200, 630));
  built(dist, 'index.html', { og: `${SITE}/og/index-aaaaaaaaaa.png` });
  built(dist, 'guides/x/index.html', { og: `${SITE}/og/guides-x-bbbbbbbbbb.png` });
  built(dist, 'es/index.html', { og: `${SITE}/og/es-cccccccccc.png` });
  // A page that is not translated yet shows the card of the English page.
  built(dist, 'es/guides/x/index.html', { og: `${SITE}/og/guides-x-bbbbbbbbbb.png` });
  // A redirect is no page of the content.
  built(dist, 'errors/not_found/index.html', { mirrored: false });
  return dist;
}

test('a built site in which every page names its card passes', (t) => {
  const dist = goodSite(t);
  const result = og.checkSite(dist, { manifest: list, site: SITE, strict: true });
  assert.deepEqual(result.problems, []);
  assert.equal(result.pages, 4);
  assert.equal(result.cards, 4);
  assert.deepEqual(result.shared, []);
});

test('a page that shows the card of the site is allowed, except in a published build, which has one for each page but the 404', (t) => {
  const dist = goodSite(t);
  built(dist, 'guides/y/index.html', { og: `${SITE}/og.png` });
  built(dist, '404.html', { og: `${SITE}/og.png` });
  const loose = og.checkSite(dist, { manifest: list, site: SITE });
  assert.deepEqual(loose.problems, []);
  assert.deepEqual(loose.shared.sort(), ['/404.html', '/guides/y/']);
  const strict = og.checkSite(dist, { manifest: list, site: SITE, strict: true });
  assert.deepEqual(strict.problems, ['/guides/y/: no card of its own; it shows /og.png']);
  assert.equal(og.checkSite(dist, { manifest: undefined, site: SITE, strict: true }).problems[0], 'no card was drawn: the list of the cards is missing or empty');
});

test('a page whose card is wrong is named, with what is wrong', (t) => {
  const check = (mutate) => {
    const dist = goodSite(t);
    mutate(dist);
    return og.checkSite(dist, { manifest: list, site: SITE, strict: true }).problems;
  };
  const x = `${SITE}/og/guides-x-bbbbbbbbbb.png`;
  assert.deepEqual(check((d) => built(d, 'guides/x/index.html', { og: x, twitter: `${SITE}/og.png` })), [`/guides/x/: og:image and twitter:image are not the same card (${x}, ${SITE}/og.png)`]);
  assert.deepEqual(check((d) => built(d, 'guides/x/index.html', { og: null })), ['/guides/x/: no og:image']);
  assert.deepEqual(check((d) => built(d, 'guides/x/index.html', { og: x, twitter: null })), ['/guides/x/: no twitter:image']);
  assert.deepEqual(check((d) => built(d, 'guides/x/index.html', { og: `${SITE}/og/guides-x-dddddddddd.png` })), [
    `/guides/x/: its card is ${SITE}/og/guides-x-dddddddddd.png, and the list says ${x}`,
    '/guides/x/: its card /og/guides-x-dddddddddd.png is not in the site',
  ]);
  assert.deepEqual(check((d) => rmSync(path.join(d, 'og', 'es-cccccccccc.png'))), ['/es/: its card /og/es-cccccccccc.png is not in the site']);
  assert.deepEqual(check((d) => cardFile(d, 'es-cccccccccc.png', [600, 315])), ['/es/: its card /og/es-cccccccccc.png is 600 by 315, not 1200 by 630']);
  assert.deepEqual(check((d) => writeFileSync(path.join(d, 'og', 'es-cccccccccc.png'), '<html>')), ['/es/: its card /og/es-cccccccccc.png is not a PNG']);
  assert.deepEqual(check((d) => rmSync(path.join(d, 'es', 'guides'), { recursive: true })), [], 'a page that is not there has no card to be wrong');
});

test('a site that has no page is not a built site', (t) => {
  const dist = scratch(t);
  const { problems } = og.checkSite(dist, { manifest: list, site: SITE });
  assert.deepEqual(problems, [`no page in ${dist}: is it a built site?`]);
});

test('a site under a base path has its cards in the folder that is published, not under the base', (t) => {
  const dist = scratch(t);
  cardFile(dist, 'index-aaaaaaaaaa.png');
  built(dist, 'index.html', { og: 'https://me.github.io/surfmonkey/og/index-aaaaaaaaaa.png' });
  const result = og.checkSite(dist, { manifest: { pages: { '/': list.pages['/'] } }, site: 'https://me.github.io/surfmonkey', strict: true });
  assert.deepEqual(result.problems, []);
});

test('--check holds a built site to its cards, from the command', async (t) => {
  const s = site(t);
  const dist = goodSite(t);
  put(s.root, 'generated/og-cards.json', JSON.stringify(list));
  assert.equal(await s.run(['--check', dist, '--strict'], { env: { SITE_URL: SITE } }), 0);
  assert.equal(s.texts().out, 'og: 4 pages: 4 with a card of their own, 0 with /og.png\n');
  built(dist, 'guides/y/index.html', { og: `${SITE}/og.png` });
  assert.equal(await s.run(['--check', dist, '--strict'], { env: { SITE_URL: SITE } }), 1);
  assert.match(s.texts().err, /og: \/guides\/y\/: no card of its own/);
  assert.equal(await s.run(['--check', dist], { env: { SITE_URL: SITE } }), 0, 'without --strict a page that shows the card of the site is fine');
});

/* ---------------------------------------------------------------------------
 * The real thing, when there is a server for it
 * ------------------------------------------------------------------------ */

test('the real server draws the cards of a few pages (SURFMONKEY=a built server, and a Chrome)', { timeout: 300_000 }, async (t) => {
  if (!process.env.SURFMONKEY) return t.skip('set SURFMONKEY to a built server to draw real cards');
  const s = site(t);
  put(s.root, 'pages/concepts/decisions/0004.md', '---\ntitle: "0004. Run jobs in the server, with SQLite behind them and Redis only for clusters"\ndescription: "The job queue lives in the memory of the server process and is written through to an embedded SQLite database; a Redis queue is an option for a cluster of servers that share one."\n---\n');
  put(s.root, 'pages/es/getting-started/introduction.md', '---\ntitle: Introducción — ¿qué es?\ndescription: "Qué es Surfmonkey, qué problemas resuelve y cómo encajan sus piezas, con <etiquetas> & \\"comillas\\"."\n---\n');
  const env = { SURFMONKEY: process.env.SURFMONKEY, HOME: process.env.HOME ?? tmpdir() };
  if (process.env.SURFMONKEY_BROWSER_PATH) env.SURFMONKEY_BROWSER_PATH = process.env.SURFMONKEY_BROWSER_PATH;
  const code = await s.run([], { env, drawOptions: {}, extra: { fonts: og.loadFonts(), words: og.loadWords() } });
  assert.equal(code, 0, s.texts().err);
  assert.equal(s.cards().length, 5);
  for (const name of s.cards()) {
    const bytes = readFileSync(path.join(s.root, 'og', name));
    assert.deepEqual(og.pngSize(bytes), { width: 1200, height: 630 }, name);
    assert.ok(bytes.length > 5_000 && bytes.length < 200_000, `${name} is ${bytes.length} bytes`);
  }
});
