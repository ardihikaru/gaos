# Comprehension review 1: `docs/designs/board-card-menu.md` (draft 1)

Reviewer: `gaos-goldfish-comprehension`. Round 1. Counts: B=2 M=3 N=9.

## What this proposes

1. Remove the library's card actions that GAOS will never perform (Delete, Edit, Duplicate, add/delete column, delete lane); all end in a 409 or do nothing.
2. Intercept events instead of patching the library: `board.js` adds capture-phase listeners on the host element; right-click on a card opens a new GAOS card menu; right-click elsewhere blocks the library's menu; Delete/Backspace, Enter/F2 and double-click on a card are swallowed with a notice.
3. Build a GAOS card menu that uses the library's CSS classes: Move to top/bottom, "Move to <column>" for every column some status can reach, and **Cancel card**; enabled when the column is in `card.moves`, otherwise `aria-disabled` with an (i) and the reason.
4. The server sends the reasons: a `refusals` object in the paged board document (`byStatus`, `unit`, `actions`).
5. Key notices reuse the existing refusal line.
6. Ship with Go tests, manual browser tests, register updates and a minor release.

## Findings

### The library's "..." menu buttons are not intercepted, so Delete and Edit stay reachable - Severity: Blocker
- Affected scope: §1 table "What the library offers today"; §3.1 interception table and the paragraph under it.
- Finding: The list in §1 is missing two ways in. Every card the library draws contains a `button.sfb-card-menu-trigger[data-menu-trigger=card]` (`dashboard/static/vendor/sisflow/board/view/card-view.js:103-109`). Every column header has one too (`column-view.js:25-31`). The library opens its full menu when one of these is clicked (`menu.js:118-123`, listener at `menu.js:134`). §3.1 intercepts only `contextmenu`, `keydown` and `dblclick`. §3.1 also says keys whose target is a button inside a card are "left alone" because the chips stop those keys; that is true of GAOS's chips, not of this library button. Enter or Delete on a focused "..." button bubbles to `board-view.js:93-99`.
- Recommendation: List both trigger buttons in §1. Intercept `click` on `button[data-menu-trigger]` (open the GAOS menu for a card trigger; swallow a column trigger) or hide the triggers in `app.css`; extend the keydown rule to the card trigger; add a manual negative test for clicking "..." on a card and on a column header.

### The fallback reason is wrong for gate-trimmed moves: `unit` is not the only trim - Severity: Blocker
- Affected scope: §3.2 "Enabled or disabled", reason step 2.
- Finding: `decorateCardsGate` (`dashboard/sendback.go:383-403`) also removes moves, and the paged document runs it too (`board_page.go:454`): `ready` from a design-blocked review (`sendback.go:398`), and `done` from every design-kind or review-kind task in REVIEW (`sendback.go:400-401`). Both are allowed by `legalMove`, so `byStatus` has no entry and the design falls back to `refusals.unit`: a design task in Review would show "Move to Done" disabled with "Only an auto-fix admin releases a held unit-test defect." That is false.
- Recommendation: List every place that trims `Moves` (unit and gate) and either send each card's trimmed-column reasons with the card, or add the gate's reasons as keys and say how the client picks one; add a Go test that fails when a new trim appears with no reason.

### The menu outside the library root will not get the theme variables - Severity: Major
- Affected scope: §3.2 first paragraph.
- Finding: The library sets its theme colours as inline custom properties on the library root (`vendor/sisflow/board/index.js:104,135`, `theme/tokens.js:43-45`), not on the host. `.sfb-menu` and its children read `--sfb-menu-surface`, `--sfb-menu-hover`, `--sfb-danger` (`sisflow-board.css:394-472`). A `div.sfb-menu` appended to `host` is a sibling of the root, so those variables are undefined for it.
- Recommendation: Say how the menu gets the variables (copy from the root, explicit `app.css` rules, or append inside a place that inherits them and explain survival of a redraw); remove the "without new colours" claim or justify it.

### A double-click on a chip still opens the library editor and its Delete button - Severity: Major
- Affected scope: §3.1 `dblclick` row; §5 manual negative test.
- Finding: The library's handler (`editor.js:107-110`) calls `editCard` for any `dblclick` inside `.sfb-card`, buttons included. The card face has several buttons (`board.js:21-232`) and the repo chip stops only `click`.
- Recommendation: In the capture phase, swallow every `dblclick` inside `.sfb-card`; show the notice only when the target is not a control.

### The open menu and focus return after a live redraw are not specified - Severity: Major
- Affected scope: §3.2 "Keyboard and focus"; "a library redraw cannot destroy it".
- Finding: The board reloads after every move and on every live refresh (`board.js:563-567`, `598-629`, `642-646`); `board._store.load(doc)` redraws every card element. The design does not say whether the open menu re-reads `card.moves` and `card.status` or goes stale, nor how "return focus to the card" works once the element is gone. The repo popover solves this with a MutationObserver (`board.js:342-358`).
- Recommendation: Write down one behaviour for a redraw while the menu is open (close, or rebuild from the new card), and say focus returns to the card found by `data-card-id` after the redraw, with a fallback; add a manual test that opens the menu during a live refresh.

### Where the host listeners are installed is ambiguous - Severity: Nit
- Affected scope: §3.1 "installed once per mount in `mount()` next to `createBoard` (`board.js:569`)".
- Finding: `createBoard` is called inside `create()` (`board.js:534-590`), which can run again from `reload()` (`board.js:622`); listeners placed next to it would pile up.
- Recommendation: Say the listeners go in `mount()`, after `create()`, and are never added inside `create()`.

### File paths and line anchors are off - Severity: Nit
- Affected scope: §1, §3.1-§3.5, §7.
- Finding: vendor paths lack the `dashboard/static/` prefix; `commands.js` is at `.../board/commands.js`; the viewport clamp is at `menu.js:98-100`, not `93-94`; the editor's Delete button is at `editor.js:96`, not `:49`; `aria-live` is at `backoffice.html:526`, not `512`; the server table's moves are at `backoffice.html:688`, not `674`; `pagedBoard` is `board_view.go:300-309`, `handleBoardPaged` is `:311-332`.
- Recommendation: Fix the anchors and use full repository paths.

### The `refusals` JSON example contradicts the table - Severity: Nit
- Affected scope: §3.3 JSON block.
- Finding: Under `PENDING` the example lists `"canceled"` as a refusal; `legalMove` allows PENDING to canceled (`board.go:248-249`), so that key would be absent.
- Recommendation: Use a correct example, for example PENDING with `ready`, `working`, `done`.

### The "Cancel is allowed from every status except..." premise is incomplete - Severity: Nit
- Affected scope: §1, last sentence of the third paragraph.
- Finding: DEFERRED refuses every move, including cancel (`board.go:226`); "Working" covers DISPATCHED and RUNNING.
- Recommendation: Write "every status except DISPATCHED, RUNNING, DEFERRED, DONE and CANCELED".

### A file reviewers may not read, and a term it defines, are cited - Severity: Nit
- Affected scope: §3.5, last paragraph ("The three closed vocabularies (`.claude/CLAUDE.md` section 2)") and the `.claude/rules/qa-test-plan.md` reference.
- Finding: "The three closed vocabularies" is not defined in the document, and the only reference is a file outside the reviewer's allowed reading.
- Recommendation: Name the three vocabularies inline, or link a published page.

### Keyboard `contextmenu` coordinates are an unanchored assumption - Severity: Nit
- Affected scope: §3.2 Position ("`clientX` and `clientY` both 0").
- Finding: Browsers do not all report zero coordinates for a `contextmenu` started by the Menu key or Shift+F10.
- Recommendation: Mark it as an assumption, or detect keyboard origin differently, or always anchor to the card when the target is the focused card.

### The Delete notice points to Cancel even when Cancel is disabled - Severity: Nit
- Affected scope: §3.4.
- Finding: On a Done, Canceled, Working or Deferred card, "Use Cancel card in the card menu" sends the operator to an item that will be disabled.
- Recommendation: Add the hint only when `canceled` is in `card.moves`; otherwise add the cancel reason.

### The lane-header row has nothing to act on - Severity: Nit
- Affected scope: §1 table (lane row); §3.1 `contextmenu` row; §5 negative test "a lane header".
- Finding: Lane headers are hidden by `app.css:1477`; the library's column menu opens anywhere inside `.sfb-column`, the empty body included (`menu.js:46-51`), not only the header.
- Recommendation: Say the rule is "any `contextmenu` not inside a card" and drop the lane-header test.

### The operator's quote is not explained - Severity: Nit
- Affected scope: §1, "every card in Ready fails".
- Finding: It is unclear what "fails" means.
- Recommendation: Add one clause saying what was observed.

Sections confirmed accurate: the 409 routes (`main.go:854-856`, `handlers_board.go:202-212`), `legalMove`/`legalMoves`, `BoardCard.Moves` (`board.go:69`), `ErrUnitHeld` (`unitdefect.go:555`), `taskStatuses` (11 statuses), `requireBO` at `handlers_board.go:36`, the `index.js:131` exec capture, the readOnly gating, the existing test names, BR-04/05/43.
