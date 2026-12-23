# Security review: A repository card opens its own pull request, on a click (revision 3)

I read the design, the rubric and the GAOS source it cites. Paths under `apps/` belong to another repository, so I could not verify the worker and ai-manager claims. I opened no credential file.

## What this proposes

- An administrator clicks a button on a repository card in Review. GAOS then publishes the agent's changed files as one commit on a new `gaos/issue-…` branch, linked to the issue, and opens a non-draft pull request into the card's source branch.
- A new read-only worker route returns file lists, hashes and contents. It never uses the checkout's `.git`.
- GAOS compares those files with GitHub's tree for the pinned commit. It refuses the whole change if any file breaks a path, mode, secret or CI rule.
- The issue token gains Contents: write and Pull requests: write.
- A digest ties the click to the list that was shown. A claim record with named steps makes retries safe.
- The operator sees file names before the click, not the diff.

## How the existing system works, per this document

- GAOS opens a GitHub issue for a repository card and pins one commit. The agent edits a checkout on the worker and is told not to push.
- The finished files stay on the worker, and the operator has to log in to a server to publish them.
- Checkout access uses an HMAC grant derived from the ai-manager admin key.
- Repository jobs run in a container limited to their own workspace. Ordinary jobs on the same worker do not.
- The issue token is separate from the review and auto-fix tokens.
- GAOS's reviewer starts from GitHub's `pull_request` event, not from the reviewer request.

Both sections could be paraphrased, so there is no comprehension finding.

## Trust boundaries

| Boundary | Authentication and authorisation | Validation | If the far side fails |
|---|---|---|---|
| Browser to dashboard | Sufficient. The session is now verified (`dashboard/auth.go:422-437`), so "administrator only" can be implemented. POST needs `autoFixAdmin`, which fails closed (`dashboard/handlers_autofix.go:18-44`), plus the cross-origin check (`dashboard/auth.go:720`). | `seen` digest | Record stays `working`, then can be retried |
| Dashboard to ai-manager to worker | Admin bearer. The design says plainly that the grant is not a second secret. | Hash check on contents | Reason codes. See SEC-5 and SEC-9. |
| Dashboard to GitHub | Issue token, now much stronger. See SEC-6. | Read-back of the tree. See SEC-3 and SEC-4. | Reason codes |
| Agent content to repository and CI | One administrator click | See SEC-1, SEC-2, SEC-7, SEC-8 and SEC-10 | Whole change refused |

## Findings

### SEC-1 An allowed repository runs unread agent code with no remaining check - Severity: High
- Component: CI gate, `GAOS_REPOSITORY_PR_CI_ALLOWED`
- Evidence: `docs/designs/repository-task-pr.md:134-138`, `:366`; `dashboard/autofixcheck.go:717`; `pustaka/docs/product/open-questions.html:951-959`
- Attack path:
  - An agent steered by text in the issue or repository writes a hostile test or build script. The administrator sees only file names and clicks. The same-repository branch then runs that code with whatever secrets, write token or runner the workflow grants.
  - The setting is a standing consent for the repository, not for its current workflows. A workflow added later that uses secrets is covered silently.
  - The auto-fix combines workflow analysis, written consent and drafts. This path keeps only the consent.
  - Section 7 rejects showing the diff partly because "CI does not run unless the operator allowed it". That reason disappears in exactly this case.
- Remediation:
  - For an allowed repository, still run `ciSecretsRisk` as an extra refusal. It need not be complete to be useful as a second layer.
  - Tie the consent to a digest of the workflow files, and refuse when they change.
  - Show the added lines before the click whenever workflows exist.
- Effort: small

### SEC-2 CI other than GitHub Actions is not detected, although GAOS already has the evidence - Severity: High
- Component: CI gate
- Evidence: `docs/designs/repository-task-pr.md:115`, `:136`, `:288`, `:375`; `pustaka/docs/product/brd.html:1315` (Jenkins is a supported CI source)
- Attack path: A repository has a `Jenkinsfile` or `.circleci/` and no GitHub workflow. The gate finds nothing and publishes the branch, and that CI system runs the agent's code before anyone reads it. L5 discloses the gap, but the operator gets no warning at the click. The design already lists these file names to stop the agent editing them, and it already holds the full tree.
- Remediation:
  - Treat any CI file from the table at line 115, found at any of the three commits, as "has workflows", with the same refusal and consent.
  - Also refuse when the product has a Jenkins source configured for that repository.
  - Keep L5 only for CI that leaves no file in the repository, and state that limit in the "Ready" text.
- Effort: quick-win

### SEC-3 The workflow check can fail open on a 404 - Severity: Medium
- Component: new "workflow names" read
- Evidence: `docs/designs/repository-task-pr.md:136`, `:233`; `dashboard/githubwrite.go:334-339`
- Attack path: The existing reader treats a 404 as "no workflows". GitHub also answers 404 for a missing ref or for something the token may not see. If the source branch was deleted or renamed, or access was narrowed, the new method would report "none" if it follows that pattern. The design does not say what an unreadable result means.
- Remediation:
  - Resolve each branch to a commit first, and stop if that fails.
  - Read the workflow folder from that commit's tree. Accept "none" only when the tree was read in full and has no such folder.
  - State that any other answer refuses the change, and add this to TC-1363.
- Effort: quick-win

### SEC-4 Repository visibility is not checked again before publishing - Severity: Medium
- Component: step conditions and **Try again**
- Evidence: `docs/designs/repository-task-pr.md:122`, `:138`, `:179`, `:187`
- Attack path: The "must be private" rule belongs to `prepareRepositoryChange`, which a retry skips once `Commit` is set. Only the workflow rule is repeated before the branch and pull request. If the repository becomes public between a failed try and the retry, unread agent code is published publicly, which the design itself says cannot be undone.
- Remediation: Repeat the `repoPrivate` read beside both workflow re-checks, on every try, and refuse on error. Add the case to TC-1366.
- Effort: quick-win

### SEC-5 Another job can change a waiting checkout, and GAOS cannot tell - Severity: Medium
- Component: worker checkout integrity
- Evidence: `docs/designs/repository-task-pr.md:91`, `:376`; `pustaka/docs/product/open-questions.html:995-999`
- Attack path: An ordinary job on the same worker reads untrusted text, for example a pull request from another product. It runs outside the container and edits a finished checkout. The digest covers only the time between the look and the click, so the altered files are shown as the card's own work. They are then published under a trusted account.
- Remediation:
  - Take the file listing when the run ends and store its digest with the attempt.
  - At the look and at the click, refuse or warn clearly when the checkout no longer matches it.
  - This detects the tampering without waiting for OQ-47.
- Effort: small

### SEC-6 The stronger issue token has no verified limits - Severity: Medium
- Component: credential scope
- Evidence: `docs/designs/repository-task-pr.md:297`; `dashboard/githubissues.go:24-29`; `deploy/README.md:166-172`
- Attack path: Anyone who obtains the token file or controls the dashboard can push to unprotected branches of every listed repository, and can merge pull requests where the rules allow it. The design names the push risk but not the merge ability. Its mitigations are README advice that nothing checks. It also never says that the Workflows permission must stay off, although GitHub's own refusal to change workflow files is a useful backstop to GAOS's path rules.
- Remediation:
  - State in the design and README that Workflows and Administration must not be granted.
  - Name the merge ability in the D-154 risk record.
  - Read the source branch's protection (`branchProtected`, `dashboard/githubwrite.go:184`) and show a warning when it is unprotected.
- Effort: quick-win

### SEC-7 It is unclear whether the protected-path rules cover deletions - Severity: Medium
- Component: refusal rules
- Evidence: `docs/designs/repository-task-pr.md:108-118`, `:347`
- Attack path: The mode rule says "new or changed file", but the CI, ownership and AI-instruction rows name no change type. If an implementer applies them only to files with content, an agent can delete `CODEOWNERS`, a CI file or `.gitattributes`. That removes a required reviewer or a check, and the threat table claims it is refused.
- Remediation: State that every path rule applies to new, changed, mode-changed and deleted paths. Have TC-1363 test a deletion for each group.
- Effort: quick-win

### SEC-8 The secret rule misses common credential forms - Severity: Medium
- Component: secret screening
- Evidence: `docs/designs/repository-task-pr.md:126-132`, `:373`; `dashboard/prreview.go:444-459`
- Attack path: An agent copies a real credential into the change. These forms pass:
  - a quoted password shorter than 12 characters, or one containing a space;
  - an unquoted value in an XML element;
  - an unquoted value in a file type outside the configuration list, such as `.tfvars`.

  The design measured only how often the rule fires, not what it misses. The "Ready" text still says the files were checked "for known secrets".
- Remediation:
  - Extend the configuration list with at least `.json`, `.xml`, `.tf`, `.tfvars`, `.gradle` and `.env`-like names.
  - Add a rule for XML elements with secret names.
  - Use a lower length limit for password names.
  - Test against a set of planted fake secrets and record the misses.
- Effort: small

### SEC-9 The worker route returns more than GAOS needs - Severity: Low
- Component: `POST /v1/workspaces/{id}/checkout`
- Evidence: `docs/designs/repository-task-pr.md:85`, `:87`
- Attack path:
  - A caller with the admin key can request any path in the checkout, including files under `.git` and ignored files that the listing leaves out. The route has no rule against it.
  - "A symlink is not followed" is stated for the file itself, not for a parent folder. `os.Root` blocks escape from the root but does follow links that stay inside it, so a listed path can resolve to a different file in the checkout.
- Remediation:
  - Refuse any path with a `.git` component, in any letter case.
  - Refuse a path when any parent component is a symlink.
  - Check the type on the opened file, opened without blocking. Add these cases to TC-1361.
- Effort: quick-win

### SEC-10 The hidden-text and path lists have gaps - Severity: Low
- Component: refusal rules
- Evidence: `docs/designs/repository-task-pr.md:116-120`; `dashboard/prbody.go:67-75`; `dashboard/egress.go:391-397`
- Attack path:
  - `hasBidi` does not cover Unicode tag characters (U+E0000 to U+E007F) or other invisible characters such as U+2061 to U+2064. An agent can use them to hide instructions from a human that an AI reviewer still reads.
  - The path rules do not name `.gitmodules`, where a changed URL redirects a developer's submodule update. They also omit `.envrc`, `.idea/**` and `.githooks/**`.
- Remediation: Add those character ranges and paths, with one test case each.
- Effort: quick-win

### SEC-11 The permanent record does not say what was published - Severity: Low
- Component: audit trail
- Evidence: `docs/designs/repository-task-pr.md:278`, `:356`
- Attack path: The event holds the state, the pull request number and who clicked. The commit, digest, branch and attempt live only in the changeable batch record, and an older GAOS version drops that field at its next write. After a rollback, GAOS cannot show which content an administrator approved.
- Remediation: Put the commit id and a short digest in the event text of the commit and open steps. This needs no new event type, so BR-05 still holds.
- Effort: quick-win

### SEC-12 Any signed-in account can occupy the expensive read - Severity: Low
- Component: `GET /ui/repository-result/{id}/{taskId}`
- Evidence: `docs/designs/repository-task-pr.md:88`, `:146`, `:272`
- Attack path: A read-only account can open several cards repeatedly. Each open can hash up to 512 MiB on the worker and spend the write token's GitHub quota. Only two preparations run per dashboard and one listing per worker, so an administrator's click can time out. The design does not say whether failed results are kept, so failures may repeat at full cost.
- Remediation: Keep failed results briefly as well, let a click go ahead of waiting reads, and limit preparations per account.
- Effort: small

## Controls that hold up

- Comparing against GitHub's tree instead of running git on the agent's `.git` removes that attack class by design.
- The tree read-back before any branch exists is a strong check.
- The narrow writer has no method to move, force or delete a branch, or to close a pull request.
- Nothing from the agent's reply selects a repository, branch or issue.
- GitHub's error text is never stored, which matches `dashboard/github.go:324-338`.

SEC-1 and SEC-2 are High, so under `docs/rules/gaos-design-review.md:101-102` the design cannot move to Approved while they are open.

Counts: Critical=0 High=2 Medium=6 Low=4
