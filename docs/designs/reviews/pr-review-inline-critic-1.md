# Design critique: `docs/designs/pr-review-inline.md` (round 1)

**The case against the design.** It presents itself as "findings on the line, plus a button". In fact it changes three contracts that other code relies on:
- **Review rounds:** round numbers were owned by the revision loop alone.
- **GAOS comment threads:** none existed before, and the revision loop reads replies to them as work requests.
- **"GAOS reviews once":** this sentence is posted on pull requests and published in the docs.

The design says "Nothing else depends on the round" (§5.2) and calls replies harmless (§10). The code refutes both. The backtest also cannot send anything as specified.

### The backtest cannot send, and its route around the AI switch is undecided - Severity: Blocker
- Affected scope: §6 (`-send`, "It builds no store"), change 9, TC-1282
- Finding and rationale:
  - `AIMClient.do` refuses every request when `Switch` is nil or off (`dashboard/aimanager.go:83-84`, `:150`, `:162-166`). The switch state lives in the store, which §6 says is never built. As written, `-send` returns `errAIMOff` for every case.
  - The obvious workaround is to hard-wire a true switch. That breaks BR-77: while the switch is off, GAOS starts no request to ai-manager, and a turn needs both the runner switch and this one (`brd.html:1323`; BR-56 at `:1308`).
  - §6 mentions neither rule. `GAOS_LIVE_OK=1` is checked only by the shell wrapper, so running `dashboard review-backtest -send` directly skips it.
  - §6 also does not say which model, provider or `workspace_id` the request carries, though a score depends on them.
- Recommendation: Decide and write down how the subcommand gets its switch. Either read the real state, or record an explicit operator exception to BR-56 and BR-77 in D-146 and the BRD. Enforce `GAOS_LIVE_OK` in the Go code. Name the model, provider and workspace fields.

### "Review again" silently clears a secret hold - Severity: Major
- Affected scope: Terms ("held"), §5.2 store steps 1 and 3
- Finding and rationale:
  - "Held" is defined as `REVIEW` plus `pr-review:needs-manual`. `HoldReview` sets that same label when a reply contained a secret, with the reason `secret-held` (`dashboard/prflow.go:1068-1090`).
  - The code protects that state on purpose: "a held review must never be finished by a merge" (`:1069`, `:1029`).
  - Step 3 would move such a card to `DONE` and overwrite the reason, because `resolveCardLocked` sets `BlockReason` (`:840`). Nothing was posted for that round, so the "already reviewed this commit" check also lets it through.
- Recommendation: Distinguish the two kinds of hold. Refuse a `secret-held` card with its own message, or require an explicit acknowledgement that is recorded. Add this case to TC-1280.

### A failed diff read still starts the review - Severity: Major
- Affected scope: §5.2, "The handler then calls `fetchContextKey` for the new key, and `startReview`"
- Finding and rationale:
  - `fetchContextKey` returns false when the diff cannot be read (`dashboard/prflow.go:898-903`), and the design does not say what happens then.
  - If the review starts anyway, the packet tells the reviewer to answer `severity: none` because the diff was unavailable (`dashboard/prreview.go:505`). With no cached context there is no commit to pin (`:751-761`), so that empty review is posted unpinned.
  - The next click is then refused with "GAOS already reviewed this commit". The earlier held card has already been closed.
  - `warmContexts` covers a crash, not this path. The `prContextReady` guard is applied to unattended starts (`dashboard/bundles.go:261`).
- Recommendation: Read the files before planning, or skip `startReview` when the fetch fails and tell the operator that the round is planned but not started. Add a test.

### A manual round can swallow a revision-loop round - Severity: Major
- Affected scope: §5.2, "Nothing else depends on the round"
- Finding and rationale:
  - After revision k, the revision loop calls `PlanReReview` with round k+1 (`dashboard/prrevision.go:985`). If that key already exists, it returns the existing card and plans nothing (`:431-434`). `finishRevision` then marks the revision done (`:1015`).
  - Example: a person's pull request gets a manual round 2 and is later labelled `ai-assisted`. Revision 1 pushes and asks for round 2, finds the old finished card, and the pushed commit is never reviewed. BR-69 requires that GAOS "then reviews again" (`brd.html:1315`).
- Recommendation: Give manual rounds their own key namespace, or have the loop allocate the next free round idempotently. If the key changes, check `isReviewerJob`, `reReviewCardsLocked` and `reviewHeld`. Add a test for the label change.

### Replies to inline comments can start a revision - Severity: Major
- Affected scope: §10, "A person's reply on a comment thread is not read by GAOS. True of today's reviews too"
- Finding and rationale:
  - This is false for an agent's pull request. `onReviewed` accepts a person's `COMMENTED` review if the author has write access and the review has at least one inline comment (`dashboard/prrevision.go:533-536`, `:663-690`). Only body-only comments are treated as conversation (`:684`).
  - To my knowledge, GitHub records a reply in a review thread as a `COMMENTED` review with one comment. The author should verify this.
  - Until now GAOS opened no threads of its own. With this change, a maintainer replying "won't fix, intended" could trigger an automatic commit.
- Recommendation: Correct the risk. Either exclude reviews whose comments are all replies (`in_reply_to_id`), or keep agents' pull requests on the single-body post. Test the chosen behaviour.

### Pasted letter case can create a second identity for a pull request - Severity: Major
- Affected scope: §5.1, "a row built from the reference"
- Finding and rationale:
  - `firstLister` and the card precheck ignore case (`dashboard/reviewnow.go:71-95`). The stored key keeps the case it was given (`dashboard/braintown_consumer.go:132-136`), and the planner compares keys exactly (`dashboard/prflow.go:185-191`).
  - If the operator pastes `Owner/Repo` and later events say `owner/repo`, a repeated open event plans a duplicate card. A merge event also fails to find the review card to cancel or finish (`:293-300`).
- Recommendation: After `prepare`, build the key and row from `pr.Base.Repo.FullName`, or from the product's configured entry. Add a mixed-case test to TC-1279.

### An agent's pull request whose review failed has no way forward - Severity: Major
- Affected scope: §5 table (last row), §5.2 "an agent's pull request" refusal
- Finding and rationale:
  - §5 promises a review on request "for every open pull request", including when "its review failed". §5.2 then refuses every agent's pull request because "its reviews follow its revisions".
  - A revision needs an actionable review. If the first review ended `review-unreadable`, `review-missing-policy-evidence` or in a post error, GAOS posted nothing. Without a person's review, no revision and no later round will come.
  - A held high or critical card on an agent's pull request is stuck too, because the loop stops at held (`dashboard/prrevision.go:641-644`).
- Recommendation: Allow Review again on an agent's pull request when the latest round failed. Decide the held case explicitly. Otherwise narrow the heading and state the limitation.

### GAOS will keep telling developers it "reviews once" - Severity: Major
- Affected scope: §4.3, §5.2 (`prChangesLine`), change 10
- Finding and rationale:
  - The posted text is "GAOS reviews once. When these points are addressed, a maintainer dismisses this review." (`dashboard/prreview.go:590`). The design keeps it and paraphrases only the second sentence, but the first sentence becomes false.
  - `pustaka/docs/integrations/agents.html:117-119` publishes the same claim and is not in the change list.
  - The practical result is also missing. If round 2 is clean, it posts a `COMMENT`, and the round 1 change request can still block the merge until someone dismisses it.
- Recommendation: Reword the line and update `agents.html`. Tell the operator in the toast or drawer that the earlier change request still needs dismissing.

### The BRD is not in the change list - Severity: Major
- Affected scope: §7, change 10
- Finding and rationale: BR-56 describes a person's start as *Review now* "on a pull request with no review card" (`brd.html:1308`). Review again starts a turn on a pull request that has one, so the rule no longer covers what ships. BR-77 needs an amendment too if the backtest gets an exception.
- Recommendation: Add `product/brd.html` to change 10 and state the BR-56 amendment in the design.

### The "already reviewed" check fails open on a full page - Severity: Major
- Affected scope: §5.2, "No such review … means the review may run"
- Finding and rationale:
  - `pullReviews` reads one page of 100, and its file says a full page must be treated as possibly truncated and refused (`dashboard/github_reviews.go:12-17`, `:47-55`).
  - The design treats a missing review as permission to run. On a busy pull request, GAOS would spend another turn on a commit it already reviewed. Threads make long review lists more likely.
- Recommendation: Refuse when the list has `ghListMax` entries, or read every page. State which.

### Blocked and stranded cards are reported as "under way" - Severity: Nit
- Affected scope: §5.2 checks, "the latest round is still planned or running"
- Finding and rationale: The latest card can also be `BLOCKED`, which `startReview` itself reports (`dashboard/reviewnow.go:382`). It can also sit in `REVIEW` without the label when its stored reply was pruned (`dashboard/prreview.go:817-819`). Neither is under way.
- Recommendation: List every status with its answer, and point blocked cards to the board.

### "Substrings of a text that was already screened" is not accurate - Severity: Nit
- Affected scope: §4.3
- Finding and rationale: The split adds a heading, removes anchors, dedents and truncates. The `env-assignment` detector is anchored to the start of a line (`dashboard/egress.go:356-357`), so removing `path:line` can expose a match that the first pass missed.
- Recommendation: Run `screenBody` again on the summary and on each comment, and hold the review on a match.

### Item splitting differs from the policy check - Severity: Nit
- Affected scope: §4.2 step 1
- Finding and rationale: `splitReview` ignores numbered lines inside code fences. `validatePolicyReview` and `reviewAlertFindings` do not (`dashboard/prreview.go:333-336`, `:375-381`). The same body can therefore count as a different number of findings.
- Recommendation: Use one shared item splitter in all three places.

### Policy numbers are inconsistent and cannot be checked - Severity: Nit
- Affected scope: §1 item 1, §2 table
- Finding and rationale:
  - §1 says the backend catalog has 47 rules and §2 says 48, both dated 2026-12-22.
  - The backend fits the `NoExample` tier with only 272 bytes to spare (49,152 − 48,880). One more policy would start removing cues, and the design does not say so.
  - "Byte for byte" the same as today also conflicts with the new rune-boundary cuts.
- Recommendation: Explain 47 versus 48, label the sizes as operator measurements, and state the headroom.

### GitHub behaviour is asserted without a source - Severity: Nit
- Affected scope: §4.1, §4.3 ("A rejected review creates nothing on GitHub, so this cannot post twice")
- Finding and rationale: The no-double-post guarantee rests on this claim. `docs/designs/README.md` rule 2 requires an anchor or an "assumption" label.
- Recommendation: Cite GitHub's documentation or a recorded live test, or label it an assumption.

### GitLab support by reference is unclear - Severity: Nit
- Affected scope: §5.1
- Finding and rationale: Merge request URLs are refused, but `owner/repo#n` may still accept a GitLab entry, because `parsePRRef` does (`dashboard/api_tasks.go:42-53`). The refusal text mentions GitHub only.
- Recommendation: Say whether a GitLab reference is accepted, and test it in TC-1278.

**Solid sections**
- The test arithmetic in §8 follows from its list (13 cases, 12 Go tests), and the starting totals match the README.
- The tier-raising passes in §2 preserve today's D-143 rule-plus-fix detail.
- Falling back once to a single body on a 422 is a sound approach, subject to the assumption above.
- The alternatives and non-goals are real.

Counts: B=1 M=9 N=6
