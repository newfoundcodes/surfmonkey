/* Surfmonkey picker: the options page. */
(function () {
  "use strict";

  var api = typeof browser !== "undefined" ? browser : chrome;
  var server = document.getElementById("server");
  var key = document.getElementById("key");
  var status = document.getElementById("status");

  api.storage.local.get({ server: "", key: "" }).then(function (cfg) {
    server.value = cfg.server;
    key.value = cfg.key;
  });

  document.getElementById("save").addEventListener("click", function () {
    var raw = server.value.trim();
    if (!raw) {
      // Nothing to reach: forget the server.
      api.storage.local.set({ server: "", key: key.value.trim() }).then(function () {
        status.textContent = "Saved.";
      });
      return;
    }
    var url;
    try {
      url = new URL(raw);
    } catch (e) {
      status.textContent = "That is not an address.";
      return;
    }
    if (url.protocol !== "http:" && url.protocol !== "https:") {
      status.textContent = "Use an http or https address.";
      return;
    }
    // This has to be asked inside the click, or the browser refuses.
    api.permissions
      .request({ origins: [url.origin + "/*"] })
      .then(function (granted) {
        if (!granted) {
          status.textContent = "The extension needs your permission to reach that server.";
          return null;
        }
        return api.storage.local.set({ server: url.origin, key: key.value.trim() }).then(function () {
          server.value = url.origin;
          status.textContent = "Saved.";
        });
      })
      .catch(function (error) {
        status.textContent = String((error && error.message) || error);
      });
  });
})();
