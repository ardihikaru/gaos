# Review now after a canceled review card

Status: Approved (revision 2, after two reviews; the operator asked for it) · Target: v0.131.0 · Decision: D-174

## 1. Problem

*Review now* refuses a pull request whose reviewer card was canceled: *Its review card was canceled, and a canceled card is
final.* (`dashboard/reviewoutcome.go:189,207`). A person who cancels a card to clear the board therefore takes the AI
review from that pull request for good: the card's key stays taken (`dashboard/prflow.go:296`, `taskByDedupKeyLocked`),
and a re-review label needs an earlier posted review (`dashboard/rereview.go:153`). The operator asked that
*Review now* starts a review for such a pull request.

## 2. Behaviour

- The Pull requests page, its drawer, the board card (D-171), and the paste-a-link form
  offer *Review now* for an open pull request whose latest reviewer card is `CANCELED` and that has no posted review,
  under the same conditions as for a failed card: an auto-fix admin, the AI switch on, not a replay, ten starts a minute.
- A click reopens that card, reads today's head and dispatches it. It is one paid AI run, as every Review now.
- Nothing else reopens a canceled card: no board move, poll, scheduler, delivery, label or API call, and not the merge sheet of a
  repository card or its *Try again* (`startOwnReview`), which still says that a person must look. Canceling stays final for
  every other card: only a review can be asked for again on the same card, because its pull request can hold only one.
- A pull request whose review was posted before the later round was canceled still counts as reviewed.
- A review that was held for a secret, an attempt to instruct the reviewer or a lost finding (`reviewNeverCloses`) stays with a person.
- Two cards of one pull request: the existing rules hold (another review not finished, a person reviews).

## 3. Implementation

1. `taskTransitions[CANCELED]` becomes `{READY}` (`dashboard/taskstate.go:96`), as `DONE` has it for the send-back (D-084).
   `moveTaskWithLocked` (`dashboard/runner.go:492`) refuses a move out of `CANCELED` unless the rule is the new
   `MoveReviewAgain = "review-again"` and the card's role is a pull-request reviewer's;
   `moveTask` checks the role too. The status vocabulary and the event
   catalog do not change: the move is a `TaskMoved` event with that rule and the actor.
2. `ReadyReviewCard` (`dashboard/reviewnow.go:656`) maps `CANCELED` to that rule. It already asks `startRefusal` again under
   the lock, refuses a card that is not the latest, and clears the old block reason. A canceled card whose conversation is
   archived or pruned is refused: a prune could empty it while it runs.
3. `startRefusal` (`dashboard/reviewoutcome.go`) allows `CANCELED` unless its reason is one of `reviewNeverCloses`. The branch
   for it in `reviewDesk.action` goes away; `startOwnReview` refuses with the sentence that existed.
4. `restartReview` (`dashboard/reviewnow.go`): a canceled card that ever ran is looked up on the forge first, whatever its
   reason says, because a cancel in Review may have met a post under way; if the forge cannot be read, nothing starts. While
   the reviewer still posts for the card (`prReviewer.busy`) the click is refused. Then the diff of today's head is read.
5. `startReview` after the move is unchanged.

Not a new card: a second card would need a round of its own, and rounds are what `#1-re-review` and the revision
loop count (at most 3).

## 4. Failure modes

- The start fails after the reopening (a forge error is read before it; the dispatch may refuse): the card is `READY` or
  `BLOCKED`, as after a failed card's restart, and the toast says so. The unattended start may then take a `READY` one.
- Two clicks: `takeReview` lets one through; the second reads a `READY` or running card.
- The card cap is not asked, as for a failed card: the person asked for this one.
- Rollback to an older version: the card's status is an ordinary one, and events are folded without the table.

- The time a card was canceled counts as blocked in its timing sheet (`dashboard/timing.go:184`), as for a design sent back.

## 5. Tests and registers

- TC-1522 `TestReviewNowReopensACanceledCard`: the click moves the card CANCELED, READY, DISPATCHED with the rule and actor, with
  the new diff; a landed post is recorded and not paid again; a post under way, an unreadable forge, a held review and an archived
  conversation are refused.
- TC-1523 `TestOnlyReviewNowLeavesCanceled`: every other rule, every other role, `MoveCard` to each column, a second delivery
  of the event and `startOwnReview` leave the card canceled.
- TC-1286's row *canceled* flips to offered. TC-1507's canceled card gets the button. The two assertions in
  `taskstate_test.go` that nothing leaves `CANCELED` become role checks. A new conformance case stores the move (TC-124, TC-125).
- Decision D-174 (amends D-143, D-147 and BR-56), changelog, `integrations/pr-agents.html`, counts.
- Live: one canceled card only, by the operator's word.

## 6. Not in this change

Reopening any other canceled card, a second card for the same round, and reviewing the pull requests that were canceled before: a
person asks for each.
