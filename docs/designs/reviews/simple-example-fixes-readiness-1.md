ISOLATION: NO

# Readiness review: `simple-example-fixes.md`, revision 1

**Paraphrase:** With a coding policy catalog attached, GAOS adds three prompt rules in both languages. The example fix must obey the catalog and stay small, the reviewer must simplify the fix or drop a harmless finding, and it must not guess text cut at `...`. One Go test checks that the text is present. A backtest run outside GAOS measures whether the reviewer obeys.

**Checked and solid:**
- The cited lines in `prreview.go`, `codingpolicy.go` and `codingpolicy_test.go` match the code.
- D-161, TC-1435 and v0.121.0 are free, and every count goes up by one correctly.
- The insertion point is exact, and the block passes the "no `GO-`" test.
- Alternatives and non-goals are listed.

**Limit of this review:** some long BRD and open-question lines were cut in my search output. I did not check BRD rule wording in full.

### The cut-text rule can suppress valid findings - Severity: Major
- Affected scope: §2, third rule (lines 37 and 48); §1 cause 2
- Finding: "Never guess the missing part and never base a finding on it" is ambiguous. "It" can mean the missing part or the whole cut field, and the Indonesian "padanya" has the same problem. On the second reading, the reviewer stops citing any policy whose rule is cut.
  - Cuts are also more common than §1 says. The rule limit is 700 bytes only at the richer tiers. It is 420 at the compact tier and 200 at rule-only (`dashboard/codingpolicy.go:397-399`, `:439-445`).
  - `Expected Fix` is cut at 360 bytes and `Look for` at 240.
  - §5 says the backend catalog nearly fills its cap, so the lower tiers matter.
- Recommendation: Write "The part you can read still applies and can be cited; never base a finding on what the missing part might say", with the same meaning in Indonesian. List all the limits in §1. Add a backtest expectation that cites a policy whose rule is cut.

### The "Real names" rule makes the reviewer state something it cannot know - Severity: Major
- Affected scope: §2, sub-rule "Real names" (lines 35 and 46)
- Finding: A function that is neither in the diff nor in the catalog may still exist in the repository. The rule tells the reviewer to say it "has to be created", which can be false and can lead to a duplicate helper.
  - The allowed list also omits third-party packages the project already uses. Frontend and automation fixes depend on them: the contract's own automation example calls Playwright's `expect(page.getByRole(...))` (`dashboard/prreview.go:196`).
- Recommendation: Allow libraries that the changed file imports or the diff shows. For anything else, have the reviewer say that the function is not visible in the diff, and must be checked for or created. Update both languages.

### The backtest has no decidable pass condition or place in the sequence - Severity: Major
- Affected scope: §3, second paragraph; §6
- Finding: The document does not say whether the backtest must pass before merge, before deploy, or at all. It also leaves out the number of replies per case, the language, and what happens on a failure.
  - "The operator reads the example fixes for simplicity" has no criterion.
  - The tool cannot forbid "the display-label finding" as such. `Forbid` is a list of policy ids applied to the whole reply (`dashboard/reviewbacktest.go:48`, `:285-288`). The same finding under another id only lands in `other`. If one of the three expected findings shares the forbidden id, the case can never pass.
  - The tool does not score the example fix, which is the defect being corrected.
- Recommendation: State the gate, the reply count, the language, the required exit code 0 and the action on failure. Name the forbidden ids generically and confirm that no expected finding uses them. Require a manual check of `other`. Give the operator a yes/no checklist: no added logging, branch, helper or unknown function.

### No verification commands, and the README version is missing from the change list - Severity: Major
- Affected scope: §3 and §4
- Finding: The plan gives no command or expected result for the code, the test or the records.
  - §4 lists `README.md` only for counts and puts the version only in `toc.js`. `deploy/check-workspace.sh:142-153` requires the README to say `Product version <semver>`, and `README.md:12` says 0.120.0. Following §4 literally makes that check fail.
  - "The changelog" is given without its path.
- Recommendation: Add the README version line and `pustaka/docs/changelog.html` to §4. State the exit condition: the `dashboard` Go tests pass, including TC-1435 and TC-1240, and `deploy/check-workspace.sh` reports no failure.

### The text of the published records is left to the implementer - Severity: Nit
- Affected scope: §4
- Finding: The D-161 entry, the `pr-agents.html` paragraph and the changelog line are named, but their content and position are not. Two engineers could publish different statements, for example about when a finding may be left out.
- Recommendation: Give the D-161 decision sentence and its known limit. Put the paragraph beside `#coding-policy` in `pr-agents.html`, and say what it must contain.

### The test does not protect the riskiest sentences - Severity: Nit
- Affected scope: §3, first paragraph
- Finding: The test checks only the first sentence of each rule and the opening words of each sub-rule. "Leave a finding out only when both are true" and "Always report a real bug" could be deleted and the test would still pass. §6 relies on both.
- Recommendation: Also assert those two sentences in both languages.

### The cut-text rule omits `Applies to` - Severity: Nit
- Affected scope: §2, third rule
- Finding: `Applies to` is also cut with `...`, at 120 bytes (`dashboard/codingpolicy.go:402`, `:435`). The contract tells the reviewer to select policies by that line, so a cut scope can hide a policy that applies.
- Recommendation: Add `Applies to` to the rule and say how to treat a cut scope, or list it as a known limit in §6.

Counts: B=0 M=4 N=3
