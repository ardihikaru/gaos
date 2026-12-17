# Board card menu: say what a card may do, and why not

Status: Approved (2026-12-18), revision 3 (after review rounds 1 and 2; reports and triage in `docs/designs/reviews/board-card-menu-*-1.md` and `-2.md`)

## 1. Problem

The Board tab (the client board, `dashboard/static/board.js`, built on the vendored sisflow
library under `dashboard/static/vendor/sisflow/`) offers actions that GAOS will never perform,
and gives no reason when an action is not allowed. On 2026-12-18 an operator reported: "there is
a `delete` option, but cards cannot be deleted; every card in Ready, I cannot delete it." What was
observed: the Delete item is in the card's right-click menu and the card's `⋯` button, and
choosing it removes the card from the screen for a moment and puts it back with a refusal.

Every way into a mutating library action that the audit of the vendored tree found, as of the
pinned vendored commit (`dashboard/static/vendor/sisflow/NOTICE-sisflow.txt:9-13`; all paths below are under
`dashboard/static/vendor/sisflow/board/` unless they start with `dashboard/`):

| # | Entry point | What it can run | Source |
|---|---|---|---|
| E1 | Right-click anywhere in a card | Edit, Duplicate, Move to top/bottom, Move to every other column, **Delete** | `view/menu.js:6-21`, listener `menu.js:133` |
| E2 | Click the `⋯` button on a card (`button.sfb-card-menu-trigger[data-menu-trigger=card]`), shown on hover and on focus-within | the same card menu | `view/card-view.js:103-109`, `menu.js:118-123,134`, `sisflow-board.css:213-217` |
| E3 | Click the `⋯` button on a column header (`[data-menu-trigger=column]`) | Add card, Collapse, Move left/right, **Delete column** | `view/column-view.js:25-31`, `menu.js:22-31` |
| E4 | Right-click a column (header or empty body), a lane header, or the toolbar/background | the column, lane and background menus (Add column, Delete lane, ...) | `menu.js:22-36,46-57` |
| E5 | Focused card (or its `⋯` button): Delete or Backspace | `deleteCard` | `view/board-view.js:95-99` |
| E6 | Focused card (or its `⋯` button): Enter or F2; double-click anywhere inside a card (a chip included) | `editCard`, which opens an editor that has its own Delete button | `board-view.js:98`, `view/editor.js:96,107-115` |
| E7 | The toolbar's undo and redo buttons (`.sfb-toolbar .sfb-icon-button`, no distinguishing class; the third one, export, has no handler), and Ctrl/Cmd+Z, Ctrl/Cmd+Shift+Z, Ctrl/Cmd+Y anywhere in the library root | `undo`, `redo`: the library sends the reverse of its last change to the server as a move, e.g. after **Cancel card**, Ctrl+Z asks for canceled to the previous column, which the server refuses (`board.go:232-233`): the same symptom as Delete | `view/board-view.js:23-25,96-97`, `board/index.js:158-161` |

What the server does with them: `POST`, `PUT` and `DELETE` on a card are registered as
deliberate refusals and always answer 409 (`dashboard/main.go:854-856`,
`dashboard/handlers_board.go:202-212`). Columns are fixed. The paged document sends no lanes
(`dashboard/board_view.go:324`, `Rows: []BoardRow{}`) and lane headers are hidden
(`dashboard/static/app.css:1477`), so lane entry points exist in the library but cannot be reached
on this board today.

A card is never deleted in GAOS: its history is the event log (BR-04, BR-05). The only way out of
the active columns is **Cancel**, which `legalMove` allows from every status except DISPATCHED and
RUNNING (a live turn, `dashboard/board.go:245-246`), DEFERRED (`board.go:226`, every move
refused), DONE and CANCELED (`board.go:233-234`), at `dashboard/board.go:223-252`.

The state-dependent facts a menu needs already exist on the server: `BoardCard.Moves`, the columns
a card may be moved to now (`board.go:69`, `legalMoves` at `board.go:254-264`), and the reason
for a refusal, the second return of `legalMove` (`board.go:223`). The client has the first and
not the second; the reason is only sent after the operator has tried.

**Two further server trims remove columns from `Moves` after `legalMove`**, and both must be
explained too (found in review round 1):

| Trim | Removes | For | Source |
|---|---|---|---|
| Design gate | `ready` | a review blocked with `design-blocked` | `dashboard/sendback.go:398` |
| Design gate | `done` | every design or review task in REVIEW | `sendback.go:400-401` |
| Unit defect | `canceled`; also `ready` for a held card | a unit-defect card, for a viewer who is not an auto-fix admin | `dashboard/unitdefect.go:581-595` |
| Gate hold (**new, found in round 2; today a read-time refusal in `MoveCard` only**) | `ready` | a BLOCKED card the design gate holds (`gateHoldsLocked`) | refused at `board.go:389-394`; `decorateCardsGate` does not trim it today |

The first two run in `decorateCardsGate` (called from `dashboard/board_page.go:454` for the paged
document). Their sentences already exist, inline, in `MoveCard`: `board.go:411` ("... the design
gate decides when it is done, not an approval") and the design-blocked sentence in the unblock
branch of `MoveCard`. The unit sentence is `ErrUnitHeld` (`unitdefect.go:555`).

## 2. Decisions taken by the operator (2026-12-18)

Operator statements in the conversation of 2026-12-18, recorded only here (no decision-log row;
see the non-goals).

1. **No hard delete.** "Delete" becomes **Cancel card**, the real action: enabled when allowed,
   shown disabled with an (i) and the reason when not.
2. **An item that can never be allowed is removed**, not shown disabled. Items that do not depend
   on status are kept only if requested. Reordering was not requested, so "Move to top/bottom" is
   removed; dragging still reorders.

## 3. The change

### 3.1 Intercepting every entry point (`dashboard/static/board.js`)

The vendored library stays unmodified (`NOTICE-sisflow.txt:9-13`). It cannot be switched off per
item: `board.readOnly` removes every mutating item but also disables dragging
(`board-view.js:107`, `board/commands.js:13-15`), the board's main action. `board.exec` cannot be
wrapped: the view captures it at mount (`board/index.js:131`, `exec: board.exec.bind(board)`). So
`board.js` intercepts DOM events **in the capture phase on the host element**, an ancestor of the
library's root (the library listens on its own root: `menu.js:133-134`, `board-view.js:110`,
`editor.js:115`); a `stopPropagation()` there keeps the event from every library listener.

The listeners are installed **once, in `mount()`**, after the guard that stops a second mount of
the same host (`board.js:493`) and **outside `create()`** (`board.js:534-590`), which can run
again from `reload()` (`board.js:622`). They are removed with the host.

| Event (capture, on `host`) | Condition on `ev.target` | Action |
|---|---|---|
| `click` | inside `button[data-menu-trigger="card"]` | `stopPropagation()`; open the GAOS card menu anchored under the button (3.2). This is the **primary keyboard and touch path**: the button is focusable and Enter/Space fire `click` |
| `click` | inside `button[data-menu-trigger="column"]` | `stopPropagation()` and nothing else. The button is also hidden by `app.css` (3.5), because a control that does nothing should not be drawn |
| `contextmenu` | inside a `.sfb-card` | `preventDefault()`, `stopPropagation()`, open the GAOS card menu at the pointer |
| `contextmenu` | inside the library root, not inside a `.sfb-card` (column header or body, lane header, toolbar, background) | `stopPropagation()` only; the browser's own menu opens, the library's does not |
| `keydown` Delete or Backspace | the `.sfb-card` itself or its `.sfb-card-menu-trigger` | `stopPropagation()`; show the delete notice (3.4) |
| `keydown` Enter or F2 | the `.sfb-card` itself | `stopPropagation()`; show the edit notice (3.4) |
| `keydown` Enter, Space or F2 | the `.sfb-card-menu-trigger` | `stopPropagation()` and **never `preventDefault()`**, so the native `click` of Enter and Space still fires and opens the menu (first row). F2 on the trigger shows the edit notice; Enter and Space show nothing. This row exists because the library's `onKey` (`board-view.js:95,98`) matches any target inside a card, the trigger included |
| `keydown` Ctrl/Cmd + Z or Y (Shift allowed) | anywhere inside the library root | `preventDefault()` and `stopPropagation()`; show the undo notice (3.4) |
| `click` | inside `.sfb-toolbar .sfb-icon-button` | `stopPropagation()`; the three buttons (undo, redo, export) are hidden by `app.css` (3.5); implementation first confirms GAOS's own toolbar code adds no button of that class (`grep sfb-icon-button dashboard/static/board.js`) |
| `dblclick` | anywhere inside a `.sfb-card` | `stopPropagation()`; show the edit notice only when the target is not inside `button, a, input, textarea, select` |

A `keydown` whose target is one of GAOS's own chips (repo, timing, conversation, "Revise design",
"Needs you") is **not** touched: those handlers stop the keys themselves (`board.js:29-32, 99,
118, 144, 224`). The `dblclick` row covers the chips, which do not stop `dblclick`.

If `doc.refusals` is not loaded yet (before the first load, or after a failed one) the `contextmenu`
and trigger-`click` rows still stop the library, and open no menu.

### 3.2 The card menu

Rendered by `board.js` as `div.sfb-menu.gm-menu[role=menu][tabindex=-1]` appended to `host` (a
sibling of the library root, so a library redraw cannot destroy it). It uses the library's own
classes (`sfb-menu`, `sfb-menu-head`, `sfb-menu-kicker`, `sfb-menu-group`, `sfb-menu-item`,
`sfb-menu-separator`, `is-danger`), which are **not** scoped to the library root in
`sisflow-board.css:394-472`. Their colours come from `--sfb-*` custom properties that the library
sets as **inline styles on its root element** (`board/index.js:134-135`, `theme/tokens.js:43-46`),
so a sibling would inherit none of them. When the menu opens, `board.js` copies every inline
custom property whose name starts with `--sfb-` from the `.sisflow-board` element onto the menu
(`for (const p of root.style) if (p.startsWith("--sfb-")) menu.style.setProperty(...)`), and
`app.css` gives `.gm-menu, .gm-menu *` the `box-sizing: border-box` the library applies under
`.sisflow-board` (`sisflow-board.css:16-18`). The menu is closed by a **capture-phase
`pointerdown` on `document`** outside it (as the repo popover does, `board.js:396-402`, because
the repo chip stops its own `click`, `board.js:226-227`), including on the theme switch, so a stale
theme cannot persist. Opening the menu first closes the repo popover, and Escape closes the menu
before it reaches the popover's handler (`board.js:370-375`).

**Accessible names.** The library names the card's `⋯` button `Edit: <label>` (`card-view.js:85,105-107`,
catalog key `menu.edit`), wrong for a menu that has no Edit; `board.js` overrides the key the way it
already overrides `lane.none` (`board.js:573`) so the name reads `Actions: <label>`. Each item has
`role="menuitem"`. The reason line is a **sibling** element after the item (both inside a wrapper
`div[role=none]`), not part of the item's name, and the item has `aria-describedby` pointing at it, so
a screen reader reads the label, then the reason once. A long label is shortened with an ellipsis
like the library's own menu (`sisflow-board.css:418-424`), not wrapped; reasons wrap.

**Position.** At the pointer, clamped into the viewport as `menu.js:99-100` does. When the pointer
coordinates of the event lie outside the bounding box of the card (a keyboard-originated
`contextmenu`, whose coordinates browsers fill in differently), or when the menu opens from the
`⋯` button, it is anchored at the bottom-left of that card's or button's bounding box.

**Header.** Kicker `card`, title the card's label (as `menu.js:61`), set with `textContent`.

**Items**, two groups separated by a separator (a group with no items is not drawn):

1. **"status"**: one item per column in `refusals.targets` other than `canceled` and other than the
   card's own column, in board order, labelled `Move to <column label>`.
2. **"danger"**: `Cancel card` (column `canceled`), with `is-danger`. Shown whenever
   `canceled` is in `refusals.targets` and is not the card's own column.

`refusals.targets` is computed **by the server** (3.3), so the client derives nothing.
With today's table it is `["ready","working","done","canceled"]`. `backlog`, `needs-you`,
`blocked`, `review` and `failed` are refused for every status and never appear.

**Enabled or disabled.** An item is **enabled** when its column is in `card.moves`. Otherwise it is
**disabled**: `aria-disabled="true"` (not the `disabled` attribute, so it stays in the arrow-key
order and a screen reader reads it), it does nothing when activated, and it shows an (i) glyph and
the reason on a second line, always visible (no hover needed). The reason is the first that exists
of:

1. `card.trimmed[column]`, the sentence the server sets at the call site that trimmed the move
   (3.3);
2. `refusals.byStatus[card.status][column]`, the table's refusal;
3. the constant `This card cannot be moved there now.`, which a Go test proves is never reached for
   a card the server produces (3.6, test 2).

The reason line has a generated id (`gm-why-<n>`, `n` a counter local to the menu, never built from a
card id or label) and the item has `aria-describedby` pointing at it.

**Activating an enabled item** closes the menu and calls
`board.exec("moveCard", { id, to: { column, row: card.row, index: board._store.cell(column, card.row).length } })`,
exactly what the library's own menu does (`menu.js:14-19`) and the same request a drag sends. The
server stays the authority (BR-43); a refusal that still happens appears on the existing refusal
line (`board.js` `refuse()`, v0.98.3). `Move to Working` is a dispatch and spends model time as
dragging does; it has no extra confirmation (non-goal).

**Keyboard and focus.** The menu opens with focus **on the menu container**, not on any item, so
that Enter alone never dispatches or cancels. ArrowDown moves to the first item, ArrowUp to the
last; ArrowDown/ArrowUp/Home/End move over **all** items, disabled ones included.

**How the menu closes, and where focus goes** (one rule per way; "the card" is always found again
by `data-card-id`, never kept as a node):

| Close | Focus |
|---|---|
| Escape, or activating a disabled item | the card, at once; if it is gone from the page, the first `.sfb-card`; none if there is none |
| Tab | closes, and focus moves naturally; never forced back |
| `pointerdown` outside | closes; focus stays where the click put it |
| Activating an enabled item | `pendingFocus = id` is set; `reload()` consumes it in `requestAnimationFrame` after `store.load`, with the same fallback as the first row |
| The fallback `create()` in `reload()` (`board.js:622`) | the menu is closed and its state cleared **before** `create()`, because `board.destroy()` empties the host (`board-view.js:104,123`) and takes the sibling menu with it |

**While the menu is open and the board reloads** (the board reloads after a move and when the
server-rendered form refresh fires, `board.js:642-646`; the `live.js` event stream and its
30-second tick only update timestamps and are not reload sources): the menu **stays open and is
rebuilt** from the new document, in `reload()` right after `store.load`. The card is found again by
id; if it is gone the menu closes; otherwise `card.moves`, `card.status` and `card.trimmed` are
re-read and the items redrawn. **Focus is kept by column id, not by index**: if the focused
item's column is still an item and the card's own column did not change, it keeps focus;
otherwise focus moves to the menu container. This keeps a refresh that moves the card (the
runner takes it from Ready to Working) from sliding focus from **Move to Working** onto
**Cancel card** under an Enter the operator already decided on.

**Motion.** None: the menu appears and disappears instantly, as the library's does. Nothing added to
`app.css` for it uses `transition` or `animation`, so `prefers-reduced-motion` needs no rule.

### 3.3 The server sends the reasons (`dashboard/board.go`, `dashboard/sendback.go`, `dashboard/unitdefect.go`, `dashboard/board_view.go`, `dashboard/handlers_board.go`)

**The document.** `pagedBoard` (`dashboard/board_view.go:300-309`), the document the client board
loads, gains one field:

```json
"refusals": {
  "targets": ["ready", "working", "done", "canceled"],
  "byStatus": { "PENDING": { "ready": "<sentence>", "working": "<sentence>", "done": "<sentence>" }, "DONE": { "ready": "<sentence>", "working": "<sentence>", "canceled": "<sentence>" } },
  "actions": { "edit": "<sentence>", "delete": "<sentence>" }
}
```

- `targets` and `byStatus` come from one function `boardRefusals()` in `board.go`, computed **once
  at package initialisation** into a package variable (the inputs are constants): no per-request
  work and no lock. For every status `s` in `taskStatuses()` (`dashboard/taskstate.go:116`, 11
  statuses) and every column `c` in `boardColumns` (`board.go:158-168`, 9 columns) with
  `c.ID != columnOf(s)`, call `legalMove(TaskRecord{Status: s}, c.ID)` (it reads only `t.Status`,
  `board.go:223-250`). `c` is a **target** when for at least one such `s` the action is non-empty.
  `byStatus[s][c]` holds the reason only for a target `c` whose action is empty (a refusal);
  a missing key means the table allows it for that status. `targets` is in board order.
  Count: 11 statuses x 4 targets, minus the cells that are a status's own column or are allowed,
  is at most 44 sentences of about 100 characters, about 4 KB, sent on every board load and
  reload. The document already carries up to `MAX_SHOWN` (300) cards per column (`board.js:476`),
  so this is small next to it.
- `actions.edit` and `actions.delete` are the `PUT` and `DELETE` sentences of one package
  variable `cardActionRefusals` that **replaces the map literal in `handleCardRefused`**
  (`handlers_board.go:206-210`); the handler and the document read the same variable, so the notice
  and the 409 body cannot differ. The `POST` sentence stays in the variable for the handler;
  nothing reads it in the client, so it is not sent.

**The per-card reasons.** `BoardCard` (`board.go:69` neighbourhood) gains
`Trimmed map[string]string \`json:"trimmed,omitempty"\``: column to sentence, set **at each place
a move is removed after `legalMove`**, and only there:

| Call site | Sets `Trimmed[...]` to |
|---|---|
| `sendback.go:398`, `ready` of a design-blocked review | `designBlockedUnblockWhy(id)` |
| `sendback.go:400-401`, `done` of a design or review task in REVIEW | `gateOwnsDoneWhy(id, kind)` |
| `unitdefect.go:590`, `canceled` of a unit-defect card (non-admin) | `ErrUnitHeld.Error()` |
| `unitdefect.go:592`, `ready` of a held unit card (non-admin) | `ErrUnitHeld.Error()` |
| **new** `decorateCardsGate`, `ready` of a BLOCKED card for which `gateHoldsLocked` is true | `gateHeldWhy(id, kind)` |

`designBlockedUnblockWhy`, `gateOwnsDoneWhy` and `gateHeldWhy` are three new small functions in
`sendback.go` that **return the sentences `MoveCard` already builds inline** (the design-blocked
sentence in its unblock branch, `board.go:411`, and the gate-hold sentence at `board.go:392-393`);
`MoveCard` is changed to call them, so the sentence in the menu and the sentence in the 409 are
the same code. The gate-hold trim is new behaviour of the document and not of the table: without
it, **Move to Ready** would show enabled on every gate-held BLOCKED card and always be refused.

A helper `withoutMoveWhy(c *BoardCard, col, why string)` in `board.go` removes the move and records
the reason in one step, so a future trim cannot do one without the other. **It records
`Trimmed[col]` only when `col` was in `c.Moves` before the call**: `trimUnitCards` calls it for
`canceled` on every unit-defect card, including DONE, CANCELED, DISPATCHED, RUNNING and DEFERRED
ones where `legalMove` had already removed it, and for those the table's own sentence ("a done task
is finished", "a live turn cannot be stopped") must win, not the admin sentence. The five call sites
above use it instead of `withoutMove`.

What the document does **not** promise: an enabled item is allowed by the table and by the trims,
and can still be refused when the move is made, by checks that need live state: `canMoveTask`
(`board.go:416-418`), the egress pass (BR-32), the drift gate (BR-39) and a live turn elsewhere in
the product (BR-38). Those refusals appear on the refusal line (v0.98.3), as a drag's do today.

### 3.4 The key notices

All notices go through the existing `refuse()` (the refusal line, 8 s hold, v0.98.3), which has
`aria-live="polite"` (`dashboard/templates/backoffice.html:526`).

- Delete or Backspace: `<refusals.actions.delete>` followed, **only when `canceled` is in
  `card.moves`**, by ` Cancel card is in the card's ⋯ menu.` (a constant in `board.js`).
- Enter, F2 and a double-click on a non-control: `<refusals.actions.edit>`.
- Ctrl/Cmd + Z, Y: the constant `Undo is not available on this board: a move is recorded when you make it.` (a client constant, in `board.js`, like the Cancel hint).

### 3.5 Files changed

| File | Change |
|---|---|
| `dashboard/board.go` | `boardRefusals()`, its package variable, type `boardRefusalDoc`; `BoardCard.Trimmed`; `withoutMoveWhy`; `MoveCard` calls the three sentence functions |
| `dashboard/sendback.go` | the three sentence functions; `decorateCardsGate` uses `withoutMoveWhy` and gains the gate-hold trim |
| `dashboard/unitdefect.go` | `trimUnitCards` uses `withoutMoveWhy` |
| `dashboard/board_view.go` | `Refusals boardRefusalDoc \`json:"refusals"\`` on `pagedBoard` (`:300-309`), set in `handleBoardPaged` (`:311-332`) |
| `dashboard/handlers_board.go` | `handleCardRefused` reads the shared `cardActionRefusals` (`:206-210`) |
| `dashboard/static/board.js` | 3.1 interceptions, 3.2 menu, 3.4 notices, the `menu.edit` catalog override |
| `dashboard/static/app.css` | `.gm-menu` box-sizing; `.gm-menu-why` (reason line); `.sfb-menu-item[aria-disabled="true"]`; the (i) glyph; `[data-menu-trigger="column"]{display:none}` and `.sfb-toolbar .sfb-icon-button{display:none}` next to the lane rule at `:1477`; no transition or animation |
| `dashboard/board_refusals_test.go` | new, the Go tests of 3.6 |
| `pustaka/docs/product/qa-test-plan.html`, `pustaka/docs/assets/toc/product.js`, `deploy/check-workspace.sh`, `README.md`, `.claude/rules/qa-test-plan.md` | the register and the counts (3.6) |
| `pustaka/docs/changelog.html`, `pustaka/docs/assets/toc.js` | the release note and the version (3.7) |

No schema statement, no event type, no task status, no new route: the three closed vocabularies
(the event catalog BR-05, the task-status vocabulary, the docs component vocabulary) are not
touched.

### 3.6 Tests, in phases

**Phase 1, the server.** Run: `cd dashboard && go test ./... -run 'TestTheBoardRefusals|TestEveryColumnAMenuMayOffer|TestTheCardActionSentences|TestTheVendoredBoard'`.
Exit: all pass; `go vet ./...` clean. The four new Go tests, in `dashboard/board_refusals_test.go`:

1. `TestTheBoardRefusalsEqualTheMoveTable`: for each of the 11 statuses and each column other than
   the status's own: `byStatus[status][column]` is present exactly when it is a target and
   `legalMove(TaskRecord{Status: status}, column)` returns an empty action, and then equals the
   reason `legalMove` returns; `targets` equals `["ready","working","done","canceled"]` in that
   order; each of `backlog`, `needs-you`, `blocked`, `review`, `failed` is absent from `targets`.
2. `TestEveryColumnAMenuMayOfferHasAReasonForEveryCard`: on a board built with a held unit-defect
   card, a design-blocked review, a design in REVIEW and ordinary cards of every status, requested
   as an admin and as a non-admin, for every card and every column in `refusals.targets` other than
   the card's own: the column is in `card.moves`, or `card.trimmed[column]` is non-empty, or
   `byStatus[card.status][column]` is non-empty. Two further assertions: when `card.trimmed[column]`
   exists, `legalMove` allowed `column` for `card.status` (so a DONE, CANCELED, DISPATCHED, RUNNING
   or DEFERRED unit-defect card for a non-admin has **no** `trimmed.canceled`); and a gate-held
   BLOCKED card has `trimmed.ready` and no `ready` in `moves`. The fixture therefore also holds a
   gate-held BLOCKED card and a DONE unit-defect card. This is the test that fails when a new trim
   forgets its reason.
3. `TestTheCardActionSentencesHaveOneSource`: `refusals.actions.delete` and `.edit` equal the
   `reason` of the 409 that `DELETE` and `PUT` on a card answer; and the unblock refusal and the
   approve refusal of `MoveCard` and its gate-hold refusal equal `designBlockedUnblockWhy`,
   `gateOwnsDoneWhy` and `gateHeldWhy` for the same card.
4. `TestTheVendoredBoardHasNoEntryPointTheMenuDoesNotCover`: scans every file matching
   `dashboard/static/vendor/sisflow/board/**/*.js` with three regexes and fails if a set differs
   from the one pinned in the test, which is the set found in the tree at this design's commit
   (`9ebe079`):
   - `menuTrigger:\s*'(\w+)'` gives `{card, column}`;
   - `\.addEventListener\('(\w+)'` gives `{click, contextmenu, dblclick, keydown, pointercancel,
     pointerdown, pointermove, pointerup, visibilitychange}` (receivers `root` and `document` are
     both counted; the `document` ones cannot be reached by the capture rows and are pinned so a
     change is seen);
   - `\b(on[A-Z]\w*):` (the `h()` props that `dom.js:56` turns into listeners) gives `{onChange,
     onClick, onError, onInput, onScroll}`.

   It is the re-vendoring checkpoint: a new entry point fails a test instead of reaching an
   operator, and the person who re-vendors re-audits 3.1 and updates the three sets together.

Existing tests that must stay green: `TestABoardCardListsOnlyTheMovesTheTableAllowsAndTheRefusalSaysWhy`
(TC-1205), `TestAMoveOutsideTheTableAnswers409AndWritesNoEvent`,
`TestTheGatesVerdictIsNeverRerolled`, and the unit-defect tests that call `trimUnitCards`.

**Phase 2, the client.** No automated harness for JavaScript exists in the repository. Exit: the two
manual rows below pass in a browser, run by the product owner at release.

- **Positive** (manual row A): `⋯` on a Ready card opens the menu with focus on the menu itself;
  Move to Working and Cancel card enabled, Move to Done disabled with an (i) and its reason; on a
  Done card every item disabled with a reason; on a design task in Review, Move to Done disabled with
  the gate's sentence (not the unit sentence); a keyboard-only run (Tab to the `⋯`, Enter, ArrowDown,
  Escape returns focus to the card); right-click and the Menu key open the same menu; both themes
  show a coloured background; opening the menu during a refresh keeps it open and current; a refresh that moves the card while
  its menu is open does not move focus onto another action; a gate-held Blocked card shows Move to
  Ready disabled with the gate's sentence; the `⋯` button is announced as `Actions: <label>`.
- **Negative and worst case** (manual row B, `/break-ui`): the library's menu and editor cannot be
  reached by any of E1-E7 (right-click a card, a column header, a column body, the toolbar; click a
  column's `⋯`, which is hidden; Delete, Backspace, Enter, F2 on a card and on its `⋯`, where
  **Enter on the `⋯` opens the GAOS menu and no editor**; double-click a card and each of its chips;
  Ctrl+Z, Ctrl+Shift+Z, Ctrl+Y after a Cancel card; the toolbar's undo/redo, hidden): nothing is
  removed, no editor opens, a notice shows where one is defined;
  a label containing `<b>x</b>` is shown literally; a 200-character label is cut with an ellipsis, a long reason wraps,
  and both stay inside the viewport; the menu at the right and bottom edge stays inside it; non-Latin and emoji
  labels; one menu per right-click after a fallback reload.

**Phase 3, the register and the release.** Run, from the repository root:
`cd pustaka && go run . check ./docs`, `cd dashboard && go test ./...`, `cd pustaka && go test ./...`,
`./deploy/check-stacks.sh`, `./deploy/check-workspace.sh`. Exit: all pass; `check-workspace.sh` prints
`ok   QA register: <n> cases (<r> reserved), highest TC-1219` (the script's own form, `deploy/check-workspace.sh:112`; `<n>` is the old count plus 6) and `ok   Go test count: 1056, matching the register`. The two literals that carry the Go count move
from 1052 to 1056: the `go_tests` comparison in `deploy/check-workspace.sh` and the count spelled
in words in `pustaka/docs/assets/toc/product.js`.

Register deltas, relative to the values at the first commit of the implementation: **+6 rows**
(the four Go tests, then manual row A, then manual row B), IDs the next six free ones in that order
(the highest in use is named in `.claude/rules/qa-test-plan.md` and is `TC-1213` at the time of
writing); **+4 Go tests** in `dashboard/`. Every count that changes by +6 or +4 in the places
`.claude/rules/qa-test-plan.md` lists (register intro and lede, the ToC `desc` and `register`
text, `deploy/check-workspace.sh`, `README.md`) changes in the same commit.

### 3.7 Release

A minor release: a visible change of behaviour. The version is the next minor above
`product.semver` at the time of implementation (`0.99.0` at the time of writing, so `0.100.0`),
in `pustaka/docs/assets/toc.js` and in the changelog, which is one change. Changelog entry type
`Changed`: "The Board's card menu now lists only what a card can do. **Delete** is **Cancel card**;
a move that is not allowed for the card's status is shown disabled with the reason; the `⋯` button
on a column, Edit, Duplicate, Add and Delete column, and the toolbar's undo and redo, which could
never be performed or were refused by the server, are gone.
Nothing to do on upgrade."

## 4. Alternatives rejected

| Alternative | Why not |
|---|---|
| Patch `board/view/menu.js` to drop the items | The vendor notice says "vendored unmodified" at a pinned commit; a patch is lost or conflicts at the next vendoring |
| `readOnly: true` on the board | Disables drag (`board-view.js:107`), the board's main action |
| Wrap `board.exec` after `createBoard` | The view captured the original at mount (`board/index.js:131`); keyboard and double-click would bypass the wrapper |
| A new route `GET …/cards/{id}/moves` for the reasons when the menu opens | A round trip before the menu shows, and a new authenticated route, for a table of about 4 KB |
| Put every refusal reason on every card | 3 disabled items x 100 characters x up to 2,700 cards (300 per column x 9) is about 800 KB per reload, to carry a lookup that depends on status alone; the table plus `trimmed` (only on the few trimmed cards) is the same information |
| Client infers the reason from "not in `moves`" | Wrong whenever a trim, not the table, removed the move: a design task in Review would be told it is a unit defect |
| Hard delete for chosen statuses | Rejected by the operator, 2026-12-18: the history is the event log and a task is cancelled, not deleted (`handlers_board.go:209`) |
| Keep Move to top/bottom | Not requested; the server ranks over the whole column while the client sees a paged, filtered cell, so "bottom" would be wrong on a long column; dragging reorders |

## 5. Security

No new route, no new input. The document is served by `handleBoard` behind `requireBO`
(`handlers_board.go:36`; the session check is `signedIn`, `dashboard/auth.go:375-394`, and a
cross-site non-GET is refused, `auth.go:619`). Every sentence in `refusals` is a constant of the
server's source and is the same for every viewer. `trimmed` depends on the viewer only for the unit
trim, which the 409 already reveals (`unitdefect.go:555`). Authorisation is unchanged: the menu is a
convenience; `legalMove` and the `mv.Admin` check (`board.go:369-378`) decide every move.

Client rules, stated because the menu is new GAOS code and not the library's `h()` (which sets text
safely, `board/view/dom.js:30`): the card label, every reason and every notice are set with
`textContent` or as text nodes; there is no `innerHTML`, `insertAdjacentHTML` or HTML template
literal anywhere in the menu; element ids used by `aria-describedby` are generated (`gm-why-<n>`),
never built from a card id or label. The menu opens with focus on the container and no item
focused, so that two keystrokes (open, Enter) can never dispatch a card or cancel it; the first
action needs an ArrowDown.

## 6. Risks

- **The library gains an entry point at the next vendoring.** The trigger button (E2, E3) was
  missed by the first draft of this design for exactly that reason. Test 4 of 3.6 pins the set of
  triggers and of listened events, so a new one fails a test; re-audit `view/*.js` at each bump.
- **Client behaviour has no automated test.** Two manual rows are the only check of 3.1 and 3.2.
  Mitigation: the server half is tested, and the interception table of 3.1 is small and explicit.
- **Undo and redo.** The library records a reverse move; the design removes the buttons and the shortcuts (E7) instead of making a reverse move legal, because a cancelled card is finished.
- **A menu built from a stale card.** Covered by the rebuild on reload (3.2) and by the server,
  which re-checks every move.
- **`⋯` button on a column is hidden by CSS.** If a later library version renames its attribute, the
  capture `click` row of 3.1 still swallows it (both are in place on purpose).

## 7. Non-goals

- No hard delete of a card, for any status; no new decision-log entry beyond the changelog line.
- No change to `legalMove`, `taskTransitions` or any rule: this change only **reports** them. (The
  two inline sentences become functions; their text does not change.)
- No card detail or editor behind Enter: Enter becomes a notice.
- No confirmation on `Move to Working` (a dispatch), the same as dragging today.
- No reorder items in the menu; dragging reorders.
- The server-rendered board and table (`dashboard/templates/backoffice.html:622,688`) already render
  only legal moves and are unchanged.
- The library's collapse/expand of a column (the header chevron) is untouched; it is client-only and works.
- Dispatch preconditions and other live-state refusals (`canMoveTask`, BR-32, BR-38, BR-39) are checked only when the move is made, so an enabled **Move to Working** can still be refused.
- The raw store error echoed by `handleBoardPaged` and `handleBoard` on a failure
  (`board_view.go:319-321`, `handlers_board.go:50-51`) is pre-existing and **not** changed here; it
  is escalated as its own fix (review finding SEC-4).
