// Keyboard shortcuts for the Daily Review and Challenges.
//
// The templates declare what a key can do with data-shortcut="<action>" on
// the element that does it (a button, a link, a <details>). This file only
// maps keys to action names and activates the element, so no selector is tied
// to the layout. The listeners sit on document, so they survive HTMX swaps.
//
// Actions:
//   submit      Ctrl/Cmd+Enter   click the answer button (works from a text field)
//   next        Enter or ArrowRight
//   skip        S                "Pular" on a Question of the Daily Review
//   dispute     C
//   open-note   N                a link with data-open-tab
//   note-error  E                a <details>: opens it and focuses its field
//   option-1..4 1-4              multiple-choice options
//   true/false  V / F
//   score       1-5              a radiogroup; the one holding the focus is set
//   tabs        Ctrl/Cmd+1..9    window.alexTabs.activate(n-1)
//   leave       Esc              asks in a dialog, then activates the element
//   help        ?                the "? Atalhos" button (opens the overlay)
//
// Plain keys and Ctrl+Enter only act while the pinned tab is the active one;
// Ctrl/Cmd+1..9, ? and Esc work from any tab.
//
// The dialogs are data-shortcut-dialog="help|leave" with data-shortcut-confirm
// and data-shortcut-cancel buttons inside. While one is open only Esc (and the
// Tab key, trapped inside it) is handled.
(function () {
  var SEEN = "alex.shortcuts.seen";
  var seenThisPage = false;
  var openDialog = null;
  var returnFocus = null;

  function find(action) {
    return document.querySelector('[data-shortcut="' + action + '"]');
  }

  // A field where typing must not trigger a shortcut.
  function typing(el) {
    if (!el || !el.tagName) return false;
    if (el.isContentEditable) return true;
    var tag = el.tagName;
    if (tag === "TEXTAREA" || tag === "SELECT") return true;
    if (tag !== "INPUT") return false;
    return !/^(radio|checkbox|button|submit|reset)$/i.test(el.type || "text");
  }

  // Inside an open <details>, such as the "Pergunta ruim" form.
  function inOpenDetails(el) {
    return !!(el && el.closest && el.closest("details[open]"));
  }

  function interactive(el) {
    return !!(el && el.closest && el.closest("a[href], button, summary, input, select, textarea"));
  }

  // True when the pinned panel (Question, Correction, rating) is the visible
  // tab. Without a tab bar (Challenges) there is nothing hidden, so it is true.
  function pinnedActive() {
    var h = find("tabs");
    if (!h) return true;
    var b = h.querySelector("[role=tab][aria-selected=true]");
    return !b || b.getAttribute("data-tab-key") === "pinned";
  }

  function activate(el) {
    if (!el) return false;
    if (el.tagName === "DETAILS") {
      el.open = true;
      var f = el.querySelector("textarea, input:not([type=hidden])");
      if (f) f.focus();
      return true;
    }
    el.click();
    return true;
  }

  function dialog(name) {
    return document.querySelector('[data-shortcut-dialog="' + name + '"]');
  }

  function focusables(root) {
    return Array.prototype.filter.call(
      root.querySelectorAll("button, [href], input, select, textarea, [tabindex]"),
      function (n) { return !n.disabled && n.tabIndex >= 0; }
    );
  }

  function show(name) {
    var d = dialog(name);
    if (!d) return;
    returnFocus = document.activeElement;
    d.hidden = false;
    openDialog = d;
    var first = name === "leave" ? d.querySelector("[data-shortcut-cancel]") : focusables(d)[0];
    if (first) first.focus();
    if (name === "help") markSeen();
  }

  function hide() {
    if (!openDialog) return;
    openDialog.hidden = true;
    openDialog = null;
    if (returnFocus && returnFocus.focus && document.contains(returnFocus)) returnFocus.focus();
    returnFocus = null;
  }

  function markSeen() {
    seenThisPage = true;
    try { localStorage.setItem(SEEN, "1"); } catch (e) {}
  }

  // The button pulses once, the first time a session is shown.
  function pulse() {
    var b = find("help");
    if (!b || seenThisPage) return;
    var seen = false;
    try { seen = localStorage.getItem(SEEN) === "1"; } catch (e) {}
    seenThisPage = true;
    if (seen) return;
    try { localStorage.setItem(SEEN, "1"); } catch (e) {}
    b.classList.add("is-pulsing");
  }

  function focusInitial() {
    var f = document.querySelector("[data-shortcut-focus]");
    if (!f || (document.activeElement && f.contains(document.activeElement))) return;
    var r = f.querySelector('[data-shortcut="score"] input');
    if (r) r.focus({ preventScroll: true });
  }

  function onKeydown(e) {
    if (e.defaultPrevented || e.isComposing) return;
    var key = e.key;

    if (openDialog) {
      if (key === "Escape") {
        e.preventDefault();
        hide();
      } else if (key === "Tab") {
        var items = focusables(openDialog);
        if (!items.length) return;
        var first = items[0], last = items[items.length - 1];
        if (!openDialog.contains(document.activeElement)) {
          e.preventDefault();
          first.focus();
        } else if (e.shiftKey && document.activeElement === first) {
          e.preventDefault();
          last.focus();
        } else if (!e.shiftKey && document.activeElement === last) {
          e.preventDefault();
          first.focus();
        }
      }
      return;
    }

    var t = e.target;
    var mod = e.ctrlKey || e.metaKey;

    if (key === "Escape") {
      if (find("leave")) { e.preventDefault(); show("leave"); }
      return;
    }

    if (mod && !e.altKey) {
      if (key === "Enter") {
        if (inOpenDetails(t) || !pinnedActive()) return;
        // The conversation box sends its own message with it.
        if (t && t.closest && t.closest("[data-chat]")) return;
        var s = find("submit");
        if (s) { e.preventDefault(); activate(s); }
        return;
      }
      if (/^[1-9]$/.test(key) && !e.shiftKey && window.alexTabs && find("tabs")) {
        var n = parseInt(key, 10);
        if (n <= window.alexTabs.count()) {
          e.preventDefault();
          window.alexTabs.activate(n - 1);
        }
      }
      return;
    }
    if (mod || e.altKey) return;

    // Past this point: plain keys, never while typing or in an open form.
    if (typing(t) || inOpenDetails(t)) return;
    // The side panel (tabs, close, Salvar) is its own focus area.
    if (t && t.closest && t.closest("[data-side-panel]")) return;

    if (key === "?") {
      if (find("help")) { e.preventDefault(); show("help"); }
      return;
    }
    if (e.shiftKey) return;
    // A Note tab is showing: the Question or Correction behind it stays inert.
    if (!pinnedActive()) return;

    var action = null;
    var k = key.toLowerCase();
    if (/^[1-5]$/.test(k)) {
      var row = t && t.closest && t.closest('[data-shortcut="score"]');
      if (row) {
        var radio = row.querySelector('input[type="radio"][value="' + k + '"]');
        if (radio) { e.preventDefault(); radio.click(); radio.focus(); }
        return;
      }
      action = "option-" + k;
    } else if (k === "v") action = "true";
    else if (k === "f") action = "false";
    else if (k === "s") action = "skip";
    else if (k === "c") action = "dispute";
    else if (k === "n") action = "open-note";
    else if (k === "e") action = "note-error";
    else if (k === "arrowright" || (k === "enter" && !interactive(t))) action = "next";
    if (!action) return;
    var el = find(action);
    if (el && activate(el)) e.preventDefault();
  }

  function onClick(e) {
    var tgt = e.target.closest && e.target.closest("[data-shortcut-confirm], [data-shortcut-cancel], [data-shortcut='help']");
    if (!tgt) return;
    if (tgt.hasAttribute("data-shortcut-confirm")) {
      var target = find("leave");
      hide();
      if (target) target.click();
    } else if (tgt.hasAttribute("data-shortcut-cancel")) {
      hide();
    } else if (!openDialog) {
      show("help");
    }
  }

  document.addEventListener("keydown", onKeydown);
  document.addEventListener("click", onClick);
  // A click on the backdrop (the dialog element itself) cancels.
  document.addEventListener("mousedown", function (e) {
    if (openDialog && e.target === openDialog) hide();
  });
  document.addEventListener("htmx:afterSettle", function () {
    openDialog = null;
    returnFocus = null;
    pulse();
    focusInitial();
  });
  document.addEventListener("DOMContentLoaded", function () {
    pulse();
    focusInitial();
  });
})();
