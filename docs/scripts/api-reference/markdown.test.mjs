import assert from 'node:assert/strict';
import test from 'node:test';
import GithubSlugger from 'github-slugger';
import { cell, code, html, md, slugify, yaml } from './markdown.mjs';

test('slugify makes the anchor that Starlight gives a heading', () => {
  for (const heading of ['Take a screenshot', "What's new", 'Render HTML or Markdown', 'Cookies (get, set, delete)', 'GET /health', 'Wait for a selector', 'Step 2: Run it']) {
    assert.equal(slugify(heading), new GithubSlugger().slug(heading), heading);
  }
});

test('slugify drops apostrophes, and spells an ampersand out, for the names of files', () => {
  assert.equal(slugify("What's new"), 'whats-new');
  assert.equal(slugify('What\u2019s new'), 'whats-new');
  assert.equal(slugify('Cache & storage'), 'cache-and-storage');
});

test('slugify trims and collapses what is not a letter or a digit', () => {
  assert.equal(slugify('  --Pages / tabs--  '), 'pages-tabs');
  assert.equal(slugify('A___B...C'), 'a-b-c');
  assert.equal(slugify('!!!'), '');
});

test('cell keeps a table cell on one line and does not let a pipe end it', () => {
  assert.equal(cell('a | b'), 'a \\| b');
  assert.equal(cell('one\n\ntwo\r\nthree'), 'one two three');
  assert.equal(cell('  padded  '), 'padded');
  assert.equal(cell(), '');
  assert.equal(cell(42), '42');
});

test('html escapes what would end an attribute or open a tag', () => {
  assert.equal(html(`<a href="x">&</a>`), '&lt;a href=&quot;x&quot;&gt;&amp;&lt;/a&gt;');
  assert.equal(html(), '');
  assert.equal(html("it's"), "it's");
});

test('md escapes what MDX would read as markup, and leaves the rest', () => {
  assert.equal(md('a <b> {c}'), 'a &lt;b&gt; &#123;c&#125;');
  assert.equal(md('`code` | pipe & more'), '`code` | pipe & more');
  assert.equal(md(), '');
});

test('code wraps a value and escapes the backticks in it', () => {
  assert.equal(code('x'), '`x`');
  assert.equal(code(12), '`12`');
  assert.equal(code('a`b'), '`a\\`b`');
});

test('yaml quotes a string so that any text is one scalar', () => {
  assert.equal(yaml('plain'), '"plain"');
  assert.equal(yaml('a "quoted" word'), '"a \\"quoted\\" word"');
  assert.equal(yaml('two\nlines'), '"two\\nlines"');
  assert.equal(yaml('café ✓'), '"café ✓"');
  assert.equal(yaml(7), '"7"');
});
