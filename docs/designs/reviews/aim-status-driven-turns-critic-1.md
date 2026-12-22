The core idea, ask the gateway instead of guessing with a timer, is sound. The strongest case against it is that the design swaps a hold GAOS controls for facts about another repository that GAOS never checks at run time. Where those facts fail, a card goes back to READY and a second agent can start beside the first. I read code and registers only. I did not run any tests, and I could not check the ai-manager source claims in §1.

### "A refused request was not accepted" is unproven, and existing tests assert the opposite - Severity: Blocker
- Affected scope: §2 ("What `post` returned decides the next step"), §3 (light worker 5xx), §7 "Amended"
- Finding and rationale:
  - The current code deliberately treats a 5xx on a light worker's submit as "a request of this id may have been accepted", and polls it (`dashboard/lightworkers.go:386-391`, `:409-417`). §3 removes that `sent` bookkeeping.
  - `dashboard/lightworkers_test.go:890-902` asserts that a submit answered 502 is polled and its result used, with one attempt and no failure. §3 says such a submit "ends `request-lost`" today. That is false when the turn was accepted.
  - `dashboard/lightworkers_test.go:904-920` covers an answer that was taken but reported as 502, followed by a 409 on the plain submit. Today it is polled. Under the design the 409 is returned as an error, so the run ends "could not start" while the turn may be running. The worker does not rest either, because `runner.go:190` exempts `ErrTurnRunning`.
  - §1 says `Create` writes the record before the `202`. A failure between the two leaves a real record behind a 5xx.
  - On a chain, the same rule starts the next provider beside that turn.
  - Both cases belong to TC-1316, which §7 does not list as amended.
- Recommendation: After any 5xx from `post`, or a 409 that follows an uncertain answer, ask `/result` once more under the same id. Treat the refusal as final only on ai-manager's own 404. Keep the TC-1316 cases and add a chain case.

### The new 1-hour ceiling cancels the light worker's 35-minute rest - Severity: Major
- Affected scope: §2 "The ceiling", §3, §4 last paragraph
- Finding and rationale:
  - `lostTurnTime` is 35 minutes from the run's start and rests on "GAOS stops waiting after 660 s" (`lightworkers.go:37-39`).
  - `restingLocked` compares that with `StartedAt` (`lightworkers.go:187-188`). A run that ends at the 3600 s ceiling is already past it, so the worker never rests.
  - `errTurnCeiling` becomes an attempt, so `restWorker` is not called either (`runner.go:189-192`).
  - This is the one case where the turn may still be running, and the worker's place is given away at once. It contradicts D-149 clause 3.
- Recommendation: Define the rest after a ceiling explicitly, measured from when GAOS stopped watching. State it in D-150 and test it.

### The ceiling does not deliver the approved "outage of up to 1 hour" - Severity: Major
- Affected scope: Status line, §2 "The ceiling", §5 rows 4 and 5
- Finding and rationale:
  - The ceiling counts from the start of `follow`, not from the start of the outage. A turn that queued or ran for 50 minutes survives only a 10-minute outage.
  - It restarts for each chain step and for each GAOS restart, so "no end for 1 hour" is not a bound on the card.
  - At the ceiling the card is FAILED and an operator can restart it in the main workspace while the first turn may still run. The design does not mention this risk (OQ-47).
  - With the default limit of one turn per product (BR-38), one stuck turn now blocks the product for an hour instead of 11 minutes. That cost is not stated.
- Recommendation: Use a separate outage clock that resets on every real answer, plus a total ceiling. Otherwise restate the promise and have the operator approve it. Say what the operator should check before restarting a card that hit the ceiling.

### Everything depends on an unlisted assumption about the 404 body - Severity: Major
- Affected scope: §2 "A `404` needs ai-manager's `error` text", §1 facts list
- Finding and rationale:
  - Every new turn now begins with a GET that must return 404. If that 404 has no `error` field, `Result` reports a proxy, and every turn fails after 30 s with "nothing was sent".
  - The §1 list of facts read in ai-manager's source does not include the shape of this 404 body. Today the body is ignored (`aimanager.go:265-266`).
- Recommendation: Add the exact 404 body to §1 with its source location. Make a live GET of an unknown id a check before the deploy.

### The durability precondition cannot be enforced - Severity: Major
- Affected scope: §1 "Precondition", §4 step 2
- Finding and rationale:
  - The design admits that without a durable `REQUEST_REPLY_DIR` a 404 proves nothing. It still removes the only hold that covered that case.
  - The check is a one-time confirmation by the operator. Nothing records it, detects a later redeploy without the volume, or gives a fallback. No file in §6 carries it.
  - The default is a relative path, `data/requests`, which may not outlive a container.
- Recommendation: Record the precondition in the deploy documentation and D-150, with a concrete test: submit, redeploy ai-manager, GET the same id. Provide a way back to the hold, or have the operator accept the risk by name.

### The 2-second second look does not cover a POST in flight - Severity: Major
- Affected scope: §4 step 2, §5 row 2
- Finding and rationale:
  - The client allows 30 s per request (`aimanager.go:162`), so a submit can be with the proxy or ai-manager for much longer than `PollEvery`.
  - If the record is written after the second look, the card is already READY. Its next attempt has a new request id, so idempotency does not help. The result is two turns, possibly in the main workspace.
  - No test covers the second look.
- Recommendation: For a run that started recently, keep looking until at least the client timeout after `StartedAt`. Older runs can still be released at once. Add a test where the record appears late.

### A short ai-manager restart now fails cards that survive today - Severity: Major
- Affected scope: §2 "unreachable, nothing posted", §3 `errNothingSent`, §5 row 1
- Finding and rationale:
  - Today a submit is repeated for 660 s, so a redeploy of a minute or two is invisible. After this change it ends the card FAILED and blocks its desk (`runner.go:292-294`, `:351-357`), and someone must restart it.
  - Nothing was sent, so READY would be safe. Preparation failures already leave a light card READY (`lightworkers.go:246-255`).
  - The operator's recorded choice covers accepted turns only.
  - On step k above 0, "nothing was sent" is false: an earlier provider already ran. The recorded error also hides that provider's failure.
- Recommendation: Return the card to READY with a pause, or justify FAILED and get it approved. For later chain steps, word the error per step and keep the earlier failure in it.

### Traffic volume rises, but the Traffic page is listed as unchanged - Severity: Major
- Affected scope: §9
- Finding and rationale: The ai-manager stream is capped at about 5,000 records (`dashboard/traffic.go:70`, `:877`). It was sized for at most 330 polls a turn (`docs/designs/traffic-monitor.md:273`). A turn can now make 1,800 polls, so three long turns can evict the whole history, including during an outage when it is most needed.
- Recommendation: Slow the poll after the first minutes, or stop recording repeated `202` polls. Otherwise state the new retention.

### Recovery outcomes are underspecified - Severity: Nit
- Affected scope: §4
- Finding and rationale:
  - `errNoGatewayClient` until the ceiling has no stated final result.
  - `finishRun` with an error writes "could not start" (`runner.go:274`) for a recovered turn that did run.
  - A failure adopted from `.s<k>` stays recorded against step 0's provider, because `failed` sets none (`adapter_aimanager.go:501-504`).
- Recommendation: Name the result, the text and the provider for each case.

### "About 30 s" can be about 60 s, and some never-sent turns wait an hour - Severity: Nit
- Affected scope: §2 table, §5 row 1
- Finding and rationale: A GET started at 29 s can hang for its own 30 s timeout. A POST that never got a connection still counts as "posted", so that card waits for the ceiling although `errGatewayNotReached` proves nothing was sent.
- Recommendation: Bound the GETs by `SendWithin`, and keep `errGatewayNotReached` in the "nothing posted" column.

### The change list is incomplete - Severity: Nit
- Affected scope: §6, §7
- Finding and rationale:
  - `pustaka/docs/integrations/overview.html:136` ("up to 660 s") and `brd.html:733` are not listed.
  - TC-255 still says "once its deadline has passed" (`qa-test-plan.html:347`).
  - Comments that state the old rule remain at `model.go:1051` and `lightworkers.go:37-38`.
  - `repositoryTurn` returns submit failures as errors today (`repository_dispatch.go:101-103`). Through `ended`, a 5xx becomes a `gateway-failed` attempt, and the design does not say so.
- Recommendation: Add these files and the `repositoryTurn` change to §6 and §7.

**What holds up:**
- The cited lines for `RequestIDFor`, `untilAnswered`, `pollWith`, `Resume`, `collectTurn`, `restingLocked` and `maxAIChainSteps` are correct.
- The no-fallback claim for `ErrGatewayUnreachable` is correct (`adapter_aimanager.go:369-372`).
- D-150, TC-1319 to TC-1325 and v0.110.0 follow the current registers, and the test count of seven is right.

Counts: B=1 M=7 N=3
