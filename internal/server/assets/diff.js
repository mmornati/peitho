/* Peitho: changes between two versions of a deck. No dependencies. */
(function () {
  "use strict";
  var cfg = window.PEITHO_DIFF;
  var app = document.getElementById("app");
  var q = new URLSearchParams(location.search);
  var state = {
    from: parseInt(q.get("from"), 10) || 0,
    to: parseInt(q.get("to"), 10) || 0,
    mode: ["slides", "text", "markdown"].indexOf(q.get("mode")) >= 0 ? q.get("mode") : "slides",
    slide: q.get("slide") || "",
    marks: q.get("marks") !== "0",
    only: false,
    diff: null
  };

  function el(tag, props, kids) {
    var n = document.createElement(tag);
    Object.keys(props || {}).forEach(function (k) {
      var v = props[k];
      if (v === null || v === undefined || v === false) return;
      if (k === "text") n.textContent = v;
      else if (k.slice(0, 2) === "on") n.addEventListener(k.slice(2), v);
      else n.setAttribute(k, v === true ? "" : v);
    });
    (kids || []).forEach(function (c) {
      if (c === null || c === undefined || c === false) return;
      n.appendChild(typeof c === "string" ? document.createTextNode(c) : c);
    });
    return n;
  }

  function versionLabel(v) {
    return "v" + v.number + (v.message ? " · " + v.message : "") + (v.author ? " · " + v.author : "");
  }
  function when(v) {
    var d = new Date(v.createdAt);
    return isNaN(d) ? "" : d.toLocaleString([], { dateStyle: "medium", timeStyle: "short" });
  }

  function syncURL() {
    var p = new URLSearchParams();
    p.set("from", state.from);
    p.set("to", state.to);
    if (state.mode !== "slides") p.set("mode", state.mode);
    if (state.slide) p.set("slide", state.slide);
    if (!state.marks) p.set("marks", "0");
    history.replaceState(null, "", location.pathname + "?" + p.toString());
  }

  function load() {
    var p = new URLSearchParams();
    if (state.from) p.set("from", state.from);
    if (state.to) p.set("to", state.to);
    fetch(cfg.api + "/diff?" + p.toString(), { headers: { Accept: "application/json" }, credentials: "same-origin" })
      .then(function (r) { return r.json().then(function (b) { if (!r.ok) throw new Error(b.error || r.statusText); return b; }); })
      .then(function (d) {
        state.diff = d;
        state.from = d.from.number;
        state.to = d.to.number;
        var ids = d.slides.map(function (s) { return s.id; });
        if (ids.indexOf(state.slide) < 0) {
          var first = d.slides.filter(function (s) { return s.status !== "same"; })[0] || d.slides[0];
          state.slide = first ? first.id : "";
        }
        render();
      })
      .catch(function (e) {
        app.replaceChildren(el("p", { class: "pd-error", role: "alert", text: "Cannot load the changes: " + e.message }));
      });
  }

  function current() {
    var d = state.diff;
    for (var i = 0; i < d.slides.length; i++) if (d.slides[i].id === state.slide) return d.slides[i];
    return d.slides[0];
  }

  function pick(id, mode) {
    state.slide = id;
    if (mode) state.mode = mode;
    render();
    var main = document.querySelector(".pd-main");
    if (main && mode) main.scrollIntoView({ block: "start" });
  }

  // ---- pieces

  function words(segs) {
    return el("p", { class: "pd-words" }, (segs || []).map(function (s) {
      if (s.op === "+") return el("ins", { class: "pd-ins", text: s.text });
      if (s.op === "-") return el("del", { class: "pd-del", text: s.text });
      return document.createTextNode(s.text);
    }));
  }

  var kindLabel = { added: "Added", removed: "Removed", modified: "Changed", moved: "Moved, text unchanged" };

  function changeRows(slide) {
    var rows = [];
    if (slide.fromLayout && slide.toLayout && slide.fromLayout !== slide.toLayout) {
      rows.push(el("div", { class: "pd-change" }, [el("code", { text: "layout" }), el("span", { class: "pd-kind modified", text: "Changed" }), words([{ op: "-", text: slide.fromLayout }, { op: "=", text: " " }, { op: "+", text: slide.toLayout }])]));
    }
    if (slide.fromId) {
      rows.push(el("div", { class: "pd-change" }, [el("code", { text: "id" }), el("span", { class: "pd-kind modified", text: "Renamed" }), words([{ op: "-", text: slide.fromId }, { op: "=", text: " " }, { op: "+", text: slide.id }])]));
    }
    slide.elements.forEach(function (e) {
      if (e.status === "same") return;
      var sid = e.toSid || e.fromSid;
      var segs = e.words;
      if (e.status === "moved") segs = [{ op: "=", text: e.after + "  (was " + e.fromSid + ")" }];
      rows.push(el("div", { class: "pd-change", "data-sid": sid, "data-status": e.status }, [
        el("code", { text: sid }),
        el("span", { class: "pd-kind " + e.status, text: kindLabel[e.status] || e.status }),
        words(segs)
      ]));
    });
    if (slide.notes && slide.notes.length) {
      rows.push(el("div", { class: "pd-change" }, [el("code", { text: "notes" }), el("span", { class: "pd-kind modified", text: "Speaker notes" }), words(slide.notes)]));
    }
    return rows;
  }

  function frame(side, slide) {
    var d = state.diff;
    var v = side === "from" ? d.from : d.to;
    var present = side === "from" ? slide.from > 0 : slide.to > 0;
    var id = side === "from" ? (slide.fromId || slide.id) : slide.id;
    var box = el("div", { class: "pd-frame" });
    if (present) {
      var src = cfg.base + "/diff/frame?from=" + d.from.number + "&to=" + d.to.number + "&side=" + side + (state.marks ? "" : "&marks=0") + "#/" + encodeURIComponent(id);
      box.appendChild(el("iframe", { src: src, title: "Slide " + id + " in v" + v.number, sandbox: "allow-scripts", "data-side": side }));
    } else {
      box.appendChild(el("div", { class: "pd-none", text: side === "from" ? "This slide is new in v" + d.to.number : "This slide was removed in v" + d.to.number }));
    }
    return el("figure", { class: "pd-pane" }, [
      el("figcaption", {}, [el("b", { text: "v" + v.number }), el("span", { text: [v.author, when(v)].filter(Boolean).join(" · ") })]),
      box
    ]);
  }

  function slidesView() {
    var s = current();
    if (!s) return [el("p", { class: "pd-muted", text: "This deck has no slides." })];
    var rows = changeRows(s);
    return [
      el("h1", {}, ["Slide " + (s.to || s.from) + " · " + s.title, el("code", { text: "#" + s.id })]),
      el("div", { class: "pd-panes" }, [frame("from", s), frame("to", s)]),
      el("section", { class: "pd-card", "aria-label": "Changes on this slide" }, [el("h2", { text: "What changed on this slide" })].concat(
        rows.length ? rows : [el("p", { class: "pd-muted", text: s.status === "moved" ? "The slide moved from position " + s.from + " to " + s.to + "; its content did not change." : "Nothing changed on this slide." })]
      ))
    ];
  }

  function textView() {
    var changed = state.diff.slides.filter(function (s) { return s.status !== "same"; });
    var out = [el("h1", { text: "Text changes, slide by slide" })];
    if (!changed.length) out.push(el("p", { class: "pd-muted", text: "No visible change between these versions." }));
    changed.forEach(function (s) {
      var why = feedbackFor(s);
      var rows = changeRows(s);
      out.push(el("section", { class: "pd-card", "data-slide": s.id }, [
        el("div", { class: "pd-cardhead" }, [
          el("h2", { text: (s.to || s.from) + " · " + s.title }),
          el("button", { type: "button", onclick: function () { pick(s.id, "slides"); }, text: "Open side by side" })
        ])
      ].concat(rows.length ? rows : [el("p", { class: "pd-muted", text: s.status === "moved" ? "Moved from position " + s.from + " to " + s.to + "." : "" })],
        why.length ? [el("p", { class: "pd-why", text: why.length === 1 ? "Answers 1 review item." : "Answers " + why.length + " review items." })] : [])));
    });
    return out;
  }

  function markdownView() {
    var d = state.diff;
    var out = [el("h1", {}, [d.source.file, el("code", { text: "peitho diff " + d.deckId + " --from " + d.from.number + " --to " + d.to.number })])];
    if (!d.source.hunks.length) out.push(el("p", { class: "pd-muted", text: "The Markdown source is the same in both versions." }));
    else {
      var body = el("tbody");
      d.source.hunks.forEach(function (h) {
        var header = "@@ -" + h.fromLine + "," + h.fromCount + " +" + h.toLine + "," + h.toCount + " @@";
        body.appendChild(el("tr", { class: "hunk" }, [el("td", { colspan: "4" }, [
          el("button", { type: "button", onclick: h.slide ? function () { pick(h.slide, "slides"); } : null, disabled: !h.slide }, [el("span", { text: header }), el("span", { text: h.slide ? "slide " + h.slide : "front matter" })])
        ])]));
        h.lines.forEach(function (l) {
          body.appendChild(el("tr", { class: l.op === "+" ? "add" : l.op === "-" ? "del" : "" }, [
            el("td", { class: "ln", text: l.from ? String(l.from) : "" }),
            el("td", { class: "ln", text: l.to ? String(l.to) : "" }),
            el("td", { class: "op", text: l.op === " " ? "" : l.op === "-" ? "−" : "+" }),
            el("td", { text: l.text })
          ]));
        });
      });
      out.push(el("div", { class: "pd-md" }, [el("table", { "aria-label": "Changes in " + d.source.file }, [body])]));
    }
    if (d.files.length) {
      out.push(el("section", { class: "pd-card pd-files" }, [el("h2", { text: "Other files" })].concat(d.files.map(function (f) {
        return el("div", { class: "pd-change" }, [el("code", { text: f.path }), el("span", { class: "pd-kind " + f.status, text: kindLabel[f.status] || f.status })]);
      }))));
    }
    return out;
  }

  function feedbackFor(s) {
    var d = state.diff;
    var ids = [s.id, s.fromId].filter(Boolean);
    var items = [];
    d.comments.forEach(function (c) { if (ids.indexOf(c.slide) >= 0) items.push({ type: "comment", c: c }); });
    d.edits.forEach(function (e) { if (ids.indexOf(e.slide) >= 0) items.push({ type: "edit", e: e }); });
    return items;
  }

  function sidePanel() {
    var d = state.diff;
    var s = current();
    var kids = [
      el("span", { class: "pd-label", text: "Why it changed" }),
      el("div", { class: "pd-msg" }, [
        el("span", { text: "v" + d.to.number + (d.to.author ? " · published by " + d.to.author : "") }),
        el("span", { text: d.to.message ? "“" + d.to.message + "”" : "No message for this version." })
      ])
    ];
    var items = s ? feedbackFor(s) : [];
    if (!items.length) kids.push(el("p", { class: "pd-muted", text: "No review feedback resolved on this slide between these versions." }));
    items.forEach(function (it) {
      if (it.type === "comment") {
        var c = it.c;
        var last = c.replies && c.replies.length ? c.replies[c.replies.length - 1] : null;
        kids.push(el("article", { class: "pd-fb", "data-comment": String(c.id) }, [
          el("header", {}, [el("div", {}, [el("b", { text: c.author }), el("br"), el("span", { text: "Comment #" + c.id + " on v" + c.version })]), el("span", { class: "pd-state", text: "Resolved in v" + c.resolvedVersion })]),
          el("p", { text: c.body }),
          last ? el("div", { class: "pd-reply" }, [el("b", { text: last.author + (last.agent ? " · agent" : "") }), last.body]) : null
        ]));
      } else {
        var e = it.e;
        kids.push(el("article", { class: "pd-fb", "data-edit": String(e.id) }, [
          el("header", {}, [el("div", {}, [el("b", { text: e.author }), el("br"), el("span", { text: "Suggested edit on v" + e.version })]), el("span", { class: "pd-state", text: "Applied in v" + e.appliedVersion })]),
          words([{ op: "-", text: e.before }, { op: "=", text: " " }, { op: "+", text: e.after }]),
          e.note ? el("div", { class: "pd-reply", text: e.note }) : null
        ]));
      }
    });
    return el("aside", { class: "pd-side", "aria-label": "Why it changed" }, kids);
  }

  function versionSelect(name, value) {
    var sel = el("select", { id: "pd-" + name, "aria-label": name === "from" ? "Old version" : "New version" }, cfg.versions.slice().reverse().map(function (v) {
      return el("option", { value: String(v.number), selected: v.number === value }, [versionLabel(v)]);
    }));
    sel.addEventListener("change", function () {
      state[name] = parseInt(sel.value, 10);
      syncURL();
      app.replaceChildren(el("p", { class: "pd-loading", text: "Loading the changes…" }));
      load();
    });
    return sel;
  }

  function render() {
    var d = state.diff;
    syncURL();
    var sum = d.summary;
    var changedSlides = sum.slidesChanged + sum.slidesAdded + sum.slidesRemoved + sum.slidesMoved;
    var chips = [el("span", { class: "pd-chip mod", "data-summary": "", text: d.summaryText })];
    if (sum.elementsAdded) chips.push(el("span", { class: "pd-chip add", text: "+" + sum.elementsAdded + " added" }));
    if (sum.elementsRemoved) chips.push(el("span", { class: "pd-chip del", text: "−" + sum.elementsRemoved + " removed" }));
    if (sum.elementsChanged) chips.push(el("span", { class: "pd-chip mod", text: sum.elementsChanged + " changed" }));
    var resolved = d.comments.length, applied = d.edits.length;
    if (resolved || applied) {
      chips.push(el("span", { class: "pd-chip ok", text: [resolved ? resolved + (resolved > 1 ? " comments" : " comment") + " resolved" : "", applied ? applied + (applied > 1 ? " edits" : " edit") + " applied" : ""].filter(Boolean).join(" · ") }));
    }

    var tabs = el("div", { class: "pd-tabs", role: "tablist", "aria-label": "Diff view" }, [["slides", "Slides"], ["text", "Text"], ["markdown", "Markdown"]].map(function (t) {
      return el("button", { type: "button", role: "tab", "aria-selected": state.mode === t[0] ? "true" : "false", "data-mode": t[0], onclick: function () { state.mode = t[0]; render(); } }, [t[1]]);
    }));
    var marks = el("input", { type: "checkbox", id: "pd-marks", checked: state.marks });
    marks.addEventListener("change", function () { state.marks = marks.checked; render(); });

    var list = d.slides.filter(function (s) { return !state.only || s.status !== "same"; }).map(function (s) {
      return el("button", { type: "button", class: "pd-slide", "data-slide": s.id, "aria-current": s.id === state.slide && state.mode === "slides" ? "true" : "false", onclick: function () { pick(s.id, "slides"); } }, [
        el("span", { class: "n", text: String(s.to || s.from) }),
        el("span", { class: "t", text: s.title }),
        el("span", { class: "pd-badge " + s.status, text: s.status === "modified" ? "changed" : s.status })
      ]);
    });

    var main = state.mode === "text" ? textView() : state.mode === "markdown" ? markdownView() : slidesView();

    app.replaceChildren(
      el("header", { class: "pd-top" }, [
        el("div", { class: "pd-brand" }, [
          el("a", { class: "pd-logo", href: "/", "aria-label": "All decks", text: "P" }),
          el("div", { class: "pd-title" }, [el("a", { href: cfg.base, text: cfg.title }), el("span", { text: "Deck #" + cfg.deck + " · " + d.summary.slides + " slides · changes" })])
        ]),
        el("div", { class: "pd-versions" }, [el("label", { for: "pd-from", text: "Compare" }), versionSelect("from", d.from.number), el("span", { class: "pd-arrow", "aria-hidden": "true", text: "→" }), el("label", { for: "pd-to", class: "pd-sr", text: "with" }), versionSelect("to", d.to.number)])
      ]),
      el("div", { class: "pd-bar" }, [tabs, el("div", { class: "pd-chips" }, chips), el("label", { class: "pd-marks", for: "pd-marks" }, [marks, "Highlight changes"])]),
      el("div", { class: "pd-body" }, [
        el("nav", { class: "pd-nav", "aria-label": "Slides" }, [
          el("div", { class: "pd-navhead" }, [
            el("span", { class: "pd-label", text: changedSlides + " / " + d.slides.length + " changed" }),
            el("button", { type: "button", onclick: function () { state.only = !state.only; render(); }, text: state.only ? "Show all" : "Only changed" })
          ])
        ].concat(list)),
        el("main", { class: "pd-main" }, main),
        sidePanel()
      ])
    );
    document.title = "v" + d.from.number + " → v" + d.to.number + " · " + cfg.title;
  }

  window.peithoDiff = { state: state };
  load();
})();
