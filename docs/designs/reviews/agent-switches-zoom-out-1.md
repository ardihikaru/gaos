# Zoom-out review: `agent-switches.md` (rev 1)

The scope is proportionate and the root problem is right: there is a consent with no control, and a card type with no switch. Two parts would misbehave as written: the scheduler gate and the checkbox. The one-time reset leaves no audit trail.

### The scheduler gate strands pending cards, contradicting "a person may still start a waiting card" - Severity: Major
- Affected scope: §5 item 4, against §2 (second rule) and §8 test 4
- Simplicity rationale: The gate excludes more than it needs to.
  - Cards are planned `PENDING` (`dashboard/api_cards.go:63`), and only the scheduler makes them `READY`.
  - The board refuses backlog to ready (`dashboard/board.go:241-242`), and dispatch refuses a card that is not `READY` (`dashboard/board.go:586`).
  - So under `GAOS_RUNNER=on`, a pending unit-test card left out of the input can never be started by a person. It can only be canceled.
- Recommendation: Skip only `READY` cards under `on`, so a pending card is still readied but not dispatched. The repository-task rule already does this in the same loop (`dashboard/store_mem.go:2467`). Have test 4 cover a card that begins `PENDING`.

### A post-on-change checkbox needs a revert that nothing provides; an on/off button already exists - Severity: Major
- Affected scope: §6 ("its own form that posts on change", "the checkbox returns to the stored state") and §7
- Simplicity rationale: This is a new interaction where a working one exists.
  - `fail` answers a refusal with the `empty` template plus the toast (`dashboard/main.go:1039-1049`). It does not re-render the block, and I found no code in `static/app.js` that reverts a refused checkbox.
  - §7 lists no script change. A refused "on" would therefore leave the box checked while the agent is off.
  - Refusal will be common, because "on" fails until the preconditions are met and the page has no form for them.
  - The existing `kind-switch` rows do not post on change. They sit in forms with a Save button (`dashboard/templates/backoffice.html:1018-1029`, `1594-1600`).
- Recommendation: Reuse the AI manager switch pattern (`dashboard/templates/backoffice.html:1164-1168`): a hidden `on` value, a "Switch on/off" button, and a disabled button with a reason for non-admins. It has no client state to revert.

### The load-time reset changes a consent with no event, and the simpler option is not considered - Severity: Major
- Affected scope: §3 "The one-time reset", §9
- Simplicity rationale: The reset is a permanent three-state branch in the load path for a one-time action.
  - Any result that carries a `Master` writes the product (`dashboard/store_arcade.go:805`), including an ordinary pull-request event (`dashboard/prflow.go:423-433`). So the first unrelated save makes "off" permanent.
  - No `AutoFixConfigured` event is written. The last one in the stream can still say `enabled=true`, and the only trace is a process log line.
  - The rollback window in §3 closes at that same unrelated save, not when an admin acts. The document does not say so.
- Recommendation: Add the obvious alternative to §9: ship no reset, and have an admin switch off the few enabled products once, through the new control, which emits the event. If "off without anyone acting" is a firm requirement, keep the reset but record it as an event with a system actor. Also state when the branch can be deleted.

### "The rest of the merge runs as today" is not exact - Severity: Nit
- Affected scope: §5 item 1
- Simplicity rationale: `PullRequestMerged` is emitted only when a card was planned (`dashboard/prflow.go:405-412`). With the unit-test card off by default, most merges will stop writing that event. I found no code that depends on it, but the timeline changes on every product.
- Recommendation: State this as an accepted effect, or say that the event should be emitted regardless.

### The "marker" reason for writing an equal value does not hold - Severity: Nit
- Affected scope: §4, second bullet
- Simplicity rationale: Any product save already writes the property, and a toggle control never submits the value it already shows. The rule only adds no-change events to the stream.
- Recommendation: Drop the rule, or justify it for direct callers of the route.

### One string-keyed method covers two unrelated mutations - Severity: Nit
- Affected scope: §4 `SetAgentSwitch`
- Simplicity rationale: The two branches differ in validation, event type and stored field. `tokens` means nothing for `unit-test`, and the string key adds an "unknown agent" refusal to the store.
- Recommendation: Keep the single route, but use two typed store methods, for example `SetAutoFixEnabled` and `SetUnitTestAgent`.

### "On" can have no effect where unit checks are enabled - Severity: Nit
- Affected scope: §2 table, §6 row sentence
- Simplicity rationale: With `UnitChecks.Enabled`, a fix-target repository's merge never plans the card (`dashboard/prflow.go:268`, `276`). The switch would read "on" and do nothing there. Also, once auto-fix is off, saving unit checks as enabled is refused with "Turn auto-fix on first." (`dashboard/unitchecks.go:211`), so the kept setting cannot be edited while it stays on.
- Recommendation: Say both in the row text and in §2.

### The page's existing instructions go stale - Severity: Nit
- Affected scope: §6, §7
- Simplicity rationale: The Auto-fix page tells admins to turn it on with `POST /products/{id}/autofix` (`dashboard/templates/backoffice.html:1667`), and its header comment says "Read-only" (`1513`). The new block sits beside both.
- Recommendation: List both edits. Point the text at the switch, and keep the POST route for the preconditions.

### The change list is not complete enough to count - Severity: Nit
- Affected scope: §7
- Simplicity rationale: `docs/designs/README.md` rule 3 asks every change to name its file.
  - "Existing `*_test.go`" is open-ended. From code search, likely candidates are `prflow_test.go`, `unitchecks_test.go`, `monorepo_test.go`, `lightworkers_test.go`, `api_tasks_test.go` and `assign_test.go`. The last expects `unassigned:unit-test` (line 156), which the earlier drop would replace.
  - `store_conformance_test.go` lists the read-only refusals (lines 1065-1070) and needs the new method.
  - `brd.html` is missing, although BR-74 and BR-77 state the neighbouring rules for these cards.
- Recommendation: Name the test files. Add a BRD rule for the default-off switches, or say why none is needed.

**Checked and sound**
- Reusing `AutoFix.Enabled` instead of adding a second boolean is right. The gates I opened (dispatch loop, claim and unit defect) read it, and search shows the same check at the other cited lines.
- The assignment alternative is fairly stated. `SetAssigned` does turn on gating for every role (`dashboard/assign.go:62-100`).
- The API gate sits correctly after the lookup, so repeated requests still get their existing card.
- D-150 and TC-1319 to TC-1326 do not appear in the decision log or the QA test plan.

Counts: B=0 M=3 N=6
