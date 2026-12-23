# Readiness review: `docs/designs/repository-task-pr.md`, revision 1

I checked the GAOS anchors against the tree. Paths under `apps/` belong to the workspace repository, so I could not check them. Two GitHub behaviours below come from my own knowledge and are marked as such.

### Branch adoption contradicts the rework and rollback promises - Severity: Blocker
- Affected scope: §3.4 (claim row, branch row, "The branch"), §6 (TC-1366, "Order")
- Finding: The branch step accepts an existing branch only at the pinned commit or at the record's `Commit`. Two promised flows break that rule.
  - **Rework:** a click pushes the branch, then `pull` fails, and the agent runs again. The claim step clears `Commit` because there is no `Number`, and a new commit is made. The branch still holds GAOS's old commit, so the step fails with "already exists with other work in it". TC-1366 requires "a rework in between starts from new files".
  - **Rollback:** §6 says that if an older GAOS drops the record, the pull request "is then found again by its branch". With no record, the next click makes a new commit with a new id. The branch step then fails before `findPR` in the `pull` step is reached.
- Recommendation: Decide how GAOS recognises its own branch.
  - One option is a trailer with the card id in the commit message, plus a tree comparison. `ghAdoptOrCreate` (`dashboard/githubwrite.go:685`) already works this way.
  - For the rollback case, look for the pull request before creating a commit.
  - For the rework case, choose either a new branch name per attempt or an explicit stop with its own sentence.
  - Then state the expected result of each case in TC-1366.

### An interrupted click leaves the section stuck in "working" - Severity: Major
- Affected scope: §2 (Working row), §3.4 (claim), §3.7
- Finding: The claim lets a new click take over after 2 minutes. However, §3.7 answers from the record whenever the state is `working`, and §2 disables the button in that state. After a restart in the middle, the section polls every 3 s forever and offers nothing to click. TC-1365 covers "after a restart in the middle", but only a hand-made request could reach the takeover.
- Recommendation: Say that a `working` record older than 2 minutes is shown as failed ("GAOS stopped during: <step>") with **Try again** and no polling. Add this to §2 and TC-1365.

### The sheet that was clicked never shows the steps - Severity: Major
- Affected scope: §2 (Working row), §3.4 (first paragraph), §3.7
- Finding: The POST holds the request for up to 90 s and then answers with the finished section. Polling starts only from a GET answer in the state `working`, which §3.7 describes for "a sheet closed and opened". The clicking operator therefore sees a disabled button and no "creating the branch…". One engineer would accept that; another would answer at once and continue in the background.
- Recommendation: Choose one. Either the POST stores the claim, returns the `working` section and continues in a goroutine, or the POST stays synchronous and the design says what the clicking sheet shows meanwhile.

### The record cannot express all the states the section shows - Severity: Major
- Affected scope: §2, §3.4 (`repositoryPR`), §3.6, §8 L3
- Finding:
  - **Reviewer failure:** §2 shows this as "Open" with a reason, but no text says whether `State` is `open` or `failed`. The claim rule, the event's `Rule` and the button all depend on it.
  - **`Linked: false`:** it means both "GitHub refused the link" (§3.4) and "the link was not confirmed" (L3). These have different sentences and one boolean.
  - **`Fail`:** it is called a closed code, but §3.6 lists only GitHub's answers. There is no code for a changed digest, a branch with other work, a closed pull request, a tree that reads back different, an unreachable worker, the same account, or a timeout.
- Recommendation: Add a table of every `State`/`Step`/`Fail` combination with its sentence and button. Make `Linked` a three-valued field. List every reason code.

### "Closes #251" does not close the issue when the base is not the default branch - Severity: Major
- Affected scope: §3.4 (fallback sentence and body text)
- Finding: To my knowledge, GitHub acts on closing keywords only when the pull request targets the repository's default branch. The base here is the card's source branch, `develop` in the example. The sentence "The pull request closes the issue all the same" is then false, in exactly the case where the link was also refused.
- Recommendation: Verify this on GitHub. Make the sentence depend on whether the base is the default branch, and otherwise say that the issue must be closed by hand. Add both cases to TC-1367 or TC-1369.

### The GitHub client is not chosen, and the existing one is too small - Severity: Major
- Affected scope: §3.1 step 2, §3.3, §3.4 (pull row), §5 (`githubissuepr.go`)
- Finding:
  - **Token for reads:** the issue writer holds two clients, `github` and `reader` (`dashboard/githubissues.go:17`). The design does not say which one reads the tree, the old file versions, the template and the branch.
  - **Answer size:** `ghClient.do` cuts every answer at 4 MiB (`dashboard/github.go:322`, `:387`). By my estimate of 250 to 300 bytes per entry, a recursive tree passes that at about 15,000 entries. That is below the worker's limit of 20,000. The result is a JSON error, not the `truncated` refusal.
  - **`findPR`:** it returns only a number and a URL (`dashboard/githubwrite.go:500`), so it cannot tell an open pull request from a closed one, as the pull step needs. It is also a method of the auto-fix's `ghWriter`.
- Recommendation: Name the client for each call. State a larger limit for the tree read and a refusal sentence for going over it. Specify a new lookup that returns the state and the base.

### Two different 404 answers from the worker - Severity: Major
- Affected scope: §3.2 ("Who may call it"), §6 ("Order")
- Finding: A workspace with no checkout answers 404. A worker or ai-manager without the route also answers 404, and §6 maps that to "The worker does not support this yet." GAOS cannot tell them apart, so a pruned checkout would be reported as an old worker.
- Recommendation: Give the missing checkout its own signal, such as a 409 or an error code in the body. Add the sentence for each case to §2.

### Files are missing from the change list - Severity: Major
- Affected scope: §5
- Finding: The GAOS table names no test file except `auth_test.go`, although TC-1362 to TC-1369 are eight new Go tests. In the workspace table, "`docs` packages of both, tests beside each file" is a description, not a list of paths. A write allowlist cannot be built from this.
- Recommendation: List each test file and the tests it holds. List the workspace test files, and name the generated documentation directories as globs.

### No phases, exit conditions or commands - Severity: Major
- Affected scope: §5, §6
- Finding: The only ordering is "the worker and ai-manager first. Then GAOS". The GAOS part covers about 20 files with no internal order, no point where the tree must build and pass, and no command with an expected result. The deployment, register and card-link rows have no stated check. TC-1361 has no test name.
- Recommendation: Split the GAOS part, for example into comparison and rules, record and store, GitHub writer, routes and section, then registers. Give each phase its test command and expected result, including `deploy/check-workspace.sh`. Add a check that the deployed worker route answers before GAOS ships.

### Time limits of the reading GET are not given - Severity: Major
- Affected scope: §3.3, §3.7
- Finding: Every opening of the sheet in Review makes two worker calls, one tree read and up to 50 reads of old file versions. The worker has a 20 s limit and the click has 90 s, but the GET has none. The design also does not say whether the old versions are read one at a time or in parallel, or whether a result is reused.
- Recommendation: State the GET's deadline, the number of parallel reads and whether a result is cached. Say which §2 row a timeout becomes.

### The read-back comparison does not mention submodules - Severity: Nit
- Affected scope: §3.4 (commit row), §3.3 step 4
- Finding: The new tree "must be equal" to the worker's list with only ignored files left out. An unchanged submodule entry is in the tree but not in the worker's list, so a literal implementation refuses every repository that has one.
- Recommendation: Say that the comparison uses the same submodule rule as §3.3 step 4, and add it to TC-1367.

### Small text rules left open - Severity: Nit
- Affected scope: §3.4 ("The branch", "The pull request")
- Finding: The design does not say whether hyphens are trimmed from the title part, before or after the cut at 40 characters. "A placeholder in brackets" does not say which brackets, or what happens with several such lines.
- Recommendation: Give the exact rule or pattern for each, with one example.

### New register counts are not stated - Severity: Nit
- Affected scope: §5 (last row of the GAOS table)
- Finding: The row says "the counts" without values. `deploy/check-workspace.sh:122-137` holds them as prose: 1,183 Go tests, 1,351 cases, 152 decision entries and 80 rules.
- Recommendation: Write the arithmetic. From the plan it is 1,191 Go tests (eight new in GAOS), 1,361 cases, 153 entries and 81 rules, to be taken again at the rebase.

## Solid parts

- **Identifiers:** D-154, BR-81, TC-1361 and v0.115.0 are the next free values. The registers end at D-153, BR-80, TC-1360 and v0.114.0.
- **Anchors:** the GAOS anchors I opened say what the design claims, including `fixPathOK`, `screenBody`, the grant, the dispatch lines and the draft skip.
- **Scope:** the non-goals and alternatives are clear, and "one refused file refuses the whole change" is decidable.

Counts: B=1 M=9 N=3
