/**
 * What src/styles/print.css promises about the theme.
 *
 * A page that is printed is on white whatever the theme of the screen is, so print.css writes the light palette out
 * again (a media query cannot be a part of a selector, so the block of theme.css that data-theme='light' picks cannot
 * be shared with it). These tests are what keeps the two copies the same: a colour that is changed in one and not in
 * the other fails here instead of printing in the wrong shade.
 */
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const read = (name) => readFileSync(path.join(here, 'styles', name), 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');

/** The text between the braces of the first rule that starts with `selector` (a rule of custom properties has no braces inside). */
function ruleBody(css, selector) {
  const start = css.indexOf(selector);
  assert.notEqual(start, -1, `no rule starts with ${JSON.stringify(selector)}`);
  const open = css.indexOf('{', start);
  return css.slice(open + 1, css.indexOf('}', open));
}

/** The custom properties of a rule body, name to value, in one line each. */
function properties(body) {
  const out = new Map();
  for (const [, name, value] of body.matchAll(/(--[\w-]+)\s*:\s*([^;]+);/g)) out.set(name, value.replace(/\s+/g, ' ').trim());
  return out;
}

/** What print.css sets differently on purpose: a page on paper has no shadows. */
const PRINT_ONLY = new Map([
  ['--sl-shadow-sm', 'none'],
  ['--sl-shadow-md', 'none'],
  ['--sl-shadow-lg', 'none'],
]);

const light = properties(ruleBody(read('theme.css'), ":root[data-theme='light']"));
const printed = properties(ruleBody(read('print.css'), ':root {'));

test('print.css has a rule for the palette, and so has the theme', () => {
  assert.ok(light.size > 60, `the light palette of theme.css has ${light.size} properties`);
  assert.ok(printed.size > 60, `the palette of print.css has ${printed.size} properties`);
});

test('every colour of the light palette is in print.css with the same value', () => {
  const differing = [];
  for (const [name, value] of light) {
    if (PRINT_ONLY.has(name)) continue;
    if (!printed.has(name)) differing.push(`${name} is missing from print.css`);
    else if (printed.get(name) !== value) differing.push(`${name}: theme.css says ${value}, print.css says ${printed.get(name)}`);
  }
  assert.deepEqual(differing, []);
});

test('print.css has nothing that the light palette does not, except what it says differently on purpose', () => {
  const extra = [...printed.keys()].filter((name) => !light.has(name) && !PRINT_ONLY.has(name));
  assert.deepEqual(extra, []);
  for (const [name, value] of PRINT_ONLY) assert.equal(printed.get(name), value, `${name} is ${value} on paper`);
});

test('the palette of print.css is the one of a printed page: it is a rule of the print media, after the theme in the cascade', () => {
  const css = readFileSync(path.join(here, 'styles', 'print.css'), 'utf8');
  assert.match(css, /@media print\s*\{[\s\S]*?:root\s*\{[\s\S]*?--sm-bg:\s*#ffffff/, 'the white page is in an @media print rule');
  const config = readFileSync(path.join(here, '..', 'astro.config.mjs'), 'utf8');
  const order = [...config.matchAll(/'\.\/src\/styles\/([\w.-]+\.css)'/g)].map((match) => match[1]);
  assert.ok(order.includes('theme.css') && order.includes('print.css'), `astro.config.mjs lists ${order.join(', ')}`);
  assert.ok(order.indexOf('print.css') > order.indexOf('theme.css'), 'print.css comes after theme.css, or the dark palette wins on paper');
});

test('what a reader of paper cannot use is not printed', () => {
  const css = read('print.css');
  const hidden = ruleBody(css, '.sm-footer,');
  for (const selector of ['.sm-footer', '.sl-anchor-link', '.sm-copy-page', '.sm-shortcuts', '.sm-tryit', '.sm-feedback', '.sm-versions', '.sm-lightbox']) {
    assert.ok(css.slice(css.indexOf('.sm-footer,'), css.indexOf('{', css.indexOf('.sm-footer,'))).includes(selector), `${selector} is hidden`);
  }
  assert.match(hidden, /display:\s*none\s*!important/);
});

test('a heading stays with what follows it: the wrapper that Starlight puts around it says so, not only the heading', () => {
  const css = read('print.css');
  assert.match(css, /\.sl-markdown-content \.sl-heading-wrapper[^{]*\{[^}]*break-after:\s*avoid/);
});

test('the code frames keep their dark panels when the reader prints without background graphics', () => {
  const css = read('print.css');
  assert.match(css, /\.expressive-code \.frame pre[^{]*\{[^}]*print-color-adjust:\s*exact/);
});

test('a table is a table on paper: as wide as the text, its cells wrap, and it is not a block that scrolls', () => {
  const css = read('print.css');
  const table = ruleBody(css, '.sl-markdown-content table:not(:where(.not-content *)) {');
  assert.match(table, /display:\s*table/);
  assert.match(table, /width:\s*100%/);
  assert.match(table, /overflow:\s*visible/, 'the theme gives a table overflow-x: auto, which paper cuts off');
  assert.match(ruleBody(css, '.sl-markdown-content table:not(:where(.not-content *)) thead th'), /white-space:\s*normal/, 'the theme does not let a header cell wrap');
  const code = ruleBody(css, '.sl-markdown-content table:not(:where(.not-content *)) code');
  assert.match(code, /white-space:\s*normal/, 'the theme does not let code in a table wrap');
  assert.match(code, /overflow-wrap:\s*anywhere/);
  assert.match(ruleBody(css, '.sl-markdown-content :is(th, td):not(:where(.not-content *)),'), /overflow-wrap:\s*break-word/, 'words break where they must, not before');
});

test('a diagram is on one sheet: it keeps together, it does not scroll, and a tall one is drawn smaller than the sheet is high', () => {
  const css = read('print.css');
  const figure = ruleBody(css, '.sm-mermaid {');
  assert.match(figure, /break-inside:\s*avoid/);
  assert.match(figure, /overflow:\s*visible/, 'the theme lets the figure scroll, which paper cannot do');
  const height = /max-height:\s*(\d+)mm/.exec(ruleBody(css, '.sm-mermaid svg {'));
  assert.ok(height, 'the svg has a height that it does not go over');
  assert.ok(Number(height[1]) <= 297 - 2 * 16 - 20, 'and that is less than the room on a sheet, for the heading that goes with it');
});
