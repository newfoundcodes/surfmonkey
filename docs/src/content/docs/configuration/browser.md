---
title: Browser
description: Choosing the Chromium executable, sandbox and GPU flags, extra arguments, profile and download directories, proxies, host resolver rules, pool size and elasticity, recycling by pages, age or memory, and defaults applied to every new page.
sidebar:
  order: 3
keywords: [browser, chromium path, no sandbox, pool size, max pool size, user data dir, proxy, host rules, memory limit, default viewport]
---

## Executable

```yaml
browser:
  source: auto      # auto | bundled | system
  path: ""          # a separately installed browser, e.g. /usr/bin/chromium or C:\Program Files\Google\Chrome\Application\chrome.exe
  bundleDir: ""     # where the embedded browser is unpacked; user cache directory when empty
  cleanOnStart: true
```

Release binaries contain their own Chromium build (Chrome for Testing's `chrome-headless-shell`, see [Embedded browser](/concepts/embedded-browser/)), so the defaults need no attention: with `source: auto` the embedded browser is unpacked into `bundleDir` on first start and used from then on.

- `source: auto` — use `path` when it is set, otherwise the embedded browser, otherwise (slim builds without one) an installed browser found by [detection](/getting-started/installation/#which-browser-runs).
- `source: bundled` — only the embedded browser; the server refuses to start when the binary has none. Cannot be combined with `path`.
- `source: system` — only `path` or detection; the embedded browser is ignored.
- `path` — an explicit executable. Setting it always selects that browser, which is how you run a full Chrome, Brave or Edge instead of the headless shell.
- `bundleDir` — the unpack directory. Defaults to `~/.cache/surfmonkey/browser` (Linux), `~/Library/Caches/surfmonkey/browser` (macOS) or `%LocalAppData%\surfmonkey\browser` (Windows); the packages set `/var/cache/surfmonkey/browser`, `/usr/local/var/surfmonkey/browser` and `C:\ProgramData\Surfmonkey\browser`. It must be writable by the service user unless the browser was unpacked there beforehand (`surfmonkey browser install`), and it must not be mounted `noexec`. Environment variables in the value are expanded.

- `cleanOnStart` removes temporary unpack directories (`bundleDir/.tmp-*`) older than an hour that an interrupted start left behind, once the server has started. Other versions are kept; `surfmonkey browser clean` removes those.

`surfmonkey browser info` shows what `serve` would use; `surfmonkey doctor` launches it; `surfmonkey browser install --warm` unpacks it and starts it once so its font and shader caches are built before the first request; `/api/v1/system/info` reports `browserRuntime.source`, the executable and the embedded build at run time, and `/health` carries a short `embedded` summary (name, version, platform).

## Process flags

```yaml
browser:
  headless: true
  noSandbox: false
  sandboxFallback: true
  disableGpu: true
  ignoreCertificateErrors: false
  hardened: false
  args: ["--disable-dev-shm-usage", "--lang=en-US"]
  env: ["TZ=UTC"]
```

- `headless: false` opens real windows — only useful on a desktop for debugging. The embedded `chrome-headless-shell` has no windows: with `source: auto` the server then falls back to an installed system browser (logged as a warning), with `source: bundled` it refuses to start. A binary built with the full Chrome flavour (`make build FLAVOR=chrome`) opens windows itself, see [Embedded browser](/concepts/embedded-browser/#the-full-chrome-flavour). On a server without a display, run a headful browser under `xvfb-run` and leave `headless: true` unless you have a reason not to.
- `noSandbox: true` disables Chromium's sandbox explicitly. It is implied when Surfmonkey runs as **root** (Chromium refuses to sandbox as root) and is also what the fallback below switches on. Prefer running as an unprivileged user with the sandbox on; the packages and the official image do.
- `sandboxFallback` (Linux only, default `true` for ad-hoc runs and the container image): when the browser fails to start with the sandbox enabled — user namespaces disabled or restricted by AppArmor, as on Ubuntu 24.04 without a profile — or starts and exits within ten seconds (some builds, Alpine's Chromium among them, only find out that they cannot sandbox when they spawn their first helper process), retry once with `--no-sandbox`, log a warning and report `sandbox: false`, `sandboxFallback: true` in `/health` and `/api/v1/system/info`. The **packaged configurations set it to `false`**: the `.deb`/`.rpm` and `.pkg` run Surfmonkey as a dedicated user with an AppArmor profile, so a sandbox that does not come up is a misconfigured host that should fail loudly rather than quietly render without isolation. If the browser then exits just as quickly without the sandbox, the sandbox was not the cause and the configured setting is restored. Keep `true` only where the environment is not under your control (a container on an unknown runtime, a laptop) and treat the warning as a to-do. `surfmonkey doctor` prints the effective state and whether the fallback is armed.
- `disableGpu` keeps rendering on the CPU, which is the stable choice on servers without a GPU. Turn it off on machines with a working GPU stack if you need WebGL performance.
- `ignoreCertificateErrors` is global; per request `ignoreHttpsErrors` is safer.
- `args` are passed verbatim; `--disable-dev-shm-usage` is useful in containers with a small `/dev/shm`. Avoid flags that conflict with what Surfmonkey sets (window size, headless, remote debugging). A `--disable-features=` entry is merged into the list Surfmonkey already passes rather than replacing it.
- `env` adds variables to the Chromium process.

### Hardening profile

`hardened: true` runs Chromium with a command line meant for servers that render pages they do not control. Surfmonkey already starts the browser the way automation tools do (no first run, no default browser check, no background networking, no component updates, no extensions, no sync, no crash uploads, metrics recording only); the profile completes that baseline:

- **Nothing the browser starts on its own reaches the network**: field-trial and variations seed fetches, optimisation hints and model downloads, media-router discovery (DIAL, Cast), domain-reliability and crash reports, network-time and safe-browsing lookups, autofill and certificate-transparency component traffic, prerendering and search preconnects are switched off.
- **No local integrations or prompts**: background mode, speech, print preview, cloud import, account services, crash bubbles, info bars and permission prompts are gone (prompts are denied, not shown).
- **Device and advertising APIs are off**: WebUSB, WebHID, Web Bluetooth, Web Serial, WebNFC, WebAuthn, FedCM and digital credentials, Topics, FLEDGE, attribution reporting, shared storage, compute pressure and idle detection are disabled, so `navigator.usb` and friends do not exist in rendered pages.

Rendering is unaffected: pages load their own fonts, scripts, images, media and WebGL exactly as before; only what Chromium would do *besides* loading the page changes. `surfmonkey browser flags` prints the switches, `surfmonkey doctor` and `/api/v1/system/info` (`hardened`) report whether the profile is on, and a test in the repository checks the browser's command line and renders under it. Going further is a matter of `args`: `--js-flags=--jitless` removes V8's JIT (a large reduction of the attack surface at a cost in script speed), `--disable-3d-apis` removes WebGL, `--disable-remote-fonts` keeps pages from loading web fonts.

## Profile and downloads

```yaml
browser:
  userDataDir: ""   # temporary per process when empty
  downloadDir: ""   # temporary when empty; the packages set /var/lib/surfmonkey/downloads etc.
```

A persistent `userDataDir` keeps the disk cache between restarts; cookies and storage are per browser context and never persist. `downloadDir` is the parent of per-session download directories. Both need to be writable by the service user.

## Proxy

```yaml
browser:
  proxy: http://proxy.internal:3128      # also https://, socks4://, socks5://
  proxyBypass: "localhost,*.internal"
```

Applies to every page of every process. Sessions can override it with their own `proxy` and supply `proxyCredentials` (or `user:pass@` in the URL) for proxies that require authentication; one-shot requests can set `proxy` for their throwaway context. See [Sessions](/guides/sessions/#proxies-with-authentication).

## Host resolver rules

```yaml
browser:
  hostRules:
    - "MAP staging.example.com 10.0.0.5"
    - "MAP *.test 127.0.0.1:8080"
    - "EXCLUDE localhost"
```

`hostRules` are Chromium's `--host-resolver-rules`, applied to every page: `MAP <pattern> <address[:port]>` resolves matching names to the address without consulting DNS, `EXCLUDE <pattern>` exempts names from earlier rules. They make a staging back-end render under its production host name (so cookies, CORS and absolute links behave) and point test suites at local servers without editing `/etc/hosts` in the container. Entries are validated at start-up; the mapping is global, so per-tenant overrides belong in a proxy instead.

## Pool

```yaml
browser:
  poolSize: 1
  maxPoolSize: 0
  idleRetireAfter: 5m
  maxPagesPerBrowser: 64
  warmPages: 0
  recycleAfterPages: 0
  recycleAfter: 0
  maxRssMb: 0
  startupTimeout: 45s
  restartBackoff: 2s
```

- `poolSize` Chromium processes always run; sessions are placed on the least loaded. Two to four processes on a multi-core host improve isolation and throughput; more than that rarely helps on one machine.
- `maxPoolSize` lets the pool grow **on demand**: when every process is at `maxPagesPerBrowser`, another one is started, up to this many. `0` (or `poolSize`) keeps the pool fixed. On-demand processes are stopped again after `idleRetireAfter` without an open page, so the pool returns to `poolSize` after a burst.
- `maxPagesPerBrowser` caps open pages per process; with a fixed pool, requests beyond it get `429 limit_exceeded`.
- `warmPages` keeps that many blank pages ready in every process, each in a browser context of its own, so that a one-shot request takes one instead of making its context and page first (about 40 ms with the embedded browser). `0`, the default, keeps none. A ready page is a renderer process of its own, about 12 MB with the embedded browser and 35 MB with a full Chromium, and it comes on top of `maxPagesPerBrowser`. See [Ready pages](/concepts/browser-pool/#ready-pages) for what it does and [Performance tuning](/operations/performance-tuning/#ready-pages) for what it saves.
- `recycleAfterPages` restarts a process after it opened that many pages, `recycleAfter` once it is older than the duration, and `maxRssMb` when its process tree (browser, renderers, GPU) holds more resident memory than this many MiB (Linux, sampled every 5 s). A process that hits any of them stops taking new sessions and is replaced when its last page closes. 500–2000 pages is reasonable for scraping workloads; `maxRssMb` at a third of the container limit catches leaky pages before the OOM killer does.
- `startupTimeout` bounds process start; raise it on slow disks or cold container starts.
- `restartBackoff` is the initial delay before relaunching a crashed process; it doubles per failed attempt up to one minute.

See [Browser pool](/concepts/browser-pool/) for how placement, growth and draining work.

## Defaults for new pages

```yaml
browser:
  defaultViewport: { width: 1280, height: 800, deviceScaleFactor: 1, mobile: false }
  defaultTimezone: ""        # e.g. UTC
  defaultLocale: ""          # e.g. en-US
  language: "en-US,en"       # Accept-Language
  userAgent: ""              # browser default when empty
  blockedUrls: []            # patterns blocked on every page
```

These are applied in `init` of every page before session and request emulation. Set `defaultTimezone: UTC` and a fixed `defaultLocale` for reproducible renders; `blockedUrls` is the place for organisation-wide blocklists (trackers, known-bad hosts).

## Reference

| Key | Default |
| --- | --- |
| `browser.path` | auto |
| `browser.headless` | `true` |
| `browser.noSandbox` | `false` |
| `browser.disableGpu` | `true` |
| `browser.ignoreCertificateErrors` | `false` |
| `browser.hardened` | `false` |
| `browser.args`, `browser.env` | — |
| `browser.userDataDir`, `browser.downloadDir` | temporary |
| `browser.proxy`, `browser.proxyBypass` | — |
| `browser.language` | `en-US,en` |
| `browser.userAgent` | — |
| `browser.cleanOnStart` | `true` |
| `browser.hostRules` | — |
| `browser.poolSize` | `1` |
| `browser.maxPoolSize` | `0` |
| `browser.idleRetireAfter` | `5m` |
| `browser.recycleAfterPages` | `0` |
| `browser.recycleAfter` | `0` |
| `browser.maxRssMb` | `0` |
| `browser.startupTimeout` | `45s` |
| `browser.restartBackoff` | `2s` |
| `browser.defaultViewport.width/height/deviceScaleFactor/mobile` | `1280`/`800`/`1`/`false` |
| `browser.defaultTimezone`, `browser.defaultLocale` | — |
| `browser.blockedUrls` | — |
| `browser.maxPagesPerBrowser` | `64` |
| `browser.warmPages` | `0` |
