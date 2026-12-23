# Security review: A repository card opens its own pull request, on a click

Document: `/home/ardi/devel/projects/ardihikaru/my-projects/gaos-repository-task-pr/docs/designs/repository-task-pr.md` (revision 2). Paths below are relative to the repository root. "Design" means this document.

## What this proposes

- A repository card in Review gains a **Result** section that lists the files the agent changed. On an administrator's click, GAOS creates a commit, a `gaos/issue-…` branch linked to the issue, a non-draft pull request into the source branch, and a reviewer request.
- A new read-only worker route, passed through ai-manager, returns file paths, modes, hashes and content. It never uses the checkout's `.git`.
- GAOS compares that answer with GitHub's tree of the pinned commit. It refuses the whole change if any rule fails: size, path, mode, CI files, AI instruction files, secret shapes, or workflows that use secrets.
- The operator's click carries a digest of what they saw. Each GitHub write follows a stored step whose conditions are re-checked under the store's lock.
- The existing issue token gains Contents: write and Pull requests: write.

## How the existing system works, per this document

- GAOS opens an issue and pins one commit. The worker makes a checkout that the agent edits freely, including `.git`, and that stays after the turn.
- The agent is told not to push. Today a person must log in to a server to turn the result into a pull request.
- The worker trusts the admin bearer. A grant derived from the same key ties a job to one workspace and commit.
- The auto-fix has its own write token, draft pull requests and a CI-secrets check. Pull request events reach GAOS through Brain Town and start GAOS's reviewer, which only comments on pull requests GAOS opened.

No section was impossible to paraphrase.

## Trust boundaries touched

| Boundary | Authenticates | Authorises | Validates | If the far side fails |
|---|---|---|---|---|
| Browser to dashboard | Back-office session (`dashboard/auth.go:668-691`) | Admin list, not read-only | `crossOriginOK`, `seen` digest | Section shows a reason |
| Dashboard to ai-manager to worker | Admin bearer | Grant (mix-up check only, as stated) | Hash of each content, path and mode rules | Closed set of reasons |
| Agent's checkout to GitHub | Issue token | Allowlisted repository, card state | §3.3 rules, tree read-back | Stops; retry continues |
| GitHub Actions running the branch | GitHub | **Only the §3.3 workflow scan** | See SEC-1 to SEC-3 | Not observable by GAOS |

The rubric's warning that the back office authenticates nobody no longer matches the code. `gateServe` requires a session and refuses writes from read-only accounts, so the design's "only an administrator" rule can be implemented.

## Findings

### SEC-1 The reused CI scanner misses common triggers, so agent code can run with secrets - Severity: High
- Component: CI secrets check (§3.3, §4)
- Evidence: Design lines 124 and 261. The gaps in the scanner it relies on are:
  - **Path and branch globs.** `dashboard/egress.go:424-451` treats `**` as special only when it is a whole path segment. GitHub's documented `**.go` form matches at any depth. Here it does not match `pkg/utils/age/age.go`, so `ciPathsTrigger` (`dashboard/autofixcheck.go:647-659`) answers "not triggered". A branch filter such as `gaos**` fails the same way.
  - **`branches-ignore` on pull requests.** `dashboard/autofixcheck.go:612-637` tests the head branch as well as the base. A `pull_request` workflow that ignores `gaos/**` is judged not triggered, although GitHub compares that filter with the base only.
  - **Events.** `dashboard/autofixcheck.go:446` knows only `push`, `pull_request` and `pull_request_target`. It omits `create`, which the new branch fires. It omits `pull_request_review`, which GAOS's own reviewer fires. It also omits `workflow_run`, which follows another workflow.
  - **Default branch.** The design reads workflows at the pinned commit and the source branch head only. `workflow_run`, and `pull_request_target` under GitHub's current behaviour, take the workflow from the default branch. The design's own example source branch is not the default.
- Attack path: An agent steered by repository content writes a hostile test or build script. The repository has a secret-using workflow with one of these ordinary filters or events. The check passes, the operator clicks, and the code runs with the secrets before anyone has read it. The section has given an implicit assurance that this cannot happen. The first repository has no workflow, so this is latent there. I rate it High and not Medium because this check is the only control on that path.
- Remediation:
  - For this feature, refuse when any workflow on the pinned commit, source head or default branch references a secret, regardless of its trigger or filters.
  - If filters must be honoured, treat any pattern the matcher cannot express exactly as a match. Compare pull request filters with the base only. Add the missing events.
  - Add each case above to TC-1363.
- Effort: small

### SEC-2 The check ignores privileges that are not `secrets.*`, and drops the auto-fix's other safeguards - Severity: High
- Component: CI secrets check, pull request creation
- Evidence:
  - `dashboard/autofixcheck.go:679-692` exempts `GITHUB_TOKEN` and does not look at `permissions:`, OIDC (`id-token: write`) or `runs-on: self-hosted`.
  - Design line 124 calls this "the auto-fix's rule". The auto-fix also requires the operator's `CIConfirmed` statement (`dashboard/autofix.go:212-213`) and opens drafts only (`dashboard/githubwrite.go:515-523`).
  - OQ-40 names the check and that consent together as today's guard (`pustaka/docs/product/open-questions.html:952-959`).
  - This design uses neither. It opens with `draft: false` (Design line 175) and lists consent only as a future way past a refusal (Design line 341).
- Attack path: Agent code runs from a same-repository branch, so it does not get the read-only token a fork gets. If the workflow or repository default grants a write token, the code can push to unprotected branches. With OIDC it can obtain a cloud identity. On a self-hosted runner it reaches the internal network. The scanner reports no risk in each case.
- Remediation:
  - Refuse, or require recorded per-repository consent, when a triggered workflow has write permissions, `id-token: write`, a non-GitHub-hosted runner, or no explicit `permissions:` block.
  - Require a per-repository operator statement equivalent to `CIConfirmed` before the feature works on a repository.
  - Correct the claim that this is the auto-fix's rule, and list the remaining difference in §8.
- Effort: small

### SEC-3 "Try again" skips the CI check, however old the first check is - Severity: Medium
- Component: Click steps (§3.4)
- Evidence: Design line 172 says the check step is "Skipped when `Commit` is set for the latest attempt". The conditions re-checked before each write (Design lines 162-165) do not include the workflow scan. The branch and pull steps are the ones that start CI.
- Attack path: A click fails at the branch step. Hours or days later a teammate adds a secret-using workflow to the source branch. The operator clicks **Try again**, no scan runs, and the pull request triggers the new workflow with agent code. No attacker action is needed beyond the agent's earlier content.
- Remediation: Run the workflow scan immediately before `branch` and again before `pull` on every try, including resumed ones. Add a workflow introduced between two tries to TC-1366.
- Effort: quick-win

### SEC-4 The operator publishes content they were never shown, and repository visibility is not checked - Severity: Medium
- Component: Result section, egress to GitHub
- Evidence:
  - The section shows only a sign and a path (Design lines 34-43).
  - Showing the diff is rejected because "Nothing runs with secrets and nothing is merged by the click" (Design line 340). That reason does not consider disclosure.
  - Detection covers known shapes only (Design lines 263 and 347).
  - The catalog write already refuses a non-private repository (`dashboard/automationplanner.go:606`, `dashboard/githubwrite.go:436-445`). This design has no equivalent.
- Attack path: The agent runs with full permissions on the worker (R-14, `pustaka/docs/product/brd.html:1465`). It can place worker data, encoded so no detector fires, in a plausible test file. The operator sees a normal file name and clicks. In a public repository the data is public at once and cannot be recalled.
- Remediation:
  - Call `repoPrivate` in the check step. Refuse a non-private repository, or require explicit per-repository consent.
  - Offer the added lines on demand in the section, since GAOS already holds them. At minimum, state in the section that the content has not been shown.
- Effort: small

### SEC-5 Another turn on the same worker may alter the checkout before the click - Severity: Medium
- Component: Worker checkout, provenance
- Evidence:
  - Design line 91 keeps the checkout until the workspace is deleted.
  - OQ-47 records that "a workspace is a folder, not a wall" and that one turn could reach another's folder on the same host (`pustaka/docs/product/open-questions.html:996`). The design neither cites it nor lists it in §8.
  - `deploy/README.md:174-176` mentions an isolated job image for this worker. That code is in the other repository, so I could not verify whether it closes the gap.
- Attack path: A card sits in Review for days. A later turn, possibly for another product and reading untrusted text, edits a file already on the list. The operator opens the section afterwards, so the digest is computed over the altered files and matches. The content is attributed to the wrong card and attempt.
- Remediation:
  - Record the listing digest when the turn ends, and compare it when the section is read. Say so in the section when it differs.
  - State which isolation the repository worker provides, with its anchor. If it is only a folder, add OQ-47 to §8.
- Effort: small

### SEC-6 The refused-path list omits files that hide a diff, run on open, or steer other agents - Severity: Medium
- Component: §3.3 refusal table
- Evidence: Design lines 115-116 define the lists.
  - `.gitattributes` is not refused anywhere. The design mentions it only for the listing and for line endings (Design lines 318 and 345).
  - Missing agent instructions: `.gemini/**`, `.codex/**`, `.agents/**`, `.clinerules`, `.roo/**`.
  - Missing files that run on a developer's machine: `.vscode/**`, `.devcontainer/**`, `.husky/**`, `.pre-commit-config.yaml`.
  - Missing CI definitions: `.buildkite/**`, `.woodpecker*`, `appveyor.yml`, `cloudbuild.yaml`.
- Attack path: The agent adds a `.gitattributes` line that marks its source files as generated or binary. GitHub then collapses or suppresses their diff, so the reviewer the design relies on may not see the change. Separately, a planted editor task or commit hook can run when a developer checks out the branch.
- Remediation: Refuse `.gitattributes` and the files above, in any folder and letter case. Keep the list in one named table with a test per entry.
- Effort: quick-win

### SEC-7 One token now files issues and can push code, and its protections are documentation only - Severity: Medium
- Component: Issue token
- Evidence:
  - Design line 270 admits that a leak could push to any unprotected branch, including the source branch. The answer is text in `deploy/README.md`.
  - The present instruction asks only for Issues write (`deploy/README.md:168-172`).
  - A read of branch protection already exists (`dashboard/github.go:450-459`) and is not used here.
- Attack path: Someone who obtains the token file or a backup of it pushes directly to an unprotected source branch, with no pull request and no GAOS record. Before this change the same leak could only write issues.
- Remediation:
  - Read the source branch's protection during the check step and show a plain warning, or refuse, when it is unprotected.
  - Use a separate token of the same account for Contents and Pull requests. That keeps the author unchanged and leaves issue filing on the narrower token. If the operator keeps one token, record that as an accepted risk in the decision entry.
- Effort: small

### SEC-8 The issue token's writer inherits methods this feature must never use - Severity: Low
- Component: `ghWriter` reuse
- Evidence: Design line 206 makes a second full `ghWriter`. That type can also delete `gaos/fix-` branches, fast-forward branches and close pull requests (`dashboard/githubwrite.go:448`, `:464`, `:559`). `updateRef` refuses the default branch only, so a source branch such as `develop` is not excluded there.
- Attack path: No direct path today. A later caller handed this writer could move the source branch or close a pull request with the issue account, against this design's promise that a branch is never moved.
- Remediation: Expose the writer to the new code only through a narrow interface with the listed methods. Test that it offers no ref update, ref delete or close.
- Effort: quick-win

### SEC-9 Recognising the agent's pull request depends on a record the design says can be lost - Severity: Low
- Component: `agentAuthored` (§3.5)
- Evidence: Design line 214 matches on the stored repository and number. Design line 167 allows a failed store after a GitHub write, and Design line 330 says a rollback drops the field. `agentAuthored` answers false when its read fails (`dashboard/prrevision.go:161-164`), and the review event is then chosen from that answer (`dashboard/prreview.go:905-921`).
- Attack path: The pull request is created but its number is not stored. GAOS treats agent work as a person's, and may request changes or plan a review fix, against BR-61.
- Remediation: Also treat a same-repository head branch starting with `gaos/issue-`, opened by the issue account, as agent-authored. Add the lost-record case to TC-1370.
- Effort: quick-win

### SEC-10 The title rule does not deliver "close no other issue" - Severity: Low
- Component: Titles (§3.4)
- Evidence: Design line 192 rewrites `@`, `#` and square brackets only. GitHub also accepts `GH-<number>` and a full issue URL as references after a closing keyword.
- Attack path: A back-office user who can create cards words a title so that merging the pull request closes an unrelated issue. The administrator who clicks sees no warning.
- Remediation: Also neutralise `GH-<number>` and issue or pull request URLs in the title and commit subject, or remove the claim. Extend TC-1369.
- Effort: quick-win

### SEC-11 §4 says file names are screened for credentials, but §3.3 has no such rule - Severity: Low
- Component: Secret screening
- Evidence: Design line 263 says "Added lines and file names are screened". The table applies `screenBody` to added lines only (Design line 119). File names get `fixPathOK` and `isEnvFile`. `isEnvFile` is case-sensitive (`dashboard/egress.go:399-411`), while the neighbouring rows match any letter case.
- Attack path: A credential-shaped file name reaches the commit, the pull request body and the stored record. A file named `.ENV` is not recognised by its name.
- Remediation: Run `screenBody` over each path and refuse without repeating the path. Lower-case the base name before `isEnvFile` in this check. State both in the table.
- Effort: quick-win

### SEC-12 The listing may still honour a user-level ignore file - Severity: Low
- Component: Worker listing (§3.2)
- Evidence: Design line 86 uses `--exclude-standard` and says the environment has no global or system config. Git also reads a default ignore file under the user's configuration directory, even when no config names it. Whether `gitRun` changes the home directory is in the workspace repository, so this is unverifiable from here.
- Attack path: If the agent can write to the home directory of the user that runs the listing, it can hide new files from it. The files would appear only as "ignored paths left out", so the pull request would be silently incomplete.
- Remediation: Set the home and XDG configuration directories to the private temporary folder, or pass an explicit empty excludes file. Add this case to TC-1361.
- Effort: quick-win

## Checked and found sound

- Using GitHub's tree as the base, and never the checkout's `.git`, removes the config, hook and filter class of attack.
- `os.Root`, unfollowed symlinks and refused hard links answer the link-to-secret threat.
- The digest, a claim per click, conditions re-checked under the lock, and the tree read-back answer replay and look-then-click races within GAOS.
- Reason codes keep GitHub's text and matched secrets out of the record and the page, in line with the client's existing rule (`dashboard/github.go:324-332`).
- The change adds no event type, so BR-05 holds. It publishes no new host or topology.

Under `docs/rules/gaos-design-review.md:101-102`, SEC-1 and SEC-2 block the move to Approved.

Counts: Critical=0 High=2 Medium=5 Low=5
