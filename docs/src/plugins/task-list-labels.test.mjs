import assert from 'node:assert/strict';
import test from 'node:test';
import { markdownToHtml } from 'satteri';
import { labelOf, taskListLabelsPlugin } from './task-list-labels.mjs';

const render = (markdown) => markdownToHtml(markdown, { hastPlugins: [taskListLabelsPlugin] }).html;
const labels = (html) => [...html.matchAll(/<input type="checkbox"[^>]*? aria-label="([^"]*)"/g)].map((m) => m[1]);

test('a checkbox is named by the text of its item, without the markup', () => {
	const html = render('- [ ] `security.apiKeys` set (and **adminKeys**)\n- [x] done\n');
	assert.deepEqual(labels(html), ['security.apiKeys set (and adminKeys)', 'done']);
	assert.match(html, /<input type="checkbox" checked disabled aria-label="done">/);
});

test('a list nested under an item is not part of the name of the item', () => {
	const html = render('- [ ] parent\n  - [ ] child\n  - plain\n');
	assert.deepEqual(labels(html), ['parent', 'child']);
});

test('the items of a loose list are named too', () => {
	assert.deepEqual(labels(render('- [ ] one\n\n- [ ] two\n\nafter\n')), ['one', 'two']);
});

test('what is not a task is left alone', () => {
	const html = render('- plain\n- [link](https://example.com)\n\n<input type="text">\n');
	assert.ok(!html.includes('aria-label'), html);
});

test('a long item is cut at a word, and a short one is not touched', () => {
	assert.equal(labelOf('  one\n two   three '), 'one two three');
	const long = `${'word '.repeat(60)}end`;
	const label = labelOf(long);
	assert.ok(label.length <= 140, label.length);
	assert.ok(label.endsWith('word…'), label);
	assert.equal(labelOf('x'.repeat(200)).length, 140);
	assert.equal(labelOf('first, second (third), fourth, fifth, '.repeat(6)).endsWith(','), false);
	assert.equal(labelOf(''), '');
});
