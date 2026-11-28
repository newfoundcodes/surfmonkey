import { defineRouteMiddleware } from '@astrojs/starlight/route-data';
import { getCollection } from 'astro:content';
import { languageHead, mirrorPath, pagePath, pagesByLanguage, stripLocale } from './i18n.mjs';
import { SITE_URL, englishWords, withBase } from './site';

const SITE_NAME = 'Surfmonkey';
const AUTHOR = { '@type': 'Person', name: 'Nathanne Isip', url: 'https://github.com/nthnn' };
const PUBLISHER = {
	'@type': 'Organization',
	name: SITE_NAME,
	url: 'https://surfmonkey.newfoundcodes.com',
	logo: { '@type': 'ImageObject', url: 'https://surfmonkey.newfoundcodes.com/apple-touch-icon.png' },
};

/** The sections of the site: the first segment of a page's address, with the words of each in `sm.section.<name>`. */
const SECTIONS = ['getting-started', 'guides', 'cookbook', 'concepts', 'configuration', 'deployment', 'operations', 'api', 'reference', 'project'];

/** Which languages each page exists in, from the content collection; the same for every page, so it is read once. */
let languages: Map<string, Record<string, string>> | undefined;
async function pageLanguages() {
	languages ??= pagesByLanguage((await getCollection('docs', (e) => !e.data.draft)).map((e) => e.id));
	return languages;
}

/**
 * Adds SEO and machine-readability tags to every page: a Markdown alternate,
 * keywords, article metadata and JSON-LD structured data (WebSite,
 * SoftwareApplication, TechArticle and BreadcrumbList).
 */
export const onRequest = defineRouteMiddleware(async (context) => {
	const route = context.locals.starlightRoute;
	const { entry, head, lastUpdated, locale, lang, isFallback } = route;
	// What the head says about the page is in the language of its text, which is English on a page that is not translated yet.
	const t = isFallback ? englishWords : context.locals.t;
	const site = context.site ?? new URL('https://surfmonkey.newfoundcodes.com');

	// A page that is not translated yet is served under the language with the English text: it is the English
	// page for everything that reads the head (its address, its Markdown, its language), and says so.
	const english = stripLocale(route.id);
	const englishUrl = new URL(withBase(pagePath(english)), site).href;
	const translated = Object.keys((await pageLanguages()).get(english) ?? {}).filter((code) => code !== 'en');
	head.splice(0, head.length, ...languageHead(head, { isFallback: Boolean(isFallback), translated: new Set(translated), englishUrl }));
	const contentLang = isFallback ? 'en' : lang;

	// The site root of this language, including the base path, with a trailing slash.
	const home = `${SITE_URL}${locale && !isFallback ? `/${locale}` : ''}/`;
	const pathname = context.url.pathname.replace(/\/+$/, '');
	const canonical = isFallback ? englishUrl : new URL(`${pathname}/`, site).href.replace(/\/\/$/, '/');
	const isIndex = english === '';
	const markdownUrl = new URL(withBase(`/${mirrorPath(isFallback ? english : route.id)}.md`), site).href;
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

	const segments = stripLocale(entry.id).split('/').filter(Boolean);
	const sectionName = segments[0] ?? '';
	const sectionLabel = SECTIONS.includes(sectionName) ? t(`sm.section.${sectionName}` as 'sm.section.guides') : t('sm.section.default');

	head.push(
		{ tag: 'link', attrs: { rel: 'alternate', type: 'text/markdown', title: `${entry.data.title} (Markdown)`, href: markdownUrl } },
		{ tag: 'meta', attrs: { name: 'keywords', content: Array.from(new Set(keywords)).join(', ') } },
		{ tag: 'meta', attrs: { name: 'twitter:title', content: entry.data.title } },
		{ tag: 'meta', attrs: { property: 'article:author', content: AUTHOR.name } },
		{ tag: 'meta', attrs: { property: 'article:section', content: sectionLabel } },
		{ tag: 'meta', attrs: { name: 'docsearch:language', content: contentLang } },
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
	const crumbs: Array<{ name: string; item: string }> = [{ name: t('sm.nav.documentation'), item: home }];
	if (!isIndex) {
		if (segments.length > 1 && SECTIONS.includes(sectionName)) {
			crumbs.push({ name: sectionLabel, item: `${home}${sectionName}/` });
		}
		crumbs.push({ name: entry.data.title, item: canonical });
	}

	const graph: Record<string, unknown>[] = [
		{
			'@type': 'WebSite',
			'@id': `${home}#website`,
			url: home,
			name: t('sm.site.name'),
			description: t('sm.site.description'),
			inLanguage: contentLang,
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
			description: t('sm.site.app'),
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
			inLanguage: contentLang,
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
