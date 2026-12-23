# Review: `docs/designs/card-live-timeline.md`, revision 1

**Strongest counter-argument.** The sheet exists to tell the operator the truth about a turn. For several real endings, the run record does not hold what §2 and §3.4 read from it. The sheet would then state something false in a confident row. The happy path is sound. The endings, the restart of polling and the refresh markup are not.

### Three rows of the reason table can never match, and one failure shows as success - Severity: Major
- Affected scope: §3.4 (`design-missing`, `review-missing`, status `TIMEOUT`); §2 "Run ended well"; TC-1356
- Finding and rationale:
  - `design-missing` and `review-missing` are never stored on a run. They appear only as text inside parser errors (`dashboard/designgate.go:132`, `:270`).
  - The run's signature is `att.Failure` (`dashboard/store_mem.go:1293`). The adapter only sets it to `turn-unsaved`, `handoff-missing`, or the codes passed to `failed` (`adapter_aimanager.go:573-586`, `:605`, `:615`).
  - An unreadable design with a valid handoff returns no gate outcome (`designgate.go:690-694`). The run is `EXITED` with no signature, so the sheet says "Finished, completed".
  - An unreadable review goes to `BLOCKED` and by design has no failure signature (`designgate.go:747-754`). It also reads as "Finished, completed".
  - Nothing in non-test code writes `RunStatusTimeout`; it is only defined (`model.go:1057`). The one-hour ceiling, `errTurnCeiling`, ends as `EXITED` with `run-not-started` (`store_mem.go:1288`, `:1326`).
  - A lost request found after a restart is both `ORPHANED` and `request-lost` (`turns.go:236`). Two rows match and no precedence is given.
  - TC-1356 would pass on hand-made records that production never creates.
- Recommendation: Build the table from what is stored. Derive the design and review cases from the task's kind, status and block reason, or drop them. Remove `TIMEOUT` or mark it as legacy. State the precedence. Have TC-1356 drive at least the design, review and ceiling cases through `finishRun`.

### "Sent to ai-manager" is ticked for turns that were never sent - Severity: Major
- Affected scope: §2 "Ended badly" and "Run ended, nothing known about the slot"; §3.4 "any other signature"
- Finding and rationale:
  - `errNothingSent` means no request left GAOS (`adapter_aimanager.go:55-58`). It is returned as an error (`:570`) and stored as `run-not-started`.
  - §3.4 has no row for that code, so it falls to "The attempt failed." §2 says nothing about row 1 in this case, and the "nothing known" line shows row 1 as passed.
  - The same code also covers `errTurnCeiling`, where the turn was sent and may still be running, as well as a final quota or credentials refusal. One sentence cannot be true for all of them.
  - This breaks the design's own promise that "Nothing is guessed".
- Recommendation: Add a `run-not-started` row that does not claim the turn was sent, for example "The attempt did not complete; GAOS has no result." Tick row 1 only when progress was heard or the signature proves receipt. If the operator must tell the cases apart, store distinct codes and add that to the change list.

### Polling stops for good while the card can go back to Working - Severity: Major
- Affected scope: §2 "polling ends by itself"; §3.6 trigger attributes
- Finding and rationale:
  - The trigger is printed only while the card is in Working, and nothing prints it again.
  - A turn that errors moves the card back to `READY` (`runner.go:609`, `turns.go:226`), and with the runner `on` the scheduler can dispatch it again. The open sheet stays on the old attempt.
  - A sheet opened on a Ready card never goes live, whoever starts the card.
  - The operator then reads a stale "Finished" or "failed" on a card that is working. That is problem 2 of §1 again.
- Recommendation: Keep a slower poll for every non-terminal status, or refresh the open sheet on the existing `task` hint, which already carries the product and task (`static/live.js:347`). Add a Ready to Working to Ready to Working case to TC-1357.

### A failed refresh leaves a frozen sheet that claims to be live - Severity: Major
- Affected scope: §2 "Last update from ai-manager 2s ago"; §3.5; §3.6; TC-1357
- Finding and rationale:
  - The 30-second silence notice is computed by the server, so it appears only if a refresh succeeds.
  - If GAOS restarts, the network drops or a 5xx arrives, htmx swaps nothing (`templates/page.html:16`). The sheet keeps "2s ago" and a running time that has stopped. §3.8 makes the changing seconds the only sign of life.
  - If the session expires, `requireBO` answers 401 with the login sheet (`handlers_bo.go:132-134`), and `page.html:16` swaps it. That sheet has z-index 60 and sits behind the dialog at 70 (`app.css:734`, `:1036`).
  - The live element is not replaced in that case, so it keeps polling every 3 seconds. The claim that polling ends by itself is false here.
- Recommendation: Specify a client-side "Not updating" state after two or three missed refreshes. For a 401 on this route, also return a `timing-live` element with no trigger and a "Sign in again" line. Test both.

### The refresh markup contradicts itself about the attempts table - Severity: Major
- Affected scope: §3.6, first sentence and last bullet; §2 "the sheet's contents refresh"
- Finding and rationale:
  - The first sentence moves all of `.modal-body` into `timing-live`, "one element inside it". The last bullet keeps the attempts table outside it until the final refresh.
  - The table sits between the status history and the cost and workflow lines (`needs.html:182-205`). One wrapper cannot hold both sides and leave the table out while §2 keeps the order unchanged.
  - The design does not say where the cost and workflow lines go, or whether they refresh.
  - The table's duration and status stay frozen under a ticking section, so the sheet shows two durations for one attempt.
  - Two engineers would build two different sheets, which README rule 6 forbids.
- Recommendation: Write out the full element tree with ids and say which response sends each element. The simpler option is to refresh everything and restore `.tm-scroll`'s `scrollLeft` after the swap.

### The time rules miss the pending state and missing times - Severity: Major
- Affected scope: §3.1 "leaves that field empty"; §3.3 "Times"; §2 table
- Finding and rationale:
  - Waiting is defined only as `StartedAt - CreatedAt`. While pending there is no `StartedAt`, yet row 2 must show "its time". The only possible formula mixes the two clocks, which the text says waiting does not do.
  - §3.1 allows `processing` with an unparsed `started_at`, which is stored as 0. "From `StartedAt` to now" is then more than 50 years. The guard covers only negative results.
  - If the last answer heard was `pending` and the turn finished before the next poll, the "Run ended well" row has no waiting or working time to show. L3 covers only a turn that both starts and ends between two polls.
- Recommendation: Define pending time as now minus `CreatedAt`, with the clock assumption stated. Show no duration whenever either end is 0. Add these three cases to TC-1356.

### The chain step is lost once the run ends - Severity: Nit
- Affected scope: §3.2 `Progress`
- Finding and rationale: `closeRun` replaces the run's request id with the last step's id (`store_mem.go:1314-1315`). `Progress` then receives `<id>.s1`, matches it as step 0 and returns 0. The times are right but the step number is wrong. The provider name may also still be the first one (`store_mem.go:1305-1306`).
- Recommendation: State that the stored id may already carry a step suffix and how the step is read from it. Test a finished fallback run.

### The first row of a retry can carry the old attempt's number - Severity: Nit
- Affected scope: §2, "Card `DISPATCHED`, or run open and nothing heard"
- Finding and rationale: The section describes "the latest attempt". A card can be `DISPATCHED` before `startRun` records the new run (`runner.go:144`), so the latest run is still the previous, ended one.
- Recommendation: Say that `DISPATCHED` takes precedence over an ended run, and what the heading shows then.

### Stopping `dragstart` on the button does nothing - Severity: Nit
- Affected scope: §3.7 "Dragging"
- Finding and rationale: The client board drags by pointer events and already ignores buttons (`vendor/sisflow/board/dnd/pointer.js:7`). On the server board the draggable element is the card (`backoffice.html:617`), so `dragstart` is dispatched on the card, not on the button inside it.
- Recommendation: Drop the two listeners and cite `pointer.js:7`. Say whether the server board needs anything.

### The cost of a refresh is not stated - Severity: Nit
- Affected scope: §3.3, §3.5
- Finding and rationale: `CardTiming` computes the timing of every card in the product under the store's read lock (`timing.go:532-549`). It now runs every 3 seconds per open sheet, not once per click.
- Recommendation: Give a measured time on a large product, or compute the workflow line only on open and on the final refresh.

### Paths and an outdated comment in the file list - Severity: Nit
- Affected scope: §3.9, last row
- Finding and rationale: The row reads as if every file were under `pustaka/docs/product/`. The changelog is `pustaka/docs/changelog.html`, and the contents files are `pustaka/docs/assets/toc.js` and `pustaka/docs/assets/toc/product.js`. The comment at `needs.html:158-161`, which calls the sheet a snapshot, becomes false.
- Recommendation: Write full paths, and list the comment as part of the `needs.html` change.

**Checked and correct**
- **202 body:** `Result` discards it (`aimanager.go:257`).
- **Turn paths:** all the listed paths reach `watch`.
- **htmx polling:** 2.0.4 accepts `every 3s [filter]` and stops polling an element that has left the page. A missing out-of-band target only raises an event.
- **404 handling:** a 404 body is swapped under this page's configuration.
- **Opening the sheet:** `app.js:49` opens any `data-timing-open`.
- **Identifiers:** D-153 and TC-1354 to TC-1359 are free in the files I searched.
- **BR-05:** respected; no event type is added.

**Not checked:** ai-manager's own source, which is outside this repository.

Counts: B=0 M=6 N=5
