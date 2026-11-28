#!/usr/bin/env node
/**
 * The migration pages of src/content/docs/migrating/: holds what they say about Surfmonkey to what Surfmonkey is.
 *
 *   node scripts/migrating.mjs           check the pages
 *   node scripts/migrating.mjs --list    one line for each table that is checked, and what it is held to
 *
 * The pages put a vendor's request next to the Surfmonkey request that does the same job and map the fields one by one.
 * The Surfmonkey requests are run against a real server by scripts/verify-examples.mjs. This script is the other half:
 * the tables, which no server runs, and the sentences around them. It reads docs/public/openapi.json and
 * docs/public/reference.json, so a field that is renamed in the server stops a page here, and a page that names a field
 * the server does not have stops here too.
 *
 * A table that is held to the schemas is marked by a comment above it:
 *
 *   <!-- fields: ScreenshotRequest, PDFRequest -->     the column "Surfmonkey" names request fields
 *   <!-- steps -->                                      the columns "Step" and "Parameters" name steps and their fields
 *
 * In a `fields` table, every code span of the column "Surfmonkey" that reads like a field (`viewport.width`, or
 * `format: "jpeg"` with a value) must be a field of every schema that the marker lists, and a value that is quoted
 * must be one of the field's enum. The other columns may mention fields too; there a name that is not a field of any
 * listed schema must at least be a name that the OpenAPI document, the steps or the configuration know, unless it is
 * a name of the vendor in a column before "Surfmonkey". `; also: name, name` after the schemas lists other names to accept.
 *
 * In a `steps` table, the spans of "Step" are step types, and the spans of "Parameters" are fields of the parameters of
 * one of the steps of the row (or `name`, `optional`, `timeout`, which every step has).
 *
 * Everywhere on a page, outside code blocks, a span that reads `METHOD /api/v1/…` or `/api/v1/…` must be a route of the
 * OpenAPI document, with that method when it names one.
 *
 * Each page of a product (every page but index.md) must also say when it was checked (a `Checked in <Month> <Year>`
 * note), link to the vendor's documentation under "Vendor documentation", have its own place in the sidebar and be
 * linked from the index. A code block that runs against Surfmonkey (sh, bash, shell, zsh) does not name a vendor's
 * host, and a vendor's request is a `text` block that does not name Surfmonkey's.
 *
 * Exit status: 0 when there is nothing to fail, 1 when there is, 2 when the run could not be made.
 */
import { existsSync, readFileSync, readdirSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
export const DOCS_ROOT = path.resolve(here, '..');
export const PAGES_DIR = path.join(DOCS_ROOT, 'src/content/docs/migrating');

/** Every step has these, besides the parameters of its type. */
export const STEP_COMMON = ['name', 'optional', 'timeout'];
/** What a block that runs against Surfmonkey must not say: the hosts of the products it moves from. */
export const VENDOR_MARKERS = ['browserless.io', 'urlbox.com', 'screenshotone.com', 'localhost:3000', '/forms/chromium', '/forms/pdf'];
/** What a block that shows a vendor's request must not say: Surfmonkey's own address and routes. */
export const SURFMONKEY_MARKERS = ['localhost:9876', '/api/v1/'];
const SHELLS = new Set(['sh', 'bash', 'shell', 'zsh']);
const MONTHS = 'January|February|March|April|May|June|July|August|September|October|November|December';
/** The first words of a configuration key that a note may name, as in `limits.maxActionsPerRequest`. */
const CONFIG_ROOTS = new Set(['server', 'limits', 'security', 'browser', 'sessions', 'jobs', 'logging', 'metrics', 'tenants', 'cache']);

/**
 * @typedef {object} Spec what the pages are held to
 * @property {any} openapi docs/public/openapi.json
 * @property {{ actions: { type: string, paramsSchema?: string }[] }} reference docs/public/reference.json
 * @property {any} [config] docs/public/config.schema.json, for the names of settings that a note may mention
 */

/**
 * The files that a check reads.
 *
 * @param {string} [docsRoot]
 * @returns {Spec}
 */
export function readSpec(docsRoot = DOCS_ROOT) {
  const read = (name) => JSON.parse(readFileSync(path.join(docsRoot, 'public', name), 'utf8'));
  const configFile = path.join(docsRoot, 'public', 'config.schema.json');
  return { openapi: read('openapi.json'), reference: read('reference.json'), config: existsSync(configFile) ? read('config.schema.json') : undefined };
}

// ---- Markdown ----

/**
 * The cells of one row of a table: split on the pipes that are not escaped and not inside a code span.
 *
 * @param {string} line
 * @returns {string[]}
 */
export function splitCells(line) {
  let text = line.trim();
  if (text.startsWith('|')) text = text.slice(1);
  if (text.endsWith('|') && !text.endsWith('\\|')) text = text.slice(0, -1);
  /** @type {string[]} */
  const cells = [];
  let current = '';
  let inCode = false;
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (c === '\\' && text[i + 1] === '|') {
      current += '|';
      i++;
    } else if (c === '`') {
      inCode = !inCode;
      current += c;
    } else if (c === '|' && !inCode) {
      cells.push(current.trim());
      current = '';
    } else {
      current += c;
    }
  }
  cells.push(current.trim());
  return cells;
}

/** The inline code spans of a cell or a line of prose. */
export function codeSpans(text) {
  return [...text.matchAll(/`([^`\n]+)`/g)].map((m) => m[1].trim());
}

/**
 * @typedef {object} Table
 * @property {number} line the line of the header, from 1
 * @property {string[]} header
 * @property {{ line: number, cells: string[] }[]} rows
 * @property {{ kind: 'fields', schemas: string[], also: string[], line: number } | { kind: 'steps', line: number } | null} marker
 *
 * @typedef {object} Fence
 * @property {number} line
 * @property {string} lang
 * @property {string} title
 * @property {string} body
 *
 * @typedef {object} Page
 * @property {string} name the file name
 * @property {string} frontMatter
 * @property {Table[]} tables
 * @property {Fence[]} fences
 * @property {{ line: number, text: string }[]} prose the lines outside the code blocks
 * @property {{ line: number, text: string }[]} stray markers that no table follows
 */

/**
 * What a page is made of, as far as the checks need it.
 *
 * @param {string} text
 * @param {string} [name]
 * @returns {Page}
 */
export function parsePage(text, name = 'page.md') {
  const lines = text.split('\n');
  let start = 0;
  let frontMatter = '';
  if (lines[0] === '---') {
    const end = lines.indexOf('---', 1);
    if (end > 0) {
      frontMatter = lines.slice(1, end).join('\n');
      start = end + 1;
    }
  }
  /** @type {Page} */
  const page = { name, frontMatter, tables: [], fences: [], prose: [], stray: [] };
  /** @type {Table['marker']} */
  let pending = null;
  let pendingLine = 0;
  for (let i = start; i < lines.length; i++) {
    const line = lines[i];
    const open = /^(`{3,})\s*([\w+-]*)\s*(.*)$/.exec(line);
    if (open) {
      const fence = open[1];
      const meta = open[3] ?? '';
      const body = [];
      let j = i + 1;
      while (j < lines.length && !lines[j].startsWith(fence)) body.push(lines[j++]);
      page.fences.push({ line: i + 1, lang: open[2] ?? '', title: /title="([^"]*)"/.exec(meta)?.[1] ?? '', body: body.join('\n') });
      if (pending) {
        page.stray.push({ line: pendingLine, text: 'a marker is followed by a code block, not a table' });
        pending = null;
      }
      i = j;
      continue;
    }
    const marker = /^<!--\s*(fields|steps)\b([^>]*?)-->\s*$/.exec(line.trim());
    if (marker) {
      if (pending) page.stray.push({ line: pendingLine, text: 'a marker is followed by another marker, not a table' });
      pendingLine = i + 1;
      if (marker[1] === 'steps') {
        pending = { kind: 'steps', line: pendingLine };
      } else {
        const [schemaPart, alsoPart = ''] = marker[2].replace(/^:/, '').split(';');
        const list = (s) => s.split(',').map((x) => x.trim()).filter(Boolean);
        pending = { kind: 'fields', schemas: list(schemaPart), also: list(alsoPart.replace(/^\s*also:/, '')), line: pendingLine };
      }
      continue;
    }
    if (line.trimStart().startsWith('|')) {
      const rows = [];
      let j = i;
      while (j < lines.length && lines[j].trimStart().startsWith('|')) {
        rows.push({ line: j + 1, cells: splitCells(lines[j]), raw: lines[j] });
        j++;
      }
      const [head, separator, ...body] = rows;
      if (separator && separator.cells.every((c) => /^:?-{3,}:?$/.test(c))) {
        page.tables.push({ line: head.line, header: head.cells, rows: body.map(({ line, cells }) => ({ line, cells })), marker: pending });
      } else {
        page.stray.push({ line: i + 1, text: 'a table has no separator row' });
      }
      for (const r of rows) page.prose.push({ line: r.line, text: r.raw });
      pending = null;
      i = j - 1;
      continue;
    }
    if (pending && line.trim() !== '') {
      page.stray.push({ line: pendingLine, text: 'a marker is not followed by a table' });
      pending = null;
    }
    page.prose.push({ line: i + 1, text: line });
  }
  if (pending) page.stray.push({ line: pendingLine, text: 'a marker is at the end of the page, with no table' });
  return page;
}

// ---- The schemas ----

/** @param {Spec} spec @param {any} schema the schema, or a reference to one */
function resolve(spec, schema, depth = 0) {
  if (!schema || depth > 12) return schema;
  if (schema.$ref) return resolve(spec, spec.openapi.components?.schemas?.[schema.$ref.split('/').pop()], depth + 1);
  return schema;
}

/** The properties of a schema, with those of its `allOf` parts. @returns {Record<string, any>} */
function propertiesOf(spec, schema, depth = 0) {
  const s = resolve(spec, schema, depth);
  if (!s || depth > 12) return {};
  const out = { ...(s.properties ?? {}) };
  for (const part of s.allOf ?? []) Object.assign(out, propertiesOf(spec, part, depth + 1));
  return out;
}

/** The properties of a named schema of the OpenAPI document, or null when there is none of that name. */
export function schemaProperties(spec, name) {
  const schema = spec.openapi.components?.schemas?.[name];
  return schema ? propertiesOf(spec, schema) : null;
}

/**
 * The property that a path such as `viewport.width` names in a schema, or null. A path goes through objects, and through
 * the items of an array.
 *
 * @returns {any | null}
 */
export function lookupField(spec, schemaName, fieldPath) {
  let props = schemaProperties(spec, schemaName);
  let found = null;
  for (const part of fieldPath.split('.')) {
    if (!props || !Object.hasOwn(props, part)) return null;
    found = props[part];
    let next = resolve(spec, found);
    if (next?.type === 'array') next = resolve(spec, next.items);
    props = propertiesOf(spec, next);
  }
  return found;
}

/** The values that a property may have, when it is an enum (or an array of one). @returns {string[] | null} */
function enumOf(spec, property) {
  let s = resolve(spec, property);
  if (s?.type === 'array') s = resolve(spec, s.items);
  return Array.isArray(s?.enum) ? s.enum.map(String) : null;
}

/** The types of the steps, and the schema of the parameters of each. @returns {Map<string, string | undefined>} */
export function stepTypes(spec) {
  return new Map(spec.reference.actions.map((a) => [a.type, a.paramsSchema]));
}

/** The names that a note may mention without a schema: every property of the OpenAPI document, every step, every setting. */
function knownNames(spec) {
  const names = new Set(stepTypes(spec).keys());
  for (const schema of Object.values(spec.openapi.components?.schemas ?? {})) {
    for (const name of Object.keys(propertiesOf(spec, schema))) names.add(name);
  }
  const walk = (node, depth = 0) => {
    if (!node || typeof node !== 'object' || depth > 24) return;
    for (const [key, value] of Object.entries(node.properties ?? {})) {
      names.add(key);
      walk(value, depth + 1);
    }
    for (const value of [...(node.allOf ?? []), ...(node.anyOf ?? []), ...(node.oneOf ?? [])]) walk(value, depth + 1);
    if (node.items) walk(node.items, depth + 1);
    for (const value of Object.values(node.$defs ?? node.definitions ?? {})) walk(value, depth + 1);
  };
  walk(spec.config);
  return names;
}

// ---- The checks ----

const FIELD_SPAN = /^([A-Za-z][A-Za-z0-9]*(?:\.[A-Za-z][A-Za-z0-9]*)*)(?:: (.+))?$/;
const ROUTE_SPAN = /^(?:(GET|POST|PUT|PATCH|DELETE)\s+)?(\/api\/v1\/[^\s?]*)(?:\?\S*)?$/;

/** A `field` or `field: "value"` span as its parts, or null for a span that is not about a field. */
export function fieldSpan(span) {
  const m = FIELD_SPAN.exec(span);
  if (!m) return null;
  const raw = m[2];
  const quoted = raw !== undefined && /^"[^"]*"$/.test(raw);
  return { path: m[1], value: raw === undefined ? undefined : quoted ? raw.slice(1, -1) : raw, quoted };
}

/** Whether a route (with `{placeholders}`) is one of the OpenAPI document, and with which methods. @returns {string[] | null} */
function methodsOfRoute(spec, route) {
  const canon = (p) => p.replace(/\/$/, '').replace(/\{[^}]*\}/g, '{}');
  const want = canon(route);
  for (const [key, item] of Object.entries(spec.openapi.paths ?? {})) {
    if (canon(key) === want) return Object.keys(item).filter((m) => ['get', 'post', 'put', 'patch', 'delete', 'head'].includes(m)).map((m) => m.toUpperCase());
  }
  return null;
}

/** @param {Table} table the index of a column by the words of its header, or -1 */
function column(table, name) {
  return table.header.findIndex((h) => h.replace(/[`*]/g, '').trim().toLowerCase() === name.toLowerCase());
}

/** @param {Page} page @param {Spec} spec @returns {string[]} */
function checkTables(page, spec) {
  /** @type {string[]} */
  const problems = [];
  const known = knownNames(spec);
  const steps = stepTypes(spec);
  const at = (line) => `${page.name}:${line}`;
  for (const table of page.tables) {
    const { marker } = table;
    if (!marker) continue;
    if (marker.kind === 'fields') {
      const col = column(table, 'Surfmonkey');
      if (col < 0) {
        problems.push(`${at(table.line)}: a table marked "fields" has no column "Surfmonkey" (its columns: ${table.header.join(', ')})`);
        continue;
      }
      if (marker.schemas.length === 0) problems.push(`${at(marker.line)}: "fields" names no schema`);
      const schemas = marker.schemas.filter((name) => {
        if (schemaProperties(spec, name)) return true;
        problems.push(`${at(marker.line)}: there is no schema ${name} in the OpenAPI document`);
        return false;
      });
      for (const row of table.rows) {
        if (row.cells.length !== table.header.length) problems.push(`${at(row.line)}: the row has ${row.cells.length} cells and the header ${table.header.length}`);
        // The names of the vendor are in the columns before "Surfmonkey", every part of a path such as `options.type`.
        const vendor = new Set(row.cells.slice(0, col).flatMap((cell) => codeSpans(cell).flatMap((s) => fieldSpan(s)?.path.split('.') ?? [])));
        for (const [index, cell] of row.cells.entries()) {
          if (index < col) continue;
          for (const span of codeSpans(cell)) {
            const f = fieldSpan(span);
            if (!f) continue;
            if (index === col) {
              for (const schema of schemas) {
                const property = lookupField(spec, schema, f.path);
                if (!property) {
                  problems.push(`${at(row.line)}: \`${f.path}\` is not a field of ${schema}`);
                  continue;
                }
                const values = f.quoted ? enumOf(spec, property) : null;
                if (values && !values.includes(f.value)) problems.push(`${at(row.line)}: "${f.value}" is not a value of ${f.path} in ${schema} (${values.join(', ')})`);
              }
              continue;
            }
            const first = f.path.split('.')[0];
            if (vendor.has(first) || vendor.has(f.path)) continue;
            const hits = schemas.map((schema) => [schema, lookupField(spec, schema, f.path)]).filter(([, p]) => p);
            if (hits.length > 0) {
              for (const [schema, property] of hits) {
                const values = f.quoted ? enumOf(spec, property) : null;
                if (values && !values.includes(f.value)) problems.push(`${at(row.line)}: "${f.value}" is not a value of ${f.path} in ${schema} (${values.join(', ')})`);
              }
              continue;
            }
            if (marker.also.includes(first) || known.has(f.path) || known.has(first)) continue;
            if (f.path.includes('.') && CONFIG_ROOTS.has(first)) continue;
            if (!f.path.includes('.') && /[a-z][A-Z]/.test(f.path)) problems.push(`${at(row.line)}: \`${f.path}\` is not a name that Surfmonkey has (a field, a step, a setting); if it is a name of the vendor, put it in the first column`);
          }
        }
      }
    } else {
      const stepCol = column(table, 'Step');
      const paramCol = column(table, 'Parameters');
      if (stepCol < 0 || paramCol < 0) {
        problems.push(`${at(table.line)}: a table marked "steps" needs the columns "Step" and "Parameters" (its columns: ${table.header.join(', ')})`);
        continue;
      }
      for (const row of table.rows) {
        if (row.cells.length !== table.header.length) problems.push(`${at(row.line)}: the row has ${row.cells.length} cells and the header ${table.header.length}`);
        const types = codeSpans(row.cells[stepCol] ?? '');
        /** @type {Record<string, any>} */
        let params = {};
        for (const type of types) {
          if (!steps.has(type)) {
            problems.push(`${at(row.line)}: \`${type}\` is not a step type`);
            continue;
          }
          const schema = steps.get(type);
          if (schema) Object.assign(params, schemaProperties(spec, schema) ?? {});
        }
        for (const span of codeSpans(row.cells[paramCol] ?? '')) {
          const f = fieldSpan(span);
          if (!f) continue;
          const first = f.path.split('.')[0];
          if (!Object.hasOwn(params, first) && !STEP_COMMON.includes(first)) problems.push(`${at(row.line)}: \`${f.path}\` is not a parameter of ${types.join(' or ')}`);
        }
      }
    }
  }
  return problems;
}

/** @param {Page} page @param {Spec} spec @returns {string[]} */
function checkRoutes(page, spec) {
  /** @type {string[]} */
  const problems = [];
  for (const { line, text } of page.prose) {
    for (const span of codeSpans(text)) {
      const m = ROUTE_SPAN.exec(span);
      if (!m) continue;
      const methods = methodsOfRoute(spec, m[2]);
      if (!methods) problems.push(`${page.name}:${line}: \`${span}\` is not a route of the OpenAPI document`);
      else if (m[1] && !methods.includes(m[1])) problems.push(`${page.name}:${line}: \`${m[2]}\` has no ${m[1]} (it has ${methods.join(', ')})`);
    }
  }
  return problems;
}

/** @param {Page} page @returns {string[]} */
function checkFences(page) {
  /** @type {string[]} */
  const problems = [];
  for (const fence of page.fences) {
    if (SHELLS.has(fence.lang)) {
      const found = VENDOR_MARKERS.find((marker) => fence.body.includes(marker));
      if (found) problems.push(`${page.name}:${fence.line}: a ${fence.lang} block is run against Surfmonkey, and this one names ${found}; a vendor's request is a \`text\` block with a title`);
    } else if (fence.lang === 'text' && fence.title) {
      const found = SURFMONKEY_MARKERS.find((marker) => fence.body.includes(marker));
      if (found) problems.push(`${page.name}:${fence.line}: the block "${fence.title}" shows a vendor's request, and names ${found}`);
    }
  }
  return problems;
}

/** The shape that every page of a product has. @param {Page} page @param {string} text */
function checkProductPage(page, text) {
  /** @type {string[]} */
  const problems = [];
  if (!new RegExp(`^:::note\\[Checked in (${MONTHS}) \\d{4}\\]$`, 'm').test(text)) problems.push(`${page.name}: it has no note \`:::note[Checked in <Month> <Year>]\` that says when the vendor's side was checked`);
  const docs = text.split(/^## Vendor documentation\s*$/m)[1];
  if (docs === undefined) problems.push(`${page.name}: it has no "## Vendor documentation" section`);
  else if (!/\]\(https?:\/\/[^)\s]+\)/.test(docs)) problems.push(`${page.name}: "Vendor documentation" links to no page of the vendor`);
  if (!/^sidebar:\s*\n\s+order:\s*\d+\s*$/m.test(page.frontMatter)) problems.push(`${page.name}: its front matter has no sidebar order`);
  if (!/^title: From /m.test(page.frontMatter)) problems.push(`${page.name}: its title should start with "From "`);
  return problems;
}

/**
 * Everything wrong with the pages of a directory.
 *
 * @param {Record<string, string>} files the text of each page by its file name
 * @param {Spec} spec
 * @returns {{ problems: string[], pages: Page[] }}
 */
export function checkPages(files, spec) {
  /** @type {string[]} */
  const problems = [];
  const pages = Object.entries(files).map(([name, text]) => parsePage(text, name));
  const orders = new Map();
  for (const page of pages) {
    for (const s of page.stray) problems.push(`${page.name}:${s.line}: ${s.text}`);
    problems.push(...checkTables(page, spec), ...checkRoutes(page, spec), ...checkFences(page));
    if (page.name === 'index.md') continue;
    problems.push(...checkProductPage(page, files[page.name]));
    const order = /^sidebar:\s*\n\s+order:\s*(\d+)/m.exec(page.frontMatter)?.[1];
    if (order) {
      if (orders.has(order)) problems.push(`${page.name}: its sidebar order ${order} is also ${orders.get(order)}'s`);
      orders.set(order, page.name);
    }
  }
  const index = files['index.md'];
  if (index === undefined) {
    problems.push('index.md: the section has no index page');
  } else {
    for (const name of Object.keys(files)) {
      if (name === 'index.md') continue;
      const slug = name.replace(/\.md$/, '');
      if (!index.includes(`](/migrating/${slug}/)`)) problems.push(`index.md: it does not link to /migrating/${slug}/`);
    }
  }
  return { problems, pages };
}

/** The pages of a directory, by file name. @returns {Record<string, string>} */
export function readPages(dir = PAGES_DIR) {
  return Object.fromEntries(
    readdirSync(dir)
      .filter((name) => name.endsWith('.md'))
      .sort()
      .map((name) => [name, readFileSync(path.join(dir, name), 'utf8')]),
  );
}

/** One line for each table that is held to the schemas. @returns {string[]} */
export function describeTables(pages) {
  return pages.flatMap((page) =>
    page.tables
      .filter((t) => t.marker)
      .map((t) => `${page.name}:${t.line}\t${t.marker.kind === 'steps' ? 'steps' : `fields ${t.marker.schemas.join(', ')}`}\t${t.rows.length} rows`),
  );
}

async function main(args) {
  if (!existsSync(PAGES_DIR)) {
    console.error(`migrating: there is no ${path.relative(process.cwd(), PAGES_DIR)}`);
    return 2;
  }
  const { problems, pages } = checkPages(readPages(), readSpec());
  if (args.includes('--list')) for (const line of describeTables(pages)) console.log(line);
  if (problems.length > 0) {
    console.error(`migrating: ${problems.length} problem${problems.length === 1 ? '' : 's'} in the pages of src/content/docs/migrating:\n  ${problems.join('\n  ')}`);
    return 1;
  }
  console.log(`migrating: ${pages.length} pages, ${pages.reduce((n, p) => n + p.tables.filter((t) => t.marker).length, 0)} tables held to the schemas, and nothing wrong with them`);
  return 0;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  main(process.argv.slice(2)).then(
    (code) => process.exit(code),
    (error) => {
      console.error(`migrating: ${error.stack ?? error}`);
      process.exit(2);
    },
  );
}
