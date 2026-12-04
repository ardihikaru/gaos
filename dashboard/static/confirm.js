/* The merge confirmation page (D-132 §5.4). The one-time token is in the URL fragment, which no
   request carries. Read it once, drop it from the address bar and the history, and post it in a
   body: /m/look shows the state, /m/act answers it. The server renders every fragment with
   html/template, so what arrives is escaped markup. */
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

  function frag() { return document.getElementById("mc-frag"); }

  function show(html) {
    var el = frag();
    if (el) { el.innerHTML = html; wire(); }
  }

  function post(path, body) {
    return fetch(path, {
      method: "POST",
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
      body: body,
      credentials: "same-origin",
      cache: "no-store",
      referrerPolicy: "no-referrer"
    }).then(function (r) { return r.text(); });
  }

  function failed() {
    show('<h1 class="mc-title mc-title--warn">GAOS did not answer</h1><p class="mc-msg">Check your connection and reload.</p>');
  }

  function wire() {
    var buttons = document.querySelectorAll("#mc-frag [data-action]");
    Array.prototype.forEach.call(buttons, function (b) {
      b.addEventListener("click", function () {
        Array.prototype.forEach.call(buttons, function (x) {
          x.disabled = true;
          x.setAttribute("aria-busy", x === b ? "true" : "false");
        });
        b.classList.add("is-busy");
        post("m/act", "token=" + encodeURIComponent(token) + "&action=" + encodeURIComponent(b.getAttribute("data-action")))
          .then(show, failed);
      });
    });
  }

  function start() {
    if (!token) {
      show('<h1 class="mc-title mc-title--warn">This link is not valid</h1>');
      return;
    }
    post("m/look", "token=" + encodeURIComponent(token)).then(show, failed);
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", start);
  } else {
    start();
  }
})();
