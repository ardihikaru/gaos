# Design review: `<repository>/docs/designs/ai-work-queue.md`

**Rubric used:** the launch message named `.claude/rules/`, but my isolation rules forbid opening `.claude/`. I used `docs/rules/gaos-design-review.md` and `docs/designs/README.md` instead. In the BRD, decision log and open questions I only searched for the terms this design touches. I did not check it against every business rule.

## What this proposes

1. A read-only block, "AI work queue", on the Pull requests page between the card cap and the list. It has one part per product and follows only the product filter.
2. Each part has chips for the light workers (places used, places available, resting) and a table of three groups:
   - Working: longest running first.
   - Waiting: oldest first, at most 10 shown.
   - Finished: ended in the last hour, newest first, at most 5 shown.
3. A round *i* button on each row, and in the list's *Task* column, that opens the existing timing sheet.
4. A new store method, `AIQueue`, built from tasks, runs and ai-manager's in-memory progress. It reuses `AIProgress`, `buildLiveView` and the light-worker helpers. It adds no events, writes or JavaScript.
5. Four groups of Go tests, one manual case and the register updates.

## How the existing system works, per this document

- The page shows open cards against a cap and a *reviewing* chip. It does not show which worker has a card or since when.
- That detail exists only in the timing sheet of one card.
- Pull-request cards are the tasks with a `DedupKey`. Light workers are named providers with a number of places, and they can rest.
- ai-manager's progress is held in memory and lost on restart.
- The page polls every 30 seconds.

## Findings

### `DedupKey != ""` does not select pull-request cards - Severity: Major
- Affected scope: §3.1 (line 73), §4 (line 99), §2 *Work*
- Finding: The design equates pull-request cards with `DedupKey != ""`.
  - Defect, API, bundle, staging-create, merged-QA and automation-planner cards also carry a key. `openPRCardsLocked` (`dashboard/prflow.go:196-209`) excludes them by name for that reason. Repository-task cards also have keys (`dashboard/repository_task.go:12`).
  - The queue would therefore list cards that §4 says are out of scope, and disagree with the cap block directly above it.
  - §2 partly expects this ("belongs to no single pull request shows its title"), so the sections pull in different directions.
- Recommendation: State the exact predicate, for example `prKeyParts` succeeding or the `openPRCardsLocked` exclusions. List the key families included and excluded. Align §2, §3.1 and §4, and add an excluded-card test.

### Worker chips count every product's use, but are shown as the product's - Severity: Major
- Affected scope: §2 *Workers*, §3.1, §3.2
- Finding: `lightUseLocked` counts places "of every product" (`dashboard/lightworkers.go:145-172`).
  - A product can show `claude-a 2 / 2` with no working row.
  - Under §3.2, one product's use would also make a part appear for every product that shares the worker.
  - The count includes cards still being started, which are `READY`. The same card would take a place on a chip while its row says *Waiting* with a dash for the worker.
- Recommendation: Say that places are shared and counted across products, and word the chip accordingly, or count per product. Define "in use" for showing a part. Say how a card that is being started appears.

### The empty sentence and idle workers contradict the display rule - Severity: Major
- Affected scope: §2 (lines 20-21, 42), §3.2 (lines 81-82), §6 test 3
- Finding: A part exists only if the product has a card in a group or a light worker in use. An idle product therefore gets no part, so *Nothing is working or waiting* and its free or resting workers never appear. The sentence shows only in side cases: a worker busy with other work, or only *Finished* rows, where the design does not say whether it appears.
- Recommendation: Choose one rule. Either show a part for every product in the filter, or for each with a configured light worker, or drop the sentence. State what shows when only *Finished* rows exist.

### Opening details can stop the block from refreshing - Severity: Major
- Affected scope: §2 (lines 38-46), §3.2 "No JavaScript", §6 manual case
- Finding: The block sits inside `#prsLive`, whose poll does not run while focus is within it (`dashboard/templates/backoffice.html:1974`).
  - On close, the timing sheet returns focus to its opener by element id (`dashboard/static/app.js:203-215`).
  - If the new button has an id, focus returns inside `#prsLive` and the queue stays frozen until the person clicks elsewhere.
  - If it has no id, focus jumps to the page heading.
  - The design mentions neither the pause nor an id. One card can also have a button in both the queue and the list, so a card-based id could be duplicated.
- Recommendation: State the pause in §2 and §5. Specify unique ids for the two places. Decide how refreshing resumes after the sheet closes, and test it.

### *Waiting* includes cards that are not waiting for a worker - Severity: Major
- Affected scope: §2 table, *Waiting* row, and lines 48-49
- Finding: The rule is `READY` plus `labelsAllowDispatch`, which checks labels only. The scheduler also blocks on readiness, dependencies, capability, budget and leases (`dashboard/scheduler.go:292-351`). In manual mode the timing sheet tells the operator to move the card to start it (`dashboard/timing.go:883-885`). An operator could wait for a card that needs their action, which is the uncertainty §1 sets out to remove.
- Recommendation: Either narrow *Waiting* to cards that can start, or keep the rule and say on the page that a ready card may need a person or another condition. State what the block shows in manual mode and when the AI switch is off.

### Some states and kinds have no defined words - Severity: Major
- Affected scope: §2 *Now*, *Work* and *Worker*; §3.2 `QueueView`
- Finding: Two engineers would produce different pages.
  - A finished turn can be `aiAsked` (`dashboard/timing.go:656`), which is neither *Answered* nor *Failed*.
  - A working card can read "ai-manager has the task" (`dashboard/timing.go:937`), which is not in the list of steps.
  - A *Starting* card has no provider, but the dash is defined only for waiting cards.
  - Only four kinds have words. The e2e-automation and e2e-run jobs (`dashboard/prflow.go:54-55`) have none.
  - The fields of `QueueView` are not given.
- Recommendation: Add a full table from state to words and worker, and from job to words. Define `QueueView`.

### §1 misstates what *reviewing* covers - Severity: Nit
- Affected scope: §1 (lines 8-9)
- Finding: A `READY` card shows "review not started". *reviewing* covers `DISPATCHED`, `RUNNING` and `REVIEW` (`dashboard/reviewoutcome.go:160-165`). The sentence holds only for a dispatched card waiting for an ai-manager slot, yet §2 uses *Waiting* for `READY` cards.
- Recommendation: Name the statuses, and keep "waiting for a slot" separate from *Waiting*.

### The cost claim is understated - Severity: Nit
- Affected scope: §3.1 (lines 73-77), §5 (lines 108-109)
- Finding: The design promises one pass over tasks and runs. The helpers it reuses do more: `lightUseLocked` can scan all runs for each live card through `lastRunLocked`, and `restingLocked` can scan all runs for each worker. `prPage` also serves the drawer route (`dashboard/prview.go:670`), so the queue is built there too.
- Recommendation: State the real cost, or compute the last runs once and share them. Say whether the drawer route skips the queue.

### The added *i* duplicates an existing button - Severity: Nit
- Affected scope: §2 (line 44)
- Finding: The card id in the *Task* column is already a button that opens the same sheet (`dashboard/templates/backoffice.html:2034`). Keyboard and screen-reader users would meet two adjacent controls with one action.
- Recommendation: Say whether the id stays a button. If both stay, give the reason and the accessible name of each.

### Project terms are used without a definition or link - Severity: Nit
- Affected scope: §1, §2, §3.1
- Finding: *Light worker*, *places*, *resting*, *ai-manager*, *card*, *turn* and *projection* are not explained. A reader needs `docs/designs/light-worker-pool.md` and `docs/designs/card-live-timeline.md`, and neither is linked.
- Recommendation: Add a short glossary with those links.

### Anchors, status and numbering need tidying - Severity: Nit
- Affected scope: header, §1-§3, §6
- Finding:
  - Several claims name a file without a line, such as `reviewnow.go`, `reviewoutcome.go` and `buildLiveView`. The design contract asks for both.
  - `labelsAllowDispatch` is at line 186, not 187.
  - "Revision 1" is not one of the contract's statuses (Draft, In Review, Approved).
  - My search of this checkout found no D-171 and no TC-1507 to TC-1511, and the design does not explain the gap.
- Recommendation: Add the lines, set a contract status, and say which change reserves the skipped numbers.

## Solid sections

- §3.3 is consistent with the code: the page and the timing sheet both use `requireBO`.
- The `aiProgressLocked` extraction in §3.1 matches the structure of `AIProgress`.
- §7 gives real alternatives with reasons.

Counts: B=0 M=6 N=5
