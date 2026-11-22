#!/usr/bin/env node
/**
 * Generates the Cookbook section of the documentation from the recipes in
 * ../examples:
 *
 *   examples/<name>.sh → src/content/docs/cookbook/<name>.md
 *   examples/README.md → src/content/docs/cookbook/index.md
 *
 * A recipe page carries the prose of the script's header, the endpoints it
 * uses linked to the reference, and the script itself. The index is the
 * README of the directory, with its links turned into links of the site, so
 * what you read on GitHub and on the site is the same text. Generated files
 * are listed in a .gitignore written next to them. Run with `npm run
 * generate` (the build does it too); the sidebar reads the same recipes
 * (scripts/cookbook.mjs).
 */
import { mkdir, readFile, rm, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { examplesDir, readRecipes } from './cookbook.mjs';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const cookbookDir = path.join(root, 'src', 'content', 'docs', 'cookbook');
const repo = 'https://github.com/newfoundcodes/surfmonkey';

const spec = JSON.parse(await readFile(path.join(root, 'public', 'openapi.json'), 'utf8'));

/* The slug of a tag page and of a heading, as generate-api-reference.mjs makes them. */
const slugify = (s) =>
	s
		.toLowerCase()
		.replace(/&/g, 'and')
		.replace(/['’]/g, '')
		.replace(/[^a-z0-9]+/g, '-')
		.replace(/^-|-$/g, '');

/** Quotes a value for YAML front matter. */
const yaml = (s) => JSON.stringify(String(s));

const METHODS = ['get', 'post', 'put', 'patch', 'delete'];
const operations = [];
for (const [p, item] of Object.entries(spec.paths)) {
	for (const method of METHODS) {
		const op = item[method];
		if (op) operations.push({ method: method.toUpperCase(), path: p, op });
	}
}

/**
 * Finds the operation an endpoint of a recipe header names: `POST /api/v1/extract`
 * exactly, or `GET …/storage-state` by the end of its path when only one
 * operation ends that way.
 */
function findOperation(endpoint) {
	const m = /^([A-Z]+) (.+)$/.exec(endpoint);
	if (!m) return { error: 'is not "METHOD path"' };
	const [, method, target] = m;
	const candidates = target.startsWith('…') ? operations.filter((o) => o.method === method && o.path.endsWith(target.slice(1))) : operations.filter((o) => o.method === method && o.path === target);
	if (candidates.length === 1) return { operation: candidates[0] };
	return { error: candidates.length === 0 ? 'matches no operation of the OpenAPI document' : `matches ${candidates.length} operations: write more of the path` };
}

/** The link of an operation in the endpoint reference. */
function referenceLink({ op }) {
	const tag = op.tags?.[0] ?? 'Other';
	return `/api/endpoints/${slugify(tag)}/#${slugify(op.summary || op.operationId)}`;
}

const problems = [];

function recipePage(recipe) {
	const keywords = new Set(['cookbook', 'recipe', 'example', recipe.group.toLowerCase()]);
	const endpoints = recipe.endpoints.map((endpoint) => {
		const { operation, error } = findOperation(endpoint);
		if (error) {
			problems.push(`${recipe.file}: the endpoint "${endpoint}" ${error}`);
			return `- \`${endpoint}\``;
		}
		keywords.add(operation.op.operationId.toLowerCase());
		return `- [\`${endpoint}\`](${referenceLink(operation)}): ${operation.op.summary ?? operation.op.operationId}`;
	});
	return [
		'---',
		`title: ${yaml(recipe.title)}`,
		`description: ${yaml(recipe.summary)}`,
		`editUrl: ${yaml(`${repo}/edit/main/examples/${recipe.file}`)}`,
		`keywords: [${[...keywords].map(yaml).join(', ')}]`,
		'tableOfContents:\n  minHeadingLevel: 2\n  maxHeadingLevel: 2',
		'---',
		'',
		recipe.paragraphs.join('\n\n'),
		'',
		'## Endpoints',
		'',
		...endpoints,
		'',
		'## The script',
		'',
		`Run it as \`examples/${recipe.file}\` against a running server; [how to run the recipes](/cookbook/#run-one) says how to start one, and the variables at the top of the script change what it does. It calls the API through the helpers of [\`lib.sh\`](${repo}/blob/main/examples/lib.sh) (\`post\`, \`get\`, \`delete\`; see [how the recipes are written](/cookbook/#how-they-are-written)).`,
		'',
		'```bash',
		recipe.code,
		'```',
		'',
		`The script is [\`examples/${recipe.file}\`](${repo}/blob/main/examples/${recipe.file}), and CI runs it against a real server on every change.`,
		'',
	].join('\n');
}

/** The README of examples/ as the index page: the blocks for GitHub only dropped, the links made links of the site. */
function indexPage(readme, recipes) {
	let body = readme.replace(/<!-- docs:skip-start -->[\s\S]*?<!-- docs:skip-end -->\n*/g, '').replace(/^# .*\n+/, '');
	for (const recipe of recipes) body = body.replaceAll(`](${recipe.file})`, `](/cookbook/${recipe.name}/)`);
	body = body.replaceAll('](smoke.sh)', `](${repo}/blob/main/examples/smoke.sh)`).replaceAll('](../.github/workflows/examples.yml)', `](${repo}/blob/main/.github/workflows/examples.yml)`);
	for (const m of body.matchAll(/\]\((?!https?:|\/|#)([^)]*)\)/g)) {
		problems.push(`examples/README.md: the link "${m[1]}" is relative and the index page does not know where it goes`);
	}
	return [
		'---',
		'title: Cookbook',
		`description: ${yaml(`${recipes.length} runnable recipes for what people most often ask Surfmonkey to do: screenshots, PDFs, scraping, logins, visual regression, recordings and monitoring, each a short shell script that CI runs against a real server.`)}`,
		`editUrl: ${yaml(`${repo}/edit/main/examples/README.md`)}`,
		'keywords: ["cookbook", "recipes", "examples", "curl", "shell", "scripts", "ci"]',
		'tableOfContents:\n  minHeadingLevel: 2\n  maxHeadingLevel: 2',
		'---',
		'',
		body.trimEnd(),
		'',
	].join('\n');
}

const recipes = readRecipes();
const readme = await readFile(path.join(examplesDir, 'README.md'), 'utf8');

await rm(cookbookDir, { recursive: true, force: true });
await mkdir(cookbookDir, { recursive: true });
const names = ['index.md'];
await writeFile(path.join(cookbookDir, 'index.md'), indexPage(readme, recipes));
for (const recipe of recipes) {
	await writeFile(path.join(cookbookDir, `${recipe.name}.md`), recipePage(recipe));
	names.push(`${recipe.name}.md`);
}
await writeFile(path.join(cookbookDir, '.gitignore'), ['# Generated by scripts/generate-cookbook.mjs', ...names, ''].join('\n'));

// A recipe the README does not list, or one that links nowhere, is a mistake to fix in the script.
for (const recipe of recipes) {
	if (!readme.includes(`[\`${recipe.file}\`](${recipe.file})`)) problems.push(`examples/README.md does not list ${recipe.file}`);
}
if (problems.length > 0) {
	console.error(`cookbook: ${problems.length} problem${problems.length === 1 ? '' : 's'}:\n  ${problems.join('\n  ')}`);
	process.exit(1);
}
console.log(`wrote ${names.length} cookbook pages (${recipes.length} recipes)`);
