import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import * as migrating from './migrating.mjs';

const script = fileURLToPath(new URL('./migrating.mjs', import.meta.url));

/** A small OpenAPI document and list of steps: enough to hold a table to. */
const spec = {
  openapi: {
    paths: {
      '/api/v1/screenshot': { get: {}, post: {} },
      '/api/v1/sessions/{sessionId}/cdp': { post: {} },
      '/api/v1/jobs/{jobId}': { get: {}, delete: {} },
    },
    components: {
      schemas: {
        Viewport: { type: 'object', properties: { width: { type: 'integer' }, mobile: { type: 'boolean' } } },
        Cookie: { type: 'object', properties: { name: { type: 'string' }, sameSite: { type: 'string', enum: ['Strict', 'Lax', 'None'] } } },
        Common: {
          type: 'object',
          properties: {
            url: { type: 'string' },
            viewport: { allOf: [{ $ref: '#/components/schemas/Viewport' }] },
            cookies: { type: 'array', items: { $ref: '#/components/schemas/Cookie' } },
            waitUntil: { type: 'string', enum: ['load', 'networkidle'] },
          },
        },
        ShotRequest: {
          allOf: [{ $ref: '#/components/schemas/Common' }],
          properties: { format: { type: 'string', enum: ['png', 'jpeg'] }, fullPage: { type: 'boolean' } },
        },
        PdfRequest: {
          allOf: [{ $ref: '#/components/schemas/Common' }],
          properties: { format: { type: 'string', enum: ['A4', 'Letter'] }, landscape: { type: 'boolean' } },
        },
        ClickOptions: { type: 'object', properties: { selector: { type: 'string' }, button: { type: 'string' } } },
      },
    },
  },
  reference: { actions: [{ type: 'click', paramsSchema: 'ClickOptions' }, { type: 'cookies' }] },
  config: { type: 'object', properties: { server: { type: 'object', properties: { requestTimeout: { type: 'string' } } } } },
};

const INDEX = `---
title: Migrating
sidebar:
  order: 1
---

Start with [From Acme](/migrating/acme/). \`POST /api/v1/screenshot\` makes a picture.
`;

const ACME = `---
title: From Acme
description: A page.
sidebar:
  order: 2
---

:::note[Checked in November 2026]
Checked.
:::

\`\`\`text title="Acme"
curl https://api.acme.example/shot
\`\`\`

\`\`\`sh
curl -X POST localhost:9876/api/v1/screenshot -d '{}'
\`\`\`

<!-- fields: ShotRequest, PdfRequest -->
| Acme | Surfmonkey | Notes |
| --- | --- | --- |
| \`wait\` | \`waitUntil\` | \`networkidle\` is \`waitUntil: "networkidle"\`; the timeout is \`requestTimeout\`. |
| \`size\`, with \`isMobile\` | \`viewport.width\` | \`isMobile\` is \`viewport.mobile\`. |
| \`cookie\` | \`cookies\` | \`cookies.sameSite: "Lax"\` and \`cookies.name\`. |

<!-- steps -->
| Library | Step | Parameters |
| --- | --- | --- |
| \`page.click()\` | \`click\` | \`selector\`, \`button\`, \`optional\` |
| \`page.cookies()\` | \`cookies\` | |

Call \`GET /api/v1/jobs/{jobId}\` or \`POST /api/v1/sessions/{sessionId}/cdp\`.

## Vendor documentation

- [Acme docs](https://acme.example/docs)
`;

/** The two pages of a section that is right; \`change\` rewrites the text of the product page. */
function pages(change = (text) => text, index = INDEX) {
  return { 'index.md': index, 'acme.md': change(ACME) };
}

const problems = (files) => migrating.checkPages(files, spec).problems;

/** What goes wrong with the pages when one thing in the product page is changed. */
function breaks(from, to, fileText = ACME) {
  assert.ok(fileText.includes(from), `the test page does not say ${from}`);
  return problems(pages((text) => text.replace(from, to)));
}

test('splitCells reads the cells of a row, whatever is in them', () => {
  assert.deepEqual(migrating.splitCells('| a | b |'), ['a', 'b']);
  assert.deepEqual(migrating.splitCells('a | b'), ['a', 'b']);
  assert.deepEqual(migrating.splitCells('| `a | b` | c |'), ['`a | b`', 'c']);
  assert.deepEqual(migrating.splitCells('| a \\| b | c |'), ['a | b', 'c']);
  assert.deepEqual(migrating.splitCells('| a | |'), ['a', '']);
});

test('codeSpans and fieldSpan tell a field from anything else in code', () => {
  assert.deepEqual(migrating.codeSpans('`a` and `b c` but not ``'), ['a', 'b c']);
  assert.deepEqual(migrating.fieldSpan('viewport.width'), { path: 'viewport.width', value: undefined, quoted: false });
  assert.deepEqual(migrating.fieldSpan('format: "jpeg"'), { path: 'format', value: 'jpeg', quoted: true });
  assert.deepEqual(migrating.fieldSpan('scale: 2'), { path: 'scale', value: '2', quoted: false });
  for (const span of ['{ "x": 1 }', 'text=Add to cart', 'X-API-Key', 'POST /api/v1/pdf', '"1,2"', 'page.goto()', 'a b']) assert.equal(migrating.fieldSpan(span), null, span);
});

test('lookupField follows references, allOf, arrays and nested objects', () => {
  assert.ok(migrating.lookupField(spec, 'ShotRequest', 'url'), 'a field of a part');
  assert.ok(migrating.lookupField(spec, 'ShotRequest', 'format'), 'a field of its own');
  assert.ok(migrating.lookupField(spec, 'ShotRequest', 'viewport.mobile'), 'nested through allOf');
  assert.ok(migrating.lookupField(spec, 'ShotRequest', 'cookies.sameSite'), 'through the items of an array');
  assert.equal(migrating.lookupField(spec, 'ShotRequest', 'viewport.height'), null);
  assert.equal(migrating.lookupField(spec, 'ShotRequest', 'landscape'), null, 'a field of the other schema');
  assert.equal(migrating.lookupField(spec, 'NoSuch', 'url'), null);
  assert.equal(migrating.lookupField(spec, 'ShotRequest', 'toString'), null, 'what every object has is not a field');
});

test('parsePage finds tables, markers, code blocks and what is left over', () => {
  const page = migrating.parsePage(ACME, 'acme.md');
  assert.equal(page.tables.length, 2);
  assert.deepEqual(page.tables[0].marker, { kind: 'fields', schemas: ['ShotRequest', 'PdfRequest'], also: [], line: page.tables[0].marker.line });
  assert.equal(page.tables[1].marker.kind, 'steps');
  assert.deepEqual(page.tables[0].header, ['Acme', 'Surfmonkey', 'Notes']);
  assert.equal(page.tables[0].rows.length, 3);
  assert.deepEqual(page.fences.map((f) => [f.lang, f.title]), [['text', 'Acme'], ['sh', '']]);
  assert.deepEqual(page.stray, []);
  assert.ok(page.prose.some((l) => l.text.includes('GET /api/v1/jobs')), 'the prose outside code blocks');
  assert.ok(!page.prose.some((l) => l.text.includes('curl')), 'and nothing from the blocks');

  const also = migrating.parsePage('<!-- fields: A, B; also: x, y -->\n| a | Surfmonkey |\n| --- | --- |\n| 1 | 2 |\n');
  assert.deepEqual(also.tables[0].marker.schemas, ['A', 'B']);
  assert.deepEqual(also.tables[0].marker.also, ['x', 'y']);

  assert.equal(migrating.parsePage('<!-- steps -->\n\nText.\n').stray.length, 1, 'a marker that no table follows');
  assert.equal(migrating.parsePage('<!-- steps -->\n').stray.length, 1, 'a marker at the end');
  assert.equal(migrating.parsePage('<!-- steps -->\n```sh\nx\n```\n').stray.length, 1, 'a marker above a code block');
  assert.equal(migrating.parsePage('| a | b |\n| c | d |\n').stray.length, 1, 'a table with no separator');
});

test('pages that are right pass', () => {
  assert.deepEqual(problems(pages()), []);
});

test('a field of the Surfmonkey column must be a field of every schema of the marker', () => {
  assert.match(breaks('`waitUntil` |', '`waitUntill` |')[0], /acme\.md:\d+: `waitUntill` is not a field of ShotRequest/);
  assert.equal(breaks('`waitUntil` |', '`waitUntill` |').length, 2, 'once for each schema');
  const nested = breaks('`viewport.width`', '`viewport.height`');
  assert.match(nested.join('\n'), /`viewport.height` is not a field of ShotRequest/);
  const only = breaks('`cookies` |', '`landscape` |');
  assert.match(only.join('\n'), /`landscape` is not a field of ShotRequest/);
  assert.doesNotMatch(only.join('\n'), /landscape` is not a field of PdfRequest/, 'it is a field of the other schema');
});

test('a value that is quoted must be one that the field has', () => {
  assert.match(breaks('`waitUntil: "networkidle"`', '`waitUntil: "networkidel"`').join('\n'), /"networkidel" is not a value of waitUntil in ShotRequest \(load, networkidle\)/);
  assert.match(breaks('`cookies.sameSite: "Lax"`', '`cookies.sameSite: "Sometimes"`').join('\n'), /"Sometimes" is not a value of cookies\.sameSite/, 'a field of the items of an array in a note');
  assert.deepEqual(breaks('`cookies.sameSite: "Lax"`', '`cookies.sameSite: Lax`'), [], 'a value without quotes is left alone');
});

test('a note may name the fields, steps and settings that Surfmonkey has, and the vendor names of its row', () => {
  assert.deepEqual(breaks('`isMobile` is', '`isMobile` and `fullPage` and `click` and `server.requestTimeout` are'), []);
  const typo = breaks('`isMobile` is', '`isMobil` is');
  assert.match(typo.join('\n'), /`isMobil` is not a name that Surfmonkey has/);
  assert.deepEqual(breaks('`isMobile` is', '`pageNumber` is'), [`acme.md:${ACME.split('\n').findIndex((l) => l.includes('isMobile` is')) + 1}: \`pageNumber\` is not a name that Surfmonkey has (a field, a step, a setting); if it is a name of the vendor, put it in the first column`]);
  const accepted = pages((text) => text.replace('<!-- fields: ShotRequest, PdfRequest -->', '<!-- fields: ShotRequest, PdfRequest; also: pageNumber -->').replace('`isMobile` is', '`pageNumber` is'));
  assert.deepEqual(problems(accepted), []);
});

test('a table marked as fields needs a column Surfmonkey and a schema that exists', () => {
  assert.match(breaks('| Acme | Surfmonkey | Notes |', '| Acme | Ours | Notes |').join('\n'), /has no column "Surfmonkey"/);
  assert.match(breaks('<!-- fields: ShotRequest, PdfRequest -->', '<!-- fields: ShotRequest, NoSuchRequest -->').join('\n'), /there is no schema NoSuchRequest/);
  assert.match(breaks('<!-- fields: ShotRequest, PdfRequest -->', '<!-- fields: -->').join('\n'), /names no schema/);
});

test('a row with more or fewer cells than its header is a problem', () => {
  assert.match(breaks('| `wait` | `waitUntil` |', '| `wait` | x | `waitUntil` |').join('\n'), /the row has 4 cells and the header 3/);
});

test('steps and their parameters must exist', () => {
  assert.match(breaks('| `page.click()` | `click` |', '| `page.click()` | `clik` |').join('\n'), /`clik` is not a step type/);
  assert.match(breaks('`selector`, `button`, `optional`', '`selector`, `buton`').join('\n'), /`buton` is not a parameter of click/);
  assert.match(breaks('`selector`, `button`, `optional`', '`url`').join('\n'), /`url` is not a parameter of click/);
  assert.match(breaks('<!-- steps -->\n| Library | Step | Parameters |', '<!-- steps -->\n| Library | Do | Parameters |').join('\n'), /needs the columns "Step" and "Parameters"/);
  assert.deepEqual(breaks('`selector`, `button`, `optional`', '`timeout`, `name`'), [], 'what every step has');
  assert.match(breaks('| `page.cookies()` | `cookies` | |', '| `page.cookies()` | `cookies` | `url` |').join('\n'), /`url` is not a parameter of cookies/, 'a step without parameters');
});

test('a span that names a route must name one of the OpenAPI document, with its method', () => {
  assert.match(breaks('`GET /api/v1/jobs/{jobId}`', '`GET /api/v1/job/{jobId}`').join('\n'), /`GET \/api\/v1\/job\/\{jobId\}` is not a route/);
  assert.match(breaks('`GET /api/v1/jobs/{jobId}`', '`PUT /api/v1/jobs/{jobId}`').join('\n'), /`\/api\/v1\/jobs\/\{jobId\}` has no PUT \(it has GET, DELETE\)/);
  assert.deepEqual(breaks('`GET /api/v1/jobs/{jobId}`', '`/api/v1/jobs/{id}`'), [], 'a route with no method, and another name for the placeholder');
  assert.deepEqual(breaks('`GET /api/v1/jobs/{jobId}`', '`/api/v1/screenshot?download=1`'), [], 'a query string is not part of the route');
  assert.deepEqual(breaks('`GET /api/v1/jobs/{jobId}`', '`GET /health`'), [], 'only the routes of the API are looked up');
  assert.match(problems(pages((t) => t, INDEX.replace('/api/v1/screenshot', '/api/v1/shot'))).join('\n'), /index\.md:\d+: `POST \/api\/v1\/shot` is not a route/);
});

test('code blocks that run against Surfmonkey do not name a vendor, and a vendor request does not name Surfmonkey', () => {
  assert.match(breaks("curl -X POST localhost:9876/api/v1/screenshot -d '{}'", 'curl https://api.urlbox.com/v1/render/sync').join('\n'), /a sh block is run against Surfmonkey, and this one names urlbox\.com/);
  assert.match(breaks('curl https://api.acme.example/shot', 'curl localhost:9876/api/v1/screenshot').join('\n'), /the block "Acme" shows a vendor's request, and names localhost:9876/);
  assert.deepEqual(breaks('```text title="Acme"', '```js title="Acme"'), [], 'only text blocks with a title are vendor requests');
});

test('a page of a product says when it was checked, links to the vendor and has its own place', () => {
  assert.match(breaks(':::note[Checked in November 2026]', ':::note[Checked]').join('\n'), /no note .*Checked in <Month> <Year>/);
  assert.match(breaks(':::note[Checked in November 2026]', ':::note[Checked in Brumaire 2026]').join('\n'), /no note/);
  assert.match(breaks('## Vendor documentation', '## Documentation').join('\n'), /no "## Vendor documentation" section/);
  assert.match(breaks('- [Acme docs](https://acme.example/docs)', '- The docs.').join('\n'), /links to no page of the vendor/);
  assert.match(breaks('sidebar:\n  order: 2\n', 'sidebar: {}\n').join('\n'), /no sidebar order/);
  assert.match(breaks('title: From Acme', 'title: Acme').join('\n'), /should start with "From "/);
  const two = { ...pages(), 'beta.md': ACME.replace('From Acme', 'From Beta') };
  assert.match(problems({ ...two, 'index.md': INDEX + '[Beta](/migrating/beta/)' }).join('\n'), /sidebar order 2 is also acme\.md's/);
});

test('every page of a product is linked from the index, and the section has an index', () => {
  assert.match(problems(pages((t) => t, INDEX.replace('/migrating/acme/', '/migrating/other/'))).join('\n'), /index\.md: it does not link to \/migrating\/acme\//);
  assert.match(problems({ 'acme.md': ACME }).join('\n'), /the section has no index page/);
});

test('describeTables lists the tables that are held to the schemas', () => {
  const { pages: parsed } = migrating.checkPages(pages(), spec);
  assert.deepEqual(migrating.describeTables(parsed).map((l) => l.replace(/^acme\.md:\d+\t/, '')), ['fields ShotRequest, PdfRequest\t3 rows', 'steps\t2 rows']);
});

// What the tests above would not notice is a checker that has stopped reading the real documents.
const real = { files: migrating.readPages(), spec: migrating.readSpec() };

test('the pages of the site are right', () => {
  assert.ok(Object.keys(real.files).length >= 6, 'the section has its pages');
  assert.deepEqual(migrating.checkPages(real.files, real.spec).problems, []);
});

test('the real pages hold tables of every kind, and the schemas they name exist', () => {
  const { pages: parsed } = migrating.checkPages(real.files, real.spec);
  const markers = parsed.flatMap((p) => p.tables.filter((t) => t.marker).map((t) => t.marker));
  assert.ok(markers.filter((m) => m.kind === 'fields').length >= 8);
  assert.ok(markers.some((m) => m.kind === 'steps'));
  for (const m of markers) for (const name of m.schemas ?? []) assert.ok(migrating.schemaProperties(real.spec, name), name);
});

/** The real pages with one thing changed, and what the checker says. */
function realBreaks(file, from, to) {
  assert.ok(real.files[file].includes(from), `${file} does not say ${from}`);
  return migrating.checkPages({ ...real.files, [file]: real.files[file].replace(from, to) }, real.spec).problems.join('\n');
}

test('a field of a real table that the server does not have is found', () => {
  assert.match(realBreaks('browserless.md', '| `blockResourceTypes` |', '| `blockResourceType` |'), /`blockResourceType` is not a field of ScreenshotRequest/);
  assert.match(realBreaks('urlbox.md', '| `hideSelectors` |', '| `hideSelector` |'), /`hideSelector` is not a field of ScreenshotRequest/);
  assert.match(realBreaks('gotenberg.md', '| `preferCssPageSize` | `preferCssPageSize` |', '| `preferCssPageSize` | `preferCSSPageSize` |'), /`preferCSSPageSize` is not a field of PDFRequest/);
  assert.match(realBreaks('screenshotone.md', '| `clip` | One object', '| `clipp` | One object'), /`clipp` is not a field of ScreenshotRequest/);
});

test('a value of a real table that the field does not take is found', () => {
  assert.match(realBreaks('screenshotone.md', '`colorScheme: "dark"`', '`colorScheme: "darkish"`'), /"darkish" is not a value of colorScheme in ScreenshotRequest/);
  assert.match(realBreaks('urlbox.md', '`reducedMotion: "reduce"`', '`reducedMotion: "less"`'), /"less" is not a value of reducedMotion/);
});

test('a step or a parameter of the real table that the server does not have is found', () => {
  assert.match(realBreaks('playwright-puppeteer.md', '| `reload` | `waitUntil`, `ignoreCache` |', '| `reloadd` | `waitUntil`, `ignoreCache` |'), /`reloadd` is not a step type/);
  assert.match(realBreaks('playwright-puppeteer.md', '`waitForNavigation` |\n| `page.type()`', '`waitForNavigaton` |\n| `page.type()`'), /`waitForNavigaton` is not a parameter of click/);
});

test('a route of the real pages that the server does not have is found', () => {
  assert.match(realBreaks('urlbox.md', '`POST /api/v1/jobs`', '`POST /api/v1/job`'), /`POST \/api\/v1\/job` is not a route/);
  assert.match(realBreaks('browserless.md', '`GET /api/v1/sessions/{sessionId}/pages/{pageId}/downloads`', '`POST /api/v1/sessions/{sessionId}/pages/{pageId}/downloads`'), /has no POST/);
});

test('the command line passes on the real pages and lists their tables', () => {
  const run = (...args) => spawnSync(process.execPath, [script, ...args], { encoding: 'utf8' });
  const plain = run();
  assert.equal(plain.status, 0, plain.stderr);
  assert.match(plain.stdout, /^migrating: \d+ pages, \d+ tables held to the schemas, and nothing wrong with them$/m);
  const list = run('--list');
  assert.equal(list.status, 0, list.stderr);
  assert.match(list.stdout, /^browserless\.md:\d+\tfields ScreenshotRequest, PDFRequest, ContentRequest\t\d+ rows$/m);
  assert.match(list.stdout, /^playwright-puppeteer\.md:\d+\tsteps\t\d+ rows$/m);
});
