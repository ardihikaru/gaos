PROBE: NO

# Review of `docs/designs/pr-size-labels.md`, revision 1

Paths below are relative to `<repository>`. I read code only and ran nothing.

**Strongest case against the design:** it removes the AI review from the riskiest pull requests, and nothing takes its place. Where size cannot be measured, it does the opposite and reviews them as today. The largest GitLab merge requests always fall in that second group.

### The largest GitLab merge requests are never measured, so they are reviewed - Severity: Major
- Affected scope: §2 last line ("measured, shown and obeyed"), §3.1, §3.3
- Finding and rationale:
  - `glClient.pullFiles` returns `errTooManyFiles` above 300 files (`dashboard/gitlab.go:40`, `:653-654`). That is a `forgeRefusal`, which `lookupTransient` calls permanent (`dashboard/prflow.go:606-610`).
  - §3.3 says any non-transient failure "leaves the size unmeasured, and the review goes on as today". A merge request of 301 or more files is therefore reviewed, with no size shown.
  - The short-listing rule in §3.1 cannot help, because no listing is returned.
  - GitLab line counts come from the diff text (`gitlab.go:650`). A file whose diff GitLab withholds counts as zero lines, and the design does not cover this.
- Recommendation: Treat `errTooManyFiles` as huge, using `ChangedFiles` for the count. Say how a file with an empty GitLab diff counts. Add a GitLab test.

### One failed measurement at open lasts for the life of the pull request - Severity: Major
- Affected scope: §3.2 (empty `SizeOf`), §3.3, §3.4
- Finding and rationale:
  - `resize` runs only when `SizeOf != ""`, so a pull request whose first read is refused is not measured by the poll, even after a push.
  - A 403 rate limit counts as non-transient (`prflow.go:611-614`), although `ghError.Limited` exists to tell it apart (`dashboard/github.go:343-345`).
  - An empty `SizeOf` has two meanings, "from before this release" and "the read failed", so the poll cannot retry only the second.
- Recommendation: Store a distinct value for "tried and failed" and let the poll retry it. Treat `Limited` as transient.

### A huge pull request that already has a review cannot be exempted - Severity: Major
- Affected scope: §2 rows 36-39, §3.3 (`exempt`), §3.4
- Finding and rationale:
  - The policy allows an exemption by the lead. The design grants it only to a pull request with no review.
  - Suppose a big pull request is reviewed, and the fix push takes it over 1,000 lines. Its re-review label then waits, and the revision loop stops.
  - Review now cannot help. With a card present, `reviewNow` goes to `restartReview` and never calls `handle` (`dashboard/reviewnow.go:489-492`), so `SizeNote` never becomes `exempt`. A finished review may be refused a start altogether.
  - Restarting a failed or blocked card on a huge pull request does not record an exemption either.
- Recommendation: Add an explicit admin exemption that works whatever cards exist, or state that none exists and have the operator accept it. Set `exempt` on the restart path too.

### A size label a person removed never comes back, contrary to §2 - Severity: Major
- Affected scope: §2 row 42, §3.5 (`aiLabeler.size`)
- Finding and rationale:
  - §2 says GAOS does not put the label back "until the size changes". §3.5 clears `LabelsSeen` only for labels found in `have`.
  - A label the person removed is not in `have`, so it stays in `LabelsSeen`. For huge, then label removed, then big, then huge again, `want` is still in `LabelsSeen` and is never added.
- Recommendation: When the class changes, drop every size label other than `want` from `LabelsSeen`, whether or not it is in `have`. Add this sequence to test 5.

### A re-review label measures rows the design says are never touched - Severity: Major
- Affected scope: §3.2, §3.4 (`reReview`), §5 test 8
- Finding and rationale:
  - `reReview` measures "when the head or base differs from the row's `SizeOf`". An empty `SizeOf` always differs.
  - A row from before the release is therefore measured at its first re-review label. If it is huge, the label is refused and the poll starts labelling it.
  - This contradicts "It behaves as today everywhere, and gets no label", test 8 and §8.
- Recommendation: Require `SizeOf != ""` in `reReview`, or decide that a label opts an old row in, and correct §3.2, test 8 and §8.

### The revision loop cannot log the reason, and retries without end - Severity: Major
- Affected scope: §2 row 39 ("the loop's log says why"), §3.4 (`PlanReReview`)
- Finding and rationale:
  - `ArcadeStore.PlanReReview` discards the inner result and returns `Result{}` (`dashboard/prrevision.go:488-496`). In production the caller at `:1010-1012` logs an empty reason.
  - A `MemStore` test would pass and hide this.
  - The comparison with a full cap is also weak, because a cap clears by itself and a huge size may not. `ReviseDone` stays false, so `resumeRevisions`, which runs every 5 minutes (`:1059-1060`), repeats the comment reads and the log line until the pull request closes or shrinks.
- Recommendation: Return `Result{Skipped: res.Skipped}` from the Arcade wrapper, as `PlanRequestedReview` does (`dashboard/rereview.go:222`). Log the reason once, and define how the round ends or resumes.

### A failing file read can now lose the whole event - Severity: Major
- Affected scope: §3.3 (`flowRetry`), §7
- Finding and rationale:
  - The reader gives an event five retries and then skips it (`dashboard/braintown_consumer.go:336-338`, `:688-691`). A skipped event leaves no row, QA card or label.
  - Today, repositories of kind BE or FE do not read files in `classifyReviewerRole` (`dashboard/prroute.go:184-187`), and those with review off skip that call. The design adds this failure to both.
  - Huge pull requests are the likeliest to trigger it. Each response is cut at 4 MB (`github.go:332`, `:402`), a cut page fails `json.Unmarshal` (`:494`), and `lookupTransient` treats that error as transient. It fails the same way each time.
- Recommendation: Do not let measuring block planning. After a bounded attempt, plan the QA card and row, mark the size as pending, and let the poll finish. Classify a decode error or cut body as permanent. Add the risk to §7.

### GAOS's own fix pull requests have no row to hold the size - Severity: Major
- Affected scope: §3.2, §3.3, §3.4, §3.5
- Finding and rationale:
  - `reviewRowLocked` writes no row for a pull request that is already a fix record (`dashboard/pullrequests.go:389-393`).
  - The planner would still drop the review from `ev.Size`. There would be no `SizeNote`, chip or size line, and nothing for `resize` to follow, so shrinking it never brings the review back.
  - `aiLabeler.size` takes a `PullRequest` row, so labelling is undefined here.
- Recommendation: Exclude fix records from the skip, or say where their size lives. List the choice in §2 or §8, with a test.

### Growing a pull request avoids the AI review, and §7 does not say so - Severity: Major
- Affected scope: §2 rows 33 and 41, §3.1 last line, §7
- Finding and rationale:
  - §3.1 argues only that hiding code cannot avoid a review. The other direction is open: an author can add over 1,000 lines of docs or tests, which §7 says count.
  - The pull request then gets no review at open and none at merge. A label blocks nothing, so it can be merged unreviewed.
  - A comment to the author is a non-goal, and no notice to a person is proposed.
- Recommendation: Put this in §7 and have the operator accept it explicitly. Consider one notice to the product's default recipient when a review is skipped for size, or when a huge, unexempted pull request is merged.

### The register changes omit rules this design alters - Severity: Major
- Affected scope: §4 (Registers), header
- Finding and rationale: Only BR-84 and an amended BR-83 are listed. These rules in `pustaka/docs/product/brd.html` would become untrue:
  - **BR-61** (line 1312): when a reviewer card is planned.
  - **BR-69** (line 1318): the loop "then reviews again".
  - **BR-72** (line 1321): the review at merge.
  - **BR-74** (line 1323): waiting, and Review now under a full cap.

  D-165 made the same kind of change and amended BR-61, BR-72 and BR-74 (`pustaka/docs/product/decision-log.html:2268`).
- Recommendation: Add these four amendments to §4 and to D-168.

### The Go marker rule misses many of the files it is for - Severity: Nit
- Affected scope: §3.1 rule 5, §7
- Finding and rationale: The marker is seen only if the patch shows that line. An edit further down the file does not show it, and GitHub omits the patch of a large file. Large generated files without a listed name are then counted.
- Recommendation: State this limit in §7 as a known cause of a false "huge".

### "Always counted" is not what the rules do - Severity: Nit
- Affected scope: §1, §3.1 rules 1 and 2, test 2
- Finding and rationale: The policy says migrations are always counted, but rule 1 excludes a vendored one first. That is sensible, but it departs from the operator's text without saying so.
- Recommendation: Name it as a decision for the operator to confirm.

### "Loses nothing" is not true while the AI manager is off - Severity: Nit
- Affected scope: §3.4 step 3
- Finding and rationale: `replanCapped` stops while the switch is off (`dashboard/prcap.go:129`). `resize` has no such guard, so the planner would clear the note and then drop the review card (`prflow.go:412-419`).
- Recommendation: Skip step 3 while the switch is off, or say that the review is dropped as for a new pull request.

### Several line references are off - Severity: Nit
- Affected scope: §1, §3.2, §3.4
- Finding and rationale: `pollRow` is at `fixprpoll.go:405`, not 392. `reviewRowLocked` is at `pullrequests.go:384`, not 379. `Asked` is at `braintown_consumer.go:130`, not 127. The GitHub patch comment is at `reviewverdict.go:25`, not 22.
- Recommendation: Correct them, as the design contract requires.

### The legend sentence cannot be understood - Severity: Nit
- Affected scope: §3.5, "The legend says ... -style texts nowhere for this group"
- Finding and rationale: I found the quoted words only in a comment (`dashboard/ailabels.go:16`), not in any page text. The instruction has no clear action.
- Recommendation: Write "The legend shows the two texts above", or name the text to change.

### No measure of success - Severity: Nit
- Affected scope: whole document
- Finding and rationale: The case rests on wasted turns and poor reviews, but gives no figure for either and no way to tell whether the limits are right.
- Recommendation: Add one measure, such as the number of skipped, exempted and later-split pull requests after a month.

**Solid:** the planner as the only authority, the measured size rather than the label deciding, the two-name limit on label removal, and the rejected alternatives. BR-05's closed event catalog is respected.

Counts: B=0 M=10 N=6
