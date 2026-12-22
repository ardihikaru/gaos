I checked rev 4 against the code. Five of the seven findings are resolved, and findings 1 and 6 are partly resolved. There is no new Blocker, but there are three new Majors. Bare file names are in `dashboard/`; "design" is `docs/designs/light-worker-pool.md` in the same worktree.

## Previous findings

1. **Unreachable gateway during a turn (Blocker): resolved for supervised turns.** Submit errors now return before `answered`, and an unanswered poll is repeated. The recovery path and submit 5xx are still wrong (first two Majors below).
2. **Undefined refusal: resolved.** `startWait` leaves `dispatch` before `refuseDispatch` (`board.go:604`), and first-row errors keep the 10-minute pause.
3. **`restWorker` cannot see errors: resolved.** `Unwrap` and the two sentinels cover the cases I named.
4. **Dropped connections: resolved.** `ClientFor` builds a new transport on each call (`aiprofiles.go:854`), so preparation starts with a fresh dial. `recordingTransport` passes the request through unchanged (`traffic.go:347`), so the `GotConn` trace survives.
5. **"Latest run": resolved.** Any lost run counts, and TC-1306 tests it.
6. **Merge path: the leak is closed,** but the fix drops valid reviews (third Major below).
7. **Missing files: resolved.** `closeRun` can apply its rule from the run record and the current vendors.

## New findings

### A recovered turn still dies on one refused poll - Severity: Major
- Affected scope: design:74, 105-112, 124
- Finding and rationale: "Submit and poll" covers "a light worker's turn", but §3.3 says boot recovery "needs no change".
  - Recovery calls `Resume`, then `pollWith` (`adapter_aimanager.go:394`). Its packet is rebuilt without a `Worker` (`turns.go:208`), so the adapter cannot tell that this is a light worker's turn.
  - One refused connection goes through `answered` and returns `gateway-failed` with a nil error (`:414-417`). `collectTurn` handles only an error or `request-lost` (`turns.go:226`), so it calls `finishRun`.
  - If GAOS and the gateway restart together, the card goes to `FAILED` at the first poll. The worker may still be finishing the job, and its result is discarded. TC-1312 does not name recovery.
- Recommendation: Pass the light-worker fact to `Resume`, for example in `RunRecord.Detail`, and use the same poll rule. Add a recovery case.

### A 5xx on submit is assumed to mean "nothing runs" - Severity: Major
- Affected scope: design:109; TC-1308
- Finding and rationale: The design gives no evidence that a 5xx always comes before acceptance.
  - `statusError` maps every status from 500 up to the same error (`aimanager.go:255-256`), including a 502 or 504 from anything in front of the gateway. That case is as uncertain as the next row, "a connection, and then no answer", which polls.
  - Today a submit 5xx ends `FAILED` (`adapter_aimanager.go:444-445`) and waits for the operator. Rev 4 returns the card to `READY`, so the unattended pass can start it elsewhere under a new request id.
  - If the first request was accepted, the review posts twice, which design:126 calls the worse outcome. I did not verify whether a proxy stands in front of the gateway.
- Recommendation: Treat a 5xx on submit like "no answer" and poll the same id. Otherwise limit the row to statuses the gateway is shown to send before accepting, and label that as an assumption.

### A failed lookup at merge permanently drops the review - Severity: Major
- Affected scope: design:136; TC-1314
- Finding and rationale: On a merge event, `mergedPR` is assigned even when the lookup failed (`prflow.go:616-620`).
  - A transient error is retried only when unit checks are on (`:623-627`). Otherwise the empty value continues to planning.
  - Under the new rule, an empty association and repository fail `prSourceOK`. A single 502 from the forge therefore suppresses "Review at merge" for a trusted member. `handle` then returns `flowDone` (`:685`), so the event is never replayed.
  - The open path does this correctly: it returns `flowRetry` for a transient error (`:635-637`).
- Recommendation: With the setting on, return `flowRetry` on a transient lookup error before applying `prSourceOK`. Test a failed lookup separately from an empty association.

### TC-1312 asserts a pause the text does not provide - Severity: Nit
- Affected scope: design:88, 187
- Finding and rationale: The test expects the 10-minute product pause after an unreachable gateway "in preparation and on submit". The table grants it only in preparation. Submit runs in a goroutine after `dispatch` has returned success (`board.go:651-658`), so `apiAutoPass` cannot see that error. The next preparation would set the pause.
- Recommendation: Limit the assertion to preparation, or specify how a submit failure sets the pause.

Counts: B=0 M=3 N=1
