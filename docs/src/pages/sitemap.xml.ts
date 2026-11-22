import type { APIRoute } from 'astro';
import { getCollection } from 'astro:content';
import { execFileSync } from 'node:child_process';
import path from 'node:path';
import { SITE_URL as SITE } from '../site';

export const prerender = true;

function priorityFor(id: string): string {
	if (id === 'index' || id === '') return '1.0';
	if (id.startsWith('getting-started/')) return '0.9';
	if (id.startsWith('api/') || id.startsWith('guides/') || id.startsWith('cookbook/')) return '0.8';
	if (id.startsWith('project/')) return '0.4';
	return '0.7';
}

function changefreqFor(id: string): string {
	if (id.startsWith('api/endpoints/') || id.startsWith('reference/')) return 'weekly';
	if (id.startsWith('project/changelog')) return 'weekly';
	return 'monthly';
}

/** Last commit date of a file, falling back to the build time. */
function lastModified(filePath: string | undefined, fallback: string): string {
	if (!filePath) return fallback;
	try {
		const out = execFileSync('git', ['log', '-1', '--format=%cI', '--', path.resolve(filePath)], {
			encoding: 'utf8',
			stdio: ['ignore', 'pipe', 'ignore'],
		}).trim();
		return out || fallback;
	} catch {
		return fallback;
	}
}

const escape = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

/**
 * A single sitemap with lastmod, changefreq and priority for every page plus
 * the machine readable assets. Starlight's own sitemap-index.xml is kept too.
 */
export const GET: APIRoute = async () => {
	const now = new Date().toISOString();
	const entries = await getCollection('docs', (e) => !e.data.draft && e.id !== '404');
	const urls = entries
		.map((entry) => {
			const slug = entry.id === 'index' || entry.id === '' ? '' : `${entry.id}/`;
			return {
				loc: `${SITE}/${slug}`,
				lastmod: lastModified(entry.filePath, now),
				changefreq: changefreqFor(entry.id),
				priority: priorityFor(entry.id),
				alternate: `${SITE}/${slug ? entry.id : 'index'}.md`,
			};
		})
		.sort((a, b) => a.loc.localeCompare(b.loc));

	const extras = [
		{ loc: `${SITE}/openapi.json`, changefreq: 'weekly', priority: '0.8' },
		{ loc: `${SITE}/openapi.yaml`, changefreq: 'weekly', priority: '0.6' },
		{ loc: `${SITE}/llms.txt`, changefreq: 'weekly', priority: '0.6' },
		{ loc: `${SITE}/llms-full.txt`, changefreq: 'weekly', priority: '0.5' },
		{ loc: `${SITE}/reference.json`, changefreq: 'weekly', priority: '0.4' },
	];

	const xml = [
		'<?xml version="1.0" encoding="UTF-8"?>',
		'<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" xmlns:xhtml="http://www.w3.org/1999/xhtml">',
		...urls.map((u) =>
			[
				'  <url>',
				`    <loc>${escape(u.loc)}</loc>`,
				`    <lastmod>${u.lastmod}</lastmod>`,
				`    <changefreq>${u.changefreq}</changefreq>`,
				`    <priority>${u.priority}</priority>`,
				`    <xhtml:link rel="alternate" type="text/markdown" href="${escape(u.alternate)}"/>`,
				'  </url>',
			].join('\n'),
		),
		...extras.map((u) =>
			['  <url>', `    <loc>${escape(u.loc)}</loc>`, `    <lastmod>${now}</lastmod>`, `    <changefreq>${u.changefreq}</changefreq>`, `    <priority>${u.priority}</priority>`, '  </url>'].join('\n'),
		),
		'</urlset>',
		'',
	].join('\n');

	return new Response(xml, { headers: { 'Content-Type': 'application/xml; charset=utf-8' } });
};
