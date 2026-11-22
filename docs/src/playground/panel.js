/**
 * The playground panel of an endpoint page: the server and key, a form for the
 * parameters, the JSON body with a device picker and a step builder, a button
 * that sends the request from the browser, and a viewer for what comes back.
 *
 * Everything the response or the form contains is put on the page as text
 * (never as markup). The key is kept for the tab only (sessionStorage), the
 * server address in localStorage. The decisions that do not need a page are in
 * logic.js, where they are tested.
 */
import {
	DEFAULT_SERVER,
	MULTILINE_FIELDS,
	blockedAsMixedContent,
	coerceField,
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
	learn,
	newStep,
	normalizeServer,
	prettyJson,
	problemSummary,
	responseKind,
	setPath,
	toCurl,
	truncateLines,
	buildRequest,
} from './logic.js';

/* ---------------------------------------------------------------------------
 * Small helpers
 * ------------------------------------------------------------------------ */

/** Creates an element. Text goes in as text; `on*` props are listeners. */
export function h(tag, props = {}, ...children) {
	const el = document.createElement(tag);
	for (const [name, value] of Object.entries(props)) {
		if (value === undefined || value === null || value === false) continue;
		if (name === 'class') el.className = value;
		else if (name === 'text') el.textContent = value;
		else if (name.startsWith('on') && typeof value === 'function') el.addEventListener(name.slice(2).toLowerCase(), value);
		else if (value === true) el.setAttribute(name, '');
		else el.setAttribute(name, String(value));
	}
	for (const child of children.flat()) {
		if (child === null || child === undefined || child === false) continue;
		el.append(child.nodeType ? child : document.createTextNode(String(child)));
	}
	return el;
}

let counter = 0;
const uid = (prefix) => `${prefix}-${++counter}`;

function storage(kind) {
	try {
		const area = window[kind];
		area.setItem('surfmonkey.playground.probe', '1');
		area.removeItem('surfmonkey.playground.probe');
		return area;
	} catch {
		return null; // blocked by the browser; the values then last as long as the page
	}
}

const debounce = (fn, ms) => {
	let timer;
	return (...args) => {
		clearTimeout(timer);
		timer = setTimeout(() => fn(...args), ms);
	};
};

/* ---------------------------------------------------------------------------
 * Settings shared by every panel on the page
 * ------------------------------------------------------------------------ */

const KEY = { server: 'surfmonkey.playground.server', apiKey: 'surfmonkey.playground.key', ids: 'surfmonkey.playground.ids' };

/** A hosted server the documentation was built to offer, if there is one (PUBLIC_DEMO_SERVER_URL at build time). */
export const DEMO_SERVER = (import.meta.env?.PUBLIC_DEMO_SERVER_URL ?? '').trim();

function createStore() {
	const local = storage('localStorage');
	const session = storage('sessionStorage');
	const read = (area, key, fallback) => {
		try {
			return area?.getItem(key) ?? fallback;
		} catch {
			return fallback;
		}
	};
	let ids = {};
	try {
		ids = JSON.parse(read(session, KEY.ids, '{}')) ?? {};
	} catch {
		/* start empty */
	}
	const state = { server: read(local, KEY.server, DEMO_SERVER || DEFAULT_SERVER), apiKey: read(session, KEY.apiKey, ''), ids };
	const listeners = new Set();
	return {
		get: () => state,
		set(patch) {
			Object.assign(state, patch);
			try {
				if ('server' in patch) local?.setItem(KEY.server, state.server);
				if ('apiKey' in patch) (state.apiKey ? session?.setItem(KEY.apiKey, state.apiKey) : session?.removeItem(KEY.apiKey));
				if ('ids' in patch) session?.setItem(KEY.ids, JSON.stringify(state.ids));
			} catch {
				/* storage is full or blocked: the values still hold for this page */
			}
			for (const listener of listeners) listener(patch);
		},
		subscribe(listener) {
			listeners.add(listener);
			return () => listeners.delete(listener);
		},
	};
}

export const store = createStore();

/* ---------------------------------------------------------------------------
 * The data of the playground (public/playground.json), fetched once on first use
 * ------------------------------------------------------------------------ */

let dataPromise;
export function loadData(url) {
	dataPromise ??= fetch(url).then((response) => {
		if (!response.ok) throw new Error(`playground.json: HTTP ${response.status}`);
		return response.json();
	});
	dataPromise.catch(() => {
		dataPromise = undefined; // try again next time
	});
	return dataPromise;
}

/* ---------------------------------------------------------------------------
 * Form controls for one field (a parameter, a step's field)
 * ------------------------------------------------------------------------ */

/**
 * @param field     { name, type, enum, items, description, example, required }
 * @param value     the current value (any JSON), or undefined
 * @param onChange  called with a coerceField result when the text is valid
 */
function fieldControl(field, value, onChange) {
	const id = uid('sm-pg-f');
	const text = formatField(field, value);
	const hint = field.example !== undefined ? `e.g. ${typeof field.example === 'string' ? field.example : JSON.stringify(field.example)}` : '';
	let control;
	if (field.enum && field.type === 'string') {
		control = h('select', { id }, h('option', { value: '', text: field.default !== undefined ? `(default: ${field.default})` : '(default)' }), field.enum.map((v) => h('option', { value: v, text: v })));
		control.value = text;
	} else if (field.type === 'boolean') {
		control = h('select', { id }, h('option', { value: '', text: field.default !== undefined ? `(default: ${field.default})` : '(default)' }), h('option', { value: 'true', text: 'true' }), h('option', { value: 'false', text: 'false' }));
		control.value = text;
	} else if (field.type === 'integer' || field.type === 'number') {
		control = h('input', { id, type: 'number', step: field.type === 'integer' ? '1' : 'any', placeholder: hint || (field.default !== undefined ? `default ${field.default}` : '') });
		control.value = text;
	} else if (field.type === 'string' && !MULTILINE_FIELDS.has(field.name)) {
		control = h('input', { id, type: 'text', autocomplete: 'off', spellcheck: 'false', placeholder: hint });
		control.value = text;
	} else {
		const lines = field.type === 'array' && field.items === 'string' ? 'one per line' : '';
		control = h('textarea', { id, rows: MULTILINE_FIELDS.has(field.name) ? 3 : 2, spellcheck: 'false', class: field.type === 'string' ? '' : 'sm-pg-code', placeholder: lines || hint || (field.type === 'object' ? '{ }' : '') });
		control.value = text;
	}
	const message = h('small', { class: 'sm-pg-field-error', role: 'alert' });
	const apply = () => {
		const result = coerceField(field, control.value);
		if ('error' in result) {
			control.classList.add('is-invalid');
			control.setAttribute('aria-invalid', 'true');
			message.textContent = result.error;
			return;
		}
		control.classList.remove('is-invalid');
		control.removeAttribute('aria-invalid');
		message.textContent = '';
		onChange(result);
	};
	control.addEventListener(control.tagName === 'SELECT' ? 'change' : 'input', apply);
	const label = h(
		'label',
		{ class: `sm-pg-field${control.tagName === 'TEXTAREA' ? ' sm-pg-field-wide' : ''}`, for: id, title: field.description || undefined },
		h('span', { class: 'sm-pg-label' }, h('code', { text: field.name }), field.required ? h('span', { class: 'sm-pg-req', title: 'required', text: '*' }) : null, field.in ? h('span', { class: 'sm-pg-in', text: field.in }) : null),
		control,
		message,
	);
	return { el: label, control };
}

/* ---------------------------------------------------------------------------
 * The panel
 * ------------------------------------------------------------------------ */

export function createPanel(host, op, data) {
	const state = {
		inputs: initialInputs(op, store.get().ids),
		bodyText: op.body ? JSON.stringify(op.body.example, null, 2) : '',
		autoFilled: new Set(), // path parameters filled from the ids learned, not typed
		urls: [], // object URLs to release
		controller: null,
	};
	for (const p of op.parameters ?? []) if (p.in === 'path' && state.inputs.path[p.name]) state.autoFilled.add(p.name);

	const root = h('div', { class: 'sm-pg' });
	host.append(root);

	/* ----- the settings: server and key ----- */
	const serverId = uid('sm-pg-server');
	const serverList = h('datalist', { id: `${serverId}-list` }, [...new Set([DEMO_SERVER, DEFAULT_SERVER, 'http://127.0.0.1:9876'].filter(Boolean))].map((v) => h('option', { value: v })));
	const serverInput = h('input', { id: serverId, type: 'text', list: `${serverId}-list`, autocomplete: 'off', spellcheck: 'false', 'aria-describedby': `${serverId}-status` });
	const keyId = uid('sm-pg-key');
	const keyInput = h('input', { id: keyId, type: 'password', autocomplete: 'off', spellcheck: 'false', placeholder: op.auth === 'none' ? 'not needed' : 'sm_…' });
	const keyToggle = h('button', { type: 'button', class: 'sm-pg-btn sm-pg-btn-quiet', 'aria-pressed': 'false', text: 'Show', onClick: () => {
		const show = keyInput.type === 'password';
		keyInput.type = show ? 'text' : 'password';
		keyToggle.textContent = show ? 'Hide' : 'Show';
		keyToggle.setAttribute('aria-pressed', String(show));
	} });
	const status = h('p', { id: `${serverId}-status`, class: 'sm-pg-status', role: 'status' });
	const testButton = h('button', { type: 'button', class: 'sm-pg-btn sm-pg-btn-quiet', text: 'Test connection', onClick: () => testConnection() });

	const syncSettings = () => {
		const current = store.get();
		if (document.activeElement !== serverInput) serverInput.value = current.server;
		if (document.activeElement !== keyInput) keyInput.value = current.apiKey;
	};
	serverInput.addEventListener('input', () => {
		store.set({ server: serverInput.value });
		status.textContent = '';
		status.className = 'sm-pg-status';
	});
	keyInput.addEventListener('input', () => store.set({ apiKey: keyInput.value }));
	syncSettings();

	const authNote =
		op.auth === 'none'
			? 'This operation needs no key, so none is sent.'
			: op.auth === 'admin'
				? 'This operation needs an admin key (security.adminKeys), and it changes the server it is sent to.'
				: 'Sent as a Bearer token. It stays in this tab; nothing is stored on a server.';
	const settings = h(
		'div',
		{ class: 'sm-pg-section sm-pg-settings' },
		h('div', { class: 'sm-pg-grid' }, h('label', { class: 'sm-pg-field', for: serverId }, h('span', { class: 'sm-pg-label', text: 'Server' }), serverInput, serverList), h('label', { class: 'sm-pg-field', for: keyId }, h('span', { class: 'sm-pg-label', text: 'API key' }), h('span', { class: 'sm-pg-inline' }, keyInput, keyToggle))),
		h('div', { class: 'sm-pg-row' }, testButton, status),
		h('p', { class: 'sm-pg-note', text: authNote }),
	);

	/* ----- parameters ----- */
	const params = op.parameters ?? [];
	const pathInputs = new Map();
	const paramControls = [];
	const paramsSection = params.length
		? h(
				'div',
				{ class: 'sm-pg-section' },
				h('div', { class: 'sm-pg-heading', role: 'heading', 'aria-level': '4', text: 'Parameters' }),
				h(
					'div',
					{ class: 'sm-pg-grid' },
					params.map((p) => {
						const { el, control } = fieldControl({ ...p, example: p.in === 'path' ? undefined : p.example }, state.inputs[p.in]?.[p.name], (result) => {
							state.inputs[p.in][p.name] = 'value' in result ? String(result.value) : '';
							if (p.in === 'path') state.autoFilled.delete(p.name);
						});
						paramControls.push([p, control]);
						if (p.in === 'path') {
							pathInputs.set(p.name, control);
							control.placeholder = store.get().ids[p.name] ? '' : p.description ?? 'from an earlier response';
						}
						return el;
					}),
				),
			)
		: null;

	/* ----- the body ----- */
	let bodyArea;
	let bodyError;
	let builders;
	const readBody = () => {
		try {
			const value = JSON.parse(state.bodyText);
			return value && typeof value === 'object' && !Array.isArray(value) ? value : null;
		} catch {
			return null;
		}
	};
	const writeBody = (value) => {
		state.bodyText = JSON.stringify(value, null, 2);
		bodyArea.value = state.bodyText;
		bodyError.textContent = '';
		bodyArea.classList.remove('is-invalid');
	};
	/** Changes the body from a builder: edits a copy and writes it back. */
	const edit = (change, { rebuild = false } = {}) => {
		const current = readBody();
		if (!current) return;
		writeBody(change(structuredClone(current)));
		if (rebuild) renderBuilders();
	};

	const devices = data.devices;
	const renderDevice = () => {
		const field = op.body.deviceField;
		const listId = uid('sm-pg-devices');
		const input = h('input', { type: 'text', list: listId, autocomplete: 'off', spellcheck: 'false', placeholder: 'none, the default desktop browser' });
		const summary = h('small', { class: 'sm-pg-muted' });
		const show = () => {
			const name = String(input.value).trim();
			const device = findDevice(devices, name);
			summary.textContent = !name ? '' : device ? `${device.category} · ${deviceSummary(device)}` : 'Not in the catalogue; the server will say whether it knows it.';
		};
		input.value = getPath(readBody(), field) ?? '';
		show();
		input.addEventListener('input', () => {
			const name = input.value.trim();
			show();
			edit((body) => (name ? setPath(body, field, name) : deletePath(body, field)));
		});
		return h(
			'div',
			{ class: 'sm-pg-builder' },
			h('div', { class: 'sm-pg-builder-head' }, h('strong', { text: 'Device' }), h('code', { class: 'sm-pg-muted', text: field }), h('span', { class: 'sm-pg-muted', text: `${devices.length} to choose from` })),
			h('datalist', { id: listId }, devices.map((d) => h('option', { value: d.name, label: d.category }))),
			input,
			summary,
		);
	};

	const groups = groupSteps(data);
	const stepDefs = new Map(data.steps.map((s) => [s.type, s]));
	const renderSteps = (field) => {
		const steps = getPath(readBody(), field);
		const list = h('ol', { class: 'sm-pg-step-list' });
		const items = Array.isArray(steps) ? steps : [];
		items.forEach((step, index) => list.append(renderStep(field, step, index, items.length)));
		const select = h('select', { 'aria-label': `Step to add to ${field}` }, groups.map((g) => h('optgroup', { label: g.category }, g.steps.map((s) => h('option', { value: s.type, text: s.type, title: s.description })))));
		if (stepDefs.has('click')) select.value = 'click';
		const hint = h('small', { class: 'sm-pg-muted' });
		const showHint = () => {
			hint.textContent = stepDefs.get(select.value)?.description ?? '';
		};
		select.addEventListener('change', showHint);
		showHint();
		return h(
			'div',
			{ class: 'sm-pg-builder' },
			h('div', { class: 'sm-pg-builder-head' }, h('strong', { text: 'Steps' }), h('code', { class: 'sm-pg-muted', text: field }), h('span', { class: 'sm-pg-muted', text: items.length === 1 ? '1 step' : `${items.length} steps` })),
			items.length ? list : h('p', { class: 'sm-pg-muted', text: 'No steps yet.' }),
			h(
				'div',
				{ class: 'sm-pg-row' },
				select,
				h('button', { type: 'button', class: 'sm-pg-btn', text: 'Add step', onClick: () => edit((body) => ({ ...body, [field]: [...(Array.isArray(body[field]) ? body[field] : []), newStep(stepDefs.get(select.value))] }), { rebuild: true }) }),
				items.length ? h('button', { type: 'button', class: 'sm-pg-btn sm-pg-btn-quiet', text: 'Remove all', onClick: () => edit((body) => deletePath(body, field), { rebuild: true }) }) : null,
			),
			hint,
		);
	};

	const renderStep = (field, step, index, count) => {
		const type = step && typeof step === 'object' ? step.type : undefined;
		const def = stepDefs.get(type);
		const move = (to) => edit((body) => {
			const list = body[field];
			[list[index], list[to]] = [list[to], list[index]];
			return body;
		}, { rebuild: true });
		const tools = h(
			'span',
			{ class: 'sm-pg-step-tools' },
			h('button', { type: 'button', class: 'sm-pg-icon', 'aria-label': `Move step ${index + 1} up`, title: 'Move up', disabled: index === 0, text: '↑', onClick: () => move(index - 1) }),
			h('button', { type: 'button', class: 'sm-pg-icon', 'aria-label': `Move step ${index + 1} down`, title: 'Move down', disabled: index === count - 1, text: '↓', onClick: () => move(index + 1) }),
			h('button', { type: 'button', class: 'sm-pg-icon', 'aria-label': `Remove step ${index + 1}`, title: 'Remove', text: '×', onClick: () => edit((body) => {
				body[field].splice(index, 1);
				return body[field].length ? body : deletePath(body, field);
			}, { rebuild: true }) }),
		);
		const head = h('div', { class: 'sm-pg-step-head' }, h('span', { class: 'sm-pg-step-n', text: index + 1 }), h('code', { class: 'sm-pg-step-type', text: type ?? '?' }), h('span', { class: 'sm-pg-muted sm-pg-step-desc', text: def?.description ?? '' }), tools);
		if (!def) {
			return h('li', { class: 'sm-pg-step' }, head, h('p', { class: 'sm-pg-muted', text: type ? `“${type}” is not a step this version knows. Edit it in the JSON below.` : 'This entry has no type. Edit it in the JSON below.' }));
		}
		const control = (f) =>
			fieldControl(f, step[f.name], (result) => edit((body) => {
				const target = body[field][index];
				if ('value' in result) target[f.name] = result.value;
				else delete target[f.name];
				return body;
			})).el;
		const primary = def.params.filter((p) => p.primary);
		const more = [...def.params.filter((p) => !p.primary), ...data.commonStepFields];
		return h(
			'li',
			{ class: 'sm-pg-step' },
			head,
			primary.length ? h('div', { class: 'sm-pg-grid' }, primary.map(control)) : null,
			more.length ? h('details', { class: 'sm-pg-more' }, h('summary', { text: `More options (${more.length})` }), h('div', { class: 'sm-pg-grid' }, more.map(control))) : null,
		);
	};

	const renderBuilders = () => {
		if (!builders) return;
		const valid = readBody() !== null;
		builders.replaceChildren();
		builders.classList.toggle('is-disabled', !valid);
		if (!valid) {
			builders.append(h('p', { class: 'sm-pg-muted', text: 'Fix the JSON below to use the builders again.' }));
			return;
		}
		if (op.body.deviceField) builders.append(renderDevice());
		for (const field of op.body.stepsFields ?? []) builders.append(renderSteps(field));
	};

	let bodySection = null;
	if (op.body) {
		bodyArea = h('textarea', { class: 'sm-pg-json', rows: Math.min(18, Math.max(6, state.bodyText.split('\n').length + 1)), spellcheck: 'false', autocomplete: 'off', 'aria-label': 'Request body (JSON)' });
		bodyArea.value = state.bodyText;
		bodyError = h('p', { class: 'sm-pg-error', role: 'alert' });
		const rebuildSoon = debounce(renderBuilders, 200);
		bodyArea.addEventListener('input', () => {
			state.bodyText = bodyArea.value;
			try {
				JSON.parse(state.bodyText);
				bodyError.textContent = '';
				bodyArea.classList.remove('is-invalid');
			} catch (error) {
				bodyError.textContent = `Not valid JSON yet: ${error.message}`;
				bodyArea.classList.add('is-invalid');
			}
			rebuildSoon();
		});
		bodyArea.addEventListener('keydown', (event) => {
			if (event.key === 'Enter' && (event.metaKey || event.ctrlKey)) {
				event.preventDefault();
				send();
			}
		});
		const hasBuilders = op.body.deviceField || op.body.stepsFields?.length;
		builders = hasBuilders ? h('div', { class: 'sm-pg-builders' }) : null;
		bodySection = h('div', { class: 'sm-pg-section' }, h('div', { class: 'sm-pg-heading', role: 'heading', 'aria-level': '4' }, `Request body${op.body.required ? '' : ' (optional)'}`, h('span', { class: 'sm-pg-muted', text: ' application/json' })), builders, bodyArea, bodyError);
		renderBuilders();
	}

	/* ----- the buttons and the response ----- */
	const sendButton = h('button', { type: 'button', class: `sm-pg-btn sm-pg-btn-primary${op.auth === 'admin' || op.method === 'DELETE' ? ' is-danger' : ''}`, onClick: () => send() }, op.auth === 'admin' || op.method === 'DELETE' ? 'Send request (changes the server)' : 'Send request');
	const stopButton = h('button', { type: 'button', class: 'sm-pg-btn', text: 'Stop', hidden: true, onClick: () => state.controller?.abort() });
	const curlButton = h('button', { type: 'button', class: 'sm-pg-btn', text: 'Copy as curl', onClick: () => copyCurl() });
	const resetButton = h('button', { type: 'button', class: 'sm-pg-btn sm-pg-btn-quiet', text: 'Reset', onClick: () => reset() });
	const actions = h('div', { class: 'sm-pg-actions' }, sendButton, stopButton, curlButton, resetButton);
	const curlOut = h('pre', { class: 'sm-pg-curl', hidden: true });
	const output = h('div', { class: 'sm-pg-output', 'aria-live': 'polite' });

	root.append(...[settings, paramsSection, bodySection, actions, curlOut, output].filter(Boolean));

	/* ----- behaviour ----- */
	const inputsNow = () => ({ ...state.inputs, bodyText: state.bodyText, apiKey: store.get().apiKey });

	const release = () => {
		for (const url of state.urls.splice(0)) URL.revokeObjectURL(url);
	};

	const show = (...nodes) => output.replaceChildren(...nodes.filter(Boolean));

	const failureCard = (explanation) =>
		h('div', { class: 'sm-pg-callout is-error' }, h('strong', { text: explanation.title }), explanation.lines.map((line) => h('p', { text: line })), explanation.command ? h('pre', { class: 'sm-pg-command' }, h('code', { text: explanation.command })) : null, (explanation.after ?? []).map((line) => h('p', { text: line })));

	const target = () => {
		const server = normalizeServer(store.get().server);
		return 'error' in server ? server : { url: server.url };
	};

	/** The request is sent when the browser lets it through; this finds out which of the two causes it was. */
	const probe = async (server) => {
		try {
			await fetch(`${server}/health`, { mode: 'no-cors', credentials: 'omit', signal: AbortSignal.timeout(5000) });
			return true;
		} catch {
			return false;
		}
	};
	const diagnose = async (server) => explainFailure({ server, page: { origin: location.origin, protocol: location.protocol }, reachable: blockedAsMixedContent(location.protocol, server) ? undefined : await probe(server) });

	async function testConnection() {
		const server = target();
		if ('error' in server) {
			status.textContent = server.error;
			status.className = 'sm-pg-status is-error';
			return;
		}
		status.textContent = 'Checking…';
		status.className = 'sm-pg-status';
		testButton.disabled = true;
		try {
			if (blockedAsMixedContent(location.protocol, server.url)) throw new TypeError('mixed content');
			const response = await fetch(`${server.url}/health`, { credentials: 'omit', signal: AbortSignal.timeout(8000) });
			status.textContent = response.ok ? `Connected to ${server.url}.` : `${server.url} answered ${response.status}.`;
			status.className = response.ok ? 'sm-pg-status is-ok' : 'sm-pg-status is-error';
		} catch {
			const explanation = await diagnose(server.url);
			status.textContent = explanation.title;
			status.className = 'sm-pg-status is-error';
			show(failureCard(explanation));
		} finally {
			testButton.disabled = false;
		}
	}

	async function copyCurl() {
		const server = target();
		if ('error' in server) return show(h('div', { class: 'sm-pg-callout is-error' }, server.error));
		const request = buildRequest(op, inputsNow(), server.url);
		if ('error' in request) return show(h('div', { class: 'sm-pg-callout is-error' }, request.error));
		const command = toCurl(request, op);
		curlOut.textContent = command;
		curlOut.hidden = false;
		try {
			await navigator.clipboard.writeText(command);
			curlButton.textContent = 'Copied';
		} catch {
			curlButton.textContent = 'Copy it from below';
		}
		setTimeout(() => {
			curlButton.textContent = 'Copy as curl';
		}, 2000);
	}

	function reset() {
		state.inputs = initialInputs(op, store.get().ids);
		state.autoFilled = new Set(Object.keys(state.inputs.path).filter((name) => state.inputs.path[name]));
		for (const [param, control] of paramControls) control.value = state.inputs[param.in]?.[param.name] ?? '';
		if (op.body) {
			writeBody(op.body.example);
			renderBuilders();
		}
		curlOut.hidden = true;
		release();
		show();
	}

	async function send() {
		const server = target();
		if ('error' in server) return show(h('div', { class: 'sm-pg-callout is-error' }, server.error));
		const request = buildRequest(op, inputsNow(), server.url);
		if ('error' in request) return show(h('div', { class: 'sm-pg-callout is-error' }, request.error));
		if (blockedAsMixedContent(location.protocol, server.url)) return show(failureCard(await diagnose(server.url)));

		state.controller?.abort();
		release();
		const controller = new AbortController();
		state.controller = controller;
		sendButton.disabled = true;
		stopButton.hidden = false;
		show(h('p', { class: 'sm-pg-muted', text: `Sending ${request.method} ${request.url} …` }));
		const started = performance.now();
		try {
			let response;
			try {
				response = await fetch(request.url, { method: request.method, headers: request.headers, body: request.body, signal: controller.signal, credentials: 'omit' });
			} catch (error) {
				if (controller.signal.aborted) return output.append(h('p', { class: 'sm-pg-muted', text: 'Stopped.' }));
				return show(failureCard(await diagnose(server.url)), h('p', { class: 'sm-pg-muted', text: `The browser reported: ${error?.message ?? error}` }));
			}
			const contentType = response.headers.get('content-type') ?? '';
			const kind = responseKind(contentType);
			if (kind === 'stream' && response.body) return await showStream(response, controller, started);
			try {
				const blob = await response.blob();
				await showResponse(response, blob, contentType, kind, performance.now() - started);
			} catch {
				show(summaryLine(response, performance.now() - started, contentType), h('p', { class: controller.signal.aborted ? 'sm-pg-muted' : 'sm-pg-callout is-error', text: controller.signal.aborted ? 'Stopped.' : 'The connection ended before the whole response arrived.' }));
			}
		} finally {
			sendButton.disabled = false;
			stopButton.hidden = true;
			if (state.controller === controller) state.controller = null;
		}
	}

	const summaryLine = (response, ms, contentType, size) =>
		h(
			'p',
			{ class: 'sm-pg-summary' },
			h('span', { class: `sm-pg-code-badge ${response.ok ? 'is-ok' : 'is-error'}`, text: `${response.status} ${response.statusText}`.trim() }),
			h('span', { text: `${Math.round(ms)} ms` }),
			contentType ? h('code', { text: contentType.split(';')[0] }) : null,
			size !== undefined ? h('span', { text: humanSize(size) }) : null,
			response.headers.get('x-request-id') ? h('span', { class: 'sm-pg-muted', text: `request ${response.headers.get('x-request-id')}` }) : null,
		);

	const headersBlock = (response) => {
		const entries = [...response.headers].sort(([a], [b]) => a.localeCompare(b));
		return h(
			'details',
			{ class: 'sm-pg-more' },
			h('summary', { text: `Response headers (${entries.length})` }),
			h('pre', { class: 'sm-pg-pre' }, h('code', { text: entries.map(([k, v]) => `${k}: ${v}`).join('\n') || '(none visible to the page)' })),
			h('p', { class: 'sm-pg-muted', text: 'The browser only shows the headers the server exposes with CORS (server.cors.exposedHeaders).' }),
		);
	};

	const objectUrl = (blob) => {
		const url = URL.createObjectURL(blob);
		state.urls.push(url);
		return url;
	};

	const downloadLink = (blob, contentType) => h('a', { class: 'sm-pg-btn', href: objectUrl(blob), download: `response.${extensionFor(contentType)}`, text: `Download response.${extensionFor(contentType)}` });

	const base64Blob = (base64, contentType) => {
		const bytes = Uint8Array.from(atob(base64), (c) => c.charCodeAt(0));
		return new Blob([bytes], { type: contentType });
	};

	async function showResponse(response, blob, contentType, kind, ms) {
		const nodes = [summaryLine(response, ms, contentType, blob.size)];
		if (kind === 'json' || kind === 'text' || (kind === 'empty' && blob.size)) {
			const text = await blob.text();
			let json;
			if (kind === 'json') {
				try {
					json = JSON.parse(text);
				} catch {
					/* shown as text */
				}
			}
			if (!response.ok && json) nodes.push(h('p', { class: 'sm-pg-problem', text: problemSummary(json) }));
			nodes.push(h('pre', { class: 'sm-pg-pre' }, h('code', { text: kind === 'json' ? prettyJson(text) : text.length > 120_000 ? `${text.slice(0, 120_000)}\n… ${(text.length - 120_000).toLocaleString('en-US')} more characters` : text })));
			const file = response.ok ? envelopeFile(json) : null;
			if (file) {
				try {
					const fileBlob = base64Blob(file.base64, file.contentType);
					if (file.contentType.startsWith('image/')) nodes.push(h('img', { class: 'sm-pg-media', src: objectUrl(fileBlob), alt: 'The captured file from the response' }));
					nodes.push(downloadLink(fileBlob, file.contentType));
				} catch {
					/* data is not base64 after all */
				}
			}
			if (json && response.ok) {
				const before = store.get().ids;
				const after = learn(op, json, before);
				const learned = Object.keys(after).filter((k) => after[k] !== before[k]);
				if (learned.length) {
					store.set({ ids: after });
					nodes.push(h('p', { class: 'sm-pg-note', text: `Remembered ${learned.join(' and ')} for the other operations on this page.` }));
				}
			}
			nodes.push(h('div', { class: 'sm-pg-actions' }, h('button', { type: 'button', class: 'sm-pg-btn', text: 'Copy response', onClick: async (event) => {
				try {
					await navigator.clipboard.writeText(text);
					event.target.textContent = 'Copied';
				} catch {
					event.target.textContent = 'Copy failed';
				}
				setTimeout(() => {
					event.target.textContent = 'Copy response';
				}, 1800);
			} })));
		} else if (kind === 'image') {
			nodes.push(h('img', { class: 'sm-pg-media', src: objectUrl(blob), alt: 'The response image' }), downloadLink(blob, contentType));
		} else if (kind === 'video') {
			nodes.push(h('video', { class: 'sm-pg-media', src: objectUrl(blob), controls: true }), downloadLink(blob, contentType));
		} else if (blob.size) {
			nodes.push(downloadLink(blob, contentType));
		} else {
			nodes.push(h('p', { class: 'sm-pg-muted', text: 'The response has no body.' }));
		}
		nodes.push(headersBlock(response));
		show(...nodes);
	}

	async function showStream(response, controller, started) {
		const pre = h('code', { text: '' });
		const note = h('p', { class: 'sm-pg-muted', text: 'Streaming… press Stop to end it.' });
		show(summaryLine(response, performance.now() - started, response.headers.get('content-type') ?? ''), h('pre', { class: 'sm-pg-pre sm-pg-stream' }, pre), note);
		const reader = response.body.getReader();
		const decoder = new TextDecoder();
		let shown = 0;
		const LIMIT = 64 * 1024;
		try {
			for (;;) {
				const { done, value } = await reader.read();
				if (done) {
					note.textContent = 'The stream ended.';
					break;
				}
				const chunk = truncateLines(decoder.decode(value, { stream: true }));
				pre.textContent += chunk;
				shown += chunk.length;
				if (shown > LIMIT) {
					note.textContent = 'Stopped after 64 KB; the stream is longer.';
					controller.abort();
					break;
				}
			}
		} catch {
			if (!controller.signal.aborted) note.textContent = 'The stream was interrupted.';
			else if (shown <= LIMIT) note.textContent = 'Stopped.';
		}
	}

	/* ----- keeping panels in step ----- */
	store.subscribe((patch) => {
		if ('server' in patch || 'apiKey' in patch) syncSettings();
		if ('ids' in patch) {
			for (const [name, control] of pathInputs) {
				const id = store.get().ids[name];
				if (id && (state.autoFilled.has(name) || !control.value)) {
					control.value = id;
					state.inputs.path[name] = id;
					state.autoFilled.add(name);
				}
			}
		}
	});
}
