# Hostile design review: `docs/designs/parallel-turns.md` (rev 1)

**Verdict: not ready to approve.** The limit and the lane table are sound in outline. Three parts fail against the code: the order of steps before a lane turn, the lane drift event, and the claim that a lane stays occupied while its turn is live.

**Strongest counter-argument.** The design says the folder needs protection, not the product. But GAOS only knows a folder is free when the task moves, and a task can move while its turn is still running. BR-38's product-wide limit hides much of that today. Lanes, retried preferred providers and an unattended pass that starts N cards make it routine.

### Lane choice, chain, session, screen and preparation have a circular order - Severity: Blocker
- Affected scope: §3.2 step 5, §4.2, §4.3, §4.4
- Finding and rationale: The steps depend on each other, and the document gives no order.
  - `sessionForLocked` needs the vendor and model (`dashboard/turns.go:102`). These come from the lane's first step, so from the lane. Step 5 picks the lane from that function's result.
  - `clearFor` picks the session before `Screen`, and prepares the workspace after it (`dashboard/runner.go:662`, `:667`, `:685`). `prepareLane` can then drop the first provider, which changes the vendor, model and egress target already used.
  - §4.4 says the existing rule then opens a new session. That rule has already run. `turn` sends the session to step 0 whatever its provider is (`dashboard/adapter_aimanager.go:282`), so a session can go to a worker that never opened it.
  - Step 5 also contradicts §2. A planner whose last run was in the main workspace (limit raised from 1 to 2) must resume there, but §2 says "never the main workspace".
- Recommendation: Write one numbered sequence, for example:
  1. Choose the lane from the latest run's workspace and provider.
  2. Screen the Blueprint.
  3. Prepare the lane.
  4. Fix the final chain.
  5. Choose the session against its first step.
  6. Screen the packet with that target.

  Say what happens to a session that lives in the main workspace. Add tests for a dropped provider with a live session, and for a limit raised between attempts.

### Lane drift cannot use `DispatchRefused` and leave the desk unblocked - Severity: Blocker
- Affected scope: §4.5, test 1266, §8 ("No new event type")
- Finding and rationale: The fold sets the desk to blocked on every `DispatchRefused`, whatever its rule (`dashboard/fold.go:320-338`). The live desk would be unblocked and the replayed desk blocked. The code requires the two to agree (`dashboard/runner.go:197-199`). `fold.go` is not in the change list. The event also says a dispatch was refused when none was.
- Recommendation: Choose one:
  - make the fold skip the desk change for a lane-specific rule, add `fold.go` to §8 and test live against replay; or
  - record the drift on the lane and in the desk log, with no `DispatchRefused`.

### A lane can be freed while its turn is still running - Severity: Blocker
- Affected scope: §1 Goal, §2, §3.2, §3.3, §4.2
- Finding and rationale: The goal is "no two live turns in one workspace". Two existing paths break it, and lanes make both more likely.
  - **Restart during a fallback step.** Step `k > 0` runs under `<base>.s<k>` (`adapter_aimanager.go:253-256`), but the run records only the base id before the turn (`runner.go:127`, `:143`). `Resume` polls that base id (`adapter_aimanager.go:386-394`). It finds the failed first step and finishes the task while `.s1` still runs in the lane. §3.3's claim that the lane "stays occupied" is false here.
  - **Deadline.** `pollWith` gives up after its deadline and returns a transient error (`adapter_aimanager.go:426-428`). `turn` then moves to the next provider (`:302-309`). ai-manager cannot cancel a turn (`:51`), so the first one may still run in that lane when the lane is reused.
- Recommendation: Persist the current step's request id before each submit, and recover by it. After a deadline or a lost request, hold the lane on that provider until the turn must have ended. Otherwise state the residual risk and weaken the goal. Test a restart during step 1.

### The lane is released before its drift check - Severity: Major
- Affected scope: §3.2 (release in `finishRun`), §4.5
- Finding and rationale: `superviseRun` calls `finishRun`, then `checkAfterTurn` (`runner.go:187-188`), which makes a network call. `collectTurn` does the same (`turns.go:252-253`). In that gap another planner can take the lane and `prepareLane` can rewrite it. The rewrite erases a changed `CLAUDE.md` before the digest is read, or a newer Blueprint looks like drift by the old run. This removes the attribution that §1.2 says must be protected.
- Recommendation: Keep the hold until `checkAfterTurn` returns, on both paths, and count it in `admitLocked`. Test a dispatch that arrives between the two calls.

### The pinned Blueprint version may not be the one in the lane - Severity: Major
- Affected scope: §4.3 ("so BR-39 is kept")
- Finding and rationale: The run's version is read from the product gate later, in `superviseRun` (`runner.go:139`), not from what `prepareLane` wrote.
  - If a new version is published and synced in between, the run pins the new one while the lane holds the old one.
  - If it is published but not synced, the pin is 0 (`workspace.go:506`) and `checkAfterTurn` skips the check (`workspace.go:661`).
- Recommendation: Carry the prepared version on the packet and record that. Refuse if it is no longer the latest at the second lock.

### The egress target is wrong for some lane configurations - Severity: Major
- Affected scope: §4.3, §4.4
- Finding and rationale:
  - `Local: false` is justified by "a lane provider is remote". With `GAOS_LANE_PROVIDERS` empty, a lane uses the profile chain, which may be local (`aiprofiles.go:474`). A local-only instance would then refuse every planner at N ≥ 2 (`egress.go:560`).
  - The Blueprint gets "the same egress screen as the reviewer's". That screen uses the profile's target (`workspace.go:236`). With a local profile and remote lane providers, it can pass files that are then written to a remote host, against BR-32.
- Recommendation: Use the profile's locality when no lane provider is set, and false when any remote lane provider is in the chain. Pass that target to the Blueprint screen, and screen before any write. Test both cases.

### "`dispatch` does not read the desk state" misses the drift release - Severity: Major
- Affected scope: §5 (desk state row), §4.3
- Finding and rationale: `releaseDriftLocked` frees blocked tasks only when the desk's single `BlockReason` contains "(BR-39)" (`workspace.go:518`). With parallel turns, another card's refusal can overwrite that reason (`runner.go:710-711`), and the drift-blocked cards then stay blocked after a sync. A failed lane preparation also goes through `refuseDispatch`, which blocks the task and the desk. A Blueprint sync does not touch lanes, so the design names no recovery for a temporary worker outage.
- Recommendation: Store the block reason per task and release by it. For a failed lane preparation, leave the card `READY` with the reason and a retry limit. Test two cards blocked for different reasons.

### N = 2 does not fix the stated problem for reviews - Severity: Major
- Affected scope: §1.1, §2, §3.4, §11
- Finding and rationale: §1 complains that "a review waits for both" planners. At the starting limit of 2, two planners use the whole limit, so a review or a coding card still waits. The unattended pass will fill both places. Also, pull-request reviewers are implement tasks (`adapter_aimanager.go:184-186`), so §2's table puts them in the main slot, where they still wait for coding cards. The document does not say so.
- Recommendation: Reserve one place for non-planner cards when N ≥ 2, or state that N = 2 only speeds up planners. Name the pull-request reviewer's row in the table.

### Lane preparation can stall the unattended loop - Severity: Major
- Affected scope: §3.4, §4.3
- Finding and rationale: `dispatch` prepares the workspace before it returns, and the unattended pass calls it one card at a time (`apidispatch.go:115-133`) on the shared auto-fix loop (`autofix.go:333-346`). With more than four providers, one dead batch adds 20 seconds to the next, per card, and up to N cards start per pass. An operator's board request waits in the same way.
- Recommendation: Set one total time limit per preparation. Skip a provider that failed recently. State the worst-case delay for a board move and for a pass.

### No risks section and no success measure - Severity: Major
- Affected scope: whole document, §11
- Finding and rationale: Accepted risks are scattered: leftover files in lanes, shared worker capacity, and a limit GAOS does not check against capacity. The rollout says only "watch the worker host's memory for a day". Nothing says when to raise the limit or roll back.
- Recommendation: Add a risks table with an owner and a mitigation for each. Set measurable gates, such as planner wait time, deadline failures, lane drift count and a memory ceiling.

### Rollback covers the variable but not the binary - Severity: Major
- Affected scope: §4.1 ("An older binary ignores the field"), §11
- Finding and rationale: An older binary decodes the workspace record into a struct without `Lanes` and writes that struct back (`store_arcade.go:1021`, `:1812`), so the lane records are lost. If a lane turn is live during the downgrade, its drift is charged to the main workspace (`workspace.go:690`) and can hold the product.
- Recommendation: Require an empty limit and no live lane turns before a downgrade, and say that the lane records are lost.

### Idle time becomes wrong, not only the total - Severity: Nit
- Affected scope: §5 (`workflowTiming` row)
- Finding and rationale: Idle time is lead time minus summed AI time, with a floor of zero (`timing.go:348`). Overlapping turns therefore understate idle time.
- Recommendation: Compute a real union of the intervals, or label the figure as turn time and drop idle when turns overlap.

### `Packet.Clone` must copy the new chain - Severity: Nit
- Affected scope: §4.4, §8 row 7
- Finding and rationale: `Packet.Clone` copies its slices one by one (`egress.go:120-129`). A new `Chain` slice would be shared with the cleared packet.
- Recommendation: Add the deep copy, including `FallbackOn`, to row 7.

### Small reference errors - Severity: Nit
- Affected scope: Terms, §1.5, §8 row 9
- Finding and rationale: `superviseRun` is at `runner.go:108`, not 110. `blueprintGate` has no line number (it is `workspace.go:479`). The comment at `autofix.go:456` states the old BR-38 rule, but `autofix.go` is not in the change list.
- Recommendation: Correct the two references and add the file.

**Checked and sound**
- The two `liveTurnLocked` call sites, and the gap between them that lets two dispatches both prepare the reviewer workspace.
- The unattended pass's `break`.
- The fallthrough to the main record in `checkAfterTurn`.
- TC-1257 as the highest test number in use, the count of ten tests, and D-145 as the next decision number.
- No schema change is needed for `Lanes`.

**Not checked:** the ai-manager behaviour in §6 and the worker capacities in §7, which are outside this repository.

Counts: B=3 M=8 N=3
