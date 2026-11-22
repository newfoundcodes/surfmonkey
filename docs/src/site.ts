/**
 * Where the site lives. The documentation is served from the root of its own
 * domain (`https://surfmonkey.newfoundcodes.com`), so the base path is empty;
 * `SITE_URL` / `SITE_BASE` in the environment override both parts for previews
 * and for forks published as GitHub Pages project sites, which live under a
 * base path (see astro.config).
 *
 * Every root-relative link the site produces itself goes through `withBase`;
 * links inside Markdown content are rewritten by the base-links mdast plugin.
 */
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
