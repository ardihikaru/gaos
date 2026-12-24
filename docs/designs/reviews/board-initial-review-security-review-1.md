# board-initial-review, security review 1 (revision 1)

# Security review: board-initial-review, revision 1

## What this proposes

- A **Start AI review** button on Board cards (client board, server board, table) whose open pull request lacks the `ai-initial-review` label. It is shown to auto-fix admins only.
- The button posts to the existing `POST /products/{id}/prs/review` with `view=board`, which starts one paid AI run and answers with the Board.
- A new card field, `reviewRef`, carries the reference. It is emptied for viewers who are not admins.
- Review now also writes the label when it restarts a round-1 card, even if a person had removed it.

## How the existing system works, per this document

- Review now is an admin action on the Pull requests page and on notices. It has its own checks, a per-pull-request claim and a rate limit. It plans the review card or restarts one, then starts it.
- Cards already show stored labels.
- A periodic poll adds a missing label, unless the label was seen before and then removed.

## Trust boundaries

| Boundary | Result |
|---|---|
| browser to dashboard | **Authentication:** the gate requires a verified session, refuses cross-origin POSTs and blocks read-only accounts (`dashboard/auth.go:664-690`). The "cookie checks nothing" premise in my brief is out of date.<br>**Authorisation:** the admin list is checked at the route (`dashboard/reviewnow.go:181`), so forging `ref` or `view` gains a non-admin nothing.<br>**Validation:** the body is capped at 8 KiB, and `ref` must match a stored row of that product (`reviewnow.go:189`, `206-214`). |
| dashboard to GitHub | The label names are a closed list, and developer-only labels are refused (`dashboard/ailabels.go:116-120`). A failed write does not stop the review. |
| dashboard to gateway | Unchanged. The start goes through the board's own dispatch (`reviewnow.go:610`), so the design adds no path around the egress check (BR-32) or the live-turn rule (BR-38). |
| replay and double start | The claim, the limit of 10 per minute and the re-check under the store lock cover both (`reviewnow.go:427-449`, `659`). |

I found no authentication or authorisation bypass, no new origin and no credential exposure. The findings are about incomplete controls and what the operator consents to.

## Findings

### SEC-1 The admin-only field is not trimmed on every answer that carries a card - Severity: Medium
- Component: dashboard JSON API, `BoardCard.ReviewRef`
- Evidence: `docs/designs/board-initial-review.md:56-57`. It sets the field in `decorateCardsLocked`, which also serves the single card (`dashboard/board_page.go:715`), but names only the paged answers and `handleMoveCard` as trimmed. `handleSendBack` also returns a `BoardCard` as JSON, with no trim (`dashboard/handlers_board.go:173-174`).
- Attack path: a signed-in account that is not an admin sends a design back through the JSON form and receives `reviewRef` if that card qualifies. The route still answers 403, so no money is spent. The stated viewer rule is broken, and any later `BoardCard` caller fails open the same way. I rated this Medium, not Low, because the control is opt-out.
- Remediation: make it fail closed. Leave the field unset in the store's output and fill it in the handler for admins, or tag it `json:"-"` and copy it only in trimmed answers. At minimum, trim in `handleSendBack`. Add that answer to TC-1496.
- Effort: quick-win

### SEC-2 The button can buy a re-review while it promises the initial review - Severity: Medium
- Component: consent to a paid action, conditions 4 and 6
- Evidence: `docs/designs/board-initial-review.md:27`, `36-38`, `70`. Condition 6 uses `startRefusal`, which allows a FAILED or BLOCKED latest card of any round (`dashboard/reviewoutcome.go:193-206`). The label is written only for round 1.
- Attack path: no attacker is needed. A pull request has lost the label and its round-2 or round-3 card failed. The admin sees "Adds ai-initial-review and starts one paid AI review", clicks, and pays for a re-review. No label is added. If that run fails too, the button comes back and invites another paid click.
- Remediation: add a condition that there is no review card or that the latest one is round 1. Add a negative case for a failed round-2 card to TC-1495. If retrying re-reviews is wanted, give it its own wording.
- Effort: quick-win

### SEC-3 The replay rule is asserted but has no mechanism - Severity: Low
- Component: replay view
- Evidence: `docs/designs/board-initial-review.md:77` says "the replay has none". Neither conditions 1 to 7 (lines 31-39) nor `trimReviewStart(admin, cards)` (line 57) reads the replay state, and `requestAdmin` does not either (`dashboard/board_view.go:378-381`). The existing desk checks it explicitly (`dashboard/reviewnow.go:133`).
- Attack path: an admin in a replay is offered a paid, state-changing action. The route refuses it (`reviewnow.go:185`), so the effect is a misleading control.
- Remediation: add replay as a condition, and pass `admin && !replay` to the trim on every path.
- Effort: quick-win

### SEC-4 The label is written before the review is known to start, and a person's removal is overridden without a record - Severity: Low
- Component: outbound GitHub write in `reviewNow`
- Evidence: `docs/designs/board-initial-review.md:70` puts the write before `restartReview`. That function can still refuse, or find the review already posted (`dashboard/reviewnow.go:516-541`). The start log records the reference, the actor and the outcome, but not the label (`reviewnow.go:294`).
- Attack path: an admin's click is refused, yet the pull request now carries a public label that a developer had removed on purpose. Nothing in GAOS's log says who put it back. This also changes the Pull requests page and the by-reference route, whose users are not told.
- Remediation: write the label after `restartReview` returns without a refusal, and add "label put back" to the log line. Extend TC-1498 with a refused restart that writes nothing.
- Effort: small

### SEC-5 The tooltip does not say that a click overrides the review switch or the size limit - Severity: Low
- Component: spend control
- Evidence: `docs/designs/board-initial-review.md:27`, `45`, `47`. The label's own text for a huge pull request says it is not reviewed by AI (`dashboard/ailabels.go:43`).
- Attack path: with one click and no confirmation, an admin working on a dense, draggable board starts a paid run on a repository whose review was switched off, or on a huge pull request. The per-minute limit does not prevent a single costly mistake.
- Remediation: for these two cases, state the override in the tooltip and the accessible name, or ask for confirmation with `hx-confirm`.
- Effort: quick-win

## Not verified

I ran nothing. I did not open the deployed admin list or any environment file, so who holds the admin role is unverified.

Counts: Critical=0 High=0 Medium=2 Low=3
