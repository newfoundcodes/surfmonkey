/**
 * The pages of the site that are made from the files at the root of the repository (the changelog, the contributing guide,
 * the roadmap, the licence, ...): each is the file with its first heading dropped, its links turned into links of the
 * site, and the front matter of a page. `projectPage` makes one from the text of a file and does nothing else;
 * `generateProject` reads the files and writes the pages.
 */
import { mkdir, readFile, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { REPOSITORY, whatsNew } from '../whats-new.mjs';
import { yaml } from './markdown.mjs';

export const PROJECT_FILES = [
	{ source: 'CHANGELOG.md', file: 'changelog.md', title: 'Changelog', description: 'Notable changes in every release of Surfmonkey.', order: 10, keywords: ['changelog', 'releases', 'versions'] },
	{ source: 'CONTRIBUTING.md', file: 'contributing.md', title: 'Contributing', description: 'How to set up a development environment, the commit conventions and what a good pull request looks like.', order: 1, keywords: ['contributing', 'pull request', 'commit conventions'] },
	{ source: 'SECURITY.md', file: 'security.md', title: 'Security policy', description: 'How to report vulnerabilities, what is in scope and the hardening checklist.', order: 20, keywords: ['security policy', 'vulnerability', 'disclosure'] },
	{ source: 'CODE_OF_CONDUCT.md', file: 'code-of-conduct.md', title: 'Code of conduct', description: 'Standards for participating in the Surfmonkey community.', order: 30, keywords: ['code of conduct', 'community'] },
	{ source: 'LICENSE', file: 'license.md', title: 'License', description: 'Surfmonkey is released under the GNU Affero General Public License, version 3.', order: 40, keywords: ['license', 'agpl', 'gnu', 'copyleft'] },
	{ source: 'ROADMAP.md', file: 'roadmap.md', title: 'Roadmap', description: 'Known rough edges, planned features and improvements across the engine, API, security, operations, packaging, tooling, tests and documentation, with priorities and suggested milestones.', order: 5, keywords: ['roadmap', 'backlog', 'planned features', 'known issues', 'milestones'] },
	// Derived from the changelog rather than mirrored: scripts/whats-new.mjs turns its highlights into a page.
	{ source: 'CHANGELOG.md', file: 'whats-new.md', title: "What's new", description: 'The highlights of each Surfmonkey release, with a link to everything that changed.', order: 9, keywords: ["what's new", 'release notes', 'highlights', 'new features'], derive: whatsNew },
];

/** The links of those files to each other, and to the guides under docs/, that the site has an address for. */
export const LINK_REWRITES = [
	[/\(CONTRIBUTING\.md\)/g, '(/project/contributing/)'],
	[/\(SECURITY\.md\)/g, '(/project/security/)'],
	[/\(CHANGELOG\.md\)/g, '(/project/changelog/)'],
	[/\(CODE_OF_CONDUCT\.md\)/g, '(/project/code-of-conduct/)'],
	[/\(LICENSE\)/g, '(/project/license/)'],
	[/\(README\.md\)/g, '(https://github.com/newfoundcodes/surfmonkey#readme)'],
	[/\(ROADMAP\.md\)/g, '(/project/roadmap/)'],
	[/\(docs\/src\/content\/docs\/([^)#]+)\.md(#[^)]*)?\)/g, '(/$1/$2)'],
	[/\(docs\/adr\/README\.md\)/g, '(/concepts/decisions/)'],
	[/\(docs\/adr\/(\d{4}-[a-z0-9-]+)\.md(#[^)]*)?\)/g, '(/concepts/decisions/$1/$2)'],
];

/** Turns the links of a file of the repository into the links of the site. */
export function rewriteLinks(text) {
	for (const [re, to] of LINK_REWRITES) text = text.replace(re, to);
	return text;
}

/**
 * The page that the text of the file of an entry becomes: its content, front matter included. What the build should
 * warn about goes to `warn`; a file that cannot be turned into its page is an error.
 */
export function projectPage(entry, text, warn = () => {}) {
	let body;
	let note = `This page mirrors [\`${entry.source}\`](${REPOSITORY}/blob/main/${entry.source}) in the repository and is regenerated on every build.`;
	if (entry.derive) {
		const page = entry.derive(text);
		for (const warning of page.warnings) warn(`${entry.source}: ${warning}`);
		if (page.problems.length > 0) {
			throw new Error(`${entry.source} cannot be turned into ${entry.file}:\n- ${page.problems.join('\n- ')}`);
		}
		text = page.body;
		note = `This page is generated from [\`${entry.source}\`](${REPOSITORY}/blob/main/${entry.source}) on every build: a release's highlights are the \`### Highlights\` list at the top of its section. [How to write them](/project/release-process/#highlights).`;
	} else {
		// Drop the first level-one heading; the page title replaces it.
		text = text.replace(/^# .*\r?\n+/, '');
	}
	text = rewriteLinks(text);
	if (entry.source === 'LICENSE') {
		body = ['```text', text.trim(), '```'];
	} else {
		body = [text.trim()];
	}
	// A copy has no file of its own in the repository: its edit link goes to the file that it is made from.
	return [
		'---',
		`title: ${yaml(entry.title)}`,
		`description: ${yaml(entry.description)}`,
		`sidebar:\n  order: ${entry.order}`,
		`editUrl: ${yaml(`${REPOSITORY}/edit/main/${entry.source}`)}`,
		`keywords: [${entry.keywords.map((k) => yaml(k)).join(', ')}]`,
		'---',
		'',
		`:::note[Source]`,
		note,
		':::',
		'',
		...body,
		'',
	].join('\n');
}

/** Reads the files of the repository and writes their pages into the folder of the site. Returns the names of the pages. */
export async function generateProject({ repoRoot, projectDir }) {
	await mkdir(projectDir, { recursive: true });
	const names = [];
	for (const entry of PROJECT_FILES) {
		let text;
		try {
			text = await readFile(path.join(repoRoot, entry.source), 'utf8');
		} catch {
			console.warn(`[generate] ${entry.source} not found, skipping`);
			continue;
		}
		await writeFile(path.join(projectDir, entry.file), projectPage(entry, text, (message) => console.warn(`[generate] ${message}`)));
		names.push(entry.file);
	}
	await writeFile(path.join(projectDir, '.gitignore'), ['# Generated by scripts/generate-api-reference.mjs', ...names, ''].join('\n'));
	return names;
}
