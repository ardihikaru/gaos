# Repository review switch: Comprehension lens, round 1

# Design review: `docs/designs/repo-review-switch.md`

**Scope note:** your message named `.claude/rules/` as the rubric. My standing instructions forbid opening anything under `.claude/`, so I did not read it. I used `docs/rules/gaos-design-review.md`, `docs/designs/README.md`, the BRD rules and the code. I searched the decision log and open-question register but did not read their entries, so I checked D-numbers only through the BRD and code comments.

## What this proposes

- **Switch:** each linked repository of a product gets an AI review setting, on by default. Auto-fix admins change it in the *Repositories* block, and other signed-in users see a chip when it is off.
- **Storage:** `Master.ReviewOff` holds the lower-case entries, saved as the `Product` property `reviewOffRepos`. It is set through `SetRepoReview` and a new `action=review` on the existing repos route. Unlinking forgets it.
- **Planning when off:**
  - An opened pull request gets no reviewer card, label or classification, but keeps its QA card, row and template record.
  - A merge gets no review at merge.
  - A waiting pull request with nothing left to plan leaves the card-cap queue.
- **Exceptions:** *Review now* bypasses the switch through a new `PREvent.Asked`. Re-review labels, the tasks API, revision rounds and existing cards are unchanged.
- **Pages:** the open pull request row shows *AI review off*, and a failed save resets the select.

## How the existing system works, per this document

- Every opened pull request in a linked repository gets a reviewer card and a QA card. The only ways to stop reviews are to unlink the repository or unassign the reviewers for the whole product.
- The planner runs under the store lock. The handler does the forge reads before it.
- Pull requests refused by the card cap wait on their row, and `replanCapped` retries the oldest one first.
- Repository kinds already follow the same setter, route and storage pattern. Only the first product that lists a repository gets its events.

I could paraphrase every section. The storage, setter, route order and rollback claims match the code.

## Findings

### Review now is silently lost when the card cap is full - Severity: Major
- Affected scope: §2 table (rows "waited for card room" and "Review now"), §3.3
- Finding: `Asked` exists only on the in-memory event.
  - With the cap full, `reviewNow` marks the row as waiting and tells the admin "The review is planned when there is room" (`dashboard/reviewnow.go:567-568`).
  - `replanCapped` later builds a new `PREvent` without `Asked` (`dashboard/prcap.go:174`). With the switch off, the reviewer spec is dropped and the wait mark is cleared.
  - The requested review never runs and nobody is told. This contradicts "The review runs", and the two table rows conflict for this case.
- Recommendation: Persist the request on the pull request row beside `CapSkippedAt`, have `replanCapped` restore `Asked`, and clear both together. Alternatively, refuse Review now when the cap is full and the switch is off. Add the chosen files (such as `prcap.go`) to §4 and a cap-full test to §5.

### The automatic review of GAOS's own pull requests is not addressed - Severity: Major
- Affected scope: §2 table, §3.3 (`Asked` "set only by `reviewNow`")
- Finding: `reviewNow` is not only the Review now button.
  - `startOwnReview` also calls it (`dashboard/reviewnow.go:255`, wired at `dashboard/main.go:690`) for pull requests opened from a repository card (D-156). As written, those are reviewed even with the switch off.
  - That may be right, because BR-82 allows GAOS to merge such a pull request only after a clean AI review. The design never says so, and the toast "New pull requests get no AI review" would be untrue.
  - The cap problem above also applies here: `startOwnReview` treats "waits for room" as success, so the review BR-82 needs could disappear.
- Recommendation: Add a table row that states the decision and its BR-82 reason, adjust the toast or docs text, and add a test.

### Business rules that this change alters are not in the change list - Severity: Major
- Affected scope: §4
- Finding: `pustaka/docs/product/brd.html` is missing from §4.
  - BR-72 says a merge request that is QA at open and not at merge "gets the unit watch and a review at merge". The switch makes that false.
  - BR-74 says GAOS plans the waiting pull requests as soon as there is room. The switch adds a case where one leaves the queue with nothing planned.
  - The BRD records such changes as "Amended by D-…". Without that, the authoritative rules contradict the code.
- Recommendation: Add `brd.html` to §4, name the amended rules (at least BR-72 and BR-74), and state the rule for the switch itself.

### "The planner decides" is not true when the switch changes mid-event - Severity: Nit
- Affected scope: §3.3, last paragraph
- Finding: This matters when the handler reads *off* and the planner reads *on*.
  - Merged: the handler has already set `ev.NoReview`, which suppresses the review whatever the planner reads.
  - Opened: classification was skipped, so `reviewerRoleFor` gives the legacy reviewer role. `warmContexts` uses the card's stored role and never reclassifies, so this is not the same as "what a restart leaves".
- Recommendation: Leave `NoReview` alone and let the planner's own check handle merges. For opened pull requests, either accept the legacy role explicitly or describe how the role is recovered.

### The chip does not keep unreviewed merges visible - Severity: Nit
- Affected scope: §7 first bullet, against §3.4 last bullet
- Finding: §7 relies on the chip to keep merges without a review visible, but §3.4 shows it only on open rows. After the merge the row reads *not reviewed*, like any other. The chip also follows the current switch, so turning reviews on changes it for older open rows.
- Recommendation: Extend the chip to merged rows, or correct §7 to say it covers open pull requests only. Also say whether these rows stay under the "Not reviewed" filter.

### Some line anchors are off - Severity: Nit
- Affected scope: §3.3
- Finding: The early return is at `prflow.go:362`, not 366. The unit-test skip is at 278, not 279. The event in `reviewNow` is built at `reviewnow.go:492`, not 491.
- Recommendation: Correct the anchors, and name the condition (`len(fresh) == 0 && len(events) == 0`) for the early return.

Counts: B=0 M=3 N=3
