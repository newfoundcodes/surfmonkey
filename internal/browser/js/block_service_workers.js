(() => {
  // Installed as an init script: make service worker registration fail
  // for this document so pages behave as if the API were unavailable.
  try {
    const sw = navigator.serviceWorker;
    if (!sw || sw.__surfmonkeyBlocked) return;
    const blocked = () => Promise.reject(new DOMException("Service workers are disabled by Surfmonkey", "SecurityError"));
    Object.defineProperty(sw, "register", { value: blocked, configurable: true });
    Object.defineProperty(sw, "__surfmonkeyBlocked", { value: true, configurable: true });
  } catch (e) { /* ignore */ }
})()