I reviewed `docs/designs/merge-ok.md` against the code; code paths below are under `dashboard/` in that root. The core shape is sound: a derived column instead of a new status, a person's click for the merge, and GitHub enforcing `sha`. No finding is a Blocker. There are seven Majors, and the largest simplification is finding 1.

### 1. GAOS posts its own verdict to GitHub, then polls to read it back - Severity: Major
- **Affected scope:** §3.3 (`gaos-clean` marker, "newest review posted by…"), §3.4, change 6.
- **Simplicity rationale:**
  - `afterRun` already knows the verdict when it posts, and it stores the outcome on the review card (`prreview.go:863-870`, `:1002`). `reviewoutcome.go:12-16` treats those reasons as extensible prefixes.
  - The design instead writes a second marker, lists all reviews, filters by account and matches a hash to recover the same fact.
  - The cost is high. 20 cards × 2 reads × 120 passes an hour is 4,800 requests, close to GitHub's usual 5,000 an hour for a user token. The same token also posts reviews and runs the existing poller.
  - `fixPRPoller` already ticks every 30 s and reads each open pull request's row every 5 minutes, with backoff (`fixprpoll.go:23-28`, `:379-435`). The design does not mention it.
- **Recommendation:**
  - Store clean plus the reviewed head on the review card in `afterRun`, and drop the `gaos-clean` marker. Keep the visible line.
  - The watch then needs one pull request read per card. List the reviews (for a person's "changes requested") only when the card would enter Merge OK, and again before the merge.
  - Extend `fixPRPoller` with a faster cadence for these cards, or say why a second poller is needed.

### 2. "Review again" cannot work after a high or critical finding - Severity: Major
- **Affected scope:** §2 row "Reviewed, with findings"; §3.1; §3.3 "takes off"; §3.4 "only when the latest review card is finished"; §3.5 "Review again".
- **Simplicity rationale:**
  - A posted high or critical review leaves its card in REVIEW with `needs-manual` (`prreview.go:979-990`). So does an uncovered serious finding on an agent's pull request (`:909-912`, `:993-994`), and the new label makes these pull requests agent-authored.
  - Once round 2 is planned, round 1 is an unfinished card that is not the latest (`reviewoutcome.go:119-122`). `startRefusal` then answers "Another review of this pull request is not finished." (`:171-172`), and `ReadyReviewCard` asks it again under the lock (`reviewnow.go:598-601`).
  - Changing only the `Posted` case, as §3.2 proposes, does not fix this. Round 2 would sit on the board, planned and unstartable.
- **Recommendation:** Define "finished" as posted or in a final status, not as DONE. Either ignore posted earlier rounds in `Unfinished`, or have the click resolve the held round to DONE. Add a test for high, then new commits, then Review again.

### 3. The `start` step would record success when no review started, and the new steps do not fit the existing guards - Severity: Major
- **Affected scope:** §3.2 ("All of its refusals stay… card cap full", "A failure stops there"), change 5.
- **Simplicity rationale:**
  - `reviewNow` returns several non-starts as a toast with a nil refusal: card cap full (`reviewnow.go:513-515`), "did not start", "planned, not started" and "blocked" (`:546-569`). A step that checks only the refusal would finish as done, and the reason would be lost.
  - Any failure with a pull request number is rewritten to step `reviewer` (`repository_pr_run.go:237-238`).
  - `plan` continues only from `reviewer`; for an open pull request it otherwise rejects with "exists already" (`:142-151`). That would block Try again and Merge.
  - `enterRepositoryPR` exempts only `reviewer` from the attempt check (`store_arcade_repository_task.go:198-206`). An adopted pull request can have `Attempt` 0 (`repository_pr_run.go:333`), so `label` would be refused there.
- **Recommendation:** Add a small table to §3.2: for each step, its entry condition, what Try again does, and which `toast.outcome` words count as started, waiting or failed. Name these three functions in the change list.

### 4. Reordering inside Merge OK breaks ranks and replay - Severity: Major
- **Affected scope:** §3.6 ("and reordering inside it"), test 13.
- **Simplicity rationale:**
  - `reorderColumn` groups cards by `columnOf(status)` (`board.go:482-487`), so index 1 in Merge OK would be applied across all Review cards.
  - The task fold replays `TaskReordered` through the same function (`taskfold.go:64-66`) and has no pull request record. If the live side uses the derived column, live and replayed ranks differ.
  - The design lists neither function.
- **Recommendation:** Drop reordering in Merge OK. The column will hold few cards, and nobody asked to rank them. Refuse it with one sentence, or treat the drop as a no-op.

### 5. "Review again" is offered where it cannot help, or only re-rolls the verdict - Severity: Major
- **Affected scope:** §2 rows Merge OK, "with findings", "not the whole change", "cannot merge"; §3.3 condition 3.
- **Simplicity rationale:**
  - On an unchanged head, a second paid run after a finding is another draw from the model. Clicking until it says `none` would put the same code in Merge OK, because only the newest review counts.
  - After a cut diff or a file without a patch, a new run sees the same diff and fails the same test. In Merge OK or during a conflict it changes nothing.
  - Condition 3 also shuts out harmless changes for good. An added empty file, such as an empty `__init__.py`, has no patch and is no rename.
- **Recommendation:** Offer Review again only when the head moved, or when the diff was lost or the post was unpinned. Treat an empty blob as whole. For a pull request with a binary file, say plainly that it must be merged on GitHub.

### 6. The rule amendments are incomplete, and the opening click now spends money silently - Severity: Major
- **Affected scope:** §3.2, change 12, §2 ("One paid AI run").
- **Simplicity rationale:**
  - BR-56 lists every permitted start of a turn, and names only Review now as a person's start for reviews (`pustaka/docs/product/brd.html:1311`). A review started by **Open pull request** is not in that list.
  - BR-62 says "GAOS never merges" without exception (`brd.html:1313`).
  - Change 12 amends only BR-61, BR-69, BR-81 and D-155.
  - The text above **Open pull request** (`handlers_repository_pr.go:232-243`) names the branch, reviewer and issue, but no AI run.
- **Recommendation:** Add BR-56 and BR-62 to change 12. Add "Starts one paid AI review." to the text above **Open pull request**.

### 7. The merge text promises to close the issue even when it will not - Severity: Major
- **Affected scope:** §2, Merge OK row: "Merging adds a merge commit to develop and closes issue #251."
- **Simplicity rationale:** The body says `Closes` only when the base is the default branch, otherwise `Refs` (`repository_pr_run.go:396`, `repository_pr.go:191-194`). The existing section already separates the two cases (`handlers_repository_pr.go:236-240`). The design makes this text the only confirmation of a merge, so it must be true.
- **Recommendation:** Reuse the existing two-case sentence. In the second case say "Issue #251 must be closed by hand."

### 8. An existing label helper is missed, and the merge-method fallback is speculative - Severity: Nit
- **Affected scope:** §3.1, §3.5 step 2, §5 "The token could merge anything", change 4.
- **Simplicity rationale:**
  - `ghWriter.addLabels` already creates a missing label and adds it (`githubwrite.go:534-551`), and `issuePRWriter` wraps that writer (`githubissuepr.go:26`).
  - The merge / squash / rebase fallback adds a read, a ten-minute cache and variable text, with no repository named that needs it. The existing policy merge always uses `merge` (`policysync_git.go:340-343`).
  - That same call means §5's test, "allows that call in that file alone", fails as worded. §6 item 15 has the right limit: "with the issue token".
- **Recommendation:** Call `addLabels`. Send `merge` only, and show GitHub's 405 as the reason. Use the §6 wording in §5. Keep a separate `mergePull`, because the policy one sends no `sha`.

The size claim checks out: TC-1375 to TC-1390 is 16 cases, and §6 lists 16. The alternatives in §7 are fairly stated, except that storing the verdict in GAOS (finding 1) was never considered.

Counts: B=0 M=7 N=1
