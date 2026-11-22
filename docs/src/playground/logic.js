/**
 * What the playground does that does not touch the page: building the request
 * from what the forms hold, showing it as curl, learning the ids a response
 * hands out, turning what was typed into a field into a value, and explaining a
 * request that did not work. Plain functions, so `npm test` covers them
 * (logic.test.mjs); panel.js is the part that draws.
 */

export const DEFAULT_SERVER = 'http://localhost:9876';

/** The environment variable a copied command reads the key from, so a copied command never carries a secret. */
export const KEY_VARIABLE = 'SURFMONKEY_API_KEY';

/* ---------------------------------------------------------------------------
 * The server
 * ------------------------------------------------------------------------ */

/**
 * Reads what was typed into the server field: "localhost:9876" and
 * "https://sm.example.com/prefix/" are both fine; a query or fragment is dropped.
 * @returns {{url: string} | {error: string}}
 */
export function normalizeServer(input) {
	let text = String(input ?? '').trim();
	if (!text) return { error: 'Enter the address of a Surfmonkey server.' };
	if (!/^[a-z][a-z0-9+.-]*:\/\//i.test(text)) text = `http://${text}`;
	let url;
	try {
		url = new URL(text);
	} catch {
		return { error: `"${String(input).trim()}" is not an address.` };
	}
	if (url.protocol !== 'http:' && url.protocol !== 'https:') return { error: 'The address must start with http:// or https://.' };
	return { url: url.origin + url.pathname.replace(/\/+$/, '') };
}

/** True for localhost, a .localhost name, 127.x.x.x and ::1, which browsers treat as secure even over http. */
export function isLoopback(hostname) {
	const host = String(hostname).replace(/^\[|\]$/g, '').toLowerCase();
	return host === 'localhost' || host.endsWith('.localhost') || host === '::1' || /^127\.\d{1,3}\.\d{1,3}\.\d{1,3}$/.test(host);
}

/** A page served over https cannot call plain http on another machine: the browser blocks it as mixed content. */
export function blockedAsMixedContent(pageProtocol, server) {
	if (pageProtocol !== 'https:') return false;
	let url;
	try {
		url = new URL(server);
	} catch {
		return false;
	}
	return url.protocol === 'http:' && !isLoopback(url.hostname);
}

/* ---------------------------------------------------------------------------
 * Values by path ("emulation.device", "sessions.0.id")
 * ------------------------------------------------------------------------ */

export function getPath(value, path) {
	let current = value;
	for (const part of String(path).split('.')) {
		if (current === null || typeof current !== 'object') return undefined;
		current = current[part];
	}
	return current;
}

/** A copy of `value` with `path` set, making the objects on the way. */
export function setPath(value, path, next) {
	const [head, ...rest] = String(path).split('.');
	const copy = { ...(value && typeof value === 'object' && !Array.isArray(value) ? value : {}) };
	copy[head] = rest.length ? setPath(copy[head], rest.join('.'), next) : next;
	return copy;
}

/** A copy of `value` without `path`; an object that this leaves empty goes too. */
export function deletePath(value, path) {
	if (!value || typeof value !== 'object' || Array.isArray(value)) return value;
	const [head, ...rest] = String(path).split('.');
	if (!(head in value)) return value;
	const copy = { ...value };
	if (rest.length) {
		const inner = deletePath(copy[head], rest.join('.'));
		if (inner && typeof inner === 'object' && !Array.isArray(inner) && Object.keys(inner).length === 0) delete copy[head];
		else copy[head] = inner;
	} else delete copy[head];
	return copy;
}

/* ---------------------------------------------------------------------------
 * The request
 * ------------------------------------------------------------------------ */

export function pathNames(path) {
	return [...String(path).matchAll(/\{([^}]+)\}/g)].map((m) => m[1]);
}

/**
 * Builds the request an operation sends from what the forms hold.
 * @param op     an operation of playground.json
 * @param input  { path, query, header: {name: text}, bodyText, apiKey }
 * @param server the normalised server address
 * @returns {{method: string, url: string, headers: Record<string, string>, body?: string} | {error: string}}
 */
export function buildRequest(op, input, server) {
	const path = input.path ?? {};
	const missing = pathNames(op.path).filter((name) => !String(path[name] ?? '').trim());
	if (missing.length) return { error: `Fill in ${missing.join(' and ')} first.` };

	let url = server + op.path.replace(/\{([^}]+)\}/g, (_, name) => encodeURIComponent(String(path[name]).trim()));
	const query = new URLSearchParams();
	for (const [name, value] of Object.entries(input.query ?? {})) {
		if (value !== undefined && value !== null && String(value) !== '') query.append(name, String(value));
	}
	if ([...query].length) url += `?${query}`;

	const headers = {};
	if (input.apiKey && op.auth !== 'none') headers.Authorization = `Bearer ${input.apiKey}`;
	for (const [name, value] of Object.entries(input.header ?? {})) {
		if (String(value ?? '').trim() !== '') headers[name] = String(value).trim();
	}

	let body;
	if (op.body) {
		const text = String(input.bodyText ?? '').trim();
		if (text) {
			try {
				JSON.parse(text);
			} catch (error) {
				return { error: `The body is not valid JSON: ${error.message}` };
			}
			body = text;
			headers['Content-Type'] = 'application/json';
		} else if (op.body.required) {
			return { error: 'This request needs a body.' };
		}
	}
	return body === undefined ? { method: op.method, url, headers } : { method: op.method, url, headers, body };
}

/** What the form starts from: the ids learned so far in the paths, and the documented example of every required query parameter. */
export function initialInputs(op, remembered = {}) {
	const input = { path: {}, query: {}, header: {} };
	for (const p of op.parameters ?? []) {
		if (p.in === 'path') input.path[p.name] = remembered[p.name] ?? '';
		else if (p.in === 'query' && p.required && p.example !== undefined) input.query[p.name] = String(p.example);
	}
	return input;
}

/** The ids the response of an operation hands out that later calls take (op.feeds in playground.json), added to what is known. */
export function learn(op, json, known = {}) {
	const next = { ...known };
	for (const feed of op.feeds ?? []) {
		const value = getPath(json, feed.from);
		if (typeof value === 'string' && value) next[feed.param] = value;
	}
	return next;
}

const BINARY = /^(image|video|audio)\/|^application\/(pdf|octet-stream|zip)|^multipart\/related/i;

/** The file extension for a content type that ends up in a file. */
export function extensionFor(contentType = '') {
	const type = contentType.split(';')[0].trim().toLowerCase();
	const known = {
		'image/png': 'png',
		'image/jpeg': 'jpg',
		'image/webp': 'webp',
		'image/gif': 'gif',
		'image/svg+xml': 'svg',
		'application/pdf': 'pdf',
		'video/mp4': 'mp4',
		'video/webm': 'webm',
		'multipart/related': 'mhtml',
		'application/json': 'json',
		'text/plain': 'txt',
		'text/html': 'html',
	};
	return known[type] ?? (BINARY.test(type) ? 'bin' : 'txt');
}

/** The image format a request asks for, as the extension it is saved under: from `format` in the JSON body or in the query. */
function imageFormat(request) {
	let format;
	try {
		format = JSON.parse(request.body ?? 'null')?.format;
	} catch {
		/* not JSON */
	}
	if (typeof format !== 'string') {
		try {
			format = new URL(request.url).searchParams.get('format');
		} catch {
			/* not a URL */
		}
	}
	return { png: 'png', jpeg: 'jpg', jpg: 'jpg', webp: 'webp' }[String(format ?? '').toLowerCase()];
}

/**
 * The request as a curl command. The key is read from $SURFMONKEY_API_KEY, a
 * binary answer is written to a file, and the body keeps its line breaks.
 */
export function toCurl(request, op) {
	const quote = (text) => `'${String(text).replace(/'/g, `'\\''`)}'`;
	const parts = [request.method === 'GET' ? `curl ${quote(request.url)}` : `curl -X ${request.method} ${quote(request.url)}`];
	for (const [name, value] of Object.entries(request.headers)) {
		parts.push(name === 'Authorization' ? `-H "Authorization: Bearer $${KEY_VARIABLE}"` : `-H ${quote(`${name}: ${value}`)}`);
	}
	if (request.body !== undefined) {
		let text = request.body;
		try {
			text = JSON.stringify(JSON.parse(request.body), null, 2);
		} catch {
			/* sent as typed */
		}
		parts.push(`-d ${quote(text)}`);
	}
	const first = op?.produces?.[0];
	if (first && BINARY.test(first)) {
		// An image is saved under the extension of the format that was asked for.
		const format = imageFormat(request);
		parts.push(`-o response.${first.startsWith('image/') && format ? format : extensionFor(first)}`);
	}
	return parts.join(' \\\n  ');
}

/* ---------------------------------------------------------------------------
 * Fields: what is typed into a form and what goes into the JSON
 * ------------------------------------------------------------------------ */

const parseJson = (text, accepts, what) => {
	if (text === '') return { remove: true };
	let value;
	try {
		value = JSON.parse(text);
	} catch {
		return { error: 'Not valid JSON.' };
	}
	return accepts(value) ? { value } : { error: `Expected ${what}.` };
};

/**
 * Turns the text of a form control into the value of a field of that type.
 * @returns {{value: unknown} | {remove: true} | {error: string}} remove: the field is empty, leave it out
 */
export function coerceField(field, text) {
	const raw = String(text ?? '');
	const trimmed = raw.trim();
	switch (field.type) {
		case 'boolean':
			if (trimmed === '') return { remove: true };
			if (trimmed === 'true' || trimmed === 'false') return { value: trimmed === 'true' };
			return { error: 'Choose true or false.' };
		case 'integer':
		case 'number': {
			if (trimmed === '') return { remove: true };
			const number = Number(trimmed);
			if (!Number.isFinite(number)) return { error: 'Enter a number.' };
			if (field.type === 'integer' && !Number.isInteger(number)) return { error: 'Enter a whole number.' };
			return { value: number };
		}
		case 'array': {
			if (field.items === 'string') {
				const items = raw
					.split(/\r?\n/)
					.map((line) => line.trim())
					.filter(Boolean);
				return items.length ? { value: items } : { remove: true };
			}
			return parseJson(trimmed, Array.isArray, 'a JSON array');
		}
		case 'object':
			return parseJson(trimmed, (v) => v !== null && typeof v === 'object' && !Array.isArray(v), 'a JSON object');
		case 'json':
			return parseJson(trimmed, () => true, 'JSON');
		default:
			return raw === '' ? { remove: true } : { value: raw };
	}
}

/** The text a form control shows for the value of a field. */
export function formatField(field, value) {
	if (value === undefined || value === null) return '';
	if (Array.isArray(value) && field.type === 'array' && field.items === 'string') return value.join('\n');
	// A field that holds any JSON shows even a string as JSON, so that it reads back as the same value.
	if (typeof value === 'string' && field.type !== 'json') return value;
	if (typeof value === 'object' || field.type === 'json') {
		const compact = JSON.stringify(value);
		return compact.length <= 72 ? compact : JSON.stringify(value, null, 2);
	}
	return String(value);
}

/** Fields that hold code or markup get a text area instead of a line. */
export const MULTILINE_FIELDS = new Set(['expression', 'function', 'source', 'css', 'html', 'headerTemplate', 'footerTemplate', 'script', 'body']);

/* ---------------------------------------------------------------------------
 * Steps and devices
 * ------------------------------------------------------------------------ */

/** A step as it is first added to a request: its type and what it needs. */
export function newStep(def) {
	return { type: def.type, ...structuredClone(def.starter ?? {}) };
}

/** Steps by category, in the order of data.categories, for the "add a step" menu. */
export function groupSteps(data) {
	const groups = new Map(data.categories.map((name) => [name, []]));
	for (const step of data.steps) {
		if (!groups.has(step.category)) groups.set(step.category, []);
		groups.get(step.category).push(step);
	}
	return [...groups].filter(([, steps]) => steps.length).map(([category, steps]) => ({ category, steps: steps.sort((a, b) => a.type.localeCompare(b.type)) }));
}

/** "390 × 844 @3x · mobile · touch" */
export function deviceSummary(device) {
	const scale = Number(device.deviceScaleFactor);
	const parts = [`${device.width} × ${device.height}${scale && scale !== 1 ? ` @${Number.isInteger(scale) ? scale : scale.toFixed(2).replace(/0+$/, '')}x` : ''}`];
	if (device.mobile) parts.push('mobile');
	if (device.touch) parts.push('touch');
	if (device.landscape) parts.push('landscape');
	return parts.join(' · ');
}

export function findDevice(devices, name) {
	const wanted = String(name ?? '').trim().toLowerCase();
	return wanted ? devices.find((d) => d.name.toLowerCase() === wanted) : undefined;
}

/* ---------------------------------------------------------------------------
 * Responses
 * ------------------------------------------------------------------------ */

/** How to show a response, by its content type. */
export function responseKind(contentType = '') {
	const type = contentType.split(';')[0].trim().toLowerCase();
	if (!type) return 'empty';
	if (type === 'text/event-stream') return 'stream';
	if (type === 'application/json' || type.endsWith('+json')) return 'json';
	if (type.startsWith('image/')) return 'image';
	if (type.startsWith('video/')) return 'video';
	if (type === 'application/pdf') return 'pdf';
	if (type.startsWith('text/') || type === 'application/yaml' || type === 'application/xml' || type.endsWith('+xml')) return 'text';
	return 'binary';
}

/**
 * JSON for reading: indented, with the long strings (base64 files) cut short
 * and the whole capped, so a page of screenshots does not freeze the tab.
 */
export function prettyJson(text, { maxString = 240, maxLength = 120_000 } = {}) {
	let value;
	try {
		value = JSON.parse(text);
	} catch {
		return cap(text, maxLength);
	}
	const shorten = (v) => {
		if (typeof v === 'string') return v.length > maxString ? `${v.slice(0, 60)}… (${v.length.toLocaleString('en-US')} characters)` : v;
		if (Array.isArray(v)) return v.map(shorten);
		if (v && typeof v === 'object') return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, shorten(x)]));
		return v;
	};
	return cap(JSON.stringify(shorten(value), null, 2), maxLength);
}

function cap(text, max) {
	return text.length > max ? `${text.slice(0, max)}\n… ${(text.length - max).toLocaleString('en-US')} more characters` : text;
}

/** A capture asked for as JSON carries the file in `data`; this finds it so it can be shown. */
export function envelopeFile(json) {
	if (json && typeof json === 'object' && typeof json.data === 'string' && typeof json.contentType === 'string' && json.data.length > 0) {
		return { contentType: json.contentType, base64: json.data };
	}
	return null;
}

/** The one line that says what a Problem response is about. */
export function problemSummary(json) {
	if (!json || typeof json !== 'object') return '';
	const code = typeof json.code === 'string' ? json.code : '';
	const text = [json.title, json.detail].filter((s) => typeof s === 'string' && s).join(': ');
	return [text, code && `(${code})`].filter(Boolean).join(' ');
}

/** Each line of an event stream cut to `max` characters, so a frame of base64 does not fill the panel. */
export function truncateLines(text, max = 240) {
	return text
		.split('\n')
		.map((line) => (line.length > max ? `${line.slice(0, max)}… (${line.length.toLocaleString('en-US')} characters)` : line))
		.join('\n');
}

export function humanSize(bytes) {
	if (!Number.isFinite(bytes) || bytes < 0) return '';
	if (bytes < 1024) return `${bytes} B`;
	if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(bytes < 10 * 1024 ? 1 : 0)} KB`;
	return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
}

/* ---------------------------------------------------------------------------
 * When the request does not work
 * ------------------------------------------------------------------------ */

/** The command that lets a page call a server. */
export function corsCommand(origin) {
	return `surfmonkey serve --server.cors.enabled true --server.cors.allowed-origins ${origin}`;
}

/**
 * Explains a request the browser refused or could not make. The browser tells a
 * page nothing but "failed to fetch", so the cause is worked out from where the
 * page and the server are and from whether the server answers at all
 * (`reachable`, from a request that does not need CORS; undefined when unknown).
 * @returns {{title: string, lines: string[], command?: string, after?: string[]}} `command` goes after `lines` and `after` follows it
 */
export function explainFailure({ server, page, reachable }) {
	if (blockedAsMixedContent(page.protocol, server)) {
		return {
			title: 'The browser blocks this request',
			lines: [
				`This page is served over https and ${server} is plain http on another machine, which browsers refuse as mixed content.`,
				'Put the server behind https (a reverse proxy or server.tls), or run the documentation from a plain http address.',
			],
		};
	}
	if (reachable === true) {
		return {
			title: 'The server answered, but the browser kept the answer from this page',
			lines: [`CORS is not enabled on ${server} for ${page.origin}. Start the server so that it allows this address:`],
			command: corsCommand(page.origin),
			after: ['Then send the request again. The default allowed headers and methods are enough for every operation here.'],
		};
	}
	const lines = [`Nothing answered at ${server}.`];
	if (isLoopback(new URL(server).hostname)) {
		lines.push('Start a server with `surfmonkey serve` (it listens on localhost:9876), and check the address and port above.');
		if (page.protocol === 'https:') lines.push('If your browser asked whether this site may connect to devices on your network, it has to be allowed.');
	} else {
		lines.push('Check the address, that the server is running and reachable from this computer, and that a firewall or a content blocker is not in the way.');
	}
	return { title: 'The request did not reach the server', lines };
}
