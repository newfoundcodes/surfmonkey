import assert from 'node:assert/strict';
import { test } from 'node:test';
import { choices, homeUrl, label, pageUrl, parseManifest, relativePath, shouldShow } from './logic.js';

const words = { development: 'Development', latest: 'latest' };

/** What tools/docsversions writes for a site with two releases. */
const written = () => ({
	schema: 1,
	latest: 'v2',
	versions: [
		{ id: 'next', kind: 'development', path: '/' },
		{ id: 'v2', kind: 'release', path: '/v2/', release: '2.0.1' },
		{ id: 'v1', kind: 'release', path: '/v1/', release: '1.4.2' },
	],
});

test('the manifest that the tool writes is read as it is', () => {
	assert.deepEqual(parseManifest(written()), {
		latest: 'v2',
		versions: [
			{ id: 'next', kind: 'development', path: '/' },
			{ id: 'v2', kind: 'release', path: '/v2/', release: '2.0.1' },
			{ id: 'v1', kind: 'release', path: '/v1/', release: '1.4.2' },
		],
	});
	assert.deepEqual(parseManifest({ schema: 1, versions: [{ id: 'next', kind: 'development', path: '/' }] }), {
		latest: '',
		versions: [{ id: 'next', kind: 'development', path: '/' }],
	});
});

test('what is not a manifest of this schema is no manifest, so that the switcher stays hidden', () => {
	const broken = [
		undefined,
		null,
		'text',
		42,
		[],
		{},
		{ schema: 2, versions: [] },
		{ schema: 1 },
		{ schema: 1, versions: {} },
		{ schema: 1, versions: [null] },
		{ schema: 1, versions: ['v1'] },
	];
	for (const value of broken) assert.equal(parseManifest(value), null, JSON.stringify(value));
	const mutate = (change) => {
		const m = written();
		change(m);
		return m;
	};
	assert.equal(parseManifest(mutate((m) => (m.versions[1].id = 'latest'))), null, 'an id that is not a version');
	assert.equal(
		parseManifest(
			mutate((m) => {
				m.versions[1] = { ...m.versions[2] };
				m.latest = 'v1';
			}),
		),
		null,
		'an id that is listed twice',
	);
	assert.equal(parseManifest(mutate((m) => (m.versions[1].kind = 'development'))), null, 'a release that says it is the development documentation');
	assert.equal(parseManifest(mutate((m) => (m.versions[0].kind = 'release'))), null, 'development documentation that says it is a release');
	assert.equal(parseManifest(mutate((m) => (m.versions[1].path = '//evil.example/'))), null, 'a path to somewhere else');
	assert.equal(parseManifest(mutate((m) => (m.versions[1].path = 'https://evil.example/v2/'))), null, 'an address');
	assert.equal(parseManifest(mutate((m) => (m.versions[1].path = '/v2'))), null, 'a path that is not the one of the version');
	assert.equal(parseManifest(mutate((m) => (m.versions[0].path = '/next/'))), null, 'development documentation that is not at the root');
	assert.equal(parseManifest(mutate((m) => (m.latest = 'v9'))), null, 'a latest that is not listed');
	assert.equal(parseManifest(mutate((m) => (m.latest = 'next'))), null, 'a latest that is not a release');
});

test('there is something to switch to once there is a release', () => {
	assert.equal(shouldShow(parseManifest(written())), true);
	assert.equal(shouldShow(parseManifest({ schema: 1, versions: [{ id: 'next', kind: 'development', path: '/' }] })), false, 'before the first release');
	assert.equal(shouldShow(null), false);
});

test('the list names the development documentation by its word and marks the newest release', () => {
	const manifest = parseManifest(written());
	assert.deepEqual(
		choices(manifest, 'v1', words).map((c) => [c.id, c.label, c.path, c.current]),
		[
			['next', 'Development', '/', false],
			['v2', 'v2 (latest)', '/v2/', false],
			['v1', 'v1', '/v1/', true],
		],
	);
	assert.equal(choices(manifest, 'next', { development: 'Desarrollo', latest: 'última' })[0].label, 'Desarrollo');
	assert.equal(label({ id: 'v2', kind: 'release', path: '/v2/' }, 'v2', { development: 'x', latest: 'última' }), 'v2 (última)');
	assert.equal(label({ id: 'v2', kind: 'release', path: '/v2/' }, '', words), 'v2');
});

test('a page of a version that the manifest no longer lists is still marked as where the reader is', () => {
	const manifest = parseManifest(written());
	const list = choices(manifest, 'v0', words);
	assert.equal(list.filter((c) => c.current).length, 1);
	assert.deepEqual(list[list.length - 1], { id: 'v0', label: 'v0', path: '/v0/', current: true });
	const dev = choices(parseManifest({ schema: 1, versions: [{ id: 'v1', kind: 'release', path: '/v1/' }] }), 'next', words);
	assert.deepEqual(dev[dev.length - 1], { id: 'next', label: 'Development', path: '/', current: true });
});

test('the path of a page inside its version is what is left when the base of the build is taken off', () => {
	assert.equal(relativePath('/v1/guides/pdf/', '/v1'), '/guides/pdf/');
	assert.equal(relativePath('/v1/es/guides/pdf/', '/v1'), '/es/guides/pdf/');
	assert.equal(relativePath('/v1/', '/v1'), '/');
	assert.equal(relativePath('/v1', '/v1'), '/');
	assert.equal(relativePath('/surfmonkey/v2/api/overview/', '/surfmonkey/v2'), '/api/overview/');
	assert.equal(relativePath('/guides/pdf/', ''), '/guides/pdf/');
	assert.equal(relativePath('/v10/guides/', '/v1'), '/v10/guides/', 'the base is a whole segment');
	assert.equal(relativePath('/elsewhere/', '/v1'), '/elsewhere/');
});

test('the same page in another version is the same path inside it, under the root of the site', () => {
	const next = { path: '/' };
	const v2 = { path: '/v2/' };
	assert.equal(pageUrl(v2, { root: '', relative: '/guides/pdf/' }), '/v2/guides/pdf/');
	assert.equal(pageUrl(next, { root: '', relative: '/guides/pdf/' }), '/guides/pdf/');
	assert.equal(pageUrl(v2, { root: '', relative: '/' }), '/v2/');
	assert.equal(pageUrl(next, { root: '', relative: '/' }), '/');
	assert.equal(pageUrl(v2, { root: '/surfmonkey', relative: '/es/guides/pdf/', hash: '#options' }), '/surfmonkey/v2/es/guides/pdf/#options');
	assert.equal(pageUrl(next, { root: '/surfmonkey', relative: '/api/overview/' }), '/surfmonkey/api/overview/');
});

test('when the page is not in the other version the reader goes to its first page, in their language', () => {
	assert.equal(homeUrl({ path: '/v2/' }, { root: '' }), '/v2/');
	assert.equal(homeUrl({ path: '/v2/' }, { root: '', locale: 'es' }), '/v2/es/');
	assert.equal(homeUrl({ path: '/' }, { root: '', locale: 'es' }), '/es/');
	assert.equal(homeUrl({ path: '/' }, { root: '/surfmonkey' }), '/surfmonkey/');
	assert.equal(homeUrl({ path: '/v1/' }, { root: '/surfmonkey', locale: 'es' }), '/surfmonkey/v1/es/');
});
