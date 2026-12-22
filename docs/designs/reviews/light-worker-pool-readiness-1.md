# Readiness review: `light-worker-pool.md` (rev 1)

The change list names real files, the phases are ordered and testable, and the arithmetic holds. I found no Blocker. Six Majors each leave a decision open or state something the code contradicts.

### Resume check counts the card's own place - Severity: Major
- Affected scope: §3.4, §3.2
- Finding: `resumeWorkerLocked(taskID)` requires a free place on the worker.
  - `usesMainLocked` calls it before the `starting` entry exists. `placeLocked` calls it from `clearOnce`, after that entry has been stored with `worker = W`.
  - §3.1 counts `starting` entries as used places. On a one-place worker (`claude-y=1` in §2) the second call sees W full because of the card itself, and opens a new session.
  - A pause set between the two calls has the same effect. So "they cannot disagree" is false.
- Recommendation: Decide once, in the first locked section. Store both the worker and a `resume` flag in `starting`, and have `placeLocked` read them. Otherwise, state that the card's own entry is excluded. In TC-1307, use a worker with one place.

### Session and home provider for a light worker are not specified - Severity: Major
- Affected scope: §3.3, §3.4; phase 2 change list
- Finding: `clearOnce` sets `pkt.Vendor` from the profile, calls `sessionForLocked` with it before `placeLocked` (`runner.go:666-692`), and derives `home` from it (`runner.go:705-710`).
  - The design never says whether `pkt.Vendor` becomes the worker, or that `home` must.
  - If `home` stays the profile's provider, the check at `parallel.go:348` never matches. A missing folder is then recreated empty and the old session is resumed in it, which D-146 forbids.
  - It also does not say which worker is used after `errRunWorkspaceGone`.
- Recommendation: State the values of `Vendor`, `Model`, `SessionID` and `home` when `Worker` is set, and the order in which they are set. State that a missing folder means a new session on the same reserved worker. Add the missing-folder case to TC-1307.

### Errors outside the table retry the same worker without a pause - Severity: Major
- Affected scope: §4 table, §3.3
- Finding: `Submit` can also return 400, 401, 403/423, 409 or `ErrModelNotOffered` (`aimanager.go:239-265`). `answered` does not convert these, so the card returns to `READY` (`board.go:653-655`), and the table sets no pause.
  - The worker is still the freest, so the unattended pass can choose it again on the next tick.
  - The daily cap does not stop this, because `apiClaimLocked` excludes the card itself (`o.ID != t.ID`, `apidispatch.go:62`).
  - This breaks the goal that a worker that does not work is passed over.
- Recommendation: Add a row: any other error returned by a light worker's turn pauses it for 10 minutes and returns the card to `READY`. Name any exception, such as the AI switch being off. Test it in TC-1308.

### Where a turn's end sets the pause is undecided - Severity: Major
- Affected scope: §4, rows 2 and 3
- Finding: No function is named.
  - A hook in `dispatch`'s goroutine misses turns adopted at boot, which end through `collectTurn` (`turns.go:222-254`).
  - A hook in `finishRun` misses the lost-request branch, which returns before `finishRun`.
  - In that branch the card is requeued to `READY`, not left `FAILED` as row 2 says. Any `Resume` error takes the same branch, including quota.
- Recommendation: Name one function and its call sites, `collectTurn` included. State the pause and the card status for recovered turns, and add the case to TC-1306.

### A failed profile still pauses light cards that workers could take - Severity: Major
- Affected scope: §4, "Choosing again" and the paragraph after it
- Finding: The text contradicts itself. `apiAutoPass` is said to see a `prepareWait` when "no place was left" on the profile, and the next sentence says that case returns the §3.1 refusal instead.
  - There is also a real gap. If the light workers are only busy and the profile fails to prepare, `apiAutoPass` stops all the product's light cards for 10 minutes (`apidispatch.go:147-149`), although a worker may free up in seconds. "Its meaning stays" is therefore wrong.
- Recommendation: Remove the contradictory clause. Give the profile its own pause as a candidate, and return a `prepareWait` only when no light worker is merely busy. Add "workers full, profile off" to TC-1305.

### BR-45 is contradicted but not amended - Severity: Major
- Affected scope: §7, phase 5 and D-149
- Finding: BR-45 says a task's vendor follows its product's vendor policy and that a product dispatches only when every vendor its policy uses holds the Blueprint (`brd.html:1309`). A light worker is outside that policy, and its cards start when only that worker has been prepared. Phase 5 changes BR-38 only.
- Recommendation: Add the BR-45 exception, with its exact sentence, to D-149 and phase 5. Also write out what remains open in OQ-47, since "narrowed" leaves that text to the implementer.

### The source of the profile's chain and `Local` is incomplete - Severity: Nit
- Affected scope: §2
- Finding: `aiprofiles.go:474` covers only a persisted profile. Without one, the target is `s.target` and the providers come from `m.Vendors` (`aiprofiles.go:460-477`).
- Recommendation: Name `egressTargetLocked().Local` and `workspaceVendorsLocked(m)` as the sources.

### Anchor errors - Severity: Nit
- Affected scope: header, §1, §2, §3.1
- Finding:
  - `placeLocked` is at `parallel.go:128`, not 131.
  - `prepareRunWorkspace` is at 335, not 363.
  - `parallelLimit` is at 56, not 55.
  - The 660 s deadline is at `adapter_aimanager.go:48`, not 49.
  - `schema/13-vendors.sql` is at `dashboard/schema/13-vendors.sql`; the document's own path rule resolves it to a missing file.
- Recommendation: Correct them.

### One rollout criterion cannot be checked - Severity: Nit
- Affected scope: §9, step 3
- Finding: "No card failed that would have passed on the profile" cannot be observed.
- Recommendation: Use a count, for example no more than N `gateway-failed` or `request-lost` runs on light workers that day.

## Checked and sound
- **Go tests:** 1126 `func Test` matches in the tree, which agrees with `README.md:142` and `check-workspace.sh:119`. 1126 + 8 = 1134.
- **Cases:** 1292 is the registered number. TC-1302 to TC-1310 is nine cases (8 Go, 1 shell), giving 1301. The highest ID in use is TC-1301.
- **Decisions:** D-148 is the latest, so D-149 is free. I derived the base of 147 from the parallel design's 145 plus D-147 and D-148; I did not find it stated in the log.
- **Other anchors:** `board.go:284` and `:655`, `board_page.go:434`, `vendors.go:378`, `questions.go:268`, `turns.go:36` and `:129`, `handoff_reply.go:37` and `workspace.go:639` are correct.
- **Not checked:** `.claude/rules/qa-test-plan.md` (off limits) and the statements about the gateway and worker, which the design labels as assumptions.

Counts: B=0 M=6 N=3
