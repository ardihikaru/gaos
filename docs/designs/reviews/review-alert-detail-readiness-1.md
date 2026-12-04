<!-- Round 1, 2026-12-04. Lens: readiness. Target: docs/designs/review-alert-detail.md (rev 1). Verbatim reviewer output. -->

# Readiness review: `review-alert-detail.md` (Tech Lead lens)

The design is not ready to implement: I found no blockers but six major issues and seven nits. The main gaps are that it has no complete file list, no phases or verification commands, and it leaves two published docs pages saying the opposite of what it builds. One of its test edits also rests on a wrong premise, and the parser's budget rule and drop rule are partly undecided.

Most code claims check out against the repository:
- **Wiring:** `afterRun` at `prreview.go:381`, the high branch at `:482-487`, the held path at `:410`, the `prReviewer` struct at `:283`, and `main.go:596` are all correct.
- **Routing:** `destFor` at `notify.go:206`, `route` at `:234`, `Find`, `notifyOnWants` and `DefaultRecipient` in `contacts.go`, and the quiet and bell-only kinds at `contacts.go:105-121` are all correct.
- **Cap:** `waMaxText` at `wa.go:49` and `trimLines` at `wa.go:416` are correct. §3.3's arithmetic holds: `trimLines` counts runes without the newlines, so head plus detail within the budget stays within 3500.
- **Identifiers:** D-130 is the next free decision (D-129 is the last row) and TC-1073 is the next free test case (TC-1072 is the last).

---

### No explicit file list, and the version bump points at a commit instead of paths - Severity: Major
- Affected scope: §3 (file names are spread across headings), §3.6 "wherever v0.87.0 was bumped in commit `2c10751`", §4
- Finding: There is no single list of repository-relative paths to create or modify, so no write allowlist can be enforced. The version bump points at git history, not at files. In the tree, `v0.87.0` appears in `README.md`, `pustaka/docs/changelog.html`, `pustaka/docs/assets/toc.js`, `pustaka/docs/integrations/pr-agents.html` and `pustaka/docs/integrations/task-tracker.html`. Whether each one is a bump site or just a historical mention cannot be told from the design. The changelog entry D-130 needs is not mentioned at all.
- Recommendation: Add a "Files" table that lists every path once with its action. For example: `dashboard/prreview.go` M, `dashboard/notify.go` M, `dashboard/wa.go` M, `dashboard/main.go` M, `dashboard/contacts.go` M, the four test files M, `pustaka/docs/product/{decision-log,brd,qa-test-plan}.html` M, `pustaka/docs/changelog.html` M, and every version file by name.

### Two published docs pages would contradict the change and are not in the change list - Severity: Major
- Affected scope: §3.6, §6 Non-goals
- Finding: Published pages state the rules this design reverses, and none of them is edited:
  - `pustaka/docs/integrations/pr-agents.html:309-313` says a review finding sends "one line and its links… The findings stay on the card; no code is pasted into a chat".
  - Its routing table at `:375-391` says a review line goes to the PR author and that the default recipient gets only personless lines.
  - Its "line and its links" section at `:346-349` says a line is "one line of text followed by at most three link lines".
  - `pustaka/docs/integrations/overview.html:195-198` says a review finding sends one line "never code and never the findings".

  After this change all of these would be false. README rule 3 requires the change list to be complete.
- Recommendation: Add both pages to the change list with the exact edits: a new row or paragraph for `review:high` and `review:critical` going to `*` with findings, an exception note in the line-shape section, and a fix to the overview sentence. Have D-130's trace column link the `pr-agents.html` anchor.

### No phases, no exit conditions, no verification commands - Severity: Major
- Affected scope: whole document; §3.1 to §3.6, §4
- Finding: The work is not broken into phases. No change has a command and an expected result. The rough order is clear (`sendMax` first, then the parser, then `NotifyDesignated`, then the wiring, then the registers), but it is not written down. Nothing says that `go test ./...` in `dashboard/` and `pustaka check ./docs` (the deploy gate, `qa-test-plan.html:64`) must pass, or after which step. The `contacts.go` help-text change (§3.5) and the header comment (§3.6) have no check at all.
- Recommendation: Define phases, each with an exit command. For example:
  1. P1 `wa.go` `sendMax`: `go test ./dashboard -run 'Send|Trim'` still passes, and every existing caller is unchanged.
  2. P2 parser plus `TestReviewAlertFindings`.
  3. P3 `NotifyDesignated` plus its notify and bell tests.
  4. P4 wiring plus the edited tests; then `go test ./...` passes.
  5. P5 registers, docs and version; `pustaka check ./docs` passes.

  Name a check, or state "none, reviewed by eye", for the help text.

### One edited test does not check what the design says it checks - Severity: Major
- Affected scope: §4 table, row `TestAHighFindingIsPostedAndHandedToAPerson (edit)`; §4 "2 edited rows"
- Finding: The design says "the notification it checks moves from `notify` to `alert`". At `dashboard/prreview_test.go:126-134` the test builds a `prReviewer` with no `notify` and checks only the status and label. Its register entry, TC-556 (`qa-test-plan.html:4545`), lists only `status %s labels %v; want REVIEW and needs-manual`. So nothing moves. The edit is either unnecessary or a new assertion the design does not spell out, and the "2 edited rows" count does not follow from it. The real edit is in `TestHeldAndHighReviewsSendOneLine` (`notices_test.go:104-129`), which does set `notify` and expects `review:high`.
- Recommendation: Either drop this test from the edit list (then it is 1 edited row, TC row of `notices_test.go` at `qa-test-plan.html:889` and `:4841`), or state the exact assertion to add, such as "one `alert` call, kind `review:critical`", and the new failure message for TC-556.

### The parser's budget rule leaves two choices open - Severity: Major
- Affected scope: §3.1 step 6, §3.3 last bullet
- Finding: Two engineers would build this differently in two places:
  - **The "more" line:** it is not stated whether the `… and <k> more on the pull request` line counts against `budget`. If it does not, the kept items plus this line can exceed the budget, and `trimLines` cuts the line in the middle. That breaks the claim that "the trim … never cuts a finding" and could fail the boundary case in `TestReviewAlertFindings`.
  - **An oversized first item:** it is clipped to `budget-1` runes plus `…`. It is not stated whether a "… and k more" line then follows, which needs room the clip has already used, or whether the remaining items are dropped silently.

  `k` is also not defined. It could be the number of kept high or critical items left out, or all items left out.
- Recommendation: State it exactly. For example: reserve `len([]rune("… and 99 more on the pull request"))+1` runes before adding items. `k` is the number of kept high or critical items not included. When the first item is clipped, the reserved line follows it if `k>0`. Add a table row for the clipped-first-item-plus-more case.

### A high finding without a tag is dropped when other items carry tags - Severity: Major
- Affected scope: §3.1 steps 4 and 5; §7 Risks, third bullet
- Finding: Step 4 drops any item without a tag, because its rank is -1. The whole-body fallback in step 5 applies only when no item carries a tag. So in a body like `1. … (medium)` followed by `2. … [critical]`, item 2 is dropped and the alert reads `(the findings are on the pull request)`. The Risks section says "the parser misses the tags … The fallback sends the whole body … Nothing is lost". That is only true when no item has a tag. This is the very case the operator asked to prevent: a critical finding that does not reach the designated number.
- Recommendation: Decide the rule. Either (a) keep untagged items when the overall severity is high or worse, or (b) when no item ranks at least `high`, send the whole body instead of the fixed line. Then correct the Risks bullet and add a mixed-tag row to `TestReviewAlertFindings`.

### The Contacts page text is not given, and the `review:medium` text becomes false - Severity: Major
- Affected scope: §3.5
- Finding: The new `review:high` meaning is described but not quoted, so two engineers will write different strings. More important, `contacts.go:73` says `review:medium` means "The reviewer found a medium problem or worse." After this change, a `review:medium` contact no longer gets high or critical lines, as §3.5 itself says. That sentence stays and becomes wrong. A person contact's `review:high` box also no longer delivers anything, because no path sends `review:high` through `Notify` any more, yet the design keeps it in the vocabulary with no note saying it does nothing.
- Recommendation: Quote both new `Meaning` strings exactly, for example `review:medium` → "The reviewer found a medium problem. High and critical go to the default recipient (D-130)." State that the `review:high` box is kept but does nothing for a person contact. Add a check, such as an assertion in an existing contacts page test or a stated grep.

### §3.2 never says when the findings are extracted - Severity: Nit
- Affected scope: §3.2 steps 4-5 vs §3.4
- Finding: The ordered steps show `<detail>` going straight into the text. Only §3.4 says `NotifyDesignated` runs `reviewAlertFindings(detail, budget)`. Someone reading §3.2 alone would send the raw body.
- Recommendation: Add a step 4a: "`findings := reviewAlertFindings(detail, waMaxAlertText - runes(head))`", and use `<findings>` in the template.

### The matched tag must be lowercased before ranking - Severity: Nit
- Affected scope: §3.1 steps 3-4
- Finding: The tag is matched case-insensitively, but `prSeverityRank` (`prreview.go:29-36`) compares exactly, so `(HIGH)` ranks -1.
- Recommendation: Say "lowercase the captured tag before `prSeverityRank`" and add a `(High)` row to the table test.

### Two line anchors are off - Severity: Nit
- Affected scope: §3.4 "When this fires", §3.2 step 4
- Finding: The sweep's skip on `LabelPRReviewNeedsManual` is at `prreview.go:512`, not `:516`. The `text+" · card "+t.ID+n.cardLines(t)` send is at `notify.go:274`, not `:272`.
- Recommendation: Correct both anchors.

### The QA plan and decision-log entries are underspecified - Severity: Nit
- Affected scope: §3.6, §4 "Counts for the QA plan"
- Finding: There are three gaps:
  - The mapping from TC-1073…TC-1079 to the seven tests is implied by table order but never stated.
  - The QA plan has a prose section per case with failure messages (e.g. `qa-test-plan.html:5167-5168`) that the design does not mention.
  - Decision-log rows have a trace column (`decision-log.html:2196`, `:2202`), but the design does not say that D-130's row cites TC-1073…TC-1079, the docs anchor and `docs/designs/review-alert-detail.md`.
- Recommendation: Add a TC id column to the §4 table. Name the new `<h3>` section. Spell out the trace cell for D-130.

### The fallback to an all-products `*` contact is not stated - Severity: Nit
- Affected scope: §1 "default recipient", §3.2 step 3
- Finding: `ContactBook.Find` (`contacts.go:275-293`) falls back to a contact with no product set. So an all-products `*` receives every product's high and critical findings. This is existing behaviour, documented at `pr-agents.html:384`, but the design says "the product's default recipient" without mentioning it.
- Recommendation: State it, and decide whether it is intended for review text.

### Test placement and coverage - Severity: Nit
- Affected scope: §4 table
- Finding: There are three small issues:
  - `TestReviewAlertFindings` is placed in `notify_test.go`, but the function lives in `prreview.go`.
  - `TestAHighReviewNoLongerTellsTheAuthor` sets up an author contact, but at the `prReviewer` level `notify` and `alert` are fakes, so that contact has no effect.
  - No test covers the gates: the product is not covered by the group, or the `*` contact has an invalid stored destination.
- Recommendation: Move the parser test to `prreview_test.go`. Drop the inert contact setup or test it through a real notifier. Add the two gate cases to the group-fallback test.

### The BR-68 claim about who can read the findings has no anchor - Severity: Nit
- Affected scope: §3.2 step 1
- Finding: "every back-office account can read the same findings on the card" is the argument for keeping D-128's amendment ("a line never holds anything only its recipient may see", `brd.html:1313`). It cites no file and line showing the card shows the review body to every account.
- Recommendation: Anchor it to the card view that renders the reply or review body, or label it an assumption.

---

Counts: B=0 M=6 N=7
