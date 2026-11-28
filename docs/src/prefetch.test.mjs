/**
 * The handbook is a 30 MB file, and the site prefetches every link that scrolls into view (`prefetchAll` with the `viewport`
 * strategy, in astro.config.mjs). A link to it that is not marked with data-astro-prefetch="false" downloads it with every page
 * that shows the link, which is every page when the link is in the sidebar. Lighthouse found this once, as a page of 36 MB; these
 * tests find it without a build.
 */
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const FILE = 'surfmonkey-handbook.pdf';

function* files(dir) {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) yield* files(full);
    else yield full;
  }
}

test('the sidebar marks the link of the handbook as not to be prefetched, and renders the mark', () => {
  const source = readFileSync(path.join(here, 'components', 'Sidebar.astro'), 'utf8');
  const entry = /\{[^{}]*href: '\/surfmonkey-handbook\.pdf'[^{}]*\}/.exec(source);
  assert.ok(entry, 'the sidebar no longer lists the handbook: update this test');
  assert.match(entry[0], /\bprefetch: false\b/);
  assert.match(source, /data-astro-prefetch=\{l\.prefetch === false \? 'false' : undefined\}/);
});

test('no other component links the handbook', () => {
  const found = [...files(path.join(here, 'components'))].filter((f) => readFileSync(f, 'utf8').includes(FILE)).map((f) => path.basename(f));
  assert.deepEqual(found, ['Sidebar.astro']);
});

test('a page of the content links the handbook as an anchor that is not prefetched', () => {
  const pages = [...files(path.join(here, 'content', 'docs'))].filter((f) => /\.mdx?$/.test(f));
  const asMarkdown = /\]\(\s*[^)\s]*surfmonkey-handbook\.pdf/;
  const asAnchor = /<a\b[^>]*surfmonkey-handbook\.pdf[^>]*>/g;
  let anchors = 0;
  for (const file of pages) {
    const text = readFileSync(file, 'utf8');
    const name = path.relative(here, file);
    assert.doesNotMatch(text, asMarkdown, `${name} links ${FILE} in Markdown: write <a href="/${FILE}" data-astro-prefetch="false">…</a>`);
    for (const [tag] of text.matchAll(asAnchor)) {
      anchors++;
      assert.match(tag, /data-astro-prefetch="false"/, `${name} links ${FILE} without data-astro-prefetch="false"`);
    }
  }
  assert.ok(anchors > 0, 'no page links the handbook any more: update this test');
});
