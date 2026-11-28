// The "What's new" page: the highlights of every release, read from CHANGELOG.md.
//
// A section of the changelog may open with a `### Highlights` list, a handful of lines on what a release is for.
// This turns those lists into one page, newest release first, and points each release at the changelog for the rest.
// A release without highlights is described by the areas that its changes fall under, so the page is never empty and
// never makes up a summary. generate-api-reference.mjs writes the page next to the copy of the changelog.
//
// `node scripts/whats-new.mjs` prints the page and what is wrong with it, for a look without a build.
import { readFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { UNRELEASED, anchorOf, parseChangelog, readSection } from '../src/changelog.mjs';

export const REPOSITORY = 'https://github.com/newfoundcodes/surfmonkey';
/** Where the copy of the changelog is on the site, which the page points to for everything that changed. */
export const CHANGELOG_PAGE = '/project/changelog/';
/** A page of highlights stays a page that is read: more than this many on a release, or longer than this, is a warning. */
export const MAX_HIGHLIGHTS = 8;
export const MAX_HIGHLIGHT_LENGTH = 320;

/**
 * @typedef {object} WhatsNew
 * @property {string} body the Markdown of the page, below its front matter
 * @property {string[]} problems what keeps the page from showing the changelog as written (the build stops)
 * @property {string[]} warnings what to improve, which the build only reports
 */

/**
 * The page for a changelog.
 *
 * @param {string} text the text of CHANGELOG.md
 * @returns {WhatsNew}
 */
export function whatsNew(text) {
	const { sections } = parseChangelog(text);
	/** @type {string[]} */
	const problems = [];
	/** @type {string[]} */
	const warnings = [];
	if (sections.length === 0) problems.push('CHANGELOG.md has no section: it needs at least "## [Unreleased]"');
	const released = sections.filter((section) => section.version !== UNRELEASED);

	const lines = [
		`The highlights of each release, newest first. Everything that changed is in the [changelog](${CHANGELOG_PAGE}); to hear of a release when it ships, follow the [release feed](/feed.xml).`,
		'',
	];
	for (const section of sections) {
		const isUnreleased = section.version === UNRELEASED;
		if (isUnreleased && section.body === '') continue;
		const facts = readSection(section.body);
		for (const problem of facts.problems) problems.push(`[${section.version}] ${problem}`);

		const all = `[All changes](${CHANGELOG_PAGE}#${anchorOf(section)})`;
		lines.push(`## ${section.version}`, '');
		if (isUnreleased) {
			lines.push(
				`${released.length === 0 ? 'No release has been published yet. These changes are on the `main` branch and will be in the first one.' : 'Not in a release yet: these changes are on the `main` branch and will be in the next one.'} ${all}`,
			);
		} else {
			const browser = facts.browser ? `, embedding \`${facts.browser}\`` : '';
			lines.push(`Released ${section.date}${browser}. ${all} · [Release notes and downloads](${REPOSITORY}/releases/tag/v${section.version})`);
		}
		lines.push('');

		if (facts.highlights.length > 0) {
			lines.push(...facts.highlights.map((item) => `- ${item}`), '');
			if (facts.highlights.length > MAX_HIGHLIGHTS) {
				warnings.push(`[${section.version}] has ${facts.highlights.length} highlights; ${MAX_HIGHLIGHTS} is as many as a reader takes in`);
			}
			facts.highlights.forEach((item, i) => {
				if (item.length > MAX_HIGHLIGHT_LENGTH) {
					warnings.push(`[${section.version}] highlight ${i + 1} is ${item.length} characters long: "${item.slice(0, 50)}…"; say it in ${MAX_HIGHLIGHT_LENGTH} or fewer`);
				}
			});
		} else if (facts.areas.length > 0) {
			lines.push('Changes by area:', '', ...facts.areas.map((area) => `- ${area.name} (${area.count})`), '');
			if (!isUnreleased) warnings.push(`[${section.version}] has no "### Highlights" list, so the page names its areas instead`);
		} else if (!isUnreleased) {
			lines.push(`See the [changelog](${CHANGELOG_PAGE}#${anchorOf(section)}).`, '');
		}
	}
	return { body: `${lines.join('\n').replace(/\n+$/, '')}\n`, problems, warnings };
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
	const changelog = fileURLToPath(new URL('../../CHANGELOG.md', import.meta.url));
	const page = whatsNew(await readFile(changelog, 'utf8'));
	process.stdout.write(page.body);
	for (const warning of page.warnings) process.stderr.write(`warning: ${warning}\n`);
	for (const problem of page.problems) process.stderr.write(`error: ${problem}\n`);
	process.exitCode = page.problems.length > 0 ? 1 : 0;
}
