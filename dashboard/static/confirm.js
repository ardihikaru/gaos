/* The merge confirmation page (D-132 §5.4). The one-time token is in the URL fragment, which no
   request carries. Read it once, drop it from the address bar and the history, and post it in a
   body: /m/look shows the state, /m/act answers it. The server renders every fragment with
   html/template, so what arrives is escaped markup; a body that is not one of those fragments (a
   proxy's error page) is never inserted.

   This file loads without defer, so the theme is set before the body paints. Everything that
   touches the body waits for DOMContentLoaded. */
(function () {
  "use strict";
  var root = document.documentElement;
  try {
    var light = window.matchMedia && window.matchMedia("(prefers-color-scheme: light)").matches;
    root.setAttribute("data-theme", light ? "light" : "dark");
  } catch (e) {}

  var token = (location.hash || "").replace(/^#/, "");
  if (token) {
    try { history.replaceState(null, "", location.pathname + location.search); } catch (e) {}
  }

  // The status codes the confirm handlers answer with a fragment (mergeconfirm.go).
  var FRAGMENT_CODES = { 200: 1, 400: 1, 404: 1, 410: 1, 429: 1, 503: 1 };
  var pending = false;

  function frag() { return document.getElementById("mc-frag"); }

  // show swaps in a fragment. After an answer or a retry, the buttons that held focus are gone,
  // so focus moves to the new heading: a screen reader reads the outcome and a keyboard user is
  // not dropped to the top of the document.
  function show(html, moveFocus) {
    var el = frag();
    if (!el) { return; }
    el.innerHTML = html;
    wire();
    if (moveFocus) {
      var h = el.querySelector("h1");
      if (h) {
        try { h.focus({ preventScroll: true }); } catch (e) { h.focus(); }
        el.scrollIntoView({ block: "start", behavior: "auto" });
      }
    }
  }

  function post(path, body) {
    return fetch(path, {
      method: "POST",
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
      body: body,
      credentials: "same-origin",
      cache: "no-store",
      referrerPolicy: "no-referrer"
    }).then(function (r) {
      var ours = FRAGMENT_CODES[r.status] && /noindex/.test(r.headers.get("X-Robots-Tag") || "");
      if (!ours) { throw new Error("not a confirmation fragment: " + r.status); }
      return r.text();
    });
  }

  // failed is written here, not by the server, so it holds only constant markup.
  function failed() {
    pending = false;
    show('<h1 class="mc-title mc-title--warn" tabindex="-1">GAOS did not answer</h1>' +
      '<p class="mc-msg">Check your connection, then check again. If you had pressed a button, ' +
      'checking again shows whether the answer arrived.</p>' +
      (token ? '<div class="mc-retry"><button type="button" class="btn mc-btn" data-retry>Check again</button></div>' : ""),
      true);
  }

  function done(html) {
    pending = false;
    show(html, true);
  }

  // press disables every button in the fragment at once, so a double tap or a tap on the other
  // choice cannot send a second request; the pressed one shows the busy spinner.
  function press(b) {
    if (pending) { return false; }
    pending = true;
    var all = document.querySelectorAll("#mc-frag button");
    Array.prototype.forEach.call(all, function (x) {
      x.disabled = true;
      x.setAttribute("aria-busy", x === b ? "true" : "false");
    });
    b.classList.add("is-busy");
    return true;
  }

  function wire() {
    var el = frag();
    if (!el) { return; }
    Array.prototype.forEach.call(el.querySelectorAll("[data-action]"), function (b) {
      b.addEventListener("click", function () {
        if (!press(b)) { return; }
        post("m/act", "token=" + encodeURIComponent(token) + "&action=" + encodeURIComponent(b.getAttribute("data-action")))
          .then(done, failed);
      });
    });
    Array.prototype.forEach.call(el.querySelectorAll("[data-retry]"), function (b) {
      b.addEventListener("click", function () {
        if (!token || !press(b)) { return; }
        post("m/look", "token=" + encodeURIComponent(token)).then(done, failed);
      });
    });
  }

  function start() {
    if (!token) {
      show('<h1 class="mc-title mc-title--warn" tabindex="-1">This link is not valid</h1>' +
        '<p class="mc-msg">Open it again from your WhatsApp message, exactly as it was sent. ' +
        'Reloading this page does not work: the link is read once, then removed from the address bar.</p>');
      return;
    }
    post("m/look", "token=" + encodeURIComponent(token)).then(function (html) { show(html, false); }, failed);
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", start);
  } else {
    start();
  }
})();
