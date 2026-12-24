# board-initial-review, review 3: readiness (revision 1)

# Goldfish readiness review: board-initial-review.md (revision 1)

I checked the design against the code in `/home/ardi/devel/projects/ardihikaru/my-projects/gaos-board-initial-review`. I ran no tests.

These parts hold up:
- D-169 and TC-1495 to TC-1498 are the next free numbers in this tree. The clash with the other open branch is declared.
- Reusing `POST /products/{id}/prs/review` keeps every existing check.
- The alternatives and non-goals are real.

### The admin trim does not reach the table - Severity: Major
- Affected scope: §3.1, third bullet; §2 condition 1; TC-1496
- Finding: The design puts `trimReviewStart` in `trimUnitMoves` because it "already runs for every paged answer". That function receives only `page.Columns` (`board_view.go:229`, `:370`). In the table view the cards are in `p.Rows`, and the columns carry no cards (`board_page.go:577-601`). If built as written, a non-admin sees the button on every eligible table row. The route would still answer 403.
- Recommendation: State that `buildBoardView` also calls `trimReviewStart(requestAdmin(r), page.Rows)`, or change the helper to take the whole `BoardPage`.

### One single-card answer is left untrimmed - Severity: Major
- Affected scope: §3.1, third bullet
- Finding: Only `handleMoveCard` is named. `handleSendBack` also returns a `BoardCard` as JSON, with no trim today (`handlers_board.go:173-174`). `decorateCardsLocked` would set `reviewRef` there for a non-admin.
- Recommendation: Name `handleSendBack` as a trim site and cover it in TC-1496. State that the other `store.BoardCard` callers do not output the field: `cardlink.go:54`, `handlers_bo.go:1054`, `policyevidence.go:287`, `readonly_link.go:414`, `readonly_timeline.go:150`.

### "The replay has none" has no rule behind it - Severity: Major
- Affected scope: §2 condition table; §3.1; TC-1496
- Finding: TC-1496 asserts that a replay shows no button, but none of the seven conditions mentions replay and no step implements it. On the Pull requests page this is an explicit check (`reviewDesk.replay`, `reviewnow.go:62` and `:133`). An implementer must invent where the check goes.
- Recommendation: Add condition 8, "the view is not a replay". Name the check (`s.mut(r).(readOnly)`) and the place, for example in the `admin` value passed to `trimReviewStart`.

### The button disappears when the label is written but the review does not start - Severity: Major
- Affected scope: §2 condition 4 and "A click"; §3.3, second bullet
- Finding: The label is added before `restartReview` runs. That call can still refuse with "try again in a minute" for an unreadable forge or policy catalog (`reviewnow.go:513-542`), or end as "planned, not started" or "blocked". The row then holds the label, so condition 4 hides the button and the operator cannot retry from the Board. A review that later fails has the same result. The summary in §2 lists only reviewed, running and canceled pull requests as having no button.
- Recommendation: Choose one behaviour and state it:
  - write the label only after the review has started;
  - drop condition 4 when a startable review card exists; or
  - accept the loss, and say that retries happen on the Pull requests page.

  Add the chosen case to TC-1497 or TC-1498.

### GitLab merge requests are not decided - Severity: Major
- Affected scope: §2 condition table and tooltip; §3.3
- Finding: GAOS writes labels only on GitHub (`ailabels.go:182`), but review rows and Review now also cover GitLab. A GitLab row never holds the label, so condition 4 always passes. The tooltip "Adds ai-initial-review" would be false there, and "the label is on the card" would never happen.
- Recommendation: Either add the condition `forgeOf(owner, repo) == forgeGitHub`, or show the button on GitLab with a different tooltip. Add the case to TC-1495.

### No phases, exit conditions or commands - Severity: Major
- Affected scope: §4, §5
- Finding: The work is one flat list. It gives no order, no stable checkpoint and no command with an expected result. The client board button, its refresh and its key handling are checked only "by hand", with no steps, no pass criterion and no QA row. The document edits have no check at all.
- Recommendation: Split the work into phases, for example:
  1. Field, trims and `cardRev`, closed by TC-1495 and the JSON part of TC-1496.
  2. Route answer and label, closed by TC-1497 and TC-1498.
  3. Templates, client board and CSS, closed by the rest of TC-1496 and a written browser script.
  4. Registers and docs, closed by `deploy/check-workspace.sh`.

  Give the exact command and expected result for each.

### Rule and guide pages that become wrong are not in the file list - Severity: Major
- Affected scope: §5 Docs
- Finding: Three published texts are missing from the list:
  - BR-56 allows Review now "from its row or from its link" (`brd.html:1311`). A board card is a third place.
  - `pustaka/docs/integrations/pr-agents.html:333` names only the Notifications and Pull requests pages.
  - The label section of `pustaka/docs/integrations/pull-requests.html` (line 60) does not say that a click puts back a label a person removed. Today `repair` deliberately does not put it back (`ailabels.go:223`).
- Recommendation: Add the three files with the sentence to change in each. Say that D-169 amends BR-56 and D-158.

### Button placement is not given - Severity: Nit
- Affected scope: §3.2, first two bullets
- Finding: No position is stated in `board-col`, in `cardFace`, or among the 13 table columns. The `hx-swap` value and the element id are also missing, though neighbouring buttons set both.
- Recommendation: Name the insertion point in each drawing, for example beside `merge-button`. Give the full attribute list, including `hx-swap="innerHTML"`.

### The refresh and click references do not match the code - Severity: Nit
- Affected scope: §3.2, second bullet; §3.3, first bullet
- Finding: `live.js:272` sets a private `refreshing` flag before it triggers the form. A plain trigger from `board.js` is therefore treated as a filter change, as "Show more" does (`board.js:1035`). Also, `mergeButton` stops only `keydown`, not clicks (`board.js:134`).
- Recommendation: Cite `board.js:1035` as the model. Say that the listener sits on the button, whether it also fires after a refusal, and that click propagation is a new handler.

### The callers of Review now are miscounted - Severity: Nit
- Affected scope: §3.3, second bullet
- Finding: "The two other places" leaves out callers of `reviewNow`. Besides the notice and the Pull requests row, there are review by link (`handleReviewByRef`) and `startOwnReview` (`reviewnow.go:255`).
- Recommendation: List all four, and confirm that the label write is wanted in each.

Counts: B=0 M=7 N=3
