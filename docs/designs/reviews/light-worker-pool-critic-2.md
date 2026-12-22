# Critic review: `docs/designs/light-worker-pool.md` (rev 2)

Main weakness: the pool depends on telling "this worker is off" from "the gateway is off" from "this start ran out of time". The design draws that line in the wrong function, and by a signal that cannot separate the three.

Design lines refer to the document. Code lines are in `dashboard/` of the worktree.

### The "gateway unreachable" rule misses preparation, and cannot recognise a machine that is off - Severity: Blocker
- Affected scope: §4 lines 96 and 98; §7 line 140; TC-1305, TC-1312
- Finding and rationale: There are two linked faults.
  1. The design has `do` set `errGatewayUnreachable`. Preparation never calls `do`. `Files`, `Provision` and `PutFiles` go through `admin`, which has its own unreachable branch (`aimanager_admin.go:46`, `:69-71`). That file is not in the change list. Built as written, a gateway outage during preparation returns plain `ErrGatewayTransient`. It therefore matches row 1, and every worker and the profile rest, which TC-1312 forbids.
  2. Marking `admin` the same way breaks the main case. `client().Do` also returns an error when GAOS's own context expires. If a machine is off and the gateway is still trying to connect after 20 seconds, GAOS gets "no HTTP answer". That would count as a gateway outage: nobody rests and the start is refused. The next tick picks the same idle worker again, so the card never reaches another worker or the profile. The triage (line 219) itself expects a failed try to cost 20 s.
- Recommendation:
  - Add `aimanager_admin.go` to phase 2.
  - Define the classification exactly. An expired 20 s preparation deadline means the worker rests. Only a failure to connect to the gateway itself (dial, DNS or TLS) is `errGatewayUnreachable`.
  - Test a gateway that accepts the connection and does not answer, as well as one that returns 5xx.

### The 90-second budget contradicts "all off: the profile" and can rest a healthy profile - Severity: Major
- Affected scope: §4 lines 95 and 98; TC-1305 (line 158)
- Finding and rationale: Five workers are allowed at 20 s each. With all five off and timing out, they need 100 s, so the start is refused before the profile is tried. With four off, 80 s are gone and the profile has 10 s, against 60 s today (`prepareTimeout`, `parallel.go:29`). If it misses that deadline, line 95 rests it for 10 minutes although nothing is wrong with it. TC-1305 promises that one start reaches the profile.
- Recommendation: Reserve a fixed budget for the profile, or limit the time spent on light workers. State that expiry of the overall budget rests nobody.

### After a restart, the 35-minute rest never takes effect for a lost turn - Severity: Major
- Affected scope: §4 lines 88, 92 and 104; TC-1306
- Finding and rationale: The rest is computed from run records that ended `request-lost`. `collectTurn` writes that signature only after its wait (`turns.go:233-239`), and the design extends the wait to 35 minutes from the start. Until then the run is still `RUNNING` with no signature. By the time the signature exists, the rest has expired. The open run occupies one place, so a two-place worker still accepts a second card, contrary to "the whole worker rests, also when it has two places". The same branch handles every `Resume` error (`turns.go:226`). A quota error or a 401 found during recovery therefore sets no rest, because §4 calls `restWorker` only from `dispatch` and `superviseRun`.
- Recommendation: Record the loss before the wait, or derive the rest from an explicit in-memory mark that `collectTurn` sets first. Say what recovery does with quota and other errors. Test it with a two-place worker.

### Errors that say nothing about the worker still rest it - Severity: Major
- Affected scope: §4 lines 82, 87 and 90; TC-1308
- Finding and rationale: "Whatever goes wrong with a light worker, it rests" includes failures that no worker caused:
  - **Wrong or missing admin key in GAOS.** All preparation uses one gateway key (`aimanager_admin.go:52-53`, `:68`). A 401 from the gateway becomes an untyped error (`aimanager.go:259-260`). Each worker in turn rests for 60 minutes and gets a warning event that names it.
  - **AI switch turned off during a start.** `errAIMOff` is returned before anything is sent (`aimanager.go:164-165`, `aimanager_admin.go:49-50`), yet it counts as "any other error".
  - **409 on a turn.** The code defines this as "another turn of this session is running" (`aimanager.go:30`). It concerns one card's session, but the whole worker rests.
- Recommendation: List the errors that rest nobody: `errAIMOff`, no admin key, no usable client, and a session 409. State how a 401 from the gateway is told from a 401 from the worker. If that is impossible, do not name a worker as the cause.

### The preparation rows leave real outcomes undecided - Severity: Major
- Affected scope: §4 lines 86-87
- Finding and rationale: Row 1 covers "off, unreachable, a 5xx". Row 2 covers "401, 403, foreign folder, mismatch". Preparation can also return 400, 404 on provision, 409 (`ErrPoolDisagrees`), 412, 423, 429 or an unreadable reply. No row covers these. `statusError` also gives 403 and 423 the same sentinel (`aimanager.go:253-254`), and the digest mismatch is an untyped `fmt.Errorf` (`workspace.go:230`). One engineer would rest a 423 for 10 minutes, another for 60 minutes with an event.
- Recommendation: Add a default row for preparation. Name the sentinel for each class, including a new one for the digest mismatch and one for 401.

### A removed worker is treated as the profile - Severity: Nit
- Affected scope: §3.1 line 49; §3.4 lines 76-78
- Finding and rationale: The profile's count includes light runs "whose provider is not a light worker". If `claude-x` leaves the setting while its turn is live, that turn fills the profile's default single place. For an answer, §3.4 offers only "that worker, or the profile", so a removed worker can be read as the profile and preferred over free workers. The next paragraph says such a card follows §3.1.
- Recommendation: Count for the profile only runs whose provider is in `workspaceVendorsLocked`. State that a session on any other provider is not resumable.

### The pruning change removes the allowlist without saying so - Severity: Nit
- Affected scope: §5 line 114
- Finding and rationale: `ref.Vendor` is already the provider named on the run (`conversation.go:410`). Allowing "the provider named on the run being pruned" makes the check at `conversation.go:507` always true. Adding the configured workers then has no effect.
- Recommendation: Say that the allowlist is dropped and why that is safe, or keep it and define which former workers it admits.

## Checked and sound

- Choosing and claiming under one lock prevents two starts from taking the last place. `superviseRun` records the run and deletes the `starting` entry under one lock (`runner.go:138-157`), so the count has no gap.
- A light-worker turn uses the base request id, so boot recovery can poll it unchanged.
- The post-turn drift check reads the run's provider, as claimed (`workspace.go:645`).
- The next free identifiers, D-149 and TC-1302, match the registers. I did not recount the Go tests.

Counts: B=1 M=4 N=2
