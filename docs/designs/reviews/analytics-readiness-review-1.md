# Analytics: readiness review, round 1 (2026-12-24)

Reviewed: `docs/designs/analytics.md`, revision 1.

The data model, the storage path and most of the code anchors I opened hold up. The review found no blocker. The main gaps are in the backfill's parsing rules, the period semantics, one missing file and the absence of phases.

### Clean-review rule in §3 contradicts §2 and the existing sorter - Severity: Major
- Affected scope: §3 "Parsing" (line 55), §2 "Not counted" (line 26)
- Finding: §3 turns a severity of `none` into `medium`. It skips an item in a clean review only when the item has "neither a severity nor `none`".
  - Read literally, an item tagged `(none)` in a `none` review is stored as a medium violation. §2 says checklist items of a clean review are not counted.
  - `sortReview` (`dashboard/policygap.go:180`) drops both the untagged and the `none`-tagged item. The reviewer contract offers `none` as an item tag (`dashboard/prreview.go:291`), so such items are likely.
  - In a non-clean review, `sortReview` maps `none` to `low` (`:198-199`) and a missing tag to the catalog's severity, then `medium` (`:194-197`). The design maps both to `medium`.
- Recommendation: State the rule as a table that matches `sortReview`:
  - Clean review with a tag of "" or `none`: skip.
  - Otherwise `none`: `low`.
  - Otherwise missing: `medium`. Say explicitly that the catalog severity is not used, or pass it in.
  - Add a test for each row.

### Backfill counts findings that were never posted - Severity: Major
- Affected scope: §2 (line 21), §3 "Old reviews" steps 2-3, §9 (line 143)
- Finding: §2 counts only reviews "that reached the forge". The live path parses the sorted `rv.Body`, but the backfill parses the stored raw reply.
  - Since D-152, `sortReview` removes every finding whose code is not in the catalog. High and critical ones become proposals, and low and medium ones are dropped (`dashboard/policygap.go:183-192`).
  - With `findingCitation(item, nil)` the backfill counts all of them when the code has a valid shape. A review posted as "No coding policy violation found" can therefore gain violations.
  - §9 admits this only for "a serious finding", but low and medium findings are affected too. The same review also gives different rows depending on whether the live save or the repair wrote it.
  - The design does not say which severity goes into `tallyFindings`: the reply's or the card's sorted label. It does not name `parsePRReview` or `stripMarkers` as the first step, and it does not say what a reply that fails to parse becomes.
- Recommendation: Specify the exact sequence: `parsePRReview`, `stripMarkers`, then `tallyFindings`. Use the card's severity label (`severityOf(t.Labels)`), and store no findings when that label is `none`. Say what happens on a parse error and when the reply row is missing. Either filter by the current catalog or correct §9 to cover every severity.

### Period membership of a pull request is undefined - Severity: Major
- Affected scope: §2 (line 23), §5 item 1 (line 92) and item 3 (line 94)
- Finding: A violation is dated by its earliest report. The design never dates a "reviewed pull request".
  - Take a pull request first reviewed in the previous period and re-reviewed in this one. It may count as reviewed now while its still-open violation counts only in the previous period.
  - Two engineers could date it by first review, by any review in the period, or by last review. "Share with a violation" and "violations per reviewed pull request" would then differ.
  - It is also open whether `Unread` reviews belong in the denominator. Counting them lowers the share with reviews nobody could read.
  - The comparison has no rule for a previous period of zero, or for one that starts before the first row.
- Recommendation: Define the date of a reviewed pull request, for example its earliest review. Define the numerator over the same set. Exclude pull requests with only `Unread` rows from the denominator and show their count separately. State what the change reads when the previous period is empty or incomplete.

### `schema_test.go` is missing from the change list - Severity: Major
- Affected scope: §6 "tests" row (line 122), §7 "Done means" (line 129)
- Finding: `dashboard/schema_test.go:49` pins `wantVertexTypes = 37`. The new `ReviewTally` vertex makes it 38, so `TestSchemaDeclaresTheDocumentedTypeCounts` fails and the design's own exit condition cannot be met. If §6 is used as a write allowlist, the implementer may not touch the file.
- Recommendation: Add `dashboard/schema_test.go` with the change 37 to 38 and the comment line for D-163.

### No phases, no order and no intermediate exit conditions - Severity: Major
- Affected scope: §6, §7
- Finding: The plan is one flat file table with one final "Done means". It spans a schema, a store interface, a hook in the review path, a background backfill, an aggregation, a page and the registers.
  - No dependency is stated, for example that the store must exist before the hook, or the parser before the backfill.
  - No point is named at which the tree must build and pass.
- Recommendation: Add ordered phases, each with files and a command with its expected result. For example:
  1. Schema, types, store and conformance case.
  2. Parser and the save after a post.
  3. `Replies` and the backfill.
  4. Aggregation.
  5. View, template, CSS and script.
  6. Registers and version.

### Several specified behaviours have no check - Severity: Major
- Affected scope: §7 (line 127) against §3, §4 and §5
- Finding: These behaviours have no test line:
  - `Replies` refuses more than 25 ids.
  - The load pages by 500.
  - `readOnly` refuses the save.
  - At most 300 forge reads happen per start, and rows without an author are retried.
  - `Auto` is classified by its three conditions.
  - `noStoreView` covers the page.
  - A page view never waits for the catalog, and a missing title falls back to the bare code.
  - Two products that give different names resolve by product order.
  - The heatmap steps and the 20-row limit are correct.
- Recommendation: Map each behaviour to a named test, or mark it as checked by hand with the expected result.

### Which catalogs supply the titles is not decided - Severity: Nit
- Affected scope: §5 "Titles" (line 98), §6 `dashboard/main.go` row
- Finding: `Catalog(ctx, kind, owner, repo)` is read per kind and per repository (`dashboard/codingpolicy.go:249`). The design does not say which pairs the background read requests, or which title wins when two repositories differ. It also does not say whether a failed read resets the 10-minute clock. If it does not, every page view during an outage starts another read.
- Recommendation: Name the pairs, for example the code prefix's kind for each repository that has rows. Name the tie rule, and make a failed attempt count for the 10 minutes.

### Author retries can starve - Severity: Nit
- Affected scope: §3 lines 61 and 64
- Finding: Rows with findings and no author are retried at every start inside the shared limit of 300, with no order and no end. Pull requests that can never be read use up the budget each time, and with 300 of them no other row gets an author.
- Recommendation: Read cards without a row first, then authorless rows newest first. Stop retrying after a definite "not found".

### Test case ids and counts are not stated - Severity: Nit
- Affected scope: line 4, §6 "records" row, §7
- Finding: The design claims "TC-1438 and up" with no last id and no mapping from id to test. `deploy/check-workspace.sh` pins the Go test count (1255), the case count (1,428) and the decision count (161). `docs/designs/README.md` rule 4 asks for the arithmetic to be written down. TC-1438 and D-163 are the right next values.
- Recommendation: List the ids one per test, and write the resulting three counts.

### Record files are given as descriptions, not paths - Severity: Nit
- Affected scope: §6 "records" row (line 123)
- Finding: "The decision log", "the register and its counts", "the changelog", `toc.js` and `toc/product.js` are not repository-relative paths, so they cannot serve as an allowlist.
- Recommendation: Write them out:
  - `pustaka/docs/product/decision-log.html`
  - `pustaka/docs/product/qa-test-plan.html`
  - `pustaka/docs/changelog.html`
  - `pustaka/docs/assets/toc.js`
  - `pustaka/docs/assets/toc/product.js`

Counts: B=0 M=6 N=4
