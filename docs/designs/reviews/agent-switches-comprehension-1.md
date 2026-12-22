## What this proposes

1. **Two per-product switches on the back-office Auto-fix page.** One is for auto-fix (triager and fixer), one for the unit-test creator. Both are off on every product after v0.110.0.
2. **Data.** Auto-fix keeps `AutoFix.Enabled` as its switch. `Master` gains `UnitTestAgent`, stored as a schema-less `unitTestAgent` property.
3. **A one-time reset.** If the property is missing at load, auto-fix is forced off in memory and logged. The first product save persists that.
4. **A store method, `SetAgentSwitch`.** It flips one boolean under the write lock and reuses the existing auto-fix validation and event types.
5. **Four gates for the unit-test creator.** They cover planning from a merge, planning from the API (`409 agent-off`), the unattended start, and the scheduler under `GAOS_RUNNER=on`.
6. **A route, a page block, docs, and eight tests** (TC-1319 to TC-1326).

Running turns are not stopped, and a person may still start a waiting card.

## How the existing system works, per this document

- **Auto-fix** has a per-product consent that every automatic path reads. No template has a form for it, and its only writer replaces the whole settings record.
- **The unit-test creator** has no switch. Every merge plans a card, except where GAOS reads the repository's CI result or the repository holds automation.
- **Agent assignment** is the only other control, and it also gates every other pull-request role.
- **Unit tests (CI)** is a separate feature. It creates no test and files no defect while auto-fix is off.
- **Under `manual`**, the scheduler only readies cards. **Under `on`**, it dispatches them.

I could paraphrase every section. I checked most of the cited locations and they match the code. The findings below are where the text and the repository disagree, or where the text is silent.

## Findings

### A backlog unit-test card cannot be started by a person under `on` - Severity: Major
- Affected scope: §2 (second rule), §5 item 4, §8 test 4
- Finding: §2 says a person may still start a waiting card from the board, and test 4 asserts it. Gate 4 removes both pending and ready cards from the scheduler input under `GAOS_RUNNER=on`. A pending card sits in Backlog, and `legalMove` (`board.go:241`) refuses backlog to ready: "the scheduler moves work between backlog and ready". Backlog to working is not a legal move either. So a pending card is stuck while the switch is off. It can only be cancelled, and it still counts against the open-card cap (BR-74).
- Recommendation: Say what happens to a pending card. For example, let the scheduler ready it but not dispatch it, as the repository-task branch does through `readyPending` (`runner.go:548-550`). Test pending and ready cards separately.

### The page's behaviour after a toggle is not specified, and the refusal claim has no mechanism - Severity: Major
- Affected scope: §6, second paragraph
- Finding: There are two gaps.
  - **Refusal.** The text says "the checkbox returns to the stored state" but not how. `fail` renders only the `empty` template with the page chrome (`main.go:1039-1048`). The nearest existing form targets `#sink`. Nothing there re-renders a block outside `#afLive`, so the browser keeps the flipped checkbox. No JavaScript file is in §7.
  - **Success.** The response is not described. The two existing handlers differ: `handleSaveAutoFix` renders the board, and `handleSaveUnitChecks` re-renders the Auto-fix sheet. Two engineers would build different results.
- Recommendation: Name the HTMX target and the fragment returned for success and for refusal. State what puts the checkbox back, and add any file that needs to change to §7. Extend test 6 or 8 to cover the refused toggle.

### The BRD is missing from the change list, and the change makes its rules incomplete - Severity: Major
- Affected scope: §7
- Finding: `pustaka/docs/product/brd.html` is not listed.
  - BR-61 says a product that never saved its assignments "runs every flow as before". With the unit-test creator off by default, that is no longer true.
  - BR-56 says `on` lets the scheduler dispatch whatever it judges ready, and it lists the unattended starts. Gates 3 and 4 narrow both.
  - BR-74 names the one case where a merge plans no unit-test card. This adds another.
- Recommendation: Add `brd.html` to §7. State which rules D-150 amends, or add a new rule for the two switches.

### The API will report a start that cannot happen - Severity: Major
- Affected scope: §5 items 2 to 4, §7
- Finding: A repeated request for an existing card still gets that card. Its `dispatch` field comes from `apiDispatchAnswer` (`api_tasks.go:99-111`), which answers `scheduler` under `on`, or `auto` for an `autoDispatch` card on a listed product. With the switch off, neither start happens, so the client is told to wait for one that never comes. `api_tasks.go` is not in the change list.
- Recommendation: Define the `dispatch` value for an existing unit-test card while the switch is off (for example `operator`). Add `api_tasks.go`, the API documentation and a test assertion.

### The stated goal is wider than what the change delivers - Severity: Major
- Affected scope: §1 (first two sentences), §2 (last rule), §11
- Finding: §1 says the operator wants pull-request review only, and that "two other agents still take work". An opened pull request also plans an e2e automation card for the `qa` role (`prflow.go:104`), and a staging deploy plans an e2e run (`prflow.go:110-114`). §2 keeps e2e cards and §11 excludes e2e without a reason. A reader cannot tell whether the operator accepted this or it was missed.
- Recommendation: Correct the count in §1. State that e2e work continues after the release, and why that is acceptable.

### "The first save of the product" is not defined, and it can happen without an admin - Severity: Nit
- Affected scope: §3 (the one-time reset)
- Finding: Any mutation whose `Result` carries `Master` writes the whole record. That includes planning a pull-request card (`prflow.go:433`). The first planned review after the release therefore persists auto-fix off and ends the window in which a rollback restores the old value. After that, the boot log line is the only record the design names of which products had it on.
- Recommendation: Define "save" this way. Tell the operator to keep the log lines, or to record the enabled products before the release.

### The reason given for writing an equal value cannot occur from the page - Severity: Nit
- Affected scope: §4, second bullet
- Finding: The text says saving "off" must be able to write the marker. The page's checkbox posts on change, so a switch already shown as off cannot post "off". Only a direct request to the route can.
- Recommendation: Say the rule serves direct calls to the route, or drop the justification.

### A merge that plans no card also loses its timeline event - Severity: Nit
- Affected scope: §5 item 1 ("The rest of the merge … runs as today")
- Finding: `PullRequestMerged` is emitted only when at least one card was planned (`prflow.go:405-412`). With the switch off by default, most merges will stop producing it. I found no code that depends on the event beyond the fold's list of known types, so the effect is on the timeline only.
- Recommendation: State this side effect, or emit the event regardless.

### The outcome of a fixer turn that ends after switch-off is only half described - Severity: Nit
- Affected scope: §2, first rule
- Finding: The text says no pull request opens. It does not say that the card ends in Review and its defect stays open (`autofixpr.go:204-207`). For a revision, that open round makes later rounds on the same pull request refuse as round-open (`prrevision.go:246-249`), even after the switch is on again.
- Recommendation: Add one sentence on where the card ends and what a person does with it, such as redo or cancel.

### Existing page text becomes stale, and unready products have no route forward - Severity: Nit
- Affected scope: §6, §7
- Finding: `backoffice.html:1667` tells the reader to turn auto-fix on with `POST /products/{id}/autofix`, and `autofix_view_test.go:274` lists that string. The new switch replaces that instruction. A product without its preconditions still cannot be turned on from the page, because the other settings have no form (§11). The design does not say where the row sends that admin.
- Recommendation: Include the rewording of this hint and its test. Keep the POST route as the documented way to set the preconditions.

### Project terms are used without a definition or a link - Severity: Nit
- Affected scope: whole document
- Finding: These appear unexplained: `GAOS_RUNNER` and its modes, "unattended start", "moot cards", "the row", "product in scope", "ai-manager", and most decision numbers. The same agent is called "unit-test creator", "unit-test agent" and role `unit-test`, while the roster calls it "Unit Test Builder" (`fixtures.go:34`).
- Recommendation: Add a short glossary with links to the decision log and BR-56. Use one name for the agent in the page, the API and the docs.

### The existing tests to change are not named - Severity: Nit
- Affected scope: §7, row "existing `*_test.go`"
- Finding: `docs/designs/README.md` requires every change to name its file. Candidates include `prflow_test.go`, `mergefinish_test.go`, `reviewdefect_test.go` and `aimswitch_test.go`.
- Recommendation: List the files.

**Solid sections:** §4's choice to move one boolean under the lock, and §9's alternatives, are clear and give reasons.

Counts: B=0 M=5 N=7
