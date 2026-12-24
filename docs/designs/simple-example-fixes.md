# The reviewer's own example fix obeys the policies

Status: **Approved** by the operator on 2026-12-24, revision 2. Asked for by the operator on 2026-12-24. Round 1: four reports `reviews/simple-example-fixes-*-1.md`, no Blocker,
triage in `reviews/simple-example-fixes-triage-1.md`.
Numbers claimed: D-161, v0.121.0 (the next free ones at base `cd44d1d`; a branch that merges first takes them and this one takes the next). No new test case.

Words used here:

- **Catalog**: the coding policies of one kind (`be`, `fe`, `auto`) that GAOS puts in the packet a pull-request reviewer reads (`renderCodingPolicyPart`, `dashboard/codingpolicy.go`).
- **Contract**: the text that tells the reviewer what to answer (`prReviewContractWith`, `dashboard/prreview.go:226`), in English or Indonesian. It carries the policy rules only when a catalog is attached (`RequirePolicyEvidence`, `:157`).
- **Finding**: one numbered item of the review. With a catalog it carries a policy id, a reference and an **example fix**, a code block the developer can copy. A serious bug no policy covers is cited as `[GENERAL]` or `[PP-n]` and goes to the policy proposals (D-152); it carries an example fix too.
- **KISS**: keep it simple. **SOLID**: five rules of object design; what matters here is that code keeps to one responsibility and one layer.

## 1. The problem

A backend review, in Indonesian, said that a nullable display label was used unchecked. The label was sent beside its code, and nothing decided anything by it. The example fix added a nested `if`, a lookup of the caller's file and line, and a log call with six arguments, inside a storage function. The catalog has a KISS policy and a SOLID policy, and the reviewer had both. The operator does not want such a recommendation again. (The review and the catalog are private; what this section says about them is the operator's observation of 2026-12-24 and cannot be checked here.)

Three causes are in GAOS:

1. The contract holds *the pull request* to the catalog (`dashboard/prreview.go:296`, `:266` in Indonesian). Nothing holds *the example fix* to it. The Indonesian text asks for "perbaikan minimal yang benar" (`:259`) without saying what minimal means, and that did not prevent the case; the English one asks only for "the expected fix" (`:290`).
2. Catalog text is cut and ends in `...`: a rule at 700, 420 or 200 bytes by detail tier, a fix at 360, a cue at 240, a scope at 120 (`dashboard/codingpolicy.go:396`). The cited rule, 827 bytes long, was cut in the middle of its last clause, and the review named a duty to log that the policy does not contain. Nothing tells the reviewer what `...` means.
3. Nothing forbids an invented function. The log function in the fix was not found in the operator's code.

The fourth cause is the policy text, which did not tell a display label from a value that logic uses. **That text decides whether such a label is a finding at all**, and it is changed in the policy repositories. This change is about the fixes of the findings that remain.

## 2. The change

`dashboard/prreview.go`, only where `RequirePolicyEvidence` is true. The block follows the "One finding per cause" line (`:298`, and `:268` in Indonesian). It is the same for all three kinds, so it names no policy id: `TestTheReviewContractFollowsTheCatalog` (`dashboard/codingpolicy_test.go:502`) allows no `GO-` in the other two.

English:

```
- **Your example fix is held to the catalog too.** It breaks no policy of the catalog, and it follows KISS and SOLID even where no policy names them:
  - Smallest change: change only what the finding needs. Add no logging, branch, helper or abstraction that neither the cited policy nor the bug you describe requires.
  - Same layer: the fix keeps to the responsibility of the code it changes.
  - Real names: never invent a function. When the fix calls one that you see neither in the diff, nor in the catalog, nor in a library the code already uses, say that the developer must check whether it exists.
- Catalog text that ends in `...` is cut there. Apply the part you can read, and never claim what the missing part says.
```

Indonesian:

```
- **Contoh perbaikan Anda juga harus mematuhi katalog.** Contoh itu tidak melanggar kebijakan mana pun di katalog, dan mengikuti KISS dan SOLID walaupun tidak ada kebijakan yang menyebutnya:
  - Perubahan terkecil: ubah hanya yang dibutuhkan temuan itu. Jangan menambah logging, percabangan, helper, atau abstraksi yang tidak diwajibkan oleh kebijakan yang dikutip maupun oleh bug yang Anda jelaskan.
  - Lapisan yang sama: perbaikan tetap dalam tanggung jawab kode yang diubahnya.
  - Nama yang nyata: jangan mengarang fungsi. Bila perbaikan memanggil fungsi yang tidak Anda lihat di diff, di katalog, maupun di pustaka yang sudah dipakai kode itu, katakan bahwa developer harus memeriksa apakah fungsi itu ada.
- Teks katalog yang berakhir dengan `...` terpotong di situ. Terapkan bagian yang terbaca, dan jangan pernah menyatakan isi bagian yang hilang.
```

In the English evidence rule (`:290`), "showing the expected fix" becomes "showing the smallest correct fix".

## 3. Test and measurement

**Test.** `TestReviewContractAsksForScopeAndOneAnchor` (TC-1295, `dashboard/codingpolicy_test.go:616`) already checks, for both languages and all three kinds, that a sentence stands in the contract exactly when a catalog is attached. Its table gets, per language, the opening words of the two rules and three sub-rules, "Add no logging, branch, helper or abstraction", "Apply the part you can read" and, in English, "showing the smallest correct fix". It proves that the reviewer is told, not that it obeys. Done means: `go test ./...` passes in `dashboard/` and `pustaka/`, `go run . check ./docs` passes in `pustaka/`, and `deploy/check-stacks.sh` and `deploy/check-workspace.sh` report no failure.

**Measurement, before the merge.** `dashboard review-backtest` (`dashboard/reviewbacktest.go`) writes the production prompt for a saved pull request and scores saved replies. The cases are kept outside every repository, because they hold private code. Language: Indonesian. Catalog: the changed one, in every run.

| Case | Contract | Replies | Key |
|---|---|---|---|
| A, the pull request above | the one of `main` | 3 | the baseline: it shows what the policy text does alone |
| A | this one | 3 | the nil-safety policy is forbidden (the tool forbids an id, not a finding; none of the three expected findings has that id); the other three findings are expected |
| B, a small invented one with a real nil dereference | this one | 3 | the nil-safety policy is expected |

Pass: the tool ends with 0 for both cases with this contract, and a person answers yes for every example fix: no log, branch, helper or abstraction the finding does not need; the same layer; no unknown function without the remark; and no display label under another id in the tool's `other` list. On a failure the wording is changed once and the runs repeated; after a second failure the operator decides. The nine replies cost money, so the operator agrees first.

**Result, 2026-12-24.** Twelve replies, not nine: three more used the old catalog and the old contract. Subagents of the operator's coding session wrote them (Opus 5.6), so the model may differ from the one in production.

| Case, catalog, contract | Display label | Expected findings |
|---|---|---|
| A, old, old | 0 of 3 | two of three; the missing doc comment on a not-found contract in 0 of 3 |
| A, new, old | 0 of 3 | the same |
| A, new, new | 0 of 3 | the same |
| B, new, new | - | the nil dereference in 3 of 3 (the key first named the wrong line and was corrected) |

So the pass rule is not met to the letter: the doc comment is missing everywhere, the unchanged setup included, and this change did not cause that. The old setup did not repeat the display-label finding either, so **the runs show no loss, and do not prove that the change prevents the original case**. Every example fix with the new contract was small, kept its layer, and said which signatures to check. The operator agreed to merge when the control missed the doc comment too.

## 4. Records

In the same commit:

- TC-1295's row and scenario in `pustaka/docs/product/qa-test-plan.html`. No case and no Go test is added, so those counts stay.
- D-161 in `pustaka/docs/product/decision-log.html`: "The reviewer's own example fix obeys the catalog, KISS and SOLID: the smallest change, in the same layer, with no invented function. Catalog text that ends in `...` is cut, and the reviewer does not claim what is missing." Known limit: a prompt lowers the chance, it does not exclude it. It adds to the contract of D-148. The count of decisions goes from 159 to 160 there, in `pustaka/docs/assets/toc/product.js`, `deploy/check-workspace.sh` and `.claude/rules/qa-test-plan.md`.
- The same two sentences at the coding-policy section of `pustaka/docs/integrations/pr-agents.html`.
- `pustaka/docs/changelog.html`, `product.semver` in `pustaka/docs/assets/toc.js`, and the version in `README.md`.

## 5. Alternatives

- **Let the reviewer leave out a harmless finding whose fix is complex** (revision 1). Rejected: a nil check on a label is short, so it would not even have caught this case; "more complex than the problem" has no measure; and a finding left out leaves no trace.
- **Refuse a review whose example is long or nested.** Rejected: a correct fix can be long, and a refusal throws away a whole paid review with its good findings.
- **A second AI turn that judges the fixes.** Rejected: it doubles the cost of every review.
- **Change only the policies.** Rejected: they would still be rules for the developer's code only, and only in the backend catalog.
- **Raise the 700-byte cut, or cut at the end of a sentence.** Rejected: the operator's backend catalog leaves about 650 of its 49,152 bytes free (computed 2026-12-24), so a longer rule takes the cue of another policy; and a rule cut at a sentence still lacks a duty, silently for the reviewer without the new sentence, which works for both.

## 6. Risks and limits

- A prompt lowers the chance of a bad fix; it does not exclude it. A relapse is seen when a person reads the reviews or runs the backtest.
- The contract grows by about 1 KB per review that has a catalog.

## 7. Not changed

The parser, the evidence check (`validatePolicyFindings`), the severities, which findings are reported, how the catalog is rendered, reviews without a catalog, and reviews already posted.
