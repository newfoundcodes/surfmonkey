/**
 * The catalogue pages of the reference: devices, presets, step types, error codes, configuration and the rest. Each is
 * a function of the reference document (`public/reference.json`) that returns the Markdown of its page, and nothing else;
 * `generateReference` writes them into the folder of the site.
 */
import { mkdir, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { cell, code, html, md, slugify, yaml } from './markdown.mjs';

/** The front matter of a generated page, and its body. */
export function page({ title, description, order, keywords = [], body }) {
	return [
		'---',
		`title: ${yaml(title)}`,
		`description: ${yaml(description)}`,
		`sidebar:\n  order: ${order}`,
		'generated: reference',
		'editUrl: false',
		`keywords: [${keywords.map((k) => yaml(k)).join(', ')}]`,
		'---',
		'',
		...body,
		'',
	].join('\n');
}

/** The built-in device presets, by category. */
function devicesPage(ref) {
	const cats = [...new Set(ref.devices.map((d) => d.category))];
	const body = [
		`${ref.devices.length} device presets are built in. Use the preset name (or its slug) in the \`device\` field of any request or in the \`emulate\` step; the preset sets the viewport, device scale factor, user agent, touch support and mobile flag. A \`viewport\` or \`userAgent\` given alongside overrides the preset. Landscape variants swap width and height.`,
		'',
		'```sh',
		'curl "localhost:9876/api/v1/reference/devices?category=phone&q=pixel"',
		'curl -o shot.png "localhost:9876/api/v1/screenshot?url=https://example.com&device=iPhone%2014%20Pro"',
		'```',
		'',
	];
	for (const cat of cats) {
		const list = ref.devices.filter((d) => d.category === cat);
		body.push(`## ${cat.charAt(0).toUpperCase() + cat.slice(1)} (${list.length})`);
		body.push('');
		body.push('| Name | Slug | Viewport | Scale | Touch | Mobile | User agent |');
		body.push('| --- | --- | --- | --- | --- | --- | --- |');
		for (const d of list) {
			body.push(`| ${cell(d.name)} | ${code(d.slug)} | ${d.width}×${d.height} | ${d.deviceScaleFactor} | ${d.hasTouch ? 'yes' : 'no'} | ${d.isMobile ? 'yes' : 'no'} | <span class="sm-type">${cell(html(d.userAgent ?? ''))}</span> |`);
		}
		if (cat !== cats[cats.length - 1]) body.push('');
	}
	return page({ title: 'Device presets', description: 'Every built-in device preset with viewport, scale factor, touch support and user agent.', order: 10, keywords: ['devices', 'emulation', 'viewport', 'user agent', 'mobile'], body });
}

/** The network throttling presets. */
function networkPresetsPage(ref) {
	const body = [
		'Network presets throttle the page through the DevTools `Network.emulateNetworkConditions` command. Use a preset name in the `networkPreset` field of any request or emulation object, in the `preset` field of `PUT …/network-conditions` on a page, or give explicit values in `network` (`latencyMs`, `downloadThroughput`, `uploadThroughput` in bytes per second, `offline`, `connectionType`).',
		'',
		'| Preset | Download | Upload | Latency | Connection type | Description |',
		'| --- | --- | --- | --- | --- | --- |',
		...ref.networkPresets.map((n) => `| ${code(n.name)} | ${n.offline ? '—' : fmtBps(n.downloadThroughput)} | ${n.offline ? '—' : fmtBps(n.uploadThroughput)} | ${n.offline ? '—' : `${n.latencyMs} ms`} | ${n.connectionType ?? '—'} | ${cell(md(n.description ?? ''))} |`),
		'',
		'```json title="Preset"',
		JSON.stringify({ url: 'https://example.com', networkPreset: 'slow-3g' }, null, 2),
		'```',
		'',
		'```json title="Custom conditions"',
		JSON.stringify({ url: 'https://example.com', network: { downloadThroughput: 400000, uploadThroughput: 200000, latencyMs: 300, connectionType: 'cellular3g' } }, null, 2),
		'```',
	];
	return page({ title: 'Network presets', description: 'Bandwidth and latency presets for network throttling.', order: 11, keywords: ['network', 'throttling', '3g', '4g', 'offline', 'latency'], body });
}

/** The named sets of requests that blockPresets stops. */
function blockPresetsPage(ref) {
	const presets = ref.blockPresets ?? [];
	const byName = Object.fromEntries(presets.map((p) => [p.name, p]));
	const trackers = byName['no-trackers']?.hosts ?? [];
	const body = [
		'Block presets are named sets of requests to refuse. Name them in the `blockPresets` field of any request or emulation object, in the `emulation` of a session or a page, or in an `emulate` step. They add to `blockUrls`, `blockResourceTypes` and the server-wide `browser.blockedUrls`, none of which a preset or a request can lift, and they stay on for as long as the page does. A popup is a page of its own; name the preset in the `emulation` of the session to cover it.',
		'',
		'| Preset | What it blocks |',
		'| --- | --- |',
		...presets.map((p) => `| ${code(p.name)} | ${cell(md(p.description ?? ''))} |`),
		'',
		'```json title="Request"',
		JSON.stringify({ url: 'https://example.com', blockPresets: ['fast-text', 'no-trackers'] }, null, 2),
		'```',
		'',
		...(byName['fast-text'] ? ['## fast-text', '', `Blocks the resource types ${byName['fast-text'].resourceTypes.map((t) => code(t)).join(', ')} with an interception rule named \`preset-fast-text\`, which counts what it stopped.`, ''] : []),
		`## no-trackers (${trackers.length} entries)`,
		'',
		'A host stands for the host and every subdomain of it, on http and https; an entry with a path stands for that path of that host alone. The patterns are the ones `blockUrls` takes, so the browser refuses the requests itself and they never leave it. The list was written for Surfmonkey and is kept to hosts that exist to advertise, measure or track; what a page needs to look right or to work stays off it.',
		'',
		trackers.map((h) => code(h)).join(', '),
	];
	return page({ title: 'Block presets', description: 'The named sets of requests that blockPresets stops: fast-text and no-trackers, with the hosts of the list.', order: 22, keywords: ['block presets', 'blockPresets', 'fast-text', 'no-trackers', 'ads', 'analytics', 'trackers'], body });
}

/** The step types of the automation language. */
function actionsPage(ref) {
	const body = [
		`The automation step language has ${ref.actions.length} step types. Steps run in order against a page: one-shot endpoints accept them in the \`actions\` field (executed after navigation, before the capture), \`POST /api/v1/automate\` runs a whole script on a fresh page and \`POST …/pages/{pageId}/actions\` runs one on an existing page.`,
		'',
		'Every step has the common fields below plus the parameters of its type, which are the same as the matching endpoint request.',
		'',
		'| Field | Type | Description |',
		'| --- | --- | --- |',
		'| `type` <span class="sm-required">required</span> | string | Step type from the table below. |',
		'| `name` | string | Label echoed in the result, useful to find a step in a long script. |',
		'| `optional` | boolean | Continue with the next step when this one fails. The failure is still reported in the result. |',
		'| `timeout` | integer | Per step timeout in milliseconds. Defaults to the request timeout. |',
		'',
		'```json title="Example script"',
		JSON.stringify(
			{
				url: 'https://example.com/login',
				steps: [
					{ type: 'fill', selector: '#email', value: 'demo@example.com' },
					{ type: 'fill', selector: '#password', value: 'secret' },
					{ type: 'click', selector: 'button[type=submit]', waitForNavigation: true },
					{ type: 'wait', selector: '.dashboard', state: 'visible' },
					{ type: 'screenshot', name: 'after-login', fullPage: true },
				],
			},
			null,
			2,
		),
		'```',
		'',
		'## Step types',
		'',
		'| Type | Description | Parameters | Result |',
		'| --- | --- | --- | --- |',
		...ref.actions.map((a) => {
			const params = a.paramsSchema ? `[${a.paramsSchema}](/api/endpoints/automate/#schema-${slugify(a.paramsSchema)})` : '—';
			return `| ${code(a.type)} | ${cell(md(a.description))} | ${params} | ${a.returns ? code(a.returns) : '—'} |`;
		}),
		'',
		':::note',
		'Parameter schemas link into the generated [Automate endpoint reference](/api/endpoints/automate/), which lists every `Step<Type>Params` and option object. The live catalogue is served at `GET /api/v1/reference/actions`.',
		':::',
	];
	return page({ title: 'Automation steps', description: 'Every step type of the automation language with its parameters and result.', order: 12, keywords: ['automation', 'steps', 'script', 'actions', 'dsl'], body });
}

/** The error codes, with the status of each, whether a retry can help and the runbook. */
function errorCodesPage(ref) {
	const body = [
		'Every error response is an `application/problem+json` document (RFC 9457) whose `code` field is one of the values below. Match on the code, not on the message. See [Errors](/api/errors/) for the document format and handling advice.',
		'',
		'| Code | HTTP status | Meaning | Retry? | What to do |',
		'| --- | --- | --- | --- | --- |',
		// Each row carries the code as its anchor: the `type` URI of a problem
		// document (<site>/errors/<code>) redirects here. The runbook column
		// links the page with the diagnosis steps; problem documents carry
		// the same link in their `runbook` member.
		...ref.errorCodes.map((e) => {
			const runbook = (e.runbook || '').replace(/^https:\/\/surfmonkey\.newfoundcodes\.com/, '');
			const action = cell(md(e.action || ''));
			const link = runbook ? ` [Runbook](${runbook})` : '';
			return `| <a id="${e.code}" class="sm-anchor-target"></a>${code(e.code)} | ${e.status} | ${cell(md(e.description))} | ${e.retry || ''} | ${action}${link} |`;
		}),
		'',
		'The `type` member of every problem document is `https://surfmonkey.newfoundcodes.com/errors/<code>`, which resolves to the matching row of this table; its `runbook` member is the link in the last column. **Retry?** reads: `no` — fix the request first; `yes` — retry after `Retry-After` or a short wait; `later` — when capacity or a quota frees up; `maybe` — with a change to the request or the environment.',
	];
	return page({ title: 'Error codes', description: 'Stable machine readable error codes and the HTTP statuses they map to.', order: 13, keywords: ['errors', 'problem details', 'rfc 9457', 'status codes'], body });
}

/** Every configuration key, by section. */
function configurationPage(ref) {
	const groups = new Map();
	for (const f of ref.config) {
		const section = f.path.split('.')[0];
		if (!groups.has(section)) groups.set(section, []);
		groups.get(section).push(f);
	}
	const body = [
		`All ${ref.config.length} settings, grouped by section. Each setting can be given in the configuration file (YAML or JSON, dotted path), as an environment variable or as a command line flag; later sources override earlier ones in the order **defaults → file → environment → flags**. Run \`surfmonkey config env\` for the same table from the binary you are running, and see [Configuration overview](/configuration/overview/) for file discovery and precedence.`,
		'',
		'List values are comma separated in environment variables and flags. Durations accept Go syntax (`30s`, `2m`, `1h30m`). Booleans accept `true`/`false`, `1`/`0`, `yes`/`no`.',
		'',
		`A running server applies the settings marked **Reloads live** when it is sent \`SIGHUP\` or \`POST /api/v1/admin/reload\`, without dropping sessions; every other setting needs a restart. See [Reloading the configuration](/operations/reload/).`,
		'',
	];
	for (const [section, fields] of groups) {
		body.push(`## ${section}`);
		body.push('');
		body.push('| Key | Environment variable | Flag | Type | Default | Description |');
		body.push('| --- | --- | --- | --- | --- | --- |');
		for (const f of fields) {
			body.push(`| ${code(f.path)} | ${code(f.env)} | ${code('--' + f.flag)} | ${f.type} | ${f.default === '' ? '—' : code(f.default)} | ${cell(md(f.doc) + (f.live ? ' **Reloads live.**' : ''))} |`);
		}
		body.push('');
	}
	return page({ title: 'Configuration reference', description: 'Every configuration key with its environment variable, flag, type, default and meaning.', order: 1, keywords: ['configuration', 'settings', 'environment variables', 'flags', 'yaml'], body });
}

/** The Prometheus series of the server. */
function metricsPage(ref) {
	const body = [
		'The `/metrics` endpoint exposes the following series in Prometheus text format. `metrics.path` changes the path and `GET /api/v1/admin/metrics` serves the same output behind the admin key when the public endpoint is disabled.',
		'',
		'| Metric | Type | Labels | Description |',
		'| --- | --- | --- | --- |',
		...ref.metrics.map((m) => `| ${code(m.name)} | ${m.type} | ${(m.labels ?? []).map(code).join(', ') || '—'} | ${cell(md(m.help))} |`),
		'',
		'Histograms use the buckets 5 ms, 10 ms, 25 ms, 50 ms, 100 ms, 250 ms, 500 ms, 1 s, 2.5 s, 5 s, 10 s, 30 s and 60 s. See [Observability](/operations/observability/) for alerting suggestions and a Grafana starting point.',
	];
	return page({ title: 'Metrics', description: 'Prometheus metrics exposed by the server.', order: 14, keywords: ['metrics', 'prometheus', 'observability', 'monitoring'], body });
}

/** The response headers of the API. */
function headersPage(ref) {
	const body = [
		'Headers added by Surfmonkey to responses. Clients may also send `X-Request-ID`; the value is echoed back and used in logs.',
		'',
		'| Header | Description |',
		'| --- | --- |',
		...ref.headers.map((h) => `| ${code(h.name)} | ${cell(md(h.description))} |`),
		'',
		'## Security headers',
		'',
		'When `security.secureHeaders` is enabled (the default) every response also carries `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, `Cache-Control: no-store` and a restrictive `Content-Security-Policy`. The interactive documentation at `/docs` relaxes the policy only for the assets it needs.',
	];
	return page({ title: 'Response headers', description: 'Custom and security headers returned by the API.', order: 15, keywords: ['headers', 'x-request-id', 'security headers'], body });
}

/** The key names of press and keyboard. */
function keysPage(ref) {
	const k = ref.keys;
	const body = [
		'Key names accepted by `press`, `keyboard` and the `press` step. Combine modifiers with `+` (`Control+a`, `Shift+Tab`, `Meta+Enter`). Single printable characters are typed as-is.',
		'',
		`**Modifiers:** ${k.modifiers.map(code).join(', ')}`,
		'',
		`**Examples:** ${k.examples.map(code).join(', ')}`,
		'',
		'## All key names',
		'',
		k.keys.map(code).join(' · '),
	];
	return page({ title: 'Key names', description: 'Keyboard key names and modifier syntax for press and keyboard actions.', order: 16, keywords: ['keyboard', 'keys', 'press', 'shortcuts'], body });
}

/** The paper sizes of PDF requests. */
function paperFormatsPage(ref) {
	const body = [
		'Paper formats accepted by the `format` field of PDF requests. Custom sizes can be given with `width` and `height` (in inches, or with units such as `210mm`). `landscape: true` swaps the dimensions.',
		'',
		'| Format | Inches | Millimetres |',
		'| --- | --- | --- |',
		...ref.paperFormats.map((p) => `| ${code(p.name)} | ${p.widthInches} × ${p.heightInches} | ${p.widthMm} × ${p.heightMm} |`),
	];
	return page({ title: 'Paper formats', description: 'Paper sizes for PDF generation.', order: 17, keywords: ['pdf', 'paper', 'a4', 'letter'], body });
}

/** The permissions that can be granted to a page. */
function permissionsPage(ref) {
	const body = [
		'Permissions that can be granted to a page or session with `permissions` in emulation options, the `permissions` step or `PUT …/permissions`. Granting a permission answers the browser prompt automatically; denied permissions reject.',
		'',
		ref.permissions.map(code).join(' · '),
		'',
		'```json',
		JSON.stringify({ url: 'https://example.com', permissions: ['geolocation', 'notifications'], geolocation: { latitude: 48.8566, longitude: 2.3522 } }, null, 2),
		'```',
	];
	return page({ title: 'Permissions', description: 'Browser permissions that can be granted to pages.', order: 18, keywords: ['permissions', 'geolocation', 'notifications', 'camera'], body });
}

/** The resource types of requests and the reasons that a block rule can fail one with. */
function resourceTypesPage(ref) {
	const body = [
		'Resource types classify requests in the network log, interception rules (`resourceTypes`) and `blockResourceTypes`. They follow the DevTools `Network.ResourceType` enumeration.',
		'',
		ref.resourceTypes.map(code).join(' · '),
		'',
		'## Error reasons',
		'',
		'A `block` interception rule can fail the request with one of these reasons (`errorReason`). The default is `BlockedByClient`.',
		'',
		ref.errorReasons.map(code).join(' · '),
	];
	return page({ title: 'Resource types and error reasons', description: 'Request resource types and network error reasons used by interception rules.', order: 19, keywords: ['resource types', 'interception', 'block', 'error reasons'], body });
}

/** The values of waitUntil. */
function waitStrategiesPage(ref) {
	const descriptions = {
		load: 'The `load` event fired: the document and its sub-resources (images, styles, scripts) finished loading.',
		domcontentloaded: 'The HTML was parsed and `DOMContentLoaded` fired. Images and other resources may still be loading.',
		networkidle: 'No network connections for at least 500 ms after the `load` event. Best for single page applications; may never happen on pages with long polling.',
		networkalmostidle: 'At most two network connections for 500 ms. A pragmatic choice for pages with analytics beacons.',
		commit: 'The navigation committed and the response headers arrived. The page body may not be parsed yet.',
		none: 'Return as soon as the navigation was issued without waiting for any lifecycle event. Combine with explicit waits.',
	};
	const body = [
		'`waitUntil` selects the lifecycle event that completes a navigation. Surfmonkey listens to `Page.lifecycleEvent` for the loader of the navigation, so events from previous documents are never mistaken for the new one. Additional waits (`waitForSelector`, `waitForFunction`, `waitForUrl`, `waitForTimeout`) run after the lifecycle event.',
		'',
		'| Strategy | Completes when |',
		'| --- | --- |',
		...ref.waitUntil.map((w) => `| ${code(w)} | ${descriptions[w] ?? ''} |`),
		'',
		'The default is `load`. Navigation fails with `timeout` when the event does not arrive within `timeout` milliseconds (or the server request timeout).',
	];
	return page({ title: 'Wait strategies', description: 'Lifecycle events that complete a navigation.', order: 20, keywords: ['waitUntil', 'load', 'networkidle', 'navigation'], body });
}

/** The DevTools methods that the raw CDP endpoints refuse. */
function cdpDeniedPage(ref) {
	const body = [
		'Raw DevTools protocol access (`POST …/cdp` on pages and sessions) forwards any method to Chromium, except the ones below. They would break the isolation between sessions or the bookkeeping of the server. Set `security.disableRawCdp` to turn the endpoints off entirely.',
		'',
		'| Method | Reason |',
		'| --- | --- |',
		...Object.entries(ref.cdpDenied)
			.sort(([a], [b]) => a.localeCompare(b))
			.map(([m, r]) => `| ${code(m)} | ${cell(md(r))} |`),
	];
	return page({ title: 'Refused DevTools methods', description: 'DevTools protocol methods rejected by the raw CDP endpoints.', order: 21, keywords: ['cdp', 'devtools protocol', 'raw', 'security'], body });
}

export function fmtBps(bytesPerSecond) {
	if (!bytesPerSecond || bytesPerSecond < 0) return 'unlimited';
	const bits = bytesPerSecond * 8;
	if (bits >= 1_000_000) return `${(bits / 1_000_000).toFixed(bits % 1_000_000 ? 1 : 0)} Mbit/s`;
	return `${Math.round(bits / 1000)} kbit/s`;
}

const PAGES = [
	['devices.md', devicesPage],
	['network-presets.md', networkPresetsPage],
	['block-presets.md', blockPresetsPage],
	['actions.md', actionsPage],
	['error-codes.md', errorCodesPage],
	['configuration.md', configurationPage],
	['metrics.md', metricsPage],
	['headers.md', headersPage],
	['keys.md', keysPage],
	['paper-formats.md', paperFormatsPage],
	['permissions.md', permissionsPage],
	['resource-types.md', resourceTypesPage],
	['wait-strategies.md', waitStrategiesPage],
	['cdp-denied.md', cdpDeniedPage],
];

/** Every catalogue page, as an object that has the Markdown of each under the name of its file. */
export function referencePages(ref) {
	const pages = {};
	for (const [file, make] of PAGES) pages[file] = make(ref);
	return pages;
}

/** Writes the pages into the folder of the site and returns their paths, relative to the folder of the docs. */
export async function generateReference(ref, { referenceDir, docsDir }) {
	await mkdir(referenceDir, { recursive: true });
	const pages = referencePages(ref);
	const names = Object.keys(pages).sort();
	await Promise.all(names.map((n) => writeFile(path.join(referenceDir, n), pages[n])));
	await writeFile(path.join(referenceDir, '.gitignore'), ['# Generated by scripts/generate-api-reference.mjs', ...names, ''].join('\n'));
	return names.map((n) => path.relative(docsDir, path.join(referenceDir, n)));
}
