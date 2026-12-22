# Zoom-out review of `docs/designs/pr-review-inline.md`

The four gaps are real, and most of the code claims I checked hold. Three problems matter most:
- A stated invariant about review rounds is false.
- Agent revisions will receive less finding text than the design says.
- The backtest arrives too late to measure this change.

### Hand-planned rounds collide with the revision loop's round numbers - Severity: Major
- Affected scope: §5.2, "Nothing else depends on the round", and the step "plan round k+1"
- Simplicity rationale: That sentence is a wrong premise, because two independent counters would share one key space.
  - `finishRevision` numbers its next review from the count of revision defects, not from the highest reviewer card (`dashboard/prrevision.go:973-990`).
  - `PlanReReview` returns an existing card as success (`prrevision.go:431-434`).
  - Example: a person's pull request gets a second review by hand, which creates `-r2`. It is then labelled `ai-assisted`, and revision r1 pushes a commit.
  - The loop asks for `-r2`, gets the finished card and records the round as done. The pushed commit is never reviewed.
  - Refusing agent pull requests at click time does not help, because the label can be added later.
- Recommendation: Use one allocator. Have the shared `planReReviewLocked` choose "highest existing round + 1" for both callers, with an idempotency check so a resumed `finishRevision` does not plan twice. Add this sequence to TC-1281.

### The revision loop will not see every finding in full - Severity: Major
- Affected scope: §4.4 first bullet; §4.2 step 4
- Simplicity rationale: The claim stops at `renderFindings` and misses the next step.
  - `PlanRevision` passes that text through `screenDefectText` (`prrevision.go:338`), which cuts it to `defectMaxExcerpt`, 4 KiB (`dashboard/defects.go:64`, `:314`).
  - `renderFindings` writes the body before the comments (`prrevision.go:565-570`). The new bullets are therefore kept first, and the full findings are cut.
  - Thirty bullets of up to 200 bytes plus their paths exceed 4 KiB on their own. The fixer could receive headlines with no reason and no example fix.
  - Today's long bodies are cut too, but the duplicated bullets make it worse.
- Recommendation: Keep the posted summary to the preamble, the count and the unanchored findings, since GitHub already shows the comments under the review. If the bullets stay, omit them for agent pull requests. Correct the claim and test the stored excerpt, not only `renderFindings`.

### The backtest ships with the change it should measure - Severity: Major
- Affected scope: §1 gap 4; §6; §7 row 9
- Simplicity rationale: This release changes the policy tiers, the contract and the posting together.
  - The subcommand renders the production prompt of its own binary, and v0.105.0 has no such subcommand. There is no baseline, so the tool can score the new prompt but cannot show it is better.
  - It also bundles a measuring tool with two routes, a store method and a new posting path, none of which need it.
- Recommendation: Ship the backtest first as its own small release, record a baseline, then change §2 and §3. Start with prompt rendering, scoring and `-send`. `-repeat` applies to every case, but the operator's gate repeats only the new policy's cases, so state that this takes two invocations or drop the flag.

### The new contract rules depend on fields many entries will not carry - Severity: Major
- Affected scope: §2 tables; §3 first rule
- Simplicity rationale: §3 tells the reviewer to check each policy "whose `Applies to` covers it" and to use `Look for`. The design's own numbers show how often those lines are missing.
  - Automation has 49,152 - 45,315 = 3,837 bytes left. Raising an entry to NoCue costs about (56,216 - 45,315) / 56 = 195 bytes, so roughly 19 of 56 entries get a scope and almost none get a cue.
  - Frontend has 1,810 bytes left at about 136 per entry, so roughly 13 of 62 entries get a cue.
  - A literal reader may skip the automation policies that have no scope line. Those entries also keep the 420-byte rule cut, so gap 1 stays open for them.
- Recommendation: Add one sentence to the contract: a policy with no `Applies to` applies to every changed file. State per catalog how many entries get each field, and say that gap 1 is closed for backend and frontend only.

### `parsePRLink` rebuilds existing parsers and drops GitLab - Severity: Major
- Affected scope: §5.1; §7 row 7; TC-1278
- Simplicity rationale: The design proposes a new parser without mentioning the existing ones.
  - `parsePRRef` reads `owner/repo#n` (`dashboard/api_tasks.go:42`).
  - `parsePRURL` reads a pull request page, https only, with no user info, on github.com or the configured GitLab host (`dashboard/repoid.go:108`). `parseGitHubPRURL` wraps it (`dashboard/pullrequests.go:438`).
  - GAOS reviews GitLab merge requests (D-114), yet a pasted GitLab link would get a 400. That contradicts the section title "for every open pull request", and it is not a listed non-goal.
- Recommendation: Trim the input, drop the query, fragment and known GitHub tails, then call `parsePRRef` or `parseGitHubPRURL`. That is a thin wrapper and brings GitLab with it. Otherwise, list GitLab as a non-goal with a reason.

### GAOS will post a statement this change makes false - Severity: Major
- Affected scope: §5.2, the paragraph on `prChangesLine`; §7
- Simplicity rationale: The posted text begins "GAOS reviews once" (`dashboard/prreview.go:588-590`). The design keeps the constant and describes only its second sentence, so a round 2 review would tell the developer that GAOS reviews once.
- Recommendation: Reword the constant, for example "GAOS does not dismiss its reviews. When these points are addressed, a maintainer dismisses this one." State that this amends D-102 (3).

### The BRD is missing from the change list - Severity: Major
- Affected scope: §7 row 10
- Simplicity rationale: BR-56 describes a person's start as *Review now* "on a pull request with no review card" (`pustaka/docs/product/brd.html:1308`). *Review again* is a new person-started turn on a pull request that has one, so the authoritative rule would be stale at release.
- Recommendation: Add `product/brd.html` to row 10 with a one-clause amendment to BR-56. Name the decisions D-146 amends, at least D-102 and D-143.

### Two other item splitters already exist - Severity: Nit
- Affected scope: §4.2 step 1
- Simplicity rationale: `reviewAlertFindings` (`prreview.go:330`) and `validatePolicyReview` (`prreview.go:373`) each split a body at `alertItemStart`, and neither skips code fences. A third, fence-aware splitter would count findings differently from the validator that runs before it.
- Recommendation: Extract one fence-aware splitter and use it in all three places.

### Low-level detail where the interface would do - Severity: Nit
- Affected scope: §4.1, the `patchLines` counter rules; §4.2 steps 1 to 5
- Simplicity rationale: Counter behaviour per line prefix is implementation detail, and TC-1273 already fixes it.
- Recommendation: Keep the contract, "new-side line numbers the diff shows; a malformed hunk ends that file". Name `capBytes` (`defects.go:299`) as the existing rune-safe cut.

### Small count and wording mismatches - Severity: Nit
- Affected scope: §1 item 1; §2; §7
- Simplicity rationale:
  - The backend catalog has 47 rules in §1 and 48 policies in §2.
  - "Byte for byte" conflicts with "every cut falls on a rune boundary" where today's cut splits a rune.
  - §7 names 23 paths by my count (1+1+1+2+1+2+2+2+2+9) but gives no total and lists no Go test file, although §8 adds 12 Go tests.
- Recommendation: Explain 47 against 48, add "except where today's cut splits a rune", and add the test files and a total to §7.

## Sound as written

- **Test arithmetic:** TC-1271 to TC-1283 is 13 cases. The sums 1,274, 1,083 and 1,108 follow from the stated bases, which I did not recount.
- **Posting:** the optional interface follows the `pinnedPoster` pattern, and the single fallback on a 422 is proportionate.
- **`PlanReviewAgain`:** one mutation under one lock is justified. A failed context fetch is also safe, because the board refuses to start a card whose context is missing (`dashboard/board.go:586-593`).
- **Alternatives:** the rejected options are fairly stated. The missing one is shipping the backtest first.

Counts: B=0 M=7 N=3
