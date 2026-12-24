# builders-follow-policy: review 4 (readiness)

The unit-test builder can't work on "Frontend and backend" repositories as written, and the automation "lock" doesn't control where specs go. Those are the two blockers. I checked the design against the code in the same tree by reading only; no tests were run.

The root-cause claims in section 1 hold, and D-169 and D-170 are the next free decision numbers.

### Policy step blocks every backend change in a "Frontend and backend" repository - Severity: Blocker
- Affected scope: section 2.1, step 6; repeated after the turn in section 2.3
- Finding: Step 6 takes the role from `classifyReviewer` and blocks the card when "no kind applies".
  - For a `fullstack` repository, any Go file gives the backend reviewer role (`dashboard/prroute.go:123`). `policyKindFor` then answers "" (`dashboard/prroute.go:140-156`), so `policyFacts` returns nil (`dashboard/policygap.go:396`).
  - The card blocks with "set the kind of the repository", although the kind is set. Moving it to Ready only blocks it again.
  - `policyFacts` also returns nil when that kind has no URL (`dashboard/codingpolicy.go:250`) or the catalog is empty or "tbd" (`dashboard/codingpolicy.go:290`). The advice is wrong in those cases too.
- Recommendation: Define the builder's own mapping from repository kind and source language to a catalog, including `fullstack` and no kind. List each nil case (no kind, kind without URL, empty catalog) with its own outcome and reason text.

### The automation "lock" does not choose where specs are written - Severity: Blocker
- Affected scope: sections 1, 3 and 5; D-170
- Finding: The problem stated is that specs can be built in a backend repository.
  - `qaStartIn` carries product, case, mode, kind, auto-merge and note, but no repository (`dashboard/qajobs.go:86-94`). Section 3 admits that the QA tool keeps its own setting.
  - The gate therefore only checks that some automation repository exists in GAOS. The QA tool can still write elsewhere.
  - The page line "The automation script builder writes here" would state something GAOS does not know.
- Recommendation: Choose one and record it in D-170:
  - Send the target in the start request behind a capability, and refuse when the tool lacks it.
  - Compare the finished job's pull request repository with the target, and define what a mismatch does.
  - Narrow the claim to "GAOS expects specs here" and restate the problem as only partly solved.

### No phases, exit conditions or executable checks - Severity: Major
- Affected scope: sections 4 and 8
- Finding: Two independent features (D-169 and D-170) touch about 20 files with no order, dependency or exit condition. Section 8 lists topics only. It has no test names, commands, expected results or TC ids, although the register's last used id is TC-1494.
- Recommendation: Split the work into phases, for example:
  1. Effective kind and `automationTarget`.
  2. The job gate and the page.
  3. The builder's context and contract.
  4. Checking and publishing.
  5. Docs.

  Give each phase a command and its expected result, and map every table row and bullet to a named test and a TC id from TC-1495.

### The file list is incomplete and uses a glob for hand-written docs - Severity: Major
- Affected scope: section 4
- Finding: `pustaka/docs/**` names no page, so it cannot serve as a write allowlist. The business rules to amend are not named either; `brd.html` describes the unit-test creator at lines 1311, 1312 and 1323.
  - Existing tests that must change are missing. `e2eFixture` in `dashboard/qajobs_test.go:54` sets no automation repository, yet its tests expect a `create` to start (line 72). The new gate would block those cards.
- Recommendation: List each documentation file with the rule, decision or register rows it changes. Add `dashboard/qajobs_test.go` and every other affected test file, and state the fixture change.

### The after-turn check needs data the design does not keep - Severity: Major
- Affected scope: section 2.3, first paragraph, the `checkUnitTests` bullets and the boot paragraph
- Finding: `afterRun` repeats only steps 1, 2 and 6. The checks also need the changed sources, their Go packages, the target branch and its head.
  - Those come from steps 3 to 7 and live only in a 64-entry memory map. The map is empty after a restart, which is exactly when the boot pass runs.
  - The design does not say whether to re-read them, which head to check against, or what to do when that read fails.
- Recommendation: State that `afterRun` re-reads the pull request, files, branch head and sources from the forge. Give the outcome for each read failure, and say whether the check uses the packet's head or the new one.

### Restart and retry are not idempotent as claimed - Severity: Major
- Affected scope: section 2.3, "Every step is idempotent"
- Finding: The fix path calls `commitFiles` before `findPR`, and a branch is adopted only if its tree is equal (`dashboard/githubwrite.go:687`).
  - If GAOS stops after opening the draft and the target branch then moves, the rebuilt tree differs. The card blocks as "branch exists" although its draft is open.
  - The fix path avoids this by storing the pull request number in a `FixPR` record (`dashboard/autofixpr.go:407`, `447`). The builder has no such record.
  - A retry with new content on the same card also meets the old branch, because the branch name depends only on the card key.
- Recommendation: Look for an open pull request on the branch before committing, and finish the card from it. Define what happens to a leftover branch without a pull request, and to a second attempt with different content.

### Draft title, commit text and template slots are undefined - Severity: Major
- Affected scope: section 2.3, "Publishing reuses the fix path's calls"
- Finding: A product template must contain `{{before}}` and `{{after}}` (`dashboard/autofix.go:117`), and `renderPRBody` fills both. The new reply block has neither value.
  - The commit subject, pull request title, defect slot and title slot are also unspecified. The fix path's subject starts with `fix(...)`, which is wrong for tests.
  - The fix path posts a before/after comment as well (`dashboard/autofixpr.go:452`). The design does not say whether to keep it.
- Recommendation: Give the exact subject and title format, a value for every `prBodyIn` field, and the decision on the comment.

### Which switch governs publishing is ambiguous - Severity: Major
- Affected scope: section 2.1, step 2; section 2.3, "switch re-read"
- Finding: The reused fix path re-reads the auto-fix switch (`dashboard/agentswitch.go:223`), while step 1 reads the unit-test creator switch. `autoFixPreconditions` does not check `Enabled`. One engineer would publish with auto-fix off and another would refuse. The card's end state when the switch goes off mid-publish is also missing.
- Recommendation: Name the switch or switches that must be on. State explicitly whether the builder may open pull requests while auto-fix is off, and give the final status and reason for a switch-off at each re-read.

### Read and publish failures have no outcome - Severity: Major
- Affected scope: section 2.1, step 7; section 2.3, publishing
- Finding: Step 7 covers missing or large sources, but not a failed branch-head read. A feature branch deleted after the merge would hit this. For publishing, the design covers only branch deletion when the pull request fails. It does not say whether the card becomes FAILED or BLOCKED, or whether a paid reply is retried.
- Recommendation: Add an outcome row for a missing target branch, a transient read error, a CI-secrets refusal, a commit failure and a pull request failure, each with its status, reason and retry rule.

### The second review does not always use the same catalog - Severity: Nit
- Affected scope: section 2.3, last paragraph
- Finding: For a repository of no kind or `fullstack`, a pull request with only `.spec.` or `__tests__` files goes to the automation reviewer (`dashboard/prroute.go:68-76`, `129`). It therefore gets the automation catalog, not the one used for the changed frontend source.
- Recommendation: Limit the claim to repositories of kind `be` or `fe`, or describe the difference.

Counts: B=2 M=7 N=1
