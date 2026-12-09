// Rewrite progress: shows the background rewrite of a reported or disputed
// Question as toasts (see toast.js).
//
// The server answers a Question Report or a Dispute that queued a rewrite
// with the response header HX-Trigger: {"alexRewriteQueued":{"since":N}}, N
// being the outcome cursor before the action. This module then shows a
// loading toast and polls GET /rewrites/status?since=N every 2 s with fetch()
// (not htmx, so the generic loading toast stays out of it) until the job is
// no longer running. Each finished rewrite becomes a "done" toast, each
// failure an "error" toast. Polling runs only while a rewrite is pending, and
// the state lives here, outside #app, so it survives hx-boost navigation.
//
// Texts come from data-* attributes of #toasts (rewriting, rewritten,
// rewrite-failed), rendered from the i18n catalog.
(function () {
  var EVERY = 2000;
  var LOADING = "rewrite-progress";
  var cursor = 0;
  var timer = null;
  var failures = 0;

  function text(name) {
    var r = document.getElementById("toasts");
    return (r && r.getAttribute("data-" + name)) || "";
  }

  function stop() {
    clearTimeout(timer);
    timer = null;
    if (window.alexToast) window.alexToast.hide(LOADING);
  }

  function poll() {
    timer = null;
    fetch("/rewrites/status?since=" + cursor, { headers: { Accept: "application/json" } })
      .then(function (r) {
        if (!r.ok) throw new Error("status " + r.status);
        return r.json();
      })
      .then(function (s) {
        failures = 0;
        cursor = s.seq;
        var t = window.alexToast;
        if (!t) return;
        if (s.done > 0) t.show({ id: "rewrite-done", kind: "done", text: text("rewritten") });
        if (s.failed > 0) t.show({ id: "rewrite-failed", kind: "error", text: text("rewrite-failed") });
        if (s.running) {
          timer = setTimeout(poll, EVERY);
        } else {
          stop();
        }
      })
      .catch(function () {
        // A hiccup is retried a few times; then give up quietly.
        if (++failures < 3) timer = setTimeout(poll, EVERY);
        else stop();
      });
  }

  document.addEventListener("alexRewriteQueued", function (e) {
    var since = e.detail && Number(e.detail.since);
    if (timer === null) cursor = since >= 0 ? since : 0;
    else if (since >= 0) cursor = Math.min(cursor, since);
    failures = 0;
    if (window.alexToast) window.alexToast.show({ id: LOADING, kind: "loading", text: text("rewriting") });
    if (timer === null) timer = setTimeout(poll, 500);
  });
})();
