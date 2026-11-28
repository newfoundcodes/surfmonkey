/**
 * Accessibility of the built documentation site: each page of docs/dist is opened in a browser, in the dark theme
 * and in the light one, and axe-core looks at what the browser makes of it (the contrast of the colours of both
 * themes, the names of the controls, the landmarks, the order of the headings). A page that a reader could not use
 * with a keyboard or a screen reader is a failed build.
 *
 *   node a11y.mjs [--dist ../../docs/dist] [--policy a11y.json] [--only /guides/pdf/]... [--theme dark|light] [--list]
 *                 [--concurrency 2] [--json out/a11y-report.json]
 *
 * a11y.json says which rules apply, which widths the pages are opened at, and what is allowed to fail and why: an
 * entry names a rule and at least one of a page (a path, or a prefix that ends with *), a piece of the selector of
 * the element (target) and a piece of its html, optionally a theme, and it has a reason. An entry that matches
 * nothing fails a run of every page, so the list only gets shorter. Exit status: 0 when the site is clean, 1 when it
 * is not, 2 when the run could not be made.
 */
import { existsSync, mkdirSync, readdirSync, readFileSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { serve } from './serve.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
export const policyFile = path.join(here, 'a11y.json');
const defaultDist = path.join(here, '..', '..', 'docs', 'dist');

export const THEMES = ['dark', 'light'];

/** Whether a page is only a redirect to another one (the build makes them for the addresses that moved). */
export const isRedirect = (html) => /<meta[^>]+http-equiv=["']?refresh/i.test(html.slice(0, 2048));

/**
 * Whether a built page is a copy of another page's text. A page that is not translated yet is served under its language
 * with the English text, and names the English page as its canonical address; it is the same text at another address,
 * with the notice on top and the words of the language around it. `page` is the address of the page in the build.
 */
export function isCopy(html, page) {
  if (page.endsWith('.html')) return false;
  const tag = /<link\b[^>]*\brel=["']?canonical["']?[^>]*>/i.exec(html.slice(0, 30000))?.[0];
  const href = tag && /\bhref=["']?([^"'\s>]+)/i.exec(tag)?.[1];
  if (!href) return false;
  let pathname;
  try {
    pathname = new URL(href, 'https://site.invalid').pathname;
  } catch {
    return false;
  }
  // A site under a base path names /base/guides/x/ for the page that the build has at /guides/x/.
  return !pathname.endsWith(page);
}

/**
 * The pages of a built site: the address of every index.html that a reader can stay on, and of the 404 page, and which of
 * them are copies of another page. A redirect is left out because the browser leaves it at once; the page it points to is
 * checked in its place.
 */
export function scan(dist, sub = '') {
  const pages = [];
  const copies = [];
  for (const entry of readdirSync(path.join(dist, sub), { withFileTypes: true })) {
    const rel = sub ? `${sub}/${entry.name}` : entry.name;
    if (entry.isDirectory()) {
      // what the build makes for tools and downloads, not for readers
      if (entry.name.startsWith('_')) continue;
      const inner = scan(dist, rel);
      pages.push(...inner.pages);
      copies.push(...inner.copies);
    } else if (entry.name === 'index.html') {
      const html = readFileSync(path.join(dist, rel), 'utf8');
      if (isRedirect(html)) continue;
      const page = sub ? `/${sub}/` : '/';
      pages.push(page);
      if (isCopy(html, page)) copies.push(page);
    } else if (!sub && entry.name === '404.html') pages.push('/404.html');
  }
  return { pages: pages.sort(), copies: copies.sort() };
}

/** Every page of a built site that a reader can stay on, copies included. */
export const pagesOf = (dist) => scan(dist).pages;

/**
 * The pages to check. The copies of another page's text are left out, because their text is checked at its own address;
 * the ones that the policy names stay, since they are what a copy adds (the notice, the sidebar of the language). A page
 * that is asked for by name is checked whatever it is.
 */
export function choose({ all, copies, keep = [], only = [] }) {
  const copy = new Set(copies);
  const kept = new Set(keep);
  return all.filter((page) => (only.length ? only.includes(page) : !copy.has(page) || kept.has(page)));
}

/** Whether an entry of the policy covers a page: no page means all of them, a trailing * a prefix. */
export function coversPage(pattern, page) {
  if (pattern === undefined) return true;
  return pattern.endsWith('*') ? page.startsWith(pattern.slice(0, -1)) : page === pattern;
}

/** Whether an entry of the policy covers one element that axe found. */
export function covers(entry, found) {
  return (
    entry.rule === found.rule &&
    coversPage(entry.page, found.page) &&
    (entry.theme === undefined || entry.theme === found.theme) &&
    (entry.target === undefined || found.target.includes(entry.target)) &&
    (entry.html === undefined || found.html.includes(entry.html))
  );
}

/** Problems with the policy itself: entries without a reason or a rule, rules that axe does not have. */
export function policyProblems(policy, ruleIds) {
  const problems = [];
  for (const [i, entry] of (policy.ignore ?? []).entries()) {
    const name = `ignore #${i + 1} (${entry.rule ?? 'no rule'}${entry.page ? ` on ${entry.page}` : ''})`;
    if (!entry.rule) problems.push(`${name}: no rule`);
    else if (ruleIds && !ruleIds.includes(entry.rule)) problems.push(`${name}: axe has no such rule`);
    if (!entry.reason || !String(entry.reason).trim()) problems.push(`${name}: no reason`);
    if (entry.page === undefined && entry.target === undefined && entry.html === undefined) problems.push(`${name}: it would switch the rule off for the whole site; say a page, a target or a piece of the html`);
    if (entry.theme !== undefined && !THEMES.includes(entry.theme)) problems.push(`${name}: theme is dark or light`);
  }
  return problems;
}

/** Splits what axe found into what the policy allows and what it does not, and says which entries were used. */
export function review(found, policy) {
  const used = new Set();
  const unexpected = [];
  for (const f of found) {
    const index = (policy.ignore ?? []).findIndex((entry) => covers(entry, f));
    if (index >= 0) used.add(index);
    else unexpected.push(f);
  }
  return { unexpected, used };
}

/** The elements that axe found in a result: one record for each element of each violation. */
export function flatten(page, theme, viewport, violations) {
  return violations.flatMap((v) =>
    v.nodes.map((n) => ({
      page,
      theme,
      viewport,
      rule: v.id,
      impact: n.impact ?? v.impact,
      help: v.help,
      helpUrl: v.helpUrl,
      target: n.target.map((t) => (Array.isArray(t) ? t.join(' >> ') : t)).join(' '),
      html: n.html.length > 200 ? `${n.html.slice(0, 197)}...` : n.html,
      summary: (n.failureSummary ?? '')
        .split('\n')
        .slice(1, 3)
        .map((line) => line.trim())
        .filter(Boolean)
        .join(' '),
    })),
  );
}

const IMPACTS = ['critical', 'serious', 'moderate', 'minor'];

// Scripts of the page that run once it has loaded (Expressive Code makes a code block that scrolls a tab stop after
// 250 ms of quiet, the site does the same for tables) have to be done before the page is looked at.
const SETTLE_MS = 800;
const MISSING = '/page-that-does-not-exist/';

/** The report of what a run did not allow, by rule, worst first. */
export function report(unexpected) {
  const byRule = new Map();
  for (const f of unexpected) byRule.set(f.rule, [...(byRule.get(f.rule) ?? []), f]);
  const rules = [...byRule.entries()].sort((a, b) => IMPACTS.indexOf(a[1][0].impact) - IMPACTS.indexOf(b[1][0].impact) || b[1].length - a[1].length);
  const lines = [];
  for (const [rule, list] of rules) {
    const pages = new Set(list.map((f) => f.page));
    lines.push(`${rule} (${list[0].impact}): ${list[0].help}`, `  ${list.length} element${list.length === 1 ? '' : 's'} on ${pages.size} page${pages.size === 1 ? '' : 's'}; ${list[0].helpUrl}`);
    const shown = new Set();
    for (const f of list) {
      const key = `${f.target}`;
      if (shown.has(key)) continue;
      shown.add(key);
      if (shown.size > 4) break;
      lines.push(`  - ${f.page} (${f.theme}${f.viewport === 'desktop' ? '' : `, ${f.viewport}`}): ${f.target}`, `      ${f.html}`, ...(f.summary ? [`      ${f.summary}`] : []));
    }
    lines.push('');
  }
  return lines.join('\n');
}

/** The browser to use: CHROME_PATH (what Lighthouse reads too), SURFMONKEY_BROWSER_PATH, or one on the PATH. */
export function findChrome(env = process.env, exists = existsSync) {
  for (const key of ['CHROME_PATH', 'SURFMONKEY_BROWSER_PATH']) if (env[key]) return env[key];
  const names = ['google-chrome', 'google-chrome-stable', 'chromium', 'chromium-browser', 'chrome'];
  for (const dir of (env.PATH ?? '').split(path.delimiter)) for (const name of names) if (dir && exists(path.join(dir, name))) return path.join(dir, name);
  const mac = '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome';
  if (exists(mac)) return mac;
  throw new Error('no Chrome found: set CHROME_PATH to one');
}

/** Opens a page in the theme and the width, and returns what axe found wrong with it. */
async function check(browser, base, page, theme, viewport, size, tags, axeSource) {
  const context = await browser.createBrowserContext();
  try {
    const tab = await context.newPage();
    await tab.setViewport({ width: size.width, height: size.height, deviceScaleFactor: 1, isMobile: viewport === 'mobile', hasTouch: viewport === 'mobile' });
    await tab.emulateMediaFeatures([
      { name: 'prefers-color-scheme', value: theme },
      { name: 'prefers-reduced-motion', value: 'reduce' },
    ]);
    // The site keeps the theme that a reader picked in the browser, which is where a check puts its own.
    await tab.evaluateOnNewDocument((value) => {
      try {
        localStorage.setItem('starlight-theme', value);
      } catch {}
    }, theme);
    // The 404 page is looked at the way a reader gets it: at an address that is not there.
    const is404 = page === '/404.html';
    const response = await tab.goto(new URL(is404 ? MISSING : page, base).href, { waitUntil: 'networkidle0', timeout: 60_000 });
    if (response?.status() !== (is404 ? 404 : 200)) throw new Error(`${page} answered ${response?.status()}`);
    const applied = await tab.evaluate(() => document.documentElement.dataset.theme);
    if (applied !== theme) throw new Error(`${page}: the theme is ${applied}, not ${theme}`);
    // Colours that are still moving have no contrast to measure, and diagrams are drawn after the page loads.
    await tab.addStyleTag({ content: '*, *::before, *::after { transition: none !important; animation: none !important; scroll-behavior: auto !important; }' });
    await tab.evaluate(() => document.fonts.ready);
    await tab.waitForFunction(() => document.querySelectorAll('.sm-mermaid .mermaid:not([data-processed])').length === 0, { timeout: 30_000 });
    await new Promise((resolve) => setTimeout(resolve, SETTLE_MS));
    await tab.evaluate(axeSource);
    const result = await tab.evaluate(
      (tagList) =>
        // eslint-disable-next-line no-undef
        axe.run(document, { runOnly: { type: 'tag', values: tagList }, resultTypes: ['violations'] }).then((r) => r.violations),
      tags,
    );
    return flatten(page, theme, viewport, result);
  } finally {
    await context.close();
  }
}

/** Runs the jobs, a few at a time. */
async function pool(jobs, width, run) {
  const results = [];
  let next = 0;
  await Promise.all(
    Array.from({ length: Math.min(width, jobs.length) }, async () => {
      while (next < jobs.length) {
        const job = jobs[next++];
        results.push(await run(job));
      }
    }),
  );
  return results;
}

export function loadPolicy(file = policyFile) {
  return JSON.parse(readFileSync(file, 'utf8'));
}

async function main(argv) {
  const args = { dist: defaultDist, policy: policyFile, only: [], themes: THEMES, list: false, json: path.join(here, 'out', 'a11y-report.json'), concurrency: 2 };
  for (let i = 0; i < argv.length; i++) {
    if (argv[i] === '--dist') args.dist = path.resolve(argv[++i]);
    else if (argv[i] === '--policy') args.policy = path.resolve(argv[++i]);
    else if (argv[i] === '--only') args.only.push(argv[++i]);
    else if (argv[i] === '--theme') args.themes = [argv[++i]];
    else if (argv[i] === '--json') args.json = path.resolve(argv[++i]);
    else if (argv[i] === '--concurrency') args.concurrency = Number(argv[++i]);
    else if (argv[i] === '--list') args.list = true;
    else throw new Error(`unknown argument ${argv[i]}`);
  }
  const policy = loadPolicy(args.policy);
  const require = createRequire(import.meta.url);
  const axePath = require.resolve('axe-core/axe.min.js');
  const axeSource = readFileSync(axePath, 'utf8');
  const { default: axe } = await import('axe-core');
  const ruleIds = axe.getRules().map((r) => r.ruleId);
  const wrong = policyProblems(policy, ruleIds);

  if (!existsSync(path.join(args.dist, 'index.html'))) throw new Error(`no built site in ${args.dist}: run \`make docs\` (or \`npm run build\` in docs) first`);
  const { pages: all, copies } = scan(args.dist);
  const pages = choose({ all, copies, keep: policy.copies, only: args.only });
  const left = all.length - pages.length;
  const mobile = new Set((policy.mobile?.pages ?? []).filter((p) => pages.includes(p)));
  const jobs = [];
  for (const page of pages) {
    for (const theme of args.themes) {
      jobs.push({ page, theme, viewport: 'desktop', size: policy.desktop });
      if (mobile.has(page)) jobs.push({ page, theme, viewport: 'mobile', size: policy.mobile });
    }
  }
  if (args.list) {
    for (const j of jobs) console.log(`${j.page}\t${j.theme}\t${j.viewport}`);
    console.log(`${jobs.length} checks of ${pages.length} pages${left ? `, and ${left} copies of other pages that are not checked` : ''}`);
    return 0;
  }
  if (!pages.length) throw new Error(`no page to check in ${args.dist}${args.only.length ? ` for ${args.only.join(', ')}` : ''}: build the site first`);

  const { default: puppeteer } = await import('puppeteer-core');
  const site = await serve(args.dist);
  const browser = await puppeteer.launch({ executablePath: findChrome(), headless: true, args: ['--no-sandbox', '--disable-dev-shm-usage', '--hide-scrollbars'] });
  const began = Date.now();
  let done = 0;
  const errors = [];
  let found = [];
  try {
    const results = await pool(jobs, args.concurrency, async (job) => {
      try {
        return await check(browser, site.url, job.page, job.theme, job.viewport, job.size, policy.tags, axeSource);
      } catch (err) {
        errors.push(`${job.page} (${job.theme}, ${job.viewport}): ${err.message}`);
        return [];
      } finally {
        if (++done % 50 === 0) console.log(`  ${done} of ${jobs.length} checks, ${Math.round((Date.now() - began) / 1000)} s`);
      }
    });
    found = results.flat();
  } finally {
    await browser.close();
    await site.close();
  }

  const { unexpected, used } = review(found, policy);
  const stale = [];
  if (!args.only.length && args.themes.length === THEMES.length) {
    for (const [i, entry] of (policy.ignore ?? []).entries()) if (!used.has(i)) stale.push(`ignore #${i + 1} (${entry.rule}${entry.page ? ` on ${entry.page}` : ''}): matches nothing`);
    for (const page of policy.copies ?? []) if (!copies.includes(page)) stale.push(`copies: ${page} is not a copy of another page in this build`);
  }
  if (args.json) {
    mkdirSync(path.dirname(args.json), { recursive: true });
    writeFileSync(args.json, JSON.stringify({ found, unexpected }, null, 2));
  }
  const text = report(unexpected);
  if (text) console.log(text);
  const allowed = found.length - unexpected.length;
  console.log(`${jobs.length} checks of ${pages.length} pages${left ? ` (${left} copies of other pages are not checked)` : ''} in ${Math.round((Date.now() - began) / 1000)} s: ${unexpected.length} elements fail, ${allowed} are allowed by the policy, ${errors.length} checks could not be made`);
  for (const e of errors) console.log(`error: ${e}`);
  for (const p of [...wrong, ...stale]) console.log(`policy: ${p}`);
  if (errors.length) return 2;
  return unexpected.length || wrong.length || stale.length ? 1 : 0;
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main(process.argv.slice(2)).then(
    (code) => process.exit(code),
    (err) => {
      console.error(err.message);
      process.exit(2);
    },
  );
}
