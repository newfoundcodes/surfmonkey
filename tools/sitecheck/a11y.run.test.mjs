// The runner end to end, on a small site in a browser: the themes, the pages it leaves out, what it says and the
// exit status. Skipped on a machine that has no Chrome (CHROME_PATH names one).
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { findChrome, policyFile } from './a11y.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const chrome = (() => {
  try {
    return findChrome();
  } catch {
    return null;
  }
})();
// The runner needs axe-core and puppeteer-core, which npm ci installs.
const SKIP = !chrome ? 'no Chrome (CHROME_PATH)' : !existsSync(path.join(here, 'node_modules', 'puppeteer-core')) ? 'npm ci has not been run' : false;

// The site picks its theme from what the reader stored, and so does a page here.
const THEME = `<script>(() => { let t = 'dark'; try { t = localStorage.getItem('starlight-theme') || 'dark'; } catch {} document.documentElement.dataset.theme = t; })();</script>`;
const page = (title, body, css = '') => `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>${title}</title>${THEME}<style>:root[data-theme=dark]{background:#000;color:#fff}:root[data-theme=light]{background:#fff;color:#111}${css}</style></head><body><main><h1>${title}</h1>${body}</main></body></html>`;
const REDIRECT = '<!doctype html><title>Redirecting</title><meta http-equiv="refresh" content="0;url=/clean/">';

function run(dist, policy, ...more) {
  const dir = mkdtempSync(path.join(os.tmpdir(), 'sitecheck-run-'));
  const policyPath = path.join(dir, 'policy.json');
  writeFileSync(policyPath, JSON.stringify({ ...JSON.parse(readFileSync(policyFile, 'utf8')), ignore: [], copies: [], mobile: { width: 390, height: 844, pages: [] }, ...policy }));
  const result = spawnSync(process.execPath, ['a11y.mjs', '--dist', dist, '--policy', policyPath, '--json', path.join(dir, 'report.json'), '--concurrency', '2', ...more], { cwd: here, encoding: 'utf8', env: process.env, timeout: 180_000 });
  const report = (() => {
    try {
      return JSON.parse(readFileSync(path.join(dir, 'report.json'), 'utf8'));
    } catch {
      return null;
    }
  })();
  rmSync(dir, { recursive: true, force: true });
  return { status: result.status, out: `${result.stdout}${result.stderr}`, report };
}

function fixture(files) {
  const root = mkdtempSync(path.join(os.tmpdir(), 'sitecheck-dist-'));
  for (const [name, body] of Object.entries(files)) {
    mkdirSync(path.dirname(path.join(root, name)), { recursive: true });
    writeFileSync(path.join(root, name), body);
  }
  return root;
}

const GOOD = { 'index.html': page('Home', '<p>Hello.</p>'), 'clean/index.html': page('Clean', '<p>Nothing wrong.</p>'), '404.html': page('Not found', '<p>No such page.</p>'), 'old/index.html': REDIRECT };
// An image with no text alternative fails in both themes, and grey text on white only in the light one.
const BAD = { ...GOOD, 'broken/index.html': page('Broken', '<img src="data:image/gif;base64,R0lGODlhAQABAAAAACw="><p class="faint">Faint text</p>', ':root[data-theme=light] .faint{color:#bbb}') };

test('a clean site passes, the redirect is left out and the 404 page is looked at', { skip: SKIP }, () => {
  const dist = fixture(GOOD);
  try {
    const listed = run(dist, {}, '--list');
    assert.equal(listed.status, 0, listed.out);
    assert.match(listed.out, /6 checks of 3 pages/);
    assert.ok(!listed.out.includes('/old/'), listed.out);
    const result = run(dist, {});
    assert.equal(result.status, 0, result.out);
    assert.match(result.out, /6 checks of 3 pages .*: 0 elements fail, 0 are allowed by the policy, 0 checks could not be made/);
  } finally {
    rmSync(dist, { recursive: true, force: true });
  }
});

test('a page with problems fails, in the theme where it has them, and the report says what and where', { skip: SKIP }, () => {
  const dist = fixture(BAD);
  try {
    const result = run(dist, {});
    assert.equal(result.status, 1, result.out);
    assert.match(result.out, /image-alt \(critical\)/);
    assert.match(result.out, /color-contrast \(serious\)/);
    assert.match(result.out, /- \/broken\/ \(light\): p\n\s+<p class="faint">/);
    const found = result.report.unexpected;
    assert.deepEqual([...new Set(found.filter((f) => f.rule === 'image-alt').map((f) => f.theme))].sort(), ['dark', 'light']);
    assert.deepEqual([...new Set(found.filter((f) => f.rule === 'color-contrast').map((f) => f.theme))], ['light']);
    assert.ok(found.every((f) => f.page === '/broken/'), 'only the broken page');
    const dark = run(dist, {}, '--theme', 'dark', '--only', '/broken/');
    assert.equal(dark.status, 1, dark.out);
    assert.ok(!dark.out.includes('color-contrast'), 'the contrast of the light theme is not looked at in the dark one');
  } finally {
    rmSync(dist, { recursive: true, force: true });
  }
});

test('what the policy allows passes, and an entry that matches nothing fails a run of every page', { skip: SKIP }, () => {
  const dist = fixture(BAD);
  try {
    const allowing = [
      { rule: 'image-alt', page: '/broken/', reason: 'a fixture of the test' },
      { rule: 'color-contrast', page: '/broken/', theme: 'light', reason: 'a fixture of the test' },
    ];
    const ok = run(dist, { ignore: allowing });
    assert.equal(ok.status, 0, ok.out);
    assert.match(ok.out, /0 elements fail, 3 are allowed/);
    const stale = run(dist, { ignore: [...allowing, { rule: 'label', page: '/clean/', reason: 'a fixture of the test' }] });
    assert.equal(stale.status, 1, stale.out);
    assert.match(stale.out, /policy: ignore #3 \(label on \/clean\/\): matches nothing/);
    const some = run(dist, { ignore: [...allowing, { rule: 'label', page: '/clean/', reason: 'a fixture of the test' }] }, '--only', '/broken/');
    assert.equal(some.status, 0, 'a run of some pages cannot tell that an entry is not used: ' + some.out);
    const mute = run(dist, { ignore: [{ rule: 'image-alt', reason: 'no page named' }, ...allowing.slice(1)] });
    assert.equal(mute.status, 1, mute.out);
    assert.match(mute.out, /switch the rule off for the whole site/);
  } finally {
    rmSync(dist, { recursive: true, force: true });
  }
});

// A page that is not translated is the English page under the language: the same text, named as a copy by its canonical address.
const copy = (canonicalHref, body) => page('Copy', body).replace('<head>', `<head><link rel="canonical" href="${canonicalHref}">`);
const WITH_COPIES = {
  ...GOOD,
  'es/clean/index.html': copy('https://example.com/clean/', '<img src="data:image/gif;base64,R0lGODlhAQABAAAAACw="><p>Nothing wrong.</p>'),
  'es/other/index.html': copy('https://example.com/other/', '<img src="data:image/gif;base64,R0lGODlhAQABAAAAACw="><p>Another.</p>'),
};

test('the copies of another page are not looked at again, except the ones that the policy names', { skip: SKIP }, () => {
  const dist = fixture(WITH_COPIES);
  try {
    const listed = run(dist, {}, '--list');
    assert.equal(listed.status, 0, listed.out);
    assert.match(listed.out, /6 checks of 3 pages, and 2 copies of other pages that are not checked/);
    const result = run(dist, {});
    assert.equal(result.status, 0, 'the copies have a problem that the pages they copy do not, and are not looked at: ' + result.out);
    assert.match(result.out, /6 checks of 3 pages \(2 copies of other pages are not checked\)/);
    const named = run(dist, { copies: ['/es/clean/'] });
    assert.equal(named.status, 1, named.out);
    assert.match(named.out, /image-alt \(critical\)/);
    assert.ok(named.report.unexpected.every((f) => f.page === '/es/clean/'), 'only the copy that is named');
    const asked = run(dist, {}, '--only', '/es/other/');
    assert.equal(asked.status, 1, 'a page that is asked for is looked at whatever it is: ' + asked.out);
    const wrong = run(dist, { copies: ['/clean/'] });
    assert.equal(wrong.status, 1, wrong.out);
    assert.match(wrong.out, /policy: copies: \/clean\/ is not a copy of another page in this build/);
  } finally {
    rmSync(dist, { recursive: true, force: true });
  }
});

test('a run that cannot be made says so with the status 2', { skip: SKIP }, () => {
  const dist = fixture(GOOD);
  try {
    const none = run(dist, {}, '--only', '/nope/');
    assert.equal(none.status, 2, none.out);
    assert.match(none.out, /no page to check/);
    const empty = fixture({});
    const unbuilt = run(empty, {});
    rmSync(empty, { recursive: true, force: true });
    assert.equal(unbuilt.status, 2, unbuilt.out);
    assert.match(unbuilt.out, /no built site/);
  } finally {
    rmSync(dist, { recursive: true, force: true });
  }
});
