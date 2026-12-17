# Critic review 2: `docs/designs/board-card-menu.md` (revision 2)

Reviewer: `gaos-goldfish-critic`. Round 2. Counts: B=1 M=6 N=8.

| Finding | Severity | Summary |
|---|---|---|
| Enter or F2 on the `⋯` still opens the library editor | Blocker | same finding as readiness 2: the revision-2 trigger row said "nothing" |
| Undo and redo are entry points the inventory leaves out | Major | toolbar buttons and Ctrl+Z/Y (`board-view.js:23-24,96-97`); `board/index.js:158-161` sends the reverse move; after Cancel card, Ctrl+Z is refused by `board.go:232-233`, the same symptom as Delete. Section 7 contradicted section 1 |
| Test 4 cannot see the entry points it claims to pin | Major | `pointerdown` outside `view/`; `onX` props invisible to a grep; trigger values are `menuTrigger:` |
| An enabled item can still be refused by a read-time rule that is not a trim | Major | gate hold at `board.go:389-394`; `canMoveTask`; BR-32, BR-38, BR-39 |
| The unit-defect trim would replace the true reason with the wrong one | Major | unconditional recording gives a DONE card the admin sentence |
| Rebuilding on reload keeps focus by index and can land on a destructive action | Major | the list changes length when a refresh moves the card; Move to Working can become Cancel card |
| Closing and focus return defined only for the reload path | Major | Escape, Tab, outside click cause no reload |
| The 30-second tick does not reload the board | Nit | `live.js:392-411` updates `<time>` |
| NOTICE line reference off by one | Nit | `:9-13`, not `:8-9` |
| The `⋯` button announces itself as "Edit" | Nit | `card-view.js:85,105-107`, key `menu.edit` |
| Row B expects a long label to wrap, the library truncates | Nit | `sisflow-board.css:418-424,474-479` |
| "Closed by any click outside" misses clicks a chip stops | Nit | repo chip stops its `click`, `board.js:226-227`; use capture `pointerdown` |
| The menu does not survive the `create()` fallback | Nit | `board-view.js:123` |
| Item roles and the double-read reason | Nit | state `role="menuitem"`; reason outside the name |
| Decision 2 is hard to parse | Nit | reword |

## Triage of round 2 (author)

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| Enter/F2 on the `⋯` | Blocker | PROPOSE FIX | see readiness 2 |
| Undo and redo | Major | PROPOSE FIX | verified in the vendored tree. New entry E7; 3.1 rows swallow Ctrl/Cmd+Z/Y and the toolbar icon buttons, which app.css hides; the undo notice in 3.4; the section 7 contradiction removed |
| Test 4 | Major | PROPOSE FIX | see readiness 2 |
| Enabled but refused by live state | Major | PROPOSE FIX | gate-hold trim added (3.3); `canMoveTask`, BR-32, BR-38, BR-39 recorded as a non-goal and in 3.3 ("what the document does not promise") |
| Unit trim wrong reason | Major | PROPOSE FIX | `withoutMoveWhy` records only on removal; test 2 asserts it |
| Focus by index | Major | PROPOSE FIX | 3.2: kept by column id, otherwise the container |
| Close and focus return | Major | PROPOSE FIX | 3.2 table |
| 30-second tick | Nit | PROPOSE FIX | corrected |
| NOTICE reference | Nit | PROPOSE FIX | `:9-13` |
| `⋯` announced as "Edit" | Nit | PROPOSE FIX | `menu.edit` catalog override, like `lane.none` at `board.js:573` |
| Long label wraps | Nit | PROPOSE FIX | the menu truncates with an ellipsis like the library; reasons wrap; row B reworded |
| Outside click | Nit | PROPOSE FIX | capture `pointerdown`, repo popover closed on open |
| `create()` fallback | Nit | PROPOSE FIX | 3.2 table |
| Roles and double-read | Nit | PROPOSE FIX | `role="menuitem"`, reason as a sibling, one `aria-describedby` |
| Decision 2 wording | Nit | PROPOSE FIX | reworded |
