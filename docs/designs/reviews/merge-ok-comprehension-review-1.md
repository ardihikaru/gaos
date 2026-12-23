**What this proposes**

After opening a repository card's pull request, GAOS labels it `ai-assisted`, asks the reviewer, and starts the AI review itself. A review counts as clean only if the raw severity is `none`, nothing was filtered out, and the whole diff was seen at a pinned commit. It then gets a GAOS-written line and a hidden marker. A 30-second watch derives a "Merge OK" board column from GitHub's state. An admin's click re-checks everything and merges, pinned to the reviewed commit. The card then moves to Done.

**How the existing system works, per this document**

An admin click opens the pull request (D-155). Review depends on an event relayed by Brain Town. `none` can also mean "saw nothing". A review cannot restart once any round was posted. The `ai-assisted` label makes reviews comment-only. Board columns map one-to-one to statuses.

## Findings

### The live case #252 can never reach Merge OK - Severity: Blocker
- Affected scope: §3.2 lines 73 and 75, §3.3 line 92, §6 line 187
- Finding: The label is added only by the step that follows opening a pull request. An older pull request "has no failed step and is offered Review now", and no text says that **Review now** adds the label. §3.3 writes the clean line and marker only for an `ai-assisted` pull request, and mergeability needs the marker. So #252, and every pull request opened before this version, gets a paid review and no merge button. Without the label, a medium finding would also request changes (`dashboard/prreview.go:916`).
- Recommendation: Say that **Review now** and **Review again** on a repository card always run `label` (idempotent) first, and stop if it fails. Add a test for a pre-version record.

### "Try again" cannot resume `label`, `start` or `merge` in the current state machine - Severity: Blocker
- Affected scope: §3.2 line 73, §3.5, §4 row 5
- Finding: The design says a failure keeps its step and **Try again** continues from it. The existing code prevents that, and the design does not mention any of these points:
  - `work` rewrites every failure to `stepReviewer` once a number exists (`dashboard/repository_pr_run.go:237-238`). A failed label would resume at the reviewer and skip the label. A failed merge would read "The review was not asked for".
  - `plan` rejects a click on an open pull request unless the old step is `reviewer` (`:145-150`).
  - `steps` treats any step other than `reviewer` as "open the pull request" (`:276`).
  - `enterRepositoryPR` exempts only `stepReviewer` from the "card is in Review" check (`dashboard/store_arcade_repository_task.go:198`).
- Recommendation: Add a transition table with, for each step, the entry condition, the state stored on failure, the resume point, and the behaviour of the adopted-pull-request path. Name these four places as changes.

### "Review again" is refused by its own prechecks, and after a high finding - Severity: Major
- Affected scope: §3.2 lines 71 and 75, §2 row "Reviewed, with findings"
- Finding: There are two separate refusals.
  - `reviewPrechecks` calls `startRefusal` (`dashboard/reviewnow.go:351`). Before round 2 is planned, the latest round is the posted one, so the amended rule still refuses.
  - A high or critical review leaves its card in REVIEW (`dashboard/prreview.go:979-983`). Once round 2 exists, that card counts as `Unfinished` (`dashboard/reviewoutcome.go:119-122`), and `ReadyReviewCard` refuses it (`dashboard/reviewnow.go:599`). Round 2 is then planned but cannot start. A medium review held for a policy gap behaves the same way.
- Recommendation: Specify a separate precheck for a further round. State whether planning it finishes the earlier posted card, or whether `Unfinished` ignores posted rounds. Test round 2 after a high finding.

### The merge does not repeat the "private, no CI" check - Severity: Major
- Affected scope: §3.3 conditions, §3.5 step 1, §5 row "Merging starts CI or a deployment"
- Finding: §5 relies on D-155 refusing a repository with CI files. That check runs only before the branch and pull request writes (`stillAllowed` and `body`, `dashboard/repository_pr_run.go:370-385`). A CI file added to the base later, or a repository made public, is not noticed, and the merge writes to the base branch.
- Recommendation: Add `mayPublish` on the base branch to §3.5 step 1, with its own refusal sentence and test. Otherwise record the gap as an accepted risk.

### The decision reversal on merging is not stated - Severity: Major
- Affected scope: §3.1 "This amends D-155", §4 row 12, §5
- Finding: BR-81 says GAOS "never merges it", D-155 point 4 says GAOS "never moves, deletes, closes or merges", and BR-61 says it "never merges a pull request". The body names only the reviewing-as-a-person change as an amendment. The merge reversal appears only as rule numbers in a table, and BR-82 has no full text. The operator could approve without seeing that a standing prohibition is lifted.
- Recommendation: Add a short section quoting the three sentences, with the replacement wording and the full text of BR-82.

### The Result table does not cover every state §3.3 can produce - Severity: Major
- Affected scope: §2 table, §3.5 step 1 ("the reason of the table in §2")
- Finding: "The first row that fits decides", but no row fits these cases:
  - a person requested changes;
  - the pull request is a draft;
  - the base branch changed;
  - `mergeable` is still unknown;
  - the branch is behind its base;
  - the review card failed, or is held for a person.

  A refused merge in these cases has no defined sentence. The Merge OK text also always promises to close the issue. The existing code says that happens only when the base is the default branch (`dashboard/handlers_repository_pr.go:236-240`).
- Recommendation: Add one row per §3.3 condition with text and buttons, and make the issue sentence conditional.

### Reordering inside Merge OK is not defined and will differ in a replay - Severity: Major
- Affected scope: §3.6 line 132
- Finding: `reorderColumn` ranks cards by `columnOf(status)` (`dashboard/board.go:482-485`), so an index within Merge OK would be applied to the combined Review list. The task fold replays through the same function (`dashboard/taskfold.go:66`) and has no pull request records. A live-only change would therefore give different ranks in a replay. The function is not among the places §3.6 lists.
- Recommendation: Either refuse reordering in Merge OK, or translate the index to a Review-wide position before storing the event. Add a live-versus-fold test.

### Dragging from Merge OK to Review is undecided - Severity: Major
- Affected scope: §2 "Moving a card by hand", §3.6
- Finding: The text covers Ready, Canceled, Done and drops into Merge OK, but not a drop into Review. Both columns share the status REVIEW, so `MoveCard` would treat it as a reorder (`dashboard/board.go:373`). The card would appear to move and then return to Merge OK.
- Recommendation: Refuse it with a stated sentence, such as "GAOS moves it back when the pull request can no longer be merged", and add it to test 13.

### The time budget for the longer background work is not set - Severity: Major
- Affected scope: §3.2, §3.5
- Finding: One click's work has 90 s (`repoPRBudget`). **Review now** alone is allowed 90 s (`reviewNowDeadline`), and a record counts as interrupted 120 s after its last write. Adding `label` and `start` to the same 90 s can end the work during the review start, after the paid run began, and show it as stopped.
- Recommendation: Give `start` and `merge` their own budgets, below the stale limit counted from the step's stored time. State that **Try again** on `start` first looks for a review card that is already running.

### Small reference and wording errors - Severity: Nit
- Affected scope: §3.2 line 69, §2 "within a minute", §3.4
- Finding:
  - `reviewPrechecks` is at `dashboard/reviewnow.go:346`, not `:350`.
  - It refuses when GAOS has no row for the pull request, which is the normal case when the event never arrived. The design does not say that a row must be built, as `handleReviewByRef` does (`:303-306`).
  - At 20 cards per 30 s pass, "within a minute" holds only for up to about 40 watched cards.
- Recommendation: Correct the line, state that the row is built from the record, and qualify the timing.

Checked and sound: `stripMarkers` does remove a planted `gaos-clean` marker, and the three "none is not enough" premises in §3.3 match the code.

Counts: B=2 M=7 N=1
