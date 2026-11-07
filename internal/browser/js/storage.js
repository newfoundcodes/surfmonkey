(function (args) {
  const store = args.area === "session" ? window.sessionStorage : window.localStorage;
  switch (args.op) {
    case "list": { const out = {}; for (let i = 0; i < store.length; i++) { const k = store.key(i); out[k] = store.getItem(k); } return out; }
    case "get": return store.getItem(args.key);
    case "set": store.setItem(args.key, args.value); return true;
    case "setMany": for (const k of Object.keys(args.items || {})) store.setItem(k, args.items[k]); return Object.keys(args.items || {}).length;
    case "remove": store.removeItem(args.key); return true;
    case "clear": { const n = store.length; store.clear(); return n; }
    default: throw new Error("unknown storage op " + args.op);
  }
})
