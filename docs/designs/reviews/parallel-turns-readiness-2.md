I checked revision 2 against the code. Two blockers would break the feature or its stated goal.

### Nothing persists the lane record, so every lane becomes "foreign" after a restart - Severity: Blocker
- Affected scope: §4.1 ("stored inside the `workspace` JSON property"), §4.2 (ownership, "recorded even when the preparation then fails"), §4.4 ("The value is persisted"), §7 phase 2
- Finding:
  - `writeMaster` is reached only when `Result.Master` is set (`dashboard/store_arcade.go:773-783`) or on the first seed.
  - The runner's writes go through `publish`, which sends only `Floor` and `NewEvents` (`store_mem.go:284`). `dispatch` returns a result with no `Master`, and `dispatchPersisted` writes nothing when the dispatch returns an error (`autofix.go:311-315`).
  - So the lane id, `Generation` and `BusyUntil` reach the database only if some unrelated mutation later writes that product's master.
  - After a restart the record can be missing. §4.2 then uses the refusing sync, which finds the existing folder and returns `errForeignWorkspace`. The lane waits until an operator lists its id.
  - A lost `Generation` also points back to the contaminated folder, and a lost `BusyUntil` frees a lane that should be cooling.
  - `store_arcade.go` is not in the change list.
- Recommendation:
  - Specify the write path, for example a `publish` variant that carries `Result.Master`.
  - Name each call site: after preparation (success and failure), in the section that ends the run, and on retirement.
  - Add the files to phase 2.
  - Add an ArcadeStore reopen test that asserts the id, `Generation` and `BusyUntil` survive.

### `Abandoned` misses cases where a turn may still run - Severity: Blocker
- Affected scope: §4.4, §1 Goal, TC-1267
- Finding: the flag is set only when a step "ended with `ErrGatewayTransient` after its submit". Three paths escape it, and each frees the lane at once:
  - **Unknown request (404).** It ends as `SigRequestLost` from `ErrRequestUnknown`, not `ErrGatewayTransient`. The code says "the turn may still be running" (`adapter_aimanager.go:440-443`).
  - **Lost submit reply.** `Submit` itself returns `ErrGatewayTransient` when the connection drops (`aimanager.go:194-197`), though the gateway may have accepted the turn. The chain then moves on or ends the attempt.
  - **Error return.** If step 0 is abandoned and step 1's submit fails with an error that `answered` does not convert (such as 429), `turn` returns `Attempt{}, err` (`adapter_aimanager.go:300`). `superviseRun` then builds a fresh `Attempt` (`runner.go:179`), so the flag is lost.
- Recommendation:
  - Define `Abandoned` as any submit whose outcome is ambiguous, or any accepted request with no terminal reply. Include 404.
  - State how the flag survives the error return.
  - Name both sections that end a run (`finishRun` and `collectTurn`, `turns.go:236`), and say how `finishRun` knows a turn was adopted.
  - Extend TC-1267 to all three paths.

### The pinned version has no defined route onto an immutable packet - Severity: Major
- Affected scope: §4.2, last bullet
- Finding:
  - Preparation runs after `Screen`, but `Cleared` is immutable. `Packet()` returns a copy, and a test forbids building a populated `Cleared` outside `egress.go` (`egress_test.go:298`). The design does not say how the version gets on.
  - "The run pins that, not a later read" does not say what main, reviewer, repository and `GAOS_RUNNER=on` turns pin. If the field is unset there, they pin 0, and `checkAfterTurn` then skips the drift check (`workspace.go:661`).
  - Zero also means "no Blueprint" for a lane, so unset and zero look the same.
- Recommendation: name the mechanism, such as a `Cleared` method in `egress.go` that sets only this non-digest field. Give the pin source for each workspace kind, and separate "unset" from version 0.

### The session comparison can drop every main-workspace session - Severity: Major
- Affected scope: §3.3
- Finding:
  - A main-workspace run records `Workspace` as `""`, because `freezePacketFor` sets an id only for reviews (`store_mem.go:1490`, `runner.go:144`).
  - §3.3 compares the held workspace with the latest run's and does not repeat §3.2's "empty means main" rule. If the hold carries the derived id, every retry opens a new session, even at N = 1.
  - The scheduler path under `on` (`runner.go:545`) calls `clearFor` with no hold, and the design does not say what it passes.
- Recommendation: define one normalising function and use it in §3.2 and §3.3. State the hold's value for main cards, for adapters without a workspace, and for the `on` path. Add an N = 1 resume test.

### Holds change N = 1 behaviour, which the design says is unchanged - Severity: Major
- Affected scope: §2 ("With N = 1 nothing changes"), §3.2, §7 phase 1, §9 step 1
- Finding:
  - Today the product is free once `finishRun` moves the task. Now the hold lasts until `checkAfterTurn` returns, up to 30 seconds later.
  - During that time another card is refused as "already has a live turn" by a finished task. A retry of the same card gets "is already being started".
  - Existing tests that dispatch as soon as a run exits may become flaky.
- Recommendation: either release at the task move when N = 1, or state the change and drop the "nothing changes" claims. Add refusal text for a hold that is only in its after-turn check.

### The change list is not a usable write allowlist - Severity: Major
- Affected scope: §7 table, §8
- Finding:
  - `dashboard/adapter.go` is missing, although `Attempt` is declared there (`adapter.go:60`) and gains `Abandoned`.
  - `store_arcade.go` is missing (first blocker).
  - No Go test file is named for the 14 new tests.
  - `clearFor` gains a parameter, which breaks direct callers in `designgate_test.go:260`, `questions_test.go:131,176` and `reviewer_workspace_test.go:72,133,160,219`. None are listed. `instanceguard_test.go:75` also breaks if `prepareReviewWorkspace` is renamed.
- Recommendation: list every production and test path per phase, including the file that holds each new TC.

### Phase 1 depends on types that phase 2 creates - Severity: Major
- Affected scope: §7 phases 1 and 2, §3.2 steps 3 and 6
- Finding: phase 1 implements §3.1 and §3.2, including lane choice and cooling. `LaneWorkspaceFor`, `Lanes` and `BusyUntil` arrive in phase 2. The design does not say what `admitLocked` does in phase 1 when the limit is above 1. An implementer could stub it, clamp N, or admit two turns into one folder.
- Recommendation: clamp `parallelLimit` to 1 until phase 2, or move the lane id and record into phase 1. State which steps of `admitLocked` each phase delivers.

### No signal separates "wait" from "refuse" - Severity: Major
- Affected scope: §4.2 ("a wait, not a block"), §3.5
- Finding:
  - `clearFor` returns one error kind. `dispatch` answers any error with `refuseDispatch`, and for `MoveAPI` also sets `BlockEgress` (`board.go:599-607`).
  - `apiAutoPass` sees only `ErrRejected`, yet it must end the product's pass on a failed lane preparation and continue on other refusals.
  - The design names no error type for this. It also does not say whether a version change at the second admission ends the pass.
- Recommendation: define a named error that satisfies `ErrRejected`. State how `dispatch` and `apiAutoPass` each handle it, and which conditions return it.

### Lane retirement does not define the state it needs - Severity: Major
- Affected scope: §4.1 `Lane`, §4.3
- Finding:
  - The next generation's event must say `replaces <old id>: <reason>`, but `Lane` has no field for the reason. The event may be written much later or after a restart.
  - The design does not say whether retirement clears the old `ID`, the vendor digests, or `BusyUntil`. An abandoned turn that also drifted would leave a new, empty folder cooling, or not, depending on the implementer.
- Recommendation: add the reason field and list the exact value of every `Lane` field after retirement, including `BusyUntil`. Assert them in TC-1266.

### Phase commands do not run what the tests claim - Severity: Nit
- Affected scope: §7 exit condition, TC-1263
- Finding: TC-1263 needs `-race`, but the phase command is plain `go test ./...`. Phase 5's `pustaka check` is not given as a runnable command with an expected result.
- Recommendation: add the exact `-race` command to phase 2, and the full commands with expected results to phase 5.

### The limit's parsing is not fully defined - Severity: Nit
- Affected scope: §3.1
- Finding: the design does not cover a product listed twice, or an entry without `=`.
- Recommendation: state both results and add them to TC-1258.

**Solid sections:**
- **Identifiers:** they follow from the current registers. The highest existing ids are TC-1257, D-144 and OQ-46.
- **Counts:** 1083 + 14, 1248 + 15 and 143 + 1 are correct.
- **Scheduler change (§3.4):** it stays pure and is decidable.
- **Replay (§4.3):** the `WorkspaceProvisioned` claim matches `fold.go:445`.

Counts: B=2 M=7 N=2
