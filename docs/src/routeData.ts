import { defineRouteMiddleware } from '@astrojs/starlight/route-data';
import { SITE_URL, withBase } from './site';

const SITE_NAME = 'Surfmonkey';
const AUTHOR = { '@type': 'Person', name: 'Nathanne Isip', url: 'https://github.com/nthnn' };
const PUBLISHER = {
	'@type': 'Organization',
	name: SITE_NAME,
	url: 'https://surfmonkey.newfoundcodes.com',
	logo: { '@type': 'ImageObject', url: 'https://surfmonkey.newfoundcodes.com/apple-touch-icon.png' },
};

/** Section labels used for breadcrumbs, derived from the first path segment. */
const SECTION_LABELS: Record<string, string> = {
	'getting-started': 'Getting started',
	guides: 'Guides',
	cookbook: 'Cookbook',
	concepts: 'Concepts',
	configuration: 'Configuration',
	deployment: 'Deployment',
	operations: 'Operations',
	api: 'API',
	reference: 'Reference',
	project: 'Project',
};

/**
 * Adds SEO and machine-readability tags to every page: a Markdown alternate,
 * keywords, article metadata and JSON-LD structured data (WebSite,
 * SoftwareApplication, TechArticle and BreadcrumbList).
 */
export const onRequest = defineRouteMiddleware((context) => {
	const route = context.locals.starlightRoute;
	const { entry, head, lastUpdated } = route;
	const site = context.site ?? new URL('https://surfmonkey.newfoundcodes.com');
	// The site root including the base path, with a trailing slash.
	const home = `${SITE_URL}/`;
	const pathname = context.url.pathname.replace(/\/+$/, '');
	const canonical = new URL(`${pathname}/`, site).href.replace(/\/\/$/, '/');
	const isIndex = entry.id === 'index' || entry.id === '';
	const markdownPath = isIndex ? withBase('/index.md') : `${pathname}.md`;
	const markdownUrl = new URL(markdownPath, site).href;
	const description = entry.data.description ?? '';
	const keywords = [
		'surfmonkey',
		'headless chromium',
		'browser automation api',
		'screenshot api',
		'pdf api',
		'web scraping api',
		'chrome devtools protocol',
		'go',
		...((entry.data as { keywords?: string[] }).keywords ?? []),
	];

	head.push(
		{ tag: 'link', attrs: { rel: 'alternate', type: 'text/markdown', title: `${entry.data.title} (Markdown)`, href: markdownUrl } },
		{ tag: 'meta', attrs: { name: 'keywords', content: Array.from(new Set(keywords)).join(', ') } },
		{ tag: 'meta', attrs: { name: 'twitter:title', content: entry.data.title } },
		{ tag: 'meta', attrs: { property: 'article:author', content: AUTHOR.name } },
		{ tag: 'meta', attrs: { property: 'article:section', content: SECTION_LABELS[entry.id.split('/')[0] ?? ''] ?? 'Documentation' } },
		{ tag: 'meta', attrs: { name: 'docsearch:language', content: 'en' } },
		{ tag: 'meta', attrs: { name: 'docsearch:version', content: 'latest' } },
		{ tag: 'meta', attrs: { name: 'markdown-url', content: markdownUrl } },
	);
	if (description) {
		head.push({ tag: 'meta', attrs: { name: 'twitter:description', content: description } });
	}
	if (lastUpdated) {
		head.push({ tag: 'meta', attrs: { property: 'article:modified_time', content: lastUpdated.toISOString() } });
	}

	// Breadcrumbs: Home → Section → Page.
	const segments = entry.id.split('/').filter(Boolean);
	const crumbs: Array<{ name: string; item: string }> = [{ name: 'Documentation', item: home }];
	if (!isIndex) {
		const section = segments[0] ?? '';
		if (segments.length > 1 && SECTION_LABELS[section]) {
			crumbs.push({ name: SECTION_LABELS[section]!, item: `${home}${section}/` });
		}
		crumbs.push({ name: entry.data.title, item: canonical });
	}

	const graph: Record<string, unknown>[] = [
		{
			'@type': 'WebSite',
			'@id': `${home}#website`,
			url: home,
			name: `${SITE_NAME} Documentation`,
			description:
				'Documentation for Surfmonkey, the Go server that exposes headless Chromium as a comprehensive HTTP API.',
			inLanguage: 'en',
			publisher: PUBLISHER,
		},
		{
			'@type': 'SoftwareApplication',
			'@id': `${home}#software`,
			name: SITE_NAME,
			applicationCategory: 'DeveloperApplication',
			operatingSystem: 'Linux, macOS, Windows',
			softwareVersion: '1.x',
			license: 'https://opensource.org/licenses/MIT',
			url: 'https://github.com/newfoundcodes/surfmonkey',
			downloadUrl: 'https://github.com/newfoundcodes/surfmonkey/releases',
			author: AUTHOR,
			offers: { '@type': 'Offer', price: '0', priceCurrency: 'USD' },
			description:
				'Headless Chromium as an HTTP API: screenshots, PDFs, scraping, emulation, sessions, interception and automation.',
		},
		{
			'@type': 'BreadcrumbList',
			itemListElement: crumbs.map((c, i) => ({ '@type': 'ListItem', position: i + 1, name: c.name, item: c.item })),
		},
	];
	if (!isIndex) {
		graph.push({
			'@type': 'TechArticle',
			'@id': `${canonical}#article`,
			headline: entry.data.title,
			description,
			url: canonical,
			inLanguage: 'en',
			isPartOf: { '@id': `${home}#website` },
			about: { '@id': `${home}#software` },
			author: AUTHOR,
			publisher: PUBLISHER,
			...(lastUpdated ? { dateModified: lastUpdated.toISOString() } : {}),
			encoding: [{ '@type': 'MediaObject', encodingFormat: 'text/markdown', contentUrl: markdownUrl }],
			keywords: Array.from(new Set(keywords)).join(', '),
		});
	}

	head.push({
		tag: 'script',
		attrs: { type: 'application/ld+json' },
		content: JSON.stringify({ '@context': 'https://schema.org', '@graph': graph }),
	});
});
