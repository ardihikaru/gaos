# Zero-decision review of `merge-ok.md` (revision 1)

The premises I checked mostly hold. The cited functions exist at or near the stated lines, D-156 and BR-82 are free, and TC-1375 to TC-1390 matches the 16 tests in §6. Two paths fail as designed. Code paths below are under `dashboard/`.

### The first live case, #252, can never reach Merge OK - Severity: Blocker
- Affected scope: §3.1, §3.2 (line 73), §3.3 (line 92), §6 (line 187)
- Finding:
  - An older pull request "has no failed step and is offered **Review now**". Nothing on that path runs the `label` step.
  - §3.3 writes the clean line and `gaos-clean` marker only for an `ai-assisted` pull request, and an unlabelled one "does not change".
  - `agentAuthored` (`prrevision.go:154-179`) otherwise accepts only `gaos/fix-` branches with a FixPR record, not `gaos/issue-`.
  - So #252 gets a review without the marker, is never mergeable, and shows no merge button. That contradicts line 187. A medium finding could also still post "changes requested" (`prreview.go:916`).
- Recommendation: State that **Review now** and **Review again** on a repository card first run the idempotent `label` step and stop if it fails. Add a test for a record from v0.115.0 with no label.

### "Review again" cannot start after a high or critical finding - Severity: Blocker
- Affected scope: §2 (line 47), §3.2 (line 75)
- Finding:
  - A high or critical review is posted and its card stays in REVIEW (`prreview.go:979-990`; `HoldReview`, `prflow.go:1138`, does not change the status). The same happens when a policy-gap finding is held on an agent's pull request (`prreview.go:909-912`, `:993`).
  - `Unfinished` counts every non-latest card that is not DONE, FAILED or CANCELED (`reviewoutcome.go:119-122`).
  - Today `case o.Posted` comes first and hides this. Once the refusal looks only at the latest round, planning round 2 makes round 1 "unfinished".
  - `ReadyReviewCard` (`reviewnow.go:598-600`) then refuses round 2 with "Another review of this pull request is not finished." The round is planned and stuck. §3.2's own rule ("refused while a review is unfinished") is equally ambiguous for this card.
- Recommendation: Define "unfinished" as not posted and not final, and use it in `reviewOutcomeOf`. Alternatively, finish the old posted card when the next round is planned. State what happens to secret-held and injection-held cards, and to a canceled latest card, which `startRefusal` calls final. Test round 2 after high, after a policy gap, and after canceled.

### The new steps do not fit the existing record logic, and the design does not say how it changes - Severity: Major
- Affected scope: §3.2 (line 73), §3.5, §4 row 5
- Finding: "A failure stops there with the step in the record" is false in today's code, which assumes `reviewer` is the only step after the pull request exists:
  - `work()` overwrites any failed step with `stepReviewer` (`repository_pr_run.go:237-238`).
  - `plan()` resumes only `stepReviewer` and otherwise answers "exists already" (`:145-150`).
  - `steps()` re-enters `pull` for any other step (`:276`), and three places write `stepReviewer` directly (`:287`, `:304`, `:337`).
  - `enterRepositoryPR` exempts only `stepReviewer` from the "in Review, same attempt" check (`store_arcade_repository_task.go:198-206`).
  - `branchBegun` and `recorded()` also test for that one step.
- Recommendation: Add a table with one row per step (`label`, `reviewer`, `start`, `merge`). Give its store precondition, where **Try again** resumes, and the state after a failure. State that a failed merge must not re-run the review steps. Name the functions that change.

### The outcome of the `start` step is undefined when no review starts - Severity: Major
- Affected scope: §3.2 (lines 69, 73), §2 last row
- Finding:
  - The design treats "card cap full" as a refusal, but `whyNoReview` returns a toast and a nil refusal for it (`reviewnow.go:513-514`).
  - `startReview` never returns a refusal. "Planned but has not started", "is blocked" and "did not start" are all toasts (`:535-571`).
  - One engineer would record success, another a failure.
  - The timing is also open. `reviewNowDeadline` is 90 s, and the whole click has 90 s (`repoPRBudget`), so a slow start would be recorded as an interruption.
- Recommendation: Map every `reviewToast.outcome` value (`started`, `waits for room`, `planned, not started`, `blocked`, `refused`, `not started`, `already posted`) to "step done" or "step failed", with its sentence. Give the `start` step its own time budget, and state how `repoPRStale` (120 s) changes.

### The AI can plant a `gaos-clean` marker - Severity: Major
- Affected scope: §3.3 (line 92), §5
- Finding:
  - "The AI … cannot write one" is wrong. `stripMarkers` does a single `ReplaceAllString` pass (`prrevision.go:88`, `:104-106`).
  - The text `<!-- gaos-<!-- gaos-x -->clean <hash> -->` loses the inner comment and leaves a complete `<!-- gaos-clean <hash> -->`.
  - The body goes out under the review token's own account, so the author check in §5 does not help. The design also does not say which `gaos-clean` counts when there are several.
  - An attacker must still get the head hash into the text. Even so, the "whole diff" and "nothing taken off" conditions rest on this marker.
- Recommendation: Strip until nothing changes. Accept the marker only as part of the exact tail GAOS appends at the end of the body, next to the `gaos-review` marker. Add the nested case to test 5.

### "Closes issue #251" is untrue when the base is not the default branch - Severity: Major
- Affected scope: §2 (line 46), §2 (line 53)
- Finding:
  - The body says "Closes #" only when the source branch is the default branch, else "Refs #" (`repository_pr_run.go:396`, `repository_pr.go:191-194`).
  - The existing section already distinguishes the two cases (`handlers_repository_pr.go:236-240`).
  - The new text is unconditional, and §2 relies on it as the only confirmation of a merge.
- Recommendation: Specify both sentences, reusing the existing "must be closed by hand" wording. State where the default branch is read at that moment.

### The merge method can differ from the one the operator was shown - Severity: Major
- Affected scope: §3.5 (lines 117, 120), §2 (line 46)
- Finding:
  - The page shows a method kept for up to ten minutes, and the click reads the methods again. The form carries only `head`, so a changed setting merges by a method the operator did not see.
  - Only the merge-commit sentence is written; the squash and rebase texts are missing.
  - The token for `GET /repos/{repo}` is not named, nor what to do when the `allow_*` fields are absent from the answer.
- Recommendation: Post `method` with `head`, and refuse with a stated sentence when it is no longer the chosen one. Write all three sentences. Name the token, and stop when the fields are missing.

### "Not the whole change" has no stored reason, and one condition has no source - Severity: Major
- Affected scope: §2 (line 49), §3.3 (lines 87-89)
- Finding:
  - The row's text contains "(…)", so the reason is not specified. `prContext.Whole` is a boolean in an in-memory cache, and a review that is not clean leaves only a missing marker. The page therefore cannot tell a cut diff from a finding the policy sort removed.
  - In that second case "it did not see the whole change" is false.
  - "The packet did not cut the part" names no signal. The egress pass refuses an oversized slice and does not truncate it (`egress.go:580`).
- Recommendation: Define a closed set of reason codes and where each is stored, for example in a GAOS-written marker. Give one sentence per code. Drop the packet condition or name the code that cuts.

### "Reordering inside it" does not work with shared ranks - Severity: Major
- Affected scope: §3.6 (lines 130, 132)
- Finding:
  - `MoveCard`, `reorderLocked` and `reorderColumn` select cards by `columnOf(status)` (`board.go:373`, `:460`, `:482-486`). An index inside Merge OK would be applied to the combined Review and Merge OK list.
  - The task fold replays `TaskReordered` through the same function (`taskfold.go:66`) and has no records. If only the live path learns the derived column, live and replayed ranks differ.
  - The design's list of places that use `boardColumnOf` omits all of this.
- Recommendation: Either refuse reordering in Merge OK, which is simplest, or translate the visible index to a REVIEW-wide index before the event is written. Add a fold-equality test.

### "No other person's latest review is changes requested" has two readings - Severity: Major
- Affected scope: §3.3 (line 98)
- Finding:
  - If a person requests changes and later leaves a plain comment, their latest review is `COMMENTED`. Read literally, the card becomes mergeable although GitHub still counts the request.
  - `pullReviews` also reads one page of 100 (`github_reviews.go:17`, `:48-55`), and that file says a full page must be treated as truncated. The design does not say so, so the newest reviews could be missed.
- Recommendation: For each person, use the latest review whose state is `APPROVED`, `CHANGES_REQUESTED` or `DISMISSED`, and ignore comments. State that a list of 100 is "not known": it changes nothing and refuses a merge. Test both.

### The watch polls finished records and can use up the review token's quota - Severity: Major
- Affected scope: §3.4 (lines 106-111), §2 (line 55)
- Finding:
  - The selection is any REVIEW card with a pull request number, so merged or closed pull requests whose card ran again are read forever.
  - At 20 cards every 30 s with two reads each, that is 4,800 calls an hour. GitHub's usual limit is 5,000 for the token, which every AI review also uses.
  - An adopted pull request has `Attempt` 0 (`repository_pr_run.go:333`), so "holds the files of the latest attempt" is never true. Its card never moves to Done, contrary to §2, and no row says so.
  - "After five failures" does not say whether it counts per card or per pass.
- Recommendation: Exclude records with `Merged` set, and slow down for closed or unreviewed ones. Set an hourly read budget. Define the failure counter's scope. Decide the attempt-0 behaviour and give it a row in §2.

### No phases, no per-change verification, and an incomplete file list - Severity: Major
- Affected scope: §4, §6
- Finding:
  - The 13 rows have no order, dependencies, exit conditions or commands. The predecessor design has a section "The change list and phases" (`docs/designs/repository-task-pr.md:303`).
  - Dependencies exist but are not stated. The marker and `Whole` must exist before the watch, and the derived column before the page buttons.
  - Rows 10 to 13 name `templates/`, "tests", `pustaka/docs/product/` and "`deploy/` docs", not files. Row 13 describes no change at all.
  - The browser and live checks have no TC numbers, although D-155 gave its browser check one (TC-1372).
- Recommendation: Split the work into phases that each build and pass, for example:
  1. Clean test and marker
  2. Steps and further rounds
  3. Watch and column
  4. Merge and page
  5. Registers

  Give each phase its exact files, test names, command and expected result. Name every template, test and register file. Delete row 13 or name its file. Allocate a TC number to the browser check.

Counts: B=2 M=10 N=0
