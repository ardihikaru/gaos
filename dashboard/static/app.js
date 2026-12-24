/* GAOS Mission Control — the client half.
 *
 * Everything in here is behaviour the server has no opinion about: what the
 * browser is looking at, what the browser has focused, and how long a toast
 * stays up. NOTHING in here renders markup. If a function in this file ever
 * starts building HTML, the fragment it is building belongs in a Go template
 * and the reason it did not is worth writing down.
 *
 * htmx 2.0.4, vendored in static/htmx.min.js — no CDN, same rule the landing
 * page and pustaka follow: zero third-party requests at runtime.
 */
(function () {
  "use strict";

  var RM = window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;

  /* ---------- theme ----------
     Client-side, and it writes a cookie so the pre-paint script in page.html
     can restore the choice before the first paint on the next load. A server
     round-trip cannot beat first paint, which is why this is not a fragment. */
  function applyTheme(t) {
    document.documentElement.setAttribute("data-theme", t);
    var b = document.getElementById("themeBtn");
    if (b) b.setAttribute("aria-label", t === "dark" ? "Switch to light theme" : "Switch to dark theme");
    document.cookie = "gaos_theme=" + t + ";path=/;max-age=31536000;samesite=lax";
  }
  function toggleTheme() {
    applyTheme(document.documentElement.getAttribute("data-theme") === "dark" ? "light" : "dark");
  }

  /* ---------- sheets and modals ----------
     They are plain hidden attributes. The server decides whether a sheet has
     content; the client decides whether you are still looking at it. */
  function closeEl(id) {
    var el = document.getElementById(id);
    if (el) el.hidden = true;
  }

  document.addEventListener("click", function (e) {
    var t = e.target.closest("[data-close-sheet],[data-close-modal],[data-answer-open],[data-timing-open],[data-sheet-open],[data-toggle],[data-nav],#themeBtn,#boTheme");
    if (!t) return;

    if (t.id === "themeBtn" || t.id === "boTheme") { toggleTheme(); return; }

    if (t.dataset.closeSheet) { closeEl(t.dataset.closeSheet); return; }
    // e.detail is 0 for a click synthesised by Enter or Space: a keyboard close.
    if (t.dataset.closeModal) { closeModal(t.dataset.closeModal, e.detail === 0); return; }
    if (t.dataset.answerOpen) { openAnswer(t, e.detail === 0); return; }
    if (t.dataset.timingOpen || t.dataset.sheetOpen) { openTiming(t, e.detail === 0); return; }

    /* An inline form that only exists to be revealed — the BRD editor and the
       new-product block. Server state does not change, so neither should the
       server be asked. */
    if (t.dataset.toggle) {
      var f = document.getElementById(t.dataset.toggle);
      if (f) {
        f.hidden = !f.hidden;
        if (!f.hidden) f.scrollIntoView({ block: "nearest" });
      }
      return;
    }
  });

  /* A settings form's "Saved." (the kinds editor, D-103 §2.1; the unit checks,
     D-105 §4.1) describes the form as it was saved: the first edit after that
     makes it untrue, so it goes. "input" catches typing, "change" a select. */
  function clearSaved(e) {
    var kf = e.target.closest && e.target.closest("[data-kinds-form]");
    var saved = kf && kf.querySelector("[data-kinds-saved]");
    if (saved) saved.remove();
  }
  document.addEventListener("input", clearSaved);
  document.addEventListener("change", clearSaved);

  /* The unit checks' result source (D-106 §4.3): the fields of the source not
     selected are hidden. A field swap, so no transition; without JavaScript
     the blocks stay as rendered for the saved source. */
  document.addEventListener("change", function (e) {
    var sel = e.target.closest && e.target.closest("select[data-unit-source]");
    if (!sel || !sel.form) return;
    sel.form.querySelectorAll("[data-unit-src]").forEach(function (b) {
      b.hidden = b.getAttribute("data-unit-src") !== sel.value;
    });
  });

  /* ---------- the Contacts form (D-110, design §6.4) ----------
     Client-side only, no request: picking a task-tracker person from the GitHub
     account list fills the Name from the option's label (until the operator
     types a name of their own); Everything and the kinds exclude each other;
     the default recipient needs no account; and Save stays off until the
     form is sendable, with the hint saying why. */
  function syncContacts(form) {
    if (!form) return;
    var def = form.querySelector("#ctDefault"), login = form.querySelector("#ctLogin");
    var dest = form.querySelector("#ctDest"), hint = form.querySelector("#ctHint");
    var send = form.querySelector('button[type="submit"]');
    var isDef = !!(def && def.checked);
    if (login) login.disabled = isDef;
    var who = login ? login.value.trim() : "", where = dest ? dest.value.trim() : "";
    var kinds = form.querySelectorAll("input[data-ct-kind]:checked").length;
    var all = form.querySelector("input[data-ct-all]");
    var msg = "", ok = false;
    if (!isDef && !who) msg = "Save stays off until the contact has a GitHub account, or is the default recipient.";
    else if (!where) msg = "Save stays off until the contact has a destination.";
    else if (isDef && where.toLowerCase() === "tracker") msg = "The default recipient has no task-tracker number: give it a number or a group id.";
    else {
      ok = true;
      msg = "Saves " + (isDef ? "the default recipient" : who) + ", notified on " +
        (kinds ? kinds + (kinds === 1 ? " kind." : " kinds.") : "everything.");
      if (!kinds && all && !all.checked) msg = "Nothing ticked under Notify on: " + msg.charAt(0).toLowerCase() + msg.slice(1);
    }
    if (send && !form.hasAttribute("data-busy")) send.disabled = !ok;
    if (hint) hint.textContent = msg;
  }
  document.addEventListener("input", function (e) {
    var form = e.target.closest && e.target.closest("#contactsForm");
    if (!form) return;
    if (e.target.id === "ctName") delete e.target.dataset.auto; // the operator's own name wins
    if (e.target.id === "ctLogin") {
      var name = form.querySelector("#ctName"), v = e.target.value.trim();
      var opt = null;
      form.querySelectorAll("#ctPeople option").forEach(function (o) { if (o.value === v) opt = o; });
      if (name && opt && (name.value.trim() === "" || name.dataset.auto)) {
        name.value = opt.label || opt.textContent;
        name.dataset.auto = "1";
      }
    }
    syncContacts(form);
  });
  document.addEventListener("change", function (e) {
    var form = e.target.closest && e.target.closest("#contactsForm");
    if (!form) return;
    if (e.target.hasAttribute("data-ct-all") && e.target.checked) {
      form.querySelectorAll("input[data-ct-kind]").forEach(function (k) { k.checked = false; });
    } else if (e.target.hasAttribute("data-ct-kind")) {
      var all = form.querySelector("input[data-ct-all]");
      var any = form.querySelectorAll("input[data-ct-kind]:checked").length > 0;
      if (all) all.checked = !any; // a kind replaces Everything; the last one unticked brings it back
    }
    syncContacts(form);
  });
  document.body.addEventListener("htmx:load", function (e) {
    var t = e.target;
    syncContacts(t && t.id === "contactsForm" ? t : t && t.querySelector ? t.querySelector("#contactsForm") : null);
  });

  /* ---------- keyboard ---------- */
  document.addEventListener("keydown", function (e) {
    var tag = (e.target.tagName || "").toUpperCase();
    if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return;
    if (openModal()) return; // a dialog owns the keyboard while it is up

    // "/" goes to the page's own search when it has one (Contacts), else to the global one.
    if (e.key === "/") { e.preventDefault(); var s = document.querySelector("[data-page-search]") || document.getElementById("search"); if (s) { s.focus(); s.select(); } }
    if (e.key === "t" || e.key === "T") toggleTheme();
  });

  /* ---------- search ----------
     A client-side filter over the product cards. Server-side search over the
     graph is a real feature and belongs with the graph, not here. */
  document.addEventListener("input", function (e) {
    if (e.target.id !== "search") return;
    var q = e.target.value.trim().toLowerCase();
    document.querySelectorAll(".mcard").forEach(function (c) {
      c.hidden = q !== "" && c.textContent.toLowerCase().indexOf(q) < 0;
    });
  });

  /* ---------- modals ----------
     A modal is open while its .modal-back is not hidden. The answer sheet
     (.modal-anim) has an enter and an exit. */
  var trigger = null;      // what opened the answer sheet: focus goes back here
  var openedByKey = false; // a key opened it: then it appears without motion

  function openModal() {
    var all = document.querySelectorAll(".modal-back:not([hidden])");
    return all.length ? all[all.length - 1] : null;
  }

  function closeModal(id, instant) {
    var back = document.getElementById(id);
    if (!back || back.hidden) return;
    if (back.classList.contains("modal-anim") && !instant && !RM) {
      back.removeAttribute("data-instant");
      back.setAttribute("data-state", "closing");
      setTimeout(function () { finishClose(back); }, 150);
    } else {
      finishClose(back);
    }
    if (id === "answerModal" || id === "timingModal" || id === "conversationModal" || id === "sendBackModal" || id === "aiProfileModal" || id === "clearNoticesModal") returnFocus();
  }
  function finishClose(back) {
    back.hidden = true;
    back.removeAttribute("data-state");
    back.removeAttribute("data-instant");
    // live.js holds back pane refreshes while a dialog is up.
    document.dispatchEvent(new CustomEvent("gaos:modal-closed"));
  }

  /* Focus goes back to whatever opened the sheet. An answered question's row
     is gone by then, so the next row takes it -- Enter answers the next agent
     -- and failing that the card on the board, then the page title. */
  function returnFocus() {
    var t = trigger;
    trigger = null;
    if (!t) return;
    var el = t.id && document.getElementById(t.id);
    if (!el && t.row != null) {
      var rows = document.querySelectorAll(".inbox-row");
      el = rows[Math.min(t.row, rows.length - 1)];
    }
    if (!el && t.card) el = document.querySelector('[data-card-id="' + CSS.escape(t.card) + '"],[data-card="' + CSS.escape(t.card) + '"]');
    if (!el) el = document.getElementById("inboxTitle") || document.querySelector("#boMain h2");
    if (el) el.focus({ preventScroll: false });
  }

  function openAnswer(t, byKey) {
    if (!window.htmx) return;
    var rows = Array.prototype.slice.call(document.querySelectorAll(".inbox-row"));
    var card = t.closest("[data-card-id],[data-card]");
    trigger = {
      id: t.id || "",
      row: rows.indexOf(t) >= 0 ? rows.indexOf(t) : null,
      card: card ? (card.dataset.cardId || card.dataset.card) : null,
    };
    openedByKey = byKey;
    htmx.ajax("GET", t.dataset.answerOpen, { target: "#sink", swap: "innerHTML" });
  }

  // A card's timing sheet (D-081): the same trigger bookkeeping as the answer
  // sheet, so focus goes back to the chip on close. showAnswer opens it too --
  // it has no form, and showAnswer's form steps find nothing and pass.
  var openAt = ""; // "result": the sheet was asked for by a card's Merge… button (D-156)
  function openTiming(t, byKey) {
    if (!window.htmx) return;
    var card = t.closest("[data-card-id],[data-card]");
    trigger = { id: t.id || "", row: null, card: card ? (card.dataset.cardId || card.dataset.card) : null };
    openedByKey = byKey;
    openAt = t.dataset.timingAt || "";
    htmx.ajax("GET", t.dataset.timingOpen || t.dataset.sheetOpen, { target: "#sink", swap: "innerHTML" });
  }

  // Runs when the server swaps the sheet in.
  function showAnswer(back) {
    if (back.hidden) return;
    if (openedByKey || RM) back.setAttribute("data-instant", "");
    // Reading a layout property commits the closed state (opacity 0,
    // scale .96) so data-state="open" transitions from it. Not
    // requestAnimationFrame: a tab the browser is not painting never runs it,
    // and the sheet would stay invisible while it holds the focus. Not a class:
    // htmx's settle step rewrites a swapped element's class 20ms later.
    void back.offsetWidth;
    back.setAttribute("data-state", "open");
    openedByKey = false;
    var mod = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent) ? "⌘↵" : "Ctrl ↵";
    back.querySelectorAll("[data-mod-enter]").forEach(function (k) { k.textContent = mod; });
    syncAnswer();
    var first = back.querySelector('input[name="choice"]:checked, #noticesClearForm input[name="mode"]:checked');
    if (first && first.value === "4") first = back.querySelector("#answerOwn");
    (first || back.querySelector(".modal")).focus();
  }

  /* One field carries name="text" at a time: the note for 1-3, the textarea for
     4. Submit stays disabled until the answer is sendable, and the hint says
     why rather than an alert. */
  var SENDING = "Sending\u2026 waiting for the server. If nothing comes back within 20 seconds the button returns and you can send again.";

  function syncAnswer() {
    var form = document.getElementById("answerForm");
    if (!form) return;
    var picked = form.querySelector('input[name="choice"]:checked');
    var n = picked ? picked.value : "";
    var own = form.querySelector("#answerOwn");
    var note = form.querySelector("#answerNote");
    var noteField = form.querySelector("#answerNoteField");
    var hint = form.querySelector("#answerHint");
    var send = form.querySelector('button[type="submit"]');
    var other = n === "4";
    if (own) { if (other) own.setAttribute("name", "text"); else own.removeAttribute("name"); }
    if (note) { if (other) note.removeAttribute("name"); else note.setAttribute("name", "text"); }
    if (noteField) noteField.hidden = other;
    var ok = n !== "" && (!other || (own && own.value.trim() !== ""));
    if (send && !form.classList.contains("htmx-request")) send.disabled = !ok;
    if (hint) {
      hint.classList.toggle("warn", !ok && other && own && own.value !== "");
      if (form.classList.contains("htmx-request")) hint.textContent = SENDING;
      else if (!n) hint.textContent = "Send answer stays off until you pick one of the answers above.";
      else if (other && !ok) hint.textContent = "Write your answer in the box to send option 4.";
      else if (other) hint.textContent = "Sends your own words.";
      else if (n === "1" && form.querySelector('input[value="1"]') && form.querySelector(".rec")) hint.textContent = "Sends option 1, the recommendation.";
      else hint.textContent = "Sends option " + n + ".";
    }
  }

  function pick(n) {
    var form = document.getElementById("answerForm");
    var r = form && form.querySelector('input[name="choice"][value="' + n + '"]');
    if (!r) return;
    r.checked = true;
    syncAnswer();
    if (n === "4") form.querySelector("#answerOwn").focus();
    else r.focus();
  }

  document.addEventListener("change", function (e) {
    if (e.target.name === "choice" && e.target.closest("#answerForm")) syncAnswer();
  });
  document.addEventListener("input", function (e) {
    if (e.target.id !== "answerOwn") return;
    var r = document.getElementById("answerOther");
    if (r && !r.checked && e.target.value !== "") r.checked = true;
    syncAnswer();
  });
  document.addEventListener("focusin", function (e) {
    if (e.target.id !== "answerOwn") return;
    var r = document.getElementById("answerOther");
    if (r && !r.checked) { r.checked = true; syncAnswer(); }
  });

  var submittedByKey = false;
  document.addEventListener("click", function (e) {
    if (e.target.closest && e.target.closest('#answerForm button[type="submit"], #ncGo')) submittedByKey = e.detail === 0;
  }, true);

  /* The dialog's keyboard: Esc closes, Tab stays inside, 1-4 pick, Cmd/Ctrl+Enter
     sends. Captured, so the page's own shortcuts (/, T) never see these keys. */
  document.addEventListener("keydown", function (e) {
    var back = openModal();
    if (!back) return;
    var inText = /^(TEXTAREA|SELECT)$/.test(e.target.tagName) ||
      (e.target.tagName === "INPUT" && !/^(radio|checkbox|button|submit)$/.test(e.target.type));

    if (e.key === "Escape") {
      // Esc in a textarea with words in it steps out of the field first, so
      // one stray key does not throw away what the operator wrote.
      if (e.target.id === "answerOwn" && e.target.value.trim() !== "") {
        e.preventDefault();
        var r = document.getElementById("answerOther");
        if (r) r.focus();
        return;
      }
      e.preventDefault();
      closeModal(back.id, true);
      return;
    }
    if (e.key === "Tab") {
      var f = Array.prototype.filter.call(
        back.querySelectorAll('button:not([disabled]),[href],input:not([disabled]),textarea:not([disabled]),select:not([disabled]),summary,[tabindex]:not([tabindex="-1"])'),
        function (el) { return el.offsetParent !== null && !(el.type === "radio" && !el.checked); });
      if (!f.length) return;
      var first = f[0], last = f[f.length - 1];
      if (e.shiftKey && (document.activeElement === first || !back.contains(document.activeElement))) { e.preventDefault(); last.focus(); }
      else if (!e.shiftKey && (document.activeElement === last || !back.contains(document.activeElement))) { e.preventDefault(); first.focus(); }
      return;
    }
    if (back.id !== "answerModal") return;
    if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
      e.preventDefault();
      var form = document.getElementById("answerForm");
      var send = form && form.querySelector('button[type="submit"]');
      if (send && !send.disabled) { submittedByKey = true; form.requestSubmit(send); }
      else if (form) {
        var h = form.querySelector("#answerHint");
        if (h) h.classList.add("warn");
      }
      return;
    }
    if (!inText && !e.metaKey && !e.ctrlKey && !e.altKey && /^[1-4]$/.test(e.key)) {
      e.preventDefault();
      pick(e.key);
    }
  }, true);

  // The answer landed: close the sheet. A refusal keeps it open, and the
  // toast says why.
  // The send-back landed (D-084): close its sheet. A refusal keeps it open.
  document.body.addEventListener("htmx:afterRequest", function (e) {
    if (!e.detail.elt || e.detail.elt.id !== "sendBackForm") return;
    var st = e.detail.xhr ? e.detail.xhr.status : 0;
    if (st >= 200 && st < 300) closeModal("sendBackModal", false);
  });

  // An open timeline asks for itself every few seconds (D-153). A good answer replaces the section that
  // asked, so one that is still on the page was not answered: nothing came back, or a 5xx, or a proxy's
  // own 404 page during a deploy, which htmx takes for an answer. Say so; the next good answer replaces
  // the section, and the line with it.
  document.body.addEventListener("htmx:afterRequest", function (e) {
    var sec = e.detail && e.detail.elt;
    if (!sec || !sec.classList || !sec.classList.contains("tm-live")) return;
    if (e.detail.xhr && e.detail.xhr.status === 401) {
      // The session is over: take the card off the screen, and stop asking. The sign-in sheet came with
      // the 401 and would lie behind the dialog.
      var back = document.getElementById("timingModal");
      trigger = null; // focus goes to the sign-in, not to the card behind it
      closeModal("timingModal", true);
      if (back) back.textContent = "";
      var u = document.getElementById("loginUser");
      if (u) u.focus();
      return;
    }
    if (!document.contains(sec)) return;
    var line = sec.querySelector(".tm-live-stale"), last = sec.querySelector(".tm-live-last");
    if (line) line.hidden = false;
    if (last) last.hidden = true;
  });

  // The Result section of a repository card (D-155). It asks for itself while a pull request is being
  // opened, and its buttons replace it. No answer: say so, with a way to read again.
  document.body.addEventListener("htmx:afterRequest", function (e) {
    var el = e.detail && e.detail.elt, st = e.detail && e.detail.xhr ? e.detail.xhr.status : 0;
    var sec = el && el.closest ? el.closest(".tm-result") : null;
    if (!sec || !document.contains(sec) || (st > 0 && st < 500)) return;
    var lost = sec.querySelector(".tm-result-lost");
    if (!lost) return;
    lost.hidden = false;
    // The click may have arrived although its answer did not, so look by itself, three times at most: a
    // read changes nothing. A good answer replaces the section, and the count with it.
    var tries = Number(sec.dataset.tries || 0) + 1;
    sec.dataset.tries = tries;
    if (tries > 3) return;
    setTimeout(function () {
      var again = document.contains(sec) && lost.querySelector("button");
      if (again && !again.disabled) again.click();
    }, 1500 * tries);
  });
  // A replaced section must not drop the keyboard: its heading takes the focus its button had.
  var resultHadFocus = "";
  document.body.addEventListener("htmx:beforeRequest", function (e) {
    var el = e.detail && e.detail.elt;
    var sec = el && el.tagName === "BUTTON" ? el.closest(".tm-result") : null;
    if (sec && sec.contains(document.activeElement)) resultHadFocus = sec.id;
  });
  document.body.addEventListener("htmx:oobBeforeSwap", function (e) {
    var t = e.detail && e.detail.target;
    if (t && t.classList && t.classList.contains("tm-result") && t.contains(document.activeElement)) resultHadFocus = t.id;
  });
  document.body.addEventListener("htmx:oobAfterSwap", function () {
    if (!resultHadFocus) return;
    var sec = document.getElementById(resultHadFocus), on = document.activeElement;
    resultHadFocus = "";
    var h = sec && (!on || on === document.body || !document.contains(on)) ? sec.querySelector("h4") : null;
    if (h) h.focus({ preventScroll: true });
  });

  // The sheet while a request is in flight: the button is off because the answer
  // is on its way, and the hint says so instead of repeating "Sends option N".
  document.body.addEventListener("htmx:beforeRequest", function (e) {
    var f = e.detail.elt;
    if (!f || f.id !== "answerForm") return;
    var h = f.querySelector("#answerHint");
    if (h) { h.classList.remove("warn"); h.textContent = SENDING; }
  });
  // No answer from the server (timeout, a dropped connection): htmx has already
  // lifted the disabled state; say what happened and what to do. Nothing is known
  // to be recorded, so the way forward is to look at the inbox, then send again.
  function answerNotSent(e) {
    var f = e.detail && e.detail.elt;
    if (!f || f.id !== "answerForm") return;
    setTimeout(function () {
      syncAnswer();
      var h = f.querySelector("#answerHint");
      if (h) {
        h.textContent = "The server did not answer, so this may not have been recorded. Press Send answer to try again; if the question is gone from Needs you, it was recorded.";
        h.classList.add("warn");
      }
    }, 0);
  }
  document.body.addEventListener("htmx:timeout", answerNotSent);
  document.body.addEventListener("htmx:sendError", answerNotSent);

  /* The retarget form of the Pull requests drawer (D-092): in flight the hint says so; a request that
     the server never answers returns the button after its limit, with what to do. */
  var RETARGETING = "Retargeting\u2026 waiting for the server. If nothing comes back within 20 seconds the button returns and you can try again.";
  document.body.addEventListener("htmx:beforeRequest", function (e) {
    var f = e.detail.elt;
    if (!f || f.id !== "prsRetarget") return;
    var h = f.querySelector("#prsRtHint");
    if (h) { h.classList.remove("warn"); h.textContent = RETARGETING; }
  });
  function retargetNotSent(e) {
    var f = e.detail && e.detail.elt;
    if (!f || f.id !== "prsRetarget") return;
    var h = f.querySelector("#prsRtHint");
    if (h) {
      h.textContent = "The server did not answer, so the retarget may not have started. Look for a new task on the board before you try again.";
      h.classList.add("warn");
    }
  }
  document.body.addEventListener("htmx:timeout", retargetNotSent);
  document.body.addEventListener("htmx:sendError", retargetNotSent);

  /* ---------- the busy guard: one request per press ----------
     Every request an operator starts -- a form submit, a button press --
     marks its button busy until the answer lands: disabled, aria-busy and
     .is-busy (app.css draws a spinner in place of the label). While it is
     busy a second press, an Enter in a field, or a script trigger is
     cancelled, so nothing is ever sent twice. What nobody pressed is left
     alone: a live refresh (X-GAOS-Refresh), and a GET from a link, a pager or
     a filter form that changes as you type (the board's hx-sync replaces those).
     A form that saved (a 2xx to anything but GET) then marks its submit button
     .is-done for a moment, so a save whose redrawn pane looks identical still
     says it worked where the operator is looking -- not only in the toast. */
  var BUSY_DONE_MS = 1600;
  // Keyed by the request, not the element: a swap that removes the form
  // makes htmx report the end of the request on <body>.
  var busyOf = new WeakMap(); // xhr -> {elt, btn, disabledByUs, verb}
  function busySubmitter(elt, ev) {
    if (elt.tagName === "BUTTON") return elt;
    if (elt.tagName !== "FORM") return null;
    if (ev && ev.submitter && elt.contains(ev.submitter)) return ev.submitter;
    return elt.querySelector("button[type=submit], button:not([type])");
  }
  document.body.addEventListener("htmx:beforeRequest", function (e) {
    var elt = e.detail && e.detail.elt, cfg = (e.detail && e.detail.requestConfig) || {};
    if (!elt || !elt.tagName) return;
    var hdr = cfg.headers || {}, verb = (cfg.verb || "get").toLowerCase(), ev = cfg.triggeringEvent;
    if (hdr["X-GAOS-Refresh"]) return;
    if (elt.hasAttribute("data-busy")) { e.preventDefault(); return; } // the second press
    var pressed = elt.tagName === "BUTTON" ? ev && ev.type === "click" : ev && ev.type === "submit";
    if (verb === "get" && !pressed) return;
    if (verb !== "get" && elt.tagName !== "BUTTON" && elt.tagName !== "FORM") return;
    var btn = busySubmitter(elt, ev);
    elt.setAttribute("data-busy", "");
    var st = { elt: elt, btn: btn, disabledByUs: false, verb: verb };
    if (btn) {
      if (!btn.disabled) { btn.disabled = true; st.disabledByUs = true; }
      btn.setAttribute("aria-busy", "true");
      btn.classList.remove("is-done");
      btn.classList.add("is-busy");
    }
    if (e.detail.xhr) busyOf.set(e.detail.xhr, st);
  });
  function busyEnd(e) {
    var xhr = e.detail && e.detail.xhr, st = xhr && busyOf.get(xhr);
    if (!st) return;
    busyOf.delete(xhr);
    var elt = st.elt, btn = st.btn;
    elt.removeAttribute("data-busy");
    if (btn) {
      btn.classList.remove("is-busy");
      btn.removeAttribute("aria-busy");
      if (st.disabledByUs) btn.disabled = false;
    }
    if (e.type !== "htmx:afterRequest" || elt.tagName !== "FORM" || !elt.id) return;
    if (st.verb === "get" || xhr.status < 200 || xhr.status > 299) return;
    // After the swap: the form on screen may be a new element with the same id.
    var id = elt.id;
    setTimeout(function () {
      var f = document.getElementById(id);
      var b = f && f.tagName === "FORM" ? busySubmitter(f, null) : null;
      if (!b) return;
      b.classList.add("is-done");
      setTimeout(function () { b.classList.remove("is-done"); }, BUSY_DONE_MS);
    }, 40);
  }
  ["htmx:afterRequest", "htmx:sendError", "htmx:timeout", "htmx:xhr:abort"].forEach(function (n) {
    document.body.addEventListener(n, busyEnd);
  });

  /* ---------- the clean-up dialog (D-173) ----------
     The count on the button is the confirmation, so the button is on only while the line above it is
     the server's count for the values on screen: every change turns it off, and the next line decides.
     This block stays below the busy guard: busyEnd re-enables the button, and the line has the last word. */
  var ncStale = false; // a value changed and its count has not arrived
  function ncSync() {
    var go = document.getElementById("ncGo"), line = document.getElementById("ncLine");
    if (!go || !line) return;
    go.textContent = line.dataset.label;
    line.parentNode.setAttribute("aria-busy", ncStale ? "true" : "false");
    if (!go.form.hasAttribute("data-busy")) go.disabled = ncStale || !(Number(line.dataset.n) > 0);
  }
  function ncCounted() { ncStale = false; ncSync(); }
  function ncFailed(text) {
    var line = document.getElementById("ncLine");
    if (!line) return;
    line.firstChild.nodeValue = text; // the sentence; the hidden field "expect" follows it
    line.className = "is-bad";
    line.dataset.n = "0";
    line.dataset.label = "Delete notifications";
    ncCounted();
  }
  // Only the chosen row's controls are Tab stops: Tab on the way to the buttons must not change the choice.
  function ncChoose(row) {
    row.querySelector('input[name="mode"]').checked = true;
    row.parentNode.querySelectorAll(".nc-ctl input, .nc-ctl select").forEach(function (c) {
      if (row.contains(c)) c.removeAttribute("tabindex"); else c.setAttribute("tabindex", "-1");
    });
  }
  function ncRow(e) { return e.target.closest ? e.target.closest("#noticesClearForm .nc-row") : null; }
  document.addEventListener("input", function (e) {
    var row = ncRow(e);
    if (!row) return;
    ncChoose(row);
    ncStale = true;
    // An answer for the old values may be on its way, and would turn the button on again.
    if (window.htmx) htmx.trigger("#ncCount", "htmx:abort");
    ncSync();
  }, true);
  document.addEventListener("focusin", function (e) {
    var row = ncRow(e), r = row && row.querySelector('input[name="mode"]');
    if (!r || r.checked || e.target === r) return;
    r.checked = true;
    r.dispatchEvent(new Event("input", { bubbles: true })); // the row is new, so is the count
  });
  document.body.addEventListener("htmx:afterRequest", function (e) {
    var el = e.detail && e.detail.elt, st = e.detail && e.detail.xhr ? e.detail.xhr.status : 0;
    if (!el || (el.id !== "ncCount" && el.id !== "noticesClearForm")) return;
    if (st === 401) { // the sign-in sheet came with the answer and would lie behind the dialog
      trigger = null;
      closeModal("clearNoticesModal", true);
      var u = document.getElementById("loginUser");
      if (u) u.focus();
      return;
    }
    if (el.id === "ncCount") {
      if (st >= 400) ncFailed("The count could not be read. Change a value to try again.");
      return;
    }
    if (st >= 200 && st < 300) {
      document.getElementById("ncGo").disabled = true; // no second press while the dialog fades out
      closeModal("clearNoticesModal", submittedByKey);
    } else if (st >= 500) ncNotSent(e);
    else ncSync(); // a refusal: the dialog stays, the toast says why
    submittedByKey = false;
  });
  // No answer at all. An aborted count is neither of these two: a newer one follows it.
  function ncNotSent(e) {
    var id = e.detail && e.detail.elt && e.detail.elt.id;
    if (id === "ncCount") ncFailed("The count could not be read. Change a value to try again.");
    if (id === "noticesClearForm") ncFailed("No answer from the server, so this may not have been done. Change a value to count again.");
  }
  document.body.addEventListener("htmx:timeout", ncNotSent);
  document.body.addEventListener("htmx:sendError", ncNotSent);

  // Repository kind control (design repo-kind-guide). Leaving Backend only costs the repository
  // its backend reviewer and its coding policy, so that one change asks first. Capture phase on
  // the document: it runs before htmx's own listener on the form, and on cancel the event stops
  // there, so no request is made and the select goes back to the kind it had.
  document.addEventListener("change", function (e) {
    var sel = e.target;
    if (!sel || !sel.matches || !sel.matches("select[data-kind-guard]")) return;
    var f = sel.form, ent = f && f.elements.entry ? f.elements.entry.value : "";
    if (window.confirm("Change the kind of " + ent + "? It will lose the backend reviewer and the backend coding policy.")) return;
    sel.value = sel.getAttribute("data-kind-guard");
    e.stopImmediatePropagation();
  }, true);
  // The select is its own indicator (hx-disabled-elt); the form says "busy" to assistive tech.
  document.body.addEventListener("htmx:beforeRequest", function (e) {
    var f = e.detail && e.detail.elt;
    if (f && f.classList && f.classList.contains("kind-control")) f.setAttribute("aria-busy", "true");
  });
  ["htmx:afterRequest", "htmx:sendError", "htmx:timeout", "htmx:xhr:abort"].forEach(function (n) {
    document.body.addEventListener(n, function (e) {
      var f = e.detail && e.detail.elt;
      if (!f || !f.classList || !f.classList.contains("kind-control")) return;
      f.removeAttribute("aria-busy");
      // A choice that was not saved must not stay on the screen (D-165).
      var st = e.detail.xhr ? e.detail.xhr.status : 0;
      if (st < 200 || st >= 300) f.reset();
    });
  });

  document.body.addEventListener("htmx:afterRequest", function (e) {
    if (!e.detail.elt || e.detail.elt.id !== "answerForm") return;
    // Not detail.successful: page.html swaps 4xx bodies (the refusal toast),
    // which htmx then counts as a success. The status is the truth.
    var st = e.detail.xhr ? e.detail.xhr.status : 0;
    if (st >= 200 && st < 300) closeModal("answerModal", submittedByKey);
    submittedByKey = false;
  });

  /* ---------- post-swap housekeeping ----------
     The one thing the server cannot know: how long ago the toast appeared. */
  var toastTimer = null;

  function afterSwap(target) {
    if (!target || !target.id) return;

    if (target.id === "answerModal" || target.id === "timingModal" || target.id === "conversationModal" || target.id === "sendBackModal" || target.id === "clearNoticesModal") showAnswer(target);
    if (target.id === "ncLine") ncCounted();

    // The Result section loads after the sheet: show it once it has something to act on.
    if (openAt === "result" && target.id.indexOf("tmResult-") === 0 && target.querySelector(".tm-result-act, .tm-result-more")) {
      openAt = "";
      var head = target.querySelector(".tm-h");
      if (head) head.focus({ preventScroll: true });
      target.scrollIntoView({ block: "nearest" });
    }

    if (target.id === "toast") {
      clearTimeout(toastTimer);
      if (target.classList.contains("show")) {
        toastTimer = setTimeout(function () {
          var t = document.getElementById("toast");
          if (t) t.classList.remove("show");
        }, 2600);
      }
    }

    /* Sheet visibility is the SERVER's answer, carried in the hidden attribute
       of the swapped element. The client only closes them (data-close-sheet);
       it never decides to open one, so there is one source of truth for
       whether you are signed in and looking at the back office. */
  }

  // The sisflow board (T-165): mounted over the server-rendered one whenever
  // a Board tab arrives, loaded only then. A browser without ES modules, or a
  // failed load, keeps the server board, which works on its own.
  // The import carries this script's own ?v=, because static files are cached
  // for a week and a module import has no cache-buster of its own: without it
  // a browser keeps a board.js it fetched before a fix.
  var ASSET_V = (function () {
    var m = /[?&]v=([^&]+)/.exec((document.currentScript && document.currentScript.src) || "");
    return m ? "?v=" + m[1] : "";
  })();
  function mountBoard(root) {
    var host = (root || document).querySelector && (root || document).querySelector("#board-host");
    if (!host) return;
    import(new URL("static/board.js" + ASSET_V, document.baseURI).href)
      .then(function (m) { m.mount(host); })
      .catch(function () { /* the server board stays */ });
  }
  /* ---------- the back-office bar ----------
     On a narrow screen the menu scrolls sideways. Two jobs the server cannot
     do: keep the current item in view after every swap, and say which side
     has more (data-more drives the edge fade in app.css). No smooth scroll —
     switching tabs happens tens of times a day and must feel instant. */
  function syncMenuFade(menu) {
    var max = menu.scrollWidth - menu.clientWidth;
    var start = menu.scrollLeft > 1, end = menu.scrollLeft < max - 1;
    var v = start && end ? "both" : start ? "start" : end ? "end" : "";
    // The wrapper carries it too: it shows the arrow on the side with more.
    var wrap = menu.parentNode && menu.parentNode.classList && menu.parentNode.classList.contains("bo-nav") ? menu.parentNode : null;
    [menu, wrap].forEach(function (el) {
      if (!el) return;
      if (v) el.setAttribute("data-more", v); else el.removeAttribute("data-more");
    });
  }
  function syncMenu() {
    var menu = document.querySelector("#boSheet .bo-menu");
    if (!menu) return;
    // A grouped current view's link is in a panel outside the menu, so its
    // group's trigger is what has to be in view.
    var cur = menu.querySelector('[aria-current="page"], .bo-grp.is-current');
    // "nearest" moves nothing when the item already shows; scroll-padding in
    // app.css keeps it clear of the faded edge when it does move.
    if (cur && menu.scrollWidth > menu.clientWidth) cur.scrollIntoView({ inline: "nearest", block: "nearest", behavior: "instant" });
    syncMenuFade(menu);
    if (menu.parentNode.classList.contains("bo-nav")) bindBar(menu.parentNode, menu);
  }
  document.addEventListener("scroll", function (e) {
    if (e.target.classList && e.target.classList.contains("bo-menu")) syncMenuFade(e.target);
  }, true);
  window.addEventListener("resize", function () { closeMenuPanels(); syncMenu(); });

  /* The arrows, the wheel and the groups (docs/designs/top-bar-menu.md §4.4).
     Everything binds to the one .bo-nav on the page, never by class across
     the document: a re-rendered bar is a new element and is bound afresh.
     A group is <button popovertarget> + <div popover="auto">: the browser
     owns open, close, Esc, light dismiss, the Tab order and the expanded
     state. The script only positions the panel and keeps the bar honest. */
  function closeMenuPanels() {
    document.querySelectorAll("#boSheet .bo-pop").forEach(function (p) {
      if (p.matches(":popover-open")) p.hidePopover();
    });
  }
  function bindBar(nav, menu) {
    if (nav.dataset.bound === "1") return;
    nav.dataset.bound = "1";
    var reduce = window.matchMedia && matchMedia("(prefers-reduced-motion: reduce)");

    nav.querySelectorAll(".bo-step").forEach(function (step) {
      step.addEventListener("click", function () {
        var dir = Number(step.getAttribute("data-dir")) || 1;
        menu.scrollBy({ left: dir * Math.round(menu.clientWidth * 0.7), behavior: reduce && reduce.matches ? "instant" : "smooth" });
      });
    });

    // Only this strip opts out of passive scrolling; it never scrolls
    // vertically, so turning the wheel sideways here takes nothing away.
    nav.addEventListener("wheel", function (e) {
      if (e.ctrlKey || menu.scrollWidth <= menu.clientWidth + 1) return;
      if (Math.abs(e.deltaY) <= Math.abs(e.deltaX)) return;
      e.preventDefault();
      var k = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? menu.clientWidth : 1;
      menu.scrollLeft += e.deltaY * k;
    }, { passive: false });

    // A panel's position is taken from its trigger at open; once the menu
    // moves under it, it is stale.
    menu.addEventListener("scroll", closeMenuPanels);

    nav.querySelectorAll(".bo-pop").forEach(function (panel) {
      var trigger = null;
      nav.querySelectorAll(".bo-grp").forEach(function (b) {
        if (b.getAttribute("popovertarget") === panel.id) trigger = b;
      });
      // beforetoggle runs before the first frame, and nothing here measures
      // the panel itself, so it opens already in place.
      panel.addEventListener("beforetoggle", function (e) {
        if (!trigger) return;
        if (e.newState !== "open") { trigger.classList.remove("is-open"); return; }
        var r = trigger.getBoundingClientRect(), W = window.innerWidth, st = panel.style;
        st.inset = "auto"; st.margin = "0"; st.top = Math.round(r.bottom + 4) + "px";
        if (r.left + r.width / 2 <= W / 2) {
          var left = Math.max(8, Math.round(r.left));
          st.left = left + "px"; st.right = "auto";
          st.maxWidth = Math.min(320, W - left - 8) + "px"; st.transformOrigin = "top left";
        } else {
          var right = Math.max(8, Math.round(W - r.right));
          st.right = right + "px"; st.left = "auto";
          st.maxWidth = Math.min(320, W - right - 8) + "px"; st.transformOrigin = "top right";
        }
        trigger.classList.add("is-open");
      });
      // A live refresh held back while the panel was open runs once it closes.
      panel.addEventListener("toggle", function (e) {
        if (e.newState === "closed") document.dispatchEvent(new Event("gaos:menu-closed"));
      });
      // Tab past the last link closes the panel and focus moves on to what
      // follows the trigger. Shift+Tab before the first closes it and lands
      // on the trigger itself (the browser's own restore would put focus on
      // the trigger and then move it one further back).
      panel.addEventListener("keydown", function (e) {
        if (e.key !== "Tab") return;
        var links = panel.querySelectorAll("a");
        if (!links.length) return;
        if (e.shiftKey && document.activeElement === links[0]) {
          e.preventDefault(); panel.hidePopover(); if (trigger) trigger.focus();
        } else if (!e.shiftKey && document.activeElement === links[links.length - 1]) {
          panel.hidePopover();
        }
      });
      // A click on a child closes the panel at once, before the response.
      panel.addEventListener("htmx:beforeRequest", function () {
        if (panel.matches(":popover-open")) panel.hidePopover();
      });
    });
  }

  /* ---------- the label checklist (D-158) ----------
     A <button popovertarget> and a <div popover> inside the filter form: the browser owns open, close,
     Esc, the click outside and the focus that goes back to the button. Its ticks are held here until it
     closes, then the form is sent once, or not at all when nothing changed. toggle does not bubble, so
     everything listens in the capture phase and survives every swap. */
  function lfPop(t) { return t && t.id === "labelPop" ? t : null; }
  function lfOpen() { return document.querySelector("#labelPop:popover-open"); }
  document.addEventListener("change", function (e) {
    if (e.target.closest && e.target.closest("#labelPop")) e.stopPropagation();
  }, true);
  function lfChanged(pop) {
    return Array.prototype.some.call(pop.querySelectorAll("input"), function (i) { return i.checked !== i.defaultChecked; });
  }
  // A click outside that closes it with other ticks sends them, and does nothing else: a link or button
  // under the pointer would send a second request, and one of the two choices would be lost. On window, so
  // it runs before every other click listener. A click from the keyboard has detail 0 and is left alone.
  var lfSends = false;
  window.addEventListener("pointerdown", function (e) {
    var pop = lfOpen(), t = e.target;
    lfSends = !!(pop && t.closest && !t.closest("#labelPop, #labelBtn") && lfChanged(pop));
  }, true);
  window.addEventListener("click", function (e) {
    var hold = lfSends && e.detail !== 0;
    lfSends = false;
    if (!hold || !e.target.closest || !e.target.closest("a[href], button")) return;
    e.preventDefault();
    e.stopImmediatePropagation();
  }, true);
  // On a phone app.css makes it a sheet at the bottom of the screen.
  function lfPlace(pop) {
    var btn = document.getElementById("labelBtn"), st = pop.style;
    if (!btn) return;
    if (window.matchMedia("(max-width:640px)").matches) { st.cssText = ""; return; }
    var r = btn.getBoundingClientRect(), W = window.innerWidth, H = window.innerHeight, w = Math.min(340, W - 16);
    var below = H - r.bottom - 12, above = r.top - 12, up = below < 320 && above > below;
    st.inset = "auto"; st.margin = "0"; st.width = w + "px";
    st.left = Math.max(8, Math.min(r.left, W - w - 8)) + "px";
    st.top = up ? "auto" : r.bottom + 4 + "px";
    st.bottom = up ? H - r.top + 4 + "px" : "auto";
    st.maxHeight = Math.min(560, Math.max(200, up ? above : below)) + "px";
    st.transformOrigin = up ? "bottom left" : "top left";
  }
  function lfReplace(e) {
    var pop = lfOpen();
    if (pop && !(e.target.nodeType && pop.contains(e.target))) lfPlace(pop);
  }
  document.addEventListener("scroll", lfReplace, true);
  window.addEventListener("resize", lfReplace);
  document.addEventListener("beforetoggle", function (e) {
    var pop = lfPop(e.target);
    if (pop && e.newState === "open") lfPlace(pop);
  }, true);
  document.addEventListener("toggle", function (e) {
    var pop = lfPop(e.target);
    if (!pop) return;
    if (e.newState === "open") {
      var first = pop.querySelector("input:checked") || pop.querySelector("input");
      if (first) first.focus();
      return;
    }
    var form = pop.closest("form");
    if (lfChanged(pop) && form && window.htmx) htmx.trigger(form, "change");
    document.dispatchEvent(new Event("gaos:menu-closed")); // a refresh that waited runs now
  }, true);
  // Tab past either end closes it, as the bar's menus do; closing puts the focus on the button.
  document.addEventListener("keydown", function (e) {
    var pop = e.key === "Tab" && lfOpen();
    if (!pop) return;
    var f = pop.querySelectorAll("input, button"), on = document.activeElement;
    if (e.shiftKey && on === f[0]) { e.preventDefault(); pop.hidePopover(); }
    else if (!e.shiftKey && on === f[f.length - 1]) pop.hidePopover();
  }, true);
  // An answer that was on its way when it opened must not take the open checklist away. The next one,
  // after it closes, brings what this one would have.
  document.body.addEventListener("htmx:oobBeforeSwap", function (e) {
    var t = e.detail && e.detail.target, pop = lfOpen();
    if (pop && t && t.id !== "boSheet" && t.contains(pop)) e.detail.shouldSwap = false;
  });
  // The x goes away with its label, and the button beside it takes the focus.
  var lfRemoved = false;
  document.body.addEventListener("htmx:beforeRequest", function (e) {
    var el = e.detail && e.detail.elt;
    lfRemoved = !!(el && el.classList && el.classList.contains("lf-x"));
  });
  document.body.addEventListener("htmx:afterSettle", function () {
    if (!lfRemoved) return;
    lfRemoved = false;
    var b = document.getElementById("labelBtn");
    if (b) b.focus({ preventScroll: true });
  });

  /* ---------- links that are also htmx requests (D-094) ----------
     Navigation is <a href="page" hx-get="fragment">: a plain click swaps the
     fragment in, and the href is there for a new tab, a new window and "copy
     link". htmx cancels the default action of every click on such a link, with
     or without a modifier, and it does so before it looks at any trigger
     filter. So a modified click is stopped here, in the capture phase, before
     it reaches htmx's listener on the link: the browser then does what it
     does for any link. */
  document.addEventListener("click", function (e) {
    if (!(e.ctrlKey || e.metaKey || e.shiftKey || e.altKey || e.button !== 0)) return;
    if (e.target.closest && e.target.closest("a[href][hx-get]")) e.stopPropagation();
  }, true);
  // A middle click is "auxclick" in every current browser; htmx does not
  // listen for it, and it is stopped all the same in case a build does.
  document.addEventListener("auxclick", function (e) {
    if (e.target.closest && e.target.closest("a[href][hx-get]")) e.stopPropagation();
  }, true);

  /* A pager click re-renders the whole back-office sheet, and the new
     .sheet-body starts at the top: the operator who scrolled down to the pager
     would have to scroll down again for every page. Remember where the
     scroller was and put it back once the swap settles. (live.js keepPlace does
     the same for the background refresh.) */
  var pagerKeep = null;
  document.body.addEventListener("htmx:beforeRequest", function (e) {
    var el = e.detail && e.detail.elt;
    var b = el && el.closest && el.closest(".pager, #afFilters, #afStates, #prsFilters, .af-sections, .af-dups, #labelFilter, #anFilters, .an-keep") ? document.querySelector("#boSheet .sheet-body") : null;
    pagerKeep = b ? [b.scrollLeft, b.scrollTop] : null;
  });
  document.body.addEventListener("htmx:afterSettle", function () {
    if (!pagerKeep) return;
    var b = document.querySelector("#boSheet .sheet-body"), k = pagerKeep;
    pagerKeep = null;
    if (b) { b.scrollLeft = k[0]; b.scrollTop = k[1]; }
  });
  ["htmx:responseError", "htmx:sendError", "htmx:timeout"].forEach(function (n) {
    document.body.addEventListener(n, function () { pagerKeep = null; });
  });

  document.body.addEventListener("htmx:afterSwap", function (e) { afterSwap(e.target); mountBoard(e.target); syncMenu(); });
  document.body.addEventListener("htmx:oobAfterSwap", function (e) {
    afterSwap(e.target); mountBoard(e.target);
    if (e.target.id === "boSheet") syncMenu();
    if (e.target.id === "prsDrawerSlot" || e.target.id === "prsLive") prsDrawerState();
  });

  /* ---------- the Auto-fix and Pull requests drawers (both are .af-drawer) ----------
     The server renders the drawer; the client only moves focus, because a swap
     destroys the element that had it. Opening puts focus on the drawer, closing
     (the x, or Esc) puts it back on the row that opened it. */
  var afLastRow = null;

  /* The Pull requests drawer opens and closes on its own route (D-124): only #prsDrawerSlot is
     swapped, so the client keeps the list in step -- the grid's has-drawer, and the open row's
     highlight, which the 30 s poll (rendered without "open") would otherwise drop. After a
     Re-sync from a row, the refreshed list gets focus back on that row's link. */
  var prsResyncKey = null;
  document.addEventListener("submit", function (e) {
    var f = e.target.closest && e.target.closest("form.prs-resync");
    var k = f && f.querySelector("input[name=key]");
    if (k) prsResyncKey = "pr:" + k.value;
  }, true);
  function prsDrawerState() {
    var view = document.getElementById("prsView");
    if (!view) return;
    var d = document.getElementById("prsDrawer");
    view.classList.toggle("has-drawer", !!d);
    var key = d ? d.getAttribute("data-key") : "";
    view.querySelectorAll("[data-af-row]").forEach(function (a) {
      var k = a.getAttribute("data-af-row"), on = !!key && k === key;
      var tr = a.closest("tr");
      if (tr) tr.classList.toggle("is-open", on);
      if (on) a.setAttribute("aria-current", "true"); else a.removeAttribute("aria-current");
      if (prsResyncKey && k === prsResyncKey && !view.contains(document.activeElement)) { a.focus(); prsResyncKey = null; }
    });
  }
  document.addEventListener("click", function (e) {
    var a = e.target.closest && e.target.closest("[data-af-row]");
    if (a) afLastRow = a.getAttribute("data-af-row");
  });
  document.addEventListener("keydown", function (e) {
    if (e.key !== "Escape" || e.defaultPrevented || openModal()) return;
    if (document.querySelector("#labelPop:popover-open")) return; // this Esc closes the checklist
    if (/^(INPUT|TEXTAREA|SELECT)$/.test((e.target.tagName || "").toUpperCase())) return;
    var close = document.querySelector(".af-drawer [data-af-close]");
    if (close) { e.preventDefault(); close.click(); }
  });
  document.body.addEventListener("htmx:afterSettle", function () {
    var d = document.querySelector(".af-drawer");
    if (d) {
      if (d.hasAttribute("data-fresh")) { d.removeAttribute("data-fresh"); d.focus(); }
      return;
    }
    if (!afLastRow) return;
    var row = document.querySelector('[data-af-row="' + (window.CSS && CSS.escape ? CSS.escape(afLastRow) : afLastRow) + '"]');
    afLastRow = null;
    if (row) row.focus();
  });

  /* Boot: reflect the theme label. */
  applyTheme(document.documentElement.getAttribute("data-theme") || "dark");
  mountBoard(document);
  syncMenu();
  // The board (M14.6). Native drag and drop, by delegation so it survives
  // every swap. It renders nothing (I-6): a drop sends the same move request
  // a card's buttons do, and the server's answer -- the re-rendered board, or
  // a toast saying why the state machine refused -- is what the page shows.
  document.addEventListener("dragstart", function (e) {
    var card = e.target.closest && e.target.closest(".board-card");
    if (!card) return;
    e.dataTransfer.setData("text/plain", card.dataset.product + "|" + card.dataset.card);
    e.dataTransfer.effectAllowed = "move";
  });
  document.addEventListener("dragover", function (e) {
    if (e.target.closest && e.target.closest(".board-col")) e.preventDefault();
  });
  document.addEventListener("drop", function (e) {
    var col = e.target.closest && e.target.closest(".board-col");
    if (!col || !window.htmx) return;
    e.preventDefault();
    var parts = (e.dataTransfer.getData("text/plain") || "").split("|");
    if (parts.length !== 2) return;
    htmx.ajax("PUT", "products/" + parts[0] + "/board/cards/" + parts[1] + "/move",
      { target: "#sink", swap: "innerHTML", values: { column: col.dataset.col } });
  });

  // AI Profiles modal & <template>-based chain builder (/app/integrations).
  // Clones Go-rendered <template id="aip-step-tpl"> and uses .value/.textContent only (never innerHTML).
  function aipSyncAuthFields() {
    var authSel = document.getElementById("aipAuth");
    var basicBox = document.getElementById("aipBasicFields");
    var bearerBox = document.getElementById("aipBearerFields");
    if (!authSel || !basicBox || !bearerBox) return;
    basicBox.hidden = authSel.value !== "basic";
    bearerBox.hidden = authSel.value !== "bearer";
  }
  function aipRenumber() {
    var box = document.getElementById("aipSteps");
    if (!box) return;
    var rows = box.querySelectorAll(".aip-step-row");
    rows.forEach(function (row, idx) {
      var lbl = row.querySelector(".aip-step-lbl");
      if (lbl) lbl.textContent = "Step " + (idx + 1) + (idx === 0 ? " (Primary)" : " (Fallback)");
      var up = row.querySelector('[data-step-move="-1"]');
      var dn = row.querySelector('[data-step-move="1"]');
      var del = row.querySelector("[data-step-del]");
      if (up) up.disabled = idx === 0;
      if (dn) dn.disabled = idx === rows.length - 1;
      if (del) del.disabled = rows.length <= 1;
    });
  }
  function aipAppendStep(st) {
    var tpl = document.getElementById("aip-step-tpl");
    var box = document.getElementById("aipSteps");
    if (!tpl || !box || !tpl.content) return;
    var node = tpl.content.cloneNode(true);
    var row = node.querySelector(".aip-step-row");
    if (st) {
      row.querySelector(".aip-in-prov").value = st.provider || "";
      row.querySelector(".aip-in-heavy").value = st.heavy_model || "";
      row.querySelector(".aip-in-std").value = st.standard_model || "";
    }
    box.appendChild(node);
    aipRenumber();
  }
  function aipSerializeChain() {
    var box = document.getElementById("aipSteps");
    var out = [];
    if (box) {
      box.querySelectorAll(".aip-step-row").forEach(function (row) {
        out.push({
          provider: (row.querySelector(".aip-in-prov").value || "").trim(),
          heavy_model: (row.querySelector(".aip-in-heavy").value || "").trim(),
          standard_model: (row.querySelector(".aip-in-std").value || "").trim(),
          fallback_on: ["quota", "unavailable"]
        });
      });
    }
    var hid = document.getElementById("aipChainJson");
    if (hid) hid.value = JSON.stringify(out);
  }
  document.addEventListener("click", function (e) {
    var btn = e.target.closest && e.target.closest("[data-aip-open]");
    if (btn) {
      var modal = document.getElementById("aiProfileModal");
      var steps = document.getElementById("aipSteps");
      if (!modal || !steps) return;
      var isEdit = btn.dataset.aipOpen === "edit";
      document.getElementById("aipModalTitle").textContent = isEdit ? ("Edit AI Profile — " + (btn.dataset.name || "")) : "Add AI Profile";
      document.getElementById("aipMode").value = isEdit ? "edit" : "new";
      document.getElementById("aipId").value = isEdit ? (btn.dataset.id || "") : "";
      document.getElementById("aipRev").value = isEdit ? (btn.dataset.rev || "") : "";
      document.getElementById("aipName").value = isEdit ? (btn.dataset.name || "") : "";
      document.getElementById("aipDesc").value = isEdit ? (btn.dataset.desc || "") : "";
      document.getElementById("aipUrl").value = isEdit ? (btn.dataset.url || "") : "";
      document.getElementById("aipAuth").value = isEdit ? (btn.dataset.auth || "basic") : "basic";
      document.getElementById("aipTier").value = isEdit ? (btn.dataset.tier || "heavy") : "heavy";
      document.getElementById("aipLogin").value = "";
      document.getElementById("aipSecret").value = "";
      document.getElementById("aipBearer").value = "";
      document.getElementById("aipAdminKey").value = "";
      aipSyncAuthFields();
      while (steps.firstChild) steps.removeChild(steps.firstChild);
      var parsed = [];
      if (isEdit && btn.dataset.chain) {
        try { parsed = JSON.parse(btn.dataset.chain); } catch (_) { parsed = []; }
      }
      if (!parsed.length) parsed = [{ provider: "", heavy_model: "", standard_model: "" }];
      parsed.forEach(aipAppendStep);
      modal.hidden = false;
      requestAnimationFrame(function () { modal.setAttribute("data-state", "open"); });
      document.getElementById("aipName").focus();
      return;
    }
    var addBtn = e.target.closest && e.target.closest("#aipAddStep");
    if (addBtn) {
      var box = document.getElementById("aipSteps");
      if (box && box.querySelectorAll(".aip-step-row").length < 8) aipAppendStep(null);
      return;
    }
    var mv = e.target.closest && e.target.closest("[data-step-move]");
    if (mv) {
      var row = mv.closest(".aip-step-row");
      var dir = parseInt(mv.dataset.stepMove, 10);
      if (row && dir === -1 && row.previousElementSibling) row.parentNode.insertBefore(row, row.previousElementSibling);
      if (row && dir === 1 && row.nextElementSibling) row.parentNode.insertBefore(row.nextElementSibling, row);
      aipRenumber();
      return;
    }
    var del = e.target.closest && e.target.closest("[data-step-del]");
    if (del) {
      var r = del.closest(".aip-step-row");
      if (r && r.parentNode.querySelectorAll(".aip-step-row").length > 1) {
        r.parentNode.removeChild(r);
        aipRenumber();
      }
    }
  });
  /* ---------- copy ----------
     data-copy names a read-only text area. Without the clipboard (an http page, a refusal) the text is
     left selected, so the person can copy it with the keyboard. */
  document.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest("[data-copy]");
    var src = b && document.getElementById(b.dataset.copy);
    if (!src) return;
    var label = b.dataset.label || b.textContent;
    b.dataset.label = label;
    function say(text) {
      b.textContent = text;
      clearTimeout(b._copyT);
      b._copyT = setTimeout(function () { b.textContent = label; }, 2500);
    }
    function pick() { src.focus(); src.select(); say("Selected: press Ctrl+C"); }
    if (!navigator.clipboard || !navigator.clipboard.writeText) { pick(); return; }
    navigator.clipboard.writeText(src.value).then(function () { say("Copied"); }, pick);
  });
  document.addEventListener("change", function (e) {
    if (e.target && e.target.id === "aipAuth") aipSyncAuthFields();
  });
  document.addEventListener("submit", function (e) {
    if (e.target && e.target.id === "aipForm") {
      aipSerializeChain();
      closeModal("aiProfileModal", false);
    }
  });
})();
