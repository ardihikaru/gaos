# Readiness review: `docs/designs/repository-task-pr.md` (revision 2)

I checked the design against the code at the cited lines and against the registers. I could not check any path under `apps/`, because those files are in the other repository.

**Solid, no finding:**
- **Identifiers:** D-154, BR-81 and TC-1361 to TC-1371 are the true next-free values.
- **Counts:** they follow from the change list. TC-1362 to TC-1370 are 9 Go tests, TC-1361 to TC-1371 are 11 cases, and 1,183 + 9 = 1,192. With the 9 reserved ids, 1,362 + 9 = 1,371 satisfies `deploy/check-workspace.sh`.
- **Files:** every GAOS file I looked up that is listed as modified exists. `repository_change.go` and `repository_pr.go`, listed as new, do not exist yet.
- **Code claims:** the claims about `github.go`, `autofixcheck.go`, `prrevision.go`, `traffic.go` and `repository_dispatch.go` match the code.

### Recording a result is bound by the same conditions as permission to continue - Severity: Major
- Affected scope: §3.4, "Every write to GitHub follows a stored step"; §3.6 `not-allowed-now`; TC-1366
- Finding: `changeRepositoryPR` is the only described way to store a step, and it refuses unless every condition holds. The same store also carries the result of the call just made: `Commit` is stored on entering `branch`, and `Number` on entering `reviewer`.
  - If the repository is withdrawn while `POST pulls` is in flight, bullet 2 refuses the store. The pull request then exists on GitHub and GAOS loses its number.
  - "Or `failed` with the reason when that can be stored" does not say which function stores it, or under which conditions. Through the same function, `not-allowed-now` can never be recorded.
  - "For `reviewer`: only that `Number` is set" can mean "instead of all the bullets" or "instead of the card condition only".
- Recommendation: Define two operations.
  - (a) Record an outcome (`Commit`, `Link`, `Number`, `failed` with `Fail`). It requires only a matching `Claim`.
  - (b) Enter the next step. It requires the full condition list.
  - Write the exact conditions for `reviewer`, and add a TC-1366 case where permission is withdrawn during `POST pulls`.

### An open record never ends, so a closed pull request blocks the card for good - Severity: Major
- Affected scope: §2 row "Open"; §3.4 "claim" and "A rework"; §8 N1, N2
- Finding: Once `State` is `open`, nothing reads GitHub again and the claim is refused because "nothing is left to do".
  - If the pull request is closed or merged, the section still says "Pull request #252 is open".
  - If the reviewer rejects and closes it and the card runs again, there is no button. The rework rule covers only a card that ran "after a failed click".
  - The `pull-closed` text tells the operator to "run the card again", but that route works only when the record had failed. N1 and N2 do not state this limit.
- Recommendation: Choose one and write it down.
  - Either the section reads the pull request's state, shows "closed" or "merged", and treats closed plus a newer attempt as a rework.
  - Or add a limit saying one pull request per card, ever, and change the wording to "was opened".

### Adopting an existing pull request is underspecified - Severity: Major
- Affected scope: §3.4 step "check"; "A rework"; §6 "Going back to an older GAOS"
- Finding: "Use it (`open`, ...)" leaves these choices to the implementer:
  - Whether the reviewer step still runs. A crash between `POST pulls` and storing `Number`, followed by a rework, leaves a pull request with no reviewer.
  - What `Files`, `Digest`, `Commit`, `Link` and `Attempt` hold.
  - How "It holds the files of an earlier run" is decided when the record was lost. The new claim's `Attempt` is the current one, so the attempts never differ.
  - Whether a lost record whose branch ended in `-r2` is found. The lookup uses only the default name.
- Recommendation: State the full record written on adoption. Say that adoption goes on to `reviewer`. For a lost record, set `Attempt` to 0 with its own sentence ("It is not known which run its files come from"), and say which branch names are looked up.

### The CI-secrets check misses the default branch and is not repeated on a retry - Severity: Major
- Affected scope: §3.3 "CI secrets"; §3.4 "check", "Skipped when `Commit` is set"; BR-81
- Finding: BR-81 promises the change is sent "never when a workflow would run it with secrets". Two gaps contradict that.
  - Workflows are read at the pinned commit and the source branch head only. `ciEvents` (`dashboard/autofixcheck.go:446`) includes `pull_request_target`, and GitHub takes that workflow from the repository's default branch. The design's own example has `develop` as source and not default, so such a workflow on the default branch is never read.
  - The check runs only in `prepareRepositoryChange`, which **Try again** skips once `Commit` is stored. A retry can come days later, after the source branch gained a workflow that uses secrets.
- Recommendation: Also read the workflows at the default branch head. Run the CI check directly before the branch step on every attempt, including retries. Add both cases to TC-1363 and TC-1366.

### Phase 2 depends on code that phase 3 creates - Severity: Major
- Affected scope: §5, phases 2 and 3
- Finding: Phase 2 delivers `prepareRepositoryChange` with TC-1362 and TC-1363. Those need three things the plan puts in phase 3:
  - the tree read with the 16 MiB limit (`github.go`, `githubissuepr.go`); TC-1362 asserts "too large and truncated trees";
  - the second `ghWriter` made from the issue token, whose `ciFiles` the CI rule calls;
  - the branch name with its `Round`, which `ciSecretsRisk` takes as input.

  Phase 2 therefore cannot reach its exit condition as written.
- Recommendation: Move `github.go`, the read methods of `githubissuepr.go`, the writer's construction and the branch-name function into phase 2. Leave only the GitHub writes in phase 3.

### The situations table has no precedence and one row contradicts the reviewer step - Severity: Major
- Affected scope: §2 table; §3.4 step "reviewer"; TC-1366, TC-1368
- Finding: Several rows can apply at once with different buttons, for example not an admin plus failed, not set up plus "reviewer request failed", or not set up plus refused. No order is given.
  - One pair conflicts. If GAOS is interrupted during `reviewer`, the record is `working` with a `Number`, and is shown as failed after 2 minutes. If the card is then Done, the row "Failed, but the card is no longer in Review" gives no button. §3.4 and TC-1366 say the reviewer request works on a Done card.
- Recommendation: State that the first matching row wins and order the rows. Say that any record with a `Number` is shown as "Open", or "Open, reviewer request failed", whatever its `State`. Say which rows only remove the button and keep the rest of the text.

### Four changes have no stated verification - Severity: Major
- Affected scope: §5 change list against the §6 table
- Finding: No case or named assertion covers these:
  - the `github_pat_` detector shape (`egress.go`);
  - `{ref}` after `heads` (`traffic.go`); `traffic_test.go` has no `heads` case today;
  - the receipt JSON leaving out the new field (`handlers_repository_task.go`);
  - the 8 MiB limit of the checkout call (`aimanager_admin.go`).

  "`go test` passes" stays true if any of them is forgotten.
- Recommendation: Name an assertion for each. Extend the existing egress and traffic tests and cite their case ids. Add the receipt to TC-1368 and an answer over 1 MiB to TC-1362. The counts do not change.

### TC-1363 asks for letter-case behaviour the env-file rule does not have - Severity: Nit
- Affected scope: §3.3 row `isEnvFile`; §6 TC-1363
- Finding: TC-1363 tests "every row of the table in §3.3, in upper and lower case". `isEnvFile` (`dashboard/egress.go:399`) is case-sensitive, so `.ENV` and `KEY.PEM` pass. The table promises "any letter case" only for the CI and AI-instruction rows.
- Recommendation: Say that the path is lower-cased before `isEnvFile`, or limit the test to the two rows that promise it.

### The read of the pinned file is missing from the method list - Severity: Nit
- Affected scope: §3.3 step 6; §3.4 "The writer"
- Finding: Step 6 reads the old version "by its hash", but no such method exists or is listed as new. `fileAt` reads by path and stops at 64 KiB. The refusal limits cover the new file only. An old file of several MiB, cut down by the agent, would exceed the client's 4 MiB answer limit, and the outcome is not stated.
- Recommendation: List the blob read as a new method. State its size limit and the refusal sentence for an old version over it.

### The rollout order leaves out the token's new permissions - Severity: Nit
- Affected scope: §6 "Order"; §4 "The token"
- Finding: The order names phase 1, then GAOS with the reviewer set. It does not say when the issue token gains Contents: write and Pull requests: write. Without them the first live check stops with `token-refused`.
- Recommendation: Add the token change as a numbered step before the live check.

Counts: B=0 M=7 N=3
