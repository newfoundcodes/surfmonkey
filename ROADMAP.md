# Roadmap

Everything that is still missing, worth improving or known to be rough in Surfmonkey, organised by area. It is a working backlog, not a promise: items move up when someone needs them. Issues and pull requests referencing an entry here are welcome — see [CONTRIBUTING.md](CONTRIBUTING.md).

Each entry carries a priority and a rough size:

| Tag | Meaning |
| --- | --- |
| **P0** | Correctness, security or data-loss; should land before 1.0 |
| **P1** | High value, frequently asked for |
| **P2** | Useful, no hurry |
| **P3** | Exploratory or niche |
| **S / M / L** | Hours · days · weeks of work |

---

## 1. Fixes and rough edges

Things observed while building and testing the current code.

- [ ] **P3 · S — Windows on Arm runs the x64 headless shell through emulation.** Switch to a native build as soon as Chrome for Testing publishes `win-arm64`; the lock file already carries an `emulated` flag per platform. — *Blocked on Google: `tools/bundle lock` already picks the native build automatically the moment the bucket offers it, so this closes itself with the next lock refresh after that.*
- [ ] **P2 · S — A navigation that interrupts a `wait` with `function` ends the page for good.** The expression is polled inside the page; when a navigation cuts the poll short the step ends with "Inspected target navigated or closed (-32000)" as a `500`, and the engine then takes the page for closed, so every later step fails. Found by the browser checks of the documentation, about one run in six on a loaded two-core machine; they now wait for the address and the load state on the server side first. Retry the poll in the new document, or answer with a `409`/`504` that leaves the page usable.

## 2. Browser engine and rendering

- [ ] **P1 · S — Persistent user profiles.** `browser.userDataDir` is global; allow a per-session `profileDir` (allow-listed base directory) for long-lived logged-in profiles. — *Deferred: storage state export/import covers the "reuse a login" case without persisting profile directories, and per-session profiles would need the multi-tenancy work in §4 (isolated directories, quotas, cleanup) to be safe.*
- [ ] **P3 · M — Headful mode on Linux through Xvfb/Wayland helpers** for the `chrome` flavour (debugging and sites that refuse headless UAs). — *Docs only for now: run the `chrome` flavour under `xvfb-run` with `browser.headless: false`; no helper is shipped.*

## 3. API surface

- [ ] **P3 · M — gRPC / Connect transport** generated from the same operation table, for internal callers that prefer it. — *The session WebSocket covers the low-latency case and CBOR/MessagePack the binary-payload case; a second transport would double the surface to document and test without a concrete internal caller asking for it.*
