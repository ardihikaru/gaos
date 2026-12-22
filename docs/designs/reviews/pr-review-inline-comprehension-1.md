## What this proposes

In the order the document gives it:

1. **Richer policy part (§2).** Each entry gains `Applies to` and `Look for` lines, and rules are cut at 700 bytes instead of 420. There are two new detail tiers. The renderer picks the richest tier that fits 48 KiB, then raises individual entries in passes.
2. **Contract additions (§3).** The reviewer checks each policy whose scope covers a file, reports only added or changed lines, and starts each finding with one `path:line`.
3. **Inline comments (§4).** GAOS works out which new-side lines the diff shows. It splits the screened body into at most 30 line comments plus a summary, and posts them as one GitHub review. A 422 falls back to one post of the whole body.
4. **Reviews on request (§5).** An admin can paste a pull request reference that GAOS has no row for. An admin can also press *Review again* on a person's pull request, which closes a held card and plans round k+1 in one store operation.
5. **Offline backtest (§6).** A subcommand scores reviewer replies against answer keys and never posts.

## How the existing system works, per this document

- The policy part cuts rules at 420 bytes and omits the scope and the detection cue.
- A review is one body pinned to the reviewed commit. A 422 means the commit is gone and ends the card as stale.
- *Review now* refuses any pull request that already has a reviewer card. A `high` finding leaves its card held.
- Agents' pull requests get later rounds from the revision loop. That loop reads both review bodies and inline comments.
- GitLab's client lists no reviews. This is wrong; see the findings.

## Findings

### The revision loop does not see every finding in full - Severity: Major
- Affected scope: §4.4, first bullet
- Finding: The document says the loop "still sees every finding in full, plus the bullets". `PlanRevision` passes the text through `screenDefectText` (`dashboard/prrevision.go:338`), which cuts it to `defectMaxExcerpt`, 4 KiB (`dashboard/defects.go:64`, `:314`). `renderFindings` writes the body before the comments. The new bullets, up to 30 at about 200 bytes plus a path, can therefore use the whole budget. The reasons and example fixes, now only in the comments, are cut. The existing cut becomes worse, and the fixer may receive headlines only.
- Recommendation: State the 4 KiB limit and choose a remedy. Options are to render comments first and drop the bullets for GAOS's own reviews, to keep agents' pull requests on one body, or to raise the cap. Add a test with several long findings.

### Review again closes a secret-held card - Severity: Major
- Affected scope: Terms ("held"); §5.2 store step 3
- Finding: "Held" is defined by the label alone, which covers two cases: a posted high or critical review, and a review withheld because its reply matched a secret detector. `HoldReview` marks the second with `RuleSecretHeld`, and the code says it must never be finished by a merge (`dashboard/prflow.go:1022-1031`, `:1068-1081`). Step 3 moves it to `DONE`, and `resolveCardLocked` overwrites the `secret-held` reason (`:840`). The document does not mention this case.
- Recommendation: Decide it explicitly. Either refuse *Review again* on a secret-held card with its own message, or allow it, say why, and keep the evidence. Add the case to TC-1280.

### A failed diff read can still start a review with no diff - Severity: Major
- Affected scope: §5.2, "The handler then calls `fetchContextKey` … and `startReview`"
- Finding: `fetchContextKey` returns false when the files cannot be read (`dashboard/prflow.go:899-902`). The document covers only a crash at this point, not a false return. If `startReview` runs anyway, the packet tells the reviewer to answer `severity: none` because the diff was unavailable (`dashboard/prreview.go:505`). By then the held card is closed. If that empty review is posted on the current head, the next click is refused with "GAOS already reviewed this commit".
- Recommendation: Say that a false return does not start the card. The card stays planned for `warmContexts`, and the admin gets a defined message. Alternatively, read the context before planning. Add a test.

### A held agent pull request has no way forward, and the refusal is untrue - Severity: Major
- Affected scope: §5.2 table, "an agent's pull request"; §1 item 3
- Finding: The refusal says "its reviews follow its revisions". When a round is held, the loop stops with class `held` (`dashboard/prrevision.go:641-644`, `:659-661`), so no further revision or review follows. The loop also plans no round when `ReviseCap` is 0 or reached. A person who corrects such a pull request meets the same dead end §1 item 3 describes.
- Recommendation: Allow *Review again* when the loop cannot continue, or list this as a non-goal and give a message that says a person must take over.

### The GitLab premise is false - Severity: Major
- Affected scope: §5.2, "On GitLab, whose client lists no reviews"
- Finding: `glClient.pullReviews` exists and returns notes as reviews with author and body (`dashboard/gitlab.go:938-951`), and `forges` routes to it (`dashboard/forge.go:506`). What is missing is `CommitID`. An implementer who detects GitLab by a missing or failing list will find the marker, compare an empty commit with the head, and allow the review the design means to refuse.
- Recommendation: Say that GitLab's list carries no commit id, and that the check branches on the forge before the list is read.

### Inline comments can block merges - Severity: Major
- Affected scope: §4.3; §10
- Finding: Each inline comment opens a review thread. A GitHub branch rule that requires conversations to be resolved then blocks the merge until every thread is resolved, including `low` findings and `COMMENT` reviews on agents' pull requests. Resolving threads is a non-goal in §11, and GAOS never does it. The risks list mentions only louder reviews.
- Recommendation: Add the risk and state who resolves the threads. Reconsider the per-instance off switch that §10 leaves out.

### "Applies to" is a contract condition but is missing from some entries - Severity: Major
- Affected scope: §3 first rule; §2 tier table
- Finding: The reviewer is told to check "each policy whose `Applies to` covers it". Compact, RuleOnly and IDOnly entries have no such line, and §2 puts the automation catalog at Compact with only some entries raised. A reviewer may skip every entry without the line. A scope list cut at 120 bytes can also hide a path that applies.
- Recommendation: Add "a policy with no `Applies to` line applies to every file", and say how a cut scope list is marked. Test the wording against a Compact catalog.

### Posted text and governing pages will contradict the feature - Severity: Major
- Affected scope: §5.2, "Nothing else depends on the round"; §7 row 10
- Finding: `prChangesLine` begins "GAOS reviews once." (`dashboard/prreview.go:590`). The document quotes only its second half and keeps the line, so a second-round review will carry a false statement. `pustaka/docs/integrations/agents.html:117-119` repeats it and is not in the change list. BR-56 and BR-77 in `pustaka/docs/product/brd.html:1308` and `:1323` describe manual starts only as *Review now* on a pull request with no card, or a dropped review. `brd.html` is not in the change list either.
- Recommendation: Give the new wording of `prChangesLine`. Add `agents.html` and `brd.html` to §7, and say that D-146 amends D-102 (3), D-143, BR-56 and BR-77.

### The backtest's scoring rules are not decided - Severity: Major
- Affected scope: §6
- Finding: Two engineers would build different gates.
  - With `-repeat N`, it is not stated whether an expected finding must be met in every reply, in most, or in one.
  - It scores "every reply already there", so replies from an earlier prompt or a larger `N` mix into a new run.
  - One `-catalog` serves all cases, but `role` varies by case. The rule for a mismatch is absent.
  - `screenPolicies` and the setting of `Stack`, which production does in `Fetch` (`dashboard/codingpolicy.go:234-235`), are not listed, although the prompt is called "the production one".
- Recommendation: Define pass and fail per reply and per case, tie replies to a prompt hash or clear old ones, state the catalog kind, and list the screening step.

### The already-reviewed check reads only one page - Severity: Nit
- Affected scope: §5.2, last check
- Finding: `pullReviews` reads one page of 100 (`dashboard/github_reviews.go:47-55`), and the revision loop refuses a full page as possibly truncated (`dashboard/prrevision.go:650`). Here a missing review means "may run", so a truncated list allows a duplicate review.
- Recommendation: Say what a full page does.

### Hunk headers without a count - Severity: Nit
- Affected scope: §4.1
- Finding: Only `@@ -a,b +c,d @@` is described, and a malformed header ends the file. Unified diffs omit the count when it is 1, as in `@@ -0,0 +1 @@`. A strict reader would treat a one-line new file as malformed.
- Recommendation: Say both counts are optional, and add the case to TC-1273.

### The catalog table does not say what it measures - Severity: Nit
- Affected scope: §2 size table; §1 item 1
- Finding: The backend catalog is 48,880 bytes against a 49,152 cap, a margin of 272. The part's fixed header is roughly that size, so the "NoExample" result depends on whether the header is counted. §1 also says 47 rules where the table says 48 policies.
- Recommendation: State whether the header is included, explain 47 against 48, and note that one more policy may lower the tier.

### Two statements are stronger than the design - Severity: Nit
- Affected scope: §4.3, "substrings of a text that was already screened"; §2, "byte for byte"
- Finding: The summary adds a generated heading and shortened bullets, and comments are dedented, so they are not substrings. Compact cannot equal today's output byte for byte if cuts move to rune boundaries. The 200-byte bullet cut does not mention rune boundaries.
- Recommendation: Say the pieces are derived from screened text, or screen the final pieces again. Say "the same except at a split rune".

### Undefined project terms and missing line anchors - Severity: Nit
- Affected scope: Terms; §4.3, §5, §6
- Finding: "Marker", "replay", "the switch", "row", "Blueprint" and a review "planned at merge" are used without a definition or link. D-numbers are not linked. Several code references give no line (`reviewPrechecks`, `firstLister`, `parsePRReview`), although `docs/designs/README.md` rule 2 requires a file and a line.
- Recommendation: Extend the Terms block and add the anchors.

## Sections that hold

- The 422 fallback (§4.3) and the one-lock plan (§5.2 steps 1, 2 and 4) are clear.
- The test arithmetic in §8 matches `README.md:142-144` (1,071 + 25 Go tests, 1,261 cases).
- The baseline is right: the last decision is D-145 and the last case is TC-1270.
- I could not verify the figures taken from the operator's private catalogs.

Counts: B=0 M=9 N=5
