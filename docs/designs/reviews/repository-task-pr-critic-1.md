# Hostile design review: `repository-task-pr.md`, revision 1

**Strongest counter-argument.** §7 defers showing the diff because "nothing is merged by this click". But the click is not inert. It pushes agent-written code to a branch in the real repository, where CI can run it with secrets before anyone has read a line. The operator has seen only file names. §4 does not list this threat, and GAOS already guards against it in its other writer.

### Agent code reaches CI with secrets, and the existing guard is dropped - Severity: Blocker
- Affected scope: §3.3 (refusal table), §3.4 (branch, push and pull steps), §4, §7
- Finding and rationale:
  - The design refuses edits to workflow files because they "would run with the repository's secrets". Existing `push` and `pull_request` workflows also run the test files, build scripts, Makefiles and package scripts the agent did change. Because the branch is in the same repository, those runs can receive secrets.
  - The auto-fix refuses exactly this case. `dashboard/autofixpr.go:330-355` reads the workflows and blocks with `autofix-ci-secrets`, using `ciSecretsRisk` (`dashboard/autofixcheck.go:717`). It also blocks when a workflow cannot be read. The revision loop does the same (`dashboard/prrevision.go:857`), and BR-67 has an equivalent rule for catalog branches.
  - §7 rejects reusing the auto-fix writer without saying that this guard is lost.
- Recommendation: Run the `ciSecretsRisk` check at the pinned commit before the branch step, treat an unreadable workflow as a risk, and add a test case. If refusing would block most real repositories, put the choice to the operator. The alternative is an explicit warning that names the workflow, shown with the diff before the click. Add the threat to §4 either way.

### "The pull request closes the issue all the same" is not generally true - Severity: Major
- Affected scope: §3.4 (the `FORBIDDEN` fallback sentence and the `Closes #251` body)
- Finding and rationale:
  - GitHub acts on closing keywords only when the pull request targets the repository's **default** branch. The base here is the card's source branch, `develop` in the example, and the design never checks whether that is the default.
  - On a non-default base, `Closes #251` neither links nor closes the issue. In the fallback case nothing then appears under Development, so the operator's first decision in §1 fails while the page says otherwise.
- Recommendation: Read the default branch, which the write guard needs anyway. Word the fallback sentence and the body according to whether the base is the default. State what closes the issue when it is not.

### GAOS will treat its own agent pull request as a person's - Severity: Major
- Affected scope: §3.4 (label paragraph), §3.5
- Finding and rationale:
  - BR-61 says that on a pull request "labelled `ai-assisted`, or opened by GAOS" the reviewer only comments, and a low finding plans no draft.
  - The code recognises "opened by GAOS" only through a `FixPR` record on a `gaos/fix-` branch (`dashboard/prrevision.go:154-178`). An unlabelled `gaos/issue-` pull request therefore counts as human-authored.
  - On a configured product the reviewer can then post REQUEST_CHANGES (`dashboard/prreview.go:916`), and a low finding can go to `lowFix` (`:997`). The D-152 hold for an agent's pull request is also skipped (`:909`).
  - The design considers only the revision loop.
- Recommendation: Either teach `agentAuthored` about the new record while keeping the revision loop off, or amend BR-61 and BR-69 explicitly. Add `prrevision.go` to the change list and a test.

### A crash leaves the section on "Working" with no way out - Severity: Major
- Affected scope: §3.7, §3.4 (claim step), §2 (Working row)
- Finding and rationale:
  - The server accepts a new claim once the old one is 2 minutes old. The GET, however, answers `working` "from the record alone", with a disabled button and a poll every 3 s.
  - After a restart in mid-step the record stays `working`, so the page polls forever and never offers **Try again**. The same happens if the final `failed` write cannot be stored: `persistRepositoryBatch` refuses while writes are waiting (`dashboard/store_arcade_repository_task.go:143`).
  - TC-1365 covers a click after a restart, but not whether the page offers one.
- Recommendation: Render a `working` record older than 2 minutes as "Stopped at <step>" with **Try again**, and stop polling. Add the row to §2 and test it.

### Retry after the card has moved is undefined, and can publish superseded work - Severity: Major
- Affected scope: §3.3 rule 1, §3.4 (claim and check rows), §2, §3.7
- Finding and rationale:
  - The REVIEW and "no run in progress" conditions live in `prepareRepositoryChange`, which is skipped when `Commit` is set. The claim row does not repeat them.
  - Take a click that fails after the commit step, after which the operator sends the card back to work. While that run is going, no run has *finished*, so `Commit` is kept and **Try again** publishes the old code.
  - Conversely, §2 shows the section after Review for any started pull request. For a `failed` record the GET "prepares the change", which rule 1 refuses once the card is Done, and no row in §2 covers that.
- Recommendation: State the allowed card statuses for each action (first click, try again, ask for the review again) and check them in the claim step. Clear `Commit` when a newer run has *started*. Define what a failed record shows outside Review.

### A rework after a partial push blocks itself - Severity: Major
- Affected scope: §3.4 (claim row, "The branch"), TC-1366
- Finding and rationale:
  - If the push succeeded but no `Number` was stored, a later run clears `Commit`. The branch is then at GAOS's old commit, which is neither the pinned commit nor the new one.
  - The branch step fails with "already exists with other work in it", though the work is GAOS's own. If the pull request was created and only its answer was lost, the message tells the operator to delete the branch of an open pull request.
  - TC-1366 asserts that a rework "starts from new files", which this path cannot do.
- Recommendation: Keep the previous commit id in the record and run `findPR` before clearing anything. Then choose one behaviour: adopt the open pull request, or use a new branch name per attempt.

### The size limits fail on ordinary checkouts, and the read has no cost control - Severity: Major
- Affected scope: §3.2 (limits, `ignored`), §3.3 step 3, §3.7
- Finding and rationale:
  - The 20,000-entry and 512 MiB caps apply to the whole list, and ignored files are listed too. One `node_modules` or build directory can exceed them, so the feature fails on files it would have left out. §2 has no row for the 413.
  - GAOS's GitHub client cuts every answer at 4 MiB (`dashboard/github.go:322`, `:387`). A large recursive tree would be cut short and fail as a JSON error, not as `truncated`. At an estimated 300 bytes per entry that happens near 14,000 files, below the worker's own cap.
  - Every opening of the sheet, by any account, repeats the full walk and hash plus GitHub reads for each changed file. No cache or concurrency limit is stated.
- Recommendation: Apply ignore rules during the walk and prune ignored directories before counting, keeping tracked paths. Give the tree read its own limit and a clear refusal. Add a §2 row for "too large". Allow one read per card at a time, with a short-lived cached result.

### The section cannot appear in a sheet that is already open - Severity: Major
- Affected scope: §3.7, §2 (markup rules)
- Finding and rationale:
  - `timing-refresh` updates an open sheet through out-of-band swaps by id (`dashboard/templates/needs.html:189-196`). The section exists only from Review onwards, so a sheet opened while the card is Running has no `#tmResult-KEY`. An out-of-band swap without a target is dropped, and the operator watching the turn finish never sees the result.
  - The `role="status"` line is described as part of a section that is replaced. The template's own comment says a region that is itself replaced is not read out (`needs.html:187-188`).
- Recommendation: Always render an empty `#tmResult-KEY` for repository cards. Keep the status line outside the swapped element, or reuse `tmSay-KEY`. Test a sheet left open from Running to Review.

### Branch names reach the traffic trace, against BR-66 - Severity: Major
- Affected scope: §3.4 (branch and push steps), §5
- Finding and rationale:
  - BR-66 requires branch names to be replaced in traced paths. `trafficPath` replaces what follows `branches` and `contents`, but not `git/ref/heads/` or `git/refs/heads/` (`dashboard/traffic.go:419-433`).
  - `trafficSegment` keeps any segment of at most 40 bytes with at most three digits (`:447-470`). `issue-251-unit-tests-for-getagecategory` qualifies, so words from the task title are stored.
  - The gap exists today for `gaos/fix-` branches. This design adds operator-written text to it.
- Recommendation: Template everything after `heads` as `{ref}`, add `dashboard/traffic.go` to the change list, and add a test.

### The change list misses the timing view's code - Severity: Nit
- Affected scope: §5
- Finding and rationale: The placeholder needs a field on the timing view and a change to the refresh handler, which builds `Rest` at `dashboard/handlers_bo.go:1082`. §5 names only `needs.html` and `app.css` for the section.
- Recommendation: Add `handlers_bo.go` and the file that builds the timing view.

### Bidirectional characters are not refused - Severity: Nit
- Affected scope: §3.3 (refusal table)
- Finding and rationale: The auto-fix refuses added lines with bidirectional or zero-width characters (`dashboard/autofixcheck.go:424`). This design neither adopts nor rejects that check.
- Recommendation: Add the rule, or say why it is not needed.

### Two line references are off - Severity: Nit
- Affected scope: §1, §3.8
- Finding and rationale: "Keep changes local" is at `dashboard/runner.go:699`, not 695. `crossOriginOK` is at `dashboard/auth.go:720`, not 719.
- Recommendation: Correct both at the rebase.

**Sound**
- Comparing blob hashes against GitHub's tree, with no git run on the checkout's `.git`, is well argued.
- The all-or-nothing refusal and the tree read-back before the branch exists are good controls.
- D-154, BR-81 and TC-1361 follow the highest numbers I found (D-153, BR-80, TC-1360).
- Reusing `RepositoryIssueState` respects BR-05, and the fold does ignore it (`dashboard/fold.go:166`).

**Not checked:** every `apps/` path is in the other repository, so the worker and ai-manager claims are unverified. The GitHub closing-keyword and htmx swap behaviour are from my own knowledge, not from this repository.

Paths in the findings are relative to `/home/ardi/devel/projects/ardihikaru/my-projects/gaos-repository-task-pr`. The document reviewed is `/home/ardi/devel/projects/ardihikaru/my-projects/gaos-repository-task-pr/docs/designs/repository-task-pr.md`.

Counts: B=1 M=8 N=3
