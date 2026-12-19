/**
 * The pages of the API reference: one per tag of the OpenAPI document, with its operations, the schemas that they
 * use and an example of each. `endpointPages` writes them as Markdown from the document and does nothing else;
 * `generateEndpoints` puts them in the folder of the site.
 */
import { mkdir, rm, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { canTry } from '../playground-data.mjs';
import { cell, code, html, md, slugify, yaml } from './markdown.mjs';
import { constraints, refName, referenced, schemaLink, schemaTools, typeLabel } from './schema.mjs';

/** The HTTP methods of a path item that are operations. */
export const METHODS = ['get', 'post', 'put', 'patch', 'delete'];

/** How many operations the document has. */
export function countOperations(spec) {
	return Object.values(spec.paths).reduce((n, item) => n + METHODS.filter((m) => item[m]).length, 0);
}

/** What the pages of an operation need: the document, its schemas and responses, and the functions that read the schemas. */
export function context(spec) {
	const schemas = spec.components?.schemas ?? {};
	const responses = spec.components?.responses ?? {};
	return { spec, schemas, responses, ...schemaTools(schemas) };
}

export function endpointHtml(method, p) {
	const pathHtml = html(p).replace(/\{([^}]+)\}/g, '<span class="sm-path-param">{$1}</span>');
	return `<div class="sm-endpoint"><span class="sm-method sm-method-${method}">${method.toUpperCase()}</span><span>${pathHtml}</span></div>`;
}

export function curlFor({ exampleFor }, method, p, op) {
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

export function renderOperation(ctx, method, p, op) {
	const { spec, responses, propertiesTable, exampleFor } = ctx;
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
		out.push(curlFor(ctx, method, p, op));
		out.push('```');
		out.push('');
	}
	return { markdown: out.join('\n'), seen };
}

export function renderSchema(ctx, name) {
	const { schemas, propertiesTable } = ctx;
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

/** The page of each tag of the document, in the order of its tags: the name of its file without the extension, and its Markdown. */
export function endpointPages(ctx) {
	const { spec, schemas, collectRefs } = ctx;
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
	const pages = [];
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
			const r = renderOperation(ctx, method, p, op);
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
			for (const n of [...seen].sort()) body.push(renderSchema(ctx, n));
		}
		body.push('');
		pages.push({ slug, markdown: body.join('\n') });
	}
	return pages;
}

/** Writes the pages into the folder of the site and returns their paths, relative to the folder of the docs. */
export async function generateEndpoints(spec, { endpointsDir, docsDir }) {
	await rm(endpointsDir, { recursive: true, force: true });
	await mkdir(endpointsDir, { recursive: true });
	const files = [];
	for (const { slug, markdown } of endpointPages(context(spec))) {
		const file = path.join(endpointsDir, `${slug}.md`);
		await writeFile(file, markdown);
		files.push(path.relative(docsDir, file));
	}
	await writeFile(path.join(endpointsDir, '.gitignore'), '# Generated by scripts/generate-api-reference.mjs\n*\n!.gitignore\n');
	return files;
}
