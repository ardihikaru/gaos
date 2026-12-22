Canary: **NO**. The sentence "Five invariants, and where to read the rest" is in my context only as quoted in your request. I opened nothing under `.claude/` and no off-limits file.

Reviewed: `docs/designs/policy-proposals.md`, revision 1. Below, code paths are relative to ``.

## What this proposes

1. **Contract.** When a coding policy catalog is attached, the reviewer reports only policy violations. The exception is a high or critical bug no policy covers. It is tagged `[GENERAL]` with a proposed title, rule and scope, or `[PP-n]` if that gap is already known.
2. **Known gaps.** Titles of approved or dismissed proposals for the same product and catalog kind go into later review packets, at most 40. Open ones are withheld because a model wrote their titles.
3. **Sorting.** After the whole-body secret screen, a pure function `splitUncovered` divides the findings.
   - Covered findings are renumbered, given a recomputed severity, validated and posted.
   - Uncovered high or critical ones become at most five gaps per review.
   - The rest are only counted.
   - The pull request shows nothing about uncovered findings.
4. **Storage.** A new `PolicyProposal` vertex has the states open, approved, added and dismissed. Repeats are merged by replay key, by cited id, then by equal title. A new proposal sends one notice.
5. **Page.** A global page has a list, detail, copyable policy draft, copyable developer text and a manual form. Only auto-fix admins can decide.
6. **Backtest.** It applies the same sorting and gains a per-case limit on proposals.
7. **Delivery.** One pull request, v0.109.0, D-149, 13 tests.

## How the existing system works, per this document

- The contract accepts `[GENERAL]` at any severity. The validator checks citation shape and link host, not whether the id exists.
- Uncovered findings therefore count toward requesting changes, holding the card, alerting, or planning a review defect.
- `afterRun` parses, labels, screens, validates, posts and resolves the card. A boot sweep can feed it the same reply again.
- The pull request context, including catalog facts, is held in memory and lost on restart.
- AI profiles provide the storage and admin-gate pattern to copy.

I could paraphrase every section. Where the paraphrase conflicts with the code, there is a finding below.

## Findings

### The notice does reach the pull request's author - Severity: Blocker
- Affected scope: §5 "The notice"; §2; §8 change list
- Finding: The design says `policy:proposal` "never" reaches the pull request's author. The code does the opposite.
  - `whoFor` (`dashboard/notify.go:179-188`) treats only `review:`, `pr:` and `automation:` kinds as author lines. Any other kind on a pull request card goes to the first commit author, normally the same person.
  - `notifyOnWants` (`dashboard/contacts.go:336-339`) accepts every kind for a contact with no opt-in list.
  - The developer would be sent what §2 says stays inside GAOS. Adding the kind to `contacts.go:99` does not prevent this, and `notify.go` is not in the change list.
- Recommendation: Decide the recipient (group, default recipient or bell only). Add the `whoFor` or `bellOnlyKinds` change and its file to §8. Add a test with a commit author who has a contact.

### Operator decisions emit no event, against BR-02 and D-092 - Severity: Blocker
- Affected scope: §5 "No event type is added"
- Finding: The design justifies raising no event by "the row is state, like `PullRequest`". It addresses only BR-05.
  - BR-02 says every change emits an event.
  - D-092 (`pustaka/docs/product/decision-log.html:1997-1999`) exempts `PullRequest` rows only as a cache of GitHub's state, and adds "every decision of an operator emits one".
  - Approve, add, dismiss and reopen are operator decisions on state that exists only in GAOS.
  - The cited pattern also differs: `SaveAIProfile` raises an event through `raiseLocked` (`dashboard/aiprofiles.go:532`).
  - Because the row keeps only the last `changedBy`, a reopen erases who decided before.
- Recommendation: State a BR-02 position. Either raise an existing event type for each decision, as AI profiles do, or record an explicit amendment of BR-02 and D-092 for the operator to approve.

### Proposal kind is undefined when the context is lost - Severity: Major
- Affected scope: §4 table and step 2; §5 `kind`; TC-1307
- Finding: With the context lost, `[GENERAL]` is still sorted and recorded. But `PolicyKind` lives in the lost `prContext`, while `RecordPolicyGaps` requires a kind and the row allows only `be`, `fe` or `auto`. Same-title matching and the draft prefix also depend on it.
- Recommendation: Say how the kind is recovered, for example from `repoKind` and the card's role through `policyKindFor`, and what happens if that fails.

### A failed post records the same gaps again on restart - Severity: Major
- Affected scope: §4 steps 4-6; §5 "Replay"
- Finding: Step 4 records nothing for a refused review "because a restart writes the findings anew". The same applies to exits after recording in step 5: `github-not-configured`, a stale commit, any forge error (`dashboard/prreview.go:744-826`) and the split's secret hold (`:793`). *Review now* restarts a failed review, and the new wording gives a new key. The result is an extra occurrence, or a second proposal and notice.
- Recommendation: Record after the post succeeds, or make a re-run of the same card replace its earlier occurrences. Otherwise, state the duplicate as an accepted limit.

### "Citation" has two definitions - Severity: Major
- Affected scope: Terms; §4; TC-1304
- Finding: Terms defines a citation as the first `policyCitationRe` match in the finding's text. TC-1304 requires that a citation inside a code fence does not decide. The pattern matches ordinary code such as `[N-1]`, so the two rules give different results. `validatePolicyReview` (`dashboard/prreview.go:385-386`) and the backtest (`dashboard/reviewbacktest.go:279`) both read fenced text.
- Recommendation: Define the citation as the first match outside code fences. Say whether the validator and the backtest use the same helper.

### A removed finding can still set the review's severity - Severity: Major
- Affected scope: §4, `kept.Severity`
- Finding: If any kept finding has no tag, `kept.Severity` falls back to the review's own severity. That value may come from the removed gap. One untagged covered finding beside a critical `[GENERAL]` would then request changes, hold the card and alert. This is problem 3 of §1.
- Recommendation: Define a fallback that excludes removed findings, such as the cited policy's `violation_severity`. Otherwise, state this as accepted, and test it.

### The policy draft uses the wrong automation prefix - Severity: Major
- Affected scope: §6 "Policy draft"
- Finding: The draft prefix is given as `GO`, `FE` or `AUTO`. The reviewer contract uses `AT-XXX` for the automation catalog (`dashboard/prreview.go:188-200`). `AUTO-001` appears only in a test fixture (`dashboard/codingpolicy_test.go:359`).
- Recommendation: Use `AT`, derived from `policyShapes` so the two cannot drift, or show evidence that the published ids use `AUTO`.

### Affected business rules are not named - Severity: Major
- Affected scope: §8, the `product/brd.html` row; §11
- Finding: The design lists `brd.html` but names no rule to add or amend. Hiding a critical finding changes the effect of three:
  - BR-61: changes are requested on a medium or worse finding.
  - BR-68: a high or critical review sends its findings to the default recipient.
  - BR-69: a high or critical review of an agent's pull request hands it to a person.
- Recommendation: Give the text of the new rule and list each amended rule and decision. State that an agent's pull request with only an uncovered critical bug is no longer handed to a person.

### Manual proposals are under-specified - Severity: Nit
- Affected scope: §5 `AddPolicyProposal`; §6 "Add a proposal"
- Finding: It does not say whether a typed proposal is subject to the same-title match and the 200-open cap, whether overlong text is cut or refused, or whether it sends a notice.
- Recommendation: Add one sentence for each.

### A crash can lose the only notice - Severity: Nit
- Affected scope: §5 "Replay" and "New"
- Finding: If the process stops between recording and notifying, the replay finds the key and stays silent. The design covers double counting but not this. `RecordPolicyGaps` also has no stated return value, so it is unclear how the caller learns which proposals are new.
- Recommendation: Give the return type and state the limit.

### Backtest without a catalog - Severity: Nit
- Affected scope: §7
- Finding: A case with no `kind` has a nil catalog. Passing that as `known = nil` would sort `[GENERAL]` as if the context were lost, while production does not sort such a review. The claim that an uncovered finding cannot reach `kept` also fails for an invented id when `known` is nil.
- Recommendation: Say that sorting is skipped without a catalog, and limit the claim to a given catalog.

### Existing tests are missing from the change list - Severity: Nit
- Affected scope: §8
- Finding: No test file is listed. `dashboard/schema_test.go:49` must change by the design's own text. `dashboard/urls_test.go:233` pins the page-route count at 15, so a new page breaks it.
- Recommendation: List the new and amended test files.

### Project terms and a double meaning - Severity: Nit
- Affected scope: Terms; §1; §5; §6
- Finding: "Card", "packet", "review defect", "holds the card" and "Blueprint"-style references to decisions are used without a definition or link. "Replay" means a reply handled twice in §5 and the read-only history view in §6 and TC-1312.
- Recommendation: Add short definitions, and call the §5 case "repeat delivery".

### One anchor is off - Severity: Nit
- Affected scope: §1 item 3
- Finding: `prreview.go:825` is the return after a failed post. The hold and alert are at `:829-837`.
- Recommendation: Correct the line reference.

## Checked and sound

- The other `file:line` anchors I opened match the code, within a line or two.
- The test arithmetic agrees with the current counts, and TC-1301 is the last case in use.
- The cross-origin and read-only checks are in the gate, as claimed.
- The alternatives and non-goals are real and clearly stated.
- Not verifiable here: the operator's backtest figure, which the document labels as such, and the operator's acceptance of hidden bugs.

Counts: B=2 M=6 N=6
