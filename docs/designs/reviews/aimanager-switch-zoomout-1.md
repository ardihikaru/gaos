# Review of `aimanager-switch.md` (zero-context Skeptical Architect lens)

**Paraphrase.** The design adds one deployment-wide on/off value for ai-manager, stored in the database, OFF by default and changed by an admin on `/app/integrations`. While it is OFF:
- the HTTP client sends nothing except polls of turns already running;
- dispatch and the periodic passes start nothing;
- each of six entry points from outside GAOS drops the card it would create and puts one notice on the bell.

**Anchors checked and accurate:** `runner.go:52`, `board.go:515`, `store_mem.go:1022`, `runner.go:498`, `autofix.go:373`, `apidispatch.go:93`, `main.go:264`, `main.go:794`, `aimanager.go:141`, `aimanager_admin.go:45`, `adapter_aimanager.go:57`, `:247`, `store_arcade.go:699`, `:1663`, `prflow.go:225`, `:429`, `labels.go:179`, `prcap.go:127`, `prrevision.go:307`, `api_cards.go:320`, `defects.go:547`, `:568`, `automationplanner.go:87`, `bundles.go:167`, `bell_view.go:149`, `handlers_autofix.go:18`, `handlers_bo.go:1135`, `chipLabels` (`integrations.go:327`).

**Reuse is sound in two places:**
- Persisting the value through `Result` and `mutate` copies `Result.Contacts` (`dashboard/store.go:343`) and `load` (`store_arcade.go:2205`).
- The bell notice reuses `NoticeRaised` (`dashboard/bell.go:45`) rather than adding a new channel.

### A third "may spend" switch overlapping GAOS_RUNNER, and the real alternative is not considered - Severity: Major
- Affected scope: §1, §3 (Chip), §6 first bullet, §9 "changing `GAOS_RUNNER`"
- Simplicity rationale:
  - GAOS already has two switches: "can" (`GAOS_MODEL_MODE`) and "may" (`GAOS_RUNNER`). `GAOS_RUNNER` also defaults to off, and off means "nothing is ever sent, and the scheduler loop does not run" (`dashboard/runner.go:31-45`, D-080). This design adds a second "may" switch on top and leaves the old one as it is.
  - The document never writes down the 2×3 grid of switch × runner mode. Two cases show the gap:
    - Switch ON with `GAOS_RUNNER=off`: the chip says `Connected` and the Smoke passes. But the loop never starts (`main.go:342`) and the board refuses to dispatch, so nothing runs and nothing is dropped.
    - Switch OFF: cards are dropped. But under `GAOS_RUNNER=off` with the switch ON, cards are planned and pile up. The two "off" states treat incoming work in opposite ways.
  - §6 rejects "only `GAOS_RUNNER=off`" because it needs a restart. The obvious other option is never stated: make the runner mode settable at runtime from this page, with the env value as the boot seed, and add the drop rule to `RunnerOff`. That is a strawman alternative.
- Recommendation:
  - Add the alternative "make `GAOS_RUNNER` runtime-settable" to §6 and give a real reason for or against it.
  - If the third switch stays, add the full switch × runner-mode table: chip, dispatch, drop and boot behaviour in each cell.
  - Make the chip say something other than `Connected` when the runner mode is off.

### Upgrade locks out every deployment without GAOS_AUTOFIX_ADMINS - Severity: Major
- Affected scope: §1 "Consequence", §3 "If `GAOS_AUTOFIX_ADMINS` is unset, nobody can switch it on"
- Simplicity rationale:
  - The default is OFF, and `autoFixAdmin` returns false when the env var is empty or the file is loose (`dashboard/handlers_autofix.go:19-26`).
  - So on such an instance, the only way to switch agents back on after the upgrade is to set an env var and restart. That is the exact cost §6 uses to reject the `GAOS_RUNNER` option.
  - It also ties a deployment-wide control to a list named and documented for auto-fix configuration (D-091), which nothing in this design explains.
- Recommendation:
  - State the upgrade step in §1 and in §8's docs: set the admin file before upgrading.
  - Either justify the auto-fix list as the general admin list or name it as such.

### The defect "repeat path" recovery is new code that the drop table does not list - Severity: Major
- Affected scope: §5.3, the paragraph after the table ("the repeat path plans the missing triage card")
- Simplicity rationale:
  - Today `repeat` (`dashboard/defects.go:435-445`) only updates `LastSeen` and `RunRef` and counts the report as `Unchanged`. It plans nothing.
  - So the sentence describes new behaviour in the ingest loop, and the change is not in D4 or D5. The same applies to the unit-defect "held card".
  - D4 and D5 also leave open defects with an empty `TriageTask`. They stay that way until a repeat report arrives, which may never happen.
- Recommendation (simpler): while OFF, do not record the defect either. That is a true drop, matching requirement 3. The next report then takes the existing new-key path (`defects.go:513`) unchanged, with no repeat-path code and no orphan records. If keeping the record is wanted, add the repeat-path change as a row D7 with its file and line.

### The default-OFF test blast radius is not counted, and the helper does not reach it - Severity: Major
- Affected scope: §7 opening paragraph
- Simplicity rationale:
  - The drops (D1–D6) and G2 sit inside `MemStore`, and its zero value is OFF. Every store-level test that plans or dispatches a card will therefore change behaviour.
  - The `switchOn` helper is attached only to `newFakeAIM` and `newTestServer`: 129 calls in 50 test files.
  - Direct `NewMemStore(` use is 168 calls in 56 test files, and the helper does not reach it. Examples: `prflow_test.go` 13, `taskrun_test.go` 9, `dispatch_test.go` 7, `prcap_test.go` 4, `bundles_test.go` 2.
  - The design gives no number for how many existing tests change, so the size of the change cannot be computed.
- Recommendation:
  - State how many test files change.
  - Name where the helper goes for store-level tests, for example a single test-only constructor or option, rather than edits spread across about 56 files.

### The change list and its size cannot be derived - Severity: Major
- Affected scope: header "Scope", §2–§8 (README rules 3 and 4)
- Simplicity rationale:
  - There is no consolidated change list. Adding up the files the sections touch, I count 25 dashboard files:
    - 24 existing: `store.go`, `store_mem.go`, `store_arcade.go`, `templates/backoffice.html`, `main.go`, `integrations.go`, `aimanager.go`, `aimanager_admin.go`, `board.go`, `runner.go`, `autofix.go`, `apidispatch.go`, `bell_view.go`, `prflow.go`, `prcap.go`, `prrevision.go`, `api_cards.go`, `api_tasks.go`, `defects.go`, `unitdefect.go`, `automationplanner.go`, `bundles.go`, `retarget.go`, `workspace/vendors` error paths;
    - 1 new: `schema/27-aimanager-switch.sql`.
  - On top of those:
    - 3 unnamed homes: the `AISwitch` type, `aiDropLocked`, and the route handler;
    - 1 new test file plus the fixture files;
    - 5 docs pages.
  - Total: about 34 files plus the test churn above. None of this is written down.
- Recommendation: add a §-level change table, one row per file, with the arithmetic and a total.

### The PlanBundleCard "exception" overrides the operator's stated requirement - Severity: Major
- Affected scope: §5.3 "One exception to 'nothing later'"
- Simplicity rationale:
  - Requirement 3 (§1) is literal: nothing is replayed later.
  - The author decides on their own that bundles waiting while OFF get a test-planner card after ON, with no notice. That is the operator's trade-off to make, not the author's.
- Recommendation: choose one of these and present the choice to the operator as an explicit decision:
  - drop the bundle with a notice and mark it handled; or
  - keep the exception as an open question for the operator.

### The context probe key is an ad-hoc bypass of G1 - Severity: Nit
- Affected scope: §4 G1 "a request whose context carries the switch handler's probe key"
- Simplicity rationale: a magic context key that skips the guarantee is a hidden second entry point. Any code holding the key can send requests.
- Recommendation: have the handler run `Smoke` on a copy of the client with `Off == nil`. Or say outright that `GET /v1/providers` is exempt because it spends nothing; that would also keep the vendors tab working.

### aiDropLocked duplicates RaiseNotice's emit - Severity: Nit
- Affected scope: §5.2
- Simplicity rationale:
  - `RaiseNotice` (`dashboard/bell.go:39-47`) already builds the `NoticeRaised` payload.
  - A second emitter will drift from it. The §5.2 signature and lock note are also below architecture altitude.
- Recommendation: describe one locked core that both `RaiseNotice` and the drop path call, and leave the signature to the implementation.

### The "Not dropped" list is not exhaustive - Severity: Nit
- Affected scope: §5.3 "Not dropped"
- Simplicity rationale: several planners are not classified:
  - `PlanWorkflow` (`store_mem.go:2094`)
  - the QA catalog create (`qacatalog_create.go:221`)
  - `planMergedRunLocked` (`mergedrun.go:52`)
  - `planLowFix` (`reviewdefect.go:364`)

  The §5.1 rule implies an answer for each, but two engineers could disagree.
- Recommendation: list them, each with "operator", "own turn" or "QA tool" as the reason.

### Boot asymmetry is not stated - Severity: Nit
- Affected scope: §4 G4
- Simplicity rationale: with the switch saved as ON, an ai-manager outage still fails the boot (`main.go:264-266`). With it OFF, the boot succeeds. Readers will ask whether that is intended.
- Recommendation: add one sentence saying so.

### Stale anchor - Severity: Nit
- Affected scope: §5.3 D3 "`runner-off` (`api_tasks.go:161`)"
- Simplicity rationale: the `runner-off` 409 is at `dashboard/api_tasks.go:187-188`, not `:161`.
- Recommendation: fix the line.

Counts: B=0 M=6 N=5
