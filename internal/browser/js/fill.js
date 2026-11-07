(function (args) {
  const el = document.querySelector(args.selector);
  if (!el) throw new Error("no element matches " + args.selector);
  el.focus();
  if (el.isContentEditable) {
    el.textContent = args.value;
    el.dispatchEvent(new InputEvent("input", { bubbles: true, data: args.value, inputType: "insertText" }));
    return true;
  }
  const type = (el.getAttribute("type") || "").toLowerCase();
  if (type === "checkbox" || type === "radio") {
    const want = args.value === true || args.value === "true" || args.value === "on" || args.value === "1" || args.value === "checked";
    if (el.checked !== want) { el.click(); }
    return el.checked;
  }
  const proto = Object.getPrototypeOf(el);
  const desc = Object.getOwnPropertyDescriptor(proto, "value");
  if (desc && desc.set) desc.set.call(el, args.value); else el.value = args.value;
  el.dispatchEvent(new Event("input", { bubbles: true }));
  el.dispatchEvent(new Event("change", { bubbles: true }));
  return true;
})
