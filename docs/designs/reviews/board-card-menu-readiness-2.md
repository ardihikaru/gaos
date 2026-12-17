# Readiness review 2: `docs/designs/board-card-menu.md` (revision 2)

Reviewer: `gaos-goldfish-readiness`. Round 2. Counts: B=1 M=4 N=5. Verdict: not ready.

Held up: the problem inventory, the target and status derivations (`board.go:223-252`, `taskstate.go:86-102`), the release identifiers (TC-1213 highest, version 0.99.0, D-140), alternatives and security.

| Finding | Severity | Summary |
|---|---|---|
| Enter or F2 on the card's `⋯` button still opens the library editor | Blocker | `onKey` (`board-view.js:95,98`) matches any target inside the card; the revision-2 table said "nothing" for the trigger. Fix: `stopPropagation()` without `preventDefault()` on Enter, Space, F2 on the trigger |
| Test 4 cannot pass as written, its expected set is open | Major | `pointerdown` is in `dnd/pointer.js:135`, outside `view/`; trigger values are `dataset: { menuTrigger }`; `h()` `onX` props are invisible to an `addEventListener` grep; `document` listeners unmentioned |
| A gate-held card shows "Move to Ready" enabled and always refused | Major | `MoveCard` refuses at `board.go:389-394`; `decorateCardsGate` does not trim it |
| `withoutMoveWhy` behaviour when `col` is not in `Moves` undecided | Major | `trimUnitCards` removes `canceled` from every unit card, so an unconditional record would give a DONE card the admin sentence |
| When focus returns on close is ambiguous | Major | Escape, Tab and outside click cause no reload |
| The menu does not survive the `create()` fallback | Nit | `board.destroy()` empties the host |
| `live.js:411` is not a board reload | Nit | it updates `<time>` text only |
| JSON example contradicts the own-column rule | Nit | `byStatus.DONE` cannot have `done` |
| Expected check-workspace output does not match the script | Nit | quote the real lines; name the two Go-count literals (1052 to 1056) |
| The operator decisions in section 2 have no anchor | Nit | label them as operator statements |

## Triage of round 2 (author)

All items are right and checkable (the readiness lens checked `check-workspace.sh:112,120` and the 1052 literal, confirmed in this tree). None contested.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| Enter/F2 on the `⋯` opens the editor | Blocker | PROPOSE FIX | 3.1: Enter, Space, F2 on the trigger `stopPropagation()` only; F2 shows the edit notice; manual row B names it |
| Test 4 unspecified | Major | PROPOSE FIX | 3.6 test 4: glob `board/**/*.js`, three regexes, the three expected sets derived from the vendored tree and written in the document |
| Gate-held Ready enabled | Major | PROPOSE FIX | 3.3: new trim in `decorateCardsGate` with `gateHeldWhy`; test 2 and 3 extended; live-state refusals recorded as a non-goal |
| `withoutMoveWhy` records only on removal | Major | PROPOSE FIX | 3.3 states it; test 2 asserts it |
| Focus on close | Major | PROPOSE FIX | 3.2 table, one rule per way of closing |
| `create()` fallback | Nit | PROPOSE FIX | 3.2 table: menu closed before `create()` |
| `live.js:411` | Nit | PROPOSE FIX | corrected; the sources are the move and the form refresh |
| JSON example | Nit | PROPOSE FIX | corrected |
| check-workspace output | Nit | PROPOSE FIX | 3.6 phase 3 quotes the script's form and names the two literals |
| Decisions unanchored | Nit | PROPOSE FIX | section 2 says they are operator statements recorded only here |
