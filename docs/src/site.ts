/**
 * Where the site lives. The documentation is served from the root of its own
 * domain (`https://surfmonkey.newfoundcodes.com`), so the base path is empty;
 * `SITE_URL` / `SITE_BASE` in the environment override both parts for previews
 * and for forks published as GitHub Pages project sites, which live under a
 * base path (see astro.config).
 *
 * Every root-relative link the site produces itself goes through `withBase`;
 * links inside Markdown content are rewritten by the base-links mdast plugin.
 *
 * Pages of a translation live under the code of their language (`/es/…`, see
 * `i18n.mjs`); `link` adds both the language and the base path to a link of a
 * component, and `sitePath` takes both off a pathname so that routes match.
 */
import english from './content/i18n/en.json';
import { stripLocale, withLocale } from './i18n.mjs';

const rawBase = import.meta.env.BASE_URL || '/';

/** The base path without a trailing slash, empty when the site is at the root. */
export const BASE = rawBase === '/' ? '' : rawBase.replace(/\/+$/, '');

/** Scheme and host of the deployment. */
export const SITE_ORIGIN = (import.meta.env.SITE || 'https://surfmonkey.newfoundcodes.com').replace(/\/+$/, '');

/** Absolute URL of the site root, base path included, without a trailing slash. */
export const SITE_URL = SITE_ORIGIN + BASE;

/** Prefixes a root-relative path with the base path; other values pass through. */
export function withBase(path: string): string {
	if (!path.startsWith('/') || path.startsWith('//')) return path;
	if (BASE && (path === BASE || path.startsWith(`${BASE}/`))) return path;
	return BASE + path;
}

/** Removes the base path from a pathname so route matching sees site-relative paths. */
export function stripBase(pathname: string): string {
	if (BASE && (pathname === BASE || pathname.startsWith(`${BASE}/`))) {
		const rest = pathname.slice(BASE.length);
		return rest === '' ? '/' : rest;
	}
	return pathname;
}

/** Absolute URL of a site-relative path (`/guides/x/` → `https://…/surfmonkey/guides/x/`). */
export function absoluteUrl(path: string): string {
	return SITE_URL + (path.startsWith('/') ? path : `/${path}`);
}

/** A link of a component, in the language of the page it is on and under the base path: `/guides/x/` → `/es/guides/x/`. */
export function link(path: string, locale?: string): string {
	return withBase(withLocale(path, locale));
}

/** The pathname of a page without the base path and without its language, for matching routes. */
export function sitePath(pathname: string): string {
	return stripLocale(stripBase(pathname));
}

type Translate = (key: string, options?: Record<string, unknown>) => string;

/** The words of en.json, for what is written in English wherever it stands. */
export const englishWords: Translate = (key, options = {}) =>
	((english as Record<string, string>)[key] ?? key).replace(/\{\{\s*(\w+)\s*\}\}/g, (_all, name) => String(options[name] ?? ''));

/**
 * The words and the language of the page that a component is on. Outside a Starlight page there is neither: the files
 * for agents (llms-full.txt) render the components of the home page on their own, in English, so the words are then
 * the ones of en.json.
 */
export function pageContext(locals: App.Locals): { t: Translate; locale: string | undefined } {
	try {
		return { t: locals.t as unknown as Translate, locale: locals.starlightRoute.locale };
	} catch {
		return { t: englishWords, locale: undefined };
	}
}
