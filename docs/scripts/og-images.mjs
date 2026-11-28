/**
 * Social cards: the image that a link to a page of the documentation shows where it is shared.
 *
 *   node scripts/og-images.mjs [--list] [--clean] [--require] [--concurrency N]
 *   node scripts/og-images.mjs --check [DIST] [--strict]
 *
 * Every page has a card of its own, 1200 by 630: the section it is in, its title and its description, and its address.
 * The cards are drawn by Surfmonkey itself, from the HTML of scripts/og-card.html (POST /api/v1/screenshot with `html`,
 * `templateData` and `fonts`, so that every word is escaped and the typefaces of the site are the ones in the picture),
 * and are made smaller with sharp, which the site already needs for its icons (a card has a few hundred colours; 128 are
 * enough and the card is a quarter of the size). They go to public/og/, and src/generated/og-cards.json says which card is
 * the one of which page: the route middleware (src/routeData.ts) reads it and puts the card in the head of the page. Both
 * are made files, which git ignores.
 *
 * The name of a card holds a digest of everything that is in it (its words, the template, the typefaces), so a card is
 * drawn once and kept for as long as nothing in it changes, and a page whose words change gets a new address for its
 * card, which is what makes the platforms that keep a card for a long time fetch it again. A run draws the cards that
 * are missing, and removes the ones that no page has any more.
 *
 * A page that is not translated yet is shown under /es/ with the English text, and shows the card of the English page.
 *
 * Drawing needs a Surfmonkey server and a Chromium for it:
 *
 *   SURFMONKEY=/path/to/surfmonkey   a server to start for the run (go build -o … ./cmd/surfmonkey), which is stopped
 *                                     at the end; it finds the Chrome of the machine, or SURFMONKEY_BROWSER_PATH says
 *   SURFMONKEY_URL=http://…           a server that is running already (SURFMONKEY_API_KEY if it needs a key)
 *
 * Without either, a build goes on with the cards it has and says so, and the pages that have no card show /og.png.
 * --require (or DOCS_OG_REQUIRE=1) is for the build that is published: a card that cannot be drawn fails the run.
 *
 * --check holds a built site to what the cards promise: every page names a card that is in the site, a PNG of the right
 * size, the same one for Open Graph and Twitter and the one that the list gives the page; with --strict, a page that has
 * no card of its own (only the 404 page may) fails too.
 *
 * Exit status: 0 when there is nothing to fail, 1 when there is, 2 when the run could not be made.
 */
import { spawn } from 'node:child_process';
import { createHash } from 'node:crypto';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, renameSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { TRANSLATIONS, localeOf, pagePath, stripLocale } from '../src/i18n.mjs';
import { OG, ogCard } from '../src/og.mjs';
import { frontBlock, splitFrontMatter } from './i18n.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const docs = path.resolve(here, '..');
export const PAGES_DIR = path.join(docs, 'src', 'content', 'docs');
export const WORDS_DIR = path.join(docs, 'src', 'content', 'i18n');
export const OUT_DIR = path.join(docs, 'public', 'og');
export const MANIFEST_FILE = path.join(docs, 'src', 'generated', 'og-cards.json');
export const DIST_DIR = path.join(docs, 'dist');
export const TEMPLATE_FILE = path.join(here, 'og-card.html');

/** The typefaces of the site, as its theme names them: the family a card asks for and the file that has it. */
export const FONT_FILES = Object.freeze([
  { family: 'Inter', pkg: '@fontsource-variable/inter', file: 'inter-latin-wght-normal.woff2' },
  { family: 'Geist Mono', pkg: '@fontsource-variable/geist-mono', file: 'geist-mono-latin-wght-normal.woff2' },
]);

/** How a card is made smaller; part of the digest, so that a change of it draws the cards again. */
export const ENCODING = 'palette-128-q90-d1';

/** The server that a run starts: it draws a page of HTML that it is given and reaches nothing, so Chrome needs no sandbox. */
const SERVER_CONFIG = `# The server that scripts/og-images.mjs starts to draw the social cards.
server:
  host: 127.0.0.1
browser:
  noSandbox: true # the runners do not let Chrome make its own sandbox, and a card is HTML that this script wrote
  proxy: direct:// # no proxy of this machine is wanted for a page that reaches nothing
`;

const sha256 = (data) => createHash('sha256').update(data).digest('hex');

/** Whether a variable of the environment is on: set, and not `0`, `false`, `no` or empty. */
const switchedOn = (value) => value !== undefined && !['', '0', 'false', 'no'].includes(String(value).trim().toLowerCase());

/* ---------------------------------------------------------------------------
 * The pages
 * ------------------------------------------------------------------------ */

/**
 * The text of a YAML scalar that is written on one line: plain, in single quotes or in double quotes. A scalar that
 * goes on over several lines (`>`, `|`) is refused, because a card made of half a title is worse than a build that stops.
 */
export function yamlText(raw, where = 'the front matter') {
  const text = raw.trim();
  let value;
  if (text === '' || /^[>|]/.test(text)) throw new Error(`${where}: a value over several lines; write it on one line`);
  if (text.startsWith('"')) {
    const match = /^"((?:[^"\\]|\\.)*)"\s*(?:#.*)?$/.exec(text);
    if (!match) throw new Error(`${where}: the quotes of ${text.slice(0, 40)} do not close`);
    try {
      value = JSON.parse(`"${match[1]}"`);
    } catch {
      value = match[1];
    }
  } else if (text.startsWith("'")) {
    const match = /^'((?:[^']|'')*)'\s*(?:#.*)?$/.exec(text);
    if (!match) throw new Error(`${where}: the quotes of ${text.slice(0, 40)} do not close`);
    value = match[1].replace(/''/g, "'");
  } else {
    value = text.replace(/\s+#.*$/, '');
  }
  return value.replace(/\s+/g, ' ').trim();
}

/** The text of a top-level `key: value` of the front matter, or undefined when there is no such key. */
function topField(front, key, where) {
  const match = new RegExp(`^${key}:[ \\t]*(.*)$`, 'm').exec(front);
  return match ? yamlText(match[1], `${where}: ${key}`) : undefined;
}

/** The title and the tagline of the hero of a landing page, which is what its card says; undefined for any other page. */
function heroOf(front, where) {
  const block = frontBlock(front, 'hero');
  if (!block) return undefined;
  const field = (key) => {
    const match = new RegExp(`^ {2}${key}:[ \\t]*(.*)$`, 'm').exec(block);
    return match ? yamlText(match[1], `${where}: hero ${key}`) : undefined;
  };
  const title = field('title');
  const tagline = field('tagline');
  return title && tagline ? { title, tagline } : undefined;
}

function* walk(dir) {
  for (const entry of readdirSync(dir, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name))) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) yield* walk(full);
    else yield full;
  }
}

/**
 * The pages of the site that have a card: every Markdown or MDX page of the content folder that is not a draft, as
 * Starlight finds them (a name that starts with an underscore is not a page). A page has its `file`, its `route` (what
 * Starlight calls its id: `guides/x`, or its `slug` when it has one, and `` for the home page), its `path` (`/guides/x/`,
 * which is its address), the `locale` it is in (`en`, `es`), the `title` and the `description` that it says, or what its
 * hero says on a landing page. A page with no description has none, and its card says what the site says.
 */
export function readPages(dir = PAGES_DIR) {
  const pages = [];
  for (const file of walk(dir)) {
    const name = path.relative(dir, file).split(path.sep).join('/');
    if (!/\.mdx?$/.test(name) || name.split('/').some((part) => part.startsWith('_'))) continue;
    const { front } = splitFrontMatter(readFileSync(file, 'utf8'));
    if (topField(front, 'draft', name) === 'true') continue;
    const hero = heroOf(front, name);
    const title = hero?.title ?? topField(front, 'title', name);
    const description = hero?.tagline ?? topField(front, 'description', name) ?? '';
    if (!title) throw new Error(`${name}: the page has no title`);
    const slug = topField(front, 'slug', name);
    const route = (slug ?? name.replace(/\.mdx?$/, '')).replace(/^\/+|\/+$/g, '').replace(/(^|\/)index$/, '');
    pages.push({ file: name, route, path: pagePath(route), locale: localeOf(route) ?? 'en', title, description });
  }
  return pages.sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0));
}

/* ---------------------------------------------------------------------------
 * The cards
 * ------------------------------------------------------------------------ */

/** The words of the site in each language (src/content/i18n/<code>.json), which the section of a card is one of. */
export function loadWords(dir = WORDS_DIR) {
  const words = {};
  for (const code of ['en', ...Object.keys(TRANSLATIONS)]) words[code] = JSON.parse(readFileSync(path.join(dir, `${code}.json`), 'utf8'));
  return words;
}

/** The typefaces of the cards, with their digests (the files are in the packages that the site's theme loads them from). */
export function loadFonts() {
  const require = createRequire(import.meta.url);
  return FONT_FILES.map(({ family, pkg, file }) => {
    const bytes = readFileSync(path.join(path.dirname(require.resolve(`${pkg}/package.json`)), 'files', file));
    return { family, base64: bytes.toString('base64'), digest: sha256(bytes) };
  });
}

/** Where the site is: the host and the base path that its cards show, from the same variables as astro.config.mjs. */
export function siteOf(env = process.env) {
  const site = (env.SITE_URL || 'https://surfmonkey.newfoundcodes.com').replace(/\/+$/, '');
  const base = (env.SITE_BASE ?? '/').replace(/\/+$/, '');
  return { site, base, host: new URL(site).host, url: `${site}${base}` };
}

/** What a card says, as the words of its template: `lang`, `section`, `title`, `description` and `url`. */
export function cardData(page, { words, host, base }) {
  const locale = Object.hasOwn(words, page.locale) ? page.locale : 'en';
  const w = words[locale];
  const english = stripLocale(page.route);
  const first = english.split('/')[0];
  const section = english === '' ? w['sm.nav.documentation'] : (w[`sm.section.${first}`] ?? w['sm.section.default']);
  return {
    lang: locale === 'en' ? 'en' : TRANSLATIONS[locale].lang,
    section,
    title: page.title,
    description: page.description || w['sm.site.description'],
    url: page.path === '/' ? `${host}${base}` : `${host}${base}${page.path}`,
  };
}

/** The name of a card without its digest: `/guides/x/` → `guides-x`, `/` → `index`. */
export function slugOf(pagePathname) {
  return pagePathname.replace(/[^a-z0-9]+/gi, '-').replace(/^-+|-+$/g, '').toLowerCase() || 'index';
}

/**
 * The card of every page that is to have one: `{ path, file, data }`, in the order of the paths. The page and the
 * words are what a card says; the template and the typefaces and the way it is made smaller are the rest of what it is,
 * and all of it is in the digest at the end of the name.
 */
export function planCards(pages, { template, fonts, words, host, base }) {
  const cards = pages.map((page) => {
    const data = cardData(page, { words, host, base });
    const digest = sha256(JSON.stringify([template, fonts.map((f) => f.digest), ENCODING, data])).slice(0, 10);
    return { path: page.path, file: `${slugOf(page.path)}-${digest}.png`, data };
  });
  const seen = new Set();
  for (const card of cards) {
    if (seen.has(card.file)) throw new Error(`two pages have the card ${card.file}: ${card.path}`);
    seen.add(card.file);
  }
  return cards.sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0));
}

/** The request that draws a card: Surfmonkey's screenshot of the template, as big as a card, with the words and the typefaces. */
export function renderRequest(card, { template, fonts }) {
  return {
    html: template,
    templateData: card.data,
    fonts: fonts.map((f) => ({ family: f.family, contentBase64: f.base64, format: 'woff2', weight: '100 900', style: 'normal', display: 'block' })),
    viewport: { width: OG.width, height: OG.height },
    format: 'png',
  };
}

/** The size of a PNG, from its header; undefined when it is not one. */
export function pngSize(bytes) {
  const signature = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a];
  if (bytes.length < 24 || signature.some((b, i) => bytes[i] !== b) || bytes.toString('latin1', 12, 16) !== 'IHDR') return undefined;
  return { width: bytes.readUInt32BE(16), height: bytes.readUInt32BE(20) };
}

/** A card with fewer colours, which is a quarter of the size and looks the same; the card as it is when sharp is not there. */
export async function palette(png) {
  let sharp;
  try {
    sharp = (await import('sharp')).default;
  } catch {
    return png;
  }
  const smaller = await sharp(png).png({ palette: true, colours: 128, quality: 90, effort: 10, dither: 1 }).toBuffer();
  return smaller.length < png.length ? smaller : png;
}

/** What went wrong with a request to the server, in a line: the problem document it answered with, or the start of its body. */
async function describeFailure(response) {
  const body = await response.text().catch(() => '');
  try {
    const problem = JSON.parse(body);
    return `${response.status} ${[problem.code, problem.detail ?? problem.title].filter(Boolean).join(': ')}`;
  } catch {
    return `${response.status} ${body.slice(0, 200).trim()}`.trim();
  }
}

/**
 * Draws the cards with the server at `url`, a few at a time, and writes each to `outDir` as soon as it is whole (to a
 * name that no page uses, then renamed, so that a run that stops leaves no half of a card). A card that fails is tried
 * once more. Returns `{ drawn, failed }`; `failed` has the card and what went wrong.
 */
export async function drawCards(cards, { url, apiKey, template, fonts, outDir = OUT_DIR, concurrency = 4, fetchImpl = fetch, optimize = palette, timeoutMs = 90_000 }) {
  mkdirSync(outDir, { recursive: true });
  const drawn = [];
  const failed = [];
  const headers = { 'Content-Type': 'application/json', ...(apiKey ? { 'X-API-Key': apiKey } : {}) };

  async function drawOne(card) {
    const response = await fetchImpl(`${url}/api/v1/screenshot`, {
      method: 'POST',
      headers,
      body: JSON.stringify(renderRequest(card, { template, fonts })),
      signal: AbortSignal.timeout(timeoutMs),
    });
    if (!response.ok) throw new Error(await describeFailure(response));
    const png = Buffer.from(await response.arrayBuffer());
    const size = pngSize(png);
    if (!size) throw new Error(`the server did not answer with a PNG (${response.headers.get('content-type') ?? 'no content type'})`);
    if (size.width !== OG.width || size.height !== OG.height) throw new Error(`the card is ${size.width} by ${size.height}, not ${OG.width} by ${OG.height}`);
    const smaller = await optimize(png);
    const temporary = path.join(outDir, `.${card.file}.${process.pid}.tmp`);
    writeFileSync(temporary, smaller);
    renameSync(temporary, path.join(outDir, card.file));
  }

  const queue = [...cards];
  async function worker() {
    for (let card = queue.shift(); card; card = queue.shift()) {
      let error;
      for (let attempt = 0; attempt < 2; attempt += 1) {
        try {
          await drawOne(card);
          error = undefined;
          break;
        } catch (e) {
          error = e;
        }
      }
      if (error) failed.push({ card, error: error.message });
      else drawn.push(card);
    }
  }
  await Promise.all(Array.from({ length: Math.max(1, Math.min(concurrency, cards.length)) }, worker));
  return { drawn, failed };
}

/* ---------------------------------------------------------------------------
 * The server
 * ------------------------------------------------------------------------ */

function freePort() {
  return new Promise((resolve, reject) => {
    const probe = createServer();
    probe.once('error', reject);
    probe.listen(0, '127.0.0.1', () => {
      const { port } = probe.address();
      probe.close(() => resolve(port));
    });
  });
}

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

/** Waits until the server at `url` says it is healthy; `alive` says whether it is still worth waiting. */
export async function waitHealthy(url, { timeoutMs = 90_000, alive = () => true, fetchImpl = fetch } = {}) {
  const deadline = Date.now() + timeoutMs;
  let last = 'it did not answer';
  while (Date.now() < deadline) {
    if (!alive()) throw new Error('the server stopped before it was ready');
    try {
      const response = await fetchImpl(`${url}/health`, { signal: AbortSignal.timeout(2000) });
      if (response.ok) return;
      last = `/health answered ${response.status}`;
    } catch (e) {
      last = e.message;
    }
    await sleep(250);
  }
  throw new Error(`the server was not ready after ${Math.round(timeoutMs / 1000)} s: ${last}`);
}

/**
 * Starts the server `binary` on a free port of this machine, with a folder of its own for everything that it keeps (it
 * must not read the keys or the settings of whoever runs this), and without the proxy of the machine. Returns its `url`
 * and `stop`, which ends it and removes its folder.
 */
export async function startServer(binary, { env = process.env, timeoutMs = 90_000 } = {}) {
  const work = mkdtempSync(path.join(tmpdir(), 'surfmonkey-og-'));
  const port = await freePort();
  const config = path.join(work, 'server.yaml');
  writeFileSync(config, SERVER_CONFIG);
  const childEnv = { ...env };
  for (const name of ['HTTP_PROXY', 'HTTPS_PROXY', 'ALL_PROXY', 'http_proxy', 'https_proxy', 'all_proxy']) delete childEnv[name];
  Object.assign(childEnv, {
    SURFMONKEY_SERVER_PORT: String(port),
    SURFMONKEY_LOGGING_LEVEL: 'warn',
    SURFMONKEY_DATA_DIR: path.join(work, 'data'),
    XDG_STATE_HOME: path.join(work, 'state'),
    XDG_CONFIG_HOME: path.join(work, 'config'),
    XDG_DATA_HOME: path.join(work, 'share'),
  });
  const child = spawn(binary, ['serve', '--config', config], { env: childEnv, stdio: ['ignore', 'pipe', 'pipe'] });
  let said = '';
  const listen = (chunk) => {
    said = (said + chunk).slice(-4000);
  };
  child.stdout.on('data', listen);
  child.stderr.on('data', listen);
  let exited = false;
  const gone = new Promise((resolve) => child.once('close', () => resolve((exited = true))));
  child.once('error', (e) => {
    said += `\n${e.message}`;
    exited = true;
  });

  const stop = async () => {
    if (!exited) {
      child.kill('SIGTERM');
      const killer = setTimeout(() => child.kill('SIGKILL'), 5000);
      await gone;
      clearTimeout(killer);
    }
    rmSync(work, { recursive: true, force: true });
  };
  const url = `http://127.0.0.1:${port}`;
  try {
    await waitHealthy(url, { timeoutMs, alive: () => !exited });
  } catch (e) {
    await stop();
    throw new Error(`${e.message}${said.trim() ? `\n${said.trim()}` : ''}`);
  }
  return { url, stop };
}

/** Runs `fn` with a server: the one at SURFMONKEY_URL, or one that it starts from SURFMONKEY. Without either: `undefined`. */
export async function withServer(env, fn, { healthTimeoutMs = 30_000 } = {}) {
  if (env.SURFMONKEY_URL) {
    const url = env.SURFMONKEY_URL.replace(/\/+$/, '');
    await waitHealthy(url, { timeoutMs: healthTimeoutMs });
    return fn({ url, apiKey: env.SURFMONKEY_API_KEY });
  }
  if (env.SURFMONKEY) {
    const server = await startServer(env.SURFMONKEY, { env });
    try {
      return await fn({ url: server.url });
    } finally {
      await server.stop();
    }
  }
  return undefined;
}

/* ---------------------------------------------------------------------------
 * The files
 * ------------------------------------------------------------------------ */

const CARD_FILE = /^[a-z0-9-]+-[0-9a-f]{10}\.png$/;
const LEFTOVER = /^\.[a-z0-9-]+-[0-9a-f]{10}\.png\.\d+\.tmp$/;

/** Removes the cards that no page has any more, and what a run that was stopped left; nothing else in the folder. Returns what it removed. */
export function prune(outDir, keep) {
  if (!existsSync(outDir)) return [];
  const removed = [];
  for (const name of readdirSync(outDir)) {
    if ((CARD_FILE.test(name) && !keep.has(name)) || LEFTOVER.test(name)) {
      rmSync(path.join(outDir, name), { force: true });
      removed.push(name);
    }
  }
  return removed;
}

/** The list of the cards (src/generated/og-cards.json): for each page that has one, the address of its card and the title in it. */
export function manifestOf(cards) {
  const pages = {};
  for (const card of cards) pages[card.path] = { image: `${OG.dir}/${card.file}`, title: card.data.title };
  return `${JSON.stringify({ generatedBy: 'scripts/og-images.mjs', width: OG.width, height: OG.height, pages }, null, 2)}\n`;
}

function writeIfChanged(file, text) {
  if (existsSync(file) && readFileSync(file, 'utf8') === text) return;
  mkdirSync(path.dirname(file), { recursive: true });
  writeFileSync(file, text);
}

/* ---------------------------------------------------------------------------
 * A built site
 * ------------------------------------------------------------------------ */

/** The content of the first `<meta>` of a page that has `attribute="name"`; undefined when there is none. */
export function metaContent(html, attribute, name) {
  for (const tag of html.match(/<meta\s[^>]*>/g) ?? []) {
    if (new RegExp(`\\s${attribute}="${name}"`).test(tag)) return /\scontent="([^"]*)"/.exec(tag)?.[1];
  }
  return undefined;
}

/**
 * Holds a built site to its cards. Every page that the Markdown mirror knows (the pages of the content; not a redirect)
 * has to name the same card for Open Graph and for Twitter, a PNG of the right size that is in the site, and the one
 * that the list gives it (a page that has no card of its own has the one of its English page). A page that the list does
 * not have must show /og.png; with `strict`, only the 404 page may, and a site with no list fails.
 */
export function checkSite(dist, { manifest, site, strict = false } = {}) {
  const problems = [];
  const stats = { pages: 0, cards: 0, shared: [] };
  const cards = manifest?.pages ?? {};
  if (strict && !Object.keys(cards).length) problems.push('no card was drawn: the list of the cards is missing or empty');
  const origin = site.replace(/\/+$/, '');
  // The base path of the site is part of an address and not of the folder that is published.
  const base = new URL(origin).pathname.replace(/\/+$/, '');

  const htmlFiles = [];
  for (const file of walk(dist)) if (file.endsWith('.html')) htmlFiles.push(file);
  for (const file of htmlFiles) {
    const html = readFileSync(file, 'utf8');
    if (metaContent(html, 'name', 'markdown-url') === undefined) continue;
    const relative = path.relative(dist, file).split(path.sep).join('/');
    const pathname = relative === 'index.html' ? '/' : relative.endsWith('/index.html') ? `/${relative.slice(0, -'index.html'.length)}` : `/${relative}`;
    stats.pages += 1;
    const og = metaContent(html, 'property', 'og:image');
    const twitter = metaContent(html, 'name', 'twitter:image');
    if (!og || !twitter) {
      problems.push(`${pathname}: no ${!og ? 'og:image' : 'twitter:image'}`);
      continue;
    }
    if (og !== twitter) problems.push(`${pathname}: og:image and twitter:image are not the same card (${og}, ${twitter})`);
    const expected = ogCard(cards, pathname) ?? ogCard(cards, stripLocale(pathname));
    const wanted = `${origin}${expected ? expected.image : OG.fallback}`;
    if (og !== wanted) problems.push(`${pathname}: its card is ${og}, and the list says ${wanted}`);
    if (!expected) {
      stats.shared.push(pathname);
      if (strict && pathname !== '/404.html') problems.push(`${pathname}: no card of its own; it shows ${OG.fallback}`);
    } else {
      stats.cards += 1;
    }
    let target = new URL(og).pathname;
    if (base && target.startsWith(`${base}/`)) target = target.slice(base.length);
    const image = path.join(dist, target);
    if (!existsSync(image) || !statSync(image).isFile()) {
      problems.push(`${pathname}: its card ${target} is not in the site`);
      continue;
    }
    const size = pngSize(readFileSync(image));
    if (!size) problems.push(`${pathname}: its card ${target} is not a PNG`);
    else if (size.width !== OG.width || size.height !== OG.height) problems.push(`${pathname}: its card ${target} is ${size.width} by ${size.height}, not ${OG.width} by ${OG.height}`);
  }
  if (!stats.pages) problems.push(`no page in ${dist}: is it a built site?`);
  return { problems: [...new Set(problems)], ...stats };
}

/* ---------------------------------------------------------------------------
 * The command
 * ------------------------------------------------------------------------ */

const USAGE = `usage: node scripts/og-images.mjs [--list] [--clean] [--require] [--concurrency N]
       node scripts/og-images.mjs --check [DIST] [--strict]
`;

function parseArgs(argv) {
  const args = { concurrency: 4, check: false };
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '--list' || arg === '--clean' || arg === '--require' || arg === '--strict') args[arg.slice(2)] = true;
    else if (arg === '--check') {
      args.check = true;
      if (argv[i + 1] && !argv[i + 1].startsWith('--')) args.dist = argv[(i += 1)];
    } else if (arg === '--concurrency') {
      args.concurrency = Number.parseInt(argv[(i += 1)] ?? '', 10);
      if (!(args.concurrency >= 1)) throw new Error('--concurrency needs a number of 1 or more');
    } else throw new Error(`unknown argument ${arg}`);
  }
  return args;
}

/**
 * Runs the command. `io` is `{ out, err }`; `where` replaces the folders and files that it works on (the tests do), and
 * `draw` replaces how the missing cards are drawn.
 */
export async function main(argv, { io, env = process.env, where = {} } = {}) {
  const out = io?.out ?? ((text) => process.stdout.write(text));
  const err = io?.err ?? ((text) => process.stderr.write(text));
  const pagesDir = where.pagesDir ?? PAGES_DIR;
  const outDir = where.outDir ?? OUT_DIR;
  const manifestFile = where.manifestFile ?? MANIFEST_FILE;
  let args;
  try {
    args = parseArgs(argv);
  } catch (e) {
    err(`${e.message}\n${USAGE}`);
    return 2;
  }
  const { site, base, host, url: siteUrl } = siteOf(env);

  try {
    if (args.check) {
      const dist = path.resolve(args.dist ?? where.distDir ?? DIST_DIR);
      const manifest = existsSync(manifestFile) ? JSON.parse(readFileSync(manifestFile, 'utf8')) : undefined;
      const result = checkSite(dist, { manifest, site: siteUrl, strict: Boolean(args.strict) });
      for (const problem of result.problems) err(`og: ${problem}\n`);
      out(`og: ${result.pages} pages: ${result.cards} with a card of their own, ${result.shared.length} with ${OG.fallback}\n`);
      return result.problems.length ? 1 : 0;
    }

    if (args.clean) {
      const removed = prune(outDir, new Set());
      rmSync(manifestFile, { force: true });
      out(`og: removed ${removed.length} cards and the list\n`);
      return 0;
    }

    const template = readFileSync(where.templateFile ?? TEMPLATE_FILE, 'utf8');
    const fonts = where.fonts ?? loadFonts();
    const plan = planCards(readPages(pagesDir), { template, fonts, words: where.words ?? loadWords(), host, base });
    if (args.list) {
      for (const card of plan) out(`${card.path}\t${card.file}\t${card.data.title}\n`);
      out(`og: ${plan.length} cards\n`);
      return 0;
    }

    const missing = plan.filter((card) => !existsSync(path.join(outDir, card.file)));
    const require = Boolean(args.require || switchedOn(env.DOCS_OG_REQUIRE));
    let drawn = 0;
    let failed = [];
    let note = '';
    if (missing.length) {
      const draw = (server) => drawCards(missing, { ...server, template, fonts, outDir, concurrency: args.concurrency, ...where.drawOptions });
      const result = await withServer(env, draw, { healthTimeoutMs: where.healthTimeoutMs }).catch((e) => ({ error: e.message }));
      if (result === undefined) {
        note = `${missing.length} of ${plan.length} cards are missing, and no server draws them: set SURFMONKEY to a built server (go build -o surfmonkey ./cmd/surfmonkey) or SURFMONKEY_URL to a running one`;
      } else if (result.error) {
        note = `the server could not draw ${missing.length} cards: ${result.error}`;
      } else {
        drawn = result.drawn.length;
        failed = result.failed;
      }
    }

    if (drawn && !where.drawOptions?.optimize && !(await import('sharp').then(() => true, () => false))) {
      err('og: sharp is not installed, so the cards are as big as the browser made them (a quarter of that when it is)\n');
    }

    const keep = new Set(plan.map((card) => card.file));
    const removed = prune(outDir, keep);
    const have = plan.filter((card) => existsSync(path.join(outDir, card.file)));
    writeIfChanged(manifestFile, manifestOf(have));

    const state = `${have.length} of ${plan.length} cards: ${drawn} drawn, ${have.length - drawn} kept${removed.length ? `, ${removed.length} removed` : ''}`;
    for (const { card, error } of failed.slice(0, 10)) err(`og: ${card.path}: ${error}\n`);
    if (failed.length > 10) err(`og: and ${failed.length - 10} more\n`);
    if (note || failed.length) {
      err(`og: ${note || `${failed.length} cards could not be drawn`}${have.length < plan.length ? `; the pages without a card show ${OG.fallback}` : ''}\n`);
      out(`og: ${state}\n`);
      return require ? 1 : 0;
    }
    out(`og: ${state}\n`);
    return 0;
  } catch (e) {
    err(`og: ${e.message}\n`);
    return 2;
  }
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  process.exitCode = await main(process.argv.slice(2));
}
