/**
 * Sätteri hast plugin that links the terms of the glossary.
 *
 * The first time a page uses a term of the glossary (`browser slot`, `TTL`, `waitUntil`), the plugin makes the words
 * a link to the entry of the term, so a reader who does not know them is one click from what they mean. Only the
 * first use on a page is linked: a page that repeats a term does not turn into a page of links. Left alone are:
 *
 * - code, links, headings, table headers, figures and the like: what is written there is not running text;
 * - a term that a heading of the page names, the page being about it;
 * - the terms that the glossary says are not linked (everyday words such as page and session);
 * - the glossary page itself, which gets an id on each of its entries instead, so that a link can land on one;
 * - the pages in another language than English (the glossary is English), and MDX pages, which are made of components.
 *
 * What is a term, how it is found in text and how an entry is named is src/glossary.mjs.
 */
import { fileURLToPath } from 'node:url';
import { GLOSSARY_PAGE, glossaryDigest, termFinder } from '../glossary.mjs';

/** The elements whose text is not running text. */
const SKIPPED_TAGS = new Set([
	'a', 'abbr', 'button', 'code', 'dfn', 'figcaption', 'figure', 'h1', 'h2', 'h3', 'h4', 'h5', 'h6', 'kbd', 'label',
	'math', 'option', 'pre', 'samp', 'script', 'select', 'style', 'summary', 'svg', 'textarea', 'th', 'title', 'var',
]);
/** The classes of elements whose text is not running text either: the title of an aside, what the site fills in. */
const SKIPPED_CLASSES = new Set(['not-content', 'sm-tryit', 'sr-only', 'starlight-aside__title']);

/** The class of a link to the glossary, which the styles of the site know. */
export const TERM_CLASS = 'sm-term';
/** The class of an entry on the glossary page. */
export const ENTRY_CLASS = 'sm-glossary-entry';

const HEADING = /^h[1-6]$/;
const KEY = 'surfmonkeyGlossary';

/** @param {any} node */
function classesOf(node) {
	const value = node.properties?.className;
	if (!value) return [];
	return (Array.isArray(value) ? value : String(value).split(/\s+/)).map(String);
}

/**
 * Whether the text of an element of this name, with these classes, is not running text.
 *
 * @param {string} tagName
 * @param {string[]} classNames
 */
export const skipsText = (tagName, classNames = []) => SKIPPED_TAGS.has(tagName) || classNames.some((name) => SKIPPED_CLASSES.has(name));

const RAW_OPEN = /^<([a-z][a-z0-9-]*)\b[^>]*?(?<!\/)>$/i;
const RAW_CLOSE = /^<\/([a-z][a-z0-9-]*)\s*>$/i;

/**
 * Whether a raw tag that comes before a node, among its siblings, opens an element that is still open at the node.
 * Inline HTML in Markdown (`a <kbd>TTL</kbd>`) is not an element of the tree but a raw node for each tag with the text
 * between them, so the elements that hold such a text are found by reading the tags.
 *
 * @param {any} node
 * @param {any} ctx
 */
function insideRawTag(node, ctx) {
	const parent = ctx.parent(node);
	const siblings = parent?.children ?? [];
	/** @type {string[]} */
	const closed = [];
	for (let i = (ctx.indexOf(node) ?? 0) - 1; i >= 0; i--) {
		const sibling = siblings[i];
		if (sibling?.type !== 'raw') continue;
		const tag = String(sibling.value).trim();
		const close = RAW_CLOSE.exec(tag);
		if (close) {
			closed.push((close[1] ?? '').toLowerCase());
			continue;
		}
		const open = RAW_OPEN.exec(tag);
		if (!open) continue;
		const name = (open[1] ?? '').toLowerCase();
		const closedAt = closed.lastIndexOf(name);
		if (closedAt >= 0) closed.splice(closedAt, 1);
		else if (SKIPPED_TAGS.has(name)) return true;
	}
	return false;
}

/**
 * Whether a text sits inside something that is not running text.
 *
 * @param {any} node
 * @param {any} ctx
 */
function inSkippedElement(node, ctx) {
	for (let at = node; at; at = ctx.parent(at)) {
		if (at.type === 'element' && skipsText(at.tagName, classesOf(at))) return true;
		if (insideRawTag(at, ctx)) return true;
	}
	return false;
}

/**
 * @param {object} options
 * @param {import('../glossary.mjs').Entry[]} options.entries the glossary, from parseGlossary
 * @param {string} [options.base] the base path of the site, `/` or `/surfmonkey`
 * @param {URL | string} [options.file] the file of the glossary page, which gets ids instead of links
 * @param {(file: string) => boolean} [options.skip] whether a page is left alone, from the path of its file
 */
export function glossaryLinksPlugin({ entries, base = '/', file, skip = () => false }) {
	const find = termFinder(entries);
	const byTerm = new Map(entries.map((entry) => [entry.term, entry]));
	const prefix = !base || base === '/' ? '' : base.replace(/\/+$/, '');
	const glossaryFile = file ? fileURLToPath(file) : '\0';

	/** Calls `visit` on every node below a node, in the order of the document. @param {any} node @param {(node: any) => void} visit */
	const walk = (node, visit) => {
		for (const child of node.children ?? []) {
			visit(child);
			walk(child, visit);
		}
	};

	return {
		name: 'surfmonkey-glossary-links',
		// Astro keeps the pages it rendered until its configuration changes, and the configuration has this digest in
		// it: an edit of the glossary that changes where the links go renders the pages again.
		glossary: glossaryDigest(entries),

		/** @param {any} root @param {any} ctx */
		before(root, ctx) {
			const here = ctx.fileURL ? fileURLToPath(ctx.fileURL) : '';
			const isGlossary = here === glossaryFile;
			const state = { isGlossary, off: isGlossary || here.endsWith('.mdx') || (here !== '' && skip(here)), linked: new Set() };
			ctx.data[KEY] = state;
			if (state.off) return;
			// A page about a term does not link it: the words of the title and of the headings count as links already made.
			const titles = [String(ctx.data.astro?.frontmatter?.title ?? '')];
			walk(root, (node) => {
				if (node.type === 'element' && HEADING.test(node.tagName)) titles.push(ctx.textContent(node));
			});
			for (const { entry } of find(titles.join('\n'))) state.linked.add(entry.id);
		},

		// On the glossary page: an entry is a paragraph that starts with its term in bold, and gets the id of the term.
		element: {
			filter: ['p'],
			/** @param {any} node @param {any} ctx */
			visit(node, ctx) {
				if (!ctx.data[KEY]?.isGlossary) return;
				const first = node.children?.[0];
				if (first?.type !== 'element' || first.tagName !== 'strong') return;
				const entry = byTerm.get(ctx.textContent(first).trim());
				if (!entry) return;
				ctx.setProperty(node, 'id', entry.id);
				ctx.setProperty(node, 'className', [ENTRY_CLASS]);
			},
		},

		/** @param {any} node @param {any} ctx */
		text(node, ctx) {
			const state = ctx.data[KEY];
			if (!state || state.off) return;
			const found = find(node.value);
			if (found.length === 0 || inSkippedElement(node, ctx)) return;

			/** @type {any[]} */
			const parts = [];
			let at = 0;
			for (const { start, end, entry } of found) {
				if (state.linked.has(entry.id)) continue;
				state.linked.add(entry.id);
				if (start > at) parts.push({ type: 'text', value: node.value.slice(at, start) });
				parts.push({
					type: 'element',
					tagName: 'a',
					properties: { href: `${prefix}${GLOSSARY_PAGE}#${entry.id}`, className: [TERM_CLASS] },
					children: [{ type: 'text', value: node.value.slice(start, end) }],
				});
				at = end;
			}
			if (parts.length === 0) return;
			if (at < node.value.length) parts.push({ type: 'text', value: node.value.slice(at) });
			ctx.replaceNode(node, parts);
		},
	};
}
