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
		const body = m[2].replaceAll('__API__', 'http://127.0.0.1:9876').replaceAll('__DOCS__', 'http://127.0.0.1:4321').replaceAll('__API_FEEDBACK__', 'http://127.0.0.1:39199');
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

/** Whether the documentation has a page at an address: a file of that name, or, under a language, the English page that is served there. */
function isPage(pathname) {
	const slug = pathname.replace(/^\/|\/$/g, '');
	const files = (name) => [`${name}.md`, `${name}.mdx`, `${name}/index.md`, `${name}/index.mdx`].map((f) => fileURLToPath(new URL(`../src/content/docs/${f}`, import.meta.url)));
	const english = slug.replace(/^es(\/|$)/, '');
	return files(slug).some((f) => existsSync(f)) || (slug !== english && files(english).some((f) => existsSync(f)));
}

test('the pages that the checks open are pages of the site', () => {
	for (const { name, body } of requests()) {
		const request = JSON.parse(body);
		const urls = [request.url, ...request.steps.filter((s) => s.type === 'navigate').map((s) => s.url)];
		for (const url of urls) {
			const { pathname } = new URL(url);
			assert.ok(isPage(pathname), `${name} opens ${pathname}, which is no page of the documentation`);
		}
	}
});

test('a page that is not translated is a page, in English, under the language; one that does not exist is not', () => {
	assert.equal(isPage('/getting-started/quick-start/'), true);
	assert.equal(isPage('/es/getting-started/quick-start/'), true, 'translated');
	assert.equal(isPage('/es/guides/screenshots/'), true, 'not translated: the English page under /es/');
	assert.equal(isPage('/es/'), true);
	assert.equal(isPage('/es/guides/no-such-page/'), false);
	assert.equal(isPage('/fr/guides/screenshots/'), false);
});

// The checks of the feedback buttons are tied to the component and its words, which a browser run only finds out about in CI.
const component = readFileSync(fileURLToPath(new URL('../src/components/Feedback.astro', import.meta.url)), 'utf8');
const words = (code) => JSON.parse(readFileSync(fileURLToPath(new URL(`../src/content/i18n/${code}.json`, import.meta.url)), 'utf8'));
const feedbackChecks = () => requests().filter((r) => r.name.startsWith('feedback-'));

test('the script reads the address of the collector from the markup that the component renders', () => {
	assert.match(component, /data-endpoint=\{endpoint\}/);
	assert.match(script, /sed -n 's\/\.\*data-endpoint="/);
});

test('what the checks of the feedback look for is in the component', () => {
	for (const hook of ['data-vote="yes"', 'data-vote="no"', 'class="sm-feedback-comment"', 'id="sm-feedback-text"', 'class="sm-feedback-status"', 'class="sm-feedback-privacy"', 'id="sm-feedback-question"', 'data-sm-feedback']) {
		assert.ok(component.includes(hook), `${hook} is not in Feedback.astro`);
	}
	const used = feedbackChecks().map((r) => r.body).join('\n');
	for (const selector of ['[data-vote=yes]', '[data-vote=no]', '.sm-feedback-comment', 'sm-feedback-text', '.sm-feedback-status', '.sm-feedback-privacy', 'sm-feedback-question', '[data-sm-feedback]']) {
		assert.ok(used.includes(selector), `no check of the feedback uses ${selector}: the list of what they look for is out of date`);
	}
});

test('the words that the checks expect are the words of the site', () => {
	const en = words('en');
	const es = words('es');
	for (const key of ['sm.feedback.question', 'sm.feedback.thanks']) assert.ok(script.includes(en[key]), `the checks do not expect "${en[key]}" (${key} in en.json)`);
	for (const key of ['sm.feedback.question', 'sm.feedback.thanks', 'sm.feedback.yes']) assert.ok(script.includes(es[key]), `the checks do not expect "${es[key]}" (${key} in es.json)`);
});

test('the checks that send have no privacy signal, the one about it has, and every one writes down what the page sent', () => {
	const sends = script.indexOf("privacy_signal=''");
	const refuses = script.lastIndexOf('privacy_signal="Object.defineProperty(Navigator.prototype, \'globalPrivacyControl\'');
	assert.ok(sends > 0 && refuses > sends, 'the privacy signal is not taken off before the checks that send, and put back for the one about it');
	assert.ok(sends < script.indexOf('drive feedback-yes') && refuses < script.indexOf('drive feedback-refused'));
	assert.ok(refuses > script.indexOf('drive feedback-search'), 'the signal is back too early: the search check would not send');
	for (const { name, body } of feedbackChecks().filter((r) => r.name !== 'feedback-leave')) {
		const request = JSON.parse(body);
		assert.ok((request.injectScripts ?? []).some((code) => code.includes('window.__sent')), `${name} does not write down what the page sent`);
	}
});

test('every request of the script is sent with the privacy signal unless the feedback is what it checks', () => {
	assert.match(script, /jq -c --arg script "\$privacy_signal"/);
	assert.match(script, /privacy_signal="Object\.defineProperty\(Navigator\.prototype, 'globalPrivacyControl', \{get: \(\) => true, configurable: true\}\);"/);
});

test('the checks of the feedback have a check of what the collector kept for each thing they did', () => {
	const names = feedbackChecks().map((r) => r.name);
	for (const name of ['feedback-yes', 'feedback-no-es', 'feedback-leave', 'feedback-search', 'feedback-refused']) assert.ok(names.includes(name), `${name} is missing`);
	for (const kept of ['feedback-kept-votes', 'feedback-kept-comment', 'feedback-kept-searches']) assert.ok(script.includes(`kept ${kept} `), `${kept} is missing`);
});
