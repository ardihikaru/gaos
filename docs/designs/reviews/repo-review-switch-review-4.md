# Repository review switch: Zoom-out lens, round 1

**Rubric note:** the launch message named `.claude/rules/`. My instructions forbid opening anything there, so I used `docs/rules/gaos-design-review.md`, `docs/designs/README.md` and the product registers instead.

### "Review now" at a full card cap is promised, then silently dropped - Severity: Blocker
- **Affected scope:** §2 rows 3 and 4; §3.3 (`PREvent.Asked`, and clearing the wait mark when `off`)
- **Simplicity rationale:** Two rows of the §2 table contradict each other when the switch is off and the cap is full.
  - `Asked` exists only on the in-memory event. If the cap is full, `planPullRequestCardsLocked` stores only `CapSkippedAt` on the row (`dashboard/prflow.go:371-378`).
  - The admin is told "The review is planned when there is room" (`dashboard/reviewnow.go:567-568`).
  - `replanCapped` later builds a new event without `Asked` (`dashboard/prcap.go:174`). The planner then sees `off`, leaves out the reviewer and clears the mark.
  - The explicit request disappears with no message. Until then the row shows "waiting" with no button (`dashboard/reviewnow.go:130-131`), so the admin cannot retry.
- **Recommendation:** Do not add a persisted "asked" flag.
  - When the switch is off and an asked review meets the cap, do not mark the row. Refuse with "The card cap is full; try again when a card finishes."
  - BR-74 already has this precedent: a re-review the cap refuses is not marked waiting (D-158).
  - Say what happens if the row was already waiting for its QA card, and add a test for Review now with the switch off and the cap full.

### GAOS-opened pull requests bypass the switch, and the design does not say so - Severity: Major
- **Affected scope:** §2 table; §3.3 ("set only by `reviewNow`"); §7
- **Simplicity rationale:** `reviewNow` has a second caller that is not the Review now button.
  - Opening a repository card's pull request ends in `stepStart` (`dashboard/repository_pr_run.go:437-448`). That calls `startOwnReview` (wired at `dashboard/main.go:690`), which calls `reviewNow` (`dashboard/reviewnow.go:255`).
  - With `Asked` set inside `reviewNow`, these pull requests are still reviewed in a repository that is off. The §2 row "A pull request is opened: No reviewer card" is therefore false for them.
  - Suppressing the review has a cost too. Merge OK requires a clean AI verdict (`dashboard/repository_pr_watch.go:59`, BR-82), so those cards could never reach it unless someone presses Review now.
- **Recommendation:** Decide this and add a table row. The smaller choice is to keep the review: BR-56 already says the opening click starts one AI review. State that, mention it in the toast or docs, and test it. If the operator wants no review here, set `Asked` in the button's path only, and describe the effect on Merge OK.

### The business rules this changes are not in the change list - Severity: Major
- **Affected scope:** §4 (docs and registers); §3.3
- **Simplicity rationale:** `pustaka/docs/product/brd.html` is missing from §4.
  - BR-74 (`brd.html:1323`) says a capped pull request "is not dropped" and is planned when there is room. This design drops its review when its turn comes.
  - BR-61 (`brd.html:1312`) states when a flow card is planned, and carries an amendment for the similar unit-test creator switch (D-151).
  - Leaving both unamended makes the authoritative source contradict the code.
- **Recommendation:** Add `brd.html` to §4 with one-sentence D-165 amendments to BR-61 and BR-74. No new rule is needed.

### The switch is decided in two places - Severity: Nit
- **Affected scope:** §3.3, last paragraph
- **Simplicity rationale:** The handler and the planner both evaluate the predicate, and the merged case also sets `ev.NoReview`. The design then needs a paragraph on what happens when they disagree. The handler's early check is justified, because it avoids `pullFiles` and a retry (`dashboard/prroute.go:188-192`).
- **Recommendation:** Keep the planner as the only authority and describe the handler's check purely as a read-saving shortcut. For a merge, the planner's `!off` already decides the card, so say that `ev.NoReview` serves only to skip the context fetch at `prflow.go:736`.

### The select-reset fix has no test - Severity: Nit
- **Affected scope:** §3.4, second bullet; §5
- **Simplicity rationale:** The `static/app.js` change also alters the existing kind select, but none of the eight tests covers it.
- **Recommendation:** Add a manual browser case for a refused save on both selects, or move the kind-select correction to its own fix.

**Checked and solid**
- **Reuse:** following `SetRepoKind`, the `/repos` route and the `kind-control` form is right. I found no existing per-repository review switch.
- **Queue handling:** clearing the wait mark at the early return is necessary. `replanCapped` always takes `waiting[0]`.
- **Alternatives:** the reason for not canceling queued reviews holds (`dashboard/reviewoutcome.go:207-208`).
- **Size:** §4 lists 15 dashboard files and 9 docs, register and support files, 24 in total. §5's eight tests give TC-1468 to TC-1475. The design states no target to compare with. The fixes above add `brd.html` and at least two tests.

Counts: B=1 M=2 N=2
