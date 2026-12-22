I read the design against the code at its anchors. The direction is right: a pool separate from the ordered profile chain, reuse of `starting`, `prepareRunWorkspace` and `TaskRunRecord.Provider`, and no new schema or screen. The arithmetic holds:
- **Go tests:** 1101 in `dashboard/` + 25 in `pustaka/` = 1126, and +8 = 1134.
- **Cases:** 1292 + 9 = 1301.
- **Decisions:** 147 + 1 = 148.

### Errors outside the table retry on the same worker forever - Severity: Major
- Affected scope: §4 table, §3.1 rule 1
- Simplicity rationale: Only preparation failures, two signatures and quota cause a pause. Any other submit or poll error (403/423 `ErrWorkspaceInactive`, `ErrModelNotOffered`, other 4xx; `aimanager.go:246-260`) makes `Dispatch` return an error, and `board.go:653-655` puts the card back to `READY`. The worker is then unpaused and has its place free, so it can be chosen again. The unattended pass repeats this on each tick, with a new folder and attempt each time. The daily cap does not stop it, because `apiClaimLocked` counts other tasks, not attempts (`apidispatch.go:60-67`). This breaks the goal of passing over a worker that does not work.
- Recommendation: Use one default rule: any error returned by a light worker's turn pauses that worker for 10 minutes. Quota is the only exception, at 60. Add the case to TC-1308.

### The loose-turn count and the 10-minute pause overlap - Severity: Major
- Affected scope: §3.1 "loose turns", §4 row 2, TC-1306
- Simplicity rationale: Two mechanisms with different clocks handle one event. On a worker with one place, the 35-minute loose turn makes the 10-minute pause meaningless. A submit that never reached the worker also ends `gateway-failed` (`adapter_aimanager.go:444`), so it holds a place for 35 minutes with no job behind it. The parallel design removed this kind of state on purpose (its §0).
- Recommendation: Keep one rule, derived from the runs: a worker whose run ended with either signature is not a candidate until 35 minutes after that run started. It survives a restart and needs no per-place count. The cost is the remaining places of a multi-place worker, and the profile covers that. If that cost is too high, say so and drop the pause for this row.

### A gateway outage is blamed on every worker - Severity: Major
- Affected scope: §4, "Choosing again"
- Simplicity rationale: All workers sit behind one gateway. An unreachable gateway gives the same `ErrGatewayTransient` as a failed worker (`aimanager.go:196`, `:255`). One short outage therefore pauses every worker the start tries, and each live turn that fails adds a loose turn. When the gateway returns, light cards go to the profile, the 3 GB host this design is meant to relieve.
- Recommendation: Separate "gateway unreachable" (no HTTP answer) from "the gateway answered that the worker failed". The first ends the start with a `prepareWait` and pauses no worker. Add a test.

### The worker is decided twice, and a resume can block itself - Severity: Major
- Affected scope: §3.2, §3.4
- Simplicity rationale: §3.2 stores the choice in `starting[taskID].worker` for `placeLocked` to read. §3.4 has `placeLocked` call `resumeWorkerLocked` again, which asks whether the worker "has a free place". By then the card's own `starting` entry counts as a used place (§3.1). On a one-place worker the second call finds it full and drops the session, so every answer there would lose its conversation. A pause between the two calls can also change the result.
- Recommendation: Decide once under the first lock. Store both the worker and whether it resumes in `start`; `clearOnce` and `placeLocked` only read them. "Choosing again" overwrites the entry. Then "they cannot disagree" is true by construction.

### `profile=0` can strand an answered card - Severity: Major
- Affected scope: §2 (`profile` from 0), §3.4 last sentence
- Simplicity rationale: A card whose session is in a profile run workspace "takes a `profile` place; if none is free it waits". With `profile=0` none is ever free. An operator who sets 0 for the isolation benefit in §6 leaves such cards `READY` until the question expires.
- Recommendation: Apply the light-worker rule here too: if no place can be had, start a new session wherever §3.1 says, with the answer in the packet. That is one rule instead of two. Add the case to TC-1307.

### After a restart, a lost turn does start again by itself - Severity: Major
- Affected scope: §4 row 2 and last paragraph
- Simplicity rationale: The text says a lost turn waits for the operator, because "a review that posts twice is worse". For a turn recovered at boot, `collectTurn` moves the card to `READY` once `TurnDeadline` (660 s) has passed (`turns.go:226-246`), and the unattended pass can then start it. With this pool the second turn goes to another machine while the first may run for 30 minutes. The behaviour exists today, but the statement is false.
- Recommendation: State the exception and accept it in §6, or hold a light worker's card for the same 35 minutes. Do not add a new mechanism.

### The rejected availability check is not fairly stated - Severity: Nit
- Affected scope: §11, third alternative; §4 "at most a minute"
- Simplicity rationale: "One more request per start" ignores the existing 60-second cache of provider availability (`VendorInfo`, `vendors.go:307-341`). The stated cost covers three workers. With the allowed eight, one start may take 160 s plus the profile's 60 s, while the operator's click waits.
- Recommendation: Either use the cached flag as a hint to skip workers, or reject it for a checked reason, such as the flag not reflecting a machine that is off. State the eight-worker cost, or lower the maximum.

### The worker's default model replaces the profile's tier silently - Severity: Nit
- Affected scope: §3.3, §6
- Simplicity rationale: The model that reviews a pull request now depends on which machine is free. No model setting is needed now, but this is a consequence the operator should accept knowingly.
- Recommendation: Add a risk row, and a rollout check that each worker's default model is good enough for reviews.

Counts: B=0 M=6 N=2
