import type { APIRoute, GetStaticPaths } from 'astro';
import { getCollection, render, type CollectionEntry } from 'astro:content';
import { experimental_AstroContainer } from 'astro/container';
import mdxServer from '@astrojs/mdx/server.js';
import { unified } from 'unified';
import rehypeParse from 'rehype-parse';
import rehypeRemark from 'rehype-remark';
import remarkGfm from 'remark-gfm';
import remarkStringify from 'remark-stringify';
import { remove } from 'unist-util-remove';
import { matches, select, selectAll } from 'hast-util-select';
import type { RootContent } from 'hast';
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

const pipeline = unified()
	.use(rehypeParse, { fragment: true })
	.use(function cleanup() {
		return (tree) => {
			remove(tree, (node) => {
				const n = node as RootContent;
				return (
					n.type === 'comment' ||
					matches('script', n) ||
					matches('style', n) ||
					matches('.sm-page-tools', n) ||
					matches('.sl-anchor-link', n) ||
					matches('.sr-only', n)
				);
			});
			// Expressive Code frames → plain code blocks with a language class.
			for (const frame of selectAll('.expressive-code', tree as Parameters<typeof selectAll>[1])) {
				const pre = select('pre', frame);
				const code = select('code', frame);
				if (pre?.properties.dataLanguage && code) {
					if (!Array.isArray(code.properties.className)) code.properties.className = [];
					code.properties.className.push(`language-${pre.properties.dataLanguage}`);
				}
				const caption = select('figcaption', frame);
				if (caption) remove(frame, (n) => n === caption);
			}
			// Mermaid figures → fenced mermaid code blocks.
			for (const fig of selectAll('.sm-mermaid', tree as Parameters<typeof selectAll>[1])) {
				const pre = select('pre.mermaid', fig);
				if (pre) {
					const code = { type: 'element' as const, tagName: 'code', properties: { className: ['language-mermaid'] }, children: pre.children };
					pre.children = [code];
					pre.properties = {};
				}
			}
			return tree;
		};
	})
	.use(rehypeRemark)
	.use(remarkGfm)
	.use(remarkStringify, { bullet: '-', fences: true, rule: '-' });

let container: experimental_AstroContainer | undefined;

/**
 * Root-relative links are made absolute so the mirror can be read anywhere:
 * `/guides/waiting/` → `https://…/surfmonkey/guides/waiting/`. Links that
 * already carry the base path (HTML rendered by Astro) are not prefixed twice.
 */
function absolutizeLinks(markdown: string): string {
	const abs = (url: string) => (url.startsWith('//') ? url : SITE_ORIGIN + withBase(url));
	return markdown
		.replace(/\]\((\/[^)\s]*)\)/g, (_, url: string) => `](${abs(url)})`)
		.replace(/\b(href|src)=(["'])(\/[^"']*)\2/g, (_, attr: string, quote: string, url: string) => `${attr}=${quote}${abs(url)}${quote}`);
}

/** The "Try it" placeholders of the endpoint pages are for the browser and say nothing in text. */
const withoutPlayground = (markdown: string) => markdown.replace(/^<div class="sm-tryit[^>]*><\/div>\n+/gm, '');

async function toMarkdown(entry: Entry, context: Parameters<APIRoute>[0]): Promise<string> {
	const isMdx = entry.filePath?.endsWith('.mdx');
	if (!isMdx && entry.body) {
		return absolutizeLinks(withoutPlayground(entry.body).trim());
	}
	container ??= await experimental_AstroContainer.create({ renderers: [{ name: 'astro:jsx', ssr: mdxServer }] });
	const { Content } = await render(entry);
	const html = await container.renderToString(Content, context);
	const file = await pipeline.process(html);
	return absolutizeLinks(String(file).trim());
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
