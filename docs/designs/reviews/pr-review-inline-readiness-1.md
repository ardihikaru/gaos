The design fits the code well and most rules are precise. It still leaves several choices to the implementer, and a few of its premises don't match the code. I read the design, the rubric, the three domain sources (only the relevant parts of the BRD, decision log and open questions) and the code it names. I didn't open `.claude/`, so I couldn't check the `.claude/rules/qa-test-plan.md` entry in row 10.

### No phases, checkpoints or verification commands - Severity: Major
- Affected scope: §7, §8
- Finding: §7 is a flat list of ten rows. It gives no order, no dependencies and no exit conditions, and neither §7 nor §8 names a command or expected result. Real dependencies go unstated:
  - `prContext.Lines` must exist before the split in `afterRun`.
  - `planReReviewLocked` must exist before `PlanReviewAgain`.
  - `splitReview` must exist before the backtest scorer.
- Recommendation: Add ordered phases, for example policy and contract, inline posting, review on request, backtest, then registers. Give each phase its rows, its TCs, an exact command (`go test -run …`, `deploy/check-workspace.sh`) and the expected result.

### The change list cannot serve as a write allowlist - Severity: Major
- Affected scope: §7 rows 1–10, §8
- Finding:
  - §8 requires 12 Go tests and a `storeContract` row, but no `_test.go` file is listed. `storeContract` is in `dashboard/store_conformance_test.go:125`.
  - The existing *Review now* control is the `review-now` template in `dashboard/templates/bell.html:72`. That file is not listed, and the design doesn't say whether the new button reuses the template.
  - Row 10 uses shorthand such as `product/decision-log.html` and `assets/toc.js`, which are not repository-relative paths.
- Recommendation: List every test file with the TCs it holds. Name any template, `app.js` or `app.css` file touched, or state that they are unchanged. Write all paths in full.

### A pasted reference with different letter case creates a second card - Severity: Major
- Affected scope: §5.1
- Finding: §5.1 builds the row from the pasted owner and repository.
  - `productOwns` matches case-insensitively (`dashboard/prflow.go:496`), so `Acme/API#5` is accepted for `acme/api`.
  - `PREvent.Key` keeps the case (`dashboard/braintown_consumer.go:132`), and `taskByDedupKeyInLocked` compares exactly (`dashboard/api_cards.go:33`).
  - A later delivery in the forge's own case would therefore not find the card, and would plan and post a second review.
- Recommendation: Say which spelling is canonical, such as the forge's `Base.Repo.FullName` or the product's entry, and apply it before `handle`. Add a mixed-case test to TC-1279.

### Review again silently finishes a secret-held card - Severity: Major
- Affected scope: Terms ("held"), §5.2 step 3
- Finding: "Held" means `REVIEW` plus `pr-review:needs-manual`. `HoldReview` sets that same label when the reply contained a secret (`dashboard/prflow.go:1070`). The code says such a card is "never finished by a merge" (`dashboard/prflow.go:1022`). Step 3 would move it to `DONE` and overwrite the `secret-held` reason. No review was posted for that round, so the "already reviewed this commit" check would not stop it either.
- Recommendation: Decide explicitly whether to refuse a card whose `BlockReason` is `RuleSecretHeld` (with an exact message) or allow it and say why. Test the chosen behaviour.

### A failed context fetch still starts the review - Severity: Major
- Affected scope: §5.2, "The handler then calls `fetchContextKey` … and `startReview`"
- Finding: `fetchContextKey` returns false when the diff can't be read (`dashboard/prflow.go:898`), and the design doesn't say what happens then. Only an unattended start is documented to wait for context (`dashboard/prflow.go:988`). Without it, the packet tells the reviewer to answer `severity: none` (`dashboard/prreview.go:505`). GAOS could then post an empty review on the new commit, and the next click would answer "already reviewed this commit".
- Recommendation: On false, do not call `startReview`. Leave the card planned for `warmContexts`, and specify the toast text and a test.

### The GitLab premise is wrong - Severity: Major
- Affected scope: §5.2, "On GitLab, whose client lists no reviews"
- Finding: `glClient.pullReviews` exists and returns notes as reviews with no `CommitID` (`dashboard/gitlab.go:939`). `*forges` routes to it (`dashboard/forge.go:506`). An implementer who detects GitLab by a missing `reviewLister` would never reach the 422. The empty commit would never equal the head, so a duplicate review would be allowed.
- Recommendation: Correct the premise. State that the branch is chosen by `forgeOf(owner, repo) == forgeGitLab`, before any review is read.

### The drawer link to the latest round has no mechanism - Severity: Major
- Affected scope: §5.2, "The drawer's card link goes to the latest round"
- Finding: The link comes from `PullRequest.TaskID` (`dashboard/prview.go:335`). `upsertPullRequestLocked` fills `TaskID` only when it is empty (`dashboard/pullrequests.go:167`), so it stays on round 1. The design doesn't say whether the store updates the row or the view works out the latest card.
- Recommendation: Choose one. If the view derives it, name the function and say whether the list's Task column changes too. Add an assertion to TC-1280.

### The new controls and their success responses are not specified - Severity: Major
- Affected scope: §5.1, §5.2, §7 row 8
- Finding: Only the refusals are defined. Three things are open:
  - What each route returns on success. *Review now* depends on a `view` field and `HX-Trigger: prs-changed` (`dashboard/reviewnow.go:209`).
  - Whether *Review again* is hidden or shown disabled with a reason when the viewer is not an admin or the switch is off. "Offered when … hold" suggests hidden, but *Review now* shows it disabled.
  - The new form's field label and hint, and whether it shows while the switch is off or in a replay.
- Recommendation: Give the markup contract, the success toast and trigger, and a state table for both controls. Add a rendering assertion.

### The backtest's turn configuration is undecided - Severity: Major
- Affected scope: §6, `-send`
- Finding:
  - `AIMClient` with a nil `Switch` sends nothing (`dashboard/aimanager.go:83`). The backtest builds no store, so it must set the switch itself, and the design doesn't say so.
  - Production can choose the provider and model from an AI profile chain through the router (`dashboard/adapter_aimanager.go:248`). The backtest has no such source. "The gateway variables the dashboard reads" doesn't settle provider, model, fallback, workspace, poll timeout or the `EgressPolicy` and `Target` given to `Screen`.
  - The claim that only the workspace differs from production is therefore unsupported.
  - `Fetch` also sets `Stack` and calls `screenPolicies` (`dashboard/codingpolicy.go:234`). The backtest's catalog loading doesn't mention either.
- Recommendation: Specify the exact `ChatRequest` fields, the switch setting, the timeouts, the screening inputs and the catalog normalisation. Print the provider and model in the report.

### The backtest's pass rule can be read several ways - Severity: Major
- Affected scope: §6, exit code
- Finding: With `-repeat 3`, "an expected finding is missed" could mean missed in any run, in most runs or in all of them. A run without `-send` and with no replies yet could exit 0, or exit 1 because everything is missed. The 90% could be per case or overall. One `-catalog` also serves cases whose `role` may need different catalogs.
- Recommendation: Define the rule per repeat, the denominator, the zero-reply result and the behaviour when role and catalog don't match. Assert each in TC-1282.

### The contract change has no test - Severity: Major
- Affected scope: §3, §8
- Finding: No case from TC-1271 to TC-1283 checks that the three rules appear in both languages and all three catalog kinds, or that they are absent without a policy part. The Indonesian wording isn't given, although it is prompt text the implementer must copy.
- Recommendation: Write out the Indonesian text and its insertion point in `prReviewContractWith`. Add a case, then update the case and test totals.

### Governing BRD rules are not in the change list - Severity: Major
- Affected scope: §7 row 10
- Finding: BR-56 covers an admin's start only for "a pull request with no review card" (`pustaka/docs/product/brd.html:1308`). BR-77 describes only starting a dropped review by hand (`:1323`). *Review again* goes beyond both, but `brd.html` is not listed.
- Recommendation: Add `pustaka/docs/product/brd.html` with the exact amendments, and state in D-146 which decisions and rules it amends.

### Anchor and hunk grammar leave common forms open - Severity: Major
- Affected scope: §4.1, §4.2 step 2
- Finding:
  - Backticks are allowed around the path only, so `` `path.go:88` `` with the line inside the backticks is undefined.
  - The header is given only as `@@ -a,b +c,d @@`. Git omits the count for a one-line range (`@@ -1 +1 @@`), and a strict parser would call that malformed and drop the rest of the file.
- Recommendation: Give both regular expressions, and add these two forms to TC-1273 and TC-1274.

### "GAOS reviews once" becomes false - Severity: Nit
- Affected scope: §5.2, `prChangesLine`
- Finding: The posted text begins "GAOS reviews once." (`dashboard/prreview.go:590`). The design keeps the line while adding a second review.
- Recommendation: Give the replacement sentence, or state that the wording stays on purpose.

### The Arcade wrapper pattern drops the refusal - Severity: Nit
- Affected scope: §5.2, `PlanReviewAgain`
- Finding: `ArcadeStore.PlanReReview` returns an empty `Result` (`dashboard/prrevision.go:474`). Copying it would lose `Result.Skipped`, which the handler needs. The choice between `mutate` and `mutateDurable` is also unstated.
- Recommendation: State that the Arcade method returns the `Result`, name the mutation helper, and have the `storeContract` row assert `Skipped`.

### A full page of reviews is not handled - Severity: Nit
- Affected scope: §5.2, last check
- Finding: `pullReviews` reads one page of 100, and the file's own rule is that callers refuse a full page as possibly truncated (`dashboard/github_reviews.go:12`). Here a missing marker means "may run".
- Recommendation: State the answer when `len(revs) >= ghListMax`.

### Small inconsistencies in the numbers and limits - Severity: Nit
- Affected scope: §1, §2
- Finding: The backend catalog has 47 rules in §1 and 48 policies in §2. It is also unclear whether "at most 120 bytes" and "240 bytes" include the `...` suffix, which today is added after the cut.
- Recommendation: Reconcile the two counts and state how the suffix is counted.

**Solid:**
- D-146, v0.106.0 and TC-1271 are the correct next values.
- The totals (1,274 cases; 1,083 and 1,108 Go tests) follow from the current registers.
- The single fallback after a 422 is fully decided.
- The alternatives and non-goals are real.

Counts: B=0 M=13 N=4
