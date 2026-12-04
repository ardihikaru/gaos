# The Pull requests page: re-sync a row with no task code, and open the drawer without re-rendering the page

**Status:** draft, round 3 (reports `reviews/pr-resync-and-drawer-*-1.md` and `-2.md`; triage in §8)
**Base:** `main` at v0.83.1 (D-123 is the last decision; TC-1036 the last case)
**Renumbered at merge:** `main` reached v0.83.3 and used TC-1037…TC-1041 while this was built, so the
cases landed as **TC-1042…TC-1046** (in the order of §2.3), and the counts as 1037 cases and 889 Go
tests; D-124 and v0.84.0 were still free. The text below keeps the numbers it was reviewed with.
**Version:** v0.84.0 (minor: two new routes, one decision)
**Builds on:** D-092 (the Pull requests page), D-100 (the PR template, the missing-code alert, bundles), v0.82.2 (the chip follows the row)
**Security lens:** applies (a new mutating back-office route that makes an outbound forge read).

## 1. The problem

Two operator complaints about the back office's Pull requests page (`/app/prs`).

### 1.1 A row says "no task code" and there is no way to make GAOS look again

v0.82.2 made the chip follow the stored row: it shows while an alerted row has no `TaskCode` and no
`BundleKey` (`dashboard/prview.go:422-424`, `prStillNoTaskCode`). The stored row changes only when the
poller reads the pull request again, and the poller stops reading:

- at once for a merged or closed row (`dashboard/fixprpoll.go:367`, `if prFinal(r.State)`);
- 90 days after it opened (`fixprpoll.go:374-377`, `pullRequestPollSeconds`);
- and reads only hourly after 7 days (`fixprpoll.go:378-381`).

A code the author writes into the body after the merge is never read. *Operator observation, one
production instance, 2026-12-04:* 12 rows carry the alert and no code; 10 merged, 2 closed.

**Wanted:** a **Re-sync** button on such a row that reads that one pull request from the forge now
and records the task code its body names.

### 1.2 Opening a row's details re-renders the whole page

Each row's link is `hx-get="{{.Href}}"`, `.Href = ui/bo/prs?…&open=<key>`
(`dashboard/templates/backoffice.html:1617`). It reaches `handleBOView` (`dashboard/handlers_bo.go:152`),
which answers the whole sheet out of band (`bo-main-oob`, `backoffice.html:170`): title, status line,
card-cap block, every table, and the drawer. The close link (`backoffice.html:1805`) does the same.
Only the drawer (`prs-drawer`, `backoffice.html:1799`) differs. The list is replaced, so it flickers,
and its scroll position and focus are lost.

**Wanted:** opening or closing a drawer swaps only the drawer. (The server still builds the page model
with `prPage`; the gain is the render, the transfer and the untouched list, not the model build.)

## 2. The change

### 2.0 Change list

| # | Path | Kind | What |
|---|---|---|---|
| 1 | `dashboard/prview.go` | modify | `prHref` suffix argument; `PRRow.DrawerHref`, `.RowKey`, `.ResyncURL`, `.CanResync`; `PRDrawer.CloseDrawerHref`, `.QuietHref`, `.Quiet`; `handlePRDrawer` |
| 2 | `dashboard/fixprpoll.go` | modify | split `pollRow` → `pollRow` + `recordRow`; `busy` map; `resyncs` window; `ResyncRow`; five error values |
| 3 | `dashboard/handlers_prs.go` | modify | `handlePRResync`, refusals through the existing `retargetFail` |
| 4 | `dashboard/main.go` | modify | two routes; `prResyncer` interface and `server.prResync`, set only when `fg != nil` |
| 5 | `dashboard/templates/backoffice.html` | modify | `prs-drawer-slot`; `bo-prs` uses it; row and close links; Re-sync forms; `#prsLive` trigger; drawer `data-key`, `is-quiet`, refresher span |
| 6 | `dashboard/static/app.js` | modify | `prsDrawerState()` called from the existing `htmx:oobAfterSwap` handler (`app.js:724`); focus after a re-sync |
| 7 | `dashboard/static/app.css` | modify | `.prs-slot{display:contents}`; the drawer's `@starting-style` skips `.is-quiet` |
| 8 | `dashboard/auth_test.go` | modify | `readOnlyGET` gains `GET /ui/bo/prs/drawer` (`auth_test.go:259-296`) |
| 9 | `dashboard/prview_test.go` | modify | TC-1037, TC-1038 |
| 10 | `dashboard/handlers_prs_test.go` | create | TC-1039, TC-1040, TC-1041 |
| 11 | `dashboard/templates/page.html` | modify | static `?v=0.84.0` |
| 12 | `pustaka/docs/product/decision-log.html` | modify | D-124 row before D-123; "Amended by D-124" on D-092 and D-100; lede "One hundred and twenty-three entries" |
| 13 | `pustaka/docs/product/qa-test-plan.html` | modify | rows TC-1037…TC-1041; five `h3`s (ids below); "one thousand and thirty-two" ×2 |
| 14 | `pustaka/docs/assets/toc/product.js` | modify | "one thousand and thirty-two" ×2; "eight hundred and eighty-five"; "One hundred and twenty-three decisions" |
| 15 | `pustaka/docs/assets/toc.js` | modify | `semver: "0.84.0"` |
| 16 | `pustaka/docs/changelog.html` | modify | v0.84.0 entry |
| 17 | `pustaka/docs/integrations/pull-requests.html` | modify | the drawer `<li>` (line 46) and the Re-sync paragraph after line 61 (texts in §3) |
| 18 | `deploy/check-workspace.sh` | modify | `:119` `880`→`885`; `:118`, `:122` "eight hundred and eighty" → "eight hundred and eighty-five"; `:133-134` → "one thousand and thirty-two"; `:135` → "One hundred and twenty-three entries" |
| 19 | `README.md` | modify | "885 Go tests", "1032 registered test cases", "Product version 0.84.0"; the dashboard/pustaka split recomputed from `grep -c '^func Test' dashboard/*_test.go` and `pustaka/*_test.go` at implementation |
| 20 | `.claude/rules/qa-test-plan.md` | modify | highest TC-1041, next TC-1042; the counts and the decision count as rows 13-14; the map row gains TC-1037…TC-1041 |

### 2.1 Drawer-only route

**Route** `GET /ui/bo/prs/drawer` (`main.go`, beside the poll route at line 749):
`handle("GET /ui/bo/prs/drawer", s.handlePRDrawer)`. Its `readOnlyGET` entry:
`"GET /ui/bo/prs/drawer": "renders the Pull requests drawer (no forge call)"`.

**Addresses.** `prHref(f PRFilter, suffix ...string)` (`prview.go:134`) takes the path suffix itself:
`path := "ui/bo/prs"; if len(suffix) > 0 { path += suffix[0] }`. The one existing caller
(`prview.go:370`, `prHref(f, "live")`) becomes `prHref(f, "/live")`. New fields:
- `PRRow.DrawerHref = prHref(<the filter of Href>, "/drawer")`, set beside `Href` at `prview.go:373`;
- `PRDrawer.CloseDrawerHref = prHref(<the filter of CloseHref>, "/drawer")`, beside `CloseHref`
  at `prview.go:414`;
- `PRDrawer.QuietHref = prHref(PRFilter{Product: f.Product, State: f.State, Kind: f.Kind, Open: drawer.Key, Page: f.Page}, "/drawer") + "&quiet=1"`,
  same place (`Open` is non-empty, so the `?` is always there).

**Handler** `handlePRDrawer` (new, `prview.go`, beside `handlePRsLive`):
1. `if !s.requireBO(w, r) { return }`; `Cache-Control: no-store`.
2. `page := s.prPage(r.Context(), r.URL.Query(), time.Now(), prViewerIsAdmin(r))`. `page.Drawer` is
   nil when `open` names no row of the products in scope (the drawer is built before the state, kind
   and page filters, `prview.go:296-298`, `326-328`, so a row on another tab still opens).
3. `page.OOB = true`. `quiet := r.URL.Query().Get("quiet") == "1"`; when quiet and a drawer exists,
   `page.Drawer.Quiet = true`.
4. The address, **only when not quiet**: `pushURL(w, r, &BOView{View: "prs", Href: prPageHref(fb)}, true)`
   where `fb` is `page.Filter` with `Open = boundValue(page.Filter.Open)` — what `address()` writes for
   the full view (`urls.go:251-254`). With `replaceOnly = true` it writes `HX-Replace-Url` only when the
   query differs from `HX-Current-URL` (`urls.go:360-380`). A quiet request writes no address header
   at all (`pushURL`'s own refresh guard is off when `replaceOnly` is true, `urls.go:364`, so the
   handler skips the call).
5. Renders `prs-drawer-slot` with `page`, 200.

**Templates** (`backoffice.html`):
```
{{define "prs-drawer-slot"}}<div id="prsDrawerSlot" class="prs-slot"{{if .OOB}} hx-swap-oob="true"{{end}}>{{with .Drawer}}{{template "prs-drawer" .}}{{end}}</div>{{end}}
```
- `bo-prs` (`backoffice.html:1563`): `{{with .Drawer}}{{template "prs-drawer" .}}{{end}}` →
  `{{template "prs-drawer-slot" .}}` (`OOB` false there, a plain element).
- `prs-drawer` (`backoffice.html:1800`):
  `<aside id="prsDrawer" class="af-drawer{{if .Quiet}} is-quiet{{end}}" … data-key="{{.Key}}"{{if not .Quiet}} data-fresh{{end}}>`
  (today `data-fresh` is unconditional), and as its **last child** a childless refresher:
  `<span hidden hx-get="{{.QuietHref}}" hx-trigger="prs-changed from:body" hx-target="#sink" hx-swap="innerHTML" hx-headers='{"X-GAOS-Refresh":"1"}'></span>`.
  The header sits on a childless element, so no other request inside the drawer inherits it (htmx 2
  inherits `hx-headers` from ancestors).
- Row link (`backoffice.html:1617`): `hx-get="{{.DrawerHref}}"`; close link (`backoffice.html:1805`):
  `hx-get="{{.CloseDrawerHref}}"`. `href` stays the page address; `hx-target="#sink" hx-swap="innerHTML"`
  stay (the answer is one out-of-band element; `#sink` receives nothing visible).
- CSS: `.prs-slot{display:contents}`, so the slot is not a grid item and `.af.has-drawer`
  (`app.css:1994`) lays out `#prsLive` and `.af-drawer` as today. `@starting-style{ .af-drawer{…} }`
  (`app.css:2000`) becomes `@starting-style{ .af-drawer:not(.is-quiet){…} }`, so a quiet re-render does
  not replay the entry animation. Dashboard classes; the docs vocabulary does not apply.

**Client** (`app.js`). In the existing `htmx:oobAfterSwap` handler (`app.js:724`), call
`prsDrawerState()` when `e.target.id` is `prsDrawerSlot` or `prsLive`. Beside the drawer block
(`app.js:726`):

```js
var prsResyncKey = null; // the row whose Re-sync was pressed, for focus after the list refreshes
document.addEventListener("submit", function (e) {
  var f = e.target.closest && e.target.closest("form.prs-resync");
  if (f) prsResyncKey = "pr:" + f.querySelector("input[name=key]").value;
}, true);
function prsDrawerState() {
  var view = document.getElementById("prsView"); if (!view) return;
  var d = document.getElementById("prsDrawer");
  view.classList.toggle("has-drawer", !!d);
  var key = d ? d.getAttribute("data-key") : "";
  view.querySelectorAll("[data-af-row]").forEach(function (a) {
    var k = a.getAttribute("data-af-row"), on = k === key;
    var tr = a.closest("tr"); if (tr) tr.classList.toggle("is-open", on);
    if (on) a.setAttribute("aria-current", "true"); else a.removeAttribute("aria-current");
    if (prsResyncKey && k === prsResyncKey && !view.contains(document.activeElement)) { a.focus(); prsResyncKey = null; }
  });
}
```

Reacting to `#prsLive` also fixes a present defect: the 30 s poll renders the list with `open`
deleted (`prview.go:516-517`), so today the open row loses its highlight every 30 s. Focus: the
existing `htmx:afterSettle` handler (`app.js:741-751`) focuses a drawer carrying `data-fresh` and
returns focus to the last clicked row when the drawer is gone; a quiet drawer has no `data-fresh`, so
a re-sync does not pull focus into it; after a re-sync from a row, focus returns to that row's link.
Esc clicks the close link (`app.js:735-739`), which now hits the drawer route. Without JavaScript the
row's `href` opens the page with the drawer rendered server-side, as today.

The Auto-fix page's drawer is not changed (§6).

### 2.2 The Re-sync button

**Decision D-124** (§3) amends D-092(1), D-092(2) and D-100(3).

**Route** `POST /products/{id}/prs/resync` (`main.go`, beside retarget at line 747):
`handle("POST /products/{id}/prs/resync", s.handlePRResync)`. One form field, `key` (the bare
`PullRequest.Key`, e.g. `p-1/loop/laundry-api#31`). No filter fields: the answer refreshes what is on
screen through an event (below), so the form carries no page state that can go stale.

**Who.** Only accounts on the auto-fix admin list (`autoFixAdmin`), as the retarget and close routes
(`handlers_prs.go:58`, `141`). Reason: a re-sync can give a merged row a `task:` bundle key, and a
complete bundle plans a test-planner card that may start unattended (D-100(4), BR-56).
`PRRow.CanResync = admin && prStillNoTaskCode(pq) && pq.Kind == PRKindReview && templateProducts()[pr.ID]`,
set where the review row is built (`prview.go:305-310`; `admin` is `prPage`'s parameter,
`prview.go:196`), before the drawer copies the row (`prview.go:328`). Both templates test `.CanResync`.

**Handler** `handlePRResync` (`handlers_prs.go`). Every refusal goes through the existing
`retargetFail(w, r, status, msg)` (`handlers_prs.go:22-27`; a generic toast helper with 24 callers,
kept as named; it renders `RenderWithChrome(w, "empty", v)`). Every status is 2xx-4xx, because htmx
swaps only `[234]..` (`page.html:16`) and a 5xx toast would be discarded. No toast carries
`err.Error()`.

| Step | Condition | Status | Toast |
|---|---|---|---|
| 1 | no session email | 401 JSON `{"error":"sign in to the back office"}` | — (as `handlers_prs.go:53-57`) |
| 2 | `!autoFixAdmin(ss.Email)` | 403 | "Only accounts on the auto-fix admin list can re-sync a pull request." |
| 3 | `s.mut(r)` is `readOnly` | 409 | "This view is a replay; nothing is written." (as `handlers_prs.go:145-149`) |
| 4 | form unreadable (`MaxBytesReader` 8 KiB) | 400 | "The form could not be read." |
| 5 | no row with that `Key` in `s.store.PullRequests(ctx, id)`, or `Kind != PRKindReview` | 404 | "No such pull request." |
| 6 | `!templateProducts()[id]` | 422 | "This product does not read the pull-request template (GAOS_PR_TEMPLATE_PRODUCTS)." |
| 7 | `!prStillNoTaskCode(row)` | 409 | "This pull request already names a task code." |
| 8 | `s.prResync == nil` | 422 | "Reading pull requests from the forge is not configured." |
| 9 | `ResyncRow` → `errResyncNoForge` | 422 | same as step 8 |
| 9 | → `ErrNotFound` | 404 | "No such pull request." |
| 9 | → `errResyncNotFollowed` | 422 | "GAOS no longer follows this repository for this product." |
| 9 | → `errResyncBusy` | 409 | "GAOS is reading this pull request right now. Try again in a moment." |
| 9 | → `errResyncRate` | 429 | "Too many re-syncs in the last minute. Try again in a minute." |
| 9 | → `errResyncReplay` | 409 | "This view is a replay; nothing is written." |
| 9 | → `errResyncStore` | 409 | "The pull request was read but could not be recorded; try again." |
| 9 | any other error (the forge read) | 424 | "The forge could not be read; try again in a minute." |

**Success**, 200: header `HX-Trigger: prs-changed`, body `RenderWithChrome(w, "empty", v)` with the toast:
- `got.TaskCode != ""` and its bundle is already planned (a card with dedup key
  `bundleCardKey(id, "task:"+code)`, `bundles.go:44`, is among `s.store.PRCards(ctx, id)`):
  "Task code found: <code>. Its bundle's test plan was already planned; this pull request is listed
  with it, not planned." (D-100's late-joiner limit.)
- `got.TaskCode != ""` otherwise: "Task code found: <code>."
- else: "The pull request still names no task code."

The code is shown as stored: `extractTaskCode` limits it to `^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`
(`prtemplate.go:31`), and `html/template` escapes it.

**What `prs-changed` refreshes.** No page state travels in the POST.
- `#prsLive` (`backoffice.html:1570`): its `hx-trigger` gains `, prs-changed from:body`; it fetches its
  own `PollURL` (`prview.go:370`), the page's current filter, as the 30 s poll does.
- The open drawer, through its refresher span (§2.1): the quiet drawer route re-renders the slot with
  no `data-fresh`, no entry animation and no address header. A closed drawer has no span.

**The poller** (`fixprpoll.go`).

*The split, behaviour unchanged for the poll.* `pollRow` keeps lines 367-409 (final-state stop,
followed check, age stop, schedule, read, back-off). After `p.mu.Unlock()` (line 410) it calls
`_, err := p.recordRow(ctx, r, gs, now)`; on `err != nil && !errors.Is(err, ErrNotFound)` it does
`p.mu.Lock(); delete(p.due, id); p.mu.Unlock()` and returns `true` (today's lines 427-431).
`recordRow(ctx, r PullRequest, gs ghPRState, now time.Time) (PullRequest, error)` holds no lock and is
lines 411-441 minus that `delete`: template read and `ApplyBundleLinks` before `AdvancePullRequest`
(BR-64's order; TC-851, `TestThePollerReadsTheTemplateOfARowItNeverPolled`, `fixprpoll_test.go:482`,
passes unchanged), then `AdvancePullRequest`, then `maybeAlert` and `maybeAlertUnknown` on the row of
`res.PullRequests` whose `Key == r.Key`. It returns that row (or `r` when absent) and the
`AdvancePullRequest` error; an `ApplyBundleLinks` error is logged and the read goes on, as today
(`fixprpoll.go:420-422`).

*One reader per row.* New `p.busy map[string]bool`, made in `newFixPRPoller` (`fixprpoll.go:162`;
`newFixPRPollerForges` builds through it). `pollRow`, under `p.mu` before its read, returns `false`
when `p.busy["row:"+r.Key]` is set, else sets it, and clears it with a `defer` that takes `p.mu`.
`ResyncRow` does the same and answers `errResyncBusy`. A poll and a re-sync therefore never read and
record the same row at once, so the unknown-code alert (`bundles.go:528-559`, whose `SetPRAlerted`
answers nil both when it sets the flag and when it was already set, `bundles.go:157-158`) cannot be
sent twice.

*`ResyncRow(ctx, productID, key, actor string, now time.Time) (PullRequest, error)`*:
1. `p.gh == nil` → `errResyncNoForge`. `p.st.Snapshot(ctx)` has `Stats.Replay` → `errResyncReplay`
   (as `Pass`, `fixprpoll.go:196-199`).
2. Load the row (`p.st.PullRequests`, match `Key`) and the master (`p.st.Master`). Row missing →
   `ErrNotFound`.
3. `owner, repo, ok := ghOwnerRepo(row.Repo)`; `!ok || !productOwns(prRepos(&m, row.Kind), owner, repo)`
   → `errResyncNotFollowed` (as `pollRow`, line 371).
4. Busy marker (above) → `errResyncBusy`.
5. **Rate**, per instance, after the busy marker is taken: under `p.mu`, drop entries older than 60 s
   from `p.resyncs []time.Time`; if 10 remain, release the marker and answer `errResyncRate`; else
   append `now`. Bound: 10 template reads a minute on the shared read token. An open row's re-sync is
   a poll read, so the bundle pass that follows may read the pull requests its body links (up to 20,
   `prtemplate.go:26`, two reads each, `bundles.go:389`, `398`) — as the next poll of that row would.
   A row the poller no longer reads (step 7) adds no links, so no follow-on read.
6. `gs, err := p.gh.pullState(ctx2, owner, repo, row.Number)` with `ctx2` a 15 s `context.WithTimeout`.
   On error: `p.logf("pull requests: re-sync of %s#%d failed: %s", row.Repo, row.Number, ghErrorClass(err))`,
   return the error. `p.fails` and `p.due` are not touched: a person's click does not reschedule the poll.
   Then `Snapshot` again: replay entered during the read → `errResyncReplay`, nothing written.
7. **A row the poller no longer reads** — `prFinal(row.State)`, or older than `pullRequestPollSeconds`
   (the same test as `fixprpoll.go:374-377`) — **records its task code only**: `t := parsePRTemplate(gs.Body); t.Links = nil`,
   then `ApplyBundleLinks(ctx, productID, key, t, now.Unix())`; its error → `errResyncStore`
   (wrapping it, logged with `%v` by the poller, never shown). No `AdvancePullRequest`: the stored state
   stays (a closed pull request reopened on the forge is not reopened here), `CheckedAt` and the 30-day
   prune clock (`pullrequests.go:271`) do not move, and no alert is weighed (both skip final rows,
   `bundles.go:493`, `529`; an open row past 90 days is not followed, so it is not alerted either).
8. **A row the poller still reads**: `got, err := p.recordRow(ctx, row, gs, now)` — exactly a poll
   read; `err` → `errResyncStore`.
9. On success: `p.logf("pull requests: re-sync of %s#%d by %s: task code %q", row.Repo, row.Number, actor, got.TaskCode)`.
   `actor` is `actorHandle(email)` = the first 8 hex characters of SHA-256 of the lower-cased address,
   computed by the handler: a stable handle an operator can reproduce from a known address, and no
   address in the log.

*What a re-sync may cause* (all of it, from `ApplyBundleLinks`, `bundles.go:73-147`; the row has no
`BundleKey` before, `prview.go:423`):
- **Code found** (either kind of row): the row gets `task:<code>` (`bundles.go:102-111`).
  - A row the poller still reads: also, every row its body links that has no key and no code adopts
    that key (`bundles.go:133-140`); with a task tracker bound, a code the tracker does not know sends
    the unknown-code alert once (a GitHub comment and a WhatsApp line, `bundles.go:546-558`) — what the
    next poll would do.
  - A row the poller no longer reads: links are cleared (step 7), so no other row moves.
  - If the bundle `task:<code>` is complete, the bundle pass plans its test-planner card once its
    newest member has been in it for `bundleGrace`, 10 minutes (`bundles.go:30`, `85`, `466-480`). If
    it is already planned, the row is listed with it and not planned (the late-joiner limit).
- **No code**: a row the poller still reads is recorded as a poll would (its links may form or join a
  bundle, `bundles.go:113-131`, as the next poll would). A row the poller no longer reads changes only
  if another row's body already links it (adoption, `bundles.go:113-123`) — the same key the linker's
  own read would have given it.
- No event (D-124(3)).

**Wiring** (`main.go:596-603`): `type prResyncer interface { ResyncRow(ctx context.Context, productID, key, actor string, now time.Time) (PullRequest, error) }`.
Inside the existing `if fg != nil {` block (`main.go:598`): `srv.prResync = poller`. Outside it the
field stays a nil interface (never a typed nil).

**The button** (`backoffice.html`), when `.CanResync`:
```
<form class="prs-resync" hx-post="{{.ResyncURL}}" hx-target="#sink" hx-swap="innerHTML">
  <input type="hidden" name="key" value="{{.RowKey}}">
  <button type="submit" class="btn btn-sm">Re-sync</button></form>
```
- in the row, after the chip (`backoffice.html:1617`);
- in the drawer, after the facts, with the line "GAOS reads this pull request again now. Use it after
  the author added the task code."
- `PRRow.RowKey` = the bare `PullRequest.Key`; `PRRow.ResyncURL = "products/" + url.PathEscape(pr.ID) + "/prs/resync"`
  (as the retarget URL, `prview.go:534`); both set at `prview.go:305-310`.
- No `hx-disabled-elt`: the busy guard (v0.72.0, `app.js:468-487`) disables a submitting form, and no
  form in the drawer inherits `X-GAOS-Refresh` (the refresher is childless), so the guard applies there too.

### 2.3 Tests

| TC | Test (file) | Asserts |
|---|---|---|
| TC-1037 | `TestThePRDrawerRouteAnswersOnlyTheDrawer` (`prview_test.go`) | `GET /ui/bo/prs/drawer?open=pr:<key>` → 200 with `id="prsDrawerSlot"`, `hx-swap-oob="true"`, `id="prsDrawer"`, `data-key="pr:<key>"`, `data-fresh`, and no `id="prsLive"`, no `id="boSheet"`; with `HX-Request` and `HX-Current-URL` on another query, `HX-Replace-Url` ends in `prs?open=pr%3A…`; `quiet=1` (with `X-GAOS-Refresh: 1`) → `is-quiet`, no `data-fresh`, no `HX-Replace-Url`; no `open` → an empty slot; signed out → 401; the page's row link carries `hx-get="ui/bo/prs/drawer?`; the refresher span is the drawer's only element with `hx-headers`. |
| TC-1038 | `TestTheResyncButtonOnlyForAdminsOnRowsWithNoTaskCode` (`prview_test.go`) | an admin sees `/prs/resync` in the row and in the drawer of an alerted row with no code; not for a row with a code; a non-admin sees it in neither. |
| TC-1039 | `TestResyncOfAMergedRowRecordsOnlyItsCode` (`handlers_prs_test.go`) | fake forge, merged alerted row whose body names `SHOP-FEATURE-00042` and links a merged sibling with no key: 200, `HX-Trigger: prs-changed`, toast "Task code found: SHOP-FEATURE-00042."; the row has the code and key `task:SHOP-FEATURE-00042`, state still `merged`, `CheckedAt` unchanged; the sibling's key is still empty; one forge read; no comment posted. |
| TC-1040 | `TestResyncOfAnOpenRowIsAPollRead` (`handlers_prs_test.go`) | open alerted row, tracker answers `unknown` for the code: the row is recorded as a poll would (state, `CheckedAt`), exactly one unknown-code comment; while a poll holds the row's busy marker a re-sync answers 409 and reads nothing; an open row older than 90 days records its code only (`CheckedAt` unchanged, no comment). |
| TC-1041 | `TestResyncRefusesWithoutAReason` (`handlers_prs_test.go`) | 401 no session; 403 non-admin; 409 replay (no forge read); 404 unknown key; 422 product not template-listed; 409 row has a code; 422 no poller; 422 poller with no forge; 422 unfollowed repository; 429 the 11th re-sync within a minute (a busy refusal does not count); 424 forge error, its body carries the toast and not the error text; every status < 500. |

`TestEveryRouteIsClassified` passes with change #8.

## 3. Decision, texts and counts

**D-124** (`decision-log.html`, new row before D-123, date 2026-12-04, anchor `d-124`):
*An auto-fix admin may ask GAOS to read one pull-request row from the forge now.* Context: the poller
never reads a merged, closed or 90-day-old row again, so a task code written after the merge is never
seen; the Pull requests page then says "no task code" for good. Decision: (1) amends D-092(1): the
page may make one forge read, on an auto-fix admin's request, for a review row that was alerted for a
missing code and still names none; opening the drawer and the list still make none. (2) amends
D-100(3): for a row the poller no longer reads, that read records the task code only (not the state,
not the links); a code found keys the row to its task's bundle as if it had been there before the
merge, except a bundle already planned (the late-joiner limit). A row the poller still reads is
recorded exactly as by a poll. (3) amends D-092(2): an admin's re-sync is attributed in the log only
(a hash of the account), not by an event; it is a cache fill that a person times. (4) At most 10 a
minute per instance; one reader per row at a time. Links: `docs/designs/pr-resync-and-drawer.md`,
TC-1037…TC-1041. The D-092 and D-100 rows gain "Amended by D-124" in their convention
(`decision-log.html:2140`).

**Docs page** `pustaka/docs/integrations/pull-requests.html`:
- line 46, the drawer `<li>` ends "… It makes no forge call; opening and closing it swaps only the drawer."
- after line 61 (end of the template paragraph), a new paragraph:
  "<p>An auto-fix admin sees <em>Re-sync</em> on a row that still shows <em>no task code</em>, in the
  row and in its drawer. It reads that one pull request from the forge now and records the task code
  its body names; for a merged, closed or 90-day-old pull request only the code is recorded. At most ten
  re-syncs a minute (<a href="../product/decision-log.html#d-124">D-124</a>).</p>"

**Register** `qa-test-plan.html`: rows after TC-1036; `h3` ids `go-pr-drawer-route`,
`go-pr-resync-button`, `go-pr-resync-final`, `go-pr-resync-open`, `go-pr-resync-refusals`, under
`#implemented`, each quoting its test's `t.Fatalf` texts.

Counts from `main` at v0.83.1 (`check-workspace.sh:118-119,133-135`):
- register rows 1027 + 5 = **1032** ("one thousand and thirty-two"); highest TC-1041, next TC-1042
  (1041 − 9 reserved = 1032);
- Go tests 880 + 5 = **885** ("eight hundred and eighty-five");
- decisions 122 + 1 = **123** ("One hundred and twenty-three").

## 4. Phases

| Phase | Content | Exit |
|---|---|---|
| P1 | drawer route, slot, links, refresher, JS, CSS, `auth_test.go`, TC-1037 | `cd dashboard && go test -run 'TestThePRDrawer|TestEveryRouteIsClassified|TestPRView' .` ok |
| P2 | `pollRow`/`recordRow` split, `busy` | `cd dashboard && go test .` ok with no existing test changed |
| P3 | `ResyncRow`, handler, wiring, button, TC-1038…TC-1041 | `cd dashboard && go vet ./... && go test ./...` ok |
| P4 | D-124, docs page, counts, version | `cd pustaka && go run . check ./docs && go test ./...` ok; `./deploy/check-workspace.sh` 0 FAIL; `./deploy/check-stacks.sh` ok |

## 5. Alternatives rejected

- **Clear the alert flag when a code appears.** The flag exists so the alert is never sent twice
  (D-100(6)); a body that loses its code again would re-alert.
- **One Re-sync button for the whole page.** Up to ten forge reads per click for rows the poller reads
  anyway.
- **Let the poller keep reading final rows.** Every merged row read hourly for a rare late edit.
- **`hx-select` on the existing full response.** The full response's root elements are
  `hx-swap-oob` (`bo-main-oob`, `backoffice.html:170`), which htmx swaps whatever `hx-select` says.
- **Rebuild the list and drawer in the POST from posted filter fields.** The fields go stale once the
  drawer opens without re-rendering the list; an event lets each element refresh from its own address.
- **Any signed-in account may re-sync.** A final-row re-sync can lead to an unattended agent card.
- **An event per re-sync, or the actor on the row.** BR-05's catalog is closed and a schema field for
  a rare admin action costs more than the log line; D-124(3) records the exception.

## 6. Non-goals

- The Auto-fix page's drawer keeps its full-sheet behaviour.
- No re-sync for rows that name a code, QA-tool rows, or fix pull requests.
- No change to the alerts, the bundle rules, the poll cadence, or a final row's state.
- No event type.

## 7. Verification

The P4 commands. In a browser, signed in as an admin:
1. Open and close several drawers: the Network tab shows only `ui/bo/prs/drawer`; the table keeps its
   scroll; the address follows; Esc closes.
2. Open a drawer and wait 35 s: the row stays highlighted after the poll.
3. Re-sync a row with no code: only the list (and the open drawer, without re-animating) refresh; the
   toast says the result; focus returns to the row's link.

## 8. Triage

One row per finding, with the reviewer's own severity. C = comprehension, Z = zoom-out, K = critic,
R = readiness, S = security.

### Round 1

| # | Lens | Finding | Severity | Disposition | Where |
|---|---|---|---|---|---|
| 1 | R | Row form's `open` goes stale | Blocker | PROPOSE FIX | no filter fields; `prs-changed` |
| 2 | K | Contradicts D-092(1), "no decision" | Blocker | PROPOSE FIX | D-124 |
| 3 | S | SEC-1 final-row re-sync → unattended card, any account | High | PROPOSE FIX (closed: admin-only, D-124) | §2.2 Who |
| 4 | S | SEC-2 writes during replay | Medium | PROPOSE FIX | handler step 3, `ResyncRow` 1 and 6 |
| 5 | S | SEC-3 no global rate bound | Medium | PROPOSE FIX | step 5 |
| 6 | S | SEC-4 open-row outbound alert unstated | Low | PROPOSE FIX | "What a re-sync may cause", TC-1040 |
| 7 | S | SEC-5 poll/re-sync race records older read | Low | PROPOSE FIX | `busy` |
| 8 | S | SEC-6 error text could reach log/toast | Low | PROPOSE FIX | `ghErrorClass`; fixed toasts |
| 9 | Z | Re-sync rebuilds list from unholdable filter fields | Major | PROPOSE FIX | `prs-changed` |
| 10 | Z | Merged-row card needs a decision; prune clock | Major | PROPOSE FIX | D-124; step 7 |
| 11 | Z | `hx-select` rejected for a shared cost | Nit | PROPOSE FIX | §5 |
| 12 | Z | `HX-Replace-Url` hand-written | Nit | PROPOSE FIX | `pushURL` |
| 13 | Z | `prDrawerHref` string surgery | Nit | PROPOSE FIX | `prHref` suffix |
| 14 | Z | per-row cooldown speculative | Nit | PROPOSE FIX | dropped; per-instance window |
| 15 | Z | `recordRow` not verbatim | Nit | PROPOSE FIX | split spelled out |
| 16 | Z | non-template product misleading toast | Nit | PROPOSE FIX | step 6, `CanResync` |
| 17 | Z | count files not named | Nit | PROPOSE FIX | §2.0 |
| 18 | Z | second `oobAfterSwap` listener | Nit | PROPOSE FIX | existing handler |
| 19 | Z | unanchored production figure | Nit | PROPOSE FIX | labelled observation |
| 20 | C | 5xx toasts never shown | Major | PROPOSE FIX | all 4xx |
| 21 | C | `recordRow` verbatim vs back-off | Major | PROPOSE FIX | split |
| 22 | C | `prResync` non-nil without forge | Major | PROPOSE FIX | wiring, `errResyncNoForge` |
| 23 | C | form omits `product` | Major | PROPOSE FIX | no filter fields |
| 24 | C | `open` ambiguous and stale | Major | PROPOSE FIX | no filter fields |
| 25 | C | final row can be reopened | Major | PROPOSE FIX | step 7 |
| 26 | C | access rationale contradicts side effect | Major | PROPOSE FIX | admin-only |
| 27 | C | `pushURL` partly re-implemented | Nit | PROPOSE FIX | `pushURL` |
| 28 | C | "Drawer nil" wording | Nit | PROPOSE FIX | §2.1 step 2 |
| 29 | C | bundle grace ignored | Nit | PROPOSE FIX | 10 minutes stated |
| 30 | C | TC-851 test misnamed | Nit | PROPOSE FIX | named |
| 31 | C | count locations unreadable | Nit | PROPOSE FIX | §2.0 |
| 32 | C | focus after re-sync | Nit | PROPOSE FIX | quiet drawer; row focus |
| 33 | C | non-template toast | Nit | PROPOSE FIX | step 6 |
| 34 | R | form drops `product` | Major | PROPOSE FIX | no filter fields |
| 35 | R | drawer form empty filter | Major | PROPOSE FIX | no filter fields |
| 36 | R | 502/503 toasts | Major | PROPOSE FIX | 4xx |
| 37 | R | `prResync` non-nil | Major | PROPOSE FIX | wiring |
| 38 | R | `recordRow` contract | Major | PROPOSE FIX | split, `errResyncStore` |
| 39 | R | `readOnlyGET` breaks | Major | PROPOSE FIX | row 8 |
| 40 | R | count files wrong | Major | PROPOSE FIX | §2.0 |
| 41 | R | no change list | Major | PROPOSE FIX | §2.0 |
| 42 | R | no phases | Major | PROPOSE FIX | §4 |
| 43 | R | conflicts with D-092 | Major | PROPOSE FIX | D-124 |
| 44 | R | test misnamed | Nit | PROPOSE FIX | named |
| 45 | R | `resyncAt` never pruned | Nit | PROPOSE FIX | window pruned each call |
| 46 | R | hand-rolled `HX-Replace-Url` | Nit | PROPOSE FIX | `pushURL` |
| 47 | R | focus into drawer | Nit | PROPOSE FIX | quiet |
| 48 | R | refusal helper, log owner unnamed | Nit | PROPOSE FIX | `retargetFail`; poller logs |
| 49 | R | final-row side effects unstated | Nit | PROPOSE FIX | step 7 |
| 50 | R | JS unverified | Nit | PROPOSE FIX | §7 step 2; TC-1037 |
| 51 | R | docs page not updated | Nit | PROPOSE FIX | row 17 |
| 52 | K | D-092(1) contradicted | Blocker | PROPOSE FIX | D-124 |
| 53 | K | replay writes | Major | PROPOSE FIX | replay checks |
| 54 | K | double unknown-code alert | Major | PROPOSE FIX | `busy` |
| 55 | K | no actor recorded | Major | PROPOSE FIX | hashed actor in log; D-124(3) amends D-092(2) |
| 56 | K | form omits `product` | Major | PROPOSE FIX | no filter fields |
| 57 | K | stale `open`; drawer form | Major | PROPOSE FIX | no filter fields |
| 58 | K | 5xx toasts | Major | PROPOSE FIX | 4xx |
| 59 | K | `prResync` non-nil, panic | Major | PROPOSE FIX | wiring |
| 60 | K | closed row reopened | Major | PROPOSE FIX | step 7 |
| 61 | K | counts miss register and ToC | Major | PROPOSE FIX | §2.0 |
| 62 | K | drawer route builds whole model | Nit | PROPOSE FIX | §1.2 reworded |
| 63 | K | drawer-nil wording | Nit | PROPOSE FIX | §2.1 |
| 64 | K | `pushURL` | Nit | PROPOSE FIX | §2.1 |
| 65 | K | `readOnlyGET` | Nit | PROPOSE FIX | row 8 |
| 66 | K | late joiner overstated | Nit | PROPOSE FIX | toast branch |
| 67 | K | smaller gaps (template gate, prune, map, 429 text, focus, `hx-disabled-elt`, `PathEscape`) | Nit | PROPOSE FIX | throughout |
| 68 | K | unanchored §1.1 figure, 90-day stop | Nit | PROPOSE FIX | §1.1 |
| 69 | K | security lens not flagged | Nit | PROPOSE FIX | header |

### Round 2

| # | Lens | Finding | Severity | Disposition | Where |
|---|---|---|---|---|---|
| 70 | R | D-123, v0.83.0, TC-1035/1036 already used on `main` | Blocker | PROPOSE FIX | rebased; D-124, TC-1037…1041, v0.84.0, counts from `main` |
| 71 | R | `pushURL(…, true)` does not honour `X-GAOS-Refresh` | Major | PROPOSE FIX | quiet requests skip `pushURL`; TC-1037 |
| 72 | R | `$.Admin` inside `prs-drawer` | Major | PROPOSE FIX | `PRRow.CanResync` |
| 73 | R | new fields missing, `QuietHref` undecided | Nit | PROPOSE FIX | row 1; expression in §2.1 |
| 74 | R | store errors map to the forge toast | Nit | PROPOSE FIX | `ErrNotFound` 404; `errResyncStore` 409 |
| 75 | R | phase commands do not run | Nit | PROPOSE FIX | §4 |
| 76 | R | forward strings unstated | Nit | PROPOSE FIX | §2.0 rows 17-19, §3 |
| 77 | R | linked-row adoption omitted | Nit | PROPOSE FIX | "What a re-sync may cause" |
| 78 | R | focus after a row re-sync | Nit | PROPOSE FIX | `prsResyncKey` |
| 79 | K | identifiers used on `main` | Blocker | PROPOSE FIX | as 70 |
| 80 | K | `X-GAOS-Refresh` with `replaceOnly` | Major | PROPOSE FIX | as 71 |
| 81 | K | `hx-headers` inherited inside the drawer | Major | PROPOSE FIX | childless refresher span; TC-1037 |
| 82 | K | `$.Admin` in drawer | Major | PROPOSE FIX | as 72 |
| 83 | K | open row past 90 days not "a poll read" | Major | PROPOSE FIX | step 7 covers it; TC-1040 |
| 84 | K | final-row links pull in rows | Major | PROPOSE FIX | step 7 clears links; TC-1039 |
| 85 | K | §8 changed severities, merged rows | Major | PROPOSE FIX | this table |
| 86 | K | `ErrNotFound` → 424 | Nit | PROPOSE FIX | 404 |
| 87 | K | busy refusal spends a rate slot | Nit | PROPOSE FIX | rate after busy |
| 88 | K | `ApplyBundleLinks` failure on final path | Nit | PROPOSE FIX | `errResyncStore` |
| 89 | K | quiet refresh replays animation | Nit | PROPOSE FIX | `.is-quiet` |
| 90 | K | focus to `<body>` | Nit | PROPOSE FIX | `prsResyncKey` |
| 91 | K | two anchors off | Nit | PROPOSE FIX | `prview.go:134`, `:196` |
| 92 | S | SEC-1 links-only final row forms a bundle; toast wrong | Medium | PROPOSE FIX | links cleared; citation fixed |
| 93 | S | SEC-2 operator decision only in stdout; D-092(2) misread | Medium | PROPOSE FIX | D-124(3) amends D-092(2) explicitly |
| 94 | S | SEC-3 replay checked once before a 15 s read | Low | PROPOSE FIX | second check, step 6 |
| 95 | S | SEC-4 email in a log line | Low | PROPOSE FIX | `actorHandle` hash |
| 96 | S | SEC-5 follow-on reads outside the cap | Low | PROPOSE FIX | bound restated; none for unread rows |

No finding is CONTESTED, ESCALATED or DECLINED. Round 1's High (row 3) is closed by the admin gate
and D-124; round 2 raised no High.
