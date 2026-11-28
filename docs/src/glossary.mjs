// The glossary of the documentation (src/content/docs/reference/glossary.md) as data: its terms, the id of each
// entry, and what it takes to find a term in running text. src/plugins/glossary-links.mjs links the first use of a
// term on a page to its entry; the entries get their ids from the same list, so the two cannot disagree.
//
// The page is written by hand as one paragraph to a term, `**Term** — what it means.` A term that has more than one
// name is written `**Action / step**`. Some terms are everyday words (page, session) that would be linked from every
// sentence; an entry says it is not linked from the pages by ending in `<!-- not linked: why -->`.
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import GithubSlugger from 'github-slugger';

/** Where the glossary is on the site. An entry is `#<id>` of it. */
export const GLOSSARY_PAGE = '/reference/glossary/';

/** What an entry ends in when the pages do not link it. */
const NOT_LINKED = /<!--\s*not linked\b[\s\S]*?-->\s*$/;
const ENTRY = /^\*\*([^*]+)\*\*\s+—\s+([\s\S]*)$/;

/**
 * @typedef {object} Entry one term of the glossary
 * @property {string} term the term as the page writes it, `Browser slot` or `Action / step`
 * @property {string} id the id of the entry on the page, which is also the part of a link after `#`
 * @property {string[]} forms the names of the term: one, or each of `Action / step`
 * @property {string} definition what the page says about it, in Markdown
 * @property {boolean} linked whether the pages link the term to its entry
 */

/**
 * The entries of the glossary page, in the order of the page.
 *
 * @param {string} markdown the page, with or without its front matter
 * @returns {Entry[]}
 */
export function parseGlossary(markdown) {
	const body = markdown.replace(/\r\n/g, '\n').replace(/^---\n[\s\S]*?\n---\n/, '');
	const slugger = new GithubSlugger();
	/** @type {Entry[]} */
	const entries = [];
	for (const paragraph of body.split(/\n{2,}/)) {
		const found = ENTRY.exec(paragraph.trim());
		if (!found) continue;
		const term = (found[1] ?? '').trim();
		const rest = found[2] ?? '';
		const forms = term.split(/\s+\/\s+/);
		entries.push({
			term,
			id: slugger.slug(forms.join(' ')),
			forms,
			definition: rest.replace(NOT_LINKED, '').trim(),
			linked: !NOT_LINKED.test(rest.trim()),
		});
	}
	return entries;
}

/** The entries of the glossary page in a file. */
export const loadGlossary = (/** @type {URL | string} */ file) => parseGlossary(readFileSync(file, 'utf8'));

/**
 * A short digest of what decides where a page gets links: the terms and whether each is linked. Astro keeps the
 * rendered pages until its configuration changes, and the plugin carries this digest in the configuration, so a
 * term that is added to the glossary (or an entry that stops being linked) renders the pages again.
 *
 * @param {Entry[]} entries
 */
export const glossaryDigest = (entries) =>
	createHash('sha256')
		.update(JSON.stringify(entries.map((entry) => [entry.term, entry.linked])))
		.digest('hex')
		.slice(0, 12);

/**
 * A term written in capitals, or with a capital inside it (`CDP`, `waitUntil`), names a thing and is only found as
 * written: `ttl` is not `TTL`. A term of ordinary words (`Browser slot`) is found in any case.
 */
const caseMatters = (/** @type {string} */ form) => !/\s/.test(form) && /[A-Z]/.test(form.slice(1));

const escapeRegExp = (/** @type {string} */ text) => text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

/** The pattern of a term in text: spaces are any run of whitespace, and the plural is found as well (`slots`, `policies`). */
function patternOf(/** @type {string} */ form) {
	const spaced = escapeRegExp(form).replace(/\s+/g, '\\s+');
	return /[^aeiou]y$/i.test(form) ? `${spaced.slice(0, -1)}(?:y|ies)` : `${spaced}(?:es|s)?`;
}

/**
 * @typedef {object} Match a term that was found in a text
 * @property {number} start where it starts in the text
 * @property {number} end where it ends
 * @property {Entry} entry
 */

/**
 * Makes the function that finds the linked terms of a glossary in a text. A term is found as a whole word, in the
 * singular or the plural; where two terms overlap, the one that starts first, and then the longer, is the one found.
 *
 * @param {Entry[]} entries
 * @returns {(text: string) => Match[]}
 */
export function termFinder(entries) {
	/** @param {boolean} exact */
	const regexpFor = (exact) => {
		const items = entries
			.filter((entry) => entry.linked)
			.flatMap((entry) => entry.forms.filter((form) => caseMatters(form) === exact).map((form) => ({ form, entry })))
			.sort((a, b) => b.form.length - a.form.length);
		if (items.length === 0) return null;
		const alternatives = items.map(({ form }) => `(${patternOf(form)})`).join('|');
		return { items, re: new RegExp(`(?<![\\p{L}\\p{N}_])(?:${alternatives})(?![\\p{L}\\p{N}_])`, exact ? 'gu' : 'giu') };
	};
	const finders = [regexpFor(true), regexpFor(false)].filter((finder) => finder !== null);

	return (text) => {
		/** @type {Match[]} */
		const found = [];
		for (const finder of finders) {
			for (const m of text.matchAll(finder.re)) {
				const which = m.findIndex((group, i) => i > 0 && group !== undefined) - 1;
				const item = finder.items[which];
				if (item) found.push({ start: m.index ?? 0, end: (m.index ?? 0) + m[0].length, entry: item.entry });
			}
		}
		found.sort((a, b) => a.start - b.start || b.end - a.end);
		/** @type {Match[]} */
		const apart = [];
		for (const match of found) {
			const last = apart[apart.length - 1];
			if (!last || match.start >= last.end) apart.push(match);
		}
		return apart;
	};
}
