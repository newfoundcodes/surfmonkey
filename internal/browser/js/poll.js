(async function (args) {
  // Polls a user expression (or function) until it yields a truthy value.
  // Runs inside the page so it works in any frame or world.
  // Compile once, now: this evaluation runs with the inspector's exemption
  // from the page's Content Security Policy, but code evaluated later (after
  // an await) does not, so a page with a strict CSP would throw EvalError on
  // the second poll. An expression becomes an arrow function; a source that
  // is not a single expression falls back to eval at call time.
  let fn;
  if (args.isFunction) {
    fn = (0, eval)("(" + args.source + ")");
  } else {
    try {
      fn = (0, eval)("(() => (" + args.source + "\n))");
    } catch (e) {
      if (!(e instanceof SyntaxError)) throw e;
      fn = () => (0, eval)(args.source);
    }
  }
  const deadline = Date.now() + (args.timeoutMs > 0 ? args.timeoutMs : 30000);
  const interval = args.intervalMs > 0 ? args.intervalMs : 0;
  for (;;) {
    const v = await fn();
    if (v) return v;
    if (Date.now() >= deadline) { const err = new Error("timed out waiting for the function to return a truthy value"); err.name = "SurfmonkeyTimeout"; throw err; }
    if (interval > 0) await __sm.sleep(interval); else await new Promise((r) => requestAnimationFrame(() => r()));
  }
})