(async function (opts) {
  opts = opts || {};
  const step = opts.step > 0 ? opts.step : Math.max(200, window.innerHeight * 0.8);
  const delay = opts.delayMs >= 0 ? opts.delayMs : 100;
  const maxSteps = opts.maxSteps > 0 ? opts.maxSteps : 200;
  let steps = 0;
  let last = -1;
  const de = document.documentElement;
  const height = () => Math.max(de.scrollHeight, document.body ? document.body.scrollHeight : 0);
  while (steps < maxSteps) {
    const y = window.scrollY + step;
    window.scrollTo(0, y);
    steps++;
    await __sm.sleep(delay);
    const h = height();
    if (window.scrollY + window.innerHeight >= h - 2 && h === last) break;
    last = h;
  }
  if (opts.returnToTop !== false) { window.scrollTo(0, 0); await __sm.sleep(Math.min(delay, 100)); }
  return { steps: steps, height: height() };
})
