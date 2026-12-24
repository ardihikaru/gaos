PROBE: NO. That sentence appears in my context only as the quoted text of your question.

# Readiness review: `docs/designs/pr-size-labels.md`, revision 1

The premises I checked hold. The cited lines in `prflow.go`, `rereview.go`, `prrevision.go`, `reviewnow.go` and `prcap.go` say what the design claims. These parts are ready to build:
- the size limits and the order of the file rules (§3.1)
- the "no template change" claim (§3.6)
- the next free ids on this branch: TC-1475, BR-84 and schema 35

The gaps are in GitLab, the exemption, label memory, re-measurement, and how the work is phased and verified.

### A GitLab merge request over 300 files is reviewed, not skipped - Severity: Major
- Affected scope: §2 last line, §3.1, §3.3, §3.4
- Finding: §2 says that on GitLab "the size is measured, shown and obeyed".
  - `glClient.pullFiles` returns `errTooManyFiles` above 300 files (`dashboard/gitlab.go:653`). That error is a `forgeRefusal`, so it is not transient (`prflow.go:604`).
  - Under §3.3, "any other failure ... leaves the size unmeasured, and the review goes on as today". The largest merge requests are therefore the ones that get reviewed, and `resize` fails on them at every poll.
- Recommendation: State that `errTooManyFiles` means huge, and what `Lines`, `Files` and `Of` hold then. For example, `Files` could be `ChangedFiles`, which is already `glMaxFiles + 1` for a "+" count. Add a GitLab case to the tests.

### `dashboard/gitlab.go` is missing from the file list - Severity: Major
- Affected scope: §3.4 ("`ghPRState` gets `ChangedFiles int`"), §4
- Finding: `ghPRState` is filled in two places, `fixprpoll.go:57` and `gitlab.go:616`. Only the first file is listed. If the GitLab one is not changed, `ChangedFiles` is 0 at every poll, so the short-listing rule works at open but never at a re-measurement.
- Recommendation: Add `gitlab.go` and `gitlab_test.go` to §4, and say that both `pullState` methods set the field.

### An admin cannot exempt every huge pull request that needs it - Severity: Major
- Affected scope: §2 (re-review and Review now rows), §3.2, §3.3
- Finding: `exempt` is set only by the planner, on an opened event with `Asked`. Two cases never reach it.
  - **A review card already exists.** For a failed, blocked or unstarted card, `reviewNow` calls `restartReview` and returns before `handle` (`reviewnow.go:489`). The review runs but the note is not set, so later re-review labels wait. §2 promises they work.
  - **Reviewed while normal or big, then grown huge.** `startRefusal` answers "The agent already reviewed this pull request." No action can exempt it, so its re-review labels wait until it shrinks.
- Recommendation: Set `exempt` on the `restartReview` path too, and name the store method that does it. For the second case, either add a way to exempt it or state in §2 and §8 that splitting is the only way out.

### A size label can be lost for good when the size comes back - Severity: Major
- Affected scope: §3.5 (`aiLabeler.size`), §2 ("does not put it back until the size changes")
- Finding: The design drops a label from `LabelsSeen` only when it is "in `have`" and gets removed. Take a big pull request whose `big-pull-request` label a person removed. When it grows to huge, the big label is not in `have`, so it stays in `LabelsSeen`. When it shrinks to big again, GAOS sees it there and never adds it. This contradicts §2.
- Recommendation: Clear every size label other than `want` from `LabelsSeen` whenever the class changes, whether or not it is in `have`. Add the sequence big, removed by a person, huge, big to test 5.

### `reReview` would measure rows that must stay untouched - Severity: Major
- Affected scope: §3.4 (`prFlow.reReview`), against §3.2 and test 8
- Finding: It measures "when the head or base differs from the row's `SizeOf`". An empty `SizeOf` always differs, so a row from before the release gets measured and may then be blocked as huge. §3.2 says such a row "behaves as today everywhere", and test 8 says it "is never touched". `resize` has the `SizeOf != ""` guard; this path does not. Two outcomes are also undefined:
  - what happens to the requested review when this file read fails, transiently or not
  - what happens when there is no review row, because `pollOne` also calls `reReview` for GAOS's own fix pull requests and `SetPRSize` would answer `ErrNotFound`
- Recommendation: Add the same guard. State one result each for a transient failure, a refusal and a missing row.

### The revision loop decides on the size before its own push - Severity: Major
- Affected scope: §2 (revision-loop row), §3.4 (`PlanReReview`)
- Finding: `finishRevision` calls `PlanReReview` right after the push (`prrevision.go:1010`), and nothing measures in between. The row still holds the size of the old head. A round that makes the pull request huge still gets its AI re-review, against §2.
- Recommendation: Measure before `PlanReReview` and name where that happens, or state the one-round lag in §2 and §7 as accepted. Add a test for the choice.

### The loop's log will not say why - Severity: Major
- Affected scope: §2 ("the loop's log says why"), §3.4
- Finding: `ArcadeStore.PlanReReview` returns `id, Result{}, err` and drops `Skipped` (`prrevision.go:488-497`). In production the caller logs an empty reason. A test on `MemStore` would pass and hide this.
- Recommendation: State that the Arcade wrapper returns `Result{Skipped: res.Skipped}`, as `PlanRequestedReview` does. Cover it in `store_conformance_test.go`.

### A failed measurement repeats the delayed review plan at every poll - Severity: Major
- Affected scope: §3.3 (`SizeNote` rules), §3.4 step 3
- Finding: Step 3 calls `handle`, which reads the files again. If that read is refused, `ev.Size` is empty and the review is planned "as today". `SizeNote` changes only "on an opened event with a measured size", so it stays `skipped`. Every later poll then calls `handle` again.
- Recommendation: Pass the size measured in step 1 into the event, or clear the note whenever a reviewer card is planned or exists.

### The delayed review is undefined while the AI manager is off - Severity: Major
- Affected scope: §3.4 step 3
- Finding: The step says to call `handle` "as `replanCapped` does", but `replanCapped` returns early when the switch is off (`prcap.go:129`). `resize` has no such guard. Without one, the planner drops the card with a notice (`prflow.go:412`) and the note is cleared, so the review is lost. That contradicts "loses nothing". Two engineers would build this differently.
- Recommendation: State whether step 3 waits while the switch is off or drops with a notice, and test it.

### No phases and no exit conditions - Severity: Major
- Affected scope: §3, §4, §5
- Finding: The change covers about 20 code files, a schema and the registers, with no order of work. Dependencies are not stated: the schema and row fields come before the planner, the planner before `resize`, and the label remover before `size`. The implementer has no checkpoint where the tree must build and pass.
- Recommendation: Add ordered phases, for example measure and store; planner and flow; poll, re-review and loop; labels and script; pages; registers. Give each its tests and an exit command.

### Checks have no commands, and the live check has no expected result - Severity: Major
- Affected scope: §5
- Finding: No command is named, neither `go test` nor `deploy/check-workspace.sh`. The live step lists three pull requests but not what must be seen, and it has no test case id. Some changes have no check at all: the hour's pause for label removal, GitLab, the merged-event read, and the `huge` waiting text on the page.
- Recommendation: Name the commands and expected results. Give the live run a manual case id with the expected label, card and chip for each size. Add the missing checks.

### Business rules that change are not listed as amended - Severity: Major
- Affected scope: §4 (registers)
- Finding: Only BR-83 is marked as amended. D-165 made the same kind of change and amended BR-61, BR-72 and BR-74. This design also contradicts their text:
  - BR-61: a product with a reviewer assigned gets a review card
  - BR-72: a review at merge
  - BR-74: Review now waits for room
  - BR-69: the loop "then reviews again"
- Recommendation: List BR-61, BR-69, BR-72 and BR-74 as amended by D-168, with one sentence each.

### Pages that will become false are not in the file list - Severity: Major
- Affected scope: §4
- Finding: Two published pages describe what this change alters.
  - `pustaka/docs/architecture/graph.html:146` documents the `PullRequest` label fields as "only the six listed names". It would also lack the five new properties.
  - `pustaka/docs/integrations/github-bot-account.html:158` lists what the review token does. It would not mention removing a label.
- Recommendation: Add both files to §4 with the text to change.

### Counts and test ids are not worked out, and only the decision number is reserved - Severity: Major
- Affected scope: header, §4, §5
- Finding: `deploy/check-workspace.sh` pins exact figures: 1,291 Go tests, 1,465 cases, 164 decisions and 83 rules. The design gives neither the new values nor the last test id. The header says another branch holds D-166 and D-167, but not whether it also takes TC-1475 onward, BR-84, schema 35 or v0.125.0. The script fails on any gap in the test ids.
- Recommendation: Write the id range and the new counts with the arithmetic. State what the other branch holds for each identifier, and which branch renumbers if it merges second.

### One sentence about the legend cannot be understood - Severity: Nit
- Affected scope: §3.5 ("The legend says ... texts nowhere for this group")
- Finding: The sentence does not parse, and no such text is in the `label-legend` template. The legend prints the label's text and who adds it.
- Recommendation: Delete it, or say "The legend shows the texts above, followed by who adds the label."

### The label remover's wiring is only implied - Severity: Nit
- Affected scope: §3.5
- Finding: `aiLabeler` talks to `aiLabelPoster`, which has only `addAILabels`, and production passes `*forges`. The design names only the `ghClient` method.
- Recommendation: Name the interface change and the `forges.removeSizeLabel` wrapper. Give the signature of `NoteRemovedLabel` and its three store implementations, as was done for `SetPRSize`.

Counts: B=0 M=14 N=2

---

# Triage of all five reports (by the author)

Isolation: every reviewer answered NO to the `CLAUDE.md` probe. The positive control answered YES; a first control on a
smaller model answered NO, wrongly, and was repeated. No canaries were planted.

| Finding (reports) | Severity | Disposition | Note |
|---|---|---|---|
| Largest GitLab merge requests are reviewed (1, 2, 3, 4, SEC-3) | Major / Medium | PROPOSE FIX | §3.1: a listing that cannot be had is measured by the totals |
| Exemption unreachable, endless or redundant (1, 2, 3, 4, SEC-4) | Major / Medium | PROPOSE FIX | §6: the exempt state and the gate on re-review labels are gone |
| A removed size label never comes back (1, 2, 3, 4, SEC-7) | Major / Medium | PROPOSE FIX | §3.5: the label always follows the measured size |
| Loop: no reason logged, endless retry, stale size (1, 2, 3, 4) | Major / Nit | PROPOSE FIX | §2: the loop is not changed any more |
| Rules amended but not listed (1, 2, 3, 4) | Major / Nit | PROPOSE FIX | §4: BR-61, BR-72, BR-74, BR-83. BR-69 stays true |
| `reReview` measures old rows (3, 4) | Major | PROPOSE FIX | §3.4: it does not measure any more |
| A failed or cut read loses the event (3, SEC-1) | Major / High | PROPOSE FIX | §3.1: a cut answer uses the totals; only the network, 5xx and rate limits retry, as for the read before it |
| One failed measurement lasts for ever (3) | Major | PROPOSE FIX | §3.1: there is no unmeasured result |
| Fix pull requests have no row (3) | Major | PROPOSE FIX | §3.3: their size is ignored |
| Padding avoids the review, evidence can be removed (3, SEC-2) | Major / High | PROPOSE FIX | §7 states it; the label is put back and the chip stays after a merge. No notice is sent: DECLINE for that part |
| Delayed plan repeats, undefined with AI off (3, 4) | Major / Nit | PROPOSE FIX | §3.4 step 3 |
| `gitlab.go`, `labelfilter_test.go` and two pages missing (1, 4) | Major / Nit | PROPOSE FIX | §4 |
| No phases, no commands, no live expectation, counts (4) | Major | PROPOSE FIX | §4 and §5; the new counts are computed from the registers when they are written |
| The change is itself huge (2) | Major | DECLINE | §4 says why it stays one |
| No read budget (SEC-5) | Medium | PROPOSE FIX | §3.4: a deadline. Paging is not cut short: DECLINE for that part, the drawer would show a wrong total |
| Names and markers can hide size (SEC-6) | Medium | PROPOSE FIX | §3.1: the marker counts only at the top of a file. Showing what was left out: DECLINE, GitHub shows the raw totals |
| Files are listed twice (2) | Nit | DECLINE | the reads keep their own failure rules |
| Reuse the glob matcher (2) | Nit | DECLINE | the vendored and rename rules are not globs |
| Vendored migrations, terms, line numbers, legend sentence, marker limit (1, 2, 3, 4) | Nit | PROPOSE FIX | §2, §3.1, §3.5, §7 |
| No measure of success (3) | Nit | ESCALATE | the label filter counts them |
| Remover wiring (4) | Nit | PROPOSE FIX | §3.5 |
