(async function (args) {
  args = args || {};
  if (!navigator.serviceWorker) return { supported: false, registrations: [] };
  const regs = await navigator.serviceWorker.getRegistrations();
  const describe = (w) => w ? { scriptUrl: w.scriptURL, state: w.state } : null;
  if (args.op === "unregister") {
    let n = 0;
    for (const r of regs) { if (!args.scope || r.scope === args.scope) { if (await r.unregister()) n++; } }
    return { supported: true, unregistered: n };
  }
  if (args.op === "update") {
    let n = 0;
    for (const r of regs) { if (!args.scope || r.scope === args.scope) { try { await r.update(); n++; } catch (e) { /* ignore */ } } }
    return { supported: true, updated: n };
  }
  const controller = navigator.serviceWorker.controller;
  return {
    supported: true,
    controlled: !!controller,
    controller: describe(controller),
    registrations: regs.map((r) => ({ scope: r.scope, updateViaCache: r.updateViaCache, active: describe(r.active), waiting: describe(r.waiting), installing: describe(r.installing), navigationPreload: undefined })),
  };
})