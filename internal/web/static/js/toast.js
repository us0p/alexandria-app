// Toasts: a small region fixed in the top-right corner (template "layout",
// #toasts, aria-live="polite") that tells the user something is happening.
//
// Loading indicator. Every HTMX request (hx-boost navigations and form posts
// included) that is still pending after DELAY ms shows a toast with a spinner;
// it goes away when the request ends. Fast requests show nothing. A failed
// request (error status, network error, timeout) turns the toast into an error
// toast carrying the server's plain-text message when it has a short one, or
// the generic catalog text; error toasts stay until the user closes them.
//
// Opt-out. A request whose nearest data-loading is "off", and any request an
// element makes by polling (hx-trigger with "every"), shows no toast: they are
// background refreshes, not something the user is waiting for.
//
// The label comes from the nearest ancestor with data-loading="<text>", which
// the server renders from the i18n catalog. Without one the region's own
// data-default text is used. Texts live in data-* attributes of #toasts.
//
// API for other modules (rewrites.js follows the background Rewrite):
//
//   window.alexToast.show({text, kind, id})  kind is "loading" (spinner, the
//                  default), "done" (closes itself after a few seconds) or
//                  "error" (stays, with a close button). Returns the id; showing
//                  an existing id updates it.
//   window.alexToast.update(id, {text, kind})  change a toast; false if absent.
//   window.alexToast.hide(id)  remove a toast.
(function () {
  var DELAY = 400;
  var DONE_MS = 4000;
  var seq = 0;
  var leaving = false;
  var toasts = {}; // id -> {el, timer}

  function region() {
    var r = document.getElementById("toasts");
    if (!r) return null;
    var app = document.getElementById("app");
    var theme = app && app.getAttribute("data-theme");
    if (theme) r.setAttribute("data-theme", theme);
    place(r);
    return r;
  }

  // place starts the stack below the top bar (or the session bar) and the tab
  // strip, which grow when they wrap at narrow widths. The stylesheet's value
  // is the fallback.
  function place(r) {
    var bottom = 0;
    ["c-topbar", "c-focus__bar", "c-apptabs"].forEach(function (cls) {
      var el = document.querySelector("." + cls);
      if (el) bottom = Math.max(bottom, el.getBoundingClientRect().bottom);
    });
    if (bottom > 0) r.style.top = Math.round(bottom + 8) + "px";
  }

  function text(name) {
    var r = document.getElementById("toasts");
    return (r && r.getAttribute("data-" + name)) || "";
  }

  function hide(id) {
    var t = toasts[id];
    if (!t) return;
    clearTimeout(t.timer);
    if (t.el.parentNode) t.el.parentNode.removeChild(t.el);
    delete toasts[id];
  }

  function render(id, opts) {
    var t = toasts[id];
    var kind = opts.kind || "loading";
    clearTimeout(t.timer);
    t.el.className = "c-toast c-toast--" + kind;
    t.el.textContent = "";
    if (kind === "loading") {
      var spin = document.createElement("span");
      spin.className = "c-toast__spin";
      spin.setAttribute("aria-hidden", "true");
      t.el.appendChild(spin);
    }
    var msg = document.createElement("span");
    msg.className = "c-toast__text";
    msg.textContent = opts.text || "";
    t.el.appendChild(msg);
    if (kind === "error") {
      var close = document.createElement("button");
      close.type = "button";
      close.className = "c-toast__close";
      close.setAttribute("data-toast-close", id);
      close.setAttribute("aria-label", text("close"));
      close.textContent = "✕";
      t.el.appendChild(close);
    } else if (kind === "done") {
      t.timer = setTimeout(function () { hide(id); }, DONE_MS);
    }
  }

  function show(opts) {
    opts = opts || {};
    var r = region();
    if (!r) return null;
    var id = opts.id || "toast-" + ++seq;
    if (!toasts[id]) {
      toasts[id] = { el: document.createElement("div"), timer: null };
      r.appendChild(toasts[id].el);
    }
    render(id, opts);
    return id;
  }

  function update(id, opts) {
    var t = toasts[id];
    if (!t) return false;
    opts = opts || {};
    var kind = opts.kind || (/c-toast--(\w+)/.exec(t.el.className) || [])[1];
    var msg = opts.text !== undefined ? opts.text : (t.el.querySelector(".c-toast__text") || {}).textContent;
    render(id, { kind: kind, text: msg });
    return true;
  }

  window.alexToast = { show: show, update: update, hide: hide };

  document.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest("[data-toast-close]");
    if (b) hide(b.getAttribute("data-toast-close"));
  });

  window.addEventListener("beforeunload", function () { leaving = true; });

  // serverMessage returns the short plain-text body of an error response, the
  // kind http.Error writes, or "" when there is none worth showing.
  function serverMessage(xhr) {
    try {
      var type = xhr.getResponseHeader("Content-Type") || "";
      var body = (xhr.responseText || "").trim();
      if (/^text\/plain/i.test(type) && body && body.length <= 200) return body;
    } catch (e) {}
    return "";
  }

  document.addEventListener("htmx:beforeRequest", function (e) {
    var d = e.detail || {};
    var xhr = d.xhr;
    if (!xhr || !d.elt) return;
    var src = d.elt.closest ? d.elt.closest("[data-loading]") : null;
    if (src && src.getAttribute("data-loading") === "off") return;
    if (/(^|[\s,])every\s/.test(d.elt.getAttribute("hx-trigger") || "")) return;
    var label = (src && src.getAttribute("data-loading")) || text("default");
    var id = "req-" + ++seq;
    var timer = setTimeout(function () {
      show({ id: id, kind: "loading", text: label });
    }, DELAY);

    // end hides the toast (failure === null) or turns it into an error.
    function end(failure) {
      clearTimeout(timer);
      if (failure === null || leaving) return hide(id);
      show({ id: id, kind: "error", text: failure || text("error") });
    }

    xhr.addEventListener("load", function () {
      end(xhr.status >= 400 ? serverMessage(xhr) : null);
    });
    xhr.addEventListener("error", function () { end(""); });
    xhr.addEventListener("timeout", function () { end(""); });
    xhr.addEventListener("abort", function () { end(null); });
  });

  // The region sits outside #app, which every navigation swaps: follow the theme.
  document.addEventListener("htmx:afterSettle", region);
})();
