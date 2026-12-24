# Security review: Review now after a canceled review card

Reviewed `<repository>/docs/designs/review-after-cancel.md`, revision 1. This was a static read: nothing was run and no credential file was opened. Paths under `dashboard/` and `pustaka/` are relative to `<repository>/`.

## What this proposes

- An auto-fix admin can press *Review now* on an open pull request whose latest reviewer card is `CANCELED` and which has no posted review.
- The click reopens the same card (`CANCELED` to `READY`), reads the current head and dispatches one paid AI run.
- The state table gains one edge. `moveTaskWithLocked` limits it to a new rule, `review-again`, and to pull-request reviewer roles.
- `restartReview` treats `CANCELED` as `FAILED`. The document says nothing else reopens a canceled card.

## How the existing system works, per this document

- `CANCELED` is terminal, and *Review now* refuses it.
- The canceled card keeps its dedup key, so no new first-round card can be planned. A re-review label needs an earlier posted review.
- *Review now* already restarts failed cards. It asks `startRefusal` again under the store lock, and `takeReview` lets one click through at a time.
- For a failed card whose post may have landed, it checks the forge before paying again.

## Trust boundaries

| Boundary | Result |
|---|---|
| Browser to dashboard | No new route. `reviewStarter` requires a session and the admin list, refuses a replay and caps the body at 8 KiB (`dashboard/reviewnow.go:175-195`). Canceling and relabeling have a weaker gate (SEC-2). |
| Dashboard to gateway | The start still goes through `MoveCard` and `dispatch`, so the readiness, parallel-limit, drift, dependency and egress gates apply (`dashboard/board.go:581-759`). SEC-1 can make the parallel limit undercount. |
| Dashboard to forge | Draft, fork and stranger checks run again on each click (`dashboard/reviewnow.go:480-492`). The check for a landed post is incomplete (SEC-1). |
| Dashboard to ArcadeDB | No schema or event-type change is proposed. |
| Public edge, deploy host | Not touched. |

No new origin, endpoint, credential, agent-writable file or published topology is proposed. I found no IDOR: `ReadyReviewCard` checks product, role and pull request (`dashboard/reviewnow.go:662-685`).

## Findings

### SEC-1 A card canceled while its review is being posted can be reopened under the old post - Severity: High
- Component: reviewer card state, parallel limit (BR-38), paid runs
- Evidence:
  - Design lines 31-32 check the forge only "when the card's reason is a post that may have landed", as for `FAILED`.
  - The post hook runs in its own goroutine after the card reaches `REVIEW` (`dashboard/runner.go:389-391`). A card in Review can be canceled (`dashboard/board.go:269-270`).
  - The outcome is written only after the post (`dashboard/prreview.go:984-1058`). `ResolvePRCard` refuses a `CANCELED` card, and that error is discarded (`dashboard/prreview.go:897`, `dashboard/prflow.go:911-960`).
  - `ResolvePRCard` does accept `READY` and `RUNNING` as starting states for `DONE` (`dashboard/prflow.go:915`).
  - `takeReview` and the poster's `claim` are separate locks (`dashboard/reviewnow.go:431`, `dashboard/prreview.go:681`).
- Attack path: No attacker is needed. A signed-in operator cancels a card in Review while its post is in flight.
  - **Later click:** a low or medium review lands, but the card has no reason and reads as not posted. *Review now* skips the forge check and pays for a second run. That run finds the card's existing marker and does not post its result (`dashboard/prreview.go:960-982`).
  - **Click during the post:** the first hook can move the reopened, `RUNNING` card to `DONE` while its new turn is live. The product's live-turn count then misses that turn. When it ends, `DONE` to `REVIEW` is refused, so its paid review is never processed.
  - `FAILED` does not have this problem, because it is written after the post ends. I rate this High rather than Medium because it can break BR-38.
- Remediation:
  - For every `CANCELED` card that has had an attempt, call `landed` whatever the reason says, and refuse if the forge cannot be read.
  - Refuse to reopen while the poster holds its claim on that card.
  - Tie the hook's final write to the run id it came from, so an old run cannot resolve a newer attempt.
  - Add tests for a cancel during the post with a later click, and with a click before the post returns.
- Effort: small

### SEC-2 Reopening can erase a secret or prompt-injection hold - Severity: Medium
- Component: held reviews (BR-80), authorisation
- Evidence:
  - A hold is a `needs-manual` label plus a reason (`dashboard/prflow.go:1238-1249`). `reviewNeverCloses` lists the reasons only a person may end (`dashboard/prflow.go:1182-1186`).
  - `startRefusal` checks the label, not the reason (`dashboard/reviewoutcome.go:201`). `Held` is true only in `REVIEW` (`dashboard/reviewoutcome.go:117`).
  - The label route needs only a signed-in session, and the label change has no status check (`dashboard/handlers_board.go:213-226`, `dashboard/prflow.go:852-900`).
  - `ReadyReviewCard` clears the reason (`dashboard/reviewnow.go:694`), and design line 30 keeps that.
- Attack path: A signed-in account that is not an admin cancels a held card and changes its label back to automatic. The page now offers *Review now* with no sign of the hold. An admin clicks, the reason is erased, and a pull request that tried to instruct the reviewer is read again. That result may be posted. Today the terminal state blocks this path.
- Remediation: Make `startRefusal` refuse a `CANCELED` card when `reviewNeverCloses(reason)` is true, whatever its label. If an override is wanted, show the hold, require an explicit admin confirmation and record the old reason in the event. Add secret, injection and lost-gap cases to TC-1523.
- Effort: quick-win

### SEC-3 Another button also reopens a canceled card - Severity: Medium
- Component: repository card merge sheet, paid-run consent
- Evidence:
  - Design lines 19-20 say nothing but *Review now* reopens a canceled card.
  - `startOwnReview` does not return early for `CANCELED`, and it reaches `reviewNow` (`dashboard/reviewnow.go:231-255`). Only `startRefusal` stops it today, and the design removes that refusal.
  - It is called as the last step of opening a repository card's pull request (`dashboard/repository_pr_run.go:437-448`). That step is also reached by *Try again* (`dashboard/handlers_repository_pr.go:159-162`).
- Attack path: A pull request opens but its label or reviewer step fails. Its review card is planned by the forge event, and an operator cancels it. An admin then presses *Try again* to repair the failed step, which reopens the canceled card and starts a paid run. The stated control does not hold, and TC-1523 does not cover this path.
- Remediation: Pass an explicit "a person asked for this review" flag from the *Review now* handlers, and let only that flag reopen `CANCELED`. Otherwise, document this path and put the paid-run text beside the button. Test `startOwnReview` in either case.
- Effort: small

### SEC-4 The new exit from CANCELED is guarded in one layer only - Severity: Low
- Component: task state machine
- Evidence:
  - Design lines 26-28 put the role and rule check only in `moveTaskWithLocked`.
  - The `DONE` exit also has a check inside `moveTask` (`dashboard/taskstate.go:162-167`).
  - `canMoveTask` would answer yes for any canceled card of any role (`dashboard/taskstate.go:150`).
  - Two existing tests assert that `CANCELED` to `READY` is illegal, and the design does not list them (`dashboard/taskstate_test.go:48`, `dashboard/taskstate_test.go:119`).
- Attack path: None today, because `legalMove` refuses canceled cards first (`dashboard/board.go:253`). A future caller of `moveTask` or `canMoveTask` could revive any canceled task.
- Remediation: Also refuse the edge in `moveTask` for roles that are not pull-request reviewers. Name both tests in section 5, and replace their assertions with role and rule checks.
- Effort: quick-win

### SEC-5 The spending rule is not listed for amendment - Severity: Low
- Component: BRD, authorisation record
- Evidence: BR-56 defines who may start a paid turn. Its D-158 amendment says *Review now* also starts a later round "that failed or never started" (`pustaka/docs/product/brd.html:1311`). Design line 55 lists D-174, the changelog and `integrations/pr-agents.html`, but not the BRD.
- Attack path: None directly. A later reviewer comparing the code with BR-56 would find a paid start the rule does not describe, and could not tell whether it was authorised.
- Remediation: Add a BR-56 amendment for D-174 that names the canceled card, the admin-only click and the limits from SEC-2 and SEC-3.
- Effort: quick-win

## Checked, no finding

- **Other automatic moves:** they call `moveTaskLocked` with other rules, so the proposed guard refuses them.
- **Working cards:** the board refuses to cancel a card in the Working column (`dashboard/board.go:267-268`), so an ordinary cancel does not leave a live turn behind.
- **Unattended start:** a reopened card left `READY` may be started later without a person. The design states this, and failed cards already behave the same way.

Counts: Critical=0 High=1 Medium=2 Low=2
