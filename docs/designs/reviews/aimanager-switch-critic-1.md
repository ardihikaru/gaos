# Design review: the ai-manager switch (`docs/designs/aimanager-switch.md`)

**Paraphrase.** The design adds a switch stored in the database, OFF by default, that sits on top of `GAOS_RUNNER`. While it is OFF, GAOS sends no request to ai-manager, except polling a turn that is already running and the switch's own provider check. The board, scheduler and auto-passes start nothing. Any card an agent would work on that comes from outside GAOS (forge, task API, QA tool, CI) is dropped, and the drop raises one bell-only notice. Cards that follow from an agent's own finished turn are still created and wait.

**Strongest case against the design.** It builds a second spend switch, with four new gates (G1–G4) and six drop points, beside a runner switch that already has gates at `board.go:522`, `api_tasks.go:187` and `main.go:342`. The one alternative it rejects (§6) is "only set `GAOS_RUNNER=off`, which needs a restart". It never considers a runtime override of `runnerMode()` held in the store, plus the drop rule. That would reuse the existing gates instead of adding new ones.

More importantly, the design's main promise, "nothing later", is weaker than it looks:
- **It contradicts BR-74.**
- **It has three replay paths, but names only one as an exception.**
- **It relies on a defect repeat path that does not exist.**
- **The notice-plus-409 path loses its notice on the persistent store.**

The anchors I checked mostly hold: `aimanager.go:141`, `aimanager_admin.go:45`, `adapter_aimanager.go:57`/`:247`, `board.go:515`, `store_mem.go:1022`, `runner.go:52`/`:498`, `autofix.go:373`, `apidispatch.go:93`, `main.go:264`/`:794`, `handlers_autofix.go:18`, `handlers_bo.go:1135`, `store_arcade.go:699`/`:1663`, `schema/04-execution.sql:111`, `prflow.go:225`/`:429`, `labels.go:179`, `prcap.go:127`, `prrevision.go:307`, `api_cards.go:320`, `defects.go:547`/`:568`, `unitdefect.go:355-400`, `automationplanner.go:87`, `bundles.go:167`, `handlers_prs.go:260`. One modelconfig call site builds the `AIMClient` (`modelconfig.go:209`). D-133, BR-77 and `27-*.sql` are the next free identifiers.

---

### D1 contradicts BR-74, and BR-77 amends BR-56 without saying so - Severity: Blocker
- Affected scope: §5.3 D1 ("A cap mark on the pull request is cleared, so `replanCapped` does not retry it"); header "D-133 and BR-77 (recorded with the implementation)".
- Finding and rationale:
  - BR-74 (`brd.html:1319`) says: "A refused pull request is not dropped: its row is marked waiting … GAOS plans the waiting ones oldest first as soon as there is room."
  - Under D1, `replanCapped` re-plans a pull request that was waiting before OFF, D1 drops it, and the cap mark is cleared. So a pull request BR-74 promises will be planned is dropped for good.
  - BR-56 ("A turn is sent only under the runner switch", `brd.html:1307`) is also no longer the whole rule: a second permission now gates every turn.
  - The design writes no BR-77 text and names no rule that BR-77 amends. A design that contradicts a business rule is wrong however well it reads.
- Recommendation: Draft the BR-77 wording in the design. State explicitly that it amends BR-74 and BR-56, the way BR-75 records "Amended by D-129". Or keep cap marks while OFF, so waiting pull requests are not dropped. Then list the BR-74 and BR-56 rows in §8.

### The defect "repeat path" does not plan a missing triage card - Severity: Major
- Affected scope: §5.3, the paragraph after D5; §7 test 5.
- Finding and rationale:
  - In `defects.go:435-445`, `repeat` only updates `LastSeen`, `RunRef` and `touch` and counts the item as `Unchanged`. It never looks at `TriageTask`.
  - The unit "updated" branch (`unitdefect.go:343-350`) also plans nothing.
  - So after D4 or D5, an open defect with an empty `TriageTask` stays without a card forever. Test 5 would fail.
  - The text presents this as existing behaviour ("the new message acting"), so an implementer would not add it.
- Recommendation: Add it as an explicit change to `defects.go` (both the `xfail` and `fail` repeat branches) and to `unitdefect.go` (the update branch), with the condition (`!defectFinal && TriageTask == ""` and switch ON). Also state that this re-plan is a replay exception to requirement 3 (see the next finding).

### "Nothing is replayed later" has three exceptions, and only one is called an exception - Severity: Major
- Affected scope: §1 requirement 3; §5.3 (bundle exception); §5.3 (defect repeat); §5.4 (revision).
- Finding and rationale:
  - The bundle exception is named.
  - The other two are framed as "new messages":
    - A dropped revision's review ids stay unhandled (`prrevision.go:647-648`), so the next `pr.reviewed` event plans them.
    - The defect repeat re-plans the missing triage card.
  - Both bring back work that was dropped while OFF. The operator asked for no replay.
- Recommendation: List all three in one "exceptions to requirement 3" table, and ask the operator to approve it. Carry the same list in the BR-77 text.

### The D3 notice is lost on ArcadeStore if the 409 is carried as an error - Severity: Major
- Affected scope: §5.2 ("emits a `NoticeRaised` … into the caller's mutation"); §5.3 D3 ("the route answers 409 `ai-off`").
- Finding and rationale:
  - `ArcadeStore.mutate` returns before `persist` when `apply` returns an error (`store_arcade.go:683-686`). The comment at `workspace.go:321-323` records the trap: "An error would make ArcadeStore drop the event it already emitted."
  - The design does not say how `PlanAPICard` tells the route to answer 409. If it uses an error, the notice exists in the projection but not in the database.
  - The anchor is also off. `api_tasks.go:161` is the function header; `runner-off` is at `:188`, and it runs before the `APICardLookup` own/adopt check (`:192-209`). So `ai-off` cannot sit where `runner-off` does if "find or adopt is unchanged" is to hold.
- Recommendation: Specify that `PlanAPICard` returns `Result{Skipped: "ai-off", NewEvents: [notice]}, nil`, and that the route maps `Skipped == "ai-off"` to 409 after the lookup. Add an ArcadeStore test that the notice survives a reload.

### `Off func() bool` has no lock contract and can deadlock - Severity: Major
- Affected scope: §4 ("`AIMClient` gains `Off func() bool`, set in `main.go` to read the store's switch").
- Finding and rationale:
  - `ArcadeStore.SyncBlueprint` makes its ai-manager admin calls inside `mutate`, which holds `ArcadeStore.mu` (`store_arcade_blueprint.go:28-29`, `store_arcade.go:679-683`, `workspace.go:195-215`).
  - If `Off()` reaches `ArcadeStore.AISwitch` and that method takes `s.mu` (as mutations do), the sync deadlocks on a non-reentrant mutex.
  - `Off()` also has no `ctx`, while `Store.AISwitch(ctx)` needs one.
- Recommendation: State that the live value is mirrored in an `atomic.Bool`, written by `SetAISwitch` and `load`, and that `Off()` reads only that atomic and takes no store lock.

### Nil `Off` means ON: the guarantee fails open - Severity: Major
- Affected scope: §4 ("nil means on (tests of the client alone)").
- Finding and rationale:
  - G1 is called "the guarantee", yet a wiring miss in `main.go` silently disables it.
  - Test 6 runs through test fixtures, not through `main.go`'s `run`, so it would not catch that miss.
  - The codebase's own stance is that "a typo must fail closed, never open" (`runner.go:45`).
- Recommendation: Make nil mean OFF, and have client-only tests set `Off: func() bool { return false }`. Or set `Off` inside `selectAdapter` (`modelconfig.go:209`), so no `AIMClient` exists without it, and add a test that does so.

### The post-turn drift check (BR-39) is silently disabled for a turn that finishes while OFF - Severity: Major
- Affected scope: §1 item 5; §4 G1 exceptions; §4 "Unavailable while OFF".
- Finding and rationale:
  - After every turn, `checkAfterTurn` calls `gw.WorkspaceDigest`, an admin `GET …/files` (`workspace.go:636`). G1 refuses it, and the code treats a refusal as "not evidence of drift" (`workspace.go:634-636`).
  - So a turn that was in flight when OFF was switched on, and that rewrote its Blueprint files, goes undetected unless the observed context shows it.
  - BR-39 and R-14 (`brd.html:1300`, `:1457`) rely on that check. This call is not in §4's "unavailable" list.
- Recommendation: Add the post-turn `WorkspaceDigest` of a run that started while ON to the G1 exceptions. Or record the workspace as unverified, so that the first dispatch after ON needs a sync.

### "After ON they run" ignores syncs and provisioning that failed while OFF - Severity: Major
- Affected scope: §4 last two paragraphs.
- Finding and rationale:
  - A Blueprint published while OFF fails its sync (`workspace.go:393-395` returns `firstErr` and records no holds).
  - After ON, `blueprintGate` refuses with drift. Under `RunnerOn`, `RunOnce` calls `refuseDispatch` for each ready card (`runner.go:529-534`), which blocks them.
  - Products created while OFF have no provisioned workspace.
  - The design does not say how the operator, or GAOS, recovers.
- Recommendation: Specify the ON transition. Either the switch handler re-syncs the published Blueprint for every product after a successful Smoke, or the docs and the toast tell the operator to sync. Add a test for it.

### The upgrade loses work permanently, with no rollout step - Severity: Major
- Affected scope: §1 "Consequence"; §3 ("If `GAOS_AUTOFIX_ADMINS` is unset, nobody can switch it on"); §9 ("deploying" is a non-goal).
- Finding and rationale:
  - From the moment the new build boots until an admin switches it on, every pull request opened or merged loses its review or unit card for good (§5.4: "no recovery control").
  - On an instance without `GAOS_AUTOFIX_ADMINS`, that window lasts until a redeploy.
  - This is the riskiest operational effect of the change, and the design treats it as a one-line consequence.
- Recommendation: Add an upgrade section: set `GAOS_AUTOFIX_ADMINS` before deploying, switch on immediately after, and make the changelog entry (`pustaka/docs/changelog.html`) carry an "On upgrade" warning. Alternatively, offer a one-time seed of ON for instances whose runner is already `on` or `manual`, and let the operator decide.

### The change list is incomplete and has no counts - Severity: Major
- Affected scope: header "Scope"; §7; §8.
- Finding and rationale: `docs/designs/README.md` rules 3 and 4 require every change to name its file and the counts to follow from the list. The design has no file table, and it misses at least:
  - `dashboard/schema_test.go:48` (`wantVertexTypes = 34` becomes 35; a new `AiSwitch` vertex fails it) and its comment chain at `:36-44`.
  - `pustaka/docs/architecture/graph.html`, which carries the vertex-type count the test mirrors.
  - `pustaka/docs/changelog.html` and the version bump.
  - `bell_view.go` (see the `noticeTone` finding).
  - `defects.go` and `unitdefect.go` repeat branches.
  - The `Store` interface (`store.go`) and its readOnly passthrough.
  - `templates/backoffice.html`, whose header comment says "Read-only" (`:1050`).
  - The test churn is understated. About 35 test files call the affected planners (143 call sites), and many build a `MemStore` directly rather than through `newTestServer`, so "one helper in the shared fixtures" will not reach them.
- Recommendation: Add a numbered change table (file → section), a total file count with its arithmetic, and the mechanism that turns the switch on in tests (for example a `TestMain` default, or a store option), with the number of files it touches.

### `noticeTone` does not draw `ai:dropped` as `warn` - Severity: Nit
- Affected scope: §5.2 last line.
- Finding and rationale: `noticeTone` (`bell_view.go:149-158`) matches substrings, and `ai:dropped` contains none of them, so it renders as `info`. The sentence reads as a fact, but it is a needed change.
- Recommendation: Write it as a change, for example "add `dropped` to the warn case".

### The drop notice skips the notifier's cleaning and the D-129 bell-only registry - Severity: Nit
- Affected scope: §5.2.
- Finding and rationale:
  - D-128 records every notice "cleaned, screened, one line" (`bell.go:11-13`).
  - D-129 already has a bell-only registry, `bellOnlyKinds` (`contacts.go:118`).
  - `ref` includes `Defect.Ref()`, which is the QA tool's `DefectID` or `CaseID` (`defects.go:147-151`), so it is outside text, which the design says the notice excludes.
- Recommendation: Add `ai:dropped` to `bellOnlyKinds` as a second safeguard. Cite the intake validation that bounds `DefectID` and `CaseID`, or pass the text through the same cleaning step.

### The race path is described wrongly - Severity: Nit
- Affected scope: §4 ("the card goes back to READY, the path any failed submit takes").
- Finding and rationale:
  - `superviseRun` emits `RunStarted` before `Dispatch` (`runner.go:162`).
  - On error, `finishRun` moves the card to FAILED with "could not start" (`runner.go:257-279`). The caller then moves it FAILED → READY (`runner.go:571`, `board.go:625`), and an attempt number is used up.
- Recommendation: Describe the timeline as it actually happens (run started, could not start, FAILED, READY). Say whether the used attempt counts against the auto-fix caps.

### "`RunOnce` … readies cards" is new behaviour under `RunnerOn` - Severity: Nit
- Affected scope: §4 G3.
- Finding and rationale: Only manual mode calls `readyPending` (`runner.go:502-513`). In `on` mode a card goes to READY only immediately before DISPATCHED (`:562`). Where the G3 return sits, relative to the drift loop at `:529-534`, decides whether OFF emits a drift refusal on every tick.
- Recommendation: Say exactly where G3 returns, and whether `on` mode calls `readyPending` while OFF.

### "changed by X" shows an 8-hex hash - Severity: Nit
- Affected scope: §2 `ChangedBy`; §3 view line.
- Finding and rationale: `actorHandle` is the first 8 hex characters of a SHA-256 (`handlers_prs.go:250-253`). The page would read "changed by 3fa2c1d0", which tells an admin nothing.
- Recommendation: State this is intended, or show "an admin" plus the time.

### The boot-check row is never updated after a successful switch-on - Severity: Nit
- Affected scope: §3, §4 G4.
- Finding and rationale: `bootChecked` is set once at boot (`main.go:267`, `integrations.go:95-98`). After ON the row still says "not run (switched off)".
- Recommendation: Say whether the switch's Smoke updates it, or rename the row.

### D2 drops only after every GitHub call - Severity: Nit
- Affected scope: §5.3 D2.
- Finding and rationale: `onReviewed` makes five or more forge calls (`prrevision.go:608-692`) before it reaches `PlanRevision`.
- Recommendation: Check the switch in `RevisionRefusal` (step 0), and raise the notice there, through a mutation.

### The §5.1 rule is ambiguous for revisions of GAOS's own reviews - Severity: Nit
- Affected scope: §5.1 vs D2.
- Finding and rationale: §5.1 keeps "the fix for a reviewer's findings", because it follows an agent's own turn. But on an AI-assisted pull request, that fix arrives as a forge `pr.reviewed` event, which D2 drops. Two engineers could classify it differently.
- Recommendation: Decide one way and say so.

### No durable record of who allowed spending - Severity: Nit
- Affected scope: §2 last bullet.
- Finding and rationale: A switch change goes only to the process log. Using an existing event type, such as `NoticeRaised` with kind `ai:switched`, would keep BR-05 intact and put the change on the timeline.
- Recommendation: Consider it, or state the decision against it in §9.

### "overview.html" is ambiguous - Severity: Nit
- Affected scope: §8.
- Finding and rationale: Both `pustaka/docs/integrations/overview.html` and `pustaka/docs/infra/overview.html` exist.
- Recommendation: Give the full path.

### The rejected alternative is a straw man - Severity: Nit
- Affected scope: §6.
- Finding and rationale: The only rejected option is "set `GAOS_RUNNER=off`, which needs a restart". The stronger alternative, a page-settable override of `runnerMode()` held in the store plus the drop rule, would reuse the existing runner gates and is not considered.
- Recommendation: Add it with a reason.

Sections that hold up: §3's route shape and admin gating (it matches `handleContactSave`; the chip labels exist at `integrations.go:327-328`), the schema file numbering and shape, and D1's spec filter, since PR specs carry `pr-review:auto` and `unit:test` (`prflow.go:92-97`).

Counts: B=1 M=8 N=12
