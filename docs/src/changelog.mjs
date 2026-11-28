// What the documentation site reads from CHANGELOG.md: its sections, the browser that a release embeds, the
// highlights that a section leads with and the areas that its changes fall under. The release feed
// (src/pages/feed.xml.ts) and the "What's new" page (scripts/whats-new.mjs) read the file through here.
// tools/release (Go) writes the file and parses the same shapes (tools/release/changelog.go); the tests of both
// hold them to the repository's own CHANGELOG.md.
import GithubSlugger from 'github-slugger';

/** The name of the section that collects the changes that no release has shipped yet. */
export const UNRELEASED = 'Unreleased';

/** The heading of a section: `## [1.2.3] - 2026-01-02` or `## [Unreleased]`. */
const HEADING = /^## \[([^\]]+)\](?: - (\d{4}-\d{2}-\d{2}))?[ \t]*$/;
/** A reference definition such as `[1.2.3]: https://github.com/o/r/compare/v1.2.2...v1.2.3`. */
const DEFINITION = /^\[([^\]]+)\]:[ \t]+(\S+)[ \t]*$/;
/**
 * The line that names the browser a release embeds, `Embedded browser: chrome-headless-shell 158.0.8127.36` (backticks,
 * bold and a list bullet are accepted). It is the one `surfmonkey upgrade --check` reads from the feed, and
 * `browserRE` in tools/release/changelog.go accepts the same.
 */
const BROWSER_LINE = /^[ \t]*(?:[-*][ \t]+)?(?:\*\*)?Embedded browser:(?:\*\*)?[ \t]*`?([a-z][a-z0-9-]*[ \t]+\d+(?:\.\d+){1,3})`?[ \t]*$/i;

/**
 * @typedef {object} Section one `## [version] - date` part of the changelog
 * @property {string} version `1.2.3`, or `Unreleased`
 * @property {string} date `2026-01-02`, empty for `Unreleased`
 * @property {string} body what stands under the heading, without the blank lines around it
 */

/**
 * Reads the sections of a changelog, newest first as the file has them, and the reference definitions at its end.
 * The definitions count only when a blank line sets them off from what comes before, as tools/release reads them.
 *
 * @param {string} text
 * @returns {{ sections: Section[], links: { label: string, url: string }[] }}
 */
export function parseChangelog(text) {
	const lines = text.replace(/\r\n/g, '\n').replace(/\n+$/, '').split('\n');
	let end = lines.length;
	while (end > 0 && DEFINITION.test(lines[end - 1])) end--;
	if (end === lines.length || (end > 0 && lines[end - 1].trim() !== '')) end = lines.length;
	const links = lines.slice(end).map((line) => {
		const [, label = '', url = ''] = DEFINITION.exec(line) ?? [];
		return { label, url };
	});

	/** @type {Section[]} */
	const sections = [];
	/** @type {{ version: string, date: string } | null} */
	let current = null;
	/** @type {string[]} */
	let body = [];
	const flush = () => {
		if (current) sections.push({ ...current, body: body.join('\n').replace(/^\n+|\n+$/g, '') });
		body = [];
	};
	for (const line of lines.slice(0, end)) {
		const heading = HEADING.exec(line);
		if (heading) {
			flush();
			current = { version: heading[1] ?? '', date: heading[2] ?? '' };
		} else if (current) {
			body.push(line);
		}
	}
	flush();
	return { sections, links };
}

/**
 * The id that the heading of a section gets on the site's copy of the changelog: github-slugger, as Astro makes
 * them, of the text of the heading (the brackets around the version are the link to its comparison).
 * `1.2.0` of 2027-01-05 is `120---2027-01-05`: the dots go, and the dash with its two spaces becomes three dashes.
 *
 * @param {{ version: string, date: string }} section
 */
export function anchorOf(section) {
	return new GithubSlugger().slug(section.date ? `${section.version} - ${section.date}` : section.version);
}

/**
 * The browser a release embeds, `chrome-headless-shell 158.0.8127.36`, from the line of its section that says so,
 * or an empty string.
 *
 * @param {string} body
 */
export function embeddedBrowser(body) {
	for (const line of body.split('\n')) {
		const found = BROWSER_LINE.exec(line);
		if (found) return (found[1] ?? '').replace(/\s+/g, ' ');
	}
	return '';
}

/** The body of a section without the line that names the browser. */
export const withoutBrowserLine = (/** @type {string} */ body) =>
	body
		.split('\n')
		.filter((line) => !BROWSER_LINE.test(line))
		.join('\n')
		.replace(/^\n+|\n+$/g, '');

/** The name of the subsection that carries the highlights of a section. */
export const HIGHLIGHTS = 'Highlights';

const FENCE = /^[ \t]*(?:```|~~~)/;
const TOP_BULLET = /^[-*+][ \t]+(\S.*)$/;
const NESTED_BULLET = /^[ \t]+[-*+][ \t]+\S/;
const SUBSECTION = /^(#{3,4})[ \t]+(\S.*?)[ \t]*$/;

/**
 * @typedef {object} SectionFacts what a section says, read for the "What's new" page
 * @property {string} browser `chrome-headless-shell 158.0.8127.36`, or empty
 * @property {string[]} highlights the items of the `### Highlights` list, each on one line of Markdown
 * @property {boolean} hasHighlights whether the section has a `### Highlights` subsection at all
 * @property {{ name: string, count: number }[]} areas where the other changes fall, in the order of the file: the
 *   `####` topics, or the `###` categories (Added, Fixed) of a section that does not group by topic, with how many
 *   list entries each holds
 * @property {string[]} problems what is wrong with the highlights (the page cannot show them as written)
 */

/**
 * Reads the highlights and the areas of the changes out of the body of a section.
 *
 * The highlights are the list under `### Highlights`: one level, an item to a bullet (an item may continue on the
 * lines under it). Text that is not a list, a list inside a list or a heading inside the subsection would not read
 * as a highlight, so each of them is a problem; a section without the subsection simply has no highlights.
 *
 * @param {string} body
 * @returns {SectionFacts}
 */
export function readSection(body) {
	/** @type {SectionFacts} */
	const facts = { browser: embeddedBrowser(body), highlights: [], hasHighlights: false, areas: [], problems: [] };
	/** @type {Map<string, number>} */
	const counts = new Map();
	let category = '';
	let topic = '';
	let inHighlights = false;
	let fenced = false;
	/** @type {string | null} */
	let item = null;
	const endItem = () => {
		if (item !== null) facts.highlights.push(item);
		item = null;
	};

	for (const line of withoutBrowserLine(body).split('\n')) {
		if (FENCE.test(line)) {
			fenced = !fenced;
			if (inHighlights) facts.problems.push('the highlights hold a code block: a highlight is a line or two of text');
			continue;
		}
		if (fenced) continue;

		const sub = SUBSECTION.exec(line);
		if (sub) {
			endItem();
			const [, marks = '', title = ''] = sub;
			if (marks === '###') {
				category = title;
				topic = '';
				inHighlights = title.toLowerCase() === HIGHLIGHTS.toLowerCase();
				if (inHighlights) facts.hasHighlights = true;
			} else if (inHighlights) {
				facts.problems.push(`"${title}" is a heading inside the highlights: they are a plain list`);
			} else {
				topic = title;
			}
			continue;
		}

		if (inHighlights) {
			const top = TOP_BULLET.exec(line);
			if (line.trim() === '') {
				endItem();
			} else if (top) {
				endItem();
				item = (top[1] ?? '').trim();
			} else if (NESTED_BULLET.test(line)) {
				facts.problems.push(`"${line.trim()}" is a list inside the highlights: they are one level`);
			} else if (item !== null) {
				item += ` ${line.trim()}`;
			} else {
				facts.problems.push(`"${line.trim()}" is text between the highlights: each one is a list item (- like this)`);
			}
			continue;
		}

		if (TOP_BULLET.test(line)) {
			const name = topic || category || 'Changes';
			counts.set(name, (counts.get(name) ?? 0) + 1);
		}
	}
	endItem();
	if (facts.hasHighlights && facts.highlights.length === 0 && facts.problems.length === 0) {
		facts.problems.push('the highlights are empty: a list of one to a few items, or no "### Highlights" at all');
	}
	facts.areas = [...counts].map(([name, count]) => ({ name, count }));
	return facts;
}
