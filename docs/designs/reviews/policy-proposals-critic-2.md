I reviewed revision 2 of the design at `docs/designs/policy-proposals.md`, reading it against the code and the business rules.

**Strongest counter-argument.** The design trades a noisy but visible finding for a guarantee: "a gap always ends in a stored occurrence or a held card" (line 38). The step order in §4 does not keep that guarantee. On at least four paths, a critical bug the reviewer reported is lost from the pull request and never reaches GAOS's records. On other paths the pull request says "No coding policy violation found." with nothing recorded.

### A failed or refused review silently loses its gaps - Severity: Blocker
- Affected scope: §2 line 38; §4 steps 4 and 6; TC-1311
- Finding and rationale:
  - Step 6 records nothing when the review "was refused or could not be posted". These paths end in FAILED, which is neither a stored occurrence nor a held card:
    - missing policy evidence (`dashboard/prreview.go:739`)
    - forge not configured (`:745`)
    - stale head, 422 (`:819`)
    - any other post error (`:824`)
  - None of the four sends a message.
  - One covered low finding without a code fence therefore discards a critical gap found in the same review.
  - The justification, "a restart writes its findings anew", fails twice. A FAILED card restarts only if a person starts it. §7 itself says "a reviewer finds such bugs only sometimes", so the second run may not find the gap again.
- Recommendation: Record the gaps before validation and posting, right after step 3's screen. To handle duplicates, let a restart's equal-title gap count as an occurrence, or key on card, path and line. Otherwise, hold and send a message on every FAILED path that has a gap. Change TC-1311 to match.

### `RecordPolicyGaps` returning an error discards the gaps that succeeded and leaves a hole in the event stream - Severity: Major
- Affected scope: §5 lines 132-143 (the signature, and "the call answers an error for that gap")
- Finding and rationale:
  - `ArcadeStore.mutate` returns before `persist` when the callback errors (`dashboard/store_arcade.go:744-747`).
  - Take three gaps where the third hits the 200 cap. The first two are already in the memory projection, with events emitted and `s.seq` advanced (`dashboard/store_mem.go:531-555`), but they are never written.
  - After a restart those proposals are gone, and the stream has the sequence hole that the comment at `store_arcade.go:762-766` warns about (BR-02, BR-04).
  - The signature cannot express per-gap failure.
- Recommendation: Return a nil error for the cap and report it per gap, for example `ProposalSeen{Refused: "cap"}`. Reserve the error for failures that changed nothing. Add an ArcadeStore test with a mixed result.

### A held card does not survive a merge - Severity: Major
- Affected scope: §2 line 38; §4 step 7, including "A closed pull request's card is only held when recording failed"
- Finding and rationale:
  - `FinishMergedReviews` runs on every poller pass (`dashboard/fixprpoll.go:211`). It moves every Review card of a merged pull request to DONE unless its reason is `RuleSecretHeld` (`dashboard/prflow.go:1040`).
  - When recording fails on a merged pull request, the hold disappears on the next tick. The same applies to the injection hold and the agent-gap hold once the pull request merges.
  - The design also never states the `BlockReason` for its new holds. That value decides whether a merge finishes the card. It also decides whether the row shows as reviewed (`dashboard/reviewoutcome.go:21-32`).
- Recommendation: Name one reason per hold. Exempt "gap not recorded" and "injection" from `finishMergedReviewLocked`, or say that a merge ends them and withdraw the guarantee. Test the merge sweep.

### Moving the severity label breaks existing behaviour and TC-808 - Severity: Major
- Affected scope: §4 steps 1, 3 and 4; §9 ("`go test ./...` passes" after each commit)
- Finding and rationale:
  - Today the label is set before the secret screen, on purpose: "so a held or failed post still shows what was found" (`dashboard/prreview.go:726-734`).
  - The design screens and holds in steps 1 and 3 and labels in step 4, yet says step 1 holds "as today".
  - The "held" row of TC-808 expects `severity:high` on a secret-held card (`dashboard/reviewseverity_test.go:63`, `:71`). It would fail.
- Recommendation: Set the label from `rv` before step 1, then replace it from `Kept` after sorting. The label family allows only one value.

### An injected agent pull request can enter the revision loop before the hold - Severity: Major
- Affected scope: §4 step 5 against step 7; BR-69
- Finding and rationale:
  - Step 5 raises the hidden marker only for a gap. A `[PROMPT-INJECTION]` finding leaves the marker at `Kept`'s severity.
  - Today the contract makes an injection a high finding, so the marker is high and the loop stops at `dashboard/prrevision.go:518`.
  - Under the design, a review with an injection and one covered low finding posts `sev=low`. If the `pr.reviewed` event is handled before step 7 sets the hold, `reviewHeld` is false and a round can be planned. Recording in step 6 widens that window.
- Recommendation: Raise the marker to at least `high` for `Injection` too. Define it as the maximum of `Kept`, the gaps and the injection, because "carries the gap's severity" could also lower a critical `Kept`. Extend TC-1310.

### Text outside a numbered finding bypasses the sorting - Severity: Major
- Affected scope: §4 "`Kept` is `rv` byte for byte when nothing was taken off"; BR-80
- Finding and rationale:
  - `reviewItems` sees only numbered items at column 0 (`dashboard/prreview.go:322`). Validation is skipped when the severity is `none` (`:735`).
  - A reply of `severity: none` whose prose says "no policy violation, but s.go:40 has a critical race" has no items. It is posted whole and nothing is recorded. The new contract makes this shape more likely, because it tells the reviewer to use `none` when nothing is left.
  - A preamble that describes an uncovered problem is also posted whenever no item was removed.
  - BR-80's "posts only findings that cite a policy" is therefore not enforced.
- Recommendation: With a catalog, always drop the preamble. Replace the body of a review with no items by the fixed sentence, and log that text was removed. Add both cases to TC-1303.

### The citation rules contradict each other and misclassify findings with two ids - Severity: Major
- Affected scope: §4 "Which citation counts", rules 1 and 2
- Finding and rationale:
  - With an anchor, the first citation wins even when it is not a policy. `policyCitationRe` (`dashboard/prreview.go:367`) also matches `[CVE-2024-1234]` or `[HTTP-404]`. A finding reading `s.go:40 [CVE-2024-1234] [GO-504]` is treated as uncovered, and a real violation leaves the pull request.
  - Without an anchor, any known id wins. `1. [GENERAL] s.go:40 — not covered by [GO-504]` is treated as covered. Validation then demands a URL, and the whole review can fail (see the Blocker).
- Recommendation: Use one rule for both cases: the first citation in the head that is a known id, `GENERAL`, `PP-n` or `PROMPT-INJECTION`; failing that, the first citation of any shape. Add both examples to TC-1304.

### The two hold messages reach no bell - Severity: Major
- Affected scope: §5 "The message", lines 157-159
- Finding and rationale:
  - `NotifyPolicyGap` skips the bell because the recording already raised an event. The injection and failed-recording holds "send, the same way", but no `NoticeRaised` exists for them; `HoldReview` emits only a label event (`dashboard/prflow.go:1083-1106`).
  - Where WhatsApp is off or does not cover the product, nobody is told. D-128, as recorded in BR-68, says every line is also kept as a notice.
- Recommendation: State that the hold messages call `raise` first, and name their notice kinds. Assert the bell entry in TC-1310.

### Backtest validation is unspecified and one release criterion is always true - Severity: Major
- Affected scope: §7
- Finding and rationale:
  - `scoreBacktestReply` validates the whole reply before scoring (`dashboard/reviewbacktest.go:267-271`). Production will validate only `Kept`. The design does not say which one the backtest uses, so a gap without a code fence may be INVALID there and accepted in production.
  - "Nothing uncovered in `Kept`" cannot fail, because `sortReview` removes those findings by construction.
- Recommendation: State that `forbid` is checked, then the reply is sorted, then `Kept` is validated. Replace the criterion with one that can fail, such as the number of `[GENERAL]` findings a person judges to be covered by a listed policy.

### A lost context cannot tell "no catalog" from "unreadable catalog" - Severity: Nit
- Affected scope: §4 step 2; §12 "No change … to reviews without one"
- Finding and rationale: `Fetch` returns nil for a disabled integration, a kind that is off, a TBD catalog and a network failure alike (`dashboard/codingpolicy.go:203-231`). `policyKindFor` can return a kind with no integration configured (`dashboard/prroute.go:140`). After a restart, a review made without a catalog may therefore be sorted.
- Recommendation: Have `policyFor` return a separate "not configured" state that means no sorting.

### "Once per proposal and pull request" cannot be checked past 20 occurrences - Severity: Nit
- Affected scope: §5, `occurrences` and `NewPR`
- Finding and rationale: Only the newest 20 occurrences are stored. A pull request that has rotated out counts as new and sends another message. The `Key` check has the same limit.
- Recommendation: State the limit, or keep a separate compact set of pull request references.

### Known gaps and recording may use different products - Severity: Nit
- Affected scope: §3 "Known gaps"; §5 step 2
- Finding and rationale: Known gaps come from the first product that owns the repository (`dashboard/prflow.go:937-948`). The `productID` for recording is not stated. If it is the card's product and two products own the repository, a valid `[PP-3]` is treated as `[GENERAL]` and duplicated.
- Recommendation: Use the card's product for both.

### `[PROMPT-INJECTION]` needs a pattern change the design does not name - Severity: Nit
- Affected scope: §4 `findingCitation`; §9 phase 1
- Finding and rationale: The current pattern needs a trailing number or `GENERAL`, so it never matches `[PROMPT-INJECTION]`.
- Recommendation: State the new pattern.

### Sorting should run on the marker-stripped body - Severity: Nit
- Affected scope: §4 step 3
- Finding and rationale: Validation and posting strip GAOS markers first (`dashboard/prreview.go:376`, `:768`). If sorting reads the raw body, an id inside a planted `<!-- gaos-x [GO-504] -->` marks a finding as covered and then vanishes.
- Recommendation: Apply `stripMarkers` before `sortReview`.

**Solid, checked against the code:**
- The base counts match: 36 schema types, 15 page patterns, 37 and 80 on the landing page, and 1,292 / 1,101 / 1,126 tests.
- The label approval step and the rule that model-written text never enters a later packet are sound.
- Alternatives, risks and non-goals are present.

Counts: B=1 M=8 N=5
