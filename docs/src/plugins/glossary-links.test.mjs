import assert from 'node:assert/strict';
import test from 'node:test';
import { markdownToHtml } from 'satteri';
import { parseGlossary } from '../glossary.mjs';
import { ENTRY_CLASS, TERM_CLASS, glossaryLinksPlugin, skipsText } from './glossary-links.mjs';

const GLOSSARY = new URL('file:///site/src/content/docs/reference/glossary.md');
const PAGE = new URL('file:///site/src/content/docs/guides/waiting.md');
const entries = parseGlossary(`
**Browser slot** — One unit of the semaphore.

**CDP** — The wire protocol.

**TTL** — Idle time.

**URL policy** — The SSRF protection.

**Page** — A tab. <!-- not linked: an everyday word -->

**Session** — A context. <!-- not linked: an everyday word -->

**Ephemeral session** — The throwaway session.
`);

/** @param {string} markdown @param {Parameters<typeof glossaryLinksPlugin>[0] extends infer O ? Partial<O> : never} [options] @param {URL} [fileURL] */
const render = (markdown, options = {}, fileURL = PAGE, frontmatter) =>
	markdownToHtml(markdown, {
		hastPlugins: [glossaryLinksPlugin({ entries, file: GLOSSARY, ...options })],
		fileURL,
		...(frontmatter ? { data: { astro: { frontmatter } } } : {}),
	}).html;

const links = (html) => [...html.matchAll(/<a href="([^"]*)" class="sm-term">([^<]*)<\/a>/g)].map((m) => [m[2], m[1]]);

test('the first use of a term on a page is a link to its entry, and the second is not', () => {
	const html = render('Every request needs a browser slot, and a second browser slot waits.\n');
	assert.deepEqual(links(html), [['browser slot', '/reference/glossary/#browser-slot']]);
	assert.equal(html.match(/browser slot/g)?.length, 2, 'the text is all still there');
	assert.ok(html.includes('class="' + TERM_CLASS + '"'));
});

test('a term is linked where it first appears in the page, whatever the block it is in', () => {
	const html = render('First, nothing.\n\n- the list uses a CDP client\n\n> and a quote mentions TTL, and CDP again\n');
	assert.deepEqual(links(html), [
		['CDP', '/reference/glossary/#cdp'],
		['TTL', '/reference/glossary/#ttl'],
	]);
});

test('several terms in one text are each linked, with the words between them untouched', () => {
	const html = render('The URL policy, then a CDP call & a <b>TTL</b> of 5 > 3.\n');
	assert.equal(
		html,
		'<p>The <a href="/reference/glossary/#url-policy" class="sm-term">URL policy</a>, then a <a href="/reference/glossary/#cdp" class="sm-term">CDP</a> call &amp; a <b><a href="/reference/glossary/#ttl" class="sm-term">TTL</a></b> of 5 &gt; 3.</p>\n',
	);
});

test('what is not running text is left alone and does not count as the first use', () => {
	const html = render(
		[
			'# The CDP heading',
			'',
			'`TTL` in code, [a browser slot](/x/) in a link, and:',
			'',
			'```sh',
			'curl --url-policy browser slot',
			'```',
			'',
			'| browser slot | CDP |',
			'| --- | --- |',
			'| URL policy | x |',
			'',
			'<kbd>TTL</kbd>',
			'',
			'And now a real mention of a browser slot and the URL policy.',
		].join('\n'),
	);
	// The heading names CDP, so the page is about it; the table header is not text, but the cell below it is.
	assert.deepEqual(links(html), [
		['URL policy', '/reference/glossary/#url-policy'],
		['browser slot', '/reference/glossary/#browser-slot'],
	]);
	assert.ok(html.includes('<kbd>TTL</kbd>'), html);
	assert.ok(!html.includes('<h1>The <a'), html);
});

test('a term that a heading names is not linked in the page, which is about it', () => {
	const html = render('## Browser slots\n\nA browser slot is taken for the length of an operation, within the URL policy.\n');
	assert.deepEqual(links(html), [['URL policy', '/reference/glossary/#url-policy']]);
});

test('the title of the page counts as a heading', () => {
	const html = render('A TTL ends a session, and so does a CDP error.\n', {}, PAGE, { title: 'How a TTL works' });
	assert.deepEqual(links(html), [['CDP', '/reference/glossary/#cdp']]);
});

test('inline HTML that holds a text keeps it from being linked, and the text after the tag is linked again', () => {
	const html = render('<kbd>TTL</kbd> and <a href="/x/">a CDP</a> and **<kbd>URL policy</kbd>**, then a TTL and a CDP.\n');
	assert.deepEqual(links(html), [
		['TTL', '/reference/glossary/#ttl'],
		['CDP', '/reference/glossary/#cdp'],
	]);
	assert.ok(html.startsWith('<p><kbd>TTL</kbd> and <a href="/x/">a CDP</a> and <strong><kbd>URL policy</kbd></strong>, then a <a '), html);
});

test('inline HTML that is not one of those, or that has been closed, does not keep a text from being linked', () => {
	assert.deepEqual(links(render('a <b>TTL</b> and <br> a CDP and <code>x</code> a browser slot\n')).length, 3);
});

test('what is not running text is told by the name of the element and by its classes', () => {
	for (const tag of ['a', 'code', 'pre', 'kbd', 'h1', 'h3', 'th', 'figure', 'summary', 'button']) assert.equal(skipsText(tag), true, tag);
	for (const tag of ['p', 'li', 'td', 'em', 'strong', 'blockquote', 'span', 'div', 'aside']) assert.equal(skipsText(tag), false, tag);
	assert.equal(skipsText('p', ['starlight-aside__title']), true);
	assert.equal(skipsText('div', ['not-content']), true);
	assert.equal(skipsText('p', ['intro']), false);
});

test('the entries that are not linked are not, and the longer term wins over the shorter', () => {
	const html = render('A session in a page. An ephemeral session ends.\n');
	assert.deepEqual(links(html), [['ephemeral session', '/reference/glossary/#ephemeral-session']]);
});

test('links carry the base path of the site', () => {
	assert.deepEqual(links(render('A browser slot.\n', { base: '/surfmonkey' })), [['browser slot', '/surfmonkey/reference/glossary/#browser-slot']]);
	assert.deepEqual(links(render('A browser slot.\n', { base: '/surfmonkey/' })), [['browser slot', '/surfmonkey/reference/glossary/#browser-slot']]);
	assert.deepEqual(links(render('A browser slot.\n', { base: '/' })), [['browser slot', '/reference/glossary/#browser-slot']]);
});

test('each page starts again: the first use is linked in every page', () => {
	const first = links(render('A browser slot.\n'));
	const second = links(render('Another browser slot.\n'));
	assert.deepEqual(first.map(([word]) => word), ['browser slot']);
	assert.deepEqual(second.map(([word]) => word), ['browser slot']);
});

test('the glossary page is not linked; its entries get the id that a link to them goes to', () => {
	const markdown = '**Browser slot** — One unit; see the CDP and the URL policy.\n\n**CDP** — The wire protocol.\n\n**Page** — A tab.\n\nNot an entry, about a browser slot.\n';
	const html = render(markdown, {}, GLOSSARY);
	assert.deepEqual(links(html), []);
	assert.ok(html.includes(`<p id="browser-slot" class="${ENTRY_CLASS}"><strong>Browser slot</strong>`), html);
	assert.ok(html.includes(`<p id="cdp" class="${ENTRY_CLASS}">`), html);
	assert.ok(html.includes(`<p id="page" class="${ENTRY_CLASS}">`), 'an entry that is not linked still has an id, so that it can be linked by hand');
	assert.ok(html.includes('<p>Not an entry'), html);
});

test('a paragraph of another page that starts in bold with a term is not an entry', () => {
	const html = render('**Browser slot** — said on a page that is not the glossary.\n');
	assert.ok(!html.includes('id="browser-slot"'), html);
});

test('pages that the configuration leaves alone, and MDX pages, are not linked', () => {
	const translated = new URL('file:///site/src/content/docs/es/guides/waiting.md');
	const skip = (file) => file.includes('/docs/es/');
	assert.deepEqual(links(render('A browser slot.\n', { skip }, translated)), []);
	assert.deepEqual(links(render('A browser slot.\n', { skip }, PAGE)).length, 1);
	assert.deepEqual(links(render('A browser slot.\n', {}, new URL('file:///site/src/content/docs/index.mdx'))), []);
});

test('a page without a file is linked, since nothing says it should not be', () => {
	const html = markdownToHtml('A browser slot.\n', { hastPlugins: [glossaryLinksPlugin({ entries, file: GLOSSARY })] }).html;
	assert.equal(links(html).length, 1);
});

test('the plugin has a digest of the glossary, which changes when the glossary does', () => {
	const a = glossaryLinksPlugin({ entries });
	const b = glossaryLinksPlugin({ entries: parseGlossary('**Other** — term.') });
	assert.match(a.glossary, /^[0-9a-f]{12}$/);
	assert.notEqual(a.glossary, b.glossary);
	assert.ok(JSON.stringify(a).includes(a.glossary), 'the digest is what Astro sees of the plugin when it hashes its configuration');
});
