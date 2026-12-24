# Zoom-out review: `docs/designs/ai-work-queue.md` (Revision 1)

**Rubric:** I read `docs/rules/gaos-design-review.md` and `docs/designs/README.md`. I did not open `.claude/rules/`, because my own instructions put `.claude/` off limits. I also read the relevant parts of the BRD and decision log. In the open-questions register I only ran a keyword search.

**Paraphrase:** a read-only block on the Pull requests page shows, per product, which AI turns run, on which worker and for how long, and what waits. Each row links to the existing timing sheet.

**What is solid:**
- **Reuse:** `AIProgress`, `buildLiveView`, `lightPoolLocked`, `fmtDur` and `data-timing-open` all exist and fit.
- **Store method:** one method under one read lock is justified.
- **Scope control:** there is no new event, stored field, script or page.
- **Alternatives:** both rejected options are fair.

### "Waiting" includes cards that nothing will start - Severity: Blocker
- Affected scope: §2 table, row *Waiting*, and lines 48-49 ("a free worker takes a ready card by the scheduler's own rules")
- Simplicity rationale: The premise is false in the mode this block is built for.
  - Light workers exist only under `GAOS_RUNNER=manual`: `parallelLimit` returns 1 otherwise (`dashboard/parallel.go:71`), and `lightPoolLocked` then returns no workers (`dashboard/lightworkers.go:114`).
  - Under `manual` the scheduler never dispatches (BR-56). `apiAutoPass` starts only `AutoDispatch` cards of products in `GAOS_API_AUTORUN_PRODUCTS`, within a daily cap and while the AI switch is on (`dashboard/apidispatch.go:41-75`, `106-138`).
  - `labelsAllowDispatch` checks none of this. A *Review now* that could not start can leave a READY card, and the toast says "Start it from the board" (`dashboard/reviewnow.go:625`). The queue would show that card as waiting for a worker, possibly forever.
- Recommendation: Define *Waiting* as "ready, not started" and correct lines 48-49. Mark the cards that need a person to start them, using the facts `apiClaimLocked` already checks. State what the block says when the AI switch is off or the daily cap is reached. Do not build a second scheduler explanation.

### The card set is not "pull-request cards" - Severity: Major
- Affected scope: §3.1 lines 73-74, against §4 lines 99-100
- Simplicity rationale: `DedupKey != ""` is wider than the design says.
  - It also matches `defect:` cards, API cards, bundles, staging creates and automation planners. `openPRCardsLocked` excludes each of these by name (`dashboard/prflow.go:202-207`). Repository-task cards also carry a key (`dashboard/parallel.go:164`).
  - §4 says board cards without a pull request are out of scope, so the two sections conflict.
  - Defect cards would also behave oddly. `labelsAllowDispatch` refuses every `defect:*` label (`dashboard/labels.go:189-191`), yet auto-fix starts `defect:triage` and `defect:easy` cards (BR-56). They would never show as *Waiting* and then appear in *Working*.
- Recommendation: Choose one set and name it. The smallest is the cards for which `prCardRef` (`dashboard/reviewoutcome.go:60`) gives a pull request. If every keyed card is wanted because they share the workers, say so in §2 and §4 and give defect cards a waiting rule.

### Worker chips count all products but sit under one product - Severity: Major
- Affected scope: §2 *Workers* (lines 20-21); §3.1 line 76; §3.2 lines 81-82
- Simplicity rationale: `lightUseLocked` counts places "of every product" (`dashboard/lightworkers.go:145`), and D-149 says places are counted over all products.
  - Product A can show `claude-a 2 / 2` with no working row, because product B uses both places. The same chip repeats under each product.
  - "A light worker in use" makes A's block appear because of B's work. That is also the only case where *Nothing is working or waiting* can print, since a product with no cards and no used worker gets no `QueueView`.
  - The count includes cards still being prepared (`s.starting`, lines 151-158). Those cards are still READY, so the chip says "used" while the row says *Waiting* with a dash.
- Recommendation: Print the chips once above the product parts, labelled as shared by all products. Show a product's part only when it has a card, and define the empty sentence for the whole block. Show a card in `s.starting` as *Working / Starting*.

### The details button can stop the refresh the block depends on - Severity: Major
- Affected scope: §2 lines 38-40 and 46; §3.2 lines 87-89
- Simplicity rationale: The 30-second poll is off while focus is inside `#prsLive` (`dashboard/templates/backoffice.html:1974`), and the new block sits inside it.
  - When the sheet closes, `returnFocus` focuses the opener by its `id` (`dashboard/static/app.js:203-215`). With an `id`, the queue stops updating after the first look at details, until the person clicks elsewhere.
  - Without an `id`, focus jumps to the page heading, which loses a keyboard user's place.
  - The same card can be in both the queue and the list, so an `id` built from the card alone would be duplicated.
  - The design mentions none of this, and no test covers it.
- Recommendation: Put the queue in its own polled element with its own focus rule, or state how refresh resumes after the sheet closes. Specify distinct ids for the two buttons. Add one check: open, close, and the block still refreshes.

### "Finished" is outside the stated problem and its words are incomplete - Severity: Major
- Affected scope: §2 table, row *Finished*, and lines 33-34; `AIQueue.Finished` in §3.1
- Simplicity rationale: §1 asks who has a card, since when, and what waits. Finished turns answer none of these, yet they add a one-hour window, a cap of 5, another order and more test cases.
  - The row allows only *Answered* or *Failed*. `aiProgress` also returns `asked` when the AI asked a question and `lost` (`dashboard/timing.go:646-657`). A card that needs an answer from a person would be mislabelled or left undefined.
- Recommendation: Drop *Finished* from this change; the list's review chip and the timing sheet already show results. If it stays, give the reason in §1 and add words for `asked` and `lost`.

### The problem statement misdescribes the "reviewing" chip - Severity: Nit
- Affected scope: §1 lines 8-9
- Simplicity rationale: A READY card shows "review not started", not "reviewing" (`dashboard/reviewoutcome.go:160-161`). "Reviewing" covers DISPATCHED, RUNNING and REVIEW (lines 164-165), so the real ambiguity is a sent turn waiting for a slot at ai-manager.
- Recommendation: Correct the sentence. This also separates the two waits: not sent by GAOS, and queued at ai-manager.

### Two adjacent buttons open the same sheet - Severity: Nit
- Affected scope: §2 line 44
- Simplicity rationale: The card id in the *Task* column is already a button with `data-timing-open` (`dashboard/templates/backoffice.html:2034`). A second one adds a tab stop per row for the same action.
- Recommendation: Put the *i* mark inside the existing button, or make the id plain text and keep only the *i*.

### Numbers, change list and one label are incomplete - Severity: Nit
- Affected scope: header line 3; §2 lines 33-34; §3; §6 lines 113 and 125
- Simplicity rationale:
  - The decision log ends at D-170 and the test plan at TC-1506. The design starts at D-172 and TC-1512 without explaining the gaps.
  - "A register row each" gives 4 Go rows plus 1 manual row, so TC-1512 to TC-1516, but no total is stated.
  - No single list names the changed files; the stylesheet is not named at all.
  - BR-74 says what this page shows, but the BRD is not among the registers.
  - The step list omits *ai-manager has the task* (`dashboard/timing.go:937`).
  - `labelsAllowDispatch` is at line 186, not 187.
- Recommendation: Say which change reserves the skipped numbers, state the five rows, add a file list, and say whether BR-74 changes.

Counts: B=1 M=4 N=3
