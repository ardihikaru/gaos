# Analytics: architecture review, round 1 (2026-12-24)

Reviewed: `docs/designs/analytics.md`, revision 1.

## Design review: `analytics.md`, revision 1

The storage approach holds up. Small derived rows, paged loading and bounded reply reads fit the repository. The main weakness is that the numbers on the page would not mean what §2 says they mean.

### Old reviews are counted with findings nobody ever posted - Severity: Major
- Affected scope: §2 ("in the reviews that reached the forge"), §3 Parsing and Old reviews, §9 second bullet
- Finding and rationale:
  - The backfill parses the raw reply with `findingCitation(item, nil)`. What was posted is the output of `sortReview`, which takes off every finding whose id is not in the catalog (`dashboard/policygap.go:183-192`). BR-80 requires this.
  - A low or medium finding with an invented or retired `GO-nnn` was dropped and never posted, but the backfill counts it. A serious one became a policy proposal, and the backfill counts that too.
  - §9 admits only the serious case.
  - The repository already handles this problem: `reviewPoints` uses the prompt to leave out ids the catalog did not have (`dashboard/rereview.go:485-506`). The design does not mention it.
  - The result is a per-developer ranking that includes accusations the developer never saw.
- Recommendation: Reconstruct what was posted. Either check ids against the stored prompt, one card at a time so the memory bound holds, or read GAOS's own review back from the forge. If neither is acceptable, mark such rows as unverified, keep them out of "By developer", and correct §2 and §9.

### New reviews ignore the catalog that is in hand - Severity: Major
- Affected scope: §3 "New reviews" and "Parsing"
- Finding and rationale:
  - `tallyFindings(severity, body)` has no catalog parameter, although `afterRun` holds `facts.IDs` at that point (`dashboard/prreview.go:846-889`).
  - With `nil`, `findingCitation` returns the first id of any shape in the head. With the catalog it returns the first known id (`policygap.go:129-141`). A posted finding headed `[GO-999] [GO-502]` was kept because of GO-502 but would be tallied as GO-999.
  - The severity rules differ as well. `sortReview` gives a missing tag the policy's own severity and turns `none` into `low` (`policygap.go:194-200`). The design turns both into `medium`.
- Recommendation: Use `tallyFindings(severity, body, known)`, pass `facts.IDs` for new reviews, and reuse `sortReview`'s severity rule. Add a test with two ids in one head.

### The rate figures have no defined denominator - Severity: Major
- Affected scope: §2, §5 item 1 and item 3
- Finding and rationale:
  - A violation is dated by the earliest review that reported it. The design never says which date places a *reviewed pull request* in a period.
  - Take a pull request first reviewed on day 31 and re-reviewed today. By one reading it counts as reviewed in this period with no violation, because its violations belong to the previous one. That lowers both "share with a violation" and "violations per reviewed pull request".
  - It is also unstated whether `Unread` rows are in the denominator. If they are, every pruned review looks clean.
  - Two engineers would produce different numbers, which breaks rule 6 of `docs/designs/README.md`.
- Recommendation: Define the pull request's date, for example its first posted review. Exclude pull requests whose reviews are all unread. State how a pull request with both read and unread reviews counts. Add a test that crosses a period edge.

### The backfill can stall, and the page does not say so - Severity: Major
- Affected scope: §3 "Old reviews", steps 3 and 4
- Finding and rationale:
  - The backfill runs once per start and stops on any waiting write or any database error. One brief outage therefore leaves history incomplete until the next restart, which may be weeks away.
  - A failed live save has the same single repair path.
  - The page shows partial totals as if they were complete, and compares them with an equally partial earlier period.
  - Author lookups that can never succeed (a deleted repository, lost access) are retried at every start inside the limit of 300. No order is given, so they can use up the budget before resolvable ones.
- Recommendation: Pause and retry with a backoff instead of ending. Run a periodic pass for missing rows. Show "N older reviews not counted yet" while any remain. Record a permanent author failure, or order lookups by fewest attempts.

### Review content survives a prune without disclosure - Severity: Major
- Affected scope: §3 Storage, §6, §9
- Finding and rationale:
  - Pruning promises to empty the stored reply, and its certificate lists by name what survives: `pruneKept` and `pruneFormText` (`dashboard/conversation.go:87-108`). The code calls this "disclosed rather than discovered".
  - The new row keeps file paths, policy codes, severities and the author, all taken from or tied to that reply. Neither text mentions it, so the certificate and the confirmation form become untrue.
- Recommendation: Decide whether a prune deletes the row's findings or keeps them. If it keeps them, add the row to both texts. Add `conversation.go` to §6, and cover the decision with a test.

### The change list misses files that existing checks will fail on - Severity: Major
- Affected scope: §6, §7 "Done means"
- Finding and rationale:
  - A new vertex type breaks `wantVertexTypes = 37` (`dashboard/schema_test.go:49`).
  - It also breaks the landing page's published figures. `deploy/check-stacks.sh:483-486` compares the `vertex` and `types` values with the schema, and they are in `landing-page/index.html:153`.
  - Neither file is in §6, although §7 requires both checks to pass.
- Recommendation: Add `dashboard/schema_test.go` (38) and `landing-page/index.html` (both figures) to §6.

### Identity rules for the violation key are incomplete - Severity: Nit
- Affected scope: §2 key, §3 `Repo` and `TallyFinding.Path`
- Finding and rationale:
  - `Repo` keeps the card key's spelling, while the rest of the code compares repositories in lower case (`prRefKey`, `dashboard/reviewoutcome.go:68`). Two spellings would split a repository into two cards and count a violation twice.
  - `itemAnchor` returns an empty path when a finding has no readable `path:line` (`dashboard/prinline.go:108-116`). All such findings of one policy in one pull request then become one violation, which the page does not say.
- Recommendation: Compare repositories in lower case and keep one spelling for display. State the rule for an empty path.

### Severity is stored and reconciled but never shown - Severity: Nit
- Affected scope: §2 second bullet, §3 `Severity`, §5
- Finding and rationale: §2 defines a worst-severity rule and §7 tests it, but no element in §5 displays or filters by severity. A reader cannot tell whether a view was forgotten.
- Recommendation: Name where severity appears, or say it is stored for later use and drop the merge rule for now.

### The missing event is justified against the wrong rule - Severity: Nit
- Affected scope: §3 "No event is emitted"
- Finding and rationale: The design cites BR-05, the closed catalog. The rule it departs from is BR-02, "Every change emits an event". `PullRequest` rows already state their position on BR-02 (`dashboard/pullrequests.go:14-16`). The `PolicyProposals` precedent cited for the write path does emit events (`dashboard/policyproposals.go:312`).
- Recommendation: Say that the row is derived data kept outside the event floor, as `PullRequest` is, and record that in D-163.

**Sound as written:** the split between login and tracker name follows BR-63. GitLab logins already carry their prefix, so they cannot match a GitHub person. Run end times are stored in UTC, so the bucket plan works. The claimed decision, test and version numbers follow the current registers.

Counts: B=0 M=6 N=3
