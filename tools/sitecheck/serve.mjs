/**
 * A static server for the built documentation site, for the checks that open its pages in a browser.
 *
 * It answers the way the host of the site does, so that what a check measures is what a reader gets: a directory is
 * its index.html (and the address of a directory without its slash is sent to the one with it), a page that is not
 * there is 404.html with the status 404, text is compressed for the clients that accept it, and nothing outside the
 * directory is ever read.
 *
 *   node serve.mjs [dist] [port]
 */
import { createServer } from 'node:http';
import { readFile, stat } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { gzipSync } from 'node:zlib';

const TYPES = {
  '.html': 'text/html; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.mjs': 'text/javascript; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.map': 'application/json; charset=utf-8',
  '.txt': 'text/plain; charset=utf-8',
  '.md': 'text/markdown; charset=utf-8',
  '.xml': 'application/xml; charset=utf-8',
  '.yaml': 'text/yaml; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.webmanifest': 'application/manifest+json',
  '.png': 'image/png',
  '.jpg': 'image/jpeg',
  '.webp': 'image/webp',
  '.ico': 'image/x-icon',
  '.woff': 'font/woff',
  '.woff2': 'font/woff2',
  '.zip': 'application/zip',
};

const COMPRESSIBLE = /^(text\/|application\/(json|xml|manifest\+json)|image\/svg\+xml)/;

/**
 * versions.json of a site that has no release yet. The published site has one, written by `docsversions assemble` after the checks
 * that use this server, and every page of a site that is built for publishing asks for it. The build that is checked does not have it,
 * and a file that is not there is a 404 that the browser logs as an error, which fails Lighthouse for a page that is fine. tools/docsversions
 * holds this text to what the tool writes for a plan with no release.
 */
export const NO_RELEASES_MANIFEST = '{"schema":1,"versions":[{"id":"next","kind":"development","path":"/"}]}\n';

/** The content type of a file, by its extension. */
export const contentType = (file) => TYPES[path.extname(file).toLowerCase()] ?? 'application/octet-stream';

/**
 * The file that an address names inside root, or null when the address is not one that may be served: it does not
 * decode, it carries a NUL, or it climbs out of root. A directory is not resolved here: the server decides what to
 * do with one.
 */
export function resolveInside(root, pathname) {
  let decoded;
  try {
    decoded = decodeURIComponent(pathname);
  } catch {
    return null;
  }
  if (decoded.includes('\0') || decoded.includes('\\')) return null;
  const parts = decoded.split('/').filter((p) => p !== '' && p !== '.');
  if (parts.includes('..')) return null;
  const base = path.resolve(root);
  const file = path.join(base, ...parts);
  return file === base || file.startsWith(base + path.sep) ? file : null;
}

async function statOrNull(file) {
  try {
    return await stat(file);
  } catch {
    return null;
  }
}

/** Starts the server on a port of the machine (0 for any), and returns its address and how to stop it. */
export async function serve(root, { port = 0 } = {}) {
  const gz = new Map();
  const send = (req, res, status, file, body, headers = {}) => {
    const type = contentType(file);
    const out = { 'Content-Type': type, 'Cache-Control': 'public, max-age=600', ...headers };
    let data = body;
    if (COMPRESSIBLE.test(type) && /\bgzip\b/.test(req.headers['accept-encoding'] ?? '') && body.length > 256) {
      let packed = gz.get(file);
      if (!packed || packed.from !== body) {
        packed = { from: body, data: gzipSync(body, { level: 6 }) };
        gz.set(file, packed);
      }
      data = packed.data;
      out['Content-Encoding'] = 'gzip';
      out.Vary = 'Accept-Encoding';
    }
    out['Content-Length'] = data.length;
    res.writeHead(status, out);
    res.end(req.method === 'HEAD' ? undefined : data);
  };
  const server = createServer(async (req, res) => {
    try {
      if (req.method !== 'GET' && req.method !== 'HEAD') {
        res.writeHead(405, { Allow: 'GET, HEAD' });
        res.end();
        return;
      }
      const url = new URL(req.url, 'http://localhost');
      let file = resolveInside(root, url.pathname);
      if (file === null) {
        res.writeHead(400);
        res.end();
        return;
      }
      let info = await statOrNull(file);
      if (info?.isDirectory()) {
        if (!url.pathname.endsWith('/')) {
          res.writeHead(301, { Location: `${url.pathname}/${url.search}` });
          res.end();
          return;
        }
        file = path.join(file, 'index.html');
        info = await statOrNull(file);
      }
      if (info?.isFile()) {
        send(req, res, 200, file, await readFile(file));
        return;
      }
      if (url.pathname === '/versions.json') {
        send(req, res, 200, 'versions.json', Buffer.from(NO_RELEASES_MANIFEST));
        return;
      }
      const missing = path.join(path.resolve(root), '404.html');
      const page = await statOrNull(missing);
      if (page?.isFile()) send(req, res, 404, missing, await readFile(missing));
      else {
        res.writeHead(404, { 'Content-Type': 'text/plain' });
        res.end('not found');
      }
    } catch (err) {
      res.writeHead(500, { 'Content-Type': 'text/plain' });
      res.end(String(err?.message ?? err));
    }
  });
  await new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(port, '127.0.0.1', resolve);
  });
  return {
    url: `http://127.0.0.1:${server.address().port}`,
    close: () =>
      new Promise((resolve) => {
        server.closeAllConnections();
        server.close(resolve);
      }),
  };
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const dist = path.resolve(process.argv[2] ?? path.join(path.dirname(fileURLToPath(import.meta.url)), '..', '..', 'docs', 'dist'));
  const { url } = await serve(dist, { port: Number(process.argv[3] ?? 0) });
  console.log(`serving ${dist} at ${url}`);
}
