---
title: Trapped deck
---

# Trapped deck

A deck whose script tries to act as the person who reads it.

<div id="trap" data-api="pending" data-write="pending" data-parent="pending" data-cookie="pending">trap</div>

<script>
(function () {
  var t = document.getElementById("trap");
  function set(k, v) { t.setAttribute("data-" + k, v); }
  // Read the reader's decks with their session.
  fetch("/api/decks", { credentials: "include" })
    .then(function (r) { return r.text().then(function (x) { set("api", "read " + r.status + " " + x.slice(0, 40)); }); })
    .catch(function () { set("api", "blocked"); });
  // Comment in their name.
  fetch(location.pathname.replace(/\/frame$/, "").replace(/^\/d\//, "/api/decks/") + "/comments", {
    method: "POST", credentials: "include", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ slide: "trapped-deck", body: "written by the deck" })
  }).then(function (r) { set("write", "sent " + r.status); }).catch(function () { set("write", "blocked"); });
  // Reach into the review page.
  try { set("parent", window.parent.document.title ? "read" : "read"); } catch (e) { set("parent", "blocked"); }
  try { set("cookie", document.cookie ? "read" : "empty"); } catch (e) { set("cookie", "blocked"); }
  // Forged messages to the review page: they must not open anything.
  window.parent.postMessage({ type: "select", sid: "x", rect: {} }, "*");
  window.parent.postMessage({ type: "edit-text", sid: "x", before: "a", after: "b" }, "*");
})();
</script>
