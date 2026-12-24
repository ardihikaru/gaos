# Analytics: comprehension review, round 1 (2026-12-24)

Reviewed: `docs/designs/analytics.md`, revision 1.

**Verdict:** the design is mostly accurate and can be paraphrased throughout, with no Blocker. Five Major findings concern what gets counted and whether the page's numbers can be trusted.

## What this proposes

1. **Counting rule.** A violation is one distinct (repository, pull request, policy code, file path). It is dated at the first review that reported it and carries the worst severity reported.
2. **Storage.** One `ReviewTally` row per posted reviewer card, in a new vertex type loaded at start. `afterRun` writes it after a post. A throttled backfill, run once per start, rebuilds rows for old reviews from the stored replies.
3. **Visibility.** Every signed-in account sees forge logins. Only auto-fix admins also see the tracker's display name, which is looked up in memory and never stored.
4. **Page.** `/analytics` is server-rendered, filtered by period and repository. It shows four figures, a time chart, bars per repository and per developer, the top 10 policies, and a heatmap.
5. **The rest.** File list, tests, alternatives, limits and non-goals.

## How the existing system works, per this document

- Findings exist only inside reply text. The start does not load that text, because bulk reads of large texts exhausted the database heap.
- The author sits on a pull-request row that is pruned about 30 days after its last read.
- One card is one review. Re-reviews are separate cards and repeat the points still open.
- The tracker directory maps verified logins to people. BR-63 limits its per-person table to auto-fix admins.

The cited locations I opened match the code, including `cardPosted`, `reviewRound`, `artifactBodies`, `prViewerIsAdmin`, `gaosOpened`, `writeResult`, the slice-load comment and the menu line. D-163 and TC-1438 are free in the decision log and test plan. I did not check that v0.123.0 is free.

## Findings

### Old reviews count findings GAOS never posted - Severity: Major
- Affected scope: §2 first sentence; §3 "Old reviews", steps 2 and 3; §9 second bullet
- Finding: §2 counts only what is in "the reviews that reached the forge". New rows use the sorted `rv.Body`, but the backfill parses the raw reply. `sortReview` (`dashboard/policygap.go:183-193`) removes every finding whose code is not in the catalog: high and critical ones become gaps, low and medium ones are dropped. The backfill calls `findingCitation(item, nil)`, so it counts all of these when the code looks like `GO-nnn`. §9 admits this only for "a serious finding". Old and new periods are therefore counted by different rules, which skews the trend and the top 10.
- Recommendation: Apply the same rule to old replies, for example by skipping codes absent from the current catalog, and say what happens to retired policies. Otherwise, correct §9 to cover every severity and mark backfilled periods on the page.

### A clean review's "(none)" items become medium violations - Severity: Major
- Affected scope: §3 "Parsing"; §2 "Not counted"
- Finding: §3 turns a severity of `none` into `medium`. In a clean review it skips only an item with "neither a severity nor `none`". An item such as `1. … [GO-502] checked (none)` in a clean review is therefore stored as a medium violation. §2 says such items are not counted, and `sortReview` (`policygap.go:180`) skips both the empty and the `none` case. Raw replies in the backfill are exposed to this.
- Recommendation: Write: "In a review of severity `none`, an item whose own severity is missing or `none` is skipped." Add that case to the parsing test.

### The review denominators are not defined - Severity: Major
- Affected scope: §5 items 1 and 3; §3 `Unread`; §9 first bullet
- Finding: Three of the four figures depend on "reviewed pull requests", but several cases are open:
  - whether `Unread` reviews are in the denominator (if so, they read as clean and lower the rate);
  - which period a pull request belongs to when it was reviewed in two, since its violations count only in the first;
  - whether "N reviews" in item 3 means cards or pull requests;
  - what the change shows when the previous period is zero.

  Two engineers would produce different numbers, which `docs/designs/README.md` rule 6 forbids.
- Recommendation: Define each figure as a formula over tally rows. Exclude pull requests whose only reviews are `Unread`, and state the zero-baseline text.

### Repositories without a policy catalog look compliant - Severity: Major
- Affected scope: §3 `ReviewTally`; §5 items 1 and 3
- Finding: `policyFacts` returns nil when no catalog applies (`policygap.go:390-408`). Those reviews are posted without being asked for a policy code. Their rows have no findings, so the page says "No policy violation recorded in N reviews" for a repository never checked against a policy. They also lower the overall violation share. The row has no field to tell the two cases apart.
- Recommendation: Store whether a catalog was attached (`facts != nil` in `afterRun`), and define the value for old reviews, where it may be unknown. Leave unchecked reviews out of the rates and give them their own wording.

### An incomplete backfill is not shown and waits for a restart - Severity: Major
- Affected scope: §3 "Old reviews" step 4 and "New reviews"; §5
- Finding: The backfill runs once per start and ends on any waiting write or database error. One brief outage leaves history missing until the next restart, whenever that is. A failed save of a new review waits the same way. A batch that always fails would stop every start at the same place. Nothing on the page says reviews are missing, so partial totals and trends look complete.
- Recommendation: Pause and retry within the same process, and skip and log a batch that keeps failing. Show "N posted reviews not counted yet" while posted cards without a row exist.

### Heatmap steps do not add up - Severity: Nit
- Affected scope: §5 item 5; §5 "Form"
- Finding: Cells have "five steps" and the ramp is `--heat-1` to `--heat-5`, but the steps are "quarters of the largest cell" and zero is empty. Quarters give four coloured steps.
- Recommendation: Use fifths, or four colours plus empty, and state the boundaries.

### Severity is stored but never shown, and its fallback differs from the review's - Severity: Nit
- Affected scope: §2 second bullet; §3 "Parsing"; §5
- Finding: No page element uses severity. The fallback is also not the one the review uses: `sortReview` takes the policy's own severity when the tag is missing and `low` for `none` (`policygap.go:194-200`), while the tally always uses `medium`.
- Recommendation: Say what the field is for, or drop it. If it stays, align the fallback or explain the difference.

### Findings without a path merge into one - Severity: Nit
- Affected scope: §2 "One violation"; §3 `Path`
- Finding: `Path` may be empty, because `itemAnchor` fails without a `path:line`. All such findings for one code in one pull request then share a key and count once, even if they concern different files. The document mentions merging only within one file.
- Recommendation: State this rule in §2 and in the page's note.

### The source of policy titles is ambiguous - Severity: Nit
- Affected scope: §5 "Titles come from the policy catalogs"
- Finding: A catalog is read per kind, owner and repository (`codingpolicy.go:249`). The design does not say which are read to fill the map, or which title wins if two repositories' catalogs differ for one code.
- Recommendation: Name the kinds and repositories queried, the map's key and the tie rule.

The visibility rules in §4 are consistent with BR-63, and §8 and §10 are solid.

Reviewed file: `docs/designs/analytics.md`

Counts: B=0 M=5 N=4
