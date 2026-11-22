/**
 * Reads the recipes of the cookbook, the shell scripts in ../examples, for the
 * generator that turns them into pages (generate-cookbook.mjs) and for the
 * sidebar of the site (astro.config.mjs), so the scripts are the one place
 * that says what a recipe is called, where it belongs and what it does.
 *
 * A recipe starts with a header of comment lines after the shebang:
 *
 *   # title: Screenshot a full page
 *   # group: Capture
 *   # summary: The whole page as a PNG, in one request.
 *   # endpoints: POST /api/v1/screenshot
 *   #
 *   # Prose that explains the recipe, wrapped as you like. A line with only
 *   # a `#` starts a new paragraph.
 *
 * and then the script itself, from its first line that is not a comment.
 */
import { readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

export const examplesDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..', 'examples');

/** The order of the groups in the sidebar and on the index; a group that is not listed follows them alphabetically. */
export const groupOrder = ['Capture', 'Documents', 'Extraction', 'Sessions and logins', 'Testing and monitoring', 'Speed and auditing', 'Scale'];

/** Files of examples/ that are not recipes. */
const notRecipes = new Set(['lib.sh', 'smoke.sh']);

const required = ['title', 'group', 'summary', 'endpoints'];

/**
 * Parses one recipe.
 * @param {string} file the file name, such as screenshot.sh
 * @param {string} text the contents of the file
 */
export function parseRecipe(file, text) {
	const lines = text.split('\n');
	if (!lines[0]?.startsWith('#!')) throw new Error(`${file}: the first line has to be the shebang`);
	/** @type {Record<string, string>} */
	const fields = {};
	/** @type {string[]} */
	const paragraphs = [];
	let current = [];
	let i = 1;
	for (; i < lines.length && lines[i].startsWith('#'); i++) {
		const content = lines[i].replace(/^# ?/, '');
		const field = /^(title|group|summary|endpoints): (.*)$/.exec(content);
		if (field) {
			fields[field[1]] = field[2].trim();
		} else if (content.trim() === '') {
			if (current.length) paragraphs.push(current.join(' '));
			current = [];
		} else {
			current.push(content.trim());
		}
	}
	if (current.length) paragraphs.push(current.join(' '));
	for (const key of required) {
		if (!fields[key]) throw new Error(`${file}: the header has no "${key}:" line`);
	}
	const code = lines
		.slice(i)
		// Directives for shellcheck are noise on a page.
		.filter((line) => !/^\s*# shellcheck /.test(line))
		.join('\n')
		.trimEnd();
	return {
		file,
		name: file.replace(/\.sh$/, ''),
		title: fields.title,
		group: fields.group,
		summary: fields.summary,
		endpoints: fields.endpoints
			.split(/,\s*/)
			.map((e) => e.trim())
			.filter(Boolean),
		paragraphs,
		code,
	};
}

/** Every recipe in the order of the sidebar: by group, then by title. */
export function readRecipes(dir = examplesDir) {
	const recipes = readdirSync(dir)
		.filter((f) => f.endsWith('.sh') && !notRecipes.has(f))
		.map((f) => parseRecipe(f, readFileSync(path.join(dir, f), 'utf8')));
	const rank = (group) => {
		const i = groupOrder.indexOf(group);
		return i === -1 ? groupOrder.length : i;
	};
	return recipes.sort((a, b) => rank(a.group) - rank(b.group) || a.group.localeCompare(b.group) || a.title.localeCompare(b.title));
}

/** The recipes grouped, in order. */
export function groupedRecipes(recipes = readRecipes()) {
	/** @type {Map<string, ReturnType<typeof parseRecipe>[]>} */
	const groups = new Map();
	for (const recipe of recipes) {
		if (!groups.has(recipe.group)) groups.set(recipe.group, []);
		groups.get(recipe.group)?.push(recipe);
	}
	return [...groups.entries()].map(([group, items]) => ({ group, recipes: items }));
}

/** The Cookbook section of the sidebar. */
export function cookbookSidebar() {
	return [
		{ label: 'Overview', slug: 'cookbook' },
		...groupedRecipes().map(({ group, recipes }) => ({
			label: group,
			items: recipes.map((r) => ({ label: r.title, slug: `cookbook/${r.name}` })),
		})),
	];
}
