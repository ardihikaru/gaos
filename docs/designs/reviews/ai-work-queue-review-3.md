# Goldfish critic review: `ai-work-queue.md`, Revision 1

**Rubric:** I read `docs/rules/gaos-design-review.md` and `docs/designs/README.md`, not `.claude/rules/` as the request asked. My reviewer contract puts `.claude/` off limits. I also read the relevant BRD rules, the code, and parts of the decision log. I saw only the headings of the open-questions register.

**Strongest case against the design:** it presents a card-status view as an "AI work queue". GAOS has no such queue. `READY` often means "waiting for a person or a cap", and `RUNNING` can mean "a QA job with no AI". Two extra facts on the existing list rows (worker, and time in state) would answer most of §1 without claiming a queue.

### QA-job cards appear as AI work stuck at "Starting" - Severity: Blocker
- Affected scope: §2 table, *Working* row; §3.1; §5 third bullet
- Finding and rationale:
  - *Working* is defined by status alone. Only *Waiting* applies `labelsAllowDispatch`.
  - The QA-job runner moves e2e cards to `RUNNING` itself (`dashboard/qajobs.go:452`, `:517`), and BR-44 allows this. These cards have a `DedupKey`, so `PRCards` returns them.
  - With no open AI run, `aiProgress` answers `aiStarting` (`dashboard/timing.go:630-641`). The block would show *Working / Starting* for the whole QA job, although no AI runs.
  - Policy-sync cards also pass through `RUNNING` without a model (`dashboard/policysync.go:160`).
  - §5 explains this state only as "its run already ended".
- Recommendation: Apply `labelsAllowDispatch` to all three parts, or require an AI run or a live start. Add a test with a `RUNNING` `e2e:run` card that has no run.

### "Answered" is shown for reviews that failed, and two states have no word - Severity: Major
- Affected scope: §2, *Now* bullet; *Finished* row
- Finding and rationale:
  - `aiProgress` returns `aiAnswered` for a cleanly exited run, whatever the card's status (`dashboard/timing.go:654-660`).
  - A review can answer and then end `FAILED`: stale head, GitHub error or missing policy evidence (`dashboard/prreview.go:908`, `:1017`, `:1022`). The queue would say *Answered* while the list below says *review failed*.
  - `aiAsked` and `aiLost` can also land in *Finished*, but the design allows only *Answered* or *Failed*. A card waiting for the operator's answer is not finished.
  - §3.2 takes the words from the row marked *now*. Finished states have no such row.
  - The *Working* list omits *ai-manager has the task* (`dashboard/timing.go:937`).
- Recommendation: Add a full table from state and card status to the displayed word. Cover asked, lost, and answered-then-failed or blocked.

### "Waiting" does not say what the card waits for, and the stated reason is wrong - Severity: Major
- Affected scope: §2, *Waiting* row and the "does not promise an order" paragraph
- Finding and rationale:
  - The design says a free worker takes a ready card "by the scheduler's own rules". Under `GAOS_RUNNER=manual` the scheduler sends no turns (BR-56). Light workers exist only in that mode, because `parallelLimit` is 1 otherwise (`dashboard/parallel.go:71`).
  - A `READY` card may instead need an operator's move. It may also be held by the daily cap, an egress refusal, missing context or an unlisted product (`dashboard/apidispatch.go:41-75`), or by the AI switch (`dashboard/board.go:579`).
  - `bucketOf` already books `READY` as waiting on the operator unless the runner is on (`dashboard/timing.go:125-129`).
  - BR-38 says a waiting card stays ready "with the reason". The block gives none, so an operator may wait for something that will never start.
- Recommendation: Separate "starts by itself" from "you must start it", and show the reason where it is known. Correct the scheduler sentence.

### The waiting time has no source in the stated algorithm, and the cost claim is wrong - Severity: Major
- Affected scope: §3.1 (`Since`, "tasks once and its runs once"); §5 last bullet
- Finding and rationale:
  - `TaskRecord` has no change time (`dashboard/model.go:988-1040`). The last change comes from the event index through `lastChangesLocked` (`dashboard/board_page.go:316`), which the design never names.
  - That value is the last planning, move, question or answer event. It is not defined as "became ready".
  - The cost is more than one pass. `lightUseLocked` calls `lastRunLocked`, a full run scan, for live tasks across all products. `restingLocked` can scan all runs again for each worker (`dashboard/lightworkers.go:147-193`). This repeats per product.
- Recommendation: Name `lastChangesLocked`, or take the time of the last move to `READY`. Compute worker use and rest once per request, or state the real cost.

### Worker chips will not match the rows beneath them - Severity: Major
- Affected scope: §2, **Workers**; §3.1
- Finding and rationale:
  - `lightUseLocked` counts places used by every product (`dashboard/lightworkers.go:145`). `claude-a 2 / 2` can therefore appear above an empty table when another product holds both places.
  - It also counts cards still being started (`:151-158`). Those are still `READY`, so the block lists them as *Waiting* while a worker shows as busy.
  - Light cards can also run on the profile, which has its own places. No chip shows this.
- Recommendation: Label the count as shared across products and test that case. Define where a starting card appears. Show the profile's places or say they are left out.

### `PRCards` is not the set of pull-request cards - Severity: Major
- Affected scope: §2, *Work* bullet; §3.1; §4
- Finding and rationale:
  - §3.1 equates pull-request cards with `DedupKey != ""`. That also matches defect, API, bundle, automation-planner, staging-create and repository-task cards.
  - `openPRCardsLocked` excludes most of these (`dashboard/prflow.go:202-207`), so the cap and the queue on one page would count different cards.
  - §4 excludes "board cards without a pull request", while §2 provides a title for exactly such cards.
  - Only four kinds have words. E2e, fix, triage and planner cards have none.
- Recommendation: List the included key families and give each a word. Explain any difference from the cap count.

### The details button can stop the refresh or lose focus - Severity: Major
- Affected scope: §2, "refreshes with the page, every 30 seconds"; §3.2, "No JavaScript"
- Finding and rationale:
  - The poll does not run while focus is inside `#prsLive` (`dashboard/templates/backoffice.html:1974`).
  - Closing the sheet returns focus to the opener by its `id` (`dashboard/static/app.js:203-215`). With an id, the queue stops refreshing until the user moves focus. Without one, focus jumps to the page heading.
  - The design specifies no id. The same card can also appear in the queue and the list, so a simple id could be duplicated.
- Recommendation: Specify distinct ids for both buttons and decide how refresh resumes after the sheet closes. Add this to the manual case.

### Identifier gaps are unexplained and release files are missing - Severity: Major
- Affected scope: header; §6, "from TC-1512" and "Registers in the same commit"
- Finding and rationale:
  - The repository is at v0.127.0, D-170 and TC-1506. The design takes v0.129.0, D-172 and TC-1512, and I found no D-171, v0.128.0 or TC-1507 to TC-1511 in the registers.
  - The register list omits `product.semver` in `pustaka/docs/assets/toc.js`, which `CONTRIBUTING.md:93` requires. It also omits `README.md:12`, which `deploy/check-workspace.sh:153` checks.
- Recommendation: Name the change that reserves the skipped identifiers, or use the next free ones. Add both files.

### The problem statement misdescribes the current chip - Severity: Nit
- Affected scope: §1
- Finding and rationale: A `READY` review already shows *review not started* (`dashboard/reviewoutcome.go:160-161`). *Reviewing* covers `DISPATCHED`, `RUNNING` and `REVIEW`, so it includes a turn waiting inside ai-manager but not a card waiting for a GAOS worker.
- Recommendation: State that narrower gap.

### Contract details are incomplete - Severity: Nit
- Affected scope: header; §3; §6
- Finding and rationale:
  - The status "Revision 1" is not one of `Draft`, `In Review` or `Approved`.
  - There is no complete list of changed files, and no measure of success.
  - `labelsAllowDispatch` is at `dashboard/labels.go:186`, not 187.
- Recommendation: Fix the status and citation, and add a file table and one observable success measure.

### The drawer route would build the queue and discard it - Severity: Nit
- Affected scope: §3.2
- Finding and rationale: `handlePRDrawer` also calls `prPage` (`dashboard/prview.go:670`) but renders only the drawer.
- Recommendation: Build the queue only for the page and the live route, or accept the cost explicitly.

**Solid:** the access claim holds, because the timing sheet uses the same `requireBO` gate. `AIProgress` is an allowlist as described. The `ArcadeStore` and `readOnly` approach matches the existing code.

Counts: B=1 M=7 N=3
