# Filter pull requests by agent review, and start a missing review

Status: **Approved** by the operator on 2026-12-22 (revision 2, after round 1: `reviews/pr-review-filter-review-1.md` with the triage at its
end, `reviews/pr-review-filter-security-review-1.md`).

Terms. A **reviewer card** is a task of a reviewer role whose de-duplication key is `owner/repo#n:<job>`
(`dashboard/prreview.go:517`). Its job is `pr-reviewer` (the first card), `pr-reviewer-r<k>` with k from 2 (a re-review,
D-112, `dashboard/prrevision.go:428`) or `pr-reviewer-merged` (a review at merge, D-116) (`dashboard/prflow.go:48-52,994`).
The **latest card** is the review at merge, else the highest k as a number, else the first card. An **auto-fix admin**
is an account on the list `GAOS_AUTOFIX_ADMINS` names. **Posted** means GAOS put the agent's review on the forge.
**BlockReason** is the card's stored reason text, used for any outcome, not only a block.

## 1. The problem

1. The Pull requests page filters by product, state and kind (`dashboard/prview.go:35`). Kind "Review" means "GAOS
   tracks this for review", so the operator cannot list which pull requests the agent has reviewed.
2. The card's status does not answer it. A card is DONE with no review when the pull request closed first or its head
   moved (`dashboard/prreview.go:725,766`) or it merged first (`dashboard/prflow.go:1032`). A posted high or critical
   review leaves its card in REVIEW with no stored reason (`dashboard/prreview.go:774-784`).
3. *Review now* (D-143) is offered only when no first card exists (`dashboard/reviewnow.go:122`). A review that failed,
   is blocked or never started has to be restarted on the board; one whose head moved cannot be restarted at all,
   because it ends DONE and DONE is final for it (`dashboard/runner.go:465`, `dashboard/taskstate.go:165`).

The operator chose: the click starts the review inside GAOS and writes no forge label; it is offered when there is no
card or the review failed or did not start, never while one runs or after one is posted.

## 2. Recording what happened

Two endings of `afterRun` change, so the page reads a fact instead of guessing:

- **A posted high or critical review records it.** `HoldReview` (`dashboard/prflow.go:1070`, `store.go:169`,
  `store_arcade.go:559`) takes the reason as a parameter. The secret hold passes `secret-held` as today. The high path
  calls it with the reason `afterRun` already built ("review posted…" or "changes requested") in place of its
  `SetTaskLabel`, so the label and the reason are one write. The card stays in REVIEW and the alert is sent as today.
- **A moved head ends FAILED, not DONE**, with the same reason, `review-stale (head moved)`. No review was posted, REVIEW
  to FAILED is legal (`dashboard/prflow.go:791`), and FAILED to READY is the existing retry, on the board too. DONE
  stays final. An API client that owns such a card now sees `failed` instead of `DONE`.

`finishMergedReviewLocked` keeps a posted reason and appends "; pull request merged" instead of replacing it.
`review posted`, `changes requested`, `review-stale (head moved)` and `pull request merged` become shared constants.

## 3. The outcome of a pull request's review

New file `dashboard/reviewoutcome.go`: a pure function from one pull request's reviewer cards to an outcome. It reads
stored cards only: no forge call and no schema, event type or status change.

**A card posted** when BlockReason starts with `review posted` or `changes requested`, whatever its status or labels.
For cards from before this release only: also when it has `pr-review:needs-manual`, severity `high` or `critical`, status
REVIEW or DONE, and BlockReason empty or `pull request merged`.

**Needs a person**: any card in REVIEW with `pr-review:needs-manual`, posted or held, or any card in AWAITING_INPUT (the
agent asked a question).

**The chip**, first line that holds. It is the first tag of the row, has no title, and shows on review-kind rows, and on
another row only when it has a reviewer card. The tag line's condition gains it. The drawer shows the same text as a
fact named "Agent review".

| Condition | Chip | Class |
|---|---|---|
| a card in REVIEW is `secret-held` | `review held` | `st-bad` |
| a card posted | `reviewed · <severity of the latest posted card>`; `reviewed` when it has none | `st-ok`; `st-warn` when a person is needed |
| the row waits for card room | none; the "waiting for room" chip says it | |
| no card | `not reviewed` | plain |
| latest card has `pr-review:manual` or `pr-review:needs-manual` | `a person reviews` | plain |
| latest is PENDING, READY or DEFERRED | `review not started` | plain |
| latest is AWAITING_INPUT | `waiting for an answer` | `st-warn` |
| latest is DISPATCHED, RUNNING or REVIEW | `reviewing` | plain |
| latest is BLOCKED | `review blocked` | `st-warn` |
| latest is FAILED | `review failed` | `st-bad` |
| latest is DONE or CANCELED | `not reviewed` | plain |

## 4. The filter

A third select, "Review", in the filter form (`dashboard/templates/backoffice.html:1871`), as query parameter
`review`. An unknown value is ignored, as for the others.

| Option | Value | Rows |
|---|---|---|
| Any review status | absent | all |
| Reviewed by agent | `reviewed` | a card posted |
| Not reviewed | `none` | kind Review and no card posted, whatever the reason |
| Needs a person | `person` | needs a person |

A posted high review matches both the second and the last. Auto-fix and QA-tool rows are left out of "Not reviewed":
this reviewer does not normally cover them, and listing them would bury the ones that lack a review.

`PRFilter` gains `Review` and `prHref` writes it. Links are built today from seven `PRFilter{…}` literals that name each
field (`dashboard/prview.go:308-435`); they become copies of the current filter with `Open` and `Page` changed, so a new
field cannot be forgotten. The tab counts keep their meaning: rows in the product scope, before the state, kind and
review filters. "Clear filters" also shows when only this filter is set.

**The note** (asked for by the operator with the approval). Under the filters, always visible, three sentences say what a
reader must know: a review whose commits were replaced shows as failed, on the board and to API clients; one that ended
that way before this release shows "not reviewed" with no button; an older high or critical review is read from labels. It
is not a `<details>`, because the 30-second refresh would close it.

## 5. Review now on an existing card

### 5.1 When it is offered

On the Pull requests page, for an open review-kind row whose product receives the repository's events (today's rule,
`dashboard/reviewnow.go:119`), the first line that holds:

| State | Control | The route's refusal (409) |
|---|---|---|
| a replay view | none | as today |
| no reviewer card | as today (§2.1 of `docs/designs/manual-pr-review.md`) | as today |
| a card posted | none | "The agent already reviewed this pull request." |
| a card other than the latest is not DONE, FAILED or CANCELED | none | "Another review of this pull request is not finished." |
| the latest has a label that keeps agents off (`labelsAllowDispatch`, `dashboard/labels.go:186`) | none | "A person reviews this pull request." |
| the latest is PENDING, READY, FAILED or BLOCKED | `Review now` | |
| the latest is CANCELED | disabled, "Its review card was canceled, and a canceled card is final." | the same text |
| anything else | none | "This review cannot be started now: its card is <status>." |

An enabled button becomes disabled, with today's reasons, for an account that is not an auto-fix admin and while the AI
manager is off. As today, a disabled button and its reason show in the drawer only. One function answers the card lines
for the page, the route and the store method. The Notifications page keeps its `Card` link when a card exists
(`dashboard/templates/bell.html:84`). The drawer's hint becomes "GAOS starts the review of this pull request now."

### 5.2 What the click does

The route, its form fields, its other refusals, the in-flight claim and the limit of ten starts a minute do not change
(`dashboard/reviewnow.go:160-280`). `reviewPrechecks` replaces "already has a review card" with the table above. When a
card exists, `reviewNow` does not call `handle`, which would find the card and plan nothing. It then:

1. runs `prepare` and the open check as today: draft, fork, stranger, closed and forge errors are refused;
2. **looks for a review that landed.** Only when the card is FAILED with `github-transport` or `github-error`, the two
   classes whose post may have reached the forge (`dashboard/github.go:342`): it looks for this card's marker in the
   reviews GAOS's own account wrote. `alreadyPosted` (`dashboard/prreview.go:640`) is split so that it also returns the
   read error, and `prFlow` gets that function from `main.go`, wired to the reviewer's own reader, which serves GitHub
   and GitLab (`dashboard/main.go:668`; `prFlow.rv` is GitHub only, `:501`). Found: it calls `HoldReview` with "review
   posted (found on the forge)", starts nothing, and answers "The review of <ref> was already posted." Unreadable: 424
   with today's text, nothing started;
3. **reads the current diff** (`dashboard/prflow.go:898`) when the card is FAILED or BLOCKED, or when no context is
   cached. False is refused with the same 424 and the card is untouched. The cache is replaced only after the card is
   read again and still has the status it had. A PENDING or READY card with a cached context keeps it, because the
   scheduler may be starting it, and `afterRun` pins the review to the cached head (`dashboard/prreview.go:751`);
4. calls `startReview` with the latest card: `ReadyReviewCard`, then the board's own dispatch through `MoveCard`.

`ReadyReviewCard` (`dashboard/reviewnow.go:393`) applies §5.1's card lines again under the store lock and refuses with
the same sentence, for a READY card too. Otherwise it moves PENDING (rule `schedule`), FAILED (`retry`) or BLOCKED
(`unblock`) to READY, recording the actor, then clears BlockReason. READY stays as it is.

`startReview` sends no dispatch after a refusal. It answers "started" only when the dispatch succeeded or the card is
DISPATCHED, RUNNING or later without a refusal; a refused DONE, REVIEW or DEFERRED card gets "did not start" and the
sentence. The other toasts stay, the board remains a valid way to restart.

**Spending.** One click is at most one turn. The dispatch keeps the switch, runner, readiness, the parallel
limit (BR-38), drift (BR-39), context and egress (BR-32) gates. A gate that refuses leaves the card READY or BLOCKED,
and the button is offered again. On a product that starts reviews unattended, the scheduler may start such a READY card
itself. A restarted FAILED card counts against the card cap again and the cap does not refuse it, as on the board.

## 6. Alternatives rejected

- **Filter on the card's status.** §1.2: wrong in both directions.
- **Let a head-moved card leave DONE** (revision 1). Two guards and a test keep DONE final; ending it FAILED needs none
  of them changed.
- **Store a `reviewedAt` on the row.** Needs a schema change, and old rows would still be derived by §3.
- **Ask the forge per row.** A page that polls every 30 seconds must not call it.
- **A forge label that asks for a review.** The operator chose the button.

## 7. Limits, risks and rollback

- "Reviewed" means at some point, not necessarily the latest commit.
- A merge recorded between a post and its result still leaves "pull request merged" alone on the card, which then reads
  `not reviewed`. On cards from before this release, an operator's label or severity edit can change the answer.
- A posted card that a person redoes on the board and whose new run fails reads `review failed`: the reason is replaced.
- Cards that ended DONE with a moved head before this release stay final and offer no button.
- A pull request recorded as closed stays closed when it is reopened (`dashboard/pullrequests.go:149`).
- A label set in the instant between `ReadyReviewCard` and the dispatch, or a board retry in the instant between the
  second read and the cache write, is not seen.
- A start from READY has no actor on its event, as on the board; the server log names the account.
- Rollback: an older version ignores `review=` and reads the new reasons as plain text. No stored data changes shape.

## 8. Changes, phases and tests

| Phase | Files | New tests | Done when |
|---|---|---|---|
| 1 record and read | `prreview.go`, `prflow.go`, `store.go`, `store_arcade.go`, `reviewoutcome.go` (new) | `TestReviewOutcomeOfAPullRequestsCards` (every line of §3); `TestTheReviewOutcomeReadsWhatAfterRunWrites` (each ending of the real `afterRun`, then a relabel, a severity edit and a merge) | tests pass |
| 2 page | `prview.go`, `templates/backoffice.html` | `TestThePRReviewFilterAndChip` (each option, an unknown value, every link, chip, drawer fact, reset, hint) | tests pass; checked in a browser, both themes, narrow width |
| 3 start | `reviewnow.go`, `prreview.go`, `prflow.go`, `main.go` | `TestReviewNowIsOfferedByCardState` (every line of §5.1, both disabled reasons); `TestReviewNowRestartsTheSameCard` (failed, blocked, head moved, re-review; new diff; double click starts one); `TestReviewNowLeavesACardItCannotStart` (each refusal, a label set during the click, a landed review, unreadable forge, true toast) | tests pass |
| 4 records | below | | all commands pass |

Phases 1 to 3 are in `dashboard/`, with tests in `reviewoutcome_test.go` (new), `prview_test.go` and
`reviewnow_test.go`. Existing tests that change: `TestReviewerMarksAndPinsItsReview` (`prrevision_test.go:120`, TC-933:
stale ends FAILED), `TestReviewNowRefusesWithoutReadingTheForge` (loses "a card exists", TC-1244's text) and the two
`HoldReview` calls in `mergefinish_test.go`. `static/app.css` gains three rules for the note.

Records, under `pustaka/docs/` unless named: `product/decision-log.html` (D-147 "The Pull requests page shows what the
agent reviewed, and Review now restarts a review that did not post", amends D-143 and D-112), `product/brd.html` (BR-56:
"on a pull request with no review card" becomes "on an open pull request the agent has not reviewed and is not
reviewing"), `integrations/pr-agents.html`, `product/qa-test-plan.html` (TC-1283 to TC-1288, TC-933 and TC-1244 amended),
`changelog.html`, `assets/toc.js` (v0.107.0), `assets/toc/product.js`; and `README.md`, `.claude/rules/qa-test-plan.md`,
`deploy/check-workspace.sh`. Go tests 1107 + 6 = 1113; cases 1273 + 6 = 1279; decisions +1. These were read again after
v0.106.0 took the numbers first planned.

Commands, all expected to exit 0: `go vet ./... && go test ./...` in `dashboard/`; `go run . check ./docs && go test ./...`
in `pustaka/`; `./deploy/check-stacks.sh`; `./deploy/check-workspace.sh`.

## 9. Non-goals

Re-reviewing a pull request the agent already reviewed; a bulk start; a forge label; reviewing auto-fix or QA-tool
pull requests; any change to the reviewer, its severity or the text it posts.
