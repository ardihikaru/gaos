# The reviewer's own example fix obeys the policies

Status: **In Review**, revision 1, 2026-12-24. Asked for by the operator on 2026-12-24.
Numbers claimed: D-161, TC-1435, v0.121.0 (the next free ones at base `cd44d1d`; a branch that merges first takes them and this one takes the next).

Words used here:

- **Catalog**: the coding policies of one kind (`be`, `fe`, `auto`) that GAOS puts in the packet a pull-request reviewer reads (`renderCodingPolicyPart`, `dashboard/codingpolicy.go`).
- **Contract**: the text that tells the reviewer what to answer (`prReviewContractWith`, `dashboard/prreview.go:226`), in English or Indonesian. It carries the policy rules only when a catalog is attached (`RequirePolicyEvidence`, `:157`).
- **Finding**: one numbered item of the review. With a catalog it must carry a policy id, a reference and an **example fix**, a code block the developer can copy.
- **KISS**: keep it simple. **SOLID**: five rules of object design; what matters here is that code keeps to one responsibility and one layer.

## 1. The problem

A backend review said that a nullable display label was used unchecked. The label was sent beside its code, and nothing decided anything by it. The example fix added a nested `if`, a lookup of the caller's file and line, and a log call with six arguments, inside a storage function. The catalog has a KISS policy and a SOLID policy, and the reviewer had both. The operator does not want such a recommendation again.

Three causes are in GAOS:

1. The contract tells the reviewer to hold *the pull request* to the catalog (`dashboard/prreview.go:266` in Indonesian, `:296` in English). Nothing holds *the example fix* to it. The Indonesian text asks for a minimal correct fix (`:259`), the English one only for "the expected fix" (`:290`).
2. A rule longer than 700 bytes is cut and ends in `...` (`policyRuleMax`, `dashboard/codingpolicy.go:397`; `policyCut`, `:407`). The cited rule was cut in the middle of its last clause, and the review named a duty to log that the policy does not contain. Nothing tells the reviewer that `...` means a cut.
3. Nothing forbids a function that may not exist. The log function in the fix was not found in the operator's code.

The fourth cause is the policy text, which did not tell a display label from a value that logic uses. It is changed in the policy repositories, not here.

## 2. The change

`dashboard/prreview.go`, only where `RequirePolicyEvidence` is true. The block below follows the "One finding per cause" line (`:298`, and `:268` in Indonesian). It is the same for all three kinds, so it names no policy id: `TestTheReviewContractFollowsTheCatalog` (`dashboard/codingpolicy_test.go:502`) allows no `GO-` in the other two.

English:

```
- **Your example fix is held to the catalog too.** It satisfies the policy you cite, breaks no other policy of the catalog, and follows KISS and SOLID even where no policy names them:
  - Smallest change: change only what the cited policy needs. Add no logging, branch, helper or abstraction that no policy requires at that place.
  - Same layer: the fix keeps to the responsibility of the code it changes.
  - Real names: call only the standard library, functions the diff shows and functions the catalog names. If the fix needs another one, say that it has to be created.
- Check the fix before you write the finding, and simplify it when it does more than the policy needs. Leave a finding out only when both are true: every correct fix is more complex than the problem, and the problem has no effect on behaviour, data or security. Always report a real bug, however long its fix is.
- A `Rule`, `Look for` or `Expected Fix` of the catalog that ends in `...` is cut there. Never guess the missing part and never base a finding on it.
```

Indonesian:

```
- **Contoh perbaikan Anda juga harus mematuhi katalog.** Contoh itu memenuhi kebijakan yang dikutip, tidak melanggar kebijakan lain di katalog, dan mengikuti KISS dan SOLID walaupun tidak ada kebijakan yang menyebutnya:
  - Perubahan terkecil: ubah hanya yang dibutuhkan kebijakan yang dikutip. Jangan menambah logging, percabangan, helper, atau abstraksi yang tidak diwajibkan kebijakan mana pun di tempat itu.
  - Lapisan yang sama: perbaikan tetap dalam tanggung jawab kode yang diubahnya.
  - Nama yang nyata: panggil hanya pustaka standar, fungsi yang terlihat di diff, dan fungsi yang disebut katalog. Bila perbaikan butuh fungsi lain, katakan bahwa fungsi itu harus dibuat.
- Periksa contoh perbaikan sebelum menulis temuan, dan sederhanakan bila melakukan lebih dari yang dibutuhkan kebijakan. Tinggalkan temuan hanya bila keduanya benar: setiap perbaikan yang benar lebih rumit daripada masalahnya, dan masalah itu tidak berdampak pada perilaku, data, atau keamanan. Selalu laporkan bug nyata, sepanjang apa pun perbaikannya.
- `Rule`, `Look for`, atau `Expected Fix` di katalog yang berakhir dengan `...` terpotong di situ. Jangan menebak bagian yang hilang dan jangan mendasarkan temuan padanya.
```

In the English evidence rule (`:290`), "showing the expected fix" becomes "showing the smallest correct fix".

## 3. Test (TC-1435)

`TestReviewContractHoldsTheExampleFixToThePolicies` in `dashboard/codingpolicy_test.go`: for both languages and all three kinds, the contract holds the first sentence of each of the three rules and the opening words of each of the three sub-rules when a catalog is attached, and none of them when it is not. The English contract with a catalog says "showing the smallest correct fix". The test proves that the reviewer is told, not that it obeys.

Whether it obeys is measured with `dashboard review-backtest` (`dashboard/reviewbacktest.go`), which writes the production prompt for a saved pull request and scores saved replies. The case behind this change is kept outside every repository, because it holds private code: the display-label finding is forbidden, the pull request's other three findings are expected, and a second case with a real nil dereference expects the nil-safety policy. The operator reads the example fixes for simplicity. The replies cost money, so the operator agrees to them first.

## 4. Records

In the same commit: the register row and its scenario; the counts, each one higher (1,425 to 1,426 cases, 1,252 to 1,253 Go tests of which `dashboard` 1,227 to 1,228, 159 to 160 decisions) in `pustaka/docs/product/qa-test-plan.html`, `pustaka/docs/product/decision-log.html`, `pustaka/docs/assets/toc/product.js`, `README.md`, `deploy/check-workspace.sh` and `.claude/rules/qa-test-plan.md`; D-161; a paragraph in `pustaka/docs/integrations/pr-agents.html`; the changelog and `product.semver` in `pustaka/docs/assets/toc.js`.

## 5. Alternatives

- **Refuse a review whose example is long or nested.** Rejected: a correct fix can be long, and a refusal throws away a whole paid review with its good findings.
- **A second AI turn that judges the fixes.** Rejected: it doubles the cost of every review.
- **Change only the policies.** Rejected: they would still be rules for the developer's code only.
- **Raise the 700-byte cut.** Rejected: the operator's backend catalog fills all but about 650 of its 49,152 bytes, so a longer rule takes the detection cue from another policy.

## 6. Risks and limits

- A prompt lowers the chance of a bad fix; it does not exclude it. The backtest is how a relapse is seen.
- The reviewer could leave out a real finding by calling it harmless. Both conditions must hold, and a real bug is always reported; the second backtest case and the three expected findings check this.
- The contract grows by about 1.3 KB per review that has a catalog.

## 7. Not changed

The parser, the evidence check (`validatePolicyFindings`), the severities, how the catalog is rendered, reviews without a catalog, and reviews already posted.
