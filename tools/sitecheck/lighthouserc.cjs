/**
 * Lighthouse CI for a few pages of the built documentation site, one for each kind of page the site has: the
 * landing page, a page of prose, a page with a diagram (Mermaid is the one big script of the site), the largest
 * page of generated endpoint tables, a reference table, the playground, and the landing page and a page of prose of
 * the translation.
 *
 *   npm run lighthouse        (from tools/sitecheck, after `npm run build` in docs)
 *
 * The built site is served by serve.mjs, which compresses text the way the host of the site does, and each page is
 * run three times with Lighthouse's desktop settings; an assertion looks at the median. Chrome is the one that
 * CHROME_PATH names, or the one Lighthouse finds. The reports are written to out/.
 *
 * The budgets are what these pages measured on a 2-core machine (see "Accessibility and performance of the site" in
 * docs/src/content/docs/project/development.md), with room above them: the sizes about a quarter, the times two to
 * three times, because a faster or slower machine moves them. They are there to catch a page that doubles in size
 * or a script that blocks it, not to hold a tenth of a second. A budget that has to move is changed here, in the
 * commit that makes the page heavier, with a reason.
 */
const path = require('node:path');

const PORT = Number(process.env.SITECHECK_PORT || 4177);
const dist = path.resolve(__dirname, process.env.DOCS_DIST || '../../docs/dist');
const origin = `http://127.0.0.1:${PORT}`;

// Transfer sizes in bytes, as Lighthouse counts them (compressed). `total` includes the pages that Astro prefetches
// for the links in view, which is why it is more than the page: about 1.8 MB on a page with a long sidebar.
const PAGES = {
  // Measured 18.0 KB with the list of versions and the link that preloads the font.
  '/': { script: 45_000, stylesheet: 35_000, font: 90_000, document: 22_000, total: 330_000 },
  '/getting-started/quick-start/': { script: 48_000, stylesheet: 33_000, font: 90_000, document: 26_000, total: 1_900_000 },
  // Mermaid (35 scripts, 700 KB) loads here, so the page is allowed to be slower to become interactive.
  '/guides/jobs/': { script: 880_000, stylesheet: 33_000, font: 90_000, document: 30_000, total: 2_800_000, interactive: 4_000, blocking: 300 },
  '/api/endpoints/capture/': { script: 60_000, stylesheet: 33_000, font: 90_000, document: 56_000, total: 2_150_000 },
  // The catalogue went from 41 error codes to 52: measured 25.5 KB, and 2.0 MB with what is prefetched.
  '/reference/error-codes/': { script: 46_000, stylesheet: 29_000, font: 90_000, document: 32_000, total: 2_500_000 },
  '/guides/playground/': { script: 48_000, stylesheet: 33_000, font: 90_000, document: 27_000, total: 1_900_000 },
  // The translation: the same scripts, styles and fonts, and a document about 4% larger (measured 17.4 and 24.0 KB).
  '/es/': { script: 45_000, stylesheet: 35_000, font: 90_000, document: 20_000, total: 330_000 },
  '/es/getting-started/quick-start/': { script: 48_000, stylesheet: 33_000, font: 90_000, document: 28_000, total: 1_900_000 },
};

const error = (value) => ['error', value];

function assertionsFor(page) {
  const budget = PAGES[page];
  return {
    // The scores of the four categories. Everything but performance is a list of checks that pass or fail, and the
    // pages pass all of them, so one that fails is a regression.
    'categories:performance': error({ minScore: 0.9 }),
    'categories:accessibility': error({ minScore: 1 }),
    'categories:best-practices': error({ minScore: 1 }),
    'categories:seo': error({ minScore: 1 }),
    // Times in milliseconds (measured: first paint 290-420, largest paint 300-650, blocking 0-135, speed index
    // 290-710, interactive 300-2400 on the diagram page) and the layout shift of the page (0 to 0.08).
    'first-contentful-paint': error({ maxNumericValue: 1_000 }),
    'largest-contentful-paint': error({ maxNumericValue: 1_500 }),
    'speed-index': error({ maxNumericValue: 1_500 }),
    'total-blocking-time': error({ maxNumericValue: budget.blocking ?? 150 }),
    interactive: error({ maxNumericValue: budget.interactive ?? 1_500 }),
    'cumulative-layout-shift': error({ maxNumericValue: 0.1 }),
    'resource-summary:script:size': error({ maxNumericValue: budget.script }),
    'resource-summary:stylesheet:size': error({ maxNumericValue: budget.stylesheet }),
    'resource-summary:font:size': error({ maxNumericValue: budget.font }),
    'resource-summary:document:size': error({ maxNumericValue: budget.document }),
    'resource-summary:total:size': error({ maxNumericValue: budget.total }),
    // Nothing of the site comes from another host.
    'resource-summary:third-party:count': error({ maxNumericValue: 0 }),
  };
}

const escape = (text) => text.replace(/[.*+?^${}()|[\]\\/]/g, '\\$&');

module.exports = {
  ci: {
    collect: {
      startServerCommand: `node ${JSON.stringify(path.join(__dirname, 'serve.mjs'))} ${JSON.stringify(dist)} ${PORT}`,
      startServerReadyPattern: 'serving',
      startServerReadyTimeout: 30_000,
      url: Object.keys(PAGES).map((page) => origin + page),
      numberOfRuns: 3,
      settings: {
        preset: 'desktop',
        // GitHub's runners and most containers do not allow Chrome's own sandbox.
        chromeFlags: '--no-sandbox --disable-dev-shm-usage',
      },
    },
    assert: {
      assertMatrix: Object.keys(PAGES).map((page) => ({
        matchingUrlPattern: `^${escape(origin + page)}$`,
        aggregationMethod: 'median',
        assertions: assertionsFor(page),
      })),
    },
    upload: { target: 'filesystem', outputDir: 'reports' },
  },
};
