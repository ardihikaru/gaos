# Repository review switch: Readiness lens, round 1

I did not open `.claude/rules/`, because my role definition puts everything under `.claude/` off limits. The rubric I used is `docs/rules/gaos-design-review.md`, `docs/designs/README.md` and the BRD and decision log, with a keyword search of the open-question register. All code claims below were checked in the repository.

### Review now at a full cap is silently lost - Severity: Blocker
- Affected scope: §2 (rows "waited for card room" and "Review now"), §3.3 (`PREvent.Asked`), test 6
- Finding:
  - `Asked` exists only on the in-memory event that `reviewNow` builds. If the cap is full, or another pull request is waiting ahead, the planner only marks the row `CapSkippedAt`.
  - The operator is then told "The card cap is full. The review is planned when there is room." (`dashboard/reviewnow.go:566-568`).
  - Later `replanCapped` builds a fresh `PREvent` without `Asked` (`dashboard/prcap.go:174`). With the switch off, the reviewer spec is dropped and the new code clears the waiting mark.
  - The promised review never runs and nobody is told. This contradicts "The review runs" in §2.
  - `startOwnReview` (D-156) has the same problem, because it counts "waits for room" as success (`dashboard/reviewnow.go:261`).
- Recommendation:
  - Persist the request on the pull-request row, for example `ReviewAsked`, set when an `Asked` event is capped. `replanCapped` copies it into `ev.Asked`, and it is cleared together with the cap mark.
  - Specify the property, its schema statement or the reason none is needed, and its write and load in `dashboard/store_arcade_pullrequests.go`. Add that file, `prcap.go` and the row's model file to §4.
  - Add a test: switch off, cap full, Review now, room frees, the review is planned, including after a restart.
  - If the request should be refused at a full cap instead, say so and give the exact refusal text.

### An existing test breaks and its file is not in the change list - Severity: Major
- Affected scope: §3.2 (Unlink confirmation), §4
- Finding: The new text "Its kind and its AI review setting are forgotten." breaks `dashboard/repolinks_test.go:1017`, which asserts the literal "Its kind is forgotten." That file is not in §4, so an implementer held to the list cannot get a green build.
- Recommendation: Add `dashboard/repolinks_test.go` to §4 with the exact assertion change. Say whether the QA register row for that test is amended.

### No phases, exit conditions or verification commands - Severity: Major
- Affected scope: whole document, §4 and §5
- Finding: The plan is one flat file list. It gives no order, no checkpoint that leaves the build green, and no command with an expected result. The dependencies are unstated: model and store before planner, planner before pages, registers last because their counts depend on the final test total.
- Recommendation: Add phases such as (1) model, store and setter, (2) planner and flow, (3) route and pages, (4) docs, registers and version. Give each an exit command and expected result, ending with the full Go test run and `deploy/check-workspace.sh` reporting "all checks passed".

### Specified behaviours with no check - Severity: Major
- Affected scope: §5 against §2, §3.3 and §3.4
- Finding: No listed test covers these:
  - the *AI review off* chip on the Pull requests page;
  - the template still being recorded when no card was planned;
  - the `static/app.js` reset after a failed save, which also changes the kind select;
  - the handler and planner disagreeing when the switch changes between their reads.
- Recommendation: Add a test or a register row for each. For the `app.js` reset, name the manual steps and expected result if there is no JavaScript test harness.

### The business rules are not updated - Severity: Major
- Affected scope: §4 (docs and registers)
- Finding: The change adds a lasting rule about when GAOS reviews, but `pustaka/docs/product/brd.html` is not listed and the omission is not explained. BR-61 states which pull-request cards a product plans. BR-74 says a refused pull request is planned when there is room. Both need the new exception, and earlier switches such as D-151 amended both.
- Recommendation: Add `brd.html` to §4 with the exact amendment text for BR-61 and BR-74, citing D-165. If a new rule is preferred, allocate its number and update the BRD rule count that `deploy/check-workspace.sh:137` checks.

### Documentation and register edits are only named - Severity: Major
- Affected scope: §4, second paragraph
- Finding: Nine files are listed with no content. The implementer must invent the D-165 text, the guide wording, and the reason for editing `deploy/check-workspace.sh` and `.claude/rules/qa-test-plan.md`. The script pins the Go test total (1284), the QA case count and the decision count as literals (lines 118-135), so the new values must be stated or derived.
- Recommendation: Give one line per file with the exact change. State the new totals with their arithmetic: 8 register rows make TC-1468 to TC-1475, one more decision, and the number of new `func Test` functions. State the `semver` change to 0.124.0.

### The chip's scope and the review filter are undecided - Severity: Nit
- Affected scope: §2 first table row, §3.4 last bullet
- Finding: §3.4 limits the chip to open rows, so the same pull request changes to "not reviewed" once merged, and §2 does not mention this. The page's "Not reviewed" filter selects on `row.reviewed` (`dashboard/prview.go:443-447`), so it would still list rows whose chip says *AI review off*. Two engineers could decide this differently.
- Recommendation: State the chip for merged and closed rows, and whether the "Not reviewed" filter includes these rows.

Solid: D-165 and TC-1468 are the correct next free identifiers, the setter and route contract is precise, and the alternatives are real.

Relevant files:
- `docs/designs/repo-review-switch.md`
- `dashboard/prcap.go`
- `dashboard/reviewnow.go`
- `dashboard/prview.go`
- `dashboard/store_arcade_pullrequests.go`
- `dashboard/repolinks_test.go`
- `pustaka/docs/product/brd.html`
- `deploy/check-workspace.sh`

Counts: B=1 M=5 N=1
