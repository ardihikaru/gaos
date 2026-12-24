# board-initial-review, review 4: zoom-out (revision 1)

The design chooses the right base: it reuses the Review now route, and labels and the filter do already exist (`static/board.js:206`, `templates/backoffice.html:572` and `:671`). The weak part is the button's visibility rule. It is written a second time, and the plan for hiding it from non-admins misses two answers.

Paths below are under `dashboard/`.

### The viewer trim misses the table and the send-back answer - Severity: Major
- Affected scope: §3.1, third bullet; §2 condition 1; TC-1496
- Simplicity rationale: The design relies on "`trimUnitMoves` already runs for every paged answer".
  - **Table:** the function only walks `cols[i].Cards` (`board_view.go:370-375`). In the table view, `BoardPage` puts the cards in `p.Rows` and leaves the columns without cards (`board_page.go:576-601`). `boardView` then renders `p.Rows` (`board_view.go:165`). As designed, every signed-in account sees the button in the table.
  - **Send-back:** `handleSendBack` also returns a `BoardCard`, with no trim (`handlers_board.go:173-174`). The design names only `handleMoveCard`.
  - The route still refuses a non-admin with 403, so no money is spent. The visibility rule is broken all the same.
- Recommendation: Set the field only for an admin, instead of setting it for all and removing it in several places. If the trim stays, name `page.Rows` and `handleSendBack` in §3.1.

### The visibility rule is a second copy of `reviewDesk.action` - Severity: Major
- Affected scope: §2 conditions 1, 3, 5, 6 and 7; §3.1 `decorateCardsReviewLocked`, `trimReviewStart`, new file `boardreview.go`
- Simplicity rationale: `reviewDesk.action` (`reviewnow.go:121-153`) already answers this question for the Pull requests page and the notices. It covers row kind, open state, first lister, card room, `startRefusal`, replay, admin and AI switch. The design restates most of that under the store lock, then needs a separate pass for the viewer. Two copies will drift, and the next finding shows that they already do. §6 does not consider reusing the desk.
- Recommendation: Let the store supply only the card's pull request reference. In the handler, before `boardView` computes the column hashes, ask one `reviewDesk` for the cards that lack the label. Build the desk only for an admin with at least one such card, because `PRCards` clones every keyed card (`prflow.go:1160`). If that cost is too high, extract one shared predicate that both callers use. Either way, record the choice in §6.

### The replay has no rule, but a test asserts one - Severity: Major
- Affected scope: §2 condition table; §3.1; TC-1496 ("the replay has none")
- Simplicity rationale: None of the seven conditions mentions the replay, and `requestAdmin` checks only the session (`board_view.go:378-381`). An implementer who follows §2 and §3 will show the button in a replay and fail TC-1496. The existing control handles it at `reviewnow.go:133`.
- Recommendation: Reuse the desk, which carries `replay`. Otherwise add replay as condition 8 and say where it is read.

### The button promises a label that some clicks never add - Severity: Major
- Affected scope: §2 conditions 4 and 6, and the tooltip; §3.3, second bullet
- Simplicity rationale: Two cases pass all seven conditions, yet the click adds no label:
  - **Later rounds.** Condition 6 also passes when the latest card is a failed, blocked or waiting re-review (`reviewoutcome.go:193-211`). §3.3 writes the label only for a round 1 card. The button then starts a re-review under an "initial review" promise, although §7 lists re-review labels as a non-goal.
  - **GitLab.** `aiLabeler.write` returns false for any forge but GitHub (`ailabels.go:182`). Such a row never holds the label, so condition 4 always passes. "The label is on the card" is never true there.
- Recommendation: Show the button only when there is no review card or the latest one is round 1, and only for a GitHub repository. Later rounds and GitLab keep Review now on the Pull requests page. Add both as negative cases in TC-1495.

### The extra client refresh repeats what the live hint does - Severity: Nit
- Affected scope: §3.3, first bullet (`htmx:afterRequest` triggers the form's `refresh`)
- Simplicity rationale: A `task` hint already refreshes the board through `onTask`, `boardDirty` and `boardRefresh` (`static/live.js:282-285`, `:368`), and the client board reloads on that request (`static/board.js:1020-1024`). The cited `live.js:272` also sits behind the busy check and sets the refresh flag. A bare trigger from the button skips both.
- Recommendation: Rely on the hint, or state the case it does not cover, such as a lost stream.

### One action gets two names - Severity: Nit
- Affected scope: §2, button text "Start AI review"
- Simplicity rationale: The same route is called "Review now" on the Pull requests page and in notices (`templates/bell.html:72-75`), and in the BRD. The resulting toast is shared too.
- Recommendation: Use "Review now" on the card, or give the reason for a second name.

### Function-level detail crowds out the architecture - Severity: Nit
- Affected scope: §3.1 and §3.2
- Simplicity rationale: Helper splits, `createElement` versus `dataset`, the key list and the CSS class name are implementation choices. Meanwhile the replay rule and the table path, which are design decisions, are missing or wrong.
- Recommendation: Keep the data flow, the field contract and the place where viewer rules apply. Leave the helpers to the code.

**Solid parts:** the root problem is stated correctly, no new route is added, and the rejected label-only option is fairly argued. Four tests match the four claimed numbers. §5 lists 11 dashboard files, and every code file named in §3 is among them.

Counts: B=0 M=4 N=3
