import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { after, test } from 'node:test';
import { fileURLToPath } from 'node:url';

// build-snapshot.sh builds the documentation of a release from its tag, which docs.yml does on a runner. These tests run it in a
// repository of their own with a make that only writes down how it was called and writes the site that the real one would.

const script = fileURLToPath(new URL('./build-snapshot.sh', import.meta.url));
const root = mkdtempSync(path.join(tmpdir(), 'build-snapshot-'));
after(() => rmSync(root, { recursive: true, force: true }));

const fakeMake = `#!/bin/sh
echo "$@" > "$FAKE_LOG.args"
env | grep -E '^(DOCS_|SITE_)' | sort > "$FAKE_LOG.env"
if [ "$1" = "-C" ]; then cd "$2" || exit 3; fi
pwd > "$FAKE_LOG.cwd"
git rev-parse HEAD > "$FAKE_LOG.head"
if [ -n "$FAKE_FAIL" ]; then echo "make: *** the build failed" >&2; exit 2; fi
if [ -n "$FAKE_NOSITE" ]; then exit 0; fi
mkdir -p docs/dist/.well-known
if [ -n "$FAKE_INDEX" ]; then printf '%s' "$FAKE_INDEX" > docs/dist/index.html; else printf '<a href="%s/">home</a>' "$SITE_BASE" > docs/dist/index.html; fi
echo contact > docs/dist/.well-known/security.txt
`;

let counter = 0;
const git = (cwd, ...args) => {
  const result = spawnSync('git', args, { cwd, encoding: 'utf8' });
  assert.equal(result.status, 0, `git ${args.join(' ')}: ${result.stderr}`);
  return result.stdout.trim();
};

/** A repository with two commits, and the folder of a make that is not make. */
function scene() {
  const dir = path.join(root, `scene-${++counter}`);
  const repo = path.join(dir, 'repo');
  const bin = path.join(dir, 'bin');
  mkdirSync(repo, { recursive: true });
  mkdirSync(bin);
  git(repo, 'init', '-q', '-b', 'main');
  git(repo, 'config', 'user.email', 'test@example.com');
  git(repo, 'config', 'user.name', 'Test');
  writeFileSync(path.join(repo, 'file.txt'), 'one\n');
  git(repo, 'add', '.');
  git(repo, 'commit', '-q', '-m', 'one');
  const first = git(repo, 'rev-parse', 'HEAD');
  writeFileSync(path.join(repo, 'file.txt'), 'two\n');
  git(repo, 'commit', '-q', '-am', 'two');
  const second = git(repo, 'rev-parse', 'HEAD');
  writeFileSync(path.join(bin, 'make'), fakeMake);
  chmodSync(path.join(bin, 'make'), 0o755);
  const log = path.join(dir, 'make');
  const run = (args, env = {}) =>
    spawnSync('bash', [script, ...args], {
      cwd: repo,
      encoding: 'utf8',
      env: { PATH: `${bin}:${process.env.PATH}`, HOME: process.env.HOME, TMPDIR: dir, FAKE_LOG: log, ...env },
    });
  const read = (suffix) => readFileSync(`${log}.${suffix}`, 'utf8').trim();
  return { dir, repo, first, second, out: path.join(dir, 'out'), run, read, called: () => existsSync(`${log}.args`) };
}

const worktrees = (repo) => git(repo, 'worktree', 'list', '--porcelain').split('\n').filter((line) => line.startsWith('worktree '));

test('it builds the commit that it is given, as the version that it is given, and leaves the checkout as it was', () => {
  const s = scene();
  const result = s.run(['v1', s.first, s.out]);
  assert.equal(result.status, 0, result.stderr);
  assert.equal(s.read('head'), s.first, 'make worked in a checkout of another commit');
  const args = s.read('args').split(' ');
  assert.deepEqual([args[0], args[2]], ['-C', 'docs']);
  assert.ok(!args[1].startsWith(s.repo), 'the worktree is inside the checkout');
  assert.equal(s.read('cwd').startsWith(s.repo), false);
  assert.equal(s.read('env'), ['DOCS_HANDBOOK_REQUIRE=1', 'DOCS_OG_REQUIRE=1', 'DOCS_VERSION=v1', 'SITE_BASE=/v1'].join('\n'));
  assert.equal(readFileSync(path.join(s.out, 'index.html'), 'utf8'), '<a href="/v1/">home</a>');
  assert.equal(readFileSync(path.join(s.out, '.well-known', 'security.txt'), 'utf8'), 'contact\n', 'the files that start with a dot are copied');
  assert.deepEqual(worktrees(s.repo), [`worktree ${s.repo}`], 'the worktree was not removed');
  assert.equal(existsSync(args[1]), false, 'the folder of the worktree is still there');
  assert.equal(git(s.repo, 'rev-parse', 'HEAD'), s.second);
  assert.equal(git(s.repo, 'status', '--porcelain'), '');
  assert.equal(readFileSync(path.join(s.repo, 'file.txt'), 'utf8'), 'two\n');
  assert.match(result.stdout, /v1 at [0-9a-f]+, served under \/v1\//);
});

test('the base of the whole site goes in front of the id, and the switcher of the root is not asked for', () => {
  const s = scene();
  const result = s.run(['v2', s.first, s.out], { SITE_BASE: '/surfmonkey/', SITE_URL: 'https://me.github.io', DOCS_VERSIONS: '1' });
  assert.equal(result.status, 0, result.stderr);
  assert.equal(s.read('env'), ['DOCS_HANDBOOK_REQUIRE=1', 'DOCS_OG_REQUIRE=1', 'DOCS_VERSION=v2', 'SITE_BASE=/surfmonkey/v2', 'SITE_URL=https://me.github.io'].join('\n'));
  assert.equal(readFileSync(path.join(s.out, 'index.html'), 'utf8'), '<a href="/surfmonkey/v2/">home</a>');
});

test('it is run with three arguments, a version, a commit and an output that has nothing in it', () => {
  const s = scene();
  const usage = s.run([]);
  assert.equal(usage.status, 2);
  assert.match(usage.stderr, /build-snapshot\.sh ID COMMIT OUT_DIR/);
  assert.match(usage.stderr, /was made \(the accessibility of every page, the Lighthouse budgets\)\./, 'the usage ends where the description does');
  for (const [args, message] of [
    [['1', s.first, s.out], /is not the id of a version/],
    [['v1.2', s.first, s.out], /is not the id of a version/],
    [['next', s.first, s.out], /is not the id of a version/],
    [['v1', 'HEAD', s.out], /is not a commit/],
    [['v1', 'zzzzzzz', s.out], /is not a commit/],
    [['v1', 'abc', s.out], /is not a commit/],
  ]) {
    const result = s.run(args);
    assert.equal(result.status, 2, `${args}: ${result.stderr}`);
    assert.match(result.stderr, message);
  }
  mkdirSync(s.out);
  writeFileSync(path.join(s.out, 'old.html'), 'x');
  const full = s.run(['v1', s.first, s.out]);
  assert.equal(full.status, 2);
  assert.match(full.stderr, /is not empty/);
  assert.equal(s.called(), false, 'a build was started that should have been refused');
  rmSync(path.join(s.out, 'old.html'));
  assert.equal(s.run(['v1', s.first, s.out]).status, 0, 'an output folder that is empty is fine');
});

test('a commit that the checkout does not have is said to need the history and the tags', () => {
  const s = scene();
  const result = s.run(['v1', 'a'.repeat(40), s.out]);
  assert.equal(result.status, 1);
  assert.match(result.stderr, /the checkout has no commit a{40}: it needs the whole history and the tags \(fetch-depth: 0\)/);
  assert.equal(s.called(), false);
});

test('a build that fails leaves no output and no worktree', () => {
  const s = scene();
  const result = s.run(['v1', s.first, s.out], { FAKE_FAIL: '1' });
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /the build failed/);
  assert.equal(existsSync(s.out), false);
  assert.deepEqual(worktrees(s.repo), [`worktree ${s.repo}`]);
});

test('a build that left no site is refused', () => {
  const s = scene();
  const result = s.run(['v1', s.first, s.out], { FAKE_NOSITE: '1' });
  assert.equal(result.status, 1);
  assert.match(result.stderr, /the build of v1 left no site in docs\/dist/);
  assert.equal(existsSync(s.out), false);
});

test('a build for the root of the site, which a tag that does not read DOCS_VERSION would make, is refused', () => {
  const s = scene();
  const result = s.run(['v1', s.first, s.out], { FAKE_INDEX: '<a href="/guides/">guides</a>' });
  assert.equal(result.status, 1);
  assert.match(result.stderr, /the build of v1 is not for \/v1\/: its pages do not link there \(does the tag read DOCS_VERSION and SITE_BASE\?\)/);
  assert.equal(existsSync(s.out), false);
  assert.deepEqual(worktrees(s.repo), [`worktree ${s.repo}`]);
});
