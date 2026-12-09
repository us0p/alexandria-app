// The Exclusion Rules picker: a native <dialog> that the server renders into
// #exclusion-picker. This file opens it once htmx has swapped it in, filters
// its tree, closes it (Cancel, the close button, Esc, or after "Add to the
// rules") and gives the focus back to the "Choose in the Library" button.
// The listeners are on the document, so they survive htmx swaps of #app.
(function () {
  function dialog() {
    return document.getElementById("exclusion-dialog");
  }

  function giveFocusBack() {
    var b = document.getElementById("exclusion-pick");
    if (b) b.focus();
  }

  document.addEventListener("htmx:afterSwap", function (e) {
    var t = e.detail && e.detail.target;
    if (!t || t.id !== "exclusion-picker") return;
    var d = dialog();
    if (!d) return;
    d.showModal();
    var f = d.querySelector("[data-picker-filter]");
    if (f) f.focus();
  });

  // The textarea was replaced by the answer of "Add to the rules": done.
  document.addEventListener("htmx:afterRequest", function (e) {
    var el = e.detail && e.detail.elt;
    var d = dialog();
    if (!el || !d || !d.open || el !== d.querySelector("form")) return;
    if (e.detail.successful) d.close();
  });

  document.addEventListener("click", function (e) {
    var c = e.target.closest && e.target.closest("[data-picker-close]");
    if (!c) return;
    var d = dialog();
    if (d) d.close();
  });

  // "close" does not bubble: capture it, for Esc as well as the buttons.
  document.addEventListener(
    "close",
    function (e) {
      if (e.target && e.target.id === "exclusion-dialog") giveFocusBack();
    },
    true
  );

  // An entry is shown when its path matches or something inside it does;
  // while filtering the folders open so the matches can be seen.
  document.addEventListener("input", function (e) {
    var f = e.target;
    if (!f.matches || !f.matches("[data-picker-filter]")) return;
    var q = f.value.trim().toLowerCase();
    var items = Array.prototype.slice.call(f.closest("dialog").querySelectorAll("li[data-path]"));
    items.reverse().forEach(function (li) {
      var own = !q || li.getAttribute("data-path").toLowerCase().indexOf(q) !== -1;
      var inside = !!li.querySelector("li[data-path]:not([hidden])");
      var show = own || inside;
      li.hidden = !show;
      var det = li.querySelector(":scope > details");
      if (det && q && show) det.open = true;
    });
  });
})();
