# Hostile design review: `parallel-turns.md` rev 2

**Strongest case against the design:** it swaps one simple, stateless exclusion (task status) for three kinds of state: in-memory holds, persisted lane records and cooldown timers. Its safety then rests on two things. The lane record must survive a restart, and every abandoned turn must be recognised. Neither holds against the code as described.

### Lane records and cooldowns are never written to the database - Severity: Blocker
- Affected scope: §4.1 ("stored inside the `workspace` JSON property … no DDL"), §4.2 ("Whatever was provisioned is recorded"), §4.4 ("The value is persisted"), §7 change list
- Finding and rationale: The JSON column exists, but nothing on the runner or dispatch path writes it.
  - `persist` writes the product record only when `r.Master != nil` (`dashboard/store_arcade.go:773-786`).
  - `finishRun`, `checkAfterTurn` and `refuseDispatch` go through `publish`, which sends `Result{Floor, NewEvents}` with no `Master`, and sends nothing when there are no events (`dashboard/store_mem.go:276-286`).
  - `dispatch` returns a result without `Master` (`dashboard/board.go:645`).
  - `dispatchPersisted` drops the result entirely on an error (`dashboard/autofix.go:311-315`). That is exactly the failed-preparation case.
  - A lane record therefore reaches the database only if some unrelated mutation later writes the same product.

  Consequences after a restart:
  1. The lane id is not in the record but the folder exists on the worker. §4.2's ownership rule then refuses it as foreign, and the lane stays unusable until the operator lists it in `GAOS_AIM_ADOPT_WORKSPACES`.
  2. `Generation` reverts, so the design points back at the retired, contaminated folder it promises is "never used again".
  3. `BusyUntil` is lost, so a lane whose turn may still be running is free.
- Recommendation: Specify the write. Name each point where a lane record changes: provisioned, failed preparation, retired, cooling. For each, say which `Result` carries `Master`, including on error returns and when there is no event. Add `store_arcade.go`, `autofix.go` (`dispatchPersisted`) and `store_mem.go` (`publish`) to the change list as needed. Add a test that reopens an `ArcadeStore` after each change.

### The abandoned-turn test misses turns that may still be running - Severity: Major
- Affected scope: §4.4, `Attempt.Abandoned`; TC-1267
- Finding and rationale: The flag is set only when a step ends with `ErrGatewayTransient` "after its submit". Three cases escape it:
  1. **Lost request.** A 404 gives `ErrRequestUnknown`, not a transient error. The code says of it "the turn may still be running" (`dashboard/adapter_aimanager.go:440-443`). In a supervised run the lane is freed at once.
  2. **Lost reply to the submit.** A submit whose connection fails returns `ErrGatewayTransient` (`dashboard/aimanager.go:194-197`), although the gateway may have accepted it. `RequestIDFor` exists because of this "lost 202" (`adapter_aimanager.go:147`). "After its submit" does not clearly include it.
  3. **Error return.** If step 1 is abandoned and step 2's submit fails with a non-transient error, `turn` returns `Attempt{}, err` (`adapter_aimanager.go:300`). `superviseRun` then builds a new `Attempt` holding only the digest (`dashboard/runner.go:178-180`), so the flag is lost. The hold is released on that error and the card goes back to `READY`.
- Recommendation: Invert the rule. A lane cools unless every submitted step ended with a definite answer. Carry the flag on the error path too. Test all three cases.

### The goal and the new BR-38 are false for the main and reviewer workspaces - Severity: Major
- Affected scope: §1 Goal, §2 rule text, §4.4 last paragraph, OQ-47
- Finding and rationale: The goal says GAOS "never starts a turn in a workspace while another turn it started there may still be running". The new BR-38 says "at most one turn is live in a workspace at any moment". §4.4 then leaves that gap open for the main workspace, where all code-changing turns run. The stated reason is that a fix would change N = 1, but it could apply only when N > 1.
- Recommendation: Apply cooling to the main and reviewer workspaces when N > 1. Otherwise narrow the goal and the BR-38 text to lanes and name the exception in both.

### A cooling lane is ignored by the limit and by the "runs alone" rule - Severity: Major
- Affected scope: §3.2 steps 3 to 5, §2 "A design review runs alone", §6 row 2
- Finding and rationale: A cooling lane "does not count toward N", and step 5 checks that same count. So a design review can start beside an abandoned full-permission turn. §2 makes reviews run alone precisely because "a folder is not a wall" between turns on one host. The same gap lets N new turns start beside the abandoned ones, which exceeds the worker's job capacity. Extra turns then queue, pass the deadline, and are abandoned in turn.
- Recommendation: Count cooling workspaces toward N and in step 5. If the lost throughput is not acceptable, say so and record the weaker guarantee in §6.

### Design reviews can starve, and the main-card wait bound is wrong - Severity: Major
- Affected scope: §2 "Waiting cards", §3.5
- Finding and rationale: A design review needs a moment with zero live turns. The unattended pass refills free places on every tick of the 15-second loop (`dashboard/autofix.go:332-348`). Under `manual`, design reviews are not in that pass, because its claim accepts only cards on the pull-request workflow (`dashboard/apidispatch.go:50`). The operator must therefore catch an instant when all N turns have ended. With overlapping turns that may not come while lane work is queued. The same filter excludes ordinary main cards, so "tries main cards before lane cards" does not help them, and "waits for at most one turn to end" is unsupported.
- Recommendation: Add a reservation. For example, a refused design review or main dispatch blocks new lane starts for that product until it runs or a timeout passes. Say where it is stored and test it.

### A Blueprint egress refusal in a lane leaves no event - Severity: Major
- Affected scope: §4.2 "A failed lane preparation is a wait", §4.3, TC-1265
- Finding and rationale: Preparation includes the Blueprint egress screen. A credential detected there is a refused dispatch, yet the design writes no `DispatchRefused` and only logs it.
  - L-5 requires "a refused dispatch with its reason" on the record (`pustaka/docs/product/decision-log.html:809`).
  - `runner.go:546-553` records this same silent refusal as a past bug.
  - A secret does not clear by itself, so the card retries forever.
  - TC-1265 also expects a local-only policy to leave the card `READY` with no event. The packet screen runs first (`runner.go:667-670`) and already refuses that card, which blocks it and writes the event.
- Recommendation: Split the outcomes. An unreachable worker is a wait. An egress refusal takes the existing `refuseDispatch` path. A foreign workspace needs a signal the operator can see, not only a log line. Correct TC-1265.

### Writing the Blueprint version onto a cleared packet is undefined - Severity: Major
- Affected scope: §3.3 (order "vendor, session, screen, prepare"), §4.2 `BlueprintVersion`
- Finding and rationale: The version is known only after preparation, and preparation follows `Screen`. By then the packet is inside `Cleared`, whose fields are private and whose accessor returns a copy. The code says "a packet mutated after clearance is a packet nothing screened" (`dashboard/egress.go:300-302`). Implementers could mutate it, rescreen it or read the version earlier, with different results.
- Recommendation: Read the version and its files once, before `Screen`, and put the version on the packet then. Pass the same files to the preparation. Keep the check at the second admission.

### The change list omits files the design changes - Severity: Major
- Affected scope: §7 phases and phase 5 register list
- Finding and rationale: `docs/designs/README.md` rule 3 requires a complete list. Missing, besides the persistence files above:
  - `dashboard/adapter.go`: `Attempt` is defined there (`adapter.go:60`) and gains `Abandoned`.
  - `dashboard/board.go` in phase 2: its error branch calls `refuseDispatch` and sets `BlockEgress` for unattended cards (`board.go:599-608`), which contradicts "a wait, not a block".
  - `pustaka/docs/product/faq.html:288-289`: says "one workspace" and "one live turn per product".
  - `pustaka/docs/product/brd.html:715`: "A product has two" workspaces becomes false.
- Recommendation: Add them, then search the documentation again for the old rule and the workspace count.

### "With N = 1 nothing changes" is not accurate - Severity: Nit
- Affected scope: §2, §3.2, §3.5, §9 step 1
- Finding and rationale: Holds also apply at N = 1. A second dispatch is refused while the first is still being prepared, and the product stays held through `checkAfterTurn`. Today the product frees when the task moves in `finishRun` (`runner.go:187-188`). The main-before-lane ordering may also reorder unattended starts.
- Recommendation: List these differences, or limit them to N > 1.

### No measure of success - Severity: Nit
- Affected scope: §9 step 3
- Finding and rationale: All three keep criteria are safety checks. None shows that cards wait less, which is the problem in §1.
- Recommendation: Add a before-and-after figure, such as the median time from `READY` to `RUNNING` for planner and PR review cards.

**Solid:**
- The token on each hold and the full second admission check close the double-start race.
- Both scheduler lease reasons are correctly located (`scheduler.go:333-337`).
- D-145, OQ-47 and TC-1258 onward are free.
- The 14 + 1 test arithmetic is right, and the 1083 and 1248 baselines match `README.md:142-144`.

I did not recount the 143 decisions. The claims about the worker and ai-manager are labelled as assumptions and cannot be checked from this repository.

Counts: B=1 M=7 N=2
