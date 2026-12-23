# A clean AI review puts a card in Merge OK, and a click merges it

Status: **Approved** by the operator on 2026-12-23, revision 3, after two rounds (`reviews/merge-ok-triage-1.md`, `-triage-2.md`). Line references: `main` at v0.115.0 (2708a7f); paths are under `dashboard/` unless they say otherwise.
Security lens: applies (a write token gains two calls, one of them a merge; a model's verdict becomes a precondition of a write).
Numbers claimed: D-156, BR-82, TC-1375 to TC-1390, v0.116.0. They are taken again at the last rebase.

**Terms**

- **Repository card**: a card made by "New repository task"; GAOS opens a GitHub issue for it. On a click, GAOS opens its pull request (D-155, `docs/designs/repository-task-pr.md`). Its progress is the record `repositoryPR` (`repository_pr.go:32`), stored as JSON in the card's batch.
- **Review card**: the separate card on which the AI reviews one pull request. Its job is `pr-reviewer`.
- **Issue token**: opens the issue and the pull request. **Review token**: another account's; it posts the AI's review. No worker and no agent holds either.
- **Result section**: the part of the timing sheet (the `i` button) that shows the changed files and the pull request (`handlers_repository_pr.go`).
- **Head**: the newest commit of the pull request's branch.
- **Revision loop**: GAOS answering a review with new commits (D-112). It is off by the operator's choice (D-151).
- **Auto-fix admin**: an account on the list that may already click **Open pull request**.

## 1. The problem

The operator opened the first pull request from a repository card on 2026-12-23. Four things were missing:

1. Nothing on GitHub says that an AI wrote it.
2. The review depends on GitHub's event reaching GAOS through Brain Town. For this repository it did not arrive, so nobody reviewed it.
3. When a review finds nothing, neither the pull request nor the board says that it may be merged.
4. Merging, and closing the card afterwards, is manual work outside GAOS.

The operator asked (2026-12-23) for: a label for AI-made pull requests; a review of them; a "no issue" comment when nothing is found; a new board column **Merge OK**; there, a person looks again and merges with a GAOS button or on GitHub.

## 2. What the operator sees

**The board** gets a tenth column, **Merge OK**, between Review and Blocked. It holds repository cards only. A card there has a **Merge…** button, which opens its timing sheet at the Result section; the card's `PR #252` link opens GitHub.

**On GitHub**, the pull request has the label `ai-assisted`. A clean review (§3.3) ends with a line written by GAOS, not by the AI:

> ✅ No issues found in `7b33c16`. A person can now merge this pull request.

With `GAOS_PR_REVIEW_LANG=id`: "✅ Tidak ditemukan masalah pada `7b33c16`. Pull request ini dapat di-merge oleh seseorang."

**Above Open pull request**, the text gains: "GAOS then starts one paid AI review."

**The Result section** of an open pull request keeps the lines of D-155 (branch, author, reviewer, issue) and now lists the files GAOS committed (`repositoryPR.Files`). Below them, the first row that fits decides. Row 2 is the exception: its line and button are shown, and rows 3 to 11 still apply below it.

| # | Situation | Text | Button |
|---|---|---|---|
| 1 | A click's work is going on | "Adding the label…", "Asking for the review…", "Starting the AI review…", "Merging…"; updated every 2 s | disabled |
| 2 | `label`, `reviewer` or `start` stopped | "Stopped while adding the label. <reason>" | **Try again** |
| 3 | The card has run again since | "It holds the files of attempt 4. Later changes are not in it." | none |
| 4 | The pull request was found on GitHub, not made by this card's record (`Attempt` 0) | "GAOS does not know which attempt its files come from. Merge it on GitHub." | none |
| 5 | The head is not the commit GAOS made | "This pull request has commits that GAOS did not make. Merge it on GitHub." | none |
| 6 | No review card, or it failed or is blocked | "The AI has not reviewed this pull request." and the card's reason. "One paid AI run." | **Review now** |
| 7 | The review card is planned, waits for room, or runs | "The AI review has not started yet." / "The review waits for room on the board." / "The AI is reviewing this pull request." | none |
| 8 | The review card is held, canceled, or belongs to a person | "A person must look at the review." with a link to the review card | none |
| 9 | Reviewed, not clean, or no verdict was recorded ("It is not known what the AI read.") | the sentence of the verdict (§3.3), then "Read it on GitHub. You can merge it there." | none |
| 10 | Clean, GitHub is not ready | one sentence each: "GitHub is still checking whether it can be merged." / "It is a draft." / "It goes into <base>, not into develop." / "It conflicts with develop." / "GitHub's rules block it." / "Checks on GitHub failed or are still running." / "It is behind develop." / "A reviewer asked for changes." / "It has too many reviews to read." | none |
| 11 | Merge OK | "The AI found no issues in commit 7b33c16. Look at the files yourself, then merge." "Merging adds a merge commit to develop and closes issue #251. The branch stays." If the last merge stopped, its reason comes first. | **Merge into develop** |

When develop is not the default branch, the sentence about the issue is the existing "Issue #251 must be closed by hand" (`handlers_repository_pr.go:236`). There is no second confirmation: the text states the target, the method and the effect. Buttons are for auto-fix admins; others read the same text.

**After a merge** by the button, the card moves to **Done** at once. After a merge on GitHub it moves when the watch (§3.4) next reads the pull request: within about a minute in the first hour after the review, otherwise within about five. A closed pull request puts its card back in **Review**.

**Moving a card by hand** out of Merge OK is possible to Ready (run again) and Canceled, as from Review. All else is refused:

| Move | Reason shown |
|---|---|
| Merge OK → Done | "Merge the pull request; the card then moves to Done by itself." |
| Merge OK → Review | "GAOS moves it back when the pull request can no longer be merged." |
| any → Merge OK | "GAOS puts a card here when the AI review of its pull request found no issues." |
| within Merge OK | "Cards in Merge OK cannot be reordered." |
| any, while the merge is being sent | "The pull request is being merged." |

## 3. How it works

### 3.1 The label

`LabelAIAssisted = "ai-assisted"` exists (`prrevision.go:24`). A new step `label` uses the existing `ghWriter.addLabels` (`githubwrite.go:534`), which creates a missing label. Adding it twice changes nothing.

The label has a meaning today, and we keep it (`agentAuthored`, `prrevision.go:154`): the AI's review only comments, and never asks for changes. D-155 said that such a pull request is reviewed as a person's; that ends. If the operator turns the revision loop on, its commits are not GAOS's first commit, so row 5 applies and the merge is done on GitHub.

### 3.2 GAOS starts the review itself

A new step `start` runs the code behind **Review now**: the checks of `reviewPrechecks` (`reviewnow.go:346`), `canonicalRow`, `takeReview`, `reviewNow`. The checks move into a function that needs no request; the row is built from the record, as `handleReviewByRef` does (`:304`). It does not wait for GitHub's event. If the event comes too, both plan the same key in GitHub's own spelling, and the store keeps one card.

The step first looks at the pull request's review card. If one is posted, running, waiting for an answer, in Review or done, the step is done: `reviewPrechecks` would refuse it as "already reviewed", on every click.

What `reviewNow` answers, and what the step makes of it:

| Answer | Step |
|---|---|
| `started`, `already posted` | done |
| `waits for room`, `planned, not started` | done; row 7 shows the rest |
| `refused`, `blocked`, `not started`, or a refusal | failed; the text is kept in a new field `FailText`, at most 300 characters, because `Fail` holds only known codes |

### 3.3 The verdict

**A severity of `none` is not enough.** Today it is also the answer when the AI saw nothing: a restart loses the diff and the packet asks for `none` (`prreview.go:528`); `renderDiff` stops at a size limit without saying so (`github.go:501`); GitHub leaves out or shortens the patch of large files; a policy catalog takes findings off before the post (`policygap.go:170`); and an AI can write `severity: none` above a list with a real finding.

`afterRun` decides one verdict from the AI's **raw** reply, before the policy sort and before the post, and **stores it in GAOS**: `Review: {Card, Commit, Verdict}` in the card's `repositoryPR` record. Nothing is read back from GitHub's comments, so nobody can plant it there. A post that is found on the forge later, or resumed after a restart, reuses the stored verdict. If it cannot be stored, the line of §2 is not added. The first row that fits:

| Verdict | When | Sentence in row 9 |
|---|---|---|
| `findings` | the AI's severity or the posted one is not `none`; or, outside code blocks, the raw text has a severity tag above `none`, a citation of a policy, `GENERAL`, a proposal or an injection, or a `path:line`; or the sort took off or dropped an item that is not tagged `(none)` | "The AI reported a medium issue." or, with none posted, "The AI reported something that needs a person." |
| `unread` | the diff was not in the cache at the post, or the review was not pinned to its commit | "It is not certain which commit the AI read." |
| `moved` | the head, the base or `changed_files` differed between a read before and a read after the file list | the same sentence |
| `partial` | the diff is not whole | "The AI did not see the whole change." |
| `clean` | otherwise | |

This fails closed: a clean review that lists what it checked can come out as `findings`, and is then merged on GitHub. The diff is **whole** when `renderDiff` wrote every file, their number is `changed_files`, and in every file the `+` and `-` lines of the patch are as many as `additions` and `deletions`. A file without a patch is whole only as a pure rename or with the known hash of an empty file: a binary file looks the same as an empty one in the counts. A change of a file's mode, which GitHub's list does not show, is marked in the record's `Files` and makes it `partial`.

The line of §2 is added only for `clean` on an `ai-assisted` pull request; one that no repository card opened has no record, and its line decides nothing. All other reviews stay byte for byte as they are. Apart from this feature, `stripMarkers` makes one pass and a nested marker survives it (`prrevision.go:104`); it will repeat until nothing changes.

A verdict is final for that commit. **There is no "review again"**: another run on the same code would only be another draw until it says `none`.

### 3.4 When a card is in Merge OK

All of these, on one read of GitHub with the issue token, so the review token's quota stays for the reviews:

1. The card is in REVIEW, no run is going on, and the pull request holds the files of its latest attempt (`Attempt` not 0).
2. The pull request is open and no draft; its head repository, head branch and base are the card's.
3. **The head is the commit GAOS made** (`repositoryPR.Commit`), which D-155 checked for secrets, paths, modes and CI files and showed to the admin.
4. The review card's verdict is `clean` for that commit.
5. `mergeable` is true and `mergeable_state` is `clean` or `has_hooks`. `unstable` (a check failed or is running) is not enough.
6. No person's request for changes stands: per person, the newest review among APPROVED, CHANGES_REQUESTED and DISMISSED counts, and plain comments do not. A list of 100 reviews is a full page and counts as "not known".

**The watch** is one call at the end of `fixPRPoller.Pass` (`fixprpoll.go:202`), which runs every 30 s and already stops in a replay. It looks at repository cards in REVIEW with an open pull request, and at any record whose `merge` step was interrupted; it skips a record that is busy. Each is read every 60 s in the first hour after the pull request was opened or reviewed, then every 5 minutes; at most 10 a pass, longest unread first, with the poller's own backoff per card. That is at most 1,200 reads an hour. The reviews are listed only when conditions 1 to 5 hold and the pull request's `updated_at` is new. Opening the sheet makes the same read for display, at most once in 30 s per card, and **writes nothing**, because read-only accounts and replays open it too; it only marks the card as due.

It writes only a change: `OK: <head>` or empty; `Merged: {At, By, Commit}`. "Not known" changes nothing, so a card can stay in Merge OK while GitHub is down; §3.5 checks again. The store method refuses it in a replay. There is no revision counter: every change is made under the store's lock from what is stored at that moment (`patchRepositoryPR`), a busy record belongs to its click, and a step's own write keeps `Review`, `OK` and `Merged` of the same commit. A stored `Merged` is never removed.

**Merged** is always recorded, with `By` = the person who clicked only when GitHub's `merged_by` is the issue token's account and the `merge` step was stored; otherwise as merged on GitHub. In the same transaction the card goes to DONE with the rule `pr-merged`, if it is still in REVIEW and holds that attempt. A card that ran again stays. The store method builds the moved task and both events, saves them, and only then changes memory, as `insertRepositoryBatch` does (`store_arcade_repository_task.go:99`); today's batch write takes one event.

### 3.5 The merge

`POST /products/{id}/board/cards/{taskId}/merge` with the form field `head`. The checks are those of **Open pull request** (`handlers_repository_pr.go:311`): session, not read-only, auto-fix admin, no replay, 8 KiB. Then claim, store with who clicked, answer, and work in the background:

1. Read GitHub again. All of §3.4 must hold, `head` must be the commit, and `mayPublish` (`githubissuepr.go:134`) must still say private and without CI files.
2. `PUT /repos/{repo}/pulls/{n}/merge` with the issue token, `merge_method: merge` and `sha` = the commit. **GitHub refuses with 409 when the head is another.**
3. Record the merge and move the card.

| GitHub's answer | What happens |
|---|---|
| 200 | step 3 |
| 405 | "GitHub refused the merge: a conflict, or this repository does not allow merge commits." |
| 409 | row 5 |
| none, or GAOS restarts | the watch reads it; if merged, it is recorded (§3.4), else the button comes back |

`mergePull` in `issuePRWriter` refuses an empty `sha` and a head branch that does not start with `gaos/issue-`. Nothing deletes the branch or overrides a rule.

### 3.6 The steps

| Step | May start when | After a failure | Next click |
|---|---|---|---|
| `label` | the pull request exists, the repository is allowed | record stays `open`, `Step` = `label` | **Try again** (`…/pull-request`): from `label` |
| `reviewer` | the same | `Step` = `reviewer` | from `reviewer` |
| `start` | the same | `Step` = `start` | from `start`; a review card that runs already counts as done |
| `merge` | also: in REVIEW, same attempt, `OK` = `head` | `Step` empty, `Fail` = the reason | **Merge** (`…/merge`) with a new `head`; never through `…/pull-request` |

They run in this order after `pull`, also for a pull request found on GitHub. **Review now** in the Result section posts to `…/pull-request` and starts at `label`; so a pull request from before this version, like #252, gets its label first. `start` and `merge` each have 90 s of their own, counted from their stored start, which is below the 120 s after which a record counts as interrupted.

The code that assumes `reviewer` is the only step after the pull request changes: `plan` (`repository_pr_run.go:142`), `work` (`:236`), `steps` (`:276`, `:287`, `:304`), `check` (`:337`), `enterRepositoryPR` (`store_arcade_repository_task.go:198`), `branchBegun` (`repository_pr.go:70`) and `recorded`.

### 3.7 The column

`Merge OK` is **not a status**: the vocabulary is closed, and the work is still in review. `boardColumns` gains `{merge-ok, "Merge OK", no statuses}`, and `boardColumnOf(task, record)` answers `merge-ok` for a REVIEW task with no run going on, whose record has `OK` equal to its `Commit` and the `Attempt` of the latest run, else `columnOf(status)`. So a card that ran again leaves the column at once, also while GitHub is down. The latest attempts are collected once per board (`buildCardIndex`, `board_page.go:497`). It is used where a card is placed (`board.go:316`, `board_page.go:421` and `:525`) and in `MoveCard`. `columnOf(status)` stays for all that speaks of a status: the machine API, Brain Town, the timeline, and the ranks (`reorderColumn`, `board.go:482`), which the replay shares. A replay has no records and shows such a card in Review.

`legalMove`, `legalMoves` and `MoveCard` give the refusals of §2. `boardRefusals` keys its reasons by status, so it gets one more key, `MERGE-OK`, that the client uses for a card whose column is `merge-ok`.

## 4. The rules that change

GAOS has said until now that it never merges these pull requests. This lifts that, for one case.

**BR-82 (new).** GAOS merges a repository card's pull request only on an auto-fix admin's click, only while its head is the commit GAOS made, the AI's review of that commit is clean and GitHub allows the merge, and only with that commit named in the request. A clean review is advice: it moves the card to Merge OK and never merges. GAOS deletes no branch and overrides no rule of the repository.

| Rule | Today | Change |
|---|---|---|
| BR-56 | lists what may start a turn; for a review, only a person's Review now | adds: the review after **Open pull request**, whose text names the paid run |
| BR-61, BR-62, BR-69, `brd.html:1486` | "never merges" | "except BR-82" |
| BR-81, D-155 | "never merges it"; reviewed as a person's | "except BR-82"; labelled and reviewed as an agent's |

## 5. Changes, in phases

Each phase builds and passes `go vet ./... && go test ./...` in `dashboard/`.

| Phase | Files | Tests of §7 |
|---|---|---|
| 1 Verdict | `repository_pr.go`, `store_arcade_repository_task.go`, `github.go`, `prflow.go`, `prreview.go`, `prrevision.go`, `reviewoutcome.go` | 4, 5, 16 |
| 2 Steps | `repository_pr.go`, `repository_pr_run.go`, `reviewnow.go`, `store_arcade_repository_task.go`, `handlers_repository_pr.go`, `main.go` (the flow is made after `newRepositoryPRs` and is set on it) | 1, 2, 3 |
| 3 State and column | new `repository_pr_watch.go`; `fixprpoll.go`, `main.go`, `store_arcade_repository_task.go`, `board.go`, `board_page.go`, `board_view.go`, `cardrepo.go` | 6, 10 to 13 |
| 4 Merge and page | `githubissuepr.go`, `repository_pr_run.go`, `handlers_repository_pr.go`, `main.go`, `templates/needs.html`, `templates/backoffice.html`, `static/board.js`, `static/app.css` | 7 to 9, 14, 15 |
| 5 Registers | `pustaka/docs/product/`: `brd.html`, `decision-log.html`, `qa-test-plan.html` with its counts, the changelog; D-155's settled fact (the direct branch link works) | `pustaka check` |

New tests: `repository_pr_merge_test.go`, `reviewverdict_test.go`; changed: `repository_pr_test.go`, `handlers_repository_pr_test.go`, `prreview_test.go`, `board_refusals_test.go`, `forge_test.go`, `auth_test.go`. No setting, token permission, schema, event type, status, worker or ai-manager change. An older GAOS drops the record's new fields; the watch finds them again.

## 6. Security

| Risk | Answer |
|---|---|
| Text in the diff makes the AI say "none" | It can put a card in Merge OK, not merge it. A person clicks, next to the list of files |
| Code changes after the review | the head must be GAOS's commit, and GitHub enforces `sha` |
| Somebody plants a verdict on GitHub | the verdict is read from GAOS's own card |
| The AI read another diff than the commit | the pull request is read before and after the file list |
| Another base | checked before the merge. `sha` does not cover the moment between; only a person with write access could use it, and they could merge anyway |
| CI or visibility changed since the pull request was opened | `mayPublish` again. A deployment that watches the branch from outside is unknown to GAOS; the click is the operator's decision |
| A forged request | the session, same-origin and admin checks of the existing button |
| The token could merge anything | it could before (Contents: write). In code, a merge with the issue token is in `mergePull` alone; an architecture test holds that |
| Nobody knows who merged | the click is stored before the call; the event names person, number and commit |

## 7. Tests (TC-1375 to TC-1390)

1. The label comes before the review, once; each step that fails keeps its name and continues from there; a record from v0.115.0 starts at the label; a retry after the review has finished ends as done, and Merge is offered.
2. GAOS starts the review without an event; event and own start together, in different letter case, give one card.
3. Every answer of §3.2's table; the pull request stays open.
4. Each verdict of §3.3: lost, cut, shortened, binary, empty and renamed files; the head moves between the reads; `none` above a `(high)` item, with and without a catalog; a policy gap; findings as bullets, as prose with a `path:line`, and with the tag after `Reason:`; a mode change; the file cases from recorded GitHub answers. A post without an answer keeps its verdict.
5. A nested marker is gone after `stripMarkers`.
6. Each condition of §3.4 alone keeps the card out; "not known" changes nothing; a comment after a request for changes does not lift it; 100 reviews.
7. The exact merge request; 405; 409; no answer, then found merged, with the right person; a double click gives one call.
8. An old `head`, a lost `OK`, a new CI file and a public repository are refused before any write.
9. Signed out, read-only, not admin, replay: refused.
10. A merge on GitHub moves the card to DONE once; a card that ran again stays and leaves Merge OK while GitHub is down; a merge by another person is not the clicker's; a failed save changes nothing in memory; a merge that ends after the card moved is recorded.
11. The watch and a click together, in both orders: neither loses the other's record, and `Merged` stays. A read-only account and a replay open the sheet: nothing is written. Read counts stay within the limit.
12. Board, page, table, counts and filter agree on the column; the API and Brain Town still say `review`; live and replayed ranks are equal.
13. Every refusal of §2; the client's reasons equal the server's.
14. By hand, in a browser: both themes, 360 px, keyboard only, ten columns on a laptop, a double click.
15. Architecture: the merge call with the issue token is in `githubissuepr.go` only.
16. Reviews of unlabelled pull requests are byte for byte the same.

Live: one repository card end to end (one AI run and one AI review, paid), asked for first.

## 8. Alternatives

- **A new status.** Rejected: it opens a closed vocabulary, the database rule, the API and Brain Town for something GitHub decides from minute to minute.
- **Merge by itself after a clean review.** Rejected: the operator wants to look first.
- **A marker in the GitHub comment** (revision 1). Rejected: it can be forged and costs reads.
- **Review again, and merging commits that people add** (revision 1). Rejected: a repeated run is another draw, and GAOS has not checked those files. GitHub's own button does this job, and the card still goes to Done.
- **A low finding counts as clean.** Rejected: the operator said "if no issue".
- **Approve on GitHub.** Rejected: GAOS never approves (BR-61).

## 9. Not included

- Labelled pull requests that no repository card opened: they get the review and the line, but no place in Merge OK.
- GitLab; the policy cards, which merge by their own rules (BR-78).
- Squash or rebase; deleting or updating the branch; solving conflicts.
- A message when a card reaches Merge OK (BR-75).
