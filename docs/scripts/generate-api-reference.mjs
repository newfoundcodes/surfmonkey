#!/usr/bin/env node
/**
 * Generates the API reference and the catalogue pages of the documentation
 * from the committed machine readable documents:
 *
 *   public/openapi.json   → src/content/docs/api/endpoints/<tag>.md
 *   public/reference.json → src/content/docs/reference/<catalogue>.md
 *
 * It also makes the PNG icons from the icon of Surfmonkey (src/assets/icon.png)
 * and draws the Open Graph image from SVG, so that no copy of them has to be
 * committed. Generated files are listed in .gitignore files written next to
 * them. Run with `npm run generate` (the build does it too).
 */
import { mkdir, readFile, writeFile, rm } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { canTry } from './playground-data.mjs';
import { REPOSITORY, whatsNew } from './whats-new.mjs';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const publicDir = path.join(root, 'public');
const docsDir = path.join(root, 'src', 'content', 'docs');
const endpointsDir = path.join(docsDir, 'api', 'endpoints');
const referenceDir = path.join(docsDir, 'reference');
const projectDir = path.join(docsDir, 'project');
const repoRoot = path.resolve(root, '..');

const spec = JSON.parse(await readFile(path.join(publicDir, 'openapi.json'), 'utf8'));
const ref = JSON.parse(await readFile(path.join(publicDir, 'reference.json'), 'utf8'));
const schemas = spec.components?.schemas ?? {};
const responses = spec.components?.responses ?? {};

/* ---------------------------------------------------------------------------
 * Helpers
 * ------------------------------------------------------------------------ */

const METHODS = ['get', 'post', 'put', 'patch', 'delete'];

const slugify = (s) =>
	s
		.toLowerCase()
		.replace(/&/g, 'and')
		// Starlight (github-slugger) drops apostrophes instead of hyphenating them.
		.replace(/['\u2019]/g, '')
		.replace(/[^a-z0-9]+/g, '-')
		.replace(/^-|-$/g, '');

/** Links a schema name: Problem has its own page, everything else is on the current page. */
const schemaLink = (name) => (name === 'Problem' ? `[Problem](/api/errors/)` : `[${name}](#schema-${slugify(name)})`);

/** Escapes text for use inside a Markdown table cell. */
const cell = (s = '') =>
	String(s)
		.replace(/\|/g, '\\|')
		.replace(/\r?\n+/g, ' ')
		.trim();

/** Escapes text for HTML attribute or text content. */
const html = (s = '') => String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

/** Escapes Markdown-significant characters that would otherwise be parsed. */
const md = (s = '') => String(s).replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/\{/g, '&#123;').replace(/\}/g, '&#125;');

const code = (s) => `\`${String(s).replace(/`/g, '\\`')}\``;

const yaml = (s) => JSON.stringify(String(s));

const refName = (r) => (typeof r === 'string' ? r.split('/').pop() : undefined);

function resolve(schema) {
	if (!schema) return schema;
	if (schema.$ref) return { ...schemas[refName(schema.$ref)], __name: refName(schema.$ref) };
	if (schema.allOf && schema.allOf.length === 1 && schema.allOf[0].$ref) {
		const base = schemas[refName(schema.allOf[0].$ref)];
		return { ...base, ...schema, allOf: undefined, __name: refName(schema.allOf[0].$ref) };
	}
	return schema;
}

/** Returns the schema name referenced (directly or via a documented allOf wrapper). */
function referenced(schema) {
	if (!schema) return undefined;
	if (schema.$ref) return refName(schema.$ref);
	if (schema.allOf?.length === 1 && schema.allOf[0].$ref) return refName(schema.allOf[0].$ref);
	if (schema.items) return referenced(schema.items);
	if (schema.additionalProperties && typeof schema.additionalProperties === 'object') return referenced(schema.additionalProperties);
	return undefined;
}

function typeLabel(schema, links = true) {
	if (!schema) return 'any';
	const name = referenced(schema);
	const link = (n) => (links ? schemaLink(n) : n);
	if (schema.$ref) return link(name);
	if (schema.allOf?.length === 1 && schema.allOf[0].$ref) return link(name);
	if (schema.type === 'array') return `array of ${typeLabel(schema.items ?? {}, links)}`;
	if (schema.type === 'object') {
		if (schema.additionalProperties && typeof schema.additionalProperties === 'object') {
			return `map of string → ${typeLabel(schema.additionalProperties, links)}`;
		}
		if (schema.additionalProperties === true || (!schema.properties && !schema.additionalProperties)) return 'object';
		return 'object';
	}
	if (Array.isArray(schema.type)) return schema.type.join(' \\| ');
	let t = schema.type ?? 'any';
	if (schema.format && !['int64', 'int32', 'double', 'float'].includes(schema.format)) t += ` (${schema.format})`;
	if (schema.contentEncoding) t += ` (${schema.contentEncoding})`;
	return t;
}

function constraints(schema) {
	const out = [];
	if (schema.enum) out.push(`one of ${schema.enum.map((e) => code(e)).join(', ')}`);
	if (schema.default !== undefined) out.push(`default ${code(JSON.stringify(schema.default))}`);
	if (schema.minimum !== undefined) out.push(`min ${schema.minimum}`);
	if (schema.maximum !== undefined) out.push(`max ${schema.maximum}`);
	if (schema.minLength !== undefined) out.push(`min length ${schema.minLength}`);
	if (schema.maxLength !== undefined) out.push(`max length ${schema.maxLength}`);
	if (schema.pattern) out.push(`pattern ${code(schema.pattern)}`);
	if (schema.example !== undefined) out.push(`e.g. ${code(JSON.stringify(schema.example))}`);
	return out.join('; ');
}

/** Renders an object schema's properties as a table and returns Markdown. */
function propertiesTable(schema, seen) {
	const s = resolve(schema);
	if (!s) return '';
	if (s.type === 'array') {
		return `Array of ${typeLabel(s.items)}.\n\n${s.items && !referenced(s.items) && s.items.properties ? propertiesTable(s.items, seen) : ''}`;
	}
	if (!s.properties || Object.keys(s.properties).length === 0) {
		if (s.additionalProperties && typeof s.additionalProperties === 'object') {
			return `Object with arbitrary keys whose values are ${typeLabel(s.additionalProperties)}.\n`;
		}
		return s.description ? `${md(s.description)}\n` : 'Free-form object.\n';
	}
	const required = new Set(s.required ?? []);
	const rows = Object.entries(s.properties).map(([name, prop]) => {
		const target = referenced(prop);
		if (target) seen.add(target);
		const req = required.has(name) ? ' <span class="sm-required" title="required">required</span>' : '';
		const type = `<span class="sm-type">${typeLabel(prop)}</span>`;
		const desc = [prop.description ?? '', constraints(prop)].filter(Boolean).join(' — ');
		return `| ${code(name)}${req} | ${type} | ${cell(md(desc))} |`;
	});
	const head = s.description && schema.$ref === undefined && !schema.allOf ? `${md(s.description)}\n\n` : '';
	return `${head}| Field | Type | Description |\n| --- | --- | --- |\n${rows.join('\n')}\n`;
}

/** Collects every schema transitively referenced by a schema. */
function collectRefs(schema, acc = new Set()) {
	if (!schema || typeof schema !== 'object') return acc;
	const name = referenced(schema);
	if (name && !acc.has(name)) {
		acc.add(name);
		collectRefs(schemas[name], acc);
	}
	for (const key of ['items', 'additionalProperties', 'not']) {
		if (schema[key] && typeof schema[key] === 'object') collectRefs(schema[key], acc);
	}
	for (const key of ['allOf', 'oneOf', 'anyOf']) {
		for (const sub of schema[key] ?? []) collectRefs(sub, acc);
	}
	for (const prop of Object.values(schema.properties ?? {})) collectRefs(prop, acc);
	return acc;
}

function exampleFor(schema, depth = 0) {
	const s = resolve(schema);
	if (!s || depth > 4) return null;
	if (s.example !== undefined) return s.example;
	if (s.default !== undefined) return s.default;
	if (s.enum) return s.enum[0];
	switch (s.type) {
		case 'string':
			if (s.format === 'date-time') return '2026-01-01T12:00:00Z';
			if (s.format === 'binary' || s.contentEncoding === 'base64') return 'iVBORw0KGgo...';
			return 'string';
		case 'integer':
			return 0;
		case 'number':
			return 0;
		case 'boolean':
			return false;
		case 'array':
			return s.items ? [exampleFor(s.items, depth + 1)].filter((v) => v !== null) : [];
		case 'object':
		default:
			if (s.properties) {
				const out = {};
				for (const [k, v] of Object.entries(s.properties)) {
					const ex = exampleFor(v, depth + 1);
					if (ex !== null) out[k] = ex;
				}
				return out;
			}
			if (s.additionalProperties && typeof s.additionalProperties === 'object') {
				const ex = exampleFor(s.additionalProperties, depth + 1);
				return ex === null ? {} : { key: ex };
			}
			return {};
	}
}

function endpointHtml(method, p) {
	const pathHtml = html(p).replace(/\{([^}]+)\}/g, '<span class="sm-path-param">{$1}</span>');
	return `<div class="sm-endpoint"><span class="sm-method sm-method-${method}">${method.toUpperCase()}</span><span>${pathHtml}</span></div>`;
}

function curlFor(method, p, op) {
	const url = `http://localhost:9876${p.replace(/\{([^}]+)\}/g, (_, n) => `{${n}}`)}`;
	const lines = [`curl -X ${method.toUpperCase()} '${url}'`];
	const query = (op.parameters ?? []).filter((q) => q.in === 'query' && q.required);
	if (query.length) {
		const qs = query.map((q) => `${q.name}=${encodeURIComponent(q.example ?? exampleFor(q.schema) ?? '')}`).join('&');
		lines[0] = `curl -X ${method.toUpperCase()} '${url}?${qs}'`;
	}
	if (op.requestBody) {
		const media = op.requestBody.content?.['application/json'];
		const example = media?.example ?? (media?.schema ? exampleFor(media.schema) : undefined);
		lines.push(`  -H 'Content-Type: application/json'`);
		if (example !== undefined) lines.push(`  -d '${JSON.stringify(example, null, 2).replace(/'/g, "'\\''").split('\n').join('\n  ')}'`);
	}
	const ok = op.responses?.['200'] ?? op.responses?.['201'] ?? op.responses?.['202'];
	const types = Object.keys(ok?.content ?? {});
	if (types.some((t) => t.startsWith('image/') || t === 'application/pdf' || t.includes('mhtml') || t.startsWith('video/') || t === 'application/zip')) {
		lines.push(`  -o output${types[0].startsWith('image/') ? '.png' : types[0] === 'application/pdf' ? '.pdf' : ''}`);
	}
	return lines.join(' \\\n');
}

/* ---------------------------------------------------------------------------
 * API reference pages
 * ------------------------------------------------------------------------ */

function renderOperation(method, p, op) {
	const out = [];
	const heading = op.summary || op.operationId;
	out.push(`## ${md(heading)}`);
	out.push('');
	out.push(endpointHtml(method, p));
	out.push('');
	const badges = [];
	const sec = op.security ?? spec.security ?? [];
	if (sec.some((s) => Object.keys(s).length === 0)) badges.push('<span class="sm-tag">no auth required</span>');
	else if (sec.some((s) => 'adminKey' in s)) badges.push('<span class="sm-tag sm-tag-danger">admin key</span>');
	else badges.push('<span class="sm-tag">api key</span>');
	if (op['x-surfmonkey-browser-slot']) badges.push('<span class="sm-tag sm-tag-accent">browser slot</span>');
	if (op['x-surfmonkey-sse']) badges.push('<span class="sm-tag sm-tag-accent">server-sent events</span>');
	if (op.deprecated) badges.push('<span class="sm-tag sm-tag-warn">deprecated</span>');
	badges.push(`<span class="sm-tag">operationId: ${html(op.operationId)}</span>`);
	out.push(`<div class="sm-tags">${badges.join('')}</div>`);
	out.push('');
	if (op.description) {
		out.push(md(op.description));
		out.push('');
	}
	// The "Try it" panel; src/playground/mount.js fills it in the browser from public/playground.json.
	if (canTry(op)) {
		out.push(`<div class="sm-tryit not-content" data-operation="${html(op.operationId)}"></div>`);
		out.push('');
	}

	const params = op.parameters ?? [];
	if (params.length) {
		out.push('### Parameters');
		out.push('');
		out.push('| Name | In | Type | Description |');
		out.push('| --- | --- | --- | --- |');
		for (const q of params) {
			const req = q.required ? ' <span class="sm-required" title="required">required</span>' : '';
			const desc = [q.description ?? '', constraints({ ...(q.schema ?? {}), example: q.example ?? q.schema?.example })].filter(Boolean).join(' — ');
			out.push(`| ${code(q.name)}${req} | ${q.in} | <span class="sm-type">${typeLabel(q.schema)}</span> | ${cell(md(desc))} |`);
		}
		out.push('');
	}

	const seen = new Set();
	if (op.requestBody) {
		const media = op.requestBody.content?.['application/json'];
		const multipart = op.requestBody.content?.['multipart/form-data'];
		out.push(`### Request body${op.requestBody.required ? '' : ' (optional)'}`);
		out.push('');
		if (op.requestBody.description) {
			out.push(md(op.requestBody.description));
			out.push('');
		}
		if (media?.schema) {
			const name = referenced(media.schema);
			if (name) {
				seen.add(name);
				out.push(`Content type \`application/json\` — schema ${schemaLink(name)}.`);
				out.push('');
			}
			out.push(propertiesTable(media.schema, seen));
			const example = media.example ?? exampleFor(media.schema);
			if (example !== undefined && example !== null && (typeof example !== 'object' || Object.keys(example).length)) {
				out.push('<details class="sm-details"><summary>Example request body</summary>');
				out.push('');
				out.push('```json');
				out.push(JSON.stringify(example, null, 2));
				out.push('```');
				out.push('');
				out.push('</details>');
				out.push('');
			}
		} else if (multipart) {
			out.push('Content type `multipart/form-data`.');
			out.push('');
			out.push(propertiesTable(multipart.schema, seen));
		} else {
			for (const [ct, m] of Object.entries(op.requestBody.content ?? {})) {
				out.push(`Content type ${code(ct)}${m.schema?.description ? ` — ${md(m.schema.description)}` : ''}.`);
				out.push('');
			}
		}
	}

	out.push('### Responses');
	out.push('');
	out.push('| Status | Description | Content |');
	out.push('| --- | --- | --- |');
	const errorStatuses = [];
	for (const [status, raw] of Object.entries(op.responses ?? {})) {
		const r = raw.$ref ? responses[refName(raw.$ref)] : raw;
		const types = Object.keys(r.content ?? {});
		if (raw.$ref && Number(status) >= 400) {
			errorStatuses.push(`${code(status)} ${md(r.description.split('.')[0])}`);
			continue;
		}
		const content = types
			.map((t) => {
				const sch = r.content[t].schema;
				const name = referenced(sch);
				if (name) seen.add(name);
				return `${code(t)}${name ? ` → ${schemaLink(name)}` : sch?.format === 'binary' ? ' (binary)' : ''}`;
			})
			.join('<br>');
		out.push(`| ${code(status)} | ${cell(md(r.description ?? ''))} | ${content || '—'} |`);
	}
	out.push('');
	if (errorStatuses.length) {
		out.push(`Errors are returned as \`application/problem+json\` ([Problem](/api/errors/)): ${errorStatuses.join(', ')}.`);
		out.push('');
	}
	const ok = op.responses?.['200'] ?? op.responses?.['201'] ?? op.responses?.['202'];
	if (ok?.headers && Object.keys(ok.headers).length) {
		out.push('<details class="sm-details"><summary>Response headers</summary>');
		out.push('');
		out.push('| Header | Description |');
		out.push('| --- | --- |');
		for (const [h, def] of Object.entries(ok.headers)) {
			const d = def.$ref ? spec.components.headers?.[refName(def.$ref)] : def;
			out.push(`| ${code(h)} | ${cell(md(d?.description ?? ''))} |`);
		}
		out.push('');
		out.push('</details>');
		out.push('');
	}
	const okJson = ok?.content?.['application/json']?.schema;
	if (okJson) {
		const name = referenced(okJson);
		out.push(`<details class="sm-details"><summary>Response schema${name ? `: ${html(name)}` : ''}</summary>`);
		out.push('');
		out.push(propertiesTable(okJson, seen));
		out.push('</details>');
		out.push('');
	}

	out.push('### Example');
	out.push('');
	const samples = op['x-codeSamples'] ?? [];
	if (samples.length) {
		for (const s of samples) {
			out.push(`\`\`\`${s.lang === 'shell' ? 'sh' : s.lang} title="${html(s.label ?? s.lang)}"`);
			out.push(s.source);
			out.push('```');
			out.push('');
		}
	} else {
		out.push('```sh title="curl"');
		out.push(curlFor(method, p, op));
		out.push('```');
		out.push('');
	}
	return { markdown: out.join('\n'), seen };
}

function renderSchema(name) {
	const s = schemas[name];
	if (!s) return '';
	const out = [];
	out.push(`<h3 id="schema-${slugify(name)}" class="sm-schema-title"><code>${html(name)}</code></h3>`);
	out.push('');
	if (s.description) {
		out.push(md(s.description));
		out.push('');
	}
	out.push(propertiesTable({ $ref: `#/components/schemas/${name}` }, new Set()).replace(/^.*\n\n/, (m) => (s.description ? '' : m)));
	return out.join('\n');
}

async function generateEndpoints() {
	await rm(endpointsDir, { recursive: true, force: true });
	await mkdir(endpointsDir, { recursive: true });
	const byTag = new Map();
	for (const [p, item] of Object.entries(spec.paths)) {
		for (const method of METHODS) {
			const op = item[method];
			if (!op) continue;
			for (const tag of op.tags ?? ['Other']) {
				if (!byTag.has(tag)) byTag.set(tag, []);
				byTag.get(tag).push({ method, path: p, op });
			}
		}
	}
	const tagOrder = (spec.tags ?? []).map((t) => t.name);
	const files = [];
	let order = 0;
	for (const tagName of [...tagOrder, ...[...byTag.keys()].filter((t) => !tagOrder.includes(t))]) {
		const ops = byTag.get(tagName);
		if (!ops) continue;
		order += 1;
		const tag = (spec.tags ?? []).find((t) => t.name === tagName) ?? { name: tagName };
		const slug = slugify(tagName);
		const seen = new Set();
		const body = [];
		body.push('---');
		body.push(`title: ${yaml(tagName)}`);
		body.push(`description: ${yaml(tag.description ?? `${tagName} endpoints of the Surfmonkey API.`)}`);
		body.push(`sidebar:\n  order: ${order}\n  badge:\n    text: "${ops.length}"\n    variant: note`);
		body.push('generated: openapi');
		body.push('editUrl: false');
		body.push(`keywords: [${['rest api', 'endpoint', tagName.toLowerCase(), ...ops.map((o) => o.op.operationId.toLowerCase())].map((k) => yaml(k)).join(', ')}]`);
		body.push('tableOfContents:\n  minHeadingLevel: 2\n  maxHeadingLevel: 2');
		body.push('---');
		body.push('');
		body.push(`${ops.length} operation${ops.length === 1 ? '' : 's'} tagged **${tagName}**. This page is generated from [\`/openapi.json\`](/openapi.json); every request and response schema below is also available from the running server at \`GET /openapi.json\` and interactively at \`/docs\`.`);
		body.push('');
		body.push('| Method | Path | Summary |');
		body.push('| --- | --- | --- |');
		for (const { method, path: p, op } of ops) {
			body.push(`| <span class="sm-method sm-method-${method}">${method.toUpperCase()}</span> | ${code(p)} | [${cell(md(op.summary ?? op.operationId))}](#${slugify(op.summary || op.operationId)}) |`);
		}
		body.push('');
		for (const { method, path: p, op } of ops) {
			const r = renderOperation(method, p, op);
			body.push(r.markdown);
			for (const n of r.seen) collectRefs({ $ref: `#/components/schemas/${n}` }, seen);
		}
		if (tagName === 'Automate') {
			// Step parameters are not reachable through $ref from Step (the type
			// decides them); list them here so the actions reference can link.
			for (const a of spec['x-surfmonkey-actions'] ?? []) {
				if (a.paramsSchema && schemas[a.paramsSchema]) collectRefs({ $ref: `#/components/schemas/${a.paramsSchema}` }, seen);
			}
		}
		seen.delete('Problem');
		if (seen.size) {
			body.push('## Schemas');
			body.push('');
			body.push(`Object schemas referenced by the ${tagName} operations. Field tables list every property with its type and constraints; nested objects link to their own schema.`);
			body.push('');
			for (const n of [...seen].sort()) body.push(renderSchema(n));
		}
		body.push('');
		const file = path.join(endpointsDir, `${slug}.md`);
		await writeFile(file, body.join('\n'));
		files.push(path.relative(docsDir, file));
	}
	await writeFile(path.join(endpointsDir, '.gitignore'), '# Generated by scripts/generate-api-reference.mjs\n*\n!.gitignore\n');
	return files;
}

/* ---------------------------------------------------------------------------
 * Reference catalogue pages
 * ------------------------------------------------------------------------ */

function page({ title, description, order, keywords = [], body }) {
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

function generateReferencePages() {
	const pages = {};

	// Devices
	{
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
		pages['devices.md'] = page({ title: 'Device presets', description: 'Every built-in device preset with viewport, scale factor, touch support and user agent.', order: 10, keywords: ['devices', 'emulation', 'viewport', 'user agent', 'mobile'], body });
	}

	// Network presets
	{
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
		pages['network-presets.md'] = page({ title: 'Network presets', description: 'Bandwidth and latency presets for network throttling.', order: 11, keywords: ['network', 'throttling', '3g', '4g', 'offline', 'latency'], body });
	}

	// Block presets
	{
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
		pages['block-presets.md'] = page({ title: 'Block presets', description: 'The named sets of requests that blockPresets stops: fast-text and no-trackers, with the hosts of the list.', order: 22, keywords: ['block presets', 'blockPresets', 'fast-text', 'no-trackers', 'ads', 'analytics', 'trackers'], body });
	}

	// Actions
	{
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
		pages['actions.md'] = page({ title: 'Automation steps', description: 'Every step type of the automation language with its parameters and result.', order: 12, keywords: ['automation', 'steps', 'script', 'actions', 'dsl'], body });
	}

	// Error codes
	{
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
		pages['error-codes.md'] = page({ title: 'Error codes', description: 'Stable machine readable error codes and the HTTP statuses they map to.', order: 13, keywords: ['errors', 'problem details', 'rfc 9457', 'status codes'], body });
	}

	// Configuration
	{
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
		pages['configuration.md'] = page({ title: 'Configuration reference', description: 'Every configuration key with its environment variable, flag, type, default and meaning.', order: 1, keywords: ['configuration', 'settings', 'environment variables', 'flags', 'yaml'], body });
	}

	// Metrics
	{
		const body = [
			'The `/metrics` endpoint exposes the following series in Prometheus text format. `metrics.path` changes the path and `GET /api/v1/admin/metrics` serves the same output behind the admin key when the public endpoint is disabled.',
			'',
			'| Metric | Type | Labels | Description |',
			'| --- | --- | --- | --- |',
			...ref.metrics.map((m) => `| ${code(m.name)} | ${m.type} | ${(m.labels ?? []).map(code).join(', ') || '—'} | ${cell(md(m.help))} |`),
			'',
			'Histograms use the buckets 5 ms, 10 ms, 25 ms, 50 ms, 100 ms, 250 ms, 500 ms, 1 s, 2.5 s, 5 s, 10 s, 30 s and 60 s. See [Observability](/operations/observability/) for alerting suggestions and a Grafana starting point.',
		];
		pages['metrics.md'] = page({ title: 'Metrics', description: 'Prometheus metrics exposed by the server.', order: 14, keywords: ['metrics', 'prometheus', 'observability', 'monitoring'], body });
	}

	// Headers
	{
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
		pages['headers.md'] = page({ title: 'Response headers', description: 'Custom and security headers returned by the API.', order: 15, keywords: ['headers', 'x-request-id', 'security headers'], body });
	}

	// Keys
	{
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
		pages['keys.md'] = page({ title: 'Key names', description: 'Keyboard key names and modifier syntax for press and keyboard actions.', order: 16, keywords: ['keyboard', 'keys', 'press', 'shortcuts'], body });
	}

	// Paper formats
	{
		const body = [
			'Paper formats accepted by the `format` field of PDF requests. Custom sizes can be given with `width` and `height` (in inches, or with units such as `210mm`). `landscape: true` swaps the dimensions.',
			'',
			'| Format | Inches | Millimetres |',
			'| --- | --- | --- |',
			...ref.paperFormats.map((p) => `| ${code(p.name)} | ${p.widthInches} × ${p.heightInches} | ${p.widthMm} × ${p.heightMm} |`),
		];
		pages['paper-formats.md'] = page({ title: 'Paper formats', description: 'Paper sizes for PDF generation.', order: 17, keywords: ['pdf', 'paper', 'a4', 'letter'], body });
	}

	// Permissions
	{
		const body = [
			'Permissions that can be granted to a page or session with `permissions` in emulation options, the `permissions` step or `PUT …/permissions`. Granting a permission answers the browser prompt automatically; denied permissions reject.',
			'',
			ref.permissions.map(code).join(' · '),
			'',
			'```json',
			JSON.stringify({ url: 'https://example.com', permissions: ['geolocation', 'notifications'], geolocation: { latitude: 48.8566, longitude: 2.3522 } }, null, 2),
			'```',
		];
		pages['permissions.md'] = page({ title: 'Permissions', description: 'Browser permissions that can be granted to pages.', order: 18, keywords: ['permissions', 'geolocation', 'notifications', 'camera'], body });
	}

	// Resource types & error reasons
	{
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
		pages['resource-types.md'] = page({ title: 'Resource types and error reasons', description: 'Request resource types and network error reasons used by interception rules.', order: 19, keywords: ['resource types', 'interception', 'block', 'error reasons'], body });
	}

	// Wait strategies
	{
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
		pages['wait-strategies.md'] = page({ title: 'Wait strategies', description: 'Lifecycle events that complete a navigation.', order: 20, keywords: ['waitUntil', 'load', 'networkidle', 'navigation'], body });
	}

	// Denied CDP methods
	{
		const body = [
			'Raw DevTools protocol access (`POST …/cdp` on pages and sessions) forwards any method to Chromium, except the ones below. They would break the isolation between sessions or the bookkeeping of the server. Set `security.disableRawCdp` to turn the endpoints off entirely.',
			'',
			'| Method | Reason |',
			'| --- | --- |',
			...Object.entries(ref.cdpDenied)
				.sort(([a], [b]) => a.localeCompare(b))
				.map(([m, r]) => `| ${code(m)} | ${cell(md(r))} |`),
		];
		pages['cdp-denied.md'] = page({ title: 'Refused DevTools methods', description: 'DevTools protocol methods rejected by the raw CDP endpoints.', order: 21, keywords: ['cdp', 'devtools protocol', 'raw', 'security'], body });
	}

	return pages;
}

function fmtBps(bytesPerSecond) {
	if (!bytesPerSecond || bytesPerSecond < 0) return 'unlimited';
	const bits = bytesPerSecond * 8;
	if (bits >= 1_000_000) return `${(bits / 1_000_000).toFixed(bits % 1_000_000 ? 1 : 0)} Mbit/s`;
	return `${Math.round(bits / 1000)} kbit/s`;
}

async function generateReference() {
	await mkdir(referenceDir, { recursive: true });
	const pages = generateReferencePages();
	const names = Object.keys(pages).sort();
	await Promise.all(names.map((n) => writeFile(path.join(referenceDir, n), pages[n])));
	await writeFile(path.join(referenceDir, '.gitignore'), ['# Generated by scripts/generate-api-reference.mjs', ...names, ''].join('\n'));
	return names.map((n) => path.relative(docsDir, path.join(referenceDir, n)));
}

/* ---------------------------------------------------------------------------
 * Project pages mirrored from the repository root
 * ------------------------------------------------------------------------ */

const PROJECT_FILES = [
	{ source: 'CHANGELOG.md', file: 'changelog.md', title: 'Changelog', description: 'Notable changes in every release of Surfmonkey.', order: 10, keywords: ['changelog', 'releases', 'versions'] },
	{ source: 'CONTRIBUTING.md', file: 'contributing.md', title: 'Contributing', description: 'How to set up a development environment, the commit conventions and what a good pull request looks like.', order: 1, keywords: ['contributing', 'pull request', 'commit conventions'] },
	{ source: 'SECURITY.md', file: 'security.md', title: 'Security policy', description: 'How to report vulnerabilities, what is in scope and the hardening checklist.', order: 20, keywords: ['security policy', 'vulnerability', 'disclosure'] },
	{ source: 'CODE_OF_CONDUCT.md', file: 'code-of-conduct.md', title: 'Code of conduct', description: 'Standards for participating in the Surfmonkey community.', order: 30, keywords: ['code of conduct', 'community'] },
	{ source: 'LICENSE', file: 'license.md', title: 'License', description: 'Surfmonkey is released under the MIT License.', order: 40, keywords: ['license', 'mit'] },
	{ source: 'ROADMAP.md', file: 'roadmap.md', title: 'Roadmap', description: 'Known rough edges, planned features and improvements across the engine, API, security, operations, packaging, tooling, tests and documentation, with priorities and suggested milestones.', order: 5, keywords: ['roadmap', 'backlog', 'planned features', 'known issues', 'milestones'] },
	// Derived from the changelog rather than mirrored: scripts/whats-new.mjs turns its highlights into a page.
	{ source: 'CHANGELOG.md', file: 'whats-new.md', title: "What's new", description: 'The highlights of each Surfmonkey release, with a link to everything that changed.', order: 9, keywords: ["what's new", 'release notes', 'highlights', 'new features'], derive: whatsNew },
];

const LINK_REWRITES = [
	[/\(CONTRIBUTING\.md\)/g, '(/project/contributing/)'],
	[/\(SECURITY\.md\)/g, '(/project/security/)'],
	[/\(CHANGELOG\.md\)/g, '(/project/changelog/)'],
	[/\(CODE_OF_CONDUCT\.md\)/g, '(/project/code-of-conduct/)'],
	[/\(LICENSE\)/g, '(/project/license/)'],
	[/\(README\.md\)/g, '(https://github.com/newfoundcodes/surfmonkey#readme)'],
	[/\(ROADMAP\.md\)/g, '(/project/roadmap/)'],
	[/\(docs\/src\/content\/docs\/([^)#]+)\.md(#[^)]*)?\)/g, '(/$1/$2)'],
	[/\(docs\/adr\/README\.md\)/g, '(/concepts/decisions/)'],
	[/\(docs\/adr\/(\d{4}-[a-z0-9-]+)\.md(#[^)]*)?\)/g, '(/concepts/decisions/$1/$2)'],
];

async function generateProject() {
	await mkdir(projectDir, { recursive: true });
	const names = [];
	for (const entry of PROJECT_FILES) {
		let text;
		try {
			text = await readFile(path.join(repoRoot, entry.source), 'utf8');
		} catch {
			console.warn(`[generate] ${entry.source} not found, skipping`);
			continue;
		}
		let body;
		let note = `This page mirrors [\`${entry.source}\`](${REPOSITORY}/blob/main/${entry.source}) in the repository and is regenerated on every build.`;
		if (entry.derive) {
			const page = entry.derive(text);
			for (const warning of page.warnings) console.warn(`[generate] ${entry.source}: ${warning}`);
			if (page.problems.length > 0) {
				throw new Error(`${entry.source} cannot be turned into ${entry.file}:\n- ${page.problems.join('\n- ')}`);
			}
			text = page.body;
			note = `This page is generated from [\`${entry.source}\`](${REPOSITORY}/blob/main/${entry.source}) on every build: a release's highlights are the \`### Highlights\` list at the top of its section. [How to write them](/project/release-process/#highlights).`;
		} else {
			// Drop the first level-one heading; the page title replaces it.
			text = text.replace(/^# .*\r?\n+/, '');
		}
		for (const [re, to] of LINK_REWRITES) text = text.replace(re, to);
		if (entry.source === 'LICENSE') {
			body = ['```text', text.trim(), '```'];
		} else {
			body = [text.trim()];
		}
		// A copy has no file of its own in the repository: its edit link goes to the file that it is made from.
		const content = [
			'---',
			`title: ${yaml(entry.title)}`,
			`description: ${yaml(entry.description)}`,
			`sidebar:\n  order: ${entry.order}`,
			`editUrl: ${yaml(`${REPOSITORY}/edit/main/${entry.source}`)}`,
			`keywords: [${entry.keywords.map((k) => yaml(k)).join(', ')}]`,
			'---',
			'',
			`:::note[Source]`,
			note,
			':::',
			'',
			...body,
			'',
		].join('\n');
		await writeFile(path.join(projectDir, entry.file), content);
		names.push(entry.file);
	}
	await writeFile(path.join(projectDir, '.gitignore'), ['# Generated by scripts/generate-api-reference.mjs', ...names, ''].join('\n'));
	return names;
}

/* ---------------------------------------------------------------------------
 * Raster assets
 * ------------------------------------------------------------------------ */

// The icon of Surfmonkey is one picture, src/assets/icon.png, with the same picture as vector paths in src/assets/logo.svg
// (scripts/icons.mjs says how the two are kept together). The PNGs below are made from the picture, and the card draws the
// vector one beside the name.
const iconFile = path.join(root, 'src', 'assets', 'icon.png');
const logoFile = path.join(root, 'src', 'assets', 'logo.svg');

// `logo` is what is inside the <svg> of logo.svg: the tile and the monkey, in a 1024 by 1024 box.
const ogSvg = (operations, logo) => `<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="630" viewBox="0 0 1200 630">
  <defs>
    <radialGradient id="glow" cx="50%" cy="0%" r="80%">
      <stop offset="0%" stop-color="#5E6AD2" stop-opacity="0.55"/>
      <stop offset="60%" stop-color="#5E6AD2" stop-opacity="0"/>
    </radialGradient>
    <pattern id="grid" width="48" height="48" patternUnits="userSpaceOnUse">
      <path d="M48 0H0V48" fill="none" stroke="rgba(255,255,255,0.05)" stroke-width="1"/>
    </pattern>
    <linearGradient id="text" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#ffffff"/>
      <stop offset="100%" stop-color="#c7c9d1"/>
    </linearGradient>
  </defs>
  <rect width="1200" height="630" fill="#08090a"/>
  <rect width="1200" height="630" fill="url(#grid)"/>
  <rect width="1200" height="630" fill="url(#glow)"/>
  <svg x="80" y="84" width="72" height="72" viewBox="0 0 1024 1024">${logo}</svg>
  <text x="172" y="134" font-family="Inter, -apple-system, Segoe UI, Helvetica, Arial, sans-serif" font-size="40" font-weight="650" fill="#f7f8f8" letter-spacing="-1.2">Surfmonkey</text>
  <text x="80" y="300" font-family="Inter, -apple-system, Segoe UI, Helvetica, Arial, sans-serif" font-size="84" font-weight="700" fill="url(#text)" letter-spacing="-3.5">Headless Chromium,</text>
  <text x="80" y="392" font-family="Inter, -apple-system, Segoe UI, Helvetica, Arial, sans-serif" font-size="84" font-weight="700" fill="url(#text)" letter-spacing="-3.5">as an HTTP API.</text>
  <text x="80" y="460" font-family="Inter, -apple-system, Segoe UI, Helvetica, Arial, sans-serif" font-size="28" fill="#8a8f98" letter-spacing="-0.4">Screenshots · PDFs · scraping · emulation · sessions · interception · automation</text>
  <g transform="translate(80 520)" font-family="JetBrains Mono, SFMono-Regular, Menlo, monospace" font-size="22">
    <rect width="1040" height="56" rx="12" fill="#101114" stroke="rgba(255,255,255,0.1)"/>
    <text x="22" y="36" fill="#62666d">$</text>
    <text x="48" y="36" fill="#d0d6e0">curl -o shot.png 'localhost:9876/api/v1/screenshot?url=https://example.com&amp;fullPage=true'</text>
  </g>
  <g transform="translate(940 92)" font-family="Inter, -apple-system, Segoe UI, Helvetica, Arial, sans-serif">
    <rect width="180" height="40" rx="20" fill="rgba(94,106,210,0.18)" stroke="rgba(94,106,210,0.5)"/>
    <text x="90" y="26" text-anchor="middle" font-size="17" font-weight="600" fill="#b4b8ff">${operations} endpoints</text>
  </g>
</svg>`;

async function generateAssets() {
	let sharp;
	try {
		sharp = (await import('sharp')).default;
	} catch {
		console.warn('[generate] sharp is not available, skipping PNG assets');
		return [];
	}
	const operations = Object.values(spec.paths).reduce((n, item) => n + METHODS.filter((m) => item[m]).length, 0);
	const logo = (await readFile(logoFile, 'utf8')).replace(/^[\s\S]*?<svg\b[^>]*>/, '').replace(/<\/svg>\s*$/, '');
	// The colour of the tile: the picture is a rounded square of one colour with a monkey in it, so a pixel at the middle of
	// its top edge, just inside, is the tile.
	const { data } = await sharp(iconFile).extract({ left: 512, top: 8, width: 1, height: 1 }).removeAlpha().raw().toBuffer({ resolveWithObject: true });
	const tile = { r: data[0], g: data[1], b: data[2] };
	const square = (size) => sharp(iconFile).resize(size, size, { fit: 'fill', kernel: 'lanczos3' });
	const jobs = [
		// iOS rounds the corners itself and paints what is transparent black, so its icon has the tile to the very edge.
		['apple-touch-icon.png', () => square(180).flatten({ background: tile })],
		['icon-192.png', () => square(192)],
		['icon-512.png', () => square(512)],
		// A launcher cuts a maskable icon to a shape of its own, a circle at the smallest: the tile runs to the edge and the
		// picture stays inside the middle 80 % of it, which the cut does not reach.
		[
			'icon-maskable-512.png',
			async () =>
				sharp({ create: { width: 512, height: 512, channels: 3, background: tile } }).composite([
					{ input: await square(410).png().toBuffer(), gravity: 'centre' },
				]),
		],
		// The card is 1200 by 630, which is the size that the head of every page says it is; an SVG is drawn at 72 dpi as sized.
		['og.png', () => sharp(Buffer.from(ogSvg(operations, logo)), { density: 72 })],
	];
	const written = [];
	for (const [name, make] of jobs) {
		await (await make()).png({ compressionLevel: 9 }).toFile(path.join(publicDir, name));
		written.push(`public/${name}`);
	}
	await writeFile(
		path.join(publicDir, '.gitignore'),
		['# Generated by scripts/generate-api-reference.mjs', ...jobs.map(([n]) => n), ''].join('\n'),
	);
	return written;
}

/* ---------------------------------------------------------------------------
 * Main
 * ------------------------------------------------------------------------ */

const endpointFiles = await generateEndpoints();
const referenceFiles = await generateReference();
const projectFiles = await generateProject();
const assets = await generateAssets();
console.log(`[generate] ${endpointFiles.length} endpoint pages, ${referenceFiles.length} reference pages, ${projectFiles.length} project pages, ${assets.length} assets`);
