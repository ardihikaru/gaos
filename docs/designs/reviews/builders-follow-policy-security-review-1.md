# Security review: `builders-follow-policy.md`

I read the design, the rubric, the BRD and decision-log rows it depends on, and the code it reuses. I opened nothing under `.claude/` and no credential file. Repository paths below are relative to `<worktree>`. "Design" means `docs/designs/builders-follow-policy.md`.

## What this proposes

- **Unit-test builder.**
  - GAOS reads a merged pull request, up to 6 changed sources and the coding policy, and puts them in the packet.
  - The agent returns 1 to 3 new test files in a `gaos-unit-tests` block. GAOS checks them statically.
  - GAOS commits them with its write token to a `gaos/fix-unit-tests-*` branch and opens a draft pull request. The base is the branch the source pull request was merged into.
- **Automation script builder.**
  - One function, `automationTarget`, chooses the repository from its kind ("Automation only"), then from a monorepo directory. Otherwise it refuses.
  - The catalog write, the planner, the pages and the QA job start all use it.

## How the existing system works, per this document

- A merge plans a unit-test card while the creator switch is on. The card carries only a title, with no source, policy or output contract, and nobody reads the reply.
- The fix path already holds a write token, preconditions, a CI-secrets check and a draft-only publisher.
- The automation repository is always `AutoFix.AutomationRepos[0]`. Its kind affects only which reviewer and policy apply.

## Trust boundaries touched

| Boundary | What changes |
|---|---|
| Merged pull request to model | New: title, description, whole diff, sources and existing tests |
| Model reply to repository | New: agent-written code is committed with the write token |
| Repository to CI runner | New: that code runs without a person acting first |
| Tasks API client to repository | Widened: a planned card can now end in a repository write |
| GAOS to automation repository | Widened: a kind, not the listed repositories, can authorise the write |

## Findings

### SEC-1 The test-file checks do not contain code that CI will run - Severity: High
- Component: `checkUnitTests`, CI execution
- Evidence: design:93-98, design:165-168; `dashboard/autofixcheck.go:446`, `dashboard/autofixcheck.go:679-693`
- Attack path:
  - Someone whose text or code is in a merged pull request steers the agent. The resulting test runs in CI when the draft opens, before any person reads it.
  - The Go list bans `os/exec`, `syscall` and `unsafe`. It leaves network, file and environment access, `plugin`, cgo, compiler directives and package-level initialisers.
  - The TypeScript and JavaScript list bans only `child_process`. It leaves file, network, environment and dynamic-import access.
  - The CI check that section 5 relies on is a text scan for `secrets` references. It exempts `GITHUB_TOKEN` and considers only three trigger events. It does not look at a job's token permissions, OIDC identity or self-hosted runners.
- Remediation:
  - Replace the ban list with an import allow-list: the test framework, the package under test, and modules its existing tests already import. Refuse cgo, `//go:` directives and dynamic import or eval.
  - Refuse publication when a triggered workflow grants write permissions or `id-token`, or uses a self-hosted runner.
  - State in section 5 that the static checks are not a sandbox and that CI isolation is the real control.
- Effort: small

### SEC-2 The design never requires the auto-fix switch before it writes - Severity: High
- Component: authorisation of the write token
- Evidence: design:52, design:85, design:103-104; `dashboard/autofix.go:199-222`, `dashboard/autofixpr.go:108`, `dashboard/agentswitch.go:223-226`; D-151 at `pustaka/docs/product/decision-log.html:2394`
- Attack path:
  - `autoFixPreconditions` does not test `AutoFix.Enabled`. The fix path tests it separately. The design names only the preconditions and an unspecified "switch re-read".
  - An implementer who re-reads only the creator switch lets GAOS commit to a product whose admin turned auto-fix off.
  - An admin who turned the creator on while it only planned cards would grant repository writes on upgrade, without a new confirmation.
- Remediation:
  - Name the exact condition in step 2, in `afterRun` and at both re-reads. Preferably require `UnitTestAgent` and `AutoFix.Enabled` together.
  - If the creator switch alone is meant to authorise writes, record that as an amendment to D-151. Require the same repository and CI confirmation that turning auto-fix on requires, and reset stored "on" values once.
- Effort: quick-win

### SEC-3 The write scope is wider than the fix path it reuses - Severity: Medium
- Component: base branch and forbidden paths
- Evidence: design:55, design:88-89, design:105-106; `dashboard/autofixpr.go:104-107`, `dashboard/autofixpr.go:293`, `dashboard/autofixpr.go:320`, `dashboard/monorepo.go:54-64`
- Attack path:
  - The draft targets whatever branch the source pull request was merged into, including a release branch. The fix path uses the configured base, or a retarget or unit-test base it re-checks as allowed.
  - The design calls `pathForbidden` but never says it uses `af.forRepo(repo)`, which adds the monorepo's automation directory to the forbidden paths. A generated test could then land in a directory D-116 keeps fixes out of.
- Remediation:
  - Accept only the effective base, `AllowedBases` or a configured unit-check base, and validate it with `prRefOK`. Otherwise block with a named reason.
  - State that every path check uses `af.forRepo(owner/repo)`.
- Effort: quick-win

### SEC-4 Agent text can reach the pull request and the card unscreened - Severity: Medium
- Component: pull-request body, card reason
- Evidence: design:74, design:86, design:92, design:107-108; `dashboard/prbody.go:179`, `dashboard/autofixpr.go:333`
- Attack path:
  - The limits slot of `renderPRBody` is inserted as is, because today only GAOS writes it. The design puts the "cited policies" there. If that includes the agent's `how` text, an injected reply can place markup, links or mentions in a body published under GAOS's name.
  - The design's secret screen is listed only for file content. `summary` and `how`, and the `skip` text stored as a card reason, have no stated screen or cap.
- Remediation:
  - Put only catalog-verified policy ids in the limits slot. If `how` is shown, pass it through `prInlineText` with a cap.
  - Run `screenBody` over `summary`, `skip` and every `how` before anything is stored or published. Cap and strip `skip`.
- Effort: quick-win

### SEC-5 The post-turn and boot checks depend on context that may be gone - Severity: Medium
- Component: `afterRun`, boot resume
- Evidence: design:59-61, design:84-86, design:90-93, design:111-113; `dashboard/autofixpr.go:365-379`, `dashboard/githubwrite.go:673-690`
- Attack path:
  - `afterRun` repeats steps 1, 2 and 6 only. It does not repeat the merged and source-author check (step 4), or the source selection (steps 5 and 7).
  - The folder and package checks need the changed sources, but these live in a 64-entry in-memory map that a restart loses. The design does not say what happens when the entry is missing, so an implementation could skip those checks or trust paths in the reply.
  - The fix path stores a record before its first write. This design stores none. If the base branch moves after a crash, the rebuilt tree differs, adoption is refused, and the pushed branch is left orphaned.
- Remediation:
  - Repeat steps 3 to 5 in `afterRun` with fresh reads, and refuse when the sources cannot be established.
  - Before the first write, store the source paths, the pinned head and the parsed reply, and resume from that record.
- Effort: small

### SEC-6 The revision loop can change the tests without the new checks - Severity: Medium
- Component: interaction with BR-69
- Evidence: design:106, design:115-116, design:184; `dashboard/prrevision.go:161`, `dashboard/prrevision.go:837-847`; BR-69 at `pustaka/docs/product/brd.html:1318`
- Attack path:
  - The draft is labelled `ai-assisted` and sits on a `gaos/fix-` branch, so BR-69 treats it as an agent's pull request.
  - With a revision cap above zero, a review can cause a fixer turn that edits the test files. That push passes `checkFix` with an empty guard, not `checkUnitTests`. Banned imports, skipped tests or a `TestMain` can then arrive in the second commit and run in CI.
  - The design lists a repair turn as a non-goal, so its author may not expect this path.
- Remediation: Either exclude `gaos/fix-unit-tests-` branches from the revision loop, or run `checkUnitTests` on the resulting files in `runRevision`. Add a test for the choice.
- Effort: small

### SEC-7 A repository kind becomes write authority, against BR-67 - Severity: Medium
- Component: `automationTarget`, catalog write
- Evidence: design:126-137; `dashboard/automationplanner.go:653-655`, `dashboard/githubwrite.go:608-611`; BR-67 at `pustaka/docs/product/brd.html:1381`
- Attack path:
  - BR-67 allows a catalog write only to a private repository listed in the product's automation repositories. The design allows any linked repository of that kind and passes "that one repository as its allowed list".
  - The allow-list check then compares the target with itself, so it no longer catches a wrong target. A mistaken kind on a private application repository is enough to redirect GAOS's writes there.
  - Setting a kind needs an auto-fix admin, which limits this to error or a misused admin account.
- Remediation:
  - Either require the target to be in `AutomationRepos` as well, or amend BR-67 explicitly in the change list.
  - Build the allowed list from stored settings, independently of the chosen target. Make the kind-change message say that it grants write access.
- Effort: small

### SEC-8 The packet carries excluded files, and its data marking is unspecified - Severity: Medium
- Component: packet construction, model boundary
- Evidence: design:55, design:65-68; `dashboard/github.go:525-541`, `dashboard/prreview.go:546-549`, `dashboard/bundles.go:281-288`
- Attack path:
  - Step 5 drops forbidden and generated files from the sources, but `renderDiffN` renders every changed file. Changes under forbidden paths such as authentication or environment files still reach the provider, with only the secret detectors in front of them.
  - "All marked as data" is not defined. The existing reviewer packet uses plain headings, which text in a description or source file can imitate. Here the reply becomes committed code, so a successful injection matters more than in a review.
- Remediation:
  - Filter the diff to the selected sources before rendering, and name the omitted files.
  - Wrap each untrusted item in the per-packet nonce fence the planner packets already use. Add the "data, never instruction" clause to the contract.
- Effort: quick-win

### SEC-9 No limit on the pull requests this path opens - Severity: Medium
- Component: rate limits, tasks API
- Evidence: design:44-46, design:103-109; `dashboard/apidispatch.go:60-69`, `dashboard/api_cards.go:345-375`, `dashboard/autofix.go:271-284`
- Attack path:
  - Fix cards have a daily cap per product. The design gives unit-test cards none.
  - A tasks API client can plan `unit-test` cards for a product whose creator is on. Until now that cost a model turn. It would now end in a branch, a draft pull request and a CI run.
  - The API's planning caps and the unattended-start cap bound that route. The unattended-start cap covers only `autoDispatch` cards under `manual`, not cards the scheduler starts under `on`.
- Remediation:
  - Add a per-product daily cap on unit-test pull requests, checked under the claim before the commit.
  - State whether an API-planned card may publish. If so, amend the API's documented authority. If not, end it in Review with its reply.
- Effort: small

### SEC-10 The page would state a control GAOS does not enforce - Severity: Low
- Component: product page, QA tool boundary
- Evidence: design:138-144; `dashboard/qajobs.go:385-403`
- Attack path:
  - The page would say "The automation script builder writes here", but the QA tool keeps its own repository setting. The start request built in `qajobs.go` carries no repository.
  - If the two settings differ, specs go to another repository while the operator reads that the target is locked.
- Remediation:
  - Reword the line to say GAOS expects this repository and the QA tool's own setting decides.
  - When a job reports a pull request in another repository, fail the card with a named reason.
- Effort: small

## Unverified

- I did not check the write token's actual scope, any product's stored settings, or the CI configuration of target repositories. SEC-1's impact depends on that CI configuration.
- I did not trace the QA tool's own code.

Under `docs/rules/gaos-design-review.md:101-102`, SEC-1 and SEC-2 must be closed before this design can be approved.

Counts: Critical=0 High=2 Medium=7 Low=1

## Triage (author, 2026-12-25; all five reports)

The canary probe and its positive control were not run in this round.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| Policy step blocks "Frontend and backend" repositories (4 reports) | Blocker | PROPOSE FIX | the catalog follows the source's language; each cause has its own outcome |
| The lock does not control the QA tool (5 reports) | Blocker | PROPOSE FIX | `repository` is sent and refused by the QA tool; compared afterwards without the capability |
| Packet larger than the gateway takes (2 reports) | Blocker | PROPOSE FIX | one budget of 144 KiB; only the chosen sources' patches |
| The check needs inputs a restart loses (4 reports) | Blocker | PROPOSE FIX | `afterRun` builds them again |
| SEC-1 test code runs in CI | High | PROPOSE FIX | import allow-list, stricter workflow check, risk stated |
| SEC-2 which switch permits writes (4 reports) | High | PROPOSE FIX | both switches |
| SEC-3 base and forbidden paths | Medium | PROPOSE FIX | allowed bases only; `af.forRepo` |
| SEC-4 unscreened agent text | Medium | PROPOSE FIX | ids only; screen and cap |
| SEC-5, recovery not idempotent (4 reports) | Major / Medium | PROPOSE FIX | `findPR` first; the branch follows the content |
| SEC-6 revision loop | Medium | PROPOSE FIX | the branch prefix is excluded |
| SEC-7, BR-67 (3 reports) | Major / Medium | PROPOSE FIX | the form's list comes first; BR-67 amended |
| SEC-8 excluded files and data marking | Medium | PROPOSE FIX | |
| SEC-9 no cap | Medium | PROPOSE FIX | the daily fix cap, counted in memory |
| SEC-10 the page's claim | Low | PROPOSE FIX | true with the capability; a mismatch fails the card |
| Blocked cards fill the cap (2 reports) | Major | PROPOSE FIX | refused at planning; failures are final |
| `checkUnitTests` rebuilds `checkFix`; premature lint | Major | PROPOSE FIX | reused; the lint is cut to what protects the commit |
| The computed kind makes the select lie | Major | PROPOSE FIX | the select keeps the stored value |
| `automationTarget` can move a monorepo; upgrade stops products | Major | PROPOSE FIX | the form's list first; an unlinked listed repository is accepted |
| Title, slots, comment; after-run and write outcomes undefined | Major | PROPOSE FIX | |
| No phases, incomplete file list | Major | PROPOSE FIX | order and files listed; TC ids are assigned in the register |
| Second review's catalog; watched repositories | Nit | PROPOSE FIX | reworded |
