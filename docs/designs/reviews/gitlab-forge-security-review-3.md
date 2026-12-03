# gitlab-forge — security review round 3

Design rev 3, lens `gaos-goldfish-security`, 2026-12-04, isolation note of round 1.

## Paraphrase

**What this proposes**

GAOS currently handles GitHub only. This design adds one self-hosted GitLab CE host as a second forge, so the PR agents (a-5/6, a-10 to a-15) can work on a GitLab monorepo whose automation suite lives in `automation/`. It does this in five PRs:

1. A repo entry may be `owner/repo` (GitHub) or `<host>/<namespace…>/<project>` on the one host in `GAOS_GITLAB_HOST`. A `*forges` router stands behind the existing narrow interfaces, and `forgeHas` replaces every per-repo nil check.
2. A standard-library GitLab client handles reads, advisory reviews (a note, or an unresolved thread for medium findings and worse) and the Brain Town edge.
   - The client pins each project's numeric id and refuses frames that lack host, full path and project id. Those fields are added by Brain Town change D1.
   - It neutralises quick actions and group mentions in everything it sends.
   - It uses two project access tokens, Reporter and Developer, both with scope `api`, each loaded from a 0600 file with the `glpat-` prefix only.
   - It adds a GitLab credential family to egress and GitLab path templates to the trace.
3. Monorepo support: `AutomationDirs` per repo. An MR is a QA MR only when every old and new path is inside the directory. Fixes never write into the directory or into any CI file.
4. A shared `commitFiles` for fix and catalog writes. On GitLab it uses the Commits API, with strict branch adoption.
   - The GitLab CI guard forbids CI files, follows `include: local:` and refuses non-local includes.
   - An operator statement, `CIConfirmedGitLab`, stands in for GitHub's check of which workflows hold secrets.
5. Unit source `gitlab-pipeline`: the newest push pipeline of the MR's last head SHA, the named job, and the JUnit report.

**How the existing system works, per this document**

- Every forge call is GitHub REST, and writes use the blob/tree/commit/ref chain.
- A repo is exactly `owner/repo` (`ghOwnerRepo`, 44 call sites), and PR URLs are github.com only.
- Brain Town hands GAOS only `github` frames.
- Unit checks know GitHub Actions and Jenkins. The CI-secret guard reads GitHub workflow YAML and forbids `.github/**`.
- An automation repo has review fixes, revisions and unit checks switched off, and the catalog path is fixed at the repo root.

## Boundary walk (summary)

**Operator browser → back office.** The premise in the lens brief is out of date. `signedIn` now verifies an HMAC-signed, expiring cookie (`dashboard/auth.go:330-395`). The auto-fix and unit forms sit behind the gate (`auth.go:541`, `main.go:672-673`). So the `CIConfirmedGitLab` attestation does have an authenticated identity behind it. No finding.

**GAOS → GitLab (new origin).**
- Authenticated by the project access tokens.
- Authorised by GitLab roles, which are broader than what GAOS uses them for (SEC-5).
- Validated by the version gate, project pinning (SEC-3) and `glSafeBody` (SEC-4).
- Failure: a closed fail on version, pin and frame mismatch.

**Brain Town → GAOS.** A frame is only a trigger, and GAOS re-reads the MR under the pinned id. Brain Town's own hook authentication lives outside this repo (D1).

**GAOS → GitLab CI runners (implicit new boundary).** Code that GAOS writes is executed by the product's self-hosted runners (SEC-1).

---

### SEC-1 GAOS-written code now runs on self-hosted runners, and the design inherits GitHub's disposable-VM assumption without saying so - Severity: High
- Component: §4.5 CI guard; operator statement; §8 step 6; R2
- Evidence:
  - `docs/designs/gitlab-forge.md:454-458` (statement text), `:743-748` (runbook), `:757-763` (R2).
  - `pustaka/docs/product/decision-log.html:2170`: D-105 chose GitHub Actions *because* "each run [gets] a disposable VM holding none of GAOS's secrets".
- Attack path:
  1. Untrusted MR, defect or JUnit text steers the fixer (a-13). That text comes from any Developer, and `system_output` is attacker-shaped test output, `:577-578`.
  2. The fixer writes application code to `gaos/fix-*`. The branch pipeline runs that code on whatever runners the self-hosted GitLab has.
  3. The statement only asks that CI/CD *variables* be Protected and that no runner shared with unprotected branches "holds one". It does not cover a shell executor, a mounted Docker socket, or a runner co-located with the GAOS host or its token files (`GAOS_GITLAB_*_TOKEN_FILE`, the Brain Town reader, the gateway key).
  4. On such a runner, model-written code can read host-level credentials that no Protected flag governs.

  I rated this High rather than Medium because the control that made D-105 safe (runner isolation) is absent from this design, not merely weak.
- Remediation:
  - Extend the `CIConfirmedGitLab` text and §8 step 6 to cover runner isolation: unprotected refs get only ephemeral, container- or VM-isolated runners; no shell executor; no Docker socket; no runner on the host that runs GAOS or holds its secrets.
  - Add a §10 live step that lists the runners eligible for `gaos/*` (the operator does this as a Maintainer) and records their executor.
  - Amend BR-65/BR-67 to state the residual.
- Effort: small

### SEC-2 The GitLab CI-file guard misses child-pipeline configs and some include and `ci_config_path` forms - Severity: Medium
- Component: §4.5 "CI guard on GitLab"
- Evidence: `docs/designs/gitlab-forge.md:436-453`, `:443-444` (only `file@group/project` is refused), `:445` (follows only `include: local:`).
- Attack path: a fix (or a model steered as in SEC-1) edits a YAML file that drives CI but is not in the forbidden set:
  - **Child-pipeline configs** reached through `trigger: include: local:` (or `trigger: include: artifact:`) are not followed, so a fix may rewrite a child pipeline.
  - **String- or array-form includes** (`include: 'ci/x.yml'`) are not named, so a parser that only knows the `local:` key would miss them.
  - **A remote URL in `ci_config_path`** is not named among the refusals.

  Any of these changes CI behaviour on the `gaos/*` branch, which is exactly what the CI-file ban is meant to prevent.
- Remediation:
  - Follow `trigger: include` local paths into the forbidden set.
  - Treat every include form (string, array, map) by its resolved kind.
  - Refuse any `ci_config_path` containing `@`, `:` or `://`.
  - Refuse `trigger: include: artifact:`, which generates a config that cannot be read statically.
  - Add these cases to `TestGitLabCIIncludes`.
- Effort: small

### SEC-3 Project pinning does not catch a path swap across restarts, contrary to the text - Severity: Medium
- Component: §4.3 "Project pinning"
- Evidence: `docs/designs/gitlab-forge.md:235-243`. The id is resolved "again at each start" and kept "in memory", yet `:243` claims a project renamed or transferred onto the path "is caught at the next start".
- Attack path:
  1. Someone who can transfer or rename projects in the namespace (group Maintainer or Owner) moves the original project away and puts another project at the same path.
  2. At the next start, GAOS resolves the path to the *new* id and pins it.
  3. Frames from the new project (D1 sends its `projectId`) then match. GAOS reviews it and, with a write token that can reach it, may write fix branches into it.

  Nothing is caught: the defence is claimed but does not exist across a restart.
- Remediation:
  - Persist the pinned id. One way that needs no schema change is to carry it inside the entry (`host/path#<id>`).
  - At start, refuse the entry with `repo-refused` when the resolved id differs from the stored one.
  - Make `TestGitLabProjectPin` cover the restart case.
- Effort: small

### SEC-4 Quick-action and mention neutralisation is incomplete, underspecified and never verified against a real GitLab - Severity: Medium
- Component: §4.3 `glSafeBody`; §10
- Evidence: `docs/designs/gitlab-forge.md:259-267`, `:318`, `:666-668` (BR-71), `:777-800` (no live step exercises it). `TestGitLabBodiesNoQuickActions` runs against `httptest` fakes (`:628-629`).
- Attack path: text that GAOS posts with the Reporter or Developer token's rights carries attacker-influenced content (model output from MR content).
  - **Unverified mechanism.** The design does not prove that GitLab ignores the 4-space indent or honours the `\@` escape. A fake cannot show this.
  - **Group mentions are underspecified.** "Group mentions" cannot be told apart from user mentions without a lookup, and the document does not say how.
  - **User mentions are not handled.** `@user` mentions pass through, so injected output can mass-ping users.
  - **Closing patterns are not handled.** `Closes #n` and `Fixes group/other#n` in an MR description close issues, cross-project ones included, with the merger's rights when a person merges the GAOS draft.
- Remediation:
  - Specify a uniform rule: put every `@` in inline code or a zero-width joiner, or apply `\@` to all mentions.
  - Neutralise GitLab's default closing-pattern regex in MR descriptions and commit messages.
  - Add a §10 live step: post `/approve`, `/merge`, `/close`, `@all`, a user mention and `Closes #1` through each send path to a test MR, and check that no action ran, no notification went out and nothing was closed.
- Effort: small

### SEC-5 The write token's rights are understated, and the runbook protects only `main` - Severity: Medium
- Component: §4.4 "What the tokens can do"; §8 steps 1 and 6; §10 step 4
- Evidence: `docs/designs/gitlab-forge.md:313-318`, `:719-724`, `:743-747`, `:785`.
- Attack path: if the Developer/`api` token leaks or GAOS is compromised, it can do far more than "approve MRs and push or delete unprotected branches":
  - create unprotected tags, which often start release or deploy pipelines;
  - start pipelines through the API on any unprotected ref, including with variables;
  - play manual jobs and deploy to unprotected environments;
  - read job logs and artifacts;
  - delete any unprotected human branch, including `qa-auto/*`.

  Quick-action neutralising (`:318`) limits only what GAOS's text does, not what the token can do. §10 step 4 checks only `main`.
- Remediation:
  - List these rights in §4.4.
  - Add to the runbook: protect all tags (`*`) for Maintainers, and protect environments that deploy.
  - Extend §10 step 4 so the write token gets 403 on tag creation and on a deploy job or protected environment.
  - Consider `read_api` for the review token, with a separate posting path, if Reporter-level `api` turns out not to be needed for reads.
- Effort: quick-win

### SEC-6 QA-MR classification skips review for CI files inside the automation directory - Severity: Low
- Component: §4.6 QA-MR classification
- Evidence: `docs/designs/gitlab-forge.md:488-503`, `:445-451` (the CI include set is computed only for fix writes).
- Attack path: in a monorepo the root `.gitlab-ci.yml` commonly includes `automation/.gitlab-ci.yml`. A Developer's MR that changes only that included file is a "QA MR", so no review card and no triage are planned for a pipeline change. Review is advisory, which is why this is Low, but this is the one class of change where a second look matters.
- Remediation: in `qaMR`, return false when any changed path is in the resolved CI-file set (the same resolver as `ciFiles`) at the MR's base. Add the case to `TestQAMRClassification`.
- Effort: small

### SEC-7 A Developer can override the unit verdict with a newer push pipeline on the same SHA - Severity: Low
- Component: §4.8 the poll
- Evidence: `docs/designs/gitlab-forge.md:558-567`.
- Attack path: the poll takes the *newest* `source=push` pipeline for `(sha, ref)`. A Developer can create one after a failing run, by deleting and re-pushing the branch at the same SHA, or with `git push -o ci.variable=…`. The verdict then reflects that run. `retried-after-failure` only covers retries inside one pipeline.
- Remediation:
  - Note `superseded-after-failure` when more than one push pipeline exists for the `(sha, ref)` and an earlier one failed, and surface it on the unit defect.
  - State the residual in BR-65.
- Effort: quick-win

### SEC-8 "The five fork checks refuse it" is false when `GAOS_PR_ALLOW_FORKS=1` - Severity: Low
- Component: §4.3 `pullRequest` mapping
- Evidence: `docs/designs/gitlab-forge.md:247`. Three of the five checks are conditional on `!prAllowForks()` (`dashboard/prflow.go:67,520,936`, `dashboard/bundles.go:394`). Only `prrevision.go:615` and `reviewdefect.go:231` are unconditional.
- Attack path: with the switch on, GitLab fork MRs from members are reviewed and bundled. The document tells the operator otherwise.
- Remediation: state the behaviour under `GAOS_PR_ALLOW_FORKS`, either by refusing `fork:` heads on GitLab unconditionally or by documenting the switch. Add a test for it.
- Effort: quick-win

### SEC-9 GitLab usernames stored bare in `Contact.GitHubLogin` can misroute notices - Severity: Low
- Component: §12 non-goal on `Contact.GitHubLogin`; `notify.go`
- Evidence: `docs/designs/gitlab-forge.md:827-829`.
- Attack path: a GitLab account whose username equals a GitHub contact's login gets that person's notices, or GitLab MR details go to that GitHub contact. The fix proposed in the design (a TaskMgr number) is manual.
- Remediation: store GitLab usernames with a forge prefix (`gitlab:alice`) in the same field, and match by forge. This needs no rename and no schema change.
- Effort: quick-win

### SEC-10 No cap on note or discussion pagination - Severity: Low
- Component: §4.3 limits; `issueComments` / `pullReviews`
- Evidence: `docs/designs/gitlab-forge.md:230` (caps only files and body size), `:256`.
- Attack path: anyone who can comment can grow an MR's notes without bound, and each marker check and comment read walks every page. This costs GitLab quota and poll time.
- Remediation: cap the number of note pages (for example 10). Past the cap, treat the result as "unknown" and follow today's error path.
- Effort: quick-win

### SEC-11 Credential hygiene gaps: review-token expiry and runner registration tokens - Severity: Low
- Component: §4.4 loader and egress
- Evidence:
  - `docs/designs/gitlab-forge.md:310-311` and `:773`: only the write token's expiry is logged.
  - `:321`: the egress family omits GitLab's legacy runner registration token prefix (`GR1348941…`) and `glffct-`.
- Attack path:
  - The review token expires silently and reviews stop.
  - A runner registration token that appears in a repo file or a job's output passes egress to the model provider.
- Remediation: log both tokens' expiry, and add the missing prefixes to the `credentials` class and to `TestEgressGitLabFamily`.
- Effort: quick-win

### SEC-12 The catalog writer does not enforce the catalog path now that the catalog repo is also a fix target - Severity: Low
- Component: §4.5 `FileWrite`; §4.6 catalog path
- Evidence:
  - `docs/designs/gitlab-forge.md:358-366`: `Allowed` checks the repo only.
  - `:519-523`: the path is checked in the planner only (`dashboard/automationplanner.go:459-460`).
  - `dashboard/githubwrite.go:415-427`: the repo-only guard.
- Attack path: before this design, the repo-only guard was enough because a catalog repo held no app code. In a monorepo, a planner bug or a path-check regression would let a catalog write land in application code under the catalog branch prefix, past the fix path's globs.
- Remediation: in `commitFiles`, refuse a `Kind:"catalog"` write unless every path matches `<dir>/docs/test-catalog/…` and none is in the CI set. Test it in `TestCatalogPathWithDir`.
- Effort: quick-win

Counts: Critical=0 High=1 Medium=4 Low=7
