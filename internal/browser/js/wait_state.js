(async function (args) {
  // Resolves with a summary of the element once it is in the requested state.
  const el = await __sm.waitState(args.selector, args.state, args.timeoutMs);
  return el ? { found: true, visible: __sm.isVisible(el), rect: __sm.rect(el), selector: __sm.cssPath(el) } : { found: false };
})