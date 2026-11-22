import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';

/**
 * The guide lists the inputs and outputs of the GitHub Action by hand, so this reads them from
 * action.yml (packaging/github-action) and fails when the guide is missing one, or lists one that
 * does not exist. Plain text matching: the file has a fixed shape (two spaces, name, colon).
 */
const action = await readFile(new URL('../../packaging/github-action/action.yml', import.meta.url), 'utf8');
const guide = await readFile(new URL('../src/content/docs/guides/github-action.md', import.meta.url), 'utf8');

const section = (text, from, to) => {
	const start = text.indexOf(`\n${from}:\n`);
	const end = to ? text.indexOf(`\n${to}:\n`, start + 1) : text.length;
	return text.slice(start, end);
};
const names = (block) => [...block.matchAll(/^ {2}([a-z][a-z-]*):\n {4}description:/gm)].map((m) => m[1]);

const inputs = names(section(action, 'inputs', 'outputs'));
const outputs = names(section(action, 'outputs', 'runs'));
const rows = (heading) => {
	const table = guide.slice(guide.indexOf(`| ${heading} |`));
	return [...table.split('\n\n')[0].matchAll(/^\| `([a-z-]+)` \|/gm)].map((m) => m[1]);
};

test('action.yml has the inputs and outputs this test expects', () => {
	assert.ok(inputs.length >= 20, `inputs: ${inputs}`);
	assert.ok(outputs.length >= 7, `outputs: ${outputs}`);
});

test('the guide has a row for every input of the action, and no other', () => {
	assert.deepEqual(rows('Input').sort(), [...inputs].sort());
});

test('the guide has a row for every output of the action, and no other', () => {
	assert.deepEqual(rows('Output').sort(), [...outputs].sort());
});

test('the guide shows the action the way workflows use it', () => {
	assert.match(guide, /uses: newfoundcodes\/surfmonkey-action@v1/);
	assert.doesNotMatch(guide, /github\.io/);
});
