# Design review: `card-live-timeline.md` (revision 1)

## What this proposes

1. **Client.** `AIMClient` gets a `poll` method that decodes the body of ai-manager's 202 reply (status, `created_at`, `started_at`). `Result` becomes a wrapper around it, and a bad body is never an error.
2. **Adapter.** `watch` stores that progress in memory by request id, 256 entries at most. `Progress()` returns the entry of the highest chain step known. No new outbound call is made.
3. **Store.** `MemStore.CardTiming` attaches a `Live *AIProgress` for the latest attempt. It is excluded from JSON and holds no request, session or workspace id.
4. **Sheet.** The timing sheet gains a first section, "AI progress", with four rows: sent, waited, working, finished. Failures get a fixed sentence per reason code.
5. **Route.** `GET /ui/timing/{id}/{taskId}/live` re-renders the sheet's content every 3 seconds while the card is in Working. When the card leaves Working, the response carries no trigger and polling ends.
6. **Entry point.** An always-visible `i` button goes on every card and table row, beside the existing chip.
7. **Tests.** There are five Go cases and one manual browser case.

I could not paraphrase the last bullet of §3.6 consistently with the rest of the document. See the Blocker.

## How the existing system works, per this document

- A lead-time chip opens a read-only snapshot sheet.
- Every AI turn is submitted to ai-manager, then polled by request id about every 2 seconds. The 202 body is discarded, so GAOS shows `RUNNING` for both queued and working turns.
- A provider fallback reuses the attempt under the suffixes `.s1`, `.s2`. The run record names the first provider until the run ends.

**Checked and correct:**
- The 202 body is dropped at `aimanager.go:257`.
- All six cited `follow`/`watch` call sites exist.
- The Working column is at `board.go:168`, the run statuses at `model.go:1054-1059`, and the `AttemptTiming` allowlist at `timing.go:72-77`.
- `page.html:16` swaps 4xx bodies, so the 404 design in §3.5 works.
- D-153 and TC-1354 onward are free.

**Not checkable here:** ai-manager's 202 contract. The document says so itself.

## Findings

### The attempts table is both inside and outside the refreshed element - Severity: Blocker
- Affected scope: §3.6 (opening sentence and last bullet), §2 ("the sheet's contents refresh every 3 seconds")
- Finding: These statements cannot all hold.
  - §3.6 first says the content of `.modal-body` moves into `timing-live`, "one element". Its last bullet then puts the attempts table outside that element "when it is not the last refresh", in `tmRuns-…`, sent only on the final refresh.
  - In the current template the table sits between the status history and the cost and workflow lines (`needs.html:182-205`). One element cannot hold the content on both sides of a table it excludes. The document gives no new order and does not say where the cost and workflow lines go.
  - "Outside when it is not the last refresh" suggests the DOM structure changes on the last refresh.
  - A frozen table contradicts §2. While AI progress ticks, the table keeps an old status and duration. A sheet opened before the run record exists can show "Attempt 1" above "No attempt has run yet."
- Recommendation: Give the full element tree of `.modal-body`: each wrapper, its id, its order, and which response sends it. Either refresh the table live and preserve its scroll another way, or state in §2 that the table updates only at the end and say what it shows until then.

### Row 1 says "Sent" or "Sending" when that is false - Severity: Major
- Affected scope: §2 table (rows "run open and nothing heard", "Ended badly", "Run ended, nothing known"), §3.4, L2
- Finding: The table promises "Nothing is guessed", but three cases break that.
  - **Never sent.** When ai-manager is unreachable, `errNothingSent` still closes the run record, with signature `run-not-started` (`store_mem.go:1320-1327`). The sheet then shows a done "Sent to ai-manager" for a turn that never left GAOS.
  - **Watched to the limit.** `errTurnCeiling` (one hour by default) is not handled by `answered` (`adapter_aimanager.go:568-582`), so it ends with the same `run-not-started` signature. The signature alone cannot separate "never sent" from "ran for an hour".
  - **Restart during an outage.** `Resume` loops in `newestStep` and does not reach `watch` while the gateway is unreachable (`adapter_aimanager.go:505-528`). Nothing is heard, so a turn that may have been running for minutes reads "Sending to ai-manager".
- Recommendation: Add table rows for "not sent" and "resumed, nothing heard yet". Say which recorded fact separates a turn that was not sent from one that hit the ceiling. If no such fact exists, use wording that is true for both, and do not mark row 1 done.

### The reason table lists codes no run carries, and misses real outcomes - Severity: Major
- Affected scope: §3.4, TC-1356
- Finding: I compared the table with every place a run's status and signature are written.
  - **`TIMEOUT` is never written.** The constant appears only in `model.go:1057`. A turn that reaches the deadline ends as `EXITED` with `run-not-started`, so the user reads "The attempt failed.", not "The attempt took too long."
  - **`design-missing` and `review-missing` are never run signatures.** They appear only in parser error text (`designgate.go`). `Attempt.Failure` is set only to the handoff, unsaved-turn, session, request and gateway codes. A design reply with a valid handoff but no design block therefore has an empty signature, and the sheet shows it as "Finished, completed".
  - **`ORPHANED` overlaps `request-lost`.** `turns.go:236` always sets the two together. Both rows match and no precedence is given.
  - **A `blocked` handoff is not covered.** It moves the card to Blocked with no failure signature (`runner.go:302-303`), so it also reads as "Finished".
  - TC-1356 asserts one case per table line. It would pass on hand-made records that production never creates.
- Recommendation: Rebuild the table from the write sites and state the match order. Add `run-not-started` and the blocked handoff. Decide how a reply rejected by the design gate is shown, and from which field.

### The precedence of the situation table is not stated - Severity: Nit
- Affected scope: §2 table, §3.3
- Finding: On a retry the card becomes `DISPATCHED` before the new run is recorded (`board.go:676`, then `runner.go:144`). In that short window "Card `DISPATCHED`" and "Ended badly" both match, and "latest attempt" still means the previous one.
- Recommendation: Say the rows are evaluated top to bottom, and which attempt number the heading shows in this window.

### The chain step number is lost when a fallback run ends - Severity: Nit
- Affected scope: §3.2 (`Progress`), §2 ("backup provider 1")
- Finding: `closeRun` overwrites the run's `RequestID` with the step's own id (`store_mem.go:1314-1316`). After the end, `Progress("….s1")` matches at k=0 and returns step 0, so the heading no longer says a backup was used.
- Recommendation: Say which id is passed to `Progress` after the end, or derive the base id from the run id. Add this case to TC-1355.

### An open sheet stops following a card that is requeued - Severity: Nit
- Affected scope: §2 ("polling ends by itself"), §6
- Finding: A turn that did not start moves the card back to Ready, and the runner may start it again. If a refresh lands in that gap, polling ends for good and the sheet goes stale without saying so. The same holds for a sheet opened in Ready.
- Recommendation: List it as a limit, or keep polling in Ready when the runner is `on`.

### Stopping `dragstart` on the button has no effect on the server board - Severity: Nit
- Affected scope: §3.7 "Dragging"
- Finding: On the server board the draggable element is `.board-card` (`backoffice.html:617`). A native `dragstart` is dispatched at that element, not at a button inside it, so a listener on the button never sees it. On the client board the library already ignores buttons (`vendor/sisflow/board/dnd/pointer.js:7`).
- Recommendation: State the mechanism for each board. For the server board, cancel the drag in the delegated `dragstart` handler (`app.js:815`) when the press began on the button. `app.js` would then join §3.9.

### The screen-reader announcement replaces its own live region - Severity: Nit
- Affected scope: §3.6 (`tmSay`), TC-1359
- Finding: If the route sends the `<p role="status">` with `hx-swap-oob="true"`, the element itself is replaced. Screen readers announce text changes inside an existing live region more reliably than a new region. The swap mode is not stated, and no test covers the announcement.
- Recommendation: Specify an `innerHTML` out-of-band swap into the existing element, and add a screen-reader step to TC-1359.

### One line reference is off by one - Severity: Nit
- Affected scope: §2 (`runner.go:147`)
- Finding: The provider is set on line 146. Line 147 holds `StartedAt` and `RequestID`.
- Recommendation: Cite `runner.go:146`.

§3.1, §3.5 and §4 are solid: the claims I checked in them hold, and the rejected alternatives have real reasons.

Counts: B=1 M=2 N=6
