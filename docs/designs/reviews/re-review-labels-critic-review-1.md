# Design review: `docs/designs/re-review-labels.md` (revision 1)

**Strongest counter-argument.** The feature exists so a developer can get a stale block removed without a maintainer. As written, the rule that removes the block is weaker than the "clean" test GAOS already ships. In several ordinary cases (a restart, a large diff) a good re-review leaves the block in place and tells nobody. The design is therefore too loose where it is unsafe and silent where it fails.

All paths below are relative to the repository root unless absolute.

### The clear mark is weaker than the existing clean-review test and can lift a block over a reported finding - Severity: Blocker
- Affected scope: §6 "The clear mark"; §10 row 2
- Finding and rationale:
  - The conditions check the severity the model *declared* and the severity posted, plus `gapped`. They never check the body.
  - `reviewVerdict` (`dashboard/reviewverdict.go:55-71`) exists because a declared severity cannot be trusted. It also calls `saysFinding(raw.Body)` and refuses when `sorted.Dropped > 0` unless every item is tagged none.
  - **Without a catalog:** `sortedUp` is nil and nothing reconciles the header with the body. A reply of `severity: low` whose item says `(high)` passes every condition and dismisses the block.
  - **With a catalog:** if the declared severity is `none` or `low`, an uncited `(medium)` item goes to `Dropped`, not `Gaps` (`dashboard/policygap.go:183-190`). `gapped` stays false and the block falls.
  - "None was lost" could mean `gapLost` or `Dropped`. Two engineers would implement it differently.
- Recommendation:
  - Define one function beside `reviewVerdict`. Require the worst severity tag in the raw body to be below medium, no gap, no injection, and no dropped item tagged medium or worse or left untagged.
  - Replace "none was lost" with the exact field names, and add a test for each mismatch.

### A restarted re-review never receives the previous review - Severity: Major
- Affected scope: §5 (first paragraph); §4 "A round that is planned is used up"; §7 `startRefusal`
- Finding and rationale:
  - The previous review is read in `fetchContextKey`. The recovery path the design relies on, Review now on a failed round 2, goes through `restartReview`. That calls `readContext` and `f.ctx.put` directly (`dashboard/reviewnow.go:533-545`) and never calls `fetchContextKey`.
  - `readContext` takes no key or round (`dashboard/prflow.go:950`), so it cannot tell that it is serving a re-review.
  - The restarted reviewer is told to check `previous-review.md`, which is absent. The promised one-line explanation is absent too, and the run can still clear the block.
- Recommendation: Put the read in a function that both paths call with the card's key. Name `restartReview` in §5 and §12, and test a restarted round 2.

### A block can be cleared although the reviewer never saw the points behind it - Severity: Major
- Affected scope: §5; §6 clear mark conditions and Clearing step 4
- Finding and rationale:
  - The previous review may be withheld by a secret detector, unreadable, or cut at 16 KiB. "The review still runs", and none of these cases stops the clear mark.
  - Only the *newest* marked review is passed on. A round 1 point that round 2 missed is invisible in round 3, yet step 4 dismisses *every* older block.
  - The only protection left is that a second model run finds the same problem unaided.
- Recommendation: Add the condition "every review that would be dismissed was given to the reviewer whole". Pass all of this account's standing `CHANGES_REQUESTED` reviews, not only the newest.

### A good re-review that does not earn the mark leaves the block standing, silently - Severity: Major
- Affected scope: §6 "The clear mark", "Clearing" step 3, the footer
- Finding and rationale:
  - The mark needs the context to be in the cache, `Whole` and not `Moved`. The cache is in memory, bounded at 64 entries and lost on restart (`dashboard/prreview.go:485-494`).
  - `Whole` is false for any pull request with a binary file or a patch GitHub shortened (`dashboard/reviewverdict.go:27-53`). Such a pull request can never be unblocked by GAOS.
  - A push between the post and step 3 also ends in "None: stop".
  - Only a refusal by GitHub is reported to a person. In the other cases the developer sees "Review 2 of 3 · commit", no finding and a standing block. A severity `none` review has no next-step text, and §4 step 3 refuses another round without a new commit.
- Recommendation: When a re-review is below medium and an own block still stands, say so in the footer with the reason and the next step, and notify the default recipient. List the never-clearable cases in §10.

### On an agent's pull request a labelled round takes the revision loop's round, so a pushed commit goes unreviewed - Severity: Major
- Affected scope: §4 "A label on a pull request of the revision loop…", "Both count towards the same numbers"
- Finding and rationale:
  - `finishRevision` for revision `k` calls `PlanReReview(k+1)` (`dashboard/prrevision.go:994-1000`), which answers the existing card's id when the key exists (`:438-440`).
  - Sequence:
    1. `#1-re-review` plans and posts round 2, with a low or medium finding.
    2. The loop plans its first revision and pushes a commit.
    3. The loop asks for round 2, finds the finished card and logs it as planned.
    4. It sets `ReviseDone`, and nothing reviews the pushed commit.
  - This breaks BR-69, "and then reviews again" (`pustaka/docs/product/brd.html:1318`).
  - `reviseCap` can be as high as 10, so "at most three AI reviews of one pull request" (decision 2) is also untrue there.
- Recommendation: Either refuse the labels while the loop is active for the product, or make the loop take the next free round number. State which, and scope decision 2 accordingly.

### GAOS's own fix pull requests have no polled row, so "the poll alone does the work" is false for them - Severity: Major
- Affected scope: §3 last bullet; §4 opening paragraph and "Wait writes nothing. The next poll asks again"; §2 "The poll repairs"
- Finding and rationale:
  - `reviewRowLocked` writes no review row when the pull request is a fix record (`dashboard/pullrequests.go:376-382`). Those are followed by `pollOne`, which neither calls `recordRow` nor reads labels (`dashboard/fixprpoll.go:306-376`).
  - On exactly the pull requests that get `ai-unit-test-worker`, a re-review depends on one event. If that event meets any "wait" (no new commit, a full cap, an unfinished review), nothing asks again.
  - "Label first and push later also works" is false here, and so is the label repair.
  - §7 adds that a fix row has no labels stored, so the page cannot show that a re-review was asked for.
- Recommendation: Have `pollOne` carry labels and call `reReview`, or list fix pull requests as a non-goal and leave the invitation out of their footer.

### `AdvancePullRequest` is the wrong writer for labels GAOS adds - Severity: Major
- Affected scope: §3 second bullet; §2 "The poll repairs"
- Finding and rationale:
  - `LabelsSeen` must include labels "added", and both fields are "written by `AdvancePullRequest`". That function sets `cur.CheckedAt = f.CheckedAt` unconditionally (`dashboard/pullrequests.go:257`).
  - `prFlow` adds `ai-initial-review` at planning time, before any poll. Calling this writer with zero resets the check time. Calling it with now marks the row as checked before its template was read, which BR-64 forbids because it silences the template alerts (`brd.html:1316`, TC-851).
  - If `prFlow` records nothing, a label that a person removes before the first poll is put back. That contradicts "a label a person took off stays off".
- Recommendation: Name a separate store method that only adds to `LabelsSeen`. Say who calls it after each successful write, and list it in §12.

### A canceled round, or one finished without a post, ends re-reviews with no way out - Severity: Major
- Affected scope: §4 table rows 2 and 4; "A round that is planned is used up"; §7 chips
- Finding and rationale:
  - Only "fails or is blocked" is covered. A canceled card is final (`dashboard/reviewoutcome.go:161`, `:179-180`). A card can also be DONE with nothing posted, for example "pull request closed" followed by a reopen (`dashboard/prreview.go:909-911`).
  - In both cases row 2 treats the round as existing, and row 4 makes the next label wait forever on `review-unfinished`.
  - The page shows "re-review waiting… for the review before it to finish", which will never happen. The chip rules also omit a canceled later round.
- Recommendation: Define the outcome for a canceled and for a done-but-unposted round. Either the next label may proceed from the last *posted* round, or the page says that re-reviews have ended and why.

### Waiting while the AI switch is off contradicts BR-77 - Severity: Major
- Affected scope: §4 table row 3; §12 docs row
- Finding and rationale:
  - BR-77 says that while the switch is off, a message from outside that would give an agent work "is dropped with a bell notice" (`brd.html:1326`). `PlanRevision` and `planPullRequestCardsLocked` both do this through `aiDropLocked`.
  - The design writes nothing and gives no notice. It then plans every waiting re-review by itself once the switch returns, and on a product listed for unattended work they start.
  - BR-77 is not among the rules listed as amended.
- Recommendation: Follow BR-77, or amend it explicitly and describe the paid backlog that starts when the switch is turned on.

### The new rule and the amendments are named but never written - Severity: Major
- Affected scope: header "Numbers claimed"; §12 docs row
- Finding and rationale:
  - BR-83 is claimed without its text. BR-56, BR-61, BR-69 and BR-74 are "amended" with no wording.
  - These are the constraints being changed. BR-69 says GAOS "never approves, merges or dismisses". BR-74 says a refused pull request is marked waiting and is never overtaken, while §4 row 8 marks nothing, so newer pull requests can take the room repeatedly.
  - `docs/designs/README.md` rule 6 requires that nothing is left undecided, and the operator cannot approve rules that are not shown.
- Recommendation: Add a short section with the text of BR-83 and one sentence per amendment, including whether a waiting re-review has a place in the cap's queue.

### The Brain Town event is asserted without evidence, and its subscription step is missing - Severity: Nit
- Affected scope: §3, `pr.labeled`; §12 deploy row
- Finding and rationale:
  - The payload fields carry no source and are not labelled as an assumption. I found no other mention in the consumer code, the design documents or the integration pages I searched.
  - `pustaka/docs/integrations/pr-agents.html:254-255` says the Brain Town consumer must itself be subscribed to each type. An instance that sets `BRAIN_TOWN_CONSUMER_TYPES` will not get the new default either.
  - "`prod.env.example` when it lists the consumer types" leaves a checkable fact open. No `.example` file under `deploy/` that I searched lists it.
- Recommendation: Cite the source or mark it as an assumption, add the two operator steps, and settle the file list.

### Two label descriptions do not match when the label is added - Severity: Nit
- Affected scope: §2 label table
- Finding and rationale:
  - `ai-initial-review` says the review "was started", but it is added when the card is *planned*. On a product without unattended starts the card may never run, and GAOS never removes the label.
  - `ai-unit-test-worker` goes on fixes for `DefectKindUnit`, a failing unit check (`dashboard/defects.go:43-45`) answered by the fixer. It is not the separate `unit-test` role (`dashboard/prflow.go:108`), so "AI unit-test worker" can mislead.
- Recommendation: Use "was planned" and "An AI fixed a failing unit test here", or explain the chosen words.

### Small gaps in anchors, reasons and measures - Severity: Nit
- Affected scope: §5; §2 table, last row; whole document
- Finding and rationale:
  - `renderFindings` is at `dashboard/prrevision.go:557`, not 565.
  - "`Round int` (from the card's key, through the part's presence…)" names two different sources.
  - Labelling the *issue* `ai-assisted` appears in neither §1 nor the operator's decisions.
  - There is no success measure and no rollback note.
- Recommendation: Correct the line, name one source for `Round`, give the reason for the issue label, and add one line each on success and rollback.

**Solid sections.**
- The marker mechanism holds: `stripMarkers` does remove `<!-- gaos-clear -->`, and a restart between the post and the dismissal is recoverable.
- The label counts agree (20 card labels plus 6), and `schema/33` and TC-1391 follow the highest numbers I found.
- The alternatives are real, and the non-goals are listed.

Counts: B=1 M=9 N=3
