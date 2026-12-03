# gitlab-forge — review round 1 (general lenses)

Design: `docs/designs/gitlab-forge.md` rev 1. Four zero-context lenses, run 2026-12-04.

**Isolation note.** The `gaos-goldfish-*` agents could not be started as typed subagents in the authoring session (the session ran from another repository, and a headless run in this repository failed to authenticate). Each lens ran instead as a general-purpose subagent that read the lens body from a copy of `.claude/agents/gaos-goldfish-<lens>.md` and was told to ignore everything else in its context. `omitClaudeMd` therefore did not apply; the reviewers received the other repository's project instructions, which do not mention this design. No canary probe was run for this round. Round 2 runs from a GAOS session with the typed agents and the probe.

---

## Lens: gaos-goldfish-comprehension

## Review: `docs/designs/gitlab-forge.md` (comprehension lens)

### What this proposes

1. **Repo identity (D-113, §4.1).** A new `repoid.go` lets a repo entry be either GitHub `owner/repo` (unchanged) or GitLab `<host>/<namespace…>/<project>`, where the host must be listed in `GAOS_GITLAB_HOSTS`. Every caller splits at the last `/`, so keys and card IDs for GitHub stay the same. All 45 `ghOwnerRepo` call sites, the defect regex, the target-repo validators, the PR URL builders and `parseGitHubPRURL` move to the new helpers.
2. **A forge router (D-114, §4.2).** One `forgeRouter` implements every narrow client interface the flows already use and sends each call to the GitHub client or the right GitLab client by host. Two holders that are concrete types today become interfaces. The `gh*` data types and `ghError` stay, so consumers do not change.
3. **GitLab reads and reviews (§4.3).** A REST v4 client maps each GAOS operation to a GitLab endpoint. "Request changes" becomes a resolvable discussion, which only blocks a merge when "All threads must be resolved" is on. GAOS never approves. Brain Town's GitLab frames carry only the top group and the project name, so GAOS rebuilds the full repo from the products' configured entries and skips the frame if there is no match or more than one. A GitLab `pr.reviewed` (an approval) is refused.
4. **Tokens (§4.4).** Each GitLab host gets a review token (Reporter, `api`) and a write token (Developer, `api`), both `glpat-` project access tokens with the same file rules as GitHub's. The client follows no redirects and shows the token expiry. The egress screen gains a GitLab credential detector, and the traffic page gains two platforms.
5. **Writes (D-115, §4.5).** One high-level `commitFiles` replaces the GitHub blob/tree/ref chain. On GitLab it is an atomic `POST /repository/commits`; existing branches are adopted by trailer, parent and compare; the revision fast-forward reads the branch head first. MR create, label, close and delete-branch are mapped. The CI-secret guard on GitLab becomes structural: no write to a protected branch, plus the operator's statement that every secret is a Protected variable.
6. **Monorepo (D-116, §4.6).** A repo can be both the fix target and the automation repo, with an automation directory (`AutomationDirs`). Fixes are barred from writing into that directory. A spec or catalog MR is recognised up front (by branch prefix or because every changed file is in the directory), stored as kind `qa`, gets no review card, and its merge goes only to the merged-spec run. The catalog path gains the directory as a prefix.
7. **E2E (§4.7).** The e2e kind code does not change. Spec MRs on GitLab wait on a change to the QA tool.
8. **Unit source `gitlab-pipeline` (D-117, §4.8).** The poller finds the pipeline on the merge SHA, and if there is none, on the MR's last head SHA. It finds the job by name and turns the JUnit test report into annotations.
9. **Settings, phases and rollout (§5–§10).** Five PRs, v0.76 to v0.80. Phase 1 is a refactor with no behaviour change. Then GitLab reads, the monorepo, writes, and the unit source. A runbook, risks R1–R6 and live verification steps close the document.

### How the existing system works, per this document

- Every outbound call is GitHub REST from `https://api.github.com`, and every write goes through the git-object API.
- A repo is exactly `owner/repo`. PR links and the PR URL parser are github.com only.
- The Brain Town consumer keeps only `github` frames.
- Unit results come from GitHub Actions or Jenkins (D-106).
- The CI-secret guard parses GitHub workflow YAML only.
- Four checks switch fixes, revisions and unit checks off for a repo that is both a fix target and an automation repo.
- The catalog path is hard-coded at the repo root.
- The flows already depend on narrow interfaces, except `defectFixer.gh` and `fixPRPoller.gh`.
- The kind of a PR row is fixed when it is first written.

I checked about 50 of the `file:line` anchors and nearly all of them match: `github.go:129,201`, 45 non-test `ghOwnerRepo` calls, `defects.go:72`, `pullrequests.go:83,395-397`, `braintown_consumer.go:182,534,549,679,685`, `model.go:386,472-481`, the four automation-repo checks, the `automationplanner.go` lines, the interface lines, `autofixpr.go:116,364,437`, `fixprpoll.go:49,110,147`, `main.go:407,410,422,509`, and the six URL sites. The exceptions are listed below.

---

### errNoForge is not handled the way the nil client is - Severity: Major
- Affected scope: §4.2, second paragraph ("answers `errNoForge`, which every caller already treats like today's 'token not configured' nil client"); §6 PR 1 ("No behaviour change").
- Finding: Today callers do not handle an error for a missing token. They check for a nil client before making any call. There are about 25 such checks, for example `prflow.go:776` (`f.gh == nil`), `fixprpoll.go:187`, `prrevision.go:757,946,1002`, `handlers_prs.go:186` (`s.fixWriter == nil`), `handlers_autofix.go:220` (`s.codeSrc == nil`) and `notify.go:106` (`n.gh == nil`, which is not in the router list at all). If the router is always non-nil, every one of those guards passes. Flows that are skipped today would then run and fail at the first call, possibly after they have already written cards or rows. That is a behaviour change on a GitHub instance with no token, which contradicts PR 1's "no behaviour change". The document also does not say whether `newForgeRouter` returns nil when no forge is configured for a role.
- Recommendation: State exactly when the router (or each role, read or write) is nil, and how a per-repo "no token for this forge" is surfaced before a flow plans work. List the nil-check sites that change, or give the rule that keeps them right, and include `notify.go`'s `n.gh`.

### Head/Base repo names for a non-fork MR are not specified - Severity: Major
- Affected scope: §4.3 table, `pullRequest` row.
- Finding: Only the fork case is defined (`Head.Repo.FullName = "fork:<id>"`). The fork checks compare `Head.Repo.FullName` with `Base.Repo.FullName`. `prflow.go:520,936` refuse when head is non-empty and differs from base. `prrevision.go:615` (cited as `:617`, which is the draft check) refuses when head is empty or differs. Nothing says what `Head.Repo.FullName` and `Base.Repo.FullName` hold for an ordinary same-project MR. One implementer may fill head with the path and leave base empty, so every MR is refused as a fork. Another may leave both empty, so the revision check at :615 refuses everything.
- Recommendation: Define both fields for the non-fork case, for example both set to the full repo entry. Correct the anchor to `prrevision.go:615`.

### A GitLab login stored as `<host>:<username>` will never match the MR author - Severity: Major
- Affected scope: §12, fourth bullet, against §4.3 (`User.Login = author.username`).
- Finding: The contact book matches by `strings.EqualFold(c.GitHubLogin, login)` (`contacts.go:256`, also `resolveDestination` at `:306`). §4.3 sets the author login to the bare `username`, while §12 says a GitLab contact is stored as `<host>:<username>`. These two never match, so notifications to GitLab authors would never resolve. Nothing says who writes the prefixed form: the contact form at `handlers_bo.go:1136-1141`, `contacts.go` and `contacts_view.go` are not in the change list in §7. The two sections contradict each other.
- Recommendation: Pick one form. Either `User.Login` becomes `<host>:<username>` for GitLab, or contacts store the bare name. Name the code that produces and compares it, and add those files to §7.

### QA-MR classification when the file list cannot be read - Severity: Major
- Affected scope: §4.6, "QA-MR classification" bullet.
- Finding: One way an MR becomes a QA MR is that "every changed file is under `<dir>/`", and the kind "must be right the first time". The document does not say what happens if the file read fails, is refused (`overflow`, `"1000+"` in §4.3, the 300-file cap), or the token is missing. It also does not say whether `prFlow.handle` already reads the files at that point or whether this adds a read before every PR event. Two implementers would pick different defaults, review it or mark it QA, and the row kind can never be corrected afterwards.
- Recommendation: Say where the file list comes from at `prflow.go:474`, and what the outcome is when it is incomplete or unreadable. For example: retry, or classify as not QA and record a reason. Also say whether this applies to GitHub repos that have a directory.

### The unit poller has no head SHA to fall back to - Severity: Major
- Affected scope: §4.8, second bullet.
- Finding: The fallback reads "the MR's last head SHA". `UnitWatch` (`unitchecks.go:69-84`) stores only the merge `SHA` and `PR`. Nothing says whether the head SHA is read from the MR on each poll or stored when the watch is planted. Storing it would be a schema change that is not listed. The document also does not mention what changes when the head's branch pipeline is used: it tested the branch before the merge, not the merged result. That trade-off is not listed under §9.
- Recommendation: Name the source of the head SHA: a field on `UnitWatch` (with its schema impact) or a `pullRequest` read per poll. Add the "tested the pre-merge head, not the merge result" residue to §9.

### One `CIConfirmed` box would mean two different things - Severity: Major
- Affected scope: §4.5, "CI guard on GitLab"; §5.
- Finding: `CIConfirmed` is one boolean today (`autofix.go:152`, `handlers_autofix.go:95`), and the operator ticks it against a GitHub-workflow statement. For GitLab the document reuses it to mean "every secret is a Protected CI/CD variable". The document does not say:
  - how the form wording changes per forge,
  - whether a product with GitHub and GitLab targets needs both statements,
  - whether a confirmation saved before this change counts for a GitLab target.
  It also says "the settings page lists the `$VARIABLES`…" without naming the page or handler.
- Recommendation: Give the statement text for each forge. Say whether `CIConfirmed` is split or re-confirmed when a GitLab target is added. Name the page that lists the variables, and add it to §7.

### The runbook order does not follow the phases - Severity: Nit
- Affected scope: §8, steps 4–5, against §6.
- Finding: Step 4 sets the automation directory, auto-fix targets and `gitlab-pipeline`. Those only exist after PR 3, PR 4 and PR 5. Step 5 says to assign agents "as each PR lands", but steps 1–4 read as a single setup. Between PR 2 and PR 3, spec MRs on the monorepo would be reviewed as ordinary MRs (the problem §1 describes).
- Recommendation: Tag each runbook step with the PR it needs. State the expected behaviour on the monorepo between PR 2 and PR 3.

### The webhook events in the runbook are inconsistent - Severity: Nit
- Affected scope: §8 step 2, against A1 and §4.8.
- Finding: Step 2 enables "Merge request + Pipeline events". A1 also depends on Note Hooks, which are not listed. Pipeline events are not used anywhere, because §4.8 polls. "The three PR types" is not defined.
- Recommendation: List the exact hooks and the three event types (presumably `pr.opened`/`pr.merged`/`pr.closed`), and say why Pipeline events are needed, or drop them.

### Project-specific terms are used without definition or link - Severity: Nit
- Affected scope: §1, §4.3, §4.4, §4.6, §4.7, §8.
- Finding: These are used with no definition or link: Brain Town and its "frames" and "town events"; the QA tool (and "the QA tool uses the same scheme", which cannot be checked from this repo); "first/second instance"; "card"; "e2e card run/create mode"; "merged-spec run"; "the integrations chip"; "adoption"; `GAOS_API_QA_PRODUCTS` and `GAOS_API_AUTORUN_PRODUCTS`; "the docs say so" (§4.3, which docs?). The A1/A2 citations point into the brain-town repo, so this repo cannot verify them, and §10 checks only A2–A5, not A1's Note and approval mapping.
- Recommendation: Add a short glossary or links, for example `pustaka/docs/integrations/brain-town.html`, `brain-town-consumer.html` and `pr-agents.html`. Add a §10 step that checks A1's note and approval events.

### The type alias direction is ambiguous - Severity: Nit
- Affected scope: §4.2, last sentence.
- Finding: "stays `*ghError{Status}` (renamed `forgeError` with a type alias)" can be read either way: which name is the type and which is the alias?
- Recommendation: Write it out, for example `type forgeError struct{…}; type ghError = forgeError`.

### Repo entry and host grammar are incomplete - Severity: Nit
- Affected scope: §4.1 GitLab entries, §4.4 `<SLUG>`.
- Finding: The host grammar is not defined: is a port allowed (`host:8443`), and how does `:` map in `<SLUG>`? The document also does not say what happens to stored GitLab entries, rows and cards when a host is later removed from `GAOS_GITLAB_HOSTS`, since `parseRepo` would then refuse them.
- Recommendation: Define the host syntax and the behaviour for an entry whose host is no longer listed.

### PR 1 claims no behaviour change while also normalising input - Severity: Nit
- Affected scope: §6 PR 1, against §4.1 ("`github.com/o/r` given in a form is normalised to `o/r`").
- Finding: Normalising form input is new behaviour, and it is shipped in a PR declared as a pure refactor.
- Recommendation: Move the normalisation to PR 2, or list it as the one intended change in PR 1.

### The docs list in §7 is incomplete - Severity: Nit
- Affected scope: §7, "Registers".
- Finding: `traffic.go` gains platforms, but `integrations/traffic.html` is not listed. §4.3 says the consumer docs describe `BRAIN_TOWN_CONSUMER_KINDS`, but `integrations/brain-town-consumer.html` is not listed. The contacts files are missing, as noted in the contact-login finding above.
- Recommendation: Add the pages and files.

### The BRD position on forge connectors is not addressed - Severity: Nit
- Affected scope: §1 / §11.
- Finding: `brd.html` (submodule options, row "(E) Connector pack — issue trackers, forges…") says a forge connector is "better as sponsored custom development… than as a licensed product". This design adds a second forge to the core and does not say how it relates to that position.
- Recommendation: Add one sentence placing GitLab support in relation to option (E), or cite the decision that settles it.

### The Brain Town lookup ignores separate automation repos - Severity: Nit
- Affected scope: §4.3, "The Brain Town edge".
- Finding: The match uses only `Repos` and `AutoFix.TargetRepos`. A separate GitLab automation repo (one not in `TargetRepos`) would always be skipped as `not-owned`. That may be intended, but the document does not say so.
- Recommendation: State whether `AutomationRepos` entries are included.

Sections that read clearly with no findings: §2 assumptions A2–A5, §4.5 write mechanics, §9 risks, §11 alternatives.

Counts: B=0 M=6 N=9

---

## Lens: gaos-goldfish-zoom-out

## Zoom-out review: GitLab as a second forge (`docs/designs/gitlab-forge.md`, rev 1)

**What is solid.** The design leans on code that already exists. The flows already go through narrow interfaces (`prreview.go:258-319`, `reviewdefect.go:253,398`, `defecttriage.go:205`, `automationplanner.go:507`, `bundles.go:269`, `handlers_prs.go:17`). Splitting a repo at the last `/` keeps GitHub keys byte-identical. Running PR 1 as a GitHub-only refactor is the right order. The three rejected alternatives in §11 are fair. The IDs D-113…D-117 and BR-70…BR-73 are unused: the decision log ends at D-112 and the BRD at BR-69.

### A router that is never nil breaks the "not configured" gates - Severity: Blocker
- Affected scope: §4.2 ("A repo whose forge has no token answers `errNoForge`, which every caller already treats like today's 'token not configured' nil client"); §6 PR 1 "No behaviour change".
- Simplicity rationale: The premise is wrong. Callers decide on a nil holder, not on an error. There are about 30 such checks outside tests, for example:
  - `prflow.go:491,507,541,544,776,927`: review, e2e and template cards are planned only when `f.gh != nil`.
  - `prflow.go:427`: "nil: the fork check is skipped".
  - `notify.go:106,263`, `unitpoll.go:48,407`, `prreview.go:403`, `fixprpoll.go:141,187`, `autofixpr.go:175,241,469,513,654`, `prrevision.go:757,946,1002`, `automationplanner.go:214,237`, `bundles.go:295`.

  The wiring at `main.go:406-424,509-518` also sets `srv.ghState` and `srv.writeTokenKind` only when a client exists. If one `newForgeRouter(...)` is always handed in, every nil check passes. A GitLab-only instance, or a GitHub instance without a token, then plans cards that fail at the first call instead of being skipped. That is a behaviour change in the PR that promises none.
- Recommendation: Keep the nil semantics.
  - Option 1: the router hands out a per-repo client (`router.for(repo)` returns nil when that forge has no token), and the callers that run per repo check that client.
  - Option 2: wire the router only when at least one forge is configured, and list the per-repo gates that must change from "nil" to "`errNoForge`".

  Either way, list in the design which of the ~30 gates change.

### `commitFiles` drops the write guards and refactors a path this design does not ship - Severity: Major
- Affected scope: §4.5 `FileWrite{…}` and "the code moved verbatim out of … `prrevision.go:859-878` and `automationplanner.go:588-601`"; §4.2 "`forgeRouter` implements every one of them"; §9 R1.
- Simplicity rationale:
  - **Guards with no field.** The GitHub primitives carry guards that `FileWrite` has no field for:
    - `createCatalogRef(…, allowed []string)` refuses a repo that is not an automation repo (`githubwrite.go:415-428`).
    - `updateRef(…, own bool)` refuses to move a `gaos/fix-` branch unless the revision is GAOS's own, and never moves the default branch (`githubwrite.go:464-477`).

    A verbatim move into a signature without `allowed` or `own` either loses those guards or hides them behind new fields the design does not name.
  - **A path that is switched off.** The revision fast-forward is off for GitLab (§3, §4.9, §12). Moving `prrevision.go` into `commitFiles`, designing a GitLab fast-forward and accepting R1 are all work for a feature this design does not ship.
  - **A contradiction.** §4.2 says the router implements `catalogWriter`. That interface is the git-object API (`createBlob`, `createTree`, `createCommit`, `createCatalogRef`, `workflows`; `automationplanner.go:507-521`), which D-115 says GitLab cannot provide.
- Recommendation:
  - Put only the new-branch fix write and the catalog write behind `commitFiles`.
  - Keep `allowed` and the prefix guards as explicit parameters or fields.
  - Leave `prrevision.go` calling `ghWriter` directly.
  - Drop "GitLab, fast-forward" and R1 until the revision-loop design exists.
  - State that `catalogWriter` itself is reshaped, rather than "implemented by the router".

### Several GitLab hosts per instance is speculative - Severity: Major
- Affected scope: D-113, §4.4 (`GAOS_GITLAB_HOSTS` as a comma list, `…TOKEN_FILE__<SLUG>` per host), §4.3 "The Brain Town edge", §9 R4.
- Simplicity rationale: §1 describes one self-hosted GitLab for one instance. Supporting N hosts adds:
  - the slug scheme for env names;
  - per-host clients in the router;
  - the cross-host "ambiguous" case in the Brain Town match (R4).

  A plain single-host alternative is never considered in §11.
- Recommendation: Use one host, `GAOS_GITLAB_HOST`, with `GAOS_GITLAB_TOKEN_FILE` and `GAOS_GITLAB_WRITE_TOKEN_FILE`. Keep the host inside the repo entry, so a second host stays possible later without a data migration. R4 then goes away.

### The Brain Town lookup works around the problem instead of fixing it - Severity: Major
- Affected scope: §4.3 "The Brain Town edge", A2, R4.
- Simplicity rationale: Brain Town drops the host and the full path (A2). GAOS then rebuilds the identity by matching a (top group, last segment) pair against every product's `Repos` and `AutoFix.TargetRepos`, case-insensitively. That couples event routing to all products' settings, and it can match the wrong project:
  - a project in a nested subgroup that shares a name with a project elsewhere under the same top group;
  - a project that was renamed.

  R4 calls the upstream fix "not required". It is the smaller change: Brain Town only has to add `path_with_namespace` and the host to the frame it already builds (brain-town `handler.go:131-140`, as cited).
- Recommendation: Make the Brain Town change a dependency, like the QA-tool one in §4.7, and match on host plus full path. Otherwise, state why the upstream change is not possible, and require the full `path_with_namespace` match rather than first and last segment.

### GitLab reads that only the switched-off revision loop needs - Severity: Major
- Affected scope: §4.3 table rows `pullReviews`, `reviewComments`, `collaboratorPermission`; the "discussion → `CHANGES_REQUESTED`/`COMMENTED`" mapping.
- Simplicity rationale:
  - `reviewComments` and `collaboratorPermission` are called only by the revision trigger (`prrevision.go:651,659`). §4.9 and §12 keep that trigger off for GitLab.
  - `pullReviews` outside the revision loop serves only the marker check, `alreadyPosted` (`prreview.go:345-366`). That check needs nothing beyond author and body.
- Recommendation: Implement `pullReviews` as "notes with author and body" for the marker check, and leave the other two unimplemented on GitLab (`errNoForge`). The state mapping belongs to the revision-loop design.

### Fallbacks and extras nobody asked for - Severity: Major
- Affected scope: A4 and §4.3 (`/changes` fallback below 15.7); §4.4 (`GET /personal_access_tokens/self` expiry chip with a 30-day warning); §4.5 ("The settings page lists the `$VARIABLES` that `.gitlab-ci.yml` uses without defining them").
- Simplicity rationale:
  - **`/changes` fallback.** §10 step 1 checks the server version before any code depends on it, so a second diff path for a version that may not exist is speculative.
  - **Variable listing.** It needs a `.gitlab-ci.yml` parser, plus knowledge of GitLab's predefined `CI_*` variables, `include:` and `extends:`. Two engineers would build different listings (README rule 6). It adds nothing to the guard, which §4.5 says is structural.
  - **Expiry chip.** Small, but it is a new UI feature in a design about forge support.
- Recommendation: Drop the `/changes` fallback and instead refuse to start below 15.7. Drop the variable listing; the `CIConfirmed` statement is the control. Make the expiry chip optional or defer it.

### Unit results: the D-106 push route was not weighed - Severity: Major
- Affected scope: §4.8, A5, §11.
- Simplicity rationale:
  - **An existing route.** D-106 already accepts unit results pushed from an external CI at `POST /api/v1/products/{id}/unit-results` (`unitresults.go:34-90`, decision-log D-106). It has the same outcomes, defect handling and notices. §4.8 builds a second poller instead: pipeline lookup, jobs, `test_report`, and a mapping to `ghAnnotation`. §11 does not mention the push alternative.
  - **Dead code.** Because the product merges with `-o ci.skip` (A5), the first step of "look up on the merge SHA" never finds a pipeline on this product.
  - **A quiet semantic change.** Testing the MR's last head SHA instead of the merge commit changes what D-105/D-106 promise ("the merge commit tested"). The design does not say so.
- Recommendation: Add the push route as a weighed alternative. Its catch is that the head-SHA pipeline runs before GAOS has a watch, so the design would answer "why not". If the poller stays:
  - drop the merge-SHA-first lookup for this product, or justify keeping it;
  - record the head-SHA semantics as an amendment to D-105.

### A GitLab login stored as `<host>:<username>` implies a change nobody planned - Severity: Major
- Affected scope: §12, last bullet but one.
- Simplicity rationale: This is a data-format decision placed in Non-goals. Contacts are matched by `GitHubLogin` (`contacts.go:36`, `notify.go:138-167`). The GitLab reads return a bare `author.username` (§4.3). Either the matching code changes to add the host prefix, or no contact ever matches and every notice falls back to the group (`notify.go:30`). Neither file is in §7.
- Recommendation: Store the bare username, which is enough with one host, or name the matching change in §4.3 and §7.

### Call-site count and change list are off - Severity: Nit
- Affected scope: §1 and §4.1 ("45 non-test call sites"), §7 "Changed (code)".
- Simplicity rationale:
  - **The count.** A grep for `ghOwnerRepo(` outside tests gives 45 lines, but one is the definition (`github.go:201`). That leaves **44 call sites**.
  - **Unnamed files.** §7 does not name the files those sites are in: `api_tasks.go`, `bundles.go`, `defecttriage.go`, `handlers_prs.go`, `notify.go`, `prreview.go` (`prKeyParts`, `:246`), `retarget.go`, `staging.go`.
  - **A missed caller.** It also misses `prtemplate.go:132`, a caller of `parseGitHubPRURL`.
- Recommendation: Write 44, list the files, and add `prtemplate.go`.

### The §4.2 interface list is incomplete - Severity: Nit
- Affected scope: §4.2 first paragraph.
- Simplicity rationale: `prSource` (`prflow.go:427`) and `authorSource` (`notify.go:30`) are also held by the router and are not listed.
- Recommendation: Add both, so "implements every one of them" can be checked.

### `deleteRef` widened only on GitLab - Severity: Nit
- Affected scope: §4.5 `deleteRef` bullet.
- Simplicity rationale: On GitHub, only `gaos/fix-` branches can be deleted (`githubwrite.go:448-451`). The GitLab version also allows `gaos/catalog-`, and the design does not say why the two forges differ.
- Recommendation: Match GitHub, or state the reason.

Counts: B=1 M=7 N=3

---

## Lens: gaos-goldfish-critic

# Goldfish review: `docs/designs/gitlab-forge.md` (rev 1)

I checked the design against the rubric (`docs/rules/gaos-design-review.md`, `docs/designs/README.md`), BR-01…BR-69 in `pustaka/docs/product/brd.html`, and the code under `dashboard/`. The new identifiers follow on from the registers without gaps: the highest existing values are D-112, BR-69, TC-953 and v0.75.1 (`git log`). Assumptions A1–A3 and the QA-tool and Brain Town file references point outside this repository, so I could not check them.

---

### Existing business rules are contradicted and none is amended - Severity: Blocker
- Affected scope: §3, §4.3, §4.6, §4.8, §7 "Registers"
- Finding and rationale: The register list adds only BR-70…73, but the design breaks five existing rules as they are written:
  - **BR-67** (`brd.html:1362`): GAOS writes to an automation repository "only a new test-catalog file under `docs/test-catalog/`". D-116 makes the automation repo also a fix target, and §4.6 moves the path to `<dir>/docs/test-catalog/`.
  - **BR-65** (`:1311`): a unit defect comes from a failing check of the **merge commit**. §4.8 falls back to the MR's last head SHA.
  - **BR-68** (`:1313`): link lines are "GitHub pull-request URLs". `prWebURL` now emits GitLab URLs.
  - **BR-61** (`:1308`): "the reviewer asks GitHub for changes". §4.3 swaps that for a resolvable discussion.
  - **BR-63** (`:1310`): the people GAOS reads include their "GitHub logins". §12 stores `<host>:<username>` in `GitHubLogin`.

  The rubric says a design that contradicts a BR is wrong, however well it reads.
- Recommendation: Add an amendment for each of BR-61, 63, 65, 67 and 68 to §7 "Registers" and to the D-113…D-117 entries. For BR-67, say explicitly which writes are now allowed into an automation repo that is also a fix target, and that `<dir>/docs/test-catalog/` is the only catalog path.

### `errNoForge` is not what callers do with a nil client - Severity: Major
- Affected scope: §4.2 "A repo whose forge has no token answers `errNoForge`, which every caller already treats like today's … nil client"
- Finding and rationale: The claim is false.
  - With a nil client, `prflow.go:491,507,541,544` skip the lookup and **still plan cards**.
  - With a non-nil router that returns an error, `prflow.go:512-515` logs `skip pr-lookup-…` and plans **nothing**.
  - The same split applies at `bundles.go:295`, `notify.go:106,263`, `prreview.go:403` and `fixprpoll.go:141,187`.

  So a deployment that has a GitLab token but no GitHub token changes its GitHub behaviour. PR 1 also loses its "no behaviour change" guarantee as soon as the router is non-nil.
- Recommendation: Keep nil semantics per forge, for example `router.for(repo)` returning a nil interface, or a `has(forge)` check at each nil site. List every nil-check site, and add a test that runs the token-less GitHub path through the router.

### The router's interface inventory is incomplete - Severity: Major
- Affected scope: §4.2, §7
- Finding and rationale: §4.2 says `forgeRouter` implements "every one of them", but the list leaves out four interfaces and one concrete holder:
  - `prSource` (`prflow.go:418`), which is the flow's own `f.gh`
  - `authorSource` (`notify.go:21`)
  - `defaultReader` (`unitchecks.go:463`)
  - `fixPRLister` (`prrevision.go:146`)
  - `server.fixWriter *ghWriter` (`main.go:86`), used at `handlers_prs.go:186`

  The wiring also uses lines 402-424 and 506-519, not only `407,410,422,509`. Two engineers would wire these differently.
- Recommendation: Enumerate every interface and every concrete `*ghClient`/`*ghWriter` field, using a grep of `^type .* interface` and `\*gh(Client|Writer)`, and name each one in the change list.

### The GitLab `ghPR` mapping breaks review fixes for MRs that are not forks - Severity: Major
- Affected scope: §4.3 `pullRequest` row
- Finding and rationale: The design only sets `Head.Repo.FullName` for forks. `reviewdefect.go:231` (and `prrevision.go:615`) refuse when `Head.Repo.FullName == ""`. If a non-fork MR leaves the field empty, every GitLab review fix is refused as "fork".
  - The design also cites `prrevision.go:617` (the check is at 615).
  - It does not cite the fork checks at `reviewdefect.go:231` and `bundles.go:394`.
- Recommendation: Specify `Head.Repo.FullName = Base.Repo.FullName = <entry>` for a non-fork MR. List all five fork-check sites.

### The Brain Town edge has no "products unknown" case and can call the wrong forge - Severity: Major
- Affected scope: §4.3 "The Brain Town edge"
- Finding and rationale: Today, when the products cannot be read, `ownsRepoKnown` answers `known=false` and the frame goes through with the frame's own org and repo (`braintown_consumer.go:546-555`). For a GitLab frame that org/repo is `group/project`, with no dot and no host. `parseRepo` then classifies it as a **GitHub** entry, and the flow may call `api.github.com` for an unrelated `group/project`.
  - The design covers only "exactly one / none / more than one".
  - R4 understates the ambiguity. Subgroups on the **same** host collide too (`top/a/api` and `top/b/api`), not only two hosts.
- Recommendation: When the masters cannot be read and the frame's source is `gitlab`, return a retry and never hand the event on. Never build a `PREvent` for GitLab from the frame's own fields. Extend R4 to cover the subgroup case.

### QA-MR classification can be used to skip review, and the runbook leaves the door open - Severity: Major
- Affected scope: §4.6 "QA-MR classification", §8 step 1
- Finding and rationale:
  - An MR counts as a QA MR, and gets no review, e2e or unit card, when its head ref starts with `qa-auto/` or `gaos/catalog-`, **whatever files it changes**.
  - The runbook makes `qa-auto/*` and `gaos/*` unprotected, so any Developer can push application code on `qa-auto/x` and skip review and unit watch.
  - On GitHub, the ruleset limits `qa-auto/*` to the QA tool's identity (`pustaka/docs/integrations/agents.html:401`). The GitLab runbook has no equivalent.
  - Kind is also decided only in `prFlow.handle`. Other paths still write `PRKindReview` rows for the same repo: `bundles.go:399` (template links), `BackfillReviewRows` (`pullrequests.go:378`) and `reviewRowLocked` (`pullrequests.go:352`). Because the kind is fixed at first upsert (`pullrequests.go:104-106`), a QA MR can be locked in as a review row for good.
- Recommendation: Classify an MR as QA only when **every** changed file is under `<dir>/`. Use the branch prefix as an extra condition, never as enough on its own. Move classification into the store's upsert so every path applies it. Have the runbook protect `qa-auto/*` and `gaos/*` so only the QA tool and GAOS bots can push there, or explain why that is impossible.

### GitLab CI files are not in the built-in forbidden globs - Severity: Major
- Affected scope: §4.5 "CI guard on GitLab", §4.6 "Fix path guard"
- Finding and rationale: `builtinForbiddenGlobs` (`autofixglob.go:9-13`) forbids `.github/**` but not `.gitlab-ci.yml`, `.gitlab/**` or files pulled in through `include:`. A fix or revision write whose allowed globs cover the root can rewrite the pipeline. That pipeline then runs under the GAOS bot with `CI_JOB_TOKEN` and every secret that is not protected: group, instance or runner level.
- Recommendation: Add `.gitlab-ci.yml`, `.gitlab/**` and every `include: local` path to the GitLab forbidden set. Name `autofixglob.go` in the change list.

### The GitLab CI guard cannot be enforced as written - Severity: Major
- Affected scope: §4.5, R3
- Finding and rationale:
  - "Refuse when `gaos/fix-*` would match a protected branch (`branchProtected`)" uses `GET /repository/branches/:b`. That returns 404 for a branch that does not exist yet, so it cannot test a wildcard protection rule before the branch is created.
  - Listing protection rules (`/protected_branches`) may need more than Developer access. That is unverified and not in §10.
  - The other half is the operator's `CIConfirmed` statement, a flag that already exists for GitHub. GAOS cannot check it.
  - The design does not say what on GitLab does the job of `ciUnskippable` for catalog commits with `[skip ci]` (BR-67): scheduled, API-triggered or parent/child pipelines.
- Recommendation: Specify the endpoint and the role it needs. Add a §10 step that checks the review or write token can read the protection rules. Fail closed when it cannot. Define the GitLab list of pipeline sources that `[skip ci]` does not stop.

### Review blocking does not work in this product's merge flow and the threads pile up - Severity: Major
- Affected scope: §4.3 "Review semantics", §8 step 1, A3
- Finding and rationale:
  - The design relies on "All threads must be resolved" to make REQUEST_CHANGES block. But the product merges by pushing to protected `main` locally (A3), which skips the MR merge checks altogether, so the block never applies.
  - Nothing says who resolves GAOS's old discussions after a re-review. On GitHub a newer review replaces the old one; on GitLab each round leaves another unresolved thread.
  - Turning the setting on applies to every human thread in the project. That is a workflow change for the whole team, and the design does not mention it.
  - Mapping "resolvable and unresolved → CHANGES_REQUESTED" makes every open human diff comment count as a change request.
- Recommendation: State that the block is advisory under local merges. Decide whether GAOS resolves its own earlier threads, which needs a role that can resolve them. Restrict the CHANGES_REQUESTED mapping to threads GAOS authored, or justify why human threads count too.

### The unit source reads the wrong commit and will often be inconclusive - Severity: Major
- Affected scope: §4.3 `MergeCommitSHA` row, §4.8, A5
- Finding and rationale:
  - For an MR GitLab marks merged after a push, `merge_commit_sha` is empty. `‖ sha` then records the **head** SHA as the "merge commit". The fallback in §4.8 tests the head SHA again, so "merge SHA first" is mostly empty words. The pipeline it reads is the branch's result before the merge, not the merged `main` (see the BR-65 contradiction above).
  - A head SHA commonly has both a branch pipeline and a detached MR pipeline, plus manual reruns. The "more than one distinct pipeline → inconclusive" rule will then fire on most merges.
- Recommendation: Keep `MergeCommitSHA` empty when GitLab has none, and store the head SHA in its own field. Define which pipeline wins when there are several (for example, a preferred `source` and the newest pipeline). Have a §10 step measure how often the result is inconclusive.

### Notifications for GitLab never find a contact - Severity: Major
- Affected scope: §4.3 `User.Login = author.username`, §12 "`<host>:<username>` in `GitHubLogin`"
- Finding and rationale: `ContactBook.Find` (`contacts.go:252-258`) compares the stored login with the login it is given, ignoring case. The stored value would be `host:user`, but the lookups pass `pr.User.Login` and the authors from `pullCommitAuthors`/`commitAuthor` (`notify.go:138-167`), all of which carry a bare `user`. Every GitLab line falls through to the group under BR-68. `notify.go` and `contacts.go` are not in the change list.
- Recommendation: Pick one form, for example a GitLab client that returns `host:user` everywhere a login is produced. Add `notify.go`, `contacts.go` and the contact form to the change list, with a test.

### The call trace would leak file names (BR-66) - Severity: Major
- Affected scope: §4.4 "`traffic.go:65-74` gains `gitlab`"
- Finding and rationale: `trafficPath` (`traffic.go:394-431`) templates only `branches` and `contents`. On GitLab, `repository/files/README.md` and `repository/branches/...` behave differently. A filename that is not encoded and has a single segment survives `trafficSegment`, which goes against BR-66's "file paths replaced". Adding labels alone is not enough.
- Recommendation: Specify the GitLab templating (`files` → `{path}`, `tree`, `compare`, `commits`) and add a test case for each.

### The private-repository check is weaker than BR-67 - Severity: Major
- Affected scope: §4.3 `repoPrivate` row
- Finding and rationale: "Private unless `visibility == "public"`" treats `internal` as private. An `internal` project is readable by every signed-in account on the instance. BR-67 limits catalog writes to a private repository.
- Recommendation: Treat only `private` as private, or record the relaxation as an amendment to BR-67.

### Change-list count and missing files - Severity: Nit
- Affected scope: §1, §4.1, §7
- Finding and rationale:
  - There are 44 non-test call sites of `ghOwnerRepo`, not 45. The 45 occurrences include the definition at `github.go:201`.
  - "The 45 call sites" does not name its files: `api_tasks.go`, `bundles.go`, `notify.go`, `handlers_prs.go`, `retarget.go`, `staging.go`, `defecttriage.go`, `prreview.go` (README rule 3).
  - `parsePRRef` (`api_tasks.go:42`) and the bundle template references (`bundles.go:387`) are not covered for GitLab references.
- Recommendation: Correct the count to 44. List the files. Say whether template links accept GitLab MR URLs.

### Cross-references point to the wrong section - Severity: Nit
- Affected scope: §4.3 "the runbook (§7)", §4.8 "(§7 step 6)"
- Finding and rationale: The runbook is §8.
- Recommendation: Change both references to §8.

### `validateUnitChecks` cannot see the fix-target repositories - Severity: Nit
- Affected scope: §4.8 first bullet
- Finding and rationale: `unitchecks.go:132` describes it as the refusals "that need no product". The forge check needs `TargetRepos`. `SourceName()` (`model.go:476`) also falls back to `github-actions` for any unknown source.
- Recommendation: Move the check into `SetUnitChecks`, and name the `SourceName` change.

### The GitLab fast-forward path is dead code in this design - Severity: Nit
- Affected scope: §4.5 "GitLab, fast-forward (revision)", R1
- Finding and rationale: §4.9 turns the revision loop off for GitLab, but PR 4 still builds its write path. R1's "a branch GAOS owns" is also wrong under §8: any Developer can push to an unprotected `gaos/*`.
- Recommendation: Leave it to the follow-up design, or say why it ships now. Reword R1.

### Repo grammar and token prefix edge cases - Severity: Nit
- Affected scope: §4.1, §4.4, §4.5 adoption
- Finding and rationale:
  - A host with a port, or a host without a dot, cannot be written as an entry.
  - Instances that configure a custom token prefix would be refused by the `glpat-` rule and missed by the egress detector.
  - The compare API returns diffs, which may be truncated, not contents. "Same content" needs a read of each file.
- Recommendation: State these limits, or handle them.

Counts: B=1 M=13 N=5

---

## Lens: gaos-goldfish-readiness

# Readiness review: `docs/designs/gitlab-forge.md` (rev 1)

**Paraphrase.** The design lets GAOS's PR agents work on a self-hosted GitLab monorepo. It adds:
- a repo identity that can be `owner/repo` or `host/namespace…/project`;
- a forge router that sends calls to a GitHub or GitLab client;
- GitLab reads, reviews and writes, with writes going through the Commits API behind a new `commitFiles`;
- a monorepo "automation directory";
- a `gitlab-pipeline` unit source.

It ships as five PRs (v0.76.0 to v0.80.0) and allocates D-113…D-117, BR-70…BR-73 and TC-954 onward.

**What checks out:**
- The identifiers are the next free values. The decision log ends at D-112, the BRD at BR-69, the QA plan at TC-953, and the changelog at v0.75.1.
- Most of the `file:line` anchors I spot-checked are correct: `github.go:201`, `defects.go:72`, `autofix.go:128,142`, `reviewdefect.go:106,239`, `prrevision.go:233`, `unitchecks.go:111,136`, `model.go:472-481`, `braintown_consumer.go:182,534`, `pullrequests.go:395-397`, and the six URL sites.
- §2 (assumptions), §9 (risks) and §11 (alternatives) are solid.

---

### Router's "no token" semantics rest on a false premise - Severity: Blocker
- Affected scope: §4.2 ("A repo whose forge has no token answers `errNoForge`, which every caller already treats like today's 'token not configured' nil client"); §6 PR 1 ("No behaviour change")
- Finding: Callers do not handle an error for "not configured". They check whether the holder is nil and skip the work before calling anything. Examples: `autofixpr.go:175,241,469,513`, `prrevision.go:594,757,946,1002`, `unitpoll.go:48,407`, `fixprpoll.go:187`, `prreview.go:403`, `prflow.go:776,927`, `notify.go:106`, `handlers_prs.go:100,186`, `handlers_autofix.go:220`. `main.go` sets `srv.ghState` and the log lines from the same nil checks. A single `newForgeRouter(gh, ghw, gitlabs)` value is never nil. So with no GitHub token, every one of these paths would now make a call and get an error back instead of skipping. That changes behaviour in PR 1. The design does not say:
  - whether the router is nil when no forge is configured;
  - how a per-repo "off" is decided before the call;
  - which error class `errNoForge` maps to in `ghErrorClass`, which affects retries and the failure reasons shown.
- Recommendation: State the wiring rule exactly. For example: the router is nil when no forge has a token, plus a new `router.has(repo, kind)` check at each nil-check site, listed by `file:line`. Also give the `ghErrorClass` mapping for `errNoForge`, and a PR 1 test showing the no-token paths still skip.

### Interfaces cannot both stay unchanged and route through `commitFiles` - Severity: Blocker
- Affected scope: §4.2 ("`forgeRouter` implements every one of them"); §4.5; D-115
- Finding: `catalogWriter` (`automationplanner.go:507-520`) is made of the git-object primitives: `createBlob`, `createTree`, `createCommit`, `createCatalogRef`, `workflows`, `treeEntry`. D-115 says GitLab cannot implement those. The design also never gives the method sets of the two new interfaces:
  - `fixWriter`, which replaces `defectFixer.gh *ghWriter` (that writer is used for `head`, `commit`, `treeEntry`, `workflows`, the blob/tree chain, `findPR`, and more);
  - the revision writer.

  Two engineers would draw these interfaces differently. Two GitLab behaviours are also undefined:
  - the catalog branch check (`createCatalogRef(…, allowed)`, `githubwrite.go:415`);
  - the `workflows` read that `ciSecretsRisk` uses (`autofixpr.go:309`, `prrevision.go:842`).
- Recommendation: List the exact Go signatures of `fixWriter`, the new `catalogWriter`, the revision writer and `prStateReader` after the refactor. State which methods are removed in favour of `commitFiles` and what the GitLab side of `createCatalogRef`'s allowed-path check is.

### `ciFiles` does not exist - Severity: Major
- Affected scope: §4.5 "CI guard on GitLab" ("`ciFiles` returns kind `gitlab-ci`")
- Finding: There is no `ciFiles` function in `dashboard/`. The CI read is `(*ghWriter).workflows` (`githubwrite.go:328`), which returns `map[string]string, []string, error` and has no "kind". The design leaves three things open: whether `workflows` is renamed or wrapped, what the return shape is, and how `ciSecretsRisk`'s two callers branch on the kind.
- Recommendation: Name the real function. Give the new signature, for example `ciFiles(ctx, owner, repo, sha) (kind string, files map[string]string, unreadable []string, err error)`, and the change at `autofixpr.go:309` and `prrevision.go:842`.

### The change list is incomplete and partly descriptive - Severity: Major
- Affected scope: §7 "Changed (code)"
- Finding: The list cannot serve as a write allowlist:
  - **Call sites not enumerated.** "The 45 `ghOwnerRepo` call sites (§1)" lists no files, and §1 does not list them either. The files are: `autofix.go`, `autofixpr.go`, `bundles.go`, `automationplanner.go`, `fixprpoll.go`, `defecttriage.go`, `handlers_prs.go`, `prreview.go`, `prview.go`, `reviewdefect.go`, `defects.go`, `retarget.go`, `notify.go`, `pullrequests.go`, `staging.go`, `unitpoll.go`, `prrevision.go`, `api_tasks.go`, `unitresults.go`.
  - **`defectRepo` is a regexp var.** It is used through `defectRepo.MatchString` in eight files: `autofix_view.go`, `defects.go`, `defecttriage.go`, `prview.go`, `pullrequests.go`, `retarget.go`, `unitchecks.go`, `unitdefect.go`. Only `defects.go:72` is listed, and a regexp var cannot "call `parseRepo`".
  - **`prtemplate.go:33` is missing.** It holds a `github.com`-only `prURLPattern` for the PR-template link sections. It is absent from both §1 and §7.
  - **`autoFixPreconditions` callers are missing.** The function's signature has to change (next finding), and its callers `autofix_view.go:866` and `retarget.go:183` are not listed.
  - **Docs page missing.** `pustaka/docs/integrations/brain-town-consumer.html` is not listed, although §4.3 says "the docs say so".
  - **Descriptions instead of paths.** "The product page template for `Repos`" names no file (the templates are in `dashboard/templates/*.html`). The register pages are given without the `pustaka/docs/…` prefix.
- Recommendation: Replace every description with repository-relative paths. Add the files above, or state why each one is unaffected.

### `Master.Repos` write path is undesigned - Severity: Major
- Affected scope: §5 ("new back-office field on the product page"); §6 PR 2
- Finding: `Master.Repos` has no write path today. The ArcadeDB store keeps it as `repos` plus `Repository` vertices and `USES_REPOSITORY` edges (`store_arcade.go:963,1007-1013`). The design leaves all of the following unstated:
  - the route and handler;
  - the validation (presumably `parseRepo`, with a maximum count);
  - the `Store` interface method and its mem and Arcade implementations, including how edges are removed when a repo is dropped;
  - the audit event;
  - what happens to existing PR rows of a repo that is removed.

  None of the store files is in §7.
- Recommendation: Specify the route, the request shape, the validation, the store method signature with its edge semantics, the audit line, and the files: `store.go`, `store_mem.go`, `store_arcade.go`, the handler and the template.

### `autoFixPreconditions` per-forge token check is undefined - Severity: Major
- Affected scope: §4.4 last bullet
- Finding: Today the function takes a single `tokenKind string`, which is a GitHub classification (`githubwrite.go:118-128`), from four callers. The design says it "checks the write token of each target repo's forge" but leaves open:
  - the new parameters;
  - what `tokenKind` means for GitLab;
  - the case where target repos span both forges.

  The rejection message at `autofix.go:155` also needs a GitLab variant, which is not given.
- Recommendation: Give the new signature, for example a map from forge to token kind, the GitLab token-kind string, the exact error messages, and the changes to all four callers.

### Fork detection for non-fork MRs is underspecified - Severity: Major
- Affected scope: §4.3 table, `pullRequest` row
- Finding: Only the fork case is defined (`Head.Repo.FullName = "fork:<id>"`). The fork refusals compare `Head.Repo.FullName` with `Base.Repo.FullName` (`prflow.go:520,936`). The revision check at `prrevision.go:615` also refuses an empty `FullName`. The design does not set either field for a same-project MR. If one engineer fills the head with the project path and leaves the base empty, every MR is refused as a fork. Separately, `prrevision.go:617` is cited as a fork refusal but is the draft check; the fork check is at `:615`.
- Recommendation: State that for a same-project MR both `Head.Repo.FullName` and `Base.Repo.FullName` are the full GAOS entry, and that for a fork only `Base.Repo.FullName` is. Fix the line reference.

### Pipeline selection is inconclusive whenever branch and MR pipelines coexist - Severity: Major
- Affected scope: §4.8, second bullet
- Finding: `GET /pipelines?sha=` returns branch pipelines, merge-request pipelines and retried pipelines together. Under "more than one distinct pipeline → inconclusive", any project that runs both kinds always comes out inconclusive. No filter is chosen: by `source` (`push` or `merge_request_event`), by `ref`, or "latest by id".
- Recommendation: Specify the query filters (`source`, `ref`) and a tie-break rule, and add a test for the case where both kinds exist.

### The GitLab branch-exists mapping is ambiguous - Severity: Major
- Affected scope: §4.5 "GitLab, new branch"
- Finding: The design maps "an existing branch answers 400 → `errRefExists`". The Commits API also answers 400 for invalid actions, missing paths and similar errors. Mapping every 400 to `errRefExists` would send ordinary failures into the adoption path. The adoption check "lists exactly the paths of `Files` with the same content" also does not say how content is compared: compare returns diffs, not file contents.
- Recommendation: Decide how a 400 is told apart, either by matching the response message or by checking the branch first with `GET /repository/branches/:b`. State that content is compared by reading each file at the branch head (`fileAt`).

### Per-PR verification and exit conditions are missing - Severity: Major
- Affected scope: §6, §7, §10
- Finding: The design gives two kinds of check:
  - §6's PR 1 exit condition, "No behaviour change", with §12 citing "the existing tests" as proof;
  - the live steps in §10, which run only after deploy.

  It gives no `go test` command, named test cases or expected assertions for:
  - `parseRepo` accept/refuse cases and the `splitRepo` round-trip;
  - token-loader prefix refusals;
  - the `glpat-` egress detector;
  - QA-MR classification;
  - the automation-dir forbidden glob;
  - the `planEpicPath` prefix.

  PRs 2 to 5 have no exit condition before deploy. There is also no docs-check command for the new page.
- Recommendation: For each PR, add the test names or table cases and the command with its expected result (for example `cd dashboard && go test ./... -run 'TestParseRepo|…'`, and `cd pustaka && go run . check ./docs`).

### `planEpicPath` becomes dynamic without a construction rule - Severity: Major
- Affected scope: §4.6 "Catalog path"
- Finding: `planEpicPath` is a package-level regexp (`automationplanner.go:376`). Prefixing it with `<dir>/` needs a per-product pattern or a strip-then-match step. The design does not say which, does not mention escaping the directory, and gives no exact new error and prompt strings (`:291,:403,:461`).
- Recommendation: Specify the approach, for example: strip `<dir>/`, then match the existing regexp. Give the exact strings.

### The QA-MR classification "every changed file under `<dir>/`" needs a read at the top of `handle` - Severity: Major
- Affected scope: §4.6 QA-MR classification (`prflow.go:474`)
- Finding: Classifying by changed files needs a `pullFiles` call before planning. The design does not say how a failed or truncated file read is classified. It also does not say whether the QA tool's own `UpsertPullRequest` (`pullrequests.go:160`) can race the flow's first upsert, which matters because the kind is fixed at first upsert.
- Recommendation: State the outcome on a read failure (for example `flowRetry`), the behaviour for an MR over 300 files, and which writer wins the first upsert.

### The GitLab login format is inconsistent - Severity: Nit
- Affected scope: §4.3 (`User.Login = author.username`) vs §12 (`<host>:<username>` stored in `Contact.GitHubLogin`)
- Finding: It is unclear where the `host:` prefix is added, and whether author matching compares the prefixed or the bare value.
- Recommendation: State the one place that adds the prefix and what comparisons use.

### The call-site count is off by one - Severity: Nit
- Affected scope: §1, §4.1, §7 ("45 non-test call sites")
- Finding: `grep 'ghOwnerRepo('` over non-test files, excluding the definition, gives 44.
- Recommendation: Correct the count, or show the arithmetic.

### Existing BRD rules that BR-71 changes are not named - Severity: Nit
- Affected scope: §7 Registers
- Finding: BR-61 says "the reviewer asks GitHub for changes". BR-71 changes that behaviour for GitLab, but the design does not say whether BR-61 is amended. The same applies to the D-102 and D-106 rows.
- Recommendation: List which existing BR and D rows are amended, and how.

### `TC-954 onward` is an open-ended allocation - Severity: Nit
- Affected scope: §7 Registers
- Finding: No number of cases and no mapping from cases to PRs is given, so the register cannot be checked against the change list.
- Recommendation: Allocate a fixed range per PR, for example TC-954…TC-9xx, each mapped to its §10 step or unit test.

### Hosts with a port are not handled - Severity: Nit
- Affected scope: §4.1, §4.4 `<SLUG>` rule
- Finding: A self-hosted GitLab on a non-standard port (`host:8443`) contains `:`. Neither the `<SLUG>` rule nor the first-segment rule covers it.
- Recommendation: Either refuse ports explicitly, or map `:` to `_` in the slug.

### `validateUnitChecks` forge rule with mixed targets - Severity: Nit
- Affected scope: §4.8, first bullet
- Finding: "A source whose forge differs from the fix-target repo's" assumes a single target repo, but `TargetRepos` can hold up to 8.
- Recommendation: State the rule for several targets: all must share the source's forge.

Counts: B=2 M=11 N=6

