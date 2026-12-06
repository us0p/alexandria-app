// The Reread column of the Note reader: the narrow bar that opens the list,
// the selection of an item (its title opens the Note at that passage, so only
// that passage is highlighted) and the highlight that goes with a Reread
// marked as reread. Loaded with the column; handlers are delegated and
// installed once, so they survive the column being swapped out of band.
(function () {
  if (window.alexRereads) return;
  window.alexRereads = true;

  document.addEventListener("click", function (e) {
    var t = e.target;
    if (!t || !t.closest) return;
    var bar = t.closest("[data-reread-bar]");
    if (bar) {
      var col = bar.closest("[data-reread-col]");
      var open = !col.classList.contains("is-open");
      col.classList.toggle("is-open", open);
      bar.setAttribute("aria-expanded", open ? "true" : "false");
      return;
    }
    // Inside a Note tab the tab reloads at the passage (and scrolls its own
    // panel); on the Notes page the link is a normal boosted navigation.
    var a = t.closest("a[data-reread-pick]");
    if (a && a.closest(".c-tabpanel--note") && window.alexTabs && window.alexTabs.open(a.getAttribute("href"))) {
      e.preventDefault();
      e.stopPropagation();
    }
  }, true);

  // Marking the selected item as reread takes its highlight with it.
  document.addEventListener("htmx:beforeRequest", function (e) {
    var b = e.detail && e.detail.elt;
    var li = b && b.closest && b.closest(".c-rereadcol__item.is-selected");
    if (!li) return;
    var scope = li.closest(".c-reader") || document;
    scope.querySelectorAll(".c-prose__passage").forEach(function (n) {
      n.classList.remove("c-prose__passage");
      if (n.id === "passage") n.removeAttribute("id");
    });
  });
})();
