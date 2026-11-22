import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import { brief, buildPlayground, canTry, stepCategories, stepPrimary } from './playground-data.mjs';

const read = async (name) => JSON.parse(await readFile(new URL(`../public/${name}`, import.meta.url), 'utf8'));

/** A small API: a one-shot capture, a session with a page, a step list, a job, a stream and an admin call. */
const spec = {
	security: [{ apiKey: [] }, { bearer: [] }],
	paths: {
		'/api/v1/capture': {
			post: {
				operationId: 'capture',
				summary: 'Capture a page',
				tags: ['Capture'],
				requestBody: { required: true, content: { 'application/json': { schema: { $ref: '#/components/schemas/CaptureRequest' } } } },
				responses: { 200: { description: 'ok', content: { 'image/png': {}, 'application/json': {} } } },
			},
		},
		'/api/v1/sessions': {
			post: {
				operationId: 'createSession',
				tags: ['Sessions'],
				requestBody: { content: { 'application/json': { schema: { $ref: '#/components/schemas/SessionRequest' } } } },
				responses: { 201: { description: 'created', content: { 'application/json': { schema: { $ref: '#/components/schemas/Created' } } } } },
			},
			get: {
				operationId: 'listSessions',
				tags: ['Sessions'],
				responses: { 200: { description: 'ok', content: { 'application/json': { schema: { $ref: '#/components/schemas/List' } } } } },
			},
		},
		'/api/v1/sessions/{sessionId}': {
			parameters: [{ name: 'sessionId', in: 'path', required: true, schema: { type: 'string' }, description: 'The session. Longer text follows.' }],
			get: { operationId: 'getSession', tags: ['Sessions'], responses: { 200: { description: 'ok' } } },
		},
		'/api/v1/sessions/{sessionId}/pages/{pageId}': {
			get: {
				operationId: 'getPage',
				tags: ['Sessions'],
				parameters: [
					{ name: 'sessionId', in: 'path', required: true, schema: { type: 'string' } },
					{ name: 'pageId', in: 'path', schema: { type: 'string' } },
					{ name: 'full', in: 'query', schema: { type: 'boolean' }, example: true },
					{ name: 'Idempotency-Key', in: 'header', schema: { type: 'string' } },
					{ name: 'sid', in: 'cookie', schema: { type: 'string' } },
				],
				responses: { 200: { description: 'ok' } },
			},
		},
		'/api/v1/sessions/{sessionId}/pages/{pageId}/actions': {
			post: {
				operationId: 'runActions',
				tags: ['Sessions'],
				requestBody: { required: true, content: { 'application/json': { schema: { $ref: '#/components/schemas/ActionsRequest' } } } },
				responses: { 200: { description: 'ok' } },
			},
		},
		'/api/v1/sessions/{sessionId}/pages/{pageId}/events': {
			get: { operationId: 'pageEvents', tags: ['Sessions'], 'x-surfmonkey-sse': true, responses: { 200: { description: 'stream', content: { 'text/event-stream': {} } } } },
		},
		'/api/v1/sessions/{sessionId}/ws': {
			get: { operationId: 'sessionWebSocket', tags: ['Sessions'], responses: { 101: { description: 'Switching protocols.' }, 400: { description: 'Not a WebSocket handshake.' } } },
		},
		'/api/v1/jobs': {
			post: {
				operationId: 'createJob',
				tags: ['Jobs'],
				requestBody: { required: true, content: { 'application/json': { example: { type: 'pdf' }, schema: { $ref: '#/components/schemas/JobRequest' } } } },
				responses: { 202: { description: 'accepted', content: { 'application/json': { schema: { $ref: '#/components/schemas/Job' } } } } },
			},
		},
		'/api/v1/jobs/{jobId}': {
			parameters: [{ name: 'jobId', in: 'path', required: true, schema: { type: 'string' } }],
			get: { operationId: 'getJob', tags: ['Jobs'], responses: { 200: { description: 'ok' } } },
		},
		'/api/v1/admin/drain': {
			post: { operationId: 'adminDrain', tags: ['Admin'], security: [{ adminKey: [] }], responses: { 200: { description: 'ok' } } },
		},
		'/health': {
			get: { operationId: 'health', tags: ['System'], security: [{}], responses: { 200: { description: 'ok' } }, deprecated: true },
		},
	},
	components: {
		schemas: {
			Base: {
				type: 'object',
				required: ['mode'],
				properties: {
					url: { type: 'string', example: 'https://example.org' },
					html: { type: 'string' },
					mode: { type: 'string', enum: ['fast', 'slow'] },
					device: { type: 'string', description: 'A device. See the catalogue.' },
				},
			},
			CaptureRequest: {
				allOf: [
					{ $ref: '#/components/schemas/Base' },
					{
						type: 'object',
						required: ['count', 'tags', 'extra', 'flag'],
						properties: {
							count: { type: 'integer' },
							tags: { type: 'array', items: { type: 'string' } },
							extra: { type: 'object' },
							flag: { type: 'boolean' },
							actions: { type: 'array', items: { $ref: '#/components/schemas/Step' } },
						},
					},
				],
			},
			SessionRequest: { type: 'object', properties: { emulation: { $ref: '#/components/schemas/Emulation' }, name: { type: 'string' } } },
			Emulation: { type: 'object', properties: { device: { type: 'string' } } },
			Step: { type: 'object', properties: { type: { type: 'string' } } },
			ActionsRequest: { type: 'object', required: ['steps'], properties: { steps: { type: 'array', items: { $ref: '#/components/schemas/Step' } } } },
			JobRequest: { type: 'object', properties: { type: { type: 'string' } } },
			Created: {
				type: 'object',
				properties: {
					session: { type: 'object', properties: { id: { type: 'string' } } },
					page: { $ref: '#/components/schemas/Entity' },
				},
			},
			Entity: { type: 'object', properties: { id: { type: 'string' } } },
			List: { type: 'object', properties: { sessions: { type: 'array', items: { $ref: '#/components/schemas/Entity' } } } },
			Job: { type: 'object', properties: { id: { type: 'string' } } },
			StepClickParams: {
				allOf: [
					{ type: 'object', required: ['selector'], properties: { selector: { type: 'string', example: 'button' }, frameId: { type: 'string' } } },
					{ type: 'object', properties: { name: { type: 'string' }, button: { type: 'string', enum: ['left', 'right'] }, clickCount: { type: 'integer' } } },
				],
			},
		},
	},
};

const reference = {
	actions: [
		{ type: 'click', description: 'Click an element. It scrolls to it first.', paramsSchema: 'StepClickParams' },
		{ type: 'sleep', description: 'Wait.' },
	],
	devices: [
		{ name: 'Pixel 7', category: 'phone', width: 412, height: 915, deviceScaleFactor: 2.625, mobile: true, hasTouch: true },
		{ name: 'Desktop', category: 'desktop', width: 1280, height: 800, deviceScaleFactor: 1, mobile: false, hasTouch: false },
	],
};

test('brief keeps the first sentence and what abbreviations do not end', () => {
	assert.equal(brief('Click an element. It scrolls first.'), 'Click an element.');
	assert.equal(brief('Pick one (e.g. a selector) to use. More.'), 'Pick one (e.g. a selector) to use.');
	assert.equal(brief('No full stop'), 'No full stop');
	assert.equal(brief('  spaced\n out   text. Next. '), 'spaced out text.');
	assert.equal(brief(undefined), '');
	const long = brief(`${'word '.repeat(80)}end.`, 40);
	assert.equal(long.length, 40);
	assert.ok(long.endsWith('…'));
});

test('operations carry their method, path, auth and parameters', () => {
	const data = buildPlayground(spec, reference);
	const ops = data.operations;

	assert.deepEqual(Object.keys(ops).sort(), ['adminDrain', 'capture', 'createJob', 'createSession', 'getJob', 'getPage', 'getSession', 'health', 'listSessions', 'pageEvents', 'runActions']);
	assert.equal(ops.sessionWebSocket, undefined, 'an operation that switches protocols cannot be tried from a page');
	assert.equal(canTry(spec.paths['/api/v1/sessions/{sessionId}/ws'].get), false);
	assert.equal(canTry(spec.paths['/api/v1/capture'].post), true);
	assert.equal(ops.capture.method, 'POST');
	assert.equal(ops.capture.path, '/api/v1/capture');
	assert.equal(ops.capture.summary, 'Capture a page');
	assert.equal(ops.createSession.summary, 'createSession', 'the operationId stands in for a missing summary');

	assert.equal(ops.capture.auth, 'key');
	assert.equal(ops.adminDrain.auth, 'admin');
	assert.equal(ops.health.auth, 'none');
	assert.equal(ops.health.deprecated, true);

	// Path items share parameters; the operation adds its own; cookies are not sent by a form.
	assert.deepEqual(
		ops.getSession.parameters.map((p) => [p.name, p.in, p.required === true]),
		[['sessionId', 'path', true]],
	);
	assert.equal(ops.getSession.parameters[0].description, 'The session.');
	assert.deepEqual(
		ops.getPage.parameters.map((p) => `${p.in}:${p.name}${p.required ? '*' : ''}`),
		['path:sessionId*', 'path:pageId*', 'query:full', 'header:Idempotency-Key'],
		'a path parameter is always required',
	);
	assert.equal(ops.getPage.parameters.find((p) => p.name === 'full').example, true);

	assert.deepEqual(ops.capture.produces, ['image/png', 'application/json']);
	assert.equal(ops.pageEvents.stream, true);
	assert.equal(ops.capture.stream, undefined);
});

test('a request starts from its curated example, else from what it requires', () => {
	const ops = buildPlayground(spec, reference).operations;

	assert.deepEqual(ops.createJob.body, { required: true, example: { type: 'pdf' } }, 'the curated example, untouched');

	// Required fields from both halves of an allOf, url first because the request takes a page to load, optional fields left out.
	const body = ops.capture.body;
	assert.equal(body.required, true);
	assert.deepEqual(Object.keys(body.example), ['url', 'mode', 'count', 'tags', 'extra', 'flag']);
	assert.deepEqual(body.example, { url: 'https://example.org', mode: 'fast', count: 0, tags: [], extra: {}, flag: true });

	assert.deepEqual(ops.runActions.body.example, { steps: [] });
	assert.deepEqual(ops.createSession.body.example, {}, 'nothing is required');
	assert.equal(ops.createSession.body.required, false);
	assert.equal(ops.getSession.body, undefined, 'a GET has no body');
});

test('the device and the step list are found by what the request offers', () => {
	const ops = buildPlayground(spec, reference).operations;

	assert.equal(ops.capture.body.deviceField, 'device');
	assert.deepEqual(ops.capture.body.stepsFields, ['actions']);
	assert.equal(ops.createSession.body.deviceField, 'emulation.device');
	assert.equal(ops.createSession.body.stepsFields, undefined);
	assert.deepEqual(ops.runActions.body.stepsFields, ['steps']);
	assert.equal(ops.runActions.body.deviceField, undefined);
	assert.equal(ops.createJob.body.deviceField, undefined);
});

test('ids a response hands out are matched to the paths that take them', () => {
	const ops = buildPlayground(spec, reference).operations;

	assert.deepEqual(ops.createSession.feeds, [
		{ param: 'sessionId', from: 'session.id' },
		{ param: 'pageId', from: 'page.id' },
	]);
	assert.deepEqual(ops.listSessions.feeds, [{ param: 'sessionId', from: 'sessions.0.id' }]);
	assert.deepEqual(ops.createJob.feeds, [{ param: 'jobId', from: 'id' }], 'POST /jobs hands out the id of /jobs/{jobId}');
	assert.equal(ops.capture.feeds, undefined);
	assert.equal(ops.getSession.feeds, undefined);
});

test('steps are flattened, ranked and given a starter', () => {
	const data = buildPlayground(spec, reference);

	const click = data.steps.find((s) => s.type === 'click');
	assert.equal(click.category, 'Input');
	assert.equal(click.description, 'Click an element.');
	// The fields every step has are in commonStepFields, not repeated; the required one comes with its documented example.
	assert.deepEqual(
		click.params.map((p) => p.name),
		['selector', 'frameId', 'button', 'clickCount'],
	);
	assert.deepEqual(click.params[0], { name: 'selector', type: 'string', required: true, example: 'button', primary: true });
	assert.deepEqual(click.params[2].enum, ['left', 'right']);
	assert.deepEqual(click.starter, { selector: 'button' });
	// stepPrimary also names waitForNavigation, which this click does not have.
	assert.deepEqual(click.params.filter((p) => p.primary).map((p) => p.name), ['selector']);

	const sleep = data.steps.find((s) => s.type === 'sleep');
	assert.deepEqual(sleep.params, [], 'a step without parameters');
	assert.deepEqual(sleep.starter, {});

	assert.deepEqual(data.commonStepFields.map((f) => f.name), ['name', 'optional', 'timeout']);
	assert.deepEqual(data.categories, Object.keys(stepCategories));
});

test('devices keep what the picker shows and drop the user agent', () => {
	const { devices } = buildPlayground(spec, reference);

	assert.deepEqual(devices[0], { name: 'Pixel 7', category: 'phone', width: 412, height: 915, deviceScaleFactor: 2.625, mobile: true, touch: true });
	assert.deepEqual(devices[1], { name: 'Desktop', category: 'desktop', width: 1280, height: 800, deviceScaleFactor: 1 });
});

test('a step nobody gave a category fails the build, so none goes missing from the builder', () => {
	assert.throws(() => buildPlayground(spec, { actions: [{ type: 'brandNewStep', description: 'New.' }], devices: [] }), /brandNewStep/);
});

test('the real documents produce data the panel can rely on', async () => {
	const openapi = await read('openapi.json');
	const catalogue = await read('reference.json');
	const data = buildPlayground(openapi, catalogue);

	// Every operation is there, once.
	const tried = Object.values(openapi.paths).flatMap((item) => ['get', 'post', 'put', 'patch', 'delete'].map((m) => item[m]).filter((op) => op && canTry(op)));
	const ids = tried.map((op) => op.operationId);
	assert.deepEqual(Object.keys(data.operations).sort(), [...ids].sort());
	assert.equal(data.operations.sessionWebSocket, undefined);
	assert.equal(new Set(ids).size, ids.length, 'operation ids are unique');

	// The tables name steps that exist, so a renamed step cannot leave a stale entry behind.
	const types = new Set(catalogue.actions.map((a) => a.type));
	for (const [category, list] of Object.entries(stepCategories)) {
		for (const type of list) assert.ok(types.has(type), `${category} lists ${type}, which is not a step`);
	}
	assert.equal(data.steps.length, catalogue.actions.length);
	assert.equal(new Set(Object.values(stepCategories).flat()).size, Object.values(stepCategories).flat().length, 'a step is listed once');
	for (const [type, names] of Object.entries(stepPrimary)) {
		const step = data.steps.find((s) => s.type === type);
		assert.ok(step, `stepPrimary names ${type}, which is not a step`);
		for (const name of names) assert.ok(step.params.some((p) => p.name === name), `${type} has no field ${name}`);
	}
	for (const step of data.steps) {
		for (const name of Object.keys(step.starter)) assert.ok(step.params.some((p) => p.name === name), `the starter of ${step.type} has ${name}, which is not a field`);
		for (const param of step.params) assert.ok(['string', 'integer', 'number', 'boolean', 'array', 'object', 'json'].includes(param.type), `${step.type}.${param.name}: ${param.type}`);
	}

	// Bodies are plain JSON; the device and step fields exist where they say.
	for (const [id, op] of Object.entries(data.operations)) {
		if (!op.body) continue;
		assert.deepEqual(JSON.parse(JSON.stringify(op.body.example)), op.body.example, `${id}: the example survives JSON`);
		assert.ok(op.body.example !== null && typeof op.body.example === 'object' && !Array.isArray(op.body.example), `${id}: a body is an object`);
		if (op.body.deviceField) assert.ok(op.body.deviceField === 'device' || op.body.deviceField === 'emulation.device', `${id}: ${op.body.deviceField}`);
		for (const field of op.body.stepsFields ?? []) assert.match(field, /^[a-zA-Z]+$/, `${id}: ${field}`);
	}

	// The calls the page is for.
	assert.equal(data.operations.screenshot.body.example.url, 'https://example.com');
	assert.equal(data.operations.screenshot.body.deviceField, 'device');
	assert.ok(data.operations.automate.body.stepsFields.includes('steps'));
	assert.equal(data.operations.createSession.body.deviceField, 'emulation.device');
	assert.deepEqual(data.operations.createSession.feeds, [
		{ param: 'sessionId', from: 'session.id' },
		{ param: 'pageId', from: 'page.id' },
	]);
	assert.equal(data.operations.pageEvents.stream, true);
	assert.equal(data.operations.pageScreencast.stream, true);
	assert.equal(data.operations.adminDrain.auth, 'admin');
	assert.ok(Object.values(data.operations).some((op) => op.auth === 'none'), 'some operations need no key');
	assert.ok(Object.values(data.operations).filter((op) => op.auth === 'key').length > 100);

	// Every id a response feeds is taken by a path somewhere, and the data stays small enough to fetch on demand.
	const taken = new Set(Object.keys(openapi.paths).flatMap((p) => [...p.matchAll(/\{([^}]+)\}/g)].map((m) => m[1])));
	for (const [id, op] of Object.entries(data.operations)) for (const feed of op.feeds ?? []) assert.ok(taken.has(feed.param), `${id} feeds ${feed.param}`);
	assert.ok(JSON.stringify(data).length < 400 * 1024, 'playground.json grew past 400 KB');
	assert.ok(data.devices.length > 100);
});
