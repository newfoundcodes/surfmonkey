import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import GithubSlugger from 'github-slugger';
import { MAX_HIGHLIGHTS, MAX_HIGHLIGHT_LENGTH, whatsNew } from './whats-new.mjs';

const CHANGELOG = `# Changelog

## [Unreleased]

### Highlights

- Something that comes next.

### Added

- It.

## [1.2.0] - 2027-01-05

Embedded browser: chrome-headless-shell 158.0.8127.36

### Highlights

- **Fast.** The browser starts in a blink.
- Screenshots of one element.

### Added

#### Browser engine

- One.

## [1.1.0] - 2026-12-01

Embedded browser: chrome-headless-shell 157.0.1.1

### Added

#### Browser engine

- One.
- Two.

#### Sessions

- Three.

[Unreleased]: https://github.com/o/r/compare/v1.2.0...HEAD
`;

test('the page has a section for each release and one for what is not released, newest first', () => {
	const { body, problems, warnings } = whatsNew(CHANGELOG);
	assert.deepEqual(problems, []);
	assert.deepEqual(
		[...body.matchAll(/^## (.+)$/gm)].map((m) => m[1]),
		['Unreleased', '1.2.0', '1.1.0'],
	);
	assert.deepEqual(warnings, ['[1.1.0] has no "### Highlights" list, so the page names its areas instead']);
});

test('a release says when it came out, what browser it embeds, and where the rest is', () => {
	const { body } = whatsNew(CHANGELOG);
	assert.match(
		body,
		/Released 2027-01-05, embedding `chrome-headless-shell 158\.0\.8127\.36`\. \[All changes\]\(\/project\/changelog\/#120---2027-01-05\) · \[Release notes and downloads\]\(https:\/\/github\.com\/newfoundcodes\/surfmonkey\/releases\/tag\/v1\.2\.0\)/,
	);
	assert.match(body, /Released 2026-12-01, embedding `chrome-headless-shell 157\.0\.1\.1`\./);
});

test('the highlights are the items of the list, and nothing else of the release is on the page', () => {
	const { body } = whatsNew(CHANGELOG);
	assert.ok(body.includes('- **Fast.** The browser starts in a blink.\n- Screenshots of one element.\n'), body);
	assert.ok(body.includes('- Something that comes next.\n'), body);
	assert.ok(!body.includes('\n- One.'), 'the entries of the changelog stay in the changelog');
});

test('a release without highlights is described by its areas, with the number of entries of each', () => {
	const { body } = whatsNew(CHANGELOG);
	const section = body.slice(body.indexOf('## 1.1.0'));
	assert.ok(section.includes('Changes by area:\n\n- Browser engine (2)\n- Sessions (1)\n'), section);
});

test('what is not released yet says so, and says it differently before the first release', () => {
	const next = whatsNew(CHANGELOG).body;
	assert.ok(next.includes('Not in a release yet: these changes are on the `main` branch and will be in the next one. [All changes](/project/changelog/#unreleased)'), next);
	const first = whatsNew('# Changelog\n\n## [Unreleased]\n\n### Added\n\n- One.\n').body;
	assert.ok(first.includes('No release has been published yet. These changes are on the `main` branch and will be in the first one.'), first);
	assert.ok(!first.includes('Released '), first);
});

test('an unreleased section that holds nothing is left out, and so is the warning about its highlights', () => {
	const text = '# Changelog\n\n## [Unreleased]\n\n## [1.0.0] - 2026-01-01\n\n### Highlights\n\n- Done.\n\n[Unreleased]: https://example.com/\n';
	const { body, warnings } = whatsNew(text);
	assert.deepEqual([...body.matchAll(/^## (.+)$/gm)].map((m) => m[1]), ['1.0.0']);
	assert.deepEqual(warnings, []);
});

test('unreleased changes without highlights are not a warning, since a release is when they are written', () => {
	const { warnings } = whatsNew('# Changelog\n\n## [Unreleased]\n\n### Added\n\n- One.\n');
	assert.deepEqual(warnings, []);
});

test('a release with a body that has no list entries points at the changelog', () => {
	const { body, warnings } = whatsNew('# Changelog\n\n## [Unreleased]\n\n## [1.0.0] - 2026-01-01\n\nFirst release.\n');
	assert.ok(body.includes('See the [changelog](/project/changelog/#100---2026-01-01).'), body);
	assert.equal(warnings.length, 0);
});

test('highlights that cannot be shown stop the build, and the problem names the release', () => {
	const { problems } = whatsNew('# Changelog\n\n## [Unreleased]\n\n### Highlights\n\nWe did a lot.\n\n## [1.0.0] - 2026-01-01\n\n### Highlights\n\n- One\n  - nested\n');
	assert.equal(problems.length, 2);
	assert.match(problems[0] ?? '', /^\[Unreleased\] .*text between the highlights/);
	assert.match(problems[1] ?? '', /^\[1\.0\.0\] .*list inside the highlights/);
});

test('a changelog without a section is a problem', () => {
	assert.match(whatsNew('# Changelog\n').problems[0] ?? '', /needs at least "## \[Unreleased\]"/);
});

test('too many highlights, or a long one, are warnings and are still shown', () => {
	const many = Array.from({ length: MAX_HIGHLIGHTS + 1 }, (_, i) => `- Item ${i + 1}`).join('\n');
	const long = `- ${'word '.repeat(MAX_HIGHLIGHT_LENGTH / 4)}end`;
	const { body, warnings } = whatsNew(`# Changelog\n\n## [Unreleased]\n\n## [1.0.0] - 2026-01-01\n\n### Highlights\n\n${many}\n${long}\n`);
	assert.equal(warnings.length, 2);
	assert.match(warnings[0] ?? '', /has 10 highlights; 8 is as many as a reader takes in/);
	assert.match(warnings[1] ?? '', /highlight 10 is \d+ characters long: "word word word/);
	assert.ok(body.includes('- Item 9\n'));
});

test('the page of the repository changelog has nothing wrong with it, and every link into the changelog lands on a heading', () => {
	const text = readFileSync(new URL('../../CHANGELOG.md', import.meta.url), 'utf8');
	const { body, problems } = whatsNew(text);
	assert.deepEqual(problems, []);
	assert.ok(body.startsWith('The highlights of each release'), body);
	// What the site's copy of the changelog gives its headings (the generator drops the title of the file).
	const slugger = new GithubSlugger();
	const ids = new Set();
	for (const line of text.replace(/^# .*\n/, '').split('\n')) {
		const heading = /^#{2,6}[ \t]+(.+?)[ \t]*$/.exec(line);
		if (heading) ids.add(slugger.slug((heading[1] ?? '').replace(/[[\]`*]/g, '')));
	}
	const anchors = [...body.matchAll(/\]\(\/project\/changelog\/#([^)]+)\)/g)].map((m) => m[1] ?? '');
	assert.ok(anchors.length > 0);
	for (const anchor of anchors) assert.ok(ids.has(anchor), `${anchor} is not a heading of the changelog`);
});
