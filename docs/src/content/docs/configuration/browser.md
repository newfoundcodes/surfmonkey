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
  path: ""   # auto-detect; or /usr/bin/chromium, /Applications/Google Chrome.app/Contents/MacOS/Google Chrome, C:\Program Files\Google\Chrome\Application\chrome.exe
```

Leave empty to let Surfmonkey [find a browser](/getting-started/installation/#browser-detection). Set it when several browsers are installed or the binary lives somewhere unusual. `surfmonkey doctor` shows the resolved path and version.

## Process flags

```yaml
browser:
  headless: true
  noSandbox: false
  disableGpu: true
  ignoreCertificateErrors: false
  args: ["--disable-dev-shm-usage", "--lang=en-US"]
  env: ["TZ=UTC"]
```

- `headless: false` opens real windows — only useful on a desktop for debugging.
- `noSandbox: true` is required when Chromium runs as **root** or where user namespaces are unavailable (some container runtimes, older kernels). Prefer running as an unprivileged user with the sandbox on; the official image does.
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
