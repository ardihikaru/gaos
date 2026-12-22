# Review: `docs/designs/parallel-turns.md` (rev 3)

**Strongest case against the design:** its safety rests on two things. One is a lane record that is always written correctly. The other is a turn that always runs in the folder that was prepared for it. As specified, neither holds. The new write path can also revert unrelated product data.

### `publishMaster` can overwrite newer product data with an older copy - Severity: Blocker
- **Affected scope:** §4.1 "Writing it"
- **Finding and rationale:**
  - `publishMaster` is specified as being "beside `publish`". `publish` captures its data under `MemStore.mu`, releases that lock, then calls the write hook (`dashboard/store_mem.go:276-286`). The hook then waits for a different lock, `ArcadeStore.mu` (`store_arcade.go:288-293`).
  - Every operator edit holds `ArcadeStore.mu` across both the change and its write (`store_arcade.go:717-729`). `SyncBlueprint` even makes its network calls under it (`store_arcade_blueprint.go:25-29`).
  - A `Master` captured before that wait is therefore written after the newer one.
  - `writeMaster` replaces the whole record: BRD, stories, diagrams, decisions, policies, auto-fix and workspace (`store_arcade.go:1037-1098`).
  - Example: an operator saves a BRD edit while a lane turn ends. The database goes back to the old BRD while memory shows the new one, and the edit is lost at the next restart.
  - Two concurrent `publishMaster` calls can also lose each other's `Lanes` or `Loose` entry. Today `publish` never carries a `Master`, so the design introduces this hazard.
- **Recommendation:**
  - Pass only the product id, and read the current `Master` inside the hook after `ArcadeStore.mu` is held. Alternatively, write only the `workspace` property, read the same way.
  - Add an ArcadeStore test with an operator edit racing a lane write, followed by a reopen.

### After a generation change, the turn still runs in the old, unowned folder - Severity: Blocker
- **Affected scope:** §3.2 step 6, §3.3, §4.2 "Ownership", §9 "Downgrade"
- **Finding and rationale:**
  - The order is fixed as vendor, session, screen, prepare. The generation can change during prepare, when an unknown folder is found.
  - By then the workspace id and session are already on the `Cleared` packet, which only hands out copies (`egress.go:294-302`). The adapter sends that packet's `WorkspaceID` (`adapter_aimanager.go:241-287`).
  - The design never says that the hold, packet or session is updated. GAOS would prepare `-lane-1-g2` and then run the turn in `-lane-1`.
  - The session case is worse. After a lost record, the task's last run names `-lane-1` and so does the hold, so §3.3 keeps the session. A resumed request sends no workspace id at all (`adapter_aimanager.go:282-287`), so it runs in the old folder.
  - A lost record also loses `Loose`, so an earlier turn may still be running there. That breaks the stated goal.
  - §9 calls the downgrade-then-upgrade path safe, and it follows exactly this route.
  - TC-1269 checks only that the old folder is not *written*, not where the turn *runs*.
- **Recommendation:**
  - Settle the lane's final id before the session choice and `Screen`, or restart `clearFor` with the new id whenever the generation moves.
  - State that the hold, `Packet.WorkspaceID`, `TaskRun.Workspace` and the prepared id must be equal, and that a generation change drops the session.
  - Have TC-1269 assert the workspace and session that the gateway receives.

### "Terminal reply" and "any poll error" overlap - Severity: Major
- **Affected scope:** §4.4, TC-1267
- **Finding and rationale:**
  - A turn is not loose after "a terminal reply", but is loose after "any poll error".
  - The client returns every finished failure as an error: 429 quota, 410, 400 and worker 5xx all come back from `Result` with `done=true` and an error (`aimanager.go:217-235`).
  - Read literally, an ordinary quota failure followed by a successful fallback is loose. It would hold the main workspace for 40 minutes or retire a lane, and five of those close all lanes for the day.
  - Read the other way, a 5xx sent when ai-manager gives up at 600 s counts as terminal, and the folder is freed while the worker still runs.
  - Submit has the same gap: a 502 or 504 from a proxy is not clearly "a refusal by the gateway".
- **Recommendation:** Add a table of submit and poll outcomes by status and typed error, each marked definite or loose. Use it as TC-1267's cases.

### A fallback step starts beside a step that may still be running - Severity: Major
- **Affected scope:** §1 Goal, "Turn" in Terms, §4.4
- **Finding and rationale:**
  - A turn is defined as "one request to a model", but the adapter submits one request per chain step.
  - When step 0 passes its deadline, the poll returns `ErrGatewayTransient` (`adapter_aimanager.go:426-428`). Step 1 may then be submitted at once with the same workspace id (`:302-309`).
  - The design records step 0 as loose only after the whole turn ends. Meanwhile two agents can be active under one workspace id. Whether they share a folder depends on which worker serves each provider, and the document does not say.
- **Recommendation:** Either stop the chain after a loose step when N is above 1, or state the exception and the assumption that makes it safe. Correct the definition of a turn.

### A lane prepared but never used has no release rule - Severity: Major
- **Affected scope:** §3.2 `releaseHold`, §4.1 write points
- **Finding and rationale:**
  - `InUse` is set after preparation and cleared only by "a clean check" or a retirement.
  - A dispatch can still be refused after preparation, for example by a new reservation, a moved version, the claim or a changed status. `releaseHold` then drops the hold but not `InUse`.
  - The design does not say whether a "free lane" is judged by holds or by `InUse`. If by `InUse`, the lane is lost until restart. If by holds, the stale value causes a needless retirement at boot, which counts toward the daily five.
- **Recommendation:** Define "free" once. Clear and persist `InUse` on every return after preparation where nothing was submitted, and test it in TC-1260.

### Every restart can stall a product for 40 minutes - Severity: Major
- **Affected scope:** §4.4, §6, §9
- **Finding and rationale:**
  - Every adopted turn is loose when it ends, even with a valid reply, and `Until` counts from that moment.
  - With N = 2, a deploy during two turns blocks the product for 40 minutes after they finish. Design reviews wait too.
  - The risk table mentions only flaky polling. The "fewer than 1 in 20 loose" measure would also count these turns.
- **Recommendation:**
  - Record each step's request id before submitting it, so an adopted turn can be judged properly.
  - Failing that, count `Until` from the last possible submit, list the cost in §6, and tell the operator to drain turns before a deploy.

### An adopted turn has no hold to cover its check - Severity: Major
- **Affected scope:** §3.2 last paragraph, §4.4
- **Finding and rationale:**
  - `collectTurn` is said to follow "the same order", but that order depends on releasing a hold, and adopted turns have none.
  - Once `finishRun` moves the task (`turns.go:252-253`), nothing occupies the workspace until the check ends or the loose record is written. A new dispatch can enter in that gap.
- **Recommendation:** Create holds for adopted turns in `recoverTurns`, before dispatch is possible. For every turn, record looseness under the same lock as the task move.

### The reservation expires before the wait it covers - Severity: Major
- **Affected scope:** §2 "Waiting cards"
- **Finding and rationale:**
  - A reservation lasts 15 minutes, but a loose turn holds its place for 40. A single step may take 11 minutes, and a chain can run several.
  - A design review needs zero other turns. Its reservation can lapse while it is still blocked, lane cards refill the product, and the starvation returns.
  - The reservation also stops lane cards when the main card is waiting only for a loose main workspace, so capacity sits idle for no gain.
- **Recommendation:** Keep the reservation until the blocking turns or `Until` times have passed, plus a margin. Do not block lane cards when only the main workspace is the obstacle and a place would remain.

### The drift release does not say what happens to the desk or to older cards - Severity: Major
- **Affected scope:** §5, `releaseDriftLocked` row; TC-1273
- **Finding and rationale:**
  - The row says `refuseDispatch` writes the reason on the card. Today it writes only the desk's reason (`runner.go:698-722`). If this is a proposed change, the text should say so.
  - Cards blocked before the change have no reason of their own, so a sync would never release them once N is above 1.
  - Drift found after a turn blocks only the desk (`workspace.go:699-703`). The new rule does not say whether a sync still clears the desk and emits `TaskResumed` when no card matches.
- **Recommendation:** Mark the card write as a change, define the desk transition and event separately from the card release, and handle blocked cards that have an empty reason.

### Smaller gaps in the record and registers - Severity: Nit
- **Affected scope:** §4.1, §7 phase 5, §12
- **Finding and rationale:**
  - Nothing says when expired `Loose` entries are deleted, so the stored list grows.
  - The BRD line list omits line 730, which states "One live turn". `pustaka/docs/delivery/implementation-plan.html:216,322` and `pustaka/docs/assets/toc/delivery.js:51` also state it and are not in the phase 5 list.
  - The round 1 triage cites old test numbers. The scheduler lease is now TC-1270, not TC-1268, and drift release is TC-1273, not TC-1270.
- **Recommendation:** Prune expired entries on each write, add the missing places or mark them as history, and correct the test references.

**Solid:**
- The scheduler diagnosis is correct (`runner.go:503-514`, `scheduler.go:333-337`).
- `WorkspaceProvisioned` does leave the desk alone in the fold (`fold.go:445`).
- The test arithmetic is consistent: 17 Go tests plus 1 shell case, and TC-1258 follows the last id in use.
- Risks, alternatives, non-goals and a success measure are all present.

Counts: B=2 M=7 N=1
