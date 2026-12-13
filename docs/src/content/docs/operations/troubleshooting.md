---
title: Troubleshooting
description: Symptoms, causes and fixes for the problems people actually hit — browser start-up, crashes, blank captures, timeouts, policy denials, fonts, memory, proxies and Windows/macOS specifics.
sidebar:
  order: 2
keywords: [troubleshooting, errors, browser not found, crash, blank screenshot, timeout, fonts]
---

Start with `surfmonkey doctor` on the host (as the service user when possible) and the server log with `logging.level: debug`. Then find your symptom below.

## Start-up

**`no Chromium based browser found … this build has no embedded browser`** — You are running a *slim* binary (`go install`, `make build-slim`); release binaries embed the browser and never print this. Either use a release build, or install Chromium/Chrome and set `browser.path` / `SURFMONKEY_BROWSER_PATH`. Under systemd, `PATH` is minimal; use an absolute path. Snap Chromium on Ubuntu is confined and often fails under services. `surfmonkey browser info` tells you which kind of binary you have.

**`this build does not embed a browser`** with `browser.source: bundled` — Same cause: the binary is slim. Rebuild with `make build` or switch `browser.source` to `auto`/`system`.

**`prepare embedded browser: create browser directory … permission denied`** — The service user cannot write `browser.bundleDir`. The packages create `/var/cache/surfmonkey/browser` (systemd `CacheDirectory=`), `C:\ProgramData\Surfmonkey\browser` and `/usr/local/var/surfmonkey/browser` with the right owner; for a bare binary pick a writable directory (`--browser.bundle-dir`) or unpack it beforehand as an administrator with `surfmonkey browser install --browser.bundle-dir <dir>` followed by `chmod -R a+rX <dir>`. Directories mounted `noexec` (some `/tmp`) cannot run the browser.

**`embedded browser archive does not match its manifest`** — The executable is corrupt or was modified. Re-download the release and compare with `SHA256SUMS`; `surfmonkey browser verify` reproduces the check.

**`browser failed to start within 45s`** or **`chrome failed to start`** — The log and `surfmonkey doctor` print a hint for the usual causes. Run the executable by hand as the service user (`surfmonkey browser path` prints it): `sudo -u surfmonkey "$(surfmonkey browser path)" --headless --disable-gpu --dump-dom about:blank`. Common causes: missing shared libraries in minimal images (`error while loading shared libraries: libnss3.so` — the hint lists the `apt`/`dnf` packages), user namespaces unavailable with `browser.sandboxFallback: false` (`Failed to move to new namespace`), no writable `HOME`/`XDG_*` (the unit sets them to `/var/lib/surfmonkey`), a read-only filesystem for the profile (`browser.userDataDir`). Raise `browser.startupTimeout` on slow disks.

**`running without the Chromium sandbox`** in the log — Not an error: Surfmonkey is running as root, or the sandbox failed and `browser.sandboxFallback` relaunched the browser without it (`browser exited right after it started with the sandbox enabled; restarting without it` is the same fallback, taken because the browser died within seconds of starting). Run as an unprivileged user with user namespaces enabled (on Ubuntu 24.04+ the Debian package's AppArmor profile handles the restriction; for a bare binary copy `/etc/apparmor.d/surfmonkey-browser` from the package and adapt the path) to get the sandbox back, or set `browser.noSandbox: true` to acknowledge the state and silence the warning.

**`address already in use`** — Another instance or process owns the port; change `server.port`.

**Configuration rejected** — The message names the key. Unknown keys mean a typo or a key from a newer version; durations need units (`30s`); lists in environment variables are comma separated.

## Crashes and instability

**`409 session_closed: browser process exited`**, `surfmonkey_browser_restarts_total` rising — Chromium died. Almost always memory: the OOM killer (check `dmesg`, container exit code 137) or `/dev/shm` exhaustion in containers (use `--shm-size=1g` and/or `--disable-dev-shm-usage`). Lower `security.maxConcurrentRequests`, set `browser.recycleAfterPages`, raise memory limits.

**`target crashed`** — One tab crashed (`Aw, Snap`): usually a page that exhausts the renderer. Retry; block heavy resource types; cap viewport sizes.

**Everything hangs after a while** — Check `surfmonkey_browser_pages_open` and `GET /api/v1/admin/browser/targets` for leaked pages (clients that create sessions and never close them with a long `maxTtl`). Lower TTLs; `POST /api/v1/admin/sessions/reap`.

## Captures

**Blank or incomplete screenshot/PDF** — The page was not ready: use `waitUntil: "networkidle"`, `waitForSelector` with `waitForVisible`, `waitForFunction` on an app flag, or `delayMs` for animations. For lazy images use `scrollToBottom`. Check `meta.navigation.status` — a 403/429 from the site renders an error page.

**Wrong language, currency or layout** — Set `locale`, `acceptLanguage`, `timezone`, and a realistic `userAgent`/`device`; some sites geo-locate by IP (use `proxy`).

**Fonts look wrong / boxes instead of characters** — Install fonts on the host or image (`fonts-noto-core`, `fonts-noto-cjk`, `fonts-noto-color-emoji`, `fonts-liberation`), set `waitForFonts: true`, keep `--font-render-hinting=none` for consistency.

**Cookie banners and overlays** — `hideSelectors`/`removeSelectors`, an `actions` step clicking accept, or pre-set the consent cookie with `cookies`.

**Full-page capture cut off** — Chromium's per-capture size limit; use `clip` regions or reduce `scale`.

**Transparent background not transparent** — `omitBackground: true` and the page must not paint a background; use `injectStyles: ["html,body{background:transparent!important}"]`.

**PDF prints mobile/print layout** — PDFs use print media by default; set `emulateMedia: "screen"` and a desktop `viewport`.

## Timeouts and slowness

**`504 timeout`** — Read the `detail`: lifecycle event (site never goes idle → use `load` or `networkalmostidle`), selector (wrong selector or element inside an iframe), function (never truthy). Increase `timeout` within `limits.maxOperationTimeout`; block media/fonts/analytics.

**`503 browser_unavailable`** — No slot within `security.queueTimeout`: the server is saturated or the pool is restarting. Check `surfmonkey_browser_slot_wait_seconds` and `surfmonkey_browser_instances_healthy`; scale or tune per [Performance tuning](/operations/performance-tuning/).

**Everything is slow** — CPU throttling in containers (`cpus` limit), `disableGpu` is fine but software rendering of huge pages costs; `networkidle` on chatty pages adds seconds; DNS resolution of the URL policy (slow resolvers) — check with `dig`.

## Policy and authentication

**`403 url_denied`** — The host resolved to a private/loopback/link-local address, matched `deniedHosts`, missed `allowedHosts`, used a blocked scheme or embedded credentials. For local development run with `--profile development` (it sets `security.urlPolicy.allowLocalhost: true`); for internal targets add them to `allowedHosts` *and* understand the SSRF implications. `host could not be resolved` is a DNS failure.

**`net::ERR_BLOCKED_BY_CLIENT` in `navigation_failed`** — A redirect or frame hit the policy (see the server log `navigation blocked by url policy`), or a `blockUrls`/rule matched the document.

**`401 unauthorized`** — Key missing or wrong header name (`security.apiKeyHeader`). **`403 forbidden`** on `/admin` — not an admin key, or remote access without `adminKeys`.

**`413 payload_too_large`** — Body above `server.maxBodyBytes`; check proxy limits too (`client_max_body_size`). **`415 unsupported_media_type`** — The body is sent with another content type than `application/json`; set `Content-Type: application/json`.

## Sessions and events

**`404 not_found` for a session I just created** — Behind a load balancer without affinity: the request landed on another instance. See [Scaling](/deployment/scaling/).

**SSE stream stalls or never starts** — A proxy buffers it: disable buffering (`proxy_buffering off`, `flushInterval`), raise read timeouts. With `EventSource` and keys, enable `security.allowQueryKey`.

**Dialogs block my script** — They are auto-handled by the dialog policy; check `GET …/dialogs`. `beforeunload` prompts appear on navigation away from dirty forms — the policy accepts them.

## Platform specifics

**Windows**: the embedded browser is unpacked into `C:\ProgramData\Surfmonkey\browser` on the first service start — allow a few seconds before the first health check. When using a system browser, remember the service runs as `LocalSystem` and cannot see per-user Chrome installs — install machine-wide or set `browser.path`. Logs are in `C:\ProgramData\Surfmonkey\logs`. Antivirus scanning of the profile directory slows start-up; exclude `%TEMP%` of the service or set `browser.userDataDir`.

**macOS**: Gatekeeper may quarantine a manually downloaded binary (`xattr -d com.apple.quarantine surfmonkey`); the browser it unpacks is not quarantined because Surfmonkey writes it itself. The daemon logs to `/usr/local/var/log/surfmonkey.log`. The embedded browser is native on both Intel and Apple Silicon; if you use a system browser, prefer a native arm64 build on Apple Silicon.

**Docker**: `--shm-size`, sandbox vs seccomp (see [Docker](/deployment/docker/)), `pids-limit` too low (Chromium spawns many threads), missing `tini` when using a custom image (zombie processes).

**Kubernetes**: readiness flapping during browser restarts is expected briefly; liveness must use `/livez`. `emptyDir` for `/dev/shm` with `medium: Memory`.

## Getting help

Include `surfmonkey version`, the request (minus secrets), the problem document, the server log lines with the same `requestId` and `surfmonkey doctor` output in [bug reports](https://github.com/newfoundcodes/surfmonkey/issues/new/choose).
