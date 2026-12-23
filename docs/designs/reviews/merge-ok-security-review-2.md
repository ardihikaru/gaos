# Security review: `merge-ok.md`, revision 2

Reviewed: `docs/designs/merge-ok.md`. Below, `design:N` is a line of that file. Code paths are relative to `dashboard/`.

## What this proposes

- After an admin opens a repository card's pull request, GAOS labels it `ai-assisted` and asks the reviewer. It then starts one paid AI review without waiting for GitHub's event.
- `afterRun` computes a verdict and stores it at the end of the review card's `BlockReason`.
- A 30-second watch reads GitHub and stores `OK: <head>` or `Merged` in the card's `repositoryPR` record.
- A REVIEW card with `OK` appears in a derived **Merge OK** column. An auto-fix admin can then merge with the issue token, pinned by `sha`.

## How the existing system works, per this document

- D-155 creates a commit, branch and pull request from a click. Progress is stored as a claimed JSON record in the task batch.
- Reviews are separate `pr-reviewer` cards, posted with a second account's token. GAOS comments and never approves or merges.
- Board columns are a pure function of task status. The board refuses illegal moves.

**What holds:**
- Pinning the merge with `sha`, requiring the head to be GAOS's own commit, and re-running `mayPublish` are sound.
- Keeping the verdict out of GitHub comments removes the forgery path.
- The merge route reuses the real session, admin, read-only and replay checks (`handlers_repository_pr.go:311-327`).

## Findings

### SEC-1 A finished review makes `start` fail forever and hides the Merge button - Severity: High
- Component: step table (§3.6), Result section rows (§2), §3.2
- Evidence:
  - design:45, 86-88, 150
  - `reviewnow.go:346-361` (`reviewPrechecks` refuses on `startRefusal`)
  - `reviewoutcome.go:165-168` (a posted review is refused with "already reviewed")
- Attack path: no attacker is needed.
  1. `label` or `reviewer` fails, for example because the reviewer login is refused.
  2. GitHub's event arrives anyway, and the review runs and ends clean. The watch puts the card in Merge OK.
  3. The sheet still shows row 2, because it comes before row 11. The admin clicks **Try again**.
  4. `start` hits "The agent already reviewed this pull request". The table maps any refusal to failed, so row 2 returns on every click and Merge never appears.
  - The step table treats only a *running* card as done. A pull request reviewed before this version ends the same way.
- Remediation:
  - Before the prechecks, `start` reads `outcomesOf` for the pull request. Treat `Posted`, DISPATCHED, RUNNING, REVIEW, DONE and AWAITING_INPUT as done.
  - Let a failed `label` or `reviewer` step show its message without blocking rows 9 to 11.
  - Add a row for "reviewed, but no verdict recorded".
  - Test a retry after the review has finished.
- Effort: small

### SEC-2 The verdict is `clean` by default when findings are not in the expected format - Severity: High
- Component: verdict (§3.3)
- Evidence:
  - design:98, 102, 104
  - `prreview.go:338` (`alertItemStart` needs a digit at column 0)
  - `policygap.go:144-153` (`headSeverity` reads tags only before `Reason:` or a fence)
  - `policygap.go:180-182, 206-208` (with severity `none`, untagged items are dropped and the body becomes "No coding policy violation found")
- Attack path:
  - Text in the diff, or ordinary model drift, yields `severity: none` with findings as bullets, prose, bold numbers, or items whose tag follows `Reason:`. None of these counts as a finding, so the verdict is `clean`.
  - With a policy catalog, GAOS also replaces the body. The person who should "look again" sees only the clean line.
  - An untagged item that cites a policy or `[GENERAL]` is dropped too.
- Remediation: fail closed.
  - Compute the verdict on the raw body, before the policy sort.
  - Return `findings` when any severity tag above `none` appears anywhere outside a fence, when any policy, `GENERAL`, `PP-n` or injection citation appears, or when any `path:line` anchor appears.
  - Return `findings` whenever `sorted.Dropped > 0`, unless every dropped item is explicitly tagged `(none)`.
  - Add tests for bullets, preamble prose and a tag after `Reason:`.
- Effort: small

### SEC-3 The verdict is lost, or contradicts GitHub, when the post and the record are split - Severity: Medium
- Component: verdict stored in `BlockReason` (§3.3)
- Evidence:
  - design:94, 99, 108
  - `reviewnow.go:463-475` (a post found on the forge rewrites the reason to `review posted (found on the forge)`, with no verdict)
  - `prreview.go:930-931` (resume after a crash)
  - `prreview.go:869` (the store error is ignored)
  - `prreview.go:866, 975-976` and `prflow.go:1097` (other code wraps the reason or appends to it)
- Attack path:
  - The post succeeds but its answer times out, or GAOS restarts before `ResolvePRCard`. GitHub then says "A person can now merge", while GAOS holds no verdict, or `unread` because the cache is gone.
  - After `found on the forge` the card stays FAILED but counts as posted. Row 6 offers **Review now**, which SEC-1 refuses.
  - Writing the reason before the post is not a fix. `resumeReviews` skips any card with a reason (`prreview.go:1023-1025`).
- Remediation:
  - Store `Review: {Commit, Verdict}` in the `repositoryPR` JSON before the post. That needs no schema change.
  - Have the resume and "found on the forge" paths reuse it. If it cannot be stored, do not add the clean line.
  - If the reason text is kept, parse one anchored token anywhere in it, not "at the end".
- Effort: small

### SEC-4 The watch and a running click overwrite each other, which can erase the merge record - Severity: Medium
- Component: watch (§3.4), merge (§3.5)
- Evidence:
  - design:121, 123
  - `repository_pr_run.go:221-245` (the worker saves its whole in-memory copy)
  - `store_arcade_repository_task.go:228-243` (the store compares only `Claim`; `At` has one-second resolution)
- Attack path:
  1. The watch reads "any record whose `merge` step has no result", which includes a merge still in flight.
  2. The PUT succeeds but its answer is lost. The watch records `Merged` and moves the card to DONE.
  3. The worker, holding the same claim, saves its older copy with `Fail` set and no `Merged`.
  4. The card has left REVIEW and the step is empty, so the watch never looks again. The record of who merged is gone.
  - In the other direction, a worker save within the same second passes the `Claim` and `At` check, so the watch can restore an older step.
- Remediation:
  - Add a revision counter to the record, raise it on every write, and require it in every write, the worker's included.
  - Make the watch skip records that are `busy`.
  - Make the store keep a `Merged` that is already set.
  - Test both orders.
- Effort: small

### SEC-5 Opening the sheet becomes a GET that writes, also for read-only accounts and in replay - Severity: Medium
- Component: Result section route, watch
- Evidence:
  - design:58, 121 ("Opening the sheet makes the same read and stores the same result")
  - `handlers_repository_pr.go:291-300` (the GET route checks only `requireBO`)
  - `store_arcade_repository_task.go:211-215` (`recordRepositoryPR` has no replay check; only `enterRepositoryPR` has one, at :194)
- Attack path:
  - A read-only or non-admin account opens a sheet and thereby writes an event, changes `OK` and moves a card to DONE.
  - `repositoryPRs` holds the `ArcadeStore` directly, so the `readOnly` replay wrapper does not apply. In a replay the same GET would write live state.
  - `?again=1` also lets any signed-in account force forge reads outside the "at most 1,200 an hour" limit.
- Remediation:
  - Keep the GET free of writes. It may display its fresh read and mark the card due for the next watch pass.
  - Put the `replayAtSeq` check inside the watch's store method.
  - Share one per-card minimum interval between the sheet and the watch.
  - Test the GET with a read-only session and in a replay.
- Effort: small

### SEC-6 The "whole diff" rule accepts binary files and mode changes the AI never saw - Severity: Medium
- Component: verdict `partial` (§3.3)
- Evidence:
  - design:104 ("a binary file is not")
  - `github.go:84-93` (the fields GAOS reads)
  - `github.go:501-512` (a file without a patch is written as its name only)
  - `repository_change.go:126, 159, 184` (GAOS sends mode-only changes and deletions of any file)
- Attack path:
  - To my knowledge GitHub's files API reports a binary file with `additions: 0`, `deletions: 0` and no `patch`. That is identical to an empty file, so the rule calls it whole. Confirm this with one live read.
  - New binaries are refused by D-155, but a deleted binary is not.
  - A change from `100644` to `100755` also has zero counts and no patch. The AI sees only a file name, and GAOS then says it found no issues in the commit.
- Remediation:
  - Treat a file with no patch as not whole, unless it is a pure rename (`renamed`, zero changes) or its blob SHA is the known empty blob. Read `sha` for that.
  - Mark mode changes in the record's `Files`, and use `partial` when there is one.
  - Build test 4 from recorded GitHub answers, not invented counts.
- Effort: small

### SEC-7 A stored `OK` survives a new run of the card - Severity: Medium
- Component: derived column (§3.7)
- Evidence:
  - design:123, 159 (`boardColumnOf` answers `merge-ok` for "a REVIEW task whose record has `OK`", with no attempt check)
  - `store_arcade_repository_task.go:166-174` (the latest attempt is known only by scanning the runs)
- Attack path:
  - A card leaves Merge OK for Ready, runs again and returns to REVIEW. The old `OK` is still stored, so the board shows Merge OK for files no one reviewed.
  - This lasts until the next watch read, or indefinitely while GitHub is down, because "not known changes nothing".
  - The merge itself is still refused by the attempt check, so this misleads but does not bypass. The board meanwhile refuses Done and Review for the card.
- Remediation:
  - Define the column as REVIEW, no active run, `OK == Commit`, and `Attempt ==` latest attempt.
  - Compute latest attempts in one pass per board build (`buildCardIndex`, `board_page.go:497`), not one run scan per card.
  - Use the same function in `MoveCard` and `moveIsDispatch`.
  - Test a re-run with GitHub unreachable.
- Effort: small

### SEC-8 Merge OK accepts failing checks without telling the person - Severity: Medium
- Component: merge conditions (§3.4)
- Evidence: design:53, 54, 118 (`mergeable_state` may be `unstable`; no row mentions checks)
- Attack path:
  - `unstable` means GitHub could merge, but a commit status is failing or pending. External apps can report one even though `mayPublish` finds no CI file.
  - A failing secret scan or build would still give "The AI found no issues… then merge", with nothing about the red check.
- Remediation: do one of these.
  - Drop `unstable`, and add the row 10 sentence "Checks on GitHub failed or are still running."
  - Keep it, and show that sentence directly above the Merge button.
- Effort: quick-win

### SEC-9 A merge made by someone else can be recorded as the clicker's - Severity: Low
- Component: audit trail (§3.5, §6)
- Evidence:
  - design:140, 201
  - `github.go:44-81` (`ghPR` has no `merged_by`)
- Attack path: an admin clicks Merge and the call never reaches GitHub. Another person then merges on GitHub. The watch sees "merged" and records the admin who clicked, so the audit event names the wrong person.
- Remediation:
  - Read `merged_by.login`. Attribute the merge to the clicker only when it equals the issue token's login and the stored step is `merge`.
  - Otherwise record "merged on GitHub by <login>".
  - Use `actor()`, not `By`, because a second person's click is stored in `Retried` (`repository_pr.go:72-77`).
- Effort: quick-win

### SEC-10 Three parts cannot be built as written - Severity: Low
- Component: store transaction, step failure text, phase 2 wiring
- Evidence:
  - design:125, 88, 182
  - `store_arcade_repository_task.go:254, 303-311` (the batch write takes and accepts exactly one event)
  - `runner.go:477-498` (`moveTaskLocked` changes memory and emits before anything is persisted)
  - `repository_pr.go:32, 139` (`Fail` is a code; an unknown one reads "The reason is not known.")
  - `main.go:481-483` (`newRepositoryPRs` runs before `flow` exists)
- Attack path: none directly.
  - "In the same transaction the card goes to DONE" needs two events. If `moveTaskLocked` is called first and the commit fails, memory says DONE and the database says REVIEW.
  - `start` "failed, with its text" would lose that text.
  - Phase 2 calls the review flow but does not list `main.go`.
- Remediation:
  - Specify a store method that builds the moved task and both events, persists them, and only then applies them to memory, as `insertRepositoryBatch` does (:99-105).
  - Give `start` failures their own codes, or a bounded `FailText` field.
  - Add `main.go` to phase 2.
- Effort: small

Counts: Critical=0 High=2 Medium=6 Low=2
