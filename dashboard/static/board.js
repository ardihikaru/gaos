// The sisflow board on a product's Board tab (T-165, I-10, D-063).
//
// Progressive: the server-rendered board in the same pane is what a page
// without JavaScript, or without ES modules, shows, and it stays in the page
// until this has mounted. The client renders nothing the server did not say:
// it loads GET products/{id}/board and sends every drag as PUT
// products/{id}/board/cards/{taskId}/move through sisflow's own REST provider. A move is a request
// (BR-43) -- a refusal answers 409, the provider reports it, and the board
// rolls the card back. Retrying a refusal would only be refused again, so the
// provider does not retry. After every save the board is reloaded, because an
// accepted move can still land somewhere else than where it was dropped (a
// dispatch puts the card in Working, and the runner moves it on).
import { createBoard, createRestProvider } from "./vendor/sisflow/board/index.js";

const mounted = new WeakMap();
const AWAITING = "AWAITING_INPUT";

// "Needs you" (M15): a waiting card carries a badge that opens the answer
// sheet. The badge is a button, so sisflow's drag ignores it; app.js handles
// the click by delegation, exactly as it does for the server board's badge.
function needsBadge(product, card) {
  const b = document.createElement("button");
  b.type = "button";
  b.className = "needs-badge";
  b.id = "nb-" + card.id;
  b.textContent = "Needs you";
  b.setAttribute("aria-label", "Needs you — answer the agent on " + card.id);
  b.dataset.answerOpen = "ui/answer/" + encodeURIComponent(product) + "/" + encodeURIComponent(card.id) + "?from=board";
  // Enter on a focused card opens sisflow's editor and Delete asks to delete
  // it; on the badge those keys belong to the badge.
  b.addEventListener("keydown", (ev) => {
    if (["Enter", " ", "F2", "Delete", "Backspace"].includes(ev.key)) ev.stopPropagation();
  });
  return b;
}

// The vendor the card's next turn goes to (M16), in the card's meta row: a
// quiet mono tag, lighter than anything else on the card.
const VENDORS = { claude: ["CL", "Claude CLI"], antigravity: ["AG", "Antigravity"] };
function vendorBadge(card) {
  const v = VENDORS[card.vendor];
  if (!v) return null;
  const b = document.createElement("span");
  b.className = "vnd-badge";
  b.textContent = v[0];
  b.title = v[1];
  return b;
}

// The epic card's QA roll-up (display only; the server fills card.qa at read
// time). Built with textContent: nothing from the payload is parsed as HTML.
function qaBadge(card) {
  const q = card.qa;
  if (!q) return null;
  const pct = Math.max(0, Math.min(100, Number(q.pct) || 0));
  const b = document.createElement("span");
  b.className = "qa-badge";
  b.title = q.epic + ": " + q.automated + " of " + q.cases + " cases automated" + (q.fail > 0 ? ", " + q.fail + " failing" : "");
  const t = document.createElement("span");
  t.className = "qa-badge-t mono";
  t.textContent = q.automated + "/" + q.cases + " automated";
  if (q.fail > 0) {
    const f = document.createElement("em");
    f.className = "qa-badge-f";
    f.textContent = q.fail + " failing";
    t.append(" ", f);
  }
  const bar = document.createElement("span");
  bar.className = "cov-bar qa-badge-bar";
  const i = document.createElement("i");
  i.style.width = pct + "%";
  bar.append(i);
  b.append(t, bar);
  return b;
}

// The card's lead time (D-081). The server formats the text and the title;
// an open card's chip holds a <time data-elapsed-since> that live.js re-ticks,
// so it keeps counting while nothing moves. textContent only.
function timingChip(product, card) {
  const t = card.timing;
  if (!t) return null;
  const b = document.createElement("button");
  b.type = "button";
  b.className = "tm-chip mono";
  b.id = "tm-" + card.id;
  b.title = t.title || "";
  b.setAttribute("aria-label", "Timing of " + card.id + ": " + (t.title || ""));
  b.dataset.timingOpen = "ui/timing/" + encodeURIComponent(product) + "/" + encodeURIComponent(card.id);
  if (t.known && t.complete && !t.finished && t.createdAt > 0) {
    const tm = document.createElement("time");
    tm.dataset.elapsedSince = new Date(t.createdAt * 1000).toISOString();
    tm.textContent = t.leadText;
    b.append(tm);
  } else {
    b.textContent = t.leadText || "—";
  }
  b.addEventListener("keydown", (ev) => {
    if (["Enter", " ", "F2", "Delete", "Backspace"].includes(ev.key)) ev.stopPropagation();
  });
  return b;
}

// The card's timeline (D-153): the i in its corner, always there, opening the same sheet as the
// lead-time chip. app.js opens any data-timing-open.
function timelineButton(product, card) {
  const b = document.createElement("button");
  b.type = "button";
  b.className = "info-btn card-info";
  b.id = "ti-" + card.id;
  b.textContent = "i";
  b.title = "Timeline";
  b.setAttribute("aria-label", "Timeline of " + (card.label || card.id));
  b.setAttribute("aria-haspopup", "dialog");
  b.dataset.timingOpen = "ui/timing/" + encodeURIComponent(product) + "/" + encodeURIComponent(card.id);
  b.addEventListener("keydown", (ev) => {
    if (["Enter", " ", "F2", "Delete", "Backspace"].includes(ev.key)) ev.stopPropagation();
  });
  return b;
}

// Merge… on a card in Merge OK (D-156): it opens the same sheet, at the Result section, where the click
// that merges is.
function mergeButton(product, card) {
  const b = document.createElement("button");
  b.type = "button";
  b.className = "btn card-merge";
  b.id = "mg-" + card.id;
  b.textContent = "Merge…";
  b.setAttribute("aria-label", "Merge the pull request of " + (card.label || card.id));
  b.setAttribute("aria-haspopup", "dialog");
  b.dataset.timingOpen = "ui/timing/" + encodeURIComponent(product) + "/" + encodeURIComponent(card.id);
  b.dataset.timingAt = "result";
  b.addEventListener("keydown", (ev) => {
    if (["Enter", " ", "F2", "Delete", "Backspace"].includes(ev.key)) ev.stopPropagation();
  });
  return b;
}

// Review now on a card whose open pull request lacks ai-initial-review (D-171). The server sends reviewRef
// only to a viewer who may press it. htmx makes the request, so the busy guard and the toast are app.js's.
function reviewButton(product, card) {
  if (!card.reviewRef) return null;
  const b = document.createElement("button");
  b.type = "button";
  b.className = "btn card-review";
  b.id = "rn-" + card.id;
  b.textContent = "Review now";
  b.title = "Adds the label ai-initial-review and starts one paid AI review of " + card.reviewRef;
  b.setAttribute("aria-label", "Review " + card.reviewRef + " now");
  b.setAttribute("hx-post", "products/" + encodeURIComponent(product) + "/prs/review");
  b.setAttribute("hx-vals", JSON.stringify({ ref: card.reviewRef, view: "board" }));
  b.setAttribute("hx-target", "#sink");
  b.setAttribute("hx-swap", "innerHTML");
  b.addEventListener("keydown", (ev) => {
    if (["Enter", " ", "F2", "Delete", "Backspace"].includes(ev.key)) ev.stopPropagation();
  });
  // The label makes no event, and the live stream may be down: read the cards again after any answer.
  b.addEventListener("htmx:afterRequest", () => {
    const form = document.getElementById("boardFilters");
    if (form && window.htmx) window.htmx.trigger(form, "refresh");
  });
  if (window.htmx) window.htmx.process(b);
  return b;
}

// The card's conversation (D-082): how many attempts it has; opens the
// conversation sheet. Shown only while the conversation is active -- an
// archived one is read from the Archive page. textContent only.
function conversationChip(product, card) {
  const c = card.conversation;
  if (!c || c.archived || c.pruned || !c.attempts) return null;
  const b = document.createElement("button");
  b.type = "button";
  b.className = "cv-chip mono";
  b.id = "cv-" + card.id;
  b.textContent = c.attempts + (c.attempts === 1 ? " attempt" : " attempts");
  b.setAttribute("aria-label", "Conversation of " + card.id + ": " + b.textContent);
  b.dataset.sheetOpen = "ui/conversation/" + encodeURIComponent(product) + "/" + encodeURIComponent(card.id);
  b.addEventListener("keydown", (ev) => {
    if (["Enter", " ", "F2", "Delete", "Backspace"].includes(ev.key)) ev.stopPropagation();
  });
  return b;
}

// The design gate's decoration (D-084): why a blocked card is held, and on a
// design-blocked review the button that sends its design back -- or the line
// that says the cap is reached. textContent only.
function gateFace(product, card) {
  const out = [];
  if (card.reason) {
    const r = document.createElement("div");
    r.className = "mono card-reason";
    r.textContent = "blocked: " + card.reason;
    out.push(r);
  }
  const sb = card.sendBack;
  if (sb && sb.open) {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "btn card-sendback";
    b.id = "sb-" + card.id;
    b.textContent = "Revise design";
    b.setAttribute("aria-label", "Send the design " + sb.design + " back to its author");
    b.dataset.sheetOpen = "ui/send-back/" + encodeURIComponent(product) + "/" + encodeURIComponent(card.id);
    b.addEventListener("keydown", (ev) => {
      if (["Enter", " ", "F2", "Delete", "Backspace"].includes(ev.key)) ev.stopPropagation();
    });
    out.push(b);
  } else if (sb) {
    const l = document.createElement("div");
    l.className = "mono card-reason";
    l.textContent = "revision limit reached (" + sb.sent + " of " + sb.cap + ")";
    out.push(l);
  }
  return out;
}

// severityChip is the reviewer's severity (D-102): the level as text, the
// colour only repeating it. "none" has no chip.
function severityChip(card) {
  if (!card.severity || card.severity === "none") return null;
  const el = document.createElement("span");
  el.className = "card-label mono sev-" + card.severity;
  el.title = "Review severity: " + card.severity;
  el.textContent = card.severity;
  return el;
}

// labelChips are the GitHub labels of the card's pull request (D-158), in the colours the server sends:
// three, then "+n" with the names of the rest.
const LABELS_SHOWN = 3;
function labelChips(card) {
  const all = card.prLabels || [];
  if (!all.length) return null;
  const row = document.createElement("div");
  row.className = "lb-row";
  for (const l of all.slice(0, LABELS_SHOWN)) {
    const el = document.createElement("span");
    el.className = "lb";
    el.style.background = "#" + l.color;
    el.style.color = "#" + l.ink;
    el.textContent = l.name;
    row.append(el);
  }
  const rest = all.slice(LABELS_SHOWN).map((l) => l.name).join(", ");
  if (rest) {
    const more = document.createElement("span");
    more.className = "lb-more mono";
    more.title = rest;
    const n = document.createElement("span");
    n.setAttribute("aria-hidden", "true");
    n.textContent = "+" + (all.length - LABELS_SHOWN);
    const sr = document.createElement("span");
    sr.className = "sr-only";
    sr.textContent = "and " + rest;
    more.append(n, sr);
    row.append(more);
  }
  return row;
}

// ---- the card's repository (D-139) ---------------------------------------
// card.repo is derived by the server: name is the repository the change lands
// in, about the one the card is about when that differs. The chip is quiet when
// the repository is linked (a healthy card adds no noise); only "No repo" and
// "unlinked" are drawn differently. Every node is made with textContent: the
// names come from outside.
const KINDS = { be: "back end", fe: "front end", fullstack: "full stack", automation: "automation" };
const POP_LIST = 5;
let repoPop = null; // { el, anchor, id, observer, focused }

function shortName(name) {
  const i = name.lastIndexOf("/");
  return i >= 0 && i < name.length - 1 ? name.slice(i + 1) : name;
}

function repoChip(card) {
  const r = card.repo;
  if (!r || !r.state) return null;
  const b = document.createElement("button");
  b.type = "button";
  b.className = "repo-chip mono";
  b.dataset.repoCard = card.id;
  b.setAttribute("aria-haspopup", "true");
  b.setAttribute("aria-expanded", repoPop && repoPop.id === card.id ? "true" : "false");
  const label = document.createElement("span");
  label.className = "repo-chip-t";
  label.dir = "auto";
  if (r.state === "none" || !r.name) {
    b.classList.add("is-none");
    label.textContent = "No repo";
    b.title = "No repository: this card's key does not say where the work lands" + (r.about ? "; it is about " + r.about : "");
    b.setAttribute("aria-label", "Repository of " + card.id + ": none");
    b.append(label);
  } else {
    const kind = KINDS[r.kind];
    if (kind) {
      const dot = document.createElement("i");
      dot.className = "repo-dot is-" + r.kind;
      dot.setAttribute("aria-hidden", "true");
      b.append(dot);
    }
    label.textContent = shortName(r.name);
    b.append(label);
    const gone = r.state === "unlinked";
    if (gone) {
      b.classList.add("is-gone");
      const u = document.createElement("span");
      u.className = "repo-chip-u";
      u.textContent = " · unlinked";
      b.append(u);
    }
    b.title = r.name + (kind ? " (" + kind + ")" : "") + (gone ? ": no longer linked to this product" : "");
    b.setAttribute("aria-label", "Repository of " + card.id + ": " + r.name + (gone ? ", no longer linked" : ""));
  }
  // A chip opens a popover: the keys the board gives a focused card (Enter,
  // Delete, F2 ...) belong to the chip while it has focus.
  b.addEventListener("keydown", (ev) => {
    if (["Enter", " ", "F2", "Delete", "Backspace"].includes(ev.key)) ev.stopPropagation();
  });
  b.addEventListener("click", (ev) => {
    ev.stopPropagation();
    if (repoPop && repoPop.anchor === b) closeRepoPop(true);
    else openRepoPop(b, card, ev.detail === 0);
  });
  return b;
}

function popSection(title, ...kids) {
  const s = document.createElement("section");
  s.className = "repo-pop-s";
  const h = document.createElement("h5");
  h.textContent = title;
  s.append(h, ...kids);
  return s;
}

function popLine(text, cls) {
  const d = document.createElement("div");
  d.className = "repo-pop-v mono" + (cls ? " " + cls : "");
  d.dir = "auto";
  d.textContent = text;
  return d;
}

function popMore(n) {
  return n > 0 ? popLine("+" + n + " more", "repo-pop-more") : null;
}

function buildRepoPop(card) {
  const r = card.repo;
  const el = document.createElement("div");
  el.className = "repo-pop";
  el.setAttribute("role", "dialog");
  el.setAttribute("aria-label", "Repository of " + card.id);
  el.tabIndex = -1;
  const worked = r.name
    ? [popLine(r.name), ...(r.source ? [popLine(r.source, "repo-pop-sub")] : []), ...(r.state === "unlinked" ? [popLine("No longer linked to this product", "repo-pop-warn")] : [])]
    : [popLine("No repository: the card's key does not say where the work lands.", "repo-pop-sub")];
  el.append(popSection("Worked in", ...worked));
  if (r.about) el.append(popSection("About", popLine(r.about)));
  const repos = r.repos || [];
  if (repos.length || r.moreRepos > 0) {
    el.append(popSection("Related repositories", ...repos.slice(0, POP_LIST).map((n) => popLine(n)), popMore((r.moreRepos || 0) + Math.max(0, repos.length - POP_LIST))));
  }
  const tasks = r.tasks || [];
  if (tasks.length || r.moreTasks > 0) {
    const rows = tasks.slice(0, POP_LIST).map((t) => {
      const row = document.createElement("div");
      row.className = "repo-pop-t";
      const a = document.createElement("a");
      a.className = "mono";
      a.href = "c/" + encodeURIComponent(t.id);
      a.textContent = t.id;
      a.title = t.title || "";
      const ti = document.createElement("span");
      ti.className = "repo-pop-ti";
      ti.dir = "auto";
      ti.textContent = t.title || "";
      const st = document.createElement("span");
      st.className = "repo-pop-st mono";
      st.textContent = t.status || "";
      row.append(a, ti, st);
      return row;
    });
    el.append(popSection("Related tasks", ...rows, popMore((r.moreTasks || 0) + Math.max(0, tasks.length - POP_LIST))));
  }
  if (!r.about && !repos.length && !tasks.length && !(r.moreRepos > 0) && !(r.moreTasks > 0)) {
    el.append(popSection("Related", popLine("Nothing else is linked to this card.", "repo-pop-sub")));
  }
  return el;
}

// Placed under the chip (above when it does not fit), fixed to the viewport so
// the column's overflow cannot clip it; it grows from the chip.
function placeRepoPop() {
  if (!repoPop) return;
  const { el, anchor } = repoPop;
  const a = anchor.getBoundingClientRect();
  const vw = document.documentElement.clientWidth, vh = document.documentElement.clientHeight;
  const m = 8;
  const w = Math.min(300, vw - 2 * m);
  el.style.width = w + "px";
  // The side with more room wins; the popover scrolls inside what it is given.
  const below = vh - a.bottom - 4 - m, over = a.top - 4 - m;
  el.style.maxHeight = "";
  const above = el.offsetHeight > below && over > below;
  el.style.maxHeight = Math.max(120, Math.min(360, above ? over : below)) + "px";
  const h = el.offsetHeight;
  const left = Math.max(m, Math.min(a.left, vw - w - m));
  const top = above ? a.top - 4 - h : a.bottom + 4;
  el.style.left = left + "px";
  el.style.top = top + "px";
  const ox = Math.max(0, Math.min(w, a.left + a.width / 2 - left));
  el.style.transformOrigin = ox + "px " + (above ? "100%" : "0");
}

function closeRepoPop(refocus, instant) {
  const p = repoPop;
  if (!p) return;
  repoPop = null;
  p.observer.disconnect();
  const had = p.el.contains(document.activeElement);
  if (p.anchor.isConnected) p.anchor.setAttribute("aria-expanded", "false");
  if (instant) p.el.remove();
  else {
    p.el.classList.add("is-out");
    setTimeout(() => p.el.remove(), 110);
  }
  if ((refocus || had) && p.anchor.isConnected) p.anchor.focus({ preventScroll: true });
}

function openRepoPop(anchor, card, byKey) {
  if (repoPop) closeRepoPop(false, true);
  const el = buildRepoPop(card);
  document.body.append(el);
  // A live refresh redraws the cards and with them the chip: follow it to the
  // new chip, quietly (no class change on the popover, so nothing replays).
  const host = anchor.closest(".sisflow-board-host") || document.body;
  const observer = new MutationObserver(() => {
    if (!repoPop || repoPop.anchor.isConnected) return;
    const next = [...host.querySelectorAll(".repo-chip[data-repo-card]")].find((c) => c.dataset.repoCard === repoPop.id);
    if (!next) { closeRepoPop(false, true); return; }
    repoPop.anchor = next;
    next.setAttribute("aria-expanded", "true");
    placeRepoPop();
    // The redraw dropped the focused chip: give focus to its replacement, so
    // Esc and Tab keep working for someone who opened it with the mouse.
    if (repoPop.focused && (!document.activeElement || document.activeElement === document.body)) {
      next.focus({ preventScroll: true });
    }
  });
  observer.observe(host, { childList: true, subtree: true });
  repoPop = { el, anchor, id: card.id, observer, focused: document.activeElement === anchor };
  anchor.setAttribute("aria-expanded", "true");
  placeRepoPop();
  el.classList.add("is-in"); // the one entry animation, here and nowhere else
  if (byKey) el.focus({ preventScroll: true });
}

let repoPopWired = false;
function wireRepoPop() {
  if (repoPopWired) return;
  repoPopWired = true;
  document.addEventListener("keydown", (ev) => {
    if (!repoPop) return;
    if (ev.key === "Escape") {
      ev.preventDefault();
      ev.stopPropagation();
      closeRepoPop(true);
    } else if (ev.key === "Tab" && repoPop.el.contains(document.activeElement)) {
      // Leaving the popover by Tab hands focus back to the chip, and the Tab
      // then moves on from it: the popover never strands the tab order.
      const f = [...repoPop.el.querySelectorAll("a[href]")];
      const first = document.activeElement === repoPop.el;
      const last = f.length === 0 || document.activeElement === f[f.length - 1];
      if (ev.shiftKey ? first || document.activeElement === f[0] : last) {
        const a = repoPop.anchor;
        closeRepoPop(false);
        a.focus({ preventScroll: true });
        if (ev.shiftKey) ev.preventDefault();
      }
    }
  }, true);
  // Where focus is, as far as the popover cares. A removed element fires no
  // focusin, so a redraw leaves the last answer standing.
  document.addEventListener("focusin", (ev) => {
    if (!repoPop) return;
    repoPop.focused = ev.target === repoPop.anchor || repoPop.el.contains(ev.target);
  });
  document.addEventListener("pointerdown", (ev) => {
    if (!repoPop || repoPop.el.contains(ev.target) || repoPop.anchor.contains(ev.target)) return;
    // Another chip: its click swaps the popover in one step (instant close),
    // so the old one does not play its exit while the new one enters.
    if (ev.target instanceof Element && ev.target.closest(".repo-chip[data-repo-card]")) return;
    closeRepoPop(false);
  }, true);
  const reflow = (ev) => {
    if (!repoPop || (ev && ev.target instanceof Node && repoPop.el.contains(ev.target))) return;
    const a = repoPop.anchor.getBoundingClientRect();
    const sc = repoPop.anchor.closest(".sfb-body");
    const box = sc ? sc.getBoundingClientRect() : { top: 0, bottom: innerHeight, left: 0, right: innerWidth };
    if (a.bottom < box.top || a.top > box.bottom || a.right < box.left || a.left > box.right) closeRepoPop(false);
    else placeRepoPop();
  };
  window.addEventListener("scroll", reflow, true);
  window.addEventListener("resize", reflow);
}

function cardFace(product, card, ctx) {
  const face = ctx.defaultRender(card);
  const sev = severityChip(card);
  if (sev) (face.querySelector(".sfb-card-meta") || face.querySelector(".sfb-card-content") || face).append(sev);
  const badge = vendorBadge(card);
  if (badge) (face.querySelector(".sfb-card-meta") || face.querySelector(".sfb-card-content") || face).append(badge);
  const rc = repoChip(card);
  if (rc) (face.querySelector(".sfb-card-meta") || face.querySelector(".sfb-card-content") || face).append(rc);
  const lc = labelChips(card);
  if (lc) (face.querySelector(".sfb-card-content") || face).append(lc);
  const rv = reviewButton(product, card);
  if (rv) (face.querySelector(".sfb-card-content") || face).append(rv);
  if (card.repo && card.repo.branch) {
    const meta = face.querySelector(".sfb-card-content") || face;
    const branch = document.createElement("span");
    branch.className = "mono repository-task-branch";
    branch.textContent = card.repo.branch;
    branch.title = card.repo.commit;
    meta.append(branch);
    for (const [url, text] of [[card.repo.issueURL, "GitHub issue"], [card.repo.pullURL, card.repo.pullText]]) {
      if (!url || !url.startsWith("https://github.com/")) continue;
      const link = document.createElement("a");
      link.href = url;
      link.target = "_blank";
      link.rel = "noopener";
      link.textContent = text;
      link.addEventListener("click", (event) => event.stopPropagation());
      meta.append(link);
    }
    if (card.column === "merge-ok") meta.append(mergeButton(product, card));
    if (card.repo.receiptURL) {
      const receipt = document.createElement("button");
      receipt.type = "button";
      receipt.className = "btn";
      receipt.textContent = "Receipt";
      receipt.addEventListener("click", (event) => {
        event.stopPropagation();
        window.htmx.ajax("GET", card.repo.receiptURL, { target: "#sink" });
      });
      meta.append(receipt);
    }
  }
  const qb = qaBadge(card);
  if (qb) (face.querySelector(".sfb-card-content") || face).append(qb);
  const cc = conversationChip(product, card);
  if (cc) (face.querySelector(".sfb-card-content") || face).append(cc);
  const tc = timingChip(product, card);
  if (tc) (face.querySelector(".sfb-card-content") || face).append(tc);
  if (card.story) {
    const st = document.createElement("span");
    st.className = "card-label mono";
    st.textContent = card.story;
    (face.querySelector(".sfb-card-meta") || face.querySelector(".sfb-card-content") || face).append(st);
  }
  for (const el of gateFace(product, card)) (face.querySelector(".sfb-card-content") || face).append(el);
  const info = timelineButton(product, card);
  return card.status === AWAITING ? [needsBadge(product, card), info, face] : [info, face];
}

function themeName() {
  return document.documentElement.getAttribute("data-theme") === "light" ? "sismaya-light" : "sismaya-dark";
}

// A refusal is the answer to the operator's last drag, and the reload that follows every move would
// wipe it before it can be read. So a refusal is held on the line for REFUSAL_MS: the reload's
// say(host, "") leaves it alone, and only a new drag (hold = false) or the timeout clears it.
const REFUSAL_MS = 8000;
const holds = new WeakMap(); // host element -> when its refusal may be cleared (ms since epoch)

function say(host, text, hold) {
  const out = host.parentElement && host.parentElement.querySelector(".board-status");
  if (!out) return;
  if (!text && hold !== false && (holds.get(host) || 0) > Date.now()) return;
  if (hold === false || !text) holds.delete(host);
  out.textContent = text;
  out.classList.remove("is-refusal");
}

function refuse(host, text) {
  const out = host.parentElement && host.parentElement.querySelector(".board-status");
  if (!out) return;
  const until = Date.now() + REFUSAL_MS;
  holds.set(host, until);
  out.textContent = text;
  out.classList.add("is-refusal");
  setTimeout(() => {
    if (holds.get(host) === until) say(host, "", false);
  }, REFUSAL_MS);
}

// What the client board remembers across a re-render of the sheet (D-095). A
// send-back, a label or an answer replaces the sheet and with it the host
// element, so sisflow mounts again; kept by product, not by element, the new
// mount opens at the depth and the scroll position the old one had.
const depths = new Map(); // product id -> { column id: cards wanted }
const scrolls = new Map(); // product id -> [scrollLeft, scrollTop]
const STEP = 30, MAX_SHOWN = 300;

function pairs(obj) {
  return Object.keys(obj).map((k) => k + ":" + obj[k]).join(",");
}

// A card that arrived in a column on a live refresh: one bar, gone by fading.
function fadeFresh(host) {
  setTimeout(() => {
    for (const el of host.querySelectorAll(".sfb-card.is-fresh")) {
      el.classList.add("is-fading");
      setTimeout(() => el.classList.remove("is-fresh", "is-fading"), 200);
    }
  }, 1500);
}

// ---- The card menu (design board-card-menu) ----
//
// The vendored library offers actions GAOS never performs (delete, edit, duplicate) and says
// nothing when a move is refused. Its menus cannot be switched off one by one and its `exec`
// is bound at mount, so this module catches the events in the capture phase on the host, before
// the library sees them, and opens its own menu: only what depends on the card's status, each
// item enabled, or disabled with the reason the server sent (doc.refusals, card.trimmed).
// Everything shown is set with textContent: a card's label and a reason are data.
const EDIT_FALLBACK = "A card is the task's plan; it is not edited on the board.";
const DELETE_FALLBACK = "A task is canceled, not deleted.";
const CANCEL_HINT = " Cancel card is in the card's ⋯ menu.";
const UNDO_NOTICE = "Undo is not available on this board: a move is recorded when you make it.";
const NO_REASON = "This card cannot be moved there now.";
let gm = null; // the open menu: { host, el, id, column, board, getDoc }
let gmWhy = 0; // counter for generated element ids
let menuWired = false;
let pendingFocus = ""; // a card id to focus after the next reload

const formish = (el) => /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName) || el.isContentEditable;

function gmCard(doc, id) {
  return ((doc && doc.cards) || []).find((c) => c.id === id) || null;
}

function focusCardById(host, id) {
  const cards = host.querySelectorAll(".sfb-card");
  let el = null;
  for (const c of cards) if (c.dataset.cardId === id) el = c;
  (el || cards[0])?.focus({ preventScroll: true });
}

function closeMenu(refocus) {
  if (!gm) return;
  const { host, el, id } = gm;
  gm = null;
  el.remove();
  if (refocus) focusCardById(host, id);
}

function menuItems(card, doc) {
  const r = doc.refusals || {};
  const label = (col) => ((doc.columns || []).find((c) => c.id === col) || {}).label || col;
  const cols = (r.targets || []).filter((c) => c !== card.column);
  const key = card.column === "merge-ok" ? "MERGE-OK" : card.status; // D-156: the column's own refusals
  const why = (col) => (card.trimmed && card.trimmed[col]) || ((r.byStatus || {})[key] || {})[col] || NO_REASON;
  const mk = (col, text, danger) => ({
    col, text, danger, enabled: (card.moves || []).includes(col), why: why(col),
  });
  const status = cols.filter((c) => c !== "canceled").map((c) => mk(c, "Move to " + label(c), false));
  const danger = cols.includes("canceled") ? [mk("canceled", "Cancel card", true)] : [];
  return [status, danger].filter((g) => g.length);
}

function buildMenu(card, doc) {
  const menu = document.createElement("div");
  menu.className = "sfb-menu gm-menu";
  menu.setAttribute("role", "menu");
  menu.tabIndex = -1;
  const head = document.createElement("div");
  head.className = "sfb-menu-head";
  const kicker = document.createElement("span");
  kicker.className = "sfb-menu-kicker";
  kicker.textContent = "card";
  const title = document.createElement("strong");
  title.textContent = card.label || card.id;
  head.append(kicker, title);
  menu.append(head);
  menuItems(card, doc).forEach((group, gi) => {
    const g = document.createElement("div");
    g.className = "sfb-menu-group";
    g.setAttribute("role", "none");
    if (gi) {
      const sep = document.createElement("div");
      sep.className = "sfb-menu-separator";
      sep.setAttribute("role", "separator");
      g.append(sep);
    }
    for (const it of group) {
      const row = document.createElement("div");
      row.className = "gm-row";
      row.setAttribute("role", "none");
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "sfb-menu-item" + (it.danger ? " is-danger" : "") + (it.enabled ? "" : " is-disabled");
      btn.setAttribute("role", "menuitem");
      btn.dataset.col = it.col;
      const text = document.createElement("span");
      text.className = "sfb-menu-label";
      text.textContent = it.text;
      btn.append(text);
      row.append(btn);
      if (!it.enabled) {
        btn.setAttribute("aria-disabled", "true");
        const id = "gm-why-" + ++gmWhy;
        const note = document.createElement("div");
        note.className = "gm-why";
        note.id = id;
        const i = document.createElement("span");
        i.className = "gm-i";
        i.setAttribute("aria-hidden", "true");
        i.textContent = "i";
        const reason = document.createElement("span");
        reason.textContent = it.why;
        note.append(i, reason);
        btn.setAttribute("aria-describedby", id);
        row.append(note);
      }
      g.append(row);
    }
    menu.append(g);
  });
  return menu;
}

function placeMenu(menu, host, x, y) {
  // The library's tokens are inline custom properties on its root, which this menu
  // (a sibling, so a redraw cannot remove it) would not inherit.
  const root = host.querySelector(".sisflow-board");
  if (root) for (const p of root.style) if (p.startsWith("--sfb-")) menu.style.setProperty(p, root.style.getPropertyValue(p));
  const r = menu.getBoundingClientRect();
  menu.style.left = Math.max(4, Math.min(x, innerWidth - r.width - 4)) + "px";
  menu.style.top = Math.max(4, Math.min(y, innerHeight - r.height - 4)) + "px";
}

function activate(btn) {
  if (!gm) return;
  const { host, id, board, getDoc } = gm;
  if (btn.getAttribute("aria-disabled") === "true") { closeMenu(true); return; }
  const card = gmCard(getDoc(), id);
  const col = btn.dataset.col;
  closeMenu(false);
  if (!card || !board) return;
  const cell = board._store && board._store.cell ? board._store.cell(col, card.row) : [];
  pendingFocus = id;
  board.exec("moveCard", { id, to: { column: col, row: card.row, index: cell.length } });
}

function openMenu(host, getDoc, getBoard, cardEl, anchor, ev) {
  const doc = getDoc();
  if (!doc || !doc.refusals || !cardEl) return;
  const id = cardEl.dataset.cardId;
  const card = gmCard(doc, id);
  if (!card) return;
  closeMenu(false);
  closeRepoPop(false, true);
  const el = buildMenu(card, doc);
  host.append(el);
  gm = { host, el, id, column: card.column, board: getBoard(), getDoc };
  const box = (anchor || cardEl).getBoundingClientRect();
  const atPointer = ev && ev.clientX >= box.left && ev.clientX <= box.right && ev.clientY >= box.top && ev.clientY <= box.bottom
    && (ev.clientX || ev.clientY);
  placeMenu(el, host, atPointer ? ev.clientX : box.left, atPointer ? ev.clientY : box.bottom + 4);
  wireMenuEl(el);
  el.focus(); // never on an item: Enter alone must not dispatch or cancel
}

function wireMenuEl(el) {
  el.addEventListener("keydown", (e) => {
    const items = [...el.querySelectorAll("button.sfb-menu-item")];
    const i = items.indexOf(document.activeElement);
    const go = (n) => { e.preventDefault(); if (items.length) items[(n + items.length) % items.length].focus(); };
    if (e.key === "Escape") { e.preventDefault(); closeMenu(true); }
    else if (e.key === "Tab") closeMenu(false);
    else if (e.key === "ArrowDown") go(i < 0 ? 0 : i + 1);
    else if (e.key === "ArrowUp") go(i < 0 ? items.length - 1 : i - 1);
    else if (e.key === "Home") go(0);
    else if (e.key === "End") go(items.length - 1);
  });
  el.addEventListener("click", (e) => {
    const btn = e.target instanceof Element && e.target.closest("button.sfb-menu-item");
    if (btn) activate(btn);
  });
}

// After a reload with the menu open: rebuilt from the new document, or closed when the
// card is gone. Focus stays on the same action by its column, otherwise on the menu.
function rebuildMenu(host) {
  if (!gm || gm.host !== host) return;
  const doc = gm.getDoc();
  const card = gmCard(doc, gm.id);
  if (!card || !doc.refusals) { closeMenu(false); return; }
  const was = document.activeElement && gm.el.contains(document.activeElement) ? document.activeElement.dataset.col : "";
  const x = parseFloat(gm.el.style.left) || 0, y = parseFloat(gm.el.style.top) || 0;
  const next = buildMenu(card, doc);
  gm.el.replaceWith(next);
  gm.el = next;
  placeMenu(next, host, x, y);
  wireMenuEl(next);
  const keep = was && card.column === gm.column ? next.querySelector('button[data-col="' + was + '"]') : null;
  (keep || next).focus();
  gm.column = card.column;
}

function wireMenuHost(host, getDoc, getBoard) {
  const inRoot = (t) => t instanceof Element && !(gm && gm.el.contains(t)) && !!host.querySelector(".sisflow-board")?.contains(t);
  const notice = (key, fallback, card) => {
    const a = (getDoc() && getDoc().refusals && getDoc().refusals.actions) || {};
    let text = a[key] || fallback;
    if (key === "delete" && card && (card.moves || []).includes("canceled")) text += CANCEL_HINT;
    refuse(host, text);
  };
  const cardOf = (el) => gmCard(getDoc(), el && el.dataset.cardId);
  host.addEventListener("click", (ev) => {
    const t = ev.target;
    if (!inRoot(t)) return;
    const trig = t.closest("button[data-menu-trigger]");
    if (trig) {
      ev.stopPropagation();
      if (trig.dataset.menuTrigger === "card") openMenu(host, getDoc, getBoard, trig.closest(".sfb-card"), trig, null);
      return;
    }
    if (t.closest(".sfb-toolbar .sfb-icon-button")) ev.stopPropagation();
  }, true);
  host.addEventListener("contextmenu", (ev) => {
    const t = ev.target;
    if (!inRoot(t) || formish(t)) return;
    ev.stopPropagation();
    const cardEl = t.closest(".sfb-card");
    if (!cardEl) return;
    ev.preventDefault();
    openMenu(host, getDoc, getBoard, cardEl, null, ev);
  }, true);
  host.addEventListener("keydown", (ev) => {
    const t = ev.target;
    if (!inRoot(t) || formish(t)) return;
    const k = ev.key;
    if ((ev.ctrlKey || ev.metaKey) && (k.toLowerCase() === "z" || k.toLowerCase() === "y")) {
      ev.preventDefault();
      ev.stopPropagation();
      refuse(host, UNDO_NOTICE);
      return;
    }
    const cardEl = t.closest(".sfb-card");
    if (!cardEl) return;
    const own = t === cardEl;
    const trig = !!t.closest(".sfb-card-menu-trigger");
    if (k === "Delete" || k === "Backspace") {
      if (own || trig) { ev.stopPropagation(); notice("delete", DELETE_FALLBACK, cardOf(cardEl)); }
    } else if (k === "Enter" || k === "F2") {
      if (own) { ev.stopPropagation(); notice("edit", EDIT_FALLBACK); }
      else if (trig) { ev.stopPropagation(); if (k === "F2") notice("edit", EDIT_FALLBACK); } // no preventDefault: Enter still clicks
    } else if (k === " " && trig) ev.stopPropagation();
  }, true);
  host.addEventListener("dblclick", (ev) => {
    const t = ev.target;
    if (!inRoot(t) || !t.closest(".sfb-card")) return;
    ev.stopPropagation();
    if (!t.closest("button, a, input, textarea, select")) notice("edit", EDIT_FALLBACK);
  }, true);
  if (!menuWired) {
    menuWired = true;
    document.addEventListener("pointerdown", (ev) => {
      if (gm && !gm.el.contains(ev.target)) closeMenu(false);
    }, true);
  }
}

export function mount(host) {
  if (!host || mounted.has(host)) return;
  wireRepoPop();
  const product = host.dataset.product;
  const base = new URL("products/" + encodeURIComponent(product), document.baseURI).pathname;
  const form = document.getElementById("boardFilters");
  const pane = document.getElementById("boardPane");
  if (!depths.has(product)) depths.set(product, {});
  const shown = depths.get(product);
  let board = null;
  let doc = null; // the document on screen
  const publish = () => { host.dataset.shown = pairs(shown); };
  publish();

  // The board's document is one page of the product's cards: the filter the
  // bar holds, each column at its depth (GET …/board?paged=1). The view and
  // the window travel in the same two headers every request from this tab
  // carries (static/live.js); the search text is in neither URL nor body.
  const fetchDoc = async () => {
    const headers = {};
    if (window.gaosBoard) {
      headers["X-Board-State"] = window.gaosBoard.state();
      const q = window.gaosBoard.search();
      if (q) headers["X-Board-Search"] = q;
    }
    const res = await fetch(base + "/board?paged=1", { headers });
    if (!res.ok) throw Object.assign(new Error("the board did not load"), { status: res.status });
    return res.json();
  };
  // hinted: this reload answers a live refresh, so a card that is new to its
  // column is marked. A filter change or "Show more" marks nothing.
  const dress = (next, hinted) => {
    const before = new Map(((doc && doc.cards) || []).map((c) => [c.id, c.column]));
    for (const c of next.cards || []) {
      const css = [];
      if (c.status === AWAITING) css.push("is-needs-you");
      if (hinted && doc && before.get(c.id) !== c.column) css.push("is-fresh");
      if (css.length) c.css = css.join(" ");
    }
    return next;
  };

  const create = () => {
    board && board.destroy();
    // sisflow writes to {base}/cards/… and reads {base}/board; GAOS's routes
    // are …/board and …/board/cards/…, so the writes take …/board as their base
    // and the read is made here.
    // The library drops the body of a refused move, and the body is where the server says why
    // (handlers_board.go refuseCard: {"error","reason"}). This fetch keeps that reason for the
    // provider-error handler below; a body that is not JSON leaves it empty.
    let lastReason = "";
    const keepReason = async (url, init) => {
      const res = await globalThis.fetch(url, init);
      if (res.status === 409) {
        try { lastReason = String(((await res.clone().json()) || {}).reason || ""); } catch (_) { lastReason = ""; }
      }
      return res;
    };
    const rest = createRestProvider({ base: base + "/board", retry: { max: 0 }, debounceMs: 0, fetch: keepReason });
    const provider = {
      ...rest,
      async load() {
        if (!doc) doc = dress(await fetchDoc(), false);
        return doc;
      },
      // The library's own paging stays off: it cannot be told a column is
      // finished and stalls after a page that adds nothing. "Show more" is the
      // count line's button and a deeper reload (below).
      async loadPage() {
        return { cards: [], exhausted: true };
      },
      push(entry) {
        say(host, "", false); // a new drag ends the last refusal
        rest.push(entry);
        rest.flush().then(() => reload(false));
      },
    };
    board = createBoard(host, {
      provider, theme: themeName(), cards: [], columns: [], rows: [],
      // There are no lanes: sisflow draws one for cards with no row, and its
      // header (hidden in app.css) would otherwise say "(none)".
      // "menu.edit" names the card's ⋯ button, which has no Edit item here.
      catalogs: { en: { "lane.none": "", "menu.edit": "Actions" } },
      // A column never holds more than MAX_SHOWN cards, so the library's
      // virtual list (on above 30 by default) is never needed -- and it must
      // stay off: when a reload leaves a column with fewer cards than before,
      // an observer of the old, virtualised list fires once more and renders
      // a card that is gone.
      virtual: { threshold: MAX_SHOWN },
      cardTemplate: (card, ctx) => cardFace(host.dataset.product, card, ctx),
    });
    // Sisflow redraws first and can reset the scroller during an optimistic move.
    // Restore both offsets before the browser paints or delivers a scroll event.
    board.on("board:change", () => {
      const at = scrolls.get(product);
      const body = host.querySelector(".sfb-body");
      if (at && body) [body.scrollLeft, body.scrollTop] = at;
    });
    board.on("board:provider-error", ({ error, status }) => {
      if (status === 409) {
        refuse(host, "Refused: " + (lastReason || "the task state machine does not allow that move."));
        lastReason = "";
        return;
      }
      say(host, (status || 0) + ": " + error.message);
    });
  };

  // One reload for everything that changes what the board shows: a hint, a
  // save, a filter, "Show more". It hands the new document to the board's own
  // store, which redraws once and keeps the scroller -- where this used to
  // destroy the board and build another. board._store is the vendored
  // library's, at the version in the tree; without it, the old way.
  let again = null;
  const reload = async (hinted) => {
    if (!host.isConnected) return;
    // A drag in progress wins: reloading under the pointer would drop the card mid-air.
    if (host.querySelector(".sfb-dragging") || host.firstElementChild?.classList.contains("sfb-dragging")) {
      clearTimeout(again);
      again = setTimeout(() => reload(hinted), 500);
      return;
    }
    publish();
    let next;
    try {
      next = dress(await fetchDoc(), hinted);
    } catch (err) {
      say(host, "The board did not refresh" + (err.status ? " (" + err.status + ")" : "") + "; it shows what it had.");
      return;
    }
    doc = next;
    say(host, "");
    // The store redraws the board from the new document, and a redraw puts
    // its scroller back at the start: where the operator was is put back, now
    // and once more after the frame in which the library lays the cards out.
    const body = host.querySelector(".sfb-body");
    const was = body ? [body.scrollLeft, body.scrollTop] : scrolls.get(product);
    if (board && board._store && typeof board._store.load === "function") {
      board._store.load(doc);
      rebuildMenu(host);
    } else {
      closeMenu(false); // create() empties the host, and the menu with it
      create();
    }
    if (pendingFocus) {
      const id = pendingFocus;
      pendingFocus = "";
      requestAnimationFrame(() => focusCardById(host, id));
    }
    if (was) {
      const keep = () => { const b = host.querySelector(".sfb-body"); if (b) [b.scrollLeft, b.scrollTop] = was; };
      keep();
      requestAnimationFrame(keep);
    }
    if (hinted) fadeFresh(host);
  };

  create();
  mounted.set(host, true);
  wireMenuHost(host, () => doc, () => board); // once per mount, never inside create()

  if (form) {
    // The form's own request is answered with the count line only while this
    // board is on screen; its arrival is the cue to load the cards.
    const surface = document.createElement("input");
    surface.type = "hidden";
    surface.name = "surface";
    surface.value = "sisflow";
    form.append(surface);
    form.addEventListener("htmx:afterRequest", (ev) => {
      if (ev.detail.elt !== form) return;
      const headers = (ev.detail.requestConfig && ev.detail.requestConfig.headers) || {};
      reload(!!headers["X-GAOS-Refresh"]);
    });
  }
  if (pane) {
    pane.classList.add("sisflow-on");
    // "Show more": one column deeper, then the count line and the cards.
    pane.addEventListener("click", (ev) => {
      const btn = ev.target.closest && ev.target.closest("[data-board-more]");
      if (!btn) return;
      const col = btn.dataset.boardMore;
      shown[col] = Math.min((shown[col] || STEP) + STEP, MAX_SHOWN);
      publish();
      if (form && window.htmx) htmx.trigger(form, "refresh");
      else reload(false);
    });
  }

  // Needs you sits right of Working, often scrolled into view; nothing the
  // operator did not ask for may throw them back to Backlog.
  host.addEventListener("scroll", (ev) => {
    const b = ev.target;
    if (b && b.classList && b.classList.contains("sfb-body")) scrolls.set(product, [b.scrollLeft, b.scrollTop]);
  }, true);
  // A new mount on the same product (the sheet was re-rendered) goes back to
  // where the old one was. The cards arrive after the document is fetched, so
  // the position is tried until the scroller is long enough to take it.
  const at = scrolls.get(product);
  if (at && (at[0] || at[1])) {
    let tries = 0;
    const keep = () => {
      if (!host.isConnected) return;
      const b = host.querySelector(".sfb-body");
      if (b) [b.scrollLeft, b.scrollTop] = at;
      if ((!b || b.scrollLeft !== at[0] || b.scrollTop !== at[1]) && ++tries < 25) setTimeout(keep, 100);
    };
    setTimeout(keep, 0);
  }

  // style, not the hidden attribute: both elements carry a display of their
  // own, which an author style gives precedence over [hidden].
  host.style.display = "";
  const ssr = host.parentElement && host.parentElement.querySelector(".board-ssr");
  if (ssr) {
    ssr.style.display = "none";
    // The server board has done its job -- it was on screen until this one
    // was ready -- and a hidden copy of every card is a few thousand elements
    // the page does not need. The next render of the sheet brings it back.
    ssr.replaceChildren();
  }
}
