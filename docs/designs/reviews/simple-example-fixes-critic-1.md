# Design critique: simple-example-fixes.md, revision 1

**Verdict:** The diagnosis is mostly sound, and most of the code anchors I checked are correct. The prompt text is not ready. Three of its rules conflict with the contract they are inserted into, and the measurement in section 3 cannot show that this change worked.

**Strongest counter-argument to the thesis:** the Indonesian contract already asks for "perbaikan minimal yang benar" (`dashboard/prreview.go:259`). If the failing review was Indonesian, asking for a minimal fix has already failed once, and this design mostly asks again at greater length. The design never says which language that review used. It also places the fourth cause, the policy text, in another repository, and that change alone may fix the reported case.

### The "real names" rule forbids ordinary framework calls and invites false claims - Severity: Major
- Affected scope: section 2, "Real names" / "Nama yang nyata"
- Finding and rationale:
  - The rule allows only the standard library, functions the diff shows and functions the catalog names. The block is used for all three kinds, but frontend and automation fixes depend on third-party libraries.
  - The contract's own example fixes use `<TextField>` (`prreview.go:179`) and `expect(page.getByRole('alert')).toBeVisible()` (`prreview.go:196`). Neither is standard library.
  - For any other function the reviewer must "say that it has to be created". The packet carries only the title, author, description and diff (`prreview.go:539`), and the diff can stop at a size limit (`github.go:520`). A function missing from the diff may well exist, so the reviewer would tell developers to create a duplicate helper.
- Recommendation: Also allow the libraries and frameworks that the changed files already use. Replace the last sentence with "If the fix needs another one, say that you could not see it in the diff and that the developer must check whether it exists."

### The fix rules have no meaning for `[GENERAL]` and `[PP-n]` findings - Severity: Major
- Affected scope: section 2, first bullet and "Smallest change"
- Finding and rationale:
  - The contract allows a high or critical bug that no policy covers, and that finding also carries an example fix (`prreview.go:293-295`; `:263-265` in Indonesian).
  - The new text says the fix "satisfies the policy you cite", changes "only what the cited policy needs", and adds no branch "that no policy requires". A `[GENERAL]` finding has no such policy. Read literally, the correct nil check or error branch for a serious uncovered bug is forbidden.
- Recommendation: Define the target as "the cited policy or, for `[GENERAL]` and `[PP-n]`, the bug you describe". Forbid only additions that neither the policy nor the bug needs.

### The leave-out rule is subjective, contradicts the contract and may not cover the motivating case - Severity: Major
- Affected scope: section 2, "Check the fix..." bullet; section 3; section 6
- Finding and rationale:
  - "Every correct fix is more complex than the problem" compares two things with no common measure. Two reviewers will decide differently.
  - Section 3 forbids the display-label finding, but the rule drops it only if no simple correct fix exists. The design does not show that. If a one-line fix exists, the rule says to keep the finding and the backtest says it is wrong.
  - "Always report a real bug" conflicts with "Report a finding only when a policy of the catalog is broken" (`prreview.go:292`) and with the ban on `[GENERAL]` for medium or low points (`:293`). BR-80 and D-152 set the same limit.
  - A finding left out leaves no trace. If it was the only one, the severity becomes `none`. For a repository card, a clean review moves the card to Merge OK (BR-82, D-156). Section 6 does not mention this.
- Recommendation: Use one observable test, for example "Do not report a value that is only displayed or logged and that no logic, stored data or security check depends on." Limit the bug sentence to "This never removes a finding about behaviour, data or security that the rules above allow." Add the Merge OK effect to section 6.

### The truncation rule is ambiguous and misses two cut fields - Severity: Major
- Affected scope: section 1 cause 2; section 2 last bullet; section 5 fourth alternative
- Finding and rationale:
  - "Never base a finding on it" can mean the missing part or the whole cut field. The Indonesian "padanya" has the same problem. Under the second reading, the reviewer stops applying every policy with a long rule.
  - The renderer also ends `Applies to` with `...` (`codingpolicy.go:435`) and cuts `Example` with `...` on its own line (`:462`). Neither is listed. A cut `Applies to` matters because the reviewer picks policies by scope (`prreview.go:296`).
  - Cause 2 says rules are cut at 700 bytes. At leaner tiers the limit is 420 or 200 (`codingpolicy.go:398-399`, `:439-445`). The design says the backend catalog is nearly full, so it should state which tiers apply.
  - Section 5 rejects only a larger limit. It does not consider cutting at the last complete sentence with an explicit mark, which needs almost no extra bytes and removes the half-clause that caused the error.
- Recommendation: Write "Use the part you can read. Never guess the missing part, and never report a duty that only the missing part could contain." List all five fields. Accept or reject the sentence-boundary cut with a reason.

### The backtest has no pass criterion and cannot attribute the result - Severity: Major
- Affected scope: section 3, second paragraph; section 6, first two bullets
- Finding and rationale:
  - The design gives no baseline run, number of replies, language, threshold for simplicity, or point in time (before merge or after release). Two engineers would run different checks, which breaks rule 6 of `docs/designs/README.md`.
  - The policy text is changing too. A pass with the new catalog and the new contract does not show which one worked.
  - `Forbid` is a list of policy ids, not findings (`reviewbacktest.go:48`), and it is matched anywhere in the reply (`:285-288`). "The display-label finding is forbidden" cannot be expressed exactly. The same finding under another id is listed only as `other`, and a valid finding under the forbidden id fails.
  - The scorer checks ids, paths, lines and the presence of a code block. It never judges how simple a fix is. "The backtest is how a relapse is seen" is therefore true only when a person reads the replies.
- Recommendation: Specify old and new contract against the same catalog, N replies each, in the production language, with a written pass rule and a decision on whether it gates the merge. State the `Forbid` limit, and confirm that no expected finding shares the forbidden id.

### The test does not pin the sentences that carry the risk - Severity: Nit
- Affected scope: section 3, first paragraph
- Finding and rationale: TC-1435 checks the first sentence of each rule and the opening words of each sub-rule. The two leave-out conditions and "Always report a real bug" could be deleted with the test still green, although section 6 relies on them.
- Recommendation: Also assert the leave-out sentence and the bug sentence in both languages.

### Key evidence cannot be checked - Severity: Nit
- Affected scope: sections 1 and 5
- Finding and rationale: The failing review's language, the length of the cited rule and the "about 650 of its 49,152 bytes" figure have no source. `docs/designs/README.md` rule 2 requires an anchor or an "assumption" label. The private case can stay private, but these facts can be stated.
- Recommendation: State the language and rule length, and label the catalog figure as an operator measurement with its date.

### The records list is incomplete - Severity: Nit
- Affected scope: section 4
- Finding and rationale:
  - `README.md` is listed for counts only, but `deploy/check-workspace.sh:153` also requires its product version to match `product.semver`.
  - The changelog has no path (`pustaka/docs/changelog.html`).
  - D-161 does not name the decisions it amends. D-148 set the 700-byte rule and the backtest, and D-152 decides which findings are reported.
- Recommendation: Add the README version, the changelog path, and "Amends D-148 and D-152".

## Solid parts

- The count arithmetic is consistent: 1,227 + 25 = 1,252 Go tests, and TC-1435 with nine reserved ids gives 1,426 cases, as `deploy/check-workspace.sh:108-115` requires.
- I found D-161, TC-1435 and v0.121.0 used by no other design or published register.
- Rejecting a length-based refusal and a second AI turn is well reasoned.

**Isolation note:** I opened no file under `.claude/`. However, one repository-wide search for the counts returned matched numbers and ids from `.claude/rules/qa-test-plan.md`. I used none of them as evidence.

Reviewed file: `docs/designs/simple-example-fixes.md`

Counts: B=0 M=5 N=3
