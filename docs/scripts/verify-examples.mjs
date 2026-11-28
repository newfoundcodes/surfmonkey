/**
 * Runs the curl examples of the docs against a server, so that an example that stops working fails a build
 * instead of a reader.
 *
 *   node scripts/verify-examples.mjs [--base http://localhost:9876] [--only guides/sessions.md] [--list]
 *
 * It takes the shell blocks that call curl from every page that is written by hand (the pages that are
 * generated from the OpenAPI document are held to it by the contract test, and their request bodies are
 * skeletons, not requests; the cookbook is run by the examples workflow). The blocks of a page run in order in one shell, as a reader who follows the page
 * would run them, so a block can use the variables that an earlier one set. curl is wrapped: it fails on an
 * HTTP error status (and prints the answer), and every failure is recorded against the block that made it.
 *
 * What cannot run says why in verify-examples.json:
 *
 *   env       variables that the examples expect to find (the keys of the server of the run)
 *   setup     what a page that uses $SID and $PID starts with: a session with a page on the fixture site, which a
 *             reader of the page has made by the time they get to its examples; teardown closes it
 *   skip      blocks that are not run: an installer, a cluster, a host on the internet
 *   tolerate  blocks that are run and may fail, because they show an error on purpose or name something that only
 *             the reader has (an element of their page, a key that they made). `status` lists the HTTP statuses
 *             that such a block may get and `exit` the exit statuses of curl (28 is the end of the time that a
 *             stream was given: `seconds` is the time that the curl calls of the block get). Any other failure of
 *             the block is still one: a 415 or a 404 of a route is the page being wrong, not the reader's app
 *             being absent
 *
 * An entry names a file and, optionally, text that the block contains. An entry that matches no block fails the
 * run, so the list can only get shorter as the pages get better, and an entry without a reason is refused.
 *
 * Only curl and the tools that shape its answer (SAFE_COMMANDS) run on the machine of a verification. A block that
 * runs anything else (docker, kubectl, sudo, the installer of a package) is skipped, and `--list` says which.
 *
 * A block of a page that only sets variables (`P=localhost:9876/api/v1/sessions/$SID/pages/$PID`) runs with the
 * ones that call curl, since the examples after it use them.
 */
import { spawn } from 'node:child_process';
import { mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { localeCodes } from '../src/i18n.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
export const docsDir = path.resolve(here, '..', 'src', 'content', 'docs');
export const policyFile = path.join(here, 'verify-examples.json');

const SHELLS = new Set(['sh', 'bash', 'shell', 'zsh']);

/**
 * Every page of the docs that is written in English, as a path relative to the docs directory with forward slashes.
 * The translations are not run: the code of a translated page is the code of the page it translates, and
 * scripts/i18n.mjs fails a translation whose code is not, so running the English page runs both.
 */
export function pages(dir = docsDir, sub = '') {
  const out = [];
  for (const entry of readdirSync(path.join(dir, sub), { withFileTypes: true })) {
    const rel = sub ? `${sub}/${entry.name}` : entry.name;
    if (entry.isDirectory()) {
      if (!sub && localeCodes().includes(entry.name)) continue;
      out.push(...pages(dir, rel));
    } else if (/\.mdx?$/.test(entry.name)) out.push(rel);
  }
  return out.sort();
}

/** The programs that an example may run on the machine that verifies the docs: curl and the tools that shape its answer. */
export const SAFE_COMMANDS = new Set(['curl', 'jq', 'echo', 'printf', 'cat', 'head', 'tail', 'tee', 'base64', 'grep', 'sed', 'cut', 'sort', 'uniq', 'wc', 'tr', 'date', 'sleep', 'seq', 'test', '[', 'true', 'false', 'export', 'read', 'cd', 'set', ':']);

const KEYWORDS_BEFORE_COMMAND = new Set(['if', 'then', 'else', 'elif', 'do', 'while', 'until', '!', '{', 'time']);
const KEYWORDS_ALONE = new Set(['fi', 'done', 'esac', '}', 'in']);

/** The index of the parenthesis that closes the one opened just before `from`, skipping quotes and nested ones. */
function closing(text, from, open, close) {
  let depth = 1;
  for (let i = from; i < text.length; i++) {
    const c = text[i];
    if (c === '\\') i++;
    else if (c === "'") {
      const end = text.indexOf("'", i + 1);
      if (end < 0) return text.length;
      i = end;
    } else if (c === open) depth++;
    else if (c === close && --depth === 0) return i;
  }
  return text.length;
}

/**
 * The names of the programs that a block of shell runs: the first word of each command, in pipelines, lists,
 * substitutions and loops. It reads quotes, comments, line continuations and here-documents, so what is only text
 * (a JSON body, the answer shown in a comment) is not taken for a command. What it cannot make sense of is read
 * as a command, which keeps the result on the safe side: an unknown name is a block that does not run.
 */
export function commandNames(text) {
  const names = new Set();
  const heredocs = [];
  let command = true; // the next word is where a command starts
  let skipList = false; // the words of a `for` loop are not commands
  let i = 0;
  const end = text.length;
  while (i < end) {
    const c = text[i];
    if (c === '\n') {
      i++;
      if (heredocs.length) {
        for (const h of heredocs.splice(0)) {
          for (;;) {
            const eol = text.indexOf('\n', i);
            const line = text.slice(i, eol < 0 ? end : eol);
            i = eol < 0 ? end : eol + 1;
            if ((h.strip ? line.trim() : line) === h.tag || i >= end) break;
          }
        }
      }
      command = true;
      skipList = false;
    } else if (c === ' ' || c === '\t') i++;
    else if (c === '\\' && text[i + 1] === '\n') i += 2;
    else if (c === '#') i = text.indexOf('\n', i) < 0 ? end : text.indexOf('\n', i);
    else if (c === ';' || c === '|' || c === '&' || c === '(' || c === ')') {
      command = c !== ')';
      skipList = false;
      i++;
    } else if (c === '<' && text[i + 1] === '<' && text[i + 2] !== '<') {
      const m = /^<<(-?)\s*(?:'([^']*)'|"([^"]*)"|\\?([\w.-]+))/.exec(text.slice(i));
      if (m) {
        heredocs.push({ strip: m[1] === '-', tag: m[2] ?? m[3] ?? m[4] });
        i += m[0].length;
      } else i += 2;
    } else {
      // a word, with whatever is quoted or substituted inside it
      let word = '';
      let plain = true;
      while (i < end && !' \t\n;|&()<>'.includes(text[i])) {
        const d = text[i];
        if (d === '\\') {
          word += text[i + 1] ?? '';
          i += 2;
        } else if (d === "'") {
          const e = text.indexOf("'", i + 1);
          word += text.slice(i + 1, e < 0 ? end : e);
          plain = false;
          i = e < 0 ? end : e + 1;
        } else if (d === '"') {
          i++;
          plain = false;
          while (i < end && text[i] !== '"') {
            if (text[i] === '\\') i += 2;
            else if (text[i] === '$' && text[i + 1] === '(') {
              const e = closing(text, i + 2, '(', ')');
              commandNames(text.slice(i + 2, e)).forEach((n) => names.add(n));
              i = e + 1;
            } else if (text[i] === '`') {
              const e = text.indexOf('`', i + 1);
              commandNames(text.slice(i + 1, e < 0 ? end : e)).forEach((n) => names.add(n));
              i = e < 0 ? end : e + 1;
            } else word += text[i++];
          }
          i++;
        } else if (d === '$' && text[i + 1] === '(') {
          const e = closing(text, i + 2, '(', ')');
          commandNames(text.slice(i + 2, e)).forEach((n) => names.add(n));
          word += 'x';
          i = e + 1;
        } else if (d === '`') {
          const e = text.indexOf('`', i + 1);
          commandNames(text.slice(i + 1, e < 0 ? end : e)).forEach((n) => names.add(n));
          word += 'x';
          i = e < 0 ? end : e + 1;
        } else word += text[i++];
      }
      if (!word && plain) {
        // a redirection operator that begins with < or > on its own
        i++;
        continue;
      }
      if (!command) continue;
      if (/^[A-Za-z_][A-Za-z0-9_]*(\+)?=/.test(word)) continue; // an assignment: the command, if any, follows
      if (KEYWORDS_BEFORE_COMMAND.has(word)) continue;
      if (word === 'for') {
        skipList = true;
        command = false;
        continue;
      }
      if (KEYWORDS_ALONE.has(word)) {
        command = word === 'fi' || word === 'done' || word === 'esac' || word === '}' ? false : command;
        continue;
      }
      names.add(word.replace(/^.*\//, ''));
      command = false;
    }
    // `do` after the list of a for loop starts commands again
    if (skipList) {
      const m = /^\s*do\b/.exec(text.slice(i));
      if (m) {
        skipList = false;
        command = true;
        i += m[0].length;
      }
    }
  }
  return names;
}

/** The programs of a block that a run of the docs does not run. */
export const unsafeCommands = (text) => [...commandNames(text)].filter((n) => !SAFE_COMMANDS.has(n)).sort();

/**
 * Whether a page is made at build time from something else: from the OpenAPI document (its front matter says
 * `generated: ...`) or from a file of the repository (it says where to edit it, with `editUrl: ...`, the recipes of
 * the cookbook and the copies of the project files). What they are made from is held to the examples where it lives.
 */
export function isGenerated(text) {
  if (!text.startsWith('---')) return false;
  const end = text.indexOf('\n---', 3);
  return end > 0 && /^(generated|editUrl):\s*\S+/m.test(text.slice(0, end));
}

/** The fenced code blocks of a page, with the line of the opening fence (from 1). */
export function fencedBlocks(text) {
  const lines = text.split('\n');
  const blocks = [];
  for (let i = 0; i < lines.length; i++) {
    const open = /^(\s*)(`{3,}|~{3,})\s*([\w-]*)/.exec(lines[i]);
    if (!open) continue;
    const [, indent, fence, lang] = open;
    const body = [];
    let j = i + 1;
    for (; j < lines.length; j++) {
      const close = /^(\s*)(`{3,}|~{3,})\s*$/.exec(lines[j]);
      if (close && close[2][0] === fence[0] && close[2].length >= fence.length) break;
      // A fence that is indented in a list is indented the same in its lines.
      body.push(indent && lines[j].startsWith(indent) ? lines[j].slice(indent.length) : lines[j]);
    }
    blocks.push({ lang: lang.toLowerCase(), text: body.join('\n'), line: i + 1 });
    i = j;
  }
  return blocks;
}

export const callsCurl = (text) => /(^|[\s|;(&`])curl\s/.test(text);

/** Whether a block does nothing but set variables, which is what the examples after it need. */
export function onlySetsVariables(text) {
  const lines = text.split('\n').filter((l) => l.trim() && !l.trim().startsWith('#'));
  return lines.length > 0 && lines.every((l) => /^\s*(export\s+)?[A-Za-z_][A-Za-z0-9_]*=[^`]*$/.test(l) && !/\$\(/.test(l));
}

/** The shell blocks of a page that call curl: the examples. */
export function curlBlocks(text) {
  return fencedBlocks(text).filter((b) => SHELLS.has(b.lang) && callsCurl(b.text));
}

/** The examples of a page, and between them the blocks that only set variables for them (marked `context`). */
export function exampleBlocks(text) {
  const all = fencedBlocks(text).filter((b) => SHELLS.has(b.lang));
  if (!all.some((b) => callsCurl(b.text))) return [];
  return all.filter((b) => callsCurl(b.text) || onlySetsVariables(b.text)).map((b) => (callsCurl(b.text) ? b : { ...b, context: true }));
}

/** Whether the examples of a page expect a session and a page that are there already. */
export const needsSession = (text) => /\$\{?(SID|PID)\b/.test(text);

/**
 * Decides what happens to each block: run, skip (with the reason) or tolerate (run, and a failure is not one).
 * Also returns the entries of the policy that matched nothing.
 */
export function plan(file, blocks, policy) {
  const used = new Set();
  const find = (list, kind, block) => {
    for (const [i, entry] of list.entries()) {
      if (entry.file === file && (entry.contains === undefined || block.text.includes(entry.contains))) {
        used.add(`${kind}:${i}`);
        return entry;
      }
    }
    return null;
  };
  const planned = blocks.map((block) => {
    if (block.context) return { ...block, action: 'context' };
    const unsafe = unsafeCommands(block.text);
    if (unsafe.length) return { ...block, action: 'skip', reason: `runs ${unsafe.join(', ')}, which is not run on the machine of a verification`, automatic: true };
    const skip = find(policy.skip ?? [], 'skip', block);
    if (skip) return { ...block, action: 'skip', reason: skip.reason };
    const tolerate = find(policy.tolerate ?? [], 'tolerate', block);
    if (tolerate) return { ...block, action: 'tolerate', reason: tolerate.reason, status: tolerate.status ?? [], exit: tolerate.exit ?? [], seconds: tolerate.seconds };
    return { ...block, action: 'run' };
  });
  return { planned, used };
}

/** Problems with the policy itself: entries without a reason or a file that does not exist. */
export function policyProblems(policy, files) {
  const problems = [];
  for (const kind of ['skip', 'tolerate']) {
    for (const entry of policy[kind] ?? []) {
      const name = `${kind} ${JSON.stringify(entry.file)}${entry.contains ? ` containing ${JSON.stringify(entry.contains)}` : ''}`;
      if (!entry.reason || !String(entry.reason).trim()) problems.push(`${name}: no reason`);
      if (!files.includes(entry.file)) problems.push(`${name}: no such page`);
      const list = (key, ok) => entry[key] !== undefined && (kind !== 'tolerate' || !Array.isArray(entry[key]) || !entry[key].length || !entry[key].every((n) => Number.isInteger(n) && ok(n)));
      if (list('status', (n) => n >= 400 && n <= 599)) problems.push(`${name}: status is a list of HTTP error statuses, and only for tolerate`);
      if (list('exit', (n) => n > 0 && n < 100)) problems.push(`${name}: exit is a list of exit statuses of curl, and only for tolerate`);
      if (entry.seconds !== undefined && (kind !== 'tolerate' || !(entry.seconds > 0 && entry.seconds <= 120))) problems.push(`${name}: seconds is a time of up to 120, and only for tolerate`);
      if (kind === 'tolerate' && !entry.status?.length && !entry.exit?.length) problems.push(`${name}: names no status and no exit status, so there is nothing that it tolerates`);
    }
  }
  return problems;
}

/**
 * The shell program of one page: the wrapper of curl, what the page starts with, then each block in order, each marked
 * with its number. The wrapper makes an HTTP error a failure and records it against the block, with its status.
 */
export function pageScript(blocks, { setup = '', teardown = '' } = {}) {
  const parts = [
    '# generated by verify-examples.mjs',
    'curl() {',
    '  local fail=--fail-with-body arg err rc status',
    '  # curl refuses --fail and --fail-with-body together: an example that asks for -f gets the one that it asked for',
    '  for arg in "$@"; do',
    '    case $arg in --fail | --fail-with-body | -[!-]*f*) fail= ;; esac',
    '  done',
    '  err=$(mktemp "$VERIFY_DIR/err.XXXXXX")',
    '  command curl --silent --show-error ${fail:+"$fail"} --max-time "${MAXTIME:-120}" "$@" 2>"$err"',
    '  rc=$?',
    '  cat "$err" >&2',
    '  if [ "$rc" -ne 0 ] && [ -n "${BLOCK:-}" ]; then',
    '    status=$(sed -n \'s/^curl: (22) The requested URL returned error: \\([0-9][0-9]*\\).*/\\1/p\' "$err" | head -n 1)',
    '    printf "%s %s %s\\n" "$BLOCK" "$rc" "${status:-0}" >>"$VERIFY_FAILS"',
    '  fi',
    '  rm -f "$err"',
    '  return "$rc"',
    '}',
  ];
  if (setup) parts.push(setup, 'printf "@@ setup %s\\n" "$?"');
  if (teardown) parts.push(`trap '${teardown.replace(/'/g, "'\\''")}' EXIT`);
  blocks.forEach((block, i) => {
    // What the last block printed may not end with a newline, and the marker has to start a line.
    parts.push(`BLOCK=${i} MAXTIME=${block.seconds ?? 120}`, `printf '\\n@@ block ${i} (line ${block.line})\\n'`, block.text, '');
  });
  return parts.join('\n');
}

/**
 * The environment that the examples run in: the one of the caller without a proxy, which would stand between curl and
 * the server on this machine, and without the settings of a Surfmonkey of the caller, which are not those of the run.
 */
export function cleanEnv(env) {
  return Object.fromEntries(Object.entries(env).filter(([name]) => !/^(https?|all)_proxy$/i.test(name) && !name.startsWith('SURFMONKEY_')));
}

function runShell(script, env, cwd, timeoutMs) {
  return new Promise((resolve) => {
    const child = spawn('bash', ['-c', script], { env, cwd, stdio: ['ignore', 'pipe', 'pipe'] });
    let out = '';
    const take = (d) => {
      out += d;
      if (out.length > 4_000_000) out = out.slice(-2_000_000);
    };
    child.stdout.on('data', take);
    child.stderr.on('data', take);
    const timer = setTimeout(() => child.kill('SIGKILL'), timeoutMs);
    child.on('close', (code) => {
      clearTimeout(timer);
      resolve({ code, out });
    });
  });
}

/** What curl said when it failed, for a report. */
const describe = (f) => (f.rc === 22 && f.status ? `HTTP ${f.status}` : `curl exit status ${f.rc}`);

/** Runs the blocks of one page; returns what failed, with the part of the output that belongs to the block. */
export async function runPage(file, planned, { base, env: extra = {}, setup = '', teardown = '', timeoutMs = 600_000 }) {
  const work = mkdtempSync(path.join(os.tmpdir(), 'verify-examples-'));
  const fails = path.join(work, 'fails');
  writeFileSync(fails, '');
  const run = planned.filter((b) => b.action !== 'skip');
  const env = { ...cleanEnv(process.env), ...extra, VERIFY_FAILS: fails, VERIFY_DIR: work, BASE: extra.BASE ?? base, HOME: work, LC_ALL: 'C' };
  try {
    const { out } = await runShell(pageScript(run, { setup, teardown }), env, work, timeoutMs);
    const failed = new Map();
    for (const line of readFileSync(fails, 'utf8').split('\n').filter(Boolean)) {
      const [n, rc, status] = line.split(' ').map(Number);
      failed.set(n, [...(failed.get(n) ?? []), { rc, status }]);
    }
    const ran = new Set(out.match(/^@@ block (\d+) /gm)?.map((m) => Number(m.split(' ')[2])));
    const problems = [];
    const started = /^@@ setup (\d+)$/m.exec(out);
    if (setup && (!started || started[1] !== '0')) {
      problems.push({ block: { line: 0, text: 'setup' }, message: 'the session that the page starts with could not be made', output: out.slice(0, 2000).trim() });
    }
    run.forEach((block, i) => {
      if (block.action === 'context') return;
      if (!ran.has(i)) {
        problems.push({ block, message: 'never ran: the page stopped before it', output: '' });
        return;
      }
      let bad = failed.get(i) ?? [];
      // A block that may fail may get the statuses that its entry lists, and nothing else.
      if (block.action === 'tolerate') bad = bad.filter((f) => !((f.rc === 22 && block.status.includes(f.status)) || block.exit.includes(f.rc)));
      if (!bad.length) return;
      const start = out.indexOf(`@@ block ${i} `);
      const next = out.indexOf(`@@ block ${i + 1} `);
      const got = [...new Set(bad.map(describe))].join(', ');
      const may = block.action === 'tolerate' ? [...block.status.map((n) => `HTTP ${n}`), ...block.exit.map((n) => `curl exit status ${n}`)].join(', ') : '';
      const message = may ? `${got}, and the block may only get ${may}` : got;
      problems.push({ block, message, output: out.slice(start, next < 0 ? undefined : next).split('\n').slice(1).join('\n').trim() });
    });
    return { problems, ran: run.filter((b) => b.action !== 'context').length };
  } finally {
    rmSync(work, { recursive: true, force: true });
  }
}

export function loadPolicy(file = policyFile) {
  return JSON.parse(readFileSync(file, 'utf8'));
}

async function main(argv) {
  const args = { base: process.env.BASE ?? 'http://localhost:9876', only: [], list: false };
  for (let i = 0; i < argv.length; i++) {
    if (argv[i] === '--base') args.base = argv[++i];
    else if (argv[i] === '--only') args.only.push(argv[++i]);
    else if (argv[i] === '--list') args.list = true;
    else throw new Error(`unknown argument ${argv[i]}`);
  }
  const policy = loadPolicy();
  const files = pages();
  const wrong = policyProblems(policy, files);
  const used = new Set();
  const results = [];
  let counts = { run: 0, skipped: 0, tolerated: 0, blocks: 0 };
  for (const file of files) {
    if (args.only.length && !args.only.includes(file)) continue;
    const text = readFileSync(path.join(docsDir, file), 'utf8');
    if (isGenerated(text)) continue;
    const blocks = exampleBlocks(text);
    if (!blocks.length) continue;
    const { planned, used: usedHere } = plan(file, blocks, policy);
    usedHere.forEach((u) => used.add(`${file}|${u}`));
    const examples = planned.filter((b) => b.action !== 'context');
    counts.blocks += examples.length;
    counts.skipped += examples.filter((b) => b.action === 'skip').length;
    counts.tolerated += examples.filter((b) => b.action === 'tolerate').length;
    if (args.list) {
      for (const b of examples) console.log(`${file}:${b.line}\t${b.action}\t${b.reason ?? ''}`);
      continue;
    }
    const session = needsSession(text) ? { setup: (policy.setup ?? []).join('\n'), teardown: (policy.teardown ?? []).join('\n') } : {};
    const began = Date.now();
    const { problems, ran } = await runPage(file, planned, { base: args.base, env: policy.env, ...session });
    const seconds = Math.round((Date.now() - began) / 1000);
    counts.run += ran;
    results.push({ file, problems });
    const mark = problems.length ? 'FAIL' : 'ok  ';
    console.log(`${mark} ${file} (${ran} blocks run${examples.some((b) => b.action === 'skip') ? `, ${examples.filter((b) => b.action === 'skip').length} skipped` : ''}, ${seconds} s)`);
    for (const p of problems) {
      console.log(`     line ${p.block.line}: ${p.message}`);
      console.log(`       ${p.block.text.split('\n')[0].slice(0, 160)}`);
      for (const l of p.output.split('\n').slice(0, 8)) console.log(`       | ${l.slice(0, 200)}`);
    }
  }
  // An entry of the policy that matched nothing is stale, but only a run of every page can tell.
  const stale = [];
  if (!args.only.length) {
    for (const kind of ['skip', 'tolerate']) {
      (policy[kind] ?? []).forEach((entry, i) => {
        if (![...used].some((u) => u.endsWith(`|${kind}:${i}`) && u.startsWith(`${entry.file}|`))) stale.push(`${kind} ${JSON.stringify(entry.file)}${entry.contains ? ` containing ${JSON.stringify(entry.contains)}` : ''}: matches no block`);
      });
    }
  }
  const failed = results.flatMap((r) => r.problems).length;
  console.log(`\n${counts.blocks} blocks with curl on hand-written pages: ${counts.run} run, ${counts.skipped} skipped with a reason, ${counts.tolerated} allowed to fail, ${failed} failed`);
  for (const p of [...wrong, ...stale]) console.log(`policy: ${p}`);
  return failed || wrong.length || stale.length ? 1 : 0;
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

