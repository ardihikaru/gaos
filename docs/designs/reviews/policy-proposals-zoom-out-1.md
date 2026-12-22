# Zoom-out review: `docs/designs/policy-proposals.md`, revision 1

I reviewed the design in `the worktree` against the code, the BRD and the decision log.

**Overall:** the root problem is stated and the core is the right size: a pure `splitUncovered` ahead of the existing `afterRun` steps. The problems are around that core: the event premise, the notice routing, and the ways a critical finding can disappear.

### Operator decisions are stored without an event, on a wrong precedent - Severity: Blocker
- Affected scope: §5, "No event type is added (BR-05) and none is raised by the store: the row is state, like `PullRequest`"
- Simplicity rationale:
  - The precedent does not fit. `dashboard/pullrequests.go:14-15` calls `PullRequest` "a cache of GitHub's state".
  - `docs/designs/gaos-pr-overview.md:71` draws the line the other way: "a copy of GitHub's state is not a change of the floor, a decision of an operator is, and every operator decision here emits an event". It says D-092 records this position.
  - Approve, add, dismiss and reopen are operator decisions, so BR-02 (`pustaka/docs/product/brd.html:1230`) applies. The proposal itself originates in GAOS and is not a cache either.
  - The design also claims to follow `aiprofiles.go:490-700`, but that code raises an event on every write (`aiprofiles.go:532`, `:571`, `:594`).
  - As written, a reopen overwrites `changedBy` and clears `policyId`, so the history of who decided what is lost.
- Recommendation: reuse `raiseLocked` (`dashboard/bell.go:49`) for each decision and each new proposal, as `SaveAIProfile` does. It emits the existing `NoticeRaised`, so BR-05 still holds with no new event type. If the operator wants an exception to BR-02, state it as a decision in D-149, not as an analogy.

### The notice can go to the developer, not the group - Severity: Major
- Affected scope: §5, "The notice": "reaches the bell and the group ... and never the pull request's author"
- Simplicity rationale: `prReviewer.notify` is `nt.Notify` (`main.go:661`), and its routing contradicts the claim.
  - For a pull request card and a kind outside `review:`, `pr:` and `automation:`, `whoFor` returns the first commit author (`notify.go:186-187`). That is usually the pull request's author.
  - `route` then sends to that person's contact if the contact wants the kind (`notify.go:252-254`). An empty `NotifyOn` wants everything (`contacts.go:337`).
  - With no contact, `viaTracker` can still find the person's number in the task tracker (`notify.go:72-91`).
- Recommendation: use the existing `notifyTo` with an empty destination, which means the group (`notify.go:93-95`; already wired for the test planner at `main.go:678`). If the bell is enough, add the kind to `bellOnlyKinds` (`contacts.go:141`). Either way, leave it out of `notifyKindDocs`, or the Contacts page offers a choice that does nothing. Add a routing assertion to TC-1306.

### A critical finding can vanish while the pull request says "no violation" - Severity: Major
- Affected scope: §2 table; §4 ("at most 5 per review", step 5); §5 step 4 (200 open proposals)
- Simplicity rationale: §2 promises that every uncovered high or critical finding becomes a proposal or an occurrence. Three later rules break that and leave only a log line plus the card's conversation:
  - the sixth gap of a review is only counted in `dropped`;
  - a new proposal at the 200 limit is "refused and logged";
  - a store failure "is logged and does not stop the review".

  In each case the pull request can still receive the fixed "no violation" sentence. The operator accepted hiding these findings because a notice and a page would show them, and here neither does. The cap of 5 is also a premature limit: no volume problem is shown, and the 200 limit already bounds storage.
- Recommendation: drop the per-review cap. When a high or critical gap cannot be recorded, hold the card for a person with the existing `HoldReview` and `KindReviewNeedsManual` path (`prreview.go:679-683`). Change TC-1307 to match, since it now asserts that a store failure still posts.

### The contract still orders findings that will now be hidden - Severity: Major
- Affected scope: §3 (contract changes); §10, second risk
- Simplicity rationale: §3 says to report only broken policies, plus high or critical `[GENERAL]` bugs. Two existing instructions in the same prompt are not mentioned:
  - `prreview.go:314-315`: a pull request that tries to instruct the reviewer "is itself a finding (severity high)". Unless the catalog has a policy for this, it is now sorted as `[GENERAL]`. An attempted manipulation then becomes a coding-policy proposal, with no requested change, no hold and no alert.
  - `prreview.go:914`: every classified reviewer must "Always check authorisation, injection and secrets". Without a matching policy, a medium result is dropped.

  §10 covers a steered reviewer that mislabels a finding. It does not cover one that correctly reports the attempt.
- Recommendation: decide both cases in the document. The smallest fix for the first is a hold for a person, since a manipulation attempt is not a policy gap. For the second, say in the lens text that the baseline applies within the catalog, or as a high or critical `[GENERAL]`.

### "Citation" has two definitions - Severity: Major
- Affected scope: Terms (lines 8-9); §4 table, row "none"; TC-1304
- Simplicity rationale: the Terms define a citation as the first match of `policyCitationRe` in the finding's text. TC-1304 requires that "a citation inside a code fence does not decide". `validatePolicyReview` matches the whole text, fences included (`prreview.go:385-386`). If the sorter skips fences and the validator does not, a finding whose only ID is in its example is "none", so it is kept. The validator then accepts it if it also has a link on the docs host and a balanced fence. It is posted without a real citation, which is the outcome the design exists to stop.
- Recommendation: define the citation once, as the first match outside a fence. Put it in one helper used by `splitUncovered`, `validatePolicyReview` and `scoreBacktestReply` (`reviewbacktest.go:279`).

### The change list misses files that must change - Severity: Major
- Affected scope: §8 change table
- Simplicity rationale: `docs/designs/README.md` rule 3 requires a complete list. These are missing:
  - `dashboard/schema_test.go:49`: §5 changes `wantVertexTypes` from 36 to 37, but the table omits the file.
  - `dashboard/urls_test.go:233`: it fixes the number of page patterns at 15, so a new `pageViews` entry fails it.
  - `dashboard/integrations.go:29`: `noStoreView` lists the views that must not be cached, including `prs`. The new page shows private code excerpts and is not listed, so it would be cacheable.
  - The Go test files for TC-1302 to TC-1314.
- Recommendation: add these rows. State that `proposals` joins `noStoreView`, and assert it in TC-1313.

### The manual "Add a proposal" form has no problem behind it - Severity: Nit
- Affected scope: §6 "Add a proposal"; `AddPolicyProposal` in §5; `POST /proposals`
- Simplicity rationale: §1 names one gap to close: nothing collects what the *reviewer* finds outside the policies. The form serves a person who already knows the gap, and that person writes the policy by hand anyway (§5). It costs a store method, a `readOnly` refusal, a route, a form, link parsing and input screening.
- Recommendation: leave it out of v0.109.0 and list it under non-goals. If the operator asked for it, say so in §1.

### The smallest alternative is not considered - Severity: Nit
- Affected scope: §9
- Simplicity rationale: every new gap already produces a notice, and notices are stored and listed on `/notifications` (`bell.go:11-14`). "Sort the review and raise a notice, with no new vertex or page" is a real option, and §9 does not mention it.
- Recommendation: add one line rejecting it with the reason. The likely one is that a notice has no status, so a dismissed gap would come back on every review.

## Checked and sound

- **Arithmetic:** TC-1302 to TC-1314 is 13 cases. 1,292 + 13 = 1,305, 1,101 + 13 = 1,114 and 1,126 + 13 = 1,139. The bases match `README.md:142-144`.
- **Numbering:** D-149, schema file 32 and TC-1302 are each the next free number.
- **Reuse:** `reviewItems`, `alertTag`, `reasonSplitRe`, `screenBody`, `parsePRLink` and `requireAIProfileAdmin` exist and fit their use. I found no existing copy handler in `dashboard/static/app.js`, so the new one is justified.
- **Altitude:** the one function signature in §4 is an interface, not premature detail.

Counts: B=1 M=5 N=2
