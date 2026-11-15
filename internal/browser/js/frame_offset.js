(function () {
  // Called with an <iframe> element as `this`: where its content box starts
  // in the parent frame's viewport coordinates.
  const r = this.getBoundingClientRect();
  const s = window.getComputedStyle(this);
  const n = (v) => parseFloat(v) || 0;
  return { x: r.left + n(s.borderLeftWidth) + n(s.paddingLeft), y: r.top + n(s.borderTopWidth) + n(s.paddingTop) };
})