# Readiness review: agent-switches (rev 1)

Reviewed: `docs/designs/agent-switches.md`

The core gates are well specified, and the line anchors I checked in `prflow.go`, `api_cards.go`, `apidispatch.go`, `store_mem.go`, `autofixpr.go` and `defects.go` hold. The gaps are in the page's response behaviour, one runner mode, phasing, and the file list.

### Under `GAOS_RUNNER=on`, a pending unit-test card cannot be started by a person - Severity: Major
- Affected scope: §2 "A person may still start a waiting card from the board"; §5 item 4; §8 test 4
- Finding:
  - §5.4 leaves both PENDING and READY unit-test cards out of the scheduler input under `on`.
  - Only the scheduler moves this kind of card from PENDING to READY. `legalMove` (`dashboard/board.go:241-244`) refuses backlog to ready, and allows a dispatch only from ready.
  - A card that is PENDING when the switch goes off therefore stays in backlog. The only move left to a person is cancel, which contradicts §2.
  - Test 4 does not say which status it starts from, so it can pass on a READY card and miss this.
- Recommendation:
  - Decide the PENDING case. One option is to let the `on` loop move a switched-off unit-test card to READY only, as `RunOnce` does for repository tasks (`runner.go:548-551`), and leave only READY ones out of the input.
  - Otherwise, state that a pending card is stranded until the switch is on.
  - Make test 4 cover PENDING and READY separately.

### The success response of the new route is not defined - Severity: Major
- Affected scope: §6, first paragraph
- Finding:
  - §6 gives the check order "of `handleSaveAutoFix`" and the refusal codes, but not what a successful post returns.
  - `handleSaveAutoFix` answers an htmx request with `renderBOAfter(..., id, "board")` (`handlers_autofix.go:165-168`). Copying it would move the admin from the Auto-fix page to the product's board.
  - `handleSaveUnitChecks` re-renders the Auto-fix page, but narrows it to `?product=<id>`.
  - Two engineers could pick different ones. The toast text is also open: the shared `setAutoFixLocked` body returns "Auto-fix settings saved.", and nothing is given for the unit-test switch.
- Recommendation: State the htmx response (view `autofix`, fragment `bo-main-oob`), whether the current filters are kept and how they are posted, the non-htmx JSON body, and both toast texts. Add the success fragment to test 6.

### "The checkbox returns to the stored state" has no mechanism - Severity: Major
- Affected scope: §6, last paragraph; §7
- Finding:
  - A refusal goes through `s.fail`, which renders only the `empty` template plus the chrome (`main.go:1039-1049`). The form is not re-rendered, so the browser keeps the box as the user left it.
  - A refused "on" would then show auto-fix as on while it is off.
  - `static/app.js` has no revert for this, and it is not in the change list.
  - The 401 and 403 branches being copied write JSON even to htmx, so "the page's usual error toast" does not appear for them either.
- Recommendation: Choose the mechanism. Either re-render the Auto-fix page with the refusal toast and the 422 status, or add a named handler and list `dashboard/static/app.js`. Say how 401 and 403 look to an htmx caller. Add an assertion for the refused state.

### No phases, exit conditions or verification commands - Severity: Major
- Affected scope: whole document; §7, §8
- Finding:
  - The work is one flat file table with no order, no dependencies and no exit condition.
  - The gates turn existing tests red until their setup changes. The registers and `deploy/check-workspace.sh` must also change together.
  - No command or expected result is given for the tests, the workspace check or the documentation changes.
- Recommendation: Split the work into phases, for example:
  1. Field, load and reset, and store method.
  2. Gates plus the existing-test setup.
  3. Route and page.
  4. Docs, registers and version.

  Give each phase its command and expected result (the Go tests for the code phases, `deploy/check-workspace.sh` for the last).

### Existing tests to modify are described, not listed - Severity: Major
- Affected scope: §7, row "existing `*_test.go` that expect a unit-test card"
- Finding:
  - This is a description, so it cannot serve as a write allowlist.
  - "Turn the switch on in their setup" is a judgement per test. `assign_test.go:156` expects `Skipped == "unassigned:unit-test"`; with the switch off, the spec is dropped before the assignment gate and the word becomes `unit-test-off`.
  - Other files that assert or request the unit-test card include `prflow_test.go`, `api_tasks_test.go`, `lightworkers_test.go`, `monorepo_test.go`, `unitchecks_test.go` and `reviewdefect_test.go`. My search was by pattern, so this list may be incomplete.
- Recommendation: Run the suite against the gate and list the exact files. Name the shared helper that turns the switch on. State the expected word when a role is both switched off and unassigned.

### The BRD is not in the change list, though its rules change - Severity: Major
- Affected scope: §7, documentation rows; the D-150 entry
- Finding: `pustaka/docs/product/brd.html` is absent, and the design does not say which rules or decisions D-150 amends. After this release these rules are no longer accurate:
  - **BR-56:** `on` "lets the scheduler dispatch whatever it judges ready".
  - **BR-61:** a product that never saved its assignments "runs every flow as before".
  - **BR-74:** it names the automation repository as a case where a merge plans no unit-test card, and would omit the new default.
- Recommendation: Add `brd.html` with the amended wording for BR-56, BR-61 and BR-74. State the amended decisions (D-091, D-102 and D-121 are candidates). If no rule is added, say that the "Seventy-nine rules" count stays.

### The page would still tell admins to use the raw route - Severity: Nit
- Affected scope: §6; §7, `templates/backoffice.html`
- Finding: `backoffice.html:1667` says "Turn auto-fix on in the product's auto-fix settings: `POST /products/{id}/autofix`". It shows whenever a product is off, which is every product after this release. The design does not mention it.
- Recommendation: Give the replacement sentence. It should point to the switch, and keep the route for the path lists and the CI confirmation.

### Switch copy and view model are left to the implementer - Severity: Nit
- Affected scope: §6, last paragraph
- Finding: Each row has "one sentence on what it does", but the sentences are not written. The case "on, not ready" (`State` = `stuck`, `autofix_view.go:592`) has no stated text. The view-model fields and block heading are not named.
- Recommendation: Write the labels and sentences for on, off, off and not ready, and on but not ready. Name the struct and its fields.

### Register counts are not written down - Severity: Nit
- Affected scope: §7, last row; §8
- Finding: "The counts" are named without values, although `docs/designs/README.md` rule 4 asks for the arithmetic. The existing QA rows whose meaning changes are not listed either, for example TC-541, "A merge with no earlier open still plans the unit test card".
- Recommendation: State the following, and list the amended TC rows:
  - QA cases: 1309 + 8 = 1317.
  - Go tests: 1142 + 8 = 1150.
  - Decision entries: 148 + 1 = 149.
  - `qa_reserved` stays 9.

**Solid sections**
- **Identifiers:** D-150 and TC-1319 to TC-1326 are the next free values and are allocated once.
- **Reset (§3):** the nil-marker logic is decidable, including its rollback behaviour.
- **API gate (§5.2):** the position, code and message are exact.

**Not checked:** `.claude/rules/qa-test-plan.md` is in the change list, but it is off limits to this review.

Counts: B=0 M=6 N=3
