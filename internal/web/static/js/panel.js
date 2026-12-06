// Side panel of the Daily Review: tab switching and the close button.
//
// The server renders the panel (template "sidePanel") into #side-panel when
// "Editar nota" is clicked (hx-get). Tabs are buttons with data-panel-tab="<key>"
// whose pane is #panel-pane-<key>; the close button has data-panel-close.
// The listeners sit on document, so they survive HTMX swaps. Moving to the
// next Question swaps the whole screen, which closes the panel.
(function () {
  function select(panel, key) {
    var tabs = panel.querySelectorAll("[data-panel-tab]");
    Array.prototype.forEach.call(tabs, function (tab) {
      var on = tab.getAttribute("data-panel-tab") === key;
      tab.setAttribute("aria-selected", on ? "true" : "false");
      var pane = document.getElementById(tab.getAttribute("aria-controls"));
      if (pane) pane.hidden = !on;
    });
  }

  document.addEventListener("click", function (e) {
    var tab = e.target.closest && e.target.closest("[data-panel-tab]");
    if (tab) {
      var panel = tab.closest("[data-side-panel]");
      if (panel) select(panel, tab.getAttribute("data-panel-tab"));
      return;
    }
    var close = e.target.closest && e.target.closest("[data-panel-close]");
    if (close) {
      var host = close.closest("[data-side-panel]");
      if (!host) return;
      var parent = host.parentNode;
      parent.removeChild(host);
      var opener = document.querySelector("[data-panel-open]");
      if (opener) opener.focus();
    }
  });

  // After the panel opens, put the cursor in its editor.
  document.addEventListener("htmx:afterSwap", function (e) {
    var t = e.detail && e.detail.target;
    if (!t || t.id !== "side-panel") return;
    var f = t.querySelector(".c-sidepanel__pane:not([hidden]) textarea:not([disabled])");
    if (f) f.focus({ preventScroll: false });
  });
})();
