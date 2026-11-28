import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
	ENGLISH,
	TRANSLATIONS,
	languageHead,
	localeCodes,
	localeOf,
	mirrorPath,
	pagePath,
	pagesByLanguage,
	starlightLocales,
	stripLocale,
	withLocale,
} from './i18n.mjs';

test('English is the root of the site and every translation has a code of its own', () => {
	const locales = starlightLocales();
	assert.deepEqual(locales.root, { label: 'English', lang: 'en' });
	assert.deepEqual(Object.keys(locales), ['root', ...localeCodes()]);
	assert.ok(localeCodes().includes('es'));
	for (const [code, t] of Object.entries(TRANSLATIONS)) {
		assert.match(code, /^[a-z]{2,3}(-[a-z0-9]+)?$/, 'a code is a path segment, so it is lower case');
		assert.deepEqual(locales[code], { label: t.label, lang: t.lang });
		assert.notEqual(t.lang, ENGLISH.lang);
	}
});

test('the language of a path or an id is its first segment, and only when that is a code', () => {
	assert.equal(localeOf('/es/guides/x/'), 'es');
	assert.equal(localeOf('es/guides/x'), 'es');
	assert.equal(localeOf('es'), 'es');
	assert.equal(localeOf('/es'), 'es');
	assert.equal(localeOf('/guides/es/'), undefined);
	assert.equal(localeOf('/essays/'), undefined, 'a page that merely starts with the letters is not a translation');
	assert.equal(localeOf('/'), undefined);
	assert.equal(localeOf(''), undefined);
	assert.equal(localeOf('constructor'), undefined, 'the codes are an own-property lookup');
});

test('stripping the language keeps the shape the value came in', () => {
	assert.equal(stripLocale('/es/guides/x/'), '/guides/x/');
	assert.equal(stripLocale('/es/guides/x'), '/guides/x');
	assert.equal(stripLocale('/es/'), '/');
	assert.equal(stripLocale('/es'), '/');
	assert.equal(stripLocale('es/guides/x'), 'guides/x');
	assert.equal(stripLocale('es'), '');
	assert.equal(stripLocale('/guides/x/'), '/guides/x/');
	assert.equal(stripLocale('/essays/'), '/essays/');
	assert.equal(stripLocale('/guides/es/x/'), '/guides/es/x/');
});

test('a page path is put in a language, and what is not a page is left alone', () => {
	assert.equal(withLocale('/guides/x/', 'es'), '/es/guides/x/');
	assert.equal(withLocale('/', 'es'), '/es/');
	assert.equal(withLocale('/guides/x/#heading', 'es'), '/es/guides/x/#heading');
	assert.equal(withLocale('/guides/x/?a=1', 'es'), '/es/guides/x/?a=1');
	assert.equal(withLocale('/#top', 'es'), '/es/#top');
	assert.equal(withLocale('/es/guides/x/', 'es'), '/es/guides/x/', 'already there');
	for (const notAPage of ['/openapi.json', '/llms.txt', '/guides/x.md', '/sitemap.xml', '/feed.xml', 'https://github.com/x', '//cdn.example/x/', '#heading', 'guides/x/', 'mailto:a@b.c']) {
		assert.equal(withLocale(notAPage, 'es'), notAPage, notAPage);
	}
	assert.equal(withLocale('/guides/x/', undefined), '/guides/x/', 'English is the root');
	assert.equal(withLocale('/guides/x/', 'en'), '/guides/x/');
	assert.equal(withLocale('/guides/x/', 'xx'), '/guides/x/', 'a language that is not configured is not invented');
	assert.equal(withLocale('/guides/x/', '__proto__'), '/guides/x/');
	assert.equal(stripLocale(withLocale('/guides/x/', 'es')), '/guides/x/', 'the two undo each other');
});

test('the home page and the pages have an address and a Markdown mirror in every language', () => {
	assert.equal(mirrorPath('index'), 'index');
	assert.equal(mirrorPath(''), 'index');
	assert.equal(mirrorPath('es'), 'es/index');
	assert.equal(mirrorPath('guides/x'), 'guides/x');
	assert.equal(mirrorPath('es/guides/x'), 'es/guides/x');
	assert.equal(pagePath('index'), '/');
	assert.equal(pagePath(''), '/');
	assert.equal(pagePath('es'), '/es/');
	assert.equal(pagePath('guides/x'), '/guides/x/');
	assert.equal(pagePath('es/guides/x'), '/es/guides/x/');
});

test('pages are grouped by the English id they translate', () => {
	const groups = pagesByLanguage(['index', 'es', 'guides/a', 'guides/b', 'es/guides/a', 'es/guides/orphan']);
	assert.deepEqual(Object.fromEntries(groups), {
		'': { en: '', es: 'es' },
		'guides/a': { en: 'guides/a', es: 'es/guides/a' },
		'guides/b': { en: 'guides/b' },
		'guides/orphan': { es: 'es/guides/orphan' },
	});
});

const head = (lang) => [
	{ tag: 'link', attrs: { rel: 'canonical', href: `https://x.test/${lang}/page/` } },
	{ tag: 'meta', attrs: { property: 'og:url', content: `https://x.test/${lang}/page/` } },
	{ tag: 'link', attrs: { rel: 'alternate', hreflang: 'en', href: 'https://x.test/page/' } },
	{ tag: 'link', attrs: { rel: 'alternate', hreflang: 'es', href: 'https://x.test/es/page/' } },
	{ tag: 'link', attrs: { rel: 'alternate', hreflang: 'x-default', href: 'https://x.test/page/' } },
	{ tag: 'link', attrs: { rel: 'alternate', type: 'text/markdown', href: 'https://x.test/page.md' } },
	{ tag: 'meta', attrs: { name: 'description', content: 'd' } },
];
const hreflangs = (h) => h.filter((e) => e.attrs?.hreflang).map((e) => e.attrs.hreflang);

test('a page lists as alternates only the languages it exists in', () => {
	const translated = languageHead(head('en'), { isFallback: false, translated: new Set(['es']), englishUrl: 'https://x.test/page/' });
	assert.deepEqual(hreflangs(translated), ['en', 'es', 'x-default']);
	const alone = languageHead(head('en'), { isFallback: false, translated: new Set(), englishUrl: 'https://x.test/page/' });
	assert.deepEqual(hreflangs(alone), ['en', 'x-default'], 'there is no Spanish page to point to');
	assert.equal(alone.find((e) => e.attrs?.rel === 'canonical').attrs.href, 'https://x.test/en/page/', 'the canonical address is left as Starlight made it');
	assert.equal(alone.length, head('en').length - 1, 'only the alternate went away; the Markdown alternate stays');
});

test('a fallback page is the English page under another address', () => {
	const out = languageHead(head('es'), { isFallback: true, translated: new Set(), englishUrl: 'https://x.test/page/' });
	assert.deepEqual(hreflangs(out), []);
	assert.equal(out.find((e) => e.attrs?.rel === 'canonical').attrs.href, 'https://x.test/page/');
	assert.equal(out.find((e) => e.attrs?.property === 'og:url').attrs.content, 'https://x.test/page/');
	assert.ok(out.some((e) => e.attrs?.type === 'text/markdown'), 'what is not about languages is untouched');
	assert.ok(out.some((e) => e.attrs?.name === 'description'));
});

test('the head given is not changed', () => {
	const input = head('es');
	const copy = structuredClone(input);
	languageHead(input, { isFallback: true, translated: new Set(), englishUrl: 'https://x.test/page/' });
	assert.deepEqual(input, copy);
});
