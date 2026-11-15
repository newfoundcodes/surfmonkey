(function (args) {
  const root = args.selector ? __sm.one(args.selector) : document.body;
  const body = root ? root.innerText : "";
  return args.caseSensitive ? body.includes(args.text) : body.toLowerCase().includes(String(args.text).toLowerCase());
})
