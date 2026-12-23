I checked the design against the source at `the repository root` and against the BRD, the decision log and the open questions.

**Solid parts**
- D-157, BR-83, TC-1391, `schema/33` and v0.117.0 are the right next-free values.
- The rules to amend (BR-56, BR-61, BR-69, BR-74) are the ones the text conflicts with.
- `stripMarkers` does remove the `gaos-clear` shape.
- The `PlanRequestedReview` table is ordered, and most of it is decidable.
- Non-goals and alternatives are present.

### No phases, no exit conditions, no rollout order - Severity: Major
- Affected scope: §12, §13
- Finding: About 40 files change (store, schema, GitHub writes, review posting, two pages, a script, the registers), and the plan is one flat table. No order, dependency or stable checkpoint is given. The dependencies are real:
  - `ailabels.go` must exist before the script-parity test, the filter and the labeler.
  - `Labels`/`LabelsSeen` and schema 33 come before the poll repair.
  - The `startRefusal` change must come with, or before, the first planned round. Otherwise a failed round 2 is stranded.
  - The label text and the footer invite developers to use `#1-re-review` before anything handles it.

  `docs/designs/merge-ok.md` §5 has the expected form.
- Recommendation: Add a phase table with files, §13 tests and an exit condition per phase. For example: list and labeler; schema and reading; planner and `startRefusal`; packet, footer and clearing; pages; script and registers. State the deployment order for the schema, GAOS and Brain Town.

### Verification has no commands and is not mapped to changes - Severity: Major
- Affected scope: §13, §12, header line 5
- Finding: §13 lists 14 topics but no command and no expected result. It does not name the test files (`*_test.go` is a glob over hand-written files). Several changes have no check at all:
  - the packet cut at 16 KiB;
  - the label on a repository card's issue;
  - the `ai-unit-test-worker` label at opening;
  - the documentation pages and "the counts";
  - the script's dry run and its `--apply`.

  "TC-1391 onwards" gives no range, so nobody can check that the registers are complete.
- Recommendation: State the commands, such as `go vet ./... && go test ./...` in `dashboard/`, the deploy checks and the docs check, each with its expected result. Name the test files, map each §12 row to a test, and give the planned TC range.

### A restarted round loses `previous-review.md` - Severity: Major
- Affected scope: §5 line 107; §4 line 97; §7 line 166
- Finding: The design puts the reading of the previous review in `fetchContextKey`. But Review now on a failed or blocked card goes through `restartReview`, which calls `readContext` and then `f.ctx.put` directly (`dashboard/reviewnow.go:535-543`). A failed round 2 started again, which is the path the design prescribes, would run without the previous review. Its contract would still tell the model to check that file.
- Recommendation: Say that the previous review is read in a function both callers share, for example `readContext` with the card's key or round. Add a test for a restarted round 2.

### A canceled round blocks the pull request for good - Severity: Major
- Affected scope: §4 step 1 and rows 2 and 4; §7 lines 165-167
- Finding: A round with a card "whatever its status" is used up, and round k+1 needs round k posted. If the round 2 card is canceled, which is final (`dashboard/taskstate.go:96`), it can never be posted or restarted. `#2-re-review` then waits forever. The page would show "re-review waiting … Waits for a new commit, or for the review before it to finish", which is false. The same holds for a round that ended DONE with nothing posted, for example "pull request closed" followed by a reopen (`dashboard/prreview.go:909-911`). The design only covers "fails or is blocked".
- Recommendation: Decide the outcome for a canceled round and for one that is done but not posted. Either let the next label skip it, or call it a dead end with its own wait reason and page text. Add both cases to the table and to test 7.

### The cap check can wait on the card the re-review would finish - Severity: Major
- Affected scope: §4 rows 8 and 9, "Finish the old card"
- Finding: A posted high or critical review stays in REVIEW and counts as an open card (`openPRCardsLocked`, `dashboard/prflow.go:196-217`). Row 8 checks the cap before row 9 finishes that card. The swap adds no card, yet it is refused when the cap is full. If the cap is full of such cards, every re-review waits until a person moves one. The text does not say whether the old card counts.
- Recommendation: State that the card about to be finished does not count against the cap, or state that it does and accept the wait. Add a test at a full cap.

### Who writes `LabelsSeen` after GAOS adds a label is open - Severity: Major
- Affected scope: §2 "The poll repairs", §3 line 67
- Finding: `LabelsSeen` is "every one ever seen or added", written by `AdvancePullRequest`. That method runs in the poll. `prFlow.handle` adds `ai-initial-review` outside it, and the poll's own repair comes after `recordRow`. The design names no write for either addition. If only the next read records it, a person who removes the label before that read gets it back. That breaks "a label a person took off stays off". Another implementer would add a second store write.
- Recommendation: Name the store call that records an added label after a successful write in `handle` and in the poll. Otherwise, accept the window in writing. Say that a failed write records nothing.

### Text the plan requires is not written down - Severity: Major
- Affected scope: §5 lines 109-111; §6 line 119; §7 lines 153 and 157; §12 `labels.go`
- Finding: These strings are specified only by description:
  - the Indonesian footer, the changes line and the re-review contract paragraph;
  - one sentence for each of the 20 card labels, and the family group names;
  - the line used when the previous review is left out.

  Tests 1, 8 and 9 assert this text, so the asserted values are missing. The contract paragraph also changes what the model does.
- Recommendation: Put the exact strings in the design, in both languages where both exist.

### The order of the review's tail is not decided - Severity: Major
- Affected scope: §6 lines 115-121
- Finding: Today the tail is `prChangesLine`, then the clean line for an agent's pull request, then the marker (`dashboard/prreview.go:924-941`). The design adds a footer and a clear mark. It never mentions the clean line or says where the footer goes relative to it and to the changes line. It also does not say whether a pull request in the revision loop gets the "add the label" invitation while the loop plans its own rounds.
- Recommendation: Give the full tail order once, for example: AI text, clean line, footer, changes line, clear mark, marker. Say whether agent pull requests get the invitation.

### The filter's count is ambiguous - Severity: Major
- Affected scope: §7 lines 147-149
- Finding: A count is the rows or cards "that match the other filters and have that label". It is not said whether choices in other label groups are "other filters", nor whether choices in the same group are ignored. With AND between groups and OR inside one, two engineers would show different numbers. It is also open whether the Board's search text counts.
- Recommendation: Define it, for example: all non-label filters and the search text, plus the choices of the other label groups, never those of the same group. Add one worked example to test 12.

### A round that finds nothing serious but does not clear the block is silent - Severity: Major
- Affected scope: §6 "The clear mark"
- Finding: The clear mark needs the context in the in-memory cache, `Whole` and not `Moved`. After a restart between the run and the post, or for a diff that is cut or has a binary file, a good round 2 or 3 leaves the old block. The note to a person is specified only when GitHub refuses or cannot be read. Here the card just finishes. After round 3, nothing tells the developer or a maintainer why the merge is still blocked. The changes line is no help, because it is added only when changes are requested.
- Recommendation: Specify what happens when the severity is below medium, a block exists and a condition fails. For example, add a footer line saying that a maintainer must dismiss the older review, plus a card reason. Test it per condition.

### The change list has a missing file, descriptions and a condition - Severity: Major
- Affected scope: §12 rows 208-210
- Finding:
  - `deploy/stacks/prod.env.example` does not exist. The examples there are `dashboard.env.example` and `docs.env.example`, and neither names the consumer types.
  - "when it lists the consumer types" leaves the check to the implementer.
  - "the integration, pull-request and data-model pages" are descriptions, not paths.
  - `pustaka/docs/integrations/brain-town-consumer.html:49` states the default event types and is already out of date, but it is not named.
- Recommendation: Drop the env file. List the exact pages, such as `integrations/brain-town-consumer.html`, `integrations/pr-agents.html`, `integrations/pull-requests.html`, `integrations/github-bot-account.html` and the data-model page. Note that a deployment that sets `BRAIN_TOWN_CONSUMER_TYPES` itself must add `pr.labeled`.

### Failure of the issue label on a repository card is not decided - Severity: Major
- Affected scope: §2, fourth row of "What each label is put on"
- Finding: In `repositoryPRs.after`, an error in step `label` returns, and the reviewer request and the AI review do not start (`dashboard/repository_pr_run.go:414-422`). The new issue label goes "right after" in the same step. "A failure never stops a review" is written for the review client's write, not for the issue token's. One engineer would return the error and another would log it.
- Recommendation: State that a refused issue label is logged and the step goes on, or that it stops. Add a test.

### The claim used by `reReview` is not named - Severity: Nit
- Affected scope: §4 line 73
- Finding: "A call for a pull request that is being handled already returns at once" does not say whether this is `takeReview`, which also spends the limit of 10 starts a minute shared with Review now (`dashboard/reviewnow.go:427-449`), or a new claim. It is also not said what the event answers on a transient GitHub error.
- Recommendation: Name the claim and say whether it counts against the limit. Say that the event returns `flowDone`, because the poll repeats the work.

### The chip states are incomplete - Severity: Nit
- Affected scope: §7 line 165
- Finding: Three phrases are given for a later round that is not finished, without a mapping from status. Waiting for an answer, held and canceled are missing, and so are the chip classes.
- Recommendation: Add a small table from status to text and class.

### The board's column hash is not mentioned - Severity: Nit
- Affected scope: §7 lines 155 and 161
- Finding: Every field the card template prints must be in `cardRev`, or a change does not reach the screen (`dashboard/board_page.go:742-766`). The pull request's labels are a new printed value.
- Recommendation: Say that they go into `cardRev`, and test that a label change re-sends the column.

### GitLab at opening is not stated - Severity: Nit
- Affected scope: §2 table, §11
- Finding: The fix and planner paths call `addLabels` through the forge interface, and the GitLab writer implements it (`dashboard/gitlabwrite.go:623`). As written, the two worker labels would also appear on GitLab merge requests, although GitLab is listed as not in this change.
- Recommendation: Say whether the worker labels are added for GitHub only.

### Notice kind and "older" in clearing - Severity: Nit
- Affected scope: §6 lines 135-139
- Finding: The notice about a refused dismissal has no kind, and the kind decides who gets it (BR-68, BR-75). "Older than that one" does not say whether it compares review ids or times.
- Recommendation: Name the kind, for example `KindReviewNeedsManual`, and compare by review id.

### "All 26 labels" does not match what is offered - Severity: Nit
- Affected scope: §7 lines 151-153
- Finding: 26 is 6 plus the 20 in `labels.go`, but the five severity labels are not offered, so an address can hold at most 21.
- Recommendation: Write 21 and correct the byte estimate, or say that 26 is an upper bound.

Counts: B=0 M=12 N=6
