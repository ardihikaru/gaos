# builders-follow-policy: review 2 (zoom-out)

# Zoom-out review: `builders-follow-policy.md`

I checked the cited code in the `gaos-builders-policy` tree. The root cause in section 1 for the unit-test builder is accurate: no source, no policy, no contract, and nobody reads the reply. Reusing the forge writer and the draft-only output are sound. Line references below are under `<worktree>/dashboard/`.

### The packet budget exceeds the gateway's request limit - Severity: Blocker
- Affected scope: 2.1 step 7, 2.2
- Simplicity rationale: The design's own maximums do not fit.
  - `github.go:510-512` caps the diff at 144 KiB because ai-manager refuses a request body over 256 KiB. It says the policy, description and contracts need the rest.
  - This packet holds the diff (144 KiB), sources (96 KiB) and the policy (48 KiB, `codingpolicy.go:32`). That is 288 KiB before the description, the contract, JSON escaping and up to 3 existing test files, which have no byte cap.
  - D-164 records the result: a 413 ends the card FAILED with `request-too-large`. The largest merges would always fail.
- Recommendation: State one total budget, measured as JSON sends it, and show the arithmetic. The simplest cut is to send only the patches of the at most 6 chosen sources, not the whole pull request's diff. Then cap sources and existing tests together within what remains.

### The automation "lock" does not lock the script builder - Severity: Blocker
- Affected scope: section 1 (last paragraph), 3 "The lock", 5 (second risk)
- Simplicity rationale: The premise is wrong for half of the problem.
  - Section 1 says both paths take the repository from `AutomationRepos[0]`. `qaJobRunner.start` never reads it. `qaStartIn` (`qajobs.go:86-94`) carries product, case, mode, kind, auto-merge and note, but no repository.
  - Section 3 then admits that the QA tool keeps its own setting. The new gate only proves that some automation repository is linked in GAOS. The tool can still write specs into a backend repository.
  - The page line "The automation script builder writes here" would state something GAOS does not know. The lock really holds only for the catalog file.
- Recommendation: Choose one of these.
  - Send the target repository behind a QA-tool capability, as `kind` and `auto-merge` already are.
  - Narrow D-170 to the catalog write. For specs, compare the reported pull request's repository in `recordQARow` (`qajobs.go:525`) with the target and flag a mismatch. Reword the page line to "GAOS expects specs here".

### Many repositories can never pass the policy step - Severity: Major
- Affected scope: 2.1 step 6
- Simplicity rationale: "No kind applies: set the kind of the repository" is the wrong diagnosis.
  - `policyKindFor` (`prroute.go:140-156`) answers "" for the backend role unless the kind is exactly `be`. A `fullstack` repository has a kind, yet any merge with a backend file is classified backend and gets no policy.
  - The card is therefore always blocked, and its advice cannot be followed without mislabelling the repository. The reviewer runs without a policy in the same case.
  - `policyFacts` also returns nil for an empty catalog (`policygap.go:405-408`), which the design does not separate from "no kind".
- Recommendation: Use the reviewer's rule and go on without a policy, saying so in the draft. If a policy is mandatory, define which catalog a `fullstack` repository uses and give the empty catalog its own reason.

### Permanent conditions are found after the card is planned, so blocked cards fill the review cap - Severity: Major
- Affected scope: 2.1 steps 2, 4 and 6
- Simplicity rationale:
  - A repository that is not a fix target, a missing precondition or a missing kind is a setting, not an event. Each merge there would still plan a card and then block it.
  - `openPRCardsLocked` (`prflow.go:196-217`) counts BLOCKED cards, and the default cap is 5 (`prflow.go:60`). Five such merges stop new pull requests from getting review cards.
  - `cancelUnitCardsLocked` (`agentswitch.go:56-57`) exists to prevent exactly this (BR-74).
- Recommendation: Refuse at planning, beside `unitDropped`, `automationMerge` and `creatorOff` (`prflow.go:273-288`), with a `skipped` word. Show the reason once in the switch's sentence. Keep blocking for per-pull-request failures only.

### The unit-test switch silently gains write permission - Severity: Major
- Affected scope: 2.1 step 2, 2.3 "Publishing", section 4 (`agentswitch.go`: sentence only)
- Simplicity rationale:
  - Today the creator publishes nothing, so `SetUnitTestAgent` has no precondition and no confirmation. Turning auto-fix on requires `confirm=1` for the repositories and CI statement (`agentswitch.go:272`).
  - After this change, a product whose creator is already on starts committing branches and opening pull requests with the auto-fix write token on upgrade.
  - It would do so even with auto-fix off, because `autoFixPreconditions` does not check `Enabled`. D-151 says nothing of auto-fix is published while it is off. The document never states how the two switches relate.
- Recommendation: State that relation. Require the same preconditions and confirmation to turn the creator on. Decide what happens to products where it is already on.

### `checkUnitTests` rebuilds `checkFix` - Severity: Major
- Affected scope: 2.2 (reply format), 2.3 first three bullets, section 6 (first alternative)
- Simplicity rationale:
  - `parseFix` (`autofixcheck.go:95`) already reads a `newFiles` array with path, size and emptiness checks.
  - `checkFix` (`autofixcheck.go:320-438`) already enforces 3 files, `fixPathOK`, forbidden globs, `TestGlobs`, "does not exist at the head", 400-character lines, bidirectional characters and `screenBody`. For new files only, the material difference is the 120-line test cap.
  - Section 6 rejects reusing the whole fixer. It never considers reusing only its checker.
  - A second copy of a security-relevant check will drift. The new one is also called pure, although "does not exist at the head" needs a lookup.
- Recommendation: Convert the reply to a `FixReply` with no edits and call `checkFix`, with the test-line cap as a parameter. Add only the folder rule and the Go parse on top.

### Hard-coded test lint is premature and will refuse good tests - Severity: Major
- Affected scope: 2.3, the Go and TypeScript bullets
- Simplicity rationale:
  - The stated goal is to follow the policy catalog, but these bullets add a second policy in Go code. It bans `any`, `Skip`, `os/exec`, `init` and `eslint-disable`, and guesses whether a test "can fail".
  - A textual rule cannot separate an `any` type from `expect.any(...)`. A helper-based or `testing.Short()` test is legitimate.
  - Each false refusal discards a paid turn, and a repair turn is a non-goal. CI, the draft state and the policy review already catch these.
  - This is also an altitude drop: a list of lint tokens, not a design.
- Recommendation: Keep what protects the commit: it parses, it is a test, and no `TestMain` or `init`. Leave style to the catalog and the reviewer. Add a rule only after a real bad draft shows the need.

### The computed kind makes the kind select lie - Severity: Major
- Affected scope: 3 "The effective kind"
- Simplicity rationale:
  - `repoKindViews` feeds an editable select (`templates/backoffice.html:293-302`). It would show "Automation only" while nothing is stored.
  - If an admin picks "No kind", `SetRepoKind` compares it with the stored "" (`repokinds.go:190-194`) and writes nothing. The toast says the repository "is already no kind", and the page shows "Automation only" again.
  - `handlers_assign.go:89` and `cardrepo.go:454` read `m.RepoKinds` directly, so the Agents form and the cards would disagree with the product page.
- Recommendation: Leave `repoKindFor` and the select on the stored value. Let `automationTarget` use the existing `automationRepo(m, entry)` (`monorepo.go:49`), which already combines both sources. Show a read-only note such as "listed as automation in auto-fix".

### `automationTarget` can silently move a working monorepo - Severity: Major
- Affected scope: 3 "The lock", rules 1 and 2
- Simplicity rationale:
  - Rule 1 prefers any linked repository of kind `automation` over an explicit `AutomationRepos[0]` with an automation directory. A product with such a monorepo that also links one automation-kind repository would have its catalog writes redirected, with no notice.
  - Section 5 lists only the "stops building" risk, not this one. With several matches, "the first linked" is also an accident of order.
- Recommendation: Put the explicit setting first. Use `AutomationRepos[0]` when it is valid (automation-only, or with a directory). Fall back to the kind only when the list is empty, and block when that fallback finds more than one.

### The revision loop is not mentioned - Severity: Nit
- Affected scope: 2.3, last paragraph
- Simplicity rationale:
  - The draft carries `ai-assisted`, so `agentAuthored` (`prrevision.go:160-163`) treats it as an agent's pull request. When auto-fix and `reviseCap` are on, a review can start revision rounds that push fixer commits to it (BR-69).
  - Those commits follow the fixer's limits, not `checkUnitTests`. "Opens the normal review" hides this.
- Recommendation: Add one sentence saying whether revision applies to these drafts and which checks then hold.

Counts: B=2 M=7 N=1
