import assert from 'node:assert/strict';
import http from 'node:http';
import test from 'node:test';
import {
  SAFE_COMMANDS,
  callsCurl,
  cleanEnv,
  commandNames,
  curlBlocks,
  exampleBlocks,
  fencedBlocks,
  isGenerated,
  loadPolicy,
  needsSession,
  onlySetsVariables,
  pageScript,
  pages,
  plan,
  policyProblems,
  runPage,
  unsafeCommands,
} from './verify-examples.mjs';

const md = (lines) => lines.join('\n');
const names = (text) => [...commandNames(text)].sort();

test('fenced blocks come with their language and the line they start on', () => {
  const text = md(['# T', '', '```sh', 'curl a', '```', '', '~~~bash', 'curl b', '~~~', '', '```', 'plain', '```']);
  assert.deepEqual(
    fencedBlocks(text).map((b) => [b.lang, b.text, b.line]),
    [['sh', 'curl a', 3], ['bash', 'curl b', 7], ['', 'plain', 11]],
  );
});

test('a fence that is indented in a list loses its indent, and a longer fence holds shorter ones', () => {
  const text = md(['1. step', '', '   ```sh', '   curl one', '   curl two', '   ```', '', '````md', '```sh', 'curl inside', '```', '````']);
  const [list, outer] = fencedBlocks(text);
  assert.equal(list.text, 'curl one\ncurl two');
  assert.equal(outer.lang, 'md');
  assert.equal(outer.text, '```sh\ncurl inside\n```');
});

test('only shell blocks that call curl are the ones that run', () => {
  const text = md(['```sh', 'curl x | jq .', '```', '```sh', 'echo curling', '```', '```yaml', 'run: curl x', '```', '```bash', 'X=$(curl -s y)', '```']);
  assert.deepEqual(curlBlocks(text).map((b) => b.line), [1, 10]);
  assert.ok(callsCurl('A=$(curl -s x)') && callsCurl('x | curl -d @- y') && callsCurl('  curl x'));
  assert.ok(!callsCurl('echo curling') && !callsCurl('# see curl.md'));
});

test('a block that only sets variables comes along with the examples of its page, because they use them', () => {
  assert.ok(onlySetsVariables('P=localhost:9876/api/v1/sessions/$SID/pages/$PID'));
  assert.ok(onlySetsVariables('# the page\nexport S=localhost:9876\nP=$S/pages'));
  assert.ok(!onlySetsVariables('P=$(curl -s x)'), 'a substitution runs a command');
  assert.ok(!onlySetsVariables('echo hello'));
  assert.ok(!onlySetsVariables(''));
  const text = md(['```sh', 'P=localhost:9876/p', '```', '```sh', 'echo hello', '```', '```sh', 'curl $P/x', '```']);
  assert.deepEqual(exampleBlocks(text).map((b) => [b.line, Boolean(b.context)]), [[1, true], [7, false]]);
  assert.deepEqual(exampleBlocks(md(['```sh', 'P=x', '```'])), [], 'a page without a curl example has nothing to run');
});

test('the examples of a page need a session when they name $SID or $PID', () => {
  assert.ok(needsSession('curl localhost:9876/api/v1/sessions/$SID/pages/$PID/click'));
  assert.ok(needsSession('curl ${SID}'));
  assert.ok(!needsSession('curl localhost:9876/api/v1/sessions/$SIDE'));
  assert.ok(!needsSession('curl localhost:9876/health'));
});

test('pages that are made at build time from something else are told by their front matter', () => {
  assert.ok(isGenerated('---\ntitle: "X"\ngenerated: openapi\n---\n\nbody'));
  assert.ok(isGenerated('---\ntitle: "X"\neditUrl: "https://github.com/a/b/edit/main/examples/x.sh"\n---\n\nbody'));
  assert.ok(!isGenerated('---\ntitle: "X"\n---\n\ngenerated: openapi\neditUrl: x'));
  assert.ok(!isGenerated('no front matter'));
});

test('the programs of a block are the first words of its commands, and not the text that it carries', () => {
  assert.deepEqual(names('curl -s localhost:9876/health | jq .status'), ['curl', 'jq']);
  assert.deepEqual(names('curl -X POST x -d \'{"a":"rm -rf /"}\''), ['curl'], 'a quoted body is text');
  assert.deepEqual(names('JOB=$(curl -s x)\nID=$(echo "$JOB" | jq -r .id)'), ['curl', 'echo', 'jq']);
  assert.deepEqual(names('X=`curl x`'), ['curl']);
  assert.deepEqual(names('A=1 B=2\ncurl x'), ['curl'], 'assignments are not commands');
  assert.deepEqual(names('curl x && docker run y || kubectl get z; sudo reboot'), ['curl', 'docker', 'kubectl', 'sudo']);
  assert.deepEqual(names('curl x \\\n  -H "A: b" \\\n  -d @-'), ['curl'], 'a continuation line is part of its command');
  assert.deepEqual(names('curl x # then rm -rf /\n# sudo not run'), ['curl'], 'a comment is text');
  assert.deepEqual(names('/usr/bin/curl x'), ['curl'], 'a program by its path is the program');
  assert.deepEqual(names('echo "$(docker ps)"'), ['docker', 'echo'], 'a substitution inside quotes runs');
  assert.deepEqual(names("echo '$(docker ps)'"), ['echo'], 'and one inside single quotes does not');
});

test('the lines of a here-document are text, and the commands after it are commands', () => {
  const block = md(['curl -X POST x -d @- <<\'JSON\'', '{ "cmd": "rm -rf /" }', 'JSON', 'jq . out.json']);
  assert.deepEqual(names(block), ['curl', 'jq']);
  assert.deepEqual(names(md(['cat <<-EOF', '\tsudo x', '\tEOF', 'curl y'])), ['cat', 'curl']);
});

test('loops and conditions run the commands inside them, and what a for loop walks over is not one', () => {
  assert.deepEqual(names(md(['for f in a.json b.json; do', '  curl -d @$f x', 'done'])), ['curl']);
  assert.deepEqual(names(md(['until [ "$(curl -s x)" = ok ]; do sleep 1; done'])), ['[', 'curl', 'sleep']);
  assert.deepEqual(names(md(['if curl -sf x; then', '  docker run y', 'fi'])), ['curl', 'docker']);
});

test('only curl and the tools that shape its answer may run on the machine that verifies the docs', () => {
  assert.deepEqual(unsafeCommands('curl -s x | jq . | head -c 100'), []);
  assert.deepEqual(unsafeCommands('curl x\nsudo install -d /etc/y\ndocker run z'), ['docker', 'sudo']);
  for (const name of ['curl', 'jq', 'echo', 'tee']) assert.ok(SAFE_COMMANDS.has(name), name);
  for (const name of ['sudo', 'docker', 'kubectl', 'rm', 'chmod', 'bash', 'sh', 'eval', 'python3', 'node', 'npx']) assert.ok(!SAFE_COMMANDS.has(name), name);
});

test('the policy names blocks by file and text, and says which of its entries matched nothing', () => {
  const blocks = [{ text: 'curl a', line: 1 }, { text: 'curl installer', line: 5 }, { text: 'curl 401', line: 9 }];
  const policy = {
    skip: [{ file: 'a.md', contains: 'installer', reason: 'installs' }, { file: 'b.md', reason: 'other page' }],
    tolerate: [{ file: 'a.md', contains: '401', status: [401], reason: 'shows an error' }, { file: 'a.md', contains: 'gone', status: [404], reason: 'stale' }],
  };
  const { planned, used } = plan('a.md', blocks, policy);
  assert.deepEqual(planned.map((b) => b.action), ['run', 'skip', 'tolerate']);
  assert.deepEqual([...used].sort(), ['skip:0', 'tolerate:0']);
  assert.equal(planned[1].reason, 'installs');
  assert.deepEqual(planned[2].status, [401]);
});

test('a block that runs other programs is skipped on its own, and the policy is not asked about it', () => {
  const blocks = [{ text: 'sudo apt install x\ncurl localhost:9876/health', line: 3 }];
  const { planned, used } = plan('a.md', blocks, { skip: [{ file: 'a.md', contains: 'apt', reason: 'would be stale' }] });
  assert.equal(planned[0].action, 'skip');
  assert.equal(planned[0].automatic, true);
  assert.match(planned[0].reason, /runs sudo/);
  assert.equal(used.size, 0, 'so an entry of the policy for it is one that matched nothing');
});

test('an entry without a reason, or for a page that does not exist, is refused', () => {
  const problems = policyProblems({ skip: [{ file: 'a.md', contains: 'x' }], tolerate: [{ file: 'nope.md', status: [404], reason: 'r' }] }, ['a.md']);
  assert.equal(problems.length, 2);
  assert.match(problems[0], /no reason/);
  assert.match(problems[1], /no such page/);
});

test('what a tolerated block may get has to be named, and be an error', () => {
  const entry = (extra) => policyProblems({ tolerate: [{ file: 'a.md', reason: 'r', ...extra }] }, ['a.md']);
  assert.deepEqual(entry({ status: [404, 504] }), []);
  assert.deepEqual(entry({ exit: [28], seconds: 5 }), []);
  assert.match(entry({})[0], /nothing that it tolerates/);
  assert.match(entry({ status: [200] })[0], /HTTP error statuses/);
  assert.match(entry({ status: [] })[0], /HTTP error statuses/);
  assert.match(entry({ status: ['404'] })[0], /HTTP error statuses/);
  assert.match(entry({ exit: [0] })[0], /exit statuses of curl/);
  assert.match(entry({ status: [404], seconds: 0 })[0], /seconds/);
  assert.match(entry({ status: [404], seconds: 500 })[0], /seconds/);
  assert.match(policyProblems({ skip: [{ file: 'a.md', reason: 'r', status: [404] }] }, ['a.md'])[0], /only for tolerate/);
});

test('the policy of the repository only names pages that exist and gives every entry a reason', () => {
  assert.deepEqual(policyProblems(loadPolicy(), pages()), []);
});

test('the pages that are run are the English ones: a translation has the code of the page it translates', () => {
  const all = pages();
  assert.ok(all.includes('getting-started/quick-start.md'));
  assert.deepEqual(all.filter((file) => /^(es)\//.test(file)), []);
});

test('the script of a page starts with what the page starts with, then runs the blocks in order, each one marked', () => {
  const script = pageScript([{ text: 'curl one', line: 4 }, { text: 'curl two', line: 12, seconds: 3 }], { setup: 'ID=7', teardown: 'echo bye' });
  assert.ok(script.indexOf('ID=7') < script.indexOf('@@ block 0 (line 4)'));
  assert.ok(script.indexOf('@@ block 0 (line 4)') < script.indexOf('curl one'));
  assert.ok(script.indexOf('curl one') < script.indexOf('@@ block 1 (line 12)'));
  assert.match(script, /BLOCK=0 MAXTIME=120\n/);
  assert.match(script, /BLOCK=1 MAXTIME=3\n/);
  assert.match(script, /trap 'echo bye' EXIT/);
  assert.match(script, /--fail-with-body/);
});

test('the environment of the examples has no proxy and none of the settings of a Surfmonkey of the caller', () => {
  const env = cleanEnv({ PATH: '/bin', HTTPS_PROXY: 'x', http_proxy: 'x', ALL_PROXY: 'x', SURFMONKEY_API_KEY: 'k', SURFMONKEY_BROWSER_PATH: '/b', NO_PROXY: 'localhost', LANG: 'C' });
  assert.deepEqual(env, { PATH: '/bin', NO_PROXY: 'localhost', LANG: 'C' });
});

// A server for the blocks to call: /ok answers 200, /id gives a value, /fail answers 500, /gone 404, /stream sends
// a line and then nothing for as long as the client stays, and whatever else 404.
async function withServer(fn) {
  const hits = [];
  const server = http.createServer((req, res) => {
    hits.push(req.url);
    const send = (code, body) => {
      res.writeHead(code, { 'Content-Type': 'text/plain' });
      res.end(body);
    };
    if (req.url === '/ok') send(200, 'fine');
    else if (req.url === '/id') send(200, 'abc123');
    else if (req.url === '/abc123/thing') send(200, 'thing');
    else if (req.url === '/fail') send(500, 'broken');
    else if (req.url === '/gone') send(404, 'gone');
    else if (req.url === '/stream') {
      res.writeHead(200, { 'Content-Type': 'text/event-stream' });
      res.write('data: hello\n\n');
    } else send(404, 'no');
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  try {
    await fn(`http://127.0.0.1:${server.address().port}`, hits);
  } finally {
    server.closeAllConnections();
    server.close();
  }
}

const block = (text, action = 'run', line = 1, extra = {}) => ({ text, line, action, status: [], exit: [], ...extra });

test('a block that gets an error status fails, and the answer is shown', async () => {
  await withServer(async (base) => {
    const { problems, ran } = await runPage('p.md', [block('curl $BASE/ok', 'run', 1), block('curl $BASE/fail', 'run', 5)], { base });
    assert.equal(ran, 2);
    assert.equal(problems.length, 1);
    assert.equal(problems[0].block.line, 5);
    assert.match(problems[0].message, /HTTP 500/);
    assert.match(problems[0].output, /broken/);
  });
});

test('an example that asks for -f or --fail itself still runs, and still fails on an error', async () => {
  await withServer(async (base) => {
    const { problems } = await runPage('p.md', [block('curl -sf $BASE/ok'), block('curl --fail -s $BASE/ok'), block('curl -sSf $BASE/gone', 'run', 7)], { base });
    assert.deepEqual(problems.map((p) => [p.block.line, p.message]), [[7, 'HTTP 404']]);
  });
});

test('the blocks of a page share what the earlier ones set, as a reader following the page would', async () => {
  await withServer(async (base) => {
    const { problems } = await runPage('p.md', [block('ID=$(curl $BASE/id)'), block('curl $BASE/$ID/thing', 'run', 4)], { base });
    assert.deepEqual(problems, []);
    const missing = await runPage('p.md', [block('curl $BASE/$NOPE/thing')], { base });
    assert.equal(missing.problems.length, 1, 'a variable that nothing set is a failure of the block that needs it');
  });
});

test('a block that only sets variables is run for the ones after it and is not counted as an example', async () => {
  await withServer(async (base) => {
    const { problems, ran } = await runPage('p.md', [block('P=$BASE', 'context'), block('curl $P/ok', 'run', 4)], { base });
    assert.deepEqual(problems, []);
    assert.equal(ran, 1);
  });
});

test('a failure inside a pipe or a substitution is still the failure of its block', async () => {
  await withServer(async (base) => {
    const { problems } = await runPage('p.md', [block('curl $BASE/fail | cat'), block('X=$(curl $BASE/fail)'), block('curl $BASE/ok')], { base });
    assert.deepEqual(problems.map((p) => p.block.text), ['curl $BASE/fail | cat', 'X=$(curl $BASE/fail)']);
  });
});

test('a skipped block does not run', async () => {
  await withServer(async (base) => {
    const { problems, ran } = await runPage('p.md', [block('curl $BASE/fail', 'skip'), block('curl $BASE/ok')], { base });
    assert.deepEqual(problems, []);
    assert.equal(ran, 1);
  });
});

test('a tolerated block may get the statuses of its entry, and any other status is a failure', async () => {
  await withServer(async (base) => {
    const ok = await runPage('p.md', [block('curl $BASE/gone', 'tolerate', 1, { status: [404, 504] })], { base });
    assert.deepEqual(ok.problems, []);
    const other = await runPage('p.md', [block('curl $BASE/fail', 'tolerate', 3, { status: [404, 504] })], { base });
    assert.equal(other.problems.length, 1);
    assert.match(other.problems[0].message, /HTTP 500, and the block may only get HTTP 404, HTTP 504/);
    const refused = await runPage('p.md', [block('curl $BASE/gone | cat; curl $BASE/fail', 'tolerate', 5, { status: [404] })], { base });
    assert.equal(refused.problems.length, 1, 'a block that has one tolerated failure and one that is not fails');
  });
});

test('a tolerated stream is cut after the seconds of its entry, and that is the exit status that it may get', async () => {
  await withServer(async (base) => {
    const began = Date.now();
    const cut = await runPage('p.md', [block('curl -N $BASE/stream', 'tolerate', 1, { exit: [28], seconds: 1 })], { base });
    assert.deepEqual(cut.problems, []);
    assert.ok(Date.now() - began < 20_000, 'it did not wait for the 120 seconds of an example');
    const unexpected = await runPage('p.md', [block('curl -N $BASE/stream', 'tolerate', 2, { status: [404], seconds: 1 })], { base });
    assert.equal(unexpected.problems.length, 1);
    assert.match(unexpected.problems[0].message, /curl exit status 28/);
  });
});

test('what a page starts with runs first, and a page that cannot start is a failure of its own', async () => {
  await withServer(async (base) => {
    const started = await runPage('p.md', [block('curl $BASE/$ID/thing')], { base, setup: 'ID=$(curl -s $BASE/id)\ntest -n "$ID"' });
    assert.deepEqual(started.problems, []);
    const broken = await runPage('p.md', [block('curl $BASE/ok')], { base, setup: 'false' });
    assert.equal(broken.problems.length, 1);
    assert.match(broken.problems[0].message, /could not be made/);
  });
});

test('what a page ends with runs even when a block fails', async () => {
  await withServer(async (base, hits) => {
    const { problems, ran } = await runPage('p.md', [block('curl $BASE/fail')], { base, teardown: 'command curl -s $BASE/closed' });
    assert.equal(problems.length, 1);
    assert.equal(ran, 1);
    assert.deepEqual(hits, ['/fail', '/closed']);
  });
});

test('the variables of the policy are in the environment of the blocks', async () => {
  await withServer(async (base) => {
    const ok = await runPage('p.md', [block('test "$ADMIN" = secret')], { base, env: { ADMIN: 'secret' } });
    assert.deepEqual(ok.problems, []);
  });
});
