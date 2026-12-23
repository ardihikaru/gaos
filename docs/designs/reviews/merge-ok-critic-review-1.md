# Review of `docs/designs/merge-ok.md` (revision 1)

The strongest case against the design is that Merge OK depends on two weak signals. One is a "clean" test that disagrees with the existing sorter. The other is a step machine that today overwrites the state this design relies on. The `sha`-pinned merge and the choice of a derived column over a new status are sound.

Paths are under ``; `D` = the design, and Go files are in `dashboard/`. I read the code and ran nothing.

### 1. "Review again" is refused after a high or critical review - Severity: Blocker
- Affected scope: D:47, D:75
- Finding and rationale:
  - A posted high or critical review is not finished. `afterRun` calls `HoldReview` and the card stays in REVIEW (`prreview.go:979-990`). Policy-gap holds do the same (`prreview.go:994`).
  - Once round 2 is planned, `reviewOutcomeOf` marks any non-latest card that is not DONE, FAILED or CANCELED as `Unfinished` (`reviewoutcome.go:119-122`). `startRefusal` then refuses (`:171`), and `ReadyReviewCard` asks again under the lock (`reviewnow.go:598-601`).
  - The design changes only the `Posted` test and adds its own "refused while a review is unfinished". The button the table offers therefore cannot work for the worst findings until someone closes the old review card by hand.
- Recommendation: Say what happens to the held card. Either finish it in the same mutation that plans the next round, or do not count a posted, held round as unfinished. Keep `secret-held`, injection and lost-gap holds blocking. Add a test for high, then fix, then Review again.

### 2. The "clean" test can post "No issues found" above a real finding, and can reject a clean review - Severity: Blocker
- Affected scope: D:87, D:92
- Finding and rationale: Condition 1 reads the AI's own severity plus "the sort took off and dropped nothing". Three cases break it.
  - **False clean, with a catalog:** the AI says `none` but lists a finding tagged `(medium)` that cites a policy. `sortReview` keeps it and raises the severity (`policygap.go:194-204`, `:218`). Nothing was dropped and the AI's own severity is `none`, so the line is posted above a medium finding. Merge OK is still stopped by `sev=none`, but the public statement is false.
  - **False clean, without a catalog:** no sort runs (`prreview.go:829`). `severity: none` with a numbered `(high)` item in the body passes everything, including Merge OK.
  - **False unclean:** for a `none` review, a numbered list of what was checked increments `Dropped` (`policygap.go:180-182`). A clean review is then never clean.
- Recommendation: Require both the AI's severity and the final posted severity to be `none`. Require no numbered item with a severity above `none`, with or without a catalog. Count checklist items separately from dropped findings. Test all three cases.

### 3. The existing step machine contradicts "a failure stops there with the step in the record" - Severity: Blocker
- Affected scope: D:63, D:73, D:117, change 5
- Finding and rationale: Four existing behaviours must change, and the design names none of them.
  - `work()` rewrites the failed step to `reviewer` whenever a pull request number exists (`repository_pr_run.go:237-238`). A failed `label`, `start` or `merge` would be stored as "reviewer".
  - `plan()` accepts a click on an open pull request only when the step is `reviewer`. Otherwise it answers "exists already" (`:142-151`).
  - `enterRepositoryPR` exempts only `reviewer` from "in Review and same attempt" (`store_arcade_repository_task.go:198-206`). `label` and `start` fail if the card has moved on.
  - An adopted pull request with no matching record gets `Attempt = 0` (`repository_pr_run.go:333`). It fails that same check at `label`, and it can never be mergeable under D:100. The §2 table has no row for it.
- Recommendation: Add a table of steps with entry condition, failure record and retry entry point for `label`, `reviewer`, `start` and `merge`. State the behaviour and text for attempt 0.

### 4. A review that did not start is reported as success - Severity: Major
- Affected scope: D:69, D:73, D:51
- Finding and rationale:
  - The design says all refusals stay and that a failure stops the step. `reviewNow` returns a toast with a **nil** refusal for a full card cap (`reviewnow.go:514`). It does the same for "did not start", "planned but has not started" and "blocked" (`:547`, `:565-569`).
  - A step that tests only the refusal clears itself while nothing runs.
  - The table has no row for a review card that is planned, blocked, failed, canceled or held for a secret.
  - "Another product receives this repository's events" (`reviewnow.go:358`) is missing from the listed refusals.
- Recommendation: Map every `reviewToast.outcome` to success, waiting or failure. Add table rows for each unfinished or failed card state.

### 5. A letter-case difference can create two paid reviews - Severity: Major
- Affected scope: D:69 ("both plan the same card key")
- Finding and rationale:
  - Keys are compared exactly. The code warns that another letter case "would plan a second card beside the one an event plans" and adds `canonicalRow` for this (`reviewnow.go:214-217`, `:227-232`).
  - The design calls `reviewPrechecks`, `takeReview` and `reviewNow`, and omits `canonicalRow`.
  - The card's repository uses the product's own spelling (`repository_task.go:151-155`), not GitHub's.
- Recommendation: Include `canonicalRow` in the shared function. Test an event and an own start with different letter case.

### 6. The card can move while a merge is in flight, and the merge may then go unrecorded - Severity: Major
- Affected scope: D:109, D:117-122
- Finding and rationale:
  - Nothing stops a person from moving the card to Ready or Canceled between the claim and GitHub's answer. `MoveCard` does not look at the pull request record (`board.go:356-455`).
  - Step 4 writes `Merged` and DONE in one transaction, with no rule for a card that is no longer in REVIEW.
  - The watch reads only cards in REVIEW, so it would not repair this. A new run could also start on work that is already merged.
- Recommendation: Refuse moves and dispatch while a `merge` step is busy. Always record `Merged`, and move to DONE only if the card is still in REVIEW with the same attempt. Let the watch also read cards with an unresolved `merge` step.

### 7. The merge does not re-check the BR-81 conditions - Severity: Major
- Affected scope: D:119, D:164
- Finding and rationale:
  - The answer to "merging starts CI" is that D-155 refuses repositories with CI files. That check runs before the branch and the pull request are created (`repository_pr_run.go:262`, `:379`).
  - A CI file added to the base later, or a repository made public later, is not noticed at merge.
- Recommendation: Call `mayPublish` in step 1 of the merge and refuse with its reason, or state that the operator accepts this risk.

### 8. The stored rules that forbid this are not all amended - Severity: Major
- Affected scope: D:5, change 12
- Finding and rationale: The design amends BR-61, BR-69, BR-81 and D-155. It misses two rules.
  - **BR-56** (`pustaka/docs/product/brd.html:1311`) allows a person's *Review now* only on a pull request "the agent has not reviewed and is not reviewing". **Review again** breaks that. The automatic `start` step after **Open pull request** also spends a paid run, and that button's text does not mention it (`handlers_repository_pr.go:232-241`).
  - **BR-62** (`brd.html:1313`) says "GAOS never merges".
- Recommendation: Amend BR-56 and BR-62. Add "One paid AI run" to the text beside **Open pull request**.

### 9. The watch can use nearly all of the review token's hourly quota - Severity: Major
- Affected scope: D:106
- Finding and rationale:
  - Twenty cards every 30 s, with two reads each, is 4,800 requests an hour. GitHub's standard limit for a user token is 5,000.
  - The same token fetches diffs and posts reviews. An idle open pull request is polled forever, and no backoff applies unless reads fail.
- Recommendation: Read reviews only when the head or the latest review card changed. Slow down for unchanged pull requests, set an hourly budget, and stop the pass on a rate-limit answer.

### 10. Reordering inside Merge OK breaks the replayed board - Severity: Major
- Affected scope: D:130-132
- Finding and rationale:
  - `reorderColumn` is deliberately shared by the live board and the task fold, so both rank alike (`board.go:467-471`, `taskfold.go:64-66`). It groups by `columnOf(status)` (`board.go:482-485`).
  - If the live board ranks within Merge OK, the fold applies the same index to the whole Review column, because it has no records. Ranks then differ. If the function stays unchanged, the index the browser sends is wrong for the live column.
  - The design does not name `reorderLocked` or `reorderColumn`. It also does not say what dropping a card from Merge OK into Review does.
- Recommendation: Refuse reordering in Merge OK, or translate the visible index into a Review-wide index before the event is written. Define the drop into Review.

### 11. The claim that nobody can plant the marker is false - Severity: Major
- Affected scope: D:92, D:160
- Finding and rationale:
  - `stripMarkers` makes one pass (`prrevision.go:88`, `:104-106`). The text `<!-- gao<!-- gaos-a -->s-clean HEAD -->` loses its inner marker and becomes a valid `gaos-clean` marker.
  - GAOS then posts it from the trusted account, so the account check does not help.
  - An attacker needs the head hash, which the packet does not include (`prreview.go:523-526`), and `sev=none`. That limits the attack. It would defeat the "whole diff" condition.
- Recommendation: Strip until nothing changes. Accept `gaos-clean` only in the exact tail GAOS appends, next to its `gaos-review` marker. Test nested markers.

### 12. Smaller gaps in the text and the reads - Severity: Nit
- Affected scope: D:46, D:89, D:97-98, D:120
- Finding and rationale:
  - "Closes issue #251" is true only when the base is the default branch. The current page already makes that distinction (`handlers_repository_pr.go:236-240`).
  - "The packet did not cut the part" describes something that does not happen: an oversized packet is refused, not cut (`egress.go:580`).
  - `pullReviews` reads one page of 100 (`github_reviews.go:47-50`). The revision loop refuses a full page (`prrevision.go:650`), and this design has no such rule.
  - The merge method is cached for ten minutes but read again at merge, so the method used may differ from the one shown.
- Recommendation: Make the issue sentence conditional and remove the packet clause. Treat a full review page as "not known". Send the shown method in the form and refuse if it changed.

Counts: B=3 M=8 N=1
