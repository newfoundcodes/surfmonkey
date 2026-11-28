/**
 * The languages of the site, and the few pure functions that know about them.
 *
 * English is the language of the source and lives at the root of the domain
 * (`/guides/screenshots/`); every translation lives under its own code
 * (`/es/guides/screenshots/`) and is written in `src/content/docs/<code>/`
 * with the same file names as the English page it translates. A page with no
 * translation is still served under the code, in English, with Starlight's
 * notice on top ("fallback" pages), so every link of a translated page works.
 *
 * The Starlight configuration, the components, the route middleware, the
 * sitemap, the Markdown mirror and the translation checks all read this file,
 * so adding a language is one line here plus `src/content/i18n/<code>.json`.
 */

/** The translations. English is the language of the source and is not listed. */
export const TRANSLATIONS = Object.freeze({
	es: Object.freeze({ label: 'Español', lang: 'es' }),
});

export const ENGLISH = Object.freeze({ label: 'English', lang: 'en' });

/** Starlight's `locales` option: English at the root, then every translation. */
export function starlightLocales() {
	const locales = { root: { ...ENGLISH } };
	for (const [code, { label, lang }] of Object.entries(TRANSLATIONS)) locales[code] = { label, lang };
	return locales;
}

/** The codes of the translations. */
export const localeCodes = () => Object.keys(TRANSLATIONS);

/** `es` for `/es/guides/x/`, `es/guides/x` and `es`; undefined for an English path or id. */
export function localeOf(value) {
	const first = String(value).replace(/^\/+/, '').split('/')[0];
	return Object.hasOwn(TRANSLATIONS, first) ? first : undefined;
}

/**
 * Removes the language from a path or from a content id, keeping the form it
 * came in: `/es/guides/x/` → `/guides/x/`, `/es/` → `/`, `es/guides/x` →
 * `guides/x`, `es` → `` (the home page).
 */
export function stripLocale(value) {
	const lead = value.startsWith('/') ? '/' : '';
	const parts = value.replace(/^\/+/, '').split('/');
	if (!Object.hasOwn(TRANSLATIONS, parts[0])) return value;
	return lead + parts.slice(1).join('/');
}

/**
 * Puts a root-relative page path in a language: `/guides/x/` → `/es/guides/x/`.
 * What is not a page of the site stays as it is: files (`/openapi.json`,
 * `/llms.txt`), other hosts, anchors, relative links, paths already in a
 * language, and any language that is not a translation (English, undefined).
 */
export function withLocale(path, locale) {
	if (!locale || !Object.hasOwn(TRANSLATIONS, locale)) return path;
	if (!path.startsWith('/') || path.startsWith('//') || localeOf(path)) return path;
	const pathname = path.split(/[?#]/)[0];
	if ((pathname.split('/').pop() ?? '').includes('.')) return path;
	return pathname === '/' ? `/${locale}/${path.slice(1)}` : `/${locale}${path}`;
}

/** The id of the home page is `index` in the raw collection and `` in Starlight's routes. */
const normalize = (id) => (id === 'index' ? '' : id);

/**
 * The path of the Markdown mirror of a page, without extension: `guides/x` for
 * a page, `index` for the English home page and `es/index` for the Spanish one.
 */
export function mirrorPath(id) {
	const normal = normalize(id);
	const locale = localeOf(normal);
	if (normal === '') return 'index';
	return normal === locale ? `${locale}/index` : normal;
}

/** The address of a page under the site root, with a trailing slash: `/guides/x/`, `/es/` for the Spanish home page. */
export function pagePath(id) {
	const normal = normalize(id);
	return normal === '' ? '/' : `/${normal}/`;
}

/**
 * Which languages each page exists in. `ids` are the ids of the content
 * collection; the result maps the English id (`` for the home page) to the
 * language codes it has, each with the id of that page: `{ en: 'guides/x',
 * es: 'es/guides/x' }`. A translation whose English page is missing is kept
 * under its English id all the same, without `en`, so the checks can name it.
 */
export function pagesByLanguage(ids) {
	const groups = new Map();
	for (const raw of ids) {
		const id = normalize(raw);
		const locale = localeOf(id);
		const english = locale ? stripLocale(id) : id;
		const group = groups.get(english) ?? {};
		group[locale ?? 'en'] = id;
		groups.set(english, group);
	}
	return groups;
}

/** The `lang` of a language code: `es` → `es`, `en` → `en`. */
export const langOf = (code) => (code === 'en' ? ENGLISH.lang : TRANSLATIONS[code]?.lang);

/**
 * What the head of a page says about its languages. Starlight lists every
 * language as an alternate of every page, and a fallback page is its own
 * address; that tells a search engine that the English page exists twice. So:
 * a fallback page names the English page as its canonical address and is not
 * an alternate of anything, and a page lists as alternates only the languages
 * it really exists in.
 *
 * `translated` is the set of codes the page exists in besides English;
 * `englishUrl` is the absolute address of the English page.
 */
export function languageHead(head, { isFallback, translated, englishUrl }) {
	const keep = new Set(['x-default', ENGLISH.lang]);
	for (const code of translated) keep.add(langOf(code));
	const alternate = (e) => e.tag === 'link' && e.attrs?.rel === 'alternate' && e.attrs?.hreflang !== undefined;
	return head
		.filter((e) => (isFallback ? !alternate(e) : !alternate(e) || keep.has(e.attrs.hreflang)))
		.map((e) => {
			if (!isFallback) return e;
			if (e.tag === 'link' && e.attrs?.rel === 'canonical') return { ...e, attrs: { ...e.attrs, href: englishUrl } };
			if (e.tag === 'meta' && e.attrs?.property === 'og:url') return { ...e, attrs: { ...e.attrs, content: englishUrl } };
			return e;
		});
}
