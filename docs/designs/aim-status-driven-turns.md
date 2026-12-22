# A turn ends when ai-manager says so, not when a timer runs out

Status: **Approved** by the operator on 2026-12-22, revision 2, after round 1 (`reviews/aim-status-driven-turns-{comprehension,zoom-out,critic,readiness}-1.md`;
the triage is at the end of the readiness report). The operator approved the plan on 2026-12-22, and chose that a card
whose turn ai-manager had accepted stays Running while GAOS keeps checking for up to 1 hour.

Terms. **ai-manager** is the gateway GAOS sends every model turn to. A **turn** is one `POST /v1/chat` with an
`X-Request-ID` that GAOS derives from the run (`RequestIDFor`, `dashboard/adapter_aimanager.go:153`). ai-manager answers
`202`, works in the background, and answers `GET /v1/requests/{id}/result`: `202` while the turn is pending or
processing, `200` with the reply, the stored failure's own status, or `404` for an id it does not have. The **chain** is
the ordered list of providers of the active AI profile; step k above 0 uses the id with `.s<k>` appended
(`adapter_aimanager.go:256-335`). A **light worker** is a provider that runs reviews and planners only (D-149,
`dashboard/lightworkers.go`). The **deadline** is `GAOS_AIM_TURN_DEADLINE`, 660 s by default. **Unreachable** is
`ErrGatewayUnreachable` (`dashboard/aimanager.go:40`): a network error, a reply cut short, or a proxy's own error page;
`errGatewayNotReached` (`:170`) is the part of it that never got a connection. A worker **rests** when it is given no new
card for a while (`restingLocked`, `lightworkers.go:177`). **The profile** is the set of providers in the chain. A turn is
**supervised** while the GAOS process that started it waits for it (`superviseRun`, `dashboard/runner.go:109`). Card
states are READY, DISPATCHED, RUNNING, REVIEW and FAILED. D-numbers are in `pustaka/docs/product/decision-log.html`, OQ-numbers in
`open-questions.html` beside it, and "BRD D-19" is a requirement row in `brd.html`.

## 1. The problem

D-060 (2026-11-02) decided that a `404` proves nothing, because ai-manager then kept its requests in memory: the turn
could be running with nobody listening. So GAOS waits until the turn must have ended. Four waits follow from it:

1. A submit that gets no answer is repeated until the deadline, also when ai-manager is simply down
   (`untilAnswered`, `adapter_aimanager.go:400`).
2. After a restart of GAOS, a card whose id is unknown stays held until 660 s after its start, or 35 minutes on a light
   worker (`collectTurn`, `dashboard/turns.go:222-256`).
3. A turn that ai-manager still reports as running is given up at 660 s (`pollWith`, `adapter_aimanager.go:449`). The
   chain then starts the next provider in the same workspace: a second writer.
4. An accepted turn is given up 660 s into an outage, and its paid result is never read.

ai-manager changed the same day D-060 was written. Read in its source, `apps/ai-manager/internal/` of its own
repository (not in this one, so a reviewer cannot check these; the author read them on 2026-12-22 at commit `59ef86c7`):

- `reqreply/store.go` `Create` writes the record to disk before the `202`, and an unfinished record never expires. A
  finished one is readable for 24 h.
- `server/async_resume.go`: after a restart ai-manager re-attaches to the running worker job; a request with no job yet
  is stored as failed, 503. A re-attached job gets a new 600 s, so 660 s was never a safe ceiling.
- `server/handlers_requests.go` answers an unknown id with 404 and `{"error":"unknown or expired request id"}`.
- The time a request waits as `pending` for one of 16 slots has no limit, and counts toward GAOS's 660 s today.

So `404` means: never accepted, or finished more than 24 h ago. Either way nothing runs.

**Precondition, and it blocks the deploy.** `REQUEST_REPLY_DIR` is set on the production ai-manager (default
`data/requests`, a relative path) and survives a redeploy. The check: submit a turn with a known id, redeploy ai-manager,
and `GET /v1/requests/<id>` must still answer 200; `GET` of a random id must answer 404 with the body above. If either
fails, this version is not deployed. The check is written into D-150 and `architecture/gateway.html`, because a later
redeploy without the directory would make a `404` untrue again and GAOS cannot see that.

## 2. One loop: ask, then send

`follow` replaces `untilAnswered` and `pollWith` for every kind of turn:

    follow(ctx, client, requestID, post) (ChatReply, error)      post is nil in a recovery

It repeats `AIMClient.Result` every `PollEvery` (2 s) and acts on the answer. "Open" means: a POST may have arrived, the
turn was seen, or recovery found it.

| Answer to the GET | Not open | Open |
|---|---|---|
| `200` | return the reply | return the reply |
| `202` | open and accepted | accepted; ask again |
| `404`, not accepted | call `post` | return the refusal if `post` gave one, else call `post` again, same id |
| `404`, accepted | – | return `ErrRequestUnknown` |
| unreachable | ask again; after 30 s without any answer return `errNothingSent` | ask again until the ceiling |
| `401` | return it: the turn is not sent | ask again until the ceiling: the gateway's 401 says nothing about the turn |
| any other status | return its error, as today | return its error: it is the turn's stored failure |

| Result of `post` | Then |
|---|---|
| accepted | open and accepted |
| `errGatewayNotReached` | not open: nothing left GAOS |
| any other unreachable | open; ask |
| a 5xx or a 409 of ai-manager | open, the refusal is kept; ask at once. Only a `404` makes the refusal final. An answer route can take the answer, start the turn and still say 502 (`lightworkers_test.go:904-920`) |
| any other error (4xx, the switch) | return it: ai-manager did not take the request |

- **Why ask before the first post.** Behind nginx a dead ai-manager is a bare 502, which cannot prove that a POST did not
  arrive. A GET that fails proves that nothing was sent. The price is one small GET per turn. It also finds a turn that
  was already accepted under this id.
- **Why `/result` and not `/v1/requests/{id}`.** While the turn runs both return the same status body; when it has ended
  `/result` also carries the reply. One route is enough, and `do` already allows it while the ai-manager switch is off.
- **The switch.** `follow` returns `errAIMOff` before its first GET when `post` is set and the switch is off, so "off"
  still sends nothing.
- **A `404` needs ai-manager's `error` text.** `Result` treats a 404 without it as `errProxyAnswered`: a proxy with no
  backend answers 404 too, and must not look like "nothing runs".
- **The 30 s** is `AIMAdapter.SendWithin`, default `30 * time.Second`, a field so tests can shorten it, not a setting. It
  counts from the last answer of ai-manager, or from the start of `follow`. Each GET made while the turn is not open is
  cut off at that moment too.
- **The ceiling** is the existing deadline with a new default of 3600 s, in `defaultAIMDeadline` and `modelconfig.go:106`.
  It is one clock per `follow`, so per chain step and per GAOS process: an outage that starts 50 minutes into a turn has
  10 minutes left. An instance that sets the variable keeps its own value. Reaching it returns `errTurnCeiling` when the
  turn is open, and `errNothingSent` when it is not. A GET that the ceiling cut off counts as reaching it.
- **Cancelling.** `follow` returns the caller's error if the caller goes away while the turn is not open. Once it is open
  the caller no longer matters, as in `pollWith` today.
- **An outage is asked about less often**: after 30 s without an answer the wait is five times `PollEvery`. The Traffic
  page keeps about 5,000 records, and an hour at 2 s would take 1,800 of them.

`errNothingSent` and `errTurnCeiling` both wrap `ErrGatewayUnreachable`, for which `classifyAIMError` already answers
"no fallback". So neither an outage nor the ceiling starts a provider beside a turn that may run. §9 names the case that
remains.

## 3. What a turn becomes

One function, `ended(c, requestID, reply, err) (Attempt, error)`, replaces the two paths after a submit and after a poll:

- no error: `attemptFrom`, as today;
- `errNothingSent`: returned as an error, not as an attempt. The run ends `run-not-started` and both callers of
  `superviseRun` put the card back to **READY** (`dashboard/board.go:688`, `runner.go:601`), as for any turn that was not
  started. No worker rests: `saysNothingAboutTheWorker` lists it. If an earlier step of the chain already ran, its failed
  attempt is returned instead, because the run did send something;
- an error `answered` knows (410, 404, 5xx, the ceiling): its attempt, as today;
- any other error: returned, as today.

Callers: `turn` for a chain and for a single provider, `repositoryTurn` (`dashboard/repository_dispatch.go:92`) and
`lightTurn` (`lightworkers.go:377`). `post` is `submitWith` without its repeats; it keeps its order, the answer route
first and then a plain submit when that route refuses. `lightTurn` uses the same `post`, so its own `sent` bookkeeping
goes: the table above covers what it protected. `repositoryTurn` returns every submit error as an error today; through
`ended` a 5xx becomes a `gateway-failed` attempt, as for the other turns.

**An outage must not start the same card over and over.** A READY card may be started unattended. So when a run ends with
`errNothingSent`, the store notes the time, and for 2 minutes every unattended start is refused with "ai-manager could not
be reached; automatic starts wait": in `dispatch` when it has a claim (the API pass and the auto-fix pass,
`dashboard/board.go:553`) and in the scheduler's pass (`runner.go:537`). An operator's own start is never refused by it.
The note is in memory only.

**The rest of a light worker counts from the end of the run.** `lostTurnTime` is 35 minutes from the start, and relies on
GAOS giving up after 660 s (`lightworkers.go:37`). With a longer ceiling it would be over before the run ends. It becomes
30 minutes, the time a worker lets a job run, from the run's `EndedAt`. A job starts before GAOS stops watching it, so 30 minutes
from the end always covers it.

## 4. Recovery after a restart of GAOS

`Resume` (`adapter_aimanager.go:431`) never posts. The run record holds only the base id, so a restart while step 1 runs
reads step 0's stored failure today. `Resume` therefore looks for the newest step:

1. Ask for `<id>.s7` down to `<id>.s1`, then `<id>` (8 is `maxAIChainSteps`, `dashboard/aiprofiles.go:42`): 8 GETs. It
   goes down and not up because a refused submit leaves no record, so there may be gaps. The first id that is neither
   `404` nor "cannot tell" is the newest step. "Cannot tell" is unreachable, `401` or no usable client
   (`errNoGatewayClient`): wait `PollEvery` and start again at `.s7`.
2. Running or completed: `follow` continues with that id.
3. A stored failure, or `404` for all: a POST of the old process may still be on its way. GAOS's own client gives a call
   30 s (`aimanager.go:162`), so the look is repeated every `PollEvery` until 30 s after `Resume` began, and only then
   believed. The 30 s is `AIMAdapter.SettleFor`, a field for the tests, and does not depend on the poll interval.
4. One clock, the ceiling, covers the search and `follow`. If it runs out the result is `errTurnCeiling`.

`Resume` is a caller of `ended`. `collectTurn` then does one of three things:

- **`request-lost`**: emit `TaskOrphaned`, close the run as ORPHANED and put the card back to READY at once, on a new
  session. The sleep, the 35-minute hold for a light worker and `TurnAdapter.TurnDeadline` go. The events keep their
  types and rules; the texts become "turn X on Y is unknown to the gateway, so nothing of it runs" and "Y requeued: its
  turn is unknown to the gateway".
- **an error**, for example a stored quota failure: what a supervised run does. `restWorker` for a light worker (not for
  `ErrTurnRunning`), `finishRun` with the error, then READY with `MoveNotStarted`. Today every error is treated as a lost
  turn.
- **an attempt**: `finishRun`, as today. The ceiling is one, and ends FAILED.

Recovery does not continue the chain: a stored failure of the newest step ends the run even if a later step was never
sent. A supervised turn that ai-manager accepted and then no longer knows still ends FAILED: that contradicts §1, so a
person looks at it.

A light worker still rests after a run that ended `request-lost`, because `restingLocked` reads it from the records. That
is more than §1 asks for and costs little: the card goes to another worker or the profile.

## 5. What the operator sees

| Situation | Today | After |
|---|---|---|
| ai-manager is down before the turn is sent | FAILED after 11 minutes; a light card READY at once if it could not connect | READY after about 30 s, nothing was sent; automatic starts try again every 2 minutes |
| GAOS restarts and ai-manager does not know the turn | held up to 11 minutes, 35 on a light worker | READY after about 30 s |
| the turn is queued or slow | given up at 11 minutes, the next provider starts beside it | polled until it ends |
| ai-manager is down while the turn runs | FAILED after 11 minutes, the result is lost | Running; the result is collected when it is back |
| no end 1 hour after GAOS began to watch | – | FAILED, no other provider starts |

The last row has a price: with one turn per product, a stuck turn holds the product for an hour instead of 11 minutes.
Before starting such a card again the operator should check the worker, because the turn may still run (OQ-47).

## 6. Changes

| File | Change |
|---|---|
| `dashboard/aimanager.go` | `Result`: the 404 rule |
| `dashboard/adapter_aimanager.go` | `follow`, `ended`, `SendWithin`, `SettleFor`, the two errors, `Resume`; `untilAnswered` and `pollWith` go; the default |
| `dashboard/repository_dispatch.go` | call `follow` |
| `dashboard/lightworkers.go` | `lightTurn` calls `follow`; `saysNothingAboutTheWorker`; `lostTurnTime` and `restingLocked` |
| `dashboard/turns.go` | `collectTurn`; `TurnDeadline` leaves the interface |
| `dashboard/board.go`, `runner.go`, `store_mem.go` | the 2-minute note, set in `superviseRun`, read in `dispatch` and in the scheduler's pass |
| `dashboard/modelconfig.go` | the default of `GAOS_AIM_TURN_DEADLINE`: 3600 |
| `dashboard/model.go` | the comment at `:1051` |
| `dashboard/{aimanager,aimanager_retry,turns,lightworkers,designgate}_test.go` | §7 |
| `pustaka/docs/product/decision-log.html` | D-150: replaces the waiting rule of D-060, amends point 3 of D-149 |
| `pustaka/docs/product/open-questions.html` | OQ-30 answered |
| `pustaka/docs/product/brd.html` | the rows D-19 and "Orphaned task", and `:733` |
| `pustaka/docs/architecture/gateway.html`, `system.html` | recovery, configuration, the precondition |
| `pustaka/docs/integrations/ai-manager-api.html`, `overview.html` | the calls; "up to 660 s" at `overview.html:136` |
| `pustaka/docs/assets/toc/{architecture,integrations,product}.js`, `assets/toc.js`, `changelog.html`, `README.md` | mirrors, counts, v0.110.0 |
| `pustaka/docs/product/qa-test-plan.html`, `.claude/rules/qa-test-plan.md`, `deploy/check-workspace.sh` | the register and its counts |

No event type, task status, schema statement or setting is added.

Order, each step ending with `go test ./...` in `dashboard/` passing: (1) the 404 rule and the fakes; (2) `follow`, `ended`
and the callers; (3) recovery; (4) the note and the rest; (5) the documents, ending with `go run . check ./docs` in
`pustaka/` and `./deploy/check-workspace.sh` and `./deploy/check-stacks.sh`, all without a failure.

## 7. Tests

New, in `dashboard/aimanager_retry_test.go` unless named:

| Case | Test | Asserts |
|---|---|---|
| TC-1319 | `TestNothingIsSentToAGatewayThatIsDown` | cut connections and a proxy page: zero POSTs, no second provider, the card READY, `run-not-started`; after a first step that ran, that step's failed attempt |
| TC-1320 | `TestASubmitThatNeverArrivedIsSentAgain` | the POST is lost before ai-manager reads it; the GET says 404; the second POST has the same id |
| TC-1321 | `TestARunningTurnIsNotGivenUp` | `202` for longer than `SendWithin`: completes, one provider |
| TC-1322 | `TestAnOutageKeepsTheAcceptedTurn` | unreachable, then 401, for longer than `SendWithin` after a `202`: the result is collected |
| TC-1323 | `TestAProxys404IsNotALostTurn` | a 404 without `error` is asked again |
| TC-1324 | `TestARefusedSubmitIsAskedAbout` | a 502 with a sentence on a turn that was taken: its result, one provider; on one that was not: the next provider |
| TC-1325 | `TestRecoveryAdoptsTheFallbackStep` (`turns_test.go`) | a failure under `<id>`, a turn under `<id>.s1` that appears late: the second is adopted, nothing is posted |
| TC-1326 | `TestRecoveryWaitsForTheGateway` (`turns_test.go`) | unreachable and 401 at boot: the run stays RUNNING, then its result is adopted; a stored quota failure ends READY as when supervised |
| TC-1327 | `TestAnOutagePausesUnattendedStarts` (`lightworkers_test.go`) | after nothing was sent an unattended start is refused for 2 minutes and an operator's is not |

Amended: TC-298 becomes `TestALostRequestIsRequeuedAtOnce`; TC-297 seeds its request id in the fake; TC-1302 to TC-1305 for
the POST counts and the ceiling; TC-1310 for the rest from the end of the run and no hold after a restart; TC-1316 where a
lost reply is now found by the GET and not by a second POST. Nine new Go tests, nine new register rows.

`endedGateway` and `endedPool` answer 404 with ai-manager's body, so a turn a test leaves behind still ends.
The fake gateway answers 404 for an id it was never sent, as ai-manager does.

## 8. Rejected

- **A shorter deadline.** It frees the card sooner and starts a second writer sooner.
- **Cancelling the turn.** ai-manager has no cancel (OQ-26).
- **Storing each step's id on the run.** It is a store write at every fallback, and a crash between the write and the POST
  still needs the search.
- **FAILED when nothing was sent.** A short redeploy of ai-manager would need a person for every card it met.
- **Two clocks, one for the outage and one for the turn.** It is truer to "1 hour of outage" and harder to explain; one
  clock is what the operator was told: GAOS keeps checking for up to 1 hour.
- **No ceiling.** A stuck `processing` record would hold a card for ever, and GAOS has no button to end a turn.

## 9. Not changed

A provider failure still moves the chain on, also when ai-manager stopped waiting after its own 600 s and the worker's
job goes on: that hole is ai-manager's, and older than this change; D-150 names it beside OQ-47. The poll interval of a
running turn. What the Traffic page records. The question
flow. How an operator starts a FAILED card again.
