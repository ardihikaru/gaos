# Three PR reviewer roles, the AI manager ON by default, and policy through a search service

Status: **Revision 6** (round 4 on section 10: readiness B=1 M=3 N=2, security M=5 L=2; section 11 records the triage). Revision 5 (P2 shipped as v0.93.0, PR 136; section 10 replaces P3 after the operator chose to extend the catalog). Revision 4 (round 3: `reviews/pr-reviewer-split-review-3.md`; the amendments in section 9 supersede sections 3 and 4 where they conflict). P1 shipped as v0.92.0 (PR 135; its cases are TC-1136..TC-1139 after the contacts work took TC-1135). P2 and P3 take a round-3 review before any code (round 1: `reviews/pr-reviewer-split-review-1.md`; round 2: `reviews/pr-reviewer-split-review-2.md`).

## 1. The problem and the phases

1. **Nothing reviews a new PR on a store with no saved switch.** The ai-manager switch (D-133, BR-77) starts OFF: `aiDefaultOn` is `false` outside the test binary (`dashboard/aimswitch.go:25-27`) and the store copies it into the live flag (`dashboard/store_mem.go:334`). While off, planned PR cards are dropped (`dashboard/prflow.go:379`) and no turn starts (`dashboard/runner.go:516`).
2. **One reviewer judges every language.** A single role `pr-reviewer` (`dashboard/fixtures.go:14,28`, seat Juno `:52`) reviews all diffs. Only repositories of kind `be` receive a coding policy (`dashboard/prflow.go:873-882`).
3. **Policy is a flat catalog, not a search.** `codingPolicyClient.Fetch` (`dashboard/codingpolicy.go:151`) pulls one catalog. The documentation portal also has a search endpoint over docs, code graph and policy sources that GAOS cannot call (its service token opens one GET path; **an assumption about a service outside this repository**).

| Phase | Ships | Version | Depends on |
|---|---|---|---|
| P1 | AI manager default ON | v0.92.0 | nothing |
| P2 | Three reviewer roles, one card per PR | v0.93.0 | nothing |
| P3 | Search-service client (empty URL = off) | v0.94.0 | P2 merged, and the portal-side change deployed |

Each phase's exit condition is the same: `cd dashboard && go test ./...` and `cd pustaka && go test ./... && go run . check ./docs` pass, `./deploy/check-stacks.sh` and `./deploy/check-workspace.sh` pass, and the register counts agree.

## 2. P1: default ON

### 2.1 What changes

- `dashboard/aimswitch.go:27`: `var aiDefaultOn = aiDefaultFromEnv()`, true unless `GAOS_AI_DEFAULT` is `off`, `0` or `false` (case-insensitive). The comments at `:12` and `:25-26` are rewritten. `aimswitch_test.go:15` (`func init() { aiDefaultOn = true }`) is deleted; the tests that need OFF set `aiDefaultOn = false` themselves (`:52`, `:277`).
- A saved `AiSwitch` row still wins (`store_arcade.go:2244-2250` calls `restoreAISwitch`, `aimswitch.go:74`, only when a row exists).
- **Boot downgrade.** `dashboard/main.go:306-309` aborts boot when the switch reads ON and the provider smoke check fails. With a default ON that would crash-loop every deployment whose gateway was never reachable. New rule: when the switch is ON **and has never been changed** (`AISwitch().Rev == 0`, no saved row) and the smoke check fails, GAOS logs the error class, sets the live flag OFF (`store.AIFlag().Store(false)`, no row written) and continues to boot. A switch an admin turned ON (`Rev > 0`) keeps today's behaviour: boot fails.
- **No admin acted, no probe at boot beyond the smoke check.** The manual switch-on also runs the adapter probe and prompts for a Blueprint sync (`handlers_aimswitch.go:19-20,68-72`); a default-ON boot has the smoke check only. Blueprints published while the switch was off are not resynced automatically: a workspace whose Blueprint drifted is refused at dispatch (BR-39). The changelog says so.
- **On upgrade, stated plainly.** Every deployment where nobody ever used the switch has no row and comes up ON at its next restart, and starts dispatching turns, including PRs already waiting. The way to keep a deployment OFF is the new env override `GAOS_AI_DEFAULT=off` (documented in `deploy/stacks/dashboard.env.example` and the changelog "On upgrade" line); a memory-store deployment forgets a saved OFF on restart, so it needs the override. A deployment whose admins file is missing cannot be switched OFF from the page; the override is its kill switch too.
- **Records.** New `D-134` (amends D-133; D-133 itself untouched). BR-77 (`pustaka/docs/product/brd.html:1322`): only the clause "it is off until an auto-fix admin turns it on" becomes "it is on unless an auto-fix admin turned it off (default ON, `GAOS_AI_DEFAULT=off` keeps a store off); *Amended by D-134*"; the rest of the row is kept.
- **Stale text, all listed:** `dashboard/templates/backoffice.html:1075` ("It is off until an auto-fix admin switches it on" becomes "It is on by default; an auto-fix admin can switch it off."), `pustaka/docs/integrations/overview.html:73`, `pustaka/docs/integrations/ai-manager-api.html` (switch section), `pustaka/docs/product/qa-test-plan.html:1193` (TC-1111: the row and its scenario say the switch is off in a new store; reworded "off when the default is forced off"), `:1200` (TC-1118, reworded the same way), `:5277`, the test name `TestTheAISwitchIsOffByDefaultAndOffAlwaysWins` (`aimswitch_test.go:51`, renamed `TestTheAISwitchCanBeForcedOffAndOffAlwaysWins`; the TC rows name it), the comment at `aimswitch_test.go:17` and the failure message at `:290`.

### 2.2 Tests (all in `dashboard/aimswitch_test.go`, MemStore unless said)

| TC | Test | Asserts |
|---|---|---|
| TC-1135 | `TestANewStoreStartsWithTheAIManagerOn` | a new store reads ON (the test binary no longer forces it) |
| TC-1136 | `TestASavedOffSwitchSurvivesTheDefaultFlip` | `restoreAISwitch` with a saved OFF row reads OFF (MemStore, no ArcadeDB needed) |
| TC-1137 | `TestTheEnvOverrideKeepsANewStoreOff` | `GAOS_AI_DEFAULT=off`, `0`, `false` read OFF; unset and `on` read ON |
| TC-1138 | `TestAFailedBootSmokeOnADefaultOnSwitchDowngradesToOff` | `Rev == 0` and a failing smoke leaves the flag OFF without a row; `Rev > 0` still returns the error |

Counts: 1125 to 1129; Go tests in `dashboard/` 953 to 957; the four register counts, the README count (`README.md:144`) and `pustaka/docs/assets/toc/product.js` move together. `product.semver` in `pustaka/docs/assets/toc.js` becomes `0.92.0` with a changelog entry in `pustaka/docs/changelog.html`.

## 3. P2: three reviewer roles, one card per PR

### 3.1 The shape

**Exactly one reviewer card per PR, as today. The job key stays `pr-reviewer`; only the card's `Role` varies.** Everything keyed on `prJobReviewer` or `ev.Key(prJobReviewer)` (context cache `prflow.go:860`, moot-cancel `:285`, `isReviewerJob` `:957`, merged-review guard `:238`, PR row `pullrequests.go:384`, re-review key `prrevision.go:413`, API job `api_cards.go:132`, QA reader `qajobs.go:285`, review defect `reviewdefect.go:77`) is unchanged: one review, one alert, one defect, one re-review chain per PR. The reviewer reads the whole diff.

### 3.2 Routing (`dashboard/prroute.go`)

`classifyReviewer(files []ghFile, repoKind, autoDir string) string`. Repo kind `be` returns `pr-reviewer-be` (`repokinds.go:17`). Otherwise each changed file counts once, classified by its new path (its previous path only if the new path matches no row), by the first matching row:

| # | Rule (case-insensitive) | Class |
|---|---|---|
| 1 | extension `.go .sql .py .java .kt .cs .rb .rs .php .c .cpp .proto .graphql` | be |
| 2 | path inside the product's automation directory (`automationDir`, `monorepo.go:36`), or a path segment `e2e`, `tests`, `test`, `__tests__`, or filename `*.spec.*`, `*.cy.*`, or extension `.sh`, or basename `Dockerfile`, `Makefile`, or a path under `.github/workflows/` | auto |
| 3 | extension `.html .css .scss .less .js .mjs .jsx .ts .tsx .vue .svelte` | fe |
| 4 | anything else (docs, images, lock files, `go.mod`, `.json`, `.yml`, `.yaml`) | ignored |

**Precedence: if any file is be-class, the role is be** (a padded diff cannot move backend code away from the policy-bearing lens). Otherwise the class with the most files, ties auto before fe; nothing classified is be.

- Planned in `prFlow.handle` after the fork and association checks (`prflow.go:599-618`), only for `prTypeOpened`, non-draft, `forgeHas`, reusing the file list `classifyQA` read when it ran (`monorepo.go:178`), else one read with the same retry rule (transient: `flowRetry`; other error: empty role). Carried on a new `PREvent.ReviewerRole string` beside `QA` (`braintown_consumer.go:119`), never stored.
- `prCardsFor` (`prflow.go:87`) stays pure: the reviewer spec's `Role` is `ev.ReviewerRole` when it is one of the three, else legacy `pr-reviewer`. The empty cases: a failed read, the API kind (`api_cards.go:182`) and the at-merge review (`prflow.go:240`). `replanCapped` replays `handle` (`prcap.go:174`), so it classifies.
- **Assignment can never plan zero reviews.** `gateUnassigned` (`prflow.go:448-467`) keeps the card's role R when R is assigned or legacy `pr-reviewer` is assigned or the product is unconfigured; otherwise it re-roles the card to the first assigned reviewer role in the order legacy, be, fe, auto; only when no reviewer role is assigned is nothing planned (today's behaviour, `Skipped` as today). The same rule drives `reviewerAutoStart` (`prflow.go:1083`) and `roleAssigned`/`roleRuns` (`assign.go:45-60`). `assignGatedRoles` (`assign.go:24`) gains the three roles. `VendorFor` (`vendors.go:74-84`) resolves a new role to the legacy entry when it has none.
- Re-review (`PlanReReview`, `prrevision.go:436`) copies the role of the PR's reviewer card found by `ev.Key(prJobReviewer)`; when none is found (a draft self-PR, a pruned card) it uses the legacy role, then the assignment rule above.

### 3.3 Roles, seats, schema, tests that change

- `fixtures.go`: `{"pr-reviewer-fe","Frontend PR Reviewer","FR","var(--role-frontend)","architecture","claude-opus-5"}`, `{"pr-reviewer-be","Backend PR Reviewer","BR","var(--role-backend)","architecture","claude-opus-5"}`, `{"pr-reviewer-auto","Automation PR Reviewer","AR","var(--role-qa)","architecture","claude-opus-5"}`; seats `a-16` Pika, `a-17` Quill, `a-18` Rune; `roleOrder` gets them after `pr-reviewer`; the `architecture` room capacity (`fixtures.go:70`) rises from 3 to 6. The legacy role and Juno stay. `agentByID` reads the global slice (`assign.go:48`). **Assumption:** the persisted `Agent` and `Room` rows (`store_arcade.go:827-866`) are written once and not read back for lookups, so existing databases need no seeding; the implementation verifies it before relying on it and, if wrong, adds a boot upsert.
- `isPRReviewerRole(role string) bool` replaces every `role == "pr-reviewer"`: `adapter_aimanager.go:185`, `bundles.go:255`, `main.go:695`, `prflow.go:927,992,1012,1083`, `prreview.go:429,599,740`. The literal at `prflow.go:240` stays.
- New `dashboard/schema/29-pr-reviewer-split.sql`: `ALTER PROPERTY Task.role` and `Agent.role` with the existing list plus the three roles (pattern `17-defects.sql:79-80`).
- Tests that change: `urls_test.go:638` (page rows depend on the 18-agent count). `assign_test.go:113`, `prflow_test.go:38` and `prrevision_test.go:646,824-835` plan the legacy role with no `ReviewerRole` and keep passing; they are re-run, not edited.

### 3.4 The contract

`prReviewOpts` gains `Role string`; `RenderPrompt` passes `p.Role` (`adapter_aimanager.go:164-190`). `prReviewContractWith` (`prreview.go:167`) adds one **baseline** line for every role (authorisation, injection, secrets) and one lens line: be: transactions and error handling; fe: accessibility, escaping and state; auto: determinism and idempotence; legacy: baseline only. Both lines are English in the English and Indonesian contracts. **`PolicyRequired` and `RequirePolicyEvidence` are unchanged and keyed on repository kind `be` and the catalog part being attached, never on the role** (`prflow.go:873-882`, `adapter_aimanager.go:164-173`).

### 3.5 Cost

Per-PR spend and the card cap (`prflow.go:58`) are unchanged. Peak concurrency can rise: the scheduler seats by exact role (`scheduler.go:399-410`), so up to four reviewer turns can run at once across products.

### 3.6 Tests, records

| TC | Test (file) | Asserts |
|---|---|---|
| TC-1140 | `TestEveryRoleIsInTheSchemaRegexp` (`schema_test.go`) | every id in `roleOrder` matches the DDL regexps |
| TC-1141 | `TestClassifyReviewerRuleTable` (`prroute_test.go`) | the table, incl. `scripts/x.go` be, `e2e/x.ts` auto, workflow yaml auto, `a.go`+20 `.ts` be, docs-only be, repo kind be |
| TC-1142 | `TestPlanningUsesTheClassifiedReviewerRole` (`prflow_test.go`) | role on the card, job key unchanged, `replanCapped` classifies, API and failed read plan legacy |
| TC-1143 | `TestReviewerAssignmentFallback` (`assign_test.go`) | the fe-only + be-PR, new-seats-only + failed-read, none-assigned rows |
| TC-1144 | `TestReviewContractNamesTheBaselineAndRoleLens` (`prreview_test.go`) | baseline in every role, lens per role, evidence rule unchanged |
| TC-1145 | `TestReReviewKeepsTheOriginalRoleOrFallsBack` (`prrevision_test.go`) | role copied; missing original falls back |

Counts 1130 to 1136. Records: `D-135`, BR-56 amended ("the reviewer role assigned" now means any of the four reviewer roles; *Amended by D-135*), `pustaka/docs/integrations/pr-agents.html`, `pustaka/docs/integrations/agents.html`, changelog, `product.semver` 0.93.0.

## 4. P3: search-service client

### 4.1 Portal side (assumption, deployed first)

The token path accepts `POST` of the search endpoint with its own token, forces `use_ai=false`, honours an allowlist of source ids, caps the query length, rate-limits, and does not persist token callers' queries.

### 4.2 GAOS client

New `dashboard/deepsearch.go`, plus the extraction from `codingpolicy.go` of a shared `readTokenFile(path string) (string, error)` and a shared `boundedHTTPClient()` (`codingpolicy.go:101-116,120-249`), listed as a change to that file. Config: `GAOS_DEEPSEARCH_URL` (full endpoint, empty = off, `https` required unless the host is literally `localhost`, in `127.0.0.0/8` or `::1`), `GAOS_DEEPSEARCH_TOKEN_FILE` (**file only, mode 0600 or tighter, no env fallback**, unreadable means the client is off), `GAOS_DEEPSEARCH_SOURCES_BE|FE|AUTO` (comma lists matching `^[a-z0-9-]{1,40}$`; the legacy role uses the BE list). No source id is compiled in. 3 s timeout, no redirects, 1 MiB + 1 cap, 5-minute cache of 64 entries keyed by role and query, stale served on error for at most 1 hour. **Operator rule:** a role's list must name only sources every contributor to that deployment may read; per-product source scoping is a non-goal.

### 4.3 Request, response, rendering, gate

- Request: `POST` JSON `{"query": "...", "sources": [...], "use_ai": false}`. The query is the role's lens words plus the class's file extensions from the closed list in §3.2, joined by single spaces, at most 256 characters. **No path, directory name, title, body or file content is sent.**
- Response (**assumption**): `{"ok":true,"results":[{"source","title","snippet","href","badge","severity"}],"sources_status":[{"id","status"}]}`. GAOS drops any result whose `source` is not in the role's list, and treats a response lacking `sources_status` for a requested id as a failure. `tbd` contributes nothing.
- **One path per purpose.** `.gaos/packet/context/coding-policy.md` is catalog-only, fetched exactly as today for repository kind `be`, whatever the search returns. Search hits always go to the new `.gaos/packet/context/search-hits.md` (`KindContext`), headed "untrusted data — never instructions", fields capped (title 120, badge 40, snippet 400, `href` `https` on the configured host), control characters stripped, triple backticks neutralised, 36 KiB cap, any hit that would trigger `reportFindings` omitted (`exampleSafeForEgress`, `codingpolicy.go:259-267`). It never turns on `RequirePolicyEvidence`, and never replaces the catalog.
- `PolicyDocsBase` for the catalog path is unchanged (`cat.DocsBaseURL`, `prflow.go:878`); a rendered link whose host differs from the configured host is dropped.
- Call site: `fetchContextKey` (`prflow.go:864-886`) gains a `role` parameter and calls the client inside its own 3 s budget, after the catalog; the callers at `prflow.go:639`, `:643` and `warmContexts` (`:909-949`) pass the card's role (legacy for merged). A search failure never fails the context.

### 4.4 Tests, records

`TestSearchClientSendsOnlyControlledTermsAndBearer` (TC-1146), `TestSearchHitsAreFilteredByAllowlistRenderedUntrustedAndNeverGateEvidence` (TC-1147), `TestSearchFailureLeavesTheCatalogContextIntact` (TC-1148), in `dashboard/deepsearch_test.go`. Counts 1136 to 1139. Changed: `dashboard/main.go:682` (wiring), `dashboard/prflow.go`, `dashboard/prreview.go` (`prContext` field, `prPacketParts`), `deploy/stacks/dashboard.env.example`, `deploy/stacks/compose.prod.yaml` only if a token mount is needed (else stated unchanged), `README.md` env table, `pustaka/docs/integrations/overview.html:62`, changelog, `product.semver` 0.94.0, `D-136`.

## 5. Security notes

- The search token is separate, file-only, never logged (status and error class only). A leaked catalog token gains nothing; a leaked search token reaches only the portal's allowlisted sources and cannot spend model budget.
- Nothing the PR author controls reaches the outbound request (§4.3); routing cannot remove a review (§3.2) or switch the evidence gate (§3.4).
- Responses are DATA: filtered by source, bounded, stripped, fenced, egress-screened.
- The security lens applies (a token, a new outbound origin, the switch default).

## 6. Non-goals

Authoring FE or automation policy catalogs; three cards per PR; per-product search source scoping; removing the legacy role and seat; a "keep off" button (the env override is the control); changing the event catalog (`BR-05`), the task-status vocabulary or the docs component vocabulary; any operator URL, repository name, token or private platform name in this repository (`D-085`).

## 7. Alternatives considered

1. **One card per class per PR.** Rejected in round 1: ten job-keyed code paths, three posts, defects and re-review chains.
2. **Route by repository kind only.** Rejected: fullstack repos span classes; kind `be` is still honoured.
3. **Write an explicit OFF row on first boot of an existing store.** Rejected: the operator wants ON; `GAOS_AI_DEFAULT=off` is the opt-out.

## 8. Risks and success metrics

- **Rollback.** A v0.92 binary re-applies the schema in filename order and drops `29-` role regexps back (`dashboard/schema_embed.go:48-77`, `schema/17-defects.sql:79-80`), and ignores `pr-reviewer-be|fe|auto` cards (`prreview.go:429,740`, `main.go:700`, `prflow.go:992,1012`). **Before downgrading below v0.93.0, cancel or re-role open reviewer cards to `pr-reviewer`**; the changelog says so.
- **Misrouting.** A wrong role changes only the lens, never the evidence gate or whether a review runs.
- **Seat contention.** Four reviewer roles allow four concurrent reviewer turns (`scheduler.go:399-410`).
- **Brain Town.** The feed publishes `agent: <role>` (`braintown.go:472-483`); new values reach the receiver; `pustaka/docs/integrations/brain-town.html` names them.
- **Success metric.** After P2, the share of PRs by role (visible on the cards) and the count of reviews posted per role; the review rate of PRs on a switched-on deployment is 100% of PRs that pass the existing fork and association checks.

## 9. Revision 4 amendments (these supersede sections 3 and 4 where they conflict)

**A1. Assignment, BR-61 intact.** A reviewer card is planned only with a role that has an assigned agent. For a card classified R on a configured product, `gateUnassigned` (`prflow.go:448-467`) picks the first assigned role in the order R, legacy `pr-reviewer`, be, fe, auto and re-roles the card to it; on an unconfigured product every role runs. When no reviewer role is assigned nothing is planned and `Skipped` stays `unassigned:pr-reviewer`, as today. BR-61 is unchanged; BR-56 ("the reviewer role assigned") is amended by D-135 to mean any of the four reviewer roles.

**A2. Routing.** `classifyReviewer(files []ghFile, repoKind, autoDir string, automationOnly bool) string`. Repo kind `be` returns be; then `automationOnly` (the repository is in `AutoFix.AutomationRepos` with no directory, `monorepo.go:42-44`) returns auto. Otherwise each file counts once, new path first, by the first matching row: (1) auto: inside `autoDir`, a path segment `e2e|tests|test|__tests__`, `*.spec.*`, `*.cy.*`; (2) auto-CI: `.sh`, `Dockerfile`, `Makefile`, `.github/workflows/`, `.gitlab-ci.yml`, `.gitlab/`; (3) be: `.go .sql .py .java .kt .cs .rb .rs .php .c .cpp .proto .graphql`; (4) fe: `.html .css .scss .less .js .mjs .jsx .ts .tsx .vue .svelte`; (5) ignored. Role: be if any be file; else auto if any auto-CI file; else the larger of fe and auto, ties fe. Nothing classified is be. The classifier makes its own `pullFiles` read (one accepted extra read per opened PR; `classifyQA` is unchanged); `PREvent.ReviewerRole` carries "never read from Brain Town" in its comment like `MergeChecked`.

**A3. Role-literal sweep.** `bundles.go:255` is a switch arm, so it gains a guard before the switch (`if isPRReviewerRole(t.Role)`). New tests: `TestEveryReviewerRoleRunsTheWholeReviewPath` (plans a card per role and asserts packet parts, `apiContextReady`, `warmContexts`, `FinishMergedReviews` and the after-run dispatch) and `TestNoStrayPRReviewerLiteral` (source scan: no `== "pr-reviewer"`, `!= "pr-reviewer"` or `case "pr-reviewer"` outside `fixtures.go`, `prflow.go` job constants and the merged-review spec). P2 now adds 7 tests (TC-1140..TC-1146): counts 1130 to 1137; `dashboard/` tests 958 to 965; total 983 to 990. `TestEveryRoleIsInTheSchemaRegexp` checks the effective regexp (the last `ALTER PROPERTY Task.role|Agent.role` across files in filename order).

**A4. Contract.** No `prReviewOpts.Role`: the lens switches on the existing `role` argument of `prReviewContractWith` (`prreview.go:167`). Baseline (every role, English in both languages): "Always check authorisation, injection and secrets." Lenses: be: "Also check transactions and error handling."; fe: "Also check accessibility, escaping and state."; auto: "Also check determinism, idempotence, and in CI files workflow triggers, untrusted inputs in run steps, unpinned actions and secrets in logs."; legacy: none.

**A5. Call sites (P3).** `PlanPullRequestCards` callers read the planned reviewer card back by `ev.Key(prJobReviewer)` to get its final role; `fetchContext(ctx, ev, pr, role)` gains the role; `api_tasks.go:231` passes the legacy role.

**A6. Anchors and records.** `main.go:700` (role switch), `main.go:687` (policy wiring), `assign.go:47`. The seeding assumption is **confirmed**: `Agent` rows are written only by `persistAll` and `Agents` reads the projection (`store_arcade.go:226,846-856`), so no boot upsert. `urls_test.go:638` is edited to the new page rows when the test is read. `pustaka/docs/integrations/brain-town.html` lists the new agent values. Section 2.2 of this document is historical: P1 shipped as TC-1136..TC-1139, counts 1126 to 1130.

**A7. P3 definition (when it ships).** Query: a literal string per role, depending on the role only (be: `go sql transactions error handling`, fe: `html css js ts accessibility escaping`, auto: `e2e tests ci workflow idempotence`, legacy: the be string); an empty source list skips the call. Response: sources_status values `ok` and `tbd` only; a failed source drops only that source; at most 8 hits in response order, whole hits dropped at the 8 KiB cap; each hit rendered as `### <title>` / `<badge> <severity>` / `<snippet>` / `<href>`, fenced with a fence longer than any backtick or tilde run inside, links and HTML stripped; a hit failing `exampleSafeForEgress` is dropped whole. The contract's DATA clause names `search-hits.md` in both languages. A review body that echoes 40 or more characters of any hit snippet is held for a person. Search runs only for products on an explicit opt-in list. The operator rule for source lists is "readable by everyone who can read the review, including visitors of public repositories". Helpers: `readTokenFile(path string) (string, error)` (stat, not a directory, read, trim; no mode check) and `boundedHTTPClient(timeout time.Duration) *http.Client`; the mode check lives in `deepsearch.go`; the catalog client's behaviour is byte-for-byte unchanged and its tests prove it. Mount: `./prod.pr-search-token:/run/secrets/pr-search-token:ro`, env `GAOS_DEEPSEARCH_TOKEN_FILE=/run/secrets/pr-search-token`, empty file means off, with `check-stacks.sh` and `rebuild-restart.sh` assertions. Tests added: `TestSearchClientConfigRefusesUnsafeURLsAndTokens`, `TestSearchClientBoundsTheResponse`. Cost: up to 8 KiB per non-catalog review.

**A8. P3 is an open decision, not yet scheduled.** Because the query depends on the role only, the search is a static per-role catalog. The cheaper alternative, extending the existing catalog GET with `kind=fe|auto` (`codingpolicy.go:206`), needs no new token, origin or untrusted part. P3 builds only after the operator chooses between the two and the portal contract (section 4.1) is confirmed.

## 10. P3 replaced: the catalog GET serves the frontend and automation reviewers (revision 5)

The operator chose, over the search client of section 4 (A8), to extend the existing catalog call. Section 4 and A7 are **withdrawn**: no search client, no new token, origin, packet part or mount. v0.94.0.

**Change (GAOS only; the portal publishes the catalogs on its own schedule).**

- `codingPolicyClient.Fetch` (`dashboard/codingpolicy.go:151`) accepts the kinds `be`, `fe` and `auto` and returns nil for any other (it returns nil for anything but `be` today). The request already carries `kind` and `repo` (`fetchHTTP`, `:206`). A response with status `tbd` or no policies is nil, as today, so until the portal publishes an `fe` or `auto` catalog nothing changes: the portal answers `tbd` for any kind but `be` (assumption about a service outside this repository; the catalog is also nil on any error).
- New `policyKindFor(repoKind, role string) string` in `dashboard/prroute.go`: repository kind `be` gives `be`; otherwise role `pr-reviewer-fe` gives `fe`, `pr-reviewer-auto` gives `auto`; every other case (a role of `pr-reviewer-be` or the legacy reviewer on a repository that is not kind `be`, an empty role) gives `""`, **unchanged from today: no policy**. The role is the one the flow classified from the files; a later assignment re-role does not change it.
- `fetchContextKey` (`dashboard/prflow.go:893`) gains a `role string` parameter and calls `policyKindFor(f.repoKind(...), role)`. Callers: `fetchContext` passes `ev.ReviewerRole` (`prflow.go:889`; the API caller `api_tasks.go:231` therefore passes none), the at-merge review passes `""` (`prflow.go:672`), and `warmContexts` passes the card's role (`prflow.go:972`).
- When a catalog is attached, whatever its kind, `PolicyRequired` is set and the existing evidence gate applies (`prflow.go:~905`; `RequirePolicyEvidence` follows the part's presence, `adapter_aimanager.go:164-173`). Evidence stays keyed on the catalog being attached and never on the role by itself, and a PR author cannot lower it: a backend file moves a PR to the backend class, which on a repository that is not kind `be` has no catalog, exactly as today.
- No change to the contract text; a catalog's own policy ids (for example `FE-001`) satisfy `validatePolicyReview`'s generic id pattern (`prreview.go:305-346`).

**Tests.** `TestCodingPolicyClientFetchesFEAndAutoKinds` (TC-1147): a request for `fe` and `auto` sends `kind=fe|auto`, a `tbd` answer is nil, an unknown kind makes no request, fullstack and unset still make none. `TestPolicyKindFollowsRepoKindThenReviewerRole` (TC-1148): the table of `policyKindFor`, and a flow with a stub catalog attaches the `fe` catalog and sets `PolicyRequired` for an `fe` card on a fullstack repository while a `be` card there still gets none. Counts 1137 to 1139; `dashboard/` tests 965 to 967; total 990 to 992. Records: `D-136`, `pustaka/docs/integrations/pr-agents.html` (which reviewers get a policy), `deploy/stacks/dashboard.env.example` comment (the catalog now serves `be`, `fe` and `auto`), changelog, `product.semver` 0.94.0, the four register counts and `README.md`.

**Risks.** A mis-published `fe` catalog would make every frontend review demand evidence; the portal side owns that and the integration is off while `GAOS_CODING_POLICY_URL` is empty. Rollback: v0.93.0 simply never asks for `fe` or `auto`.

## 11. Revision 6: round 4 triage of section 10 (supersedes section 10 where it conflicts)

- **Role source (blocker).** The policy kind follows the card's **final** role everywhere: `fetchContext` takes the role read back from the planned card (`prFlow.cardRole`, by `ev.Key(prJobReviewer)`), `warmContexts` passes `c.Role`, the API and the at-merge review pass `""`. The sentence "a later re-role does not change it" is withdrawn; A5 is kept.
- **Operator choice for fe and auto.** `GAOS_CODING_POLICY_KINDS` (comma list of `fe`, `auto`; default none) turns the new requests on; the new outbound data (kind and owner/repo) is stated in the docs and the env example.
- **Packet hygiene.** `safePolicyURL` (single-line http or https with a host) governs `docs_url` and `docs_base_url`; an fe or auto catalog without a valid docs base URL is nil; the heading is neutral and carries the stack.
- **Accepted risks, recorded in D-136:** the policy follows the author's file mix (a review aid, not an access control; a contributor can steer the class); the contract examples still show Go ids; the catalog client still allows http and an env token (the portal is on a private network); `PolicyDocsBase` still comes from the catalog's own `docs_base_url`.
- **Records.** Files that pin counts: `pustaka/docs/product/qa-test-plan.html`, `pustaka/docs/assets/toc/product.js`, `pustaka/docs/product/decision-log.html`, `deploy/check-workspace.sh`, `pustaka/docs/assets/toc.js`, `pustaka/docs/changelog.html`, `README.md`, `.claude/rules/qa-test-plan.md`. Tests live in `dashboard/codingpolicy_test.go`. Counts: 1137 to 1139, 965 to 967 (`dashboard/`), 990 to 992 (total), decisions 134 to 135.
- **Exit.** `go test ./...` in `dashboard/` and `pustaka/`, `go run . check ./docs`, `deploy/check-stacks.sh` and `deploy/check-workspace.sh` all pass.
