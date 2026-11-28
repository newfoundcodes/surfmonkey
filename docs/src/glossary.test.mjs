import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { GLOSSARY_PAGE, glossaryDigest, loadGlossary, parseGlossary, termFinder } from './glossary.mjs';

const PAGE = `---
title: Glossary
---

The intro is not an entry.

**Action / step** — One element of a script. <!-- not linked: an everyday word -->

**Browser slot** — One unit of the semaphore.

**CDP** — Chrome DevTools Protocol.

**Ephemeral session** — The throwaway session
of a one-shot request.

**URL policy** — The SSRF protection.

**waitUntil** — The lifecycle event that completes a navigation.

**Session** — A long-lived context. <!-- not linked: an everyday word -->
`;

const entries = parseGlossary(PAGE);
const found = (text, list = entries) => termFinder(list)(text).map((m) => [text.slice(m.start, m.end), m.entry.term]);

test('each paragraph that opens with a term in bold is an entry, and nothing else is', () => {
	assert.deepEqual(
		entries.map((entry) => entry.term),
		['Action / step', 'Browser slot', 'CDP', 'Ephemeral session', 'URL policy', 'waitUntil', 'Session'],
	);
});

test('an entry has the id that its term makes, the names of the term and what it says', () => {
	const byTerm = Object.fromEntries(entries.map((entry) => [entry.term, entry]));
	assert.equal(byTerm['Browser slot']?.id, 'browser-slot');
	assert.equal(byTerm['Action / step']?.id, 'action-step');
	assert.equal(byTerm['waitUntil']?.id, 'waituntil');
	assert.deepEqual(byTerm['Action / step']?.forms, ['Action', 'step']);
	assert.equal(byTerm['Browser slot']?.definition, 'One unit of the semaphore.');
	assert.equal(byTerm['Ephemeral session']?.definition, 'The throwaway session\nof a one-shot request.', 'an entry may take more than a line');
});

test('an entry is linked unless it ends in the marker, which is not part of what it says', () => {
	const linked = Object.fromEntries(entries.map((entry) => [entry.term, entry.linked]));
	assert.deepEqual(linked, {
		'Action / step': false,
		'Browser slot': true,
		CDP: true,
		'Ephemeral session': true,
		'URL policy': true,
		waitUntil: true,
		Session: false,
	});
	assert.equal(entries[0]?.definition, 'One element of a script.');
});

test('the front matter is not read, and neither are Windows line ends', () => {
	assert.equal(parseGlossary(PAGE.replace(/\n/g, '\r\n')).length, 7);
	assert.equal(parseGlossary('**One** — a.\n\n**Two** — b.').length, 2);
});

test('two terms that make the same id get different ones', () => {
	const ids = parseGlossary('**Page** — a.\n\n**page** — b.').map((entry) => entry.id);
	assert.deepEqual(ids, ['page', 'page-1']);
});

test('a term is found as a whole word, in any case, in the singular and in the plural', () => {
	assert.deepEqual(found('Every browser slot, two Browser Slots, or BROWSER SLOT.'), [
		['browser slot', 'Browser slot'],
		['Browser Slots', 'Browser slot'],
		['BROWSER SLOT', 'Browser slot'],
	]);
	assert.deepEqual(found('A browser slotted in, or the browser slots.'), [['browser slots', 'Browser slot']]);
	assert.deepEqual(found('the URL policy and the URL policies'), [
		['URL policy', 'URL policy'],
		['URL policies', 'URL policy'],
	]);
});

test('the words of a term may be set apart by any whitespace, as a wrapped line is', () => {
	assert.deepEqual(found('the browser\nslot is full'), [['browser\nslot', 'Browser slot']]);
	assert.deepEqual(found('the browser   slot'), [['browser   slot', 'Browser slot']]);
});

test('a term of capitals or with one inside it is found as it is written', () => {
	assert.deepEqual(found('CDP and CDPs, not cdp or Cdp'), [
		['CDP', 'CDP'],
		['CDPs', 'CDP'],
	]);
	assert.deepEqual(found('waitUntil, not waituntil or WaitUntil'), [['waitUntil', 'waitUntil']]);
});

test('a term is not found inside a longer word or an identifier', () => {
	assert.deepEqual(found('subCDP, CDPs_x, xurl policy, URL policyx, browser slot_1, _browser slot'), []);
});

test('an entry that is not linked is not found, and the longer of two terms that start at the same place is', () => {
	assert.deepEqual(found('a session and an Action'), []);
	assert.deepEqual(found('an ephemeral session'), [['ephemeral session', 'Ephemeral session']]);
	const both = parseGlossary('**Session** — a.\n\n**Session limit** — b.');
	assert.deepEqual(found('the session limit', both), [['session limit', 'Session limit']]);
});

test('the terms of a text come in the order of the text, without overlapping', () => {
	const text = 'The URL policy of a CDP browser slot.';
	assert.deepEqual(
		found(text).map(([word]) => word),
		['URL policy', 'CDP', 'browser slot'],
	);
});

test('a glossary without a linked term finds nothing', () => {
	assert.deepEqual(found('anything', parseGlossary('**Page** — x. <!-- not linked: common -->')), []);
	assert.deepEqual(found('anything', []), []);
});

test('the digest changes with the terms and with what is linked, and with nothing else', () => {
	const digest = glossaryDigest(entries);
	assert.match(digest, /^[0-9a-f]{12}$/);
	assert.equal(glossaryDigest(parseGlossary(PAGE.replace('One unit of the semaphore.', 'Another words.'))), digest);
	assert.notEqual(glossaryDigest(parseGlossary(`${PAGE}\n**New** — term.\n`)), digest);
	assert.notEqual(glossaryDigest(parseGlossary(PAGE.replace('<!-- not linked: an everyday word -->\n\n**Browser', '**Browser'))), digest);
});

test('the glossary of the documentation can be read, and each of its entries can be found in its own words', () => {
	const real = loadGlossary(new URL('./content/docs/reference/glossary.md', import.meta.url));
	assert.ok(real.length >= 20, `${real.length} entries`);
	assert.equal(new Set(real.map((entry) => entry.id)).size, real.length, 'every id is the id of one entry');
	for (const entry of real) {
		assert.ok(entry.definition.length > 10, `${entry.term} has no definition`);
		assert.match(entry.id, /^[a-z0-9-]+$/, entry.term);
		if (!entry.linked) continue;
		for (const form of entry.forms) {
			const words = found(`the ${form} of it`, real);
			assert.ok(
				words.some(([, term]) => term === entry.term),
				`"${form}" is not found as ${entry.term}: ${JSON.stringify(words)}`,
			);
		}
	}
	// The terms that are everyday words are the ones marked, and the page says so to whoever reads its source.
	const source = readFileSync(new URL('./content/docs/reference/glossary.md', import.meta.url), 'utf8');
	assert.equal([...source.matchAll(/<!-- not linked: /g)].length, real.filter((entry) => !entry.linked).length);
	assert.equal(GLOSSARY_PAGE, '/reference/glossary/');
});
