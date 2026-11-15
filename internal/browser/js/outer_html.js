(function (args) {
  if (!args.selector) return document.documentElement ? document.documentElement.outerHTML : "";
  return __sm.need(args.selector).outerHTML;
})