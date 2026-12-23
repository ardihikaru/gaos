# Security review: repository-task-pr (revision 1)

- **Design reviewed:** `/home/ardi/devel/projects/ardihikaru/my-projects/gaos-repository-task-pr/docs/designs/repository-task-pr.md`, cited below as `design:<line>`.
- **Paths:** all other paths are relative to `/home/ardi/devel/projects/ardihikaru/my-projects/gaos-repository-task-pr`.
- **Not verifiable:** claims about `apps/…` in the workspace repository, because it is outside this repository. The design says so itself (`design:15`).

## What this proposes

- A repository card in Review shows which files the agent changed. An operator can click to turn them into a GitHub branch and a non-draft pull request into the card's source branch.
- A new worker route lists and reads the agent's checkout without using its `.git`. It needs the admin bearer plus an HMAC grant.
- GAOS compares the worker's blob hashes with GitHub's tree of the pinned commit. It refuses the whole change if any path, size, mode or content rule fires, and binds the click to a digest.
- GAOS then builds a tree and commit, creates a `gaos/issue-…` branch, fast-forwards it, opens the pull request and requests a reviewer. Each step is stored under a claim so that a retry can resume.
- The issue token gains Contents: write and Pull requests: write.

## How the existing system works, per this document

- "New repository task" opens a GitHub issue and pins one commit.
- An agent on the worker edits a private checkout and is told not to push. The finished code stays on the worker, and a person must log in there to publish it.
- GAOS holds a fine-grained issue token, separate from the review token and the auto-fix write token. The worker checks a grant before it lets a job into a checkout.
- GAOS's own reviewer starts from GitHub `pull_request` events, for non-draft pull requests by owners, members or collaborators.

Both sections could be paraphrased.

## Trust boundaries touched

| Boundary | Authenticates | Authorises | Validates | If the far side fails |
|---|---|---|---|---|
| browser to dashboard | signed session cookie (`dashboard/auth.go:370`) | any account that is not read-only (SEC-6) | digest `seen`, but not on every retry (SEC-2) | claim and retry |
| dashboard to ai-manager and worker | admin key | grant, derived from the same key (SEC-11) | size limits, hash re-check | "could not be read", Try again |
| agent checkout to GAOS | none, untrusted | — | path, mode, size and secret rules (SEC-3, SEC-4, SEC-5) | whole change refused |
| dashboard to GitHub | issue token, now a write token (SEC-9) | repository allowlist, not re-checked on retry (SEC-2) | tree read-back before the branch exists | closed reason codes |
| GitHub to the repository's CI | GitHub | the repository's own workflows | **nothing** (SEC-1) | — |

The reviewer brief says the back-office cookie checks nothing. That is out of date: the session is now verified by MAC and account fingerprint (`dashboard/auth.go:369-400`), so I raise no finding on it.

## Findings

### SEC-1 Agent-written code runs in CI with repository secrets before anyone has read it - Severity: High
- Component: push and pull request steps; GitHub Actions
- Evidence:
  - `design:102` refuses only changes to the workflow files themselves. `design:146-149` pushes to a same-repository branch and opens a non-draft pull request, with no workflow check.
  - The auto-fix path does check. It reads the workflows and refuses the write when one would run with secrets (`dashboard/autofixpr.go:329-355`, `dashboard/autofixcheck.go:717`). The revision path does the same (`dashboard/prrevision.go:857`).
  - The risk is a registered open question (`pustaka/docs/product/open-questions.html:951-957`, OQ-40), which the design does not mention.
- Attack path: An agent that was prompt-injected, or is simply wrong, changes a test, build script, package manifest or Dockerfile. An existing `push` or `pull_request` workflow then runs that code with the repository's secrets. Fork protection does not apply, because the branch is in the same repository. The operator has seen file names only (`design:32-39`, `design:288`), so the human review in §4 comes after the code has run.
- Remediation:
  - Before the **branch** step, read the workflows at the pinned commit and apply `ciSecretsRisk` with the head branch, base branch and changed paths.
  - Refuse on a risk or an unreadable workflow, with its own sentence in §3.3.
  - If the operator wants to accept the risk for a repository, make that an explicit recorded consent like `CIConfirmed`.
  - Add the threat to §4, a test, and a reference to OQ-40.
- Effort: small

### SEC-2 "Try again" skips every authorisation check once a commit exists - Severity: High
- Component: click state machine
- Evidence:
  - The checks for card in `REVIEW`, issue published, repository still allowed and no run in progress exist only inside `prepareRepositoryChange` (`design:89`).
  - The **check** step that calls it is "Skipped when `Commit` is set" (`design:145`), and the `seen` comparison is in the same step.
  - The **claim** step checks only for a concurrent click and the reviewer rule (`design:144`).
  - `changeRepositoryPR` is specified to compare only the `Claim` (`design:140`). The function it is modelled on also re-checks live mode and the allowlist (`dashboard/store_arcade_repository_task.go:124-128`).
- Attack path:
  - A click fails after the commit step. The operator then removes the repository from `GAOS_GITHUB_ISSUE_REPOS`, unlinks it from the product, or moves the card out of Review. A later "Try again" by any writable account still creates the branch, pushes and opens the pull request.
  - A failed section lists the checkout as it is now (`design:197`), while the retry pushes the older stored `Commit`. If files changed without a new finished run, the operator approves one list and publishes another. That breaks BR-81 (`design:261`).
- Remediation:
  - Split the preconditions from the file comparison, and run them on every claim and again before the branch, push and pull steps.
  - Have `changeRepositoryPR` re-check the allowlist and live mode under the lock.
  - Always compare `seen` with the stored `Digest`. When a `Commit` exists, show the file list of that commit.
  - Extend TC-1366 and TC-1368 with a repository revoked, and a card moved, between attempts.
- Effort: small

### SEC-3 The secret screen misses the token type this feature uses, and secret-bearing file names - Severity: Medium
- Component: §3.3 content rules
- Evidence:
  - `design:105` relies on `screenBody`. Its GitHub detector covers only the `gh?_` prefixes (`dashboard/egress.go:376`), while fine-grained tokens start with the prefix defined at `dashboard/github.go:40`. They are caught only when an assignment precedes them (`dashboard/prreview.go:444`).
  - The egress pass treats names such as `.env`, `.netrc`, `*.pem` and `*.key` as findings by themselves (`dashboard/egress.go:387-397`). The refused-path table at `design:97-105` has no such row.
- Attack path: An agent writes a fine-grained token on a line of its own, or commits an environment or key file whose contents match no detector. GAOS publishes it to GitHub, where it stays in history. L4 (`design:295`) accepts unknown shapes, but this shape is known.
- Remediation: Add a fine-grained GitHub token detector to the shared table, and refuse any new or changed path for which `isEnvFile` is true. Test both.
- Effort: quick-win

### SEC-4 Hidden Unicode in agent code is not refused - Severity: Medium
- Component: §3.3 content rules
- Evidence: The auto-fix refuses added lines with bidirectional or zero-width characters (`dashboard/autofixcheck.go:424`). The table at `design:97-105` has no equivalent and requires only UTF-8 text.
- Attack path: An injected agent writes code that displays differently from how it compiles. §4 names a person's review of the pull request as the backstop for bad content (`design:218`), and this targets exactly that reader.
- Remediation: Refuse a change whose added lines fire `hasBidi`, giving file and line. Add it to TC-1363.
- Effort: quick-win

### SEC-5 The refused-path list leaves out other CI, ownership and agent-instruction files - Severity: Medium
- Component: §3.3 path rules
- Evidence:
  - `design:102` names two `.github` subfolders and GitLab's files. The auto-fix refuses all of `.github/**`, plus `**/.gitlab-ci.yml` at any depth (`dashboard/autofixglob.go:11-17`).
  - `design:103` names the Claude, Codex and Gemini files only.
- Attack path: An agent change can edit:
  - `CODEOWNERS`, which weakens the required review;
  - `.github/dependabot.yml`;
  - another CI system's file, such as a Jenkinsfile (GAOS products do use Jenkins, BR-65) or `.circleci/`;
  - other assistants' instructions, such as `.github/copilot-instructions.md` or `.cursor/**`.
- Remediation: Refuse `.github/**` as a whole, `CODEOWNERS` in any location, `**/.gitlab-ci.yml`, the common CI files and the other assistants' instruction files. Match without regard to letter case for the whole list, not only the instructions row. Share one list with the auto-fix.
- Effort: quick-win

### SEC-6 Any writable account can publish agent code with a write token - Severity: Medium
- Component: §3.8 authorisation
- Evidence:
  - `design:204` allows every account that is not read-only, "like moving the card".
  - Starting a review, which only posts comments, requires the auto-fix admin list (`dashboard/reviewnow.go:177`).
  - Repository-task receipts and retries are limited to the account that created the batch (`dashboard/handlers_repository_task.go:218`).
- Attack path: One compromised or careless ordinary account can push code to every allowed repository under the issue account's identity, including from cards it did not create. With SEC-1 open, that also starts CI.
- Remediation: Require `autoFixAdmin` for the POST, or record in D-154 why this privileged write is open to more accounts than a review start. If it stays open, the operator should accept that explicitly.
- Effort: quick-win

### SEC-7 The timeline event would name the wrong person - Severity: Medium
- Component: §3.9 audit trail
- Evidence:
  - `design:209` reuses `RepositoryIssueState` and specifies its text, `Rule` and `Version`, but not its actor. The existing builder fills the actor from the batch creator (`dashboard/repository_task.go:173-177`).
  - `design:204` promises "The record keeps who clicked", but the record has one `Actor` field and each click stores a new claim (`design:123-124`, `design:144`).
- Attack path: Account B publishes a card created by account A, and the append-only timeline says A did it. A second person's "Try again" also overwrites the first clicker in the record.
- Remediation: State that the event's `Actor` is the alias of the account that clicked. Keep the account that started the commit separate from the one that last retried. Assert both in TC-1364 and TC-1366.
- Effort: quick-win

### SEC-8 Opening a sheet triggers unbounded expensive work - Severity: Medium
- Component: `GET /ui/repository-result/{id}/{taskId}`
- Evidence:
  - The GET prepares the full change unless a pull request is working or open (`design:197`). That is a walk of up to 20,000 files and 512 MiB for up to 20 s (`design:77`, `design:81`), plus GitHub tree and blob reads.
  - It is open to read-only accounts (`design:203`) and fires on each sheet load and card move. No cache, concurrency limit or rate limit is specified.
  - The comparable forge action has both a busy guard and a per-minute cap (`dashboard/reviewnow.go:374-396`).
- Attack path: A signed-in read-only account, or a few open tabs, repeatedly loads the section. This ties up worker disk and CPU, and spends the GitHub quota of whichever token makes the reads. The design does not say which token that is.
- Remediation:
  - Allow one preparation per card at a time and share its result.
  - Cache by card, attempt and pinned commit for a short time, with the click always re-reading.
  - Add an instance-wide cap, and a limit on concurrent walks in the worker.
  - Name the token used for reads.
- Effort: small

### SEC-9 The issue token becomes a push credential with no check that branches are protected - Severity: Medium
- Component: credentials
- Evidence:
  - `design:226` accepts that a leaked token "can push to unprotected branches".
  - `deploy/README.md:168-172` documents this token as Issues write only.
  - The GitHub client can already read protection (`dashboard/githubwrite.go:184`), but the design never uses it.
- Attack path: A leaked token or a defect in the dashboard could push directly to an unprotected source or default branch of every repository in the token's list. The `gaos/issue-` prefix guard is only in GAOS code and does not bind a stolen token.
- Remediation:
  - Preferably use a separate token file for the pull-request writes, so that issue creation keeps its narrow scope. If the operator's "same account opens it" decision stands, both tokens can belong to that account.
  - Refuse the click, or warn, when the card's source branch is not protected.
  - Write the branch-protection requirement and a token expiry into `deploy/README.md`.
- Effort: small

### SEC-10 The new record field leaks through the receipt JSON - Severity: Low
- Component: record and existing receipt route
- Evidence: The receipt answers non-HTMX callers with the raw entries (`dashboard/handlers_repository_task.go:274-276`). `design:119-138` adds `Claim` and `Actor` to that entry without limiting what is serialised.
- Attack path: The batch creator reads another account's identifier and the live claim value. The claim alone grants nothing, because it is compared only inside the store.
- Remediation: Return a view type from the receipt route that omits `Claim` and gives `Actor` as an alias. State this in the change list.
- Effort: quick-win

### SEC-11 The grant is permanent and is not a second factor - Severity: Low
- Component: worker route authentication
- Evidence: The grant is an HMAC over the workspace id and commit, keyed with the ai-manager admin key (`dashboard/repository_dispatch.go:47-51`). It has no expiry or purpose field. `design:76` requires the bearer **and** the grant, and `design:223` concedes that both come from one key.
- Attack path: Anyone with the admin key can compute every grant. A grant captured from a job request also works for reading. Conversely, rotating the key would make finished checkouts unreadable, because the stored proof would no longer match, and the design gives no message for that 403.
- Remediation: Describe the grant as a workspace binding, not an independent control. Derive the read grant with its own purpose label. Add a sentence for the case after a key rotation.
- Effort: small

### SEC-12 The task title reaches the commit message and pull request title unneutralised - Severity: Low
- Component: commit and pull request text
- Evidence: `design:146` and `design:160` use the title as typed. Validation rejects only control and bidirectional characters (`dashboard/repository_task.go:102-118`). BR-71 neutralises mentions and closing keywords for GitLab only.
- Attack path: A title with a closing keyword and another issue's reference can close that issue when the commit reaches the default branch. A CI-skip marker in the title can suppress the checks that a reviewer expects on agent code.
- Remediation: Neutralise closing keywords, mentions and CI-skip markers in the commit message and pull request title. Leave the issue title as it is.
- Effort: quick-win

### SEC-13 Two worker containment claims are stronger than their mechanism - Severity: Low
- Component: worker walk and ignore check
- Evidence:
  - `design:79` and `design:216` say `os.Root` keeps every read inside the folder. It stops path and symlink escapes, but not hard links or mounts inside the folder.
  - `design:80` runs git on agent-written ignore patterns. `design:81` says the request stops after 20 s, but not that the git process is killed.
- Attack path: If the agent's job can create a hard link to a file that the server process can read, the walk treats it as ordinary content. Whether it can depends on the job isolation, which cannot be checked from here. Costly patterns could leave git processes running.
- Remediation: Report regular files with more than one link as mode `other`. Run git under the request's context with a kill on timeout and an output limit. Add both to TC-1361.
- Effort: quick-win

## What holds up

- Comparing hashes against GitHub's tree, instead of running git on the agent's `.git`, is the right control.
- Reading the new tree back before any branch exists is sound.
- Refusing the whole change on one bad file avoids partial publication.
- GAOS takes the branch, repository and issue from its own record, never from the agent's reply.
- GitHub's own text is never stored or shown.

SEC-1 and SEC-2 are High, so under `docs/rules/gaos-design-review.md:101` the design cannot go to Approved while either is open.

Counts: Critical=0 High=2 Medium=7 Low=4
