I reviewed `docs/designs/aim-status-driven-turns.md` as Tech Lead under the zero-decision rule. Code paths below are relative to that worktree. I read the code but ran no tests.

### "Nothing was sent" leaves the card READY, not FAILED - Severity: Blocker
- Affected scope: §3 (`errNothingSent`), §5 rows 1 and 5, TC-1319
- Finding: §3 says that returning `errNothingSent` as an error ends the card FAILED through `superviseRun`. That is only the first half.
  - `finishRun` does set FAILED. Both production callers I read then move the card to READY with `MoveNotStarted` on any error (`dashboard/board.go:686-688`, `dashboard/runner.go:596-601`).
  - An existing test pins this: a refused submit ends READY (`dashboard/lightworkers_test.go:676-677`).
  - The operator was therefore shown a wrong outcome in §5.
  - A READY card can be started again automatically. During an outage each start can add a failed attempt about every 30 s, where today it fails once after 11 minutes.
  - TC-1319 asserts the error and the POST count but not the card's status, so it would not catch this.
- Recommendation: Decide the state and write it down.
  - If FAILED, say how the callers skip `MoveNotStarted` for this error, and add `dashboard/board.go` and `dashboard/runner.go` to §6.
  - If READY, correct §3 and §5 and state what stops an automatic restart loop (a pause or a backoff).
  - Assert the final card status in TC-1319 either way.

### Dropping the `sent` bookkeeping can start a second light turn - Severity: Major
- Affected scope: §2 ("a refused request was not accepted"), §3 (`lightTurn`)
- Finding: The answer route can be taken and still come back as a 5xx with ai-manager's own sentence.
  - Today `sent` becomes true, the plain submit gets 409, and the turn is still polled (`dashboard/lightworkers.go:386-417`). `dashboard/lightworkers_test.go:904-920` protects exactly this.
  - In the new design `post` treats that 5xx as a refusal and sends the plain submit. The 409 is then "any other error" and is returned.
  - The card goes back to READY while the first turn may still run. D-149 point 3 exists to prevent that.
- Recommendation: Define `post`'s result for "answer route 5xx, then 409". For example, treat a 5xx from the answer route as "posted" and ask `/result` before anything else. Keep the existing assertion.

### Recovery ends a live turn on errors that say nothing about it - Severity: Major
- Affected scope: §4 step 1 ("the first one that is not `404` is the turn") and "an error"
- Finding: A 401, 403 or 429 can come from the gateway itself and not from the stored turn. The code says the two 401s "look the same" (`dashboard/aimanager.go:172-173`).
  - If the credentials are refused at boot, `.s7` answers 401, is taken as "the turn", and the run ends at once.
  - Nothing has shown that the turn stopped, so the product is freed for a second writer. Today such an error holds the product until the deadline.
- Recommendation: List by status which answers identify a step and which mean "cannot tell, look again until the ceiling". 401 belongs in the second group.

### A recovered error and a supervised error end in different states - Severity: Major
- Affected scope: §4 "an error", TC-1325 ("ends the run as a supervised one")
- Finding: `finishRun` with an error leaves the card FAILED. A supervised quota failure then becomes READY through the caller (`dashboard/lightworkers_test.go:694-700`). The design names only `restWorker` and `finishRun`, so one engineer ships FAILED and another READY. Both can claim the sentence.
- Recommendation: Name the final task status for a recovered error, say whether `MoveNotStarted` applies, and assert it in TC-1325.

### `Resume` has no defined ceiling or result mapping - Severity: Major
- Affected scope: §2 ("counts from the start of `follow`"), §3 callers, §4 steps 1 and 3
- Finding: Several decisions are left open:
  - The lookup waits "until the ceiling", then `follow` starts its own ceiling. The total could be 1 hour or 2.
  - No result is given for a lookup that reaches the ceiling, either while unreachable or with `errNoGatewayClient`, which does not wrap `ErrGatewayUnreachable`.
  - `Resume` is missing from the callers of `ended`, yet `collectTurn` needs a `request-lost` attempt.
  - It is not said whether an unreachable answer halfway down the list restarts at `.s7` or continues.
- Recommendation: Give `Resume` one deadline shared with `follow`, state the result for each exit, list it as a caller of `ended`, and state the restart rule.

### After the 1-hour ceiling a light worker gets no rest - Severity: Major
- Affected scope: §2 ceiling, §3 ("both rest the worker"), §4 last paragraph
- Finding: `restingLocked` rests a `gateway-failed` worker until 35 minutes after the run's start (`dashboard/lightworkers.go:185-189`).
  - A run that ends at 60 minutes is already past that, so the worker gets a new card at once.
  - Its turn may still be running, since the ceiling is reached by a turn that never ended.
  - The constant's own comment relies on "GAOS stops waiting after 660 s" (`dashboard/lightworkers.go:37-39`), which this change makes false.
- Recommendation: Specify the rest after `errTurnCeiling`, for example counted from the end of the run. Update the comment and add a test.

### `follow` does not define cancellation or a call cut by its own deadline - Severity: Major
- Affected scope: §2
- Finding: `untilAnswered` honours the caller's context, while `pollWith` uses `context.WithoutCancel` (`dashboard/adapter_aimanager.go:402`, `:451`). The merged loop does not say which applies.
  - `do` turns any cancelled call into an unreachable error (`dashboard/aimanager.go:225-228`), so a cancelled context looks like an outage.
  - It is also open which error wins when the ceiling passes before the 30 s with nothing posted. TC-1304 sets a 100 ms deadline and hits this case.
- Recommendation: State the context rule for each phase, that a call cut by the ceiling returns `errTurnCeiling`, and the precedence between the two limits.

### The list of amended tests is incomplete - Severity: Major
- Affected scope: §7
- Finding: Existing tests outside the list conflict with the design:
  - **TC-1316** (`TestAnUnreachableGatewayRestsNobody`) expects `errGatewayNotReached` (`dashboard/lightworkers_test.go:856`), which `errNothingSent` is not said to wrap. It also expects a submit answered 502 to be polled to its result (`:892-901`), which §3 reverses.
  - **`TestRecoveryAdoptsACompletedRequest`** never posts its request (`dashboard/turns_test.go:62-80`). A fake that answers 404 for an id it was never sent breaks it, and no way to seed an id is given.
  - **`endedGateway` and `endedPool`** stop leftover turns with a 404 that has no body (`dashboard/aimanager_test.go:91-94`, `dashboard/lightworkers_test.go:137-141`). Under the new 404 rule those turns keep polling into later tests.
- Recommendation: Add these to the amended list with their new assertions. Give both helpers a 404 body with `error`, and define how a test seeds a known request id.

### No phases, exit conditions or verification commands - Severity: Major
- Affected scope: §6, §7, §1 precondition
- Finding: The work is one flat table with no order and no buildable checkpoint. Not one command with an expected result is given.
  - The documentation changes and the version bump have no check at all.
  - The safety of an immediate requeue rests on `REQUEST_REPLY_DIR` surviving a redeploy, but "the operator confirms it" has no procedure or evidence.
- Recommendation: Split the work into phases, for example the 404 rule and fakes, `follow` and `ended`, recovery, then documentation. Give each a command and expected result. Write the precondition as a concrete check that blocks the deploy.

### The file list is not an allowlist - Severity: Major
- Affected scope: §6 rows "tests" and `pustaka/docs`
- Finding: "tests" and "the register" are descriptions, not paths. These files state the old value or the version and are not named:
  - `pustaka/docs/integrations/overview.html:136` ("up to 660 s")
  - `pustaka/docs/assets/toc/integrations.js:47` ("up to 660 s")
  - `pustaka/docs/assets/toc.js:22` and `README.md:12` (0.109.0)
  - `pustaka/docs/changelog.html`
- Recommendation: List every file by its repository path, including each test file and `pustaka/docs/product/qa-test-plan.html`, with one line on what changes in each.

### A POST that never connected waits for an hour - Severity: Nit
- Affected scope: §2 ("unreachable means posted")
- Finding: `errGatewayNotReached` already proves that nothing was sent (`dashboard/aimanager.go:168-170`). If the gateway goes down between the GET and the POST, the card stays Running for up to an hour, although §5 promises about 30 s.
- Recommendation: Treat that error as "nothing posted yet", or state that the longer wait is accepted.

### New event texts are not given - Severity: Nit
- Affected scope: §4 ("The text of the events changes")
- Finding: The new wording is left to the implementer. A recovered quota failure would also read "could not start" (`dashboard/runner.go:274`), although it ran.
- Recommendation: Write out the `TaskOrphaned` and `TaskResumed` sentences, and the text for a recovered error.

Solid: the identifiers. D-150, TC-1319 to TC-1325 and v0.110.0 follow the last used values, and seven tests match seven register rows. The rejected alternatives and non-goals are real and clear.

Counts: B=1 M=9 N=2


## Triage of round 1, all four reports

Isolation: no planted marker reached a report; the control agent, with the exclusion off, reported one.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| critic: a refused request was not accepted | Blocker | PROPOSE FIX | §2: after a 5xx or 409 the GET decides; TC-1324, TC-1316 kept |
| readiness: "nothing was sent" leaves the card READY | Blocker | PROPOSE FIX | §3, §5: READY is right and now stated; the 2-minute note stops a loop; TC-1319, TC-1327 |
| comprehension, readiness: dropping `sent` | Major | PROPOSE FIX | the same fix as the critic's blocker |
| all four: no rest after the 1-hour ceiling | Major | PROPOSE FIX | §3: 30 minutes from the end of the run |
| zoom-out, critic: a short outage fails a card | Major | PROPOSE FIX | READY, §3 |
| zoom-out, critic, comprehension: "nothing was sent" on a later step | Major / Nit | PROPOSE FIX | §3: the earlier attempt is returned |
| comprehension, zoom-out, readiness: 401 in recovery is taken as the turn | Major | PROPOSE FIX | §2, §4: 401 is "cannot tell" |
| comprehension: a fallback step in flight | Major | PROPOSE FIX | §4 point 3; TC-1325 |
| comprehension, critic: 2 seconds guards the workspace | Major | PROPOSE FIX | §4: 30 s, the client's own limit |
| comprehension, critic, readiness: a POST that never connected waits an hour | Major / Nit | PROPOSE FIX | §2: `errGatewayNotReached` is not open |
| comprehension: the no-second-writer claim | Major | PROPOSE FIX | §2 limited, §9 |
| comprehension, critic, readiness: the precondition | Major | PROPOSE FIX | §1: a concrete check that blocks the deploy. No run-time check: GAOS cannot see ai-manager's disk |
| comprehension, readiness: the ceiling in `Resume` | Major | PROPOSE FIX | §4 point 4 |
| critic, zoom-out: the ceiling is not "1 hour of outage" | Major / Nit | PROPOSE FIX | §2, §5 say what it is; two clocks are in §8 |
| critic: the 404 body | Major | PROPOSE FIX | §1 facts and the check |
| critic: Traffic volume | Major | PROPOSE FIX | §2: slower during an outage. A running turn is polled as today, and ai-manager ends one after 600 s |
| readiness: a recovered error's state | Major | PROPOSE FIX | §4: READY, as supervised |
| readiness: cancelling and the ceiling's precedence | Major | PROPOSE FIX | §2 |
| comprehension, readiness: amended tests | Major | PROPOSE FIX | §7 |
| readiness: no phases or commands | Major | PROPOSE FIX | §6 |
| readiness, critic, zoom-out, comprehension: the file list | Major / Nit | PROPOSE FIX | §6. TC-255 is about a run with no request id and keeps its words |
| zoom-out: `errTurnCeiling` needs no name | Nit | DECLINE | a name costs one line and the tests read it |
| zoom-out: a 5xx before the first post | Nit | CONTEST | `RequestResult` in ai-manager answers a 5xx only for a stored failure of that id; a proxy's has no sentence and is unreachable already |
| critic: provider of a failure adopted from a later step | Nit | DECLINE | the record names the first provider, as it does today for a failed chain |
| critic, comprehension, readiness: wording, texts, terms, `repositoryTurn`, 60 s | Nit | PROPOSE FIX | Terms, §2 to §5 |
