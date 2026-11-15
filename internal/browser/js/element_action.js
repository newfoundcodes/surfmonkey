(async function (args) {
  // One-off element actions that only need the DOM: focus, blur, clear,
  // scrollIntoView, submit. The element is awaited in the requested state
  // first (attached by default).
  const el = await __sm.waitState(args.selector, args.state || "attached", args.timeoutMs);
  switch (args.action) {
    case "focus":
      el.focus({ preventScroll: args.preventScroll === true });
      return document.activeElement === el || (el.getRootNode() instanceof ShadowRoot && el.getRootNode().activeElement === el);
    case "blur":
      if (document.activeElement === el) el.blur();
      return true;
    case "clear": {
      el.focus();
      if (el.isContentEditable) {
        el.textContent = "";
        el.dispatchEvent(new InputEvent("input", { bubbles: true, inputType: "deleteContentBackward" }));
        return true;
      }
      const proto = Object.getPrototypeOf(el);
      const desc = Object.getOwnPropertyDescriptor(proto, "value");
      if (desc && desc.set) desc.set.call(el, ""); else el.value = "";
      el.dispatchEvent(new Event("input", { bubbles: true }));
      el.dispatchEvent(new Event("change", { bubbles: true }));
      return true;
    }
    case "scrollIntoView":
      el.scrollIntoView({ block: args.block || "center", inline: args.inline || "nearest", behavior: "instant" });
      return __sm.rect(el);
    case "submit": {
      const form = el.form || (el.localName === "form" ? el : el.closest("form"));
      if (!form) throw new Error("element is not inside a form");
      if (typeof form.requestSubmit === "function") form.requestSubmit(); else form.submit();
      return true;
    }
    default:
      throw new Error("unknown element action " + JSON.stringify(args.action));
  }
})