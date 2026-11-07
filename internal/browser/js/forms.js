(function () {
  const forms = Array.from(document.querySelectorAll("form"));
  const describe = (el) => ({
    tag: el.localName,
    type: el.getAttribute("type") || (el.localName === "select" ? "select" : el.localName === "textarea" ? "textarea" : "text"),
    name: el.getAttribute("name") || undefined,
    id: el.id || undefined,
    value: el.localName === "input" && (el.type === "password") ? undefined : (el.value != null ? String(el.value).slice(0, 500) : undefined),
    placeholder: el.getAttribute("placeholder") || undefined,
    required: el.required || undefined,
    disabled: el.disabled || undefined,
    checked: (el.type === "checkbox" || el.type === "radio") ? el.checked : undefined,
    options: el.localName === "select" ? Array.from(el.options).map((o) => ({ value: o.value, label: o.label, selected: o.selected })) : undefined,
    label: (el.labels && el.labels.length ? __sm.text(el.labels[0]) : (el.getAttribute("aria-label") || undefined)),
    selector: __sm.cssPath(el),
    visible: __sm.isVisible(el),
  });
  const out = forms.map((f, i) => ({
    index: i,
    id: f.id || undefined,
    name: f.getAttribute("name") || undefined,
    action: __sm.abs(f.getAttribute("action") || location.href),
    method: (f.getAttribute("method") || "GET").toUpperCase(),
    enctype: f.getAttribute("enctype") || undefined,
    selector: __sm.cssPath(f),
    fields: Array.from(f.querySelectorAll("input, select, textarea, button")).map(describe),
  }));
  const orphan = Array.from(document.querySelectorAll("input, select, textarea")).filter((el) => !el.form).map(describe);
  return { count: out.length, forms: out, detachedFields: orphan };
})
