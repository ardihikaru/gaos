# Security review: docs/designs/pr-review-filter.md (revision 1)

All paths below are relative to `the repository root`.

## What this proposes

- **An outcome per pull request.** A pure function reads the stored reviewer cards (status, labels, `BlockReason`) and says whether the agent's review was posted, held, failed, running or never started. The Pull requests page shows it as a chip, a drawer fact and a `review=` filter.
- **A wider *Review now*.** Today the button works only when no first card exists. It would also restart an existing first card in PENDING, READY, FAILED or BLOCKED, or in DONE when it ended because the head moved or the pull request closed.
- **How a restart works.** The click re-reads the pull request and its diff. It moves the same card to READY and dispatches through the board's existing path. Leaving DONE needs a new exception under the rule `review-again`.
- **What does not change.** No route, event type, status, schema or outbound origin is added.

## How the existing system works, per this document

- A delivered pull request plans a reviewer card keyed `owner/repo#n:<job>`. The agent's reply goes through `afterRun`, which posts, holds or fails the review and records the ending in the card's status, labels and `BlockReason`.
- *Review now* is limited to auto-fix admins, claims the pull request while in flight, and allows ten starts a minute. It refuses drafts, forks, strangers and closed pull requests.
- Dispatch applies the switch, runner, readiness, one-live-turn (BR-38), drift (BR-39), context and egress (BR-32) gates.
- DONE is final except for a design's send-back. A marker in the posted review is meant to prevent a second post.

Both sections could be paraphrased, so there is no comprehension finding.

## Trust boundaries touched

| Boundary | Authenticates | Authorises | Validates | If the far side fails |
|---|---|---|---|---|
| Browser to dashboard | HMAC-signed session, checked at the gate (`dashboard/auth.go:370-400,668-691`) | Auto-fix admin list (`dashboard/reviewnow.go:168`); read-only accounts and cross-origin posts refused at the gate | 8 KiB body limit, parsed ref, stored row lookup by product | n/a |
| Dashboard to forge (read) | Existing review token | n/a | Draft, fork and association gates (`dashboard/prflow.go:1097-1113`) | 424, card untouched |
| Dashboard to gateway and provider | Unchanged | Dispatch gates | Egress pass, `Screen` (`dashboard/runner.go:667`) | Card READY or BLOCKED |
| Dashboard to forge (post) | Existing review token | n/a | `screenBody`, marker check | See SEC-3 |

**Checked, with no finding:**
- **Identity.** The admin rule can be implemented. `signedIn()` now verifies a signed session, so the older statement that the cookie checks nothing no longer applies.
- **CSRF.** The route is covered by `crossOriginOK` (`dashboard/auth.go:720-736`).
- **IDOR.** The row is looked up within the product, and ownership is re-checked (`dashboard/reviewnow.go:219-243`).
- **Filter input.** `review` is matched against a closed list, so free text does not reach the page.
- **Egress.** A restarted BLOCKED card is screened again on dispatch.

## Findings

### SEC-1 "Posted" is inferred from labels that any write account can set - Severity: Medium
- Component: review outcome (§2) and the *Review now* authorisation table (§4.1)
- Evidence: `docs/designs/pr-review-filter.md:34-36` relies on `afterRun` being the label's only writer after a post. `dashboard/handlers_board.go:213-226` lets any signed-in account with write access set `pr-review:*` and `severity:*`, with no admin check. `dashboard/prflow.go:732-743` does not reserve either family. OQ-37 records this as open (`pustaka/docs/product/open-questions.html:913-919`).
- Attack path:
  - **False "reviewed".** A non-admin account, by mistake or on purpose, sets `pr-review:needs-manual` and `severity:high` on a card that ended DONE as head-moved or closed. The page then shows `reviewed · high`, the pull request leaves "Not reviewed", and *Review now* answers "already reviewed". No review was ever posted. This gives false assurance and lets a non-admin block an admin action.
  - **The reverse.** Correcting the severity or the `pr-review` label on a card that was posted makes it read as not posted.
  - **Lost hold.** The `secret-held` exclusion can also be lost. A held card can be redone from the board, and a later unblock clears `BlockReason` (`dashboard/board.go:246-247,444-447`) while the label stays.
- Remediation: Take "posted" from a fact only `afterRun` writes. The simplest is to record a `review posted` or `changes requested` reason on the high/critical path as well. That path writes no reason today (`dashboard/prreview.go:776-784`). Check that `resumeReviews` and `finishMergedReviewLocked` still behave. Keep the label rule only as a fallback for old cards, exclude the head-moved and closed reasons from it, and state in §6 that it can be spoofed. Add a test in which an operator sets both labels on an unposted card.
- Effort: small

### SEC-2 A "person reviews" label set during the click does not stop the dispatch - Severity: Medium
- Component: `ReadyReviewCard`, `startReview`, board dispatch
- Evidence: `docs/designs/pr-review-filter.md:119-129` re-checks the card under the lock, but "Any other status changes nothing", and READY is not in the move table. `dashboard/reviewnow.go:364-366` dispatches whenever the call returned no error and the card is READY. `dashboard/board.go:527-654` never calls `labelsAllowDispatch`.
- Attack path: An admin clicks *Review now* on a READY card. During the forge reads (deadline 90 s, `dashboard/reviewnow.go:20`) a colleague sets `pr-review:manual` to keep the agent off. `ReadyReviewCard` changes nothing and returns no error, the card is still READY, and it is dispatched. The diff goes to the provider and a turn is spent against a person's explicit instruction. `afterRun` then exits early because the auto label is gone (`dashboard/prreview.go:667`), so nothing is posted.
- Remediation: State that `ReadyReviewCard` evaluates the full §4.1 table under the lock for every status, READY included, and returns a rejection when the table refuses. `startReview` must stop on that rejection. To close the remaining gap between the two locks, pass a claim to `dispatch` that re-checks the labels (the `dispatchClaim` hook exists, `dashboard/board.go:518-521`). Test a label change made between the precheck and the start.
- Effort: small

### SEC-3 "No duplicate post" is not guaranteed, and the marker can suppress a new review - Severity: Medium
- Component: posting after a restart (§4.2)
- Evidence: `docs/designs/pr-review-filter.md:135-136`. `alreadyPosted` returns false when the login or the review list cannot be read (`dashboard/prreview.go:645-652`), and it is skipped when the fresh read failed (`dashboard/prreview.go:747`). The marker is matched on the card id alone (`dashboard/prreview.go:653-660`).
- Attack path:
  - **Suppressed findings.** A post reaches the forge but is recorded FAILED. The author pushes new commits, and an admin restarts the same card on the new diff. The new run finds a critical issue, but the old marker matches, so nothing is posted. The card is treated as posted, while the forge shows only the older, possibly milder review. This design makes restarting on a new head a normal action, so the case becomes more likely.
  - **Duplicate post.** If the forge is failing when the check runs, the check fails open and a second `REQUEST_CHANGES` can be posted.
- Remediation: On a restart, check the marker before spending the turn. If it is found, resolve the card as posted and say so. If the reviews cannot be read, refuse with the existing 424. Alternatively, add the reviewed head or the attempt to the marker, so only a review of the same commit suppresses the post. In either case, change §4.2 to state what the check does when the forge is unreadable.
- Effort: small

### SEC-4 The DONE exception misses a second guard, inviting a broad loosening - Severity: Medium
- Component: task state machine
- Evidence: `docs/designs/pr-review-filter.md:129-133,171` changes only `moveTaskWithLocked` and cites the transition table as sufficient. `dashboard/taskstate.go:165-167` separately refuses DONE to READY for every task that is not a design, and `dashboard/runner.go:468` calls it. `dashboard/taskstate.go` is not in the change list, and `dashboard/taskstate_test.go:104-112` asserts this guard.
- Attack path: As designed, the restart from DONE is always refused. An implementer who finds this mid-build is likely to relax `moveTask`, which knows neither the rule nor, by design, the caller. That would weaken the "DONE is final" defence for other cards, and the two guards exist so that one mistake does not reopen finished work.
- Remediation: Add `dashboard/taskstate.go` and its test to §7 and specify the exact predicate. It should require a reviewer role, a valid pull-request key, and a `BlockReason` equal to one of the two shared constants. Keep the `review-again` rule check in `moveTaskWithLocked`. Evaluate the predicate before `BlockReason` is cleared. Test that `review-again` is refused for a DONE reviewer card with a posted reason and for a non-reviewer card.
- Effort: quick-win

### SEC-5 A start from READY leaves no actor in the event stream - Severity: Low
- Component: audit trail for a spending action
- Evidence: `docs/designs/pr-review-filter.md:119-129` records the actor on the move to READY, but a card already in READY makes no such move. The dispatch drops the actor: `dashboard/board.go:388-390` calls `dispatchNow` without it, and `dashboard/board.go:639` moves the card with an empty payload.
- Attack path: An admin starts a paid turn on a READY card. The only trace of who did it is a process log line (`dashboard/reviewnow.go:208`), so the action cannot be attributed from the record.
- Remediation: Carry the actor alias on the `TaskMoved` event of the dispatch for this route, or state the gap in §6.
- Effort: small

### SEC-6 The §4.1 table omits the replay rule - Severity: Low
- Component: Pull requests page, replay view
- Evidence: `docs/designs/pr-review-filter.md:85-100` lists the states that offer a button and does not mention replay. Today a replay view offers none (`dashboard/reviewnow.go:128-130`), but that check comes after the existing-card branch being replaced (`dashboard/reviewnow.go:122-124`).
- Attack path: No write is possible, because the route refuses a replay (`dashboard/reviewnow.go:172-175`). An implementer following the table could still show an active control on a historical view.
- Remediation: Add "a replay view: none" as the first line of the table, and cover it in `TestReviewNowIsOfferedByCardState`.
- Effort: quick-win

## Summary

There is no Critical or High finding, so the security criterion does not block approval. The design adds no endpoint, origin or credential path. SEC-1 to SEC-4 should be resolved in the design text before implementation. SEC-4 also means the head-moved restart cannot work as written.

Not verified: no test was run, and no credential, environment or admin-list file was opened. The deployed values of `GAOS_RUNNER`, `GAOS_AUTOFIX_ADMINS` and the unattended-start product list are therefore unknown.

Counts: Critical=0 High=0 Medium=4 Low=2
