import type { APIRoute, GetStaticPaths } from 'astro';
import { getCollection, render, type CollectionEntry } from 'astro:content';
import { experimental_AstroContainer } from 'astro/container';
import mdxServer from '@astrojs/mdx/server.js';
import { absolutizeLinks, createHtmlToMarkdown, withoutPlayground } from '../markdown-mirror.mjs';
import { SITE_ORIGIN, SITE_URL as SITE, withBase } from '../site';

export const prerender = true;

type Entry = CollectionEntry<'docs'>;

/**
 * Every documentation page is mirrored as plain Markdown at `<path>.md` so
 * agents, LLM tooling and `curl` users can read it without HTML. Pages written
 * in Markdown are served from their source; MDX pages are rendered and
 * converted back to Markdown so components become plain text.
 */
export const getStaticPaths: GetStaticPaths = async () => {
	const entries = await getCollection('docs', (e) => !e.data.draft && e.id !== '404');
	return entries.map((entry) => ({
		params: { slug: entry.id === 'index' || entry.id === '' ? 'index' : entry.id },
		props: { entry },
	}));
};

const htmlToMarkdown = createHtmlToMarkdown();

let container: experimental_AstroContainer | undefined;

const toAbsolute = (url: string) => SITE_ORIGIN + withBase(url);

async function toMarkdown(entry: Entry, context: Parameters<APIRoute>[0]): Promise<string> {
	const isMdx = entry.filePath?.endsWith('.mdx');
	if (!isMdx && entry.body) {
		return absolutizeLinks(withoutPlayground(entry.body).trim(), toAbsolute);
	}
	container ??= await experimental_AstroContainer.create({ renderers: [{ name: 'astro:jsx', ssr: mdxServer }] });
	const { Content } = await render(entry);
	const html = await container.renderToString(Content, context);
	return absolutizeLinks(await htmlToMarkdown(html), toAbsolute);
}

export const GET: APIRoute = async (context) => {
	const entry = context.props.entry as Entry;
	const slug = entry.id === 'index' || entry.id === '' ? '' : entry.id;
	const url = `${SITE}/${slug}${slug ? '/' : ''}`;
	const body = await toMarkdown(entry, context);
	const lines = [
		'---',
		`title: ${JSON.stringify(entry.data.title)}`,
		...(entry.data.description ? [`description: ${JSON.stringify(entry.data.description)}`] : []),
		`url: ${url}`,
		`source: ${url.replace(/\/$/, '')}${slug ? '' : '/index'}.md`,
		'site: Surfmonkey Documentation',
		'license: MIT',
		'---',
		'',
		`# ${entry.data.title}`,
		'',
		...(entry.data.description ? [`> ${entry.data.description}`, ''] : []),
		body,
		'',
	];
	return new Response(lines.join('\n'), {
		headers: {
			'Content-Type': 'text/markdown; charset=utf-8',
			'X-Robots-Tag': 'index, follow',
		},
	});
};
