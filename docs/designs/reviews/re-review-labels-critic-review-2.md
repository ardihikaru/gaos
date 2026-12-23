# Design review: re-review-labels.md (revision 2)

Reviewed: `docs/designs/re-review-labels.md`

Line references are to files in `dashboard/`, unless a full path is given. I read the source and ran nothing. Statements about how GitHub behaves, and about Brain Town's pull request 66, could not be checked from this repository.

**Strongest counter-argument.** The feature exists to lift a merge block, and it does that on silence. The model is told not to list fixed points, so "I checked it and it is fixed" and "I never looked" give the same text. Every condition in §6 checks what GAOS gave the model. None checks what the model did with it.

### The block is cleared on silence about the earlier points - Severity: Major
- Affected scope: §5 (contract text), §6 (`reviewClears`), §10 row 2, BR-83
- Finding and rationale:
  - The contract says "Do not list points that were fixed". `reviewClears` then accepts `none` with no finding marks.
  - A lazy or truncated answer such as "No coding policy violation found." therefore dismisses a critical block.
  - §10 says this "cannot be detected". That holds for a new problem, but not for the earlier points, because GAOS knows exactly which reviews it handed over.
- Recommendation:
  - Require positive evidence in a machine-read part of the reply that GAOS strips before posting: one line per earlier point, `fixed` or `open`.
  - Write the clear mark only when every point is accounted for and none is open.
  - If the operator accepts clearing on silence, state that in §10 and in BR-83.

### The build order cannot work - Severity: Major
- Affected scope: §12, phases 1 to 5
- Finding and rationale: §12 says the phases are built in order and each ends with passing tests. As listed, that is impossible:
  - **Phase 1** owns test 3 (the label comes before the context), but that code is in `prflow.go`, listed in phase 2. `NoteAddedLabels` and the `Labels` fields it writes are also phase 2 (`pullrequests.go`, `store.go`, schema 33).
  - **Phase 2** owns test 7 (the event and the poll plan one card), but `reReview` and `PlanRequestedReview` arrive in phase 3.
  - **Phase 3** adds a store method without listing `store.go`, where the `Store` interface declares `PlanReReview` (`store.go:285`). It also needs the issue-events read, but `github_reviews.go` is only in phase 1. Test 11 covers waiting titles on a row, but `prview.go` is phase 5.
  - **Phase 4** needs the dismissal call, but lists no GitHub client file.
- Recommendation: Put stored labels and the schema first, then label writing, then planning, and only then the event and poll triggers. Repeat a file in every phase that touches it, and move tests 3, 7 and 11 to match.

### Row 4 blocks pull requests the revision loop will never review - Severity: Major
- Affected scope: §4 table row 4; §7 title "The fix loop reviews this pull request."; BR-69 change
- Finding and rationale:
  - The loop counts as on unless `RevisionRefusal` is `off`, `unassigned` or `autofix-off`. The function also returns `not-target` and `cap` (`prrevision.go:239-240`, `257-258`).
  - `not-target` means the loop never acts on that repository.
  - At `cap`, GAOS has already posted that "a person takes over" (`prrevision.go:1002`).
  - In both cases the label waits forever while the page says the loop is reviewing. This is also when a person most needs the label.
- Recommendation: Wait only while the loop can still act. Treat `not-target` and `cap` as "loop not active", and apply the same test to the footer rule in §6.

### Row 4 cannot be decided from the method's inputs - Severity: Major
- Affected scope: §4 steps 2 and 6; `PlanRequestedReview(ctx, productID, owner, repo, n, k+1, actor)`
- Finding and rationale:
  - `agentAuthored` needs the pull request's labels and head branch from a `ghPR` (`prrevision.go:160-184`). The signature passes neither.
  - The row's stored `Labels` can be empty or up to an hour old. A fix pull request has no row at all (§3).
  - Two engineers would build this differently. A wrong answer lets the loop and the label both plan rounds.
- Recommendation: Pass an `agent bool` computed from the pull request read in step 3. Say what step 2 uses before that read, and name the read-only method step 2 calls.

### One early or failed read can block a request until the next push - Severity: Major
- Affected scope: §4 steps 4 and 5
- Finding and rationale:
  - The `pr.labeled` event triggers an immediate read of the issue events. If GitHub's list does not show the new event yet, the result is "No event: refused". That answer is kept per head and "not asked again until a push".
  - The developer has already pushed the fix, so the request stalls until an unneeded commit or a restart.
  - The same cache ignores a maintainer who re-adds the label after a triage account was refused.
  - The steps do not say what a timeout, a 5xx or a rate limit does to the remembered head.
- Recommendation:
  - Cache only a definite refusal, keyed by the labeled event's id.
  - Never cache "no event" or a failed read.
  - Limit step 4's remembered head to the "no new commit" result.

### A review that landed after a transport error never clears its block - Severity: Major
- Affected scope: §6 "Clearing" and its restart claim
- Finding and rationale:
  - When the post returns an error, `afterRun` ends the card as FAILED and returns (`prreview.go:973-985`), so `clearBlocks` is never reached.
  - Review now then finds the landed review, calls `HoldReview` and answers "already posted" (`reviewnow.go:516-529`). It does not clear either.
  - The review on GitHub carries the clear mark, so it has no "still blocks" sentence and nobody is told. The round is used up.
  - `resumeReviews` does not help, because it takes only cards in Review (`prreview.go:1059`).
- Recommendation: Call `clearBlocks` from the "found on the forge" branch of `restartReview` too, and add this case to test 18.

### The 16 KiB limit defeats clearing for large reviews - Severity: Major
- Affected scope: §5 (cut at 16 KiB, `Seen`), §6 row "every standing block is in `Seen`"
- Finding and rationale:
  - One review body may be 16,000 bytes (`prReviewMaxBody`, `prreview.go:26`). With inline comments, the summary repeats a bullet per finding on top of the comment text (`prinline.go:142-152`).
  - One large review can therefore exceed the limit. In round 3 two standing blocks share it.
  - Catalog reviews need a code example per finding, so they are long. The pull requests with the most findings are the least likely ever to clear.
  - `renderFindings` returns the ids of all reviews, including withheld ones, plus one joined string (`prrevision.go:557-584`). `Seen` cannot be derived from that.
- Recommendation: Size the limit for two full reviews with their comments, and place standing blocks before any other review. Specify a renderer that reports, per review, whether it is whole.

### The documentation and rule changes miss existing text - Severity: Major
- Affected scope: §12 phase 6 file list; "Rules"
- Finding and rationale:
  - `pustaka/docs/integrations/agents.html:119-120` says GAOS reviews a pull request once and never dismisses. The file is not in the change list, so a published page would contradict BR-83.
  - The BR-61 edit replaces "reviews once", but that phrase is not in BR-61 or anywhere in `brd.html`.
  - BR-56 allows Review now only on a pull request "the agent has not reviewed". §7 lets it restart a failed round 2 after a posted round 1. The BR-56 edit does not cover that.
- Recommendation: Add `agents.html`. Quote the real sentence each rule edit replaces, and extend BR-56 to a later round that failed.

### Fix pull requests stop being polled after 30 days, not 90 - Severity: Nit
- Affected scope: Terms ("Poll"), §3, §12 (guide text "is not seen after 90")
- Finding and rationale: `pollOne` stops at `fixPRPollLifetime`, which is 30 days (`fixprpoll.go:27`, `314-323`). Only rows run for 90.
- Recommendation: State both limits, in the design and in the guide.

### `pollOne` cannot call `reReview` where it stands - Severity: Nit
- Affected scope: §3, third bullet
- Finding and rationale: After its read, `pollOne` holds `p.mu` through a deferred unlock and returns early when the state is unchanged (`fixprpoll.go:332-362`). A call at the end would be skipped in the usual case. A call before the return would hold the poller's lock across GitHub reads.
- Recommendation: Say that the call runs after the lock is released, and on the unchanged path too.

### Fix rows cannot show a requested re-review - Severity: Nit
- Affected scope: §3 ("Its labels are not stored"), §7 "re-review waiting" and the filter
- Finding and rationale: A fix row gets only the labels GAOS put on. It never shows "re-review waiting" and never matches the `#1-re-review` filter, although §3 makes the label work there.
- Recommendation: Store the labels on the fix record, or list this as a limit in §11.

### Outdated comments may lose their line number - Severity: Nit
- Affected scope: §5, inline comments through `renderFindings`
- Finding and rationale: `ghReviewComment` reads only `line` (`github_reviews.go:32-36`). To my knowledge GitHub leaves that empty once the line has changed, which is normal after a fix. The text would then read `path:0:`. The summary bullet still names the place.
- Recommendation: Read `original_line` as a fallback, and test it.

### The stated call cost is too low - Severity: Nit
- Affected scope: §10, last row ("at most six more per push")
- Finding and rationale: One pass can make one pull request read, one reviews read, up to five event pages and one permission read. That is eight, before the context reads. `prepare` also runs before the remembered-head check, so a waiting label costs one read per poll, not per push.
- Recommendation: Correct the number and the unit.

**Solid**
- The claimed numbers are free: D-156, BR-82, TC-1390 and `schema/32` are the current maximums.
- The 25 tests match TC-1391 to TC-1415.
- The count of 21 offered labels is right.
- `stripMarkers` already removes the shape of the clear mark.
- `cardPosted` still reads the extended reason as posted.
- The alternatives and non-goals are real.

Counts: B=0 M=8 N=5
