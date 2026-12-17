# Readiness review 1: `docs/designs/board-card-menu.md` (draft 1)

Reviewer: `gaos-goldfish-readiness`. Round 1. Counts: B=3 M=6 N=4. Most file:line claims hold; four do not and together block implementation: a premise about what trims `card.moves`, the rule that derives `TARGETS`, the list of paths into the library menu, and where the menu gets its theme.

### Wrong premise: the unit-defect trim is not the only server trim of `card.moves` - Severity: Blocker
- Affected scope: section 3.2, reason fallback item 2 ("which today is only the unit-defect trim ... `unitdefect.go:581-595`"), and section 6.
- Finding: `decorateCardsGate` also removes moves from `card.moves` (`dashboard/sendback.go:398` and `:401`): `ready` from a review the design gate blocked with `design-blocked`, and `done` from every design or review task in REVIEW. The paged document runs it too (`dashboard/board_page.go:454`). The table allows both columns for those statuses, so the fallback would label "Move to Done" on every design or review card in Review with `refusals.unit`, which is false for those cards.
- Recommendation: List every trim (gate and unit) with its own reason, and decide how the client gets it: a per-card trim reason sent by the server, or more keys in `refusals` with the condition the client tests. Add a Go test that pins every `withoutMove` call site to a reason key.

### The `TARGETS` rule contradicts the target set it is supposed to produce - Severity: Blocker
- Affected scope: section 3.2 ("a column is a target when, for at least one status in `refusals.byStatus`, that column has no entry"), section 3.3 (`c.ID != columnOf(s)` is skipped), section 5 test 2.
- Finding: `boardRefusals()` never records a status's own column, so `byStatus["PENDING"]` has no `backlog` key, `AWAITING_INPUT` has no `needs-you`, `BLOCKED` and `DEFERRED` have no `blocked`, `REVIEW` has no `review`, `FAILED` has no `failed`. Read as written, all 9 columns are targets, contradicting the stated four, and would put permanently disabled items on the menu against decision 2. Test 2 ("refused for every status") cannot be written as stated.
- Recommendation: Word the rule as "for at least one status `s` with `columnOf(s) != c`, `byStatus[s][c]` is absent", write the client predicate out in full, and word test 2 the same way.

### The library menu is still reachable through its own trigger buttons - Severity: Blocker
- Affected scope: section 3.1, the interception table, and the paragraph on chips.
- Finding: Every card shows a "..." button, `button.sfb-card-menu-trigger[data-menu-trigger="card"]` (`vendor/sisflow/board/view/card-view.js:103-109`); every column header has one (`view/column-view.js:25-31`). A click on either opens the library menu with Edit, Duplicate, Delete and Delete column (`view/menu.js:118-123, 134`). `app.css` does not hide them. The design intercepts only `contextmenu`, `keydown` and `dblclick`. The keydown exclusion for buttons inside a card assumes chips stop the keys; the library's trigger is not a chip: Enter on it reaches `onKey` (`board-view.js:95, 98`), whose `closest('.sfb-card')` matches, so the editor opens with its Delete button (`editor.js:96`).
- Recommendation: Add a capture-phase `click` row for `button[data-menu-trigger]` (card: open the GAOS menu under the button; column: swallow or hide in `app.css`, naming the selector); add a `keydown` row for Enter, F2, Delete and Backspace on `.sfb-card-menu-trigger`; add both to the negative manual cases.

### A double-click on a chip still opens the library editor - Severity: Major
- Affected scope: section 3.1, the `dblclick` row.
- Finding: The library's handler opens the editor for any dblclick whose target has an ancestor `.sfb-card` (`editor.js:107-110`), a chip button included; the design's exclusion lets such events through, so a double-click on the repo, timing or conversation chip, or on "Revise design", opens the editor and its Delete button.
- Recommendation: `stopPropagation()` on every dblclick inside `.sfb-card`; show the notice only when the target is not interactive.

### A menu appended to `host` loses the library theme tokens - Severity: Major
- Affected scope: section 3.2 ("appended to `host` ... so it takes both themes without new colours").
- Finding: `applyTheme` writes the `--sfb-*` custom properties as inline styles on `view.root` (`vendor/sisflow/board/index.js:134-135`, `theme/tokens.js:43-45`); `host` is root's parent. `.sfb-menu` and `.sfb-menu-item` take colours from `var(--sfb-menu-surface, var(--sfb-surface))`, `--sfb-border`, `--sfb-text` (`sisflow-board.css:402-407, 453-454`); nothing in `app.css` defines `--sfb-*`. A sibling menu gets an undefined background, border and text colour in both themes.
- Recommendation: Either copy the custom properties from `view.root` onto the menu when it opens (say which and how a theme switch updates it), or keep the menu inside root and say how it survives a `render()` that clears root (`board-view.js:76`).

### "Move to bottom" sends the wrong index on a truncated or filtered column - Severity: Major
- Affected scope: section 3.2, group "order".
- Finding: The client cell holds at most the shown depth (30 by default, 300 at most), and only filtered cards; `reorderColumn` indexes across every task in the column (`board.go:468-493`). Sending the visible `count - 1` puts the card in the middle of a long column. No index formula is given for either item, and the hide conditions rest on the same visible-only view.
- Recommendation: State the payloads: Move to top `index: 0`; Move to bottom `index: -1`, clamped at `board.go:486-487`; state whether the hide conditions use the visible cell or `counts[column]`; give the exact `index` for `Move to <column>`.

### No phases, exit conditions or verification commands - Severity: Major
- Affected scope: the whole document.
- Finding: The work is not split into phases; nothing orders the Go document field and test, `handleCardRefused`, `board.js` and `app.css`, the registers. No step has an exit condition or a command with an expected result.
- Recommendation: Add phases, for example (1) server `refusals` with its tests, (2) client interceptions and menu, (3) registers and release, each with a command and its expected output.

### QA identifiers and register counts are not allocated - Severity: Major
- Affected scope: section 5 and the section 3.5 register row.
- Finding: No TC IDs and no Go test function names are allocated; it does not say how many rows are added, or whether the manual cases get a TC row. The registers carry counts and none of their deltas follow from the change list.
- Recommendation: Name the test functions, give the number of new TC rows and their case types, and the count delta each file must carry; if IDs are fixed at implementation, say how they are chosen.

### Where focus goes after a move is undecided - Severity: Major
- Affected scope: section 3.2, the keyboard and focus paragraph.
- Finding: An accepted move triggers `reload` (`board.js:566`); `render()` clears root and rebuilds every card (`board-view.js:76-80`), so the focused element no longer exists, and the card may now be in another column or filtered out. One engineer would refocus the stale node, another would look it up again by `data-card-id`.
- Recommendation: Specify a re-lookup by `data-card-id` after the reload and its `requestAnimationFrame`, and a fallback when the card is gone.

### Which `contextmenu` targets are suppressed is ambiguous - Severity: Nit
- Affected scope: section 3.1, row 2.
- Finding: The library opens its column menu anywhere inside `.sfb-column`, the empty cell body included, and its background menu on the toolbar (`menu.js:46-57`).
- Recommendation: Write the rule as "any target inside the library root and not inside `.sfb-card`".

### Where the listeners are installed is ambiguous - Severity: Nit
- Affected scope: section 3.1 ("installed once per mount in `mount()` next to `createBoard` (`board.js:569`)").
- Finding: `createBoard` is called inside `create()`, which runs again through the fallback at `board.js:622`.
- Recommendation: Say "in `mount()`, after `create()` at `board.js:631`, outside `create()`".

### Stale line anchors - Severity: Nit
- Affected scope: section 3.4 (`backoffice.html:512`) and section 7 (`backoffice.html:674`).
- Finding: The `.board-status[aria-live="polite"]` element is at `templates/backoffice.html:526`; the server board's move buttons are at `:622` and the table's at `:688`; `board_view.go:299-308` is `300-309`.
- Recommendation: Update the anchors and give the `templates/` path.

### `refusals.actions.add` is sent but nothing reads it - Severity: Nit
- Affected scope: section 3.3, `actions`.
- Finding: Every column has `addCard: false` (`board.go:30`) and no client path shows the `add` sentence; test 3 pins it anyway.
- Recommendation: State that it is kept only for parity with the 409 response, or drop it from the document.

Sections confirmed sound: section 4 (alternatives rejected) and section 6 (security); the claims about `menu.js`, `board-view.js`, `index.js:131`, `main.go:854-856`, `handleCardRefused`, `ErrUnitHeld`, the 11 statuses and the 9 columns.
