import assert from 'node:assert/strict';
import test from 'node:test';
import { constraints, refName, referenced, schemaLink, schemaTools, typeLabel } from './schema.mjs';

const ref = (name) => ({ $ref: `#/components/schemas/${name}` });

test('schemaLink links a schema on the page, and Problem to its own page', () => {
  assert.equal(schemaLink('ScreenshotRequest'), '[ScreenshotRequest](#schema-screenshotrequest)');
  assert.equal(schemaLink('Problem'), '[Problem](/api/errors/)');
});

test('refName is the last part of a reference', () => {
  assert.equal(refName('#/components/schemas/Foo'), 'Foo');
  assert.equal(refName(undefined), undefined);
  assert.equal(refName({ $ref: 'x' }), undefined);
});

test('referenced finds the schema that a field is of, through arrays, maps and documented wrappers', () => {
  assert.equal(referenced(ref('A')), 'A');
  assert.equal(referenced({ allOf: [ref('B')], description: 'A documented field.' }), 'B');
  assert.equal(referenced({ type: 'array', items: ref('C') }), 'C');
  assert.equal(referenced({ type: 'object', additionalProperties: ref('D') }), 'D');
  assert.equal(referenced({ type: 'array', items: { type: 'array', items: ref('E') } }), 'E');
  assert.equal(referenced({ allOf: [ref('X'), ref('Y')] }), undefined, 'a wrapper of two schemas is not one of them');
  assert.equal(referenced({ type: 'string' }), undefined);
  assert.equal(referenced(undefined), undefined);
});

test('typeLabel names a type the way the tables show it', () => {
  assert.equal(typeLabel(undefined), 'any');
  assert.equal(typeLabel({ type: 'string' }), 'string');
  assert.equal(typeLabel({}), 'any');
  assert.equal(typeLabel({ type: 'integer', format: 'int64' }), 'integer', 'a width of a number is not worth a word');
  assert.equal(typeLabel({ type: 'number', format: 'double' }), 'number');
  assert.equal(typeLabel({ type: 'string', format: 'date-time' }), 'string (date-time)');
  assert.equal(typeLabel({ type: 'string', contentEncoding: 'base64' }), 'string (base64)');
  assert.equal(typeLabel({ type: ['string', 'null'] }), 'string \\| null', 'a pipe must not end the cell');
  assert.equal(typeLabel({ type: 'object' }), 'object');
  assert.equal(typeLabel({ type: 'object', additionalProperties: { type: 'string' } }), 'map of string → string');
  assert.equal(typeLabel({ type: 'array', items: { type: 'integer' } }), 'array of integer');
  assert.equal(typeLabel({ type: 'array' }), 'array of any');
});

test('typeLabel links a schema, unless it is asked not to', () => {
  assert.equal(typeLabel(ref('Cookie')), '[Cookie](#schema-cookie)');
  assert.equal(typeLabel(ref('Cookie'), false), 'Cookie');
  assert.equal(typeLabel({ allOf: [ref('Cookie')], description: 'x' }), '[Cookie](#schema-cookie)');
  assert.equal(typeLabel({ type: 'array', items: ref('Cookie') }), 'array of [Cookie](#schema-cookie)');
  assert.equal(typeLabel({ type: 'object', additionalProperties: ref('Cookie') }, false), 'map of string → Cookie');
  assert.equal(typeLabel(ref('Problem')), '[Problem](/api/errors/)');
});

test('constraints list what limits a value, in one order', () => {
  assert.equal(constraints({}), '');
  assert.equal(constraints({ enum: ['a', 'b'] }), 'one of `a`, `b`');
  assert.equal(constraints({ default: 30 }), 'default `30`');
  assert.equal(constraints({ default: false }), 'default `false`');
  assert.equal(constraints({ default: 'x' }), 'default `"x"`');
  assert.equal(constraints({ example: 'a|b' }), 'e.g. `"a|b"`');
  assert.equal(
    constraints({ example: 1, pattern: '^a+$', maxLength: 9, minLength: 2, maximum: 100, minimum: 1, default: 5, enum: [1, 5] }),
    'one of `1`, `5`; default `5`; min 1; max 100; min length 2; max length 9; pattern `^a+$`; e.g. `1`',
  );
  assert.equal(constraints({ minimum: 0 }), 'min 0', 'zero is a limit');
});

const schemas = {
  Page: {
    type: 'object',
    description: 'A page.',
    required: ['id'],
    properties: {
      id: { type: 'string', description: 'Identifier | of a page.', example: 'p1' },
      url: { type: 'string', format: 'uri' },
      cookies: { type: 'array', items: ref('Cookie') },
      meta: { type: 'object', additionalProperties: { type: 'string' } },
      mode: { type: 'string', enum: ['a', 'b'], default: 'a' },
    },
  },
  Cookie: { type: 'object', properties: { name: { type: 'string', description: 'Use <name> and {braces}.' }, parent: ref('Page') } },
  Empty: { type: 'object' },
  Described: { type: 'object', description: 'Free text <here>.' },
  Bag: { type: 'object', additionalProperties: ref('Cookie') },
  Wrapped: { allOf: [ref('Cookie')], description: 'Wrapped.' },
};
const tools = schemaTools(schemas);

test('resolve follows a reference and a documented wrapper, and names what it found', () => {
  assert.deepEqual(tools.resolve(ref('Empty')), { type: 'object', __name: 'Empty' });
  const wrapped = tools.resolve({ allOf: [ref('Cookie')], description: 'On the field.' });
  assert.equal(wrapped.__name, 'Cookie');
  assert.equal(wrapped.description, 'On the field.', 'the words of the field win over the words of the schema');
  assert.equal(wrapped.allOf, undefined);
  const inline = { type: 'string' };
  assert.equal(tools.resolve(inline), inline);
  assert.equal(tools.resolve(undefined), undefined);
});

test('propertiesTable writes one row for each property, with what a reader needs', () => {
  const seen = new Set();
  const table = tools.propertiesTable(ref('Page'), seen);
  assert.equal(
    table,
    [
      '| Field | Type | Description |',
      '| --- | --- | --- |',
      '| `id` <span class="sm-required" title="required">required</span> | <span class="sm-type">string</span> | Identifier \\| of a page. — e.g. `"p1"` |',
      '| `url` | <span class="sm-type">string (uri)</span> |  |',
      '| `cookies` | <span class="sm-type">array of [Cookie](#schema-cookie)</span> |  |',
      '| `meta` | <span class="sm-type">map of string → string</span> |  |',
      '| `mode` | <span class="sm-type">string</span> | one of `a`, `b`; default `"a"` |',
      '',
    ].join('\n'),
  );
  assert.deepEqual([...seen], ['Cookie'], 'the schemas that the table links are the ones it reports');
});

test('propertiesTable escapes what a description holds', () => {
  const table = tools.propertiesTable(ref('Cookie'), new Set());
  assert.match(table, /Use &lt;name&gt; and &#123;braces&#125;\./);
});

test('propertiesTable says what is known of an object that has no properties', () => {
  assert.equal(tools.propertiesTable(ref('Empty'), new Set()), 'Free-form object.\n');
  assert.equal(tools.propertiesTable(ref('Described'), new Set()), 'Free text &lt;here&gt;.\n');
  assert.equal(tools.propertiesTable(ref('Bag'), new Set()), 'Object with arbitrary keys whose values are [Cookie](#schema-cookie).\n');
  assert.equal(tools.propertiesTable({ type: 'array', items: { type: 'string' } }, new Set()), 'Array of string.\n\n');
  assert.equal(tools.propertiesTable(undefined, new Set()), '');
});

test('propertiesTable of an array of inline objects writes the table of the object', () => {
  const table = tools.propertiesTable({ type: 'array', items: { type: 'object', properties: { n: { type: 'integer' } } } }, new Set());
  assert.match(table, /^Array of object\.\n\n\| Field \| Type \| Description \|/);
  assert.match(table, /\| `n` \| <span class="sm-type">integer<\/span> \|/);
});

test('propertiesTable puts the description of an inline object above its table, and of a referenced one nowhere', () => {
  const inline = { type: 'object', description: 'Inline <thing>.', properties: { a: { type: 'string' } } };
  assert.match(tools.propertiesTable(inline, new Set()), /^Inline &lt;thing&gt;\.\n\n\| Field/);
  assert.match(tools.propertiesTable(ref('Page'), new Set()), /^\| Field/, 'the page of a schema says its description once, not above every table');
});

test('collectRefs finds every schema that a schema needs, once, and stops at a cycle', () => {
  assert.deepEqual([...tools.collectRefs(ref('Page'))].sort(), ['Cookie', 'Page']);
  assert.deepEqual([...tools.collectRefs(ref('Bag'))].sort(), ['Bag', 'Cookie', 'Page']);
  assert.deepEqual([...tools.collectRefs({ oneOf: [ref('Empty')], not: ref('Described') })].sort(), ['Described', 'Empty']);
  assert.deepEqual([...tools.collectRefs({ properties: { a: { items: ref('Empty') } }, allOf: [{ anyOf: [ref('Wrapped')] }] })].sort(), ['Cookie', 'Empty', 'Page', 'Wrapped']);
  const into = new Set(['Empty']);
  assert.equal(tools.collectRefs(ref('Empty'), into), into, 'it adds to the set it is given');
  assert.deepEqual([...tools.collectRefs(undefined)], []);
});

test('exampleFor takes an example, then a default, then the first value, then makes one of the type', () => {
  const ex = tools.exampleFor;
  assert.equal(ex({ type: 'string', example: 'given', default: 'd', enum: ['e'] }), 'given');
  assert.equal(ex({ type: 'string', default: 'd', enum: ['e'] }), 'd');
  assert.equal(ex({ type: 'string', enum: ['e', 'f'] }), 'e');
  assert.equal(ex({ type: 'string' }), 'string');
  assert.equal(ex({ type: 'string', format: 'date-time' }), '2026-01-01T12:00:00Z');
  assert.equal(ex({ type: 'string', format: 'binary' }), 'iVBORw0KGgo...');
  assert.equal(ex({ type: 'string', contentEncoding: 'base64' }), 'iVBORw0KGgo...');
  assert.equal(ex({ type: 'integer' }), 0);
  assert.equal(ex({ type: 'number' }), 0);
  assert.equal(ex({ type: 'boolean' }), false);
  assert.equal(ex({ default: 0 }), 0, 'a default of zero is a default');
  assert.deepEqual(ex({ type: 'array', items: { type: 'integer' } }), [0]);
  assert.deepEqual(ex({ type: 'array' }), []);
  assert.deepEqual(ex({ type: 'object', additionalProperties: { type: 'string' } }), { key: 'string' });
  assert.deepEqual(ex({ type: 'object' }), {});
});

test('exampleFor follows references and leaves out what is too deep', () => {
  const page = tools.exampleFor(ref('Page'));
  // The page inside the cookie is four levels down, where an array or a map has nothing left to hold.
  const inner = { id: 'p1', url: 'string', cookies: [], meta: {}, mode: 'a' };
  assert.deepEqual(page, { id: 'p1', url: 'string', cookies: [{ name: 'string', parent: inner }], meta: { key: 'string' }, mode: 'a' });
  let deep = { type: 'string' };
  for (let i = 0; i < 7; i++) deep = { type: 'object', properties: { next: deep } };
  const out = tools.exampleFor(deep);
  assert.equal(JSON.stringify(out), '{"next":{"next":{"next":{"next":{}}}}}', 'four levels of next, and what is deeper is left out');
});
