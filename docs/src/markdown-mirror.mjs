// Every documentation page is mirrored as Markdown (`<path>.md`). The page that serves the mirror keeps what
// needs Astro; what turns a rendered page into text lives here, where it can run without Astro and be tested.
import { unified } from 'unified';
import rehypeParse from 'rehype-parse';
import rehypeRemark from 'rehype-remark';
import remarkGfm from 'remark-gfm';
import remarkStringify from 'remark-stringify';
import { remove } from 'unist-util-remove';
import { matches, select, selectAll } from 'hast-util-select';

/**
 * Root-relative links are made absolute so the mirror can be read anywhere:
 * `/guides/waiting/` becomes `https://…/surfmonkey/guides/waiting/`. Protocol-relative links (`//cdn…`) are
 * left as they are, and so is every link that is not root-relative.
 *
 * @param {string} markdown
 * @param {(rootRelativeUrl: string) => string} toAbsolute
 * @returns {string}
 */
export function absolutizeLinks(markdown, toAbsolute) {
	const abs = (/** @type {string} */ url) => (url.startsWith('//') ? url : toAbsolute(url));
	return rewriteMarkdownLinks(markdown, abs).replace(/\b(href|src)=(["'])(\/[^"']*)\2/g, (_, attr, quote, url) => `${attr}=${quote}${abs(url)}${quote}`);
}

/**
 * `[text](/path)` with the path made absolute. It is what `/\]\((\/[^)\s]*)\)/g` finds, found in one pass: that
 * expression reads to the end of the page from every `](/` that has no `)` after it, so a page with many of them
 * (a table of examples that never closes a link) takes a time that grows with the square of its length.
 *
 * @param {string} markdown
 * @param {(rootRelativeUrl: string) => string} abs
 * @returns {string}
 */
function rewriteMarkdownLinks(markdown, abs) {
	const rest = /[^)\s]*/y; // what a url is made of after its first character
	let out = '';
	let copied = 0; // markdown[0, copied) is in out
	let from = 0;
	for (;;) {
		const open = markdown.indexOf('](/', from);
		if (open < 0) break;
		const start = open + 2;
		rest.lastIndex = start + 1;
		rest.exec(markdown);
		const end = rest.lastIndex;
		if (markdown[end] === ')') {
			out += markdown.slice(copied, start) + abs(markdown.slice(start, end));
			copied = end;
			from = end + 1;
		} else {
			// No ) before a space or the end, so none of the `](/` that start inside what was read can close either.
			from = end;
		}
	}
	return out + markdown.slice(copied);
}

/**
 * The "Try it" placeholders of the endpoint pages are for the browser and say nothing in text.
 *
 * @param {string} markdown
 * @returns {string}
 */
export const withoutPlayground = (markdown) => markdown.replace(/^<div class="sm-tryit[^>]*><\/div>\n+/gm, '');

/**
 * Takes what the page is for out of the HTML that Astro rendered, and puts the rest in the shape that Markdown
 * has for it: Expressive Code frames and Mermaid figures become fenced code blocks.
 */
function cleanup() {
	return (/** @type {any} */ tree) => {
		remove(tree, (/** @type {any} */ n) => {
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
		for (const frame of selectAll('.expressive-code', tree)) {
			const pre = select('pre', frame);
			const code = select('code', frame);
			if (pre?.properties.dataLanguage && code) {
				if (!Array.isArray(code.properties.className)) code.properties.className = [];
				code.properties.className.push(`language-${pre.properties.dataLanguage}`);
			}
			const caption = select('figcaption', frame);
			if (caption) remove(frame, (/** @type {any} */ n) => n === caption);
		}
		// Mermaid figures → fenced mermaid code blocks.
		for (const fig of selectAll('.sm-mermaid', tree)) {
			const pre = select('pre.mermaid', fig);
			if (pre) {
				const code = { type: 'element', tagName: 'code', properties: { className: ['language-mermaid'] }, children: pre.children };
				pre.children = /** @type {any} */ ([code]);
				pre.properties = {};
			}
		}
		return tree;
	};
}

/**
 * The conversion of a rendered page (an HTML fragment) to Markdown.
 *
 * @returns {(html: string) => Promise<string>}
 */
export function createHtmlToMarkdown() {
	const pipeline = unified()
		.use(rehypeParse, { fragment: true })
		.use(cleanup)
		.use(rehypeRemark)
		.use(remarkGfm)
		.use(remarkStringify, { bullet: '-', fences: true, rule: '-' });
	return async (html) => String(await pipeline.process(html)).trim();
}
