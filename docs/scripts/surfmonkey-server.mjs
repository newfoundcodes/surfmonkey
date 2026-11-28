/**
 * The Surfmonkey server that a build script draws with.
 *
 * The social cards (`og-images.mjs`) and the PDF handbook (`handbook.mjs`) are both made by Surfmonkey itself, and both
 * need the same three things: a server to talk to, a way to start one from a binary when none is running, and the
 * promise that starting it reads nothing of whoever runs the build. That is all this module is.
 *
 * Where the server comes from, in this order:
 *
 *   SURFMONKEY_URL      a server that is already running (SURFMONKEY_API_KEY is sent to it when it wants a key)
 *   SURFMONKEY          the binary of a server to start on a free port of this machine for the length of the run
 *
 * With neither, `withServer` returns `undefined` and the caller says what it is leaving out.
 */

import { spawn } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import path from 'node:path';

/** The settings of a server that has nothing to reach: it is given the HTML to draw and fetches nothing. */
export const DEFAULT_CONFIG = `# The server that a script of docs/scripts starts.
server:
  host: 127.0.0.1
browser:
  noSandbox: true # the runners do not let Chrome make its own sandbox
  proxy: direct:// # no proxy of this machine is wanted for a page that reaches nothing
`;

export function freePort() {
  return new Promise((resolve, reject) => {
    const probe = createServer();
    probe.once('error', reject);
    probe.listen(0, '127.0.0.1', () => {
      const { port } = probe.address();
      probe.close(() => resolve(port));
    });
  });
}

export const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

/** Waits until the server at `url` says it is healthy; `alive` says whether it is still worth waiting. */
export async function waitHealthy(url, { timeoutMs = 90_000, alive = () => true, fetchImpl = fetch } = {}) {
  const deadline = Date.now() + timeoutMs;
  let last = 'it did not answer';
  while (Date.now() < deadline) {
    if (!alive()) throw new Error('the server stopped before it was ready');
    try {
      const response = await fetchImpl(`${url}/health`, { signal: AbortSignal.timeout(2000) });
      if (response.ok) return;
      last = `/health answered ${response.status}`;
    } catch (e) {
      last = e.message;
    }
    await sleep(250);
  }
  throw new Error(`the server was not ready after ${Math.round(timeoutMs / 1000)} s: ${last}`);
}

/**
 * Starts the server `binary` on a free port of this machine, with a folder of its own for everything that it keeps (it
 * must not read the keys or the settings of whoever runs this), and without the proxy of the machine. `config` is the
 * text of its configuration file. Returns its `url` and `stop`, which ends it and removes its folder.
 */
export async function startServer(binary, { env = process.env, timeoutMs = 90_000, config = DEFAULT_CONFIG, name = 'docs' } = {}) {
  const work = mkdtempSync(path.join(tmpdir(), `surfmonkey-${name}-`));
  const port = await freePort();
  const configFile = path.join(work, 'server.yaml');
  writeFileSync(configFile, config);
  const childEnv = { ...env };
  for (const variable of ['HTTP_PROXY', 'HTTPS_PROXY', 'ALL_PROXY', 'http_proxy', 'https_proxy', 'all_proxy']) delete childEnv[variable];
  Object.assign(childEnv, {
    SURFMONKEY_SERVER_PORT: String(port),
    SURFMONKEY_LOGGING_LEVEL: 'warn',
    SURFMONKEY_DATA_DIR: path.join(work, 'data'),
    XDG_STATE_HOME: path.join(work, 'state'),
    XDG_CONFIG_HOME: path.join(work, 'config'),
    XDG_DATA_HOME: path.join(work, 'share'),
  });
  const child = spawn(binary, ['serve', '--config', configFile], { env: childEnv, stdio: ['ignore', 'pipe', 'pipe'] });
  let said = '';
  const listen = (chunk) => {
    said = (said + chunk).slice(-4000);
  };
  child.stdout.on('data', listen);
  child.stderr.on('data', listen);
  let exited = false;
  const gone = new Promise((resolve) => child.once('close', () => resolve((exited = true))));
  child.once('error', (e) => {
    said += `\n${e.message}`;
    exited = true;
  });

  const stop = async () => {
    if (!exited) {
      child.kill('SIGTERM');
      const killer = setTimeout(() => child.kill('SIGKILL'), 5000);
      await gone;
      clearTimeout(killer);
    }
    rmSync(work, { recursive: true, force: true });
  };
  const url = `http://127.0.0.1:${port}`;
  try {
    await waitHealthy(url, { timeoutMs, alive: () => !exited });
  } catch (e) {
    await stop();
    throw new Error(`${e.message}${said.trim() ? `\n${said.trim()}` : ''}`);
  }
  return { url, stop };
}

/**
 * Runs `fn({ url, apiKey })` with a server: the one at SURFMONKEY_URL, or one that it starts from SURFMONKEY with the
 * settings in `config`. Without either: `undefined`, and `fn` is not called.
 */
export async function withServer(env, fn, { healthTimeoutMs = 30_000, config = DEFAULT_CONFIG, name = 'docs' } = {}) {
  if (env.SURFMONKEY_URL) {
    const url = env.SURFMONKEY_URL.replace(/\/+$/, '');
    await waitHealthy(url, { timeoutMs: healthTimeoutMs });
    return fn({ url, apiKey: env.SURFMONKEY_API_KEY });
  }
  if (env.SURFMONKEY) {
    const server = await startServer(env.SURFMONKEY, { env, config, name });
    try {
      return await fn({ url: server.url });
    } finally {
      await server.stop();
    }
  }
  return undefined;
}
