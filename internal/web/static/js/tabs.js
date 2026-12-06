// Tabs: a bar under the top bar (scope "main") and one in the Daily Review
// focus mode (scope "review"). The first tab is pinned: it is the screen the
// server rendered, and it cannot be closed. Every other tab shows a Note in
// its own panel, loaded once with hx-get from /tabs/note and kept in the DOM
// (hidden with visibility, so scroll and half-written text survive a switch).
//
// The server swaps #app on every navigation, which would throw the Note
// panels away. So the panels are lifted out of the DOM before a swap and put
// back after it. The open tabs are also kept in sessionStorage, so a full

//
//   window.alexTabs.open(href[, scope[, opts]])   open a Note ("/notes?path=...&lines=...&passage=...") or focus its tab.
//                  opts.background keeps the active tab: the Daily Review (scope "review")
//                  defaults to it so the Question stays on screen; the main app switches.
//   window.alexTabs.activate(index[, scope])  0 is the pinned tab
//   window.alexTabs.close(index[, scope]) close a Note tab (the pinned one stays)
//   window.alexTabs.count([scope])        number of tabs, pinned included
//
// A link opens in a tab with the data-open-tab attribute (its href is the Note).
(function () {
  var PINNED = "pinned";
  var STORE = "alex.tabs.";
  var states = {}; // scope -> { tabs: [{key, url, title, panel}], active }
  var seq = 0;

  function store(scope, value) {
    try {
      if (value === null) sessionStorage.removeItem(STORE + scope);
      else sessionStorage.setItem(STORE + scope, JSON.stringify(value));
    } catch (e) {}
  }

  function load(scope) {
    try {
      var raw = sessionStorage.getItem(STORE + scope);
      if (!raw) return null;
      var v = JSON.parse(raw);
      return v && Array.isArray(v.tabs) ? v : null;
    } catch (e) {
      return null;
    }
  }

  function save(scope) {
    var st = states[scope];
    if (!st) return;
    store(scope, {
      active: st.active,
      tabs: st.tabs.map(function (t) { return { key: t.key, url: t.url, title: t.title }; })
    });
  }

  function host(scope) {
    var h = document.querySelector("[data-tabs-scope]");
    if (!h) return null;
    return !scope || h.getAttribute("data-tabs-scope") === scope ? h : null;
  }

  function currentScope() {
    var h = document.querySelector("[data-tabs-scope]");
    return h ? h.getAttribute("data-tabs-scope") : "";
  }

  // Parses "/notes?path=a.md&lines=3-5" into the tab key, url and title.
  function parse(href) {
    var u;
    try { u = new URL(href, location.href); } catch (e) { return null; }
    var path = u.searchParams.get("path");
    if ((u.pathname !== "/notes" && u.pathname !== "/tabs/note") || !path) return null;
    var q = new URLSearchParams({ path: path });
    if (u.searchParams.get("lines")) q.set("lines", u.searchParams.get("lines"));
    if (u.searchParams.get("passage")) q.set("passage", u.searchParams.get("passage"));
    var name = path.split("/").pop().replace(/\.md$/i, "");
    return { key: "note:" + path, url: "/tabs/note?" + q.toString(), title: name || path };
  }

  function panelFor(tab, h) {
    var p = document.createElement("section");
    p.id = "tabpanel-note-" + (++seq);
    p.className = "c-tabpanel c-tabpanel--note";
    p.setAttribute("role", "tabpanel");
    p.setAttribute("data-tab-key", tab.key);
    p.setAttribute("hx-get", tab.url);
    p.setAttribute("hx-trigger", "load");
    p.setAttribute("hx-target", "this");
    p.setAttribute("hx-swap", "innerHTML");
    p.setAttribute("hx-boost", "true");
    p.setAttribute("hx-push-url", "false");
    p.setAttribute("aria-busy", "true");
    h.querySelector(".c-tabpanels").appendChild(p);
    if (window.htmx) window.htmx.process(p);
    tab.panel = p;
  }

  // scrollToPassage scrolls a Note panel (its own scroll container, not the
  // window) to the highlighted passage, if it has one.
  function scrollToPassage(panel) {
    var el = panel && panel.querySelector("#passage");
    if (!el) return;
    var pr = panel.getBoundingClientRect(), er = el.getBoundingClientRect();
    var offset = er.top - pr.top;
    if (er.height < pr.height) offset -= (pr.height - er.height) / 2;
    panel.scrollTop += offset;
  }

  function render(scope) {
    var h = host(scope), st = states[scope];
    if (!h || !st) return;
    var list = h.querySelector(".c-apptabs__list");
    list.querySelectorAll(".c-apptabs__item--note").forEach(function (n) { n.remove(); });
    var closeLabel = h.getAttribute("data-close-label") || "";
    st.tabs.forEach(function (tab, i) {
      var id = "tab-note-" + (tab.panel ? tab.panel.id.replace("tabpanel-note-", "") : i);
      var item = document.createElement("div");
      item.className = "c-apptabs__item c-apptabs__item--note";
      item.setAttribute("role", "presentation");
      var b = document.createElement("button");
      b.type = "button";
      b.id = id;
      b.className = "c-apptabs__tab";
      b.setAttribute("role", "tab");
      b.setAttribute("aria-controls", tab.panel ? tab.panel.id : "");
      b.setAttribute("data-tab-key", tab.key);
      b.textContent = tab.title;
      b.title = tab.title;
      var x = document.createElement("button");
      x.type = "button";
      x.className = "c-apptabs__close";
      x.setAttribute("data-tab-close", tab.key);
      x.setAttribute("aria-label", closeLabel + ": " + tab.title);
      x.textContent = "✕";
      item.appendChild(b);
      item.appendChild(x);
      list.appendChild(item);
      if (tab.panel) tab.panel.setAttribute("aria-labelledby", id);
    });
    paint(scope);
  }

  // paint shows the active panel and marks its tab selected.
  function paint(scope) {
    var h = host(scope), st = states[scope];
    if (!h || !st) return;
    var active = st.active;
    if (active !== PINNED && !st.tabs.some(function (t) { return t.key === active; })) active = st.active = PINNED;
    h.querySelectorAll("[role=tab]").forEach(function (b) {
      var on = b.getAttribute("data-tab-key") === active;
      b.setAttribute("aria-selected", on ? "true" : "false");
      b.tabIndex = on ? 0 : -1;
      var item = b.closest(".c-apptabs__item");
      if (item) item.classList.toggle("is-active", on);
    });
    var panels = h.querySelectorAll("[role=tabpanel]");
    // A tab whose panel is gone (or was never restored) falls back to the
    // pinned one: exactly one panel is always visible.
    var found = Array.prototype.some.call(panels, function (p) { return p.getAttribute("data-tab-key") === active; });
    if (!found) {
      active = st.active = PINNED;
      h.querySelectorAll("[role=tab]").forEach(function (b) {
        var on = b.getAttribute("data-tab-key") === PINNED;
        b.setAttribute("aria-selected", on ? "true" : "false");
        b.tabIndex = on ? 0 : -1;
        var item = b.closest(".c-apptabs__item");
        if (item) item.classList.toggle("is-active", on);
      });
    }
    panels.forEach(function (p) {
      var on = p.getAttribute("data-tab-key") === active;
      p.classList.toggle("is-active", on);
      // A panel that loaded in the background scrolls to its passage the
      // first time it is shown.
      if (on && p.alexScrollPending && !p.hasAttribute("aria-busy")) {
        p.alexScrollPending = false;
        scrollToPassage(p);
      }
    });
    save(scope);
  }

  // attach binds the freshly swapped page to the state of its scope.
  function attach(restoring) {
    var h = document.querySelector("[data-tabs-scope]");
    if (!h) return;
    var scope = h.getAttribute("data-tabs-scope");
    // Tabs close only from their \u2715: leaving the Daily Review keeps its
    // tabs, in memory and in sessionStorage, for the next time.
    var st = states[scope];
    if (!st) {
      var saved = restoring ? load(scope) : null;
      st = states[scope] = { tabs: [], active: PINNED };
      if (saved) {
        st.active = saved.active || PINNED;
        saved.tabs.forEach(function (t) {
          if (t && t.key && t.url) st.tabs.push({ key: t.key, url: t.url, title: t.title || t.key, panel: null });
        });
      }
    }
    var panels = h.querySelector(".c-tabpanels");
    st.tabs.forEach(function (tab) {
      if (!tab.panel) panelFor(tab, h);
      else panels.appendChild(tab.panel);
    });
    render(scope);
    st.tabs.forEach(function (tab) {
      if (tab.panel && tab.panel.alexScroll) tab.panel.scrollTop = tab.panel.alexScroll;
    });
  }

  // detach lifts the Note panels out of #app before htmx replaces it.
  function detach() {
    document.querySelectorAll(".c-tabpanel--note").forEach(function (p) {
      p.alexScroll = p.scrollTop; // a detached element forgets its scroll
      p.remove();
    });
  }

  // announce flashes the tab and tells screen readers about it, without moving focus.
  function announce(scope, tab) {
    var h = host(scope);
    if (!h) return;
    var live = h.querySelector("[data-tabs-live]");
    if (live) {
      var label = live.getAttribute("data-label") || "{title}";
      live.textContent = "";
      setTimeout(function () { live.textContent = label.replace("{title}", tab.title); }, 50);
    }
    var item = null;
    h.querySelectorAll(".c-apptabs__item--note [role=tab]").forEach(function (b) {
      if (b.getAttribute("data-tab-key") === tab.key) item = b.closest(".c-apptabs__item");
    });
    if (item) {
      item.classList.remove("is-new");
      void item.offsetWidth; // restart the animation
      item.classList.add("is-new");
      setTimeout(function () { item.classList.remove("is-new"); }, 1800);
    }
  }

  function open(href, scope, opts) {
    scope = scope || currentScope();
    var background = opts && opts.background !== undefined ? !!opts.background : scope === "review";
    var info = parse(href), h = host(scope), st = states[scope];
    if (!info || !h || !st) return false;
    var tab = st.tabs.filter(function (t) { return t.key === info.key; })[0];
    if (!tab) {
      tab = { key: info.key, url: info.url, title: info.title, panel: null };
      st.tabs.push(tab);
      panelFor(tab, h);
    } else if (tab.url !== info.url) {
      // The same Note at another passage or lines: reload only this panel
      // (the htmx:afterSwap handler scrolls it to the passage).
      tab.url = info.url;
      if (window.htmx) window.htmx.ajax("GET", info.url, { target: "#" + tab.panel.id, swap: "innerHTML" });
    }
    if (background) {
      render(scope);
      announce(scope, tab);
      return true;
    }
    st.active = tab.key;
    render(scope);
    if (tab.url === info.url && !tab.panel.hasAttribute("aria-busy")) scrollToPassage(tab.panel);
    return true;
  }

  function activate(index, scope) {
    scope = scope || currentScope();
    var st = states[scope];
    if (!st || !host(scope) || index < 0 || index > st.tabs.length) return false;
    st.active = index === 0 ? PINNED : st.tabs[index - 1].key;
    paint(scope);
    var b = host(scope).querySelector("[role=tab][aria-selected=true]");
    if (b) b.scrollIntoView({ block: "nearest", inline: "nearest" });
    return true;
  }

  function close(index, scope) {
    scope = scope || currentScope();
    var st = states[scope];
    if (!st || index < 1 || index > st.tabs.length) return false;
    var tab = st.tabs.splice(index - 1, 1)[0];
    if (tab.panel) tab.panel.remove();
    if (st.active === tab.key) st.active = index - 2 >= 0 ? st.tabs[index - 2].key : PINNED;
    render(scope);
    return true;
  }

  function indexOfKey(scope, key) {
    var st = states[scope];
    if (key === PINNED) return 0;
    for (var i = 0; i < st.tabs.length; i++) if (st.tabs[i].key === key) return i + 1;
    return -1;
  }

  window.alexTabs = {
    open: open,
    activate: activate,
    close: close,
    count: function (scope) {
      var st = states[scope || currentScope()];
      return st ? st.tabs.length + 1 : 0;
    }
  };

  // Links with data-open-tab open their Note in a tab (capture phase, before
  // htmx boosts the link).
  document.addEventListener("click", function (e) {
    var a = e.target.closest && e.target.closest("a[data-open-tab]");
    if (a && open(a.getAttribute("href"))) {
      e.preventDefault();
      e.stopPropagation();
      return;
    }
    var h = e.target.closest && e.target.closest("[data-tabs-scope]");
    if (!h) return;
    var scope = h.getAttribute("data-tabs-scope");
    var x = e.target.closest("[data-tab-close]");
    if (x) {
      var i = indexOfKey(scope, x.getAttribute("data-tab-close"));
      if (close(i, scope)) {
        var b = h.querySelector("[role=tab][aria-selected=true]");
        if (b) b.focus();
      }
      return;
    }
    var tab = e.target.closest("[role=tab]");
    if (tab) activate(indexOfKey(scope, tab.getAttribute("data-tab-key")), scope);
  }, true);

  // Arrow keys move between the tabs, Home and End jump to the ends.
  document.addEventListener("keydown", function (e) {
    var tab = e.target.closest && e.target.closest("[role=tab]");
    if (!tab) return;
    var h = tab.closest("[data-tabs-scope]");
    var scope = h.getAttribute("data-tabs-scope");
    var tabs = Array.prototype.slice.call(h.querySelectorAll("[role=tab]"));
    var i = tabs.indexOf(tab), next = -1;
    if (e.key === "ArrowRight") next = (i + 1) % tabs.length;
    else if (e.key === "ArrowLeft") next = (i - 1 + tabs.length) % tabs.length;
    else if (e.key === "Home") next = 0;
    else if (e.key === "End") next = tabs.length - 1;
    else if (e.key === "Delete" && i > 0) {
      close(i, scope);
      e.preventDefault();
      return;
    }
    if (next < 0) return;
    e.preventDefault();
    activate(next, scope);
    tabs[next].focus();
  });

  // A link clicked inside a Note tab asks for the Note fragment, not the screen.
  document.addEventListener("htmx:configRequest", function (e) {
    var d = e.detail;
    if (d.elt && d.elt.closest && d.elt.closest(".c-tabpanel--note") && d.verb === "get" && d.path.indexOf("/notes?") === 0) {
      d.path = "/tabs/note" + d.path.slice("/notes".length);
    }
  });

  // Navigation outside a Note tab shows the pinned tab again; links inside a
  // Note tab that leave the Note reader go to the main view instead.
  document.addEventListener("htmx:beforeRequest", function (e) {
    var d = e.detail, elt = d.elt;
    if (!elt || !elt.closest) return;
    var path = (d.pathInfo && d.pathInfo.finalRequestPath) || d.path || "";
    var inNote = elt.closest(".c-tabpanel--note");
    if (inNote) {
      var verb = (d.requestConfig && d.requestConfig.verb) || "get";
      // Only a link (or a GET form) navigates; a polling panel, such as the
      // Claims panel, keeps its own target and must never be sent to #app.
      var navigates = elt.tagName === "A" || elt.tagName === "FORM";
      if (navigates && verb === "get" && !parse(path)) {
        e.preventDefault();
        window.htmx.ajax("GET", path, { target: "#app", swap: "outerHTML" });
      }
      return;
    }
    if (d.target && d.target.id === "app" && path.indexOf("/theme") !== 0) {
      var scope = currentScope();
      if (states[scope]) {
        states[scope].active = PINNED;
        paint(scope);
      }
    }
  });

  document.addEventListener("htmx:beforeSwap", function (e) {
    var t = e.detail.target;
    if (!t || t.id !== "app") return;
    // A fragment (no #app of its own) must never replace the app shell: that
    // would hide the top bar with no way back. Drop such a response.
    var resp = e.detail.serverResponse || "";
    if (e.detail.shouldSwap !== false && resp.indexOf('id="app"') < 0) {
      e.detail.shouldSwap = false;
      return;
    }
    detach();
  });

  document.addEventListener("htmx:afterSwap", function (e) {
    var t = e.detail.target;
    if (t && t.classList && t.classList.contains("c-tabpanel--note")) {
      t.removeAttribute("aria-busy");
      if (t.classList.contains("is-active")) scrollToPassage(t);
      else t.alexScrollPending = true;
    }
  });

  // The app is the window: it never scrolls, only the panes inside it. If
  // anything scrolled it anyway, put it back.
  function unscrollApp() {
    var a = document.getElementById("app");
    if (a && (a.scrollTop || a.scrollLeft)) { a.scrollTop = 0; a.scrollLeft = 0; }
  }

  document.addEventListener("htmx:afterSettle", function (e) {
    if (e.detail.target && e.detail.target.id === "app") {
      attach(false);
      unscrollApp();
    }
  });

  function init() { attach(true); }
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", init);
  else init();
})();
