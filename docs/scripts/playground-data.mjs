/**
 * The data the playground of the endpoint pages needs, made from the OpenAPI
 * document and the reference catalogue: for every operation its parameters and
 * a request body to start from, and for the two request builders the catalogue
 * of automation steps with the fields of each and the catalogue of devices.
 *
 * It is a pure function (no files are read or written here) so that the tests
 * can run it on a small document and on the real one; generate-playground.mjs
 * writes the result to public/playground.json, which the panel loads the first
 * time somebody opens it.
 */

const METHODS = ['get', 'post', 'put', 'patch', 'delete'];

/**
 * Whether a request sent by a page can do what the operation is for. The one thing it cannot is
 * switch protocols: `fetch` has no way to upgrade a connection, so the WebSocket of a session
 * (answered with 101) has no panel and no entry in the data.
 */
export const canTry = (op) => !op.responses?.['101'];

/** Where each automation step is listed in the builder. A step that is not here fails the build, so none is left out by accident. */
export const stepCategories = {
	Navigation: ['navigate', 'reload', 'back', 'forward', 'waitForNavigation', 'waitForPopup', 'setContent'],
	Input: ['click', 'dblclick', 'type', 'fill', 'press', 'hover', 'focus', 'blur', 'clear', 'check', 'uncheck', 'select', 'submit', 'scroll', 'scrollIntoView', 'scrollToBottom', 'upload', 'drag', 'tap', 'mouse', 'keyboard'],
	Waiting: ['wait', 'sleep', 'assert'],
	Capture: ['screenshot', 'pdf', 'mhtml', 'content', 'text', 'har'],
	Reading: ['evaluate', 'extract', 'query', 'find', 'info', 'metadata', 'links', 'images', 'tables', 'forms', 'structuredData', 'seo', 'headings', 'performance', 'accessibility'],
	State: ['cookies', 'setCookies', 'deleteCookies', 'clearCookies', 'storage'],
	Emulation: ['emulate', 'viewport', 'headers', 'userAgent', 'credentials', 'permissions', 'network'],
	'Page changes': ['blockUrls', 'intercept', 'clearIntercept', 'injectStyle', 'initScript', 'hide', 'remove', 'highlight', 'dialogs'],
	Advanced: ['cdp'],
};

/**
 * The fields the builder shows up front for the steps used most; the rest sit
 * under "more". A step that is not here shows what it requires and then its
 * first two fields that are not about frames or timing.
 */
export const stepPrimary = {
	navigate: ['url', 'waitUntil'],
	click: ['selector', 'waitForNavigation'],
	dblclick: ['selector', 'waitForNavigation'],
	hover: ['selector'],
	tap: ['selector'],
	scroll: ['selector', 'scrollToBottom'],
	wait: ['selector', 'state'],
	screenshot: ['fullPage', 'selector'],
	pdf: ['format', 'landscape'],
	extract: ['root', 'fields'],
	evaluate: ['expression'],
	emulate: ['device', 'viewport'],
	query: ['selector', 'limit'],
	tables: ['selector', 'limit'],
	select: ['selector', 'values'],
	content: ['selector'],
	text: ['selector'],
	upload: ['selector', 'files'],
	drag: ['fromSelector', 'toSelector'],
};

/** The fields every step has besides the parameters of its type. */
const commonStepFields = [
	{ name: 'name', type: 'string', description: 'A name for the result of this step, so that it is easy to find in the response.' },
	{ name: 'optional', type: 'boolean', description: 'Carry on when this step fails instead of stopping.' },
	{ name: 'timeout', type: 'integer', description: 'Step timeout in milliseconds.' },
];

/** What a required field is filled with when its schema gives no example, by the name the API gives such fields everywhere. */
const starters = {
	url: 'https://example.com',
	selector: '#email',
	text: 'hello',
	value: 'hello',
	key: 'Enter',
	expression: 'document.title',
	html: '<h1>Hello</h1>',
	username: 'user',
	password: 'secret',
};

const refName = (ref) => (typeof ref === 'string' ? ref.split('/').pop() : undefined);

/** The first sentence of a description, short enough for a tooltip. */
export function brief(text = '', max = 220) {
	const clean = String(text).replace(/\s+/g, ' ').trim();
	let end = clean.length;
	for (const m of clean.matchAll(/[.!?](?=\s|$)/g)) {
		// "e.g." and its like do not end a sentence.
		if (/(?:^|[\s(])(?:e\.g|i\.e|etc|vs|approx)$/i.test(clean.slice(0, m.index))) continue;
		end = m.index + 1;
		break;
	}
	const sentence = clean.slice(0, end);
	return sentence.length > max ? `${sentence.slice(0, max - 1).trimEnd()}…` : sentence;
}

export function buildPlayground(spec, reference) {
	const schemas = spec.components?.schemas ?? {};

	/** Follows $ref and allOf to the schema that has the properties. */
	const resolve = (schema, depth = 0) => {
		if (!schema || depth > 8) return undefined;
		if (schema.$ref) return resolve(schemas[refName(schema.$ref)], depth + 1);
		if (schema.allOf?.length) {
			const parts = schema.allOf.map((s) => resolve(s, depth + 1)).filter(Boolean);
			return parts.reduce(
				(merged, s) => ({
					...merged,
					...s,
					properties: { ...merged.properties, ...s.properties },
					required: [...(merged.required ?? []), ...(s.required ?? [])],
				}),
				{},
			);
		}
		return schema;
	};

	/** The kind of value a field takes, in the few words the form needs. */
	const fieldOf = (name, schema, required = false) => {
		const s = resolve(schema) ?? {};
		const field = { name, type: 'json' };
		if (s.type === 'string') field.type = 'string';
		else if (s.type === 'integer' || s.type === 'number' || s.type === 'boolean') field.type = s.type;
		else if (s.type === 'array') {
			const item = resolve(s.items) ?? {};
			field.type = 'array';
			field.items = ['string', 'integer', 'number', 'boolean'].includes(item.type) ? item.type : 'json';
			if (item.enum && field.items === 'string') field.enum = item.enum;
		} else if (s.type === 'object' || s.properties) field.type = 'object';
		if (s.enum && field.type === 'string') field.enum = s.enum;
		if (required) field.required = true;
		const description = brief(schema?.description ?? s.description);
		if (description) field.description = description;
		const example = schema?.example ?? s.example;
		if (example !== undefined) field.example = example;
		if (s.default !== undefined) field.default = s.default;
		return field;
	};

	const parametersOf = (item, op) => {
		const all = [...(item.parameters ?? []), ...(op.parameters ?? [])];
		const byName = new Map();
		for (let p of all) {
			if (p.$ref) p = spec.components?.parameters?.[refName(p.$ref)];
			if (!p || !['path', 'query', 'header'].includes(p.in)) continue;
			const field = fieldOf(p.name, p.schema, p.in === 'path' || p.required === true);
			if (p.description) field.description = brief(p.description);
			if (p.example !== undefined) field.example = p.example;
			byName.set(`${p.in}:${p.name}`, { ...field, in: p.in });
		}
		return [...byName.values()];
	};

	/** A value to start a field from: its documented example, else its default, else something of its type. */
	const placeholder = (name, schema) => {
		const s = resolve(schema) ?? {};
		const example = schema?.example ?? s.example;
		if (example !== undefined) return example;
		if (s.default !== undefined) return s.default;
		if (s.enum?.length) return s.enum[0];
		if (name in starters) return starters[name];
		switch (s.type) {
			case 'string':
				return '';
			case 'integer':
			case 'number':
				return 0;
			case 'boolean':
				return true;
			case 'array':
				return [];
			default:
				return s.properties || s.type === 'object' ? {} : null;
		}
	};

	/** The smallest body that is valid: the required fields, and the url every one-shot request starts from. url comes first. */
	const starterBody = (schema) => {
		const resolved = resolve(schema) ?? {};
		const properties = resolved.properties ?? {};
		const names = new Set(resolved.required ?? []);
		// The requests that take a page to load (url or html) start from one.
		if ('url' in properties && 'html' in properties) names.add('url');
		const body = {};
		for (const name of ['url', ...Object.keys(properties)]) {
			if (names.has(name) && name in properties && !(name in body)) body[name] = placeholder(name, properties[name]);
		}
		return body;
	};

	/** The same object with url first, which is how people read a request. */
	const urlFirst = (value) => {
		if (!value || typeof value !== 'object' || Array.isArray(value) || !('url' in value)) return value;
		const { url, ...rest } = value;
		return { url, ...rest };
	};

	const isStepList = (schema) => schema?.type === 'array' && refName(schema.items?.$ref) === 'Step';

	const bodyOf = (op) => {
		const media = op.requestBody?.content?.['application/json'];
		if (!media) return undefined;
		const properties = resolve(media.schema)?.properties ?? {};
		const body = {
			required: op.requestBody.required === true,
			example: urlFirst(media.example ?? starterBody(media.schema)),
		};
		if ('device' in properties) body.deviceField = 'device';
		else if (properties.emulation && 'device' in (resolve(properties.emulation)?.properties ?? {})) body.deviceField = 'emulation.device';
		const stepsFields = Object.entries(properties)
			.filter(([, schema]) => isStepList(schema))
			.map(([name]) => name);
		if (stepsFields.length) body.stepsFields = stepsFields;
		return body;
	};

	const authOf = (op) => {
		const security = op.security ?? spec.security ?? [];
		if (security.some((s) => Object.keys(s).length === 0)) return 'none';
		if (security.some((s) => 'adminKey' in s)) return 'admin';
		return 'key';
	};

	/** Every name a path parameter has anywhere in the API, so that an id in a response is only kept when a later call asks for it. */
	const pathParamNames = new Set(Object.keys(spec.paths ?? {}).flatMap((p) => [...p.matchAll(/\{([^}]+)\}/g)].map((m) => m[1])));

	/**
	 * The ids a response hands out that a later call takes in its path: a session
	 * created returns session.id and page.id, the sessionId and pageId of every
	 * call on that page, so the panel can offer them without copying.
	 */
	const feedsOf = (method, path, schema) => {
		const props = resolve(schema)?.properties ?? {};
		const feeds = [];
		for (const [name, prop] of Object.entries(props)) {
			const value = resolve(prop);
			if (name === 'id' && method === 'post') {
				// The id of the collection the call posts to: POST /jobs hands out the jobId of /jobs/{jobId}.
				const child = Object.keys(spec.paths ?? {})
					.filter((p) => p.startsWith(`${path}/{`) && p.split('/').length === path.split('/').length + 1)
					.map((p) => /\{([^}]+)\}$/.exec(p)?.[1])
					.find(Boolean);
				if (child) feeds.push({ param: child, from: 'id' });
			} else if (value?.properties?.id && pathParamNames.has(`${name}Id`)) {
				feeds.push({ param: `${name}Id`, from: `${name}.id` });
			} else if (value?.type === 'array' && resolve(value.items)?.properties?.id) {
				const single = name.replace(/ies$/, 'y').replace(/s$/, '');
				if (pathParamNames.has(`${single}Id`)) feeds.push({ param: `${single}Id`, from: `${name}.0.id` });
			}
		}
		return feeds;
	};

	const operations = {};
	for (const [path, item] of Object.entries(spec.paths ?? {})) {
		for (const method of METHODS) {
			const op = item[method];
			if (!op || !canTry(op)) continue;
			const entry = {
				method: method.toUpperCase(),
				path,
				summary: op.summary ?? op.operationId,
				tag: op.tags?.[0] ?? 'Other',
				auth: authOf(op),
				parameters: parametersOf(item, op),
			};
			const body = bodyOf(op);
			if (body) entry.body = body;
			const success = op.responses?.['200'] ?? op.responses?.['201'] ?? op.responses?.['202'];
			const produces = Object.keys(success?.content ?? {});
			if (produces.length) entry.produces = produces;
			const feeds = feedsOf(method, path, success?.content?.['application/json']?.schema);
			if (feeds.length) entry.feeds = feeds;
			if (op['x-surfmonkey-sse']) entry.stream = true;
			if (op.deprecated) entry.deprecated = true;
			operations[op.operationId] = entry;
		}
	}

	const categoryOf = new Map(Object.entries(stepCategories).flatMap(([category, types]) => types.map((type) => [type, category])));
	const missing = [];
	const common = new Set(commonStepFields.map((f) => f.name));
	const quiet = new Set(['frameId', 'frameSelector', 'timeout', 'name']);
	const steps = (reference.actions ?? []).map((action) => {
		const category = categoryOf.get(action.type);
		if (!category) missing.push(action.type);
		const params = resolve({ $ref: `#/components/schemas/${action.paramsSchema}` }) ?? {};
		const required = new Set(params.required ?? []);
		const fields = Object.entries(params.properties ?? {})
			.filter(([name]) => !common.has(name))
			.map(([name, schema]) => fieldOf(name, schema, required.has(name)));
		// What is shown up front: what the step needs, then what it is usually used with.
		const primary = [...new Set([...fields.filter((f) => f.required).map((f) => f.name), ...(stepPrimary[action.type] ?? [])])];
		if (!stepPrimary[action.type]) {
			for (const f of fields) {
				if (primary.length >= 2) break;
				if (!quiet.has(f.name) && !primary.includes(f.name)) primary.push(f.name);
			}
		}
		// What adding the step puts in the request: the fields it needs, or if it needs none, a value for the first it is used with.
		const starter = {};
		for (const f of fields) {
			if (f.required) starter[f.name] = placeholder(f.name, params.properties[f.name]);
		}
		if (!Object.keys(starter).length) {
			const first = fields.find((f) => f.name === primary[0]);
			const value = first && (first.example ?? starters[first.name]);
			if (value !== undefined) starter[first.name] = value;
		}
		return {
			type: action.type,
			category: category ?? 'Other',
			description: brief(action.description),
			starter,
			params: fields.map((f) => (primary.includes(f.name) ? { ...f, primary: true } : f)),
		};
	});
	if (missing.length) throw new Error(`playground: no category for the steps ${missing.join(', ')}; add them to stepCategories`);

	const devices = (reference.devices ?? []).map((d) => {
		const device = { name: d.name, category: d.category, width: d.width, height: d.height, deviceScaleFactor: d.deviceScaleFactor };
		if (d.mobile) device.mobile = true;
		if (d.hasTouch) device.touch = true;
		if (d.landscape) device.landscape = true;
		return device;
	});

	return {
		version: 1,
		categories: Object.keys(stepCategories),
		commonStepFields,
		steps,
		devices,
		operations,
	};
}
