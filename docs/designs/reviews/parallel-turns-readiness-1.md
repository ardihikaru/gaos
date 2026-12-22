# Readiness review: parallel-turns.md (rev 1)

I checked the design against the code, the BRD, the decision log and the open-question register. Most of the code anchors I opened are right. D-145 and TC-1258 are the correct next-free values.

### The hold is keyed by task only, so a double dispatch of one card frees a live lane - Severity: Blocker
- Affected scope: §3.2 (steps 1 and 2, the second-section check, the deferred release), §10 TC-1262 and TC-1263
- Finding:
  - Step 1 counts only the product's *other* tasks. Two concurrent dispatches of the same card (a double click, or the board and the unattended pass) are therefore both admitted, and both own `holds[taskID]`.
  - The first call moves the card. The second finds "the hold is still this task's" true, fails on "no longer ready", and its deferred release deletes the live turn's hold.
  - Until `startRun` records the run, step 2 says a live task with no entry and no run "occupies the main workspace". Another planner can then take the same lane.
  - The losing call may also still be rewriting the lane or the reviewer workspace while the winner's turn runs. §3.2 claims to close that gap.
- Recommendation:
  - Refuse admission when the task itself already has a hold, and state the refusal text.
  - Give each hold a token, and release only on a token match. This also covers the late release after `superviseRun` returns an error, because `finishRun` has already released by then.
  - Add a test: N concurrent dispatches of one card start one turn, prepare once, and leave the hold in place.

### The order of lane choice, session, preparation and screening is undecided, and the parts are circular - Severity: Blocker
- Affected scope: §3.2 step 5, §4.2, §4.3, §4.4, change row 3
- Finding:
  - **Session.** `sessionForLocked` needs a `vendor` and `model` (`turns.go:102`), and returns no session when the vendor differs from the last run's. In a lane the vendor depends on the lane, and step 5 makes the lane depend on the session. The design does not say which vendor to pass. With today's `vendorForLocked` (the profile's primary provider), a retry whose last turn ran on a lane provider never resumes.
  - **Screening.** `clearFor` runs `Screen` first and prepares the reviewer workspace afterwards (`runner.go:667-688`). A `Cleared` packet cannot be changed (`egress.go:294-302`). §4.3 drops providers during preparation, and that changes `Chain`, `Vendor`, `Model`, the session and the target. Lane preparation must therefore run before the freeze and the screen, or the packet must be screened again. Neither is stated.
  - **Hand-over.** `admitLocked` returns only a workspace id. `clearFor(ctx, d, attempt)` has no parameter for it, and §4.2 needs the lane number `k`. That number cannot be parsed from an id that `workspaceID` truncated.
- Recommendation: Write the sequence as numbered steps, with function signatures:
  1. Take the last run's workspace and provider.
  2. Choose the lane.
  3. Build the chain.
  4. Prepare the lane.
  5. Compute the session against the surviving first step.
  6. Freeze the packet.
  7. Screen it.

  Say whether a packet refused by the screen may already have caused a lane write.

### Dropping the second lease check breaks BR-38 under GAOS_RUNNER=on - Severity: Major
- Affected scope: §3.1, §3.2 ("The second locked section re-checks only that the hold is still this task's")
- Finding:
  - The board route also runs under `on`. `RunOnce` moves tasks to `DISPATCHED` without taking a hold (`runner.go:571-572`), and the scheduler does not read `holds`.
  - Today the second `liveTurnLocked` check (`board.go:615`) catches a task the scheduler started while the lock was dropped. Under the design nothing does, so two turns can run in one product and one workspace.
- Recommendation: Re-run the full occupancy check in the second section, excluding this task. Also state that `admitLocked` uses N = 1 unless the mode is `manual`. Add a test with a scheduler dispatch between the two sections.

### "The desk is not blocked" contradicts the event the design emits - Severity: Major
- Affected scope: §4.5, §8 ("No new event type"), TC-1266
- Finding:
  - `fold.go:320-338` sets the desk to `BLOCKED` on every `DispatchRefused`, whatever its rule. A lane drift would leave the live desk unblocked and the replayed desk blocked. The code requires the two to agree (`runner.go:194-198`).
  - `fold.go` is not in the change list.
  - The existing reason text, "the next dispatch is refused until the Blueprint is synced (BR-39)", would also be false for a lane.
- Recommendation: Choose one: a fold exception with a named payload marker (add `fold.go` and a replay test), a different existing event, or a blocked desk. State the lane's exact reason text.

### The preferred lane step can be given another provider's model - Severity: Major
- Affected scope: §4.2
- Finding:
  - "The preferred step takes the profile's first step's models." The first step may be a non-Claude provider, while §6 makes every lane worker a Claude one.
  - `adapter_aimanager.go:262-264` records this defect as already seen. The result is `ErrModelNotOffered`, which counts as `unavailable`. The lane then silently falls back to the profile chain and the new workers do nothing.
- Recommendation: Take the models of the first Claude-family step, or leave them empty so the worker uses its default. Name the rule for recognising a Claude-family provider.

### The lane chain is undefined in three cases - Severity: Major
- Affected scope: §4.2, §4.3
- Finding:
  - **No persisted default profile.** `workspaceVendorsLocked` then falls back to `m.Vendors`, and `turn` may use the boot fallback profile or no chain. The design does not say what a lane's "profile chain" is then.
  - **"Without duplicates".** A profile may name one provider twice with different models. The design does not say whether the second step is dropped.
  - **No published Blueprint.** `blueprintGate` allows such a product today, but `prepareLane` has nothing to write. Copying the reviewer's behaviour would refuse every planner as soon as N reaches 2.
- Recommendation: State the result for each case and add them to TC-1265.

### Egress locality is wrong in both directions - Severity: Major
- Affected scope: §4.3, §4.4
- Finding:
  - Every lane turn gets `Local: false`. With `GAOS_LANE_PROVIDERS` empty, a lane uses the profile chain. A local profile under the local-only policy would therefore refuse planners that run today.
  - The Blueprint write uses "the same egress screen as the reviewer's". `screenBlueprintFiles` takes the profile's target (`workspace.go:236`). With a local profile, the files are cleared as local and then written to a remote lane worker.
- Recommendation: Use the profile's own target when no lane provider is in the chain. Otherwise use `Local: false` for both the packet and the Blueprint screen. Pass the target into `screenBlueprintFiles`, and test both cases.

### A foreign workspace on one lane provider has two stated outcomes - Severity: Major
- Affected scope: §4.3
- Finding:
  - One paragraph drops a failing provider. Another says a foreign workspace "is refused as today". Today that stops the whole sync (`workspace.go:277-280`).
  - The ownership rule, "`Lanes` names it, or the main workspace is owned", is nearly always true, because the main gate has already passed. The D-122 check would then almost never apply to a lane on a new host.
- Recommendation: Say whether a foreign workspace drops the provider or refuses the turn. Define ownership per lane and provider, or state that main ownership is accepted as proof. Say whether `GAOS_AIM_ADOPT_WORKSPACES` applies to lanes.

### The workspace table conflicts with session resumption - Severity: Major
- Affected scope: §2 table, §3.2 step 5, §11 rollback
- Finding:
  - §2 says a planner with N ≥ 2 "never" uses the main workspace, and with N = 1 uses the main one.
  - Step 5 makes the last run's workspace "the only candidate". After N is raised, a planner that last ran in main must return to main and takes the coding slot. After N is lowered to 1, a retry still runs in a lane.
- Recommendation: State the precedence in §2, or open a new session when the limit changed. Add a test for raising and for lowering the limit across a retry.

### There are no implementation phases or exit conditions - Severity: Major
- Affected scope: §8, §11
- Finding: §8 is a flat list of 16 rows. §11 describes the operator's rollout, not the build order. The dependencies are not stated: the interface method before its callers, `Packet.Chain` before `clearFor`, and register text before the count checks. Nothing says when the tree builds and passes.
- Recommendation: Split the work into phases, each with a command and expected result. For example:
  1. Admission and holds with N = 1 behaviour unchanged.
  2. Lanes on the profile chain.
  3. Lane providers.
  4. The unattended pass.
  5. Deploy files and registers.

### Rows 10 and 12 to 16 have no verification, and their values are missing - Severity: Major
- Affected scope: §8 rows 10 and 12-16, §10
- Finding:
  - The ten tests cover Go behaviour only. The boot warning has no test. The `deploy/check-stacks.sh` change does not say which assertions to add, and no TC covers it.
  - "The counts" are not given. `deploy/check-workspace.sh` pins these values: 1083 Go tests, 1248 QA cases and 143 decisions.
  - The README test count, case count and version are also checked, but row 14 lists `README.md` only for "the rule and the variables".
- Recommendation: Add a check command and expected result per row. State the new values: ten tests and ten rows give 1093 Go tests, 1258 QA cases and 144 decisions, before any cases added by this review. Name the ten test functions and the exact `check-stacks.sh` lines.

### The register amendments are incomplete - Severity: Major
- Affected scope: §4.3 ("so BR-39 is kept"), §8 rows 13 and 14
- Finding:
  - Row 13 amends only BR-38. BR-45 says a product dispatches only when *every* vendor its policy uses holds the Blueprint, and that nothing falls back silently. Dropping a lane provider with only a log line needs a stated position on that rule.
  - BR-56 repeats "one live turn per product", and D-071 clause 6 decided it.
  - The old rule also appears at `brd.html` lines 156, 329, 404, 415, 730, 860 and 1502.
  - It also appears in `pustaka/docs/architecture/graph.html:306`, which is not in the change list. `pustaka/docs/integrations/pr-agents.html:323` also matches the phrase and should be checked.
- Recommendation: List every amended rule and page. Give the text of D-145, including what it amends, and the new OQ-27 wording.

### "Review" does not include pull-request reviews - Severity: Nit
- Affected scope: §1.1, §2
- Finding: The table keys on `Kind == TaskKindReview`. Pull-request reviewer cards are implement tasks (`adapter_aimanager.go:184-186`), so they take the main slot and still wait for a coding turn. A reader of "one coding-type turn and one review" would expect otherwise.
- Recommendation: Say so under the table and in the non-goals.

### Smaller gaps in the change list and evidence - Severity: Nit
- Affected scope: §4.4, §5, §6
- Finding:
  - `Cleared.Packet()` returns `Packet.Clone()`, but row 7 does not say that `Chain` must be deep-copied there.
  - `workflowTiming` also computes idle time as lead minus AI time, clamped at 0. Overlapping turns will understate it, and §5 mentions only the total.
  - The ai-manager behaviour in §6 (a 400 for an unknown name) has no anchor and is not labelled as an assumption.
- Recommendation: Add one line for each.

**Solid:** the problem statement, the non-goals, the rejected alternatives, and the restart rule based on the persisted run workspace.

Counts: B=2 M=10 N=2
