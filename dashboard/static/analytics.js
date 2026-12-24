/* The Analytics page's tooltip (D-163), and nothing else: the server draws every chart. It repeats what the
   page already prints, so a browser without it loses nothing.

   Every listener sits on the document and is added once. The page's own elements come and go with each htmx
   swap and never carry one. */
(function () {
  "use strict";

  var tip = null, now = null, at = -1;

  function box() {
    if (tip) return tip;
    tip = document.createElement("div");
    tip.id = "anTip";
    tip.className = "an-tip";
    tip.setAttribute("role", "tooltip");
    tip.hidden = true;
    ["b", "span", "small"].forEach(function (t) { tip.appendChild(document.createElement(t)); });
    document.body.appendChild(tip);
    return tip;
  }

  /* What a mark says. A heat cell has no attributes of its own, there are hundreds: its row and column
     headings say it. */
  function read(el) {
    if (el.tagName !== "TD") {
      return [el.dataset.anN + " " + el.dataset.anOf, el.dataset.anName, el.dataset.anNote || ""];
    }
    var row = el.parentNode.cells[0], col = el.closest("table").tHead.rows[0].cells[el.cellIndex];
    var n = el.textContent.trim() || "0", full = col.querySelector(".sr-only");
    var name = Array.prototype.map.call(row.children, function (c) { return c.textContent; }).join(" ");
    return [n + (n === "1" ? " violation" : " violations"), name, full ? full.textContent : "Whole period"];
  }

  function hide() {
    if (now) now.classList.remove("is-read");
    now = null;
    if (tip) tip.hidden = true;
  }

  function show(el, x) {
    if (now !== el) hide();
    var t = box(), say = read(el);
    now = el;
    el.classList.add("is-read");
    for (var i = 0; i < 3; i++) {
      t.children[i].textContent = say[i];
      t.children[i].hidden = !say[i];
    }
    t.hidden = false;
    // Above the mark; below it when there is no room. Never outside the viewport.
    var mark = el.querySelector(".an-stack > .an-fill") || el;
    var r = mark.getBoundingClientRect(), w = t.offsetWidth, h = t.offsetHeight, gap = 8;
    var vw = document.documentElement.clientWidth, vh = document.documentElement.clientHeight;
    var left = (x == null ? r.left + r.width / 2 : x) - w / 2;
    var top = r.top - h - gap;
    if (top < gap) top = r.bottom + gap;
    t.style.left = Math.max(gap, Math.min(left, vw - w - gap)) + "px";
    t.style.top = Math.max(gap, Math.min(top, vh - h - gap)) + "px";
  }

  function markOf(node) {
    return node && node.closest ? node.closest("#anView [data-an-n], #anView .an-grid td") : null;
  }
  // A row is as wide as its card, so its tooltip stands at the pointer; a column's stands on the column.
  function xOf(el, e) { return el.classList.contains("an-row") ? e.clientX : null; }

  // pointermove and not pointerover: after a scroll the pointer is still on the same mark, and the next
  // small movement must open it again.
  document.addEventListener("pointermove", function (e) {
    if (e.pointerType === "touch") return;
    var el = markOf(e.target);
    if (el) { if (el !== now) show(el, xOf(el, e)); } else if (now) hide();
  });
  // A finger "leaves" every time it lifts, just before its click: only a mouse closes it this way.
  document.documentElement.addEventListener("pointerleave", function (e) { if (e.pointerType !== "touch") hide(); });

  // A tap opens it, and a tap on the same mark or anywhere else closes it.
  var touch = false;
  document.addEventListener("pointerdown", function (e) { touch = e.pointerType === "touch"; }, true);
  document.addEventListener("click", function (e) {
    if (!touch) return;
    var el = markOf(e.target);
    if (el && el !== now) show(el, xOf(el, e)); else hide();
  });

  // The trend is one tab stop. Focus reads the newest column, the arrows walk.
  function cols(plot) { return plot.querySelectorAll(".an-col"); }
  document.addEventListener("focusin", function (e) {
    if (e.target.id !== "anPlot" || !e.target.matches(":focus-visible")) return;
    var c = cols(e.target);
    at = c.length - 1;
    if (c[at]) show(c[at]);
  });
  document.addEventListener("focusout", function (e) { if (e.target.id === "anPlot") hide(); });
  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape") { hide(); return; }
    if (e.target.id !== "anPlot" || e.ctrlKey || e.metaKey || e.altKey) return;
    var c = cols(e.target), i = Array.prototype.indexOf.call(c, now);
    if (i < 0) i = at < 0 || at >= c.length ? c.length : at;
    if (e.key === "ArrowLeft") i--;
    else if (e.key === "ArrowRight") i++;
    else if (e.key === "Home") i = 0;
    else if (e.key === "End") i = c.length - 1;
    else return;
    e.preventDefault();
    at = Math.max(0, Math.min(i, c.length - 1));
    if (c[at]) show(c[at]);
  });

  // Its mark moved away or is gone. Focus itself scrolls the chart into view: then the tooltip follows.
  document.addEventListener("scroll", function () {
    if (now && now.classList.contains("an-col") && document.activeElement && document.activeElement.id === "anPlot") show(now);
    else hide();
  }, true);
  window.addEventListener("resize", hide);
  document.addEventListener("htmx:oobBeforeSwap", hide);
})();
