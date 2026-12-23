# Comprehension review: `/home/ardi/devel/projects/ardihikaru/my-projects/gaos-repository-task-pr/docs/designs/repository-task-pr.md` (revision 1)

GAOS code was checked at the cited lines. Paths under `apps/` are in another repository, so I could not check them; the document says so too. GitHub behaviour is from general knowledge, not a live test.

## What this proposes

1. The timing sheet of a repository card gains a **Result** section. It lists the files the agent changed and offers one button, "Open pull request".
2. The worker gains a read-only route. It walks the card's checkout and returns path, mode, size, git blob hash and an ignored flag, or the content of up to 50 files. It never runs git against the checkout's own `.git`. ai-manager passes the route through.
3. GAOS compares that list with GitHub's tree at the pinned commit. If any file breaks a rule (size, path, mode, CI file, agent instructions, non-text, credential), the whole change is refused. An accepted change gets a digest.
4. A click sends the digest the operator saw. GAOS claims the record, then runs check, commit, branch, push, pull and reviewer. Each step is stored in the existing batch record, and "Try again" resumes.
5. The branch is `gaos/issue-<n>-<title>`. It is created at the pinned commit through GitHub's linked-branch mutation, with a plain ref as fallback, then fast-forwarded to the new commit.
6. The pull request is not a draft, targets the card's source branch, uses the repository's template, and is authored by the issue token's account. A configured login is asked to review.
7. The card stays in Review. Nothing is merged. There is no new event type or schema change.

## How the existing system works, per this document

- "New repository task" opens a GitHub issue and pins one commit. The agent edits a checkout on the worker and is told not to push. The code then stays there.
- Access to a checkout needs a grant derived from the ai-manager admin key.
- Issues are opened with a separate fine-grained token.
- The batch is a JSON receipt. Each change to it is written with a `RepositoryIssueState` event, which the fold ignores.
- GAOS's own reviewer starts from `pull_request` events, not from a review request, and skips drafts.
- Auto-fix has its own token, writer and branch prefixes.

I could paraphrase every section.

## Findings

### Rework after a pushed branch cannot continue - Severity: Major
- Affected scope: §3.4 step table (claim, branch), "The branch", TC-1366
- Finding: If a run finished since the last click and there is no `Number`, the claim step clears `Commit`. The branch step accepts an existing branch only at the pinned commit or at `Commit`. Suppose the push succeeded, the pull step failed, and the card was then reworked. The branch now sits at the old, forgotten commit, so the new attempt always fails. The message, "already exists with other work in it", is also wrong, because the work is GAOS's own. TC-1366 expects "a rework in between starts from new files", which this blocks.
- Recommendation: Keep the previous commit id and define this case. Either use a new branch name per attempt, or state that the operator must delete the branch, with a truthful sentence. Align TC-1366.

### An interrupted click leaves the section on "Working" with no way out - Severity: Major
- Affected scope: §2 "Working" row, §3.4 claim, §3.7
- Finding: The server lets a new claim replace a `working` one after 2 minutes. But the GET answers `working` from the record alone, shows a disabled button and polls every 3 s. After a restart mid-click nothing changes the record, so the operator never gets a button to make that new claim. TC-1365 tests the claim after a restart, not this screen.
- Recommendation: State that a `working` record older than 2 minutes is shown as stopped at its step, with "Try again", and that polling ends. Add a test.

### The person who clicks does not see the steps - Severity: Major
- Affected scope: §2 "Working" row, §3.4, §3.7
- Finding: §2 promises "Opening the pull request: creating the branch…". The POST answers with the section only at the end, up to 90 s later. Polling starts only when a GET returns `working`, and the open sheet's last GET said "ready". §3.7 itself describes progress only for a sheet "closed and opened during the work". The clicker therefore sees only a disabled button.
- Recommendation: Say how the open sheet enters the working state, for example the POST answers right after the claim and the work continues in the background. Otherwise change the §2 row to what is really shown.

### "Closes #251" does not close the issue when the base is not the default branch - Severity: Major
- Affected scope: §3.4 fallback sentence and pull request body
- Finding: The fallback tells the operator "The pull request closes the issue all the same." GitHub acts on closing keywords only when the pull request targets the default branch. The base here is the card's source branch, and the example uses `develop`. Where that is not the default branch, the keyword neither links nor closes the issue, so the fallback loses the link and the closing.
- Recommendation: State this condition. Make the sentence depend on whether the base is the default branch, and say who closes the issue otherwise.

### No rule for a step that succeeds on GitHub but cannot be stored - Severity: Major
- Affected scope: §3.4 `changeRepositoryPR`, §3.9
- Finding: The document does not say whether a step is stored before or after its GitHub call, or whether `Step` means started or finished. It also does not say what happens when the write is refused. `persistRepositoryBatch` returns `errWaiting` while other writes are queued (`dashboard/store_arcade_repository_task.go:143`), so this is a normal case in a database outage. If `Commit` were lost after the push, the retry would build a different commit and be stopped by GAOS's own branch.
- Recommendation: State the order, for example "`Commit` is stored before the branch is touched; if a write fails, no further GitHub call is made". State what the operator sees, and add the case to TC-1366.

### It is unclear whether a retry works once the card has left Review - Severity: Major
- Affected scope: §2 introduction, §3.3 rule 1, §3.4 table
- Finding: The section stays visible after Review once a pull request was started, and offers "Try again" and "Ask for the review again". The Review, allowed-repository and no-running-turn conditions sit inside `prepareRepositoryChange`, which is skipped when `Commit` is set. Two engineers could build this differently: one lets a canceled or running card continue to push, the other refuses even a reviewer request on a Done card. TC-1368's "not in Review" does not settle it.
- Recommendation: List which conditions the claim step checks on every click, and which card statuses allow each kind of retry.

### 404 from the worker has two meanings - Severity: Major
- Affected scope: §3.2 "Who may call it", §6 "Order"
- Finding: §3.2 returns 404 for "a workspace with no checkout". §6 turns 404 into "The worker does not support this yet." An operator whose checkout is gone would be told to upgrade the worker. The document also says the checkout "stays there after the turn" without saying for how long or what removes it.
- Recommendation: Give the missing checkout its own code in the answer body, with its own sentence in §2. State how long a checkout is kept.

### `Linked: false` must produce two different sentences - Severity: Major
- Affected scope: §3.4 fallback, §8 L3
- Finding: After `FORBIDDEN`, §3.4 stores `Linked: false` and says "GitHub refused the link to this token". L3 also leaves `Linked` false, but says the section reports only that the link was not confirmed. One boolean cannot tell these apart, so one of the two sentences will be wrong.
- Recommendation: Use three values (linked, refused, not confirmed), or one neutral sentence for both.

### Which worker answers for a pooled provider is not stated - Severity: Major
- Affected scope: §3.2 last paragraph, §3.3 rule 2
- Finding: `repositoryProvider` allows plain `claude` as well as named accounts (`dashboard/repository_dispatch.go:21`). The comment at `dashboard/aimanager_admin.go:82` says ai-manager fans admin workspace calls out to every account of a pool. The agent edits one checkout. If `claude` is a pool, the read may reach an account whose checkout is untouched, and the section would say "The AI changed no files." The run's vendor would not name the account either.
- Recommendation: State how the pass-through reaches the worker that ran the turn. Otherwise refuse the feature for a provider that is not a single account.

### Opening the pull request can also plan an E2E card - Severity: Major
- Affected scope: §3.5 "Does GAOS's own reviewer start?"
- Finding: The document says `handle` "plans the review card". For an opened pull request, `prCardsFor` returns two specs: the review and "E2E automation for …" (`dashboard/prflow.go:98-105`). The click can therefore start work the operator was not told about, although §2 says the sentence "states everything the click does".
- Recommendation: Describe both cards and when the second is planned or dropped. Say whether it is wanted here.

### Project terms used without a definition - Severity: Nit
- Affected scope: Terms, §2, §3.4, §3.5
- Finding: These are not defined or linked: ai-manager's role, Brain Town, the AI switch, the review token, the auto-fix, the card statuses (Ready, Review), and "the first repository" / "the first enabled one".
- Recommendation: Add one line each to Terms.

### The token used for the GitHub reads is not named - Severity: Nit
- Affected scope: §3.1 step 2, §3.3, §3.4
- Finding: The issue writer holds two clients, `reader` and `github` (`dashboard/githubissues.go:17`). The document does not say which one reads the tree, the old file versions, the template and the branch.
- Recommendation: Name the client for each read. This also decides which permissions `deploy/README.md` must list.

### GraphQL errors do not fit the refusal table - Severity: Nit
- Affected scope: §3.6
- Finding: The table is keyed on HTTP status. GraphQL normally reports errors inside a 200 answer, so "Any other error" of `createLinkedBranch` could read "GitHub refused this step (200)."
- Recommendation: Add a row for GraphQL errors.

### GitHub's tree answer is capped below the stated file limit - Severity: Nit
- Affected scope: §3.2 (20,000 entries), §5 `aimanager_admin.go` row
- Finding: The design raises the ai-manager answer limit to 8 MiB but does not mention the GitHub client's 4 MiB cap (`ghMaxBody`, `dashboard/github.go:322`). A recursive tree near 20,000 entries can exceed it. The answer would be cut and fail to parse, without the `truncated` flag being seen.
- Recommendation: Give the tree read its own limit, or lower the file limit and add a sentence for this case.

### The event's actor is not specified - Severity: Nit
- Affected scope: §3.9
- Finding: `repositoryIssueEvent` writes the batch creator as the actor (`dashboard/repository_task.go:173`). §3.8 lets another person click, and §3.9 does not say whose name the event carries.
- Recommendation: State that the event names the person who clicked.

### One line reference is off by one - Severity: Nit
- Affected scope: §3.8
- Finding: `crossOriginOK` is at `dashboard/auth.go:720`, not 719.
- Recommendation: Correct it.

## Sections that are solid

- §3.1 is clear, and its reason for running no git in the checkout is complete.
- §7 gives real alternatives with reasons.
- The other GAOS line references I opened match the code.
- BR-81 and D-154 are the next free numbers in the BRD and the decision log. I found no open question that this design contradicts.

Counts: B=0 M=10 N=6
