# The revision loop: GAOS answers a review on an agent's pull request

Status: **Approved (rev 2, 2026-12-04)** · Decision: D-112 (planned; amends D-102 (3) and (4)) ·
Rules: BR-69 (planned), amends BR-56 and BR-61 · Release: v0.75.0 (planned) ·
Round 1 reports: `reviews/pr-revision-loop-consolidated-1.md`

## 1. The problem

GAOS reviews a pull request once, and nothing after that is driven by a review:

- The reviewer posts in `prReviewer.afterRun` (`dashboard/prreview.go:270`).
- A low finding may open a draft fix into the branch: `planLowFix`
  (`dashboard/reviewdefect.go:351`), which is D-102 and BR-61.
- The Brain Town reader hands over only `pr.opened` and `pr.merged`, which is the
  default of `BRAIN_TOWN_CONSUMER_TYPES` (`dashboard/braintown_consumer.go:175`).
  `prFlow.handle` drops every other type (`dashboard/prflow.go:455`).
- The `ai-assisted` label is written (`dashboard/autofixpr.go:24`, applied at `:408`)
  and read nowhere.
- The fix-PR poller reads a pull request's state, never its reviews
  (`dashboard/fixprpoll.go:49`).

The operator wants an agent's pull request to close its own review loop. A review
is submitted on an agent-authored pull request, by GAOS's reviewer or by a person
with write access. Brain Town carries the review to GAOS. GAOS checks that the
author is an agent, pushes a commit that does what the review asks, and reviews the
pull request again. The loop stops when nothing is left to do, a person takes over,
or the round cap is reached. Every step must survive a restart.

Three restart and start-up gaps sit on the same road, so they are in scope:

- **G1.** The after-run hook is a fire-and-forget goroutine
  (`dashboard/runner.go:361-363`). If the process dies between "run recorded" and
  "review posted", the card stays in REVIEW and is never posted. `resumeFixPRs`
  (`dashboard/autofixpr.go:460`) covers fixer cards only.
- **G2.** The diff the reviewer reads is held only in memory
  (`dashboard/prreview.go:143-175`). After a restart the packet tells the agent to
  answer `severity: none` (`prreview.go:188`).
- **G3.** A Brain Town review card never starts unattended. `planPullRequestCardsLocked`
  builds its `cardItem`s without `AutoDispatch` (`dashboard/prflow.go:320-323`;
  the field is defined at `dashboard/api_cards.go:26`), so under `GAOS_RUNNER=manual`
  a person starts every review.

**Terms.**

- *Check point 1/2*: the two fresh-read checks of a review fix, before dispatch
  (`dashboard/autofix.go:330-347`) and before any write (`autofixpr.go:334-348`),
  both through `checkReviewFix`.
- *The poller*: `fixPRPoller` (`fixprpoll.go`).
- *Review token and write token*: the two GitHub clients. `ghClient` posts reviews
  and reads; `ghWriter` creates blobs, trees, commits and refs.
- *D-085*: no operator's private product name in a tracked file.

## 2. What Brain Town sends (assumption A1, verified live in §10)

Brain Town is a sibling repository, so these claims cannot be checked from this
tree; the live run in §10 checks them:

- It maps GitHub's `pull_request_review` with action `submitted` to the town event
  `pr.reviewed`, with data `{pr, approved, changes, commented}` (brain-town
  `backend/internal/github/mapping.go:171-192`).
- It groups deliveries per pull request in a 15-second window (`coalesce.go:12`).
- It drops reviews by bot accounts.

The review token on the live instance is a personal token, so GAOS's own reviews
are not bots and do come back as `pr.reviewed`. On an instance whose review token
belongs to a bot, GAOS's own reviews would never come back. The re-review would
still be posted, but it would plan no next round.

To make that failure visible rather than silent, the dashboard logs one warning at
start when the review token's login ends in `[bot]`. The event carries no review
id, author or body, so GAOS treats it as a signal only and reads the reviews from
GitHub itself, as it already re-reads a `pr.opened` (`prflow.go:486`).

## 3. Decisions

The operator answered four questions on 2026-12-04. Everything else here is the
author's choice, made after round 1.

1. **What counts as an agent author.** Either of two things:
   - the pull request carries the label `ai-assisted`;
   - GAOS opened it. That means a `FixPR` that is **not** a revision (§4.1) names
     the same repository and number, and its `Branch` starts with `gaos/fix-`
     (`fixRefPrefix`).

   A revision's own record never counts, so removing the label stops the loop
   (§9 R2).
2. **How GAOS updates the pull request.** It fast-forwards the pull request's own
   head branch with one commit per round. It never force-pushes and never opens a
   draft. A re-review follows, up to `AutoFix.ReviseCap` rounds.
3. **Unattended starts.** Review and revision cards start unattended on a product
   that has the role assigned and is listed in `GAOS_API_AUTORUN_PRODUCTS`.
   This amends BR-56 (§8).
4. The live test's pull request names no task-manager code.

## 4. The design

### 4.1 A revision is a review defect with its own key and its own last write

A revision round is a `Defect` with `Kind = review`, so the kind regexp in
`schema/19-review-defects.sql` stays as it is. It reuses the D-102 machinery:

- the fixer agent;
- the packet, `renderReviewDefectPacket` (`reviewdefect.go:426`);
- the reply parser and plan check, `parseFix` and `checkFix`;
- the path bound, `reviewOutsidePaths` (`reviewdefect.go:405`);
- the fresh-read refusals, `reviewFixRefusal` (`reviewdefect.go:222`);
- the stored-reply record and its boot resume: a `FixPR` in state `preparing`
  (`autofixpr.go:307-321`), and `resumeFixPRs` (`autofixpr.go:460`).

Its **case id** is `revise:r<k>:<owner/repo>#<n>`, and its key is
`<product>/<case id>`.

- The pull request number is the text after the last `#`, so `reviewNumber`
  (`reviewdefect.go:288-295`) reads it unchanged.
- `isRevision(d)` is `strings.HasPrefix(d.CaseID, "revise:")`.
- `revisionRound(d)` parses the `r<k>` segment.

Two new properties hold the round's own state (`schema/24-revisions.sql`):

```sql
CREATE PROPERTY Defect.reviseReviews IF NOT EXISTS STRING;   -- review ids this round answered, comma-separated
CREATE PROPERTY FixPR.reviseDone     IF NOT EXISTS BOOLEAN;  -- the push comment, next review or cap notice are done
```

`dashboard/store_arcade_defects.go` adds both to its write map (`:55`), its row
structs (`:96` for Defect, and the FixPR row) and its select lists (`:112`).
`WaSent` keeps its one meaning: the WhatsApp notice was sent. It is shown in the
`WA` column (`autofix_view.go:957`).

### 4.2 The trigger: `prFlow.onReviewed`

The consumer's default types become `pr.opened,pr.merged,pr.reviewed`.
`prFlow.handle` routes `pr.reviewed` to `onReviewed(ctx, m Master, ev PREvent)
flowOutcome`. `onReviewed` runs these steps in order. The first refusal logs
`revise: <class>` and answers `flowDone`. The order puts the cheap checks before
any GitHub call.

0. **Store-only refusal** (no GitHub call). A new `Store.RevisionRefusal(ctx,
   productID, repo, n) string` answers "" or a class:
   - `off`: `ReviseCap == 0`;
   - `unassigned`: no fixer assigned;
   - `autofix-off`: auto-fix is off;
   - `not-target`: the repository is not a fix target;
   - `daily-cap`: the daily review cap is used up;
   - `round-open`: a revision of this pull request is not final, meaning its
     defect is not fixed or closed;
   - `cap`: the number of pushed rounds has reached `ReviseCap`. A pushed round is
     a revision defect with a `FixPR` that is not `preparing`, together with the
     defect's `FixPR` field.
1. **The pull request**, read through `f.gh.pullRequest`.
   - A network error or a 5xx answers `flowRetry`.
   - A 429 answers `flowDone` with `revise: rate-limited`. A rate limit must not
     hold the cursor of the one shared reader (§9 R5); the next review event
     derives the same state again.
   - The pull request must be open and unmerged. It must not be from a fork; this
     check ignores `GAOS_PR_ALLOW_FORKS`. It must not be a draft unless it is
     GAOS's own (decision 1). The author's association must be non-empty and pass
     `prAssociationOK`.
2. **Agent author** (decision 1). `ghPR` gains `Labels []struct{ Name string
   \`json:"name"\` }`. Otherwise the event ends with `revise: human-author`.
3. **Held.** If the reviewer card of the current round carries
   `pr-review:needs-manual`, the event ends with `revise: held`. A GAOS review on
   the current head with severity `high` or `critical` (§4.3) ends it the same
   way. A person owns that pull request.
4. **The reviews**, as in §4.3. If none are actionable, the event ends with
   `revise: nothing-actionable`.
5. **The context.** This is the sequence `planLowFix` runs at
   `reviewdefect.go:366-388`, moved into one shared function:

   ```go
   func reviewFileContext(ctx context.Context, rd prReader, src codeSource,
       owner, repo string, pr ghPR) (DefectContext, []string, string)
   ```

   It returns the context, the landed paths, and a refusal suffix ("" on success).
   It reads `pullFiles`, then requires `len == pr.ChangedFiles` and no
   `.github/`. It then calls `buildReviewContext` at `pr.Head.SHA` and requires at
   least one landed file.

   `planLowFix` keeps only its cache-head check and calls this function.
   `prFlow` gains three fields: `rd prReader`, `src codeSource` and
   `store FixPRReader`. `main.go` wires them next to `prFlow.gh`.
6. **Plan.** `Store.PlanRevision(ctx, productID, RevisionIn{ReviewDefectIn, Round,
   ReviewIDs []int64})` runs these checks again under the lock:
   `reviewPlanRefusalLocked` (`reviewdefect.go:97`) and step 0. It then records
   the defect, with state `triaged`, difficulty `easy` and `reviseReviews`. It
   plans the fix card with the label `defect:easy` in the same mutation.
   - If the key already exists (a replay), the result is `Skipped: "; revision
     already planned"`.
   - A revision counts against the product's daily `AutoFix.ReviewCap()`
     (`model.go:599`, default 3), the same budget as D-102 review fixes (§9 R6).

`onReviewed` returns after `PlanRevision` has committed. The reader's `Drain` writes
the cursor past an event only after `handle` returns
(`braintown_consumer.go:621-668`). There are two documented exceptions, both
logged:

- after `btRetryWaits` is exhausted, the event is skipped (`:651-658`);
- a store error is not retried (`prflow.go:450-453`).

A crash between the commit and the cursor write replays the event. The replay finds
the review ids already handled (§4.3), and plans nothing.

**The branch pattern.** There is no exception in code. `reviewPlanRefusalLocked`
and `reviewFixRefusal` both keep requiring `AutoFix.ReviewFixHeads` to match the
head branch. To allow revisions of GAOS's own pull requests, the operator adds
`gaos/fix-*` to `ReviewFixHeads`, which `reviewFixHeadOK` accepts
(`reviewdefect.go:47-64`).

### 4.3 Which reviews are actionable

These GitHub reads are new on `ghClient`, the review token. `prReader`
(`prreview.go:224`) gains them:

- `pullReviews(owner, repo, n) ([]ghReviewRead, error)` reads `GET
  /repos/{o}/{r}/pulls/{n}/reviews?per_page=100`, one page.
- `reviewComments(owner, repo, n, id) ([]ghReviewComment, error)` reads `GET
  …/reviews/{id}/comments?per_page=100`, one page.
- `collaboratorPermission(owner, repo, login) (string, error)` reads `GET
  /repos/{o}/{r}/collaborators/{login}/permission` and returns `.permission`.

`ghReviewRead` holds `ID int64`, `State`, `Body`, `CommitID` and `User.Login`. The
name avoids the existing POST type `ghReview` (`github.go:87-91`). If a list
answers 100 items, it is treated as possibly truncated and the event ends with
`revise: too-many`.

**Handled ids.** The handled ids are the union of `reviseReviews` over this pull
request's revision defects. Their maximum is `lastHandled`; it is 0 before
round 1.

A review is a **candidate** when all of these hold:

- its id is greater than `lastHandled`;
- on round 1 only, its `CommitID` equals `pr.Head.SHA`, so history from before
  the agent's latest push is ignored;
- its state is `CHANGES_REQUESTED` or `COMMENTED`.

`APPROVED`, `DISMISSED` and `PENDING` are never candidates.

From round 2 on, a review of an older head is still a candidate. This covers a
person who reviewed while round *k* was in flight: their review was deferred by
`round-open` and is answered by round *k+1*. The fixer reads the current code
(§4.4), so its findings may already be addressed, and it may answer with no change
(§4.4 step 4).

A candidate is **actionable** when its author is one of two kinds:

- **GAOS**: `User.Login` equals the review token's `selfLogin()` (`github.go:408`)
  **and** the body carries a valid marker (§4.6) with severity `low` or `medium`.
  A GAOS review with severity `none` is not actionable. A `high` or `critical` one
  triggers `held` (§4.2 step 3).
- **A person with write access**: `collaboratorPermission` answers `write`,
  `maintain` or `admin`, and either the state is `CHANGES_REQUESTED`, or the state
  is `COMMENTED` with at least one inline comment. A COMMENTED review with only a
  body, such as "LGTM" or a question, is not actionable. Association alone is
  never enough (§9 R1).

A marker in a review written by anyone other than `selfLogin` is ignored and
treated as text.

**The findings text** becomes the defect's `Excerpt`. It joins every actionable
review, **newest first**, so the cap cuts the oldest. Each review is written as:

- a header line, `Review <id> (<state>)`;
- its body, with every marker-shaped string removed;
- one line per inline comment: `<path>:<line>: <body>`.

`screenDefectText` caps the text at `defectMaxExcerpt` (4 KiB, `defects.go:64`).
A single review whose text matches a secret detector is left out. Its id is still
recorded as handled, and the product's contacts are notified with
`KindReviewNeedsManual` ("a review was withheld: a person reads it"). The matched
text is never logged. If every actionable review is withheld, the round is not
planned.

### 4.4 The push: `defectFixer.runRevision`

`defectFixer.run` (`autofixpr.go:232`) gets one line at its top:

```go
if isRevision(d) { p.runRevision(ctx, t, d, af, fr, rec); return }
```

`runRevision` is a separate function in the new file `dashboard/prrevision.go`. It
calls the shared helpers, not the shared tail. None of `run`'s lines 288 to 424
runs for a revision:

- no `fixBranch`;
- no `prCommentBody`;
- no draft-fix line;
- no `linkRetarget`;
- no `addLabels`;
- no `OpenFixPR`;
- no `fix:pr` notification.

The order is:

1. **Adopt first.** `refSHA(d.ReviewBranch)` reads the branch head. If the head
   is not `d.ReviewHead`, `runRevision` reads that commit. If its message carries
   `GAOS-Defect: <key>` (`hasTrailer`) and its single parent is `d.ReviewHead`,
   the push already happened before a crash: it goes straight to step 6 with that
   commit. Otherwise the round is refused with `review-base-moved`. That is the
   path for a person who pushed meanwhile.
2. **Check the plan** at `d.ReviewHead`:
   - `checkFix`;
   - `reviewOutsidePaths` against `d.Files`;
   - `screenBody` on the summary.
3. **Check point 2**: `checkReviewFix` with the write client, every time and not
   only when `rec.Number == 0`. `reviewFixRefusal` is unchanged. It refuses a
   closed pull request, a moved head, a fork, a shared or protected or default
   branch, a branch outside `ReviewFixHeads`, an incomplete file list, a
   repository that is not a target, a missing fixer and `.github/`.
4. **No change.** If the plan has no files, the fixer found nothing to do. The
   round closes with rule `revise-no-change`, the card ends DONE, and no commit
   is made. The round still records its review ids and does not count toward the
   cap.
5. **CI secrets.** It reads the workflows at `d.ReviewHead` and calls
   `ciSecretsRisk(wfs, pr.Head.Ref, pr.Base.Ref, changed)`. That is the branch
   that actually receives the push and the base its `pull_request` workflows
   filter on, not `fixBranch(d)`. A risk blocks the round with `BlockCISecrets`.
6. **Store, then write.**
   - The `preparing` record is upserted first:
     - `ID = fixPRID(d)`;
     - `Number` = the pull request;
     - `Branch = d.ReviewBranch`;
     - `Base = pr.Base.Ref`, so the poller's base-change rule
       (`fixprpoll.go:436-445`) compares like with like;
     - `BaseSHA = d.ReviewHead`;
     - the reply.
   - Then come blob, tree, and commit, with parent `d.ReviewHead` and the
     `GAOS-Defect: <key>` trailer.
   - Then comes the new `ghWriter.updateRef`.

   `updateRef(owner, repo, branch, sha)`:
   - sends `PATCH /repos/{o}/{r}/git/refs/heads/{escPath(branch)}` with `{"sha":
     sha, "force": false}`. The client always sends `force: false`; the argument
     does not exist.
   - refuses, inside the client, a branch that starts with `gaos/fix-` unless the
     caller passes a matching `FixPR`. It also refuses a branch containing `..`,
     and a branch equal to the repository's default branch, which is read once.
   - answers a 422 whose message names a fast-forward as `review-base-moved`,
     and any other 422 as `review-push-refused`.

   The client's doc comment changes from "update no ref" to "update a ref only by
   fast-forward, only from `runRevision`". TC-674 and TC-677 are amended to match
   (§8).
7. **Record.** `Store.OpenRevision(ctx, productID, taskID, rec)` is new, in
   `dashboard/autofix.go` next to `OpenFixPR`. It:
   - sets `State` to `ready`, or `draft` if the pull request is a draft;
   - sets `CommitSHA`;
   - resolves the card DONE with `revision-pushed`;
   - moves the defect `triaged → fixing`, using the existing states
     (`defects.go:27-33`);
   - emits the existing `FixPROpened` event with the message `revision r<k>
     pushed to <repo>#<n>` and `To` = the record's state. The event catalog does
     not change.
8. **Closing writes** (`finishRevision`). Each write is idempotent, and
   `reviseDone` is set only after all of them:
   1. One pull request comment, posted with the **write token**, the token that
      pushed: ``GAOS pushed `<sha7>` (revision k of cap) for review(s) <ids>.
      <!-- gaos-revision <hash> -->``. The `<hash>` is §4.6's opaque hash of the
      defect key. Before posting, the last 100 issue comments are listed. If one
      by `selfLogin` already carries the hash, the comment is not posted again.
   2. If *k* < cap: `PlanReReview` (§4.5). If the cap or the assignment gate
      refuses it, `reviseDone` stays false and the next resume tries again.
   3. If *k* = cap: no re-review. A second comment, with its own hash, says "GAOS
      stopped after k revisions; a person takes over". `notify` is sent with kind
      `review:medium`.

**What guards the record.**

- **Retarget.** It already refuses every review-kind defect
  (`dashboard/retarget.go:161-163`).
- **Admin close.** It goes through `closableFix` (`retarget.go:44-50`), which
  accepts only `gaos/fix-` branches. That already refuses a revision on a human
  branch. A new `isRevision` check in `closableFix` also refuses a revision on a
  GAOS-own pull request: "GAOS never closes a pull request it is revising."
- **Duplicates.** The duplicate rules S and D (`autofix_view.go:1255-1264`) skip
  revision records.
- **`ownReviewFixLocked`** (`prflow.go:352-361`) and **`reviewRowLocked`**
  (`pullrequests.go:342-346`) skip revision records. The agent's own merge then
  plans its merge cards and keeps its Pull requests row.

### 4.5 The next review and the merge

`PlanReReview(ctx, productID string, owner, repo string, n, round int)` is a new
store method in `dashboard/prflow.go`, with `ArcadeStore` and `readOnly` wrappers.
It plans one pr-reviewer card:

- key `<owner>/<repo>#<n>:pr-reviewer-r<k+1>`;
- title `Review <repo>#<n> (round k+1)`;
- label `pr-review:auto`.

It goes through `planCardsLocked` (`api_cards.go:43`), `gateUnassigned` and the
open-card cap `GAOS_PR_MAX_OPEN` (`prflow.go:307`). It skips the draft refusal,
because GAOS's own pull requests are drafts. Its dedup key makes it idempotent.
`prKeyParts` splits on the last colon (`prreview.go:202-206`) and parses the
number before it, so it keeps working.

**Exact-key reviewer lookups** become `isReviewerJob(job)`, which matches
`pr-reviewer` and `pr-reviewer-r<k>`. Three places change:

- the merge cancel/finish (`prflow.go:263-278`);
- `BackfillReviewRows` (`pullrequests.go:368-369`);
- the QA job match (`qajobs.go:283`).

A merge, or a close noticed by the poller, cancels every PENDING or READY
re-review card of that pull request. It also closes every non-final revision
defect whose fix card has not started, with rule `pr-merged`, the same way the
D-102 review fix is closed today (`prflow.go:282-292`).

**How the loop ends.** It ends quietly when GAOS's review is `none` or a person
approves. It ends with a notice to a person in any of these cases:

- the cap is reached;
- `held`;
- a withheld review;
- `review-base-moved` or `review-push-refused`, sent through the card's existing
  block notice.

A human push to the branch, the label being removed, or the pull request closing
ends it silently, by the refusals above.

### 4.6 The reviewer: marker, restart-safe post, context outside the lock

- **The marker.** Every body GAOS posts ends with `\n\n<!-- gaos-review <hash>
  sev=<severity> -->`.
  - `<hash>` is the first 16 hex characters of `sha256(card id)`. It is opaque, so
    the card id, and with it the product id, never reach GitHub.
  - Before it is appended, every marker-shaped substring is removed from the
    agent's body.
  - `parseReviewMarker` reads only the **last** marker, and only on a review whose
    author is `selfLogin`.
- **Pinned to the commit it read.** `postReview` gains `commit_id` = the cached
  context's `HeadSHA`. GitHub then records the review against the commit the
  reviewer actually read. If that commit is no longer on the pull request,
  GitHub answers 422. The card then ends `DONE` with reason `review-stale (head
  moved)`, and the next round reviews the new head.
- **Agent author → COMMENT.** On a pull request whose author is an agent (§3,
  decision 1), the event is always `COMMENT`, without `prChangesLine`. A GAOS
  review never blocks a pull request it is going to revise. For human pull
  requests, D-102 (3) is unchanged.
- **No low fix on agent PRs.** On an agent pull request `afterRun` does not call
  `lowFix`. The revision loop answers through `pr.reviewed`.
- **Idempotent post with a claim.** `prReviewer` gains `claim`/`release`, keyed
  by card id, the same as `defectFixer.claim` (`autofixpr.go:130-147`). Inside the
  claim, `afterRun`:
  - reads the pull request;
  - if it is closed or merged, resolves the card DONE with `pull request closed`
    and posts nothing;
  - lists the reviews;
  - if one by `selfLogin` carries this card's hash, skips the post but **still
    runs** the severity branch: the needs-manual label and the notice for high
    or critical, the D-102 `lowFix` for a human pull request, and the card
    resolution;
  - otherwise posts.
- **Boot sweep `resumeReviews`.** It is started in `main.go` **after** the
  reviewer's hooks are wired (after `:524`), not next to `resumeFixPRs`. It takes
  every pr-reviewer card that meets all of these:
  - status REVIEW;
  - label `pr-review:auto`;
  - no `pr-review:needs-manual`;
  - empty `BlockReason`.

  For each, it calls `afterRun` with the last attempt's stored reply. A card whose
  stored reply is empty (pruned under BR-41) is left as it is and logged. Cards
  from before this release carry no marker; for them the claim and the
  closed-pull-request check are the only protection, and §9 R7 records that.
- **Context outside the lock (G2).** `prPacketParts` stays a cache read. A new
  `prFlow.warmContexts(ctx)` runs on the existing auto-fix ticker
  (`autofix.go:268`), outside any store lock. For every PENDING or READY
  pr-reviewer card whose key has no cache entry, it calls `fetchContext`
  (`prflow.go:729`), at most 5 per tick. `apiContextReady`
  (`apidispatch.go:34`) refuses an unattended start of a pr-reviewer card that
  has no cache entry yet. An operator's manual start of a card that is still
  cold keeps today's "could not be loaded" text. The warm pass normally fills the
  cache within one tick of a restart.

### 4.7 Unattended start (G3, amends BR-56)

A Brain Town pr-reviewer card is planned with `AutoDispatch: true` when all of
these hold:

- the product's assignments are configured (`AssignedSet`);
- `roleRuns(m, "pr-reviewer")` is true;
- the product is listed in `GAOS_API_AUTORUN_PRODUCTS`.

This covers both the `pr.opened` card and every re-review card.
`apiAutoPass` (`apidispatch.go:92`) then starts it under its existing claim
(`apidispatch.go:39-71`):

- only under `GAOS_RUNNER=manual`; under `on` the scheduler already dispatches,
  and under `off` nothing starts;
- the product must be listed;
- the daily `GAOS_API_AUTORUN_DAILY` cap (default 20) is shared with API and
  bundle cards (§9 R6);
- the context must be ready (§4.6).

The open-card cap applies earlier, when the card is planned. This applies to every
pull request of such a product, human ones included, and it is independent of
`ReviseCap`. That is the operator's decision 3.

A revision's fix card needs nothing new: `autoFixPass` already dispatches READY
defect cards, and check point 1 runs before it.

### 4.8 Restart: every crash point and its recovery

| Crash point | What is durable | Recovery |
|---|---|---|
| Event read, not planned | the cursor before the event | Brain Town replays it; handled ids make it a no-op |
| Review card planned, context not fetched | Task PENDING/READY with `AutoDispatch` | `warmContexts` fetches; `apiAutoPass` starts it |
| Review turn in flight | run STARTED with a request id | `Reconcile` (`runner.go:696`) finishes the run and fires `afterRun` |
| Reply stored, review not posted | card in REVIEW, reply in the Conversation | `resumeReviews`; the claim and the marker prevent a second post |
| Review posted, card not resolved | review on GitHub carrying the hash | `resumeReviews` → the marker is found → no post, severity branch runs |
| Revision planned, fix not started | Defect `triaged` + fix card | `autoFixPass` |
| Fixer reply stored, nothing pushed | FixPR `preparing` with the reply | `resumeFixPRs` → `run` → `runRevision` pushes |
| Pushed, not recorded | FixPR `preparing`; the branch head carries the trailer | `runRevision` step 1 adopts it, then records |
| Recorded, closing writes not done | FixPR not `preparing`, `reviseDone = false` | new `resumeRevisions` (after `:524`) re-runs `finishRevision`; each write is idempotent |

## 5. Settings

**`AutoFix.ReviseCap int`** is the maximum number of revision rounds per pull
request.
- **0 means off.** It is the default, and it differs from `ReviewFixCap`, where 0
  means "default 3".
- **The range is 0–10.** The store and `autoFixFromForm`
  (`handlers_autofix.go:64-99`) refuse anything else with "The revision cap is
  between 0 (off) and 10."
- **Where to set it:** on the Auto-fix form, next to the review-fix cap. The form is
  rendered from `dashboard/templates/autofix.html`.

**A revision also needs:**
- a fixer assigned;
- auto-fix on;
- a `ReviewFixHeads` pattern that matches the head branch;
- the repository in `TargetRepos`;
- the daily review cap not yet reached.

**The operator also:**
- adds `pr.reviewed` to the Brain Town consumer's subscription, in Brain Town's
  back office;
- if the product's CI-secrets confirmation was given for `gaos/fix-*` only,
  re-reads it. The revision path checks the real head and base branches itself
  (§4.4 step 5), and the Auto-fix page text is updated to say so.

## 6. Phases

Each phase ends when `cd dashboard && go test ./...` passes. The numbers were moved past
the parallel releases v0.74.x (D-109–D-111, BR-67/68, TC-916–931 and schema 23 were taken
on `main` meanwhile): this change is D-112, BR-69, schema 24, TC-932–TC-953, v0.75.0.

1. **Reviewer hardening (G1, G2, marker):** the marker, `commit_id`, the claim, the
   idempotent post, `resumeReviews`, `warmContexts` with the `apiContextReady` gate, COMMENT-only
   on agent pull requests, `isReviewerJob`. Tests TC-932–TC-937, TC-953.
2. **Store:** schema 24, the two properties, `RevisionRefusal`, `HandledReviews`, `PlanRevision`,
   `OpenRevision`, `PlanReReview`, `ReviseCap`, the merge cancel, the
   `ownReviewFixLocked`/`reviewRowLocked`/`closableFix` exclusions. Tests TC-944, TC-945 (the
   ArcadeDB round trip: `deploy/schema/scratch.sh up`, then `GAOS_ARCADE_TEST_URL=… go test -run
   TestRevisionSurvivesARestart`), TC-952.
3. **Trigger:** consumer types, `onReviewed`, the GitHub reads, candidates and actionability,
   findings text, `reviewFileContext`, AutoDispatch on reviewer cards. Tests TC-938–TC-943.
4. **Push:** `runRevision`, `updateRef`, `finishRevision`, `resumeRevisions`, `main.go` wiring.
   Tests TC-946–TC-951.
5. **Docs and registers:** the pages, D-112, BR-69, BR-56/BR-61 amended, TC-811 amended (the
   marker follows the dismissal line), TC-932–TC-953, the changelog, the data-model page.
   `pustaka check` and `./deploy/check-workspace.sh` pass.

**As built** (differences from rev 2, none a change of behaviour): the GitHub list reads live in
`dashboard/github_reviews.go`; there is no Auto-fix form template (the form is posted by the
operator), so `reviseCap` is a form field of `autoFixFromForm` only; the store clamps the cap
to 0–10 and the form refuses outside it; an empty fixer reply is unreadable by the D-091 parser,
so step 4 of §4.4 ("no change") is reached as `autofix-unreadable`, which closes the round;
`qajobs.go` was left as it is (it reads round 1's context, which is the one it needs).

## 7. The change list

| File | Change |
|---|---|
| `dashboard/braintown_consumer.go` | default types gain `pr.reviewed` |
| `dashboard/prflow.go` | route `pr.reviewed`; `onReviewed`; three new `prFlow` fields; `AutoDispatch` on reviewer cards; `PlanReReview`; `isReviewerJob` in the merge path; `ownReviewFixLocked` skips revisions; `warmContexts` |
| `dashboard/prrevision.go` (new) | `isRevision`, `revisionRound`, candidate and actionable selection, findings text, `runRevision`, `finishRevision`, `resumeRevisions` |
| `dashboard/reviewdefect.go` | `revisionDefectKey`, `PlanRevision`, `RevisionRefusal`, shared `reviewFileContext` |
| `dashboard/prreview.go` | marker, `commit_id`, claim, idempotent post, COMMENT on agent pull requests, no `lowFix` on them, `resumeReviews`, `prReader` gains three methods |
| `dashboard/autofixpr.go` | `run` branches to `runRevision` |
| `dashboard/autofix.go` | `OpenRevision`; `ReviseCap` validation; `warmContexts` on the ticker |
| `dashboard/apidispatch.go` | `apiContextReady` refuses a cold pr-reviewer card |
| `dashboard/github.go` | `ghPR.Labels`, `ghReviewRead`, `ghReviewComment`, `pullReviews`, `reviewComments`, `collaboratorPermission`, `issueComments`, `postReview` with `commit_id`, bot-login warning |
| `dashboard/githubwrite.go` | `updateRef` and its guards; doc comment |
| `dashboard/retarget.go` | `closableFix` refuses a revision |
| `dashboard/autofix_view.go` | duplicate rules skip revisions; the "Revision r&lt;k&gt;" label in the list |
| `dashboard/pullrequests.go` | `reviewRowLocked` skips revisions; `BackfillReviewRows` uses `isReviewerJob` |
| `dashboard/qajobs.go` | `isReviewerJob` |
| `dashboard/model.go` | `AutoFix.ReviseCap` |
| `dashboard/handlers_autofix.go`, `dashboard/templates/autofix.html` | the `reviseCap` field |
| `dashboard/defects.go` | `Defect.ReviseReviews`, `FixPR.ReviseDone` |
| `dashboard/store.go`, `dashboard/store_arcade.go` | Store interface, `ArcadeStore` and `readOnly` methods for `RevisionRefusal`, `PlanRevision`, `OpenRevision`, `PlanReReview` |
| `dashboard/store_arcade_defects.go` | the two properties in the write maps, rows and selects |
| `dashboard/schema/24-revisions.sql` (new) | the DDL in §4.1 |
| `dashboard/main.go` | wire the new `prFlow` fields; start `resumeReviews` and `resumeRevisions` after the hooks |
| `dashboard/prrevision_test.go` (new), `dashboard/prreview_test.go`, `dashboard/prflow_test.go`, `dashboard/githubwrite_test.go`, `dashboard/arcade_test.go` | the tests in §6 |
| `pustaka/docs/integrations/pr-agents.html` | new section "When the author is an agent": a flow diagram (`class="flow"`), the restart table, the settings |
| `pustaka/docs/integrations/agents.html` | the BR-61 change; a link to the section above |
| `pustaka/docs/integrations/autofix.html` | the CI-secrets text (§5) |
| `pustaka/docs/product/decision-log.html` | D-112 |
| `pustaka/docs/product/brd.html` | BR-69 (new), BR-56 and BR-61 amended |
| `pustaka/docs/product/qa-test-plan.html` | TC-932–TC-953 (22 cases); TC-674 and TC-677 amended |
| `pustaka/docs/changelog.html` | v0.75.0 |
| `artifacts/v1/gaos-arcadedb-model.html` | the two properties |

## 8. Register text

- **BR-56, amended.** The rule today lists two exceptions to "under manual, a person
  starts every card". The amendment adds a third: "a pull-request reviewer card on
  a product with the reviewer role assigned and listed in
  `GAOS_API_AUTORUN_PRODUCTS`".
- **BR-61, amended.** Add: "On a pull request whose author is an agent
  (`ai-assisted`, or opened by GAOS), a low finding plans no draft. The revision
  loop (BR-69) answers it."
- **BR-69, new.** "On an agent's pull request, GAOS answers an actionable review
  by fast-forwarding the pull request's own branch with one commit per round. Each
  round is pinned to the reviewed head. GAOS never force-pushes, never revises
  while another round is open, and stops at `ReviseCap`. A review counts only from
  GAOS's reviewer or from a person with write access."
- **D-102 (3), amended by D-112.** "On an agent's pull request GAOS posts COMMENT
  only and reviews again after each revision."
- **TC-674 and TC-677, amended.** "…no ref is moved, except a fast-forward of a
  revision's head branch by `updateRef`."

## 9. Risks and their residue

- **R1 — who steers a push.** Only GAOS's reviewer and people with write access
  can trigger a round. Those people could already push to the branch themselves,
  so GAOS adds no write power. The fixer reads review text inside a fence as
  untrusted data, and its writes are bounded to the pull request's changed files
  and their directories.
- **R2 — the label as opt-in.** Anyone with the triage role can add
  `ai-assisted`. A round still needs a review by GAOS or by a write-access person,
  and every guard on the branch. Removing the label stops the loop at the next
  event.
- **R3 — CI on the pushed branch.** `ciSecretsRisk` evaluates the real head and
  base (§4.4 step 5). Two checks are still the operator's: a workflow that the
  checker cannot parse is refused, as today; and repository rulesets that let the
  write token push to feature branches.
- **R4 — the write token moves refs.** It moves only a fast-forward of a
  non-default branch, checked by the client and by check point 2 just before.
- **R5 — load on GitHub.** The store-only refusal comes first. Comments are read
  only for candidates. A 429 skips the event instead of holding the shared cursor.
- **R6 — shared budgets.** Revisions draw on the daily review-fix cap (default
  3). Reviewer starts draw on the API/bundle daily cap (20). For the live test the
  operator sets `ReviewFixCap = 5`.
- **R7 — reviews from before this release.** These are cards in REVIEW with no
  marker. If the process crashed after their post, the first boot posts them
  again. The claim and the closed-PR check narrow that window. It is accepted as
  a one-time effect.

**Rollback.** Set `ReviseCap` to 0, and remove the product from
`GAOS_API_AUTORUN_PRODUCTS` or `pr.reviewed` from the consumer types. Nothing else
needs undoing.

## 10. Live verification

This runs on the operator's second instance, against a backend repository of the
sample product. The product's name is not written here (D-085). Success means
that all six of these are observed:

1. An agent opens a small, non-draft unit-test pull request labelled
   `ai-assisted`, from a branch that matches `ReviewFixHeads`. The review card
   starts unattended, and a review is posted with the marker and `commit_id`.
2. `pr.reviewed` arrives. GAOS logs either `revise: planned r1` or
   `nothing-actionable` for a `none` review. In the second case, a person with
   write access submits CHANGES_REQUESTED with an inline comment, which triggers
   `planned r1`.
3. The fixer runs. One commit carrying the trailer lands on the head branch. One
   comment is posted.
4. Review r2 starts unattended and is posted. The loop ends at `none` or at the
   cap.
5. Restart: the dashboard is restarted while a fixer reply is stored and not yet
   pushed. The result is exactly one commit and one comment.
6. A2: GAOS's own review arrives back as `pr.reviewed`, which shows that
   assumption A1 holds.

## 11. Alternatives rejected

- **A new `PRRevision` vertex.** It would copy the stored reply, resume,
  refusals, packet and caps that review defects and `FixPR` already have.
- **Re-reviewing on GitHub's `synchronize`.** Brain Town does not map it, and
  GAOS knows when it pushed. A person's push is not re-reviewed.
- **Reacting to `issue.commented`.** A plain comment is conversation, not a
  review. A thread reply is a COMMENTED review with inline comments, so it is
  covered.
- **Calling the planner directly from `afterRun`, without Brain Town.** It would
  be more robust for GAOS's own reviews, but it is a second trigger path. The
  operator's flow is defined as going through Brain Town, and §10 step 6 checks
  that path. If A1 fails live, this alternative is the fallback.
- **Re-requesting the human reviewer after a push.** This is not part of the
  loop. Their stale CHANGES_REQUESTED review stays until they act on it. GAOS
  never dismisses a review.

## 12. Non-goals

- GAOS never approves, merges or dismisses a review, and never force-pushes.
- A person's push to an agent's pull request, a plain comment, and reviews on a
  human's pull request plan nothing new. D-102's low-fix draft stays as it is for
  human pull requests.
- Brain Town is not changed.
- No new event type and no new task status. The closed vocabularies stay closed.
