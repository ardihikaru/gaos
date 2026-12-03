# gitlab-forge — security review round 1

Design: `docs/designs/gitlab-forge.md` rev 1. Lens `gaos-goldfish-security`, run 2026-12-04, with the isolation note of `gitlab-forge-review-1.md`.

# Security review: GitLab as a second forge (`docs/designs/gitlab-forge.md`, rev 1)

## Paraphrase

### What this proposes

GAOS's PR agents (reviewer, unit-test watcher, triager, fixer, test planner, automation planner and the e2e cards) are extended to work on a self-hosted GitLab monorepo.

- **Repo identity.** A repo entry becomes either `owner/repo` (GitHub) or `<host>/<namespace…>/<project>` (GitLab). The host must be listed in `GAOS_GITLAB_HOSTS`.
- **Routing.** A `forgeRouter` sends each call to the GitHub client or to the GitLab client for that host.
- **GitLab client.** A new client handles reads and reviews:
  - A "request changes" review becomes a resolvable discussion.
  - Fork MRs are refused.
  - The author's association is read from the project's member list.
- **Brain Town frames.** A GitLab frame carries only the top group and the project name. GAOS rebuilds the full repo entry by matching those against the configured entries.
- **Tokens.** Each host has two project access tokens: review (Reporter, scope `api`) and write (Developer, scope `api`).
- **Writes.** All writes go through `commitFiles`, which uses the Commits API on GitLab.
- **Monorepo.** A repo can be both the fix target and the automation repo, with an automation directory:
  - Fixes may not write into that directory.
  - MRs are classified as "QA MRs" by branch prefix or by every changed file being inside that directory.
  - The catalog path gets the directory prefix.
- **Unit results.** A new unit source, `gitlab-pipeline`, reads the job result and JUnit failures. It looks for a pipeline on the merge SHA first, then on the MR's last head SHA.
- **Out of scope.** The revision loop stays off for GitLab.
- **Delivery.** Five PRs, v0.76.0 to v0.80.0.

### How the existing system works, per this document

- Every forge call is GitHub REST, and every write is a blob → tree → commit → ref chain.
- Repos are exactly `owner/repo`, and PR links are github.com only.
- The Brain Town reader takes `github` frames only.
- Unit checks know GitHub Actions and Jenkins.
- The CI-secret guard parses GitHub workflow YAML only.
- Four checks switch review fixes, the revision loop and unit checks off for a repo that is both target and automation repo.
- Flows depend on narrow interfaces, and two concrete holders become interfaces.

## Trust boundaries touched

| From → To | Authenticates | Authorises | Validates | If the far side fails |
|---|---|---|---|---|
| Brain Town → GAOS consumer (GitLab frames) | consumer token | consumer scope `kinds` | **only (top group, last segment)**, design:151-154 | skipped `not-owned`/`ambiguous` |
| GAOS → GitLab (review) | `PRIVATE-TOKEN`, Reporter `api` | GitLab project membership | redirects off, TLS, host lock (design:173) | `errNoForge` (design:114) |
| GAOS → GitLab (write) | Developer `api` token | protected-branch settings (operator runbook) | prefix check on `deleteRef` only (design:200) | `errRefExists` / refusal |
| operator browser → back office (new `Master.Repos` field) | signed session cookie (`dashboard/auth.go:375-395`, HMAC-verified, so the rubric's "checks nothing" is outdated) | `autoFixAdmin` (`handlers_autofix.go:18`) | not specified | — |
| GitLab content → model provider (files, notes, JUnit `system_output`) | — | — | egress pass, BR-32 (`brd.html:1285`) | dispatch refused |

## Findings

### SEC-1 Brain Town frames are matched by (top group, project name), so a sibling project's MR events act on the wrong MR - Severity: High
- **Component:** Brain Town edge, `braintown_consumer.go`, §4.3
- **Evidence:**
  - `docs/designs/gitlab-forge.md:52-54`: a frame carries the top group and the last segment only, with no host and no full path.
  - `:149-154`: matching ignores the middle segments.
  - `:307`: the runbook sets up the Brain Town integration "for the group".
  - `:326-328`: R4 calls carrying the host and full path "not required".
- **Attack path:**
  1. A Developer in any other project of the same top group, in any subgroup, creates a project with the same last segment (for example `group/other/app` next to `group/sub/app`).
  2. Its MR events arrive as frames that match the configured entry exactly once.
  3. GAOS calls the configured project with that frame's `iid`. The review, e2e, unit and test-planner cards then run against an unrelated MR !N of the real project.
  4. The same Developer can fire `pr.merged` for an MR they never touched, which plans unit watches and test plans, spends model budget and posts reviews or notes on the wrong MR.

  The same happens across GitLab hosts that share a group name.
- **Remediation:**
  - Make the full `path_with_namespace` (or `project_id`) and the host a required field of the GitLab frame. This means changing R4 from "not required" to a dependency.
  - Until then, after the `pullRequest` read, require the MR's `project_id`/`web_url` and its head SHA (or the source branch) to equal the frame's. Refuse on any mismatch.
  - Use a per-project webhook, not a group integration.
- **Effort:** small (GAOS check) / structural (Brain Town field)

### SEC-2 QA-MR classification by branch prefix lets any Developer skip review and unit cards for application code - Severity: High
- **Component:** monorepo, `prFlow.handle`, §4.6
- **Evidence:** `docs/designs/gitlab-forge.md:219-224`. An MR is a QA MR when its head ref starts with `qa-auto/` **or** `gaos/catalog-`, **or** when every file is under `<dir>/`. `:305` leaves both prefixes unprotected. `:222-223`: the kind is fixed at first upsert.
- **Attack path:**
  1. Any project Developer names a branch `qa-auto/x` (or `gaos/catalog-x`) that changes application code.
  2. No review card is planned, so no resolvable "request changes" thread is posted. That thread is the merge blocker this design relies on (`:143-144`).
  3. No unit card is planned either.
  4. The merge is routed only to the merged-spec run. Unreviewed automation or application code may then run under the QA tool.
  5. Because the kind is fixed at first upsert, a later push of application files to the same branch stays `qa` permanently.
- **Remediation:**
  - Classify as QA only when every changed file is under `<dir>/`. A branch prefix may be a necessary condition, never a sufficient one.
  - Re-evaluate on each `pr.opened` or sync, and reclassify to the review kind when an out-of-directory file appears. Never the reverse.
  - Add a §10 check: an MR on `qa-auto/x` that touches an application file gets a review card.
- **Effort:** small

### SEC-3 Built-in forbidden globs do not cover GitLab CI configuration, so a fix may rewrite the pipeline - Severity: High
- **Component:** auto-fix path guard, §4.5 and §4.6
- **Evidence:**
  - `dashboard/autofixglob.go:9-13` forbids `.github/**` but not `.gitlab-ci.yml`, `.gitlab/**`, or files pulled in by `include: local`.
  - `docs/designs/gitlab-forge.md:216-218` adds only `<dir>/**`.
  - `:202-207` treats the CI guard as a read-only check of `.gitlab-ci.yml`.
- **Attack path:**
  1. Fix content is model-generated from defect and repo text, which is attacker-influenced through MR notes, test output and code.
  2. A fix commit to `gaos/fix-*` that edits `.gitlab-ci.yml` or a locally included CI file runs a pipeline on an unprotected branch.
  3. That pipeline holds every non-protected CI/CD variable, the `CI_JOB_TOKEN` and runner access. This is code execution in CI, authored by the write token, with no human merge.
- **Remediation:**
  - Add `.gitlab-ci.yml`, `**/.gitlab-ci.yml`, `.gitlab/**` and every path named by a `include: local:` in the base branch's CI file to the built-in forbidden list for GitLab targets.
  - Have `validateAutoFix` refuse an `AllowedGlobs` entry that matches them, as is planned for `<dir>`.
  - Test it in PR 4.
- **Effort:** quick-win

### SEC-4 The Developer write token can merge and approve; "never merges/approves" is instructional and the runbook does not pin merge rights - Severity: High
- **Component:** GitLab write token, §4.4 and §8
- **Evidence:**
  - `docs/designs/gitlab-forge.md:166-169`: Developer, scope `api`. Only "protected" is stated as the safeguard.
  - `:304-306`: the runbook says "`main` protected" but does not say who may *merge* into it.
  - `:72`, `:147`: "GAOS never calls `approve`" is a code convention, not a token limit.
- **Attack path:**
  - Anyone who obtains the write token file, or a code path that calls the wrong endpoint, can approve MRs. Approval is available to Developers on CE.
  - If `main`'s "Allowed to merge" includes Developers (a common setting, and the product merges by push), that holder can also merge GAOS's own fix MR into `main` and bypass every review.
  - The token can also delete or push to any unprotected branch: the prefix rule at `:200-201` binds GAOS's code, not the token.
- **Remediation:**
  - State in §8 that `main` has "Allowed to merge: Maintainers" and "Allowed to push: Maintainers / no one".
  - Add a §10 step that proves the write token gets 403 on merge to `main`.
  - Disable MR approval for Developers where the edition allows it.
  - Record that the review token, which also has scope `api`, can create issues, notes and discussions on any MR of the project.
- **Effort:** quick-win

### SEC-5 The GitLab CI guard rests on an unverifiable operator statement and a partial variable listing - Severity: Medium
- **Component:** CI guard, §4.5 and R3
- **Evidence:**
  - `docs/designs/gitlab-forge.md:202-207` and `:324-325`: `CIConfirmed` is a statement.
  - The `$VARIABLES` listing reads `.gitlab-ci.yml` only. It misses `include:` (local, project, remote, template) files and the implicit `CI_JOB_TOKEN`.
  - OQ-40 (`pustaka/docs/product/open-questions.html:126`, "fork instead of same-repo branch") is still open and not cited.
- **Attack path:** A secret that is Masked but not Protected, or one defined in an included file, reaches every pipeline that a `gaos/fix-*` push starts. GAOS cannot detect this, and the settings page under-reports.
- **Remediation:**
  - Resolve the includes when listing variables, or refuse a `.gitlab-ci.yml` that has an include the guard cannot read.
  - Cite OQ-40 and say how GitLab changes its answer.
  - Consider committing GitLab fix writes with `[skip ci]` until a human pushes. Today's GitHub `ciSecretsRiskSkipCI` (`dashboard/autofixcheck.go:700-713`) has a GitLab analogue.
- **Effort:** small

### SEC-6 The author-association lookup's failure mode is unspecified, and the gate treats "" as allowed - Severity: Medium
- **Component:** `pullRequest` mapping, §4.3
- **Evidence:**
  - `docs/designs/gitlab-forge.md:129`: ≥40 OWNER, ≥30 MEMBER, else NONE.
  - `dashboard/prflow.go:442-447`: `prAssociationOK` accepts `""`.
- **Attack path:** If the `members/all` call errors (5xx, rate limit, or a 403 after the token loses rights) and the client leaves `AuthorAssociation` empty, a non-member's MR passes the gate and opens cards. On an internal or public project, any instance user can reach this through a same-project branch, if they have one, or through a membership that has expired.
- **Remediation:**
  - Specify that only a 404 maps to NONE.
  - Any other error returns a transient error, so the flow retries rather than passing the event.
  - Never return `""` from the GitLab client, and add a unit test for both cases.
- **Effort:** quick-win

### SEC-7 Egress and loader recognise only `glpat-`; other GitLab secrets and a customised prefix pass - Severity: Medium
- **Component:** `egress.go` (BR-32), token loader, §4.4 and §4.8
- **Evidence:**
  - `docs/designs/gitlab-forge.md:171-172` and `:176`: only `glpat-` is detected or accepted.
  - `dashboard/egress.go:360-368` lists the current detectors.
  - `:247` brings JUnit `system_output`, which is new CI output, into the model context.
- **Attack path:**
  - CI output, MR notes or repo files can carry other GitLab credentials. Examples: a CI job token (`glcbt-`), runner (`glrt-`), deploy (`gldt-`), trigger (`glptt-`), feed (`glft-`), OAuth app (`gloas-`), or a PAT under an administrator-customised instance prefix. These reach the model provider and are stored per BR-41 (`brd.html:1302`).
  - GitLab masks variables in job logs, not inside JUnit artifacts.
  - A customised PAT prefix also makes the loader refuse a valid token.
- **Remediation:**
  - Add a detector for the GitLab family (`\bgl(?:pat|dt|ptt|rt|cbt|ft|oas|imt|agent|soat)-[A-Za-z0-9_\-]{20,}`).
  - Support a per-host configured prefix in both the loader and the detector.
  - State that `system_output` passes the egress pass before it enters a context slice.
- **Effort:** quick-win

### SEC-8 The new `Master.Repos` back-office field has no specified gate, validation or audit event - Severity: Medium
- **Component:** back-office surface, §5 and §7
- **Evidence:**
  - `docs/designs/gitlab-forge.md:266`: "new back-office field … (admins in `GAOS_AUTOFIX_ADMINS`)".
  - `:292`: "the product page template for `Repos`".
  - Today `Repos` has no write route (only seeded; `handlers_bo.go:370,389` only read it).
  - BR-05 (`brd.html:1230`) closes the event catalog.
  - OQ-37 on back-office roles is open (`open-questions.html:123`).
- **Attack path:** This widens the back-office write surface.
  - `Repos` decides which project the review token posts on and which frames a product owns (SEC-1).
  - An admin session that is hijacked or cross-site posted, or a careless edit, can re-point a product, or duplicate an entry so every frame is skipped as `ambiguous` (a quiet DoS).
  - Without an event, the change leaves no trace.
- **Remediation:** Specify that the route:
  - is a POST behind the gate's `crossOriginOK` (`auth.go:643`) and `autoFixAdmin`;
  - validates every line with `parseRepo`;
  - refuses an entry that another product already claims;
  - records the change as a named, existing event type, or as a declared BR-05 schema change.
- **Effort:** small

### SEC-9 URL encoding of branch, file path and SHA in GitLab routes is unspecified - Severity: Low
- **Component:** GitLab client, §4.3 and §4.5
- **Evidence:** `docs/designs/gitlab-forge.md:124` encodes only the project id. `:134-135` and `:200` take `:b` and `:path` from MR data, model output or the frame.
- **Attack path:** A branch or file path containing `/`, `?`, `#` or `%`, which come from a Developer-named branch or a model-produced path, can change which API route is hit. For example, `deleteRef` on a `gaos/fix-…` name crafted to address another resource, or a `files/` read outside the intended path.
- **Remediation:**
  - Require `url.PathEscape` on every path parameter, including `/` as `%2F`.
  - Validate branch names with git's ref rules before any call.
  - Test with hostile names.
- **Effort:** quick-win

### SEC-10 The token-variable slug can collide between hosts - Severity: Low
- **Component:** token naming, §4.4
- **Evidence:** `docs/designs/gitlab-forge.md:163-164`: `.` and `-` both become `_`.
- **Attack path:** `a-b.c` and `a.b-c` read the same token file, so one host's `PRIVATE-TOKEN` is sent to the other host.
- **Remediation:** Refuse start-up when two listed hosts produce the same slug.
- **Effort:** quick-win

### SEC-11 Foreign commits on a GAOS branch become indistinguishable from GAOS's own (R1) - Severity: Low
- **Component:** revision write / adoption, §4.5 and §9
- **Evidence:** `docs/designs/gitlab-forge.md:194-196`, `:319-321`. `gaos/*` is unprotected (`:305`).
- **Attack path:** Any Developer can push to `gaos/fix-*`. The draft MR is labelled as GAOS's, so reviewers may trust content that GAOS never wrote.
- **Remediation:**
  - Before any write or adoption, verify that every commit on the branch since `ParentSHA` was authored by the write token's bot user.
  - Otherwise refuse, and label the MR as tampered.
- **Effort:** small

### SEC-12 The published docs page may expose the private GitLab host - Severity: Low
- **Component:** `pustaka/docs/integrations/gitlab.html` (new), §6 and §7
- **Evidence:** `docs/designs/gitlab-forge.md:275`, `:283`. D-085 treats an operator's domain as a private string.
- **Attack path:** The published site already exposes topology. Naming the self-hosted host, group or token variable slug adds to it.
- **Remediation:** State that the page uses placeholder hosts only, and add a check for that.
- **Effort:** quick-win

Counts: Critical=0 High=4 Medium=4 Low=4
