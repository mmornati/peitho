/* Peitho review bridge: runs inside the sandboxed deck frame, next to the
   deck's own scripts. It has no access to the review API or to the reader's
   session: it only tells the review page (the parent window) which slide is
   shown and which element was picked, and applies what the page asks
   (review mode, marks, inline text editing). Everything it says may be
   forged by the deck's scripts, and the page treats it that way. */
(function () {
  "use strict";
  if (!window.peitho || window.parent === window) return;
  var parentWin = window.parent;
  // The page is served from the same host; this document has an opaque
  // origin, but its URL still names that host.
  var target = location.origin;
  var on = false, canComment = false;
  var selected = null, editing = null; // editing: { node, html, before }

  function send(msg) { parentWin.postMessage(msg, target); }
  function text(node) { return (node.innerText || node.textContent || "").trim(); }
  function slideId() { var s = window.peitho.slide(); return s ? s.getAttribute("data-slide-id") : ""; }
  function bySid(sid) {
    var all = document.querySelectorAll(".pt-slide [data-sid]");
    for (var i = 0; i < all.length; i++) if (all[i].getAttribute("data-sid") === sid) return all[i];
    return null;
  }
  function slideIds() {
    return Array.prototype.map.call(document.querySelectorAll(".pt-slide"), function (s) { return s.getAttribute("data-slide-id"); });
  }
  function rect(n) {
    var r = n.getBoundingClientRect();
    return { top: r.top, left: r.left, bottom: r.bottom, right: r.right };
  }

  function deselect() {
    stopEdit(false);
    if (selected) selected.classList.remove("prv-selected");
    selected = null;
  }

  function stopEdit(keep) {
    if (!editing) return;
    editing.node.contentEditable = "false";
    if (keep) editing.node.classList.add("prv-edited");
    else editing.node.innerHTML = editing.html;
    editing = null;
  }

  document.addEventListener("mouseover", function (e) {
    if (!on || selected) return;
    var t = e.target.closest && e.target.closest(".pt-slide.is-active [data-sid]");
    document.querySelectorAll(".prv-hover").forEach(function (n) { if (n !== t) n.classList.remove("prv-hover"); });
    if (t) t.classList.add("prv-hover");
  });

  document.addEventListener("click", function (e) {
    if (!on) return;
    if (e.target.closest(".pt-controls, .pt-overview, .pt-notes-panel")) return;
    var t = e.target.closest(".pt-slide.is-active [data-sid]");
    if (!t) { if (!editing) { deselect(); send({ type: "deselect" }); } return; }
    if (editing && editing.node.contains(t)) return;
    if (!canComment) return;
    // Prefer the block wrapper unless an image was clicked.
    if (t.tagName !== "IMG") t = t.closest(".pt-b") || t;
    e.preventDefault();
    e.stopPropagation();
    deselect();
    selected = t;
    t.classList.add("prv-selected");
    document.querySelectorAll(".prv-hover").forEach(function (n) { n.classList.remove("prv-hover"); });
    send({ type: "select", sid: t.getAttribute("data-sid") || "", slide: slideId(), quote: text(t).slice(0, 300), rect: rect(t) });
  }, true);

  document.addEventListener("keydown", function (e) {
    var t = e.target;
    if (t && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName))) {
      if (e.key === "Escape") send({ type: "key", key: "Escape" });
      return;
    }
    if ((e.key === "c" || e.key === "C" || e.key === "Escape") && !e.metaKey && !e.ctrlKey && !e.altKey) {
      send({ type: "key", key: e.key });
      if (e.key !== "Escape") e.preventDefault();
    }
  });

  function marks(counts, edited) {
    document.querySelectorAll(".prv-commented").forEach(function (n) { n.classList.remove("prv-commented"); n.removeAttribute("data-prv-count"); });
    Object.keys(counts || {}).forEach(function (sid) {
      var n = bySid(sid);
      if (n) { n.classList.add("prv-commented"); n.setAttribute("data-prv-count", String(counts[sid] | 0)); }
    });
    (edited || []).forEach(function (sid) { var n = bySid(String(sid)); if (n) n.classList.add("prv-edited"); });
  }

  window.addEventListener("message", function (e) {
    if (e.source !== parentWin || !e.data || typeof e.data !== "object") return;
    var m = e.data;
    switch (m.type) {
      case "review":
        on = !!m.on;
        canComment = !!m.canComment;
        document.body.classList.toggle("prv-on", on);
        if (!on) deselect();
        break;
      case "deselect":
        deselect();
        break;
      case "marks":
        marks(m.counts, m.edited);
        break;
      case "go":
        var ids = slideIds(), i = ids.indexOf(String(m.slide));
        if (i >= 0) window.peitho.go(i);
        if (m.sid) {
          var n = bySid(String(m.sid));
          if (n) { n.classList.add("prv-flash"); setTimeout(function () { n.classList.remove("prv-flash"); }, 1200); }
        }
        break;
      case "nav":
        if (m.dir === "next") window.peitho.next(); else if (m.dir === "prev") window.peitho.prev();
        break;
      case "edit-start":
        if (!selected || editing) return;
        editing = { node: selected, html: selected.innerHTML, before: text(selected) };
        selected.contentEditable = "true";
        selected.focus();
        break;
      case "edit-get":
        if (editing) send({ type: "edit-text", sid: editing.node.getAttribute("data-sid") || "", before: editing.before, after: text(editing.node) });
        break;
      case "edit-saved":
        stopEdit(true);
        break;
      case "edit-cancel":
        stopEdit(false);
        break;
    }
  });

  window.peitho.onChange(function () {
    deselect();
    send({ type: "slide", slide: slideId(), index: window.peitho.current, hash: location.hash });
  });
  window.addEventListener("hashchange", function () { send({ type: "slide", slide: slideId(), index: window.peitho.current, hash: location.hash }); });
  send({ type: "ready", slide: slideId(), index: window.peitho.current, slides: slideIds(), hash: location.hash });
})();
