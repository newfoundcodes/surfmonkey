/*
 * Surfmonkey picker: the background script.
 *
 * It does two things. When the toolbar button is pressed it puts the picker
 * into the tab that is open, which is all that activeTab lets it do and only
 * until the tab is navigated away. And it sends the request of the panel's
 * "Run on my server" button to the server that was set in the options, from
 * here and not from the page, so that the page never sees the address or the
 * key and the page's own CORS rules do not apply.
 */
(function () {
  "use strict";

  var api = typeof browser !== "undefined" ? browser : chrome;

  api.action.onClicked.addListener(function (tab) {
    if (!tab || tab.id == null) return;
    api.scripting
      .executeScript({ target: { tabId: tab.id }, files: ["core.js", "ui.js", "content.js"] })
      .catch(function () {
        // Pages that the browser keeps for itself (its settings, its store)
        // cannot be scripted; say so on the button.
        api.action.setBadgeText({ tabId: tab.id, text: "!" });
        api.action.setTitle({ tabId: tab.id, title: "The picker cannot run on this page" });
      });
  });

  function friendly(error) {
    var text = String((error && error.message) || error);
    if (/failed to fetch|networkerror|load failed/i.test(text)) {
      return "Could not reach the server. Check the address in the options of the extension, that the server is running, and that you allowed the extension to reach it.";
    }
    return text;
  }

  function run(request) {
    return api.storage.local.get({ server: "", key: "" }).then(function (cfg) {
      if (!cfg.server) throw new Error("Set the server in the options of the extension first.");
      var headers = { "Content-Type": "application/json" };
      if (cfg.key) headers["X-API-Key"] = cfg.key;
      return fetch(cfg.server.replace(/\/+$/, "") + "/api/v1/extract", {
        method: "POST",
        headers: headers,
        body: JSON.stringify(request)
      }).then(function (response) {
        return response.text().then(function (text) {
          var body;
          try {
            body = JSON.parse(text);
          } catch (e) {
            body = text;
          }
          return { status: response.status, body: body };
        });
      });
    });
  }

  api.runtime.onMessage.addListener(function (message, sender, sendResponse) {
    // Only the picker of this extension, in a tab, may ask.
    if (!message || message.type !== "surfmonkey-picker:run" || sender.id !== api.runtime.id || !sender.tab) return false;
    var request = message.request;
    if (!request || typeof request !== "object" || typeof request.url !== "string") {
      sendResponse({ error: "That is not a request." });
      return false;
    }
    run(request).then(sendResponse, function (error) {
      sendResponse({ error: friendly(error) });
    });
    return true;
  });
})();
