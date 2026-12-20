import assert from 'node:assert/strict';
import { mkdtempSync, readFileSync, readdirSync, rmSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fmtBps, generateReference, page, referencePages } from './reference.mjs';

/** A reference document with a little of everything that the pages read. */
const ref = {
  devices: [
    { name: 'iPhone 14 Pro', slug: 'iphone-14-pro', category: 'phone', width: 393, height: 852, deviceScaleFactor: 3, hasTouch: true, isMobile: true, userAgent: 'Mozilla/5.0 (iPhone; <CPU> "OS" 16) | Safari' },
    { name: 'Pixel 7', slug: 'pixel-7', category: 'phone', width: 412, height: 915, deviceScaleFactor: 2.625, hasTouch: true, isMobile: true },
    { name: 'iPad Air', slug: 'ipad-air', category: 'tablet', width: 820, height: 1180, deviceScaleFactor: 2, hasTouch: true, isMobile: false, userAgent: 'iPad' },
    { name: 'Desktop HD', slug: 'desktop-hd', category: 'desktop', width: 1920, height: 1080, deviceScaleFactor: 1, hasTouch: false, isMobile: false, userAgent: 'X11' },
  ],
  networkPresets: [
    { name: 'slow-3g', downloadThroughput: 50000, uploadThroughput: 50000, latencyMs: 400, connectionType: 'cellular3g', description: 'Slow <3G> | link' },
    { name: 'wifi', downloadThroughput: 3750000, uploadThroughput: 1875000, latencyMs: 2 },
    { name: 'offline', offline: true, description: 'No network.' },
  ],
  blockPresets: [
    { name: 'fast-text', description: 'Blocks the heavy things.', resourceTypes: ['Image', 'Media', 'Font'] },
    { name: 'no-trackers', description: 'Blocks trackers.', hosts: ['ads.example', 'track.example/pixel'] },
  ],
  actions: [
    { type: 'click', description: 'Click an <element>.', paramsSchema: 'StepClickParams', returns: 'ClickResult' },
    { type: 'sleep', description: 'Wait.' },
  ],
  errorCodes: [
    { code: 'bad_request', status: 400, description: 'The request is | not valid.', retry: 'no', action: 'Fix <it>.', runbook: 'https://surfmonkey.newfoundcodes.com/operations/runbooks/#bad-request' },
    { code: 'timeout', status: 504, description: 'Too slow.', retry: 'maybe' },
  ],
  config: [
    { path: 'server.port', env: 'SURFMONKEY_SERVER_PORT', flag: 'port', type: 'int', default: '9876', doc: 'The port.', live: false },
    { path: 'server.host', env: 'SURFMONKEY_SERVER_HOST', flag: 'host', type: 'string', default: '', doc: 'The <host>.', live: true },
    { path: 'browser.pool', env: 'SURFMONKEY_BROWSER_POOL', flag: 'pool', type: 'int', default: '4', doc: 'The pool.' },
  ],
  metrics: [
    { name: 'surfmonkey_requests_total', type: 'counter', labels: ['method', 'status'], help: 'Requests | served.' },
    { name: 'surfmonkey_up', type: 'gauge', help: 'Alive.' },
  ],
  headers: [{ name: 'X-Request-ID', description: 'The id <of> a request.' }],
  keys: { modifiers: ['Control', 'Shift'], examples: ['Control+a', 'Enter'], keys: ['Enter', 'Tab', 'a'] },
  paperFormats: [{ name: 'A4', widthInches: 8.27, heightInches: 11.69, widthMm: 210, heightMm: 297 }],
  permissions: ['geolocation', 'notifications'],
  resourceTypes: ['Document', 'Image'],
  errorReasons: ['Failed', 'BlockedByClient'],
  waitUntil: ['load', 'networkidle', 'made-up'],
  cdpDenied: { 'Target.closeTarget': 'Closes a page.', 'Browser.close': 'Stops the browser | for all.' },
};
const pages = referencePages(ref);
const frontMatter = (text) => text.split('---\n')[1];

test('a page is its front matter, a blank line and its body', () => {
  assert.equal(
    page({ title: 'A "title"', description: 'About it.', order: 3, keywords: ['a', 'b c'], body: ['One.', '', 'Two.'] }),
    '---\ntitle: "A \\"title\\""\ndescription: "About it."\nsidebar:\n  order: 3\ngenerated: reference\neditUrl: false\nkeywords: ["a", "b c"]\n---\n\nOne.\n\nTwo.\n',
  );
  assert.match(page({ title: 't', description: 'd', order: 1, body: [] }), /keywords: \[\]\n/);
});

test('there is a page for each catalogue, in a file of its own', () => {
  assert.deepEqual(Object.keys(pages), [
    'devices.md', 'network-presets.md', 'block-presets.md', 'actions.md', 'error-codes.md', 'configuration.md', 'metrics.md',
    'headers.md', 'keys.md', 'paper-formats.md', 'permissions.md', 'resource-types.md', 'wait-strategies.md', 'cdp-denied.md',
  ]);
});

test('every page says that it is generated, has its own place in the sidebar and a title and a description that are text', () => {
  const orders = new Set();
  for (const [file, text] of Object.entries(pages)) {
    const front = frontMatter(text);
    assert.match(front, /\ngenerated: reference\neditUrl: false\n/, file);
    const order = Number(front.match(/sidebar:\n {2}order: (\d+)\n/)?.[1]);
    assert.ok(order > 0, `${file} has an order`);
    assert.ok(!orders.has(order), `${file} shares its place in the sidebar`);
    orders.add(order);
    for (const key of ['title', 'description']) {
      const value = JSON.parse(front.match(new RegExp(`^${key}: (.*)$`, 'm'))[1]);
      assert.equal(typeof value, 'string', `${file} ${key}`);
      assert.ok(value.length > 3, `${file} ${key} is not empty`);
    }
    assert.ok(text.endsWith('\n'), `${file} ends with a newline`);
  }
});

test('fmtBps says what a limit is in the units that a network is sold in', () => {
  assert.equal(fmtBps(0), 'unlimited');
  assert.equal(fmtBps(-1), 'unlimited');
  assert.equal(fmtBps(undefined), 'unlimited');
  assert.equal(fmtBps(62500), '500 kbit/s');
  assert.equal(fmtBps(51200), '410 kbit/s', 'rounded to the kilobit');
  assert.equal(fmtBps(125000), '1 Mbit/s', 'a round number has no decimals');
  assert.equal(fmtBps(196608), '1.6 Mbit/s');
  assert.equal(fmtBps(1250000), '10 Mbit/s');
});

test('the devices are grouped by category, in the order in which the categories appear', () => {
  const md = pages['devices.md'];
  assert.match(md, /\n4 device presets are built in\. /);
  assert.deepEqual([...md.matchAll(/^## (.*)$/gm)].map((m) => m[1]), ['Phone (2)', 'Tablet (1)', 'Desktop (1)']);
  assert.match(md, /\| Name \| Slug \| Viewport \| Scale \| Touch \| Mobile \| User agent \|\n\| --- \| --- \| --- \| --- \| --- \| --- \| --- \|\n\| iPhone 14 Pro \| `iphone-14-pro` \| 393×852 \| 3 \| yes \| yes \|/);
  assert.match(md, /\| Pixel 7 \| `pixel-7` \| 412×915 \| 2\.625 \| yes \| yes \| <span class="sm-type"><\/span> \|\n/, 'a device without a user agent has an empty cell');
  assert.match(md, /\| Desktop HD \| `desktop-hd` \| 1920×1080 \| 1 \| no \| no \|/);
});

test('the user agent of a device cannot end a cell or open a tag', () => {
  assert.match(pages['devices.md'], /<span class="sm-type">Mozilla\/5\.0 \(iPhone; &lt;CPU&gt; &quot;OS&quot; 16\) \\\| Safari<\/span>/);
});

test('the groups of devices are told apart by a blank line, and the last one has none after it', () => {
  const md = pages['devices.md'];
  assert.match(md, /\| Pixel 7 .*\n\n## Tablet \(1\)\n/);
  assert.match(md, /\| Desktop HD [^\n]*\n$/, 'the page ends with its own newline and no blank line');
  assert.doesNotMatch(md, /\n\n$/);
});

test('a network preset shows what it limits, and an offline one shows nothing to limit', () => {
  const md = pages['network-presets.md'];
  assert.match(md, /\| `slow-3g` \| 400 kbit\/s \| 400 kbit\/s \| 400 ms \| cellular3g \| Slow &lt;3G&gt; \\\| link \|\n/);
  assert.match(md, /\| `wifi` \| 30 Mbit\/s \| 15 Mbit\/s \| 2 ms \| — \|  \|\n/);
  assert.match(md, /\| `offline` \| — \| — \| — \| — \| No network\. \|\n/);
  assert.match(md, /```json title="Preset"\n\{\n {2}"url": "https:\/\/example\.com",\n {2}"networkPreset": "slow-3g"\n\}\n```/);
  assert.match(md, /```json title="Custom conditions"\n\{[^`]*"connectionType": "cellular3g"/);
});

test('the block presets list each preset, then the types of the first and the hosts of the second', () => {
  const md = pages['block-presets.md'];
  assert.match(md, /\| `fast-text` \| Blocks the heavy things\. \|\n\| `no-trackers` \| Blocks trackers\. \|\n/);
  assert.match(md, /\n## fast-text\n\nBlocks the resource types `Image`, `Media`, `Font` with an interception rule named `preset-fast-text`, which counts what it stopped\.\n/);
  assert.match(md, /\n## no-trackers \(2 entries\)\n\n.*\n\n`ads\.example`, `track\.example\/pixel`\n$/);
  assert.match(md, /"blockPresets": \[\n {4}"fast-text",\n {4}"no-trackers"\n {2}\]/);
});

test('the block presets page does without what the document does not have', () => {
  const md = referencePages({ ...ref, blockPresets: [{ name: 'no-trackers', hosts: ['a.example'] }] })['block-presets.md'];
  assert.doesNotMatch(md, /## fast-text/);
  assert.match(md, /## no-trackers \(1 entries\)/);
  assert.match(md, /\| `no-trackers` \|  \|\n/);
  const none = referencePages({ ...ref, blockPresets: undefined })['block-presets.md'];
  assert.match(none, /## no-trackers \(0 entries\)/);
});

test('the steps are a table that links the parameters of each to the page of Automate', () => {
  const md = pages['actions.md'];
  assert.match(md, /\nThe automation step language has 2 step types\./);
  assert.match(md, /\| `click` \| Click an &lt;element&gt;\. \| \[StepClickParams\]\(\/api\/endpoints\/automate\/#schema-stepclickparams\) \| `ClickResult` \|\n/);
  assert.match(md, /\| `sleep` \| Wait\. \| — \| — \|\n/);
  assert.match(md, /\n:::note\n.*\n:::\n$/s, 'the note is the last thing on the page');
  assert.match(md, /"type": "click",\n {6}"selector": "button\[type=submit\]"/, 'the example script is written out');
});

test('the error codes carry their own anchor, which is where the type of a problem document goes', () => {
  const md = pages['error-codes.md'];
  assert.match(md, /\| <a id="bad_request" class="sm-anchor-target"><\/a>`bad_request` \| 400 \| The request is \\\| not valid\. \| no \| Fix &lt;it&gt;\. \[Runbook\]\(\/operations\/runbooks\/#bad-request\) \|\n/);
  assert.match(md, /\| <a id="timeout" class="sm-anchor-target"><\/a>`timeout` \| 504 \| Too slow\. \| maybe \|  \|\n/, 'no runbook, no link, no stray space');
  assert.doesNotMatch(md, /\]\(https:\/\/surfmonkey/, 'a link to the site is a link on the site');
});

test('the configuration is a table for each section, in the order that the sections appear', () => {
  const md = pages['configuration.md'];
  assert.match(md, /\nAll 3 settings, grouped by section\./);
  assert.deepEqual([...md.matchAll(/^## (.*)$/gm)].map((m) => m[1]), ['server', 'browser']);
  assert.match(md, /\| `server\.port` \| `SURFMONKEY_SERVER_PORT` \| `--port` \| int \| `9876` \| The port\. \|\n/);
  assert.match(md, /\| `server\.host` \| `SURFMONKEY_SERVER_HOST` \| `--host` \| string \| — \| The &lt;host&gt;\. \*\*Reloads live\.\*\* \|\n/);
  assert.match(md, /\| `browser\.pool` \| `SURFMONKEY_BROWSER_POOL` \| `--pool` \| int \| `4` \| The pool\. \|\n/);
});

test('the metrics say what labels they have, if they have any', () => {
  const md = pages['metrics.md'];
  assert.match(md, /\| `surfmonkey_requests_total` \| counter \| `method`, `status` \| Requests \\\| served\. \|\n/);
  assert.match(md, /\| `surfmonkey_up` \| gauge \| — \| Alive\. \|\n/);
});

test('the small catalogues are written as they are given', () => {
  assert.match(pages['headers.md'], /\| `X-Request-ID` \| The id &lt;of&gt; a request\. \|\n\n## Security headers\n/);
  const keys = pages['keys.md'];
  assert.match(keys, /\*\*Modifiers:\*\* `Control`, `Shift`\n\n\*\*Examples:\*\* `Control\+a`, `Enter`\n\n## All key names\n\n`Enter` · `Tab` · `a`\n$/);
  assert.match(pages['paper-formats.md'], /\| `A4` \| 8\.27 × 11\.69 \| 210 × 297 \|\n$/);
  assert.match(pages['permissions.md'], /\n`geolocation` · `notifications`\n\n```json\n/);
  assert.match(pages['resource-types.md'], /\n`Document` · `Image`\n\n## Error reasons\n\n.*\n\n`Failed` · `BlockedByClient`\n$/);
});

test('a wait strategy that the page has no words for is still listed', () => {
  const md = pages['wait-strategies.md'];
  assert.match(md, /\| `load` \| The `load` event fired: /);
  assert.match(md, /\| `networkidle` \| No network connections for at least 500 ms/);
  assert.match(md, /\| `made-up` \|  \|\n/);
});

test('the DevTools methods that are refused are listed in alphabetical order', () => {
  const md = pages['cdp-denied.md'];
  assert.ok(md.indexOf('`Browser.close`') < md.indexOf('`Target.closeTarget`'));
  assert.match(md, /\| `Browser\.close` \| Stops the browser \\\| for all\. \|\n\| `Target\.closeTarget` \| Closes a page\. \|\n$/);
});

test('generateReference writes the pages and a .gitignore that lists them', async () => {
  const dir = mkdtempSync(path.join(os.tmpdir(), 'reference-test-'));
  try {
    const docsDir = path.join(dir, 'docs');
    const referenceDir = path.join(docsDir, 'api', 'reference');
    const files = await generateReference(ref, { referenceDir, docsDir });
    const names = Object.keys(pages).sort();
    assert.deepEqual(files, names.map((n) => `api/reference/${n}`));
    assert.deepEqual(readdirSync(referenceDir).sort(), ['.gitignore', ...names].sort());
    for (const n of names) assert.equal(readFileSync(path.join(referenceDir, n), 'utf8'), pages[n], n);
    assert.equal(readFileSync(path.join(referenceDir, '.gitignore'), 'utf8'), ['# Generated by scripts/generate-api-reference.mjs', ...names, ''].join('\n'));
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
