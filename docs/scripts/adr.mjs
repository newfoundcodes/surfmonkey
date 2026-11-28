#!/usr/bin/env node
/**
 * The architecture decision records of docs/adr/: checks them, keeps the index of their README, and makes the pages
 * of the site from them.
 *
 *   node scripts/adr.mjs                 write the pages (npm run generate and the build do this)
 *   node scripts/adr.mjs --check         check the records and the index, write nothing
 *   node scripts/adr.mjs --write-index   rewrite the table of docs/adr/README.md
 *   node scripts/adr.mjs --list          one line for each record
 *
 * A record is docs/adr/NNNN-name.md (see docs/adr/template.md): a first line `# NNNN. Title`, a list of fields
 * (Status, Date, Topic, Summary, and Supersedes where it replaces another record), and the sections Context, Decision,
 * Alternatives and Consequences, with Links last when there are any. The records are read on GitHub, so their links
 * are the relative files that work there; the site turns each into the address of its page:
 *
 *   ../src/content/docs/concepts/x.md#a   →  /concepts/x/#a
 *   0002-name.md                          →  /concepts/decisions/0002-name/
 *   ../../internal/jobs/                  →  the directory on GitHub
 *
 * What is held to a record: the shape above, a number that is the file's and follows the one before it, a status that
 * exists, a date that is a day, a `Superseded by` that the other record answers with `Supersedes` and the other way
 * round, and links that point at a file, a directory or a heading that is there. The README must list the records as
 * they are. The pages are written into src/content/docs/concepts/decisions/, which is not committed.
 *
 * Exit status: 0 when there is nothing to fail, 1 when there is, 2 when the run could not be made.
 */
import { existsSync, readFileSync, readdirSync, statSync, writeFileSync } from 'node:fs';
import { mkdir, rm, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import GithubSlugger from 'github-slugger';

const here = path.dirname(fileURLToPath(import.meta.url));
export const repoRoot = path.resolve(here, '..', '..');

/** Where things are: the records, the pages of the documentation and the repository around them. Tests use another. */
export const places = (root) => ({
  root,
  adr: path.join(root, 'docs', 'adr'),
  content: path.join(root, 'docs', 'src', 'content', 'docs'),
  out: path.join(root, 'docs', 'src', 'content', 'docs', 'concepts', 'decisions'),
});
export const REAL = places(repoRoot);
export const SECTION_URL = '/concepts/decisions/';
/** The place of the index in the sidebar; a record is this plus its number. The pages of Concepts are numbered 1 to 13, so the group is last. */
export const FIRST_ORDER = 100;
export const REPOSITORY = 'https://github.com/newfoundcodes/surfmonkey';

export const INDEX_START = '<!-- adr-index:start -->';
export const INDEX_END = '<!-- adr-index:end -->';
const FILE = /^(\d{4})-([a-z0-9]+(?:-[a-z0-9]+)*)\.md$/;
const HEADING = /^# (\d{4})\. (\S.*)$/;
const FIELD = /^- \*\*([A-Za-z ]+):\*\* (\S.*)$/;
const FIELDS = ['Status', 'Date', 'Topic', 'Summary', 'Supersedes'];
const REQUIRED = ['Status', 'Date', 'Topic', 'Summary'];
const SECTIONS = ['Context', 'Decision', 'Alternatives', 'Consequences'];
const LAST_SECTION = 'Links';
const STATUS = /^(Proposed|Accepted|Rejected|Deprecated|Superseded by (\d{4}))$/;
const NOT_RECORDS = new Set(['README.md', 'template.md']);

const lf = (text) => text.replace(/\r\n?/g, '\n');
/** Quotes a value for YAML front matter. */
const yaml = (value) => JSON.stringify(String(value));

/** The lines of a text with whether each is inside a fenced code block (the fence lines count as inside). */
function fenced(text) {
  let fence = null;
  return lf(text)
    .split('\n')
    .map((line) => {
      const open = /^ {0,3}(`{3,}|~{3,})/.exec(line);
      if (fence) {
        if (open && open[1][0] === fence[0] && open[1].length >= fence.length && line.trim() === open[1]) fence = null;
        return { line, code: true };
      }
      if (open) {
        fence = open[1];
        return { line, code: true };
      }
      return { line, code: false };
    });
}

/** Applies a function to the prose of a text, line by line (with its number, from 1): not to fenced blocks, nor to what is in backticks. */
export function inProse(text, fn) {
  const spans = [];
  return fenced(text)
    .map(({ line, code }, at) => {
      if (code) return line;
      const masked = line.replace(/(`+)[^`\n]*?\1/g, (span) => `\u0000${spans.push(span) - 1}\u0000`);
      return fn(masked, at + 1).replace(/\u0000(\d+)\u0000/g, (_, i) => spans[Number(i)]);
    })
    .join('\n');
}

/** The links `[text](target)` of the prose of a text, with the line they are on (from 1). */
export function linksOf(text) {
  const found = [];
  inProse(text, (line, n) => {
    for (const m of line.matchAll(/\]\(([^)\s]*)\)/g)) found.push({ target: m[1], line: n });
    return line;
  });
  return found;
}

/** The ids that the headings of a Markdown text get on the site (github-slugger, as Astro makes them). */
export function anchorsOf(text) {
  const slugger = new GithubSlugger();
  const ids = new Set();
  const body = lf(text).replace(/^---\n[\s\S]*?\n---\n/, '');
  for (const { line, code } of fenced(body)) {
    const m = !code && /^ {0,3}#{1,6}[ \t]+(.*?)(?:[ \t]+#+)?[ \t]*$/.exec(line);
    if (m) ids.add(slugger.slug(m[1].replace(/`/g, '').replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')));
  }
  return ids;
}

/** A record read from the text of its file. `problems` are what is wrong with the file by itself. */
export function parseRecord(file, source) {
  const problems = [];
  const fail = (message, line) => problems.push(`${file}${line ? `:${line}` : ''}: ${message}`);
  const named = FILE.exec(file);
  if (!named) fail('is not named NNNN-name.md (four digits, then lower-case words joined by hyphens)');
  const lines = lf(source).split('\n');
  const record = {
    file,
    slug: file.replace(/\.md$/, ''),
    number: named ? Number(named[1]) : NaN,
    title: '',
    heading: '',
    fields: {},
    status: '',
    supersedes: [],
    supersededBy: null,
    sections: [],
    problems,
    source: lf(source),
  };

  const first = HEADING.exec(lines[0] ?? '');
  if (!first) fail('the first line has to be "# NNNN. Title"', 1);
  else {
    record.heading = lines[0].slice(2);
    record.title = first[2];
    if (named && Number(first[1]) !== record.number) fail(`the heading says ${first[1]} and the file name ${named[1]}`, 1);
    if (record.title.includes('|')) fail('the title has a "|", which breaks the table of the index', 1);
  }

  // The fields: a list of "- **Key:** value" lines after the heading.
  let i = 1;
  while (i < lines.length && lines[i].trim() === '') i++;
  while (i < lines.length && lines[i].startsWith('- ')) {
    const m = FIELD.exec(lines[i]);
    if (!m) fail('a field has to be written "- **Key:** value"', i + 1);
    else if (!FIELDS.includes(m[1])) fail(`"${m[1]}" is not a field (they are ${FIELDS.join(', ')})`, i + 1);
    else if (m[1] in record.fields) fail(`"${m[1]}" is there twice`, i + 1);
    else record.fields[m[1]] = m[2].trim();
    i++;
  }
  for (const key of REQUIRED) if (!(key in record.fields)) fail(`has no ${key} field`);

  const { Status: status, Date: date, Summary: summary, Supersedes: supersedes } = record.fields;
  if (status !== undefined) {
    const m = STATUS.exec(status);
    if (!m) fail(`the status "${status}" is not one of Proposed, Accepted, Rejected, Deprecated or Superseded by NNNN`);
    else {
      record.status = status;
      if (m[2]) record.supersededBy = Number(m[2]);
    }
  }
  if (date !== undefined && !(/^\d{4}-\d{2}-\d{2}$/.test(date) && new Date(`${date}T00:00:00Z`).toISOString().slice(0, 10) === date)) {
    fail(`the date "${date}" is not a day written YYYY-MM-DD`);
  }
  if (summary !== undefined) {
    if (summary.includes('|')) fail('the summary has a "|", which breaks the table of the index');
    if (summary.length > 300) fail(`the summary is ${summary.length} characters: it is one sentence of at most 300`);
  }
  if (supersedes !== undefined) {
    const numbers = supersedes.split(/\s*,\s*/);
    if (numbers.every((n) => /^\d{4}$/.test(n))) record.supersedes = numbers.map(Number);
    else fail(`Supersedes is a record number or a list of them ("0001, 0002"), not "${supersedes}"`);
  }

  // The sections, in order: the four, and Links when there are any.
  const rest = lines.slice(i);
  record.body = rest.join('\n').replace(/^\n+/, '');
  const headings = [];
  fenced(record.body).forEach(({ line, code }, at) => {
    const m = !code && /^## (\S.*?)\s*$/.exec(line);
    if (m) headings.push({ name: m[1], at });
  });
  record.sections = headings.map((h) => h.name);
  const expected = [...SECTIONS, ...(record.sections.includes(LAST_SECTION) ? [LAST_SECTION] : [])];
  if (record.sections.join('\n') !== expected.join('\n')) {
    fail(`the sections are "${record.sections.join('", "')}" and have to be "${expected.join('", "')}" (Links last, and only when there are links)`);
  } else {
    const bodyLines = record.body.split('\n');
    headings.forEach((h, n) => {
      const end = n + 1 < headings.length ? headings[n + 1].at : bodyLines.length;
      if (bodyLines.slice(h.at + 1, end).every((l) => l.trim() === '')) fail(`the section "${h.name}" is empty`);
    });
  }
  if (fenced(record.body).some(({ line, code }) => !code && /^# \S/.test(line))) fail('has a second level-one heading');
  if (headings.length > 0 && record.body.split('\n').slice(0, headings[0].at).some((l) => l.trim() !== '')) {
    fail(`has text between its fields and its first section, "${headings[0].name}"`);
  }
  return record;
}

/** Whether a path is inside a directory (or is it). */
const within = (dir, target) => {
  const rel = path.relative(dir, target);
  return rel === '' || (!rel.startsWith('..') && !path.isAbsolute(rel));
};

/** What a link of a record points at: where it goes on disk, and what to check there. Problems say what is wrong. */
export function resolveLink(target, ctx = REAL) {
  if (/^[a-z][a-z0-9+.-]*:/i.test(target)) return { external: true };
  const hashAt = target.indexOf('#');
  const file = hashAt < 0 ? target : target.slice(0, hashAt);
  const anchor = hashAt < 0 ? '' : target.slice(hashAt + 1);
  if (file === '') return { self: true, anchor };
  if (file.startsWith('/')) return { problem: `"${target}" starts with "/": it works on the site and not on GitHub, so write the relative file` };
  let decoded = file;
  try {
    decoded = decodeURI(file);
  } catch {
    return { problem: `"${target}" is not a valid address` };
  }
  const resolved = path.resolve(ctx.adr, decoded);
  if (!within(ctx.root, resolved)) return { problem: `"${target}" leaves the repository` };
  return { resolved, anchor, directory: file.endsWith('/') };
}

/** The problems of the links of a text that sits in docs/adr: a file that is not there, a heading that is not there. */
export function checkLinks(label, text, ctx = REAL) {
  const problems = [];
  const own = anchorsOf(text);
  for (const { target, line } of linksOf(text)) {
    const at = `${label}:${line}`;
    const link = resolveLink(target, ctx);
    if (link.external) continue;
    if (link.problem) problems.push(`${at}: ${link.problem}`);
    else if (link.self) {
      if (link.anchor && !own.has(link.anchor)) problems.push(`${at}: "${target}" is a heading that this file does not have`);
    } else if (!existsSync(link.resolved)) problems.push(`${at}: "${target}" is not a file or a directory of the repository`);
    else if (link.anchor) {
      if (statSync(link.resolved).isDirectory() || !/\.mdx?$/.test(link.resolved)) problems.push(`${at}: "${target}" has a heading, and what it points at is not a Markdown file`);
      else if (!anchorsOf(readFileSync(link.resolved, 'utf8')).has(link.anchor)) problems.push(`${at}: "${target}" is a heading that ${path.relative(ctx.root, link.resolved)} does not have`);
    }
  }
  return problems;
}

/** Reads docs/adr: every Markdown file in it is a record, except the README and the template. */
export function readRecords(ctx = REAL) {
  return readdirSync(ctx.adr)
    .filter((name) => name.endsWith('.md') && !NOT_RECORDS.has(name))
    .sort()
    .map((name) => parseRecord(name, readFileSync(path.join(ctx.adr, name), 'utf8')));
}

/** The problems of a set of records: of each, and of how they follow one another and refer to one another. */
export function checkRecords(records, ctx = REAL) {
  const problems = records.flatMap((r) => r.problems);
  const numbers = new Map();
  for (const r of records) {
    if (Number.isNaN(r.number)) continue;
    if (numbers.has(r.number)) problems.push(`${r.file}: the number ${String(r.number).padStart(4, '0')} is also ${numbers.get(r.number).file}'s`);
    else numbers.set(r.number, r);
  }
  const sorted = [...numbers.keys()].sort((a, b) => a - b);
  sorted.forEach((n, at) => {
    if (n !== at + 1) problems.push(`${numbers.get(n).file}: the records are numbered in order from 0001 and ${String(at + 1).padStart(4, '0')} is missing`);
  });
  for (const r of records) {
    const show = (n) => String(n).padStart(4, '0');
    if (r.supersededBy !== null) {
      const other = numbers.get(r.supersededBy);
      if (r.supersededBy === r.number) problems.push(`${r.file}: is superseded by itself`);
      else if (!other) problems.push(`${r.file}: is superseded by ${show(r.supersededBy)}, which is not a record`);
      else if (!other.supersedes.includes(r.number)) problems.push(`${r.file}: is superseded by ${other.file}, which does not say "Supersedes: ${show(r.number)}"`);
    }
    for (const n of r.supersedes) {
      const other = numbers.get(n);
      if (n === r.number) problems.push(`${r.file}: supersedes itself`);
      else if (!other) problems.push(`${r.file}: supersedes ${show(n)}, which is not a record`);
      else if (other.supersededBy !== r.number) problems.push(`${r.file}: supersedes ${other.file}, whose status is "${other.status}" and not "Superseded by ${show(r.number)}"`);
    }
    problems.push(...checkLinks(r.file, r.source, ctx));
  }
  return problems;
}

/** The table of the index: a row for each record. */
export function indexTable(records) {
  const rows = records.map((r) => `| [${r.heading}](${r.file}) | ${r.fields.Topic} | ${r.status} | ${r.fields.Summary} |`);
  return ['| Record | Topic | Status | What was decided |', '| --- | --- | --- | --- |', ...rows].join('\n');
}

/** The README with the table between its markers replaced by the one of the records. Null when it has no markers. */
export function withIndex(readme, records) {
  const text = lf(readme);
  const start = text.indexOf(INDEX_START);
  const end = text.indexOf(INDEX_END);
  if (start < 0 || end < start) return null;
  return `${text.slice(0, start + INDEX_START.length)}\n${indexTable(records)}\n${text.slice(end)}`;
}

/**
 * The target of a link of docs/adr as the site writes it: a page of the documentation, a record or the index, or a file
 * of the repository on GitHub. Anything that is not a file of the repository is left as it is.
 */
export function siteTarget(target, ctx = REAL) {
  const link = resolveLink(target, ctx);
  if (link.external || link.self || link.problem) return target;
  const hash = link.anchor ? `#${link.anchor}` : '';
  if (path.dirname(link.resolved) === ctx.adr) {
    const name = path.basename(link.resolved);
    if (name === 'README.md') return `${SECTION_URL}${hash}`;
    if (FILE.test(name)) return `${SECTION_URL}${name.replace(/\.md$/, '')}/${hash}`;
  }
  if (within(ctx.content, link.resolved) && /\.mdx?$/.test(link.resolved)) {
    let page = path.relative(ctx.content, link.resolved).split(path.sep).join('/').replace(/\.mdx?$/, '');
    page = page === 'index' ? '' : page.replace(/\/index$/, '');
    return `/${page}${page ? '/' : ''}${hash}`;
  }
  const rel = path.relative(ctx.root, link.resolved).split(path.sep).join('/');
  const directory = link.directory || (existsSync(link.resolved) && statSync(link.resolved).isDirectory());
  return `${REPOSITORY}/${directory ? 'tree' : 'blob'}/main/${rel}${hash}`;
}

/** The text with the targets of its links as the site writes them. */
export function forSite(text, ctx = REAL) {
  return inProse(text, (line) => line.replace(/\]\(([^)\s]*)\)/g, (_, target) => `](${siteTarget(target, ctx)})`));
}

/** The text of a record for its page: the title is the title of the page, and the summary and the topic are in its header and sidebar. */
function siteBody(record) {
  return record.source
    .replace(/^# .*\n+/, '')
    .replace(/^(?:- \*\*[A-Za-z ]+:\*\* .*\n)+/, (fields) =>
      fields
        .split('\n')
        .filter((line) => !/^- \*\*(?:Summary|Topic):\*\* /.test(line))
        .join('\n'),
    );
}

/** The page of a record. */
export function recordPage(record, ctx = REAL) {
  return [
    '---',
    `title: ${yaml(record.heading)}`,
    `description: ${yaml(record.fields.Summary)}`,
    `editUrl: ${yaml(`${REPOSITORY}/edit/main/docs/adr/${record.file}`)}`,
    'sidebar:',
    `  label: ${yaml(`${String(record.number).padStart(4, '0')} · ${record.fields.Topic}`)}`,
    `  order: ${FIRST_ORDER + record.number}`,
    `keywords: [${['architecture decision record', 'adr', record.fields.Topic.toLowerCase()].map(yaml).join(', ')}]`,
    '---',
    '',
    forSite(siteBody(record), ctx).trim(),
    '',
  ].join('\n');
}

/** The index page: the README, with the table made from the records. */
export function indexPage(readme, records, ctx = REAL) {
  const text = withIndex(readme, records) ?? readme;
  return [
    '---',
    'title: "Architecture decision records"',
    `description: ${yaml(`Why Surfmonkey is the way it is: ${records.length} recorded decision${records.length === 1 ? '' : 's'}, each with its context, the alternatives that were left and what follows from it.`)}`,
    `editUrl: ${yaml(`${REPOSITORY}/edit/main/docs/adr/README.md`)}`,
    'sidebar:',
    '  label: "Overview"',
    `  order: ${FIRST_ORDER}`,
    'keywords: ["architecture decision record", "adr", "design decisions", "why"]',
    '---',
    '',
    forSite(text.replace(/^# .*\n+/, ''), ctx).trim(),
    '',
  ].join('\n');
}

/** The files to write into the section of the site, by name. */
export function pages(readme, records, ctx = REAL) {
  const files = { 'index.md': indexPage(readme, records, ctx) };
  for (const r of records) files[r.file] = recordPage(r, ctx);
  files['.gitignore'] = '# Generated by scripts/adr.mjs from docs/adr/: nothing here is written by hand.\n*\n!.gitignore\n';
  return files;
}

/** Everything that is wrong with docs/adr, as a list of lines; empty when nothing is. */
export function problemsOf(ctx = REAL) {
  const records = readRecords(ctx);
  const all = checkRecords(records, ctx);
  const readmePath = path.join(ctx.adr, 'README.md');
  if (!existsSync(readmePath)) return { records, problems: [...all, 'README.md: is missing'], readme: '' };
  const readme = readFileSync(readmePath, 'utf8');
  const expected = withIndex(readme, records);
  if (expected === null) all.push(`README.md: has no ${INDEX_START} and ${INDEX_END} around the table of the records`);
  else if (expected !== lf(readme)) all.push('README.md: the table of the records is out of date: run node scripts/adr.mjs --write-index');
  all.push(...checkLinks('README.md', readme, ctx));
  const templatePath = path.join(ctx.adr, 'template.md');
  if (existsSync(templatePath)) all.push(...checkLinks('template.md', readFileSync(templatePath, 'utf8'), ctx));
  return { records, problems: all, readme };
}

/** Writes the pages of the site, replacing what an earlier run wrote. */
export async function writePages(readme, records, ctx = REAL) {
  await rm(ctx.out, { recursive: true, force: true });
  await mkdir(ctx.out, { recursive: true });
  const files = pages(readme, records, ctx);
  for (const [name, text] of Object.entries(files)) await writeFile(path.join(ctx.out, name), text);
  return Object.keys(files).filter((n) => n !== '.gitignore');
}

async function main(args) {
  const flag = (name) => args.includes(name);
  const unknown = args.filter((a) => !['--check', '--write-index', '--list'].includes(a));
  if (unknown.length > 0) {
    console.error(`adr: unknown argument ${unknown[0]}\nusage: node scripts/adr.mjs [--check | --write-index | --list]`);
    return 2;
  }
  if (flag('--write-index')) {
    const records = readRecords();
    const broken = records.flatMap((r) => r.problems);
    if (broken.length > 0) {
      console.error(`adr: the index is made from the records, and ${broken.length} thing${broken.length === 1 ? ' is' : 's are'} wrong with them:\n  ${broken.join('\n  ')}`);
      return 1;
    }
    const readmePath = path.join(REAL.adr, 'README.md');
    const next = withIndex(readFileSync(readmePath, 'utf8'), records);
    if (next === null) {
      console.error(`adr: README.md has no ${INDEX_START} and ${INDEX_END} around the table of the records`);
      return 1;
    }
    writeFileSync(readmePath, next);
    console.log(`adr: the index lists ${records.length} record${records.length === 1 ? '' : 's'}`);
    return 0;
  }
  const { records, problems, readme } = problemsOf();
  if (flag('--list')) {
    for (const r of records) console.log(`${String(r.number).padStart(4, '0')}\t${r.status}\t${r.fields.Date ?? ''}\t${r.title}`);
  }
  if (problems.length > 0) {
    console.error(`adr: ${problems.length} problem${problems.length === 1 ? '' : 's'} in docs/adr:\n  ${problems.join('\n  ')}`);
    return 1;
  }
  if (flag('--check') || flag('--list')) {
    if (flag('--check')) console.log(`adr: ${records.length} record${records.length === 1 ? '' : 's'}, and nothing wrong with them`);
    return 0;
  }
  const names = await writePages(readme, records);
  console.log(`wrote ${names.length} pages of architecture decision records (${records.length} records)`);
  return 0;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  main(process.argv.slice(2)).then(
    (code) => process.exit(code),
    (error) => {
      console.error(`adr: ${error.stack ?? error}`);
      process.exit(2);
    },
  );
}
