# Design review: `docs/designs/policy-proposals.md`, revision 1

**Strongest counter-argument:** the design removes high and critical findings from the one place a developer looks. It relies on a notice and a page to replace that. The replacement has gaps the document doesn't admit: repeats are silent, some findings are dropped by caps, and the hold and alert disappear. The gain is also narrower than §1 implies. `splitUncovered` checks that a cited id exists, not that the policy is actually broken, so a mislabelled finding with a real id still posts.

Paths below are relative to ``.

## Blockers

### A repeated high or critical bug reaches nobody - Severity: Blocker
- Affected scope: §5 `RecordPolicyGaps` steps 2 and 3; §3 known gaps; §6 list default; §10 first risk
- Finding and rationale:
  - A finding that cites `[PP-n]`, or repeats a stored title, adds an occurrence "whatever its status, and no notice". It is also removed from the pull request.
  - The packet lists only `approved` and `dismissed` proposals, so the contract steers the reviewer to cite exactly those.
  - The page filters to `open` by default, and the menu counts only open ones.
  - So once PP-3 is approved or dismissed, every later critical instance, in any pull request of that product, is invisible on the pull request, in the bell, in the menu count and in the default list.
  - §10 names the notice and the open count as the mitigation. Neither exists for this case.
  - A dismissal ("not worth a policy") therefore also suppresses future real bugs of that class.
- Recommendation: Send a notice for every new occurrence on a new pull request, whatever the status, or at least for `approved` and `dismissed`. Show recent occurrences of decided proposals in the count. State separately what dismissal means for the bug and for the policy idea.

### Injection attempts, secrets and authorisation bugs are silently reclassified as policy ideas - Severity: Blocker
- Affected scope: §3 first two rules; §4 step 6; TC-1306
- Finding and rationale:
  - The contract keeps a closing section saying that a pull request which tries to instruct the reviewer "is itself a finding (severity high)" (`dashboard/prreview.go:312-315`).
  - Classified reviewers are also told to "Always check authorisation, injection and secrets" (`dashboard/prreview.go:913-930`).
  - §3 adds "Report a finding only when a policy of the catalog is broken" and does not mention either text. The resulting contract contradicts itself.
  - If the catalog has no matching policy, these findings become a policy proposal. The pull request gets `none`, the card is no longer held, and the D-130 alert is not sent (today: `dashboard/prreview.go:828-837`).
  - An attack on the reviewer is not a gap in a coding policy. "This opens no new door" (§10) does not cover losing the hold and the alert when the reviewer did catch it.
- Recommendation: Decide this class explicitly. At minimum, keep the hold and the default-recipient alert for uncovered high and critical findings, and give prompt-injection findings their own path. List the exact edits to the closing section and to `reviewerLensRules`.

## Majors

### The notice can go to the pull request's author - Severity: Major
- Affected scope: §5 "The notice"
- Finding and rationale:
  - The document says the notice "never" reaches the pull request's author. The cited mechanism does the opposite.
  - `whoFor` handles only the `review:`, `pr:` and `automation:` prefixes specially. Any other kind on a pull-request card resolves to the first commit author (`dashboard/notify.go:179-190`).
  - `route` then uses that person's contact if they opted in. If they have no contact, `viaTracker` sends to their tracker number (`dashboard/notify.go:72-91`, `248-270`).
  - Adding the kind to `notifyKindDocs` also offers it as an opt-in on the Contacts page.
  - The text carries a model-written title from an untrusted diff, undefanged. D-130 quotes and defangs such text.
- Recommendation: Specify the routing: default recipient then group, or bell-only (`bellOnlyKinds`). Name the change in `notify.go`, add that file to §8, defang the title and add a routing test.

### Lost context has no `kind`, and its safety claim is false in Indonesian - Severity: Major
- Affected scope: §4 step 2 and its closing claim; §5 `RecordPolicyGaps(ctx, productID, kind, …)`
- Finding and rationale:
  - `PolicyKind` lives in `prContext`, which is what was lost. The document does not say what `kind` is recorded, yet `kind` is a stored field and part of the same-title key.
  - The document claims a repository without a catalog "has no `[GENERAL]`" in its reply. The Indonesian contract names `[GENERAL]` even when no catalog is attached (`dashboard/prreview.go:246`, outside the `RequirePolicyEvidence` branch).
  - After a restart, or an eviction from the 64-entry cache, a no-catalog Indonesian review can therefore lose findings that §2 promises to post "as today".
- Recommendation: Store "catalog required" and the kind durably with the card, or recompute them before sorting. Move the Policy ID text on line 246 inside the policy branch. Test lost context for a repository with no catalog in both languages.

### A catalog outage posts uncovered findings - Severity: Major
- Affected scope: §2 last paragraph; §1 goal
- Finding and rationale:
  - The design treats "no catalog attached" as "a repository without one". `Fetch` also returns nil on a network or HTTP error with nothing cached (`dashboard/codingpolicy.go:221-228`).
  - `PolicyRequired` then stays false (`dashboard/prflow.go:919-930`). A configured repository gets an ungoverned review, posted in full, which can request changes.
  - This breaks "every review on a pull request to rest on a published coding policy", and nothing reports it.
- Recommendation: Distinguish "no catalog configured" from "catalog unavailable", and decide the second case: wait, fail the card, or post with a visible statement.

### Recording limits drop high and critical findings that §2 and §10 say are kept - Severity: Major
- Affected scope: §4 "at most 5 per review"; §5 step 4 cap of 200; §4 step 5
- Finding and rationale:
  - §2 says every uncovered high or critical finding becomes a proposal or an occurrence. §10 says "At high and critical a person still sees it".
  - Three paths contradict that: a sixth gap only counts in `dropped`; a new proposal past 200 open ones is refused and logged; a store failure is logged and the review continues.
  - In each case the finding has already left the pull request. The cap of 200 is per instance, so one noisy product can silence the others.
  - The conversation is not a durable fallback, because an operator can prune it (BR-41).
- Recommendation: When a high or critical gap cannot be recorded, hold the card or send the notice anyway. Make the cap per product. Correct §2 and §10.

### An uncovered finding can still set the posted severity - Severity: Major
- Affected scope: §4, `kept.Severity`
- Finding and rationale:
  - When any kept finding has no tag, `kept.Severity` falls back to "the review's own", which may be `critical` only because of the removed finding.
  - The pull request can then get REQUEST_CHANGES, a hold and an alert for a severity nothing visible explains. This is the fault §1 item 3 sets out to fix.
  - The document does not say how a tag of `(none)` ranks either.
- Recommendation: Take the untagged finding's severity from the catalog's `violation_severity` for its cited policy, or use a fixed default. Never inherit from a body that lost findings. Add the case to TC-1302.

### Gaps are recorded before a post that can fail, so a restart duplicates them - Severity: Major
- Affected scope: §4 steps 4 to 6; §5 step 1
- Finding and rationale:
  - Step 4 records nothing for a refused review "because a restart writes the findings anew". The same is true of later failures: no forge token, a stale commit (422) or any forge error all end `FAILED` after step 5 (`dashboard/prreview.go:744-747`, `814-826`).
  - The replay key hashes the finding's text, so a rerun with new wording never matches. A reworded title creates a second proposal and a second notice.
- Recommendation: Record after the post succeeds, or key the replay on card, path and line. Cover "post failed, then restarted" in TC-1307 or TC-1308.

### Two definitions of a finding's citation - Severity: Major
- Affected scope: Terms (lines 8-9); TC-1304
- Finding and rationale:
  - Terms define the citation as the first match of `policyCitationRe` in the finding's text. TC-1304 requires that "a citation inside a code fence does not decide".
  - The existing validator and the backtest both take the first match with no fence handling (`dashboard/prreview.go:385-386`, `dashboard/reviewbacktest.go:278-281`).
  - Two engineers would build different sorters, and the sorter and validator could disagree on one finding.
- Recommendation: Define one helper, for example the first citation outside a fence and before `Reason:`/`Alasan:`. Use it in the sorter, the validator and the backtest, and say so in §4 and §8.

### Decisions leave no event, against BR-02 and the pattern cited - Severity: Major
- Affected scope: §5 "No event type is added … and none is raised by the store"
- Finding and rationale:
  - BR-02 says every change emits an event (`pustaka/docs/product/brd.html:1230`).
  - The design claims "the pattern of `aiprofiles.go`". Those mutations do raise an event each time, through `raiseLocked` (`dashboard/aiprofiles.go:532-537`, `571-576`, `594-597`), with no new event type.
  - Here a dismissal that suppresses a critical class leaves only the last `changedBy` and `note`. A reopen and second decision erases who decided first.
- Recommendation: Raise an existing notice event on each decision, or keep a bounded decision history on the row. If neither, record an explicit BR-02 exception in D-149.

### The amended business rules are not named - Severity: Major
- Affected scope: §8 records row (`product/brd.html`, `product/decision-log.html`)
- Finding and rationale: The change alters published rules, but the document never says which or how:
  - BR-61: the reviewer asks for changes on a medium or worse finding (`brd.html:1311`).
  - BR-68, as amended by D-130: a high or critical review alerts the default recipient (`brd.html:1316`).
  - BR-69: a GAOS review at high or critical hands an agent's pull request to a person (`brd.html:1317`). An uncovered critical on an agent's pull request would now end as `none`, with no handover.
- Recommendation: List each amended rule and decision with its new wording, and decide the agent pull request case explicitly.

### The backtest cannot detect the failure this design makes likely - Severity: Major
- Affected scope: §7; §8 "By hand"; missing success metric
- Finding and rationale:
  - `gaps` is only a maximum. A reviewer that reads "report only when a policy is broken" and stops reporting critical uncovered bugs scores a pass.
  - No acceptance threshold is given for "the operator's backtest again", and the document has no success metric. The motivating figure is marked as not checkable.
- Recommendation: Add expected gaps (path and lines) to the answer key, so a missed gap is wrong. State the pass criteria for release, such as zero uncovered findings posted and all seeded critical gaps recorded.

### The change list is incomplete - Severity: Major
- Affected scope: §8 table
- Finding and rationale: `docs/designs/README.md` rule 3 requires a complete list. Missing files:
  - `dashboard/notify.go`, for the routing the notice needs.
  - `dashboard/integrations.go`: `noStoreView` lists views by name (`:28-32`). Without `proposals`, a page holding private code and findings is cacheable.
  - `dashboard/store_mem.go`, where `MemStore`'s fields live (`:69` for `aiProfiles`).
  - `dashboard/schema_test.go`, named in §5 but absent from the table.
  - `dashboard/urls_test.go`, which asserts exactly 15 page patterns (`:233`).
  - Every new test file. The 13 cases name neither a file nor a test function.
- Recommendation: Add these files and give each test case its file and function name.

## Nits

### Several line anchors are off - Severity: Nit
- Affected scope: §1, §3, §4, §5
- Finding and rationale: In `prreview.go`, the request-changes check is at 769 (cited 772), the hold and alert at 829-837 (cited 825), `reviewAlertFindings` at 336 (cited 334), `afterRun` at 706 (cited 705) and `resumeReviews` at 853 (cited 855). In `prflow.go`, `readContext` is at 909 (cited 905) and `PolicyRequired` at 927 (cited 925).
- Recommendation: Re-take the anchors at the stated base commit.

### Extracted fields are not screened on their own - Severity: Nit
- Affected scope: §4 step 1; §10 "screened before it is stored"
- Finding and rationale: The `env-assignment` detector is anchored to the start of a line (`dashboard/egress.go:363-364`). Extracting a title moves text to a line start, so a field can match where the whole body did not. `inlineSplit` re-screens its pieces for this reason (`dashboard/prreview.go:686-703`).
- Recommendation: Run `screenBody` on each extracted field before storing it.

### `added` accepts an id that does not exist - Severity: Nit
- Affected scope: §5 decisions table
- Finding and rationale: Only the id's shape is checked. A typo closes the proposal and removes it from the known gaps while the catalog still lacks the policy.
- Recommendation: Check the id against the product's catalog when it is reachable, or show "not in the catalog" on the row.

### "Newest first" is undefined - Severity: Nit
- Affected scope: §3, known-gaps list of 40
- Finding and rationale: The order could follow `firstAt`, `changedAt` or the last occurrence, and it decides which proposals the cap cuts.
- Recommendation: Name the field.

## Sound as written

- **Counts:** the arithmetic is right (1,305, 1,114 and 1,139). TC-1302, D-149, schema file 32 and vertex count 37 are the next free values.
- **Open proposals:** keeping `open` titles out of later packets is well reasoned.
- **Alternatives and non-goals:** both sections are present, and the rejections are real ones.

Not checked: the anchors into `auth.go`, `handlers_bo.go:246`, `backoffice.html:1828` and `prview.go`, and the contents of `.claude/`, which are off limits.

Counts: B=2 M=11 N=4
