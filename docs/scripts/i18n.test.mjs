import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {
  checkStrings,
  codeBlocks,
  compare,
  digest,
  englishId,
  frontBlock,
  frontField,
  headings,
  inventory,
  isPageLink,
  main,
  markdown,
  siteLinks,
  splitFrontMatter,
  sync,
  withoutComments,
} from './i18n.mjs';

const page = ({ title = 'Guide', description = 'About it.', sidebar = '', extra = '', body = '' } = {}) =>
  `---\ntitle: ${title}\ndescription: ${description}\n${sidebar ? `sidebar:\n  order: ${sidebar}\n` : ''}${extra}---\n\n${body}\n`;

const SH = '```sh title="Run"\ncurl -s localhost:9876/health   # check it\n```';

// ---- reading a page -----------------------------------------------------------------------------------------

test('a page is its front matter and its body, whatever the line endings', () => {
  const { front, body } = splitFrontMatter('---\r\ntitle: A\r\n---\r\n\r\ntext\r\n');
  assert.equal(front, 'title: A');
  assert.equal(body.trim(), 'text');
  assert.deepEqual(splitFrontMatter('no front matter'), { front: '', body: 'no front matter' });
});

test('the fields of the front matter are read as they are written', () => {
  const front = 'title: "Quoted: yes"\ndescription: Plain words.\nsidebar:\n  order: 3\n  label: X\ntemplate: splash\nhero:\n  actions:\n    - text: Go\n      link: /es/x/\nsourceDigest: abc123';
  assert.equal(frontField(front, 'title'), 'Quoted: yes');
  assert.equal(frontField(front, 'description'), 'Plain words.');
  assert.equal(frontField(front, 'sourceDigest'), 'abc123');
  assert.equal(frontField(front, 'nothing'), undefined);
  assert.equal(frontBlock(front, 'sidebar'), 'sidebar:\n  order: 3\n  label: X');
  assert.equal(frontBlock(front, 'template'), 'template: splash');
  assert.match(frontBlock(front, 'hero'), /link: \/es\/x\//);
  assert.equal(frontBlock(front, 'nothing'), undefined);
});

test('code blocks are found with their language, their frame and their code, and nested fences stay inside', () => {
  const body = ['text', '```sh title="A"', 'echo 1', '```', '', '````md', '```sh', 'inner', '```', '````', '~~~json', '{}', '~~~', '```', 'never closed'].join('\n');
  assert.deepEqual(codeBlocks(body), [
    { lang: 'sh', meta: 'title="A"', code: 'echo 1' },
    { lang: 'md', meta: '', code: '```sh\ninner\n```' },
    { lang: 'json', meta: '', code: '{}' },
  ]);
});

test('headings are the lines that start with # outside the code', () => {
  const body = '# One\n\n```sh\n# a comment, not a heading\n```\n\n## Two ##\n### Three\n####### seven is not a heading';
  assert.deepEqual(headings(body), [
    { level: 1, text: 'One' },
    { level: 2, text: 'Two' },
    { level: 3, text: 'Three' },
  ]);
});

test('a translator may change the comments of a block and nothing else of it', () => {
  assert.equal(withoutComments('sh', '# check\ncurl x   # now\n\n# done'), 'curl x');
  assert.equal(withoutComments('sh', '#!/bin/sh\n# note\necho "#not a comment"'), '#!/bin/sh\necho "#not a comment"');
  assert.equal(withoutComments('go', '// A\nx := "http://a"   // B\n'), 'x := "http://a"');
  assert.equal(withoutComments('json', '{"a": 1}\n'), '{"a": 1}');
  assert.equal(withoutComments('text', '# this is output, not a comment\nok'), '# this is output, not a comment\nok');
  assert.notEqual(withoutComments('sh', 'curl a'), withoutComments('sh', 'curl b'));
});

test('the links that start at the root are found in the prose and in the front matter', () => {
  const links = siteLinks('hero:\n  actions:\n    - link: /es/a/\n    - link: https://x.test/', 'See [a](/es/b/) and [c](https://c.test) and [d](//cdn.test/x) and ![i](/img/x.png "t").');
  assert.deepEqual(links, ['/es/b/', '/img/x.png', '/es/a/']);
  assert.equal(isPageLink('/guides/x/#h'), true);
  assert.equal(isPageLink('/openapi.json'), false);
  assert.equal(isPageLink('/img/x.png?v=2'), false);
});

test('a translation is named by the page it translates', () => {
  assert.equal(englishId('es/guides/x'), 'guides/x');
  assert.equal(englishId('es/index'), 'index');
  assert.equal(englishId('es'), 'index');
  assert.equal(englishId('guides/x'), 'guides/x');
});

// ---- comparing a translation with its page ------------------------------------------------------------------

const english = page({ sidebar: 1, body: `## A\n\nText with [a link](/guides/x/) and [the schema](/openapi.json).\n\n${SH}\n\n### B\n` });
const good = (over = {}) =>
  page({
    title: 'Guía',
    description: 'Sobre eso.',
    sidebar: 1,
    extra: `sourceDigest: ${digest(english)}\n`,
    body: `## A\n\nTexto con [un enlace](/es/guides/x/) y [el esquema](/openapi.json).\n\n\`\`\`sh title="Ejecutar"\ncurl -s localhost:9876/health   # compruébalo\n\`\`\`\n\n### B\n`,
    ...over,
  });
const rules = (translation) => compare(english, translation, 'es').map((p) => `${p.severity}:${p.rule}`);

test('a faithful translation has nothing wrong with it', () => {
  assert.deepEqual(compare(english, good(), 'es'), []);
});

test('the front matter must say what the English page says about where the page stands', () => {
  assert.deepEqual(rules(good({ title: '' })), ['error:front-matter']);
  assert.deepEqual(rules(good({ description: '' })), ['error:front-matter']);
  assert.deepEqual(rules(good({ title: 'Guía: primeros pasos' })), ['error:front-matter'], 'a colon in plain text is YAML syntax');
  assert.deepEqual(rules(good({ description: 'Sobre eso # y más' })), ['error:front-matter']);
  assert.deepEqual(rules(good({ description: '"Sobre eso: y más"' })), [], 'in quotes it is text');
  assert.deepEqual(rules(good({ title: '[Guía]' })), ['error:front-matter']);
  assert.deepEqual(rules(good({ sidebar: 2 })), ['error:front-matter']);
  assert.deepEqual(rules(good({ sidebar: '' })), ['error:front-matter']);
  assert.deepEqual(rules(good({ extra: `template: splash\nsourceDigest: ${digest(english)}\n` })), ['error:front-matter']);
});

test('the code of a translation is the code of its page', () => {
  const body = (block) => `## A\n\nTexto con [un enlace](/es/guides/x/).\n\n${block}\n\n### B\n`;
  assert.deepEqual(rules(good({ body: body('') })), ['error:code'], 'a block is missing');
  assert.deepEqual(rules(good({ body: body('```sh\ncurl -s localhost:9876/ready\n```') })), ['error:code'], 'the command changed');
  assert.deepEqual(rules(good({ body: body('```bash\ncurl -s localhost:9876/health\n```') })), ['error:code'], 'the language changed');
  assert.deepEqual(rules(good({ body: body('```sh\ncurl -s localhost:9876/health\n```\n```sh\necho extra\n```') })), ['error:code'], 'a block was added');
  assert.deepEqual(rules(good({ body: body('```sh\n# only comments differ\ncurl -s localhost:9876/health # y\n```') })), [], 'comments are the translator’s');
});

test('a diagram may be relabelled but not dropped', () => {
  const pageWith = (label) => page({ body: `\`\`\`mermaid\nflowchart LR\n  A[${label}] --> B\n\`\`\`\n` });
  assert.deepEqual(compare(pageWith('Start'), pageWith('Inicio'), 'es').map((p) => p.rule), ['stale']);
  assert.deepEqual(compare(pageWith('Start'), page({ body: '' }), 'es').map((p) => p.rule), ['code', 'stale']);
});

test('a section is not dropped, and a link does not leave the language', () => {
  assert.deepEqual(rules(good({ body: '## A\n\nTexto.\n\n```sh title="x"\ncurl -s localhost:9876/health\n```\n' })), ['error:headings']);
  assert.deepEqual(rules(good({ body: good().split('---\n').pop().replace('/es/guides/x/', '/guides/x/') })), ['error:links']);
  const links = compare(english, good({ body: good().split('---\n').pop().replace('/es/guides/x/', '/guides/x/') }), 'es');
  assert.match(links[0].message, /write \/es\/guides\/x\//);
  assert.deepEqual(rules(good()), [], 'a file is the same in every language');
});

test('a translation says which English text it was made from, and is stale when that changes', () => {
  assert.deepEqual(rules(good({ extra: '' })), ['warning:stale']);
  assert.deepEqual(rules(good({ extra: 'sourceDigest: 000000000000\n' })), ['warning:stale']);
  const edited = english.replace('Text with', 'Changed text with');
  assert.deepEqual(compare(edited, good(), 'es').map((p) => `${p.severity}:${p.rule}`), ['warning:stale']);
  const moved = english.replace('order: 1', 'order: 9');
  assert.equal(digest(moved), digest(english), 'where a page stands is not what it says');
  assert.notEqual(digest(english.replace('title: Guide', 'title: Guide!')), digest(english));
});

// ---- the directory -----------------------------------------------------------------------------------------

function docs(files) {
  const dir = mkdtempSync(path.join(os.tmpdir(), 'i18n-'));
  for (const [file, text] of Object.entries(files)) {
    mkdirSync(path.dirname(path.join(dir, file)), { recursive: true });
    writeFileSync(path.join(dir, file), text);
  }
  return dir;
}

test('the inventory tells what is translated, what is not and what has no page to translate', () => {
  const dir = docs({
    'index.mdx': page({ body: 'home\n' }),
    'guides/x.md': english,
    'guides/y.md': page({ body: 'y\n' }),
    'es/index.mdx': page({ body: 'inicio\n' }),
    'es/guides/x.md': good(),
    'es/guides/gone.md': page({ body: 'gone\n' }),
  });
  try {
    const { es } = inventory(dir);
    assert.deepEqual(es.translated, ['es/guides/gone.md'.replace('gone', 'x') && 'es/guides/x.md', 'es/index.mdx'].sort());
    assert.deepEqual(es.missing, ['guides/y.md']);
    assert.deepEqual(es.orphans, ['es/guides/gone.md']);
    assert.equal(es.english, 3);
    assert.deepEqual(
      es.problems.filter((p) => p.severity === 'error').map((p) => [p.file, p.rule]),
      [['es/guides/gone.md', 'orphan']],
    );
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test('recording a digest is written once and does not change what it records', () => {
  const dir = docs({ 'guides/x.md': english, 'es/guides/x.md': good({ extra: '' }) });
  try {
    const first = sync('es/guides/x', dir);
    assert.equal(first.changed, true);
    assert.equal(first.digest, digest(english));
    assert.match(readFileSync(path.join(dir, 'es/guides/x.md'), 'utf8'), new RegExp(`\\nsourceDigest: ${digest(english)}\\n---\\n`));
    assert.equal(sync('es/guides/x', dir).changed, false);
    assert.deepEqual(inventory(dir).es.problems, []);
    assert.throws(() => sync('es/guides/none', dir), /not a page/);
    writeFileSync(path.join(dir, 'es/guides/orphan.md'), page({}));
    assert.throws(() => sync('es/guides/orphan', dir), /translates guides\/orphan/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test('the command line fails on an error and, with --strict, on a warning', () => {
  const dir = docs({ 'guides/x.md': english, 'es/guides/x.md': good({ extra: '' }) });
  const run = (...argv) => {
    let out = '';
    let err = '';
    const code = main(argv, { out: (s) => (out += s), err: (s) => (err += s), dir, strings: null });
    return { code, out, err };
  };
  try {
    assert.equal(run('--check').code, 0, 'a stale translation is a warning');
    assert.equal(run('--check', '--strict').code, 1);
    assert.match(run().out, /warning es\/guides\/x.md: does not say/);
    assert.equal(run('--sync', 'es/guides/x').code, 0);
    assert.equal(run('--check', '--strict').code, 0, 'recorded, so it is in step');
    writeFileSync(path.join(dir, 'es/guides/x.md'), good().replace('curl -s localhost:9876/health', 'curl -s localhost:9876/ready'));
    assert.equal(run('--check').code, 1, 'a different command is an error');
    assert.equal(run().code, 0, 'without --check it only tells');
    assert.equal(JSON.parse(run('--json').out).translations.es.problems.some((p) => p.rule === 'code'), true);
    assert.match(run('--markdown').out, /^## Translations/);
    assert.equal(run('--wat').code, 2);
    assert.equal(run('--sync').code, 2, 'nothing to record');
    assert.equal(run('--sync', 'es/guides/none').code, 2);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test('the summary says what is translated and what is wrong', () => {
  const text = markdown(
    { es: { english: 4, translated: ['es/a.md'], missing: [], orphans: [], problems: [{ file: 'es/a.md', severity: 'warning', rule: 'stale', message: 'the English page has changed' }] } },
    ['es.json has no sm.x'],
  );
  assert.match(text, /### Español \(`es`\)/);
  assert.match(text, /1 of 4 pages written by hand are translated \(25%\)/);
  assert.match(text, /1 of them is stale/);
  assert.match(text, /- ⚠️ `es\/a.md`: the English page has changed/);
  assert.match(text, /### Words of the components\n\n- ❌ es.json has no sm.x/);
});

// ---- the words of the components ----------------------------------------------------------------------------

function strings(files) {
  const dir = mkdtempSync(path.join(os.tmpdir(), 'i18n-strings-'));
  for (const [name, data] of Object.entries(files)) writeFileSync(path.join(dir, `${name}.json`), JSON.stringify(data));
  return dir;
}
const used = (...keys) => [{ file: 'C.astro', text: keys.map((k) => `t('${k}')`).join('\n') }];

test('every language has the keys of English, with their placeholders and their markup', () => {
  const en = { 'sm.a': 'Hello', 'sm.year': '© {{year}} us', 'sm.note': 'Add <code>.md</code> to it' };
  const keys = used('sm.a', 'sm.year', 'sm.note');
  const check = (es) => {
    const dir = strings({ en, es });
    try {
      return checkStrings({ dir, files: keys });
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  };
  assert.deepEqual(check({ 'sm.a': 'Hola', 'sm.year': '© {{year}} nosotros', 'sm.note': 'Añade <code>.md</code>' }), []);
  assert.deepEqual(check({ 'sm.a': 'Hola', 'sm.year': '© nosotros', 'sm.note': 'Añade <code>.md</code>' }), ['es.json: sm.year does not have the placeholders of the English text']);
  assert.deepEqual(check({ 'sm.a': 'Hola', 'sm.year': '© {{year}}', 'sm.note': 'Añade .md' }), ['es.json: sm.note does not have the markup of the English text']);
  assert.deepEqual(check({ 'sm.a': 'Hola', 'sm.year': '© {{year}} x' }), ['es.json has no sm.note']);
  assert.deepEqual(check({ 'sm.a': 'Hola', 'sm.year': '© {{year}} x', 'sm.note': 'Añade <code>.md</code>', 'sm.zzz': 'x' }), ['es.json has sm.zzz, which English does not have']);
  assert.deepEqual(check({ 'sm.a': ' ', 'sm.year': '© {{year}} x', 'sm.note': 'Añade <code>.md</code>' }), ['es.json: sm.a is empty']);
  assert.deepEqual(check({ 'sm.a': 'Hello', 'sm.year': '© {{year}} x', 'sm.note': 'Añade <code>.md</code>' }), ['es.json: sm.a is the English text; translate it, or list it in SAME_IN_EVERY_LANGUAGE']);
});

test('a key that nothing asks for is dead, and a key that is asked for must exist', () => {
  const dir = strings({ en: { 'sm.a': 'A', 'sm.b': 'B', 'sm.cards.one.title': 'One' }, es: { 'sm.a': 'AA', 'sm.b': 'BB', 'sm.cards.one.title': 'Uno' } });
  try {
    assert.deepEqual(checkStrings({ dir, files: used('sm.a') }), ['sm.b is not used by any component', 'sm.cards.one.title is not used by any component']);
    const dynamic = [{ file: 'C.astro', text: "t('sm.a'); t('sm.b'); t(`sm.cards.${id}.title`)" }];
    assert.deepEqual(checkStrings({ dir, files: dynamic }), [], 'a key built from a template is used');
    assert.deepEqual(checkStrings({ dir, files: [...dynamic, { file: 'D.astro', text: "t('sm.missing')" }] }), ['a component asks for sm.missing, which en.json does not have']);
    assert.deepEqual(checkStrings({ dir, files: [...dynamic, { file: 'D.astro', text: "t('sm.cards.')" }] }), [], 'a prefix is not a key');
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

// ---- the repository -----------------------------------------------------------------------------------------

test('the translations of the repository are true to their pages, and its words are all used', () => {
  const state = inventory();
  for (const [code, s] of Object.entries(state)) {
    assert.deepEqual(s.problems.filter((p) => p.severity === 'error'), [], `${code}`);
    assert.ok(s.translated.length >= 4, `${code} translates the landing page and the first steps`);
  }
  assert.deepEqual(checkStrings(), []);
});
