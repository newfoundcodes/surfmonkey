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
		const body = m[2].replaceAll('__API__', 'http://127.0.0.1:9876').replaceAll('__DOCS__', 'http://127.0.0.1:4321').replaceAll('__API_FEEDBACK__', 'http://127.0.0.1:39199').replaceAll('__LATEST__', 'v1');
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
			// versions.json is not a page: tools/docsversions writes it when it puts the versions together.
			if (pathname === '/versions.json') continue;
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

// The checks of the versions are tied to the component and to the tool that puts the versions together.
const switcher = readFileSync(fileURLToPath(new URL('../src/components/VersionSwitcher.astro', import.meta.url)), 'utf8');
const versionChecks = () => requests().filter((r) => r.name.startsWith('versions-'));
const read = (relative) => readFileSync(fileURLToPath(new URL(relative, import.meta.url)), 'utf8');

test('the checks of the versions are the ones that the switcher has to pass', () => {
	const names = versionChecks().map((r) => r.name);
	for (const name of ['versions-switch', 'versions-missing-page', 'versions-latest', 'versions-menu', 'versions-none', 'versions-before-the-first-release']) {
		assert.ok(names.includes(name), `${name} is missing`);
	}
});

test('the checks of the versions run only for a site that was put together with a release, and say so when they do not', () => {
	const section = script.slice(script.indexOf('if [ -f "$dist/versions.json" ]'), script.indexOf('drive versions-switch'));
	assert.match(section, /jq -r '\.latest \/\/ empty' "\$dist\/versions\.json"/);
	assert.match(section, /echo "skip  versions /);
	assert.match(section, /skipping=1/);
	const after = script.slice(script.lastIndexOf('drive versions-before-the-first-release'));
	assert.match(after.slice(after.indexOf('\nEOF\n')), /^\nEOF\nskipping=''/, 'the checks after the versions would be skipped as well');
	assert.ok(script.indexOf("skipping=''", script.indexOf('drive versions-before-the-first-release')) < script.indexOf('feedback=\'\''), 'skipping is not put back before the feedback');
});

test('what the checks of the versions look for is what the component renders', () => {
	for (const hook of ['data-sm-versions', 'data-manifest=', 'data-current=', 'sm-versions-${variant}', "const id = `sm-versions-${variant}`"]) {
		assert.ok(switcher.includes(hook), `${hook} is not in VersionSwitcher.astro`);
	}
	assert.ok(/variant: 'header' \| 'menu'/.test(switcher), 'the places of the switcher are not the header and the menu');
	const used = versionChecks().map((r) => r.body).join('\n');
	for (const selector of ['.sm-versions-header', '.sm-versions-menu', '#sm-versions-header', '#sm-versions-menu', 'label[for=sm-versions-header]', 'label[for=sm-versions-menu]']) {
		assert.ok(used.includes(selector), `no check of the versions uses ${selector}: the list of what they look for is out of date`);
	}
	assert.match(read('../src/components/Header.astro'), /<VersionSwitcher variant="header" \/>/);
	assert.match(read('../src/components/Sidebar.astro'), /<VersionSwitcher variant="menu" \/>/);
});

test('the words that the checks of the versions expect are the words of the site', () => {
	const en = words('en');
	const body = versionChecks().map((r) => r.body).join('\n');
	assert.ok(body.includes(`'${en['sm.versions.development']}'`), 'the development documentation is not named as en.json names it');
	assert.ok(body.includes(`'${en['sm.versions.label']}'`), 'the label is not the one of en.json');
	assert.ok(body.includes(`(${en['sm.versions.latest']})`), 'the newest release is not marked as en.json marks it');
});

test('a check of the versions that changes the page waits for the address and the load before it looks at the new one', () => {
	for (const { name, body } of versionChecks()) {
		const { steps } = JSON.parse(body);
		for (const [i, step] of steps.entries()) {
			if (step.type !== 'evaluate' || !/location\.assign|new Event\('change'/.test(step.expression)) continue;
			assert.ok(steps[i + 1]?.type === 'wait' && steps[i + 1].url && steps[i + 2]?.type === 'wait' && steps[i + 2].loadState, `${name} step ${i}: the page is left and the next steps are not a wait for the address and one for the load`);
		}
	}
});

test('the pages that the stub of /latest/ is for are pages of the site', () => {
	for (const { name, body } of versionChecks()) {
		for (const m of body.matchAll(/location\.assign\('\/latest(\/[^'#]*)/g)) {
			assert.ok(m[1] === '/' || isPage(m[1]), `${name} sends the browser to /latest${m[1]}, which is no page of the documentation`);
		}
	}
});

test('the answers that the checks give to a page that asks for versions.json are what the tool writes', () => {
	const none = versionChecks().find((r) => r.name === 'versions-before-the-first-release');
	const manifest = /JSON\.stringify\((\{[^)]*\})\)/.exec(JSON.parse(none.body).injectScripts[0])?.[1];
	assert.ok(manifest, 'the manifest of the site before its first release is not in the check');
	assert.deepEqual(Function(`return (${manifest})`)(), { schema: 1, versions: [{ id: 'next', kind: 'development', path: '/' }] });
});
