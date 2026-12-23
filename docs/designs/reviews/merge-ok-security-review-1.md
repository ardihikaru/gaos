# Security review of `docs/designs/merge-ok.md` (revision 1)

All paths are under ``. Code paths are under `dashboard/` unless stated.

## What this proposes

- GAOS labels a repository card's pull request `ai-assisted` and starts the AI review itself, without waiting for a webhook.
- A clean review of the whole diff ends with a line and a hidden `gaos-clean <head>` marker.
- A watch reads GitHub every 30 s. It shows a derived **Merge OK** column when the newest review, the marker and the head agree and GitHub allows the merge.
- An auto-fix admin may then click to merge, using the issue token with GitHub's `sha` guard. A merged pull request moves its card to Done.

## How the existing system works, per this document

- D-155 already opens a branch and a pull request from a card on an admin's click. Each step is stored before its write.
- A second account's review token posts the AI's review with a severity marker.
- A severity of `none` can also mean "the diff was lost or cut".
- GAOS does not merge these pull requests today. Merging and closing the card are manual.

## Claims that hold

- The back office has a real session gate and cross-origin check (`auth.go:664-691`, `:720-736`). The existing click also checks for an admin, read-only mode and replay (`handlers_repository_pr.go:311-327`), so "only an auto-fix admin" can be implemented.
- The three reasons why `none` is not enough are accurate (`prreview.go:528`, `github.go:501-512`, `prreview.go:829-860`).
- The `sha` guard is the right control against a late push.

## Findings

### SEC-1 The clean marker can be forged, because marker stripping is a single pass - Severity: High
- Component: clean verdict (§3.3, §5 row 3)
- Evidence: `docs/designs/merge-ok.md:92` says the AI "cannot write one". `prrevision.go:88` and `:104-106` remove markers with one `ReplaceAllString` and never re-check the result.
- Attack path:
  - Removing a marker nested inside another marker-shaped string can leave a new, valid marker behind. Text in the diff or description that steers the AI could therefore plant `gaos-clean`.
  - The post comes from the review token's own account, and GAOS appends the real `sev=none`. The "whole diff" and "nothing taken off" conditions are then bypassed.
  - The attacker must know the head hash, for example by editing the description after the push. A person must still click.
  - The AI can also write the visible "No issues found… can now merge" sentence itself. Stripping does not touch that.
  - I rate this High rather than Medium because the marker is the only carrier of the clean verdict.
- Remediation:
  - Store the verdict in GAOS when `afterRun` posts (review card, head, clean) and make that record the condition. The GitHub marker then becomes display only. This also covers a review body edited on GitHub afterwards.
  - Strip until nothing changes, and refuse to call a review clean if any `<!-- gaos-` remains.
  - For a clean review, post GAOS's fixed text, or put the AI's text under a clear "AI's text" heading.
  - Add a test for nested markers and for an imitated sentence.
- Effort: small

### SEC-2 The merge does not repeat D-155's publication gate, and accepts commits GAOS never made - Severity: High
- Component: merge conditions (§3.3, §3.5)
- Evidence:
  - `docs/designs/merge-ok.md:94-100` and `:119` list no check for a private repository, CI files, refused paths, or a head equal to the record's `Commit`. Line `:164` relies on D-155's earlier refusal.
  - That refusal runs only before publishing (`repository_pr_run.go:370-376`, `:379`). It reads the source and default branches, not the pull request's head (`githubissuepr.go:134-178`).
  - BR-81 limits GAOS to "only the files the administrator was shown" (`pustaka/docs/product/brd.html:1330`).
  - Once a pull request exists, the Result section returns before it lists any files (`handlers_repository_pr.go:93-130`).
- Attack path: someone with write access, or a leaked token, pushes a workflow, ownership or agent-instruction file to the `gaos/issue-` branch. A new AI review answers `none`. The admin sees Merge OK with no file list, and GAOS merges files that D-155 would have refused. The merge can then start CI on the target branch.
- Remediation:
  - Require `head == record.Commit`. Otherwise show "This pull request has commits GAOS did not make; merge it on GitHub."
  - Before the `PUT`, run `mayPublish` again and check the head's tree for CI files.
  - Show the file list and the commit next to the merge button.
- Effort: small

### SEC-3 The new steps do not fit the existing step guard and failure handling - Severity: Medium
- Component: step machine (§3.2, §3.5)
- Evidence:
  - `store_arcade_repository_task.go:198-206` skips the "in Review, same attempt" check only for `stepReviewer`.
  - `repository_pr_run.go:236-238` rewrites every failure with a pull request number to `stepReviewer`.
  - `repository_pr_run.go:145` resumes from that step.
  - The design (`docs/designs/merge-ok.md:73`, `:117`) does not say how `label`, `start` and `merge` behave in these places.
- Attack path: if `merge` is given the relaxed branch, a card that moved or ran again can still be merged. If the rewrite stays, a failed merge is recorded as a failed review request. **Try again** through `/pull-request` then resumes without the `head` the operator confirmed.
- Remediation:
  - State that `merge` always uses the strict guard, including the repository allowlist.
  - State that only `label`, `reviewer` and `start` are relaxed, and that a failure keeps its own step.
  - State that a stopped merge can be retried only through `/merge` with a fresh `head`. Test each case.
- Effort: small

### SEC-4 A "changes requested" review can be missed - Severity: Medium
- Component: review selection (§3.3)
- Evidence: `docs/designs/merge-ok.md:98` looks at each person's *latest* review. `github_reviews.go:48-55` reads one page of 100, and its header says a full page must be refused as truncated (`:13-14`). The revision loop does that (`prrevision.go:650`); the design does not.
- Attack path: a reviewer requests changes and later leaves a plain comment. The comment is now their latest review, so the objection disappears, although GitHub keeps the request in force. Separately, anyone who can review can push later reviews past the first page. On a branch without protection, `mergeable_state` does not catch either case.
- Remediation:
  - For each person, take the latest review among `APPROVED`, `CHANGES_REQUESTED` and `DISMISSED`, and ignore `COMMENTED`.
  - Treat 100 or more reviews as "not known", which means no Merge OK and no merge.
  - Count a "changes requested" from the review token's own account too.
- Effort: quick-win

### SEC-5 The reviewed diff is not bound to the commit it is pinned to - Severity: Medium
- Component: `prContext.Whole` and `HeadSHA` (§3.3, conditions 2 and 3)
- Evidence: `prflow.go:950-958` takes `HeadSHA` from an earlier pull request read, then lists the files in a second call that names no commit (`github.go:249`). `docs/designs/merge-ok.md:89` compares only the file count.
- Attack path: someone with write access pushes a harmless commit between the two reads, then force-pushes back. The AI read the harmless diff, but the review is pinned to the original commit. The marker, `commit_id`, head and `sha` all agree on code the AI never saw.
- Remediation: read the pull request again after the files. Set `Whole` only when the head hash, base and `changed_files` are unchanged. Add a test where the head moves between the reads.
- Effort: quick-win

### SEC-6 "Whole" does not cover shortened patches or mode changes - Severity: Medium
- Component: `renderDiff` (§3.3, condition 3)
- Evidence: `docs/designs/merge-ok.md:89` asks only that each file "has a patch". `github.go:84-93` already reads `additions` and `deletions`, but `renderDiff` (`:501-514`) prints neither these nor a file mode.
- Attack path: a patch that is present but shortened passes as whole. So does a file whose content and mode both change, because the reviewer is not shown the mode. The clean line then claims more than was read.
- Remediation: count the added and removed lines in each patch and require them to equal `additions` and `deletions`. Compare modes through the tree read, or state in BR-82 and in the operator's text that modes are not reviewed.
- Effort: small

### SEC-7 The record of who merged can be lost - Severity: Low
- Component: audit trail (§3.4, §3.5)
- Evidence: `docs/designs/merge-ok.md:109` records `Merged: {At}` from the watch, while `:122` records `{At, By, Commit}` from the click. Line `:124` lets the watch finish a merge that got no answer. `repository_pr.go:88-97` writes the event from the record's state and actor.
- Attack path: GAOS merges but loses GitHub's answer, and the watch records the merge without a person or commit. On GitHub only the issue token's account appears, so nobody can tell who approved it.
- Remediation: store the actor, head and method with the `merge` step before the `PUT`. When the watch finds that head merged, keep them. Otherwise record "merged on GitHub". Name all three in the event text.
- Effort: quick-win

### SEC-8 Other "GAOS never merges" statements are not in the change list - Severity: Low
- Component: rules (§4, row 12)
- Evidence: `docs/designs/merge-ok.md:149` amends BR-61, BR-69, BR-81 and D-155. `pustaka/docs/product/brd.html:1313` and `:1486` also say, without a limit, that GAOS never merges.
- Attack path: none directly. A later reader or reviewer agent would rely on a trust rule that is no longer true.
- Remediation: add both places to row 12, with the exact exception: a `gaos/issue-` pull request, a reviewed commit, and an auto-fix admin's click.
- Effort: quick-win

SEC-1 and SEC-2 block the "Approved" status under `docs/rules/gaos-design-review.md:101-102`.

**Not verified:** GitHub's own behaviour (editing of review bodies, shortened patches, a comment not clearing "changes requested") is general knowledge that I did not test. I opened no credential file, so I did not check the tokens' real permissions.

Counts: Critical=0 High=2 Medium=4 Low=2
