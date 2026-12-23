# Security review of `docs/designs/re-review-labels.md` (revision 1)

## What this proposes

- **Trigger.** A developer adds `#1-re-review` or `#2-re-review` on GitHub. GAOS then plans a second or third AI review of that pull request. The signal arrives as a new `pr.labeled` event from Brain Town, or from the existing poll.
- **Two new writes for the review token.** It creates and adds labels from a closed list of six, and it dismisses GAOS's own "Request changes" reviews.
- **When a block is dismissed.** Only after round 2 or 3 and a severity below medium. GAOS then ends the review with a hidden `<!-- gaos-clear -->` mark. It re-reads the pull request and dismisses every older marked blocking review of its own account.
- **Card changes.** A posted high or critical review card that waits for a person moves to Done when the next round is planned.
- **Reviewer input.** From round 2 the reviewer also gets GAOS's previous review, read back from GitHub.
- **Pages.** The board and the Pull requests page get a label filter, a legend and chips. A setup script creates the labels with the operator's own `gh`.

## How the existing system works, per this document

- GAOS reviews a pull request once and never lifts its block. A maintainer dismisses it.
- `PlanReReview` exists, but only the revision loop calls it, and that loop is off by default.
- Reviews end with a marker holding a hash of the card id and the severity. Markers are stripped from model text.
- The review token posts reviews. A separate token writes code.
- Each open row is polled every 5 minutes for 7 days, then hourly, for 90 days.
- Forks, drafts and strangers are refused before a review.
- Pull requests labelled `ai-assisted` get comments only.

Every section could be paraphrased.

## Trust boundaries touched

| Boundary | Authenticates | Authorises | Validates | If the far side fails |
|---|---|---|---|---|
| GitHub user to GAOS, by label | GitHub | Triage or more; GAOS does not check who labelled (SEC-1) | Closed list; source checks on the pull request, not the labeller | Next poll asks again |
| Brain Town to GAOS, `pr.labeled` | Existing consumer token | Product owns the repository | Treated as a hint; the pull request is re-read. Sound | The poll does the work |
| Model output to a GitHub dismissal | None | The clear mark (SEC-2, SEC-3, SEC-4) | Severity header, `gapped`, `Whole`, `Moved`, head | Card finishes and a person is told |
| GAOS to GitHub, review token | Token | Account permission (SEC-6) | Closed label list; own marked reviews only | Logged, or told to a person |
| GitHub review text to the prompt | Account login and marker | None | Secret screen, 16 KiB cut, egress pass, "untrusted" heading. Adequate | One line says so, and the review still runs (SEC-4) |
| Browser to back office | Unchanged | Read-only filter | Unknown labels dropped | Not applicable |

## Findings

### SEC-1 A label from a triage-level account drives a dismissal and releases a card held for a person - Severity: High
- Component: trigger authorisation (§4, §6)
- Evidence:
  - `docs/designs/re-review-labels.md:103` accepts "triage permission or more"; `:96` moves a high or critical card out of Review; `:135` dismisses the block; `:187` argues that such people could dismiss reviews themselves.
  - `dashboard/github_reviews.go:67-68` and `:132-139`: the existing rule is that association is not permission, and only write, maintain or admin may steer a push.
  - `dashboard/prrevision.go:730-742`: the revision loop's hold depends on the card still being in Review.
  - `pustaka/docs/product/brd.html:1318` (BR-69): a high or critical GAOS review hands the pull request to a person.
- Attack path:
  - A triage-only account, or a labelling workflow, adds the label after any new commit. It cannot dismiss a review itself, but GAOS's more privileged account does it once the model is satisfied.
  - The person's takeover card also closes, with no signed-in GAOS user involved. Where the revision loop is on, that removes the `reviewHeld` stop as well.
  - The argument at `:187` covers only people with write access. By GitHub's documented rule (an assumption here, not checkable in this repository), dismissing on a protected branch needs an administrator or a listed person, so it may not hold for writers either.
- Remediation:
  - Read who added the label from the pull request's issue events, and require `writePermission(collaboratorPermission(...))` before planning a round. Refuse when the labeller cannot be read.
  - At minimum, make that check a condition of the clear mark and of finishing a high or critical card.
  - Correct the risk row at `:187`.
- Effort: small

I chose High over Medium because this is a missing check on a path that removes a merge control.

### SEC-2 The clear mark trusts the model's severity header, which D-156 already found insufficient - Severity: High
- Component: the clear mark (§6)
- Evidence:
  - `docs/designs/re-review-labels.md:121-126` lists the conditions. They test two severities, `gapped`, lost findings, `Whole` and `Moved`.
  - `docs/designs/merge-ok.md:94-104` states that a severity of `none` is not enough, because a model can write it above a real finding.
  - `dashboard/reviewverdict.go:57-70` implements the stricter test: it scans the raw body and counts dropped findings.
  - `dashboard/policygap.go:183-189`: findings below high with an unknown citation are only counted in `Dropped`. They never set `gapped` (`dashboard/prreview.go:851`).
  - `dashboard/prreview.go:837-863`: the structural hold for an injection attempt exists only when the repository has a catalog.
- Attack path:
  - On a repository without a catalog, a reply headed `none` that still lists a high finding is posted as `none`, and it earns the clear mark. The same holds when the reply reports that the diff tries to instruct the reviewer. The claim at `:186` that "a held injection never gets there" is therefore false for those repositories.
  - On a repository with a catalog, a reply headed `low` whose medium finding cites an unknown policy loses that finding silently, and still clears the block.
- Remediation:
  - Reuse the `reviewverdict.go` logic with a threshold: refuse the mark when the raw body has any severity tag of medium or worse outside code blocks, an injection or general citation, an unclosed code block, or a dropped item not tagged none or low.
  - For repositories without a catalog, add a detectable injection signal, or never clear automatically there.
  - Add one test per case.
- Effort: small

### SEC-3 Clearing is not bound to the base branch, so a retarget can empty the reviewed diff - Severity: High
- Component: the clear mark and `clearBlocks` (§4 step 3, §6)
- Evidence:
  - `docs/designs/re-review-labels.md:77` and `:133` compare only the commit.
  - `:126` relies on `Moved`, which compares the base only around the file read (`dashboard/prflow.go:961-963`), not with the blocked round or at the time of clearing.
- Attack path:
  1. The author of a blocked pull request pushes a trivial commit and retargets it to a branch that already contains the disputed code.
  2. The label is added. The reviewer sees a small, whole and stable diff and finds nothing.
  3. GAOS dismisses the block, and the author retargets back to the protected base. The head never changed, so nothing in the design notices.
- Remediation:
  - Store the base of each round when its context is read. Set the clear mark only when the base equals that of every blocking review to be dismissed.
  - In `clearBlocks`, require the freshly read base to equal the reviewed one. An unknown base means no dismissal.
  - Add tests for a retarget before the review, and for one between the post and the dismissal.
- Effort: small

### SEC-4 A block can be cleared without its findings having been checked - Severity: Medium
- Component: previous-review context (§5) and `clearBlocks` (§6)
- Evidence:
  - `docs/designs/re-review-labels.md:107`: only the newest marked review is given; it is cut at 16 KiB; when it is left out or unreadable, the review still runs.
  - `:123-126`: none of this is a clear condition.
  - `:135`: every older blocking review is dismissed.
- Attack path:
  - Round 1 blocks on point A. Round 2 misses A and blocks on point B. Round 3 sees only round 2's text, finds B fixed, and dismisses both blocks. Nobody rechecked A.
  - The same happens when the earlier review was withheld by a secret detector, unreadable or truncated.
  - An author with the needed permission gets two draws from a non-deterministic reviewer, and one good draw clears everything. `docs/designs/merge-ok.md:231` rejected "review again" for this reason.
- Remediation:
  - Give the reviewer every marked blocking review that would be dismissed.
  - Set the clear mark only when all of them were included in full. Otherwise post the review, leave the block, and tell the default recipient.
- Effort: small

### SEC-5 After a dismissal, later commits are neither reviewed nor blocked - Severity: Medium
- Component: clearing (§6) and risks (§10)
- Evidence:
  - `docs/designs/re-review-labels.md:132-135`: the head is read, then the dismissal is sent. No commit is named in the request.
  - `:183-189`: the risk table does not mention it.
- Attack path:
  - A contributor gets a clean round 2, waits for the dismissal, then pushes the disputed code again. Before this change the block would still stand.
  - A push between the read and the dismissal has the same effect in a shorter window.
- Remediation:
  - Read the head again after the dismissal. If it moved, tell the default recipient.
  - On a later poll, when the head differs from the cleared commit, show "changed since the AI cleared it" on the row and notify once.
  - State the remaining risk in §10 and in the published guide. Recommend GitHub's own dismissal of stale approvals and a required human approval.
- Effort: small

### SEC-6 The review token's new authority is not specified, and the obvious fix over-privileges it - Severity: Medium
- Component: credentials
- Evidence:
  - `docs/designs/re-review-labels.md:58` and `:135` add the writes; `:185` says only that the token "may lack the right".
  - `pustaka/docs/integrations/github-bot-account.html:141`: Maintain and Admin are "Never" to be granted.
  - `:156` of the same page describes the review token as one that reads, posts reviews and comments.
  - §12 names only "the integration pages" (`docs/designs/re-review-labels.md:210`), with no permission text.
- Attack path:
  - Dismissals fail on a protected branch, and an operator raises the bot to administrator to stop the notices. A leak of that long-lived token then exposes repository settings and branch protection.
- Remediation:
  - State the exact permission each new call needs.
  - Say that Admin stays forbidden. Where dismissals are restricted, add the bot to the branch's dismissal list or leave dismissal to a maintainer.
  - Name `github-bot-account.html` in §12 and update its token table.
- Effort: quick-win

### SEC-7 A dismissal leaves no durable record of who asked and what was removed - Severity: Medium
- Component: audit
- Evidence:
  - `docs/designs/re-review-labels.md:101`: no new event type, and the finish is a `TaskMoved` with the rule `re-review`.
  - `:130-139`: only a failed dismissal changes the card's reason. A successful one records nothing in GAOS.
  - `docs/designs/merge-ok.md:203`: the comparable merge write stores the actor before the call.
- Attack path:
  - Someone misuses the label to lift a block. GAOS's history shows neither the labeller, nor the dismissed review ids, nor the cleared commit. GitHub shows only the shared bot account.
- Remediation:
  - Use existing event payload fields, so the closed catalog (BR-05) is untouched.
  - Record the labeller's login in the approved alias form when the round is planned.
  - Record the dismissed review ids and the commit in the card's reason after success.
- Effort: small

### SEC-8 The dismissal accepts any marked review of the account, not only those of this pull request's cards - Severity: Low
- Component: `clearBlocks` (§6 step 4)
- Evidence:
  - `docs/designs/re-review-labels.md:135` asks only for "a marker".
  - `dashboard/prrevision.go:81-84` and `:116-126`: the marker holds a card hash, but parsing does not check that the card is known.
- Attack path:
  - Two GAOS instances share one review account and follow the same repository. A clean review by one instance dismisses the other's block, whose findings it never saw.
- Remediation: dismiss only reviews whose hash matches a reviewer card of this pull request in this store. Report any other blocking review to a person.
- Effort: quick-win

### SEC-9 The clear mark is read back from an editable review without a cross-check - Severity: Low
- Component: `clearBlocks` step 3 and the resume path (§6)
- Evidence:
  - `docs/designs/re-review-labels.md:134` and `:137` take the decision from GitHub's text; `:187` accepts planting.
  - `docs/designs/merge-ok.md:97` and `:230` rejected a GitHub marker for the comparable decision, because it can be forged.
- Attack path:
  - Between the post and the read, or during a restart, a person who can edit the review but may not dismiss reviews adds the mark. GAOS then dismisses for them. The window is short.
- Remediation:
  - In step 3, also require the review's state to be a comment and its marker severity to be below medium.
  - Require the card's stored severity label to agree. Better, store the decision on the card before the post, as D-156 does.
- Effort: small

### SEC-10 A waiting label costs GitHub reads on every poll and every event - Severity: Low
- Component: denial of service on the shared review token (§4)
- Evidence:
  - `docs/designs/re-review-labels.md:98`: a wait is asked again at the next poll; `:189`: up to three more reads per poll; `:75`: the event path reads the pull request before any check.
  - `dashboard/fixprpoll.go:504-506`: person-triggered reads on this token are already rate-bounded elsewhere.
- Attack path:
  - An account that can label puts the label on many open pull requests without pushing, or toggles it repeatedly. The extra reads eat the quota that reviews need.
- Remediation:
  - Check the store's own wait reasons before any GitHub read.
  - Remember the last waiting head per pull request, and skip the review list while it is unchanged.
  - Put a per-minute bound on event-driven reads.
- Effort: quick-win

## Checked, with no finding

- The `pr.labeled` event is treated as a hint and re-read from GitHub, so a forged event alone starts nothing.
- `stripMarkers` already removes the shape of the clear mark, repeatedly (`dashboard/prrevision.go:88` and `:104-112`).
- `renderFindings` screens the whole previous review for secrets before the cut, and the packet still passes the egress check.
- Only listed label names are stored or logged.
- No new back-office write route is added.
- No credential file was opened. The live token's real permissions and the repositories' branch protection are therefore unverified.

Under `docs/rules/gaos-design-review.md:101-102`, SEC-1, SEC-2 and SEC-3 each prevent the status "Approved" while open.

Counts: Critical=0 High=3 Medium=4 Low=3
