# Light cards on workers of their own

> **Status:** Approved (rev 5, 2026-12-22, by the operator; triage in §12)
> **Policy:** `docs/rules/gaos-design-review.md`
> **Builds on:** `docs/designs/parallel-turns.md` (D-146), "the parallel design". It left this out on purpose (its §10).
> **Paths.** A bare name (`parallel.go`) is in `dashboard/`. Other paths are relative to the repository root. "ai-manager" (the gateway) and "worker" (ai-claude-cli) are the operator's services in another repository; statements about them were read on 2026-12-22 and are assumptions here.
> **Terms.**
> - *Turn*: one attempt at one card. *Live*: its task is `DISPATCHED` or `RUNNING`, or it is being started (`starting`, `parallel.go`).
> - *Light card*: a test planner or a PR review (`isLightRole`, `parallel.go:82`). *Main card*: every other card except a design review.
> - *Limit*: turns a product may run at once, `GAOS_PARALLEL_TURNS`, 1 to 6 (`parallelLimit`, `parallel.go:56`).
> - *Run workspace*: a folder made for one attempt at one light card, id ending `-run-<16 hex>` (`RunWorkspaceFor`, `parallel.go:102`).
> - *Profile*: the default AI profile, an ordered chain of providers tried in turn (`aiprofiles.go`).
> - *Light worker* (new): a gateway provider, one worker on one machine, that runs light cards only.
> - *Place* (new): one light turn a light worker, or the profile, may run at a time.
> - *Rest* (new): a time in which a light worker, or the profile, is given no new light card.

## 1. Problem

1. With the limit above 1, every turn of a product still runs on the providers of its profile. `placeLocked` (`parallel.go:128`) gives a light card its own folder, but not another machine. On the first installation that is one host with 3 GB of memory, which fell to 579 MB available during a check, against the stop line of 500 MB in the parallel design (§9).
2. Adding machines to the profile does not help. Its chain is ordered, so a later step works only when the earlier ones fail, and `prepareRunWorkspace` (`parallel.go:335`) needs every provider of the chain, so one machine that is off holds every light card.
3. Some of the machines are switched off every day. "Off" must be normal, not an error the operator has to clear.

**Goal.** A light card runs on a light worker when one has a free place, and on the profile when none has. A worker found off, refusing or out of quota when a card is about to start is passed over. A machine switched off *during* a turn loses that turn, and the operator starts the card again. Main cards and design reviews do not change. With no light worker configured, nothing changes.

## 2. The setting

`GAOS_LIGHT_WORKERS`: a comma list of `provider=places`, for example `claude-x=2,claude-y=1,profile=1`. It is read on every call, as `GAOS_PARALLEL_TURNS` is.

- `provider` is the gateway's name for the worker, matching `[A-Za-z0-9][A-Za-z0-9._-]{0,63}`, the pattern of `TaskRun.provider` (`dashboard/schema/13-vendors.sql:15`). `places` is a whole number from 1 to 6.
- `profile=N` is how many light turns may run on the profile's own providers, 0 to 6. Not listed: 1.
- A wrong entry is ignored and logged once (`logOnce`, `parallel.go:43`), by its position and never by its text. A name listed twice: the last entry counts. At most 5 workers, since a product runs at most 6 turns; more are ignored and logged.
- A provider that the product already uses (`workspaceVendorsLocked`, `aiprofiles.go:460`, which also covers an installation without a stored profile) is ignored and logged: it would be counted twice.
- Empty, or no valid worker: the pool is off, and behaviour is that of D-146 (`profile` alone has no effect).

The pool is also off while the limit is 1, because a light card then runs in the main workspace, and while `egressTargetLocked().Local` is true (`aiprofiles.go:472`, with or without a stored profile): the operator said that packets stay on their own host, and a light worker is another host. The latter is logged once.

Places belong to the instance, not to a product: turns of all products count. The product limit still applies on top.

## 3. Choosing a worker

### 3.1 The rule

`chooseWorkerLocked()` returns a light worker, the profile, or nothing:

1. Candidates are the light workers that do not rest (§4) and use fewer places than they have. Take the one with the most free places; on a tie, the first in the setting.
2. No candidate: the profile, when it does not rest and fewer light turns than `profile` use it.
3. Otherwise nothing. The start is refused with `%s waits: every worker for planners and reviews is busy or resting (BR-38)`. The card stays `READY`, no reservation is made, and the unattended pass asks again on its next tick, which costs nothing.

**Places in use** on worker W: entries in `starting` whose new field `worker` is W, and tasks that are `DISPATCHED` or `RUNNING`, have no `starting` entry, and whose latest run has `Provider == W`. For the profile: the same for light turns in a run workspace whose provider is one of `workspaceVendorsLocked`. A live turn on a worker that left the setting counts for neither. The run is recorded with its provider before the turn is sent (`runProvider`, `vendors.go:378`), so the count survives a restart.

### 3.2 It is decided once

In `dispatch` (`board.go`), in the first locked section, after every other gate and just before `beginStartLocked`, for a light card that will not use main. The result goes into the card's `starting` entry under the same lock, as two new fields: `worker` (empty: the profile) and `resume` (§3.4). Two starts therefore cannot take the same last place. Everything later reads the entry; nothing asks the question again. The second locked section keeps both fields when it rewrites the entry, and asks once more, before the card moves to `DISPATCHED`, that the pool is on and that the worker is still in the setting; if not, the start is refused and nothing is sent. The adapter resolves the profile once for the submit, as today.

With the pool off the two fields stay empty and `placeLocked` works as today.

### 3.3 The packet

`clearOnce` (`runner.go:663`) reads the entry under its lock. With a `worker`, it sets, in this order and in place of what it does today:

| Field | Value |
|---|---|
| `Packet.Worker` (new, copied by `Clone`, not part of the digest) | the worker |
| `Packet.Vendor`, `Packet.Model` | the worker, and empty: the gateway uses that worker's default model |
| `SessionID`, `SessionReason` | with `resume`: the latest run's session; otherwise empty and `SessionWorkspace` |
| `WorkspaceID` | with `resume`: the latest run's workspace; otherwise `RunWorkspaceFor` |
| providers to prepare | the worker only |
| `home`, the provider a resumed folder must still be on | the worker, with `resume` |

**Egress.** With a `worker`, the packet and the Blueprint files are screened against `Target{Provider: worker, Local: false}` and not against the profile's target, because that is where they go. So a `local-only` policy refuses them whatever the profile says (`egress.go:567`). A start that ends without a turn for a reason that is not the card's returns a new error, `startWait`. Like `prepareWait` (`parallel.go:323`) it is an `ErrRejected` that `dispatch` returns before `refuseDispatch` (`board.go:604`): the card stays `READY`, the desk is untouched and `BlockEgress` is not set. Every refusal of this design uses it.

If the pool is off by the time `clearOnce` runs, because the profile was switched to `Local` or the setting changed, the start is refused with the text of §3.1 and nothing is sent.

**The turn.** In `turn` (`adapter_aimanager.go`) a packet with a `Worker` makes one submit, with the base request id, that provider, no model and `NoFallback`, and polls it. Its errors are read differently from the profile's (§4, "Submit and poll"). Boot recovery polls by the same request id; `collectTurn` tells `Resume` in `RunRecord.Detail` that the run was on a light worker (its recorded provider is not one of `workspaceVendorsLocked`), so it polls by the same rule. The drift check after a turn (`workspace.go:639`) reads the run's provider and needs none either.

### 3.4 An answer to a question

A card that asked the operator something should resume in its session, whose folder is on one machine. When the pool is on, `answerResumesLocked` (`questions.go:268`) holds and the latest run was in a run workspace, the place that holds the session (that worker, or the profile when the run's provider is one of `workspaceVendorsLocked`; no other provider) is chosen first, if it is a candidate by §3.1, and `resume` is set. For the profile, `sessionForLocked` still decides, as today.

In every other case the card starts in a new session wherever §3.1 says, with the answer in its packet. So `profile=0`, a full place, a resting or a removed worker never strand a card. If the folder is gone (`errRunWorkspaceGone`), `clearFor` starts again once in a new folder and session on the same worker. A session in the *main* workspace is not affected: that card uses main (D-146).

## 4. When a worker fails

One rule: **when a light worker does not do what it was asked, it rests, and the card goes elsewhere.** `restWorker(provider, err)` decides how long, by the first row that matches:

| Error | Rest | Remark |
|---|---|---|
| `errAIMOff`; `errNoGatewayClient` (new, for `adapter_aimanager.go:70`) and `ErrNoAdminKey` (`conversation.go:121`); `errGatewayUnreachable`; `ErrTurnRunning` | none | says nothing about the worker. In preparation the whole start ends with `startWait`, and `apiAutoPass` leaves the product's light cards out for 10 minutes, as it does for `prepareWait` today (`apidispatch.go:147`) |
| `errForeignWorkspace`; `errDigestMismatch` (new, for `workspace.go:230`); observed drift after a turn (`checkAfterTurn`) | 60 minutes, and one `WorkspaceProvisioned` event of kind warning naming the worker | the machine holds or loads something it was not given |
| `ErrQuotaExhausted` | 60 minutes | |
| anything else, an expired deadline included | 10 minutes | the default, in preparation and in a turn |

And one rest that is computed, not set: while *any* run on a worker that ended `gateway-failed` or `request-lost` started less than 35 minutes ago, that worker rests, whatever other runs did since. GAOS stops waiting after 660 s (`adapter_aimanager.go:48`) while the worker lets a job run for 30 minutes, so a new turn could queue behind a job nobody waits for. It comes from the run records and survives a restart. The whole worker rests, also when it has two places. The rests of the table are in memory; a restart forgets them, and the next start finds out again.

**What happens to the card**

- Preparation failed: the same start chooses again.
- The turn returned an error (quota and all others that are not an outcome): `READY` again. It passes through `FAILED` and marks the desk blocked with the reason, exactly as an error of the profile does today (`runner.go:344-354`, `board.go:655`); the next start clears it.
- The turn ended `gateway-failed` or `request-lost`: `FAILED`, as today; the operator starts it again.

**Seeing the error.** `prepareWait` keeps its cause and gains `Unwrap`, because today it holds only text (`parallel.go:370`). `restWorker` compares with `errors.Is`.

**Gateway or worker?** Every worker is reached through the gateway. `do` (`aimanager.go:196`) and `admin` (`aimanager_admin.go:71`) note with `httptrace.ClientTrace.GotConn` whether the call got a connection to the gateway. Without one the error is `errGatewayUnreachable` (new, wraps `ErrGatewayTransient`), whatever ended the call: refused, no name, TLS, or packets that vanish until the deadline. With one, a failure or a deadline is the worker's, because the gateway was busy reaching it. A 401 cannot be told apart, the gateway's own or the worker's passed on; it takes the default row, and the log line says "the gateway or the worker refused".

**Submit and poll,** for a light worker's turn only; a turn on the profile keeps today's code:

| Step | What happens | Result |
|---|---|---|
| Submit | no connection to the gateway, or a 4xx | nothing runs: `turn` returns the error, before `answered` is asked. The table above applies and the card is `READY` again. A 410 is still the outcome "session lost" |
| Submit | a 5xx, or a connection and then no answer | something in front of the gateway may have failed after it accepted the turn: poll by the same request id. Unknown there: `request-lost` |
| Poll | no answer, with or without a connection | the turn may be running: ask again until the deadline of 660 s, then `gateway-failed` |
| Poll | an HTTP status | the turn is over: read as today, so quota is an error and a 5xx is `gateway-failed` |

**Where it is called.** `restWorker` is called in `dispatch` when preparation fails, in `superviseRun` when `ad.Dispatch` returned an error, in `checkAfterTurn`, and in `collectTurn`.

**The profile rests too**, 10 minutes, when it could not be prepared for a light card while the pool is on. Main cards ignore that.

**Choosing again.** `dispatch` keeps the card's `starting` entry, takes the lock, chooses again, overwrites `worker` and `resume`, and repeats `clearFor`. A resting worker is not a candidate, so this ends. Each light worker has 20 seconds, and a new one is tried only in the first 40 seconds of the start, so workers take at most 60. The profile then has its own 60 seconds, as today (`prepareTimeout`, `parallel.go:29`). A start therefore ends within two minutes. When light workers are skipped only for lack of time, nobody rests for it and the profile is tried. While the pool is on, preparation runs under `context.WithoutCancel`, so an operator who closes the page does not make healthy workers rest.

While the pool is on, `prepareWait` does not leave `dispatch`: it makes the worker rest and the next is chosen. When nothing is left the start ends with `startWait`, and `apiAutoPass` does not pause the product for it, because what failed rests by itself. The one exception is the first row of the table.

Each rest writes one log line with the worker's name, the reason and its end.

**After a restart of GAOS.** `collectTurn` (`turns.go:222`) puts a card whose turn cannot be read, for any error, back to `READY` once 660 s have passed since its start, so an unattended review could then run beside its lost first turn. For a run on a light worker it first makes that worker rest until 35 minutes after the start, in memory, and then waits until the same moment instead of 660 s. If GAOS restarts again while it waits, the run is still open and is collected again. For the profile it stays as today.

A lost turn is not started again by itself outside that path: the same signature also means "it may still be running", and a review that posts twice is worse than one that waits for a click.

## 5. What the operator sees

- The card's vendor badge (`board.go:284`, `board_page.go:434`) shows the worker for a light card whose latest run is on one, from `TaskRunRecord.Provider`. The task's timing and conversation already show each attempt's provider.
- The run's `RunStarted` line ends with ` on <worker>` for a light worker.
- Boot logs `light workers: N workers, M places, profile P`, or nothing when the pool is off.

**Pruning a conversation** (`deleteSessions`, `conversation.go:494`) deletes sessions only on Claude, Antigravity and the providers of saved profiles. It also admits the provider of a run that ran in a run workspace (`isRunWorkspace`), so a worker that left the setting is still asked. For that to be safe, `closeRun` (`store_mem.go:1295`) keeps the recorded provider of a run that ran in a run workspace and whose provider is not one of `workspaceVendorsLocked`; a reply that names another is logged. The rule reads only the record, so it also holds for a turn recovered after a restart. A machine that is off at that moment counts as failed and is reported, as today. What stays there ends by itself: sessions expire after 30 days in the worker's store, and run folders go with the cleanup job after 35.

**Strangers.** Today a pull request passes when the forge does not say who the author is to the repository (`prAssociationOK`, `prflow.go:539`) or which repository it comes from (`prflow.go:1123` and the same test in the event reader). While `GAOS_LIGHT_WORKERS` names a valid worker, both count as a stranger and a fork, for every product. One function, `prSourceOK(pr)`, holds the association and the fork test and replaces the separate ones in the event reader (`prflow.go:631-650`), `prepare` (`prflow.go:1123`) and the test planner's context (`bundles.go:397`). The merge path has no such test today (`prflow.go:656`): with the setting, a merged pull request that fails it gets no "Review at merge" card and its diff is not fetched; its other cards are planned as today. When the lookup of a merged pull request itself failed for a passing reason, the event is retried (`flowRetry`), as an opened one is (`prflow.go:635`), and is not read as an unknown author. The revision loop already refuses both (`prrevision.go:627-635`). A forge that never reports the author therefore gets no cards while the pool is configured; `deploy/README.md` says so.

No new screen, event type, task status, packet kind, CSS class, schema statement or stored field.

## 6. Risks

| Risk | Mitigation | Owner |
|---|---|---|
| **A light worker runs with the full permissions of the user it runs as, and light cards read text from pull requests.** On a personal machine that user's keys and projects are in reach | Forks still force the limit to 1, which turns the pool off. Strangers are refused, and so is an author the forge says nothing about (§5). The operator was asked about a container for the personal machine and chose the plain user on 2026-12-22; D-149 records that choice and what is in reach. OQ-47 stays open | operator |
| Packets and Blueprint files reach more machines | The operator names each one; off under a `Local` profile; the egress pass screens both first | operator |
| One stolen worker token opens the others | Separate tokens are a checked step before a worker is listed (§9); GAOS holds none of them | operator |
| The user's own agent settings, hooks or connected tools change a review | The worker uses an agent configuration folder of its own, checked before it is listed (§9) | operator |
| The model of a light card depends on where it runs | All workers have the same default model, checked in §9; each attempt records its model | operator |
| A handoff written on a light worker enters the next card's packet, a coding card's too (`store_mem.go:1396`) | Exists today between any two cards; recorded in OQ-47 | operator |
| Several workers on one Claude account use its quota together | 60-minute rest; `GAOS_API_AUTORUN_DAILY` is unchanged | operator |
| A worker listed with more places than its jobs makes turns queue and time out | `deploy/README.md` says the number must not exceed the worker's `WORKERS`, the jobs it runs at once | operator |
| Two GAOS instances list the same worker | Each counts only its own turns. The same document says to give a worker to one instance | operator |
| Run folders fill a worker's disk | The cleanup job of the parallel design (§4.5) on each worker, before it is listed | operator |

**What improves:** a light card on another host cannot reach the folder of the coding turn. OQ-47 keeps two questions: isolation between turns on one host, which remains for the `profile` place and on a worker with two places, and which handoffs a card may be given.

## 7. Change list

| Phase | Files in `dashboard/` unless a path is given | Change | Tests |
|---|---|---|---|
| 1. Setting and choice | `lightworkers.go`, `lightworkers_test.go` (create), `parallel.go` (`start.worker`), `store_mem.go` (the rest map) | §2, §3.1, rests | 1306, 1307 |
| 2. Dispatch | `board.go`, `runner.go`, `parallel.go`, `egress.go` (`Packet.Worker`), `vendors.go` (`runProvider`), `adapter_aimanager.go`, `aimanager.go`, `aimanager_admin.go` (`errGatewayUnreachable`), `workspace.go` (`errDigestMismatch`, `checkAfterTurn`), `turns.go` (`collectTurn`), `apidispatch.go` | §3.2 to §3.4, §4 | 1308 to 1312, 1315, 1316 |
| 3. Display, pruning, strangers | `board.go`, `board_page.go`, `runner.go`, `main.go`, `conversation.go`, `store_mem.go` (`closeRun`), `prflow.go`, `bundles.go` | §5 | 1313, 1317, 1318 |
| 4. Deploy | `deploy/stacks/compose.prod.yaml`, `deploy/stacks/dashboard.env.example`, `deploy/check-stacks.sh`, `deploy/README.md` | pass and document the variable, empty by default | 1314 |
| 5. Registers | `pustaka/docs/product/{brd,decision-log,open-questions,qa-test-plan}.html`, `pustaka/docs/architecture/gateway.html`, `pustaka/docs/infra/environments.html`, `pustaka/docs/changelog.html`, `pustaka/docs/assets/toc.js`, `pustaka/docs/assets/toc/product.js`, `README.md`, `.claude/rules/qa-test-plan.md`, `deploy/check-workspace.sh` | D-149, BR-38, BR-45, OQ-47, v0.109.0 | |

Each phase ends with `cd dashboard && go vet . && go test ./...` passing; phase 2 also with `go test -race -run 'LightWorker|TestConcurrent|TestOneCard' .`. Phase 5 ends with `cd pustaka && go run . check ./docs`, `./deploy/check-stacks.sh` and `./deploy/check-workspace.sh` passing.

**Counts,** from `main` at v0.108.0: Go tests 1126 + 12 = 1138. Cases 1292 + 13 = 1305 (12 Go, 1 shell). (Merged on v0.108.1: 1130 + 12 = 1142 and 1296 + 13 = 1309.) Decisions 147 + 1 = 148. Rules and questions unchanged.

**D-149** amends D-146: a light card may run on a provider outside the profile, named by the operator. BR-38 gains: *The operator may name workers that run light cards only; each runs at most the number of turns it was given.* BR-45 gains: *Exception (D-149): a light card of a product whose limit is above 1 may run on a light worker outside the vendor policy. Only that worker must hold the published Blueprint. The attempt records which worker served it.* Setting the limit above 1 is how a product opts in.

## 8. Tests

| TC | Test | Asserts |
|---|---|---|
| 1306 | `TestTheLightWorkersAreRead` | order, places, twice, 0, 7, text, `profile`, a name in the chain, a bad name not in the log; off when empty, at limit 1 and with a `Local` target, with and without a stored profile |
| 1307 | `TestALightCardGoesToTheFreestWorker` | most free places first, then order; the profile only when all are full; nothing when that is full too |
| 1308 | `TestLightWorkersAreNeverOverfilled` | 20 concurrent starts in two products: no worker above its places; a main card still starts beside them on the profile |
| 1309 | `TestALightWorkerThatIsOffIsPassedOver` | one start moves on to the next worker; the first is not asked for 10 minutes; all off: the profile; workers full and profile off: refused, and the next free place is used at once; the card stays `READY`, desk unchanged |
| 1310 | `TestALightWorkerRestsAfterALostTurn` | a worker with two places takes nothing until 35 minutes from the start of a `gateway-failed` or `request-lost` run, also after a restart; a turn whose recovery fails, for quota too, makes it rest at once and its card is not `READY` before that; after a normal end the place is free at once; a newer run that ended well does not end the rest |
| 1311 | `TestAnAnswerResumesOnItsLightWorker` | a worker with one place: same worker, folder and session; resting, full, removed, `profile=0` or folder gone: a new session with the answer in the packet |
| 1312 | `TestTheErrorDecidesTheRest` | every row of §4: 400, 401, 403, 404, 412, 423, a 5xx in preparation, model not offered, expired deadline: 10 minutes; 5xx as a result: 35 from the start; quota, foreign folder, wrong digest, observed drift: 60, the last three with the event; switch off, no key, 409 on a turn: none; the card's state for each |
| 1313 | `TestTheBoardShowsTheLightWorker` | the badge and the `RunStarted` line; a main card's badge is unchanged |
| 1314 | `deploy/check-stacks.sh` | prod passes `GAOS_LIGHT_WORKERS`, empty by default |
| 1315 | `TestALightWorkerTurnStaysOnItsWorker` | prepared there only; one submit with that provider, no model, no fallback; screened as not local: refused under `local-only`, and a profile switched to `Local` before or during preparation sends nothing |
| 1316 | `TestAnUnreachableGatewayRestsNobody` | no connection, refused and silent: no rest and card `READY`, both in preparation (desk unchanged, the product left out of the pass for 10 minutes) and on submit; during polling, also of a turn recovered after a restart: asked again, and the turn's result is used; submit answered by nothing or a 502: polled, not sent twice; a gateway that connects and stays silent in preparation: the worker rests and the next is tried; a cancelled request changes nothing; three silent workers still leave the profile its 60 seconds |
| 1317 | `TestPruningReachesTheLightWorkers` | sessions on a configured worker and on one that left the setting are deleted; one that is off is reported; a reply that names another provider does not change the run |
| 1318 | `TestAnUnknownAuthorIsAStrangerForTheLightWorkers` | empty association and empty source repository: refused with the setting, on open, in `prepare`, in the planner's context and for the review at merge; a failed lookup at merge is retried and then gets its review; as today without the setting |

The tests of D-146 (TC-1271 to TC-1281) stay unchanged: they are the case without light workers.

## 9. Rollout

1. Before a worker is listed: it ran a real job through the gateway; its token is refused by every other worker and theirs by it; its agent configuration folder has no hooks or connected tools; its default model is the same as the others'; the cleanup job is installed; the link from the gateway to it is encrypted (TLS or a tunnel); only the gateway's host can reach its port on a machine that joins other networks. The names belong to one gateway: check the list again before a profile on another gateway becomes the default. `deploy/README.md` holds this list, and says how to take a lost machine out: remove it here and in the gateway, and revoke its account token.
2. Deploy with the variable empty.
3. Set the workers and the limit to 3. For one working day: no machine under 500 MB available, at most two `gateway-failed` runs on light workers, and a lower median time from `READY` to `RUNNING` for light cards than the week before.
4. Set the limit to 5: one main card and four light ones.

**Rollback:** empty the variable and restart. A live turn finishes, because it is polled by request id. A card waiting for an answer starts in a new session: its provider is no longer the expected one (`turns.go:129`). **Downgrade:** the same first, then deploy. Nothing stored needs converting.

## 10. Non-goals

Main cards or design reviews on light workers. Two main cards at once (OQ-27). Retrying a lost turn without the operator. Containers on the worker. A screen for the setting. Balancing by quota or cost. Pools under `GAOS_RUNNER=on`.

## 11. Rejected alternatives

- **The gateway balances** (a pool provider there). Less code in GAOS, but the gateway does not know how many turns a worker may take, a resumed session must reach its own machine, and GAOS prepares the folder before the turn and must know where.
- **A second AI profile for light roles.** Reuses a screen, but a profile is an ordered chain: it fills the first worker and prepares all of them, which are the two faults of §1.2.
- **Asking the gateway which workers are up before each choice.** One more request per start, and still a guess: the answer can be old. Preparing the folder is the question that matters, and its failure is already handled.

## 12. Triage

### Round 1

Reports: `docs/designs/reviews/light-worker-pool-{comprehension,zoom-out,critic,readiness}-1.md`, `light-worker-pool-security-review-1.md`. Findings that several lenses share are one row.

| Finding | Highest severity | Disposition | Note |
|---|---|---|---|
| A worker that refuses turns is chosen again on every tick | Blocker | PROPOSE FIX | every error makes it rest, §4, TC-1312 |
| The egress pass judges the profile, not the worker; `Local` without a stored profile | High / Major | PROPOSE FIX | §2, §3.3, TC-1306, TC-1315 |
| Pull-request text runs as the user of a personal machine | High | ESCALATE | the operator's choice, recorded in D-149; §6 |
| An empty author association passes the stranger check | High (part of the row above) | ESCALATE | exists today and is not about where a turn runs |
| Separate tokens are stated, not required | High | PROPOSE FIX | a checked step, §9 |
| Pruning does not reach a light worker | High / Major | PROPOSE FIX | §5, TC-1317 |
| Pruning cannot be repeated after a failed deletion | High (part of the row above) | ESCALATE | exists today; expiry limits it to 30 days |
| BR-45 is contradicted | Major | PROPOSE FIX | §7 |
| The worker is decided twice; a resume blocks itself | Major | PROPOSE FIX | decided once, §3.2, TC-1311 |
| Session, vendor and home of a light worker | Major | PROPOSE FIX | §3.3 |
| `profile=0` strands a card | Major | PROPOSE FIX | §3.4 |
| Two clocks for one lost turn | Major | PROPOSE FIX | one rest from the records, §4 |
| A gateway outage or a closed page blames every worker | Major | PROPOSE FIX | §4, TC-1316 |
| Two rules for "nothing is left"; a failed profile pauses the product | Major | PROPOSE FIX | §4 |
| Where the pause is set | Major | PROPOSE FIX | §4 |
| Boot recovery starts a lost turn again | Major | PROPOSE FIX | 35 minutes there too, §4 |
| The goal promised more than power-off allows; desk state on quota | Major | PROPOSE FIX | §1, §4 |
| A handoff returns to the coding turn (SEC-5) | Medium | PROPOSE FIX | the claim is corrected; the change itself is OQ-47 |
| Integrity failures look like "off" (SEC-7) | Medium | PROPOSE FIX | §4, second row |
| A reply that names another provider should fail the turn (part of SEC-6) | Medium | DECLINE | no fallback is asked for, and the attempt records who answered |
| Personal agent configuration (SEC-8) | Medium | PROPOSE FIX | §9 |
| Preparation time, anchors, rollout measure, default model | Nit | PROPOSE FIX | §4, §9, §6 |
| Ask the cached provider list first | Nit | DECLINE | it says a worker answers, not that it accepts a folder; a failed try costs 20 s once in 10 minutes |

### Round 2

Reports: `docs/designs/reviews/light-worker-pool-critic-2.md`, `light-worker-pool-security-review-2.md`.

| Finding | Highest severity | Disposition | Note |
|---|---|---|---|
| Gateway outage and a machine that is off are not told apart; `admin` was missed | Blocker | PROPOSE FIX | §4 "Gateway or worker?", TC-1316 |
| The stranger check fails open | High | PROPOSE FIX | §5, TC-1318; this replaces the ESCALATE of round 1 |
| 90 seconds are not enough to reach the profile | Major | PROPOSE FIX | §4, 60 + 60 seconds |
| The 35 minutes never apply after a restart | Major | PROPOSE FIX | the rest is set before the wait, §4, TC-1310 |
| Errors that say nothing about the worker; outcomes without a row | Major | PROPOSE FIX | the table of §4 with a default row, TC-1312 |
| A switch to `Local` during preparation (SEC-2) | Medium | PROPOSE FIX | asked again before the move, §3.2, TC-1315 |
| Observed drift leaves the machine in service (SEC-5) | Medium | PROPOSE FIX | 60 minutes, §4 |
| Names are not tied to a gateway (SEC-3) | Medium | DECLINE | true of the profile's chain and every saved profile today, and only the operator can switch; a line in §9 |
| A removed worker counts as the profile | Nit | PROPOSE FIX | §3.1, §3.4 |
| The pruning allowlist admits everything (SEC-6) | Low | PROPOSE FIX | §5 |
| Encrypted link (SEC-7) | Low | PROPOSE FIX | §9 |

### Round 3

Report: `docs/designs/reviews/light-worker-pool-critic-3.md`.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| An unreachable gateway during a turn takes the 35-minute path | Blocker | PROPOSE FIX | §4 "Submit and poll", TC-1316 |
| The result of a refused start is undefined | Major | PROPOSE FIX | `startWait`, §3.3, §4 |
| `restWorker` cannot see the errors | Major | PROPOSE FIX | §4 "Seeing the error" |
| A silently dropped connection rests every worker | Major | PROPOSE FIX | `GotConn`, §4 |
| A healthy run hides a lost one | Major | PROPOSE FIX | any run, §4, TC-1310 |
| The stranger rule misses the merge path | Major | PROPOSE FIX | §5, TC-1318 |
| Files missing from the change list | Major | PROPOSE FIX | §7 |

### Round 4, the check of revision 4

Report: `docs/designs/reviews/light-worker-pool-critic-4.md`. No Blocker; the seven findings of round 3 are resolved except for the parts below.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| A recovered turn dies on one refused poll | Major | PROPOSE FIX | §3.3, TC-1316 |
| A 5xx on submit does not prove that nothing runs | Major | PROPOSE FIX | it is polled, §4, TC-1316 |
| A failed lookup at merge drops the review | Major | PROPOSE FIX | §5, TC-1318 |
| TC-1316 asserts a pause the text does not provide | Nit | PROPOSE FIX | §8 |

### While building

Small differences from the text above, none of which changes a decision:

- `ErrTurnRunning` rests nobody when a *turn* returns it. In preparation there is no turn, so a worker that answers 409 to a write rests 10 minutes like any other; otherwise one worker could stop every light card.
- The session reason of a card's first attempt stays `first`, not `workspace`.
- A run in a run workspace also never takes a provider name from a reply that its product does not use (§5, pruning).
- An opened pull request in a repository for which GAOS has no forge client counts as a stranger's while workers are named: nobody can say who its author is (§5).
- A review of the code found three defects, now fixed and tested: a resumed card whose worker was silent blamed the gateway (TC-1311); an uncertain answer followed by a 4xx started a second turn (TC-1316); a card or row planned before the setting still brought an unknown author's text to a worker (TC-1318). Such a card now waits without its context until the operator cancels it or empties the setting.
- v0.108.1 landed on `main` first and took TC-1302 to TC-1305, so the cases of this design moved up by four, here too; the review reports keep the old numbers. It repeats a poll that got no answer for every turn, so the rule of §4 needs no code of its own and `Resume` is told nothing. It also sends a submit again under the same request id when the reply was lost; a light worker's turn now does the same before it polls, because the first request may not have arrived. A proxy's error page, which v0.108.1 tells from the gateway's own 5xx, blames no worker either.
