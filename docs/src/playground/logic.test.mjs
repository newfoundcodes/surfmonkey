import assert from 'node:assert/strict';
import test from 'node:test';
import {
	blockedAsMixedContent,
	coerceField,
	corsCommand,
	deletePath,
	deviceSummary,
	envelopeFile,
	explainFailure,
	extensionFor,
	findDevice,
	formatField,
	getPath,
	groupSteps,
	humanSize,
	initialInputs,
	isLoopback,
	learn,
	newStep,
	normalizeServer,
	pathNames,
	prettyJson,
	problemSummary,
	responseKind,
	setPath,
	toCurl,
	truncateLines,
	buildRequest,
} from './logic.js';

const SERVER = 'http://localhost:9876';

const getPage = {
	method: 'GET',
	path: '/api/v1/sessions/{sessionId}/pages/{pageId}',
	auth: 'key',
	parameters: [
		{ name: 'sessionId', in: 'path', type: 'string', required: true },
		{ name: 'pageId', in: 'path', type: 'string', required: true },
		{ name: 'format', in: 'query', type: 'string', required: true, example: 'png' },
		{ name: 'quality', in: 'query', type: 'integer' },
	],
};

const screenshot = {
	method: 'POST',
	path: '/api/v1/screenshot',
	auth: 'key',
	parameters: [{ name: 'Idempotency-Key', in: 'header', type: 'string' }],
	body: { required: true, example: { url: 'https://example.com' } },
	produces: ['image/png', 'application/json'],
};

test('normalizeServer accepts what people type and refuses what is not an address', () => {
	assert.deepEqual(normalizeServer('localhost:9876'), { url: 'http://localhost:9876' });
	assert.deepEqual(normalizeServer('  http://127.0.0.1:9876/  '), { url: 'http://127.0.0.1:9876' });
	assert.deepEqual(normalizeServer('https://sm.example.com/prefix//?x=1#top'), { url: 'https://sm.example.com/prefix' });
	assert.deepEqual(normalizeServer('https://sm.example.com'), { url: 'https://sm.example.com' });
	assert.match(normalizeServer('').error, /Enter the address/);
	assert.match(normalizeServer('ftp://example.com').error, /http:\/\//);
	assert.match(normalizeServer('http://').error, /not an address/);
});

test('loopback names are the ones browsers trust over http', () => {
	for (const host of ['localhost', 'LOCALHOST', 'api.localhost', '127.0.0.1', '127.1.2.3', '[::1]', '::1']) assert.equal(isLoopback(host), true, host);
	for (const host of ['192.168.1.5', 'example.com', 'localhost.example.com', '10.0.0.1', '128.0.0.1']) assert.equal(isLoopback(host), false, host);

	assert.equal(blockedAsMixedContent('https:', 'http://192.168.1.5:9876'), true);
	assert.equal(blockedAsMixedContent('https:', 'http://sm.example.com'), true);
	assert.equal(blockedAsMixedContent('https:', 'http://localhost:9876'), false);
	assert.equal(blockedAsMixedContent('https:', 'https://sm.example.com'), false);
	assert.equal(blockedAsMixedContent('http:', 'http://192.168.1.5:9876'), false, 'an http page may call http');
	assert.equal(blockedAsMixedContent('https:', 'nonsense'), false);
});

test('paths: get, set and delete leave the original alone', () => {
	const value = { emulation: { device: 'Pixel 7', viewport: { width: 1 } }, list: [{ id: 'a' }, { id: 'b' }] };
	assert.equal(getPath(value, 'emulation.device'), 'Pixel 7');
	assert.equal(getPath(value, 'list.1.id'), 'b');
	assert.equal(getPath(value, 'emulation.nope.deeper'), undefined);
	assert.equal(getPath(null, 'a'), undefined);
	assert.equal(getPath('text', 'length'), undefined, 'a string has no fields to follow');

	const set = setPath(value, 'emulation.device', 'iPhone 14');
	assert.equal(set.emulation.device, 'iPhone 14');
	assert.equal(value.emulation.device, 'Pixel 7');
	assert.deepEqual(set.emulation.viewport, { width: 1 }, 'siblings stay');
	assert.deepEqual(setPath({}, 'a.b.c', 1), { a: { b: { c: 1 } } });
	assert.deepEqual(setPath(undefined, 'device', 'x'), { device: 'x' });
	assert.deepEqual(setPath({ a: 'text' }, 'a.b', 1), { a: { b: 1 } }, 'something that is not an object makes way');

	assert.deepEqual(deletePath({ emulation: { device: 'x' }, name: 'a' }, 'emulation.device'), { name: 'a' }, 'the object it empties goes with it');
	assert.deepEqual(deletePath({ emulation: { device: 'x', locale: 'fr' } }, 'emulation.device'), { emulation: { locale: 'fr' } });
	assert.deepEqual(deletePath({ a: 1 }, 'b'), { a: 1 });
	assert.deepEqual(deletePath({ a: 1, b: 2 }, 'a'), { b: 2 });
	assert.equal(deletePath(null, 'a'), null);
});

test('buildRequest fills the path, the query, the key and the body', () => {
	assert.deepEqual(pathNames('/a/{x}/b/{y}'), ['x', 'y']);

	const request = buildRequest(
		getPage,
		{ path: { sessionId: 'a b', pageId: 'p/1' }, query: { format: 'png', quality: '', other: undefined, width: 0 }, apiKey: 'sm_secret' },
		SERVER,
	);
	assert.deepEqual(request, {
		method: 'GET',
		url: 'http://localhost:9876/api/v1/sessions/a%20b/pages/p%2F1?format=png&width=0',
		headers: { Authorization: 'Bearer sm_secret' },
	});

	assert.match(buildRequest(getPage, { path: { sessionId: 'a' } }, SERVER).error, /Fill in pageId first/);
	assert.match(buildRequest(getPage, { path: {} }, SERVER).error, /sessionId and pageId/);
	assert.match(buildRequest(getPage, { path: { sessionId: ' ', pageId: 'p' } }, SERVER).error, /sessionId/, 'blank is missing');

	const withBody = buildRequest(screenshot, { bodyText: '  {"url":"https://example.com"}  ', header: { 'Idempotency-Key': ' k1 ', Empty: '' } }, `${SERVER}/prefix`);
	assert.equal(withBody.url, 'http://localhost:9876/prefix/api/v1/screenshot');
	assert.deepEqual(withBody.headers, { 'Idempotency-Key': 'k1', 'Content-Type': 'application/json' }, 'no key typed, no Authorization');
	assert.equal(withBody.body, '{"url":"https://example.com"}');

	assert.match(buildRequest(screenshot, { bodyText: '{"url":' }, SERVER).error, /not valid JSON/);
	assert.match(buildRequest(screenshot, { bodyText: '   ' }, SERVER).error, /needs a body/);
	const optional = buildRequest({ ...screenshot, body: { required: false } }, { bodyText: '' }, SERVER);
	assert.equal('body' in optional, false);
	assert.equal('Content-Type' in optional.headers, false);

	const open = buildRequest({ method: 'GET', path: '/health', auth: 'none', parameters: [] }, { apiKey: 'sm_secret' }, SERVER);
	assert.deepEqual(open, { method: 'GET', url: 'http://localhost:9876/health', headers: {} }, 'a public operation never gets the key');
});

test('initialInputs uses what is known and the documented value of what is required', () => {
	assert.deepEqual(initialInputs(getPage, { sessionId: 's1' }), { path: { sessionId: 's1', pageId: '' }, query: { format: 'png' }, header: {} });
	assert.deepEqual(initialInputs({ method: 'POST', path: '/x', parameters: undefined }), { path: {}, query: {}, header: {} });
});

test('learn keeps the ids a response hands out and ignores what is not an id', () => {
	const create = { feeds: [{ param: 'sessionId', from: 'session.id' }, { param: 'pageId', from: 'page.id' }] };
	assert.deepEqual(learn(create, { session: { id: 's1' }, page: { id: 'p1' } }, { jobId: 'j1' }), { jobId: 'j1', sessionId: 's1', pageId: 'p1' });
	assert.deepEqual(learn(create, { session: { id: 's2' } }, { pageId: 'old' }), { pageId: 'old', sessionId: 's2' }, 'an id the response lacks is kept as it was');
	assert.deepEqual(learn(create, { session: { id: 12 }, page: { id: '' } }, {}), {}, 'numbers and empty strings are not ids');
	assert.deepEqual(learn({}, { id: 'x' }, { a: 'b' }), { a: 'b' });
	assert.deepEqual(learn({ feeds: [{ param: 'sessionId', from: 'sessions.0.id' }] }, { sessions: [{ id: 'first' }, { id: 'second' }] }), { sessionId: 'first' });
});

test('toCurl keeps the key out, escapes quotes and writes binary answers to a file', () => {
	const post = buildRequest(screenshot, { apiKey: 'sm_secret', bodyText: `{"url":"https://example.com","selector":"a[title='it']"}` }, SERVER);
	const command = toCurl(post, screenshot);
	assert.ok(!command.includes('sm_secret'), 'the key never appears');
	assert.equal(
		command,
		[
			`curl -X POST 'http://localhost:9876/api/v1/screenshot'`,
			`-H "Authorization: Bearer $SURFMONKEY_API_KEY"`,
			`-H 'Content-Type: application/json'`,
			`-d '{\n  "url": "https://example.com",\n  "selector": "a[title='\\''it'\\'']"\n}'`,
			`-o response.png`,
		].join(' \\\n  '),
	);

	// The file is named for the image format that was asked for, in the body or in the query.
	const jpeg = toCurl({ method: 'POST', url: 'http://x/s', headers: {}, body: '{"format":"jpeg"}' }, screenshot);
	assert.ok(jpeg.endsWith('-o response.jpg'), jpeg);
	assert.ok(toCurl({ method: 'GET', url: 'http://x/s?format=webp', headers: {} }, screenshot).endsWith('-o response.webp'));
	assert.ok(toCurl({ method: 'POST', url: 'http://x/s', headers: {}, body: '{"format":"gif"}' }, screenshot).endsWith('-o response.png'), 'an unknown format falls back to the first type');
	assert.ok(toCurl({ method: 'POST', url: 'http://x/p', headers: {}, body: '{"format":"A4"}' }, { produces: ['application/pdf'] }).endsWith('-o response.pdf'), 'format means something else for a PDF');

	const get = toCurl({ method: 'GET', url: 'http://localhost:9876/health', headers: {} }, { produces: ['application/json'] });
	assert.equal(get, `curl 'http://localhost:9876/health'`, 'GET needs no -X and JSON needs no file');
	assert.equal(toCurl({ method: 'POST', url: 'http://x/y', headers: {}, body: 'not json' }, {}), `curl -X POST 'http://x/y' \\\n  -d 'not json'`);
});

test('extensionFor names the file a content type is saved as', () => {
	assert.equal(extensionFor('image/png'), 'png');
	assert.equal(extensionFor('image/jpeg; charset=binary'), 'jpg');
	assert.equal(extensionFor('application/pdf'), 'pdf');
	assert.equal(extensionFor('video/mp4'), 'mp4');
	assert.equal(extensionFor('multipart/related'), 'mhtml');
	assert.equal(extensionFor('application/octet-stream'), 'bin');
	assert.equal(extensionFor('audio/ogg'), 'bin');
	assert.equal(extensionFor('text/plain; charset=utf-8'), 'txt');
	assert.equal(extensionFor(''), 'txt');
});

test('coerceField turns what is typed into the value of the field', () => {
	assert.deepEqual(coerceField({ type: 'string' }, 'a b'), { value: 'a b' });
	assert.deepEqual(coerceField({ type: 'string' }, ''), { remove: true });
	assert.deepEqual(coerceField({ type: 'string' }, '  '), { value: '  ' }, 'spaces are a value for a string');

	assert.deepEqual(coerceField({ type: 'integer' }, ' 42 '), { value: 42 });
	assert.deepEqual(coerceField({ type: 'integer' }, '0'), { value: 0 });
	assert.deepEqual(coerceField({ type: 'integer' }, ''), { remove: true });
	assert.match(coerceField({ type: 'integer' }, '1.5').error, /whole number/);
	assert.match(coerceField({ type: 'integer' }, 'abc').error, /number/);
	assert.deepEqual(coerceField({ type: 'number' }, '1.5'), { value: 1.5 });
	assert.match(coerceField({ type: 'number' }, 'Infinity').error, /number/);

	assert.deepEqual(coerceField({ type: 'boolean' }, 'true'), { value: true });
	assert.deepEqual(coerceField({ type: 'boolean' }, 'false'), { value: false });
	assert.deepEqual(coerceField({ type: 'boolean' }, ''), { remove: true });
	assert.match(coerceField({ type: 'boolean' }, 'maybe').error, /true or false/);

	assert.deepEqual(coerceField({ type: 'array', items: 'string' }, 'a\n\n b \r\nc'), { value: ['a', 'b', 'c'] });
	assert.deepEqual(coerceField({ type: 'array', items: 'string' }, ' \n '), { remove: true });
	assert.deepEqual(coerceField({ type: 'array', items: 'json' }, '[{"a":1}]'), { value: [{ a: 1 }] });
	assert.match(coerceField({ type: 'array', items: 'json' }, '{"a":1}').error, /array/);

	assert.deepEqual(coerceField({ type: 'object' }, '{"width": 800}'), { value: { width: 800 } });
	assert.match(coerceField({ type: 'object' }, '[1]').error, /object/);
	assert.match(coerceField({ type: 'object' }, '{width').error, /valid JSON/);
	assert.deepEqual(coerceField({ type: 'object' }, '  '), { remove: true });
	assert.deepEqual(coerceField({ type: 'json' }, '"text"'), { value: 'text' });
	assert.deepEqual(coerceField({ type: 'json' }, 'null'), { value: null });
});

test('formatField shows a value the way coerceField reads it back', () => {
	const cases = [
		[{ type: 'string' }, 'a b'],
		[{ type: 'integer' }, 42],
		[{ type: 'number' }, 1.5],
		[{ type: 'boolean' }, true],
		[{ type: 'boolean' }, false],
		[{ type: 'array', items: 'string' }, ['a', 'b']],
		[{ type: 'array', items: 'json' }, [{ a: 1 }, { b: [2] }]],
		[{ type: 'object' }, { width: 800, height: 600 }],
		[{ type: 'json' }, 'text'],
		[{ type: 'json' }, 7],
		[{ type: 'json' }, { a: [1, 2] }],
	];
	for (const [field, value] of cases) {
		const text = formatField(field, value);
		const back = coerceField(field, text);
		assert.deepEqual(back.value, value, `${field.type}: ${JSON.stringify(value)} -> ${JSON.stringify(text)}`);
	}
	assert.equal(formatField({ type: 'string' }, undefined), '');
	assert.equal(formatField({ type: 'string' }, null), '');
	assert.equal(formatField({ type: 'array', items: 'string' }, ['a', 'b']), 'a\nb');
	assert.ok(formatField({ type: 'object' }, { text: 'x'.repeat(100) }).includes('\n'), 'a long object is indented');
});

test('steps start from their starter, and the menu is grouped and sorted', () => {
	const def = { type: 'click', starter: { selector: 'button', nested: { a: 1 } } };
	const step = newStep(def);
	assert.deepEqual(step, { type: 'click', selector: 'button', nested: { a: 1 } });
	step.nested.a = 2;
	assert.equal(def.starter.nested.a, 1, 'the starter is copied, not shared');
	assert.deepEqual(newStep({ type: 'back' }), { type: 'back' });

	const data = {
		categories: ['Navigation', 'Input', 'Empty'],
		steps: [
			{ type: 'type', category: 'Input' },
			{ type: 'navigate', category: 'Navigation' },
			{ type: 'click', category: 'Input' },
			{ type: 'odd', category: 'Other' },
		],
	};
	assert.deepEqual(
		groupSteps(data).map((g) => [g.category, g.steps.map((s) => s.type)]),
		[
			['Navigation', ['navigate']],
			['Input', ['click', 'type']],
			['Other', ['odd']],
		],
	);
});

test('devices are described and found by name', () => {
	assert.equal(deviceSummary({ width: 390, height: 844, deviceScaleFactor: 3, mobile: true, touch: true }), '390 × 844 @3x · mobile · touch');
	assert.equal(deviceSummary({ width: 412, height: 915, deviceScaleFactor: 2.625, mobile: true }), '412 × 915 @2.63x · mobile');
	assert.equal(deviceSummary({ width: 1280, height: 800, deviceScaleFactor: 1 }), '1280 × 800');
	assert.equal(deviceSummary({ width: 844, height: 390, deviceScaleFactor: 2, landscape: true }), '844 × 390 @2x · landscape');
	assert.equal(deviceSummary({ width: 1, height: 1, deviceScaleFactor: 1.5 }), '1 × 1 @1.5x');

	const devices = [{ name: 'iPhone 14' }, { name: 'Pixel 7' }];
	assert.equal(findDevice(devices, ' pixel 7 ').name, 'Pixel 7');
	assert.equal(findDevice(devices, 'Pixel'), undefined);
	assert.equal(findDevice(devices, ''), undefined);
	assert.equal(findDevice(devices, undefined), undefined);
});

test('responses are shown by their kind', () => {
	const kinds = {
		'application/json': 'json',
		'application/json; charset=utf-8': 'json',
		'application/problem+json': 'json',
		'application/schema+json': 'json',
		'image/png': 'image',
		'video/webm': 'video',
		'application/pdf': 'pdf',
		'text/plain; version=0.0.4': 'text',
		'text/html': 'text',
		'application/yaml': 'text',
		'text/event-stream': 'stream',
		'multipart/related': 'binary',
		'application/octet-stream': 'binary',
		'': 'empty',
	};
	for (const [type, kind] of Object.entries(kinds)) assert.equal(responseKind(type), kind, type);
	assert.equal(responseKind(), 'empty');
});

test('prettyJson indents, cuts long strings and caps the whole', () => {
	assert.equal(prettyJson('{"a":1,"b":[true]}'), '{\n  "a": 1,\n  "b": [\n    true\n  ]\n}');
	const shown = JSON.parse(prettyJson(JSON.stringify({ data: 'A'.repeat(5000), nested: [{ png: 'B'.repeat(300) }], short: 'ok' })));
	assert.equal(shown.short, 'ok');
	assert.match(shown.data, /^A{60}… \(5,000 characters\)$/);
	assert.match(shown.nested[0].png, /^B{60}… \(300 characters\)$/);
	assert.equal(prettyJson('not json'), 'not json');
	const long = prettyJson(JSON.stringify(Array.from({ length: 5000 }, (_, i) => ({ index: i }))), { maxLength: 1000 });
	assert.ok(long.length < 1100);
	assert.match(long, /more characters$/);
});

test('small helpers read the response', () => {
	assert.deepEqual(envelopeFile({ data: 'iVBOR', contentType: 'image/png', size: 5 }), { contentType: 'image/png', base64: 'iVBOR' });
	assert.equal(envelopeFile({ data: '', contentType: 'image/png' }), null);
	assert.equal(envelopeFile({ data: 5, contentType: 'image/png' }), null);
	assert.equal(envelopeFile([]), null);
	assert.equal(envelopeFile(null), null);

	assert.equal(problemSummary({ title: 'Bad Request', detail: 'url is required', code: 'invalid_request' }), 'Bad Request: url is required (invalid_request)');
	assert.equal(problemSummary({ title: 'Not Found' }), 'Not Found');
	assert.equal(problemSummary({ code: 'x' }), '(x)');
	assert.equal(problemSummary('text'), '');
	assert.equal(problemSummary(null), '');

	assert.equal(truncateLines('short\n' + 'x'.repeat(300), 10), 'short\nxxxxxxxxxx… (300 characters)');

	assert.equal(humanSize(0), '0 B');
	assert.equal(humanSize(1023), '1023 B');
	assert.equal(humanSize(1536), '1.5 KB');
	assert.equal(humanSize(20 * 1024), '20 KB');
	assert.equal(humanSize(5 * 1024 * 1024), '5.0 MB');
	assert.equal(humanSize(NaN), '');
	assert.equal(humanSize(-1), '');
});

test('a failed request is explained by where the page and the server are', () => {
	const docs = { origin: 'https://surfmonkey.newfoundcodes.com', protocol: 'https:' };

	const mixed = explainFailure({ server: 'http://192.168.1.5:9876', page: docs, reachable: undefined });
	assert.match(mixed.title, /blocks this request/);
	assert.match(mixed.lines.join(' '), /mixed content/);
	assert.equal(mixed.command, undefined);

	const cors = explainFailure({ server: SERVER, page: docs, reachable: true });
	assert.match(cors.title, /answered/);
	assert.equal(cors.command, 'surfmonkey serve --server.cors.enabled true --server.cors.allowed-origins https://surfmonkey.newfoundcodes.com');
	assert.equal(cors.command, corsCommand(docs.origin));
	assert.match(cors.lines[0], /localhost:9876 for https:\/\/surfmonkey\.newfoundcodes\.com/);
	assert.equal(cors.lines.length, 1, 'the command follows the line that introduces it');
	assert.match(cors.after[0], /send the request again/);

	const down = explainFailure({ server: SERVER, page: docs, reachable: false });
	assert.match(down.title, /did not reach/);
	assert.match(down.lines.join(' '), /surfmonkey serve/);
	assert.match(down.lines.join(' '), /connect to devices on your network/, 'the permission prompt of an https page calling localhost');

	const local = explainFailure({ server: SERVER, page: { origin: 'http://localhost:4321', protocol: 'http:' }, reachable: false });
	assert.doesNotMatch(local.lines.join(' '), /devices on your network/);

	const remote = explainFailure({ server: 'https://sm.example.com', page: docs, reachable: undefined });
	assert.match(remote.lines.join(' '), /firewall/);
	assert.doesNotMatch(remote.lines.join(' '), /surfmonkey serve/);
});
