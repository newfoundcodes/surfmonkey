import assert from 'node:assert/strict';
import http from 'node:http';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { gunzipSync } from 'node:zlib';
import { NO_RELEASES_MANIFEST, contentType, resolveInside, serve } from './serve.mjs';

test('an address is a file inside the directory, or nothing', () => {
  const root = path.resolve('/srv/site');
  assert.equal(resolveInside(root, '/'), root);
  assert.equal(resolveInside(root, '/a/b.html'), path.join(root, 'a', 'b.html'));
  assert.equal(resolveInside(root, '//a///b/'), path.join(root, 'a', 'b'));
  assert.equal(resolveInside(root, '/a/%C3%A9.html'), path.join(root, 'a', 'é.html'));
  for (const bad of ['/../x', '/a/../../x', '/%2e%2e/x', '/a/%2E%2E/x', '/x%00.html', '/a\\..\\x', '/%zz', '/%E0%A4%A']) {
    assert.equal(resolveInside(root, bad), null, bad);
  }
});

test('the type of a file comes from its extension, and what is not known is binary', () => {
  assert.equal(contentType('a/index.html'), 'text/html; charset=utf-8');
  assert.equal(contentType('x.WOFF2'), 'font/woff2');
  assert.equal(contentType('x.svg'), 'image/svg+xml');
  assert.equal(contentType('x.unknown'), 'application/octet-stream');
});

function get(base, target, headers = {}, method = 'GET') {
  return new Promise((resolve, reject) => {
    const url = new URL(base);
    const req = http.request({ host: url.hostname, port: url.port, path: target, method, headers }, (res) => {
      const chunks = [];
      res.on('data', (c) => chunks.push(c));
      res.on('end', () => resolve({ status: res.statusCode, headers: res.headers, body: Buffer.concat(chunks) }));
    });
    req.on('error', reject);
    req.end();
  });
}

async function withSite(fn) {
  const parent = mkdtempSync(path.join(os.tmpdir(), 'sitecheck-serve-'));
  const root = path.join(parent, 'dist');
  mkdirSync(path.join(root, 'guides', 'pdf'), { recursive: true });
  writeFileSync(path.join(root, 'index.html'), '<h1>home</h1>');
  writeFileSync(path.join(root, 'guides', 'pdf', 'index.html'), '<h1>pdf</h1>');
  writeFileSync(path.join(root, '404.html'), '<h1>not found</h1>');
  writeFileSync(path.join(root, 'site.css'), 'body { color: black; }\n'.repeat(100));
  writeFileSync(path.join(parent, 'secret.txt'), 'outside');
  const site = await serve(root);
  try {
    await fn(site.url);
  } finally {
    await site.close();
    rmSync(parent, { recursive: true, force: true });
  }
}

test('a directory is its index, and its address without the slash is sent to the one with it', async () => {
  await withSite(async (base) => {
    const home = await get(base, '/');
    assert.equal(home.status, 200);
    assert.match(home.headers['content-type'], /text\/html/);
    assert.equal(home.body.toString(), '<h1>home</h1>');
    assert.equal((await get(base, '/guides/pdf/')).body.toString(), '<h1>pdf</h1>');
    const moved = await get(base, '/guides/pdf?x=1');
    assert.equal(moved.status, 301);
    assert.equal(moved.headers.location, '/guides/pdf/?x=1');
  });
});

test('a page that is not there is the 404 page, with the status 404', async () => {
  await withSite(async (base) => {
    const res = await get(base, '/nope/');
    assert.equal(res.status, 404);
    assert.equal(res.body.toString(), '<h1>not found</h1>');
  });
});

test('nothing outside the directory is served, however the address climbs', async () => {
  await withSite(async (base) => {
    for (const target of ['/../secret.txt', '/%2e%2e/secret.txt', '/guides/../../secret.txt', '/..%2fsecret.txt', '/%2e%2e%2fsecret.txt']) {
      const res = await get(base, target);
      assert.notEqual(res.body.toString(), 'outside', target);
      assert.ok([400, 404].includes(res.status), `${target} -> ${res.status}`);
    }
  });
});

test('text is compressed for a client that accepts it, and only for that one', async () => {
  await withSite(async (base) => {
    const plain = await get(base, '/site.css');
    assert.equal(plain.headers['content-encoding'], undefined);
    const packed = await get(base, '/site.css', { 'Accept-Encoding': 'gzip, br' });
    assert.equal(packed.headers['content-encoding'], 'gzip');
    assert.equal(packed.headers.vary, 'Accept-Encoding');
    assert.ok(packed.body.length < plain.body.length / 4);
    assert.equal(gunzipSync(packed.body).toString(), plain.body.toString());
    assert.equal(Number(packed.headers['content-length']), packed.body.length);
  });
});

test('only GET and HEAD are answered, and HEAD has no body', async () => {
  await withSite(async (base) => {
    assert.equal((await get(base, '/', {}, 'POST')).status, 405);
    const head = await get(base, '/', {}, 'HEAD');
    assert.equal(head.status, 200);
    assert.equal(head.body.length, 0);
    assert.equal(Number(head.headers['content-length']), '<h1>home</h1>'.length);
  });
});

test('a build that has no versions.json is answered with the manifest of a site with no release, and its own file wins', async () => {
  await withSite(async (base) => {
    const res = await get(base, '/versions.json');
    assert.equal(res.status, 200);
    assert.match(res.headers['content-type'], /^application\/json/);
    assert.equal(res.body.toString(), NO_RELEASES_MANIFEST);
    assert.deepEqual(JSON.parse(NO_RELEASES_MANIFEST), { schema: 1, versions: [{ id: 'next', kind: 'development', path: '/' }] });
    assert.equal((await get(base, '/versions.json', {}, 'HEAD')).status, 200);
    assert.equal((await get(base, '/v1/versions.json')).status, 404, 'only the one of the root is stood in for');
  });

  const parent = mkdtempSync(path.join(os.tmpdir(), 'sitecheck-serve-'));
  try {
    writeFileSync(path.join(parent, 'index.html'), '<h1>home</h1>');
    writeFileSync(path.join(parent, 'versions.json'), '{"schema":1,"latest":"v1","versions":[]}\n');
    const site = await serve(parent);
    try {
      const res = await get(site.url, '/versions.json');
      assert.equal(res.status, 200);
      assert.equal(JSON.parse(res.body.toString()).latest, 'v1');
    } finally {
      await site.close();
    }
  } finally {
    rmSync(parent, { recursive: true, force: true });
  }
});
