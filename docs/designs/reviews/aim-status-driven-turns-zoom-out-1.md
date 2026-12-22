I checked the design against the code it cites. The core is sound: one `follow` loop replaces three polling paths, no new setting or event type is added, and I found no existing helper it duplicates. The problems are at the edges, where the old 660 s limit was doing work the design does not account for.

### The one-hour ceiling silently disables the light worker's rest - Severity: Major
- Affected scope: §2 "The ceiling", §3 (light worker paragraph), §4 last paragraph
- Simplicity rationale: One constant changes, but a second one depends on it.
  - `restingLocked` (`dashboard/lightworkers.go:185-189`) rests a worker until `StartedAt + lostTurnTime`, which is 35 minutes. The comment at `lightworkers.go:37-39` derives that value from "GAOS stops waiting after 660 s, the worker lets a job run for 30 minutes".
  - With a 3600 s ceiling, a turn given up at 60 minutes ended its rest at minute 35. Its place is free at once, although the turn may still run.
  - The same happens when a queued turn gets ai-manager's 5xx at minute 40 while the worker's job goes on, a case §9 admits exists.
  - This breaks D-149 clause (3). §3's "both rest the worker" is untrue for any failure after minute 35.
- Recommendation: Measure the rest from the end of the run for `gateway-failed`, for example `EndedAt` plus the worker's 30 minutes. Name the `lostTurnTime` and `restingLocked` change in §6 and add a test. Do not simply raise `lostTurnTime`, because that would over-rest every quick failure.

### An outage of over 30 seconds now fails a card that was never sent - Severity: Major
- Affected scope: §2 "The 30 s", §3 `errNothingSent`, §5 row 1, §8
- Simplicity rationale: The design proves that nothing was sent, then uses the outcome that needs a human.
  - Today `untilAnswered` rides out an ai-manager redeploy of up to 11 minutes. After this change, one of 31 seconds leaves the card FAILED, and §9 says restarting it stays manual.
  - The codebase already has the opposite convention. `prepareWait` (`dashboard/parallel.go:325-334`) and `startWait` (`lightworkers.go:246-252`) keep the card READY when the reason is not the card's.
  - §4 also puts a card back to READY for the same fact, "nothing runs".
  - §8 does not list this alternative.
- Recommendation: Either return the card to READY through the existing requeue move, with a pause so the unattended pass does not spin, or wait longer than a normal redeploy. If FAILED is deliberate, record it in §8 with the reason and get the operator's explicit choice.

### "Nothing was sent" is false on a fallback step - Severity: Major
- Affected scope: §2 table row "unreachable", §3 `errNothingSent`
- Simplicity rationale: `follow` runs once per chain step, but `errNothingSent` is treated as a fact about the whole run.
  - If step 0 ran and failed, and the gateway is unreachable for 30 s before step 1, the run ends "could not start". `closeRun` then records `run-not-started` (`dashboard/store_mem.go:1322-1323`).
  - Step 0 was sent and may have been paid for. Its attempt (`lastAtt`, `adapter_aimanager.go:316`) is dropped.
- Recommendation: Use the "not started" outcome only when no step has posted. On a later step, return the previous step's failed attempt. Add this case to TC-1319.

### Recovery treats every error as the end of the turn - Severity: Major
- Affected scope: §4 step 1 and bullet "an error"
- Simplicity rationale: "The first one that is not `404` is the turn" and "an error: end the run" merge two facts, a stored failure and a refused read.
  - A 401 on the poll, for example after a credential change that caused the restart, says nothing about whether the turn ended. `aimanager.go:172-173` states that the gateway's own 401 and a worker's look the same.
  - Today such a run is held, and a light worker rests until 35 minutes after the start (`turns.go:233-247`).
  - After the change the card is FAILED at once, and `restWorker` gives only 10 minutes (`lightworkers.go:279-280`). A manual retry can then start a second writer.
  - With a 401, the first probe (`.s7`) is also wrongly adopted as "the turn".
- Recommendation: State which answers prove an end: `200`, `404`, 410, 429 and ai-manager's own 5xx. For any other status, keep polling to the ceiling, or keep the existing `restUntil` hold. Extend TC-1325 with a 401.

### The ceiling is not the outage allowance the operator chose - Severity: Nit
- Affected scope: Status line, §2 "The ceiling", §5 rows 4 and 5
- Simplicity rationale: The operator chose "an outage of up to 1 hour". The mechanism counts from the start of `follow`, so a turn 50 minutes old tolerates 10 minutes. It also restarts with every GAOS restart, and again for each chain step.
- Recommendation: Keep the single clock, which is the simpler option, but describe it as "1 hour per step, since GAOS began following it". Confirm that wording with the operator.

### The recovery probe is under-described and its alternative is undersold - Severity: Nit
- Affected scope: §4 steps 1 and 2, §5 row 2, §8 "Storing each step's id"
- Simplicity rationale:
  - The all-`404` path makes 16 GETs, not eight, because the look is repeated.
  - The rejected option would need a write only when a fallback happens, not on every step, since step 0's id is already on the run.
  - The probe has a real justification that is missing: a refused submit leaves no record, so ids have gaps and an upward search would stop too early.
- Recommendation: Keep the probe, correct the count, and give the gap argument. Say which provider a failed fallback step is recorded under, because the run record names only the first.

### `errTurnCeiling` needs no name of its own - Severity: Nit
- Affected scope: §2 last paragraph, §3 third bullet
- Simplicity rationale: Nothing in the design branches on it; it behaves like any `ErrGatewayUnreachable`. That base text also says "no answer" (`aimanager.go:40`), which is wrong for a turn that answered `202` for an hour.
- Recommendation: Return a wrapped error with a clear sentence and drop the sentinel, or say who tests for it.

### An error before the first post is blamed on the provider - Severity: Nit
- Affected scope: §2 table, row "any other status", column "Nothing posted yet"
- Simplicity rationale: If the first GET returns ai-manager's own 5xx, the step counts as failed. The chain moves on, or a light worker rests, although neither provider was asked.
- Recommendation: Treat a 5xx before the first post like "unreachable": ask again for 30 s, then `errNothingSent`.

### The change list misses one page - Severity: Nit
- Affected scope: §6, `pustaka/docs` row
- Simplicity rationale: `pustaka/docs/integrations/overview.html:136` says "every 2 s, up to 660 s" and is not listed.
- Recommendation: Add it.

**Checks that passed**
- **Test counts:** TC-1319 to TC-1325 is seven tests, as stated. The highest ID in use is TC-1318, so the numbers are free. The amended list is six cases. The design states no file or line target.
- **Altitude:** the answer table is the architecture here, not premature detail.
- **Asking before posting:** this is justified. `errGatewayNotReached` cannot cover a proxy's bare 502.

**Limits of this review**
- I could not check the ai-manager source facts in §1, as the design itself says.
- Two repository-wide searches returned matching lines from `.claude/rules/qa-test-plan.md`. I opened no file under `.claude/`. The TC-1318 figure above comes from one of those lines.

Counts: B=0 M=4 N=5
