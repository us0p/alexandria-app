// Display-only countdown for a Challenge run. The server is authoritative
// for time: it times every answer from the run's start. When the display
// reaches zero it asks the server for the run, which then ends it as a
// timeout.
(function () {
  "use strict";

  function show(el, ms) {
    var s = Math.ceil(Math.max(0, ms) / 1000);
    el.textContent = Math.floor(s / 60) + ":" + String(s % 60).padStart(2, "0");
    el.classList.toggle("is-low", s <= 10);
  }

  function expire(href) {
    if (window.htmx) {
      window.htmx.ajax("GET", href, { target: "#app", swap: "outerHTML" });
    } else {
      window.location.assign(href);
    }
  }

  function start(el) {
    if (el.dataset.countdownStarted) {
      return;
    }
    el.dataset.countdownStarted = "1";
    var end = performance.now() + Number(el.dataset.remainingMs || 0);
    function tick() {
      if (!document.body.contains(el)) {
        return;
      }
      var left = end - performance.now();
      show(el, left);
      if (left <= 0) {
        // A short grace so the server's clock is past the budget too.
        setTimeout(function () {
          if (document.body.contains(el)) {
            expire(el.dataset.expireHref);
          }
        }, 300);
        return;
      }
      setTimeout(tick, Math.min(250, left));
    }
    tick();
  }

  function scan(root) {
    var scope = root && root.querySelectorAll ? root : document;
    scope.querySelectorAll("[data-countdown]").forEach(start);
  }

  document.addEventListener("DOMContentLoaded", function () { scan(document); });
  document.addEventListener("htmx:load", function (e) { scan(e.target); });
})();
