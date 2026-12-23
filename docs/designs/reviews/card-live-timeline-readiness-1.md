# Readiness review: `docs/designs/card-live-timeline.md` (revision 1)

I checked the design against the code at the reviewed root. The client, adapter and store sections (§3.1 to §3.3) are close to implementable. The sheet's structure, the row states and the delivery plan are not.

### The sheet's DOM structure contradicts itself - Severity: Blocker
- Affected scope: §3.6 (opening sentence and last bullet), §3.5, §2 ("stay as they are, below it")
- Finding: Four statements cannot all be true.
  - "The content of `.modal-body` moves into `timing-live`, one element inside it."
  - The attempts table is outside `timing-live` and is sent only on the final refresh, as `tmRuns-…`.
  - The totals, history, attempts and workflow line keep their order. Today the attempts table sits between the status history and the workflow line (`dashboard/templates/needs.html:182-205`). One wrapper cannot hold what is above and below the table and still leave the table out.
  - The route "renders the template `timing-live` alone" (§3.5), yet §3.6 has it also send `tmStatus`, `tmSay` and `tmRuns`.

  §2 also says "the sheet's contents refresh every 3 seconds". The open attempt's duration and status would then stay frozen while the totals beside it move. Two engineers would build different sheets.
- Recommendation: Give the full skeleton of the sheet and of the route's response: every element, its id, its order, and which response carries it (sheet, refresh, final refresh, 404). Say whether the "Attempts" heading, the cost line and "No attempt has run yet" are inside `tmRuns`. State that the open attempt's row does not tick, or make it tick.

### Row states are undefined or false for failed and never-sent runs - Severity: Major
- Affected scope: §2 table, §3.4
- Finding: "There are always four rows" conflicts with "No rows" and "Rows 1 and 4 only" in the same section. "Ended badly" defines only row 4, so rows 1 to 3 are open for a run that failed while pending or while processing.

  A run where nothing was sent is closed as `run-not-started` (`dashboard/store_mem.go:1320-1327`, from `errNothingSent`). It falls under "nothing known about the slot: rows 1 and 4", so row 1 would show "✓ Sent to ai-manager". That is false, and the design promises "Nothing is guessed".
- Recommendation: Replace the table with a matrix of situation against the mark, words and time of each of the four rows. Add a separate line for `run-not-started`, where row 1 must not be done. Correct the "always four rows" sentence.

### Two rows of the reason table can never apply as written - Severity: Major
- Affected scope: §3.4, TC-1356
- Finding:
  - **`TIMEOUT`:** no non-test code assigns `RunStatusTimeout`; it appears only at its definition (`dashboard/model.go:1057`). `closeRun` always writes `EXITED`. A turn that reaches the ceiling returns `errTurnCeiling` and ends as `run-not-started`, so the operator reads "The attempt failed", not "The attempt took too long".
  - **`ORPHANED`:** it is always written together with `request-lost` (`dashboard/turns.go:236`). Both rows match, they carry different sentences, and no precedence is given.

  TC-1356 asserts one case per line, so it would pass on hand-made records while the live product never shows those sentences.
- Recommendation: State the precedence between status and signature. Either record a distinct signature for the ceiling and list that change and its file, or drop the timeout sentence. Add `run-not-started` as its own row.

### No phases, exit conditions or verification commands - Severity: Major
- Affected scope: whole document; §3.9 and §5
- Finding: The work covers 10 dashboard code and template files, 3 test files and the registers, with no order, no checkpoints and no statement that each step leaves the tree buildable. No command is given with an expected result. §3.8 (style) and the register row of §3.9 have no named check at all, although `deploy/check-workspace.sh` exists for the registers.
- Recommendation: Add phases with exit conditions, for example:
  1. Client and adapter, with TC-1354 and TC-1355 green.
  2. Store and view model, with TC-1356.
  3. Route and template, with TC-1357.
  4. Button and CSS, with TC-1358 and TC-1359.
  5. Registers, with `deploy/check-workspace.sh` clean.

  Name the exact command and expected result for each.

### Register values and the decision text are not stated - Severity: Major
- Affected scope: header line 5, §3.9 last row
- Finding: D-153 is claimed, but the text of the decision is nowhere in the design, so the implementer must write it. The row says only "the registers and their counts". `deploy/check-workspace.sh` pins these figures as literals: 1177 Go tests (lines 118-119), "one thousand three hundred and forty-four" cases (133-134) and "One hundred and fifty-one entries" (135). `docs/designs/README.md` rule 4 requires the arithmetic to be written down.
- Recommendation: Write the D-153 row text. State the new values: 5 new Go tests make 1182, 6 new cases make 1350, and one new decision makes one hundred and fifty-two entries. Say they are recomputed at the last rebase.

### Polling is not ended for a lost session or a server error - Severity: Major
- Affected scope: §3.5, §3.6, TC-1357
- Finding: Only the 404 stops the poll. After the session expires, the gate answers 401 with `login-sheet`, an out-of-band swap of `#loginSheet`. The page's htmx config swaps 4xx bodies (`dashboard/templates/page.html:16`), but `timing-live` is not replaced, so its trigger survives. The login sheet is redrawn every 3 seconds behind the open modal (`.sheet` is z-index 60, `.modal-back` is 70). The operator sees only a sheet that has stopped changing. A 5xx has no stated behaviour either.
- Recommendation: Specify the result for 401 and 5xx: whether polling stops, what the sheet says, and whether the modal closes. Add both to TC-1357.

### Times and heading are left open - Severity: Major
- Affected scope: §2 mock-up and table, §3.3 "Times"
- Finding: Several displayed values have no defined source.
  - Row 1 shows a clock time, but not whether it is the run's `StartedAt` or ai-manager's `CreatedAt`.
  - Row 4 has "its time", which could be a clock time or a duration.
  - The waiting time while still `pending` is undefined, because `StartedAt - CreatedAt` needs a `StartedAt`.
  - When a card is `DISPATCHED` for a retry, the latest run record is still the previous, ended attempt. The new record is written later, in `superviseRun` (`dashboard/runner.go:144`). The heading's attempt number and provider are therefore undefined in that window.
- Recommendation: Give one formula per row and state. Define the heading for `DISPATCHED` with no record yet, for example "Attempt n+1" with no provider.

### Register paths are not exact - Severity: Nit
- Affected scope: §3.9 last row
- Finding: Read as written, `changelog.html` and `assets/…` sit under `pustaka/docs/product/`. The real files are `pustaka/docs/changelog.html`, `pustaka/docs/assets/toc.js` and `pustaka/docs/assets/toc/product.js`. This list cannot serve as a write allowlist.
- Recommendation: Write every path in full from the repository root.

### The drag rule does not work on the server board - Severity: Nit
- Affected scope: §3.7 "Dragging"
- Finding: The bullet does not say which board it covers. On the client board the library already ignores buttons (`dashboard/static/vendor/sisflow/board/dnd/pointer.js:7,126`), so no handler is needed. On the server board the draggable element is the card (`dashboard/templates/backoffice.html:617`), so `dragstart` is dispatched on the card and a listener on the button does not receive it.
- Recommendation: Limit the bullet to the client board and drop the redundant handlers, or specify a server-board mechanism in `dashboard/static/app.js` and add that file to §3.9.

### Button placement is undefined for a waiting card - Severity: Nit
- Affected scope: §3.7 "Place"
- Finding: For `AWAITING_INPUT`, `cardFace` returns the "Needs you" badge followed by the face (`dashboard/static/board.js:464`). The corner beside the title is then not the card's top right corner. The design gives no offsets and does not name the element the button is positioned against.
- Recommendation: Name the positioning parent and the `top` and `right` values, and say what happens when the badge is present.

### The status announcement's swap method is not given - Severity: Nit
- Affected scope: §3.6, `tmSay`
- Finding: The design does not say whether the route replaces the `role="status"` element or only its text. Replacing a live region is not announced reliably by screen readers.
- Recommendation: Specify an inner swap that keeps the element, and add the announcement to TC-1359.

### Two tests have no stated file - Severity: Nit
- Affected scope: §3.9, §5
- Finding: Three test files are listed for five Go tests, with no mapping. An existing test counts `<li class="tm-step` and expects one per status segment (`dashboard/timing_test.go:286`). Progress rows whose class starts with `tm-step` would break it.
- Recommendation: Add a file column to the §5 table, and name the progress rows' class.

**Solid:**
- The identifiers are free and used consistently: D-152 and TC-1353 are the current highest, and v0.112.1 is the current version.
- The `watch` call sites in §3.2 are correct.
- Keeping `Result`'s signature protects its callers.
- The 404 fragment will be swapped under the page's htmx config.
- The alternatives and non-goals are real.

Counts: B=1 M=6 N=5
