# Review: light-worker-pool.md (rev 1)

The core flow does not contain a worker that answers but refuses turns, and the design leaves BR-45 contradicted. Code paths below are under `dashboard/`. `design:N` is a line of the reviewed document.

### A worker that refuses turns is chosen again on every tick - Severity: Blocker
- Affected scope: design:91-95 (§4 table)
- Finding and rationale:
  - The table covers preparation failure, `gateway-failed`/`request-lost`, and quota. `statusError` (`aimanager.go:239-260`) also returns 409, 403/423 (`ErrWorkspaceInactive`), 400 (`ErrModelNotOffered`) and untyped errors such as 401.
  - `answered` (`adapter_aimanager.go:436-447`) does not turn these into an outcome, so `turn` returns an error. The run closes as `run-not-started` (`store_mem.go:1312`) and the card returns to `READY` (`board.go:655`).
  - No pause applies, and the idle worker still has the most free places, so §3.1 picks it again.
  - Example: `claude-x` prepares folders but answers 403 to chat. Every 15 s the unattended pass sends light cards there, using an attempt each time, while healthy workers sit idle. The daily cap does not stop this, because it counts other cards and not attempts (`apidispatch.go:60-68`).
- Recommendation: Pause the worker on any error returned by a light worker's turn. Add this to TC-1308.

### BR-45 is contradicted and not amended - Severity: Major
- Affected scope: design:135, design:141
- Finding and rationale:
  - BR-45 (`pustaka/docs/product/brd.html:1309`) says a task's vendor follows the product's vendor policy, nothing falls back to another vendor silently, and a product dispatches only when every vendor its policy uses holds the Blueprint.
  - A light worker is a provider outside that policy, and §4 moves a card between providers. The design never mentions BR-45, and D-149 amends only D-146 and BR-38.
  - After the merge, the register would forbid what the code does.
- Recommendation: Amend BR-45 in D-149 and phase 5. State the exception and where a provider change is reported.

### Cancelling the request pauses every healthy worker - Severity: Major
- Affected scope: design:93, design:97
- Finding and rationale:
  - The board passes `r.Context()` into dispatch (`handlers_board.go:78`), and preparation derives its timeout from it (`parallel.go:340`).
  - If the operator closes the tab during preparation, that call fails. Each later worker then fails at once, and each gets a 10-minute pause.
  - `do` replaces the cause with `ErrGatewayTransient` (`aimanager.go:196`), so `errors.Is(err, context.Canceled)` cannot detect it.
  - A short ai-manager outage has the same effect, because every worker is reached through that one gateway.
- Recommendation: Prepare under `context.WithoutCancel`, or check the parent `ctx.Err()` and stop without pausing. Say how a gateway outage is told apart from a worker outage.

### The 10-minute pause is really 35 minutes - Severity: Major
- Affected scope: design:52, design:94
- Finding and rationale:
  - `gateway-failed` pauses a worker for 10 minutes, but the same run holds its place until 35 minutes after it started.
  - A worker with one place that fails in its first minute is therefore out for about 34 minutes.
  - `gateway-failed` also covers a refused submit and a single failed poll (`adapter_aimanager.go:296`, `:416`). A gateway restart can therefore take the place of every light turn in flight, leaving the profile's default single place.
- Recommendation: Count a loose turn only when the submit was accepted. State the real outage in the table and test the combined effect.

### `profile=0` strands an answered card - Severity: Major
- Affected scope: design:29, design:85
- Finding and rationale:
  - A card whose session is in a profile run workspace "takes a `profile` place; if none is free it waits". With `profile=0`, none is ever free.
  - Example: a planner asks a question on the profile, the operator then sets `profile=0`, and answers. The card is refused on every tick until the question expires, up to 30 days, although light workers are free.
- Recommendation: With `profile=0`, open a new session on a light worker with the answer in the packet, as §3.4 does for a full worker. Add the case to TC-1307.

### The `Local` guard misses deployments with no stored profile - Severity: Major
- Affected scope: design:12, design:31, design:34
- Finding and rationale:
  - The guard cites `aiprofiles.go:474`, the branch for a stored profile. With none stored, `egressTargetLocked` returns `s.target` (`aiprofiles.go:476`). `main.go:288-296` supports this case, with an environment fallback that carries `Local`.
  - An implementer who checks `prof.Local` leaves the pool on. For a local-only product, `Screen` passes on the local target (`egress.go:567`) and the packet then goes to a remote worker.
  - The "provider is in the chain" check has the same gap, because the providers then come from the product's vendor policy (`aiprofiles.go:467`).
- Recommendation: Define the guard on `egressTargetLocked().Local` and the overlap check on `workspaceVendorsLocked`. Test both without a stored profile.

### The result when nothing is left is contradictory, and one case pauses the pool - Severity: Major
- Affected scope: design:97, design:99
- Finding and rationale:
  - Line 97 returns the last `prepareWait` when nothing is left. Line 99 first says `apiAutoPass` sees one when "no place was left" on the profile, then says that case returns the §3.1 refusal. If one worker is off and the profile is full, two engineers could return different errors.
  - The remaining `prepareWait` also does harm. If the light workers are full and the profile cannot be prepared, `apidispatch.go:147-148` keeps the product's light cards out for 10 minutes. A worker that frees up a minute later stays unused.
- Recommendation: Give a table of outcomes. Return `prepareWait` only when no light worker is merely full, or pause the profile as a candidate instead of the product.

### Quota and power-off still leave an error for the operator - Severity: Major
- Affected scope: design:20, design:22, design:95
- Finding and rationale:
  - The goal says a worker that is off or out of quota "is passed over", and that "off" is not an error to clear.
  - On quota, `finishRun` first marks the task `FAILED`, sets the desk to `BLOCKED` and emits a failed `RunExited` (`runner.go:286`, `:344-354`). Only then does the card return to `READY`. The table shows only that last step.
  - A worker switched off during a turn needs a manual retry, although such machines go off daily.
- Recommendation: Say what happens to the desk and events for a light worker's quota error. Narrow the goal to workers found off before the turn starts.

### Boot recovery does what §4 says it avoids - Severity: Major
- Affected scope: design:94, design:103
- Finding and rationale:
  - The design says `request-lost` ends in `FAILED` and waits for a click, because a review could post twice.
  - After a GAOS restart, `collectTurn` instead returns the card to `READY` once the 660 s deadline has passed (`turns.go:226-249`).
  - Example: a review's request is lost across a restart. The unattended pass starts it on another worker while the first job may still run, up to the 30 minutes the design assumes. Both can finish the review. No pause is specified for this path either.
- Recommendation: Describe the recovery path. Either hold light-worker runs until the loose-turn window ends, or list the duplicate as an accepted risk.

### Preparation time is understated - Severity: Nit
- Affected scope: design:30, design:97
- Finding and rationale: The text gives three workers and one minute, but eight are allowed. The worst case is 8 × 20 s plus 60 s for the profile, or 220 s inside one board request or one serial unattended pass.
- Recommendation: Set one total budget for a start.

### A rollout criterion cannot be measured - Severity: Nit
- Affected scope: design:163
- Finding and rationale: "No card failed that would have passed on the profile" cannot be observed. No measure shows that light cards start sooner.
- Recommendation: Use the number of `gateway-failed` runs per worker and the median time from `READY` to `RUNNING`, as the parallel design does.

**Solid:** choosing under the same lock as `beginStartLocked` prevents two starts taking one place. Forks do turn the pool off (`parallel.go:74`). The Go test and case baselines (1126 and 1292) match `README.md:142-144`, and TC-1302 is the next free number. The rejected alternatives are real.

Counts: B=1 M=8 N=2
