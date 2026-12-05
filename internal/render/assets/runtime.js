/* Peitho runtime: navigation, scaling, overview, speaker notes. No dependencies. */
(function () {
  "use strict";
  var stage = document.querySelector(".pt-stage");
  var slides = Array.prototype.slice.call(document.querySelectorAll(".pt-slide"));
  var progress = document.querySelector(".pt-progress");
  var counter = document.querySelector(".pt-counter");
  var prevBtn = document.querySelector("[data-pt-action=prev]");
  var nextBtn = document.querySelector("[data-pt-action=next]");
  var notesPanel = document.querySelector(".pt-notes-panel");
  var notesBody = document.querySelector(".pt-notes-panel .pt-notes-body");
  var overview = document.querySelector(".pt-overview");
  var help = document.querySelector(".pt-help");
  var current = 0;
  var listeners = [];

  function clamp(i) { return Math.max(0, Math.min(slides.length - 1, i)); }

  function indexFromHash() {
    var h = decodeURIComponent(location.hash.replace(/^#\/?/, ""));
    if (!h) return 0;
    if (/^\d+$/.test(h)) return clamp(parseInt(h, 10) - 1);
    for (var i = 0; i < slides.length; i++) {
      if (slides[i].getAttribute("data-slide-id") === h) return i;
    }
    return 0;
  }

  var viewport = document.querySelector(".pt-viewport");

  function scale() {
    // The viewport can be narrower than the window (e.g. when a review panel is open).
    var w = viewport.clientWidth || window.innerWidth;
    var h = viewport.clientHeight || window.innerHeight;
    var s = Math.min(w / 1280, h / 720);
    stage.style.transform = "scale(" + s + ")";
  }

  function render() {
    slides.forEach(function (el, i) {
      var active = i === current;
      el.classList.toggle("is-active", active);
      el.setAttribute("aria-hidden", active ? "false" : "true");
    });
    var n = slides.length;
    if (progress) progress.style.width = (n > 1 ? (current / (n - 1)) * 100 : 100) + "%";
    if (counter) counter.textContent = (current + 1) + " / " + n;
    if (prevBtn) prevBtn.disabled = current === 0;
    if (nextBtn) nextBtn.disabled = current === n - 1;
    if (notesBody) {
      var notes = slides[current].querySelector(".pt-notes");
      notesBody.innerHTML = notes && notes.innerHTML.trim() ? notes.innerHTML : "<p><em>No notes for this slide.</em></p>";
    }
    if (overview) {
      Array.prototype.forEach.call(overview.querySelectorAll("button"), function (b, i) {
        b.classList.toggle("is-current", i === current);
      });
    }
    document.title = (slides[current].getAttribute("data-title") || "") + (document.body.getAttribute("data-deck-title") ? " · " + document.body.getAttribute("data-deck-title") : "");
    listeners.forEach(function (fn) { try { fn(current); } catch (e) { /* ignore listener errors */ } });
  }

  function go(i, fromHash) {
    var next = clamp(i);
    if (next === current && fromHash !== "init") return;
    current = next;
    render();
    if (fromHash !== true) {
      var hash = "#/" + (current + 1);
      if (location.hash !== hash) history.replaceState(null, "", hash);
    }
  }

  function toggle(el, force) {
    if (!el) return false;
    var open = force === undefined ? !el.classList.contains("is-open") : force;
    el.classList.toggle("is-open", open);
    return open;
  }

  function fullscreen() {
    if (!document.fullscreenElement && document.documentElement.requestFullscreen) {
      document.documentElement.requestFullscreen().catch(function () {});
    } else if (document.exitFullscreen) {
      document.exitFullscreen().catch(function () {});
    }
  }

  function onKey(e) {
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    var t = e.target;
    if (t && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName))) return;
    switch (e.key) {
      case "ArrowRight": case "ArrowDown": case "PageDown": case " ": case "Enter":
        go(current + 1); break;
      case "ArrowLeft": case "ArrowUp": case "PageUp": case "Backspace":
        go(current - 1); break;
      case "Home": go(0); break;
      case "End": go(slides.length - 1); break;
      case "f": case "F": fullscreen(); break;
      case "n": case "N": toggle(notesPanel); break;
      case "o": case "O": toggle(overview); break;
      case "?": toggle(help); break;
      case "Escape": toggle(overview, false); toggle(help, false); break;
      default: return;
    }
    e.preventDefault();
  }

  var touchX = null;
  document.addEventListener("touchstart", function (e) { touchX = e.touches[0].clientX; }, { passive: true });
  document.addEventListener("touchend", function (e) {
    if (touchX === null) return;
    var dx = e.changedTouches[0].clientX - touchX;
    if (Math.abs(dx) > 50) go(current + (dx < 0 ? 1 : -1));
    touchX = null;
  }, { passive: true });

  document.addEventListener("keydown", onKey);
  document.addEventListener("click", function (e) {
    var a = e.target.closest("[data-pt-action]");
    if (a) {
      var act = a.getAttribute("data-pt-action");
      if (act === "prev") go(current - 1);
      else if (act === "next") go(current + 1);
      else if (act === "overview") toggle(overview);
      else if (act === "notes") toggle(notesPanel);
      else if (act === "fullscreen") fullscreen();
      return;
    }
    var o = e.target.closest("[data-pt-goto]");
    if (o) { go(parseInt(o.getAttribute("data-pt-goto"), 10)); toggle(overview, false); }
  });
  window.addEventListener("hashchange", function () { go(indexFromHash(), true); });
  window.addEventListener("resize", scale);

  window.peitho = {
    version: document.body.getAttribute("data-peitho-version"),
    get current() { return current; },
    get count() { return slides.length; },
    go: function (i) { go(i); },
    next: function () { go(current + 1); },
    prev: function () { go(current - 1); },
    onChange: function (fn) { listeners.push(fn); },
    slide: function (i) { return slides[i === undefined ? current : i]; }
  };

  scale();
  current = indexFromHash();
  go(current, "init");
  document.body.setAttribute("data-pt-ready", "true");
})();
