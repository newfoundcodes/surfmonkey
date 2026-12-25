import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { UNRELEASED, anchorOf, embeddedBrowser, parseChangelog, readSection, withoutBrowserLine } from './changelog.mjs';

const SAMPLE = `# Changelog

All notable changes are documented here.

## [Unreleased]

### Added

- A thing that is not released yet.

## [1.2.0] - 2027-01-05

Embedded browser: chrome-headless-shell 158.0.8127.36

### Highlights

- **A faster start.** The browser is unpacked once.
- Screenshots of a single element.

### Added

#### Browser engine

- One.
- Two.
  - A detail of two.

#### Sessions

- Three.

### Fixed

- Four.

## [1.1.0] - 2026-12-01

- Only a list.

[Unreleased]: https://github.com/o/r/compare/v1.2.0...HEAD
[1.2.0]: https://github.com/o/r/compare/v1.1.0...v1.2.0
[1.1.0]: https://github.com/o/r/releases/tag/v1.1.0
`;

test('the sections come in the order of the file with their dates and bodies', () => {
	const { sections, links } = parseChangelog(SAMPLE);
	assert.deepEqual(
		sections.map((s) => [s.version, s.date]),
		[
			[UNRELEASED, ''],
			['1.2.0', '2027-01-05'],
			['1.1.0', '2026-12-01'],
		],
	);
	assert.equal(sections[0]?.body, '### Added\n\n- A thing that is not released yet.');
	assert.equal(sections[2]?.body, '- Only a list.', 'the definitions at the end are not part of the last section');
	assert.deepEqual(
		links.map((l) => l.label),
		['Unreleased', '1.2.0', '1.1.0'],
	);
	assert.equal(links[1]?.url, 'https://github.com/o/r/compare/v1.1.0...v1.2.0');
});

test('a changelog without definitions, and one with Windows line ends, reads the same', () => {
	const bare = SAMPLE.slice(0, SAMPLE.indexOf('[Unreleased]:'));
	assert.equal(parseChangelog(bare).links.length, 0);
	assert.deepEqual(parseChangelog(bare.replace(/\n/g, '\r\n')).sections, parseChangelog(bare).sections);
});

test('definitions that no blank line sets off are part of the last section, as tools/release reads them', () => {
	const text = '## [Unreleased]\n\n- one\n[x]: https://example.com/\n';
	const { sections, links } = parseChangelog(text);
	assert.equal(links.length, 0);
	assert.equal(sections[0]?.body, '- one\n[x]: https://example.com/');
});

test('a file with no section has none', () => {
	assert.deepEqual(parseChangelog('# Changelog\n\nNothing yet.\n').sections, []);
});

test('the anchor of a section is the id that the changelog page gives its heading', () => {
	assert.equal(anchorOf({ version: '1.2.0', date: '2027-01-05' }), '120---2027-01-05');
	assert.equal(anchorOf({ version: '1.2.0-rc.1', date: '2027-01-01' }), '120-rc1---2027-01-01');
	assert.equal(anchorOf({ version: UNRELEASED, date: '' }), 'unreleased');
});

test('the browser is found in each of the forms the release tool accepts', () => {
	for (const line of [
		'Embedded browser: chrome-headless-shell 158.0.8127.36',
		'- Embedded browser: `chrome-headless-shell 158.0.8127.36`',
		'**Embedded browser:** chrome-headless-shell   158.0.8127.36',
		'embedded browser: chrome-headless-shell 158.0.8127.36',
	]) {
		assert.equal(embeddedBrowser(`### Added\n\n${line}\n\n- x`), 'chrome-headless-shell 158.0.8127.36', line);
	}
	assert.equal(embeddedBrowser('- The embedded browser: it is bundled'), '');
	assert.equal(embeddedBrowser('Embedded browser: chromium'), '');
	assert.equal(embeddedBrowser(''), '');
});

test('the line that names the browser is left out of the body', () => {
	assert.equal(withoutBrowserLine('Embedded browser: chrome-headless-shell 158.0.8127.36\n\n### Added\n\n- x'), '### Added\n\n- x');
	assert.equal(withoutBrowserLine('- x'), '- x');
});

test('the highlights are the items of the list under ### Highlights', () => {
	const facts = readSection(parseChangelog(SAMPLE).sections[1]?.body ?? '');
	assert.equal(facts.browser, 'chrome-headless-shell 158.0.8127.36');
	assert.equal(facts.hasHighlights, true);
	assert.deepEqual(facts.highlights, ['**A faster start.** The browser is unpacked once.', 'Screenshots of a single element.']);
	assert.deepEqual(facts.problems, []);
});

test('an item may continue on the lines under it, and items may be set apart by blank lines', () => {
	const facts = readSection('### Highlights\n\n- First\n  goes on\n  and on.\n\n- Second.\n- Third.\n\n### Added\n\n- x');
	assert.deepEqual(facts.highlights, ['First goes on and on.', 'Second.', 'Third.']);
	assert.deepEqual(facts.problems, []);
});

test('the areas are the topics of the changes, with the entries of each, and the highlights are not one of them', () => {
	const facts = readSection(parseChangelog(SAMPLE).sections[1]?.body ?? '');
	assert.deepEqual(facts.areas, [
		{ name: 'Browser engine', count: 2 },
		{ name: 'Sessions', count: 1 },
		{ name: 'Fixed', count: 1 },
	]);
});

test('a section that does not group its changes by topic is described by its categories, and one with no headings by "Changes"', () => {
	assert.deepEqual(readSection('### Added\n\n- a\n- b\n\n### Fixed\n\n- c').areas, [
		{ name: 'Added', count: 2 },
		{ name: 'Fixed', count: 1 },
	]);
	assert.deepEqual(readSection('- a\n- b\n').areas, [{ name: 'Changes', count: 2 }]);
	assert.deepEqual(readSection('').areas, []);
});

test('only the list entries at the left margin are counted, and not what a code block holds', () => {
	const body = '### Added\n\n- a\n  - a detail\n- b\n\n```md\n- not a change\n### Not a heading\n```\n\n- c\n';
	assert.deepEqual(readSection(body).areas, [{ name: 'Added', count: 3 }]);
});

test('a section without the subsection has no highlights, which is not a problem', () => {
	const facts = readSection('### Added\n\n- x');
	assert.equal(facts.hasHighlights, false);
	assert.deepEqual(facts.highlights, []);
	assert.deepEqual(facts.problems, []);
});

test('what cannot be read as a highlight is a problem, each one named', () => {
	const problems = (body) => readSection(body).problems;
	assert.match(problems('### Highlights\n\nWe did a lot.\n')[0] ?? '', /"We did a lot\." is text between the highlights/);
	assert.match(problems('### Highlights\n\n- One\n  - nested\n')[0] ?? '', /"- nested" is a list inside the highlights/);
	assert.match(problems('### Highlights\n\n#### Area\n\n- One\n')[0] ?? '', /"Area" is a heading inside the highlights/);
	assert.match(problems('### Highlights\n\n- One\n\n```sh\nmake\n```\n')[0] ?? '', /hold a code block/);
	assert.match(problems('### Highlights\n\n### Added\n\n- x')[0] ?? '', /highlights are empty/);
});

test('the headings of the subsection are read whatever their case', () => {
	assert.deepEqual(readSection('### HIGHLIGHTS\n\n- One\n').highlights, ['One']);
});

test('the changelog of the repository can be read, and its highlights, when it has any, can be shown', () => {
	const text = readFileSync(new URL('../../CHANGELOG.md', import.meta.url), 'utf8');
	const { sections } = parseChangelog(text);
	assert.equal(sections[0]?.version, UNRELEASED, 'the newest section comes first');
	for (const section of sections) {
		const facts = readSection(section.body);
		assert.deepEqual(facts.problems, [], section.version);
		// The commit that prepares a release leaves nothing under it.
		if (section.version === UNRELEASED && section.body !== '') assert.ok(facts.areas.length > 0, 'the unreleased changes fall under some area');
	}
});
