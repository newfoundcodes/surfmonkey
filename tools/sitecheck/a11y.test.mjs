import assert from 'node:assert/strict';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { choose, covers, coversPage, findChrome, flatten, isCopy, isRedirect, loadPolicy, pagesOf, policyProblems, report, review, scan } from './a11y.mjs';

function site(files) {
  const root = mkdtempSync(path.join(os.tmpdir(), 'sitecheck-a11y-'));
  for (const [name, body] of Object.entries(files)) {
    mkdirSync(path.dirname(path.join(root, name)), { recursive: true });
    writeFileSync(path.join(root, name), body);
  }
  return root;
}

const PAGE = '<!doctype html><html lang="en"><title>A page</title><h1>A page</h1>';
const REDIRECT = '<!doctype html><title>Redirecting to: /x/</title><meta http-equiv="refresh" content="0;url=/x/"><link rel="canonical" href="https://example.com/x/">';

test('the pages of a site are its index pages and the 404 page, not its redirects or its assets', () => {
  const root = site({
    'index.html': PAGE,
    '404.html': PAGE,
    'guides/pdf/index.html': PAGE,
    'guides/index.html': PAGE,
    'errors/not_found/index.html': REDIRECT,
    '_astro/chunk/index.html': PAGE,
    '_llms-txt/index.html': PAGE,
    'guides/pdf/404.html': PAGE,
    'robots.txt': 'User-agent: *',
    'guides/pdf.md': '# pdf',
  });
  try {
    assert.deepEqual(pagesOf(root), ['/', '/404.html', '/guides/', '/guides/pdf/']);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

const canonical = (href) => `<!doctype html><html lang="es"><title>A page</title><link rel="canonical" href="${href}"><h1>A page</h1>`;

test('a page is a copy when it names another address as its own', () => {
  assert.equal(isCopy(canonical('https://example.com/guides/pdf/'), '/es/guides/pdf/'), true, 'not translated: the English page is the canonical address');
  assert.equal(isCopy(canonical('https://example.com/es/guides/pdf/'), '/es/guides/pdf/'), false, 'translated');
  assert.equal(isCopy(canonical('https://example.com/'), '/'), false);
  assert.equal(isCopy(canonical('https://example.com/docs/guides/pdf/'), '/guides/pdf/'), false, 'a site under a base path names the base in the address');
  assert.equal(isCopy(canonical('https://example.com/docs/guides/pdf/'), '/es/guides/pdf/'), true);
  assert.equal(isCopy('<!doctype html><link href="/x/" rel=canonical><h1>x</h1>', '/es/x/'), true, 'attributes in either order, unquoted');
  assert.equal(isCopy(PAGE, '/es/guides/pdf/'), false, 'a page that names no address is its own');
  assert.equal(isCopy(canonical('https://example.com/404/'), '/404.html'), false, 'the 404 page is never a copy');
  assert.equal(isCopy(canonical('::not a url::'), '/es/x/'), true, 'a relative address that does not end with the page is another page');
});

test('the copies are found among the pages, and left out of the checks but the ones that the policy keeps', () => {
  const root = site({
    'index.html': canonical('https://example.com/'),
    'es/index.html': canonical('https://example.com/es/'),
    'guides/pdf/index.html': canonical('https://example.com/guides/pdf/'),
    'es/guides/pdf/index.html': canonical('https://example.com/guides/pdf/'),
    'es/guides/jobs/index.html': canonical('https://example.com/guides/jobs/'),
    '404.html': canonical('https://example.com/404/'),
  });
  try {
    const { pages, copies } = scan(root);
    assert.deepEqual(pages, ['/', '/404.html', '/es/', '/es/guides/jobs/', '/es/guides/pdf/', '/guides/pdf/']);
    assert.deepEqual(copies, ['/es/guides/jobs/', '/es/guides/pdf/']);
    assert.deepEqual(pagesOf(root), pages, 'pagesOf lists every page, copies included');
    assert.deepEqual(choose({ all: pages, copies }), ['/', '/404.html', '/es/', '/guides/pdf/']);
    assert.deepEqual(choose({ all: pages, copies, keep: ['/es/guides/pdf/'] }), ['/', '/404.html', '/es/', '/es/guides/pdf/', '/guides/pdf/']);
    assert.deepEqual(choose({ all: pages, copies, only: ['/es/guides/jobs/'] }), ['/es/guides/jobs/'], 'a page that is asked for is checked whatever it is');
    assert.deepEqual(choose({ all: pages, copies: [], keep: ['/es/guides/pdf/'] }), pages, 'with no copies nothing is left out');
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('a redirect is a page whose head refreshes to another one', () => {
  assert.equal(isRedirect(REDIRECT), true);
  assert.equal(isRedirect('<meta HTTP-EQUIV=refresh content=0;url=/x/>'), true);
  assert.equal(isRedirect(PAGE), false);
  assert.equal(isRedirect(`${PAGE}${' '.repeat(3000)}<meta http-equiv="refresh" content="0;url=/x/">`), false);
});

test('an entry of the policy covers a page, a prefix of pages, or all of them', () => {
  assert.equal(coversPage(undefined, '/a/'), true);
  assert.equal(coversPage('/a/', '/a/'), true);
  assert.equal(coversPage('/a/', '/a/b/'), false);
  assert.equal(coversPage('/api/*', '/api/endpoints/capture/'), true);
  assert.equal(coversPage('/api/*', '/apis/'), false);
});

const found = (over = {}) => ({ page: '/a/', theme: 'dark', viewport: 'desktop', rule: 'color-contrast', impact: 'serious', help: 'h', helpUrl: 'u', target: '.a > .b', html: '<span class="b">x</span>', summary: 's', ...over });

test('an entry covers an element when each thing it names matches', () => {
  const entry = { rule: 'color-contrast', page: '/a/', theme: 'dark', target: '.b', html: 'class="b"', reason: 'r' };
  assert.equal(covers(entry, found()), true);
  assert.equal(covers({ ...entry, rule: 'label' }, found()), false);
  assert.equal(covers({ ...entry, page: '/b/' }, found()), false);
  assert.equal(covers({ ...entry, theme: 'light' }, found()), false);
  assert.equal(covers({ ...entry, target: '.c' }, found()), false);
  assert.equal(covers({ ...entry, html: 'class="c"' }, found()), false);
  assert.equal(covers({ rule: 'color-contrast', page: '/a/' }, found({ theme: 'light' })), true);
});

test('what the policy allows is split from what it does not, and the entries that were used are known', () => {
  const policy = { ignore: [{ rule: 'label', page: '/x/' }, { rule: 'color-contrast', page: '/a/' }, { rule: 'region', page: '/a/' }] };
  const list = [found(), found({ rule: 'label', page: '/y/' }), found({ page: '/a/', target: '.other' })];
  const { unexpected, used } = review(list, policy);
  assert.deepEqual(unexpected.map((f) => f.rule), ['label']);
  assert.deepEqual([...used], [1]);
  assert.deepEqual(review([], {}).unexpected, []);
});

test('a policy is checked for rules that do not exist, missing reasons and entries that allow a rule everywhere', () => {
  const rules = ['color-contrast', 'label'];
  assert.deepEqual(policyProblems({}, rules), []);
  assert.deepEqual(policyProblems({ ignore: [{ rule: 'label', page: '/a/', reason: 'because' }] }, rules), []);
  const problems = policyProblems(
    {
      ignore: [
        { page: '/a/', reason: 'x' },
        { rule: 'nope', page: '/a/', reason: 'x' },
        { rule: 'label', page: '/a/' },
        { rule: 'label', page: '/a/', reason: '   ' },
        { rule: 'label', page: '/a/', theme: 'sepia', reason: 'x' },
        { rule: 'label', reason: 'x' },
      ],
    },
    rules,
  );
  assert.equal(problems.length, 6, problems.join('\n'));
  assert.match(problems[0], /no rule/);
  assert.match(problems[1], /no such rule/);
  assert.match(problems[2], /no reason/);
  assert.match(problems[3], /no reason/);
  assert.match(problems[4], /dark or light/);
  assert.match(problems[5], /whole site/);
});

test('the policy of the repository is well formed', () => {
  const policy = loadPolicy();
  assert.ok(policy.tags.includes('wcag22aa'));
  assert.ok(policy.desktop.width > 0 && policy.mobile.width > 0 && policy.mobile.width < policy.desktop.width);
  assert.deepEqual(policyProblems(policy, null), []);
  for (const entry of policy.ignore) assert.ok(entry.reason.length > 60, `${entry.rule}: say why`);
});

test('what axe reports is flattened to one record for each element', () => {
  const violations = [
    {
      id: 'label',
      impact: 'critical',
      help: 'Form elements must have labels',
      helpUrl: 'https://example.com/label',
      nodes: [
        { target: ['.a'], html: '<input>', failureSummary: 'Fix any of the following:\n  no label\n  no title', impact: 'critical' },
        { target: [['#host', 'input']], html: `<input ${'x'.repeat(300)}>`, impact: 'serious' },
      ],
    },
  ];
  const [one, two] = flatten('/p/', 'light', 'mobile', violations);
  assert.deepEqual({ ...one, html: undefined }, { page: '/p/', theme: 'light', viewport: 'mobile', rule: 'label', impact: 'critical', help: 'Form elements must have labels', helpUrl: 'https://example.com/label', target: '.a', html: undefined, summary: 'no label no title' });
  assert.equal(two.target, '#host >> input');
  assert.equal(two.impact, 'serious');
  assert.equal(two.html.length, 200);
  assert.ok(two.html.endsWith('...'));
  assert.equal(two.summary, '');
});

test('the report lists the worst rule first, and each element once', () => {
  assert.equal(report([]), '');
  const text = report([
    found({ rule: 'target-size', impact: 'moderate', help: 'Small', page: '/a/' }),
    found({ rule: 'color-contrast', impact: 'serious', help: 'Contrast', target: '.x' }),
    found({ rule: 'color-contrast', impact: 'serious', help: 'Contrast', target: '.x', theme: 'light' }),
    found({ rule: 'color-contrast', impact: 'serious', help: 'Contrast', target: '.y', page: '/b/' }),
    ...Array.from({ length: 8 }, (_, i) => found({ rule: 'label', impact: 'critical', help: 'Label', target: `.t${i}` })),
  ]);
  const order = [...text.matchAll(/^(\S+) \((\w+)\)/gm)].map((m) => `${m[1]}:${m[2]}`);
  assert.deepEqual(order, ['label:critical', 'color-contrast:serious', 'target-size:moderate']);
  assert.match(text, /8 elements on 1 page;/);
  assert.match(text, /3 elements on 2 pages;/);
  assert.equal([...text.matchAll(/^ {2}- \/a\/ \(dark\): \.t\d$/gm)].length, 4, 'four examples of a rule at most');
  assert.equal([...text.matchAll(/\.x$/gm)].length, 1, 'one line for an element found in both themes');
});

test('the browser is the one that CHROME_PATH names, then SURFMONKEY_BROWSER_PATH, then one on the PATH', () => {
  const here = (...names) => (p) => names.includes(p);
  assert.equal(findChrome({ CHROME_PATH: '/a/chrome', SURFMONKEY_BROWSER_PATH: '/b/chrome' }, () => false), '/a/chrome');
  assert.equal(findChrome({ SURFMONKEY_BROWSER_PATH: '/b/chrome' }, () => false), '/b/chrome');
  const dirs = ['/usr/local/bin', '/usr/bin'].join(path.delimiter);
  assert.equal(findChrome({ PATH: dirs }, here(path.join('/usr/bin', 'chromium'))), path.join('/usr/bin', 'chromium'));
  assert.equal(findChrome({ PATH: dirs }, here(path.join('/usr/local/bin', 'google-chrome'), path.join('/usr/bin', 'chromium'))), path.join('/usr/local/bin', 'google-chrome'));
  assert.equal(findChrome({ PATH: '' }, here('/Applications/Google Chrome.app/Contents/MacOS/Google Chrome')), '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome');
  assert.throws(() => findChrome({ PATH: dirs }, () => false), /CHROME_PATH/);
});
