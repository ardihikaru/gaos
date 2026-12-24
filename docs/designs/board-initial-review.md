# Start the initial AI review from a board card

Status: Implemented on a branch at the operator's request of 2026-12-25; revision 2 awaits their approval before the merge. Revision 2, after five reviews (`reviews/board-initial-review-triage-1.md`) · Target: v0.128.0
Numbers claimed: D-171, TC-1507 to TC-1510. They are taken again at the last rebase (D-169 to TC-1506 went to another change meanwhile).
Paths are under `dashboard/` unless they say otherwise; lines are `main` at 1f61c58.
Security lens: applies (a new way, in the back office, to reach a route that spends money). No new route, token, origin or role.

**Terms**

- **Label**: the GitHub label `ai-initial-review` (`ailabels.go:20`). GAOS puts it on a pull request when it plans the first AI review (`prflow.go:782`).
- **Row**: the stored record of one pull request, `PullRequest` (`pullrequests.go`). `Labels` is what the last read saw or GAOS added.
- **Review card**: the card on which the AI reviews one pull request.
- **Repository card**: a card made by "New repository task". It has a pull request only after an admin clicked **Open pull request** (BR-81).
- **Review now**: the existing action of the Pull requests page and of a notice, `POST /products/{id}/prs/review` (`handleReviewNow`, `reviewnow.go:199`). It is for auto-fix admins, plans the review card if there is none, and starts it at once. One paid AI run.
- **Desk**: `reviewDesk` (`reviewnow.go:46`), which answers whether a pull request offers Review now to this viewer.
- **Round**: 1 for the first review, 2 and 3 for re-reviews (`reviewRound`).
- **Poll**: GAOS reads each open pull request again about every five minutes and adds a label that was never seen on it (`repair`, `ailabels.go:214`).
- **Client board**: the board drawn by `static/board.js`. **Server board** and **table**: the same cards from `templates/backoffice.html` (`board-col`, `board-table`).

## 1. The problem

The operator asked (2026-12-25), on the Board: a button that puts the initial-review flag on a card that does not have it, after which the agent reviews by itself; the pull request's labels on the card; and a filter by those labels.

The last two exist since D-158: the card prints the labels (`static/board.js:206`, `templates/backoffice.html:671`) and the bar has a **Labels** filter (`templates/backoffice.html:572`). This change does not touch them. Only the button is missing: today the operator must leave the Board for the Pull requests page.

Cards that lack the label while their pull request is open are, for example: the QA card of a repository whose AI review is off (D-165) or of a huge pull request (D-168), and a review card whose label could not be written.

## 2. What the operator sees

A button **Review now** on the card, on all three drawings, after the pull request's labels and links. Tooltip: "Adds the label ai-initial-review and starts one paid AI review of loop/laundry-api#42". Accessible name: "Review loop/laundry-api#42 now", as on the Pull requests page.

It is shown when all of these hold:

| # | Condition | Decided by |
|---|---|---|
| 1 | The card is about a pull request, or is a repository card that opened one, and the row is an open review row | the store |
| 2 | The repository is on GitHub, because GAOS writes no label elsewhere (`ailabels.go:182`) | the store |
| 3 | The row's `Labels` do not hold the label | the store |
| 4 | The desk offers an enabled button: the viewer is an auto-fix admin, the view is no replay, the AI manager is on, this product receives the repository's events, the row does not wait for card room, and `startRefusal()` is empty | `reviewDesk.action`, `reviewnow.go:121` |
| 5 | There is no review card, or the latest one is of round 1 | the desk's outcome |

No button, then, for a pull request that was reviewed, is being reviewed, or whose review card was canceled. A card without a pull request has none: there is nothing on GitHub to label. When its pull request is opened, GAOS starts the review itself (D-156).

A pull request that has the label but whose review failed or is blocked has no button on the board either: its review card is on the board and goes back with `→ ready`, and the Pull requests page has Review now. The same holds for re-reviews and for GitLab.

Two cards of one pull request both have the button. A second click is refused by the claim (`takeReview`) or by `startRefusal`.

**A click** sends Review now with `view=board`. GitHub is read, which took 9 to 13 seconds in production on 2026-12-24 (limit: 90, `reviewnow.go:21`). Meanwhile the button is disabled and busy (`static/app.js`, the busy guard). Then the toast of Review now appears ("Review of loop/laundry-api#42 started."), the board refreshes, the label is on the card and the button is gone. A refusal is the route's own sentence, and the button stays. There is no second confirmation, as on the Pull requests page. When GitHub refuses the label, the review still runs; the button is gone because the review is.

A repository whose review is off and a huge pull request are reviewed: a click is an explicit request (D-165, D-168).

## 3. How it works

### 3.1 The card

- The store: `BoardCard.reviewable` (unexported, so never in JSON), the pull request row when conditions 1 to 3 hold. `cardPRLabelsLocked` (`labelfilter.go:311`) is split so that both use one `cardPRRefLocked`. `decorateCardsLocked` (`board_page.go:433`) sets it by map lookup, `s.pullRequests[pullRequestKey(…)]`.
- The handler: `s.offerReviews(r, productID, page *BoardPage)` in the new `boardreview.go` sets `BoardCard.ReviewRef` (`json:"reviewRef,omitempty"`, `owner/repo#n`) on `page.Columns` and `page.Rows` when 4 and 5 hold. It builds one desk, and only for an admin and only when a card is reviewable, because the desk copies the product's cards. It runs beside `trimUnitMoves` in `buildBoardView` and `handleBoardPaged` (`board_view.go:229`, `:337`), before the columns are hashed.
- So a field nobody set is no button. The answers with one card (a move, a send-back) never have it; the client board reloads after both.
- `cardRev` (`board_page.go:763`) gets `ReviewRef`, or a change would not reach the server board.

### 3.2 The buttons

- Template `review-start`, after `merge-button` in the column and in the table's repository cell: `hx-post="products/{id}/prs/review"`, `hx-vals` with `ref` and `view`, `hx-target="#sink"`, `hx-swap="innerHTML"`, id `rn-{card}`.
- `reviewButton` in `static/board.js` builds the same button after the labels, with `setAttribute` and `textContent`, and calls `htmx.process` on it. The keys Enter, Space, F2, Delete and Backspace do not reach the card, as in `mergeButton`. After its request, whatever the answer, it triggers `refresh` on the filter form, as "Show more" does (`static/board.js:1035`): the live hint does the same, but not when the stream is down, and the label itself makes no event.
- A refresh may replace the card while the request runs; the answer still reaches `#sink`.
- CSS: `.card-review` shares the rules of `.card-merge`.

### 3.3 The answer and the label

- `startReviewOf` (`reviewnow.go:270`) answers `view == "board"` with `renderBoardAfter` (`board_view.go:292`): the changed columns and the toast.
- A newly planned review gets the label in `prFlow.handle` today. A review card that exists gets it only from the poll, and never when a person took the label off. So in `reviewNow` (`reviewnow.go:474`), after `restartReview` answered `started` or `planned, not started` for a card of round 1, and when the labels just read from GitHub lack it, `f.labels.add` writes it and the log says so. A refused start writes nothing.
- This holds for all four callers of `reviewNow`: the Pull requests page, a notice, the pasted link, and GAOS's own start after Open pull request. In each the review was asked for by a click, so a label a person took off is put back. The poll still never puts it back.

## 4. Order of work and tests

| Step | Closed by |
|---|---|
| 1. The card's field and `offerReviews` | TC-1507, TC-1508 |
| 2. The route's answer and the label | TC-1509, TC-1510 |
| 3. Templates, client board, CSS | TC-1508, and the browser check below |
| 4. Registers and docs | `cd pustaka && go run . check ./docs`, `./deploy/check-workspace.sh`, `./deploy/check-stacks.sh` |

After each step `cd dashboard && go vet ./... && go test ./...` passes.

| TC | `func` | Asserts |
|---|---|---|
| TC-1507 | `TestACardOffersTheInitialReview` | conditions 1 to 5, each with its negative: labelled, closed, GitLab, reviewed, a failed round 2, waiting for room, AI off |
| TC-1508 | `TestTheInitialReviewButtonIsForAdmins` | an admin's board, table and paged JSON have it; another account's and a replay do not |
| TC-1509 | `TestTheBoardStartsTheInitialReview` | `view=board` answers the toast and the board and starts one card; a second click is 409; a non-admin 403 |
| TC-1510 | `TestReviewNowLabelsACardThatExists` | a restarted round-1 card gets the label; one that has it, a round 2 and a refused start write nothing; a failed write does not stop the review |

**Browser check**, by hand on a local instance: the button is on a card without the label, in both themes; a click is busy, then the toast shows and the button goes; Enter on it does not open the card's menu.

## 5. Files

`dashboard/`: `boardreview.go` and `boardreview_test.go` (new), `board.go`, `board_page.go`, `board_view.go`, `labelfilter.go`, `reviewnow.go`, `templates/backoffice.html`, `static/board.js`, `static/app.css`.
Docs: D-171 in `decision-log.html`, amending D-143 and D-158; BR-56 in `brd.html` ("from its row, its board card or its link"); `integrations/pr-agents.html:333` and the label section of `integrations/pull-requests.html`; the four rows and the counts in `qa-test-plan.html`, `assets/toc/product.js`, `README.md`, `.claude/rules/qa-test-plan.md`, `deploy/check-workspace.sh`; `changelog.html` and `product.semver` in `assets/toc.js`.
No schema, event type, status or route changes.

Risks: a click costs one AI run; the start limit of 10 a minute (`reviewnow.go:20`) is shared with the Pull requests page.

## 6. Alternatives

- **Only add the label and let the poll start the review.** Then a label would start a paid run without GAOS's checks being answered to the person who asked, up to five minutes later. Rejected.
- **A new route per card.** Review now already has every check, the claim and the rate limit; a second route would repeat them. Rejected.
- **The visibility rule in the store.** It would copy the desk's rule, and the field would have to be removed again for every other viewer. Rejected.
- **A disabled button with the reason for non-admins.** Every card of a board would carry a dead button. Rejected; the Pull requests page still says why.

## 7. Non-goals

- Opening a pull request, or starting a repository card, without a click (BR-56, BR-81).
- Re-review labels, a filter for "does not have a label", showing GitHub labels outside the closed list.
