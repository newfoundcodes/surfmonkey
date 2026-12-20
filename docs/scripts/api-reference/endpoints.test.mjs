import assert from 'node:assert/strict';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { context, countOperations, curlFor, endpointHtml, endpointPages, generateEndpoints, renderOperation, renderSchema } from './endpoints.mjs';

const ref = (kind, name) => ({ $ref: `#/components/${kind}/${name}` });

/** A small document with one of everything that a page of the reference has to say something about. */
const spec = {
  openapi: '3.1.0',
  security: [{ apiKey: [] }],
  tags: [{ name: 'Render', description: 'Render a page as a picture.' }, { name: 'Automate' }],
  paths: {
    '/api/v1/screenshot': {
      get: {
        tags: ['Render'],
        operationId: 'screenshotGet',
        summary: 'Take a screenshot',
        description: 'Takes a <picture> of {a page}.',
        'x-surfmonkey-browser-slot': true,
        parameters: [
          { name: 'url', in: 'query', required: true, description: 'The page.', schema: { type: 'string' }, example: 'https://example.com/a b' },
          { name: 'format', in: 'query', schema: { type: 'string', enum: ['png', 'jpeg'], default: 'png' } },
        ],
        responses: {
          200: { description: 'The picture.', content: { 'image/png': { schema: { type: 'string', format: 'binary' } } }, headers: { 'X-Request-ID': ref('headers', 'RequestID') } },
          400: ref('responses', 'BadRequest'),
          429: ref('responses', 'TooMany'),
        },
      },
      post: {
        tags: ['Render'],
        operationId: 'screenshotPost',
        summary: 'Take a screenshot from JSON',
        requestBody: { required: true, description: 'What to shoot.', content: { 'application/json': { schema: ref('schemas', 'ShotRequest') } } },
        responses: { 200: { description: 'The result.', content: { 'application/json': { schema: ref('schemas', 'Shot') } } } },
        'x-codeSamples': [
          { lang: 'shell', label: 'curl', source: "curl -X POST 'http://localhost:9876/api/v1/screenshot'" },
          { lang: 'python', source: 'print(1)' },
        ],
      },
    },
    '/healthz': {
      get: { tags: ['Render'], operationId: 'health', summary: 'Health check', security: [{}], responses: { 200: { description: 'Alive.' } } },
    },
    '/api/v1/admin/reload': {
      post: { tags: ['Render'], operationId: 'reload', summary: 'Reload', deprecated: true, security: [{ adminKey: [] }], responses: { 202: { description: 'Accepted.' } } },
    },
    '/api/v1/upload': {
      post: {
        tags: ['Render'],
        operationId: 'upload',
        summary: 'Upload a file',
        requestBody: { content: { 'multipart/form-data': { schema: { type: 'object', properties: { file: { type: 'string', format: 'binary' } } } } } },
        responses: { 200: { description: 'Stored.' } },
      },
    },
    '/api/v1/import': {
      post: {
        tags: ['Render'],
        operationId: 'import',
        summary: 'Import a HAR',
        requestBody: { content: { 'text/plain': { schema: { type: 'string', description: 'The file.' } } } },
        responses: { 200: { description: 'Done.' } },
      },
    },
    '/events': {
      get: { tags: ['Render'], operationId: 'events', summary: 'Stream events', 'x-surfmonkey-sse': true, responses: { 101: { description: 'Switching.' } } },
    },
    '/api/v1/automate': {
      post: { tags: ['Automate'], operationId: 'automate', summary: 'Run a script', responses: { 200: { description: 'Done.' } } },
    },
    '/api/v1/other': { get: { operationId: 'other', responses: { 200: { description: 'Fine.' } } } },
  },
  components: {
    schemas: {
      ShotRequest: { type: 'object', required: ['url'], properties: { url: { type: 'string', example: 'https://example.com' }, options: ref('schemas', 'ShotOptions') } },
      ShotOptions: { type: 'object', properties: { fullPage: { type: 'boolean' } } },
      Shot: { type: 'object', properties: { data: { type: 'string', contentEncoding: 'base64' }, problem: ref('schemas', 'Problem') } },
      Problem: { type: 'object', properties: { code: { type: 'string' } } },
      StepClickParams: { type: 'object', required: ['selector'], properties: { selector: { type: 'string' } } },
    },
    responses: {
      BadRequest: { description: 'The request is not valid. Fix it.', content: { 'application/problem+json': { schema: ref('schemas', 'Problem') } } },
      TooMany: { description: 'Too many requests. Wait.' },
    },
    headers: { RequestID: { description: 'The id of the request.' } },
  },
  'x-surfmonkey-actions': [{ type: 'click', paramsSchema: 'StepClickParams' }, { type: 'sleep' }],
};
const ctx = context(spec);
const op = (p, method) => spec.paths[p][method];
const render = (p, method) => renderOperation(ctx, method, p, op(p, method)).markdown;

test('countOperations counts what a path item has that is an operation', () => {
  assert.equal(countOperations(spec), 9);
  assert.equal(countOperations({ paths: { '/a': { get: {}, post: {}, parameters: [], summary: 'x' } } }), 2, 'parameters and a summary are not operations');
});

test('endpointHtml shows the method and marks the parameters of the path', () => {
  assert.equal(
    endpointHtml('get', '/pages/{pageId}'),
    '<div class="sm-endpoint"><span class="sm-method sm-method-get">GET</span><span>/pages/<span class="sm-path-param">{pageId}</span></span></div>',
  );
  assert.match(endpointHtml('post', '/a<b>'), /\/a&lt;b&gt;/, 'the path is text, not markup');
});

test('curlFor writes a command that works: the required query, the body, a file for what is binary', () => {
  const get = curlFor(ctx, 'get', '/api/v1/screenshot', op('/api/v1/screenshot', 'get'));
  assert.equal(get, "curl -X GET 'http://localhost:9876/api/v1/screenshot?url=https%3A%2F%2Fexample.com%2Fa%20b' \\\n  -o output.png");

  const post = curlFor(ctx, 'post', '/api/v1/screenshot', op('/api/v1/screenshot', 'post'));
  assert.match(post, /^curl -X POST 'http:\/\/localhost:9876\/api\/v1\/screenshot' \\\n  -H 'Content-Type: application\/json' \\\n  -d '\{\n    "url": "https:\/\/example.com",\n    "options": \{\n      "fullPage": false\n    \}\n  \}'$/);

  const quoted = { requestBody: { content: { 'application/json': { example: { text: "it's" } } } }, responses: {} };
  assert.match(curlFor(ctx, 'post', '/x', quoted), /"text": "it'\\''s"/, 'a quote in the body does not end the shell string');
});

test('curlFor names the file after what the response is', () => {
  const answer = (type) => ({ responses: { 200: { content: { [type]: {} } } } });
  assert.match(curlFor(ctx, 'get', '/x', answer('application/pdf')), /-o output\.pdf$/);
  assert.match(curlFor(ctx, 'get', '/x', answer('application/zip')), /-o output$/);
  assert.match(curlFor(ctx, 'get', '/x', answer('multipart/related; type="message/rfc822+mhtml"')), /-o output$/, 'mhtml');
  assert.doesNotMatch(curlFor(ctx, 'get', '/x', answer('application/json')), /-o /);
});

test('an operation opens with its summary, its address and what a caller needs to know about it', () => {
  const md = render('/api/v1/screenshot', 'get');
  assert.match(md, /^## Take a screenshot\n\n<div class="sm-endpoint">/);
  assert.match(md, /<div class="sm-tags"><span class="sm-tag">api key<\/span><span class="sm-tag sm-tag-accent">browser slot<\/span><span class="sm-tag">operationId: screenshotGet<\/span><\/div>/);
  assert.match(md, /\nTakes a &lt;picture&gt; of &#123;a page&#125;\.\n/, 'the description is escaped for MDX');
  assert.match(md, /<div class="sm-tryit not-content" data-operation="screenshotGet"><\/div>/);
});

test('the badges say who may call, and what the call costs', () => {
  assert.match(render('/healthz', 'get'), /<span class="sm-tag">no auth required<\/span>/);
  const reload = render('/api/v1/admin/reload', 'post');
  assert.match(reload, /<span class="sm-tag sm-tag-danger">admin key<\/span>/);
  assert.match(reload, /<span class="sm-tag sm-tag-warn">deprecated<\/span>/);
  assert.match(render('/events', 'get'), /<span class="sm-tag sm-tag-accent">server-sent events<\/span>/);
  assert.doesNotMatch(render('/healthz', 'get'), /browser slot|deprecated/);
});

test('a stream that switches protocols has no Try it panel, and an operation with no summary has its id for a heading', () => {
  assert.doesNotMatch(render('/events', 'get'), /sm-tryit/);
  assert.match(render('/api/v1/other', 'get'), /^## other\n/);
});

test('parameters are a table, with the ones that are required marked and the limits that apply', () => {
  const md = render('/api/v1/screenshot', 'get');
  assert.match(md, /### Parameters\n\n\| Name \| In \| Type \| Description \|\n\| --- \| --- \| --- \| --- \|\n/);
  assert.match(md, /\| `url` <span class="sm-required" title="required">required<\/span> \| query \| <span class="sm-type">string<\/span> \| The page\. — e\.g\. `"https:\/\/example\.com\/a b"` \|\n/);
  assert.match(md, /\| `format` \| query \| <span class="sm-type">string<\/span> \| one of `png`, `jpeg`; default `"png"` \|\n/);
});

test('a request body names its schema, tabulates it and shows an example', () => {
  const md = render('/api/v1/screenshot', 'post');
  assert.match(md, /### Request body\n\nWhat to shoot\.\n\nContent type `application\/json` — schema \[ShotRequest\]\(#schema-shotrequest\)\.\n\n\| Field \| Type \| Description \|/);
  assert.match(md, /\| `options` \| <span class="sm-type">\[ShotOptions\]\(#schema-shotoptions\)<\/span> \|/);
  assert.match(md, /<details class="sm-details"><summary>Example request body<\/summary>\n\n```json\n\{\n  "url": "https:\/\/example\.com",\n  "options": \{\n    "fullPage": false\n  \}\n\}\n```\n\n<\/details>/);
});

test('a body that is optional says so, and one that is not JSON says what it is', () => {
  assert.match(render('/api/v1/upload', 'post'), /### Request body \(optional\)\n\nContent type `multipart\/form-data`\.\n\n\| Field \| Type \| Description \|\n\| --- \| --- \| --- \|\n\| `file` \| <span class="sm-type">string \(binary\)<\/span> \|/);
  assert.match(render('/api/v1/import', 'post'), /Content type `text\/plain` — The file\.\./);
});

test('responses are a table, with the errors gathered in one sentence', () => {
  const md = render('/api/v1/screenshot', 'get');
  assert.match(md, /### Responses\n\n\| Status \| Description \| Content \|\n\| --- \| --- \| --- \|\n\| `200` \| The picture\. \| `image\/png` \(binary\) \|\n\n/);
  assert.match(md, /Errors are returned as `application\/problem\+json` \(\[Problem\]\(\/api\/errors\/\)\): `400` The request is not valid, `429` Too many requests\.\n/);
  assert.doesNotMatch(md, /\| `400` \|/, 'an error is not a row of the table');
});

test('the headers of an answer and the schema of its JSON are details that can be opened', () => {
  const md = render('/api/v1/screenshot', 'get');
  assert.match(md, /<details class="sm-details"><summary>Response headers<\/summary>\n\n\| Header \| Description \|\n\| --- \| --- \|\n\| `X-Request-ID` \| The id of the request\. \|\n\n<\/details>/);
  const post = render('/api/v1/screenshot', 'post');
  assert.match(post, /<details class="sm-details"><summary>Response schema: Shot<\/summary>\n\n\| Field \| Type \| Description \|/);
});

test('an example is what the operation says it is, or a command that works', () => {
  const post = render('/api/v1/screenshot', 'post');
  assert.match(post, /### Example\n\n```sh title="curl"\ncurl -X POST 'http:\/\/localhost:9876\/api\/v1\/screenshot'\n```\n\n```python title="python"\nprint\(1\)\n```\n/);
  const get = render('/api/v1/screenshot', 'get');
  assert.match(get, /### Example\n\n```sh title="curl"\ncurl -X GET 'http:\/\/localhost:9876\/api\/v1\/screenshot\?url=/);
});

test('an operation reports every schema that it needs, and those that these need in turn', () => {
  const { seen } = renderOperation(ctx, 'post', '/api/v1/screenshot', op('/api/v1/screenshot', 'post'));
  assert.deepEqual([...seen].sort(), ['Problem', 'Shot', 'ShotOptions', 'ShotRequest']);
  assert.deepEqual([...renderOperation(ctx, 'get', '/healthz', op('/healthz', 'get')).seen], []);
});

test('a short operation is written in full, so that a change of layout is seen', () => {
  assert.equal(
    render('/healthz', 'get'),
    [
      '## Health check',
      '',
      '<div class="sm-endpoint"><span class="sm-method sm-method-get">GET</span><span>/healthz</span></div>',
      '',
      '<div class="sm-tags"><span class="sm-tag">no auth required</span><span class="sm-tag">operationId: health</span></div>',
      '',
      '<div class="sm-tryit not-content" data-operation="health"></div>',
      '',
      '### Responses',
      '',
      '| Status | Description | Content |',
      '| --- | --- | --- |',
      '| `200` | Alive. | — |',
      '',
      '### Example',
      '',
      '```sh title="curl"',
      "curl -X GET 'http://localhost:9876/healthz'",
      '```',
      '',
    ].join('\n'),
  );
});

test('renderSchema is a heading with the anchor that the links of the page name, then the table', () => {
  assert.equal(renderSchema(ctx, 'Nothing'), '');
  const md = renderSchema(ctx, 'ShotOptions');
  assert.match(md, /^<h3 id="schema-shotoptions" class="sm-schema-title"><code>ShotOptions<\/code><\/h3>\n\n\| Field \| Type \| Description \|/);
});

test('the pages come in the order of the tags of the document, then the tags that it does not list', () => {
  const pages = endpointPages(ctx);
  assert.deepEqual(pages.map((p) => p.slug), ['render', 'automate', 'other']);
});

test('an operation with two tags is on the page of each', () => {
  const two = structuredClone(spec);
  two.paths['/healthz'].get.tags = ['Render', 'Automate'];
  const pages = Object.fromEntries(endpointPages(context(two)).map((p) => [p.slug, p.markdown]));
  assert.match(pages.render, /operationId: health<\/span>/);
  assert.match(pages.automate, /operationId: health<\/span>/);
  assert.match(pages.automate, /\n2 operations tagged \*\*Automate\*\*\./);
  assert.match(pages.render, /\n7 operations tagged \*\*Render\*\*\./, 'the tags that it had are not changed by it');
});

test('a page starts with the front matter that the site needs', () => {
  const [render, automate, other] = endpointPages(ctx);
  const front = render.markdown.split('---\n')[1];
  assert.match(front, /^title: "Render"\ndescription: "Render a page as a picture\."\nsidebar:\n  order: 1\n  badge:\n    text: "7"\n    variant: note\ngenerated: openapi\neditUrl: false\n/);
  assert.match(front, /keywords: \["rest api", "endpoint", "render", "screenshotget", "screenshotpost", "health", /);
  assert.match(front, /tableOfContents:\n  minHeadingLevel: 2\n  maxHeadingLevel: 2\n$/);
  assert.match(automate.markdown, /^---\ntitle: "Automate"\ndescription: "Automate endpoints of the Surfmonkey API\."\nsidebar:\n  order: 2\n/, 'a tag without a description gets one');
  assert.match(other.markdown, /^---\ntitle: "Other"/, 'an operation with no tag is on the page of Other');
});

test('a page lists its operations, each linked to its heading', () => {
  const md = endpointPages(ctx)[0].markdown;
  assert.match(md, /\n7 operations tagged \*\*Render\*\*\. This page is generated from \[`\/openapi\.json`\]\(\/openapi\.json\);/);
  assert.match(md, /\| Method \| Path \| Summary \|\n\| --- \| --- \| --- \|\n\| <span class="sm-method sm-method-get">GET<\/span> \| `\/api\/v1\/screenshot` \| \[Take a screenshot\]\(#take-a-screenshot\) \|\n/);
  assert.match(endpointPages(ctx)[1].markdown, /\n1 operation tagged \*\*Automate\*\*\./, 'one is not written as a plural');
});

test('a page ends with the schemas of its operations, in order, without the one that has a page of its own', () => {
  const md = endpointPages(ctx)[0].markdown;
  const schemas = md.slice(md.indexOf('\n## Schemas\n'));
  assert.match(schemas, /^\n## Schemas\n\nObject schemas referenced by the Render operations\./);
  const names = [...schemas.matchAll(/<h3 id="schema-([a-z]+)"/g)].map((m) => m[1]);
  assert.deepEqual(names, ['shot', 'shotoptions', 'shotrequest'], 'sorted, and without Problem');
  assert.equal(md.split('<h3 id="schema-problem"').length, 1);
  assert.doesNotMatch(endpointPages(ctx)[2].markdown, /## Schemas/, 'no schemas, no section');
});

test('the page of Automate also explains the parameters of the steps, which nothing there refers to', () => {
  const md = endpointPages(ctx)[1].markdown;
  assert.match(md, /\n## Schemas\n/);
  assert.match(md, /<h3 id="schema-stepclickparams" class="sm-schema-title"><code>StepClickParams<\/code><\/h3>/);
});

test('generateEndpoints writes a page for each tag, replaces what was there and keeps the folder out of git', async () => {
  const dir = mkdtempSync(path.join(os.tmpdir(), 'endpoints-test-'));
  try {
    const docsDir = path.join(dir, 'docs');
    const endpointsDir = path.join(docsDir, 'api', 'endpoints');
    mkdirSync(endpointsDir, { recursive: true });
    writeFileSync(path.join(endpointsDir, 'old-tag.md'), 'from an earlier run');
    const files = await generateEndpoints(spec, { endpointsDir, docsDir });
    assert.deepEqual(files, ['api/endpoints/render.md', 'api/endpoints/automate.md', 'api/endpoints/other.md']);
    assert.deepEqual(readdirSync(endpointsDir).sort(), ['.gitignore', 'automate.md', 'other.md', 'render.md']);
    assert.equal(existsSync(path.join(endpointsDir, 'old-tag.md')), false);
    assert.equal(readFileSync(path.join(endpointsDir, '.gitignore'), 'utf8'), '# Generated by scripts/generate-api-reference.mjs\n*\n!.gitignore\n');
    assert.equal(readFileSync(path.join(endpointsDir, 'render.md'), 'utf8'), endpointPages(ctx)[0].markdown);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
