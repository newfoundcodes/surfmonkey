(async function (args) {
  // Polls a user expression (or function) until it yields a truthy value.
  // Runs inside the page so it works in any frame or world.
  const fn = args.isFunction ? (0, eval)("(" + args.source + ")") : () => (0, eval)(args.source);
  const deadline = Date.now() + (args.timeoutMs > 0 ? args.timeoutMs : 30000);
  const interval = args.intervalMs > 0 ? args.intervalMs : 0;
  for (;;) {
    const v = await fn();
    if (v) return v;
    if (Date.now() >= deadline) { const err = new Error("timed out waiting for the function to return a truthy value"); err.name = "SurfmonkeyTimeout"; throw err; }
    if (interval > 0) await __sm.sleep(interval); else await new Promise((r) => requestAnimationFrame(() => r()));
  }
})