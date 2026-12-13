# Goldfish readiness review: `docs/designs/aimanager-switch.md`

I could paraphrase the design. A deployment-wide switch, stored as a new `AiSwitch` vertex and OFF by default, blocks every new ai-manager request in `AIMClient` (G1). Gates in dispatch and in the scheduler stop new turns (G2, G3), and the boot smoke check is skipped while the switch is OFF (G4). While OFF, intake from outside GAOS drops agent cards and raises one bell-only notice for each drop. Cards that follow from an agent's own finished turn are kept.

**What holds up:**
- D-133 and BR-77 are the next free IDs: the last decision is D-132 at `decision-log.html:2265` and the last rule is BR-76 at `brd.html:1321`. `27-` is the next schema prefix after `26-merge-confirm.sql`, and `schema_embed.go:22` embeds `schema/*.sql`, so the new file is picked up.
- Most code anchors check out: `board.go:515`, `store_mem.go:1022`, `runner.go:498`, `autofix.go:373`, `apidispatch.go:93`, `prflow.go:225/429`, `labels.go:179`, `prcap.go:127`, `prrevision.go:307`, `api_cards.go:320`, `defects.go:547/568`, `automationplanner.go:87`, `bundles.go:167`, `bell_view.go:149`, `handlers_bo.go:1135`, `handlers_autofix.go:18`, `main.go:264/794`, `adapter_aimanager.go:57/247`, `aimanager.go:141`, `aimanager_admin.go:45`, `schema/04-execution.sql:111`.
- `chipLabels` already contains `Off`, `Disabled` and `Connected` (`integrations.go:327`).
- Every gateway call, including `SubmitAnswer` (`aimanager_questions.go:72`), goes through `do` or `admin`, so G1 really is a single choke point.
- The "; ai-off" format for `PlanRevision` follows the existing convention (`prrevision.go:306,320`).

---

### The "repeat path plans the missing triage card" does not exist - Severity: Blocker
- Affected scope: §5.3, the paragraph after the table ("When a later report of the same defect arrives while ON…"); §5.4; §7 test 5
- Finding: The design describes this recovery as if the code already does it. It does not.
  - In `ReportDefects`, the `repeat` closure (`dashboard/defects.go:435-445`) only updates `LastSeen` and `RunRef` and marks the record touched. It never plans a card.
  - The fail path sends an open record to `repeat` (`defects.go:493-497`), and the xfail path does the same (`:469-471`).
  - The unit path returns `UnitDedup` (`unitdefect.go:309`) or `UnitUpdated` (`:350`) without planning anything.
  
  So the only way back for a D4 or D5 defect is behaviour that neither D4 nor D5 lists. Test 5 would fail against the change as specified. The unit side has a second gap. `unitNotices` skips any defect whose `TriageTask` is not a held BLOCKED card (`unitpoll.go:373-376`). A cardless unit defect therefore gets no unit notice, and nothing builds its context. The existing text "an admin closes it by cancelling the held card" (`unitpoll.go:384`) points at a card that does not exist. Two engineers would write two different recovery paths here.
- Recommendation: Add rows D4b and D5b that change the `repeat` closure in `defects.go` and unit steps 2 and 3 in `unitdefect.go`. The rule should be: when the switch is ON, the record is not final and `TriageTask == ""`, plan the triage card (BLOCKED with `ReasonUnitHeld` for unit defects). Name the events this emits. Also state how a cardless open unit defect is closed while it waits (admin `CloseDefect`, `defects.go:614`).

### There is no file change list, so no write allowlist can be built - Severity: Blocker
- Affected scope: header "Scope"; the whole document
- Finding: The scope is a description: "`dashboard/` (store, routes, Integrations view, ai-manager client, card planners), one schema file, docs pages". The files that must change are scattered through the prose and never collected in one list:
  - `store.go`, `store_mem.go`, `store_arcade.go`, `aimanager.go`, `aimanager_admin.go`, `board.go`, `runner.go`, `autofix.go`, `apidispatch.go`, `main.go`, `integrations.go`, `templates/backoffice.html`, `bell_view.go`, `prflow.go`, `prrevision.go`, `api_cards.go`, `api_tasks.go`, `defects.go`, `unitdefect.go`, `automationplanner.go`, `bundles.go`, `retarget.go`
  - a new handler file, which is never named
  - every test fixture file
  
  Nobody can enforce "no unapproved adjacent change" against this.
- Recommendation: Add a numbered table: path, create/modify, the § that specifies it, and the verifying test. Name the new handler's file. Give the total and the arithmetic behind it.

### D6 drops a card that §5.1 says must be kept, and its failure path can send WhatsApp - Severity: Major
- Affected scope: §5.3 D6; §5.1; requirement 4 in §1
- Finding: `PlanAutomationPlanner` has two callers.
  - One is `testPlanner.afterRun` (`testplanner.go:184-222`): the test-planner agent's own finished turn handing a bundle over. §5.1 says such cards are "still created and waits".
  - Under D6 that handoff is dropped instead. The test-planner card is resolved FAILED with `handoff-refused: ai-off`, and `p.notify(..., "bundle:failure", ...)` fires (`testplanner.go:192-196`). That notifier is not the bell-only path, which contradicts "never WhatsApp".
- Recommendation: Apply D6 only to the `qajobs.go:683` caller, for example with a `source` or flag argument. Keep the `testplanner.go:215` handoff, as §5.1 requires, and add a test.

### `handToPlanner` is a second, unlisted "plans later" exception - Severity: Major
- Affected scope: §5.3 D6, and "One exception to 'nothing later'"
- Finding: `qaJobRunner.handToPlanner` (`qajobs.go:661-693`) runs on the QA-job runner's passes over existing e2e cards that have no case. It is not triggered by an incoming message. While OFF it returns `ai-off` on each pass. After ON, the next pass plans the automation planner for every e2e card that waited. That is exactly the bundle exception the design admits for `PlanBundleCard`, but it is not declared here. The notice also repeats once per switch period, for as long as the card exists.
- Recommendation: Either list it beside `PlanBundleCard` as a deliberate exception that raises no notice, or record the drop on the e2e card so later passes do not plan it. Pick one, and add a test.

### How the store signals a drop is undecided, and an error would lose the notice - Severity: Major
- Affected scope: §5.3 D3 (and D1, D2, D4-D6 for the same reason)
- Finding: D3 says `PlanAPICard` "plans nothing; notice; the route answers 409 `ai-off`". It does not say how the route learns this: an error value, or `created=false` plus `Result.Skipped`. `ArcadeStore.mutate` returns `Result{}` and skips `persist` when `apply` returns an error (`store_arcade.go:683-686`). An implementer who returns an error therefore silently drops the persisted `NoticeRaised`. Separately, the route's decision point is unplaced: the existing `runner-off` check runs before lookup (`api_tasks.go:187-190`), but `ai-off` must come after lookup and adopt.
- Recommendation: State that every drop returns `nil` error with `Skipped` containing `ai-off` and the notice in `NewEvents`. State that `apiTaskCreate` maps `Skipped == "ai-off"` to 409 after the `APIOwn`/`APIAdopt` switch (`api_tasks.go:197-209`) and the PR preconditions.

### A new vertex type breaks `deploy/check-stacks.sh` - Severity: Major
- Affected scope: §2, `27-aimanager-switch.sql`
- Finding: `deploy/check-stacks.sh:459-471` counts `CREATE VERTEX TYPE` lines and fails unless `landing-page/index.html:153` matches. That line currently reads `data-fig="vertex">35` and `data-fig="types">77`. Adding `AiSwitch` makes the counts 36 and 78. The landing page is not in the change list.
- Recommendation: Add `landing-page/index.html` (35→36, 77→78) to the change list, with `deploy/check-stacks.sh` passing as its verification.

### Release and register files are missing, and no test IDs are allocated - Severity: Major
- Affected scope: §8
- Finding:
  - `pustaka/docs/changelog.html:30-32` says a release is not done until the changelog and `product.semver` in `assets/toc.js` are updated together. This change makes every instance OFF after the upgrade, which is exactly what an "On upgrade" line exists for (compare `changelog.html:44`). Neither file is listed.
  - `assets/toc/product.js` carries BR IDs (`:56`), and the decision-log count sentence is at `decision-log.html:18`. Neither is mentioned.
  - §8 says "rows and counts" for the QA plan but allocates no TC IDs, so the 10 tests in §7 map to no register rows.
  - "`overview.html`" could mean either `pustaka/docs/integrations/overview.html` or `pustaka/docs/infra/overview.html`.
- Recommendation: List `changelog.html` with a v0.90.0 entry and an "On upgrade: switch it on" line, `assets/toc.js` semver, `assets/toc/product.js`, and the count sentences in the decision log and BRD. Allocate the TC range from the next free value in `qa-test-plan.html` and map each §7 test to one TC. Write the full path of the overview page.

### Updating existing tests needs far more than one helper - Severity: Major
- Affected scope: §7, first paragraph
- Finding: The design says existing tests switch the store ON through one helper used in the `newFakeAIM` (`aimanager_test.go:59`) and `newTestServer` (`main_test.go:27`) fixtures. But the planners D1-D6 are called directly on stores 114 times across 25 test files. Examples: `prflow_test.go` (18 calls), `api_tasks_test.go` (21), `mergefinish_test.go` (10), `assign_test.go` (10), and `store_conformance_test.go`, all of which use `NewMemStore` directly. With OFF as the default, all of these lose their cards. The design neither lists the files nor chooses a mechanism, such as a test-only constructor default or a `switchOn(t, st)` call in each file.
- Recommendation: Choose the mechanism and list the affected test files. State the expected result: `go test ./dashboard/...` passes with only the listed files changed.

### Reading the switch from `AIMClient.Off` can deadlock under ArcadeStore - Severity: Major
- Affected scope: §4, "`AIMClient` gains `Off func() bool`, set in `main.go` to read the store's switch"
- Finding: `ArcadeStore.SyncBlueprint` runs inside `mutate` (`store_arcade_blueprint.go:28-29`). `mutate` holds `ArcadeStore.mu` (`store_arcade.go:680`) while the projection makes gateway calls (`workspace.go:361` → `do`/`admin`). If `ArcadeStore.AISwitch` takes `s.mu`, the first workspace sync deadlocks, because Go's `sync.Mutex` cannot be re-locked by the same caller. The design does not specify how `AISwitch` locks.
- Recommendation: Specify that `Off` reads a lock-free value, for example an `atomic.Bool` on `MemStore` updated by `SetAISwitch` and by `load`, or that `ArcadeStore.AISwitch` delegates to `s.proj` without taking `s.mu`. Add a test that syncs a workspace with the switch ON under ArcadeStore.

### No phases, exit conditions or verification commands - Severity: Major
- Affected scope: the whole document
- Finding: Nothing orders the work. For example, the schema file, store and persistence must exist before the gates that read them, and the `switchOn` fixture must exist before the gates land or the suite goes red. No phase leaves a stated buildable state, and no change carries a command with an expected result.
- Recommendation: Add phases, for example:
  1. State, schema and persistence, plus test 1
  2. G1-G4, the fixture update, and tests 6, 7 and 9
  3. D1-D6, the notice and the repeat-path recovery, plus tests 2-5 and 10
  4. Route and view, plus test 8
  5. Docs
  
  Each phase's exit should be `go test ./dashboard/... && bash deploy/check-stacks.sh` passing, plus the named tests.

### The race-window outcome is described inaccurately - Severity: Nit
- Affected scope: §4, "If the switch turns OFF between G2 and the submit…"
- Finding: When `ad.Dispatch` fails, `superviseRun` has already emitted `RunStarted` (`runner.go:162`). `finishRun` then moves the task to FAILED and emits "could not start" with `KindFail` (`runner.go:257-279`). Only the board path and the scheduler path then move it to READY (`board.go:625`, `runner.go:571`). The desk path ignores the error (`store_mem.go:1133`), and an attempt number is used up.
- Recommendation: Describe the real sequence: FAILED, then READY on the board and scheduler paths, a failed attempt on the timeline, and the desk-path behaviour.

### Wrong line for the `runner-off` precedent - Severity: Nit
- Affected scope: §5.3 D3
- Finding: `api_tasks.go:161` is the `apiTaskCreate` signature. The `runner-off` answer is at `:187-188`.
- Recommendation: Cite `api_tasks.go:187`.

### `noticeTone` must change; it does not already return `warn` - Severity: Nit
- Affected scope: §5.2, last sentence
- Finding: `noticeTone` (`bell_view.go:150-157`) returns `info` for `ai:dropped`, because none of its substrings match. The sentence reads like a fact about existing code, not a change.
- Recommendation: Write it as a change, for example a case for `ai:dropped`, and add `bell_view.go` to the change list and to a test.

### The probe key is not defined - Severity: Nit
- Affected scope: §4 G1, "the switch handler's probe key"
- Finding: The key's type, name, the file that declares it, and the place that sets it are all unstated. `Smoke` re-wraps the context (`adapter_aimanager.go:58`), and context values survive that, but this is not said.
- Recommendation: Specify an unexported `type aimProbeKey struct{}` in `aimanager.go`, set only in the switch handler, and add a test showing that no other caller bypasses G1.

### The drop notice's payload fields are not stated - Severity: Nit
- Affected scope: §5.2
- Finding: `RaiseNotice` stores `Ref` in `Payload.Reason` and `Card` in `Payload.Task` (`bell.go:45`), and the bell view builds PR links from them (`bell_view.go:142-144`). The design gives the notice text but not whether `Ref` carries `owner/repo#n`.
- Recommendation: State the `Ref` and `Card` values (`Card` = ""), so the bell's PR link is the same in every implementation.

### "Actor handle" should name its function - Severity: Nit
- Affected scope: §2 `ChangedBy`; §3
- Finding: The model handler, `handleContactSave`, passes `ss.Email` to the store (`handlers_bo.go:1157`). The handle helper is `actorHandle` (`handlers_prs.go:250`).
- Recommendation: Write "`actorHandle(ss.Email)`, never the email".

Counts: B=2 M=8 N=6

---

## Author's triage of round 1 (all five lenses)

Canaries: planted in the seven standing files of the worktree and removed after the run; none reached a report.
Probe: positive control (general-purpose) answered YES, a goldfish answered NO.

Blockers: readiness 2, critic 1. Severities are unchanged.

| Finding (lens) | Severity | Disposition | Note |
|---|---|---|---|
| Repeat path does not plan a card (readiness Blocker; comprehension, critic, zoom-out Major) | Blocker | PROPOSE FIX | D4/D5 now record nothing while OFF |
| No file change list (readiness Blocker; zoom-out, critic Major) | Blocker | PROPOSE FIX | §10 |
| D1 contradicts BR-74; BR-56 amended silently (critic) | Blocker | PROPOSE FIX | cap marks kept, D1 after the cap, BR-77 wording names BR-56 |
| D6 drops an own-turn card; QA planner pass is a second exception (readiness, comprehension) | Major | PROPOSE FIX | D6 removed: GAOS's own work waits |
| Drop signalled as error loses the notice (readiness, comprehension, critic) | Major | PROPOSE FIX | nil error + Skipped |
| Lock contract / deadlock (readiness, critic) | Major | PROPOSE FIX | atomic flag |
| Nil Off fails open (security Medium; critic Major) | Major | PROPOSE FIX | nil means OFF |
| Probe context key (security Medium; Nits) | Medium | PROPOSE FIX | client copy, no key |
| Concurrent ON undoes OFF (security) | Medium | PROPOSE FIX | rev |
| Prune leaves sessions (security) | Medium | PROPOSE FIX | G5 refuses the prune |
| No durable audit; BR-02 (security Medium; comprehension Major) | Major | PROPOSE FIX | `ai:switch` notice |
| Test churn (zoom-out, readiness, comprehension, critic) | Major | PROPOSE FIX | `aiDefaultOn` |
| Post-turn drift check disabled (critic) | Major | PROPOSE FIX | G1 exempts that read |
| Failed syncs not recovered on ON (critic) | Major | PROPOSE FIX (partial) | toast and docs; automatic re-sync DECLINE |
| Upgrade loses work (critic); admin file lock-out (zoom-out) | Major | PROPOSE FIX | §8 |
| Exceptions to "no replay" (critic, zoom-out) | Major | PROPOSE FIX | one remains (BR-74), put to the operator |
| Cap can bring a review back (comprehension) | Major | PROPOSE FIX | same |
| G4 skips too much (comprehension) | Major | PROPOSE FIX | §4 |
| Third spend switch; runtime runner not considered (zoom-out) | Major | PROPOSE FIX | table in §3, alternative in §6 |
| New vertex breaks check-stacks; release files missing; no phases (readiness) | Major | PROPOSE FIX | §10, §7 |
| Break-glass OFF for non-admins (security) | Low | DECLINE | widens who controls agents; restart fallback documented |
| Actor handle is a hash (Nits, Low) | Nit | DECLINE | the codebase's way of not showing an email |
| D2 drops after forge calls (critic) | Nit | DECLINE | costs no agent turn |
| Remaining Nits and Lows (anchors, noticeTone, race path, not-dropped list, notice caps, body cap, wording) | Nit/Low | PROPOSE FIX | §3-§5 |
