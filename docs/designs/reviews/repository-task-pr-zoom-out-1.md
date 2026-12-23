# Skeptical Architect review: `docs/designs/repository-task-pr.md`, revision 1

**Paraphrase.** When a repository card is in Review, its timing sheet lists the files the agent changed. The list comes from comparing blob hashes from the worker with GitHub's tree at the pinned commit. One click makes GAOS create a commit through the Git API, a branch linked to the issue, a non-draft pull request into the source branch, and a reviewer request. A stored step record lets a failed attempt continue.

**Solid, no finding**
- Comparing hashes instead of running git on an agent-writable `.git`.
- Keeping the write token out of the worker.
- Refusing the whole change when one file is refused.
- Using a digest between the look and the click.
- The non-goals.

I could not check the workspace repository (`apps/…`) from here. The GitHub behaviour I cite below comes from general knowledge and I did not test it.

### The existing CI-secrets gate is not used or mentioned - Severity: Blocker
- Affected scope: §3.3 (refused paths), §3.4 (branch and push steps), §4, §7 "Show the full diff"
- Simplicity rationale:
  - The design refuses changes to workflow files because they "would run with the repository's secrets". A changed test, `Makefile`, build script or package script runs in the same unchanged workflow with the same secrets.
  - The branch is in the same repository, so a `push` or `pull_request` workflow can start before anyone reads the code. The operator has seen only file names, because §7 defers the diff until after the pull request exists.
  - GAOS already treats this as a gate before the first write. `ciSecretsRisk` (`dashboard/autofixcheck.go:717`) is called at `dashboard/autofixpr.go:346-355` and `dashboard/prrevision.go:857`. An unreadable workflow also blocks there.
  - OQ-40 (`pustaka/docs/product/open-questions.html:951-959`) keeps this risk open and names that check plus the operator's `CIConfirmed` consent as the guard. The design mentions neither.
- Recommendation: Before the branch exists, call `ciFiles` and `ciSecretsRisk` with the branch, base and changed paths. Decide what a hit does: refuse, or show the workflow name and need explicit consent. If the operator accepts the risk without a check, record that in D-154 and OQ-40.

### Ignored files are walked, hashed and listed, so ordinary build output disables the feature - Severity: Major
- Affected scope: §3.2 (`paths` empty, `ignored`, limits), §3.3 step 4
- Simplicity rationale:
  - The worker lists every file, marks the ignored ones, and answers 413 above 20,000 entries or 512 MiB. GAOS then discards the ignored files.
  - One dependency folder such as `node_modules` can exceed 20,000 files, and the design itself says agents leave build output behind. No row in §2 covers that 413.
  - The GitHub side has a similar gap. `ghMaxBody` is 4 MiB (`dashboard/github.go:322`), and `do` cuts the body there without an error (`github.go:387`). A large recursive tree would then fail as broken JSON, not as `truncated`. The design raises only the ai-manager limit.
- Recommendation:
  - Do not descend into ignored directories. Return a count and the first 5 paths, and apply the limits only to what remains.
  - Keep tracked files inside an ignored directory from showing as deleted, for example by sending the tracked paths found under ignored directories.
  - Set an explicit body limit for the tree read and give "too large" its own sentence.

### Creating the branch at the pinned commit and then pushing is an unneeded step - Severity: Major
- Affected scope: §3.4 (branch and push rows, "The branch", the record), §3.9
- Simplicity rationale:
  - The commit already exists before the branch step, yet the branch is created at the pinned commit and then fast-forwarded. This adds a push step, a second accepted branch position, a `PATCH` writer with its own guard, and more resume cases.
  - It can also trigger push workflows twice.
  - It weakens the ownership rule. Someone else's branch with that name at the pinned commit is accepted and moved.
  - GAOS already creates a branch directly at a new commit (`dashboard/githubwrite.go:669-701`).
- Recommendation:
  - Call `createLinkedBranch` with `oid` set to `Commit`, and use the same commit in the `POST git/refs` fallback. Accept an existing branch only when it is at `Commit`. Confirm once, live, that the mutation accepts a commit no branch points to.
  - Remove the push step and its guard.
  - Drop `Author`, which duplicates `entry.Writer` (`dashboard/repository_task.go:38`).
  - Persist only the claim, the commit and the outcome. The branch and pull request are found by reading GitHub, so 7 timeline events per click are not needed for recovery.

### The rejection of the existing writer is a strawman - Severity: Major
- Affected scope: §7 "Reuse the auto-fix's writer", §3.4 "Writes are in a new file", §5 `githubissuepr.go`
- Simplicity rationale:
  - The stated reason is that "its token and switch are the auto-fix's". `ghWriter` is only a wrapper around a `ghClient`, and `newGHWriter(cfg)` takes any token configuration (`dashboard/githubwrite.go:162-171`). The switch is in the callers.
  - These methods are not tied to defects: `refSHA` (:233), `commit` (:256), `createCommit` (:389), `findPR` (:500), `repoDefault` (:181), `post` (:192).
  - What does not fit is narrow: `createTree` cannot send a null SHA, `createPR` is always a draft, and the ref functions have other prefixes.
  - The design uses the name `findPR` without saying it is this method.
- Recommendation: Build a second `ghWriter` from the issue token's configuration and reuse those methods. Add only the tree with deletions, the linked branch, the non-draft pull request and the reviewer request. Name the reused functions in §5 and correct the reason in §7.

### "Closes #251" does not close the issue when the base is not the default branch - Severity: Major
- Affected scope: §3.4 (fallback sentence "The pull request closes the issue all the same", body text)
- Simplicity rationale:
  - GitHub acts on closing keywords only when the pull request targets the repository's default branch. Here the base is the card's source branch, and the design's own example is `develop`.
  - In the fallback case, with a non-default base, neither the branch link nor the keyword connects the two. The sheet would tell the operator something false.
- Recommendation: Remove the promise. State what happens for a default and a non-default base, and use `Refs` where the keyword has no effect. Add the case to TC-1367 or TC-1369.

### The pull request template logic is larger than the need - Severity: Nit
- Affected scope: §3.4 "The pull request"
- Simplicity rationale:
  - Four locations, any letter case, heading detection in two languages, placeholder replacement and a language switch serve one short paragraph. None of this is in the operator's decisions in §1.
  - GAOS already has a slot-based body and a per-product template setting (`dashboard/prbody.go:164`, `dashboard/model.go:551`), which §7 does not consider.
- Recommendation: Put GAOS's text on top and the repository's template unchanged below it, in one language. If the operator asked for placement under the heading, say so in §1.

### Opening the sheet does the full content check every time - Severity: Nit
- Affected scope: §3.3 steps 3-5, §3.7
- Simplicity rationale: Each open walks the checkout, reads the tree, fetches all changed content, and reads up to 50 base files from GitHub. This happens even for a read-only account that cannot click. The click then repeats it.
- Recommendation: On open, compare the lists and apply the path, mode, size and count rules. Run the UTF-8 and secret checks at the click, before any write. If reasons must appear before the click, say that this cost is accepted.

### Existing helpers are not named, and one existing check is missing - Severity: Nit
- Affected scope: §3.3 "Added line", §3.4 branch name
- Simplicity rationale:
  - "Added line" is what `changedLines` with `fixLines` already computes (`dashboard/autofixcheck.go:185`, `:229`).
  - The branch title rule is `slug` plus a length cap (`dashboard/store_mem.go:2601`).
  - The auto-fix also refuses bidirectional and zero-width characters in changed lines (`autofixcheck.go:424`). The design omits this without a reason.
- Recommendation: Name these helpers as reused, and either add the `hasBidi` rule or say why not.

### The reused event changes meaning - Severity: Nit
- Affected scope: §3.9
- Simplicity rationale:
  - `RepositoryIssueState` carries the issue number in `Version` today, and would sometimes carry a pull request number.
  - Its builder records `batch.Actor`, the card's creator (`dashboard/repository_task.go:173-177`). §3.8 lets another person click, so calling the builder unchanged would name the wrong person.
- Recommendation: Say that the event's actor is the person who clicked. Document the two meanings of `Version` in D-154.

### The change list is incomplete and has no total - Severity: Nit
- Affected scope: §5, §6
- Simplicity rationale:
  - I count 28 named GAOS files: 4 new Go files, 15 changed code, template and deploy files, and 9 documentation or count files. The workspace repository has 8 named files plus unnamed docs and tests.
  - The case count is right: TC-1361 to TC-1370 is 10.
  - No GAOS test file is named for TC-1362 to TC-1369. `docs/designs/README.md` rule 3 requires every change to name its file.
  - `dashboard/timing.go` and `dashboard/handlers_bo.go` (`handleTimingSheet`, line 1021) are absent, although the sheet must decide when to show the section.
- Recommendation: Add the test files, the sheet's view and handler files if they change, and `open-questions.html` if OQ-40 is amended. State the total.

Counts: B=1 M=4 N=5
