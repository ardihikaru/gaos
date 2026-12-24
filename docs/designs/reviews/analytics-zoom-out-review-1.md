# Analytics: scope review, round 1 (2026-12-24)

Reviewed: `docs/designs/analytics.md`, revision 1.

I reviewed `docs/designs/analytics.md` against the code. The core is sound: one small row per review, written by the existing hook, with the expensive reply read done once. Most of the code references I opened match. The problems are in the counting rules, one missed reuse, and some parts nobody asked for. Code paths below are relative to ``.

### A clean review's checklist can be counted as violations - Severity: Major
- Affected scope: §3 "Parsing" (line 55), against §2 (line 26)
- Simplicity rationale: §3 turns a severity of `none` into `medium`. It skips an item in a `none` review only when the item has "neither a severity nor `none`". Read literally, `1. [GO-101] checked (none)` in a clean review becomes a medium violation. The existing rule skips both cases, `sev == "" || sev == "none"` (`dashboard/policygap.go:180`). For kept items, `sortReview` maps `none` to `low` and a missing severity to the policy's own (`policygap.go:194-200`), so the new rule also disagrees with the review that was posted.
- Recommendation: State the existing rule: in a review of severity `none`, skip an item whose severity is empty or `none`. Test the literal `(none)` case.

### `findingCitation(item, nil)` can pick a different code than the posted review - Severity: Major
- Affected scope: §3 "Parsing" (line 55), "New reviews" (line 53)
- Simplicity rationale: With `nil`, no policy code counts as known. The function then returns the first `GENERAL`, `PP-n` or `PROMPT-INJECTION` in the head before any `GO-` code (`dashboard/policygap.go:129-141`). A posted finding that cites `[GO-101]` and then mentions `[PP-3]` was kept as GO-101, but the tally reads PP-3 and drops it. An invented code placed before a real one is also tallied instead of the real one. The catalog is already in scope in `afterRun` as `facts.IDs` (`dashboard/prreview.go:846-857`).
- Recommendation: Pass `known` to `tallyFindings`: `facts.IDs` for new reviews. For old ones, take the first code in the head that matches `policyNumberRe`.

### "Reviewed pull requests" has no defined date - Severity: Major
- Affected scope: §5 item 1 (four figures) and item 3 ("N reviews"), §2
- Simplicity rationale: A violation is dated by its earliest review, but the document never dates a reviewed pull request. Take one first reviewed in the last period and re-reviewed in this one. If any review in the window counts, it enters the denominator while its old violations stay in the earlier period, so the share looks better than it is. If only the first review counts, a new violation found by a re-review has no matching pull request. Two engineers would ship different percentages. It is also unsaid whether `Unread` rows, whose findings are unknown, are in the denominator.
- Recommendation: Define one rule for both sides, for example: a pull request belongs to the bucket of its first readable review, and the ratio uses only that cohort's violations. Exclude `Unread` rows from the denominator. Or drop the two ratio figures, which the operator did not ask for.

### Titles get a third policy cache, with its source undecided - Severity: Major
- Affected scope: §5 "Titles come from the policy catalogs" (line 98), §6 `main.go` row
- Simplicity rationale: The design adds a map with a 10-minute age and its own background read. `policyNumbers.index` already keeps titles by code, including retired policies, for an hour. It shares one read between callers and returns the last good index when its wait ends (`dashboard/policynumber.go:51-70, 446-491`). It is already on the server (`dashboard/main.go:481`). The catalog client is a second existing cache of 5 minutes (`dashboard/codingpolicy.go:29`), but it is keyed by kind and repository (`codingpolicy.go:249-265`). The design does not say which repository's catalog supplies a title.
- Recommendation: Call `s.policyNumbers.index(ctx, kind, false, 0)` for each kind and show the bare code when there is no entry. State that titles then need `GAOS_POLICY_REPOS`. If that is not acceptable, say why and name the repository passed to `Catalog`.

### Review findings outlive a prune without being disclosed - Severity: Major
- Affected scope: §3 (storage), §9, §10
- Simplicity rationale: BR-41 lets an operator prune a conversation and requires a certificate of what survives. That list is fixed in code and asserted by TC-483 (`dashboard/conversation.go:87-98`), and the prune form repeats it (`:103-107`). The new row keeps policy codes, file paths and the author's login taken from the emptied reply. The design never mentions this, so both the certificate and the form would be incomplete.
- Recommendation: Add the tally to `pruneKept`, `pruneFormText` and TC-483, and list `conversation.go` in §6. Or delete the row's findings on prune.

### Old reviews also count findings that were never posted - Severity: Major
- Affected scope: §2 (line 21), §3 "Old reviews", §9 (line 143)
- Simplicity rationale: §2 counts only what reached the forge. The backfill parses the raw reply, which still holds everything `sortReview` removed. §9 admits this only for "a serious finding with an invented code". Low and medium findings with an uncovered code were also dropped before posting (`dashboard/policygap.go:183-190`), and they would be counted too. History and new data would follow different rules on one time axis, and the period comparison would show that as a trend.
- Recommendation: Filter old codes against the published index above, which includes retired policies. If no index is available, state on the page that older periods may be overstated, and correct §9 to cover all severities.

### Severity is stored, merged and tested, but never shown - Severity: Nit
- Affected scope: §2 (line 24), `TallyFinding.Severity`, §3 "Parsing", §7
- Simplicity rationale: No figure, chart, table or filter in §5 uses severity, and the operator did not ask for it. It still costs a field, a defaulting rule that is currently wrong, a "worst severity" merge rule and tests.
- Recommendation: Remove it, keeping `headSeverity` only for the clean-review skip. If it is kept for later because replies can be pruned, say so and drop the merge rule until something displays it.

### The `gaosOpened` check adds nothing - Severity: Nit
- Affected scope: §4, `Auto` (line 72)
- Simplicity rationale: `gaosOpened` is true only when the head branch equals a recorded branch that starts with `gaos/fix-` (`dashboard/prrevision.go:175-185`, `githubwrite.go:146`). The next condition, "the head branch starts with `gaos/`", already covers every such case. The extra check needs a `FixPR` read and a `ghPR`, while the backfill holds a stored `PullRequest`.
- Recommendation: Define `Auto` as: head branch starts with `gaos/`, or login ends with `[bot]`.

### The tooltip script duplicates the page - Severity: Nit
- Affected scope: §5 "Tooltip", "Form"; §6 `static/analytics.js`, `page.html`
- Simplicity rationale: The design says everything in the tooltip "is also on the page or in its tables". A new script, a script tag and hover, focus and tap handling therefore add no information.
- Recommendation: Ship without the script. Add it if someone finds the page hard to read.

### Permanently unreadable authors can use up the backfill's limit - Severity: Nit
- Affected scope: §3 "Old reviews", step 3 and line 64
- Simplicity rationale: Rows without an author are retried at every start within the same limit of 300, with no order given. Pull requests in a deleted or inaccessible repository fail every time, so they repeat calls forever and can crowd out ones that would succeed.
- Recommendation: Process cards without a row first. Treat a 404 as final, and retry only temporary failures.

Counts: B=0 M=6 N=4
