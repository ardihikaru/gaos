**Readiness review of `<repository>/docs/designs/ai-work-queue.md` (Revision 1)**

**Rubric source.** You pointed me at `.claude/rules/`, but my definition forbids opening anything there. I used `docs/rules/gaos-design-review.md`, `docs/designs/README.md` and parts of the domain sources instead. One repository-wide search did return three matched TC numbers from `.claude/rules/qa-test-plan.md`. I did not open that file, and no finding relies on it. Rules that exist only under `.claude/rules/` were not checked.

**Solid parts.**
- The cited functions exist, and the line anchors I checked are correct.
- The `Store` / `ArcadeStore` delegation pattern is real.
- `data-timing-open` is already handled by `static/app.js`.
- The non-goals and rejected alternatives are stated.

### The card selection is not "pull-request cards" - Severity: Blocker
- Affected scope: §3.1 ("those `PRCards` returns: `DedupKey != ""`"), §2 *Work*, §4
- Finding: The premise is wrong.
  - `DedupKey` is also set on defect cards (`dashboard/defecttriage.go:50,116`), bundle planners (`dashboard/api_cards.go:156`), automation planners (`dashboard/automationplanner.go:20`) and repository-task cards (`dashboard/store_arcade_repository_task.go:93`).
  - `openPRCardsLocked` excludes several of these explicitly (`dashboard/prflow.go:202-207`). The cap note on the same page says defect, API, bundle and planner cards do not count (`dashboard/prview.go:751-754`).
  - §4 excludes "board cards without a pull request", but the §3.1 predicate includes them. One engineer would follow the predicate and another would follow §4, and the queues would differ.
- Recommendation: State the exact predicate, by key prefix or by reusing `prKeyParts` (`dashboard/prreview.go:569`). List each card family as in or out. Say whether the queue may show cards that the cap line above it does not count. Add a test with one card of each family.

### The empty state and the block's visibility contradict each other - Severity: Major
- Affected scope: §2 (*Workers*, "An empty queue says..."), §3.2 (`Queues`), §6 test 3
- Finding: §3.2 builds a `QueueView` only for a product with a card in the queue "or a light worker in use".
  - A product with nothing to show therefore has no view, so nothing prints the empty sentence. Idle worker chips also disappear, although §2 says chips are absent only when the product uses no light workers.
  - `lightUseLocked` counts places across every product (`dashboard/lightworkers.go:145`). Another product's review can therefore make this product's empty queue appear, with `1 / 2` and no row that explains it.
  - A card being started also takes a place while it is still `READY` (`dashboard/lightworkers.go:151-154`), so it is listed as *Waiting*.
- Recommendation: Choose one inclusion rule, for example "a queued card, or a non-empty light pool". Say where the empty sentence prints when `Queues` is empty. Say on the page that places are shared by all products. Decide how a card being started is shown.

### The words for *Now* and *Worker* do not cover every state - Severity: Major
- Affected scope: §2 (*Now*, *Worker*), §3.2 (`workerWords`)
- Finding: Several states have no defined output.
  - `aiPending` with no word yet prints "ai-manager has the task" (`dashboard/timing.go:936-937`). That is not in the design's list.
  - A turn that ended with a question is `aiAsked` (`dashboard/timing.go:656`). The design offers only *Answered* or *Failed*.
  - In `aiStarting` the provider is empty (`dashboard/timing.go:639-641`), but the dash is defined only for a waiting card.
  - "The first words of the step" does not say whether to use the whole `Words` value or a shortened one.
- Recommendation: Add a table from each `AIProgress.State` to the exact *Now* and *Worker* text, including `aiAsked`, `aiStarting` and the unheard `aiPending`.

### *Waiting* is wrong when the runner is not on - Severity: Major
- Affected scope: §2, *Waiting* row and "a free worker takes a ready card by the scheduler's own rules"
- Finding: Under `manual` only the operator starts a `READY` card, and under `off` nothing does (`dashboard/timing.go:115-129`). The page would present those cards as waiting for a worker. The scheduler also considers `PENDING` cards (`dashboard/scheduler.go:284`), and the design leaves them out without saying so.
- Recommendation: Specify the wording for each runner mode and for AI switched off. State whether `PENDING` cards are excluded, and why. Add a test for each mode.

### The *Work* labels are an incomplete list with no source - Severity: Major
- Affected scope: §2 (*Work*), §3.2
- Finding: Four example kinds are given, with no function or mapping. The code also has `e2e-automation` and `e2e-run` jobs (`dashboard/prflow.go:50-56`), and the wrongly included families above have other keys. The design does not say whether the label comes from the key's job, the role or the title. It also does not define the number in "Re-review 2".
- Recommendation: Give a full job-to-label table keyed on `keyJob(DedupKey)`, with a fallback. Define the number as the `-r<k>` suffix, if that is the intent.

### Identifiers skip values without explanation - Severity: Major
- Affected scope: header (v0.129.0, D-172), §6 (TC-1512), §6 "Registers"
- Finding: In this tree the highest values are D-170 (`pustaka/docs/product/decision-log.html:2265`), TC-1506 (`pustaka/docs/product/qa-test-plan.html:6136`) and v0.127.0 (`pustaka/docs/assets/toc.js:22`). The next free values are D-171, TC-1507 and v0.128.0. If another branch holds the skipped ones, the design does not say so. The design also gives only a starting TC number for five cases.
- Recommendation: Use the next free values, or name the branch that reserves the gap and the required merge order. Assign one TC number to each of the four Go tests and the manual case.

### There is no exact file list - Severity: Major
- Affected scope: §3, §6
- Finding: The files are scattered through the prose, so no write allowlist can be drawn from them.
  - The stylesheet and the test files are not named by path.
  - The registers are named by description.
  - The version carriers `pustaka/docs/assets/toc.js:22` and `README.md:12` are missing.
  - `QueueView` is named but its fields are not defined.
- Recommendation: Add a table of path, create or modify, and the exact change. Include `dashboard/store_arcade_blueprint.go`, `dashboard/static/app.css`, the test files, every register and both version carriers. Define `QueueView`.

### There are no phases, exit conditions or verification commands - Severity: Major
- Affected scope: whole document, mainly §3 and §6
- Finding: The work is not split into steps, and no command or expected result is given. The refactor of `AIProgress` and `buildLiveView` changes a sheet already in use, and it has no checkpoint of its own. The new *Task* column button and the styles have no stated test.
- Recommendation: Split the work into:
  1. The helper refactor, with the existing timing tests passing.
  2. The store method, with its unit and conformance tests.
  3. The page and styles.
  4. The registers and version.

  Give each phase its command and expected result.

### The source of the card's "last change" is not named - Severity: Nit
- Affected scope: §3.1 (`Since`), §5 last bullet
- Finding: `TaskRecord` has no change time (`dashboard/model.go:988-1040`). It comes from the event index through `lastChangesLocked` (`dashboard/board_page.go:316`). The claim of "one pass over tasks and runs" is also not exact, because `restingLocked` scans the runs again for each worker (`dashboard/lightworkers.go:185`).
- Recommendation: Name `lastChangesLocked`, say what to print when the time is 0, and correct the cost statement.

### The problem statement is loose about *reviewing* - Severity: Nit
- Affected scope: §1
- Finding: A `READY` card shows "review not started", not *reviewing* (`dashboard/reviewoutcome.go:160-165`). *Reviewing* covers `DISPATCHED`, `RUNNING` and `REVIEW`.
- Recommendation: Say that *reviewing* hides whether a sent turn is waiting for a slot in ai-manager or is running.

### The status is not one of the contract's values - Severity: Nit
- Affected scope: line 3
- Finding: "Revision 1" is not `Draft`, `In Review` or `Approved` (`docs/designs/README.md:49`).
- Recommendation: Write `Status: In Review (revision 1)`.

Counts: B=1 M=7 N=3

## Triage of all five reports (author)

1 comprehension, 2 zoom-out, 3 critic, 4 readiness, SEC security. The isolation canary was not run.

| Finding (reports) | Severity | Disposition | Note |
|---|---|---|---|
| QA jobs appear as AI work at *Starting* (3) | Blocker | PROPOSE FIX | §2: only reviews and unit-test cards |
| `DedupKey` is not the set of pull-request cards (1, 2, 3, 4) | Blocker / Major | PROPOSE FIX | §2 and §3.1 name the set |
| *Waiting* hides cards a person must start (1, 2, 3, 4) | Blocker / Major | PROPOSE FIX | §2, *Waiting* table |
| States without words, *Answered* for failed or held (1, 3, 4, SEC-4) | Major / Low | PROPOSE FIX | §2, *Now* table |
| Worker counts are of all products (1, 2, 3, 4, SEC-3) | Major / Low | PROPOSE FIX | chips once, labelled shared; new visibility stated |
| Empty sentence contradicts the display rule (1, 4, SEC-5) | Major / Low | PROPOSE FIX | one sentence for the block; a failed read says so |
| A card being started is listed as waiting (1, 2, 3, 4) | Major | PROPOSE FIX | it is *Working / Starting* |
| Focus stops the refresh (1, 2, 3) | Major | PROPOSE FIX | §3.2: own element, own poll, own ids |
| *Finished* is outside the problem (2) | Major | DECLINE | the operator asked to see whether the work goes as expected; §1 says so now |
| Source of the waiting time, cost claim (1, 3, 4, SEC-2) | Major / Medium | PROPOSE FIX | §3.1 and §5; one call for all products; the drawer does not build it |
| Titles skip the page's text filter (SEC-1) | Medium | PROPOSE FIX | `afLine` |
| Skipped numbers, files, phases (1, 2, 3, 4) | Major / Nit | PROPOSE FIX | header, §3.4, §6 |
| Two buttons with one action in the list (1, 2) | Nit | PROPOSE FIX | the sign goes inside the existing button |
| Real worker names in the docs (SEC-6) | Low | PROPOSE FIX | §6 |
| The *reviewing* chip is described wrongly, terms, status, line (1, 2, 3, 4) | Nit | PROPOSE FIX | §1, header |
