import assert from 'node:assert/strict';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { PROJECT_FILES, generateProject, projectPage, rewriteLinks } from './project.mjs';

const repoRoot = fileURLToPath(new URL('../../../', import.meta.url));
const entry = { source: 'GUIDE.md', file: 'guide.md', title: 'The "guide"', description: 'How to.', order: 3, keywords: ['guide', 'how'] };

test('rewriteLinks turns the links between the files of the repository into links of the site', () => {
  const cases = {
    '(CONTRIBUTING.md)': '(/project/contributing/)',
    '(SECURITY.md)': '(/project/security/)',
    '(CHANGELOG.md)': '(/project/changelog/)',
    '(CODE_OF_CONDUCT.md)': '(/project/code-of-conduct/)',
    '(LICENSE)': '(/project/license/)',
    '(ROADMAP.md)': '(/project/roadmap/)',
    '(README.md)': '(https://github.com/newfoundcodes/surfmonkey#readme)',
  };
  for (const [from, to] of Object.entries(cases)) assert.equal(rewriteLinks(`See [it]${from}.`), `See [it]${to}.`, from);
});

test('rewriteLinks turns a link to a guide into the address of the page of the guide, with its anchor', () => {
  assert.equal(rewriteLinks('[a](docs/src/content/docs/operations/reload.md)'), '[a](/operations/reload/)');
  assert.equal(rewriteLinks('[a](docs/src/content/docs/operations/reload.md#live-settings)'), '[a](/operations/reload/#live-settings)');
  assert.equal(rewriteLinks('[a](docs/src/content/docs/index.md)'), '[a](/index/)');
});

test('rewriteLinks turns a link to a decision record into the address of its page', () => {
  assert.equal(rewriteLinks('[all](docs/adr/README.md)'), '[all](/concepts/decisions/)');
  assert.equal(rewriteLinks('[six](docs/adr/0006-internal-go-packages.md)'), '[six](/concepts/decisions/0006-internal-go-packages/)');
  assert.equal(rewriteLinks('[six](docs/adr/0006-internal-go-packages.md#why)'), '[six](/concepts/decisions/0006-internal-go-packages/#why)');
});

test('rewriteLinks changes every link of a text and nothing else', () => {
  const text = 'Read CONTRIBUTING.md, [a](CONTRIBUTING.md) and [b](CONTRIBUTING.md), or [c](https://example.com/CONTRIBUTING.md) and [d](docs/adr/template.md).\n`(LICENSE)` stays in a sentence: LICENSE.';
  assert.equal(
    rewriteLinks(text),
    'Read CONTRIBUTING.md, [a](/project/contributing/) and [b](/project/contributing/), or [c](https://example.com/CONTRIBUTING.md) and [d](docs/adr/template.md).\n`(/project/license/)` stays in a sentence: LICENSE.',
  );
  assert.equal(rewriteLinks('no links'), 'no links');
});

test('there is a page for each file, in a file of its own and a place of its own', () => {
  const key = (e) => `${e.source} → ${e.file}`;
  assert.deepEqual(
    PROJECT_FILES.map(key),
    ['CHANGELOG.md → changelog.md', 'CONTRIBUTING.md → contributing.md', 'SECURITY.md → security.md', 'CODE_OF_CONDUCT.md → code-of-conduct.md', 'LICENSE → license.md', 'ROADMAP.md → roadmap.md', 'CHANGELOG.md → whats-new.md'],
  );
  for (const field of ['file', 'title', 'order']) {
    const values = PROJECT_FILES.map((e) => e[field]);
    assert.equal(new Set(values).size, values.length, `no two pages share their ${field}`);
  }
  assert.deepEqual(PROJECT_FILES.filter((e) => e.derive).map((e) => e.file), ['whats-new.md'], 'only the page of highlights is made from the changelog');
});

test('every file that has a page is in the repository, and its page is told apart from its neighbours by more than a name', () => {
  for (const e of PROJECT_FILES) {
    assert.ok(existsSync(path.join(repoRoot, e.source)), `${e.source} exists`);
    assert.ok(e.description.endsWith('.'), `${e.file} has a sentence for a description`);
    assert.ok(e.keywords.length >= 2, `${e.file} has keywords`);
  }
});

test('a page of a file is its front matter, a note on where it comes from and the file, without its first heading', () => {
  const page = projectPage(entry, '# Guide\n\nFirst paragraph.\n\n## Part\n\nSee [the policy](SECURITY.md).\n\n');
  assert.equal(
    page,
    [
      '---',
      'title: "The \\"guide\\""',
      'description: "How to."',
      'sidebar:',
      '  order: 3',
      'editUrl: "https://github.com/newfoundcodes/surfmonkey/edit/main/GUIDE.md"',
      'keywords: ["guide", "how"]',
      '---',
      '',
      ':::note[Source]',
      'This page mirrors [`GUIDE.md`](https://github.com/newfoundcodes/surfmonkey/blob/main/GUIDE.md) in the repository and is regenerated on every build.',
      ':::',
      '',
      'First paragraph.',
      '',
      '## Part',
      '',
      'See [the policy](/project/security/).',
      '',
    ].join('\n'),
  );
});

test('only the first heading of the first level goes, and only at the top', () => {
  assert.match(projectPage(entry, '# One\r\n\r\nText.\r\n\r\n# Two\r\n'), /\n:::\n\nText\.\r\n\r\n# Two\n$/);
  assert.match(projectPage(entry, 'Text first.\n\n# Heading\n'), /\n:::\n\nText first\.\n\n# Heading\n$/);
});

test('the licence is shown as it is written, in a block of its own', () => {
  const licence = { ...entry, source: 'LICENSE', file: 'license.md' };
  const page = projectPage(licence, 'MIT License\n\nCopyright (c) 2026 [someone](CONTRIBUTING.md)\n\n');
  assert.match(page, /\n:::\n\n```text\nMIT License\n\nCopyright \(c\) 2026 \[someone\]\(\/project\/contributing\/\)\n```\n$/);
});

test('a page that is made from the file reports what is wrong with it, and stops when it cannot be made', () => {
  const derived = (page) => ({ ...entry, source: 'CHANGELOG.md', file: 'whats-new.md', derive: (text) => ({ body: `${page.body} of ${text}`, warnings: page.warnings, problems: page.problems }) });
  const warned = [];
  const ok = projectPage(derived({ body: 'Highlights', warnings: ['a line is long', 'a list is long'], problems: [] }), '# Changelog', (m) => warned.push(m));
  assert.deepEqual(warned, ['CHANGELOG.md: a line is long', 'CHANGELOG.md: a list is long']);
  assert.match(ok, /\n:::\n\nHighlights of # Changelog\n$/, 'what the file is made into is not stripped of its first heading');
  assert.match(ok, /This page is generated from \[`CHANGELOG\.md`\]\(https:\/\/github\.com\/newfoundcodes\/surfmonkey\/blob\/main\/CHANGELOG\.md\) on every build: a release's highlights are the `### Highlights` list at the top of its section\. \[How to write them\]\(\/project\/release-process\/#highlights\)\./);

  const seen = [];
  assert.throws(
    () => projectPage(derived({ body: '', warnings: ['a warning'], problems: ['no section', 'no version'] }), 'text', (m) => seen.push(m)),
    /^Error: CHANGELOG\.md cannot be turned into whats-new\.md:\n- no section\n- no version$/,
  );
  assert.deepEqual(seen, ['CHANGELOG.md: a warning'], 'the warnings are given before the build stops');
});

test('the page of highlights is made from a real changelog', () => {
  const changelog = readFileSync(path.join(repoRoot, 'CHANGELOG.md'), 'utf8');
  const e = PROJECT_FILES.find((f) => f.file === 'whats-new.md');
  const warnings = [];
  const page = projectPage(e, changelog, (m) => warnings.push(m));
  assert.match(page, /^---\ntitle: "What's new"\n/);
  assert.match(page, /\/project\/changelog\//, 'it points to the copy of the changelog');
});

const changelog = '# Changelog\n\n## [Unreleased]\n\n### Added\n\n- Something.\n\n## [1.0.0] - 2026-01-01\n\n### Highlights\n\n- A great thing.\n\n### Added\n\n- Something.\n';

test('generateProject writes the page of each file that there is, and says which are not there', async (t) => {
  const warn = t.mock.method(console, 'warn', () => {});
  const dir = mkdtempSync(path.join(os.tmpdir(), 'project-test-'));
  try {
    const repo = path.join(dir, 'repo');
    const projectDir = path.join(dir, 'site', 'project');
    mkdirSync(repo);
    writeFileSync(path.join(repo, 'CONTRIBUTING.md'), '# Contributing\n\nHow to help. See [the policy](SECURITY.md).\n');
    writeFileSync(path.join(repo, 'LICENSE'), 'MIT License\n');
    const names = await generateProject({ repoRoot: repo, projectDir });
    assert.deepEqual(names, ['contributing.md', 'license.md']);
    assert.deepEqual(readdirSync(projectDir).sort(), ['.gitignore', 'contributing.md', 'license.md']);
    assert.match(readFileSync(path.join(projectDir, 'contributing.md'), 'utf8'), /\nHow to help\. See \[the policy\]\(\/project\/security\/\)\.\n$/);
    assert.match(readFileSync(path.join(projectDir, 'license.md'), 'utf8'), /\n```text\nMIT License\n```\n$/);
    assert.equal(readFileSync(path.join(projectDir, '.gitignore'), 'utf8'), '# Generated by scripts/generate-api-reference.mjs\ncontributing.md\nlicense.md\n');
    assert.deepEqual(
      warn.mock.calls.map((c) => c.arguments[0]),
      [
        '[generate] CHANGELOG.md not found, skipping',
        '[generate] SECURITY.md not found, skipping',
        '[generate] CODE_OF_CONDUCT.md not found, skipping',
        '[generate] ROADMAP.md not found, skipping',
        '[generate] CHANGELOG.md not found, skipping',
      ],
    );
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test('generateProject makes the changelog into two pages, the copy and the highlights', async (t) => {
  t.mock.method(console, 'warn', () => {});
  const dir = mkdtempSync(path.join(os.tmpdir(), 'project-test-'));
  try {
    const repo = path.join(dir, 'repo');
    const projectDir = path.join(dir, 'project');
    mkdirSync(repo);
    writeFileSync(path.join(repo, 'CHANGELOG.md'), changelog);
    assert.deepEqual(await generateProject({ repoRoot: repo, projectDir }), ['changelog.md', 'whats-new.md']);
    assert.match(readFileSync(path.join(projectDir, 'changelog.md'), 'utf8'), /\n:::\n\n## \[Unreleased\]\n/);
    assert.match(readFileSync(path.join(projectDir, 'whats-new.md'), 'utf8'), /\n## 1\.0\.0\n\nReleased 2026-01-01/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test('generateProject stops at a changelog that cannot be shown, and keeps the pages that it made before', async (t) => {
  const warn = t.mock.method(console, 'warn', () => {});
  const dir = mkdtempSync(path.join(os.tmpdir(), 'project-test-'));
  try {
    const repo = path.join(dir, 'repo');
    mkdirSync(repo);
    writeFileSync(path.join(repo, 'CHANGELOG.md'), '# Changelog\n');
    await assert.rejects(generateProject({ repoRoot: repo, projectDir: path.join(dir, 'project') }), /CHANGELOG\.md cannot be turned into whats-new\.md/);
    assert.ok(warn.mock.calls.length >= 1);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
