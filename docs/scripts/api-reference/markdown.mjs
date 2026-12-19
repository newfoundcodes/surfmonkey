/**
 * The small functions that every page of the generated reference is written with: how text is escaped for a
 * Markdown table cell, for HTML and for Markdown, and how a heading becomes the anchor that Starlight gives it.
 */

/** The anchor of a heading, as Starlight (github-slugger) makes it. */
export const slugify = (s) =>
	s
		.toLowerCase()
		.replace(/&/g, 'and')
		// Starlight (github-slugger) drops apostrophes instead of hyphenating them.
		.replace(/['\u2019]/g, '')
		.replace(/[^a-z0-9]+/g, '-')
		.replace(/^-|-$/g, '');

/** Escapes text for use inside a Markdown table cell. */
export const cell = (s = '') =>
	String(s)
		.replace(/\|/g, '\\|')
		.replace(/\r?\n+/g, ' ')
		.trim();

/** Escapes text for HTML attribute or text content. */
export const html = (s = '') => String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

/** Escapes Markdown-significant characters that would otherwise be parsed. */
export const md = (s = '') => String(s).replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/\{/g, '&#123;').replace(/\}/g, '&#125;');

/** A span of code, with the backticks that it holds escaped. */
export const code = (s) => `\`${String(s).replace(/`/g, '\\`')}\``;

/** A string as the YAML of a front matter takes it. */
export const yaml = (s) => JSON.stringify(String(s));
