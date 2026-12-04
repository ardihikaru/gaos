# critic lens, round 1 — docs/designs/pr-resync-and-drawer.md

# Goldfish review: `pr-resync-and-drawer.md` (round 1)

**What the design proposes.** Two changes to the Pull requests page:
1. A new drawer-only route, `GET /ui/bo/prs/drawer`, so opening or closing a row swaps only the drawer instead of the whole sheet.
2. A Re-sync button on rows that still name no task code. It sends `POST /products/{id}/prs/resync`, which runs a new poller method (`ResyncRow`). That method reads the pull request from the forge once, bypassing the poller's final-state, age and schedule stops, and records the result through a `recordRow` split out of `pollRow`.

**Strongest counter-argument.** The design says the re-sync is "an operator-triggered poll read" and that "no product rule changes". Neither holds:
- D-092 decided that the page and its drawer make no GitHub call.
- D-092 also decided that every operator decision emits an event.
- The poller is the only writer of rows today. A second, concurrent writer that ignores replay and is not serialised with the poll is a new mechanism, not a poll read.
- The drawer route also still builds the whole page model, so the "server builds the whole page for a panel" half of §1.2 is not fixed.

**Anchors that check out:**
- `prview.go:193, 373, 422, 511-521`
- `fixprpoll.go:366-443`
- `main.go:596-597, 747-749`
- `urls.go:231, 251-254`
- `handlers_prs.go:53-57`
- `auth.go:612`
- `backoffice.html:170, 1563, 1617, 1799-1805`
- `app.js:726-751`
- `app.css:1994`
- `bundles.go:99-110, 469, 492-493, 529`
- `render.go:107`
- `chrome.html:59`

The highlight defect in §2.1 is real: `prview.go:517` deletes `open`, and the poll then renders no `is-open`. TC numbering also checks out: the register's highest id is TC-1034 (`qa-test-plan.html:1116`), and 1029 rows + 9 reserved = 1038.

---

### The design contradicts D-092(1) and still claims "no decision-log entry" - Severity: Blocker
- Affected scope: §2.2 (the button, the drawer form), §3 "No decision-log entry: no product rule changes"
- Finding and rationale: D-092 decision (1) says "the page and its drawer make no GitHub call" (`pustaka/docs/product/decision-log.html:1997`). The code repeats it (`dashboard/prview.go:15`: "Nothing here calls GitHub … this view only reads"), and so does the published page (`pustaka/docs/integrations/pull-requests.html:46-47`: "It makes no GitHub call", "Kept fresh by the poller, not by the page … without touching GitHub"). Re-sync puts a forge read behind a button on the page and in the drawer. That changes a recorded decision, and the design says no decision changes. The rubric treats a design that contradicts a register as wrong however well it reads.
- Recommendation: Add a decision entry that amends D-092(1) (and D-100(3) if needed). It should say who may trigger the read, how often, that final rows may be read on request, and the residual risk. Add `pustaka/docs/integrations/pull-requests.html` to the change list (lines 46-47, plus a short "Re-sync" paragraph). Update §3's counts: the decision count prose check is at `deploy/check-workspace.sh:135`.

### The re-sync writes during replay (BR-20) - Severity: Major
- Affected scope: §2.2 `ResyncRow`, steps 1-5
- Finding and rationale: `ResyncRow` writes through `p.st`, the raw store (`fixprpoll.go:109`, wired at `main.go:596`), not through `s.mut(r)`. The poller protects itself by returning at the top of `Pass` when `Snapshot().Stats.Replay` is set (`fixprpoll.go:196-199`). `recordRow` has no such check, and the handler never calls `s.mut(r)`. BR-20 (`brd.html:1266`) and `main.go:150-169` say a mutating route must use the read-only handle. `handleCloseFixPR` refuses replay explicitly (`handlers_prs.go:145-149`). While the floor is parked in the past, a re-sync would write `TaskCode`, `BundleKey`, `CheckedAt` and could post an alert.
- Recommendation: In the handler, refuse when `s.mut(r)` is a `readOnly` (409, "This view is a replay; nothing is written."), as `handlers_prs.go:146` does. Also guard inside `ResyncRow` the same way `Pass` does. Add the case to TC-1038.

### A re-sync racing the poll sends the unknown-code alert twice (D-100(6)) - Severity: Major
- Affected scope: §2.2 "Same: … the two alerts", the cooldown in step 3
- Finding and rationale: The cooldown only keeps two clicks apart. It does not keep a click apart from `pollRow` on the same open row, and the design does not address that race. `maybeAlertUnknown` passes for a row whose `Alerted` is `no-task-code` (`bundles.go:529-531`). `SetPRAlerted` returns `nil` both when it sets the flag and when the flag is already set (`bundles.go:157-158`), so two concurrent readers both go on to `postReview` and `NotifyPR` (`bundles.go:546-558`). Today a single poll goroutine makes this impossible. Re-sync adds a second writer, and the result is a duplicate GitHub comment and WhatsApp line, which D-100(6) forbids ("recorded first and never repeated", `decision-log.html:2140`). TC-1037 only covers a merged row, where both alerts are skipped.
- Recommendation: Serialise per row. For example, `ResyncRow` marks `p.due["row:"+key]` as in flight under `p.mu`, and `pollRow` skips a row that is in flight. Alternatively, make `SetPRAlerted` report whether it changed the row and send only on a change. Add a test: an open alerted row whose body names an unknown code, re-synced while a poll reads it, posts one comment.

### The re-sync records no actor (D-092(2), OQ-37) - Severity: Major
- Affected scope: §2.2 "Who may press it", §3 "No event type"
- Finding and rationale: D-092(2) says a cache fill emits no event, but "every decision of an operator emits one" (`decision-log.html:1998-1999`). OQ-37 records that today "every change names its alias" (`open-questions.html:123`). Here any signed-in account triggers a write that can give a row a `task:` bundle key and, after `bundleGrace`, plan a test-planner card (§2.2, last bullet). Nothing records who pressed the button: no event, and no log line that names the alias.
- Recommendation: Either argue in a decision entry that a re-sync is a cache fill and not a decision, and log the actor's alias with the row key, or emit an event (BR-05 would then need a schema change). State the choice in §3.

### The form omits `product`, so a re-sync drops the product filter - Severity: Major
- Affected scope: §2.2 route paragraph ("page filter fields `state`, `kind`, `page`, `open`"), and step 6
- Finding and rationale: The page filter includes `product` (`prview.go:204-206`; the design's own §2.1 lists it). The re-sync response rebuilds `#prsLive` from the posted fields. Without `product` it lists every product, the filter select resets to "Every product", and the new `hx-get` poll URL (`backoffice.html:1570`, `PollURL` from `prview.go:370`) loses the product too. The address bar still says `?product=…`.
- Recommendation: Post `product` as well. In TC-1037, assert that the answered `#prsLive` keeps the product filter and poll URL.

### The rows' hidden `open` field goes stale once the drawer is opened without re-rendering the list - Severity: Major
- Affected scope: §2.2 the button (`PRRow.Filter` copied "where the page's rows get their `Href` (`prview.go:373`)"), and §2.1
- Finding and rationale: The two halves of this design undo each other:
  - After §2.1, opening a drawer no longer re-renders the rows. Each row's hidden `open` keeps whatever was open when the list was last rendered.
  - After any 30 s poll it is empty, because the poll deletes `open` (`prview.go:517`). Pressing Re-sync on a row then closes the open drawer or swaps in a different one.
  - The drawer's own form is worse. `PRDrawer` embeds the `PRRow` copied at `prview.go:298`/`328`, before line 373 runs, so its `Filter` is zero. Pressing Re-sync inside the drawer posts empty `state`, `kind`, `page` and `open`. The response resets to the Open tab, page 1, and closes the drawer. On a merged row the row then disappears from view.
- Recommendation: Do not render `open` into the row forms. Have the response's drawer slot be driven by the drawer actually on screen: a client-side `hx-vals` that reads `#prsDrawer[data-key]`, or an `hx-include` of a hidden input inside the drawer slot. Set the drawer's filter explicitly, for example in `prview.go:413-416` next to `CloseHref`. Add tests that re-sync from the drawer keeps the drawer open and keeps the tab and page.

### The 502 and 503 toasts are never shown - Severity: Major
- Affected scope: §2.2 steps 4-5 (503 "not configured", 502 "cannot be reached")
- Finding and rationale: htmx is configured to swap only 2xx-4xx responses. 5xx is `"swap":false,"error":true` (`dashboard/templates/page.html:16`). The toast in those bodies is never applied, so the operator sees the spinner stop and nothing else. The design copies the retarget route's 502 (`handlers_prs.go:108`), which has the same latent problem.
- Recommendation: Answer with a 4xx (for example 422 for "not configured", and 424 or 409 for "cannot be reached"), or show the toast from the `htmx:responseError` listener. Assert in TC-1038 that the body carries the toast.

### `prResync` is non-nil when no forge is configured, and `ResyncRow` panics on a nil `gh` - Severity: Major
- Affected scope: §2.2 "Wiring", step 4 of `ResyncRow`, TC-1038 "no poller → 503"
- Finding and rationale: `srv.prResync = poller` sits "next to `srv.fixPoll = poller`" (`main.go:596-597`). That assignment is unconditional: the poller exists whenever the store has `SetPRHooks`. `p.gh` is nil when `fg == nil` (`fixprpoll.go:153-159`), and `Pass` checks for that (`fixprpoll.go:211`). The design's "nil when the forge reader is off" therefore does not follow from its own wiring. `ResyncRow` would call `p.gh.pullState` on a nil interface. The 503 branch never fires, and the request panics.
- Recommendation: Set `srv.prResync` only when `fg != nil`, or return a sentinel `errResyncNoForge` from `ResyncRow` when `p.gh == nil` and map it to the "not configured" toast. Test both cases: no poller, and a poller with no forge.

### A re-sync can move a closed row back to open, and the design does not address it - Severity: Major
- Affected scope: §2.2 "Differs: no final-state stop", §2.2 "`pollRow` … behaviour unchanged"
- Finding and rationale: `AdvancePullRequest` sets `State` from whatever the forge says (`pullrequests.go:224-226`). It handles only the non-final→final edge and leaves `FinalAt` set (`pullrequests.go:241-242`). The poller never reads final rows, so final→open has never happened. A re-sync of a closed pull request that was reopened on GitHub now produces it: the row returns to the Open tab, keeps a stale `FinalAt`, rejoins the poll, and turns a complete bundle (`bundleComplete`, `bundles.go:466-480`) incomplete again. The design talks only about merged rows.
- Recommendation: Decide the rule and write it down. Either accept reopen, and say that `FinalAt` is cleared and what happens to the bundle and the cap, or keep a final row's `State` on re-sync and record only the template fields. Add a test for a reopened closed row.

### The count update misses the published register and the ToC - Severity: Major
- Affected scope: §3 "Every place in `.claude/rules/qa-test-plan.md` §3, `deploy/check-workspace.sh` … and `README.md`"
- Finding and rationale: The four TC rows go into `pustaka/docs/product/qa-test-plan.html`, which is the file `check-workspace.sh:109-110` counts. The prose counts are checked in `qa-test-plan.html` and `pustaka/docs/assets/toc/product.js` (`check-workspace.sh:118, 133-134`). Neither file is in the change list, so `check-workspace.sh` fails as the design is written. "`product.semver`" names no file (the semver is read from `pustaka/docs/assets/toc.js`, `check-workspace.sh:142`), and the changelog file (`pustaka/docs/changelog.html`) is not named either.
- Recommendation: List every file: `qa-test-plan.html` (4 rows and the case-count prose), `toc/product.js` (cases and Go tests), `toc.js` (semver), `changelog.html`, `README.md`, `check-workspace.sh:118-122, 133-134`, and the decision-count line at `:135` once the D-entry from the Blocker is added.

### The drawer route still builds the whole page model - Severity: Nit
- Affected scope: §1.2 ("the server builds the whole page for a panel"), §2.1 step 3, §4 (`hx-select` rejected because "the server still builds … the whole sheet")
- Finding and rationale: `handlePRDrawer` calls `s.prPage`. For every product, that reads fix PRs, rows, defects, cards, auto-fix settings, the master and the cap (`prview.go:225-237`), which is the same model work the full view does. The route fixes the flicker, scroll and focus problems and the bytes sent. It does not fix the server-side build that §1.2 names, and the reason given for rejecting `hx-select` partly applies to the chosen design as well.
- Recommendation: Either reword §1.2 and §4 to say the gain is the render and the transfer, or add a narrow builder that loads only the product named by `open`.

### "`page.Drawer` is nil when `open` names no listed row" is inaccurate - Severity: Nit
- Affected scope: §2.1 step 3
- Finding and rationale: The drawer is built from `all`, before the state, kind and page filters and slicing (`prview.go:296-299, 326-329`). A row that is filtered out or on another page still gets a drawer.
- Recommendation: Say "no row of the products in scope".

### The address logic is re-implemented instead of reusing `pushURL` - Severity: Nit
- Affected scope: §2.1 step 4
- Finding and rationale: `pushURL` (`urls.go:360-380`) holds the rules the back office applies to every address: no move for an `X-GAOS-Refresh` request, and replace only when the query differs. The design hand-writes a subset.
- Recommendation: Call `pushURL` with a `BOView{View:"prs", Href: …}` built as `address()` builds it.

### New GET route is missing from the `readOnlyGET` table - Severity: Nit
- Affected scope: §2.3, the change list
- Finding and rationale: `TestEveryRouteIsClassified` fails for any GET route not listed in `dashboard/auth_test.go:259-296`.
- Recommendation: Add `"GET /ui/bo/prs/drawer": "renders the Pull requests drawer (no GitHub call)"` to the change list.

### A late joiner to an already-planned bundle is not "the same thing" as writing the code before the merge - Severity: Nit
- Affected scope: §2.2 "This is the same thing that would have happened…"
- Finding and rationale: If `task:<code>` is already planned, the row joins it, but `bundlePass` skips it (`bundles.go:432-438`). That is D-100's accepted limit, "a pull request that joins after the plan is shown, not planned" (`decision-log.html:2140`). Had the code been there before the merge, the row would have been in the plan. The toast "Task code found" suggests more than happens.
- Recommendation: State the limit, and give the toast its own text when the bundle is already planned.

### Smaller gaps in the re-sync path - Severity: Nit
- Affected scope: §2.2
- Finding and rationale:
  - **Template gate.** `recordRow` parses the body only when the product is in `GAOS_PR_TEMPLATE_PRODUCTS` (`fixprpoll.go:417`). Otherwise the toast says "still names no task code" without the body having been read.
  - **Prune clock.** A re-sync sets `CheckedAt` on a final row, which restarts its 30-day prune clock (`pullrequests.go:271`). This is not mentioned.
  - **Unbounded map.** `resyncAt` is never pruned.
  - **Misleading toast.** The 429 text says "read less than 30 seconds ago", but a poll read does not count toward the cooldown.
  - **Focus jump.** The re-sync's drawer slot renders `data-fresh`, so focus jumps into the drawer even when the button was pressed in the row (`app.js:744`).
  - **Redundant guard.** `hx-disabled-elt` duplicates the busy guard (`app.js:468-487`).
  - **Unescaped path.** `products/{{.ProductID}}` skips the `url.PathEscape` the retarget URL uses (`prview.go:534`).
- Recommendation: Refuse, or use a different toast, when the template gate is off. Note the prune extension. Prune `resyncAt` entries older than 30 s. Reword the 429 toast. Render no `data-fresh` in the re-sync response. Drop `hx-disabled-elt`. Build the post URL in Go with `PathEscape`.

### Unanchored and incomplete claims in §1.1 - Severity: Nit
- Affected scope: §1.1
- Finding and rationale: "12 rows … 10 merged, 2 closed" has no anchor and is not labelled as an assumption (rule 2). The cadence bullet leaves out the 90-day stop (`fixprpoll.go:374-377`), which §2.2 relies on.
- Recommendation: Label the figure as an observation from one instance, and add the 90-day stop to §1.1.

### The design does not flag that the security lens is required - Severity: Nit
- Affected scope: header, §2.2 "Who may press it"
- Finding and rationale: The design adds a back-office mutating route that makes an outbound forge call. Both trigger `gaos-goldfish-security` (`docs/rules/gaos-design-review.md:96-99`).
- Recommendation: Say that the security review applies, and list the open-to-every-account choice as a residual risk next to OQ-37.

**Sections that hold up:** the `pollRow`/`recordRow` split keeps BR-64's order (`fixprpoll.go:411-425`), and the alternatives section is real.

Counts: B=1 M=9 N=8

Files referenced:
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos-pr-resync-b/docs/designs/pr-resync-and-drawer.md
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos-pr-resync-b/pustaka/docs/product/decision-log.html
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos-pr-resync-b/pustaka/docs/integrations/pull-requests.html
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos-pr-resync-b/dashboard/fixprpoll.go
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos-pr-resync-b/dashboard/bundles.go
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos-pr-resync-b/dashboard/prview.go
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos-pr-resync-b/dashboard/templates/page.html
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos-pr-resync-b/dashboard/auth_test.go
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos-pr-resync-b/deploy/check-workspace.sh
