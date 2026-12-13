# Goldfish comprehension review: `docs/designs/aimanager-switch.md`

Every `file:line` anchor in the design was checked against the repository. Most hold. Where one does not, the finding says so.

## Paraphrase

### What this proposes

1. **A persisted on/off value.** `AISwitch{On, ChangedBy, ChangedAt}` is one value for the whole deployment, and its zero value is OFF. The `Store` interface gains a getter and a setter. In replay mode the setter is refused and the getter still reads the live value. `ArcadeStore` persists the value through `mutate`/`persist`/`load` in a new `AiSwitch` vertex (`schema/27-aimanager-switch.sql`). The memory store forgets it at restart. No new event type is added; a change is written to the log with the actor handle.
2. **A view and a route.**
   - The ai-manager block on `/app/integrations` gains a state line and one button.
   - The button posts to a new `POST /integrations/aimanager`, which is admin only (`autoFixAdmin`), copies the shape of `handleContactSave`, and refuses a replay.
   - Switching ON first runs `Adapter.Smoke`; if it fails, the switch stays OFF with a fixed toast.
   - The chip reads `Off` (no adapter), `Disabled` (adapter present, switch OFF) or `Connected` (ON).
3. **Gates that stop requests and turns while OFF.**
   - **G1:** `AIMClient.do` and `AIMClient.admin` return `errAIMOff`. Two calls are exempt: result polling, and the switch handler's probe.
   - **G2:** board and desk dispatch refuse.
   - **G3:** the scheduler, the auto-fix pass and the API auto pass start nothing.
   - **G4:** the boot Smoke is skipped.
   - A race between G2 and the submit falls back to the ordinary failed-submit path.
4. **Intake drops.** A card that a message from outside GAOS would create is not created while OFF. Each drop raises one deduplicated bell notice of kind `ai:dropped`, emitted inside the same mutation, so it never reaches WhatsApp.
   - **Drop points D1–D6:** PR open/merge cards, revisions, API model kinds (answered with 409 `ai-off`), QA defects, unit defects, and automation hand-offs.
   - **Still created:** cards that follow from an agent's own finished turn.
   - **One deliberate exception:** bundle test-plan cards wait and are planned after ON.
5. **Unrecoverable losses are named.** A dropped review or unit-test card cannot be brought back. API callers can resend, and revisions are picked up by the next review.
6. **Tests, docs and non-goals.** A new test file, a `switchOn` helper for existing tests, the doc pages to update, and the non-goals.

### How the existing system works, per this document

- Whether agents may work depends only on environment variables. `GAOS_MODEL_MODE` selects the adapter and `GAOS_RUNNER` permits spending, and changing either needs a restart.
- The Integrations view displays state and controls nothing.
- ai-manager cannot cancel a turn (OQ-26), so a running turn can only be polled until it ends.
- Today's intake plans cards from forge events, the task API, QA reports, CI unit results and automation hand-offs. The assignment gate (`gateUnassigned`) and the label rule (`labelsAllowDispatch`) already filter PR card specs, and a cap mark makes `replanCapped` retry an opened PR later.
- Defects keep a `TriageTask`, and a repeated report of an open defect goes through a "repeat path".
- Resync only re-reads rows that have no task code.

## Findings

### The D4/D5 recovery depends on a repeat path that does not plan cards - Severity: Major
- Affected scope: §5.3, the paragraph after the table ("the repeat path plans the missing triage card"); §7 test 5
- Finding: The design describes this as existing behaviour, and it is not. The QA repeat path is the `repeat` closure at `defects.go:435-445`. It only updates `LastSeen` and `RunRef`, then counts the item as `Unchanged`. The unit update path (`unitdefect.go` ~330-351) returns `UnitUpdated` without planning a card. Neither change appears in the D table or the change list, so an implementer following the table would ship D4/D5 with no way to recover the card, and test 5 would fail.
- Recommendation: Add both paths as explicit changes. One row should cover `repeat` in `ReportDefects`, the other the unit update branch. Each should plan the triage card (the BLOCKED/`ReasonUnitHeld` card for a unit defect) when the defect is open, `TriageTask == ""`, and the switch is ON.

### D6 drops a card that follows from an agent's own finished turn, against §5.1 - Severity: Major
- Affected scope: §5.1 vs §5.3 D6 ("Both callers already handle a skip")
- Finding: One caller of `PlanAutomationPlanner` is `testPlanner.afterRun` (`testplanner.go:184-227`). It runs when a test-planner turn finishes with a "handoff" plan, which is exactly the "agent's own finished turn" case that §5.1 keeps. Its way of "handling" a skip is `fail("handoff-refused: ai-off")`, which moves the test-planner card to FAILED. That leaves the record with no way forward, the outcome §5.1 says the rule exists to prevent. The other caller, `qaJobRunner.handToPlanner` (`qajobs.go:661-693`), runs when an e2e card has no QA case.
- Recommendation: Split D6 by caller. Keep the drop and notice for the `handToPlanner` path. Exempt the `testplanner.go:215` path, or state on purpose that it fails the card and how an operator recovers it.

### D3's 409 refusal discards the notice in ArcadeStore - Severity: Major
- Affected scope: §5.3 D3; §5.2 ("emitted into the caller's mutation, so it is persisted with it")
- Finding: The design doesn't say how `PlanAPICard` reports `ai-off` to the route. If it returns `refuse(409, "ai-off", …)`, `ArcadeStore.mutate` (`store_arcade.go:683-686`) discards the `Result` on any error. The `NoticeRaised` the projection already emitted would then exist in memory and never reach the database, so the projection and the graph diverge (BR-01/BR-02). The anchor is also slightly off: `api_tasks.go:161` is where `apiTaskCreate` starts, and the `runner-off` check is at `:187-190`. That check runs before `APICardLookup`, so "like runner-off" placement would also refuse find/adopt requests, which contradicts "unchanged".
- Recommendation: State that `PlanAPICard` returns a `nil` error with `created=false`, `Skipped: "ai-off"` and the notice in `NewEvents`. The route should map that to 409 after the lookup/adopt branch (`api_tasks.go:197-209`). Re-anchor to `:187`.

### D1 and the PR cap can bring a dropped review back later - Severity: Major
- Affected scope: §5.3 D1 ("A cap mark on the pull request is cleared, so `replanCapped` does not retry it")
- Finding: The drop runs after `gateUnassigned` (`prflow.go:339`) and before the cap check (`:351-362`). For an opened PR, the E2E card is not dropped (§7 test 2), so `fresh` can still be non-empty and capped. When that happens, `markCapSkippedLocked` sets a new mark on the row (`:359`). `replanCapped` (`prcap.go:127-`) later re-reads the PR from the forge and replans all of its cards. Once the switch is ON, that creates the reviewer card that was dropped, which breaks §1 item 3 ("nothing is replayed later"). The design does not say when "cleared" happens, or whether the drop is decided before or after the cap.
- Recommendation: Specify the order. One option: clear the mark at the end of the function whenever an `ai-off` drop happened. Another: record the dropped jobs so a later replan skips them. Add a test where the cap is full while OFF, then the switch goes ON and `replanCapped` runs.

### G4 skips more than the boot Smoke - Severity: Major
- Affected scope: §4 G4
- Finding: In `main.go:263-284`, a single `if adapter != nil` block holds the Smoke, `bootChecked`, `store.SetAdapter(adapter)` and the runner-mode log line. "Skip the Smoke" is ambiguous about the rest. If `SetAdapter` is skipped as well, the store has no adapter after the switch goes ON, and `RunOnce` and dispatch cannot run. After an ON whose Smoke passed, `integrations.go:95-99` would read "passed at boot", because `bootChecked` is zero, which is false.
- Recommendation: State that only the Smoke call (and the boot failure it causes) is skipped, and that `SetAdapter` and the log still run. Define the boot-check text in each state, including after a Smoke run by the switch.

### The switch changes state without an event, and BR-02 is not addressed - Severity: Major
- Affected scope: §2, last bullet; §9 ("a history of switch changes beyond the last one")
- Finding: BR-02 (`brd.html:1227`) says "Every change emits an event." The design adds a persisted state change that emits none and gives no reason this is allowed. Not adding an event type satisfies BR-05; BR-02 is a separate rule. A precedent exists: Contact is "in no event" (`schema/04-execution.sql:107-110`, D-088), but it is not cited. "The log" also has two possible senses in this codebase: the event stream and the process log.
- Recommendation: Say "process log (`log.Printf`)". Either justify the BR-02 exception with the D-088 precedent and record it in BR-77, or emit an existing event type such as `RecordUpdated`, which `mergedrun.go:74` already uses for similar notes. Then the switch history becomes auditable through replay.

### The test-helper scope misses most affected tests - Severity: Major
- Affected scope: §7, first paragraph
- Finding: The drops live inside `MemStore` and default to OFF. Every test that plans cards on a store built directly is therefore affected, not just users of `newFakeAIM` and `newTestServer`. There are 168 `NewMemStore(` calls across 56 test files, including `prflow_test.go` (13), `questions_test.go` (9), `taskrun_test.go` (9) and `dispatch_test.go` (7). `store_conformance_test.go` also needs a case for the new store methods. Without a stated mechanism, implementers will diverge: some will flip the default in tests, others will patch each file.
- Recommendation: Name the mechanism. For example: "`switchOn(t, st)` is called in every test that plans an agent card; the list of files is …". Alternatively, use a test-only constructor option. Add the conformance case for `AISwitch`/`SetAISwitch`.

### The view-change list is incomplete - Severity: Nit
- Affected scope: §3
- Finding: The `bo-integrations` template comment says the page is "Read-only" (`backoffice.html:1049-1055`), and the info popover says agents run "with the runner on or manual" (`:1069`). Both stop being true. `integChips` (`integrations.go:226-233`) is a pure function of `IntegrationsPage` fields, so a new switch field on the AIM row is needed. None of these are listed.
- Recommendation: List the template comment, the popover text, the setup line and the new page field as changes.

### "Probe key" is not defined - Severity: Nit
- Affected scope: §4 G1
- Finding: "The switch handler's probe key" is never defined: what type it is, where it lives, and who may set it. It is the only way past G1 besides result polling.
- Recommendation: Name it, for example an unexported context key type in `aimanager.go`. State that only the switch route sets it, and only around `Smoke`.

### "Changed by X" would show a hash - Severity: Nit
- Affected scope: §2 `ChangedBy`; §3 view line
- Finding: The "actor handle" is undefined in the document. In code it is `actorHandle` (`handlers_prs.go:250`), the first 8 hex characters of a SHA-256 of the email. "Changed by 3f9a1c2e" tells the operator very little.
- Recommendation: Define the term with its anchor, and state that the view shows the hash on purpose (or what it shows instead).

### "Deployment-wide" vs "one row per tenant" - Severity: Nit
- Affected scope: §2
- Finding: The design uses two scopes for the same value. A process has one tenant (`NewArcadeStoreFor(…, tenant)`, `store_arcade.go:124`), so the two agree in practice, but a reader has to work that out.
- Recommendation: Say "one per tenant, which is one per deployment".

### Questions answered while OFF are not covered - Severity: Nit
- Affected scope: §4
- Finding: `AnswerQuestion` (`questions.go:196-219`) moves the card to READY with the toast "Answer sent — … resumes.", which is false while OFF. `ExpireQuestions` (`:230-`) can also move an awaiting card to BLOCKED during a long OFF period. The gates cover the resume, but the document doesn't say how answering behaves while OFF.
- Recommendation: Add a line on answering while OFF (allowed, with a different toast, or refused) and on question expiry.

### `noticeTone` needs a code change - Severity: Nit
- Affected scope: §5.2 ("`noticeTone` draws `ai:dropped` as `warn`")
- Finding: This reads as a statement about current behaviour. `noticeTone` (`bell_view.go:149-158`) matches substrings like "high" and "needs"; `ai:dropped` matches none of them and renders as `info` today.
- Recommendation: Write "`noticeTone` gains a case for `ai:dropped` → `warn`".

### Route details, missing anchors and drop-point inputs - Severity: Nit
- Affected scope: §1, §3, §4, §5.2
- Finding:
  - Unanchored claims: `modelconfig.go`, `chipLabels` (`integrations.go:327`), and `conversation.go` `SessionsFailed` (`:75`, `:502-514`).
  - The 4 KiB body cap differs from the 8 KiB in the `handleContactSave` model (`handlers_bo.go:1145`).
  - The refusal when switching ON with no adapter has no message or status.
  - `ref` assumes `owner/repo#n`, but GitLab (D-114) is also a forge.
  - The notice names "the <agent> agent", but the design never says where each drop point gets the agent name.
- Recommendation:
  - Add the missing anchors.
  - State why the body cap is 4 KiB.
  - Give the no-adapter refusal text and status.
  - Give the role name each drop point passes as `agent`.
  - Confirm the GitLab `ref` format.

### Solid sections

- §1 Problem: every anchor checked out (`runner.go:52`, `adapter_aimanager.go:247`, `backoffice.html:1056`).
- §5.4 matches `handlePRResync`.
- The `PlanBundleCard` exception in §5.3 matches `bundles.go:167-196` and `:429-448`.
- §6 and §9 are clear.
- D-133 and BR-77 are both unused in the registers.

Counts: B=0 M=7 N=7
