# builders-follow-policy: review 3 (critic)

The code citations in §1 and §3 are substantially correct; a few are off by one to three lines. The root-cause analysis of the unit-test card holds. The main problems are in policy selection, recovery and the "lock".

### Frontend-and-backend repositories with Go changes are always blocked for "no policy" - Severity: Blocker
- Affected scope: §2.1 step 6
- Finding and rationale:
  - `classifyReviewer` returns the backend role as soon as one backend file changed (`dashboard/prroute.go:123`).
  - `policyKindFor` gives the backend catalog only to a repository of kind `be`. For kind `fullstack` with the backend role it returns "" (`dashboard/prroute.go:140-155`).
  - So on an instance with a catalog client, every such pull request blocks with "set the kind of the repository", although the kind is set. The only way out is to set a wrong kind.
  - `policyFacts` also returns the same `nil, nil` for no client, no applicable kind, a catalog URL that is not configured, and an empty catalog (`dashboard/policygap.go:390-408`, `dashboard/codingpolicy.go:249-252`). The builder cannot produce step 6's three outcomes from that result.
- Recommendation:
  - Choose the catalog for the builder from the kind of each picked source (Go gives `be`, TS/JS gives `fe`), and say what happens for a mixed pull request.
  - Return a distinct reason for each "no policy" case, and define an outcome and message for each.

### The after-run check needs a context that a restart destroys - Severity: Blocker
- Affected scope: §2.1 (last paragraph), §2.3 (first paragraph and the boot paragraph)
- Finding and rationale:
  - `checkUnitTests` needs the changed sources' folders and the Go packages of those sources. Publishing also needs the merged-into branch.
  - These come from steps 3, 5 and 7, but `afterRun` repeats only steps 1, 2 and 6. The context lives in a 64-entry memory map.
  - `warm` rebuilds it only for `ready` or `pending` cards, never for a card in Review. So the boot recovery the design promises has no inputs, and neither does a card whose entry was evicted.
  - The same cache has the opposite fault on retry. A card blocked `unit-test-refused` and moved to Ready still has its old context, so it runs again on the old head and the old policy.
- Recommendation:
  - Persist the needed facts, or make `afterRun` re-read steps 3, 5 and 7 at a named commit.
  - State whether the source commit or the current head is authoritative.
  - Drop the cached context when a card ends or is blocked.

### The "lock" does not control where specs are written - Severity: Blocker
- Affected scope: §3 "The lock", the product-page line, and the last sentence of §3
- Finding and rationale:
  - The stated problem is that specs can be built in a repository marked as backend. The request to the QA tool has no repository field (`qaStartIn`, `dashboard/qajobs.go:86-94`), and the design says the tool keeps its own setting.
  - GAOS therefore checks that some automation repository exists, then starts a job that may write elsewhere.
  - The page would still say "The automation script builder writes here", which GAOS cannot know.
  - `recordQARow` silently ignores a pull request in an unlisted repository (`dashboard/qajobs.go:545-551`), so a mismatch is never reported.
- Recommendation:
  - Send the target repository in the request behind a capability, as `kind` already is.
  - Compare the repository of the returned pull request with the target, and fail the card or notify on a mismatch.
  - Until both exist, call this a precondition and not a lock, and reword the page line.

### The catalog write contradicts BR-67 - Severity: Major
- Affected scope: §3 "The lock", rule 1 and "passes that one repository as its allowed list"
- Finding and rationale:
  - BR-67 allows a write only to a private repository "listed in the product's automation repositories" (`pustaka/docs/product/brd.html:1381`). Rule 1 selects a repository by kind alone, listed or not.
  - Passing the target as its own allowed list makes the guard in `createCatalogRef` (`dashboard/githubwrite.go:415-427`) always true.
  - §4 says only "decisions, rules", and never names BR-67 as amended.
- Recommendation: Either require the target to be listed, or amend BR-67 explicitly. State who may set the kind, and derive the allowed list independently of the chosen target.

### Existing products stop building specs on upgrade - Severity: Major
- Affected scope: §3 rules 1 to 3, §5 "A product stops building specs"
- Finding and rationale:
  - Rule 1 accepts only linked repositories. Today an automation repository is configured in the auto-fix form and need not be linked. A test comment says `AutomationRepos` "is not Master.Repos" (`dashboard/pullrequests_test.go:45`).
  - Every product configured that way without an automation directory loses `create`, `update` and catalog writes at deploy. The risk is named, but there is no count, warning or rollout step.
- Recommendation: Accept a listed, unlinked automation repository when no conflicting kind is stored. Otherwise add a pre-deploy list of affected products and a page warning before the gate is enforced.

### The packet limits add up to more than the dispatch limit - Severity: Major
- Affected scope: §2.1 step 7, §2.2
- Finding and rationale:
  - `renderDiffN` allows 144 KiB (`dashboard/github.go:512`), the sources 96 KiB and the policy up to 48 KiB (`dashboard/codingpolicy.go:32`). That is 288 KiB before existing tests, the description and the contract.
  - The default egress limit is 256 KiB (`dashboard/modelconfig.go:76`), and it refuses rather than truncates (`dashboard/egress.go:578`). ai-manager also refuses bodies over 256 KiB (`dashboard/github.go:510`).
  - Large merges will therefore never dispatch, and the design gives no outcome for an egress refusal, whether for size or for a secret detector match.
- Recommendation: Set one total budget with a fixed order (policy, sources, tests, then a smaller diff), measured as JSON. Define the card's outcome when egress refuses.

### Publishing is not idempotent when the base branch moves - Severity: Major
- Affected scope: §2.3, "Every step is idempotent"
- Finding and rationale:
  - Adoption requires the existing branch's tree to equal the new one (`dashboard/githubwrite.go:687`). The new tree is built on the current head. If anything merged between the crash and the restart, the trees differ and the write returns `autofix-branch-exists`.
  - This happens before `findPR`, so a card whose draft is already open ends BLOCKED.
  - The fixer avoids this by storing a `FixPR` record and skipping the commit once a number is known (`dashboard/autofixpr.go:365-407`). The builder stores no record.
- Recommendation: Store the parent commit, branch and pull request number before each write. At minimum, call `findPR` before `commitFiles` and resume on the stored parent.

### The after-run outcomes for "off" and "policy unreadable" are undefined - Severity: Major
- Affected scope: §2.3 (first paragraph, "switch re-read")
- Finding and rationale:
  - Step 1's outcome is "skip (the card is cancelled by the switch)". The switch cancels only Pending, Ready and Blocked cards (`dashboard/agentswitch.go:65-66`). A card in Review stays there, and the boot pass offers its reply again, so tests could be published long after an admin switched the creator off.
  - The fixer makes this state final for exactly that reason (`dashboard/autofixpr.go:213`).
  - Step 6's "wait" has no retry in `afterRun` other than the next boot. Transient forge errors have no stated outcome either.
- Recommendation: Add an after-run outcome table: off is final with a named reason, an unreadable policy is retried on the ticker, and a forge error fails with its class. Cover both switch re-reads.

### Two test checks do not do what the design claims - Severity: Major
- Affected scope: §2.3, the Go and TypeScript bullets
- Finding and rationale:
  - "Each one can fail (it calls a method of `t`...)" accepts a test that calls only `t.Log`, `t.Helper` or `t.Parallel`, which cannot fail by assertion.
  - For TypeScript no parser is named. A text search for the `any` type would also refuse valid code such as `expect.any(String)` or the word in a string. Two engineers would build different checks, which breaks rule 6 of `docs/designs/README.md`.
- Recommendation: List the accepted failing calls (`Error`, `Errorf`, `Fatal`, `Fatalf`, `Fail`, `FailNow`) and say how `t.Run` and helpers are treated. Give the exact TypeScript patterns, and say that comments and strings are excluded or that false refusals are accepted.

### The design omits that watched repositories never get this builder - Severity: Nit
- Affected scope: §1, §2.1 step 2, §7
- Finding and rationale: Step 2 requires the repository to be a fix target. A fix target of a product with unit checks on gets no unit-test card at all (`dashboard/prflow.go:275`). The builder therefore works only for fix targets with unit checks off, and a reader cannot learn that here.
- Recommendation: State the exclusion in §1 or §7, with its effect on who benefits.

Counts: B=3 M=6 N=1
