# Review of `docs/designs/agent-switches.md` (rev 2)

Lens: hostile design critic, structure and style. I formed my view from the design, the rubric and the code. I opened `agent-switches-triage-1.md` only at the end, to check for repeats.

**Strongest counter-argument.** The design rejects a second auto-fix boolean as "two values for one question" (§10), then adds one for unit tests. On a product with saved assignments, leaving `unit-test` unassigned already stops the merge card (`prflow.go:350`, `prflow.go:463-494`). After this change two independent gates decide the same thing, and the page reports only one of them (finding 5).

### 1. The reset marker can be stored without the reset - Severity: Major
- Affected scope: §3, steps 1 to 3; test 2 in §9
- Finding and rationale:
  - The marker is an ordinary product property, so any write of the product stores it. `writeMaster` writes the whole record (`store_arcade.go:1029-1131`).
  - Step 1 has already set `Enabled=false` in the projection. The first product write from any path therefore persists "marker present, auto-fix off", with no `AutoFixConfigured` event and possibly no card cancellation.
  - This happens before the reset even runs. `backfillSlugs` runs first, and `AssignSlug` returns `r.Master` (`store_mem.go:1955-1972`).
  - It also happens after a refused reset write, when the next label or BRD save stores the marker.
  - The next boot then finds the marker and does nothing. Step 3's "the next boot tries again" is false, BR-02 is broken, and the event that names the product for rollback is lost.
  - In an outage, `mutate` queues the write and returns success (`store_arcade.go:737-752`), so step 3's failure log does not fire either.
- Recommendation:
  - Run the reset before `backfillSlugs`.
  - Do not let an ordinary product write store the marker while a reset is pending. For example, keep a pending set and omit `unitTestAgent` from `writeMaster` for those ids.
  - State what happens on an outage and on a refused write.
  - Add a test with a product that needs both a slug and a reset, and one with a refused reset followed by another save.

### 2. `mutateDurable` makes "off" unavailable or misreported during a database outage - Severity: Major
- Affected scope: §4, first bullet; test 7 in §9
- Finding and rationale: §4 treats "the admin gets the error" as the safe result. The code gives three different results (`store_arcade_retry.go:139-153`):
  - **A write is already waiting.** The call returns before `apply()`, so auto-fix stays on. The dispatch loop reads the projection and can keep spending turns. The stop control fails when it is needed.
  - **This write meets the outage.** The projection has already changed and the write is queued. The admin is told it "could not be recorded", yet auto-fix is off and the cards are canceled.
  - **The database refuses the write.** The projection says off and the graph says on. A second click hits "a value equal to the stored one changes nothing" and reports success. The next restart brings auto-fix back on. This breaks "success means the graph holds it".
- Recommendation:
  - Specify "off" separately. Apply it to the projection at once in every case, and report "off now; not yet recorded" while the write waits.
  - Keep `mutateDurable` for "on".
  - Define the equal-value rule against what is stored in the graph, or roll the projection back on a refused write.
  - Test all three cases.

### 3. "That window is one request" is wrong, and a pull request can still open after "off" - Severity: Major
- Affected scope: §6, second bullet; §2 "No pull request can follow while auto-fix is off"
- Finding and rationale:
  - The check sits before `commitFiles`. On GitHub that call is a commit read, one blob per file, a tree, a commit and a branch step (`githubwrite.go:627-680`).
  - `run` then calls `findPR` and `createPR` (`autofixpr.go:409-412`), and later adds comments and labels. Nothing re-reads the switch before `createPR`.
  - An "off" during that sequence still yields a new pull request. The one-request claim holds only for `updateRef` in the revision path.
- Recommendation:
  - Re-read the switch again immediately before `createPR`. If it is off, delete the branch when `created` is true (that cleanup exists at `autofixpr.go:414-417`) and end the card `autofix-off`.
  - Correct the window sentence and add a test for "off" between the commit and the pull request.

### 4. A blocked review fix or revision cannot be retried as described - Severity: Major
- Affected scope: §6, first bullet, "A person can move the card back to ready for a new turn"
- Finding and rationale:
  - For these cards the design also closes the defect. `fixEligible` refuses any defect whose state is not triaged (`autofixpr.go:94`), so a new turn can never publish.
  - The automatic claim checks difficulty and type but not the defect's state (`autofix.go:240-246`). Once auto-fix is on again, a card moved to ready can be dispatched and paid for, then refused.
  - The review itself is also lost. `HandledReviews` counts ids from every round, closed ones included (`prrevision.go:275-288`), so switching on again does not answer the same review.
- Recommendation:
  - Limit the retry sentence to QA and unit defects.
  - For review fixes and revisions, state that the round is over and a new review is needed.
  - Make `autoClaimLocked` refuse a card whose defect is final.

### 5. The page says the unit-test creator works when it does not - Severity: Major
- Affected scope: §7, the "Unit-test creator, on" row
- Finding and rationale:
  - With the switch on, a product with saved assignments and no `unit-test` agent still plans no card (`prflow.go:350`). The row nevertheless says "A merged pull request gets a unit-test card".
  - Auto-fix has an "on but not ready" row. The unit-test creator has none.
  - The automation-repository exception (`prflow.go:272`) is also missing from the sentence, although §1 names it.
- Recommendation: Add a row "On, but no unit-test agent is assigned to this product", driven by `roleRuns`. Name the automation-repository exception. Extend test 10.

### 6. The resume path for stored replies is not specified - Severity: Major
- Affected scope: §6, first bullet
- Finding and rationale:
  - §6 cites only the refusal in `afterRun` (`autofixpr.go:204`). A second one is in `resumeOne` (`autofixpr.go:577-580`), which closes the record and leaves the card in Review.
  - An implementer who follows the citation leaves a revision's defect open there, so `round-open` blocks later rounds. That is the problem §6 sets out to fix.
  - A crash after a push is also uncovered. The adoption code (`prrevision.go:777-801`) runs only after `fixEligible` passes. With auto-fix off, a commit already on the branch is never recorded, and the card would read `autofix-off`. The reset forces auto-fix off on the very boot that would resume such work.
- Recommendation: Name both refusal sites. State the result for a `preparing` record in each case: nothing written, branch written, revision pushed. Add a resume test for each.

### 7. "Ready" is undefined and the named helper misleads - Severity: Nit
- Affected scope: §7, the "off and ready" and "off, not ready" rows
- Finding and rationale: `afOffReason` never returns an empty string for a product that is off; it returns "An operator has not switched it on." (`autofix_view.go:875-883`). Using it as the readiness test would disable every "Switch on" button.
- Recommendation: Define ready as `autoFixPreconditions(...) == nil`, and use `afOffReason` only for the sentence.

### 8. The new block reason has no words on the page - Severity: Nit
- Affected scope: §6 and §8, phase 3
- Finding and rationale: `autofix-off` is not in `afBlockWords` (`autofix_view.go:49-61`), so the waiting list shows only "open the card for the reason".
- Recommendation: Add the entry and its text to the design.

### 9. The equal-value response is undefined - Severity: Nit
- Affected scope: §4 and §7
- Finding and rationale: An equal value "changes nothing and emits nothing", but the design does not say which toast or `{"ok": ...}` text the caller gets.
- Recommendation: Give the exact text.

### 10. The list of amended decisions looks incomplete - Severity: Nit
- Affected scope: header, "Amends"
- Finding and rationale: The change adds a 409 code to the external tasks API and a new condition to the unattended start. Both come from D-099, which is not listed.
- Recommendation: Add D-099, or say why it is not amended.

## Checked and sound
- The cited gates in `autofix.go`, `prflow.go`, `retarget.go`, `prrevision.go` and `unitchecks.go` match the code.
- Pending, ready and blocked cards can all legally move to canceled (`taskstate.go:86-102`).
- The baselines hold: 1309 cases and 1142 Go tests (`README.md:142-144`), seventy-nine rules (`brd.html:1221`), and TC-1318 as the last id in use. I did not confirm the 148 decisions.
- `PullRequestMerged` is used only in `events.go`, `fold.go` and `prflow.go`, as §2 says.

Counts: B=0 M=6 N=4

---

## Triage (author, applied in rev 3)

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| 1 The marker can be stored without the reset | Major | PROPOSE FIX | §3: before the slug backfill, and a pending mark that `writeMaster` honours |
| 2 `mutateDurable` and "off" in an outage | Major | PROPOSE FIX | §4: off applies at once, on is durable, an equal value writes again |
| 3 The window is more than one request | Major | PROPOSE FIX | §6: also before `createPR`, with the branch cleanup |
| 4 A closed round cannot be retried | Major | PROPOSE FIX | §6: the retry is limited, and the claim refuses a closed defect |
| 5 The creator's row when no agent is assigned | Major | PROPOSE FIX | §7 |
| 6 The resume path | Major | PROPOSE FIX | §6: both sites, and the crash case |
| 7 "Ready" is undefined | Nit | PROPOSE FIX | §7 |
| 8 No words for `autofix-off` | Nit | PROPOSE FIX | §7 |
| 9 The equal-value response | Nit | PROPOSE FIX | §4 |
| 10 D-099 is amended too | Nit | PROPOSE FIX | header |
