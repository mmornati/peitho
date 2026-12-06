/* Peitho review widget: comment on any element, edit text inline, reply and resolve.
   Served by the review server in the page around the deck; never part of the
   built deck file. The deck runs in a sandboxed frame with an opaque origin:
   its scripts cannot reach the review API nor this page. The bridge script in
   the frame (bridge.js) reports the current slide and the element picked, and
   applies marks and inline edits; its messages may be forged by the deck. */
(function () {
  "use strict";
  var cfgNode = document.getElementById("peitho-review");
  var frame = document.getElementById("prv-deck");
  if (!cfgNode || !frame) return;
  var cfg = JSON.parse(cfgNode.textContent);

  var state = { on: false, all: false, comments: [], edits: [], sig: "", sharing: false, slide: "", slides: [], ready: false };
  var nameKey = "peitho.reviewer";
  // Without sign-in (cfg.auth false) everyone may do everything.
  var ROLES = { none: 0, viewer: 1, commenter: 2, editor: 3, owner: 4 };
  var role = cfg.auth ? (ROLES[cfg.role] || 0) : ROLES.owner;
  var canComment = role >= ROLES.commenter;
  var isOwner = role >= ROLES.owner;

  function el(tag, attrs, children) {
    var e = document.createElement(tag);
    if (attrs) Object.keys(attrs).forEach(function (k) {
      if (k === "text") e.textContent = attrs[k];
      else if (k.slice(0, 2) === "on") e.addEventListener(k.slice(2), attrs[k]);
      else e.setAttribute(k, attrs[k]);
    });
    (children || []).forEach(function (c) { if (c) e.appendChild(typeof c === "string" ? document.createTextNode(c) : c); });
    return e;
  }

  function me() {
    if (cfg.user) return cfg.user.name || cfg.user.email;
    return (localStorage.getItem(nameKey) || "").trim() || "Anonymous";
  }

  function api(method, path, body) {
    return fetch(cfg.api + path, {
      method: method,
      headers: body ? { "Content-Type": "application/json" } : {},
      body: body ? JSON.stringify(body) : undefined
    }).then(function (r) {
      return r.json().then(function (j) {
        if (!r.ok) throw new Error(j.error || r.statusText);
        return j;
      });
    });
  }

  function when(iso) {
    var d = new Date(iso);
    return d.toLocaleDateString(undefined, { month: "short", day: "numeric" }) + " " + d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
  }

  function slideId() { return state.slide; }
  function str(v, max) { return typeof v === "string" ? v.slice(0, max) : ""; }
  function num(v) { return typeof v === "number" && isFinite(v) ? v : 0; }

  // ---- the deck frame
  function post(msg) {
    // The frame has an opaque origin: "*" is the only target that reaches
    // it, and the messages carry nothing secret (review state and marks).
    if (frame.contentWindow) frame.contentWindow.postMessage(msg, "*");
  }
  // The slide asked for in the address ("#/3" or "#/<slide id>") is sent to
  // the frame once it is ready, as one of the slide ids it announced: the
  // frame URL never carries anything from the address.
  var startSlide = location.hash.replace(/^#\/?/, "");
  try { startSlide = decodeURIComponent(startSlide); } catch (e) { startSlide = ""; }
  function startTarget() {
    if (/^\d+$/.test(startSlide)) return state.slides[parseInt(startSlide, 10) - 1] || "";
    return state.slides.indexOf(startSlide) >= 0 ? startSlide : "";
  }
  // Built from numbers only, so that nothing read from the page can turn the
  // frame address into something else.
  frame.src = "/d/" + (Number(cfg.deck) | 0) + "/frame?v=" + (Number(cfg.version) | 0);
  frame.addEventListener("load", function () { frame.focus(); });

  // ---- toolbar
  var toggleBtn = el("button", { type: "button", class: "prv-toggle", "data-prv": "toggle", title: "Review mode (C)", onclick: function () { setOn(!state.on); } }, ["Review"]);
  var countBadge = el("span", { class: "prv-count", "data-prv": "count" });
  toggleBtn.appendChild(countBadge);
  var versionTag = el("span", { class: "prv-version" }, ["v" + cfg.version + (cfg.version === cfg.latest ? "" : " (old)")]);
  var bar = el("div", { class: "prv-bar" }, [toggleBtn, versionTag]);
  if (cfg.confidential) {
    bar.appendChild(el("span", { class: "prv-version prv-confidential", "data-prv": "confidential", title: "Shared with named people only; do not forward" }, ["Confidential"]));
  }
  if (cfg.version !== cfg.latest) {
    bar.appendChild(el("a", { class: "prv-latest", href: cfg.base }, ["Open latest (v" + cfg.latest + ")"]));
  }
  if (cfg.version > 1) {
    bar.appendChild(el("a", { class: "prv-changes", "data-prv": "changes", href: cfg.base + "/diff?from=" + (cfg.version - 1) + "&to=" + cfg.version, title: "What changed since v" + (cfg.version - 1) }, ["Changes"]));
  }
  document.body.appendChild(bar);

  // ---- panel
  var nameInput = el("input", { type: "text", class: "prv-name", placeholder: "Your name", "aria-label": "Your name", value: localStorage.getItem(nameKey) || "" });
  nameInput.addEventListener("change", function () { localStorage.setItem(nameKey, nameInput.value.trim()); });
  var scopeBtn = el("button", { type: "button", class: "prv-scope", "data-prv": "scope", onclick: function () { state.all = !state.all; renderPanel(); } });
  var list = el("div", { class: "prv-list", "data-prv": "list" });
  var shareBox = el("div", { class: "prv-share", "data-prv": "share-box", hidden: "hidden" });
  var shareBtn = isOwner && cfg.auth ? el("button", { type: "button", class: "prv-share-btn", "data-prv": "share", onclick: function () { toggleSharing(); } }, ["Share"]) : null;
  var who = cfg.user ? el("div", { class: "prv-who", "data-prv": "who" }, [
    el("span", { text: cfg.user.email }), el("span", { class: "prv-tag", text: cfg.role })
  ]) : null;
  var panel = el("aside", { class: "prv-panel", "aria-label": "Review" }, [
    el("div", { class: "prv-head" }, [
      el("strong", { text: cfg.title || "Review" }),
      shareBtn,
      el("button", { type: "button", class: "prv-close", "aria-label": "Close review", onclick: function () { setOn(false); } }, ["×"])
    ]),
    el("div", { class: "prv-help", text: canComment ? "Click any element of the slide to comment on it or edit its text." : "You can read this deck and its comments. Ask the owner for commenter access to take part." }),
    cfg.auth ? who : nameInput,
    shareBox,
    scopeBtn,
    list
  ]);
  document.body.appendChild(panel);

  // ---- popover
  var pop = null;
  function closePop(keepFrame) {
    if (!pop) return;
    pop.node.remove();
    pop = null;
    if (!keepFrame) post({ type: "deselect" });
  }

  function openPop(sel) {
    closePop(true);
    var sid = sel.sid;
    var text = el("textarea", { class: "prv-input", rows: "3", placeholder: "Comment on this element…", "aria-label": "Comment" });
    var status = el("div", { class: "prv-status" });
    var commentBtn = el("button", { type: "button", class: "prv-primary", "data-prv": "submit-comment" }, ["Comment"]);
    var editBtn = el("button", { type: "button", "data-prv": "edit-text" }, ["Edit text"]);
    var cancelBtn = el("button", { type: "button", "data-prv": "cancel", onclick: function () { closePop(); } }, ["Cancel"]);
    var node = el("div", { class: "prv-pop", role: "dialog", "aria-label": "Comment on " + sid }, [
      el("div", { class: "prv-sid", text: sid }), text, el("div", { class: "prv-actions" }, [commentBtn, editBtn, cancelBtn]), status
    ]);
    document.body.appendChild(node);
    var f = frame.getBoundingClientRect();
    var top = Math.min(f.top + sel.rect.bottom + 8, window.innerHeight - 190);
    var left = Math.min(Math.max(8, f.left + sel.rect.left), window.innerWidth - 340 - (state.on ? 340 : 0));
    node.style.top = Math.max(8, top) + "px";
    node.style.left = Math.max(8, left) + "px";
    pop = { node: node, sid: sid, slide: sel.slide, quote: sel.quote, editing: false, status: status, button: commentBtn };
    text.focus();

    commentBtn.addEventListener("click", function () {
      if (pop.editing) { post({ type: "edit-get" }); return; }
      var body = text.value.trim();
      if (!body) { status.textContent = "Write a comment first."; return; }
      commentBtn.disabled = true;
      api("POST", "/comments", { version: cfg.version, slide: pop.slide || slideId(), sid: sid, quote: pop.quote, body: body, author: me() })
        .then(function () { closePop(); refresh(true); })
        .catch(function (e) { status.textContent = e.message; commentBtn.disabled = false; });
    });

    editBtn.addEventListener("click", function () {
      if (pop.editing) { post({ type: "edit-cancel" }); closePop(); return; }
      pop.editing = true;
      text.style.display = "none";
      commentBtn.textContent = "Save edit";
      commentBtn.setAttribute("data-prv", "save-edit");
      editBtn.textContent = "Discard";
      status.textContent = "Edit the text directly on the slide, then save.";
      post({ type: "edit-start" });
      frame.focus();
    });
  }

  // The frame answered "edit-get" with the edited text.
  function saveEdit(m) {
    if (!pop || !pop.editing || m.sid !== pop.sid) return;
    var before = str(m.before, 5000), after = str(m.after, 5000);
    if (after === before) { pop.status.textContent = "Nothing changed."; return; }
    pop.button.disabled = true;
    api("POST", "/edits", { version: cfg.version, slide: pop.slide || slideId(), sid: pop.sid, before: before, after: after, author: me() })
      .then(function () {
        post({ type: "edit-saved" });
        closePop();
        refresh(true);
      })
      .catch(function (e) { if (pop) { pop.status.textContent = e.message; pop.button.disabled = false; } });
  }

  // ---- messages from the deck frame (untrusted: the deck may send them too)
  window.addEventListener("message", function (e) {
    if (e.source !== frame.contentWindow || !e.data || typeof e.data !== "object") return;
    var m = e.data;
    switch (m.type) {
      case "ready":
        state.ready = true;
        state.slides = Array.isArray(m.slides) ? m.slides.slice(0, 2000).map(function (x) { return str(x, 200); }) : [];
        var target = startTarget();
        startSlide = "";
        if (target && target !== str(m.slide, 200)) post({ type: "go", slide: target, sid: "" });
        else slideChanged(m);
        post({ type: "review", on: state.on, canComment: canComment });
        renderMarks();
        break;
      case "slide":
        slideChanged(m);
        break;
      case "select":
        if (!state.on || !canComment) return;
        var r = m.rect || {};
        openPop({ sid: str(m.sid, 200), slide: str(m.slide, 200), quote: str(m.quote, 300), rect: { top: num(r.top), left: num(r.left), bottom: num(r.bottom), right: num(r.right) } });
        break;
      case "deselect":
        if (!(pop && pop.editing)) closePop(true);
        break;
      case "edit-text":
        saveEdit({ sid: str(m.sid, 200), before: m.before, after: m.after });
        break;
      case "key":
        if (m.key === "c" || m.key === "C") setOn(!state.on);
        else if (m.key === "Escape") closePop();
        break;
    }
  });

  function slideChanged(m) {
    var id = str(m.slide, 200);
    var changed = id !== state.slide;
    state.slide = id;
    var h = str(m.hash, 300);
    if (h === "" || h.charAt(0) === "#") {
      try { history.replaceState(null, "", location.pathname + location.search + h); } catch (err) { /* ignore */ }
    }
    if (changed) { closePop(true); renderPanel(); renderPeople(); presence(false); }
  }

  document.addEventListener("keydown", function (e) {
    var t = e.target;
    if (t && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName))) {
      if (e.key === "Escape") closePop();
      return;
    }
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    if (e.key === "c" || e.key === "C") { setOn(!state.on); e.preventDefault(); }
    else if (e.key === "Escape") closePop();
    else if (/^(ArrowRight|ArrowDown|PageDown| )$/.test(e.key)) { post({ type: "nav", dir: "next" }); e.preventDefault(); }
    else if (/^(ArrowLeft|ArrowUp|PageUp)$/.test(e.key)) { post({ type: "nav", dir: "prev" }); e.preventDefault(); }
  });

  function setOn(on) {
    state.on = on;
    document.body.classList.toggle("prv-on", on);
    toggleBtn.setAttribute("aria-pressed", on ? "true" : "false");
    if (!on) closePop();
    post({ type: "review", on: on, canComment: canComment });
    renderPanel();
  }

  // ---- rendering
  function threadCard(c) {
    var replyInput = el("textarea", { class: "prv-input", rows: "2", placeholder: "Reply…", "aria-label": "Reply" });
    var card = el("div", { class: "prv-thread" + (c.status === "resolved" ? " is-resolved" : ""), "data-comment": String(c.id) }, [
      el("div", { class: "prv-meta" }, [
        el("button", { type: "button", class: "prv-link", text: c.slide + (c.sid ? " › " + c.sid.split(".").pop() : ""), onclick: function () { goTo(c.slide, c.sid); } }),
        el("span", { text: " · v" + c.version + (c.status === "resolved" ? " · resolved" + (c.resolvedVersion ? " in v" + c.resolvedVersion : "") : "") })
      ]),
      c.quote ? el("blockquote", { class: "prv-quote", text: c.quote.length > 140 ? c.quote.slice(0, 140) + "…" : c.quote }) : null,
      el("div", { class: "prv-msg" }, [el("b", { text: c.author }), el("span", { class: "prv-when", text: " " + when(c.createdAt) }), el("p", { text: c.body })])
    ]);
    (c.replies || []).forEach(function (r) {
      card.appendChild(el("div", { class: "prv-msg prv-reply" + (r.agent ? " is-agent" : "") }, [
        el("b", { text: r.author }), r.agent ? el("span", { class: "prv-tag", text: "agent" }) : null,
        el("span", { class: "prv-when", text: " " + when(r.createdAt) }), el("p", { text: r.body })
      ]));
    });
    var send = el("button", { type: "button", "data-prv": "reply" }, ["Reply"]);
    send.addEventListener("click", function () {
      var body = replyInput.value.trim();
      if (!body) return;
      send.disabled = true;
      api("POST", "/comments/" + c.id + "/replies", { body: body, author: me() }).then(function () { refresh(true); }).catch(function () { send.disabled = false; });
    });
    var resolve = el("button", { type: "button", "data-prv": c.status === "resolved" ? "reopen" : "resolve" }, [c.status === "resolved" ? "Reopen" : "Resolve"]);
    resolve.addEventListener("click", function () {
      api("POST", "/comments/" + c.id + "/status", { status: c.status === "resolved" ? "open" : "resolved", by: me() }).then(function () { refresh(true); });
    });
    if (canComment) {
      card.appendChild(replyInput);
      card.appendChild(el("div", { class: "prv-actions" }, [send, resolve]));
    }
    return card;
  }

  function editCard(e) {
    return el("div", { class: "prv-thread prv-edit is-" + e.status, "data-edit": String(e.id) }, [
      el("div", { class: "prv-meta" }, [
        el("button", { type: "button", class: "prv-link", text: e.slide + " › " + e.sid.split(".").pop(), onclick: function () { goTo(e.slide, e.sid); } }),
        el("span", { text: " · text edit · " + e.status + (e.appliedVersion ? " in v" + e.appliedVersion : "") })
      ]),
      el("div", { class: "prv-msg" }, [el("b", { text: e.author }), el("span", { class: "prv-when", text: " " + when(e.createdAt) })]),
      el("del", { class: "prv-before", text: e.before }),
      el("ins", { class: "prv-after", text: e.after }),
      e.note ? el("p", { class: "prv-note", text: e.note }) : null
    ]);
  }

  function goTo(slide, sid) {
    post({ type: "go", slide: slide, sid: sid || "" });
  }

  function renderPanel() {
    if (pop || (document.activeElement && panel.contains(document.activeElement) && document.activeElement.tagName === "TEXTAREA" && document.activeElement.value)) return;
    var sl = slideId();
    scopeBtn.textContent = state.all ? "Showing: all slides" : "Showing: this slide";
    list.innerHTML = "";
    var comments = state.comments.filter(function (c) { return state.all ? c.status === "open" : c.slide === sl; });
    var edits = state.edits.filter(function (e) { return state.all ? e.status === "pending" : e.slide === sl; });
    comments.sort(function (a, b) { return (a.status === b.status ? 0 : a.status === "open" ? -1 : 1) || a.id - b.id; });
    comments.forEach(function (c) { list.appendChild(threadCard(c)); });
    edits.forEach(function (e) { list.appendChild(editCard(e)); });
    if (!comments.length && !edits.length) list.appendChild(el("p", { class: "prv-empty", text: state.all ? "No open comments." : "No comments on this slide yet." }));
    renderMarks();
  }

  function renderMarks() {
    var counts = {}, edited = [];
    state.comments.forEach(function (c) { if (c.status === "open" && c.sid && c.version <= cfg.latest) counts[c.sid] = (counts[c.sid] || 0) + 1; });
    state.edits.forEach(function (e) { if (e.status === "pending" && e.version === cfg.version) edited.push(e.sid); });
    post({ type: "marks", counts: counts, edited: edited });
    var open = state.comments.filter(function (c) { return c.status === "open"; }).length;
    countBadge.textContent = open ? String(open) : "";
  }

  function refresh(force) {
    return Promise.all([api("GET", "/comments"), api("GET", "/edits")]).then(function (res) {
      var sig = JSON.stringify(res);
      if (!force && sig === state.sig) return;
      state.sig = sig;
      state.comments = res[0];
      state.edits = res[1];
      renderPanel();
    }).catch(function () { /* server unreachable: keep the last state */ });
  }

  // ---- sharing (owner only)
  function toggleSharing() {
    state.sharing = !state.sharing;
    if (!state.sharing) { shareBox.hidden = true; return; }
    shareBox.hidden = false;
    shareBox.textContent = "Loading…";
    api("GET", "/sharing").then(function (sh) { renderSharing(sh); }).catch(function (e) { shareBox.textContent = e.message; });
  }

  function roleSelect(value, withNone) {
    var s = el("select", { class: "prv-role" });
    // Everyone signed in can be at most a commenter: editors publish code
    // that runs in every reader's browser, so that role is given by name.
    var roles = [["viewer", "Viewer"], ["commenter", "Commenter"]].concat(withNone ? [] : [["editor", "Editor"]]);
    (withNone ? [["", "Only people added"]] : []).concat(roles).forEach(function (o) {
      var opt = el("option", { value: o[0], text: withNone && o[0] ? "Everyone signed in: " + o[1].toLowerCase() : o[1] });
      if (o[0] === value) opt.selected = true;
      s.appendChild(opt);
    });
    return s;
  }

  function dateOnly(v) { return typeof v === "string" ? v.slice(0, 10) : ""; }

  function renderSharing(sh, message) {
    shareBox.innerHTML = "";
    var members = sh.members || {};
    var until = {};
    Object.keys(sh.memberUntil || {}).forEach(function (e) { until[e] = dateOnly(sh.memberUntil[e]); });
    var status = el("div", { class: "prv-status", "data-prv": "share-status", text: message || "" });
    function save() {
      var link = confidential.checked ? "" : linkSel.value;
      api("PUT", "/sharing", {
        members: members, linkAccess: link, noChannels: !channels.checked, confidential: confidential.checked,
        memberUntil: until, expiresAt: expires.value
      }).then(function (out) {
        renderSharing(out, "Saved.");
      }).catch(function (e) { status.textContent = e.message; });
    }
    var confidential = el("input", { type: "checkbox", "data-prv": "share-confidential" });
    confidential.checked = !!sh.confidential;
    confidential.addEventListener("change", save);
    shareBox.appendChild(el("label", { class: "prv-member prv-channels", title: "Named people only, no chat channels, no excerpt in emails, downloads for editors only" },
      [confidential, el("span", { text: "Confidential" })]));
    var linkSel = roleSelect(sh.linkAccess || "", true);
    linkSel.setAttribute("data-prv", "link-access");
    linkSel.addEventListener("change", save);
    if (sh.confidential) linkSel.disabled = true;
    shareBox.appendChild(el("div", { class: "prv-share-title", text: "Who can open this deck" }));
    shareBox.appendChild(linkSel);
    shareBox.appendChild(el("div", { class: "prv-member" }, [el("span", { text: sh.owner || "" }), el("span", { class: "prv-tag", text: "owner" })]));
    Object.keys(members).sort().forEach(function (email) {
      var sel = roleSelect(members[email], false);
      sel.addEventListener("change", function () { members[email] = sel.value; save(); });
      var end = el("input", { type: "date", class: "prv-date", title: "Access until (empty: no end)", "aria-label": "Access of " + email + " until", value: until[email] || "" });
      end.addEventListener("change", function () { if (end.value) until[email] = end.value; else delete until[email]; save(); });
      var rm = el("button", { type: "button", class: "prv-link", "aria-label": "Remove " + email, onclick: function () { delete members[email]; delete until[email]; save(); } }, ["Remove"]);
      shareBox.appendChild(el("div", { class: "prv-member", "data-member": email }, [el("span", { text: email }), sel, end, rm]));
    });
    var email = el("input", { type: "email", class: "prv-name", placeholder: "name@example.com", "aria-label": "Email to add", "data-prv": "share-email" });
    var newRole = roleSelect("commenter", false);
    var add = el("button", { type: "button", "data-prv": "share-add", onclick: function () {
      var v = email.value.trim().toLowerCase();
      if (!v || v.indexOf("@") < 1) { status.textContent = "Enter an email address."; return; }
      members[v] = newRole.value;
      save();
    } }, ["Add"]);
    shareBox.appendChild(el("div", { class: "prv-member prv-add" }, [email, newRole, add]));
    var channels = el("input", { type: "checkbox", "data-prv": "share-channels" });
    channels.checked = !sh.noChannels;
    channels.addEventListener("change", save);
    if (sh.confidential) channels.disabled = true;
    shareBox.appendChild(el("label", { class: "prv-member prv-channels", title: "Turn off for confidential decks: emails to the people of the deck still go out" },
      [channels, el("span", { text: "Post comments and versions to the team's chat channels" })]));
    var expires = el("input", { type: "date", class: "prv-date", "data-prv": "share-expires", "aria-label": "Delete the deck on", value: dateOnly(sh.expiresAt) });
    expires.addEventListener("change", save);
    shareBox.appendChild(el("label", { class: "prv-member", title: "The deck, its versions and comments are deleted on that day" },
      [el("span", { text: "Delete the deck on" }), expires]));
    var armed = false;
    var del = el("button", { type: "button", class: "prv-link prv-danger", "data-prv": "share-delete", onclick: function () {
      if (!armed) { armed = true; del.textContent = "Click again to delete it for good"; return; }
      api("DELETE", "").then(function () { location.href = "/"; }).catch(function (e) { status.textContent = e.message; });
    } }, ["Delete this deck"]);
    shareBox.appendChild(el("div", { class: "prv-member" }, [del]));
    shareBox.appendChild(status);
  }

  // ---- live: who is here, and what happens, as it happens
  var tab = sessionStorage.getItem("peitho.tab");
  if (!tab) {
    var rnd = new Uint8Array(12);
    crypto.getRandomValues(rnd);
    tab = Array.prototype.map.call(rnd, function (b) { return ("0" + b.toString(16)).slice(-2); }).join("");
    sessionStorage.setItem("peitho.tab", tab);
  }
  var myId = "";
  var people = [];
  var peopleBox = el("div", { class: "prv-people", "data-prv": "people" });
  bar.appendChild(peopleBox);
  var toastBox = el("div", { class: "prv-toast", "data-prv": "toast", role: "status", "aria-live": "polite", hidden: "hidden" });
  document.body.appendChild(toastBox);
  var toastTimer = 0;

  function toast(text, link, linkText) {
    while (toastBox.firstChild) toastBox.removeChild(toastBox.firstChild);
    toastBox.appendChild(el("span", { text: text }));
    if (link) toastBox.appendChild(el("a", { href: link, "data-prv": "toast-link" }, [linkText]));
    toastBox.removeAttribute("hidden");
    clearTimeout(toastTimer);
    if (!link) toastTimer = setTimeout(function () { toastBox.setAttribute("hidden", "hidden"); }, 6000);
  }

  function hue(s) {
    var h = 0;
    for (var i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) % 360;
    return h;
  }
  function initials(name) {
    var parts = name.replace(/@.*/, "").split(/[\s._-]+/).filter(Boolean);
    return ((parts[0] || "?").charAt(0) + (parts.length > 1 ? parts[parts.length - 1].charAt(0) : "")).toUpperCase();
  }
  function slideNumber(id) { return state.slides.indexOf(id) + 1; }

  function renderPeople() {
    while (peopleBox.firstChild) peopleBox.removeChild(peopleBox.firstChild);
    var here = slideId();
    var others = people.filter(function (p) { return p.id !== myId; });
    others.slice(0, 6).forEach(function (p) {
      var n = slideNumber(p.slide);
      var chip = el("button", {
        type: "button", class: "prv-person" + (p.slide === here ? " is-here" : ""), "data-person": p.id, "data-slide": p.slide,
        title: p.name + (n ? " · slide " + n : ""), "aria-label": p.name + (n ? ", on slide " + n : ""),
        onclick: function () { goTo(p.slide); }
      }, [initials(p.name)]);
      chip.style.background = "hsl(" + hue(p.id) + " 55% 42%)";
      peopleBox.appendChild(chip);
    });
    if (others.length > 6) peopleBox.appendChild(el("span", { class: "prv-person prv-more", text: "+" + (others.length - 6) }));
  }

  function presence(leave) {
    if (!state.ready) return;
    var body = { id: tab, slide: slideId(), name: me(), leave: !!leave };
    if (leave) {
      if (navigator.sendBeacon) navigator.sendBeacon(cfg.api + "/presence", new Blob([JSON.stringify(body)], { type: "application/json" }));
      return;
    }
    api("POST", "/presence", body).then(function (r) { myId = r.id; renderPeople(); }).catch(function () { /* offline */ });
  }

  var live = false;
  if (window.EventSource) {
    var es = new EventSource(cfg.api + "/live");
    es.onopen = function () { live = true; };
    es.onerror = function () { live = false; };
    es.addEventListener("presence", function (e) { people = JSON.parse(e.data) || []; renderPeople(); });
    ["comment", "reply", "status", "edit"].forEach(function (kind) {
      es.addEventListener(kind, function (e) {
        refresh(true);
        var ev = JSON.parse(e.data);
        if (kind === "edit" || !ev.author || ev.author === me()) return;
        var n = slideNumber(ev.slide);
        var where = n ? " on slide " + n : "";
        if (kind === "comment") toast(ev.author + " commented" + where);
        else if (kind === "reply") toast(ev.author + " replied" + where);
      });
    });
    es.addEventListener("version", function (e) {
      var ev = JSON.parse(e.data);
      if (ev.version > cfg.latest) toast((ev.author || "Someone") + " published version " + ev.version, cfg.base, "Open it");
    });
  }

  document.addEventListener("visibilitychange", function () { presence(document.visibilityState === "hidden"); });
  window.addEventListener("pagehide", function () { presence(true); });
  nameInput.addEventListener("change", function () { presence(false); });
  refresh(true);
  // Live updates make polling a safety net: often without them, rarely with.
  var ticks = 0;
  setInterval(function () {
    ticks++;
    if (!live || ticks % 8 === 0) refresh();
    if (ticks % 5 === 0 && document.visibilityState !== "hidden") presence(false);
  }, 4000);
  window.peithoReview = { refresh: refresh, setOn: setOn };
})();
