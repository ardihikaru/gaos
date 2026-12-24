# board-initial-review, review 1: comprehension (revision 1)

## What this proposes

1. A **Start AI review** button on Board cards (client board, server board, table). It is for auto-fix admins, and appears when the card's open pull request lacks `ai-initial-review` and its review can be started.
2. The button posts to the existing Review now route with `view=board`. No new route is added.
3. The server computes a new `BoardCard.ReviewRef` under the store lock. Handlers empty it for viewers who are not admins.
4. For `view=board`, the route answers with the refreshed board and a toast.
5. Review now also writes the label before it restarts an existing round-1 card, on every path that uses it.
6. Four tests and the documentation updates are listed.

## How the existing system works, per this document

- GAOS adds the label when it plans the first review. The poll repairs a missing label once, and never after a person removed it.
- Review now plans or restarts the review card and starts one paid run, behind an admin check, a claim and a rate limit.
- Cards already show pull request labels, and the Board already filters by them.
- `trimUnitMoves` is said to run for every paged answer.

I could paraphrase every section. Sections 6 and 7 are clear, and the cited lines I checked match the code, except where noted below.

## Findings

### The admin trim does not reach the table - Severity: Major
- Affected scope: §3.1, third bullet; condition 1; TC-1496
- Finding: The document says `trimUnitMoves` "already runs for every paged answer", so calling `trimReviewStart` there is enough. For the table that premise is wrong.
  - `trimUnitMoves` takes only `page.Columns` (`board_view.go:229`, `:370`).
  - In the table view the cards are in `p.Rows`, and the columns carry no cards (`board_page.go:577-601`).
  - Built as written, a non-admin sees the button on every eligible table row. The route still answers 403.
- Recommendation: Say that `buildBoardView` also trims `page.Rows`, and name that call.

### Another JSON answer returns the untrimmed field - Severity: Major
- Affected scope: §3.1, "both call it"
- Finding: `decorateCardsLocked` also feeds `BoardCard`, which has more callers than `handleMoveCard`. `handleSendBack` writes that card as JSON with no trim (`handlers_board.go:173-174`). A non-admin would receive `reviewRef` there, which contradicts condition 1.
- Recommendation: List every caller of `BoardCard` and say which ones trim. Alternatively, leave the field out of `BoardCard` and set it only where the viewer is known.

### The button can start a re-review and then never go away - Severity: Major
- Affected scope: §2 conditions 4 and 6; §3.3; §7
- Finding: No condition limits the button to the first review.
  - If round 1 is posted, round 2 is FAILED or BLOCKED, and the label is missing, `startRefusal()` returns "" (`reviewoutcome.go:134`, `:193-206`). The button shows.
  - The click then restarts round 2, although the tooltip promises the initial review and §7 lists re-review labels as a non-goal.
  - §3.3 adds the label only for a round-1 card, so condition 4 still holds and the button can return after each failure.
- Recommendation: Add a condition that there is no review card, or that the latest one is round 1. Test it in TC-1495.

### GitLab pull requests get a false promise - Severity: Major
- Affected scope: §2 conditions, tooltip and "A click"
- Finding: The label is GitHub-only, because `aiLabeler.write` returns false for any other forge (`ailabels.go:182`). No condition checks the forge. A GitLab row never holds the label, so condition 4 is always true there. The tooltip "Adds ai-initial-review" and the text "the label is on the card" are then false.
- Recommendation: Decide whether GitLab cards get the button. Either add a GitHub condition or define a different tooltip and result for GitLab.

### The label can be written although no review starts, which removes the button - Severity: Major
- Affected scope: §3.3, second bullet; §2 "A click"
- Finding: The label is written before `restartReview`. That function can still refuse because the forge or the policy catalog is unreadable, or report "already posted" (`reviewnow.go:510-548`). `startReview` can also end as "planned, not started" or "blocked". The label is then present, condition 4 fails, and the Board has no button to try again. §2 describes only success and plain refusal.
- Recommendation: Write the label only after the checks in `restartReview` pass, or state this outcome and where the operator retries. Also say in §2 that a failed review whose pull request has the label gets no button.

### The replay rule is tested but not specified - Severity: Major
- Affected scope: §2 table; TC-1496 "the replay has none"
- Finding: §2 says the button is shown when the seven conditions hold, and none of them excludes a replay. `requestAdmin` does not check for one (`board_view.go:378`), while `reviewDesk.action` does (`reviewnow.go:133`). "Replay" is also not defined.
- Recommendation: Add the condition, say where it is evaluated, and define the term.

### "The two other places" is an incomplete list - Severity: Nit
- Affected scope: Terms "Review now"; §3.3
- Finding: `flow.reviewNow` is also reached from the by-reference form (`POST /prs/review`, `reviewnow.go:340`) and from `startOwnReview` (`reviewnow.go:255`). The second follows a click on **Open pull request**, not on a review button.
- Recommendation: Name all callers, and say whether the label write applies to `startOwnReview`.

### The refresh trigger is not the one cited - Severity: Nit
- Affected scope: §3.3, "as `live.js:272` does"
- Finding: `boardRefresh` first checks `boardBusy()` and sets the private flag `refreshing`. A bare trigger does neither. Without the flag, the request is treated as a filter change and drops `page` (`live.js:200-203`). The text also does not say whether the server board and table buttons trigger it.
- Recommendation: Say that only the client board's button does this, and describe the difference.

### `mergeButton` does not stop clicks - Severity: Nit
- Affected scope: §3.2, second bullet
- Finding: `mergeButton` stops only `keydown` (`board.js:134`). It has no click handler, so "as in `mergeButton`" is wrong for clicks.
- Recommendation: Say that click propagation is stopped in addition, and why, or drop the claim.

### The button shows while AI is off, without saying this is intended - Severity: Nit
- Affected scope: §2 condition 6 and the refusal example
- Finding: Condition 6 is worded "The review can be started", but it does not cover the AI manager switch, the runner or the forge configuration (`reviewnow.go:415-420`). The Pull requests page disables its button when AI is off.
- Recommendation: Reword it as "no review card prevents a start", and state that the other checks answer only on click.

### Project terms are used without a definition or link - Severity: Nit
- Affected scope: Terms; §§1-3
- Finding: These are not defined: auto-fix admin, QA card, card room (the card cap), round 1, notice, the poll, "the unpaged document `Board`", and `#sink`. The D- and BR- references have no links.
- Recommendation: Add one line each to Terms, and link the decision log and the BRD once.

### "About ten seconds" has no source - Severity: Nit
- Affected scope: §2 "A click"
- Finding: No measurement or line supports the figure. The code allows up to 90 seconds (`reviewNowDeadline`, `reviewnow.go:21`).
- Recommendation: Label it as an assumption and give the 90-second limit.

Counts: B=0 M=6 N=6
