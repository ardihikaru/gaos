# Security review 1: `docs/designs/board-card-menu.md` (draft 1)

Reviewer: `gaos-goldfish-security`. Round 1. Counts: Critical=0 High=0 Medium=1 Low=3.

## What this proposes

The client Board tab uses the vendored sisflow library, which offers card, column, lane and background menu items GAOS will never perform. The design (1) catches `contextmenu`, `keydown` and `dblclick` in the capture phase on the host element in `dashboard/static/board.js` and opens a new GAOS card menu (Move to top/bottom, one "Move to <column>" per reachable column, "Cancel card", disabled items with a reason), (2) adds a `refusals` object (`byStatus`, `unit`, `actions`) to the paged board document computed once at package init, and (3) makes `handleCardRefused`'s map literal a shared package variable. No new route, no schema change, no new event type or status. Enabled items call `board.exec("moveCard", ...)`, the same PUT a drag sends.

## Trust boundaries touched

- **Operator browser to back-office dashboard.** Authentication is `requireBO` (`dashboard/handlers_board.go:36`, `handlers_bo.go:128-136`) calling `signedIn`, which verifies a signed cookie (`auth.go:375-394`); the cookie is SameSite=Lax (`auth.go:507`) and a cross-site non-GET is refused (`auth.go:619`, `:650-660`). Authorisation is unchanged: server-side `legalMove` and the `mv.Admin` check (`board.go:369-378`) stay the authority; the client blocking is not a security control. Validation is unchanged on the PUT (`handlers_board.go:65`, 4 KB cap); the new field is server-constant output. (Note for the rubric owner: the rubric's statement that `signedIn()` accepts a cookie from any request is out of date against this checkout; auto-fix admin identity exists, `board_view.go:364-367`.)
- **Dashboard to gateway (indirect).** "Move to Working" is a new way to dispatch, on the same path as a drag (`moveIsDispatch` then `dispatchPersisted`, `store_arcade_blueprint.go:177-178`), egress pass included. No new outbound call.
- ArcadeDB, the public edge and the repository and host are not touched.

Abuse cases checked: `refusals` is the same for every viewer and built from constants (`board.go:223-251`, `unitdefect.go:555`), the unit sentence is already in the 409, nothing new is exposed; no new free-text field, card labels are text nodes in the library (`board/view/dom.js:30`), no `innerHTML` in `board.js` or the vendored board; a menu PUT is the same request as a drag under the same cross-origin check; oversized payload, path traversal, IDOR and committed credential: nothing new (about 9 KB of extra document, a fixed constant).

Design artefacts: the changelog note adds no host or topology. The reviewer could not verify the change to `.claude/rules/qa-test-plan.md` (off limits). The vendored library is at `dashboard/static/vendor/sisflow/...`, not `vendor/sisflow/...` as the design wrote (wording issue).

## Findings

### SEC-1 Keyboard menu puts the focus on a dispatch or an irreversible cancel - Severity: Medium
- Component: client card menu, keyboard focus (design 3.2).
- Evidence: the menu "opens focused on the first **enabled** item" (design line 116); "Move to Working" is a dispatch with no confirmation (lines 113-114); Ready to Working dispatches (`board.go:236-237`) through the egress or dispatch path (`store_arcade_blueprint.go:177-178`); Cancel is terminal (`board.go:232-233`); for a PENDING (Backlog) card Cancel is the only allowed move (`board.go:234-235`, `:248-249`).
- Attack path: no outside attacker; a signed-in operator can cause it by accident. For a Ready card alone in its cell, Move to top/bottom are hidden and the first enabled item is "Move to Working": the Menu key followed by Enter starts a model turn, crossing the gateway and provider boundary and spending budget. For a Backlog card the first enabled item is "Cancel card": the same two keys finish the task for good. Today both need a deliberate drag. Medium, not High: the server still runs the egress pass and BR-38 still applies, so it is a weaker safeguard on a privileged action, not a bypass.
- Remediation: never open the menu with focus on a dispatching or terminal item; put focus on the menu container or a non-mutating item, so the user must press ArrowDown before Enter can act; add it to the manual test list.
- Effort: quick-win.

### SEC-2 Where the capture-phase listeners are installed is ambiguous - Severity: Low
- Component: `dashboard/static/board.js` lifecycle (design 3.1).
- Evidence: the design says "once per mount in `mount()` next to `createBoard` (`board.js:569`)", but `createBoard` is inside `create()` (`board.js:534-590`), which runs again on the fallback reload (`board.js:622`); `mount()` itself is guarded once per host (`board.js:493`).
- Attack path: listeners placed "next to `createBoard`" pile up on every fallback reload: several menus, and one activation can send several identical PUTs; a repeated dispatch should be refused by the state machine and BR-38, but each extra request still goes down a privileged path.
- Remediation: say explicitly the listeners go in `mount()`, after the `mounted.has(host)` guard and outside `create()`, or are removed in `board.destroy()`; add "one menu per right-click after a reload" to the manual negative tests.
- Effort: quick-win.

### SEC-3 Section 6 limits the text-only rendering rule to "sentences" and leaves out the card label - Severity: Low
- Component: client card menu header (design 3.2 and 6).
- Evidence: the header title is the card's label (design line 80); section 6 promises `textContent` only for "every sentence" in `refusals`; the label is free text an operator can set through the label route (`handlers_board.go:218-230`, D-088) and comes from task titles (`board.go:308`); the new menu is GAOS code, not the library's `h()` (`board/view/dom.js:30`), so the library's safe text handling does not carry over.
- Attack path: an implementer builds the header, `aria-describedby` targets or the reason line from strings joined into HTML; a crafted label then runs script in the back-office origin under the operator's session.
- Remediation: extend section 6 to "the label, every reason and every notice are set with `textContent` or as text nodes; no `innerHTML`, `insertAdjacentHTML` or HTML template literal in the menu; element ids for `aria-describedby` are generated, never built from a card id or label"; add a manual case: a label containing markup is shown literally.
- Effort: quick-win.

### SEC-4 The modified handler still sends raw store errors to the browser - Severity: Low
- Component: `handleBoardPaged` (design 3.3 and 3.5).
- Evidence: the design changes `handleBoardPaged`; on a store failure it writes `err.Error()` into the response body (`board_view.go:319-321`; also `handlers_board.go:50-51` for the non-paged document); the sibling handler deliberately logs and returns a fixed body ("it never echoes the error to the browser", `handlers_board.go:180-196`).
- Attack path: any signed-in viewer who triggers a store failure gets the database driver's error text (database host, query fragments, internal identifiers), adding to topology already exposed elsewhere. Pre-existing, but the design edits this function.
- Remediation: while editing `handleBoardPaged`, log the error and return a fixed `{"error":"board unavailable"}` as `handleCardTiming` does; otherwise record it as ESCALATE.
- Effort: quick-win.

---

# Triage of round 1 (author), all five lenses

Dispositions: `CONTEST` (wrong, with a checkable reason), `ESCALATE` (right, out of scope), `PROPOSE FIX` (right, fixed in the design), `DECLINE` (right, the fix costs more than the defect). Severities are the reviewers'; none was changed. The design is now revision 2.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| Library `⋯` trigger buttons not intercepted (comprehension, zoom-out, critic, readiness) | Blocker | PROPOSE FIX | Verified: `card-view.js:103-109`, `column-view.js:25-31`, `menu.js:118-134`. New entries E2, E3 in 1; `click` rows in 3.1; the card trigger is the primary keyboard/touch path; the column trigger is swallowed and hidden by CSS |
| `unit` fallback reason false for gate trims (comprehension, critic, readiness) | Blocker | PROPOSE FIX | Verified: `sendback.go:398,401`. `refusals.unit` removed; per-card `Trimmed` set by `withoutMoveWhy` at all four call sites; the two gate sentences become shared functions; Go test 2 pins every card/column to a reason |
| `TARGETS` rule yields nine columns (critic, readiness) | Blocker / Major | PROPOSE FIX | The server computes `targets` (3.3); the client derives nothing; Go test 1 pins it |
| Menu outside the root has no theme variables (comprehension, critic, readiness) | Major | PROPOSE FIX | Verified: variables are inline on the root, `.sfb-menu` rules are unscoped. 3.2 copies the `--sfb-*` properties at open and sets box-sizing in `app.css` |
| dblclick on a chip / keydown on the trigger reach the library (comprehension, critic, readiness) | Major | PROPOSE FIX | 3.1: every `dblclick` inside a card is swallowed, the notice only for non-controls; Delete/Backspace/Enter/F2 on the trigger handled |
| Open menu and focus after a live redraw (comprehension, readiness) | Major | PROPOSE FIX | 3.2: the menu is rebuilt from the new document on `reload()`, focus is looked up again by `data-card-id` with a fallback |
| "Move to top/bottom" wrong index on a paged/filtered column; order group unrequested (zoom-out, critic, readiness) | Major | PROPOSE FIX | The order group is removed (decision 2 reworded); dragging still reorders; no index question remains |
| No phases, exit conditions, verification commands (readiness) | Major | PROPOSE FIX | 3.6 has three phases with commands and expected output |
| QA IDs and count deltas not allocated (readiness) | Major | PROPOSE FIX | 3.6: four named Go tests, two manual rows, +6 rows, +4 Go tests, IDs the next six free |
| Focus after a move undecided (readiness) | Major | PROPOSE FIX | Same change as the redraw row |
| No dependable keyboard path on macOS / no Menu key (critic) | Major | PROPOSE FIX | The `⋯` button (focusable, Enter/Space) is the primary entry; `contextmenu` secondary; hint worded as "the card's ⋯ menu" |
| SEC-1 focus lands on a dispatch or a cancel | Medium | PROPOSE FIX | 3.2 and 5: opens with focus on the container, the first action needs ArrowDown |
| SEC-2 listener install location | Low | PROPOSE FIX | 3.1: in `mount()` once, outside `create()` |
| SEC-3 label rendering rule | Low | PROPOSE FIX | 5 extended to label, reasons and notices; generated ids; manual negative case |
| SEC-4 raw store error echoed by `handleBoardPaged` | Low | ESCALATE | Pre-existing, same in `handleBoard`; changing the error body of a handler this design only extends is a separate fix. Recorded in the non-goals |
| Lane-header row has nothing to act on (zoom-out, critic, comprehension) | Nit | PROPOSE FIX | Lane rows removed; the rule is "any contextmenu not inside a card" |
| `refusals.actions.add` has no reader (zoom-out, readiness) | Nit | PROPOSE FIX | Not sent; the `POST` sentence stays in the shared variable |
| `byStatus` ships ~55 never-shown sentences (zoom-out) | Nit | PROPOSE FIX | `byStatus` holds only target columns |
| Inflated cost of "reasons on every card" (zoom-out) | Nit | PROPOSE FIX | 4 restates it, about 800 KB |
| Premise: Cancel allowed from every status except Working, Done, Canceled (comprehension, zoom-out) | Nit | PROPOSE FIX | 1 now lists DISPATCHED, RUNNING, DEFERRED, DONE, CANCELED |
| Stale line anchors and vendor path prefix (all) | Nit | PROPOSE FIX | Corrected throughout |
| `refusals` JSON example contradicts the table (comprehension) | Nit | PROPOSE FIX | Example corrected |
| Closed vocabularies cited but not defined (comprehension) | Nit | PROPOSE FIX | Named inline in 3.5 |
| Keyboard `contextmenu` coordinates unanchored (comprehension, critic) | Nit | PROPOSE FIX | 3.2 anchors by comparison with the card's bounding box |
| Delete notice hints at a disabled Cancel; repeats itself (comprehension, critic) | Nit | PROPOSE FIX | 3.4: the hint is added only when `canceled` is in `card.moves` |
| "Which never worked" false for Collapse (critic) | Nit | PROPOSE FIX | Changelog wording corrected; collapse is untouched (7) |
| Menu lifecycle across reloads/remounts; no risks section (critic) | Nit | PROPOSE FIX | 3.2, a new section 6 and Go test 4 (the re-vendoring guard) |
| Operator's quote unexplained (comprehension) | Nit | PROPOSE FIX | 1 states what was observed |
