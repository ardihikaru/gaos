# Critic review 1: `docs/designs/board-card-menu.md` (draft 1)

Reviewer: `gaos-goldfish-critic`. Round 1. Counts: B=2 M=5 N=8. Summary: the design cannot be built as written; the main problem is that the library's "..." menu button on each card is never intercepted, so Delete stays one click away.

### The library's "..." menu buttons are not intercepted, so Delete stays one click away - Severity: Blocker
- Affected scope: §1 table "What the library offers today"; §3.1 interception table; §5 Negative.
- Finding and rationale: The library renders a menu button on every card: `vendor/sisflow/board/view/card-view.js:103-109`, `class sfb-card-menu-trigger`, `data-menu-trigger="card"`, shown on hover and on focus-within (`sisflow-board.css:213-217`). Every column header has one too (`column-view.js:25-31`). Clicking either opens the library menu through a `click` listener on its root (`menu.js:118-123`, `menu.js:134`) with Edit, Duplicate, Delete, Add card and Delete column. The design intercepts only `contextmenu`, `keydown` and `dblclick`, so the reported defect is still there behind the most visible control on the card. `app.css` hides lane and row headers only (`app.css:1477`).
- Recommendation: Add the card trigger and the column header trigger to §1. In §3.1, intercept `click` in the capture phase on `host` for `button[data-menu-trigger]`: on a card open the GAOS menu anchored under the button (also a keyboard and touch way in); on a column swallow the click or hide the button in `app.css`. Add both to §5 Negative.

### The fallback reason blames the unit-defect hold for refusals it did not cause - Severity: Blocker
- Affected scope: §3.2 reason order, item 2.
- Finding and rationale: The design gate's decoration also removes moves: `sendback.go:398` drops `ready` from a design-blocked review; `sendback.go:401` drops `done` from every design or review task in REVIEW; `BoardPage` runs it at `board_page.go:454`. In all these cases the table allows the column, so `byStatus` has no entry and the client falls through to `refusals.unit`: "Move to Done: Only an auto-fix admin releases a held unit-test defect." That is false, on the most common card on a gated product.
- Recommendation: Do not infer the reason on the client from "missing from moves". Send the reason for each trimmed move with the card (for example `card.trimmed`), set where `withoutMove` is called (`sendback.go:398,401`, `unitdefect.go:590,592`), or give each trim a named sentence and a code; add a Go test that every `withoutMove` call site produces a reason.

### The TARGETS rule, read literally, makes all nine columns targets - Severity: Major
- Affected scope: §3.2 "`TARGETS` is derived from the document ... a column is a target when, for at least one status in `refusals.byStatus`, that column has no entry".
- Finding and rationale: §3.3 leaves each status's own column out of `byStatus` (`c.ID != columnOf(s)`), so every column is "absent" under at least one status (`backlog` under PENDING, `needs-you` under AWAITING_INPUT, `review` under REVIEW, `failed` under FAILED, `blocked` under BLOCKED and DEFERRED). Read literally the rule yields nine columns, not the four listed. Test 2 pins the Go table, not the client's derivation.
- Recommendation: Define it as "a column is a target when some status `s` with `columnOf(s) != c` has no entry for `c`", or better send `targets` from the server and test it in Go.

### The menu is attached outside the element that carries the theme, so it has no colours - Severity: Major
- Affected scope: §3.2 "appended to `host` ... so it takes both themes without new colours".
- Finding and rationale: The library sets its `--sfb-*` custom properties as inline styles on `view.root` (`index.js:104`, `index.js:134-135`, `tokens.js:43-46`), the `.sisflow-board` element; `host` is its parent (`board-view.js:104`). A `.sfb-menu` under `host` inherits none of `--sfb-menu-surface`, `--sfb-surface`, `--sfb-border`, `--sfb-text` (`sisflow-board.css:402-407`), and not the `.sisflow-board *` box-sizing reset (`sisflow-board.css:16-18`).
- Recommendation: At open time copy the custom properties from the `.sisflow-board` element onto the menu, or map GAOS theme variables in `app.css`; state which, and add a dark/light check to §5.

### The keydown and dblclick conditions let the library's editor and delete through - Severity: Major
- Affected scope: §3.1 rows for `keydown`, `dblclick`, and the paragraph on chips.
- Finding and rationale: The library's handlers match any descendant: `board-view.js:95-99` uses `ev.target.closest('.sfb-card')`, and `editor.js:107-109` does the same for dblclick. Keydown: Enter or Delete on the library's own `.sfb-card-menu-trigger` has no stopper, so it reaches `editCard` or `deleteCard` (the optimistic removal again). dblclick: the chips stop `keydown` only, so a double-click on the repo, timing or conversation chip, or on "Revise design", reaches `editor.js:109` and opens the editor with its Delete button (`editor.js:96`).
- Recommendation: Swallow every Enter, F2, Delete, Backspace and dblclick whose target is inside a `.sfb-card`; show the notice only when the target is the card itself; do not swallow keydown on a GAOS chip, but do on the library's trigger.

### Move to top and Move to bottom use the client's cell index, but the server reads a whole-column index - Severity: Major
- Affected scope: §3.2 group "order".
- Finding and rationale: `reorderColumn` ranks the task among all of the product's tasks in that column (`board.go:479-488`), including cards hidden by the filter and past the current depth (`MAX_SHOWN`, `board.js:476`). The design takes "first", "last" and "end of that cell" from the client's filtered, paged cell, keyed by (column, story row). Move to bottom sends `count-1` of the visible cell, which is not the bottom; "hidden when first in its cell" hides Move to top for a card that is not first in the column. Each writes a `TaskReordered` event (`board.go:458`) for a position the operator did not ask for.
- Recommendation: For bottom send `index: -1` (clamped, `board.go:486-487`); for top `index: 0`; show both always or hide only when `doc.counts[column] <= 1`; state that a reorder writes an event and is not status-dependent.

### There is no dependable keyboard path to Cancel card on macOS or on keyboards without a Menu key - Severity: Major
- Affected scope: §3.2 "Keyboard and focus ... the Menu key and Shift+F10"; §3.4 hint; §5 Positive.
- Finding and rationale: §3.4 tells users to press Delete and then the Menu key. Most macOS keyboards have no Menu key and Shift+F10 is not guaranteed to fire `contextmenu` in Safari, leaving keyboard-only operators no way to Cancel card.
- Recommendation: Use the card's focusable menu button as the main keyboard entry and say "the card's ⋯ button" in the §3.4 hint; keep `contextmenu` as secondary; list browsers and platforms covered in §5.

### Keyboard-origin detection by `clientX == clientY == 0` is unbacked - Severity: Nit
- Affected scope: §3.2 Position.
- Finding and rationale: Chromium fills in coordinates for a keyboard-triggered `contextmenu` from the focused element, so they are not always 0,0.
- Recommendation: Always anchor to the card's (or trigger button's) bounding box when `ev.target` is a focused card, or label it as an assumption.

### Line references have drifted - Severity: Nit
- Affected scope: §3.1-§3.5, §1.
- Finding and rationale: Correct: `board.go:69,158-168,182-187,223-252,254-264,365-367`, `handlers_board.go:36,202-212,206-210`, `unitdefect.go:555,581-595`, `index.js:131`, `board.js:569`, `main.go:854-856`, `NOTICE-sisflow.txt:9`. Wrong: `board_view.go:299-308` (actual `300-309`); `handleBoardPaged :317-329` (`:311-332`); `backoffice.html:512` (`:526`); `menu.js:93-94` (`99-100`); `commands.js:15-17` (`vendor/sisflow/board/commands.js:13-15`); `editor.js:49` as the Delete button (`:96`; `:49` is `remove()`).
- Recommendation: Correct the anchors.

### Lane-header interception and the lane-menu entry are moot - Severity: Nit
- Affected scope: §1 table row "Right-click a lane header"; §3.1 row 2; §5 Negative.
- Finding and rationale: The paged document sends `Rows: []` (`board_view.go:324`); lane headers are hidden (`app.css:1477`; `board.js:571-573`). The column-menu path covers the whole `.sfb-column`, including the empty body (`menu.js:46`).
- Recommendation: Phrase the rule as "any `contextmenu` inside the library root that is not inside a card" and drop lane headers from the checklist.

### "Which never worked" is false for Collapse - Severity: Nit
- Affected scope: §8 changelog text; §2 decision 2.
- Finding and rationale: Collapse and expand in the column menu work (client-only, `menu.js:27`); the header's chevron keeps that (`column-view.js:14-19`). Move to top and bottom are neither "never allowed" nor status-dependent, so decision 2 does not classify them.
- Recommendation: Reword the changelog; add "status-independent actions that work stay" to decision 2.

### The menu's lifecycle across reloads and remounts is not stated - Severity: Nit
- Affected scope: §3.1 "installed once per mount in `mount()` next to `createBoard` (`board.js:569`)"; §3.2.
- Finding and rationale: `createBoard` is inside `create()`, which can run again (`board.js:622`); "next to createBoard" would install duplicate listeners. `container.replaceChildren` on a re-create, and a live `reload()`, can leave an open menu showing stale `card.moves` or a removed card. Nothing says what happens before `doc` has loaded, when `refusals` is undefined.
- Recommendation: Say "in `mount()`, once, outside `create()`"; close or rebuild the menu on every `reload()` and `create()`; do not open the menu until `doc.refusals` exists.

### There is no risks section - Severity: Nit
- Affected scope: the whole document.
- Finding and rationale: The design relies on library internals (`.sfb-card`, `[data-menu-trigger]`, `board._store`); a future re-vendoring can add an entry point, as the trigger button shows, without any test catching it. Client behaviour is covered only by a manual check.
- Recommendation: Add a short Risks section naming the re-vendoring checkpoint.

### The Delete notice repeats itself - Severity: Nit
- Affected scope: §3.4.
- Finding and rationale: The server sentence ends "move it to canceled" (`handlers_board.go:209`) and the constant hint says "Use Cancel card in the card menu": two instructions for one action.
- Recommendation: Drop the hint or change the server sentence; since the sentence is shared with the 409 body, the safer edit is the client hint.
