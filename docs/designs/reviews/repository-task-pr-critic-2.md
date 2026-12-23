I reviewed `/home/ardi/devel/projects/ardihikaru/my-projects/gaos-repository-task-pr/docs/designs/repository-task-pr.md` (revision 2) against the rubric, the business rules and the `dashboard/` code. I could not check claims about the workspace repository (`apps/…`) or the dated GitHub and git experiments.

**Strongest counter-argument:** the design promises more than its mechanisms deliver in three places.
- "Never when a workflow would run it with secrets" rests on a check that knows three events and is skipped on retry.
- "The branch is created from the issue" rests on a GitHub call nobody has tried.
- "Open" is treated as final, although pull requests get closed.

### The CI-secrets check does not support the "never" in BR-81 - Severity: Major
- Affected scope: §3.3 "CI secrets", §4 row 3, §5 BR-81, §7 "Nothing runs with secrets"
- Finding and rationale:
  - `ciSecretsRisk` considers only `push`, `pull_request` and `pull_request_target` (`dashboard/autofixcheck.go:446`, applied at `:600-607`).
  - A same-repository branch and a non-draft pull request also fire other events. Examples are `create`, `pull_request_review` and `workflow_run`.
  - `pull_request_review` matters most, because §3.5 expects GAOS's own reviewer to post a review, which fires it.
  - The check also deliberately ignores `GITHUB_TOKEN` (`:684`). A workflow with write permissions, OIDC or a self-hosted runner therefore passes.
  - L5 admits only the gap for CI outside GitHub Actions. The design copies the auto-fix's rule but drops that feature's second guard, the operator's `CIConfirmed` consent (OQ-40, `open-questions.html:953-955`).
- Recommendation: Extend the event set for this feature, and refuse on write permissions, `id-token` and self-hosted runners. Otherwise, reword BR-81, §4 and §7 to the exact events checked and add the remainder to §8. Add the chosen events to TC-1363.

### "Try again" skips the CI-secrets check - Severity: Major
- Affected scope: §3.4 step table, row "check"
- Finding and rationale:
  - The check step is "Skipped when `Commit` is set for the latest attempt". The workflow check lives inside `prepareRepositoryChange`, so it is skipped too.
  - The commit cannot change, but the source branch's head can, and §3.3 reads workflows there for that reason.
  - If the branch step fails today and is retried next week, a secret-using workflow added in between is never seen. The conditions in `changeRepositoryPR` do not cover it either.
- Recommendation: Run the CI check immediately before the branch step and before the pull step on every try, whether or not `Commit` is set. Add this case to TC-1366.

### A closed or merged pull request is a dead end and is shown as open - Severity: Major
- Affected scope: §2 row "Open", §3.4 "claim", "pull" and "A rework", §3.7
- Finding and rationale:
  - Once `State` is `open`, the section answers "from the record alone" and offers no button. It keeps saying "Pull request #252 is open" after a merge or a close.
  - The rework rule covers only a card that "ran again after a failed click".
  - Suppose the reviewer rejects and closes the pull request, and the operator moves the card to Ready and runs it again. The record is still `open`, the claim is refused because "nothing is left to do", and the new attempt can never be sent.
  - This is the normal rejection path. The design's own message, "or run the card again", leads into it.
- Recommendation: Read the pull request's state from GitHub when the section opens, and show open, merged or closed. Define the transition for closed-unmerged with a newer attempt: start over with `Round`+1. Say what happens when it is still open and a newer attempt exists. Add both to TC-1366.

### The operator's first decision rests on an untried GitHub call - Severity: Major
- Affected scope: §1 first bullet, §3.4 "The branch", §6 "Live check"
- Finding and rationale:
  - The operator decided that the branch is created from the issue and shows under Development. The design says the mutation's permission and its acceptance of an unreferenced commit are "not documented and not tried yet".
  - If either fails, every click silently falls back to an unlinked branch. GAOS never moves or deletes a branch, so that branch stays unlinked.
  - The alternative that avoids the second unknown, a linked branch at the pinned commit moved forward afterwards, was rejected without knowing whether the chosen route works. `docs/designs/README.md` rule 6 says nothing is left undecided.
- Recommendation: Try the mutation once on a scratch repository with a fine-grained token before approval, and record the result. If it refuses an unreferenced commit, choose between the fallback and the rejected alternative with the operator.

### The linked-branch step leaves outcomes undefined - Severity: Major
- Affected scope: §3.4 "The branch", points 1 to 3
- Finding and rationale:
  - Point 3 covers only "answered with an error and the branch is still not there". Three outcomes have no rule:
    - a timeout or lost answer with no branch visible yet;
    - a success or null answer with no branch visible;
    - a branch that appears at another commit after the mutation.
  - A delayed read could send GAOS to `POST git/refs`, which returns 422 because the branch now exists. The reason table would call that `github-error`.
  - The mutation needs the node ids `issueId` and `repositoryId`. No step reads them, and the list of new writer methods omits that read.
- Recommendation: Give a full outcome table, including a re-read after a 422 from `git/refs`. Name the call that supplies the two node ids.

### Findings on these pull requests are answered by nobody - Severity: Major
- Affected scope: §3.5 "It is an agent's pull request", §5 phase 5 register row
- Finding and rationale:
  - `agentAuthored` returning true turns off two things: "request changes" (`dashboard/prreview.go:916`) and the low-finding fix (`:997`). BR-61 justifies this because "the revision loop answers it (BR-69)" (`brd.html:1312`).
  - Here the loop is deliberately not started. A medium finding becomes a plain comment and the review card ends DONE (`prreview.go:1001-1002`).
  - The result is weaker than for a human's pull request, on code the design says nobody has read. The design presents this as compliance with BR-61, and lists no amendment to BR-61 or BR-69.
- Recommendation: Either let the reviewer request changes on these pull requests, or keep comment-only and have a medium finding hold the card for a person. Record the choice as an explicit amendment to BR-61 and BR-69 in phase 5.

### The secret rule will refuse ordinary code, and L4 understates it - Severity: Major
- Affected scope: §3.3 row "An added line where `screenBody` fires", §8 L4
- Finding and rationale:
  - L4 describes "a long value assigned to a name with 'token' in it". The `env-assignment` detector needs only six non-space characters after `:` or `=` (`dashboard/egress.go:366-367`), and `screenBody` applies it to any text (`dashboard/prreview.go:453-457`).
  - Added lines such as `Password: "secret",`, `AccessToken: accessToken,` or `token = getToken()` all match.
  - One match refuses the whole change, there is no override, and running the card again will probably produce the same line. Tests for login, API clients or configuration would often be unsendable.
- Recommendation: Use the credential-shape detectors for a hard refusal, and a stricter rule for assignments, such as a quoted literal of real length. Measure the rate on the first repository's existing code before fixing the rule. Correct L4 either way.

### File names are said to be screened, but no rule does it - Severity: Nit
- Affected scope: §4 row "The agent puts a credential in the code", §3.3 table
- Finding and rationale: §4 says "Added lines and file names are screened". §3.3 checks paths only with `fixPathOK` (characters and shape) and `isEnvFile` (known names), and runs `screenBody` on added lines only.
- Recommendation: Run `screenBody` on each path as well, or remove "and file names".

### TC-1363 asserts case-insensitivity that `isEnvFile` lacks - Severity: Nit
- Affected scope: §6 TC-1363, §5 row `dashboard/egress.go`
- Finding and rationale: The test covers "every row … in upper and lower case". `isEnvFile` compares the base name exactly (`dashboard/egress.go:399-411`), so `.ENV` or `server.PEM` is not refused. The change list adds only the token shape to that file.
- Recommendation: Lower-case the path before the call in `prepareRepositoryChange`, and say so in the table row.

### The author's name can be wrong after a token change - Severity: Nit
- Affected scope: §3.4 "The author is the entry's existing `Writer`", §3.5
- Finding and rationale: `Writer` is stored when the issue is published (`dashboard/handlers_repository_task.go:179-184`). If the token file later belongs to another account, "Opened by octo-writer" is false. The checks "by our account" and "same as the reviewer" would then use a different login from the one shown.
- Recommendation: Use the token's current `selfLogin` for the sentence and both checks, and store it in the record.

### `By` and `Retried` do not say what they hold - Severity: Nit
- Affected scope: §3.4 `repositoryPR`
- Finding and rationale: The fields could hold an e-mail address or an alias. Events carry only the alias (`dashboard/prflow.go:751-758`), while the batch stores the address.
- Recommendation: State which one is stored and which one is shown.

**Confirmed as sound**
- The comparison with GitHub's tree avoids trusting the checkout's `.git`.
- The response limit is as described (`dashboard/github.go:322`, `:387`).
- Storing each step before its write fits `persistRepositoryBatch`.
- The event reuse respects BR-05 (`dashboard/fold.go:166`).
- The branch-name trace gap in `traffic.go` is real.
- The counts follow: 1,183 + 9 Go tests, and 1,351 + 11 cases plus 9 reserved ids gives TC-1371.

Counts: B=0 M=7 N=4
