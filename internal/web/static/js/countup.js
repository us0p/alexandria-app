// Counts a number up from zero when it appears, for today's XP on the
// dashboard. The final value is already in the page: the count-up is only
// decoration, so it is skipped when the user prefers reduced motion.
(function () {
  "use strict";

  var DURATION = 700;

  function render(el, n) {
    var format = el.dataset.countupFormat || "#";
    el.textContent = format.replace("#", String(n));
  }

  function start(el) {
    if (el.dataset.countupStarted) {
      return;
    }
    el.dataset.countupStarted = "1";
    var target = Number(el.dataset.countup || 0);
    var reduce = window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (reduce || !(target > 0)) {
      render(el, target);
      return;
    }
    var begin = performance.now();
    function frame(now) {
      var t = Math.min(1, (now - begin) / DURATION);
      var eased = 1 - Math.pow(1 - t, 3);
      render(el, Math.round(target * eased));
      if (t < 1 && document.body.contains(el)) {
        window.requestAnimationFrame(frame);
      }
    }
    render(el, 0);
    window.requestAnimationFrame(frame);
  }

  function scan(root) {
    var scope = root && root.querySelectorAll ? root : document;
    scope.querySelectorAll("[data-countup]").forEach(start);
  }

  document.addEventListener("DOMContentLoaded", function () { scan(document); });
  document.addEventListener("htmx:load", function (e) { scan(e.target); });
})();
