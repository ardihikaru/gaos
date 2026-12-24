I checked the document's `file:line` anchors against the code, and they hold.

One of my repository-wide searches returned matching tokens (test-case ids and counts) from `.claude/rules/qa-test-plan.md`. I did not open any file under `.claude/`.

## What this proposes

- **Contract text:** three rules are added to the pull-request reviewer's contract, in English and Indonesian, for all three catalog kinds. They appear only when a policy catalog is attached.
  - The example fix must itself obey the catalog, KISS and SOLID. It must be the smallest change, stay in the same layer, and call only real functions.
  - The reviewer checks and simplifies the fix. It drops a finding only when every correct fix is more complex than the problem and the problem is harmless.
  - A catalog field ending in `...` is a cut, and the reviewer must not guess the rest.
- **English evidence rule:** it will ask for "the smallest correct fix".
- **Test and measurement:** one Go test (TC-1435) proves the text is present. A paid, operator-approved backtest measures whether the reviewer obeys.
- **Records:** the registers, counts, D-161, changelog and version move in the same commit.

## How the existing system works, per this document

- GAOS puts a policy catalog and a contract in the reviewer's packet. Each finding then needs a policy id, a reference and an example fix.
- The contract holds the pull request to the catalog, but not the example fix.
- Rules are cut at 700 bytes with `...`, and nothing explains the mark.
- `review-backtest` writes production prompts and scores saved replies without calling a model.

## Findings

### The backtest forbids a finding that the new contract still allows - Severity: Major
- Affected scope: section 2 (second rule), section 3 (second paragraph), section 1 (fourth cause)
- Finding: Section 3 makes the display-label finding "forbidden". The new rule drops a finding only when every correct fix is more complex than the problem and the problem is harmless. A plain nil check is a short correct fix for an unchecked nullable label, so the first condition appears to fail and the reviewer may still report it. What would remove the finding is the policy text change, which section 1 places in other repositories. The document does not say whether that change has landed, or which catalog version the backtest uses. A pass or fail therefore cannot be attributed to this change.
- Recommendation: Say which outcome this change must produce: no finding, or a finding with a simple fix. If it is no finding, name the policy change as a prerequisite and state the catalog version. Run the old and new contracts against the same catalog.

### "Always report a real bug" conflicts with the catalog-only rule - Severity: Major
- Affected scope: section 2, second rule (English and Indonesian)
- Finding: The contract already says to report a finding only when a catalog policy is broken, with one exception: a high or critical bug cited as `[GENERAL]` (`dashboard/prreview.go:292-293`). BR-80 and D-152 set the same limit. The new sentence, "Always report a real bug, however long its fix is", has no such limit. A reviewer can read it as an order to report medium or low bugs that no policy covers. It might then cite a policy that does not fit, or use `[GENERAL]` where that is forbidden.
- Recommendation: Limit the sentence to the length question, for example: "The length of a fix is never a reason to leave out a real bug that the rules above let you report." Change the Indonesian text to match.

### "Never base a finding on it" has two readings - Severity: Major
- Affected scope: section 2, third rule (English and Indonesian)
- Finding: "It" can mean the missing part or the whole cut field. On the second reading, the reviewer stops reporting violations of every policy whose rule is cut, even when the visible text is clearly broken. The Indonesian "padanya" is equally ambiguous. Section 6 does not list this loss of real findings as a risk.
- Recommendation: Write "The part you can read still applies. Never guess the missing part, and never base a finding on what it might say." Change the Indonesian text to match.

### The backtest key cannot target one finding - Severity: Major
- Affected scope: section 3, second paragraph
- Finding: `Forbid` is a list of policy ids with no path or line (`dashboard/reviewbacktest.go:48`, `:286`). It fails every finding that cites that id anywhere in the pull request. If one of the three expected findings cites the same policy, the case can never pass. If the reviewer reports the label under another policy id, the finding lands in `Other`, which does not fail the run (`:73`, `:317`). The document presents the key as if it named the finding itself.
- Recommendation: State that the forbidden id is not used by any expected finding, and that a person checks `Other` for the label's line. Also state how many replies are run per case and what result accepts or rejects the change.

### The description of the cut is incomplete - Severity: Nit
- Affected scope: section 1, cause 2; section 5, last alternative
- Finding: 700 bytes is the limit only at the richer detail tiers. A rule is cut at 420 or 200 bytes at the leaner ones (`dashboard/codingpolicy.go:397-399`, `:439-445`). `Applies to` (`:435`) and `Example` (`:462`) are also cut with `...`, but the new rule names only three fields. A cut `Applies to` could make a reviewer think a policy does not cover a file.
- Recommendation: Mention the leaner limits. Add `Applies to` and `Example` to the rule, or say why they are left out.

### The new rules do not say how they apply to `[GENERAL]` findings - Severity: Nit
- Affected scope: section 2, first rule
- Finding: "Satisfies the policy you cite" and "only what the cited policy needs" assume a cited policy. A `[GENERAL]` or `[PP-n]` finding also carries an example fix but cites no catalog policy.
- Recommendation: Add a few words, such as "or, for a `[GENERAL]` finding, what the bug needs".

### The test does not cover the clauses that protect real findings - Severity: Nit
- Affected scope: section 3, first paragraph
- Finding: The test checks only the first sentence of each rule and the opening words of each sub-rule. The two-condition limit and the "real bug" sentence, which section 6 relies on, could be deleted from either language with the test still green.
- Recommendation: Assert those two sentences in both languages as well.

### Some evidence is not labelled as unverifiable - Severity: Nit
- Affected scope: section 1 (the incident, and cause 3); section 5 ("all but about 650 of its 49,152 bytes")
- Finding: These facts come from a private pull request and catalog, so nobody can check them from the repository. `docs/designs/README.md` rule 2 requires a claim with no anchor to be labelled as an assumption. Section 3 explains the privacy reason, but only for the backtest case.
- Recommendation: Say in section 1 that these are the operator's private observations and cannot be anchored.

Sections 4 and 7 are clear. The counts I could check match the current registers.

Counts: B=0 M=4 N=4
