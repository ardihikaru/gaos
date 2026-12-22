I checked the design against the code and the business rules. The central choice, one consent field plus one new boolean, is sound. Two things do not hold up: how the reset is recorded, and what happens to cards that already exist when the switch goes off.

### The one-time reset changes a standing consent with no event - Severity: 🔴 Blocker
- Affected scope: §3 "The one-time reset", §4, §10
- Finding and rationale:
  - BR-02 says "Every change emits an event. An event that was never written is a state change that never happened" (`pustaka/docs/product/brd.html:1230`).
  - The load flips `AutoFix.Enabled` from true to false and only writes a log line.
  - The next save of the product makes the flip permanent, still with no event. That save is often a machine one: `PlanPullRequestCards` returns `Result.Master` for an ordinary pull request (`dashboard/prflow.go:423-434`).
  - From then on the log line never repeats. The graph shows auto-fix off, and the last `AutoFixConfigured` event says `enabled=true`.
  - The rollback promise ("before a save brings the old value back") therefore lasts only until the next pull request, and no person controls when it ends. §10 does not say so.
- Recommendation:
  - Make the reset an explicit boot mutation after the load. For each product with a nil marker, write the marker once.
  - Where the value was true, emit `AutoFixConfigured` with a system actor and a reason naming v0.110.0. This needs no new event type, so BR-05 holds.
  - Say what happens if that write fails, and correct the rollback text. Test the event and that a second boot does nothing.

### Under `GAOS_RUNNER=on` a person cannot start a waiting unit-test card - Severity: 🟡 Major
- Affected scope: §2 "A person may still start a waiting card", §5 item 4, §8 test 4
- Finding and rationale:
  - Flow cards are born `PENDING` (`dashboard/api_cards.go:63`).
  - Only the scheduler moves backlog to ready. `legalMove` refuses a person that move (`dashboard/board.go:241-242`), and dispatch requires `READY` (`dashboard/board.go:586`).
  - §5 item 4 removes pending cards from the scheduler's input under `on`. Such a card stays in backlog and can only be canceled.
  - Test 4 cannot pass for a pending card, which is the normal case.
- Recommendation: Under `on`, let the scheduler ready a switched-off unit-test card without dispatching it, as `RunOnce` does for repository tasks (`dashboard/runner.go:548-550`). Leave out only `READY` ones. Otherwise, limit the rule in §2 to `manual`.

### Parked unit-test cards take the review capacity this release is meant to protect - Severity: 🟡 Major
- Affected scope: §2, §5, §10
- Finding and rationale:
  - `openPRCardsLocked` counts every unfinished merge-planned unit-test card against `GAOS_PR_MAX_OPEN`, default 5 (`dashboard/prflow.go:196-216`, BR-74). At the cap, new pull requests wait for review.
  - D-121 records this failure: 13 of 18 used slots were idle unit-test cards, and the operator canceled them by hand (`pustaka/docs/product/decision-log.html:2261`).
  - API cards have the same problem per client. `PlanAPICard` counts unfinished cards against `GAOS_API_MAX_OPEN` (`dashboard/api_cards.go:345-362`), and a client can cancel only automation runs (`:446-448`). Five parked cards would refuse that client's `pr-review` requests.
- Recommendation: Decide what happens to existing cards. Either cancel pending and ready ones when the switch goes off, reset included, or exclude them from both caps while it is off. Add a test that a review is still planned.

### The API tells clients that a held card will start - Severity: 🟡 Major
- Affected scope: §5 items 2 and 3, §7
- Finding and rationale:
  - A repeated request still returns the existing card.
  - `apiDispatchAnswer` then reports `dispatch: "scheduler"` under `on`, or `"auto"` for an unattended card (`dashboard/api_tasks.go:99-111`). Both are false while the switch is off, so the client polls a card that will not start.
  - `api_tasks.go` is not in §7.
- Recommendation: Pass the switch state to `apiDispatchAnswer` and return `operator`, or a documented new value. Add the file to §7 and the case to test 3.

### A refused toggle has no way to return the checkbox to its stored state - Severity: 🟡 Major
- Affected scope: §6, last paragraph; §7
- Finding and rationale:
  - A refusal through `s.fail` renders the `empty` template and the page chrome (`dashboard/main.go:1039-1049`). It does not redraw the switch block, and the block is outside `#afLive`, so the poll never corrects it either.
  - The checkbox keeps showing "on" for an agent that is off. This is the common path, because turning auto-fix on without its preconditions is refused.
  - `static/app.js` has no revert for this and is not in §7.
  - The 401 and 403 answers copied from `handleSaveAutoFix` are JSON bodies (`dashboard/handlers_autofix.go:139,143`), not toasts.
- Recommendation: Name the mechanism. Either the 422 answer re-renders the block out of band from stored state along with the toast, or a small `app.js` handler restores `defaultChecked`. List the file and test the refused case.

### The response to a successful toggle is not decided - Severity: 🟡 Major
- Affected scope: §6
- Finding and rationale:
  - The design specifies the refusals but not what a success returns. The two existing patterns give different results.
  - `handleSaveAutoFix` leaves the page for the product's board (`dashboard/handlers_autofix.go:165-168`).
  - `handleSaveUnitChecks` re-renders the Auto-fix page filtered to that one product (`:244-257`), which hides the other products' switches.
  - The design contract says two engineers must not be able to build different results (`docs/designs/README.md`, rule 6).
- Recommendation: State the fragment returned, that the current filter and section are kept, that the "Auto-fix by product" list refreshes, the toast text, and the JSON answer for a non-htmx caller.

### The business rules this change amends are not in the change list - Severity: 🟡 Major
- Affected scope: §7
- Finding and rationale: `product/brd.html` is missing from §7, but these rules become incomplete or false:
  - BR-61: a product that never saved its assignments "runs every flow as before" (`brd.html:1311`).
  - BR-74: it lists when a merge plans no unit-test card (`:1322`). D-121 amended it for the same kind of change.
  - BR-56: `on` dispatches "whatever it judges ready", and the unattended exception has no per-product agent switch (`:1310`).
- Recommendation: Add `product/brd.html` to §7. Name the amended rules, or add one new rule for the switches, and have D-150 list what it amends.

### Switching auto-fix off during a revision blocks later revisions of that pull request - Severity: 🟡 Major
- Affected scope: §2 "A running turn is not stopped"
- Finding and rationale:
  - When `fixEligible` refuses, `afterRun` logs and returns without closing the defect (`dashboard/autofixpr.go:204-207`).
  - For a revision, the defect stays `triaged` with no `FixPR`. `revisionRefusalLocked` then answers `round-open` for that pull request (`dashboard/prrevision.go:245-249`), even after the switch is on again.
  - The gap exists today. A one-click switch makes it easy to reach, and the design presents the case as harmless.
- Recommendation: Close the revision round when the reply is refused because auto-fix is off, as the unreadable-reply path does (`autofixpr.go:216-218`). Otherwise, record it as an accepted limit with the operator's recovery step.

### `409 agent-off` is checked only after the forge call - Severity: 🟢 Nit
- Affected scope: §5 item 2
- Finding and rationale: `apiTaskCreate` calls `s.flow.prepare` before `PlanAPICard` (`dashboard/api_tasks.go:211-238`). A switched-off product still costs a forge read, and may answer `skipped` or `github-off` instead of `agent-off`.
- Recommendation: Also check after `APICardLookup` misses, and keep the check under the lock.

### "Leaves every other setting unchanged" is not true of the shared body - Severity: 🟢 Nit
- Affected scope: §4, §8 test 5
- Finding and rationale: `SetAutoFix` stores `a.Caps()`, so a cap of 0 ("use the default") becomes a fixed 3 or 10 (`dashboard/defects.go:741`).
- Recommendation: Keep that normalisation in `SetAutoFix`, outside `setAutoFixLocked`, or state the exception.

### Existing page text will contradict the new switch - Severity: 🟢 Nit
- Affected scope: §6
- Finding and rationale: The page tells admins to turn auto-fix on with `POST /products/{id}/autofix` (`dashboard/templates/backoffice.html:1667`), and its comment calls the page read-only (`:1512-1513`). The design mentions neither.
- Recommendation: List both edits. Keep the POST route in the text for the preconditions, which still have no form.

### The skip word's precedence over `unassigned` is not stated - Severity: 🟢 Nit
- Affected scope: §5 item 1
- Finding and rationale: Dropping the spec at `prflow.go:276` happens before `gateUnassigned` (`:350`), so `unassigned:unit-test` is no longer reported while the switch is off. `assign_test.go:156` expects that word, but §7 only mentions tests that expect a card.
- Recommendation: State the order and widen the §7 row to tests that assert skip words.

### Retarget is missing from what auto-fix off refuses - Severity: 🟢 Nit
- Affected scope: §1 item 1, §2 table
- Finding and rationale: A person's retarget of a fix pull request is also refused while auto-fix is off (`dashboard/retarget.go:180`). §2 says the switch governs automatic work.
- Recommendation: Add it to the "Off" cell.

**Solid:** D-150 is free in the decision log, TC-1319 to TC-1326 follow the last used case and match the eight tests, and the `SetUnitChecks` pattern supports using `RecordUpdated`. The alternatives are real.

Counts: B=1 M=7 N=5
