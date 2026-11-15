---
title: Browser
description: Choosing the Chromium executable, sandbox and GPU flags, extra arguments, profile and download directories, proxies, pool size, recycling and defaults applied to every new page.
sidebar:
  order: 3
keywords: [browser, chromium path, no sandbox, pool size, user data dir, proxy, default viewport]
---

## Executable

```yaml
browser:
  source: auto      # auto | bundled | system
  path: ""          # a separately installed browser, e.g. /usr/bin/chromium or C:\Program Files\Google\Chrome\Application\chrome.exe
  bundleDir: ""     # where the embedded browser is unpacked; user cache directory when empty
```

Release binaries contain their own Chromium build (Chrome for Testing's `chrome-headless-shell`, see [Embedded browser](/concepts/embedded-browser/)), so the defaults need no attention: with `source: auto` the embedded browser is unpacked into `bundleDir` on first start and used from then on.

- `source: auto` — use `path` when it is set, otherwise the embedded browser, otherwise (slim builds without one) an installed browser found by [detection](/getting-started/installation/#which-browser-runs).
- `source: bundled` — only the embedded browser; the server refuses to start when the binary has none. Cannot be combined with `path`.
- `source: system` — only `path` or detection; the embedded browser is ignored.
- `path` — an explicit executable. Setting it always selects that browser, which is how you run a full Chrome, Brave or Edge instead of the headless shell.
- `bundleDir` — the unpack directory. Defaults to `~/.cache/surfmonkey/browser` (Linux), `~/Library/Caches/surfmonkey/browser` (macOS) or `%LocalAppData%\surfmonkey\browser` (Windows); the packages set `/var/cache/surfmonkey/browser`, `/usr/local/var/surfmonkey/browser` and `C:\ProgramData\Surfmonkey\browser`. It must be writable by the service user unless the browser was unpacked there beforehand (`surfmonkey browser install`), and it must not be mounted `noexec`. Environment variables in the value are expanded.

`surfmonkey browser info` shows what `serve` would use; `surfmonkey doctor` launches it; `/api/v1/system/info` reports `browserRuntime.source`, the executable and the embedded build at run time.

## Process flags

```yaml
browser:
  headless: true
  noSandbox: false
  sandboxFallback: true
  disableGpu: true
  ignoreCertificateErrors: false
  args: ["--disable-dev-shm-usage", "--lang=en-US"]
  env: ["TZ=UTC"]
```

- `headless: false` opens real windows — only useful on a desktop for debugging, and only with a system browser: the embedded headless shell has no windows and ignores the setting.
- `noSandbox: true` disables Chromium's sandbox explicitly. It is implied when Surfmonkey runs as **root** (Chromium refuses to sandbox as root) and is also what the fallback below switches on. Prefer running as an unprivileged user with the sandbox on; the packages and the official image do.
- `sandboxFallback` (Linux only, default `true`): when the browser fails to start with the sandbox enabled — user namespaces disabled or restricted by AppArmor, as on Ubuntu 24.04 without a profile — retry once with `--no-sandbox`, log a warning and report `sandbox: false`, `sandboxFallback: true` in `/health` and `/api/v1/system/info`. Set it to `false` to fail instead, which is the right choice when the sandbox is a hard requirement of your threat model.
- `disableGpu` keeps rendering on the CPU, which is the stable choice on servers without a GPU. Turn it off on machines with a working GPU stack if you need WebGL performance.
- `ignoreCertificateErrors` is global; per request `ignoreHttpsErrors` is safer.
- `args` are passed verbatim; `--disable-dev-shm-usage` is useful in containers with a small `/dev/shm`. Avoid flags that conflict with what Surfmonkey sets (window size, headless, remote debugging).
- `env` adds variables to the Chromium process.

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

Applies to every page of every process. Sessions can override it with their own `proxy`; one-shot requests can set `proxy` for their throwaway context. Authentication for proxies is answered from the page's `credentials`.

## Pool

```yaml
browser:
  poolSize: 1
  maxPagesPerBrowser: 64
  recycleAfterPages: 0
  startupTimeout: 45s
  restartBackoff: 2s
```

- `poolSize` Chromium processes run in parallel; sessions are placed on the least loaded. Two to four processes on a multi-core host improve isolation and throughput; more than that rarely helps on one machine.
- `maxPagesPerBrowser` caps open pages per process.
- `recycleAfterPages` restarts a process after it opened that many pages (once no page is open on it) to reclaim memory. 500–2000 is reasonable for scraping workloads.
- `startupTimeout` bounds process start; raise it on slow disks or cold container starts.
- `restartBackoff` is the initial delay before relaunching a crashed process; it doubles per failed attempt up to one minute.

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
| `browser.args`, `browser.env` | — |
| `browser.userDataDir`, `browser.downloadDir` | temporary |
| `browser.proxy`, `browser.proxyBypass` | — |
| `browser.language` | `en-US,en` |
| `browser.userAgent` | — |
| `browser.poolSize` | `1` |
| `browser.recycleAfterPages` | `0` |
| `browser.startupTimeout` | `45s` |
| `browser.restartBackoff` | `2s` |
| `browser.defaultViewport.width/height/deviceScaleFactor/mobile` | `1280`/`800`/`1`/`false` |
| `browser.defaultTimezone`, `browser.defaultLocale` | — |
| `browser.blockedUrls` | — |
| `browser.maxPagesPerBrowser` | `64` |
