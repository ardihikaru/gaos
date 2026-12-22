# Pull request review filter: round 1, general lenses

---

# Lens: Comprehension

# Comprehension review: `pr-review-filter.md` (revision 1)

Reviewed: `docs/designs/pr-review-filter.md`. Code paths below are relative to `the repository root`.

## What this proposes

1. **Outcome.** A pure function in the new `dashboard/reviewoutcome.go` derives a pull request's agent-review outcome from its stored reviewer cards: the first card, re-reviews and the review at merge. It uses status, labels and the stored reason text. "Posted" is inferred from two reason prefixes on a DONE card, or from the needs-manual label plus high or critical severity.
2. **Chip.** An ordered table turns the outcome into a chip on each row and an "Agent review" fact in the drawer.
3. **Filter.** A "Review" select with the query parameter `review` offers any, reviewed, not reviewed and needs a person. Links are built from a copy of the current filter, so the parameter is not lost.
4. **Review now on an existing card.** The button also appears when the first card is PENDING, READY, FAILED or BLOCKED, or is DONE because the head moved or the pull request closed. The click checks the pull request, re-reads the diff, moves the same card to READY and dispatches it through the board. Leaving DONE uses a new move rule, `review-again`.
5. There is no schema, event-type or status change. Six tests and the register updates are listed.

## How the existing system works, per this document

- The page filters by product, state and kind only, and "Review" as a kind means "tracked for review".
- Card status is not a reliable sign of a review. DONE can mean nothing was posted, and a posted high or critical review stays in REVIEW.
- *Review now* works only when there is no first card. Other failures are restarted on the board, and a DONE card cannot be restarted.
- `moveTaskWithLocked` keeps DONE final except for a design's send-back. The document says the transition table already allows DONE to READY.
- Dispatch applies the switch, runner, readiness, one-live-turn, drift, context and egress gates. A hidden marker stops a card from posting twice.

I could paraphrase every section. The statement about what refuses the DONE exit is incomplete (first finding).

## Findings

### The DONE to READY restart is still refused by a second guard - Severity: Blocker
- Affected scope: §4.2 (the `moveTaskWithLocked` paragraph), §7 change list
- Finding: The design adds the exception only in `moveTaskWithLocked` (`dashboard/runner.go:465`) and says `taskTransitions` already permits the move.
  - That function then calls `moveTask` (`dashboard/runner.go:468`), which separately refuses any exit from DONE when the task is not a design (`dashboard/taskstate.go:165`). Reviewer cards are implement tasks (`dashboard/prflow.go:94-97`).
  - Built as written, `ReadyReviewCard` answers "the card could not be made ready", and the head-moved case of §1.3 stays broken.
  - `moveTask` does not receive the rule, so the fix is a real choice. `taskstate.go` is not in §7.
  - `TestOnlyADesignLeavesDoneAndOnlyBySendBack` (`dashboard/taskstate_test.go:108-118`) asserts the opposite for implement tasks and is not mentioned.
- Recommendation: Name both guards and state how `moveTask` admits this one case without opening DONE to other callers. Add `dashboard/taskstate.go`, its comments and `dashboard/taskstate_test.go` to §7.

### An operator's label correction makes a posted review read as not posted - Severity: Major
- Affected scope: §2 "A card posted", second bullet; §3; §4.1
- Finding: The rule needs the current severity to be high or critical and the current label to be needs-manual. Both can change after the post.
  - An operator may correct the severity (`dashboard/labels.go:33-34`) and the `pr-review` label through the label route (`dashboard/handlers_board.go:213-226`).
  - A posted high review corrected to medium stays in REVIEW with an empty reason. Neither bullet holds, so the chip says `reviewing` and the row is listed under "Not reviewed".
  - A board redo moves the card to READY, which is outside the accepted statuses, with the same result.
  - If the label is also set back to `pr-review:auto` after that redo, §4.1 offers *Review now* on a reviewed pull request, against the operator's rule in §1.
  - §6 does not list any of this.
- Recommendation: Use evidence of the post that an operator cannot edit, for example a reason written when a high or critical review is posted. Otherwise list these cases in §6 with their effect on the filter and the button.

### The button table ignores the pull request's other reviewer cards - Severity: Major
- Affected scope: §4.1 table; §1 "never while one runs"
- Finding: After "any reviewer card posted", every line looks only at the first card.
  - With a first card that is FAILED or DONE (head moved) and a re-review that is PENDING, READY, RUNNING or in REVIEW, the table offers `Review now`. The chip meanwhile reads the latest card and says `reviewing`.
  - BR-38 stops a second turn only while the other card is DISPATCHED or RUNNING. Otherwise two reviews of one pull request can be posted, because the duplicate marker is per card.
  - The reverse case is also unstated. When the latest card is a failed re-review, the chip says `review failed`, but the button restarts the first card or is absent.
- Recommendation: Add a line before the first-card lines that covers any other unfinished reviewer card. State which card a click restarts when the latest one is a re-review, or that a re-review is restarted on the board only.

### Refreshing the diff can change the context of a run that has just started - Severity: Major
- Affected scope: §4.2 steps 1 to 3
- Finding: Step 2 replaces the cached diff and head before step 3 re-checks the card under the lock.
  - The status was last read in the prechecks, before several forge reads. In that window the scheduler or the unattended pass can start a READY or PENDING card, which §4.2 "Spending" acknowledges.
  - `afterRun` takes the commit it pins the review to from the same cache entry (`dashboard/prreview.go:751-758`). If the head moved, a review of the old diff is posted against the new commit, and the head-moved check is bypassed.
- Recommendation: Say that the card's status is read again after the forge reads and immediately before the cache is replaced, and that nothing is replaced once the card has left a startable status. State what remains of the race.

### The business rule this amends is missing from the change list - Severity: Major
- Affected scope: §7
- Finding: BR-56 describes *Review now* as acting "on a pull request with no review card" (`pustaka/docs/product/brd.html:1308`). This design makes that false, but `brd.html` is not in §7. "One decision" also does not name what it amends: D-143 limits the button to pull requests with no card, and D-084 defines the single guarded exit from DONE.
- Recommendation: Add `pustaka/docs/product/brd.html` with the new BR-56 wording. Name the amended decisions, at least D-143 and D-084.

### Counts and test files are not written down - Severity: Nit
- Affected scope: §7
- Finding: `docs/designs/README.md` rules 3 and 4 ask for a complete file list and the arithmetic of the counts. §7 says "the counts" and "the next minor version" without numbers, and gives no test file names or test case ids.
- Recommendation: Add the before and after counts, the test case range, the version and the test files, including `dashboard/reviewnow_test.go`.

### A DEFERRED card gets two contradictory descriptions - Severity: Nit
- Affected scope: §2 chip table; §4.1 last line
- Finding: The chip says `review not started`, while the route refuses with "already running or finished". The operator asked for the button when a review did not start.
- Recommendation: Give DEFERRED its own line and refusal text, or say why it is excluded.

### The replay view is missing from the button table - Severity: Nit
- Affected scope: §4.1
- Finding: Today a replay view shows no button (`dashboard/reviewnow.go:128`). The new table says "the first line that holds" decides, and it has no replay line for an existing card.
- Recommendation: Add "the view is a replay: none", or say that this rule is unchanged.

## Sections with no finding

- §3 is clear, and its count of seven `PRFilter` literals in `dashboard/prview.go:308-435` is correct.
- §5 and §8 are clear, and the alternatives are real.
- The code references I opened in `prreview.go`, `prflow.go`, `reviewnow.go`, `prview.go`, `pullrequests.go` and `labels.go` point where the document says.

Counts: B=1 M=4 N=3

---

# Lens: Zoom-out

# Zoom-out review: `docs/designs/pr-review-filter.md` (revision 1)

I checked the design's claims against the code. All paths below are under ``.

The core is sound and small:
- It derives the outcome from stored cards, with no schema change.
- It reuses the same card, `startReview`, `fetchContextKey` and the board's dispatch.
- The weak part is the DONE to READY exception. It rests on an incomplete reading of the state machine, and a much smaller change replaces it.

### The DONE to READY exception cannot work as described - Severity: Blocker
- Affected scope: §4.2 (the `ReadyReviewCard` table and the paragraph after it); §7 (change list).
- Simplicity rationale:
  - **There are two guards, and the design names one.** §4.2 changes only the guard in `moveTaskWithLocked` (`dashboard/runner.go:465`). That function then calls `moveTask`, which has its own refusal at `dashboard/taskstate.go:165`. It refuses to leave DONE for any task that is not a design.
  - **The table entry is not enough.** The design relies on DONE to READY being in `taskTransitions`. `moveTask` refuses the move regardless, so a head-moved card would never restart.
  - **The second guard is awkward to loosen.** `dashboard/taskstate.go` is not in §7. `moveTask` receives no rule, and `canMoveTask` shares it. `TestOnlyADesignLeavesDoneAndOnlyBySendBack` (`dashboard/taskstate_test.go:108-114`) asserts the refusal directly.
  - **The cost is out of proportion.** The plan opens a repository-wide invariant (D-084) for one reviewer ending.
- Recommendation: Drop `MoveReviewAgain` and leave the state machine alone.
  - In `afterRun`, end the head-moved case (`dashboard/prreview.go:766`) as `StatusFailed` instead of `StatusDone`. No review was posted, `resolveFrom` already allows REVIEW to FAILED (`dashboard/prflow.go:791`), and FAILED to READY is the existing `retry`.
  - The board can then restart the card too, which fixes the root problem in §1.3.
  - Update the assertion at `dashboard/prrevision_test.go:120`, and record the changed ending in the new decision.
  - State as a limit that head-moved cards already stored as DONE stay final.
  - If the exception is kept instead, the design must specify the `taskstate.go` change, its test, and how `canMoveTask` stays strict.

### The button can be offered while a re-review is running - Severity: Major
- Affected scope: §4.1, the row "PENDING, READY, FAILED, BLOCKED"; §1, the operator's rule.
- Simplicity rationale:
  - The operator's rule is "never while one runs". After the "any reviewer card posted" check, the table looks only at the first card.
  - A first card that is FAILED or BLOCKED can coexist with a live `-r2` card. Under D-112 a review by a person with write access also starts a revision round, and that round plans a re-review (`PlanReReview`, `dashboard/prrevision.go:420`).
  - The chip would then say `reviewing` (latest card) while the row offers `Review now` (first card). The click would move the old card to READY. BR-38 would refuse the dispatch only while the other turn is live, so a second review could follow.
- Recommendation: Add one line before the status lines: if any other reviewer card is not final, offer no control and answer the "already running" refusal. Add that case to `TestReviewNowIsOfferedByCardState`.

### The BRD rule that this change contradicts is not in the change list - Severity: Major
- Affected scope: §7, documentation row.
- Simplicity rationale:
  - BR-56 defines this action as *Review now* "on a pull request with no review card" (`pustaka/docs/product/brd.html:1308`). This design extends it to pull requests that have one.
  - `brd.html` is not in §7, so the authoritative rule would be wrong after release. D-143 carries the same limit in its title (`pustaka/docs/product/decision-log.html:2280`).
- Recommendation: Add `brd.html` with the new BR-56 wording. Say that the new decision amends D-143.

### The "pull request closed" restart is speculative - Severity: Nit
- Affected scope: §4.1, "DONE with the head-moved or closed reason"; §6, third bullet.
- Simplicity rationale: §6 admits a closed row stays closed and offers no button. The case helps only if the pull request closes, the run ends, and it reopens before the poller looks. That does not justify a second restart reason, a shared constant and tests.
- Recommendation: Drop it and keep one sentence under limits.

### The chip repeats the Task column - Severity: Nit
- Affected scope: §2, the ten-line chip table.
- Simplicity rationale: The row already prints the linked card's status in the Task column (`dashboard/templates/backoffice.html:1902`). `review not started`, `reviewing`, `review blocked` and `review failed` mostly restate it. The new information is whether a review was posted, its severity, and whether it was held.
- Recommendation: Consider only `review held`, `reviewed · <severity>` and `not reviewed`. If the other states stay for the re-review case, say so.

### "Not reviewed" means two different things - Severity: Nit
- Affected scope: §2 chip table; §3 filter table.
- Simplicity rationale: The filter "Not reviewed" also returns rows whose chip says `reviewing`, `review failed`, `a person reviews` or `review held`. The chip `not reviewed` covers only some of them.
- Recommendation: Label the filter option "No agent review posted", or rename the chip.

### The needs-manual inference is stated too strongly - Severity: Nit
- Affected scope: §2, second bullet of "A card posted".
- Simplicity rationale: "`afterRun` sets that label only after such a post" is true of `afterRun`, but an operator can set the label too (`dashboard/handlers_board.go:226`). Severity is stored before posting (`dashboard/prreview.go:688`). A high review whose post failed, then labelled by hand and canceled, would read as `reviewed`.
- Recommendation: Exclude the known failed-post reasons (`github-…`) for CANCELED cards, or list this under limits.

### The change list names no test file - Severity: Nit
- Affected scope: §7.
- Simplicity rationale: I count 16 files: 7 under `dashboard/`, and 9 documentation, rule and script files. The six new tests match "one register row each". No `_test.go` file is named, including the one that loses its "a card exists" case, although `docs/designs/README.md` requires every change to name its file.
- Recommendation: Name the test files and correct the list after the fixes above. With the FAILED ending, `board.go` and `runner.go` leave the list, and `brd.html` and `prrevision_test.go` join it.

## Sections that hold up

- **§3, link refactor:** the count of seven `PRFilter{…}` literals is correct. Copying the current filter is a justified, small cleanup.
- **§4.2, extending `ReadyReviewCard`:** this is reasonable reuse. The board's own retry neither names the actor nor clears `BlockReason` (`dashboard/board.go:438-448`).
- **§4.2, no duplicate post:** reusing the card does keep the marker check effective (`dashboard/prreview.go:640`).
- **§5, alternatives:** they are fairly stated. The missing one is ending a stale review as FAILED, described in the Blocker.

Counts: B=1 M=2 N=5

---

# Lens: Critic

The main flaw is that restarting a DONE card cannot work with the change list as written. `Read`, `Grep` and `Glob` only; I ran no code or tests. I did not check the QA test plan, the changelog, or the `.claude/` file named in §7.

**Strongest counter-argument to the thesis:** §2 says stored cards already show whether a review was posted. For high and critical reviews that is inferred from labels an operator can edit and a status an operator can move, so the filter loses the reviews that matter most.

### The DONE restart is refused by a second guard the design does not name - Severity: Blocker
- Affected scope: §4.1 row "DONE with the head-moved or closed reason"; §4.2 (`review-again`); §7 change list
- Finding and rationale:
  - The design adds one exception, in `moveTaskWithLocked` (`dashboard/runner.go:465`), and relies on `taskTransitions` having DONE to READY (`dashboard/taskstate.go:94`).
  - That function then calls `moveTask` (`dashboard/runner.go:468`), which refuses DONE to anything for a non-design task (`dashboard/taskstate.go:165-167`). Reviewer cards are implement tasks (`dashboard/prflow.go:94-96`).
  - Built as written, the button is offered and the move always fails. `ReadyReviewCard` answers "the card could not be made ready".
  - `moveTask` has no rule parameter, so a narrow exception there is a real design choice. `TestOnlyADesignLeavesDoneAndOnlyBySendBack` (`dashboard/taskstate_test.go:108-151`) pins the current behaviour.
- Recommendation: Say how the exception passes both guards without opening `moveTask` to every caller. Add `dashboard/taskstate.go` (code and the comments at lines 76-81 and 162-164) and `dashboard/taskstate_test.go` to §7.

### Review now can start the first card while a re-review is waiting or running - Severity: Major
- Affected scope: §1 (the operator's choice), §4.1 table
- Finding and rationale:
  - The operator chose "never while one runs". After "any reviewer card posted", every row of the table reads only the first card.
  - An agent's pull request can have a first card that is FAILED, or DONE with "head moved", while its re-review card is PENDING, READY or RUNNING. A person's review can start a revision round whether or not the first card posted (`dashboard/prrevision.go:601-720`). The round pushes a new head and plans the next card (`dashboard/prrevision.go:984-985`).
  - The table then offers `Review now`. BR-38 blocks two live turns at once, but not two reviews of the same head one after the other.
- Recommendation: Add a row above the first-card rows: any reviewer card in PENDING, READY, DEFERRED, DISPATCHED, RUNNING, AWAITING_INPUT or REVIEW, other than a startable first card, gives no control. Say which card restarts when the latest re-review is the one that failed. Test both.

### A posted high or critical review stops counting as posted after an ordinary operator action - Severity: Major
- Affected scope: §2 "A card posted", second bullet; §3 filter; §4.1 first row
- Finding and rationale: The bullet needs `needs-manual`, severity high or critical, and status REVIEW, DONE or CANCELED. Each can change after the post:
  - **Severity:** an operator may correct it (`dashboard/labels.go:33-34`), and a test lowers a posted critical to low (`dashboard/reviewseverity_test.go:80-87`). The row then reads `reviewing`, and `not reviewed` once approved.
  - **Review label:** the label route accepts any `pr-review:*` value (`dashboard/handlers_board.go:225-226`), and it replaces `needs-manual` (`dashboard/prflow.go:753-766`).
  - **Status:** the board allows REVIEW to READY (`dashboard/board.go:246-247`). The row then reads `review not started`.
  - With the label back on `auto` and the card READY, `Review now` is offered on a reviewed pull request, which §8 excludes.
  - "`afterRun` sets that label only after such a post" also does not show that `afterRun` was the one who set it.
- Recommendation: Record the post explicitly. `afterRun` could write a `review posted …` BlockReason on the high path too, with `finishMergedReviewLocked` keeping that prefix. This needs no schema change and may also narrow the §6 merge-race limit. Keep the label inference only for older cards, state its limits in §6, and test relabel, severity correction and redo.

### Refreshing the cached diff can pin a review to a commit the reviewer never read - Severity: Major
- Affected scope: §4.2 step 2
- Finding and rationale:
  - The click overwrites the cache entry before `ReadyReviewCard` re-checks the status under the lock. The in-flight claim covers other clicks, not the scheduler or the unattended pass.
  - Either can dispatch a PENDING or READY card during the forge reads. That run's packet holds the old diff, but `afterRun` takes the pin from the cache when it posts (`dashboard/prreview.go:751-758`).
  - The review of the old diff is then posted against the new head, and the 422 "head moved" check does not fire. Today's flow fetches context only for a card it has just planned (`dashboard/prflow.go:670-674`), so this overwrite is new.
- Recommendation: Bind the reviewed head to the attempt when the packet is frozen, or write the cache only under a check that the card is not dispatched. Add a test where the scheduler wins the race.

### "No duplicate post" is stated as a guarantee, but the marker check fails open - Severity: Major
- Affected scope: §4.2 "No duplicate post"
- Finding and rationale:
  - `alreadyPosted` returns false when the login or the review list cannot be read (`dashboard/prreview.go:645-652`). It is skipped when the fresh pull-request read failed (`dashboard/prreview.go:747`). A second post then follows.
  - When the marker is found, the new review is discarded, but its severity has already replaced the label (`dashboard/prreview.go:688`). A high result also sends an alert with findings that are not on the forge (`dashboard/prreview.go:776-784`).
  - This button makes restarting a card whose post failed a one-click action.
- Recommendation: For a restarted card, check the marker before spending the turn, and refuse or settle the card if it is found. Treat an unreadable list as a refusal. Otherwise, state both outcomes in §6.

### The BRD is missing from the change list and would become wrong - Severity: Major
- Affected scope: §7 change list
- Finding and rationale: BR-56 defines the action as "*Review now* on a pull request with no review card" (`pustaka/docs/product/brd.html:1308`). This change extends it to existing cards and adds an exit from DONE, yet `brd.html` is not listed. The new decision is also not said to amend D-143, whose headline carries the same limit (`decision-log.html:2280`).
- Recommendation: Add `pustaka/docs/product/brd.html` with the BR-56 amendment, and state that the new decision amends D-143.

### A reviewer waiting for an answer is shown as "reviewing" - Severity: Major
- Affected scope: §2 chip table and "Needs a person"; §3 `person` option
- Finding and rationale: AWAITING_INPUT means the agent stopped with a question only a person can answer (`dashboard/taskstate.go:42-46`, BR-44). The design shows it as `reviewing` and leaves it out of "Needs a person", so the filter meant to find such rows hides them.
- Recommendation: Give it its own chip, such as `waiting for an answer`, and include it in "Needs a person". Otherwise, justify the exclusion.

### Re-review numbering starts at r2, not r1 - Severity: Nit
- Affected scope: §2 "Order of cards"
- Finding and rationale: `PlanReReview` refuses round 1 or lower (`dashboard/prrevision.go:428`), so `-r1` never exists. The text also does not say the order is numeric, and `-r10` sorts before `-r2` as text.
- Recommendation: Write "first card, then `-r2`, `-r3`… by round number".

**Confirmed and solid:**
- The seven `PRFilter{…}` link literals exist as stated (`dashboard/prview.go:308,343,391,392,433,434,435`).
- The task fold replays `TaskMoved.To` whatever the rule (`dashboard/taskfold.go:60-63`), so no new event type is needed and BR-05 holds.
- Starting through the board's dispatch keeps the BR-32, BR-38 and BR-39 gates (`dashboard/board.go:527-654`).
- The alternatives, non-goals and rollback sections are present.

The design under review is `docs/designs/pr-review-filter.md`; other paths above are relative to that repository root.

Counts: B=1 M=6 N=1

---

# Lens: Readiness

Review of `docs/designs/pr-review-filter.md`, revision 1, tech-lead and readiness lens.

**Paraphrase.** The Pull requests page gains a "Review" filter and chip, computed at read time from the reviewer cards already stored. *Review now* also becomes able to restart an existing first reviewer card that is pending, ready, failed, blocked, or done without a posted review.

### `DONE -> READY` is refused by a second guard the design does not name - Severity: Blocker
- Affected scope: §4.2, lines 129-133; §7, lines 167-174
- Finding: The design says `moveTaskWithLocked` needs one exception and that `taskTransitions` already has the edge.
  - `moveTaskWithLocked` then calls `moveTask` (`dashboard/runner.go:468`). `moveTask` separately refuses every move out of DONE unless the task's kind is design (`dashboard/taskstate.go:165-167`).
  - With the change list as written, `review-again` always fails, so the head-moved and closed restarts cannot work.
  - `dashboard/taskstate.go` is not in the change list.
  - `moveTask` receives no rule, so the fix is a real choice: test the role and BlockReason inside `moveTask`, give it a rule, or bypass it. These differ in how narrowly DONE stays final.
  - `TestOnlyADesignLeavesDoneAndOnlyBySendBack` (`dashboard/taskstate_test.go:103-152`) pins this guard and is not mentioned.
- Recommendation: Add `dashboard/taskstate.go` to §7 and state the exact condition in both guards. One option is a shared predicate `reviewMayRunAgain(t)` (reviewer role and one of the two reasons), with the rule checked in `moveTaskWithLocked`. Say when BlockReason is cleared: it must be after the move, because the guard reads it. State whether the existing test stays unchanged, and update the "one exit from DONE" comments in `taskstate.go` and `runner.go`.

### A failed restart of a DONE card is reported as "started" - Severity: Major
- Affected scope: §4.2 step 3, lines 114-115 ("calls the existing `startReview`")
- Finding: `startReview` maps only PENDING, READY, BLOCKED, FAILED, CANCELED and "" to a "did not start" text. Every other status falls through to "Review of … started." (`dashboard/reviewnow.go:379-387`).
  - That was safe when the card could only be PENDING. Now a DONE card whose `ReadyReviewCard` is refused or errors is still DONE, so the operator is told the review started.
  - A card that reached DONE or REVIEW between the precheck and the lock gives the same false answer.
- Recommendation: Specify the change to `startReview`: DONE and REVIEW are "not started", with a text. Add a case to `TestReviewNowSaysWhyNothingStarted` or to one of the new tests.

### The button is offered while a re-review runs - Severity: Major
- Affected scope: §4.1 table, lines 88-96, against §1, lines 22-23
- Finding: §1 records the operator's choice as "never while one runs". The table tests "any reviewer card posted" and then only the first card's status.
  - If the first card is FAILED and `-r1` is DISPATCHED or RUNNING, the table offers `Review now`, while the §2 chip, which follows the latest card, says `reviewing`.
  - This state looks reachable: a person's review can start a revision without any GAOS review being posted (`dashboard/prrevision.go:662-690`).
  - A click moves the first card to READY and BR-38 then refuses the dispatch. The card is left queued for a second review of the same pull request.
- Recommendation: Add a line above the first-card lines: any reviewer card in DISPATCHED, RUNNING, AWAITING_INPUT or REVIEW gives no control and the "already running" refusal. Say what a PENDING or READY re-review does. Add the case to `TestReviewNowIsOfferedByCardState`.

### No phases, checkpoints or exit conditions - Severity: Major
- Affected scope: §7
- Finding: The work is one flat table. Two separable features share it: a read-only filter and chip (§2-3), and a state-machine change that can spend a turn (§4). No order, dependency or stable intermediate state is given, although §4.1 depends on the §2 outcome function and the shared constants.
- Recommendation: State phases, each with an exit condition. For example:
  1. Constants and `reviewoutcome.go`, with their two tests.
  2. Filter, chip and links, with the filter test.
  3. DONE guard, `ReadyReviewCard`, prechecks and `reviewNow`, with the three start tests.
  4. Documents, registers, counts and version, with the workspace check.

### No verification command or expected result - Severity: Major
- Affected scope: §7
- Finding: Six tests are named, but no command is. The template, documentation, register and version rows have no stated check at all. The drawer hint, the "Agent review" fact and the "Clear filters" condition appear in no test's "Asserts" column.
- Recommendation: Add a "Checked by" column. Give the Go test command and `deploy/check-workspace.sh` with their expected results. Assign the hint, the fact and the reset condition to `TestThePRReviewFilterAndChip`.

### Identifiers and counts are not allocated - Severity: Major
- Affected scope: §7, line 174 ("one decision, the test rows, the counts, the next minor version")
- Finding: No decision number, test-case ID, count or version is stated, so the implementer must allocate them. The repository now stands at:
  - D-145 as the highest decision;
  - TC-1270 as the highest case;
  - 1096 Go tests, hard-coded as a number and as words in `deploy/check-workspace.sh:117-122`;
  - 1261 cases, as words (`deploy/check-workspace.sh:133-134`);
  - version 0.105.0.
- Recommendation: State D-146, TC-1271 to TC-1276, 1096 + 6 = 1102 Go tests, 1261 + 6 = 1267 cases, and v0.106.0. Name which file carries each value. Give the decision's title and say that it amends D-143 and D-084.

### Published statements that become false are missing from the change list - Severity: Major
- Affected scope: §7, lines 173-174
- Finding: Two published pages contradict the change and are not listed.
  - `pustaka/docs/product/brd.html:1308` (BR-56) limits *Review now* to "a pull request with no review card".
  - `pustaka/docs/architecture/design-gate.html:192` calls the send-back "the one exit from `DONE`, for design tasks only".
  - The TC-1244 failure texts in `pustaka/docs/product/qa-test-plan.html:5442` belong to a test this design edits, and no amendment is stated.
- Recommendation: Add both pages to §7 with the replacement sentence for each. Say whether the TC-1244 row changes.

### Recovery texts still send the operator to the board - Severity: Nit
- Affected scope: §4.2, lines 139-140
- Finding: The design says the button is offered again after a refused gate. The toasts it reuses say "Start it from the board." and "Unblock it on the board." (`dashboard/reviewnow.go:381-383`).
- Recommendation: Give the new toast texts, or say that the old ones stay on purpose.

### Where a disabled button appears is not said - Severity: Nit
- Affected scope: §4.1, lines 95 and 98
- Finding: The list hides a disabled button (`dashboard/templates/backoffice.html:1895-1896`); only the drawer shows it (`:2097`). A canceled card's reason would therefore appear only in the drawer, and the design does not say so.
- Recommendation: Add "disabled buttons and their reason show in the drawer only, as today", or specify the list change.

### Chip placement and hover text are open - Severity: Nit
- Affected scope: §2, lines 45-46; §7, line 172
- Finding: The design does not give the chip's position among the existing tags or say whether it has a `title`. The `prs-tags` wrapper is conditional (`dashboard/templates/backoffice.html:1895`), and that condition must also change.
- Recommendation: State the order (for example, the review chip first), the new wrapper condition, and "no title" or its text.

**Solid sections**
- The §2 outcome table is ordered and covers every status.
- The seven `PRFilter{…}` literals are counted correctly.
- The task fold does replay `TaskMoved.To` whatever the rule.
- The alternatives and non-goals are real.

Counts: B=1 M=6 N=3

---

# Triage (author)

Paths and section numbers of the findings are revision 1's. C = comprehension, Z = zoom-out, K = critic, R = readiness.

| Finding | Severity | Disposition |
|---|---|---|
| C1, Z1, K1, R1 DONE restart refused by a second guard; SEC-4 | Blocker / Medium | PROPOSE FIX: the exception is dropped; a moved head ends FAILED (§2) |
| C2, K3, SEC-1 "posted" read from editable labels; Z7 | Major / Medium / Nit | PROPOSE FIX: the high path records the reason; labels only for older cards (§2, §3, §7) |
| C3, Z2, K2, R3 offered while a re-review is unfinished | Major | PROPOSE FIX: a line for other unfinished cards; the latest card is the one restarted (§5.1) |
| C4, K4 refreshed diff can pin a review to an unread commit | Major | PROPOSE FIX: only a card that cannot be starting is refreshed; the remaining instant is stated (§5.2, §7) |
| K5, SEC-3 the marker check fails open | Major / Medium | PROPOSE FIX: checked before the turn, unreadable is a refusal (§5.2) |
| R2 a refused restart reported as started | Major | PROPOSE FIX (§5.2) |
| SEC-2 label set during the click | Medium | PROPOSE FIX: re-checked under the lock for READY too; the instant before dispatch is stated (§5.2, §7) |
| C5, Z3, K6, R7 BR-56 and D-143 not amended | Major | PROPOSE FIX (§8). `design-gate.html` stays true, as DONE keeps one exit |
| K7 AWAITING_INPUT shown as reviewing | Major | PROPOSE FIX: own chip, and "Needs a person" (§3) |
| R4 no phases; R5 no commands; R6, C6, Z8 numbers and test files | Major / Nit | PROPOSE FIX (§8) |
| C7 DEFERRED; C8, SEC-6 replay; R9 disabled button; R10 chip place; K8 numbering | Nit / Low | PROPOSE FIX (§3, §5.1) |
| Z4 the closed restart is speculative | Nit | PROPOSE FIX: dropped |
| Z5 the chip repeats the Task column | Nit | DECLINE: the column shows the first card's raw status, not a re-review's |
| Z6 "Not reviewed" names a filter and a chip | Nit | DECLINE: the operator approved the label; the filter is the wider set and the table says so |
| R8 toasts send the operator to the board | Nit | DECLINE: the board stays a valid way |
| SEC-5 no actor on a start from READY | Low | DECLINE: the same on the board; the log names the account (§7) |
