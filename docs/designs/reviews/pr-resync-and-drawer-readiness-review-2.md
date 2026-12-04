# readiness lens, round 2 — docs/designs/pr-resync-and-drawer.md

# Readiness review, round 2: `docs/designs/pr-resync-and-drawer.md`

**Scope.** I checked the design against `/home/ardi/devel/projects/ardihikaru/my-projects/gaos-pr-resync-b`. I did not open `.claude/rules/qa-test-plan.md` (change-list row 20) because it is off limits for this lens, so I have not verified that row.

**Resolved from round 1.** These are now specified well enough to build:
- the change list (§2.0), the phases (§4) and the `readOnlyGET` entry;
- the 4xx-only refusal table, which follows from `page.html:16`;
- the wiring inside `if fg != nil` (`main.go:598`);
- the `pollRow`/`recordRow` split (`fixprpoll.go:366-444`);
- the final-row "template only" rule;
- the event-driven refresh, which replaces posted filter fields.

**Anchors.** Most anchors hold. Small offsets (for example `prHref` is at `prview.go:134`, not `:131`) do not mislead. The arithmetic for counts works on this branch's base: highest TC-1034 − 9 reserved = 1025; 853 + 25 = 878 Go tests on disk; "One hundred and twenty-one entries".

---

### D-123, v0.83.0, TC-1035 and TC-1036 are already used on `main` - Severity: Blocker
- Affected scope: header "Version: v0.83.0"; §2.0 rows 11-20; §2.3 (TC-1035…TC-1039); §3 (D-123 and every count).
- Finding:
  - This worktree is behind `main`. Its last decision is D-122 (`pustaka/docs/product/decision-log.html:2264`) and its version is 0.82.2 (`pustaka/docs/assets/toc.js:22`, `dashboard/templates/page.html:48-51`).
  - `main` already has commit `e5f984b` "no news is good news, routine WhatsApp notices are never sent (D-123, v0.83.0)" and commit `be7ede6` "(v0.83.1)".
  - The main checkout confirms it:
    - `decision-log.html:2264` is D-123;
    - `qa-test-plan.html:1117-1118` are TC-1035 and TC-1036;
    - `toc.js:22` is `semver: "0.83.1"`.
  - So this design allocates a decision number, two QA IDs and a version that already belong to another change.
  - Every forward count it states is computed from the stale base, and every count will be wrong once it merges: 1025 + 5 = 1030, 878 + 5 = 883, 121 + 1 = 122, and the matching target strings for `check-workspace.sh:118-119,133-135` and `README.md`.
- Recommendation:
  - Rebase onto `main` before you allocate anything.
  - Take the next free values from `main`: D-124, TC-1037 onward, and v0.84.0 (or whatever is next free at that point).
  - Recompute register rows, Go tests and decisions from `main`'s files, and rewrite every target string in rows 12-20 and §3.
  - Change "amends D-092(1) and D-100(3)" if `main`'s D-123 already amends either.

### `pushURL(..., true)` does not skip a request that carries `X-GAOS-Refresh` - Severity: Major
- Affected scope: §2.1 Handler step 4 ("never for a request carrying `X-GAOS-Refresh` (`urls.go:360-380`)"); §2.2 "What `prs-changed` refreshes" (the quiet drawer "address is not touched").
- Finding:
  - `urls.go:364` reads `if !replaceOnly && r.Header.Get(refreshHeader) != "" { return }`. With `replaceOnly = true` the refresh guard is switched off.
  - So the quiet refresh writes `HX-Replace-Url` whenever the page filter's query differs from `HX-Current-URL`. That happens, for example, after the address moved without the drawer being re-rendered.
  - The design's stated guarantee rests on a false reading of the function.
  - TC-1035 does not test this case.
- Recommendation:
  - Pass `replaceOnly = false`. The path is always the same (`prs`), so a GET still gets `HX-Replace-Url`, and the refresh guard then applies. Alternatively, skip `pushURL` when `quiet=1`. Pick one and write it down.
  - Add a TC-1035 assertion: `quiet=1` with `X-GAOS-Refresh: 1` and an `HX-Current-URL` on another query → no `HX-Replace-Url`.

### `$.Admin` in the drawer template refers to a field `PRDrawer` does not have - Severity: Major
- Affected scope: §2.2 "The button" ("when `$.Admin` (the page) and `.NoTaskCode`", placed "in the drawer, after the facts").
- Finding:
  - `prs-drawer` is invoked as `{{with .Drawer}}{{template "prs-drawer" .}}{{end}}` (`backoffice.html:1563`, and the new `prs-drawer-slot`). Inside it, `$` is the `*PRDrawer`, not the `PRPage`.
  - `PRDrawer` (`prview.go:82-91`) has no `Admin` field. `$.Admin` there is a template execution error, so the drawer would fail to render.
  - In `prs-live` the `$.Admin` reference does work, because `$` there is the `PRPage`.
  - TC-1036 checks only rows, so it would not catch this.
- Recommendation:
  - Add `PRDrawer.CanResync bool`, set at `prview.go:413-415` to `admin && drawer.NoTaskCode`.
  - Use `{{if .CanResync}}` in `prs-drawer`, and add the field to change-list row 1.
  - Extend TC-1036 to assert the form in an admin's drawer and its absence in a non-admin's drawer.

### New fields missing from the change list; `QuietHref` construction undecided - Severity: Nit
- Affected scope: §2.0 row 1; §2.2 ("`PRDrawer.QuietHref` is its own drawer address with `quiet=1`").
- Finding:
  - Row 1 lists `DrawerHref`, `CloseDrawerHref`, `Quiet` and `Admin`. It omits `PRDrawer.QuietHref`, `PRRow.RowKey` and `PRRow.ResyncURL`.
  - `prHref` cannot emit `quiet`. The design does not say which filter `QuietHref` is built from (the `CloseHref` filter plus `Open = drawer.Key`?) or how `quiet=1` is appended.
- Recommendation:
  - Add the three fields to row 1.
  - State the expression, for example `prHref(PRFilter{Product, State, Kind, Open: drawer.Key, Page}, "/drawer") + "&quiet=1"`. The `?` is always present because `Open` is non-empty.

### Store errors still map to "The forge could not be read" - Severity: Nit
- Affected scope: §2.2 handler table, step 9 "any other error → 424"; `ResyncRow` step 2 ("Missing → `ErrNotFound`") and step 7.
- Finding:
  - Three cases fall through to the forge-error toast:
    - `ErrNotFound` from `ResyncRow`, when the row is pruned between the handler's check and step 2;
    - an `ApplyBundleLinks` error on a final row;
    - an `AdvancePullRequest` error from `recordRow`.
  - None of these is a forge error. Step 7 also does not say what is returned when `ApplyBundleLinks` fails.
  - Round 1 raised this inside a Major, and the triage does not cover it.
- Recommendation:
  - Map `errors.Is(err, ErrNotFound)` to 404 "No such pull request."
  - State that step 7 returns the `ApplyBundleLinks` error, and give store errors their own 409 or 422 toast.

### Phase exit commands do not run as written - Severity: Nit
- Affected scope: §4, P1-P4.
- Finding:
  - There is no `go.mod` or `go.work` at the repository root; the module is `dashboard/go.mod`. `go test -run … ./...` from the root fails.
  - P4's "`pustaka check`" is not a command. The real one is `cd pustaka && go run . check ./docs` (`README.md:137`).
- Recommendation: Prefix P1-P3 with `cd dashboard &&`, and write P4 exactly as §7 does.

### Some forward strings are not stated - Severity: Nit
- Affected scope: §2.0 rows 17-19; §3.
- Finding:
  - Row 19 says "the dashboard/pustaka split" but gives no target. `README.md:142` already reads "852 in `dashboard/`", while 853 `func Test` lines exist on disk, so the implementer has to work the number out.
  - Row 18 leaves `check-workspace.sh:122`'s message string ("eight hundred and seventy-eight") unmentioned.
  - Row 17 inserts "after line 58", which is the middle of the paragraph at `pull-requests.html:57-61`. It also gives no replacement text for lines 46-47.
  - The five `h3` ids in `qa-test-plan.html` and D-123's anchor link are unnamed. The existing rows link `qa-test-plan.html#go-…`.
- Recommendation:
  - State each target literal: the README split, line 122's message, the inserted HTML (placed after line 61), the replacement `<li>` text and the `h3` ids.
  - Add "Amended by D-123" to the D-092 and D-100 rows, following the convention at `decision-log.html:2140`.

### "Nothing else" leaves out the linked-row adoption - Severity: Nit
- Affected scope: §2.2 "What a re-sync may cause".
- Finding: `ApplyBundleLinks` also gives its key to every row the body links that has no key and no code (`bundles.go:133-140`). A final-row re-sync can therefore pull other rows into the `task:` bundle, and that affects whether the bundle is complete.
- Recommendation: Add this to the list, and to TC-1037 if it is intended.

### Focus after a Re-sync from a row - Severity: Nit
- Affected scope: §2.2 "What `prs-changed` refreshes"; §7 step 3.
- Finding: The `prs-changed` refresh replaces `#prsLive`, which destroys the Re-sync button that had focus. Focus falls to `<body>`. The design says only that focus "does not jump into the drawer".
- Recommendation: State where focus should land, for example on the row's `[data-af-row]` link via `afLastRow`, or accept the loss of focus explicitly.

Counts: B=1 M=2 N=6
