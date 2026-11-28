import assert from 'node:assert/strict';
import { test } from 'node:test';
import { normalizeBase, versionSettings } from './config.mjs';

const settings = (env) => versionSettings({ env });

test('a build with no version in its environment is the development documentation at the root, without a switcher', () => {
	assert.deepEqual(settings({}), {
		id: 'next',
		release: false,
		base: '',
		root: '',
		enabled: false,
		noindex: false,
		manifestPath: '/versions.json',
	});
});

test('the site that publishes several versions turns the switcher on for the development documentation', () => {
	for (const on of ['1', 'true', 'yes', 'on', 'TRUE']) assert.equal(settings({ DOCS_VERSIONS: on }).enabled, true, on);
	for (const off of ['', '0', 'false', 'no', 'off', ' ']) assert.equal(settings({ DOCS_VERSIONS: off }).enabled, false, `"${off}"`);
	const dev = settings({ DOCS_VERSIONS: '1' });
	assert.equal(dev.release, false);
	assert.equal(dev.noindex, false, 'the development documentation is the one that is indexed');
});

test('a release is served under its id, has a switcher and is not indexed', () => {
	assert.deepEqual(settings({ DOCS_VERSION: 'v1' }), { id: 'v1', release: true, base: '/v1', root: '', enabled: true, noindex: true, manifestPath: '/versions.json' });
	assert.equal(settings({ DOCS_VERSION: 'v12', SITE_BASE: '/v12/' }).base, '/v12');
	assert.equal(settings({ DOCS_VERSION: 'v3', SITE_BASE: '' }).base, '/v3', 'an empty base is no base');
});

test('on a project site the release is under the base of the site, and versions.json is in the root of the site', () => {
	const v2 = settings({ DOCS_VERSION: 'v2', SITE_BASE: '/surfmonkey/v2' });
	assert.equal(v2.base, '/surfmonkey/v2');
	assert.equal(v2.root, '/surfmonkey');
	assert.equal(v2.manifestPath, '/surfmonkey/versions.json');
	const dev = settings({ DOCS_VERSIONS: '1', SITE_BASE: '/surfmonkey' });
	assert.equal(dev.base, '/surfmonkey');
	assert.equal(dev.root, '/surfmonkey');
	assert.equal(dev.manifestPath, '/surfmonkey/versions.json');
});

test('an id that is not a version, and a base that is not under it, are refused', () => {
	for (const bad of ['1', 'v', 'v1.2', 'next', 'latest', 'V1', '../x', 'v1/']) {
		assert.throws(() => settings({ DOCS_VERSION: bad }), /DOCS_VERSION is/, bad);
	}
	assert.throws(() => settings({ DOCS_VERSION: 'v1', SITE_BASE: '/' }), /has to end with it/);
	assert.throws(() => settings({ DOCS_VERSION: 'v1', SITE_BASE: '/v2' }), /has to end with it/);
	assert.throws(() => settings({ DOCS_VERSION: 'v1', SITE_BASE: '/xv1' }), /has to end with it/);
});

test('the base is a path with a leading slash and no trailing one, empty for the root', () => {
	assert.equal(normalizeBase(undefined), '');
	assert.equal(normalizeBase('/'), '');
	assert.equal(normalizeBase(''), '');
	assert.equal(normalizeBase('/a/b/'), '/a/b');
	assert.equal(normalizeBase('a'), '/a');
	assert.equal(normalizeBase('  /a// '), '/a');
});
