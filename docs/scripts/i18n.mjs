/**
 * Keeps the translations of the documentation true to the pages they translate.
 *
 *   node scripts/i18n.mjs [--check] [--markdown] [--json] [--sync <page>... | --sync --all] [--strict]
 *
 * A translation is a page of src/content/docs/<code>/ with the name of the English page it translates. What a
 * translator changes is the prose; what must stay the same is what a reader runs or follows, so this holds each
 * translation to the page it translates:
 *
 *   - the code blocks are the same, in the same order and in the same languages (the comments of a block may be
 *     translated, and so may the title of its frame), which is also why scripts/verify-examples.mjs runs only the
 *     English pages: running them runs the translations;
 *   - there are as many headings of each level, so a section is not dropped;
 *   - the sidebar order and the template are the same, so the page stands where the English one does;
 *   - a link to a page of the site stays in the language (`/es/guides/x/`, not `/guides/x/`), and a page that is not
 *     translated yet is there all the same, in English, under the language (see src/i18n.mjs);
 *   - it has a title and a description, and a translation has an English page to translate.
 *
 * What a person must decide is told as a warning, not a failure, so that a change to an English page does not stop
 * on a language its author may not read: a translation records in `sourceDigest` the digest of the English page it
 * was made from, and a page whose English source has changed since is *stale*. `--sync` writes the digest after
 * someone has brought the translation up to date; `--strict` makes the warnings failures.
 *
 * The words of the components (src/content/i18n/<code>.json) are held to the same keys as English, the same
 * placeholders and the same markup, and every key must be used by a component.
 *
 * Exit status: 0 when there is nothing to fail, 1 when there is, 2 when the run could not be made.
 */
import { createHash } from 'node:crypto';
import { existsSync, readFileSync, readdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { ENGLISH, TRANSLATIONS, localeCodes, stripLocale } from '../src/i18n.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
export const docsDir = path.resolve(here, '..', 'src', 'content', 'docs');
export const stringsDir = path.resolve(here, '..', 'src', 'content', 'i18n');
export const sourceDir = path.resolve(here, '..', 'src');

const lf = (text) => text.replace(/\r\n?/g, '\n');

/** Splits a page into its front matter (the text between the `---` lines) and what follows. */
export function splitFrontMatter(source) {
  const text = lf(source);
  const match = /^---\n([\s\S]*?)\n---\n?/.exec(text);
  return match ? { front: match[1], body: text.slice(match[0].length) } : { front: '', body: text };
}

/** The value of a top-level `key: value` of the front matter, without quotes; undefined when there is none. */
export function frontField(front, key) {
  const match = new RegExp(`^${key}:[ \\t]*(.*)$`, 'm').exec(front);
  if (!match) return undefined;
  const value = match[1].trim();
  return value.replace(/^(["'])([\s\S]*)\1$/, '$2');
}

/** The lines that belong to a top-level key of the front matter (`sidebar:` and what is indented under it), as written. */
export function frontBlock(front, key) {
  const lines = front.split('\n');
  const start = lines.findIndex((line) => line === `${key}:` || line.startsWith(`${key}: `));
  if (start < 0) return undefined;
  let end = start + 1;
  while (end < lines.length && /^[ \t]+\S|^[ \t]*-/.test(lines[end])) end += 1;
  return lines.slice(start, end).join('\n');
}

/** The fenced code blocks of a page, with the language, the text after it and the code. */
export function codeBlocks(body) {
  const blocks = [];
  let open;
  for (const line of lf(body).split('\n')) {
    if (!open) {
      const start = /^\s*(`{3,}|~{3,})\s*([^\s`]*)\s*(.*)$/.exec(line);
      if (start) open = { fence: start[1], lang: start[2], meta: start[3], lines: [] };
      continue;
    }
    const close = /^\s*(`{3,}|~{3,})\s*$/.exec(line);
    if (close && close[1][0] === open.fence[0] && close[1].length >= open.fence.length) {
      blocks.push({ lang: open.lang, meta: open.meta, code: open.lines.join('\n') });
      open = undefined;
    } else {
      open.lines.push(line);
    }
  }
  return blocks;
}

/** The text of a page outside its code blocks. */
export function proseOf(body) {
  const out = [];
  let fence;
  for (const line of lf(body).split('\n')) {
    const mark = /^\s*(`{3,}|~{3,})/.exec(line);
    if (fence) {
      if (mark && mark[1][0] === fence[0] && mark[1].length >= fence.length && /^\s*(`{3,}|~{3,})\s*$/.test(line)) fence = undefined;
    } else if (mark) {
      fence = mark[1];
    } else {
      out.push(line);
    }
  }
  return out.join('\n');
}

/** The headings of a page as `{ level, text }`. */
export function headings(body) {
  return proseOf(body)
    .split('\n')
    .map((line) => /^(#{1,6})\s+(.+?)\s*#*\s*$/.exec(line))
    .filter(Boolean)
    .map((m) => ({ level: m[1].length, text: m[2] }));
}

const HASH = new Set(['sh', 'bash', 'shell', 'zsh', 'console', 'yaml', 'yml', 'toml', 'python', 'py', 'ruby', 'rb', 'dockerfile', 'powershell', 'ps1', 'env', 'properties', 'conf']);
const SLASH = new Set(['js', 'javascript', 'mjs', 'ts', 'typescript', 'go', 'java', 'c', 'cpp', 'rust', 'rs', 'php', 'jsonc', 'json5', 'kotlin', 'swift', 'csharp', 'cs']);
/** Blocks that are drawings, not code: a translator may relabel them, so only their number and language are held. */
const FREE = new Set(['mermaid']);

/**
 * The code of a block without what a translator may change: the comments. A line that is only a comment goes, and
 * so does a comment at the end of a line (a `#` or `//` after a space), and so do the blank lines it leaves.
 */
export function withoutComments(lang, code) {
  const kind = HASH.has(lang) ? 'hash' : SLASH.has(lang) ? 'slash' : undefined;
  const lines = lf(code).split('\n');
  if (!kind) return lines.map((l) => l.trimEnd()).join('\n').trim();
  const marker = kind === 'hash' ? '#' : '//';
  return lines
    .filter((l, i) => !(l.trim().startsWith(marker) && !(kind === 'hash' && i === 0 && l.startsWith('#!'))))
    .map((l) => {
      const at = l.search(kind === 'hash' ? /\s#(\s|$)/ : /\s\/\/(\s|$)/);
      return (at >= 0 ? l.slice(0, at) : l).trimEnd();
    })
    .filter((l) => l.trim() !== '')
    .join('\n');
}

/** The links of a page that start at the root of the site: `](/guides/x/)`, and `link: /x/` of the front matter. */
export function siteLinks(front, body) {
  const links = [];
  for (const m of lf(body).matchAll(/\]\((\/[^)\s]*)/g)) links.push(m[1]);
  for (const m of front.matchAll(/^\s*(?:-\s+)?link:\s*(\/\S*)/gm)) links.push(m[1]);
  return links.filter((href) => !href.startsWith('//'));
}

/** Whether a root-relative link is to a page (not to a file such as /openapi.json, which has one address in every language). */
export const isPageLink = (href) => !((href.split(/[?#]/)[0].split('/').pop() ?? '').includes('.'));

/** What identifies the English text a translation was made from: its title, its description and its body. */
export function digest(source) {
  const { front, body } = splitFrontMatter(source);
  const text = [frontField(front, 'title') ?? '', frontField(front, 'description') ?? '', body.trim()].join('\n\u0000\n');
  return createHash('sha256').update(text).digest('hex').slice(0, 12);
}

/** The pages of the docs directory: id (path without extension, `index` for the home page) → { file, source }. */
export function readPages(dir = docsDir) {
  const pages = new Map();
  const walk = (sub) => {
    for (const entry of readdirSync(path.join(dir, sub), { withFileTypes: true })) {
      const rel = sub ? `${sub}/${entry.name}` : entry.name;
      if (entry.isDirectory()) walk(rel);
      else if (/\.mdx?$/.test(entry.name)) pages.set(rel.replace(/\.mdx?$/, ''), { file: rel, source: readFileSync(path.join(dir, rel), 'utf8') });
    }
  };
  walk('');
  return pages;
}

/** The id of the English page a translation translates: `es/guides/x` → `guides/x`, `es/index` → `index`. */
export const englishId = (id) => {
  const rest = stripLocale(id);
  return rest === '' ? 'index' : rest;
};

/**
 * What is wrong with a translation, as `{ severity, rule, message }`: errors, which fail, and warnings. `english`
 * and `translation` are the sources of the two files.
 */
export function compare(english, translation, code) {
  const problems = [];
  const error = (rule, message) => problems.push({ severity: 'error', rule, message });
  const warn = (rule, message) => problems.push({ severity: 'warning', rule, message });
  const en = splitFrontMatter(english);
  const tr = splitFrontMatter(translation);

  for (const key of ['title', 'description']) {
    const raw = new RegExp(`^${key}:[ \\t]*(.*)$`, 'm').exec(tr.front)?.[1].trim();
    if (!frontField(tr.front, key)) error('front-matter', `has no ${key}`);
    else if (!/^["']/.test(raw) && (/:\s|\s#/.test(raw) || /^[\[\]{}&*!|>%@`,?-]/.test(raw))) error('front-matter', `${key} has to be in quotes: YAML takes a colon or a # in plain text for syntax`);
  }
  for (const key of ['sidebar', 'template']) {
    if ((frontBlock(en.front, key) ?? '') !== (frontBlock(tr.front, key) ?? '')) {
      error('front-matter', `\`${key}\` is not the one of the English page, so the page would not stand where it does`);
    }
  }

  const enBlocks = codeBlocks(en.body);
  const trBlocks = codeBlocks(tr.body);
  if (enBlocks.length !== trBlocks.length) {
    error('code', `has ${trBlocks.length} code blocks and the English page has ${enBlocks.length}`);
  } else {
    enBlocks.forEach((block, i) => {
      const other = trBlocks[i];
      const where = `code block ${i + 1} (${block.lang || 'no language'})`;
      if (block.lang !== other.lang) error('code', `${where} is written as ${other.lang || 'no language'}`);
      else if (!FREE.has(block.lang) && withoutComments(block.lang, block.code) !== withoutComments(other.lang, other.code)) {
        error('code', `${where} is not the code of the English page; only its comments may be translated`);
      }
    });
  }

  const levels = (h) => h.reduce((n, { level }) => ({ ...n, [level]: (n[level] ?? 0) + 1 }), {});
  const enLevels = levels(headings(en.body));
  const trLevels = levels(headings(tr.body));
  for (const level of new Set([...Object.keys(enLevels), ...Object.keys(trLevels)])) {
    if ((enLevels[level] ?? 0) !== (trLevels[level] ?? 0)) {
      error('headings', `has ${trLevels[level] ?? 0} headings of level ${level} and the English page has ${enLevels[level] ?? 0}`);
    }
  }

  for (const href of siteLinks(tr.front, tr.body)) {
    if (isPageLink(href) && !href.startsWith(`/${code}/`) && href !== `/${code}`) {
      error('links', `links to ${href}, which leaves the language: write /${code}${href}`);
    }
  }

  const recorded = frontField(tr.front, 'sourceDigest');
  const current = digest(english);
  if (!recorded) warn('stale', 'does not say which version of the English page it was made from (sourceDigest)');
  else if (recorded !== current) warn('stale', 'the English page has changed since this translation was made from it');
  return problems;
}

/**
 * The state of every translation: for each language the pages that are translated, the English pages that are not,
 * the translations that have no English page, and what is wrong with each translation.
 */
export function inventory(dir = docsDir) {
  const pages = readPages(dir);
  const codes = localeCodes();
  const english = new Map([...pages].filter(([id]) => !codes.includes(id.split('/')[0])));
  const result = {};
  for (const code of codes) {
    const mine = new Map([...pages].filter(([id]) => id === code || id.startsWith(`${code}/`)));
    const entry = { translated: [], missing: [], orphans: [], problems: [] };
    for (const [id, page] of mine) {
      const source = englishId(id);
      const original = english.get(source);
      if (!original) {
        entry.orphans.push(page.file);
        entry.problems.push({ file: page.file, severity: 'error', rule: 'orphan', message: `translates ${source}, which is not a page` });
        continue;
      }
      entry.translated.push(page.file);
      for (const problem of compare(original.source, page.source, code)) entry.problems.push({ file: page.file, ...problem });
    }
    for (const [id, page] of english) {
      const expected = id === 'index' ? `${code}/index` : `${code}/${id}`;
      if (!mine.has(expected)) entry.missing.push(page.file);
    }
    result[code] = { ...entry, english: english.size };
  }
  return result;
}

/** Writes the digest of the English page into a translation: after someone has brought the translation up to date. */
export function sync(id, dir = docsDir) {
  const pages = readPages(dir);
  const page = pages.get(id);
  if (!page) throw new Error(`${id} is not a page`);
  const original = pages.get(englishId(id));
  if (!original) throw new Error(`${id} translates ${englishId(id)}, which is not a page`);
  const value = digest(original.source);
  const text = lf(page.source);
  const line = `sourceDigest: ${value}`;
  const next = /^sourceDigest:.*$/m.test(text)
    ? text.replace(/^sourceDigest:.*$/m, line)
    : text.replace(/^---\n([\s\S]*?)\n---/, (_all, front) => `---\n${front}\n${line}\n---`);
  writeFileSync(path.join(dir, page.file), next);
  return { file: page.file, digest: value, changed: next !== text };
}

// ---- the words of the components -------------------------------------------------------------------------

const placeholders = (text) => [...text.matchAll(/\{\{\s*([\w.]+)\s*\}\}/g)].map((m) => m[1]).sort();
const tags = (text) => [...text.matchAll(/<\/?([a-z][a-z0-9]*)[^>]*>/gi)].map((m) => m[0].toLowerCase());
/** Strings that are the same in every language on purpose: a name, an acronym or a word that is spelled the same. */
export const SAME_IN_EVERY_LANGUAGE = new Set(['sm.nav.docs', 'sm.section.api', 'sm.sidebar.api.endpoints', 'sm.feedback.no']);

/** The source files of the site that may ask for a string, as { file, text }. */
function sourceFiles(dir = sourceDir) {
  const out = [];
  const walk = (d) => {
    for (const entry of readdirSync(d, { withFileTypes: true })) {
      const full = path.join(d, entry.name);
      if (entry.isDirectory()) {
        if (entry.name !== 'content') walk(full);
      } else if (/\.(astro|ts|mjs|js)$/.test(entry.name) && !/\.test\./.test(entry.name)) {
        out.push({ file: path.relative(dir, full), text: readFileSync(full, 'utf8') });
      }
    }
  };
  walk(dir);
  out.push({ file: '../astro.config.mjs', text: readFileSync(path.join(dir, '..', 'astro.config.mjs'), 'utf8') });
  return out;
}

/** What is wrong with the strings files, as messages. */
export function checkStrings({ dir = stringsDir, files = sourceFiles() } = {}) {
  const problems = [];
  const read = (code) => JSON.parse(readFileSync(path.join(dir, `${code}.json`), 'utf8'));
  const english = read('en');
  for (const code of localeCodes()) {
    const file = path.join(dir, `${code}.json`);
    if (!existsSync(file)) {
      problems.push(`${code}.json is missing`);
      continue;
    }
    const strings = read(code);
    for (const key of Object.keys(english)) {
      if (!(key in strings)) problems.push(`${code}.json has no ${key}`);
    }
    for (const key of Object.keys(strings)) {
      if (!(key in english)) problems.push(`${code}.json has ${key}, which English does not have`);
    }
    for (const [key, text] of Object.entries(strings)) {
      const source = english[key];
      if (source === undefined) continue;
      if (typeof text !== 'string' || text.trim() === '') problems.push(`${code}.json: ${key} is empty`);
      else if (placeholders(text).join() !== placeholders(source).join()) problems.push(`${code}.json: ${key} does not have the placeholders of the English text`);
      else if (tags(text).join() !== tags(source).join()) problems.push(`${code}.json: ${key} does not have the markup of the English text`);
      else if (text === source && !SAME_IN_EVERY_LANGUAGE.has(key)) problems.push(`${code}.json: ${key} is the English text; translate it, or list it in SAME_IN_EVERY_LANGUAGE`);
    }
  }
  // every key is used, and every key that a component asks for exists
  const text = files.map((f) => f.text).join('\n');
  const literal = new Set([...text.matchAll(/['"`](sm\.[A-Za-z0-9.-]+)['"`]/g)].map((m) => m[1]));
  const prefixes = [...text.matchAll(/`(sm\.[A-Za-z0-9.-]*)\$\{/g)].map((m) => m[1]);
  const tail = [...text.matchAll(/`(sm\.[A-Za-z0-9.-]*)\$\{[^}]*\}([A-Za-z0-9.-]*)`/g)].map((m) => [m[1], m[2]]);
  for (const key of Object.keys(english)) {
    const used = literal.has(key) || tail.some(([head, end]) => key.startsWith(head) && key.endsWith(end) && key.length > head.length + end.length);
    if (!used) problems.push(`${key} is not used by any component`);
  }
  for (const key of literal) {
    if (!(key in english) && !prefixes.some((p) => key === p) && !key.endsWith('.')) problems.push(`a component asks for ${key}, which en.json does not have`);
  }
  return problems.sort();
}

// ---- reports -----------------------------------------------------------------------------------------------

/** The state of the translations as Markdown, for the summary of a workflow run. */
export function markdown(state, strings) {
  const lines = ['## Translations', ''];
  for (const [code, s] of Object.entries(state)) {
    const done = s.translated.length;
    const stale = s.problems.filter((p) => p.rule === 'stale').length;
    lines.push(`### ${TRANSLATIONS[code].label} (\`${code}\`)`, '');
    lines.push(`${done} of ${s.english} pages written by hand are translated (${Math.round((100 * done) / Math.max(s.english, 1))}%); the others are served in ${ENGLISH.label}, under \`/${code}/\`, with a notice.`, '');
    if (stale) lines.push(`${stale} of them ${stale === 1 ? 'is' : 'are'} stale: the English page changed after the translation was made.`, '');
    for (const p of s.problems) lines.push(`- ${p.severity === 'error' ? '❌' : '⚠️'} \`${p.file}\`: ${p.message}`);
    if (s.problems.length) lines.push('');
  }
  if (strings.length) lines.push('### Words of the components', '', ...strings.map((m) => `- ❌ ${m}`), '');
  return `${lines.join('\n').trimEnd()}\n`;
}

function text(state, strings) {
  const out = [];
  for (const [code, s] of Object.entries(state)) {
    out.push(`${code}: ${s.translated.length} of ${s.english} pages translated`);
    for (const p of s.problems) out.push(`  ${p.severity === 'error' ? 'error  ' : 'warning'} ${p.file}: ${p.message}`);
    if (s.orphans.length) out.push(`  ${s.orphans.length} without an English page`);
  }
  for (const m of strings) out.push(`  error   strings: ${m}`);
  return `${out.join('\n')}\n`;
}

export function main(argv, io = { out: (s) => process.stdout.write(s), err: (s) => process.stderr.write(s) }) {
  const dir = io.dir ?? docsDir;
  const args = { check: false, markdown: false, json: false, strict: false, sync: undefined, all: false };
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '--check') args.check = true;
    else if (arg === '--markdown') args.markdown = true;
    else if (arg === '--json') args.json = true;
    else if (arg === '--strict') args.strict = true;
    else if (arg === '--all') args.all = true;
    else if (arg === '--sync') args.sync = [];
    else if (args.sync && !arg.startsWith('--')) args.sync.push(arg);
    else {
      io.err(`unknown argument ${arg}\n`);
      return 2;
    }
  }
  try {
    if (args.sync) {
      const pages = readPages(dir);
      const ids = args.all ? [...pages.keys()].filter((id) => localeCodes().includes(id.split('/')[0])) : args.sync.map((id) => id.replace(/\.mdx?$/, ''));
      if (!ids.length) {
        io.err('--sync needs the translations to record, or --all\n');
        return 2;
      }
      for (const id of ids) {
        const done = sync(id, dir);
        io.out(`${done.changed ? 'recorded' : 'unchanged'} ${done.file} ${done.digest}\n`);
      }
      return 0;
    }
    const state = inventory(dir);
    const strings = io.strings === null ? [] : checkStrings(io.strings);
    if (args.json) io.out(`${JSON.stringify({ translations: state, strings }, null, 2)}\n`);
    else io.out(args.markdown ? markdown(state, strings) : text(state, strings));
    const failing = (p) => p.severity === 'error' || args.strict;
    const bad = strings.length > 0 || Object.values(state).some((s) => s.problems.some(failing));
    return args.check && bad ? 1 : 0;
  } catch (error) {
    io.err(`${error.message}\n`);
    return 2;
  }
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  process.exitCode = main(process.argv.slice(2));
}
