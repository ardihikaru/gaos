# Zoom-out review: `simple-example-fixes.md`, revision 1

**Scope read:** the design, the rubric, `prreview.go`, `codingpolicy.go`, `codingpolicy_test.go`, `policygap.go`, `reviewbacktest.go`, and the decision-log entries D-148 and D-152. I located BR-80 in the BRD but could not read its text. I did not read the open-question register.

**Paraphrase:** The pull-request reviewer already holds the developer's code to the policy catalog. This change adds prompt text that holds the reviewer's own example fix to the same catalog. It also tells the reviewer when it may drop a finding and how to treat a rule that was cut.

### The "leave a finding out" rule is speculative and does not catch the motivating case - Severity: Major
- Affected scope: §2, English line 36 and Indonesian line 47; §6, second risk
- Simplicity rationale:
  - The problem in §1 is an over-built example fix. This sentence adds a second feature, which is permission to suppress a policy violation.
  - It also misses its own case. A nil check on a display label is a one-line fix, so "every correct fix is more complex than the problem" is false and the finding is still reported.
  - What stops that finding is the policy text, which §1 says is changed elsewhere.
  - The rule brings a new risk (§6), a vague test ("more complex than the problem") and an extra sentence to limit it ("Always report a real bug").
  - A dropped finding leaves no trace. D-152 has GAOS, "and not only the prompt", sort the findings.
- Recommendation: Delete the "Leave a finding out" and "Always report a real bug" sentences. Keep "simplify it when it does more than the policy needs". Leave the question of what counts as a violation to the catalog. If the operator wants suppression, make it a separate decision with its own reason.

### The backtest cannot show that this change is needed or that it works - Severity: Major
- Affected scope: §3, second paragraph; §6, first risk
- Simplicity rationale:
  - Cause 4, the policy text, is being fixed at the same time. The design does not say which catalog version the backtest uses, and it names no baseline run with today's contract. A pass could come entirely from the policy edit.
  - The scorer checks only policy ids, paths and lines (`dashboard/reviewbacktest.go:277-326`). `forbid` is a list of policy ids for the whole case (`:48`, `:285-289`). So the automatic result measures whether the finding is gone, not whether the fixes are simple, which is the goal of this design.
  - The design does not say whether the backtest must pass before release, how many replies are needed, or what happens if it fails.
- Recommendation:
  - Run the same cases and the same updated catalog against both the old and the new contract.
  - State the number of replies, and state whether the result gates the merge.
  - Write a short yes/no list for the operator's reading: any unrequired log, branch or helper; any unknown function.
  - Confirm that none of the three expected findings cites the forbidden id. If one does, the case can never pass.

### "Never base a finding on it" can switch off every cut policy - Severity: Major
- Affected scope: §2, line 37 and Indonesian line 48
- Simplicity rationale:
  - "It" can mean the missing part or the whole cut rule. On the second reading, the reviewer ignores every policy whose rule is cut.
  - That is not rare in a full catalog. The limit is 700 bytes at the rich tiers but 420 or 200 at the lower ones (`dashboard/codingpolicy.go:397-399`, `:439-445`), and §5 says the operator's catalog is almost full.
  - The list also leaves out `Applies to`, which is cut at 120 bytes with the same mark (`:402`, `:435`). The reviewer uses that field to decide which files a policy covers.
- Recommendation: Use one unambiguous sentence, for example: "A catalog field that ends in `...` is cut there: apply the part you can read, and never claim what the missing part says." This covers all the fields without a list.

### "Say that it has to be created" replaces one invention with another - Severity: Major
- Affected scope: §2, "Real names", line 35 and Indonesian line 46
- Simplicity rationale:
  - A function missing from both the diff and the catalog may still exist in the repository. The rule makes the reviewer state that it must be created.
  - A developer who follows that writes a duplicate helper, which is the kind of complexity this design wants to prevent.
  - The rule also has no place for a library the project already uses but the diff does not show.
- Recommendation: Say what the reviewer knows: "If the fix needs another one, say that you did not see it and that the developer must check whether it exists."

### The block says the same thing more than once - Severity: Nit
- Affected scope: §2, lines 32-36; §5
- Simplicity rationale:
  - "Follows KISS and SOLID" is then restated as "Smallest change" (KISS) and "Same layer" (the only part of SOLID that matters, by the design's own definition on line 11).
  - "Simplify it when it does more than the policy needs" repeats "Smallest change" again.
  - §5 does not consider a shorter version.
- Recommendation: Keep three rules (smallest change, same layer, real names) plus the sentence about cut fields. Drop the acronyms, or keep them only as labels. Add the shorter version to §5 as an alternative.

### The rules do not say what applies to a `[GENERAL]` finding - Severity: Nit
- Affected scope: §2, lines 32-33
- Simplicity rationale: "Satisfies the policy you cite" and "only what the cited policy needs" have no meaning for `[GENERAL]` or `[PP-n]`. Those findings cite no catalog policy but still carry an example fix (`dashboard/prreview.go:293-295`).
- Recommendation: Write "only what the finding needs". That covers both kinds without another rule.

### An existing test already has this exact shape - Severity: Nit
- Affected scope: §3, first paragraph; §4
- Simplicity rationale: `TestReviewContractAsksForScopeAndOneAnchor` (TC-1295, `dashboard/codingpolicy_test.go:616-632`) already loops over both languages and all three kinds. It checks that each sentence is present only when a catalog is attached. A new function would copy that loop, and the new case is what moves the test-case and Go-test counts in §4.
- Recommendation: Add the new sentences to the `want` table of TC-1295 and amend its register row. The "smallest correct fix" phrase fits the same table. If the register needs a separate case, say so and share the loop.

**Solid parts**
- The `prreview.go` and `codingpolicy.go` line references in §1 and §2 are correct.
- The difference between the English and Indonesian evidence rules is real, and the wording fix for it is the right size.
- The base counts I checked match the repository: 1,425 cases, 1,252 Go tests, 1,227 in `dashboard` and 159 decisions. One new test gives the stated targets.
- The estimate of about 1.3 KB is plausible. By hand I get roughly 1.0 KB for the English block, and the Indonesian one is longer.
- Rejecting a second AI turn and a refusal by length is well reasoned.

Counts: B=0 M=4 N=3
