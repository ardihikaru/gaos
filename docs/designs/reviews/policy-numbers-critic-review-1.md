# policy-numbers: critic review 1

Of revision 1, 2026-12-23.

**Verdict: not ready.** An implementer would have to ask about the scoring formula (finding 5) and the draft's edge cases (finding 6). I could not check claims about the three policy repositories or their generator, because they are outside this worktree.

### 1. A backslash defeats the escaping rule - Severity: Blocker
- **Affected scope:** §3.6, `policy-numbers.md:95`
- **Finding and rationale:** Text between a pair of single backticks is left unescaped. Take the rule ``\`<img src=x onerror=...>\` ``: it has two backticks, never two in a row, so it passes the design's check. In Markdown, `` \` `` outside a code span is a literal backtick, so no span opens and the tag is live HTML. Today `mdProse` escapes everything (`dashboard/handlers_proposals.go:258`), so this is a regression. The text comes from a model that read an untrusted pull request, and the draft goes into published documentation.
- **Recommendation:** Escape everything when the text contains a backslash as well as in the two existing cases. Add this string to test 2.

### 2. Sync abandons the right number after a title edit - Severity: Major
- **Affected scope:** §2 line 36, §3.5 line 74
- **Finding and rationale:** Only an equal title shows that a published id is this proposal's own. The draft exists to be edited, and line 97 leaves its text in the reviewer's language, so a published title will often differ. Sync then says "GO-607 is taken", saves GO-608 and prefills *Mark as added* with it (line 37). `DecidePolicyProposal` checks only the id's shape and prefix (`dashboard/policyproposals.go:357-362`), so the wrong id is accepted.
- **Recommendation:** When a saved id appears in the index under another title, change nothing. Show that title with two choices: "This is my policy" (prefills *Mark as added* with GO-607) and "Take the next number".

### 3. Approve may not save the number shown - Severity: Major
- **Affected scope:** §2 line 34, §3.5 line 76
- **Finding and rationale:** §2 says Approve saves the shown number. §3.5 has it compute one from the recommended series and the kept index.
  - A series picked without pressing Sync is lost, because the Approve form posts only `rev` and `value` (`dashboard/templates/backoffice.html:2074-2079`).
  - The kept index can be an hour old, so Approve can save an id that is already published.
  - Approving raises the revision (`policyproposals.go:169`), and the design does not say which revision the second write uses.
- **Recommendation:**
  - Post the selected series and the shown id with Approve.
  - Read the index fresh, with the short timeout. If the read fails, approve without a number.
  - Pass the revision returned by the first write.
  - If the saved id differs from the shown one, say so in the toast.
  - Say how the two `Result`s are combined for `renderBOView`, which takes one (`dashboard/handlers_bo.go:1205`).

### 4. The review token may not reach the policy repositories - Severity: Major
- **Affected scope:** §3.1, §3.2, §8 line 145
- **Finding and rationale:** "The backend works without it" is an unlabelled assumption. The existing worker reads that repository with `GAOS_GITHUB_WRITE_TOKEN_FILE` (`dashboard/policysync.go:64,78,90`). This design uses the review client, built from a different token file (`dashboard/github.go:133`, `dashboard/main.go:473-474`). A fine-grained review token without access gets a 404. `ghc` can also be nil (`main.go:511-518`), which the design does not cover.
- **Recommendation:** Make read access for all three repositories a deploy check. Define the nil-client case. For a 403 or 404, say "the review token cannot read owner/repo".

### 5. The recommendation cannot be built as written - Severity: Major
- **Affected scope:** §3.4, lines 63-68
- **Finding and rationale:** The text gives weights but no scoring function: TF-IDF, BM25 and plain overlap all fit it. The 0.25 path bonus means nothing without the word score's scale. "Three best policies" and "nothing matches" are also undefined. The 77/53/55 % results cite no script or data, so they cannot be reproduced. This breaks README rules 2 and 6 (`docs/designs/README.md:22,30`).
- **Recommendation:** Write out the formula, its constants, the tie-break and the no-match threshold. Commit the measuring script or name where it is.

### 6. The draft has undecided cases - Severity: Major
- **Affected scope:** §3.6, lines 89-95
- **Finding and rationale:**
  - **Repository prefix:** nothing says how to tell that a path has "none", or which repository to use when a proposal was found in several.
  - **Missing source:** a manual proposal can have no pull request (`handlers_proposals.go:451`), but *Source* is required for frontend and automation.
  - **Missing `docs_path`:** no fallback for *Docs Anchor* when there is no index or no valid path.
  - **Example comments:** no syntax per language. GraphQL uses `#`, the character this section must indent.
- **Recommendation:** Add a rule for each case and one full expected draft per kind.

### 7. The change list is incomplete - Severity: Minor
- **Affected scope:** §4
- **Finding and rationale:** `deploy/stacks/dashboard.env.example:68-78` lists the sibling settings but is not in the table. Neither is `store_conformance_test.go:130`, the round-trip case that would catch a missed `draftId` or `draftAt`. BR-80 (`brd.html:1329`) governs proposals, and the design does not say whether D-157 amends it.
- **Recommendation:** Add both files and state the effect on BR-80.

**Checked and sound:**
- The `sync` route can sit beside `/proposals/{id}/{action}` (`main.go:913`, Go 1.24).
- The client's 4 MiB answer limit fits a 1 MiB file (`github.go:329`).
- Choosing and saving under the store's lock prevents two proposals from taking the same number.

Counts: B=1 M=5 N=1 (N is the Minor)
