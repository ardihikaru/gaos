I reviewed rev 3 against the code. Paths are relative to the repository root; bare names are in `dashboard/`, and "design" is `docs/designs/light-worker-pool.md`.

### An unreachable gateway during a turn takes the 35-minute path, not the "none" row - Severity: Blocker
- Affected scope: §4 design:86, 91, 96-99; TC-1312 (design:174)
- Finding and rationale: `errGatewayUnreachable` wraps `ErrGatewayTransient`.
  - `answered` (`adapter_aimanager.go:444-445`) turns every such error into a `gateway-failed` Attempt. `turn` then returns it with a nil error (`:338-340`, `:416-417`).
  - `superviseRun` therefore never sees an error. The card goes to `FAILED` (`runner.go:286-287`), and the computed rest idles the whole worker for 35 minutes.
  - TC-1312 demands "no rest, card `READY`" through `do`. One refused connection thus blames a healthy worker, which is the round-2 Blocker again.
  - Submit and poll also need different answers. A refused poll follows an accepted turn that may still be running, so "no rest, `READY`" there risks a duplicate review.
  - A 5xx on submit has the same conflict: TC-1308 says 10 minutes, the computed rule says 35.
- Recommendation: State outcomes separately for submit and poll. On submit, return `errGatewayUnreachable` as an error before `answered`. On poll, keep polling to the deadline or treat the turn as lost. Fix TC-1308 and TC-1312 to match.

### The result of a refused start is undefined, and today's default blocks the card - Severity: Major
- Affected scope: §3.3 design:70; §4 design:86, 107
- Finding and rationale: The design bans `prepareWait` while the pool is on but names no replacement.
  - In `dispatch`, any other `clearFor` error reaches `refuseDispatch` (`board.go:604-613`). That moves the card to `BLOCKED`, blocks the desk and, on unattended starts, sets `BlockEgress`. `apiAutoPass` then skips the card for good (`apidispatch.go:134`).
  - One engineer will add a new error type; another will return `reject(...)` and strand cards.
  - "What failed rests by itself" is also false for the first row. With the gateway down nothing rests and the product is not paused, so every ready light card retries on every tick. Today's 10-minute pause (`apidispatch.go:147-148`) is lost.
- Recommendation: Name the error type, state that the card stays `READY` with the desk unchanged, and keep the product pause for first-row errors.

### `restWorker` cannot see the errors it must classify - Severity: Major
- Affected scope: §4 table, design:84-89
- Finding and rationale: Three places lose the type.
  - `prepareRunWorkspace` flattens the cause with `%v` into `prepareWait`, which has no `Unwrap` (`parallel.go:323-326`, `:370`). A foreign workspace, wrong digest, quota or `errAIMOff` would all fall to the 10-minute default.
  - "No admin key" is an untyped `fmt.Errorf` (`aimanager_admin.go:53`).
  - "No gateway client" is a bare `ErrGatewayTransient` (`adapter_aimanager.go:69-70`), the same value as a worker 5xx.
- Recommendation: Specify the wrapped cause and add sentinels for the no-client and no-key cases.

### A silently dropped gateway connection rests every worker - Severity: Major
- Affected scope: §4 design:99, 105
- Finding and rationale: The gateway counts as unreachable only if the call's context has not expired. Each worker gets 20 seconds, while the HTTP client timeout is 30 seconds (`aimanager.go:157`). If packets to the gateway are dropped, the 20-second context always expires first. Each worker tried rests 10 minutes, then the profile does too. The justification covers only a gateway that "accepts the connection", which did not happen here.
- Recommendation: Record whether a connection was obtained (for example with `httptrace.GotConn`), or give the dial a timeout shorter than 20 seconds. Add this case to TC-1312.

### "Latest run" lets a healthy turn hide a lost one - Severity: Major
- Affected scope: §4 design:91; TC-1306
- Finding and rationale: On a two-place worker, run A starts at 10:00 and is lost at 10:11. Run B starts at 10:05 and ends normally at 10:08. By start time or attempt order B is the latest run, so the worker does not rest while A's job may still occupy it. By end time A is the latest. Two engineers will differ, and TC-1306 does not include a second, newer run.
- Recommendation: Rest while any run on the worker with either signature started less than 35 minutes ago. Add the two-run case.

### The stranger rule misses the merge path - Severity: Major
- Affected scope: §5 design:123; TC-1314
- Finding and rationale: "No card is opened" is not true.
  - The event reader applies the fork and association gates only to `prTypeOpened` (`prflow.go:631-650`). A merged event goes straight to `PlanPullRequestCards` (`:656`).
  - That call can plan a `pr-reviewer` "Review at merge" card (`:248-251`), and the merged diff is then fetched for it (`:678-679`). This is a light card, so an unknown author's or fork's diff can reach a light worker.
- Recommendation: Apply the same gate to `mergedPR` before planning the merge review, and test it.

### Phase 3 omits files its text requires - Severity: Major
- Affected scope: §7 design:150
- Finding and rationale:
  - `bundles.go` is missing. The planner's own gate has a separate source-repository test that accepts an empty name (`bundles.go:397-398`). Changing only `prflow.go` leaves "a test planner is not given the title or notes" unmet for an empty source repository.
  - `store_mem.go` is listed only for the rest map. The run's provider is overwritten in `closeRun` (`store_mem.go:1295-1296`). A recovered turn takes that value from the reply (`adapter_aimanager.go:463`), and the recovery packet has no `Worker` (`turns.go:208`), so the adapter cannot enforce "does not overwrite it".
- Recommendation: Add both files, and state how `closeRun` recognises a light worker's run after a restart or after the worker left the setting.

### Verified without defects
- §3.2's double check matches `dispatch`'s two locked sections.
- The restart-safe place count holds, because `startRun` and the `starting` deletion share one lock (`runner.go:138-157`).
- The 13 listed cases (12 Go, 1 shell) match the stated increments, and TC-1302 follows the last registered TC-1301.

Counts: B=1 M=6 N=0
