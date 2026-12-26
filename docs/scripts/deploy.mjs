#!/usr/bin/env node
/**
 * Publishes the documentation to Cloudflare from this checkout: `npm run deploy` in docs/.
 *
 * It builds the site as .github/workflows/docs.yml does: the API client collections and the element picker that the site offers,
 * a Surfmonkey server that draws the social cards and prints the handbook, and the folders of the released versions
 * (tools/docsversions, from the tags, which it fetches first). A PDF over the 25 MiB that Cloudflare takes for one file (the
 * handbook) is saved again with its objects compressed, which drops nothing of it. The site is then uploaded with Wrangler
 * (docs/wrangler.jsonc).
 *
 *   npm run deploy               build and publish
 *   npm run deploy -- --dry-run  build, and let Wrangler read what it would upload without uploading it
 *
 * Needs Go, make, git, a Chrome and `npm install`. Wrangler opens a browser to log in when it is not logged in, or takes
 * CLOUDFLARE_API_TOKEN.
 */
import { execFileSync, spawnSync } from 'node:child_process';
import { mkdirSync, readdirSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { PDFDocument } from 'pdf-lib';

const docs = fileURLToPath(new URL('..', import.meta.url));
const root = path.join(docs, '..');
const work = path.join(docs, '.deploy');
const site = path.join(work, 'site'); // the folder that wrangler.jsonc uploads
const releases = path.join(work, 'releases');
const plan = path.join(work, 'plan.json');
const server = path.join(work, 'surfmonkey');

/** The most that Cloudflare takes for one file of a site. */
const MAX_FILE = 25 * 1024 * 1024;

function fail(message) {
  console.error(`deploy: ${message}`);
  process.exit(1);
}

function run(command, args, { cwd = root, env = {} } = {}) {
  console.log(`\n$ ${command} ${args.join(' ')}`);
  const { status, error } = spawnSync(command, args, { cwd, env: { ...process.env, ...env }, stdio: 'inherit' });
  if (error) fail(`${command}: ${error.message}`);
  if (status !== 0) fail(`${command} failed (see above)`);
}

/** The files under a folder that Cloudflare would not take. */
function tooBig(folder) {
  return readdirSync(folder, { recursive: true })
    .map((name) => path.join(folder, name))
    .filter((file) => statSync(file).isFile() && statSync(file).size > MAX_FILE);
}

/**
 * Saves a PDF again with its objects packed into compressed streams. Chrome writes the structure tree of a tagged PDF, which
 * is what a screen reader reads, as plain text, and in the handbook that is half of the file.
 */
async function pack(file) {
  const document = await PDFDocument.load(readFileSync(file), { updateMetadata: false, throwOnInvalidObject: true });
  writeFileSync(file, await document.save({ updateFieldAppearances: false, objectsPerTick: Infinity }));
  console.log(`deploy: packed ${path.relative(docs, file)} into ${(statSync(file).size / 1048576).toFixed(1)} MiB`);
}

// Without the --, `npm run deploy --dry-run` keeps the flag for npm, and this would publish. It is taken as meant, and taken out
// of the environment, where the npm of a release's build would read it too and only pretend to install.
const flags = process.argv.slice(2);
if (process.env.npm_config_dry_run === 'true') {
  delete process.env.npm_config_dry_run;
  if (!flags.includes('--dry-run')) flags.push('--dry-run');
}

// Wrangler is only used at the end, so it is looked for first and not found missing after the build.
if (spawnSync('npx', ['--no-install', 'wrangler', '--version'], { cwd: docs, stdio: 'ignore' }).status !== 0) {
  fail('Wrangler is not installed: run npm install in docs/');
}

rmSync(work, { recursive: true, force: true });
mkdirSync(releases, { recursive: true });

run('git', ['fetch', '--quiet', '--tags']);
const planned = execFileSync('go', ['run', './tools/docsversions', 'plan'], { cwd: root, encoding: 'utf8' });
writeFileSync(plan, planned);

run('make', ['collections-docs', 'picker-docs']);
run('go', ['build', '-o', server, './cmd/surfmonkey']);
for (const { id, sha } of JSON.parse(planned).versions) {
  run('bash', ['docs/scripts/build-snapshot.sh', id, sha, path.join(releases, id)]);
}
run('npm', ['run', 'build'], {
  cwd: docs,
  env: { SURFMONKEY: server, DOCS_OG_REQUIRE: '1', DOCS_HANDBOOK_REQUIRE: '1', DOCS_VERSIONS: '1' },
});

for (const file of [path.join(docs, 'dist'), releases].flatMap(tooBig)) {
  if (file.endsWith('.pdf')) await pack(file);
}
run('node', ['scripts/handbook.mjs', '--check'], { cwd: docs }); // tags, bookmarks and chapters are all still there

run('go', ['run', './tools/docsversions', 'assemble', '-root', 'docs/dist', '-plan', plan, '-snapshots', releases, '-out', site]);
run('go', ['run', './tools/docsversions', 'check', '-site', site]);
for (const file of tooBig(site)) fail(`${path.relative(site, file)} is over 25 MiB, which Cloudflare does not take`);

run('npx', ['--no-install', 'wrangler', 'deploy', ...flags], { cwd: docs });
