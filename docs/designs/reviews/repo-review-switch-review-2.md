# Repository review switch: Critic lens, round 1

# Design review: AI review on or off, per linked repository

**Rubric scope:** you pointed me at `.claude/rules/`, but my reviewer instructions forbid opening anything under `.claude/`, so I did not. I used `docs/rules/gaos-design-review.md`, `docs/designs/README.md`, the BRD business rules, and searches of the decision log and open questions. The `.claude/rules/qa-test-plan.md` entry in §4 is therefore unchecked.

Paths below are relative to `the repository root`.

**Strongest counter-argument:** the design treats "explicit request" as a property of one in-memory event. GAOS also defers requests and starts follow-up reviews by itself. In both places the switch does the opposite of what §2 promises.

### Review now is silently lost when the card cap is full - Severity: Blocker
- Affected scope: §2 table rows 3 and 4; §3.3 (`PREvent.Asked`, clearing the waiting mark); §5 tests 5 and 6
- Finding and rationale:
  - Row 4 says that on Review now "The review runs". With the cap full, or another pull request ahead in the queue, the planner only marks the row as waiting (`dashboard/prflow.go:367-378`). The admin is told "The review is planned when there is room" (`dashboard/reviewnow.go:567-568`).
  - `replanCapped` later builds a new `PREvent` with no `Asked` (`dashboard/prcap.go:174`). `off` is then true, the reviewer card is left out, and the waiting mark is cleared.
  - The request disappears with no card and no notice. Row 3 ("No reviewer card, and it stops waiting") specifies exactly this, so rows 3 and 4 contradict each other.
  - `Asked` is not stored, so the planner cannot tell the two cases apart. BR-74 also says a refused pull request "is not dropped" (`pustaka/docs/product/brd.html:1323`).
  - Tests 5 and 6 cover the two halves separately and would both pass.
- Recommendation: Store the request on the pull request row, for example `ReviewAsked` beside `CapSkippedAt`. Have `replanCapped` copy it into `Asked`, and clear it once the card is planned or the pull request closes. Name the ArcadeDB property and the files in §3.1 and §4. Add a test: switch off, cap full, Review now, room frees, reviewer card planned. The alternative is to refuse Review now with a clear message when there is no room.

### The revision loop still starts AI reviews nobody asked for - Severity: Major
- Affected scope: §2 table row 6; §8
- Finding and rationale:
  - The design leaves the loop unchanged because it "answers a review that exists". That review need not be an AI review. BR-69 also counts a review "from a person with write access" (`brd.html:1318`), and `dashboard/prrevision.go:687-711` accepts human reviews.
  - After pushing its commit, the loop plans an AI reviewer card for the next round (`dashboard/prrevision.go:1009-1010`).
  - So on an `ai-assisted` pull request in a switched-off repository, one human review can lead to an automatic AI review. The operator asked for none, and the stated reason hides this.
- Recommendation: Decide it explicitly. Either skip `PlanReReview` when the switch is off and no AI review was ever posted, or keep the behaviour and say so in the table, the toast and §7. Add a test for the human-review case.

### The business rules this changes are not in the change list - Severity: Major
- Affected scope: §4 (docs and registers)
- Finding and rationale:
  - `product/brd.html` is missing from §4, yet the change alters written rules. BR-61 says when a pull-request flow card is planned (`brd.html:1312`). BR-74 says a refused pull request is not dropped and is planned when there is room (`brd.html:1323`). BR-72 promises a review at merge for a merge request that was QA at open and not at merge (`brd.html:1321`).
  - The comparable per-product switch, D-151, amended BR-56, BR-61 and BR-74 in place (`brd.html:1311-1312`, `1323`).
  - If this ships as listed, the BRD will contradict the product, and later reviews use the BRD as their rubric.
- Recommendation: Add `product/brd.html` to §4. State the amendment text for BR-61, BR-72 and BR-74, including which actions override the switch.

### Reviews of pull requests GAOS opens are not in the behaviour table - Severity: Nit
- Affected scope: §2 table; §3.3 ("set only by `reviewNow`")
- Finding and rationale: `reviewNow` has a second caller, `startOwnReview` (`dashboard/reviewnow.go:255`). It runs automatically after an admin's click opens a repository card's pull request (`dashboard/repository_pr_run.go:440-446`). It will inherit `Asked` and run with the switch off. That fits BR-56, and BR-82 needs a clean review before GAOS merges. The design never mentions it, so an implementer could "fix" it and block that merge path.
- Recommendation: Add a table row: "GAOS opens a repository card's pull request: the review runs; the click asked for it (BR-56, BR-82)". Add a test.

### The switch-change race is not the same as a restart - Severity: Nit
- Affected scope: §3.3, last paragraph
- Finding and rationale: If the handler reads "off" and the planner reads "on", the card lacks more than its context. `classifyReviewerRole` was skipped, so `reviewerRoleFor` falls back to the legacy reviewer (`dashboard/prflow.go:88-93`). A restart keeps the stored role. `warmContexts` reads the context again but never corrects the role, so a backend-only repository can get the wrong reviewer.
- Recommendation: Correct the claim. Then either accept the wrong role as a stated limit, or run `classifyReviewerRole` regardless of the switch and skip only `fetchContext`.

### A rollback can bring back a forgotten setting - Severity: Nit
- Affected scope: §3.1 (rollback) and §3.2 ("Unlinking a repository forgets the switch")
- Finding and rationale: The upsert does set only the properties it names (`dashboard/store_arcade.go:1697-1722`), so the value survives a rollback as claimed. It also survives an unlink made while the old version runs, because that version does not know the property. If the repository is linked again, the next upgrade silently turns its AI review off.
- Recommendation: State this limit in §7 with the operator step: check the switches after a rollback and upgrade. Also have `load` drop entries that are not in `Repos`. That covers the case where the repository was not linked again.

### Two stated behaviours have no test, and one line reference is wrong - Severity: Nit
- Affected scope: §3.3, §3.4, §5
- Finding and rationale: §5 does not cover recording the template when no card is planned, although the task tracker depends on it. It also omits the `static/app.js` form reset, which changes the existing kind select too. Separately, §3.3 places the early return at `prflow.go:366`, but it is at lines 362-364; line 366 is a comment about the cap.
- Recommendation: Add the template case to test 3. Add a check for the form reset, or label it as manually verified. Correct the line reference.

**Solid:** the setter's refusals, the route's order of checks, the reuse of `RecordUpdated` (BR-05), and clearing the waiting mark so it cannot block the queue all match the code. D-165 and TC-1468 are the next free ids.

Counts: B=1 M=2 N=4
