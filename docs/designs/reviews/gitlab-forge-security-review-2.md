# gitlab-forge — security review round 2

Design: `docs/designs/gitlab-forge.md` rev 2, lens `gaos-goldfish-security`, 2026-12-04, with the isolation note of round 1.

# Security review: `docs/designs/gitlab-forge.md` (rev 2)

## What this proposes

- **Second forge.** GAOS gains a self-hosted GitLab CE as a second forge. There is exactly one configured host (`GAOS_GITLAB_HOST`). A repository entry is either GitHub `owner/repo` or GitLab `<host>/<namespace…>/<project>`. A new `repoid.go` holds the grammar, the split and the URL builder and parser. A new `forge.go` resolves a reader or writer per repo, and a forge with no token gives a nil reader or writer, as today.
- **Reviews are advisory.** A GitLab review is a note. A medium-or-worse finding opens an unresolved thread instead. GAOS never approves, resolves or merges.
- **Frames.** Brain Town frames must carry host, full path and project id. That is dependency D1. GAOS matches the frame exactly against product entries, and an incomplete frame is refused.
- **Tokens.**
  - The review token is a Reporter project token with scope `api`.
  - The write token is a Developer project token with scope `api`.
  - Both are loaded from 0600 files, with prefix checks.
  - Every GitLab text goes through the egress pass.
  - Trace paths are templated.
- **Writes.** Fix and catalog writes go through one `commitFiles`, which uses GitLab's Commits API. A branch that already exists is adopted only after an author, trailer and file-content check.
- **CI guard on GitLab:**
  - GitLab CI files are forbidden to fixes, plus the base config's local includes.
  - Non-local includes are refused.
  - The operator must make a statement that secret variables are Protected.
- **Monorepo.** A repo may be both a fix target and an automation repo, with an automation directory (`AutomationDirs`). An MR is a "QA MR" only when every changed file is in that directory. A QA MR gets no review and no unit card. Fixes never write into the directory.
- **Unit checks.** A new unit source, `gitlab-pipeline`, reads the newest branch pipeline of the MR's head commit and its JUnit report.

## How the existing system works, per this document

- Every forge call is GitHub REST.
- Writes use GitHub's blob → tree → commit → ref chain.
- A repository is exactly `owner/repo` (`ghOwnerRepo`, `defectRepo`).
- PR URLs are github.com only.
- The Brain Town reader takes `github` frames only.
- Unit checks come from GitHub Actions or Jenkins.
- The CI-secret guard parses GitHub workflows only.
- Automation repos are assumed never to be fix targets, and the catalog path sits at the repository root.

**A note on the rubric.** It says `signedIn()` accepts any cookie. That is out of date. `dashboard/auth.go:12-14,375-396` verifies a MAC, the expiry, that the account still exists and the credential fingerprint. Even so, every signed-in account is an operator (`pustaka/docs/product/open-questions.html:123`, OQ-37).

## Trust boundaries touched

| From → To | Authn | Authz | Validation | Far side fails |
|---|---|---|---|---|
| GitLab → Brain Town → GAOS frame | webhook secret at Brain Town; the GAOS consumer scope | exact entry match (§4.3) | three frame fields required; MR re-read with GAOS's token | product list unreadable → retry |
| GAOS → GitLab API (review) | `PRIVATE-TOKEN`, Reporter + `api` | GitLab role | host pinned, no redirect, TLS | nil client / transient retry |
| GAOS → GitLab API (write) | Developer + `api` | `main` protected for Maintainers; `gaos/*` unprotected | branch prefix, forbidden globs, adoption check | `errRefExists` → refusal |
| GitLab text → model gateway | — | — | egress pass (BR-32) | dispatch refused |
| operator → back office (new `AutomationDirs`, `CIConfirmedGitLab`, unit source) | signed cookie | any signed-in account | length / `..` / leading `/` | — |
| GAOS text → GitLab notes and MR descriptions | write or review token | GitLab role | **none for GitLab markup** | — |

---

### SEC-1 GitLab quick actions in GAOS-posted text: an unguarded way to act on an MR - Severity: High
- Component: `gitlab.go` `postReview`/`postComment`; `gitlabwrite.go` `createPR`/`addComment`
- Evidence:
  - The design posts notes, discussions and MR descriptions: `docs/designs/gitlab-forge.md:224-225` and `:353-355`.
  - It says the write token can approve (`:261`) and that GAOS "never approves… never merges" (`:230`).
  - R4 relies on the MR "stays a draft" (`:618-620`).
  - The existing body sanitisers strip only backticks, angle brackets, control characters and bidi marks: `dashboard/defects.go:276-284` and `dashboard/prbody.go:88-95`. No code or design text handles a line that starts with `/`.
- Attack path:
  - GitLab runs quick actions written in note bodies and in MR descriptions at creation (`/approve`, `/ready`, `/close`, `/label`, `/assign`, `/target_branch`, `/merge`, and so on). GitHub has no equivalent, so this channel is new.
  - Review and fix bodies are model output built from MR diffs, defect text and test output. A contributor can steer that input by prompt injection. If the reply contains such a line, GitLab runs it with the token's rights.
  - With the write token (Developer) that could mark a GAOS draft ready, approve an MR, close MRs or change labels. That breaks the guarantees the design gives in D-114 and R4.
- Remediation:
  - Every body GAOS sends to GitLab goes through one neutraliser. It escapes or indents every line whose first non-space character is `/`, or wraps model text in a fenced or quoted block, and also neutralises `@all` and `@group` mentions.
  - Add a test, `TestGitLabBodiesNoQuickActions`, that covers notes, discussions, MR descriptions and `addComment`.
  - State the rule in §4.3, §4.5 and BR-71.
- Effort: small

### SEC-2 The QA-MR classification is never re-checked, so the round-1 bypass (SEC-2) comes back - Severity: High
- Component: §4.6 QA-MR classification; the Brain Town event set
- Evidence:
  - Re-classification happens "on each `pr.opened` or sync" (`docs/designs/gitlab-forge.md:392`).
  - Brain Town maps only `open`/`merge`/`close` (`:70-73`), and the runbook subscribes only to `pr.opened`, `pr.merged` and `pr.closed` (`:586-589`), so no sync event is ever delivered.
  - On `pr.merged`, a QA MR "goes only to the merged-spec run" (`:388`), and it "plans no review, e2e or unit card" (`:387`).
- Attack path:
  - A project Developer opens an MR that touches only `automation/**`, so its row is `qa`.
  - They then push application or script changes to the same MR. No event arrives, so the row stays `qa`.
  - A person merges it. GAOS never reviews it and plants no unit watch.
  - This is the review-skip round 1 rated High. Dropping the branch-name test did not close it.
- Remediation:
  - Re-read `pullFiles` and reclassify (qa → review only) when `pr.merged` arrives, before routing. A merged row that falls outside the directory gets the review-MR treatment and its unit watch.
  - Alternatively, have Brain Town map `update` to a sync event, subscribe to it in §8 step 2, and test it in §10 step 6 with a push after open.
  - Add a case to `TestQAMRClassification`.
- Effort: small

### SEC-3 The adoption check cannot verify the author and checks less than the GitHub path - Severity: High
- Component: `gitlabwrite.go` `commitFiles`, adoption
- Evidence:
  - Adoption requires the commit's author to be the token's own user via `selfLogin` (`docs/designs/gitlab-forge.md:340-341`). Yet the design itself says "GitLab commits carry no username" (`:218`). GitLab commit author fields are free text the pusher sets.
  - Content is compared only for the paths in `Files` (`:343-344`). GitHub adoption compares the whole tree (`dashboard/autofixpr.go:449`).
  - R4 (`:618-620`) and §10 step 7 (`:643`) rely on this check.
- Attack path:
  - A Developer can force-push to the unprotected `gaos/fix-*` branch (§8 step 1, `:581-583`).
  - They replace it with one commit whose parent is `ParentSHA`. It has the same contents for GAOS's files, copied from the branch, plus extra changes to other paths, and a forged author and trailer.
  - On the next run (resume or retarget), GAOS adopts the branch and opens or keeps a draft MR presented as its own fix, carrying the hidden changes.
  - It is High rather than Medium because the design claims a control that cannot exist as written.
- Remediation:
  - Adopt only when the commit's full diff against `ParentSHA` (`GET /repository/compare` or `/commits/:sha/diff`) lists exactly the `Files` paths with matching content. That is the equivalent of GitHub's tree check.
  - Drop the author claim, or take it from push events (`/projects/:id/events`, which record a username).
  - Correct R4 and §10 step 7.
- Effort: small

### SEC-4 Classification ignores renames and old paths - Severity: Medium
- Component: §4.6; the `pullFiles` mapping in §4.3
- Evidence:
  - `ghFile` has only `Filename` (`dashboard/github.go:84-90`).
  - The design maps GitLab `/diffs` to it without saying which path is used (`docs/designs/gitlab-forge.md:217`).
  - The QA rule is "every changed file is under `<dir>/`" (`:386`).
- Attack path:
  - A GitLab diff carries both `old_path` and `new_path`.
  - An MR that renames application files into `automation/`, removing them from the application, passes as a QA MR if only `new_path` is checked. It then escapes review and the unit watch.
- Remediation:
  - State that a file counts as inside only when both `old_path` and `new_path` are under `<dir>/`.
  - Carry the old path in `ghFile` for both forges (GitHub `previous_filename`).
  - Add a rename case to `TestQAMRClassification`.
- Effort: quick-win

### SEC-5 The GitLab CI guard misses nested and wildcard includes, a custom CI path, and the job token - Severity: Medium
- Component: §4.5 CI guard; R2
- Evidence:
  - Only the base branch's root `.gitlab-ci.yml` and its `include: local:` paths are covered (`docs/designs/gitlab-forge.md:363-364`).
  - The secrets statement covers CI/CD variables only (`:365`).
  - `ciSecretsRiskSkipCI` returns no risk for `gitlab-ci` (`:366`).
- Attack path:
  - The guard misses three things:
    - a local include that itself includes a remote or project file, or another local file;
    - wildcard local includes;
    - a project whose CI config path is set to a non-default file.
  - So a fix can edit a file that controls the pipeline.
  - Pipelines on `gaos/*` run as the write token's bot user. Its `CI_JOB_TOKEN` carries that user's rights (for example the project's package and container registries). Protecting variables does not limit that, and fix code that the model steered runs in those jobs.
- Remediation:
  - Read `ci_config_path` from `GET /projects/:id`, and refuse when it is non-default or outside the project.
  - Follow local includes recursively, with a cap, and refuse wildcard includes.
  - Extend the `CIConfirmedGitLab` statement to the job-token scope and registry rights, or adopt OQ-40 (fork) for GitLab.
  - Add a test for each case.
- Effort: small

### SEC-6 The frame identity (D1) is only as trustworthy as Brain Town's binding, which D1 does not require - Severity: Medium
- Component: the Brain Town edge (§4.3); dependency D1
- Evidence:
  - `gitlab.host` comes from the `X-Gitlab-Instance` header (`docs/designs/gitlab-forge.md:570-572`).
  - The project-id check compares the frame's id with the MR read back (`:216`), but the expected id is never stored on the product.
  - The matching is by path only (`:237-241`).
  - GAOS does re-read the MR and re-verifies merges (`dashboard/prflow.go:491-496`).
  - Brain Town is outside this repository, so its binding is unverifiable here.
- Attack path:
  - Whoever holds the webhook secret of any GitLab integration on the shared Brain Town can send a frame naming another group's configured project.
  - The header, path and project id are all sender-supplied unless Brain Town binds them to the integration's namespace.
  - Content stays authentic, because GAOS re-reads with its own token. The forger still controls which MRs get model-cost reviews and notes, and which merge events are replayed.
- Remediation:
  - D1 must state that Brain Town derives host and path from the integration's configured instance and namespace, and refuses a hook whose project is outside it.
  - GAOS should store the expected project id with the entry (runbook step 4) and compare against that, not against the frame.
- Effort: small

### SEC-7 The association mapping for access levels below 30 is unspecified - Severity: Low
- Component: §4.3 `AuthorAssociation`
- Evidence:
  - The design maps ≥40 → OWNER, ≥30 → MEMBER and 404 → NONE (`docs/designs/gitlab-forge.md:216`). Guest, Reporter and minimal access are left unmapped.
  - `prAssociationOK` accepts `COLLABORATOR` as well as `""` (`dashboard/prflow.go:442-447`).
- Attack path: an implementer who maps Reporter to `COLLABORATOR` lets low-privilege authors through the "stranger" gate.
- Remediation:
  - State that any level below 30, and any member whose `state` is not `active`, maps to `NONE`.
  - Add both cases to `TestGitLabAssociationNeverEmpty`.
- Effort: quick-win

### SEC-8 `AutomationDirs` is a new back-office write surface with loose validation - Severity: Low
- Component: §4.6 configuration; §4.9
- Evidence:
  - The validation allows any characters apart from `..`, a leading `/` and length over 64 (`docs/designs/gitlab-forge.md:370-373`).
  - §4.9 says the change "adds no new back-office write surface" (`:469-470`), yet `AutomationDirs` and `CIConfirmedGitLab` are new fields on `POST /products/{id}/autofix` (`dashboard/main.go:672`).
  - Every signed-in account may change them (OQ-37).
- Attack path:
  - A careless or compromised operator account can set the directory to an application directory such as `server`, or to a value with glob metacharacters such as `*`. Every application MR then becomes a QA MR with no review, or the forbidden glob behaves differently from the prefix test.
- Remediation:
  - Restrict the value to segments of `[a-z0-9_-]`.
  - Record the change as an audited event.
  - Correct the sentence in §4.9.
- Effort: quick-win

### SEC-9 Token-loader and TLS details are loose - Severity: Low
- Component: §4.4
- Evidence: "The two files must differ" (`docs/designs/gitlab-forge.md:258`); "verifies TLS" (`:259`).
- Attack path:
  - Two different file paths can hold the same token, which silently gives the review path write rights.
  - A self-hosted CE with a private CA invites an insecure-skip setting at deploy time.
- Remediation:
  - Compare the trimmed token values, not the paths.
  - Name a CA-bundle variable, and state that TLS verification cannot be turned off.
- Effort: quick-win

### SEC-10 Unit results can be flipped by retrying or cancelling the job - Severity: Low
- Component: §4.8 poll
- Evidence: the poll uses `include_retried=false`, and `canceled` maps to inconclusive (`docs/designs/gitlab-forge.md:442-451`).
- Attack path: a Developer retries a failing job until it passes, or cancels it. The defect then never forms.
- Remediation: use `include_retried=true` and treat any failed attempt of `CheckName` in the chosen pipeline as failed, or at least record that it was retried.
- Effort: quick-win

Counts: Critical=0 High=3 Medium=3 Low=4
