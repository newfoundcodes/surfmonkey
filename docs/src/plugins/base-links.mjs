/**
 * Sätteri mdast plugin that prefixes the site's base path to root-relative
 * URLs in Markdown content: links, images, link definitions and raw HTML
 * `href`/`src` attributes. Astro only applies `base` to its own routing, so a
 * page written as `[Waiting](/guides/waiting/)` would otherwise point at the
 * host root when the site is served as a GitHub Pages project site.
 *
 * Protocol-relative (`//`), absolute (`https://`), anchor (`#`) and relative
 * URLs are left alone, as are paths that already carry the base.
 *
 * @param {string} base the configured base path, e.g. `/surfmonkey` or `/`
 */
export function baseLinksPlugin(base) {
	const prefix = !base || base === '/' ? '' : base.replace(/\/+$/, '');
	const rewrite = (url) => {
		if (!prefix || typeof url !== 'string') return url;
		if (!url.startsWith('/') || url.startsWith('//')) return url;
		if (url === prefix || url.startsWith(`${prefix}/`)) return url;
		return prefix + url;
	};
	const rewriteHtml = (html) => html.replace(/\b(href|src)=(["'])(\/[^"']*)\2/g, (m, attr, quote, url) => `${attr}=${quote}${rewrite(url)}${quote}`);
	const visitUrl = (node, ctx) => {
		const next = rewrite(node.url);
		if (next !== node.url) ctx.setProperty(node, 'url', next);
	};
	return {
		name: 'surfmonkey-base-links',
		link: visitUrl,
		image: visitUrl,
		definition: visitUrl,
		html(node, ctx) {
			if (!prefix) return;
			const next = rewriteHtml(node.value);
			if (next !== node.value) ctx.setProperty(node, 'value', next);
		},
	};
}
