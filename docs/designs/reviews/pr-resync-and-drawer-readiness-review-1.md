# readiness lens, round 1 — docs/designs/pr-resync-and-drawer.md

# Readiness review: `docs/designs/pr-resync-and-drawer.md` (round 1)

**Scope.** I checked the design's claims against the repository at `/home/ardi/devel/projects/ardihikaru/my-projects/gaos-pr-resync-b`. Most `file:line` anchors are correct: `prview.go:422`, `:511-521`; `fixprpoll.go:366-444`; `backoffice.html:170`, `:1563`, `:1617`, `:1799-1805`; `main.go:747`, `:749`, `:596-597`; `urls.go:231`, `:251-254`; `app.css:1994`; `app.js:735-751`; `bundles.go:99-110`, `:469`, `:492-493`, `:529`.

**Identifiers and counts.** TC-1035…TC-1038 are next-free after TC-1034 (`qa-test-plan.html:1116`). 1025 + 4 = 1029 cases, which matches 1038 − 9 reserved (`check-workspace.sh:108-111`). 878 + 4 = 882 Go tests. The arithmetic holds.

**Alternatives and non-goals** are real and sufficient.

---

### The row's Re-sync form cannot carry the right `open` value, because opening a drawer no longer re-renders the list - Severity: Blocker
- Affected scope: §2.2 "The button" (`PRRow.Filter` "set where the page's rows get their `Href` (`prview.go:373`)") and §2.2 step 6 (`#prsDrawerSlot` "built **with** the form's `open`"), read against §2.1.
- Finding: The design's two halves contradict each other.
  - §2.1 makes opening and closing a drawer swap only `#prsDrawerSlot`. The list, and every row form inside it, keeps the `open` value from whenever the list was last rendered.
  - The 30 s poll renders the list with `open` deleted (`prview.go:516-517`). After any poll, every row form carries `open=""`.
  - So pressing Re-sync after opening a drawer through the new route sends a stale `open`. The response then closes the drawer the operator is looking at, or reopens a different one.
  - The promise "an open drawer shows the new facts; a closed one stays closed" cannot hold with the mechanism as specified.
- Recommendation: Decide how the current `open` reaches the POST, and write the choice into the design. Options:
  - read it client-side from `#prsDrawer[data-key]` with `hx-vals` or `hx-include`;
  - or derive it server-side from `HX-Current-URL`, parsed the way `currentAddress` (`urls.go`) does.
  
  Then remove `open` from `PRRow.Filter`. Add a TC-1037 or TC-1038 case: open drawer A through the drawer route, let a poll run, press Re-sync on row B, and assert that drawer A is still the one rendered.

### The Re-sync form drops the `product` filter - Severity: Major
- Affected scope: §2.2 first paragraph ("the page filter fields `state`, `kind`, `page`, `open`"); §2.2 step 6.
- Finding: `prPage` also filters on `product` (`prview.go:204-206`, `226`). The response rebuilds `#prsLive` without it. On a product-filtered page, pressing Re-sync replaces the list with every product's rows while the address bar and the filter select still name one product. The form's hidden fields are left as "…filter fields…", so the exact set is not stated anywhere.
- Recommendation: List the hidden inputs by name: `product`, `state`, `kind`, `page`. Add one TC-1037 assertion that a product-filtered Re-sync answers only that product's rows.

### The drawer's Re-sync form has an empty filter - Severity: Major
- Affected scope: §2.2 "In the drawer, under the facts, the same form when `.NoTaskCode`".
- Finding:
  - The drawer is built from `row` at `prview.go:328` (`prDrawerOf(row, …)`). That happens before the shown rows get their paged `Href` at `prview.go:373`, which is where §2.2 sets `PRRow.Filter`.
  - The `PRRow` embedded in `PRDrawer` therefore has a zero `Filter`. A Re-sync from the drawer of a merged row on the Merged tab answers the default Open tab, page 1.
  - Where `RowKey` and `DrawerHref` are set is also not stated, and they have the same ordering problem.
- Recommendation: State the assignment point for each new field (`RowKey`, `Filter`, `DrawerHref`, `CloseDrawerHref`). For example: set `drawer.Filter` and `drawer.CloseDrawerHref` next to `drawer.CloseHref` at `prview.go:414`.

### The 502 and 503 toasts are never shown - Severity: Major
- Affected scope: §2.2 steps 4 and 5 (503 "not configured", 502 "forge cannot be reached"); TC-1038.
- Finding: `dashboard/templates/page.html:16` configures htmx `responseHandling` so that only `[234]..` responses swap. `"..."` is `swap:false, error:true`. A 5xx response's toast is discarded. The operator sees the button re-enable and nothing else, in exactly the two cases where an explanation matters. TC-1038 asserts only the status code, so it would pass anyway.
- Recommendation: Answer these two refusals with a 4xx status, or with 200 plus the toast. For example: 503 → 409 or 422, and 502 → 424, or 200 with an error toast. Make TC-1038 assert a status that htmx will swap.

### `srv.prResync` is non-nil when no forge reader is configured - Severity: Major
- Affected scope: §2.2 "Wiring" ("set `srv.prResync = poller` next to `srv.fixPoll = poller`. nil when the forge reader is off.").
- Finding:
  - `main.go:596-597` creates the poller unconditionally. When `fg == nil` (`fixprpoll.go:153-159`), `p.gh` is nil.
  - Setting `prResync` "next to `fixPoll`" makes it non-nil in that case. The 503 branch becomes unreachable, and `ResyncRow` step 4 calls `p.gh.pullState` on a nil interface, which panics.
  - The sentence asks for two incompatible things.
- Recommendation: Specify the assignment inside `if fg != nil { … }` (`main.go:598`), and/or add a guard `p.gh == nil → errResyncNoForge` in `ResyncRow`, mapped to the "not configured" toast. Add a TC-1038 case with a poller that has no forge.

### `recordRow` cannot be "lines 410-441 moved verbatim" - Severity: Major
- Affected scope: §2.2 "The poller", the `recordRow` bullet.
- Finding: Lines 425-432 use the local `id` from `pollRow` (`delete(p.due, id)`) and `return true`. The new signature returns `(PullRequest, error)`. Two engineers will split this differently. One keeps the back-off reset inside `recordRow` and so touches `p.due` on a Re-sync, which contradicts step 4's "the back-off maps are not touched". The other moves the reset to `pollRow`. Related gaps:
  - What `recordRow` returns when `AdvancePullRequest` fails is unspecified.
  - What it returns when the product is not in `templateProducts()` (`fixprpoll.go:417`) is unspecified.
  - Store errors (`Master`, a row pruned between the handler's check and `ResyncRow` step 1) all fall into "any other error → 'The forge cannot be reached'", which is the wrong message.
- Recommendation: Write out `recordRow`'s error contract. For example: it returns the `AdvancePullRequest` error, and `pollRow` alone does `delete(p.due, id)`. Add an `errResyncStore` (or similar) with its own toast. State what a Re-sync answers for a product that is not template-listed.

### The new GET route breaks `TestEveryRouteIsClassified` - Severity: Major
- Affected scope: §2.1 "New route" and §3; `dashboard/auth_test.go` is not in the design.
- Finding: `dashboard/auth_test.go:259-296` (`readOnlyGET`) fails the test for any registered GET that is not on the list. `GET /ui/bo/prs/drawer` is not added, so `go test ./...` in §6 fails.
- Recommendation: Add `"GET /ui/bo/prs/drawer": "renders the Pull requests drawer (no GitHub call)"` to `readOnlyGET` and list `dashboard/auth_test.go` as modified.

### The count updates name the wrong files - Severity: Major
- Affected scope: §3 first bullet.
- Finding:
  - `deploy/check-workspace.sh:118`, `:133` and `:134` grep for prose in `pustaka/docs/product/qa-test-plan.html` and `pustaka/docs/assets/toc/product.js`: "one thousand and twenty-five" and "eight hundred and seventy-eight". Neither file appears in §3.
  - The target wording for the Go-test count ("eight hundred and eighty-two") is not stated.
  - The four register rows' file (`qa-test-plan.html`) is never named.
  - The changelog file, the file holding `product.semver`, and the file holding `?v=` (`dashboard/templates/page.html`) are described rather than given as paths.
- Recommendation: List each path and the exact new string. That includes the line in `check-workspace.sh` that holds the Go-test count, `:118-119`; §3 currently says `:118-122`.

### No consolidated change list - Severity: Major
- Affected scope: the whole document; rubric step 1.
- Finding: The files to touch are scattered through the prose, and several are implied rather than named:
  - `dashboard/view.go` (the `View.PRResync` field, `view.go:52`);
  - `dashboard/main.go:64` (the `server` struct field);
  - the `_test.go` file(s) that will hold the four new tests;
  - the template file for `prs-resync`;
  - `pustaka/docs/integrations/pull-requests.html`, which documents this page (line 58).
  
  A write allowlist cannot be derived from the document.
- Recommendation: Add a §2.0 table with path, create/modify, and what changes. Use one row per file.

### No phases, no exit conditions - Severity: Major
- Affected scope: §2 and §6.
- Finding: Two independent features ship as one undivided change. There is one real dependency: the `prs-drawer-slot` template and the `#prsDrawerSlot` element must exist before the Re-sync response can target them. The only checkpoint is the final §6 block, and its browser step is "the table does not flicker", which amounts to "it looks right".
- Recommendation: Define at least these phases, each with its command and expected result (for example, `go test -run 'TestThePRDrawer|TestEveryRouteIsClassified' ./...` → ok):
  - P1: the drawer route, the slot, the JS, and TC-1035;
  - P2: the `pollRow`/`recordRow` split, with `TestThePollerReadsTheTemplateOfARowItNeverPolled` green;
  - P3: `ResyncRow`, the handler, the button, and TC-1036…TC-1038;
  - P4: counts and records.

### "No decision-log entry" conflicts with D-092 - Severity: Major
- Affected scope: §3 third bullet.
- Finding:
  - D-092 (`decision-log.html:1996-2001`) says "the page and its drawer make no GitHub call". It says the poller follows a row for 90 days. Under its BR-02 position, "every decision of an operator emits [an event]".
  - The Re-sync makes the page trigger a forge read, reads final rows and rows past 90 days, and can lead to a test-planner card being planned (§2.2 "Differs"). It does all this from an operator's click, with no event.
  - Each of those may be acceptable, but the design asserts "no product rule changes" without addressing D-092.
- Recommendation: Either add a D-123 entry that amends D-092 (on-demand read, final rows, no event because it is a cache fill), or quote D-092's wording and state why it does not apply. Let the operator decide.

### The existing test is misnamed - Severity: Nit
- Affected scope: §2.3 last line.
- Finding: No `TestPollRow…` exists. TC-851's test is `TestThePollerReadsTheTemplateOfARowItNeverPolled` (`dashboard/fixprpoll_test.go:482`).
- Recommendation: Name the test.

### The `resyncAt` map is never initialised or pruned - Severity: Nit
- Affected scope: §2.2 `ResyncRow` step 3.
- Finding: Writing to a nil map panics. `newFixPRPoller` (`fixprpoll.go:163-164`) and any struct-literal pollers in tests must initialise it. Entries are never removed.
- Recommendation: Say "initialised in `newFixPRPoller`, or lazily under `p.mu`; entries older than 30 s are deleted on each call."

### `HX-Replace-Url` is hand-rolled instead of using `pushURL` - Severity: Nit
- Affected scope: §2.1 handler step 4.
- Finding: `pushURL` (`urls.go:360-380`) also skips when the query is unchanged and when `X-GAOS-Refresh` is set. The hand-rolled header always writes, so it is not "the same address the full view writes" in behaviour.
- Recommendation: Either reuse `pushURL` with a minimal `BOView{Href: …}`, or state the difference deliberately.

### A Re-sync moves focus into the drawer - Severity: Nit
- Affected scope: §2.1 "Focus is unchanged".
- Finding: The Re-sync response re-renders `prs-drawer` with `data-fresh`. `app.js:744` then moves focus from the row's Re-sync button to the drawer.
- Recommendation: State the intended focus after a Re-sync, for example by rendering the drawer without `data-fresh` in `prs-resync`.

### The refusal helper and the log owner are unnamed - Severity: Nit
- Affected scope: §2.2 steps 2-5 and step 5's logging note.
- Finding: The design does not say which helper renders the refusal toasts. `retargetFail` (`handlers_prs.go:22-27`) is retarget-named. The design says the error class is logged "via the poller's `logf`", but the handler holds only the `prResyncer` interface.
- Recommendation: Name the helper, for example `toastFail`. Say that `ResyncRow` logs `ghErrorClass(err)` itself before returning.

### Side effects of a Re-sync on final rows are not stated - Severity: Nit
- Affected scope: §2.2 "What is … the same … and what differs".
- Finding:
  - `AdvancePullRequest` sets `CheckedAt = now` (`pullrequests.go:239`). A Re-sync therefore postpones pruning of a final row (`pullrequests.go:271`).
  - A closed row that was reopened on the forge goes back to open and re-enters the poll.
- Recommendation: List both as intended or not.

### The JavaScript has no stated verification - Severity: Nit
- Affected scope: §2.1 client side; §6.
- Finding: The `has-drawer` toggle and the "highlight survives the 30 s poll" fix are checked by no test. The browser checklist in §6 does not include waiting for a poll.
- Recommendation: Add the browser step "open a drawer, wait 30 s, the row stays highlighted". Alternatively, add a TC-1035 assertion that the slot carries `data-key` matching the row's `data-af-row`.

### The Pull requests docs page is not updated - Severity: Nit
- Affected scope: §3.
- Finding: `pustaka/docs/integrations/pull-requests.html:58` documents the "no task code" chip. A new operator button belongs there, and the design does not mention that page.
- Recommendation: Add the page to the change list with one paragraph describing the Re-sync button.

Counts: B=1 M=10 N=7
