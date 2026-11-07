(function (args) {
  const body = document.body ? document.body.innerText : "";
  return args.caseSensitive ? body.includes(args.text) : body.toLowerCase().includes(String(args.text).toLowerCase());
})
