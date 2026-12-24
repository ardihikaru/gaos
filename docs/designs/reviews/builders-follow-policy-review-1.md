# builders-follow-policy: review 1 (comprehension)

## What this proposes

1. **Unit-test builder.**
   - A new `unitBuilder` acts on the "Unit tests for repo#n" cards planned at merge.
   - Before the turn, a ticker pass reads the merged pull request, its sources, nearby tests and the coding policy. It then caches a context, waits, blocks the card or ends it.
   - The agent returns new test files in a `gaos-unit-tests` block.
   - After the turn, GAOS checks the files statically and opens a draft pull request through the fix path's write calls. It does not run the tests.
   - A boot pass replays replies left in Review.
2. **Automation script builder.**
   - An "effective kind" treats a repository listed as automation, with no directory and no stored kind, as `automation`.
   - `automationTarget` picks one repository from the kinds, or else a monorepo with an automation directory.
   - The planner, the pages and the QA job start all use it. With no target, create and update jobs block.

## How the existing system works, per this document

- The unit-test card's packet has only a title: no source, no policy and no output contract. Nobody reads the reply.
- The coding policy reaches only pull-request reviewers.
- The planner, catalog write and card index use `AutomationRepos[0]`. The repository kind affects only the reviewer and its policy.

I could paraphrase every section. The root-cause claims in section 1 match the code. The effective kind changes no reviewer, policy, staging label or staging create, as claimed. A few line anchors are slightly off: `isUnitTestCard` is at `agentswitch.go:43`, `qaJobRunner.start` at `qajobs.go:352`, and the fix path's `run` at `autofixpr.go:276`.

## Findings

### Repositories that already have a kind are blocked with "set the kind" - Severity: Blocker
- Affected scope: section 2.1, step 6; repeated in 2.3
- Finding: A nil answer from `policyFacts` does not mean the kind is missing.
  - `policyKindFor` (`dashboard/prroute.go:140-156`) returns "" for the backend reviewer role on any repository that is not of kind `be`. `classifyReviewer` returns that role as soon as one backend file changed.
  - So every merge with a `.go` change in a "Frontend and backend" repository blocks as `unit-test-no-policy: set the kind of the repository`, although the kind is set. Following the advice means mislabelling the repository.
  - `policyFacts` also returns nil when that kind has no endpoint, or when its catalog is empty or TBD (`dashboard/policygap.go:390-409`, `dashboard/codingpolicy.go:249-293`). The design does not separate these cases.
- Recommendation: Define the catalog for a full-stack repository, for example by the language of the chosen sources. List each nil cause with its own outcome and reason: no client, no kind, kind without an endpoint, empty catalog. Say how the builder tells them apart, since `policyFacts` returns the same nil for all.

### Repeating steps 1, 2 and 6 after the turn has no defined outcome - Severity: Major
- Affected scope: section 2.3, first paragraph; section 2.1, steps 1, 6 and 7
- Finding: The outcomes in 2.1 are written for a waiting card.
  - Step 1 says "skip (the card is cancelled by the switch)", but `cancelUnitCardsLocked` cancels only pending, ready and blocked cards (`dashboard/agentswitch.go:65-66`). A card in Review stays there, and each boot offers its reply again. The fixer ends such cards for good to avoid this (`dashboard/autofixpr.go:213`).
  - Step 6 says "wait", but the after-run hook runs once. Nothing retries before the next boot.
  - Step 7 gives no outcome when the merged-into branch no longer exists.
- Recommendation: Add an after-turn table with a final status and reason for creator off, preconditions lost, policy unreadable, no policy, base branch gone and forge write error. Name the retry mechanism if a wait is kept.

### The post-turn checks need inputs that a restart loses - Severity: Major
- Affected scope: section 2.3 (`checkUnitTests`, boot replay); section 2.1, last paragraph
- Finding: The checks need the changed sources, their folders and their Go package names. Those live only in the bounded in-memory map. After a restart, `warm` rebuilds contexts only for ready or pending cards, while the boot replay works on cards in Review. `afterRun` repeats only steps 1, 2 and 6, so it never re-reads the pull request, files or sources. Step 6 itself needs the changed files to get its role.
- Recommendation: State that `afterRun` rebuilds the inputs of steps 3, 5 and 7 when the cache misses, and what happens if that read fails. Say which commit the package and "does not exist" checks use.

### "Every step is idempotent" is false once the base branch moves - Severity: Major
- Affected scope: section 2.3, boot paragraph
- Finding: On GitHub, an existing branch is adopted only if its tree equals the newly built tree (`dashboard/githubwrite.go:676-690`). That tree is built on the current head.
  - If the base gains a commit between the crash and the replay, the trees differ and the card is blocked because "the branch is not ours".
  - `commitFiles` runs before `findPR`, so this happens even when the draft pull request is already open.
  - The fix path avoids part of this with a stored `FixPR` record, which this design does not have.
  - A new turn after a block has the same problem, because the branch name depends only on the card key.
- Recommendation: Call `findPR` before `commitFiles` and finish the card if a pull request exists. Then either persist the parent commit, or define how a leftover branch with our trailer is handled.

### Blocked unit-test cards use up the review card cap - Severity: Major
- Affected scope: section 2.1, "Blocks"; section 5
- Finding: `openPRCardsLocked` counts every card that is not done, failed or canceled, so BLOCKED counts (`dashboard/prflow.go:196-217`). The default cap is 5, and merges are never refused by it (`dashboard/prflow.go:389`). In a product with a lasting misconfiguration, five merges leave five blocked cards, and new pull requests then wait for review. D-151 cancels waiting unit-test cards for this very reason. The section 5 risks do not mention it.
- Recommendation: End configuration failures in a final status with one notice, or exclude these cards from the cap. Record the choice against BR-74.

### It is not stated which switch permits publishing - Severity: Major
- Affected scope: section 2.1, step 2; section 2.3, "switch re-read"; section 8
- Finding: The product has two switches, auto-fix and the unit-test creator. `autoFixPreconditions` does not check `AutoFix.Enabled` (`dashboard/autofix.go:199-222`). The fix path's re-read, which this design says it reuses, checks only auto-fix (`dashboard/agentswitch.go:223-226`). D-151 says nothing of auto-fix is published while it is off, yet this draft uses its branch namespace, targets and CI statement. Two engineers could build opposite behaviour for "creator on, auto-fix off".
- Recommendation: Name the switch read before the commit and before the pull request. State the result for each combination of the two switches.

### The catalog write breaks BR-67 for a repository chosen by kind alone - Severity: Major
- Affected scope: section 3, "The lock"; section 4, last row
- Finding: BR-67 allows a catalog write "only to a private repository listed in the product's automation repositories". Branch 1 of `automationTarget` can choose a linked repository that is not on that list. Passing "that one repository as its allowed list" makes the writer's allow-list check always pass. The design does not say it changes this rule.
- Recommendation: Either require the target to be in `AutomationRepos`, or state the amendment to BR-67 and D-166 explicitly, with what now authorises the write.

### The "Before" and "After" sections of the pull request have no content - Severity: Major
- Affected scope: section 2.2 (contract); section 2.3 (body)
- Finding: The body is `renderPRBody` with the product's template. Every product template must contain `{{before}}` and `{{after}}` (`dashboard/autofix.go:117`), and the function also fills defect, title and summary slots. The `gaos-unit-tests` block has no before or after, and the design defines only the limits slot. The draft would show empty before and after blocks.
- Recommendation: Give the value of every slot for a unit-test draft, or use a separate fixed body. Give the commit subject too, which is also undefined.

### The page will state a location that GAOS cannot know - Severity: Major
- Affected scope: section 3, last two paragraphs; section 5, "That is the lock"
- Finding: The page line says "The automation script builder writes here", but the design also says the QA tool keeps its own repository setting, which GAOS cannot change. The start request carries product, case, mode and note, with no repository (`dashboard/qajobs.go:385`). If the two settings differ, specs still go to the wrong repository, which is the problem in section 1, while the page says otherwise. Only GAOS's own catalog write is locked.
- Recommendation: Word the page as what GAOS expects, and say the QA tool's setting must match. List the mismatch as a risk. Consider comparing the repository of a finished job's pull request with the target.

### The kind control will show a value that cannot be cleared - Severity: Nit
- Affected scope: section 3, "The effective kind"
- Finding: The page will show "Automation only" for a repository with no stored kind. If an admin picks "No kind", `SetRepoKind` sees the same stored value and writes nothing (`dashboard/repokinds.go:190-194`), and the page shows "Automation only" again. `dashboard/handlers_assign.go:89` and `dashboard/cardrepo.go:454` read the stored map directly, so other views can disagree.
- Recommendation: Mark the value as coming from the auto-fix form and say where to change it. List which other readers move to the effective kind.

Counts: B=1 M=8 N=1
