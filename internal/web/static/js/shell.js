// Opens and closes the collapsible parts of the shell: the top bar menu at
// narrow widths and the Notes navigation drawer at medium ones. The listener
// is on the document, so it survives the htmx swaps of #app.
(function () {
  function setOpen(host, open) {
    host.classList.toggle("is-open", open);
    host.querySelectorAll("[data-toggle]").forEach(function (b) {
      b.setAttribute("aria-expanded", open ? "true" : "false");
    });
  }

  document.addEventListener("click", function (e) {
    var btn = e.target.closest("[data-toggle]");
    if (!btn) return;
    var host = btn.closest("[data-collapsible]");
    if (host) setOpen(host, !host.classList.contains("is-open"));
  });

  document.addEventListener("keydown", function (e) {
    if (e.key !== "Escape") return;
    document.querySelectorAll("[data-collapsible].is-open").forEach(function (h) {
      setOpen(h, false);
    });
  });
})();
