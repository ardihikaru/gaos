# Security review: the AI work queue on the Pull requests page (Revision 1)

**Scope note.** The task named `.claude/rules/` as the rubric. My own instructions put everything under `.claude/` off limits, so I used `docs/rules/gaos-design-review.md`, `docs/designs/README.md` and targeted searches of the BRD, decision log and open-question register. I opened no credential file.

## What this proposes

- **New block.** The Pull requests page gets a read-only block, one part per product. It shows a chip for each light worker with places in use and *resting*. Below that is a table of pull-request cards that are working, waiting or finished in the last hour.
- **Details button.** Each row has a button that opens the existing timing sheet. The same button is added to the *Task* column of the list.
- **Implementation.** It adds one store method, `AIQueue`, and moves some `AIProgress` logic into shared helpers. The block refreshes with the page's 30-second poll.
- **What it does not add.** There is no route, write, event, outbound call or JavaScript.

## How the existing system works, per this document

- The page shows open cards against the cap, and the word *reviewing*, which also covers cards still waiting for a worker.
- Which worker has a card, and since when, appears only in that card's timing sheet.
- `AIProgress` is an allowlist without request id, session, workspace, cost or error text.
- Light workers are gateway providers that the operator names, and GAOS does not know the machine behind a name.
- Any account that passes `requireBO`, read-only accounts included, can open both the page and the timing sheet.

## Trust boundaries

| Boundary | Authentication | Authorisation | Validation | If the far side fails |
|---|---|---|---|---|
| Browser to dashboard | The gate verifies the session (`dashboard/auth.go:668-686`), and the live handler checks again (`dashboard/prview.go:648`) | Every signed-in account sees every product; read-only accounts are refused unsafe methods (`dashboard/auth.go:687`) | An unknown product filter is ignored (`dashboard/prview.go:256`); title handling is SEC-1 | SEC-5 |
| Dashboard to gateway | Not touched; progress is read from memory (`dashboard/adapter_aimanager.go:93-103`) | Not touched | Not touched | *Contacting ai-manager* |
| Dashboard to ArcadeDB | Not touched; the in-memory projection answers | Not touched | Not touched | SEC-5 |

- **Identity.** My brief says `signedIn()` accepts any cookie. That is out of date: `dashboard/auth.go:422-438` verifies the cookie and its account. The design's reliance on `requireBO` is sound.
- **Forged requests and IDOR.** The block adds no state-changing request. The timing sheet looks a card up by product and task together (`dashboard/timing.go:692`).
- **Business rules.** The design does not touch the egress pass (BR-32), the live-turn rule (BR-38), the drift gate (BR-39), the workspace allowlist (BR-42) or the event catalog (BR-05).

## Findings

### SEC-1 Card titles are escaped, but not passed through the page's secret and invisible-character filter - Severity: Medium
- Component: queue rows and the details button's accessible name
- Evidence: `docs/designs/ai-work-queue.md:31-32`, `:38` and `:84-85` rely on `html/template` alone. The page's existing titles go through `afLine` (`dashboard/prview.go:346`, `:395`, `:606`). That filter withholds text matching a secret detector and drops bidirectional and zero-width characters (`dashboard/autofix_view.go:405-438`). The existing page test asserts both (`dashboard/prview_test.go:169-196`), while the design's test covers only escaping (`docs/designs/ai-work-queue.md:119`).
- Attack path: Some card titles carry text from outside GAOS, such as a defect title (`dashboard/defecttriage.go:108-114`). HTML escaping does not remove direction-changing characters, so a crafted title can make a row read as something else. That builder's title filter removes only control characters before its detector check (`dashboard/braintown.go:228-248`). If a secret-shaped string gets past the write-time screen, the new block would show it to every signed-in account, without the display-time check the rest of the page has.
- Remediation: State in §3.2 that every title, in the cell, the `title` attribute and the accessible name, goes through `afLine` with a stated length. Apply it to `owner/repo#number` and worker names too. Extend test 3 with a secret-shaped title and a bidirectional character.
- Effort: quick-win

### SEC-2 The stated polling cost is wrong, and the work repeats per product under the store lock - Severity: Medium
- Component: `AIQueue`, availability of the store
- Evidence: `docs/designs/ai-work-queue.md:73-77` and `:108-109` claim one pass over tasks and runs per product. The helpers it names do more:
  - `lightUseLocked` walks the tasks of all products and calls `lastRunLocked` for working cards (`dashboard/lightworkers.go:147-171`). Each such call scans all runs (`dashboard/parallel.go:114-121`).
  - `restingLocked` can scan all runs again for each worker (`dashboard/lightworkers.go:185-191`).
  - `prPage` loops over every product when no filter is set (`dashboard/prview.go:283-286`), and the drawer route builds the same page (`dashboard/prview.go:670`).
- Attack path: Any signed-in account, read-only included, can hold several tabs open or repeat the GET. Each request repeats these scans while holding the read lock, which delays writers such as the scheduler. The cost grows with run history. I did not measure it, so the size of the effect is unknown.
- Remediation: Compute worker use, resting state and the last run per card once per request, in one pass, and share them across products. Skip the queue on the drawer route, which does not render it. Correct §5 and add a benchmark with many runs and several products.
- Effort: small

### SEC-3 The chips disclose more than the timing sheet, and the access argument does not cover it - Severity: Low
- Component: worker chips, read-only accounts
- Evidence: `docs/designs/ai-work-queue.md:93-95` justifies access because the sheet "already names the worker". The sheet names the provider of one card's attempt. The chips (`:20-21`) also show idle workers, their capacity and whether each is resting. D-149 records that a worker may run on a personal machine (`pustaka/docs/product/decision-log.html:2422`). Use is counted over all products (`dashboard/lightworkers.go:145-147`), but the design calls it a "worker of the product".
- Attack path: A read-only account can watch the configured pool and infer when a personal machine is off or failing. With one product selected, the count also reflects other products' work. Accounts are not scoped by product today, so this is not a bypass, but it would become a cross-product leak if scoping is added (OQ-11).
- Remediation: State in §3.3 that names, capacity and resting state are newly visible to read-only accounts, and record that the operator accepts it. Otherwise, show those accounts only the workers of visible cards. Label the count "over all products". Keep the rest reason and end time off the page, and test that.
- Effort: quick-win

### SEC-4 A review held for a secret or an injection attempt can read as plain *Answered* - Severity: Low
- Component: *Finished* rows
- Evidence: `docs/designs/ai-work-queue.md:33-34` allows only *Answered* or *Failed*. `aiProgress` returns `answered` for a cleanly ended turn even when the card is blocked (`dashboard/timing.go:654-660`), and the sheet adds "The card is blocked" (`dashboard/timing.go:982-988`). Cards can be held for a secret or for an attempt to instruct the reviewer (`dashboard/prflow.go:1178-1186`). The `asked` state (`dashboard/timing.go:656-657`) has no word in the design.
- Attack path: The author of a pull request whose text tries to steer the reviewer gets the card held. The queue then lists it like a normal success, so an operator scanning the block may miss that a person must act.
- Remediation: Add *Answered, blocked* and *Asked a question* to the *Now* words, without the reason text. Test a card held for a secret and one held for an injection attempt.
- Effort: quick-win

### SEC-5 A failed read can look like an idle queue - Severity: Low
- Component: failure handling
- Evidence: `docs/designs/ai-work-queue.md:104` leaves out a product whose queue cannot be read. `:81-82` also leaves out a product with nothing to show, and `:42` prints *Nothing is working or waiting* for an empty queue. The three cases are not told apart.
- Attack path: No attacker is needed. When a read fails, the operator sees either no part or the idle sentence, and may start work again or miss a stuck turn.
- Remediation: Show "The queue of this product could not be read" with no error text, and log the cause. Print the idle sentence only when every read succeeded. Add a test with a failing store.
- Effort: quick-win

### SEC-6 The docs update does not rule out publishing real worker names - Severity: Low
- Component: `pull-requests.html`, the changelog and the manual test record
- Evidence: `docs/designs/ai-work-queue.md:122-125` updates published pages and runs a manual case on a live product that names the workers ai-manager reports. It does not say that examples must be invented.
- Attack path: A screenshot or copied row on the docs site would show readers outside the back office the operator's worker names, repository names and capacity.
- Remediation: State that docs, fixtures and the recorded manual result use invented worker, product and repository names, and carry no live screenshot.
- Effort: quick-win

Counts: Critical=0 High=0 Medium=2 Low=4
