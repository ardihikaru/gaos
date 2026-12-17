// The driver of deploy/acceptance/board-card-menu-browser.sh: signs in once to a
// running instance, opens the Board in the light and the dark theme, and checks
// the card menu (docs/designs/board-card-menu.md) and every entry point of the
// vendored library it must keep closed. Design: docs/designs/board-menu-browser-acceptance.md
//
// It changes nothing on the instance: every request that is not a GET or HEAD is
// aborted and fails N13, and no enabled menu item is ever activated.
//
// Exit: 0 all checks passed, 1 a check failed or a required one did not run,
// 2 the sign-in or the setup failed.
import fs from "node:fs";
import { createRequire } from "node:module";
import { pathToFileURL } from "node:url";

const env = process.env;
const BASE = env.GAOS_ACCEPT_URL;
const REF = env.GAOS_ACCEPT_PRODUCT;
const PW_DIR = env.GAOS_PLAYWRIGHT_DIR;

// Everything that came from the page or the server goes through this filter:
// letters, digits, punctuation, symbols and ordinary spaces; anything else
// (C0/C1 controls, bidirectional overrides) becomes "?"; at most 200 characters.
const clean = (s) => String(s).replace(/[^\p{L}\p{N}\p{P}\p{S} ]/gu, "?").slice(0, 200);
const safeId = (id) => (/^[A-Za-z0-9._:-]{1,80}$/.test(String(id)) ? String(id) : "<id>");

let nChecks = 0, nFailed = 0, nSkipped = 0;
let scheme = "";
let ran = new Set();
const tag = () => (scheme ? "[" + scheme + "] " : "");
function check(id, name, ok, detail = "") {
  ran.add(id);
  nChecks++;
  if (ok) {
    console.log("  \x1b[32mok\x1b[0m   " + clean(tag() + name));
  } else {
    nFailed++;
    console.log("  \x1b[31mFAIL\x1b[0m " + clean(tag() + name) + (detail ? "  [" + clean(detail) + "]" : ""));
  }
}
function skip(id, why) {
  ran.add(id);
  nSkipped++;
  console.log("       skip " + clean(tag() + id + ": " + why));
}
// A check that throws is a failed check, not a crashed run.
async function guard(id, name, fn) {
  try {
    await fn();
  } catch (e) {
    check(id, name, false, "threw: " + String(e && e.message ? e.message : e).split("\n")[0]);
  }
}
const setupFail = (msg) => { console.log("  \x1b[31mFAIL\x1b[0m " + clean(msg)); process.exit(2); };

let chromium;
try {
  chromium = createRequire(pathToFileURL(PW_DIR + "/"))("playwright-core").chromium;
} catch {
  setupFail("playwright-core could not be loaded from GAOS_PLAYWRIGHT_DIR");
}

// The self-test hook: serve another board.js (the Board without the card menu).
const bjs = env.GAOS_ACCEPT_BOARDJS || "";
if (bjs) {
  const loop = /^http:\/\/(127\.0\.0\.1|localhost)(:\d+)?$/.test(BASE);
  let st = null;
  try { st = fs.statSync(bjs); } catch { /* handled below */ }
  if (!st || !st.isFile() || !bjs.endsWith(".js")) setupFail("GAOS_ACCEPT_BOARDJS must be a regular .js file");
  if (!loop && env.GAOS_ACCEPT_SELFTEST_OK !== "1") setupFail("GAOS_ACCEPT_BOARDJS needs a loopback GAOS_ACCEPT_URL or GAOS_ACCEPT_SELFTEST_OK=1");
}

const password = fs.readFileSync(env.GAOS_ACCEPT_PASSWORD_FILE, "utf8").split("\n")[0].replace(/\r$/, "");
const origin = new URL(BASE).origin;

const browser = await chromium
  .launch({
    executablePath: env.GAOS_CHROME,
    headless: true,
    args: env.GAOS_CHROME_NO_SANDBOX === "1" ? ["--no-sandbox"] : [],
  })
  .catch(() => setupFail("Chrome would not start"));

const aborted = [];
let exitCode = 0;
try {
  const ctx = await browser.newContext({ viewport: { width: 1500, height: 900 } });

  // One sign-in, no retry: the server locks an account after 5 failures.
  const login = await ctx.request.post(BASE + "/auth/login", {
    form: { email: env.GAOS_ACCEPT_EMAIL, password },
    headers: { Origin: origin },
    maxRedirects: 0,
  });
  const hasSession = (await ctx.cookies()).some((c) => c.name === "gaos_bo");
  if (login.status() >= 400 || !hasSession) {
    const ra = login.headers()["retry-after"];
    setupFail("sign-in answered " + login.status() + (hasSession ? "" : ", no session cookie") + (ra ? " (Retry-After " + ra + " s)" : ""));
  }

  // The guard: nothing but a read leaves the browser. (Calls on ctx.request, the
  // sign-in above, do not pass through a route.)
  await ctx.route("**/*", async (route) => {
    const req = route.request();
    const u = new URL(req.url());
    if (bjs && u.pathname.endsWith("/static/board.js")) {
      return route.fulfill({ status: 200, contentType: "text/javascript", body: fs.readFileSync(bjs) });
    }
    const m = req.method();
    if (m === "GET" || m === "HEAD") return route.continue();
    aborted.push(m + " " + u.pathname);
    return route.abort();
  });

  const bgs = {};
  const ALWAYS = ["T0", "P1", "P2", "P3", "P4", "P5", "P6", "P7", "P8", "P9", "P10a", "P13",
    "N1", "N2", "N3", "N4", "N5", "N6", "N7", "N8", "N9", "N10a", "N11", "N12", "N13"];

  for (const sch of ["light", "dark"]) {
    scheme = sch;
    ran = new Set();
    const errors = [];
    const hostName = new URL(BASE).hostname;
    // The page reads its theme once, before first paint, and a gaos_theme cookie
    // wins over prefers-color-scheme: set the cookie, then navigate.
    await ctx.addCookies([{ name: "gaos_theme", value: sch, domain: hostName, path: "/" }]);
    const page = await ctx.newPage();
    page.on("pageerror", (e) => errors.push(String(e)));
    const load = async () => {
      await page.goto(BASE + "/p/" + encodeURIComponent(REF) + "/board", { waitUntil: "networkidle" });
      await page.waitForSelector(".sfb-card", { timeout: 30000 });
    };
    try { await load(); } catch (e) {
      check("T0", "the Board did not render a card", false, String(e.message).split("\n")[0]);
      exitCode = 1; await page.close(); continue;
    }

    const theme = await page.evaluate(() => document.documentElement.dataset.theme);
    check("T0", "the page is in the " + sch + " theme", theme === sch, "data-theme=" + theme);

    const fetchDoc = () => page.evaluate(async () => {
      const h = document.getElementById("board-host");
      const headers = {};
      if (window.gaosBoard) {
        headers["X-Board-State"] = window.gaosBoard.state();
        const q = window.gaosBoard.search();
        if (q) headers["X-Board-Search"] = q;
      }
      const base = new URL("products/" + h.dataset.product + "/board?paged=1", document.baseURI).href;
      const d = await (await fetch(base, { headers })).json();
      return {
        refusals: d.refusals,
        cards: (d.cards || []).map((c) => ({ id: c.id, status: c.status, moves: c.moves || [], trimmed: c.trimmed || {} })),
      };
    });
    let doc = await fetchDoc();
    check("P1", "the live document carries refusals.targets = ready,working,done,canceled",
      !!doc.refusals && (doc.refusals.targets || []).join() === "ready,working,done,canceled",
      JSON.stringify(doc.refusals && doc.refusals.targets));
    const actions = (doc.refusals && doc.refusals.actions) || {};

    const cardEl = (id) => page.locator('.sfb-card[data-card-id="' + id + '"]');
    const trig = (id) => cardEl(id).locator("button[data-menu-trigger='card']");
    const menu = page.locator(".gm-menu");
    const libMenus = () => page.locator(".sfb-menu:not(.gm-menu)").count();
    const editors = () => page.locator(".sfb-editor").count();
    const statusText = () => page.locator(".board-status").innerText();
    const clearStatus = () => page.evaluate(() => { const s = document.querySelector(".board-status"); if (s) s.textContent = ""; });
    const settle = () => page.waitForTimeout(150);
    const menuItems = () => page.$$eval(".gm-menu button.sfb-menu-item", (bs) => bs.map((b) => {
      const d = b.getAttribute("aria-describedby") ? document.getElementById(b.getAttribute("aria-describedby")) : null;
      return { col: b.dataset.col || "", text: (b.textContent || "").trim(), dis: b.getAttribute("aria-disabled") === "true",
        why: d ? ((d.lastElementChild || d).textContent || "").trim() : "" };
    }));
    const open = async (id) => {
      await cardEl(id).scrollIntoViewIfNeeded();
      await trig(id).click({ force: true });
      await menu.waitFor({ timeout: 3000 });
    };
    const close = async () => { await page.keyboard.press("Escape"); await settle(); };
    const withTrigger = async () => page.$$eval(".sfb-card", (els) => els
      .filter((e) => e.querySelector("button[data-menu-trigger='card']")).map((e) => e.dataset.cardId));

    // The sample: the first card with a menu button and at least one move, a READY one preferred.
    const pickSample = async () => {
      const ids = await withTrigger();
      if (!ids.length) return { none: "the board has no card with a menu button" };
      const byId = new Map(doc.cards.map((c) => [c.id, c]));
      const movable = ids.map((i) => byId.get(i)).filter((c) => c && c.moves.length);
      if (!movable.length) return { none: "no card on this board has a move to test" };
      return { card: movable.find((c) => c.status === "READY") || movable[0], ids };
    };
    const s0 = await pickSample();
    if (s0.none) {
      check("P2", s0.none, false); exitCode = 1; await page.close(); continue;
    }
    const sample = s0.card;
    const sid = safeId(sample.id);

    // ---- positive
    await guard("P2", "click on the card's ⋯ opens the GAOS menu, not the library's", async () => {
      await open(sample.id);
      check("P2", "click on the card's ⋯ opens the GAOS menu, not the library's", (await menu.count()) === 1 && (await libMenus()) === 0);
    });
    await guard("P3", "focus is on the menu container, not on an item", async () => {
      check("P3", "focus is on the menu container, not on an item",
        await page.evaluate(() => !!document.activeElement && document.activeElement.classList.contains("gm-menu")));
    });
    let items = [];
    await guard("P4", "no Delete / Edit / Duplicate / Move to top|bottom item", async () => {
      items = await menuItems();
      check("P4", "no Delete / Edit / Duplicate / Move to top|bottom item",
        items.length > 0 && !items.some((i) => /delete|edit|duplicate|top|bottom/i.test(i.text)), items.map((i) => i.text).join(" | "));
    });
    await guard("P5", "sample card cancel item", async () => {
      const c = items.find((i) => i.col === "canceled");
      check("P5", "sample card " + sid + " (" + sample.status + "): Cancel card enabled iff canceled is in its moves",
        !!c && !c.dis === sample.moves.includes("canceled"), "moves=" + sample.moves.join());
    });
    await guard("P6", "every disabled item of the sample shows a reason", async () => {
      const d = items.filter((i) => i.dis);
      check("P6", "every disabled item of the sample shows a reason", d.every((i) => i.why.length > 5), d.map((i) => i.col).join(","));
    });
    await guard("P7", "the menu has an opaque themed background", async () => {
      const bg = await menu.evaluate((el) => getComputedStyle(el).backgroundColor);
      bgs[sch] = bg;
      const m = /^rgba?\(([^)]*)\)$/.exec(bg);
      const parts = m ? m[1].split(/[ ,/]+/).filter(Boolean) : [];
      const alpha = parts.length >= 4 ? parseFloat(parts[3]) : 1;
      check("P7", "the menu has an opaque themed background", !!m && alpha === 1, bg);
    });
    await guard("P8", "ArrowDown moves focus to the first item", async () => {
      await page.keyboard.press("ArrowDown");
      check("P8", "ArrowDown moves focus to the first item",
        await page.evaluate(() => !!document.activeElement && document.activeElement.classList.contains("sfb-menu-item")));
    });
    await guard("P9", "Escape closes the menu and focus returns to the card", async () => {
      await close();
      check("P9", "Escape closes the menu and focus returns to the card",
        (await menu.count()) === 0 && (await page.evaluate((id) => { const a = document.activeElement; return !!a && !!a.dataset && a.dataset.cardId === id; }, sample.id)));
    });
    await guard("P10a", "right-click opens the same menu", async () => {
      await cardEl(sample.id).click({ button: "right", position: { x: 20, y: 20 }, force: true });
      await menu.waitFor({ timeout: 3000 });
      check("P10a", "right-click opens the same menu", (await menu.count()) === 1 && (await libMenus()) === 0);
      await close();
    });
    // P10b: a Done card.
    {
      const done = s0.ids.map((i) => doc.cards.find((c) => c.id === i)).find((c) => c && c.status === "DONE");
      if (!done) skip("P10b", "no Done card on the board");
      else await guard("P10b", "a Done card: every item is disabled with a reason", async () => {
        await cardEl(done.id).scrollIntoViewIfNeeded();
        await cardEl(done.id).click({ button: "right", position: { x: 20, y: 20 }, force: true });
        await menu.waitFor({ timeout: 3000 });
        const it = await menuItems();
        check("P10b", "a Done card: every item is disabled with a reason", (await libMenus()) === 0 && it.length > 0 && it.every((i) => i.dis && i.why.length > 5),
          it.map((i) => i.col + (i.dis ? "(off)" : "(ON)")).join(" "));
        await close();
      });
    }
    // P11 and P12: a Backlog (PENDING) card.
    const pend = s0.ids.map((i) => doc.cards.find((c) => c.id === i)).find((c) => c && c.status === "PENDING");
    if (!pend) skip("P11", "no Backlog card on the board");
    else await guard("P11", "a Backlog card: Move to Ready is disabled with the scheduler's sentence", async () => {
      await open(pend.id);
      const it = await menuItems();
      const rd = it.find((i) => i.col === "ready");
      const want = ((doc.refusals.byStatus || {}).PENDING || {}).ready;
      check("P11", "a Backlog card: Move to Ready is disabled with the scheduler's sentence",
        !!rd && rd.dis && !!want && rd.why === want, rd ? rd.why : "no ready item");
      await close();
    });
    await guard("P12", "activating a disabled item closes the menu and sends nothing", async () => {
      const cands = [pend && pend.id, ...s0.ids].filter(Boolean).slice(0, 16);
      for (const id of [...new Set(cands)]) {
        await open(id);
        const dis = page.locator(".gm-menu button.sfb-menu-item[aria-disabled='true']").first();
        if (await dis.count()) {
          const before = aborted.length;
          await dis.click({ force: true });
          await settle();
          check("P12", "activating a disabled item closes the menu and sends nothing", (await menu.count()) === 0 && aborted.length === before);
          return;
        }
        await close();
      }
      skip("P12", "no card's menu has a disabled item");
    });
    await guard("P13", "a click outside closes the menu", async () => {
      await open(sample.id);
      await page.locator(".board-lede").click({ force: true });
      await settle();
      check("P13", "a click outside closes the menu", (await menu.count()) === 0);
    });
    // P14: one card per distinct status (the first in DOM order), at most 12 statuses.
    {
      const seen = new Set();
      for (const id of s0.ids) {
        const c = doc.cards.find((x) => x.id === id);
        if (!c || seen.has(c.status) || seen.size >= 12) continue;
        seen.add(c.status);
        const name = c.status + " card: items enabled iff in moves; each reason is the server's; none is the generic fallback";
        await guard("P14", name, async () => {
          await open(c.id);
          const it = await menuItems();
          const fresh = (await fetchDoc()).cards.find((x) => x.id === c.id);
          if (!fresh) { skip("P14", "card " + safeId(c.id) + " left the board"); await close(); return; }
          const generic = "This card cannot be moved there now.";
          const enabledOk = it.every((i) => !i.dis === fresh.moves.includes(i.col));
          const whyOk = it.filter((i) => i.dis).every((i) => i.why === ((fresh.trimmed || {})[i.col] || ((doc.refusals.byStatus || {})[fresh.status] || {})[i.col] || generic));
          const noGeneric = it.filter((i) => i.dis).every((i) => i.why !== generic);
          check("P14", name, enabledOk && whyOk && noGeneric, it.map((i) => i.col + (i.dis ? "(off)" : "(on)")).join(" "));
          await close();
        });
      }
    }

    // ---- negative, on a freshly loaded page
    try { await load(); } catch (e) { check("N1", "the Board did not render again", false, String(e.message).split("\n")[0]); exitCode = 1; await page.close(); continue; }
    doc = await fetchDoc();
    const s1 = await pickSample();
    if (s1.none) { check("N1", s1.none, false); exitCode = 1; await page.close(); continue; }
    const nid = s1.card.id;
    const el = cardEl(nid);
    const trg = trig(nid);
    await el.scrollIntoViewIfNeeded();

    await guard("N1", "right-click on a column header opens no library menu", async () => {
      await page.locator(".sfb-column").first().click({ button: "right", position: { x: 40, y: 12 }, force: true });
      await settle();
      check("N1", "right-click on a column header opens no library menu", (await libMenus()) === 0 && (await menu.count()) === 0);
    });
    await guard("N2", "right-click on the board body opens no library menu", async () => {
      await page.locator(".sfb-body").first().click({ button: "right", position: { x: 5, y: 5 }, force: true });
      await settle();
      check("N2", "right-click on the board body opens no library menu", (await libMenus()) === 0);
    });
    await guard("N3", "the column ⋯ buttons are hidden", async () => {
      const d = await page.locator("[data-menu-trigger='column']").evaluateAll((els) => els.map((e) => getComputedStyle(e).display));
      check("N3", "the column ⋯ buttons are hidden", d.length > 0 && d.every((x) => x === "none"), d.length + " buttons");
    });
    await guard("N4", "the toolbar's undo/redo/export buttons are hidden", async () => {
      const d = await page.locator(".sfb-toolbar .sfb-icon-button").evaluateAll((els) => els.map((e) => getComputedStyle(e).display));
      check("N4", "the toolbar's undo/redo/export buttons are hidden", d.every((x) => x === "none"), d.length + " buttons");
    });
    await guard("N5", "a click on a column ⋯ (even forced) opens nothing", async () => {
      await page.locator("[data-menu-trigger='column']").first().dispatchEvent("click");
      await settle();
      check("N5", "a click on a column ⋯ (even forced) opens nothing", (await libMenus()) === 0 && (await menu.count()) === 0);
    });

    // Each gesture starts from an empty status line, so an interception that
    // silently stopped writing its notice cannot pass on the previous one's text.
    const gesture = async (target, key) => { await clearStatus(); await target.focus(); await page.keyboard.press(key); await settle(); };
    await guard("N6", "Delete on a card", async () => {
      let ok = true, det = "";
      for (const key of ["Delete", "Backspace"]) {
        await gesture(el, key);
        const st = await statusText();
        const good = (await el.count()) === 1 && (await editors()) === 0 && !!actions.delete && st.startsWith(actions.delete);
        ok = ok && good; if (!good) det += key + ": '" + st.slice(0, 80) + "' ";
      }
      check("N6", "Delete and Backspace on a card: the card stays, no editor, the refusal notice shows", ok, det);
    });
    await guard("N7", "Enter on a card", async () => {
      let ok = true, det = "";
      for (const key of ["Enter", "F2"]) {
        await gesture(el, key);
        const st = await statusText();
        const good = (await editors()) === 0 && !!actions.edit && st.startsWith(actions.edit);
        ok = ok && good; if (!good) det += key + ": '" + st.slice(0, 80) + "' ";
      }
      check("N7", "Enter and F2 on a card: no editor, the edit notice shows", ok, det);
    });
    await guard("N8", "keys on the ⋯ button", async () => {
      await gesture(trg, "F2");
      const f2 = (await editors()) === 0 && !!actions.edit && (await statusText()).startsWith(actions.edit);
      await gesture(trg, "Delete");
      const del = (await el.count()) === 1 && (await editors()) === 0;
      check("N8", "F2 on the ⋯ button: no editor, the edit notice shows; Delete on it: the card stays, no editor", f2 && del, "f2=" + f2 + " delete=" + del);
    });
    await guard("N9", "Enter on the ⋯ button opens the GAOS menu and NO editor", async () => {
      await trg.focus();
      await page.keyboard.press("Enter");
      await menu.waitFor({ timeout: 3000 }).catch(() => {});
      check("N9", "Enter on the ⋯ button opens the GAOS menu and NO editor", (await menu.count()) === 1 && (await editors()) === 0 && (await libMenus()) === 0);
      await close();
    });
    await guard("N10a", "double-click on a card", async () => {
      await clearStatus();
      await el.dblclick({ position: { x: 30, y: 20 }, force: true });
      await settle();
      check("N10a", "double-click on a card: no editor, the edit notice shows", (await editors()) === 0 && !!actions.edit && (await statusText()).startsWith(actions.edit), (await statusText()).slice(0, 80));
    });
    {
      // A bare dblclick event: a real click pair on a chip would open a sheet or a
      // popover; what is tested is only that the dblclick itself is stopped.
      const chip = el.locator(".tm-chip, .cv-chip, .repo-chip").first();
      if (!(await chip.count())) skip("N10b", "the sample card has no chip");
      else await guard("N10b", "a double-click event on a chip inside a card: no editor", async () => {
        await chip.dispatchEvent("dblclick", { bubbles: true, cancelable: true });
        await settle();
        check("N10b", "a double-click event on a chip inside a card: no editor", (await editors()) === 0);
      });
    }
    await guard("N11", "Ctrl+Z", async () => {
      await gesture(el, "Control+z");
      const st = await statusText();
      check("N11", "Ctrl+Z: the undo notice shows", /Undo is not available/.test(st), st.slice(0, 80));
      await page.keyboard.press("Control+Shift+Z");
      await page.keyboard.press("Control+y");
    });
    check("N12", "no uncaught page error", errors.length === 0, errors.join(" | "));
    check("N13", "no change was sent: " + aborted.length + " non-GET request(s) aborted", aborted.length === 0, aborted.join("; "));

    for (const id of ALWAYS) {
      if (!ran.has(id)) { nChecks++; nFailed++; console.log("  \x1b[31mFAIL\x1b[0m " + clean(tag() + id + " did not run")); }
    }
    await page.close();
  }
  scheme = "";
  if (bgs.light && bgs.dark) check("C1", "the light and the dark menu backgrounds differ", bgs.light !== bgs.dark, bgs.light + " / " + bgs.dark);
} finally {
  await browser.close().catch(() => {});
}

console.log("\n" + nChecks + " checks, " + nFailed + " failed, " + nSkipped + " skipped");
process.exit(nFailed > 0 || exitCode ? 1 : 0);
