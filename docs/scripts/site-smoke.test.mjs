import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

// site-smoke.sh drives the built site in a browser, which only CI does. What can be checked without one is that every request in
// it is JSON, that every step in it is a step the server has, and that what it names is what the site is made of.

const script = readFileSync(fileURLToPath(new URL('./site-smoke.sh', import.meta.url)), 'utf8');
const reference = JSON.parse(readFileSync(fileURLToPath(new URL('../public/reference.json', import.meta.url)), 'utf8'));
const stepTypes = new Set(reference.actions.map((a) => a.type));

/** The requests of the script: `drive NAME <<'EOF' … EOF`. */
function requests() {
	const found = [];
	const re = /^drive ([a-z0-9-]+) <<'EOF'\n([\s\S]*?)\nEOF$/gm;
	for (const m of script.matchAll(re)) {
		const body = m[2].replaceAll('__API__', 'http://127.0.0.1:9876').replaceAll('__DOCS__', 'http://127.0.0.1:4321');
		found.push({ name: m[1], body });
	}
	return found;
}

test('the script has requests', () => {
	assert.ok(requests().length >= 2, 'no requests were found: the pattern of drive no longer matches the script');
});

test('every request is JSON of a page and its steps', () => {
	for (const { name, body } of requests()) {
		let request;
		assert.doesNotThrow(() => (request = JSON.parse(body)), `${name} is not JSON`);
		assert.match(request.url, /^http:\/\/127\.0\.0\.1:\d+\//, `${name} opens no page of the site`);
		assert.ok(Array.isArray(request.steps) && request.steps.length > 0, `${name} has no steps`);
	}
});

test('every step is one that the server has, and every assertion says what went wrong', () => {
	for (const { name, body } of requests()) {
		for (const [i, step] of JSON.parse(body).steps.entries()) {
			assert.ok(stepTypes.has(step.type), `${name} step ${i}: ${step.type} is not a step`);
			if (step.type === 'assert') {
				assert.ok(step.expression, `${name} step ${i}: an assertion without an expression`);
				assert.ok(step.message && step.message.length > 10, `${name} step ${i}: an assertion that does not say what went wrong`);
			}
		}
	}
});

test('every check has its own name', () => {
	const names = requests().map((r) => r.name);
	assert.equal(new Set(names).size, names.length, `the names of the checks repeat: ${names}`);
});

test('the pages that the checks open are pages of the site', () => {
	for (const { name, body } of requests()) {
		const { pathname } = new URL(JSON.parse(body).url);
		const slug = pathname.replace(/^\/|\/$/g, '');
		const file = fileURLToPath(new URL(`../src/content/docs/${slug}.md`, import.meta.url));
		const alt = fileURLToPath(new URL(`../src/content/docs/${slug}.mdx`, import.meta.url));
		const idx = fileURLToPath(new URL(`../src/content/docs/${slug}/index.md`, import.meta.url));
		assert.ok([file, alt, idx].some((f) => existsSync(f)), `${name} opens ${pathname}, which is no page of the documentation`);
	}
});
