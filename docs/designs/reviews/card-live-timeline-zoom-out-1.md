# Zoom-out review: `docs/designs/card-live-timeline.md`, revision 1

**Paraphrase.** The timing sheet becomes easier to find through an `i` button. It also gains a live "AI progress" section, fed by the 202 body that `Result` already receives and discards.

The core idea is sound and small. It adds no outbound call, event type or schema statement. The problems are in the refresh design and the reason table.

### The refresh covers the whole sheet when only one section is live - Severity: Major
- Affected scope: §3.6 (first paragraph and last bullet), §3.5, §2 ("stay as they are, below it")
- Simplicity rationale:
  - The live data is the four-row AI progress section, but the design polls all of `.modal-body`. It then needs exceptions to undo that: a separate `tmRuns` element sent only on the final refresh, a separate `tmStatus`, and a separate `tmSay`.
  - The text contradicts itself. The body's content "moves into `timing-live`, one element", yet the attempts table is "outside `timing-live`".
  - That table sits between the status history and the workflow line (`dashboard/templates/needs.html:182-205`). One element cannot hold what is above and below it while the table stays outside, unless the sheet is reordered. §2 says it is not. Two engineers would build two layouts.
  - During the poll, the frozen table would also show an old duration beside live totals.
- Recommendation:
  - Make `timing-live` the AI progress section only, and leave the rest of the sheet untouched while polling.
  - When the card leaves Working, send the rest of the body and the header status once.
  - Say where each element sits in the sheet's order.
  - Follow the existing pattern (`#afLive`, `#prsLive`, `#trafficLive` in `dashboard/templates/backoffice.html:1650, 1902, 2157`: an `OOB` flag, a `PollURL` and one element). The design does not mention it.

### Polling stops for good the first time the card leaves Working - Severity: Major
- Affected scope: §2 ("polling ends by itself"), §3.6 (first bullet), §6
- Simplicity rationale:
  - The root problem is that the sheet is a snapshot, and it stays one whenever the card is not in Working at that moment.
  - With the runner on, a Ready card starts "automatically within a few seconds" (`dashboard/templates/backoffice.html:656`). A sheet opened in Ready never notices.
  - A card can also return to Ready by itself after a lost request (`dashboard/turns.go:239`) or a recovered turn that ended in an error (`dashboard/turns.go:226`). The open sheet would then show the old attempt's failure while the next attempt runs.
  - No limit in §6 says this.
- Recommendation: Use one simple rule, such as printing the trigger until the card is `DONE` or `CANCELED`, perhaps at a slower interval outside Working. Alternatively, use the `task` hint that already reaches the browser with product and task (`dashboard/static/live.js:261`) to refresh the open sheet. §4 rejects sending progress over the stream but never considers this existing hint. If neither is wanted, state the gap as a limit.

### The reason table has rows that cannot occur and misses the common failure - Severity: Major
- Affected scope: §3.4, and TC-1356, which tests every line of it
- Simplicity rationale:
  - **`TIMEOUT` is never written.** The only non-test use of `RunStatusTimeout` is its definition (`dashboard/model.go:1057`).
  - **A real deadline takes another path.** It returns `errTurnCeiling`, which `answered` does not turn into an outcome (`dashboard/adapter_aimanager.go:568-582`). The run then closes as `EXITED` with `run-not-started` (`dashboard/store_mem.go:1288, 1326`).
  - **The result misleads.** The operator reads "The attempt failed", although the code says "the turn may still be running" (`dashboard/adapter_aimanager.go:56`).
  - **`run-not-started` is not in the table.** It also covers a gateway that was never reached.
  - **`ORPHANED` overlaps `request-lost`.** The only place that writes `ORPHANED` also sets that signature (`dashboard/turns.go:236`), so both rows match and no precedence is given.
- Recommendation: Drop the `TIMEOUT` row. Merge `ORPHANED` into `request-lost`, or state that the signature wins. Add `run-not-started` with a sentence true for all its causes, for example "GAOS got no result for this attempt. The AI may still be running." If a deadline needs its own sentence, the design must say how it is recorded.

### The announcement mechanism is heavy and may stay silent - Severity: Nit
- Affected scope: §3.6 (the `tmSay` bullet), §3.5
- Simplicity rationale: It needs five codes, a `said` query parameter and a conditional element. If `tmSay` is sent with `hx-swap-oob="true"`, the live region itself is replaced, and screen readers often do not announce a newly inserted region. The design does not name the swap style.
- Recommendation: Keep the `role="status"` element in place and swap only its text (`hx-swap-oob="innerHTML"`). Add a screen-reader check to TC-1359.

### The drag guard repeats what the library does - Severity: Nit
- Affected scope: §3.7, "Dragging"
- Simplicity rationale: The vendored board already ignores a press that starts on a button (`dashboard/static/vendor/sisflow/board/dnd/pointer.js:7, 126`), and `dashboard/static/board.js:19` relies on it. The client board does not use native `dragstart`. On the server board the draggable element is the card (`dashboard/templates/backoffice.html:617`), so `dragstart` fires on the card, not the button.
- Recommendation: Remove both listeners from the client button and keep the manual check. If the server board needs a guard, put it in the existing handler at `dashboard/static/app.js:815`.

### "Always four rows" is not true - Severity: Nit
- Affected scope: §2, the sentence above the table
- Simplicity rationale: The table itself has "No rows" and "Rows 1 and 4 only".
- Recommendation: Say "up to four rows", and name the two exceptions.

### Pixel and pseudo-element detail in a design - Severity: Nit
- Affected scope: §3.7 ("Place", "Size"), §3.8
- Simplicity rationale: Values such as `right:42px`, `padding-right:34px` and the `::after` target are implementation detail. They hide the decisions that matter: always visible, no overlap with the title or the `⋯` trigger, and a 32px target.
- Recommendation: Keep those three requirements and leave the values to the code. `.info-btn` is already a 22px circle (`dashboard/static/app.css:2213`), so say it is reused.

**Checked and solid**
- **Data source:** `Result` does discard the 202 body (`dashboard/aimanager.go:257`), and every listed turn path does go through `watch`.
- **404 answer:** the page's htmx settings swap 4xx responses (`dashboard/templates/page.html:16`), so the 404 fragment will land.
- **Alternatives:** the separate status call, the stored waiting time and the popover are fairly stated and rightly rejected.
- **Size:** the design states no file total. I count 20 files from §3.9 (9 code, template and static files, 3 test files, 8 register files), and 6 test cases, which matches TC-1354 to TC-1359.

**Not checked:** ai-manager's own contract, whose source is outside this repository, as the design says.

Counts: B=0 M=3 N=4
