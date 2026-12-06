// The conversation component (template "chat"): Enter sends, Shift+Enter
// breaks the line, the thread scrolls to the newest message and the cursor
// returns to the box after each swap.
//
// The listeners sit on document, so they survive HTMX swaps. Typing in the
// box never reaches the session shortcuts: shortcuts.js ignores plain keys in
// a textarea and everything inside the side panel.
(function () {
  function scrollLog(root) {
    var log = root.querySelector("[data-chat-log]");
    if (log) log.scrollTop = log.scrollHeight;
  }

  document.addEventListener("keydown", function (e) {
    var box = e.target && e.target.closest && e.target.closest("[data-chat-input]");
    if (!box || e.key !== "Enter" || e.shiftKey || e.isComposing || e.altKey) return;
    // Enter and Ctrl/Cmd+Enter send (shortcuts.js leaves both alone here).
    e.preventDefault();
    if (!box.value.trim()) return;
    var form = box.closest("form");
    if (form && form.requestSubmit) form.requestSubmit();
  });

  document.addEventListener("htmx:afterSwap", function (e) {
    var t = e.detail && e.detail.target;
    if (!t) return;
    // An outerHTML swap leaves the old element as the target: find the new one.
    var root = t.matches && t.matches("[data-chat]") ? (t.id && document.getElementById(t.id)) || t : t.querySelector && t.querySelector("[data-chat]");
    if (!root) return;
    scrollLog(root);
    // A swap must not steal the cursor from something else the user is on;
    // when nothing has it (the box was disabled while the model worked, or
    // the form just sent), it returns to the box.
    var a = document.activeElement;
    if (!a || a === document.body || root.contains(a)) {
      var box = root.querySelector("[data-chat-input]");
      if (box && !box.disabled) box.focus({ preventScroll: true });
    }
  });

  document.addEventListener("DOMContentLoaded", function () {
    var roots = document.querySelectorAll("[data-chat]");
    Array.prototype.forEach.call(roots, scrollLog);
  });
})();
