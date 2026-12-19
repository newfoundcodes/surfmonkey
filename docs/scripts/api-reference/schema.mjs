/**
 * What the pages say about a JSON schema of the OpenAPI document: the name of a schema that a field refers to, the label
 * of its type, its constraints, the table of its properties, the schemas that it needs and an example of it.
 */
import { cell, code, md, slugify } from './markdown.mjs';

/** Links a schema name: Problem has its own page, everything else is on the current page. */
export const schemaLink = (name) => (name === 'Problem' ? `[Problem](/api/errors/)` : `[${name}](#schema-${slugify(name)})`);

export const refName = (r) => (typeof r === 'string' ? r.split('/').pop() : undefined);

/** Returns the schema name referenced (directly or via a documented allOf wrapper). */
export function referenced(schema) {
	if (!schema) return undefined;
	if (schema.$ref) return refName(schema.$ref);
	if (schema.allOf?.length === 1 && schema.allOf[0].$ref) return refName(schema.allOf[0].$ref);
	if (schema.items) return referenced(schema.items);
	if (schema.additionalProperties && typeof schema.additionalProperties === 'object') return referenced(schema.additionalProperties);
	return undefined;
}

export function typeLabel(schema, links = true) {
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

export function constraints(schema) {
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

/**
 * The functions that need the schemas of the document to follow a reference: `resolve` turns a reference into its schema,
 * `propertiesTable` writes the properties of one as a table, `collectRefs` finds every schema that a schema needs, and
 * `exampleFor` makes an example of one.
 */
export function schemaTools(schemas) {
	function resolve(schema) {
		if (!schema) return schema;
		if (schema.$ref) return { ...schemas[refName(schema.$ref)], __name: refName(schema.$ref) };
		if (schema.allOf && schema.allOf.length === 1 && schema.allOf[0].$ref) {
			const base = schemas[refName(schema.allOf[0].$ref)];
			return { ...base, ...schema, allOf: undefined, __name: refName(schema.allOf[0].$ref) };
		}
		return schema;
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

	return { resolve, propertiesTable, collectRefs, exampleFor };
}
