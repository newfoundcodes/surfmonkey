/*
 * Surfmonkey picker: starts the picker in the page, after core.js and ui.js.
 * Pressing the toolbar button again puts it away.
 */
(function () {
  "use strict";

  var api = typeof browser !== "undefined" ? browser : chrome;
  var NS = window.__surfmonkeyPicker;
  if (!NS || !NS.core || typeof NS.start !== "function") return;

  api.storage.local.get({ server: "", key: "" }).then(function (cfg) {
    NS.start({
      server: cfg.server || "http://localhost:9876",
      hasKey: !!cfg.key,
      run: function (request) {
        return api.runtime.sendMessage({ type: "surfmonkey-picker:run", request: request });
      }
    });
  });
})();
