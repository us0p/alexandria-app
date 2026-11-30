// The "?" next to a domain term: a button that shows or hides the definition
// right after it (the stylesheet hides it while aria-expanded is false). Escape closes it and gives the focus back to the button; a
// click elsewhere closes it too. The listeners are on the document, so they
// survive the htmx swaps of #app.
(function () {
  function pop(btn) {
    return btn.nextElementSibling;
  }

  function close(btn) {
    btn.setAttribute("aria-expanded", "false");
    var p = pop(btn);
    p.style.left = "";
    p.style.top = "";
  }

  function closeAll(except) {
    document.querySelectorAll("[data-help][aria-expanded='true']").forEach(function (b) {
      if (b !== except) close(b);
    });
  }

  // The definition is fixed under its button, so no scrolling container clips
  // it. It is kept inside the window: moved left or above when it would
  // overflow.
  function place(btn) {
    var p = pop(btn);
    var b = btn.getBoundingClientRect();
    p.style.top = b.bottom + 4 + "px";
    p.style.left = b.left + "px";
    var r = p.getBoundingClientRect();
    var width = document.documentElement.clientWidth;
    var left = b.left;
    if (r.right > width - 8) left -= r.right - (width - 8);
    if (left < 8) left = 8;
    p.style.left = left + "px";
    if (r.bottom > window.innerHeight - 8 && b.top - r.height - 4 > 8) {
      p.style.top = b.top - r.height - 4 + "px";
    }
  }

  function open(btn) {
    closeAll(btn);
    btn.setAttribute("aria-expanded", "true");
    place(btn);
  }

  document.addEventListener("click", function (e) {
    var btn = e.target.closest("[data-help]");
    if (btn) {
      if (btn.getAttribute("aria-expanded") === "true") close(btn);
      else open(btn);
      return;
    }
    if (!e.target.closest(".c-help__pop")) closeAll(null);
  });

  document.addEventListener("keydown", function (e) {
    if (e.key !== "Escape") return;
    var openBtn = document.querySelector("[data-help][aria-expanded='true']");
    if (!openBtn) return;
    closeAll(null);
    openBtn.focus();
  });

  window.addEventListener("resize", function () {
    closeAll(null);
  });

  // Scrolling moves the button away from its fixed definition.
  document.addEventListener(
    "scroll",
    function (e) {
      if (!e.target.closest || !e.target.closest(".c-help__pop")) closeAll(null);
    },
    true
  );
})();
