I found no Blockers. The five Majors are all cases where the sheet would show the operator something untrue, or freeze without saying so. "Repo" below means `/home/ardi/devel/projects/ardihikaru/my-projects/gaos-live-timeline`.

### `run-not-started` covers definite refusals, so its sentence is false for them - Severity: Major
- Affected scope: §3.4 (last row and `gateway-failed`), §4 last bullet, §6 L4
- Finding and rationale: The design says `run-not-started` stands for two cases, "never sent" and "watched too long", and that one sentence is true of both. The code stores it for more than that.
  - `answered` (`dashboard/adapter_aimanager.go:568-582`) handles only session gone, request unknown and transient errors. Every other error becomes `run-not-started` (`dashboard/store_mem.go:1320-1327`).
  - These others include `ErrQuotaExhausted`, `errCredentialsRefused` on a refused post, `ErrWorkspaceInactive`, `ErrModelNotOffered` and `ErrTurnRunning` (`dashboard/aimanager.go:286-304`). They also include the switch being off and no client being configured.
  - A quota failure on the last or only provider, after a 202 was heard, would read "GAOS got no result… The AI may still be running." In fact ai-manager said the turn failed. If the post itself was refused, it reads "ai-manager may not have received it", when ai-manager received it and refused it.
  - The first sentence tells the operator to wait for a turn that is over.
  - `gateway-failed` has a similar gap. A post refused with a 5xx, then a `/result` of "unknown", returns the refusal (`adapter_aimanager.go:432-446`). The sheet would then say "the AI call failed" with label `failed`, although no AI call was accepted.
- Recommendation: List every error that ends as each signature. Then do one of two things:
  - Store distinct codes, at least for "refused by ai-manager" and "ceiling reached".
  - Use wording that is true of all of them, such as "This attempt ended without a result. GAOS did not record why." Drop "may still be running" unless the ceiling is known to be the cause.

  Correct L4 and the §4 bullet, and add quota and refused-post cases to TC-1356.

### "GAOS blocked the card. The reason is on the card." is false when the AI reported itself blocked - Severity: Major
- Affected scope: §2, line 9 and its note
- Finding and rationale:
  - An implementation turn whose handoff says `blocked` moves the card to `BLOCKED` with no failure signature (`dashboard/runner.go:302-303`). That is the AI's own statement, not GAOS's.
  - On that path `finishRun` writes `BlockReason` only when there is a gate outcome (`runner.go:330-336`). The card shows a reason only if `BlockReason` is set (`dashboard/sendback.go:390-392`). So the sheet points to a reason that is not there.
  - A scheduler refusal of a later dispatch also blocks the card, and writes the reason on the desk rather than the card (`runner.go:785-808`).
  - The note says the line covers "a design or a review GAOS could not read". For a design, the gate returns no outcome (`dashboard/designgate.go:690-695`). With a valid handoff the card goes to `REVIEW`, so line 9 adds nothing.
- Recommendation: Say "The card is blocked", and add "The reason is on the card" only when `BlockReason` is not empty. Give the AI-reported block its own sentence, or say plainly that the sheet cannot tell. Correct the note about unreadable designs, and test all three paths.

### A proxy's 404 freezes the section with no warning - Severity: Major
- Affected scope: §3.6, failure handling; TC-1359
- Finding and rationale:
  - The failure rule covers no answer, a timeout, a 5xx and a 401. The repository's own comment records that "a proxy with no backend answers 404 too" (`dashboard/aimanager.go:266`), and GAOS is itself served behind Traefik.
  - The page's htmx config swaps every 2xx, 3xx and 4xx response except 204 and does not flag it as an error (`dashboard/templates/page.html:16`).
  - A plain-text 404 during a redeploy therefore goes into `#sink`, contains no `tmLive`, and raises no error event. The sheet keeps showing "AI is working 1m 12s… Last update 2s ago". This is the stale state the feature is meant to remove.
  - Any other 4xx without the section behaves the same way.
- Recommendation: Define failure by outcome. After a `.tm-live` request ends, if the status is not 401 and the response did not replace the section, show "Not updating". Add a bare-404 case to TC-1359, because stopping GAOS locally only tests a refused connection.

### The sheet still shows two conflicting "AI working" times - Severity: Major
- Affected scope: §2, "The rest of the sheet"; §1 item 3
- Finding and rationale: The design says the sheet "never shows two durations for one attempt" because the open attempt reads "in progress". Two other numbers remain in the frozen part.
  - The totals tile is labelled "AI working" (`dashboard/timing.go:600`). It counts all `DISPATCHED` and `RUNNING` time, including the wait for a slot (`timing.go:26`, `:119-122`).
  - The open history row says "now — X so far" (`dashboard/templates/needs.html:189`).
  - A pending card could show "Waiting for a free slot 5m" above "AI working 2m". The tile repeats the confusion that §1 item 3 sets out to fix.
- Recommendation: Specify what these two places show while an attempt is open. For example, rename the tile "With the AI (waiting and working)", and mark the lower part "as of <time>" or drop the open row's running duration. Correct the "never shows two durations" claim.

### "Run open", "run ended" and the last line are not defined - Severity: Major
- Affected scope: §2 table and the notes under it; §3.3
- Finding and rationale: The table depends on "run open" and "run ended", but the design never says whether that is read from `EndedAt` or from `Status`.
  - Lines 8 and 9 treat any ended run with no signature as answered. A stored `KILLED`, `TIMEOUT` or `ORPHANED` run with no signature would read "✓ The AI answered". `dashboard/model.go:1059` says `KILLED` is kept for old records.
  - The "Last update from ai-manager" line is defined only for lines 4 and 5. For ended, lost, contacting and starting states, two engineers would build different things. A finished card could show "Last update 3h ago".
  - `docs/designs/README.md` rule 6 does not allow this ambiguity.
- Recommendation: Define open as `STARTED` or `RUNNING` with `EndedAt == 0`. Require `EXITED` for lines 8 and 9, and send any other ended status without a signature to the "no result" sentence. State which lines show the last-update line.

### Focus after an expired session is not specified - Severity: Nit
- Affected scope: §3.6, the 401 case
- Finding and rationale: The existing `closeModal` returns focus to the element that opened the sheet (`dashboard/static/app.js:210`, `:223-235`). Here that element is behind the sign-in sheet, and nothing in the design moves focus to the form.
- Recommendation: On a 401, close without `returnFocus` and focus `#loginUser`. Add this to TC-1359.

### The heading hides the provider once it is known - Severity: Nit
- Affected scope: §2, heading rule
- Finding and rationale: "Backup provider k" is justified because the run may still name the first provider. Once the run ends, `closeRun` normally records the provider that answered (`dashboard/store_mem.go:1300-1309`), but the heading still hides it.
- Recommendation: Use "backup provider k" only while the run is open, and the recorded provider after it ends.

### The cost claim leaves out the page view - Severity: Nit
- Affected scope: §3.5, "one scan of the tasks and one of the runs"
- Finding and rationale: The current sheet handler calls `newView`, which takes a full store snapshot and counts needs and notices (`dashboard/main.go:1014-1028`). An implementer copying that handler would break the claim on every 3-second poll.
- Recommendation: State that the live handler renders from its own small view and does not call `newView` or `fail`.

**Checked and sound**
- **htmx:** polling with a filter already has a precedent on this page (`backoffice.html:1650`). An out-of-band element with no match is dropped, as §3.6 says.
- **Client board:** `cardFace` may return an array, and drags that start on a button are ignored.
- **Adapter:** all turn types reach `watch`. The lock order holds.
- **Session:** the session has a fixed 12-hour life, so polling does not extend it.
- **Counts:** the "From" values I checked match the README, the decision log, `toc.js` and `check-workspace.sh`. The arithmetic is right. I did not open `.claude/rules/qa-test-plan.md`.
- **Business rules:** I found no conflict with BR-05 or OQ-26.

ai-manager's 202 contract is labelled in the design as not checkable from this repository, and I could not confirm it.

Counts: B=0 M=5 N=3
