# zoomout lens, round 1 — docs/designs/pr-resync-and-drawer.md

# Goldfish review (Skeptical Architect): `pr-resync-and-drawer.md`, round 1

**Document:** `/home/ardi/devel/projects/ardihikaru/my-projects/gaos-pr-resync-b/docs/designs/pr-resync-and-drawer.md`

**Paraphrase.** The design fixes two problems on the back office's Pull requests page.

- **The drawer.** Today, opening or closing a row's drawer re-renders the whole sheet. The design adds a drawer-only GET route that answers one out-of-band slot, plus a small JS listener that moves the row highlight.
- **Re-sync.** Rows flagged "no task code" are never read again once merged or closed. The design adds a POST route that reads one pull request from the forge now and records it through the same path as the poll. To do that it splits `pollRow` into a schedule half and a `recordRow` half.

**Checks that hold against the code.**
- The line anchors are correct: `prStillNoTaskCode` at `prview.go:422`, `pollRow` at `fixprpoll.go:366-444`, `handlePRsLive` at `prview.go:511-521`, the routes at `main.go:747-749`, the drawer code at `app.js:726-751`, and `boundValue` and the prs address at `urls.go:231` and `urls.go:251-254`.
- The alert-skip claims are correct (`bundles.go:492-493`, `bundles.go:529`).
- The counts add up. The register's highest id is TC-1034 (`qa-test-plan.html:1116`) and 9 ids are reserved (`check-workspace.sh:108`). That gives 1025 rows; with TC-1035 to TC-1038 it becomes 1029 = 1038 − 9. Go tests go from 878 to 878 + 4 = 882. Both match §3.
- Taking the drawer out of the full-page response is sound. It is the right level: one route, one slot, the same builder (`prPage`).

---

### The Re-sync answer rebuilds the list from filter fields the form cannot hold correctly - Severity: Major
- Affected scope: §2.2 "Form fields", step 6, "The button" (`PRRow.Filter`, `PRRow.RowKey`, `PRResyncView`, `View.PRResync`, template `prs-resync`)
- Simplicity rationale: To rebuild `#prsLive` and the drawer from the POST, the design adds hidden filter inputs, a `PRRow.Filter` copy, a new `View` field, a new struct and a new template. The data behind them is wrong in three cases.
  - **Stale `open` on rows.** `PRRow.Filter` is copied at `prview.go:373` from the filter the list was last rendered with. §2.1 makes opening a drawer stop re-rendering the list, and the 30 s poll deletes `open` (`prview.go:517`). So a row's hidden `open` is either empty or names a drawer opened earlier. Pressing Re-sync on a row while another drawer is open will close that drawer or swap in the wrong one.
  - **Empty filter on the drawer's form.** The drawer is copied from `row` at `prview.go:327-328`, before line 373 runs, and `PRDrawer` embeds `PRRow` by value (`prview.go:82-83`). So `.Filter` on the drawer is the zero value. Pressing Re-sync from the drawer would send the list back to the defaults (open tab, every product, page 1).
  - **No `product` field.** The form field list (`state, kind, page, open`) leaves out `product`, so a list filtered by product loses that filter.
- Recommendation: Have the handler answer only the toast, as `retargetFail` already does with `RenderWithChrome(w, "empty", v)` (`handlers_prs.go:22-27`), plus a response header `HX-Trigger: prs-changed`.
  - Add `prs-changed from:body` to `#prsLive`'s existing `hx-trigger` (`backoffice.html:1570`). The poll's own `PollURL` already carries the right filter.
  - Give the drawer slot `hx-get="{{.DrawerHref}}" hx-trigger="prs-changed from:body"`, using the new drawer route.
  - This removes the hidden filter inputs, `PRRow.Filter`, `PRResyncView`, `View.PRResync` and the `prs-resync` template, and it fixes the stale state by construction. The cost is two small GETs after a rare click.

### Re-syncing a merged row can now start an unattended test-planner card, but §3 records no decision - Severity: Major
- Affected scope: §2.2 "Differs" (a merged row's bundle "may plan its test-planner card"); §3 "No decision-log entry … No BRD change"
- Simplicity rationale: Under D-100 (`decision-log.html:2140`), the poller is the source of truth, a merged row is never read again, and test-planner cards start unattended under a cap of two open per product. Today, nothing can give a final row a `task:` bundle key after it merges. The design itself calls this new behaviour "the reason to re-sync at all": any back-office account's click can now cause an agent card on a pull request merged long ago. Re-sync also refreshes `CheckedAt` on a final row (`pullrequests.go:239`), and pruning keys off that field (`pullrequests.go:271`), so a re-synced row is kept longer. Calling this "an operator-triggered poll read" understates both effects.
- Recommendation: Add a short decision-log amendment to D-100 saying that a person may re-read a final review row and that this may complete a bundle. Mention the prune-window side effect in §2.2. Alternatively, state as a non-goal that a re-synced final row never plans a bundle; that is smaller, but it defeats the purpose.

### The rejected `hx-select` alternative is dismissed for a cost the chosen design also pays - Severity: Nit
- Affected scope: §4, fourth bullet; §1.2 "the server builds the whole page for a panel"
- Simplicity rationale: `handlePRDrawer` step 3 calls the full `prPage` builder, which reads products, fix PRs, rows and cards. So the new route still builds the whole page and only sends less of it. The stated reason ("the server still builds … the whole sheet") applies equally to the chosen design. The real reason `hx-select` fails is that the full response's root is `hx-swap-oob` (`bo-main-oob`, `backoffice.html:170`), and htmx swaps it regardless of `hx-select`.
- Recommendation: State that real reason. Drop "the server builds the whole page" from §1.2, or say that build cost is unchanged.

### `HX-Replace-Url` is hand-written although `pushURL` exists - Severity: Nit
- Affected scope: §2.1 `handlePRDrawer` step 4
- Simplicity rationale: `pushURL` (`urls.go:360-380`) already decides between `HX-Push-Url`, `HX-Replace-Url` and nothing. It honours `HX-Request`, the live-refresh header `X-GAOS-Refresh` (`urls.go:348`, `urls.go:364`) and "same query, no header". Step 4 re-implements part of this.
- Recommendation: Build a minimal `BOView{Href: prPageHref(f)}` with `f.Open = boundValue(...)` and call `pushURL(w, r, bo, true)`.

### `prDrawerHref` uses string surgery instead of the existing path variant of `prHref` - Severity: Nit
- Affected scope: §2.1 "The links" ("`prHref` gains no third mode … replacing the `ui/bo/prs` prefix")
- Simplicity rationale: `prHref` already takes a variadic path suffix (`prview.go:134`, `prview.go:151-154`; it is used for `/live` at `prview.go:370`). Rewriting a prefix in its output is a second encoding of the same address and breaks silently if the path ever changes.
- Recommendation: Make the variadic argument the suffix itself (`prHref(f, "/live")`, `prHref(f, "/drawer")`), and change the one caller at `prview.go:370`. No new helper is needed.

### The per-row cooldown map is speculative - Severity: Nit
- Affected scope: §2.2 `ResyncRow` step 3; `errResyncTooSoon`; the 429 path; part of TC-1038
- Simplicity rationale: The design already includes `hx-disabled-elt` and the v0.72.0 busy guard. The GitHub client already handles rate limits (`github.go:396`). The button appears only on alerted rows with no code (12 on the instance cited). The map is never evicted and needs its own error, status code and test. The one precedent, `qaclient.go:42` and `qaclient.go:197`, is a single process-wide timestamp answering 409, not a per-key map answering 429.
- Recommendation: Drop the cooldown. If one is kept, reuse the `qaOutbound` shape (one timestamp, 409) so the back office has a single convention.

### `recordRow` cannot be "lines 410-441 moved verbatim" - Severity: Nit
- Affected scope: §2.2 "The poller"
- Simplicity rationale: Lines 428-430 delete `p.due[id]` on a store error, where `id` is `pollRow`'s schedule key. Moved verbatim, a re-sync would touch the back-off map, which contradicts step 4 ("not touched"). The block also returns `bool`, not `(PullRequest, error)`. Two implementers would place that `delete` differently.
- Recommendation: Say that `recordRow` returns the error and that `pollRow` alone does the `delete(p.due, id)`.

### Re-sync on a product no longer in the template list reports a misleading result - Severity: Nit
- Affected scope: §2.2 step 6 toast; `recordRow`
- Simplicity rationale: The template is parsed only when `templateProducts()[r.ProductID]` (`fixprpoll.go:417`). If an alerted row's product has since been removed from `GAOS_PR_TEMPLATE_PRODUCTS`, the button still reads the forge and then answers "still names no task code."
- Recommendation: Add a guard to the handler (a 422 with a one-line toast), or list it as a non-goal.

### The change list leaves out the files the count checks read - Severity: Nit
- Affected scope: §3 first bullet
- Simplicity rationale: `check-workspace.sh:118` and `check-workspace.sh:133-134` grep `pustaka/docs/assets/toc/product.js` and the prose in `qa-test-plan.html`. Neither file is named in §3, so the §6 verification will fail until someone finds them. Also, `README.md:142` says "852 in dashboard/ and 25 in pustaka/", which sums to 877, not 878. The split should be fixed in the same edit.
- Recommendation: Name both files and the README split (dashboard 856 after this change, if the pustaka count is 26).

### A second `htmx:oobAfterSwap` listener beside the existing one - Severity: Nit
- Affected scope: §2.1 "The client side"
- Simplicity rationale: `app.js:724` already registers an `htmx:oobAfterSwap` handler that dispatches on `e.target.id`.
- Recommendation: Add the `prsDrawerSlot`/`prsLive` branch there, or put a named function next to the drawer block at `app.js:726` and call it from line 724.

### An unanchored production figure - Severity: Nit
- Affected scope: §1.1 "On one production instance, 12 rows …"
- Simplicity rationale: `docs/designs/README.md` rule 2 requires a source or an "assumption" label for every claim.
- Recommendation: Label it as an operator observation, or remove it.

---

**Sections that are solid:** §1 (problem statement), §2.1 route and slot design, §2.3 test coverage shape, §5 non-goals.

Counts: B=0 M=2 N=9
