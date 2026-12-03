# gitlab-forge — review round 3 (general lenses)

Design: `docs/designs/gitlab-forge.md` rev 3 (§0–§12). Lenses critic and readiness, 2026-12-04, isolation note of round 1.

---

## Lens: gaos-goldfish-critic

# Design review: GitLab as a second forge (`docs/designs/gitlab-forge.md`, rev 3, §§0–12)

Most of the document's references to the repository are accurate. I checked about 120 `file:line` anchors, the 44/45 `ghOwnerRepo` count and its 19 files, the 40 + 9 = 49 TCs (TC-954…1002, after TC-953), BR-70 and D-113 as the next free numbers, and OQ-40 at `open-questions.html:126`. The findings below are where the design and the code, or the design and its own claims, disagree.

### `forgeHas` panics on the existing test fakes - Severity: Major
- Affected scope: §4.2 (the `forgeHas` code block, and "No existing test changes"); §6 PR 1 exit condition.
- Finding and rationale: `reflect.ValueOf(x).IsNil()` panics when `x` holds a struct value. Existing flow tests inject struct-valued fakes:
  - `mergefinish_test.go:248`: `gh: fakePRSource{err: c.err}`
  - `notify_test.go:39`: `gh: fakeAuthors{login: "dev"}`

  Once these checks become `forgeHas(f.gh, …)`, those tests panic before they reach the "test fake → true" branch. So the PR 1 exit condition, "no existing test changed", cannot hold as written.
- Recommendation: guard on kind before `IsNil` (pointer, interface, map, slice, func or chan), or drop reflection. `main.go` already guarantees a literal `nil` when no forge is configured, so the typed-nil case can only come from the router itself. Add a struct-valued fake to `TestForgeHasTypedNil`.

### Several "per-repo nil checks" have no repo to check - Severity: Major
- Affected scope: §4.2 (the list of check sites); §7 (`forgeHas` at the sites in §4.2).
- Finding and rationale: several listed sites are gates for a whole pass or a whole form, where no `entry` exists:
  - `unitpoll.go:48` returns 0 for the entire `unitPass`, before `Masters` is read.
  - `fixprpoll.go:187` returns before looping over desks.
  - `fixprpoll.go:141` is `bundleGH()`, which returns a source, not a decision.
  - `handlers_autofix.go:220` and `handlers_prs.go:100` are product or route checks whose user-facing text says "GitHub is not configured…".

  Also, `prflow.go:427` is the field declaration, not a check.

  Turning these into `forgeHas(x, entry)` means moving each check inside the per-repo loop, which changes control flow. Two engineers would do that differently, and the GitHub-specific refusal texts would stay wrong for a GitLab-only instance.
- Recommendation: split the list into per-repo sites and pass-level sites. For each pass-level site, state where the per-repo check moves to and what the gate becomes (`x != nil`). Give the new refusal texts for `handlers_autofix.go:220` and `handlers_prs.go:100`. Remove `:427` from the list.

### The project pin is not "caught at the next start"; it is silently re-pinned - Severity: Major
- Affected scope: §4.3 "Project pinning"; BR-70 in §7 ("pinned to its project id").
- Finding and rationale: the entry → id map lives in memory only, and the design repeats the `GET /projects/<path>` lookup at every start. If a project is transferred or renamed and another project takes the old path, the next start resolves the path to the new project's id and pins that. Nothing is compared against the old id, so the start is exactly when the substitution is accepted. `TestGitLabProjectPin` cannot assert detection without a stored id, and the design says there is "no schema change". BR-70 therefore promises a pin that GAOS has nowhere to keep or check.
- Recommendation: either persist the pinned id with the entry (for example the entry form `host/path#<id>`, or a field on `Master`) and refuse when the resolved id differs, or reword §4.3 and BR-70 to "pinned for the life of the process". In the second case, name what limits substitution across a restart: the project access token's own scope (see the next finding).

### One project access token cannot serve more than one GitLab project - Severity: Major
- Affected scope: §4.4 token table; D-113 ("the **one** configured host"); §11 "Several GitLab hosts".
- Finding and rationale: both tokens are *project* access tokens, and the bot user behind one is a member of that single project only. The design allows any number of GitLab entries on the host, across products. Every entry other than the token's own project would get 404s, which the association mapping turns into NONE, or reads fail with `errProjectMismatch`. The design never states that GAOS supports one GitLab project per instance. §11 rejects several *hosts* but is silent on several *projects*.
- Recommendation: decide one of:
  - one project per instance, refused at form save and at start when a second distinct GitLab project appears; or
  - group access tokens (available on self-managed Free), with the group named in config and checked against each entry.

  Update the §8 runbook to match.

### Reviewing a non-QA MR after it has merged is unspecified - Severity: Major
- Affected scope: §4.6 `pr.merged` ("A review card is planned too, because it was never reviewed").
- Finding and rationale: the reviewer and the BR-61 review-fix path assume an open PR:
  - A low finding becomes a draft PR into "the reviewed pull request's own branch".
  - A medium finding opens an unresolved thread.

  On a merged MR the source branch is usually deleted (`remove_source_branch` is GAOS's own default, §4.5), and a thread on a merged MR blocks nothing. The design does not say whether review fixes and review defects are suppressed, redirected to the base, or allowed to fail on a missing branch.
- Recommendation: state the post-merge review mode explicitly. For example, comment only, with no review fix and no review defect, using a skip reason. Cover it in `TestQAMRClassification`.

### The unit source ignores the pipelines most GitLab projects actually run - Severity: Major
- Affected scope: §4.8 step 2; A5; §10 step 3.
- Finding and rationale: the poll keeps only `source=push` pipelines and drops `merge_request_event` ones. Many GitLab projects use `workflow:rules` to run MR pipelines only, to avoid duplicates. Such a project has no branch pipeline on the head SHA, so every watch falls into `unitNoRun`.
  - On CE, a detached MR pipeline runs on the same head SHA, so it tests the same tree.
  - A5 asserts that the head commit "has its branch pipeline", but §10 step 3 only checks that the merge SHA has *no* pipeline.
- Recommendation: either accept the newest pipeline for the SHA from either source, or add a §10 step that confirms a `source=push` pipeline exists for the head of a test MR. State the reason for excluding MR pipelines in §11.

### Quick-action and mention neutralising is an unverified external assumption - Severity: Major
- Affected scope: §4.3 "Quick actions are neutralised"; D-114; BR-71; §2; §10.
- Finding and rationale: the main safety claim of D-114 depends on GitLab behaviour that is neither listed in §2 nor checked in §10:
  - that a line whose first character is not `/` is never executed;
  - that `\@all` does not notify.

  Inside a Markdown list, four-space indentation is list continuation, not a code block. The safety therefore rests on GitLab's raw-line matching, not on "code block". Everything else in §2 has a live check; this does not.
- Recommendation: add it as an assumption (A7) with a §10 step. Post `" /close"`, an indented `/approve` inside a list, and `\@all` through each send path, then confirm that nothing executes or notifies. Word the rule in §4.3 by what GitLab matches, not by "code block".

### BR-60 and D-111 are not amended, though fixes now write into an automation repository - Severity: Major
- Affected scope: §7 Registers; D-116.
- Finding and rationale: BR-60 (`brd.html:1361`) says "nothing is written to the automation repository, except by the automation planner, under BR-67". With the monorepo, the fixer writes into the same project that is listed in `AutomationRepos`. The design amends BR-67 but not BR-60, and does not mark D-111 as amended by D-116. The registers would then contradict each other.
- Recommendation: add a BR-60 amendment ("…except fixes outside `<dir>/` in a repository that is also a fix target, under BR-72"). Mark D-111 as "amended by D-116".

### PR 1 "no behaviour change" conflicts with the catalog trailer - Severity: Nit
- Affected scope: §4.5 `FileWrite.Trailer` ("catalog: `GAOS-Catalog: <epic code>`"); §6 PR 1.
- Finding and rationale: today's GitHub catalog commit message is `title + " [skip ci]"`, with no trailer (`automationplanner.go:596`). If the GitHub `commitFiles` adds the trailer, PR 1 changes behaviour. If it does not, the trailer is GitLab-only and §4.5 should say so.
- Recommendation: state that the trailer is GitLab-only, or move the GitHub catalog trailer to PR 4.

### GitLab adoption must name the compare mode - Severity: Nit
- Affected scope: §4.5 GitLab `commitFiles` step 3.
- Finding and rationale: on a re-run, `ParentSHA` is the current base head. If the base moved, `compare?from=ParentSHA&to=<branch>` with `straight=true` lists the base's new commits as extra paths, and adoption always refuses. The default (`straight=false`, merge-base) gives the intended result, but the design does not say which mode it uses.
- Recommendation: specify `straight=false`, and add a moved-base case to `TestGitLabAdoption`.

### `AutomationDirs` missing from `Clone` and from the config audit row - Severity: Nit
- Affected scope: §4.6 "The setting"; §7 `model.go` and `defects.go`.
- Finding and rationale:
  - `AutoFix.Clone` (`model.go:584-594`) deep-copies every slice. A new map would be aliased between the store and its callers.
  - The `AutoFixConfigured` reason (`defects.go:727-730`) records `ci=` and `token=` but would carry neither `CIConfirmedGitLab` nor the directories.
  - `token=%s` receives a struct once `tokenKind` becomes `forgeTokens`.
- Recommendation: list the `Clone` copy and the new reason fields (for example `ciGitLab=%t dirs=%s`) in §7.

### The `SetAutoFix` signature change breaks existing tests that the design does not list - Severity: Nit
- Affected scope: §4.4 "Preconditions"; §6 PR 4.
- Finding and rationale: existing tests pass a string token kind, for example `store_arcade_defects_test.go:54,131,155,167` (`"fine-grained"`, `tokenKindFine`). PR 4 changes those signatures without saying that these tests change.
- Recommendation: list the affected tests in the PR 4 exit condition.

### Concrete-holder table drift - Severity: Nit
- Affected scope: §4.2 "Concrete holders that stay concrete".
- Finding and rationale:
  - `prFlow.rv` is `revisionReader`, an interface (`prflow.go:436`), not `*ghClient`.
  - `main.go:409` is `authors = ghc`; the `rv` assignment is at `:408`.
- Recommendation: correct both, and adjust `TestNoNewConcreteForgeHolder`'s exception list to match.

### Deploy change list omits secrets and the env example - Severity: Nit
- Affected scope: §5; §7 "Deploy".
- Finding and rationale: GitHub tokens reach the dashboard as Docker secrets (`compose.prod.yaml:187,212`, `/run/secrets/…`). The GitLab token files and the CA file need matching `secrets:` entries. `deploy/stacks/dashboard.env.example` is also not listed.
- Recommendation: name the secret entries and the example file in §7.

### The GitLab CI include resolution leaves gaps - Severity: Nit
- Affected scope: §4.5 "At write time", step 2.
- Finding and rationale: the design does not cover:
  - the string shorthand `include: 'path.yml'`;
  - child pipelines (`trigger: include: local:`);
  - include paths containing `$VARIABLES`.

  The CI file set could miss files, which matters only partly because of the operator statement.
- Recommendation: follow `trigger:include:local`, treat the shorthand as `local`, and refuse any include path containing `$`.

### The phrase "The rest of the frame is never used" is wrong - Severity: Nit
- Affected scope: §4.3 "The Brain Town edge".
- Finding and rationale: the flow still needs the type, the MR number and the head SHA from the frame. The frame fields are `Payload`, `OrgLogin` and `ProductKey` (`braintown_consumer.go:520-524`), not `data.*`. D1 also does not say that the MR number is the `iid`.
- Recommendation: name exactly which frame fields are read, and state that the PR number is the `iid`.

### `qaMR` in front of the bundle and backfill writers has no failure rule - Severity: Nit
- Affected scope: §4.6, the last paragraph before "Catalog path".
- Finding and rationale: adding `qaMR` in front of `bundles.go:399` and `pullrequests.go:352,378` adds a file read per linked PR. `flowRetry` is defined only for `prFlow`, so what these writers do when that read fails is unspecified. The sentence "cannot happen … because those writers skip such an MR" is also circular: they skip it only because of the check being added.
- Recommendation: state the outcome of a failed read for each writer, and reword the sentence.

Sections in good shape: §0, §5, the TC arithmetic in §7, and §11.

Counts: B=0 M=8 N=8

---

## Lens: gaos-goldfish-readiness

# Readiness review: `docs/designs/gitlab-forge.md` (rev 3), sections 0–12

Most of the document holds up. I checked these against the repository:
- **Identifiers are the next free values.** D-113 follows D-112, BR-70 follows BR-69, TC-954 follows TC-953. The version follows v0.75.1.
- **The test count adds up.** §6 names 40 tests, and every test named in §4 is in §6. 40 tests plus 9 live steps gives the 49 TCs.
- **The counts and line references are accurate.** `ghOwnerRepo` has 44 call sites in 19 files. There are six URL sites and five fork checks. The `automationOnly` sites, the BR texts that need amending, and nearly all the line references match the code.

The findings are below.

### PR 1's exit condition "no existing test changed" cannot be met - Severity: Blocker
- Affected scope: §4.2 "No existing test changes", §4.5 (`catalogWriter` subset, `fileEntry` replaces `treeEntry`), §6 PR 1 exit condition
- Finding: In PR 1, `catalogWriter` becomes {`head`, `repoPrivate`, `fileEntry`, `ciFiles`, `commitFiles`, `findPR`, `createPR`, `addLabels`}. The existing fake `fakeCatalog` (`dashboard/automationplanner_test.go:140-162`) implements `treeEntry`, `workflows`, `createCatalogRef` and the blob/tree/commit methods. It would stop satisfying the interface, and the tests at `automationplanner_test.go:194-211` would not compile. Likewise, `defectFixer` gains `fw forgeWriter` and `rd forgeReader` for the fix path. The existing tests build it with only `gh:` set (`fixpr_test.go:96`, `reviewdefect_test.go:349`, `prrevision_test.go:593`). The document never says whether a nil `fw`/`rd` falls back to `gh` or skips the fix path. If it skips, those tests fail. If it falls back, that is an unstated design choice. The exit condition of the first PR therefore cannot be satisfied as written.
- Recommendation: Pick one. (a) PR 1 is allowed to update the named fakes; list them and say what changes. (b) Keep compatibility shims; for example, `defectFixer` uses `gh` when `fw`/`rd` are nil, and `fakeCatalog` gains the new methods in a new test helper. Then restate the exit condition to match.

### `fixPRPoller.gh` cannot become `forgeReader` without breaking the GitHub unit poll - Severity: Major
- Affected scope: §4.2 "`fixPRPoller.gh *ghClient` … becomes `forgeReader`", §4.8 "The poll … reached through a typed accessor, `forges.gitlab()` … The GitHub poll keeps `forges.github()`"
- Finding: The unit poll is a method on `fixPRPoller` (`unitpoll.go:146`). It calls `p.gh.workflowRuns` (`:161`), `p.gh.checkRuns` (`:176`) and `p.gh.checkAnnotations` (`:208`). None of these is in `forgeReader`. Once `gh` is a `forgeReader` interface, there is also no `*forges` value to call `.github()` or `.gitlab()` on. `TestNoNewConcreteForgeHolder` allows only two concrete holders, and neither is this one. The implementer has to invent the field layout.
- Recommendation: State the exact fields of `fixPRPoller` after PR 1. One option is `gh forgeReader` for `pullState` plus `forges *forges` for the unit passes. Add that field to the guard test's exceptions and to the holder table.

### The `forgeHas` site list is incomplete - Severity: Major
- Affected scope: §4.2, the list of per-repo nil checks; the claim "With only GitHub configured, every check gives today's answer"
- Finding: The router is non-nil whenever any forge has a token. So every nil check that is left out keeps saying "present" for a repo whose forge has no token, and it calls into an unconfigured forge instead of skipping. Checks on the same holders that the list omits:
  - `prreview.go:346,410,514` (`p.rd`)
  - `reviewdefect.go:369,406` (`rd`, `src`)
  - `defecttriage.go:432` (`src`)
  - `defects.go:789` (`s.codeSrc`)
  - `bundles.go:388` (`src`)
  - `qajobs.go:288` (`r.src`, a `prSource`)
  - `automationplanner.go:533` (`w`)

  `qaJobRunner.src`, `prReviewer.src` and the `fileReader` holder are also missing from the holder table.
- Recommendation: Regenerate the list mechanically, with a stated grep over every holder of a forge interface. Give each site its disposition: `forgeHas`, `hasWrite`, or "stays GitHub-only" (for example `prrevision.go:594,757,946`). Make `TestNoTokenPathsStillSkip` cover each one.

### QA-MR handling at `pr.merged` is undecided and conflicts with the current planner - Severity: Major
- Affected scope: §4.6 "`pr.merged`" bullets, §10 step 6
- Finding: There are three gaps.
  - **Review card at merge.** "A review card is planned too, because it was never reviewed" has no mechanism. `prCardsFor` plans only `prJobUnitTest` on merge (`prflow.go:88-91`). The same merge path also cancels any review card that has not started, as moot (`prflow.go:253-277`).
  - **Order against the unit watch.** `plantUnitWatch` runs before planning (`prflow.go:491-505`). With `automationOnly`, the monorepo becomes a unit fix target. Unless `qaMR` is computed first, a merge that is still a QA MR plants a unit watch, which contradicts "goes only to the merged-spec run".
  - **Merged-spec run.** The run is not reachable from `prFlow`. It is planned only from an existing `qa` row turning merged (`pullrequests.go:242-246`, `mergedrun.go:54`). A QA MR opened by a person has no such row, so "it goes only to the merged-spec run" actually means "nothing happens".

  The document also does not say how the classification reaches `PlanPullRequestCards`: skip the call, or a new `PREvent` field.
- Recommendation: Specify, in order, the steps `handle` takes on `pr.merged` for a repo with a directory. Say where `qaMR` sits relative to `plantUnitWatch`. Say how a review card is planned at merge (a new spec in `prCardsFor` keyed on what, and exempt from the moot cancel). Say what a person-authored QA MR gets. State how the result is passed into the store.

### A file list that is too large is retried as if transient - Severity: Major
- Affected scope: §4.6 "On either event, a failed or too-large file read returns `flowRetry` on `pr.opened`"; §4.3 `errTooManyFiles`
- Finding: Too large is deterministic. `flowRetry` backs off 5, 10, 20, 40 and 80 s (`braintown_consumer.go:319`) and then skips the frame. Every large MR in the monorepo would therefore stall the reader about 155 s, then never be reviewed at open, while at merge it is treated as not QA. `errTooManyFiles` also does not exist for GitHub: nothing in the repo defines it, and PR 3 is tested "with GitHub fakes". So the GitHub too-large behaviour is undefined.
- Recommendation: Separate transient from deterministic. For example: transient means `flowRetry`; too large at open means "not QA, plan as an ordinary MR". Define the GitHub side of the 300-file cap, or state that `qaMR` uses the GitLab client's error only.

### The `tokenKind` → `forgeTokens` change list is incomplete, and PR 4 will change existing tests - Severity: Major
- Affected scope: §4.4 "Preconditions", §6 PR 4, §7 change list
- Finding: `RetargetFixPR` also takes `tokenKind`. It is in the `Store` interface (`store.go:204`) and is implemented at `retarget.go:195` and `retarget.go:225`; only `retarget.go:183` is listed. The `readOnly` twin at `store.go:562` and the handler call at `handlers_autofix.go:151` are not named either. 16 test files call `SetAutoFix`, `RetargetFixPR`, `fixEligible`, `validateAutoFix` or `autoFixPreconditions` with a string. The plan says nothing about how they change.
- Recommendation: List every signature that changes, including `RetargetFixPR` and its handler. State that PR 4 updates those existing tests, and how: for example, `tokenKindFine` becomes `forgeTokens{GitHub: tokenKindFine}`.

### PRs 2–5 have no full-suite or docs-check exit condition - Severity: Major
- Affected scope: §6 exit conditions
- Finding: Only PR 1 requires `cd dashboard && go vet ./... && go test ./...`. PRs 2–5 list only their new tests. `cd pustaka && go run . check ./docs` is required only in PR 2. §7 says the registers and docs pages change "each in the same commit as its PR", so PRs 3–5 also edit pustaka pages.
- Recommendation: Every PR's exit condition should include the full `go vet`/`go test` run, the docs check, and the regression live step §10.9.

### The auto-fix form shape for the new fields is undefined - Severity: Major
- Affected scope: §4.6 "The setting", §4.5 "The operator's statement", §7 "The auto-fix form markup"
- Finding: The form is parsed field by field (`handlers_autofix.go:90-105`, for example `formLines(r.PostFormValue("automationRepos"))`). The document gives no form field names for `AutomationDirs` or `CIConfirmedGitLab`. It also gives no encoding for a map entered in a form: one line `repo=dir`? A field per repo? Nor does it say what happens to the audit line at `defects.go:728`. Two implementers would produce different POST contracts for the same route.
- Recommendation: Name the fields (for example `automationDirs`, lines of `<entry> <dir>`, and `ciConfirmedGitLab`). Give the parse and refusal text, and the added audit-line keys.

### GitLab `commitFiles` does not state the catalog and branch guards - Severity: Major
- Affected scope: §4.5 `FileWrite` (`Allowed`, `Branch` "anything else is refused") and "GitLab `commitFiles`" steps 1–3
- Finding: On GitHub, the guard that a catalog write goes only to a listed automation repo lives in `createCatalogRef` (`githubwrite.go:415`). The GitLab steps 1–3 never check `Allowed`, the `gaos/fix-`/`gaos/catalog-` branch prefix, or the `Kind`. The struct comment asserts the branch refusal, but no step implements it for GitLab, and no test covers it.
- Recommendation: Add a step 0 to GitLab `commitFiles`: refuse a `Branch` outside the two prefixes, and refuse `Kind=="catalog"` unless the entry is in `Allowed`. Add the cases to `TestGitLabCommitFilesCreate`.

### Project pinning: when it runs and how it fails are undecided - Severity: Major
- Affected scope: §4.3 "Project pinning"
- Finding: "When the entry is first seen and again at each start" does not say what "first seen" is: the first frame, the first MR read, or a product save. It also does not say what happens when the pin call fails at start. If that error is transient, is every MR read for the entry refused with `errProjectMismatch` until a restart? Retried lazily? The answer decides whether a GitLab outage at boot disables the product until the next deploy.
- Recommendation: State the trigger, for example lazily on the first call that needs the id. State the behaviour on a transient error (`forgeError`, retried, never cached) and on a 404 (`repo-refused`). Add both to `TestGitLabProjectPin`.

### The deploy change is underspecified - Severity: Major
- Affected scope: §5, §7 "Deploy"
- Finding: The prod stack passes each token file as a bind-mounted `/run/secrets/...` path (`deploy/stacks/compose.prod.yaml:187,212,243`). The design does not name:
  - the secret file names or their mounts, for the two tokens and the CA file;
  - whether `GAOS_GITLAB_HOST` goes in the compose `environment` or an env file;
  - the dev stack `deploy/stacks/compose.dev.yaml`;
  - `deploy/stacks/dashboard.env.example`.

  The "override list" in `deploy/rebuild-restart.sh:95-104` is the list of per-instance variables (currently 10). Whether the GitLab variables belong there is not decided.
- Recommendation: List the exact compose lines for both stacks: env keys, mount sources and targets. List the env-example entries. State whether, and which, variables join the instance override list.

### The change list is missing files and is not split by PR - Severity: Nit
- Affected scope: §7
- Finding: These are not in the change list:
  - `unitresults.go`, although §4.1 replaces the body of `ghOwnerRepoOK` at `:93`;
  - the changelog path (`pustaka/docs/changelog.html`);
  - `compose.dev.yaml`.

  §7 is also one undivided list, so a write allowlist cannot be enforced per PR.
- Recommendation: Add the missing paths. Tag each changed file with the PR that touches it.

### Register identifiers are not mapped to PRs - Severity: Nit
- Affected scope: §7 "Registers (each in the same commit as its PR)"
- Finding: TCs are allocated per PR, but D-113 … D-117, BR-70 … BR-72 and the six BR amendments are not. BR-70 (pinning) cannot land in PR 1. BR-65 belongs to PR 5.
- Recommendation: Add a table mapping each D, BR and amendment to its PR.

### "No behaviour change" contradicts the "deliberate narrowing" - Severity: Nit
- Affected scope: §4.1 "Grammar" and "PR 1 has no behaviour change"
- Finding: Today `ghOwnerRepo` accepts any two non-empty segments (`github.go:201-207`). The new grammar skips a stored entry with, for example, a space or a dot in the owner as `repo-refused`. `TestGhOwnerRepoUnchangedForGitHub` covers only entries the new grammar accepts.
- Recommendation: Say "no behaviour change for entries matching the old `defectRepo` regex", and add a test row for one narrowed entry.

### Undefined identifiers and an unspecified test - Severity: Nit
- Affected scope: §4.5 `fileEntry` comment "`errNotFound` when absent"; §6 `TestParseRepo`
- Finding: No `errNotFound` exists in `dashboard/`, so the GitHub `fileEntry`'s absent-file contract is unstated. `TestParseRepo` appears only in §6 and has no stated cases.
- Recommendation: Name the existing sentinel, or define the new one. List the cases of `TestParseRepo`: each grammar rule, plus port, empty host and 201 characters.

### The product needs branch pipelines, which is not stated - Severity: Nit
- Affected scope: §4.8 step 2 (`source=push`), §7 "In the product repository"
- Finding: A project whose `workflow:rules` run only MR pipelines has no push pipeline. Every watch then goes to `unitNoRun`. The product-repo dependency lists only JUnit.
- Recommendation: Add "the test job runs on branch (push) pipelines" to the product-repo dependency and to runbook step 7.

Counts: B=1 M=10 N=5

