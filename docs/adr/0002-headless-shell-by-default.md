# 0002. Embed the headless shell by default and offer full Chrome as a flavour

- **Status:** Accepted
- **Date:** 2026-11-28
- **Topic:** Headless shell or Chrome
- **Summary:** The embedded browser is Chrome for Testing's `chrome-headless-shell`; the full `chrome` build is a second flavour that is chosen when the binary is built.

## Context

[0001](0001-embedded-browser.md) puts a Chromium into the binary. Chrome for Testing publishes two builds of every version for automation: `chrome-headless-shell`, a Chromium that only knows how to be headless, and the full `chrome`, which Puppeteer and Playwright start in the *new headless* mode and which can also open windows.

What Surfmonkey asks of a browser is to render: screenshots, PDFs, the DOM, emulation, interception and the DevTools Protocol, for requests that arrive over HTTP, usually on a server without a display and in a container with few libraries. What a few users need on top of that is not rendering: a window to watch, an extension, WebGPU, a codec or a system dialog that the shell does not have.

## Decision

The browser that a release embeds is the headless shell.

The full Chrome is a *flavour*. The lock file pins it under `flavors` at the same version as the shell (`tools/bundle lock` refuses to pin one flavour next to another at a different version), and `make build FLAVOR=chrome` (or `tools/bundle fetch --flavor chrome`) embeds it instead of the shell. Nothing else differs between the two builds: the API, the configuration and the commands are the same. The flavour is chosen when the binary is built and not when it starts, and `GET /api/v1/capabilities` reports it as `browser.flavor`, with `extensions` and `webgpu`, so that a client can ask what it is talking to.

What the shell cannot do is said and not worked around. `browser.headless: false` makes a default build use an installed browser when `browser.source` is `auto` (with a warning) and refuse to start when it is `bundled`.

## Alternatives

- **The full Chrome as the default.** It does more, but the binary is about 60 % larger, it needs the desktop libraries (the shell links against fewer: no GTK, no Wayland, no desktop services), and what it adds is not what a rendering server is for.
- **Both builds in one binary, chosen when the server starts.** One artifact for every need, paid for with two browsers in every binary: about 260 MB of browser instead of 100 MB, for a build that most installations would never start.
- **No flavour; a browser of the system for everything that the shell cannot do.** That stays possible (`browser.path`, and the BSD builds do it). It gives up what the embedded builds have, one version and one set of checks, and a system's Chromium, Brave or Edge each bring their own.

## Consequences

- A default build behaves the same on every platform it ships for (`linux64`, `linux-arm64`, `mac-x64`, `mac-arm64` and `win64`), which is why a screenshot taken on a laptop matches the one that the Debian package takes.
- Visible windows, extensions, WebGPU, some video codecs and system dialogs need the Chrome flavour or the browser of the system, and the documentation says so where each comes up.
- The two flavours are not tested alike. The shell is tested on every change, and the golden images of the visual tests are its own. The full Chrome is fetched, built into a binary and put through the browser tests of `internal/bundled`, `internal/browser` and `internal/api` every night by the *Canary* workflow, which opens an issue when a night fails. It is checked less often than the default, and a change that only the Chrome flavour would show is found the next morning and not before the merge.
- The pins, the reproducibility check and the weekly update cover both flavours on every platform, so each new Chromium version costs two builds per platform to pin and to rebuild.
- Moving the default would be a new record: it changes what a release is made of, and the sizes and libraries above are what it would be weighed against.

## Links

- [Embedded browser](../src/content/docs/concepts/embedded-browser.md#why-chrome-headless-shell): why the shell, and the full Chrome flavour.
- [Installation](../src/content/docs/getting-started/installation.md#which-browser-runs): which browser runs.
- [`.github/workflows/canary.yml`](../../.github/workflows/canary.yml)
