// The Focus picker and the Focus Session setup: the search box above a list
// of Topics or Notes hides the options that do not match. Delegated, so it
// survives the card being swapped by htmx. Without it every option shows.
(function () {
  if (window.alexFocus) return;
  window.alexFocus = true;

  document.addEventListener("input", function (e) {
    var box = e.target;
    if (!box || !box.matches || !box.matches("[data-focus-filter]")) return;
    var list = box.closest("fieldset").querySelector('[data-focus-list="' + box.getAttribute("data-focus-filter") + '"]');
    if (!list) return;
    var q = box.value.trim().toLowerCase();
    list.querySelectorAll("li").forEach(function (li) {
      li.hidden = q !== "" && li.textContent.toLowerCase().indexOf(q) === -1;
    });
  });
})();
