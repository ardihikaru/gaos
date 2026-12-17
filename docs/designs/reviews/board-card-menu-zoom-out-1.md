# Zoom-out review 1: `docs/designs/board-card-menu.md` (draft 1)

Reviewer: `gaos-goldfish-zoom-out`. Round 1. Counts: B=1 M=1 N=5.

The design is aimed at the right problem. It keeps the vendored library unmodified, stays out of `legalMove`, and has the server send the reasons it already computes instead of copying them into the client. Rejecting `readOnly` and wrapping `exec` is correct: `board-view.js:107` and `index.js:131` say what the design says they do. Claims checked and holding: the reachability claims about `legalMove` (`board.go:223-252`); the unit-defect trim (`unitdefect.go:581-595`, reached through `board_view.go:323,356-361`); `ErrUnitHeld` (`unitdefect.go:555`); the refused routes (`main.go:854-856`); the refusal map in `handleCardRefused` (`handlers_board.go:206-210`).

## Findings

### The library's visible "dots" menu buttons are not intercepted - Severity: Blocker
- Affected scope: §1 table; §3.1 interception table (rows `contextmenu` and `keydown`).
- Simplicity rationale: The design treats right-click and keys as the only ways into the library menu. There is a third, visible on every card and column: `button.sfb-card-menu-trigger[data-menu-trigger="card"]` (`dashboard/static/vendor/sisflow/board/view/card-view.js:103-109`) and `[data-menu-trigger="column"]` (`column-view.js:25-31`). A plain `click` on either opens the library menu (`menu.js:118-123`, listener at `menu.js:134`), with Edit, Duplicate, **Delete**, Delete column. `app.css` does not hide them (its only related rule is `app.css:1476-1477`, lane and search). The §3.1 keydown condition skips a button inside a card; the trigger is the library's, not a GAOS chip, and stops nothing, so Enter or F2 on it reaches `board-view.js:95,98` (`editCard`) and Delete or Backspace reaches `:99` (`deleteCard`). The operator's complaint can still be reproduced with one click, and neither §5 manual check would catch it.
- Recommendation: Add one capture-phase `click` row on `host` for `button[data-menu-trigger]`: `card`: `stopPropagation()` and open the GAOS menu anchored under the button (also a visible, touch-friendly way in); `column`: `stopPropagation()`, and hide the button in `app.css` next to `:1477`. Widen the keydown condition to the card or its `.sfb-card-menu-trigger`. Add both cases to §1 and the §5 Negative list.

### The "order" group is unrequested, and "Move to bottom" is unspecified and wrong on a paged or filtered column - Severity: Major
- Affected scope: §3.2 item 1.
- Simplicity rationale: Operator decision 2 keeps only items that depend on the card's status. Reordering depends on none and was not part of the complaint, yet the design keeps two items for it. "These send `moveCard` to the same column" leaves the bottom `index` undecided (README rule 6). The obvious reading (`ctx.count - 1`, `menu.js:13`) uses the length of the client's cell, capped at the column's depth (`board.js:476,655`) and narrowed by the filter, while `reorderColumn` ranks over the whole column (`board.go:468-480`): on a 500-card column showing 30 cards, "Move to bottom" lands at position 30. The "hide when already last" test has the same flaw.
- Recommendation: Drop the order group; dragging still reorders. If it stays, send a sentinel index the server clamps (`board.go:463-464`) and base visibility on `doc.counts[column]`.

### Lane-header interception targets something that is never on screen - Severity: Nit
- Affected scope: §1 table row "lane header"; §3.1 row 2.
- Simplicity rationale: The client board has no lanes: `Rows: []BoardRow{}` (`board_view.go:324`), the comment at `board.js:571-572`, lane headers `display:none` (`app.css:1477`).
- Recommendation: Remove the lane row from both tables, or mark it unreachable today.

### `refusals.actions.add` has no reader - Severity: Nit
- Affected scope: §3.3 `actions`; §5 test 3.
- Simplicity rationale: Columns always set `AddCard` false (`board.go:30`) and §3.4 uses only `delete` and `edit`.
- Recommendation: Keep the shared `cardActionRefusals` variable for the handler; put only `edit` and `delete` in the document.

### `byStatus` ships about 55 never-shown sentences to support a speculative future rule - Severity: Nit
- Affected scope: §3.2 "`TARGETS` is derived from the document"; §3.3 size paragraph.
- Simplicity rationale: 11 statuses x 8 columns = 88 pairs; 11 are allowed, which leaves 77 refusals, not "at most 88"; 55 of them are for backlog, needs-you, blocked, review and failed, which no status can ever reach. They exist only so the client can derive `TARGETS` if a future rule makes one reachable.
- Recommendation: Have `boardRefusals()` keep only the columns reachable for some status (22 entries); `TARGETS` is then just the key set.

### The rejected "reasons on every card" option is costed with an inflated figure - Severity: Nit
- Affected scope: §4 row 5.
- Simplicity rationale: "8 sentences x 300 cards x 9 columns" is about 1.5 MB, not "hundreds of KB"; the fair version (at most 3 disabled target items per card) is not stated. The rejection still stands, on the wrong numbers.
- Recommendation: State the fair version and its worst case; keep the conclusion.

### Small factual and anchor slips - Severity: Nit
- Affected scope: §1 paragraph 2; §1 table; §3.1.
- Simplicity rationale: "Cancel allowed from every status except Working, Done and Canceled" leaves out DEFERRED (`board.go:226`); every vendor path lacks the `dashboard/static/` prefix; the editor's Delete button is at `editor.js:96`, not `:49`.
- Recommendation: Correct the sentence and the anchors.

The change list names 13 files (3 Go, 1 new test, 2 static, 5 register files, 2 changelog files); no target is stated, so there is nothing to reconcile.
