import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import * as adr from './adr.mjs';

const script = fileURLToPath(new URL('./adr.mjs', import.meta.url));
const cleanups = [];
test.after(() => cleanups.forEach((dir) => rmSync(dir, { recursive: true, force: true })));

/** A small repository on disk: the files by their path from its root. */
function tree(files) {
  const root = mkdtempSync(path.join(os.tmpdir(), 'adr-test-'));
  cleanups.push(root);
  for (const [name, text] of Object.entries(files)) {
    const file = path.join(root, name);
    mkdirSync(path.dirname(file), { recursive: true });
    writeFileSync(file, text);
  }
  return adr.places(root);
}

/** The text of a record that is right; `extra` changes what is said, `drop` lists the lines to leave out. */
function recordText(number = 1, extra = {}) {
  const o = { title: 'Use a thing', status: 'Accepted', date: '2026-11-28', topic: 'The thing', summary: 'The thing is used.', ...extra };
  const lines = [
    `# ${String(number).padStart(4, '0')}. ${o.title}`,
    '',
    `- **Status:** ${o.status}`,
    `- **Date:** ${o.date}`,
    `- **Topic:** ${o.topic}`,
    `- **Summary:** ${o.summary}`,
    ...(o.supersedes ? [`- **Supersedes:** ${o.supersedes}`] : []),
    '',
    '## Context',
    '',
    'Why.',
    '',
    '## Decision',
    '',
    'What.',
    '',
    '## Alternatives',
    '',
    '- Other.',
    '',
    '## Consequences',
    '',
    '- Cost.',
    '',
    ...(o.links ? ['## Links', '', ...o.links.map((l) => `- ${l}`), ''] : []),
  ];
  return lines.join('\n');
}

const parse = (text, file = '0001-use-a-thing.md') => adr.parseRecord(file, text);

test('a record is read: its number, title, fields, sections and what it replaces', () => {
  const r = parse(recordText(7, { supersedes: '0003, 0004', links: ['[x](https://example.com/)'] }), '0007-use-a-thing.md');
  assert.deepEqual(r.problems, []);
  assert.equal(r.number, 7);
  assert.equal(r.title, 'Use a thing');
  assert.equal(r.heading, '0007. Use a thing');
  assert.equal(r.status, 'Accepted');
  assert.deepEqual(r.supersedes, [3, 4]);
  assert.equal(r.fields.Topic, 'The thing');
  assert.deepEqual(r.sections, ['Context', 'Decision', 'Alternatives', 'Consequences', 'Links']);
  assert.equal(parse(recordText(1, { status: 'Superseded by 0002' })).supersededBy, 2);
});

test('what is wrong with a record is said, and where', () => {
  const cases = [
    ['a file that is not named like a record', () => parse(recordText(), 'notes.md'), /notes\.md: is not named NNNN-name\.md/],
    ['a first line that is not the heading', () => parse(`Title\n${recordText()}`), /the first line has to be "# NNNN\. Title"/],
    ['a heading with another number than the file', () => parse(recordText(2)), /the heading says 0002 and the file name 0001/],
    ['a title with a bar', () => parse(recordText(1, { title: 'A | B' })), /title has a "\|"/],
    ['a missing field', () => parse(recordText().replace(/- \*\*Topic:\*\*.*\n/, '')), /has no Topic field/],
    ['a field that does not exist', () => parse(recordText().replace('- **Topic:**', '- **Owner:**')), /"Owner" is not a field/],
    ['a field twice', () => parse(recordText().replace('- **Topic:** The thing', '- **Topic:** The thing\n- **Topic:** Again')), /"Topic" is there twice/],
    ['a field that is not written as one', () => parse(recordText().replace('- **Date:** 2026-11-28', '- Date: 2026-11-28')), /a field has to be written "- \*\*Key:\*\* value"/],
    ['a status that does not exist', () => parse(recordText(1, { status: 'Done' })), /the status "Done" is not one of/],
    ['a status of superseding without a number', () => parse(recordText(1, { status: 'Superseded by me' })), /is not one of/],
    ['a date that is not a day', () => parse(recordText(1, { date: '2026-02-30' })), /the date "2026-02-30" is not a day/],
    ['a date written another way', () => parse(recordText(1, { date: '28 Nov 2026' })), /is not a day written YYYY-MM-DD/],
    ['a summary with a bar', () => parse(recordText(1, { summary: 'a | b' })), /summary has a "\|"/],
    ['a summary that is too long', () => parse(recordText(1, { summary: 'x'.repeat(301) })), /the summary is 301 characters/],
    ['a Supersedes that is not numbers', () => parse(recordText(1, { supersedes: 'the old one' })), /Supersedes is a record number/],
    ['a missing section', () => parse(recordText().replace('## Alternatives\n\n- Other.\n\n', '')), /the sections are "Context", "Decision", "Consequences"/],
    ['sections in the wrong order', () => parse(recordText().replace('## Decision', '## Zzz').replace('## Alternatives', '## Decision').replace('## Zzz', '## Alternatives')), /have to be "Context", "Decision", "Alternatives", "Consequences"/],
    ['a section that is not one of them', () => parse(`${recordText()}\n## Notes\n\nx\n`), /the sections are .*"Notes"/],
    ['links that are not last', () => parse(recordText(1, { links: ['[x](https://example.com/)'] }).replace('## Links', '## Links\n\nx\n\n## Consequences')), /the sections are/],
    ['an empty section', () => parse(recordText().replace('## Context\n\nWhy.\n', '## Context\n')), /the section "Context" is empty/],
    ['text before the first section', () => parse(recordText().replace('## Context', 'Some words.\n\n## Context')), /has text between its fields and its first section, "Context"/],
    ['a second heading of the first level', () => parse(recordText().replace('What.', '# Another\n\nWhat.')), /has a second level-one heading/],
  ];
  for (const [what, run, expected] of cases) {
    const { problems } = run();
    assert.ok(problems.some((p) => expected.test(p)), `${what}: ${expected} is not in ${JSON.stringify(problems)}`);
  }
  assert.match(parse(recordText().replace('- **Date:** 2026-11-28', '- **Date:** soon')).problems[0], /^0001-use-a-thing\.md: the date/);
  assert.match(parse(recordText().replace('- **Date:** 2026-11-28', '- Date: x')).problems[0], /^0001-use-a-thing\.md:\d+: a field/);
});

test('the sections of a record may hold code with headings in it', () => {
  const text = recordText().replace('What.', 'What.\n\n```md\n# Not a heading\n## Not a section\n```');
  assert.deepEqual(parse(text).problems, []);
});

test('records are numbered from 0001 in order, each once, and the files of one tree are read', () => {
  const ctx = tree({
    'docs/adr/0001-a.md': recordText(1),
    'docs/adr/0003-c.md': recordText(3),
    'docs/adr/0003-d.md': recordText(3),
    'docs/adr/README.md': '# R\n',
    'docs/adr/template.md': '# T\n',
    'docs/adr/diagram.png': 'x',
  });
  const records = adr.readRecords(ctx);
  assert.deepEqual(records.map((r) => r.file), ['0001-a.md', '0003-c.md', '0003-d.md']);
  const problems = adr.checkRecords(records, ctx);
  assert.ok(problems.some((p) => /0003-d\.md: the number 0003 is also 0003-c\.md's/.test(p)), problems.join('\n'));
  assert.ok(problems.some((p) => /0003-c\.md: the records are numbered in order from 0001 and 0002 is missing/.test(p)), problems.join('\n'));
  const fine = tree({ 'docs/adr/0001-a.md': recordText(1), 'docs/adr/0002-b.md': recordText(2) });
  assert.deepEqual(adr.checkRecords(adr.readRecords(fine), fine), []);
});

test('a record that is superseded and the one that supersedes it have to say so both ways', () => {
  const check = (files) => {
    const ctx = tree(files);
    return adr.checkRecords(adr.readRecords(ctx), ctx);
  };
  assert.deepEqual(
    check({ 'docs/adr/0001-a.md': recordText(1, { status: 'Superseded by 0002' }), 'docs/adr/0002-b.md': recordText(2, { supersedes: '0001' }) }),
    [],
  );
  const oneWay = check({ 'docs/adr/0001-a.md': recordText(1, { status: 'Superseded by 0002' }), 'docs/adr/0002-b.md': recordText(2) });
  assert.match(oneWay.join('\n'), /0001-a\.md: is superseded by 0002-b\.md, which does not say "Supersedes: 0001"/);
  const other = check({ 'docs/adr/0001-a.md': recordText(1), 'docs/adr/0002-b.md': recordText(2, { supersedes: '0001' }) });
  assert.match(other.join('\n'), /0002-b\.md: supersedes 0001-a\.md, whose status is "Accepted" and not "Superseded by 0002"/);
  const nobody = check({ 'docs/adr/0001-a.md': recordText(1, { status: 'Superseded by 0009' }) });
  assert.match(nobody.join('\n'), /is superseded by 0009, which is not a record/);
  const itself = check({ 'docs/adr/0001-a.md': recordText(1, { status: 'Superseded by 0001', supersedes: '0001' }) });
  assert.match(itself.join('\n'), /is superseded by itself/);
  assert.match(itself.join('\n'), /supersedes itself/);
  const missing = check({ 'docs/adr/0001-a.md': recordText(1, { supersedes: '0007' }) });
  assert.match(missing.join('\n'), /supersedes 0007, which is not a record/);
});

const page = ['---', 'title: A page', '---', '', '## First part', '', 'text', '', '## First part', '', '### The `Code` thing', '', '```md', '# not a heading', '```', '', '## With closing marks ##', ''].join('\n');

test('the headings of a page are the ids that the site gives them', () => {
  const ids = adr.anchorsOf(page);
  assert.deepEqual([...ids].sort(), ['first-part', 'first-part-1', 'the-code-thing', 'with-closing-marks'].sort());
  assert.ok(!ids.has('not-a-heading') && !ids.has('a-page'));
});

test('links are found in prose and not in code', () => {
  const text = ['A [link](a.md) and `[not](b.md)` here.', '', '```sh', 'echo "[no](c.md)"', '```', '', '~~~', '[no](d.md)', '~~~', '[last](e.md#x)'].join('\n');
  assert.deepEqual(adr.linksOf(text), [
    { target: 'a.md', line: 1 },
    { target: 'e.md#x', line: 10 },
  ]);
});

test('a link of a record has to reach a file, a directory or a heading that is there', () => {
  const ctx = tree({
    'docs/adr/0001-a.md': recordText(1),
    'docs/adr/0002-b.md': recordText(2),
    'docs/src/content/docs/concepts/page.md': page,
    'internal/jobs/doc.go': 'package jobs\n',
  });
  const own = '## Own heading\n\n';
  const cases = [
    ['https://example.com/a#b', null],
    ['mailto:someone@example.com', null],
    ['../src/content/docs/concepts/page.md', null],
    ['../src/content/docs/concepts/page.md#first-part', null],
    ['../src/content/docs/concepts/page.md#first-part-1', null],
    ['../src/content/docs/concepts/page.md#the-code-thing', null],
    ['../src/content/docs/concepts/page.md#nope', /"\.\.\/src\/content\/docs\/concepts\/page\.md#nope" is a heading that docs\/src\/content\/docs\/concepts\/page\.md does not have/],
    ['../src/content/docs/concepts/missing.md', /is not a file or a directory of the repository/],
    ['../../internal/jobs/', null],
    ['../../internal/jobs/doc.go', null],
    ['../../internal/jobs/doc.go#x', /what it points at is not a Markdown file/],
    ['../../internal/nothing/', /is not a file or a directory of the repository/],
    ['0002-b.md', null],
    ['0009-z.md', /is not a file or a directory of the repository/],
    ['/concepts/page/', /starts with "\/": it works on the site and not on GitHub/],
    ['../../../elsewhere.md', /leaves the repository/],
    ['#own-heading', null],
    ['#missing', /is a heading that this file does not have/],
    ['%E0%A4%A', /is not a valid address/],
  ];
  for (const [target, expected] of cases) {
    const problems = adr.checkLinks('0001-a.md', `${own}[x](${target})\n`, ctx);
    if (expected === null) assert.deepEqual(problems, [], target);
    else {
      assert.equal(problems.length, 1, `${target}: ${JSON.stringify(problems)}`);
      assert.match(problems[0], expected, target);
      assert.match(problems[0], /^0001-a\.md:3: /, 'the problem says the line');
    }
  }
});

test('a link of a record becomes a link of the site, or of the repository on GitHub', () => {
  const ctx = tree({
    'docs/adr/0001-a.md': recordText(1),
    'docs/adr/README.md': '# R\n',
    'docs/adr/template.md': '# T\n',
    'docs/src/content/docs/concepts/page.md': page,
    'docs/src/content/docs/concepts/index.md': '# i\n',
    'docs/src/content/docs/index.mdx': '# home\n',
    'internal/jobs/doc.go': 'package jobs\n',
    'Makefile': 'all:\n',
  });
  const github = 'https://github.com/newfoundcodes/surfmonkey';
  const cases = [
    ['../src/content/docs/concepts/page.md#first-part', '/concepts/page/#first-part'],
    ['../src/content/docs/concepts/index.md', '/concepts/'],
    ['../src/content/docs/index.mdx', '/'],
    ['0001-a.md', '/concepts/decisions/0001-a/'],
    ['0001-a.md#context', '/concepts/decisions/0001-a/#context'],
    ['README.md', '/concepts/decisions/'],
    ['template.md', `${github}/blob/main/docs/adr/template.md`],
    ['../../internal/jobs/', `${github}/tree/main/internal/jobs`],
    ['../../internal/jobs', `${github}/tree/main/internal/jobs`],
    ['../../internal/jobs/doc.go', `${github}/blob/main/internal/jobs/doc.go`],
    ['../../Makefile', `${github}/blob/main/Makefile`],
    ['https://example.com/x', 'https://example.com/x'],
    ['#section', '#section'],
    ['/already/a/site/link/', '/already/a/site/link/'],
  ];
  for (const [from, to] of cases) assert.equal(adr.siteTarget(from, ctx), to, from);

  const text = ['See [a](0001-a.md) and `[b](0001-a.md)`.', '', '```md', '[c](0001-a.md)', '```', '[d](../../Makefile)'].join('\n');
  assert.equal(
    adr.forSite(text, ctx),
    ['See [a](/concepts/decisions/0001-a/) and `[b](0001-a.md)`.', '', '```md', '[c](0001-a.md)', '```', `[d](${github}/blob/main/Makefile)`].join('\n'),
  );
});

test('the index is a table with a row for each record, kept between the markers of the README', () => {
  const records = [
    parse(recordText(1, { title: 'Use a thing', topic: 'A thing', summary: 'It is used.' }), '0001-use-a-thing.md'),
    parse(recordText(2, { title: 'Drop it', status: 'Rejected', topic: 'Dropping', summary: 'It is not.' }), '0002-drop-it.md'),
  ];
  const table = adr.indexTable(records);
  assert.equal(
    table,
    [
      '| Record | Topic | Status | What was decided |',
      '| --- | --- | --- | --- |',
      '| [0001. Use a thing](0001-use-a-thing.md) | A thing | Accepted | It is used. |',
      '| [0002. Drop it](0002-drop-it.md) | Dropping | Rejected | It is not. |',
    ].join('\n'),
  );
  const readme = `# R\n\nAbout.\n\n${adr.INDEX_START}\nold\n${adr.INDEX_END}\n\nMore.\n`;
  const made = adr.withIndex(readme, records);
  assert.equal(made, `# R\n\nAbout.\n\n${adr.INDEX_START}\n${table}\n${adr.INDEX_END}\n\nMore.\n`);
  assert.equal(adr.withIndex(made, records), made, 'writing the index twice changes nothing');
  assert.equal(adr.withIndex('# R\n', records), null);
  assert.equal(adr.withIndex(`${adr.INDEX_END}\n${adr.INDEX_START}\n`, records), null, 'the end before the start is not a block');
  assert.equal(adr.withIndex(readme.replace(/\n/g, '\r\n'), records), made, 'line endings do not matter');
});

test('what is wrong with the directory as a whole, including the README and the template', () => {
  const files = {
    'docs/adr/0001-a.md': recordText(1),
    'docs/adr/template.md': `# T\n\n[x](../../internal/missing/)\n`,
  };
  const records = [parse(recordText(1), '0001-a.md')];
  const ok = `# R\n\n${adr.INDEX_START}\n${adr.indexTable(records)}\n${adr.INDEX_END}\n`;
  let ctx = tree({ ...files, 'docs/adr/README.md': ok, 'internal/other/x.go': '' });
  let { problems } = adr.problemsOf(ctx);
  assert.deepEqual(problems, ['template.md:3: "../../internal/missing/" is not a file or a directory of the repository']);

  ctx = tree({ ...files, 'docs/adr/README.md': ok.replace('Accepted', 'Proposed') });
  problems = adr.problemsOf(ctx).problems;
  assert.ok(problems.includes('README.md: the table of the records is out of date: run node scripts/adr.mjs --write-index'), problems.join('\n'));

  ctx = tree({ ...files, 'docs/adr/README.md': '# R\n\n[gone](nowhere.md)\n' });
  problems = adr.problemsOf(ctx).problems;
  assert.ok(problems.some((p) => /README\.md: has no <!-- adr-index:start --> and <!-- adr-index:end -->/.test(p)));
  assert.ok(problems.some((p) => /README\.md:3: "nowhere\.md" is not a file/.test(p)));

  ctx = tree(files);
  assert.ok(adr.problemsOf(ctx).problems.includes('README.md: is missing'));
});

test('the page of a record has the front matter of the site and the links of the site', () => {
  const ctx = tree({
    'docs/adr/0001-a.md': recordText(1),
    'docs/src/content/docs/concepts/page.md': page,
  });
  const record = parse(
    recordText(4, { title: 'Say "no" to it', topic: 'No', summary: 'He said "no", and meant it.', links: ['[page](../src/content/docs/concepts/page.md#first-part)', '[one](0001-a.md)'] }),
    '0004-say-no.md',
  );
  const text = adr.recordPage(record, ctx);
  const [, front, body] = /^---\n([\s\S]*?)\n---\n\n([\s\S]*)$/.exec(text);
  assert.equal(
    front,
    [
      'title: "0004. Say \\"no\\" to it"',
      'description: "He said \\"no\\", and meant it."',
      'editUrl: "https://github.com/newfoundcodes/surfmonkey/edit/main/docs/adr/0004-say-no.md"',
      'sidebar:',
      '  label: "0004 · No"',
      `  order: ${adr.FIRST_ORDER + 4}`,
      'keywords: ["architecture decision record", "adr", "no"]',
    ].join('\n'),
  );
  assert.ok(body.startsWith('- **Status:** Accepted\n- **Date:** 2026-11-28\n\n## Context'), 'the status and the date stay, and the title, the topic and the summary are said elsewhere on the page');
  assert.ok(!/^# /m.test(body) && !/\*\*(Topic|Summary):\*\*/.test(body));
  assert.match(body, /- \[page\]\(\/concepts\/page\/#first-part\)\n- \[one\]\(\/concepts\/decisions\/0001-a\/\)\n$/);
  assert.ok(text.endsWith('\n') && !text.endsWith('\n\n'));
});

test('the index page is the README with the table of the records, in the sidebar before them', () => {
  const ctx = tree({ 'docs/adr/0001-a.md': recordText(1), 'docs/adr/template.md': '# T\n' });
  const records = adr.readRecords(ctx);
  const readme = `# Records\n\nBegin with [the template](template.md).\n\n${adr.INDEX_START}\nstale\n${adr.INDEX_END}\n`;
  const text = adr.indexPage(readme, records, ctx);
  assert.match(text, /^---\ntitle: "Architecture decision records"\ndescription: "Why Surfmonkey is the way it is: 1 recorded decision, each with its context, /);
  assert.match(text, new RegExp(`\\nsidebar:\\n  label: "Overview"\\n  order: ${adr.FIRST_ORDER}\\n`));
  assert.match(text, /editUrl: "https:\/\/github\.com\/newfoundcodes\/surfmonkey\/edit\/main\/docs\/adr\/README\.md"/);
  assert.ok(!/^# Records/m.test(text) && !/stale/.test(text));
  assert.ok(text.includes('| [0001. Use a thing](/concepts/decisions/0001-a/) | The thing | Accepted | The thing is used. |'));
  assert.ok(text.includes('[the template](https://github.com/newfoundcodes/surfmonkey/blob/main/docs/adr/template.md)'));
});

test('the pages are written into the section, and what an earlier run wrote is gone', async () => {
  const ctx = tree({
    'docs/adr/0001-a.md': recordText(1),
    'docs/adr/0002-b.md': recordText(2),
    'docs/adr/README.md': `# R\n\n${adr.INDEX_START}\n${adr.INDEX_END}\n`,
    'docs/src/content/docs/concepts/decisions/0009-old.md': 'stale\n',
  });
  const names = await adr.writePages(readFileSync(path.join(ctx.adr, 'README.md'), 'utf8'), adr.readRecords(ctx), ctx);
  assert.deepEqual(names.sort(), ['0001-a.md', '0002-b.md', 'index.md']);
  assert.ok(!existsSync(path.join(ctx.out, '0009-old.md')));
  for (const name of names) assert.match(readFileSync(path.join(ctx.out, name), 'utf8'), /^---\ntitle: /);
  assert.equal(
    readFileSync(path.join(ctx.out, '.gitignore'), 'utf8'),
    '# Generated by scripts/adr.mjs from docs/adr/: nothing here is written by hand.\n*\n!.gitignore\n',
    'one pattern, so that a new record does not change a committed file',
  );
});

test('the command says what it does and what it will not', () => {
  const run = (...args) => spawnSync(process.execPath, [script, ...args], { encoding: 'utf8' });
  const bad = run('--bogus');
  assert.equal(bad.status, 2);
  assert.match(bad.stderr, /unknown argument --bogus/);
  const check = run('--check');
  assert.equal(check.status, 0, check.stderr);
  assert.match(check.stdout, /records, and nothing wrong with them/);
  const list = run('--list');
  assert.equal(list.status, 0, list.stderr);
  assert.match(list.stdout, /^0001\tAccepted\t\d{4}-\d{2}-\d{2}\tEmbed Chromium/m);
});

test('the records of the repository are right, and the Concepts pages lead to every one of them', () => {
  const { records, problems } = adr.problemsOf();
  assert.deepEqual(problems, []);
  assert.ok(records.length >= 4, 'the first four records are the ones the roadmap asked for');
  const topics = records.slice(0, 4).map((r) => r.fields.Topic);
  assert.deepEqual(topics, ['Embedded browser', 'Headless shell or Chrome', 'SSE or WebSocket', 'In-memory jobs']);
  const architecture = readFileSync(path.join(adr.REAL.content, 'concepts', 'architecture.md'), 'utf8');
  assert.ok(architecture.includes('(/concepts/decisions/)'), 'the architecture page links the index');
  for (const r of records) {
    assert.ok(architecture.includes(`(/concepts/decisions/${r.slug}/)`), `the architecture page does not link ${r.file}`);
  }
});
