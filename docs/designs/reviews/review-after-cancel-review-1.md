**Summary.** The change is feasible, and the claims about `startRefusal`, `ReadyReviewCard` and the event fold hold. The design is weakest on the states a card can be canceled from: it treats `CANCELED` as another `FAILED`, but a canceled card can still have a post in flight. It also breaks existing tests it does not name. I read code and registers only; I ran no tests.

Paths are relative to `<repository>`.

### A review canceled while it was being posted is paid for twice - Severity: Major
- Affected scope: §3 item 4; §5 TC-1522 ("a landed post is recorded and not paid again")
- Finding and rationale:
  - The design checks the forge only "when the card's reason is a post that may have landed". That works for a `FAILED` card because `afterRun` wrote its reason. It does not work for every canceled card.
  - `afterRun` runs in its own goroutine once the card is already in `REVIEW` (`dashboard/runner.go:388-391`, `dashboard/prreview.go:816-1060`). The board allows `REVIEW` to `CANCELED` (`dashboard/board.go:269`).
  - If the operator cancels during the post, the review can land. `ResolvePRCard(DONE, "review posted")` is then refused, because `resolveFrom` has no `CANCELED` start (`dashboard/prflow.go:911-917`). `end` discards that error (`dashboard/prreview.go:897`).
  - The card stays `CANCELED` with an empty reason, so `reviewed()` is false and Review now is offered. A second run is paid for, and `alreadyPosted` then finds the first post and drops the new review (`dashboard/prreview.go:960,981`).
  - A process that stops between the post and its record, followed by a cancel, ends the same way.
- Recommendation: For a `CANCELED` card, call `landed` whenever the card has a run, whatever its reason. State what happens if the click arrives while `afterRun` still holds the card. Add a test that cancels during the post.

### The design reverses an invariant that existing tests assert, and names only one of them - Severity: Major
- Affected scope: §3 item 1; §5
- Finding and rationale: §5 lists only TC-1286 as changing. At least four more assertions contradict the design:
  - `dashboard/taskstate_test.go:48` lists `CANCELED` to `READY` as illegal: "cancellation is terminal, or it is a pause with a misleading name".
  - `dashboard/taskstate_test.go:119-121` asserts the same pair, saying the send-back row "is the only exit from a finished task".
  - `dashboard/boardreview_test.go:81` (TC-1507) expects no button for a canceled card.
  - `dashboard/repository_pr_merge_test.go:639` expects `!Review now` and "A person must look at the review."

  The first two record a reasoned decision that the design never answers. D-084's register text also calls its row "the one guarded exit from `DONE`", and the comment at `dashboard/taskstate.go:83-85` says `CANCELED` is terminal.
- Recommendation: List every test and comment that changes. State why cancellation stops being terminal for reviewer cards only, and record that in D-174.

### The merge sheet will offer a button that must be refused - Severity: Major
- Affected scope: §3 item 5 (`dashboard/handlers_repository_pr.go:222`)
- Finding and rationale:
  - The `FAILED`/`BLOCKED` branch (line 224) comes before the branch that checks `labelsAllowDispatch` (line 236). Treating `CANCELED` like `FAILED` there skips the label check.
  - A review held for a secret or an injection attempt carries `needs-manual`. Once canceled, it is no longer `Held` or `Person`, because both need a live status (`dashboard/reviewoutcome.go:117-119`). The sheet would therefore offer Review now.
  - `startRefusal` then answers "A person reviews this pull request." By then the click has added labels and requested a reviewer on GitHub, because `after()` runs those steps before the start (`dashboard/repository_pr_run.go:412-448`).
- Recommendation: Offer the button only when `startRefusal()` is empty. Add a sheet test for a canceled card with `needs-manual`.

### An archived conversation can be pruned while its card runs again - Severity: Major
- Affected scope: §4
- Finding and rationale:
  - Archiving requires a terminal card with no open run (`dashboard/conversation.go:276`), so a canceled card can be archived. Reopening it does not clear that state, which only a restore or a prune event does (`dashboard/conversation.go:178-195`).
  - Prune checks only `Archived` and `Pruned`, not the card's status or open runs (`dashboard/conversation.go:387,455`). An operator can therefore empty the prompt and reply of a reopened card, and have its gateway session deleted, during the paid run.
  - After an earlier prune, the reopened card's new conversation can never be archived or pruned (line 281).
- Recommendation: Choose one: refuse to reopen an archived or pruned card, restore the archive in the same mutation, or make prune skip non-terminal cards. Say what happens to a pruned card, and test it.

### The claimed ArcadeDB coverage does not exist - Severity: Major
- Affected scope: §5, "The conformance table covers the move on ArcadeDB (TC-125)"
- Finding and rationale: `ReadyReviewCard` appears in no conformance case. Its only test callers are `dashboard/rereview_test.go:284` and `dashboard/reviewnow_test.go:256,595,600`. The new status, rule and cleared reason would ship without a persistence check on the live store.
- Recommendation: Add a named conformance case that cancels, reopens and reloads the card, and update the "fifty-four cases" count in TC-125. Otherwise, remove the claim.

### "As `DONE` has it" describes half of the existing guard - Severity: Nit
- Affected scope: §3 item 1
- Finding and rationale: `DONE` is guarded twice: by task kind in `moveTask` (`dashboard/taskstate.go:165`) and by rule in `moveTaskWithLocked` (`dashboard/runner.go:492`). The design adds only the second, so `canMoveTask` would accept `CANCELED` to `READY` for any card. `legalMove` still blocks the board today (`dashboard/board.go:253`).
- Recommendation: Add the reviewer-role check to `moveTask` too, or say why one guard is enough.

### A second entry point also reopens canceled cards - Severity: Nit
- Affected scope: §2, third bullet
- Finding and rationale: `startOwnReview` does not return early for `CANCELED` (`dashboard/reviewnow.go:231-236`). Today `startRefusal` stops it; after item 3 it will reopen the card. It serves the merge sheet's "Try again" as well as Review now (`dashboard/handlers_repository_pr.go:159-162`).
- Recommendation: Name this path in §2 and include it in TC-1523.

### Card timing will book the canceled period as blocked - Severity: Nit
- Affected scope: §4
- Finding and rationale: `closeAt` books any terminal segment that is left as `BucketBlocked` (`dashboard/timing.go:184-190`). A card canceled for a week will show a week of blocked time. The comment there explains this only for D-084.
- Recommendation: Accept this explicitly or define another treatment, and update the comment.

### Contract gaps: non-goals, file names, counts and one citation - Severity: Nit
- Affected scope: §1, §3, §5
- Finding and rationale:
  - There is no non-goals list (`docs/designs/README.md`, rule 7).
  - Items 3 and 4 name no file (rule 3), and "counts" gives no numbers (rule 4).
  - `dashboard/prflow.go:285` is a comment; the dedup check is at line 296.
  - The rejected alternative's claim about rounds has no citation (rule 2).
- Recommendation: Add the missing items and correct the line reference.

**Solid:** the rollback claim holds, since `dashboard/taskfold.go:60-63` applies `To` without the transition table. `resolveFrom` also keeps the QA flow from reviving a canceled card. No new event type is needed, so BR-05 is respected.

Counts: B=0 M=5 N=4

## Triage of both reports (author)

1 critic, SEC security. The other three lenses and the canary were not run: the change is one state edge.

| Finding (reports) | Severity | Disposition | Note |
|---|---|---|---|
| A cancel during the post pays twice or resolves a newer run (1, SEC-1) | High / Major | PROPOSE FIX | §3.4: the forge is asked for every card that ran, and a card whose review is being posted is refused. The run id on the final write: DECLINE, the refusal removes the case |
| A hold can be erased (SEC-2) | Medium | PROPOSE FIX | §3.3 |
| The merge sheet and its *Try again* (1, SEC-3) | Major / Medium | PROPOSE FIX | §2: they do not reopen a canceled card |
| Tests that assert the old rule (1, SEC-4) | Major / Low | PROPOSE FIX | §5 |
| Archived conversations (1) | Major | PROPOSE FIX | §3.2: refused |
| No conformance case (1) | Major | PROPOSE FIX | §5 |
| One guard only (1, SEC-4) | Nit / Low | PROPOSE FIX | §3.1 |
| BR-56 (SEC-5) | Low | PROPOSE FIX | §5 |
| Canceled time counts as blocked (1) | Nit | ESCALATE | accepted, §4 |
| Contract gaps (1) | Nit | PROPOSE FIX | §6 |
