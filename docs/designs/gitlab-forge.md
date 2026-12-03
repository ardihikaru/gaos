# GitLab as a second forge: GAOS's PR agents on a self-hosted GitLab monorepo

Status: **Approved (rev 4, 2026-12-04, operator)** · Decisions: D-113 … D-117 (planned) · Rules: BR-70 … BR-72
(planned), amends BR-60, BR-61, BR-63, BR-65, BR-66, BR-67, BR-68 and D-111 · Releases: v0.76.0 … v0.80.0
(planned) · Reviews: `reviews/gitlab-forge-review-{1,2,3}.md`,
`reviews/gitlab-forge-security-review-{1,2,3}.md` (triage in §13, §14 and §15)

## 0. Terms

- **Forge**: the code host GAOS reads pull requests from and writes branches to. Today that is only GitHub.
- **MR**: a GitLab merge request, GitLab's pull request. "PR" means either.
- **Brain Town**: the event hub. It receives forge webhooks and hands GAOS *frames*, one event each, over
  its consumer stream (`pustaka/docs/integrations/brain-town-consumer.html`, `dashboard/braintown_consumer.go`).
- **Card**: a unit of agent work on the board, planned by a flow (`pustaka/docs/integrations/pr-agents.html`).
- **QA tool**: the external test runner that GAOS hands e2e and catalog work to (`dashboard/qajobs.go`,
  `pustaka/docs/product/qa-collaboration.html`).
- **Entry**: one repository string as stored on a product: `Master.Repos`, `AutoFix.TargetRepos` or
  `AutoFix.AutomationRepos`.
- **Quick action**: a line in a GitLab note or MR description that starts with `/` (for example `/approve`).
  GitLab executes it with the poster's rights. GitHub has no equivalent.

## 1. The problem

An operator runs GAOS for a product whose code lives on a **self-hosted GitLab CE**, in one project. The
project is a monorepo: application code at the root, the automation suite in `automation/`.

The operator wants the agents a GitHub product already has: the reviewer (a-10), the unit-test watcher
(a-11), the triager (a-12), the fixer (a-13), the test planner (a-14), the automation planner (a-15) and the
e2e cards (a-5/a-6). The roster is shared (`dashboard/fixtures.go:43-59`). The per-product switches are data
on `Master` (`dashboard/model.go:386-554`).

No PR flow can see a GitLab project today:

- **Every forge call is GitHub REST** (`dashboard/github.go:129,181`). The reads are at `github.go:212-594`,
  `github_reviews.go:48-112`, `githubwrite.go:35-83` and `fixprpoll.go:49`.
- **Every write is GitHub's git-object API.** The flows build blob → tree → commit → ref:
  - a fix: `dashboard/autofixpr.go:357-395`, with the file check `:278-280` and adoption at `:437`;
  - the catalog: `dashboard/automationplanner.go:567-601`;
  - the revision fast-forward: `dashboard/prrevision.go:859,878`;
  - the primitives they share: `githubwrite.go:360-464`.
- **A repository is exactly `owner/repo`.**
  - `ghOwnerRepo` (`github.go:201`) has **44** non-test call sites: `grep -n 'ghOwnerRepo(' dashboard/*.go | grep -v _test`
    gives 45 matches, and one of them is the definition. The sites are in 19 files: `api_tasks.go`,
    `autofix.go`, `autofixpr.go`, `automationplanner.go`, `bundles.go`, `defects.go`, `defecttriage.go`,
    `fixprpoll.go`, `handlers_prs.go`, `notify.go`, `prreview.go`, `prrevision.go`, `prview.go`,
    `pullrequests.go`, `retarget.go`, `reviewdefect.go`, `staging.go`, `unitpoll.go` and `unitresults.go`.
  - `defectRepo` (`defects.go:72`) is used through `MatchString` in `autofix_view.go`, `defects.go`,
    `defecttriage.go`, `prview.go`, `pullrequests.go`, `retarget.go`, `unitchecks.go` and `unitdefect.go`.
  - `validTargetRepos` (`autofix.go:128`) and `ghOwnerRepoOK` (`unitresults.go:93`) follow the same rule.
- **PR links are github.com only.**
  - Built at `prview.go:158`, `autofix_view.go:992`, `publicurl.go:43-47`, `qajobs.go:573` and
    `testplanner.go:242,360`.
  - Parsed by `parseGitHubPRURL` (`pullrequests.go:395`, called from `prtemplate.go:132`) and by
    `prURLPattern` (`prtemplate.go:33`).
- **The Brain Town reader takes `github` frames only** (`braintown_consumer.go:182,534`).
- **Unit checks know GitHub Actions and Jenkins** (`model.go:472-481`).
- **The CI-secret guard reads GitHub workflow YAML only** (`autofixcheck.go:701,717`). The built-in forbidden
  globs cover `.github/**` and no GitLab CI file (`autofixglob.go:9-13`).

The monorepo adds a problem that does not depend on the forge:

- Four checks switch review fixes, revisions and unit checks off for any repo that is also an automation
  repo (`reviewdefect.go:106,239`, `prrevision.go:233`, `unitchecks.go:111`).
- The catalog path is fixed at the repository root (`automationplanner.go:291,376,403,461`).
- A spec MR in the same repository would arrive as an ordinary `pr.opened`.

## 2. Assumptions (each checked live in §10)

- **A1. Brain Town maps GitLab webhooks to town events** (brain-town `docs/integrations/gitlab.md:142-149`).
  - Merge Request Hook `open`, `merge` and `close` become `pr.opened`, `pr.merged` and `pr.closed`.
  - `approval` becomes `pr.reviewed`.
  - A note on an MR becomes `issue.commented` with `task.kind=pr`.

  The consumer scope accepts `kinds:["gitlab"]` (brain-town `docs/integrations/gaos-consumer.md:73`).
- **A2. A GitLab frame today names only the top group and the last path segment**
  (brain-town `backend/internal/gitlab/handler.go:131-140`). Dependency D1 (§7) adds the bound host, the
  full path and the project id.
- **A3. A merge done by pushing the target branch still emits Merge Request Hook `merge`.** Unverified
  (§10 step 3).
- **A4. The GitLab server is version 15.7 or later** and uses the default `glpat-` token prefix (§10 step 1).
- **A5. The product merges with a local merge and `git push -o ci.skip`.** A merge commit therefore has no
  pipeline, while the MR's last head commit has its branch pipeline. The operator chose that head pipeline
  as the unit source (D-117).
- **A6. Marking a `Draft:` MR ready (Merge Request Hook `update`, draft → not draft) is mapped to
  `pr.opened`.** If it is not, it is added to D1. Otherwise MRs opened as drafts would never be reviewed,
  because `prFlow` skips drafts (`prflow.go:234,507-519`). Checked at §10 step 2.
- **A7. Neutralised text does not act.** GitLab does not run a quick action on a line whose first character
  is not `/`. It does not notify on `@` written as `&#64;`, and it does not close on a closing keyword
  followed by a zero-width space before `#`. Checked at §10 step 5. If any part fails, §4.3's encoding
  changes before PR 2 merges.
- **A8. The product's test job runs in branch (push) pipelines or in MR pipelines on the head SHA.** §4.8
  reads either. Checked at §10 step 3.

## 3. Decisions

| # | Decision |
|---|---|
| D-113 | An entry is `owner/repo` (GitHub, unchanged) or `<host>/<namespace…>/<project>` (GitLab, the **one** configured host). Every holder of a forge client keeps its current field type. A per-repo check replaces the nil checks, so a forge with no token is skipped exactly as today (§4.2). |
| D-114 | GitLab reads and reviews. A review on GitLab is **advisory**: a note, or an unresolved thread for a finding of medium or worse. GAOS never approves, resolves or merges. Every text GAOS sends to GitLab has its quick actions neutralised. Frames are matched against host, full path and the project id GAOS pinned. |
| D-115 | The fix write and the catalog write go through one `commitFiles`. GitHub keeps its blob/tree chain behind it; GitLab uses the Commits API. GitLab adoption accepts a branch only when its whole diff equals GAOS's change. The revision write is not moved and stays GitHub-only. |
| D-116 | A repo may be both fix target and automation repo, with an automation directory. An MR is a QA MR only when every changed path, old and new, is in that directory. This is decided at `pr.opened` and again at `pr.merged`. Fixes never write into the directory, or into any CI file of either forge. |
| D-117 | Unit source `gitlab-pipeline`. It reads the newest branch pipeline of the MR's last head commit. That tests the branch before the merge, not the merge result, and BR-65 is amended to say so. |

The revision loop (D-112) stays off for GitLab (§4.9).

## 4. The design

### 4.1 Repo identity (`dashboard/repoid.go`, new; D-113)

```go
type RepoRef struct{ Forge, Host, Path string } // Forge "github"|"gitlab"; Path "group/sub/project"
func parseRepo(entry string) (RepoRef, bool)
func repoOK(entry string) bool // = parseRepo ok
func prWebURL(entry string, n int) string
func parsePRURL(raw string) (entry string, n int, ok bool)
```

**Grammar.** This is a deliberate narrowing of today's rules.
- *GitHub:* two segments, the first without a `.`.
- *GitLab:* the first segment equals `GAOS_GITLAB_HOST` (case-insensitive), followed by 2 to 20 segments.
- *Every segment* is `[A-Za-z0-9_.-]{1,100}`, is not `.` or `..`, and does not start with `-`.
- *Length:* an entry is at most **200** characters, the consumer's field cap (`braintown_consumer.go:57`).
- *Refused:* a host with a port, and a GitLab entry while `GAOS_GITLAB_HOST` is empty. A stored entry that no
  longer parses is skipped by every flow with reason `repo-refused`. That is a new constant next to the
  existing skip reasons in `prflow.go`.

**`ghOwnerRepo` keeps its name and its 44 call sites.** Only its body changes: it splits at the **last** `/`
after `parseRepo` accepts the entry. For GitHub entries the grammar accepts, the result is unchanged
(`TestGhOwnerRepoUnchangedForGitHub`, a table of 30 entries). For a GitLab entry, `owner` is
`host/namespace…`, so `owner+"/"+repo` round-trips. The keys that are built this way are therefore
byte-identical for GitHub:
- `pullRequestKey` (`pullrequests.go:83`);
- the card IDs (`prflow.go:144`);
- the review-defect and unit keys.

`TestKeysRoundTripNestedRepo` builds and parses each key for `gitlab.example.com/a/b/c`.

**Other uses.**
- `repoOK` replaces every `defectRepo.MatchString` call and the bodies of `validTargetRepos` and
  `ghOwnerRepoOK`. The `defectRepo` variable is deleted.
- `prWebURL` replaces the six URL sites. GitHub keeps `https://github.com/o/r/pull/n`; GitLab uses
  `https://<host>/<path>/-/merge_requests/n`.
- `parsePRURL` replaces `parseGitHubPRURL` and `prURLPattern`. It keeps today's rules (`https`, no user info,
  no query, no fragment; `pullrequests.go:397`) and accepts `github.com` or the GitLab host. The same goes
  for `parsePRRef` (`api_tasks.go:42`) and for references in bundle templates (`bundles.go:387`).
- Test: `TestPRURLRoundTrip`.

**PR 1 has no behaviour change for entries that match today's `defectRepo` regexp.** A GitLab entry
cannot parse until `GAOS_GITLAB_HOST` exists, and that variable arrives in PR 2. The one narrowing affects
stored entries such as `a b/c` or `-x/y`, which today's regexp already refuses everywhere except in
`ghOwnerRepo`. Such an entry is now skipped as `repo-refused`.

`TestParseRepo` has cases for:
- each grammar rule;
- a host with a port;
- an empty host;
- an entry of 201 characters;
- one narrowed GitHub entry.

### 4.2 Per-repo forge resolution (`dashboard/forge.go`, new; D-113)

**Field types stay as they are.** Today most holders are narrow interfaces, and the tests inject fakes
into them:

| Holder | Interface | Declared at | Example test |
|---|---|---|---|
| `prFlow.gh` | `prSource` | `prflow.go:418,427` | `mergefinish_test.go:248` |
| `prReviewer.gh` | `prPoster` | `prreview.go:274` | `reviewseverity_test.go:68` |
| `prReviewer.rd` | `prReader` | `prreview.go:278` | |
| notifier | `authorSource` | `notify.go:21` | `notify_test.go:39` |
| `server.codeSrc` | `codeSource` | `defecttriage.go:205` | |
| `server.branches` | `branchChecker` | `handlers_prs.go:17` | |
| bundle source | `bundleSource` | `bundles.go:269` | |
| unit default reader | `defaultReader` | `unitchecks.go:463` | |
| automation planner | `catalogWriter` | `automationplanner.go:507` | |

These types do not change. What changes is the value `main.go` puts in them (`main.go:402-424,506-539`). It
is a `*forges` router that implements each of these interfaces by dispatching on the repo:

```go
type forges struct{ gh *ghClient; ghw *ghWriter; gl *glClient; glw *glWriter } // nil = not configured
func (f *forges) has(entry string) bool      // read token for that repo's forge
func (f *forges) hasWrite(entry string) bool // write token for that repo's forge
func forgeHas(x any, entry string) bool {    // the only nil check a flow uses
    if x == nil { return false }
    if f, ok := x.(*forges); ok { return f != nil && f.has(entry) } // typed nil and per-repo
    if r, ok := x.(interface{ has(string) bool }); ok { return r.has(entry) }
    return true // a test fake (pointer or struct value): today's "non-nil" meaning
}
```

`forgeHas` uses no reflection. That matters because test fakes are passed by value as well as by pointer
(`mergefinish_test.go:248`, `notify_test.go:39`).

`main.go` assigns the router only when at least one forge has a token. Otherwise the field stays a literal
`nil`.

**The site list is generated, not hand-written.** PR 1 runs:

```
grep -nE '\b(gh|rd|rv|src|w|gh[cw]|codeSrc|branches|fixWriter|authors)\b *[!=]= *nil' dashboard/*.go | grep -v _test
```

Each hit gets one of the dispositions below. The table is checked into the PR description, and
`TestNoTokenPathsStillSkip` has one case per *per-repo* row.

| Kind | Rule | Examples today |
|---|---|---|
| **per-repo** | becomes `forgeHas(x, entry)`, or `hasWrite` on write paths | `prflow.go:491,507,541,544,776,927`; `prreview.go:346,403,410,514`; `reviewdefect.go:369,406`; `defecttriage.go:432`; `defects.go:789`; `bundles.go:295,388`; `qajobs.go:288`; `notify.go:106,263`; `automationplanner.go:214,237,533`; the fix path `autofixpr.go:175,241,469,513,654`; `handlers_prs.go:186` |
| **pass-level** | stays `x != nil`; the per-repo check moves into the pass's own loop over repos, at the first line that has an entry | `unitpoll.go:48,407`; `fixprpoll.go:187`; `handlers_autofix.go:220`; `handlers_prs.go:100` |
| **GitHub-only** | unchanged | `prrevision.go:594,757,946,1002` |
| **not a check** | unchanged | `fixprpoll.go:141` (`bundleGH()` returns a source); `prflow.go:427` (the field declaration) |

The refusal texts of the two pass-level handlers change:
- `handlers_autofix.go:220`: "GitHub is not configured…" → "No forge token is configured for this
  repository."
- `handlers_prs.go:100`: the same change.

With only GitHub configured, every per-repo check gives today's answer. A test fake also gives today's
answer, "non-nil".

**Test changes in PR 1.** The only existing tests that change are fakes adapted to the reshaped
interfaces. Assertions do not change. The fakes are:
- `fakeCatalog` (`automationplanner_test.go:140-162`): gains `fileEntry`, `ciFiles` and `commitFiles`. They
  delegate to its existing primitives through the shared helper `ghCommitFilesFromPrimitives`, which the
  GitHub writer also uses.
- `defectFixer` literals (`fixpr_test.go:96`, `reviewdefect_test.go:349`, `prrevision_test.go:593`): when
  `fw`/`rd` are nil and `gh` is set, `defectFixer` uses an adapter over `gh`. That is
  `newDefectFixer(gh)`'s default, so those literals keep compiling. One test,
  `TestDefectFixerFallsBackToGh`, pins this down.

New tests:
- `TestNoTokenPathsStillSkip`
- `TestForgeHasTypedNil`, covering a nil `*forges` stored in an interface, a struct-value fake and a pointer
  fake.

**Concrete holders that stay concrete:**
- `prFlow.rv` is `revisionReader` (`prflow.go:436`, assigned at `main.go:408`). It is an interface that is
  filled with the `*ghClient`, and the revision loop is GitHub-only.
- `defectFixer.gh *ghWriter` (`autofixpr.go:116`) stays for the revision write (`prrevision.go:757-1002`).
  `defectFixer` gains `fw forgeWriter` and `rd forgeReader` for the fix path.
- `server.fixWriter *ghWriter` (`main.go:86`, used at `handlers_prs.go:186` for `closePR` and `prState`)
  becomes `forgeWriter`.
- `fixPRPoller` keeps two fields:
  - `gh forgeReader`, for `pullState`;
  - `fg *forges`, for the unit passes. These reach `fg.github()` (`workflowRuns`, `checkRuns`,
    `checkAnnotations`; `unitpoll.go:161,176,208`) and `fg.gitlab()` (§4.8).
- `autoFixLoop(ctx, store, srv.codeSrc)` (`main.go:507`) receives the same `codeSource`.
- `qaJobRunner.src` (`qajobs.go:288`), `prReviewer.src` and the `fileReader` holder are filled by the
  router, with the per-repo rule.

Guard test `TestNoNewConcreteForgeHolder` is a source scan. It fails on any new field of type `*ghClient`,
`*ghWriter` or `*forges` outside `github*.go`, `gitlab*.go` and `forge.go`. The exceptions are
`defectFixer.gh` and `fixPRPoller.fg`.

**The reader interface.** `forgeReader` is the union of the read methods these holders call:
- `pullRequest`, `pullFiles`, `pullCommitAuthors`, `commitAuthor`, `pullState`;
- `selfLogin`, `repoDefault`, `branchProtected`, `branchExists`, `defaultHead`;
- `searchCode`, `fileAt`, `dirAt`;
- `postReview`, `postComment`, `issueComments`, `pullReviews`.

**Errors.** The error type is `type forgeError struct{ Forge string; Status int; … }`, with
`type ghError = forgeError`. `ghErrorClass` (`github.go:338`) compiles unchanged.

**Shared data types.** `ghPR`, `ghFile`, `ghIssueComment` and `ghAnnotation` are shared by both forges.
`ghFile` gains `PreviousFilename`: GitHub fills it from `previous_filename`, GitLab from `old_path`.

### 4.3 GitLab reads and reviews (`dashboard/gitlab.go`, new; D-114)

**Client.**
- **Base URL and project id.** The base is `https://<GAOS_GITLAB_HOST>/api/v4`. The project id is the
  numeric id, pinned per entry (see "Project pinning" below).
- **Path parameters.**
  - Each one passes through `url.PathEscape` (`/` becomes `%2F`).
  - Branch names are checked against git's ref rules first.
  - `TestGitLabHostileNames` covers `/`, `?`, `#`, `%` and `..`.
- **Limits.** Pages are `per_page=100`. The caps are 300 files and 1 MiB per body.
- **Start-up check.** `GET /version` must report 15.7 or later. Otherwise the client stays nil, with the
  reason "GitLab older than 15.7" (`TestGitLabRefusesOldVersion`).
- Written with the standard library only, like the rest of `dashboard/` (`dashboard/go.mod`).

**Project pinning (persisted).** The pinned ids live on the product as
`Master.GitLabProjects map[string]int64`, entry → id. Like the other per-product settings, this is a
schema-less property on the Product document (`store_arcade.go`, next to `assignedAgents`), so there is no
DDL change. The store method is `PinGitLabProject(ctx, productID, entry, id)`. It writes only when no id is
pinned yet; a different id is never overwritten.

- **When.** The pin is taken lazily, on the first call that needs the id for an entry that has none pinned.
  The call is `GET /projects/<url-encoded path>`. There is no pin call at start.
- **Mismatch.** If a pin exists, the resolved id must equal it. Otherwise the entry is refused as
  `repo-refused` with the note `project-id-changed`, until an operator clears the pin with an ArcadeDB
  update (runbook). This catches a project renamed or transferred onto the path, also across restarts.
- **Transient error.** The call returns a transient `forgeError`, and nothing is pinned or cached. The flow
  retries.
- **404 or 403.** The token cannot read the project, so the entry is refused as `repo-refused` with the note
  `token-cannot-read`. A project access token reads exactly one project. To serve several GitLab projects,
  the operator either gives each its own instance or uses a **group** access token over their group. GAOS
  needs nothing else for that (§12).

On every MR read, `project_id` must equal the pinned id, otherwise `errProjectMismatch`. A frame's
`projectId` must equal it too. This covers every caller, including those with no frame: pollers, bundles,
the notifier and API tasks.

`TestGitLabProjectPin` covers four cases:
- the first pin;
- the same id again;
- a different id after a restart (refused);
- a transient error, then a 404.

| GAOS operation | GitLab |
|---|---|
| `pullRequest` | `GET /projects/:id/merge_requests/:iid`. <br>**Text fields.** `Title` = `title`, `Body` = `description`, `HTMLURL` = `web_url`, `Labels` = `labels[]`; the label `ai-assisted` drives `agentAuthored` as on GitHub (`prrevision.go:154-156`). <br>**State.** opened → open; merged → closed with `Merged=true`; closed or locked → closed. `Draft` = `draft`. <br>**Refs.** `Head.Ref`/`SHA` = `source_branch`/`sha`; `Base.Ref` = `target_branch`. `MergeCommitSHA` = `merge_commit_sha`, else `squash_commit_sha`, else empty; it is never the head SHA. <br>**Author.** `User.Login` = `gitlab:` + `author.username`. Every GitLab login GAOS handles carries that prefix: `User.Login`, `pullCommitAuthors`, `commitAuthor` and `selfLogin`. Comparisons and contacts therefore never confuse a GitLab user with a GitHub login (§12). <br>**Repo names.** For a same-project MR, `Head.Repo.FullName` and `Base.Repo.FullName` are both the entry. For a fork (`source_project_id ≠ target_project_id`), only `Base` is the entry and `Head` is `fork:<id>`. The GitLab client refuses a fork MR itself, with `errFork`, **whatever `GAOS_PR_ALLOW_FORKS` says**: three of the five existing checks (`prflow.go:520,936`, `bundles.go:394`) honour that switch, and only `prrevision.go:615` and `reviewdefect.go:231` are unconditional. <br>**`AuthorAssociation`** comes from `GET /projects/:id/members/all/:author_id`: an `active` member at level 40 or above is OWNER, at 30–39 is MEMBER. Any level below 30, any inactive state, or a **404** gives NONE. Any other error is a transient `forgeError`. The field is never `""`. <br>Tests: `TestGitLabPullRequestMapping`, `TestGitLabAssociation`. |
| `pullState` | From `state` and `draft`: draft, open, merged or closed. |
| `pullFiles` | `GET …/merge_requests/:iid/diffs`. `Filename` = `new_path`, `PreviousFilename` = `old_path`. A `changes_count` of `"1000+"` or more than 300 files gives `errTooManyFiles` (`TestGitLabTooManyFiles`). |
| `pullCommitAuthors`, `commitAuthor` | `GET /repository/commits/:sha/merge_requests` → MR author `username`. |
| `selfLogin` | `GET /user` → `username`. |
| `repoDefault`, `repoPrivate` | `GET /projects/:id`. Private only when `visibility == "private"`. |
| `branchExists`, `branchProtected`, `defaultHead`, `refSHA` | `GET /repository/branches/:b`. |
| `fileAt`, `dirAt`, `fileEntry` | `GET /repository/files/:path?ref=` (a 404 means absent; the mode comes from `GET /repository/tree`); `GET /repository/tree?path=&ref=`. |
| `searchCode` | `GET /projects/:id/search?scope=blobs&search=&ref=`. |
| `postComment`, `issueComments`, `pullReviews` | `POST`/`GET …/merge_requests/:iid/notes`. `pullReviews` returns the notes, author and body only, for the marker check (`prreview.go:345-366`). Reads stop after 10 pages (1,000 notes). Past that cap the answer is a transient `forgeError`, which follows today's error path. |
| `postReview(body, event)` | `COMMENT` → a note. `REQUEST_CHANGES` → `POST …/discussions`, an unresolved thread (`TestGitLabReviewEvents`). |

**Quick actions are neutralised.** Every body GAOS sends to GitLab passes through one function,
`glSafeBody` in `gitlab.go`, which runs after today's sanitisers (`defects.go:276-284`, `prbody.go:88-95`).
It applies to notes, discussions, MR descriptions, MR titles, commit messages and `addComment`. The rules
are stated by what GitLab matches (A7):
- **Quick actions.** GitLab runs a quick action only on a line whose first character is `/`. Each such line,
  including one after leading spaces, gets the prefix `` `​` `` plus a space: an empty inline code span
  followed by a space. The first character is then no longer `/`, and the line still reads the same.
- **Mentions.** Every `@` that is followed by a word character is written `&#64;`. That covers users,
  groups, `@all` and `@here` alike.
- **Closing keywords.** In MR descriptions and commit messages, every match of GitLab's default
  closing-pattern keywords (`close`, `closes`, `closed`, `closing`, `fix`, `fixes`, `fixed`, `fixing`,
  `resolve`, `resolves`, `resolved`, `resolving`, `implement`, `implements`, `implemented`, `implementing`,
  any case) that is followed by an issue reference gets a zero-width space before `#` or before the
  project path.

Test `TestGitLabBodiesNoQuickActions` covers each send path with:
- `/approve`, ` /merge`, `/ready`, `/close` and `/label` inside a list;
- `@all` and `@alice`;
- `Closes #1` and `Fixes group/other#2`.

§10 step 5 checks the same strings on a live test MR.

**Review semantics (advisory).**
- Nothing blocks a merge, and no project setting is needed. That matches A5.
- GAOS never approves, resolves or merges. Earlier threads are left for people.
- GAOS's comments on an agent-authored MR (label `ai-assisted`) are the same as on GitHub under BR-61.

**The Brain Town edge** (`braintown_consumer.go`, after `:534`; dependency D1).
- **Required fields.** A GitLab frame must carry `data.gitlab.host`, `data.gitlab.pathWithNamespace` and
  `data.gitlab.projectId`. Without all three it is refused with the new reason `gitlab-frame-incomplete`.
  Of the rest of the frame (`Payload`, `OrgLogin`, `ProductKey`; `braintown_consumer.go:520-524`), GAOS reads
  only the event type, the MR number (`task.id`, which is the MR's `iid`) and the head SHA. It never uses
  `OrgLogin` or `ProductKey` for a GitLab frame.
- **Matching.** The candidate entry is `host + "/" + pathWithNamespace`.
  - It must be listed in some product's `Repos`. That is the same lookup GitHub uses, `ownsRepoKnown`
    (`:685-697`).
  - The frame's `projectId` must equal the pinned id.
  - If either check fails, the frame is skipped as `not-owned`.
- **Result.** On a match, `ev.Org` is `host/namespace…`, `ev.Repo` is the last segment, and `ev.ProjectID` is
  the new `PREvent` field (`braintown_consumer.go:95`).
- **Errors.** When the product list cannot be read, a GitLab frame returns `flowRetry`. The GitHub
  pass-through at `:546-555` is never used for GitLab.
- **`pr.reviewed` from GitLab** is refused in `onReviewed` (`prrevision.go:593`) with the new reason
  `gitlab-unsupported` (`TestGitLabReviewedRefused`).
- Test: `TestGitLabFrameMatch` covers an incomplete frame, a path mismatch, an id mismatch, an unreadable
  product list, a sibling subgroup with the same project name, and a 201-character path.

### 4.4 GitLab tokens (one host; security)

| Variable | Holds |
|---|---|
| `GAOS_GITLAB_HOST` | One host, with no scheme and no port. Empty turns GitLab off. |
| `GAOS_GITLAB_TOKEN_FILE` | The **review** token: a project access token, role **Reporter**, scope `api`. |
| `GAOS_GITLAB_WRITE_TOKEN_FILE` | The **write** token: a project access token, role **Developer**, scope `api`. |
| `GAOS_GITLAB_CA_FILE` | An optional CA bundle, for a private CA. TLS verification cannot be turned off. |

**Loader.** It follows the rules in `github.go:128`:
- the file has mode 0600;
- the value is trimmed and at least 20 characters long;
- only the prefix `glpat-` is accepted, and `gldt-`, `glptt-`, `glrt-`, `glcbt-`, `ghp_`, `github_pat_`, `bt_`
  and `gaos_` are refused;
- the two **token values** must differ, not just the two file paths.

`TestTokenLoaderGitLab` covers these rules.

**Client.** It follows no redirect and sends `PRIVATE-TOKEN` only to `GAOS_GITLAB_HOST`. At start it reads
the expiry of **both** tokens from `GET /personal_access_tokens/self` and logs it.

**What the tokens can do.** If a token leaks, these rights go with it. They are stated here, not enforced
by GAOS.

- **The write token (Developer, `api`)** can:
  - approve MRs;
  - push to, or delete, any unprotected branch, including people's own branches and `qa-auto/*`;
  - create unprotected tags;
  - start pipelines through the API on any unprotected ref, with variables;
  - play manual jobs;
  - deploy to unprotected environments;
  - read job logs and artifacts.
- **The review token (Reporter, `api`)** can comment and open threads on any MR, and read logs and
  artifacts.

The runbook narrows these rights (§8 step 1):
- `main` is protected for Maintainers, for both push and merge;
- every tag (`*`) is protected for Maintainers;
- every environment that deploys is protected.

§10 step 4 checks that the write token gets 403 on each of these.

Quick-action neutralising (§4.3) only governs the text GAOS sends. It does not govern the tokens.

**Egress (`egress.go:360-368`, BR-32).** It gains the GitLab credential family,
`\bgl(?:pat|dt|ptt|rt|cbt|ft|ffct|oas|imt|agent|soat)-[A-Za-z0-9_\-]{20,}` and the legacy runner registration prefix `\bGR1348941[A-Za-z0-9_\-]{20,}`, in class `credentials`. Every GitLab
text passes through the egress check before it enters a context slice: diffs, notes, files, and JUnit
`system_output`. Tests: `TestEgressGitLabFamily` and `TestUnitSystemOutputEgress`.

**Trace (`traffic.go`, BR-66).** It gains:
- the platforms `gitlab` and `gitlab-write` (`:65-74`);
- path templates in `trafficPath` (`:394`): `projects/{id}`, `repository/files/{path}`, `repository/tree`,
  `repository/branches/{branch}`, `repository/commits/{sha}`, `repository/compare`, `merge_requests/{n}`,
  `notes`, `discussions`, `pipelines/{n}` and `jobs`.

`TestTrafficPathGitLab` has one case per template.

**Preconditions.** Every function that takes `tokenKind string` today takes
`tokens forgeTokens{GitHub string; GitLab bool}` instead:
- `autoFixPreconditions` (`autofix.go:142`);
- `validateAutoFix` (`autofix.go:54,117`, called at `handlers_autofix.go:141`);
- `fixEligible` (`autofixpr.go:81,102`, called at `:175,584` from `defectFixer.tokenKind`, which becomes
  `tokens`);
- `Store.SetAutoFix` (`defects.go:711`, its Arcade twin and the `readOnly` twin);
- `Store.RetargetFixPR` (`store.go:204`, `retarget.go:195,225`, the `readOnly` twin at `store.go:562`, and
  the handler call at `handlers_autofix.go:151`);
- `autofix_view.go:866`;
- `retarget.go:183`.

PR 4 also updates the existing tests that pass a string token kind. There are about 16 files, for example
`store_arcade_defects_test.go:54,131,155,167`. The rewrite is mechanical: `tokenKindFine` becomes
`forgeTokens{GitHub: tokenKindFine}`. No assertion changes.

The `AutoFixConfigured` reason (`defects.go:727-730`) prints `token=` from `forgeTokens.GitHub` and adds
`ciGitLab=%t dirs=%s`. `AutoFix.Clone` (`model.go:584-594`) deep-copies `AutomationDirs`.

The rules, each a target repo checked against its own forge:

| Condition | Refusal text |
|---|---|
| A target repo does not parse | "Each target repository must be owner/repo or a path on the configured GitLab host." |
| A GitHub target repo, no GitHub write token | Today's text (`autofix.go:155`) |
| A GitLab target repo, no GitLab write token | "Auto-fix needs the GitLab write token (GAOS_GITLAB_WRITE_TOKEN_FILE)." |
| A GitHub target repo, `CIConfirmed` not given | Today's text (`autofix.go:153`) |
| A GitLab target or automation repo, `CIConfirmedGitLab` not given | "Confirm the GitLab CI statement before switching auto-fix on." |

`TestPreconditionsPerForge` covers each row.

### 4.5 Writes (`commitFiles`; `dashboard/gitlabwrite.go`, new; D-115)

```go
type FileWrite struct {
    Kind      string       // "fix" | "catalog"
    Branch    string       // "gaos/fix-…" | "gaos/catalog-…"; anything else is refused
    ParentSHA string
    Message   string       // fix: carries Trailer; catalog: "[skip ci]" (BR-67), plus Trailer on GitLab only
    Trailer   string       // fix: today's trailer; catalog: "GAOS-Catalog: <epic code>", GitLab only (GitHub's
                           // catalog message stays today's `title + " [skip ci]"`, automationplanner.go:596)
    Files     []FileChange // {Path, Content, Delete}
    Allowed   []string     // catalog: the product's automation repos (today's createCatalogRef guard)
}

type forgeWriter interface {
    head(ctx context.Context, owner, repo, override string) (branch, sha string, err error)
    refSHA(ctx context.Context, owner, repo, branch string) (string, bool, error)
    repoDefault(ctx context.Context, owner, repo string) (string, error)
    repoPrivate(ctx context.Context, owner, repo string) (bool, error)
    fileEntry(ctx context.Context, owner, repo, sha, path string) (ghTreeEntry, error) // errFileAbsent (new sentinel) when absent
    ciFiles(ctx context.Context, owner, repo, sha string) (kind string, files map[string]string, unreadable []string, err error)
    commitFiles(ctx context.Context, owner, repo string, w FileWrite) (sha string, created bool, err error)
    findPR(ctx context.Context, owner, repo, branch string) (int, string, bool, error)
    createPR(ctx context.Context, owner, repo, title, head, base, body string) (int, string, error)
    addLabels(ctx context.Context, owner, repo string, n int, labels []string) error
    addComment(ctx context.Context, owner, repo string, n int, body string) error
    closePR(ctx context.Context, owner, repo string, n int) error
    prState(ctx context.Context, owner, repo string, n int) (string, error)
    deleteRef(ctx context.Context, owner, repo, branch string) error
}
```

- **`fileEntry`** replaces `treeEntry` in the two places it is used:
  - the fix file check (`autofixpr.go:278-280`);
  - the catalog's `catalog-file-exists` refusal (`automationplanner.go:567-571`), which BR-67 keeps.

  GitHub implements it as today's `treeEntry`.
- **`checkReviewFix`** (`autofixpr.go:346`) gets `defectFixer.rd`, a `forgeReader`, instead of `p.gh`.
- **`ciFiles`** wraps `(*ghWriter).workflows` (`githubwrite.go:328`) with kind `github-actions`. For GitLab it
  returns kind `gitlab-ci` (see the CI guard below). It is called by the fix path (`autofixpr.go:296`) and the
  catalog path (`automationplanner.go:571`). The revision path (`prrevision.go:829`) still calls
  `workflows` on `*ghWriter`.
- **`catalogWriter`** (`automationplanner.go:507-521`) becomes the subset {`head`, `repoPrivate`,
  `fileEntry`, `ciFiles`, `commitFiles`, `findPR`, `createPR`, `addLabels`}.

**GitHub `commitFiles`.**
- It is today's code, moved:
  - from `autofixpr.go:357-395` and `adoptOrCreate` (`:437-460`), including `commit` and the tree compare;
  - from `automationplanner.go:583-601`, including `createCatalogRef` with `Allowed`, and today's tolerance
    of an existing catalog ref at `:599`.
- Guard test `TestPrimitivesOnlyInRevision`: a source scan that fails if `createBlob`, `createTree`,
  `createCommit`, `createRef` or `createCatalogRef` is called anywhere outside `githubwrite.go` and the
  revision path.

**GitLab `commitFiles`.**

0. **Guards.** Before anything else, the GitLab `commitFiles` refuses the write in these cases. The GitHub
   `commitFiles` applies the same guards, through `createCatalogRef` and the new path check.
   - The branch is not under `gaos/fix-` or `gaos/catalog-`.
   - `Kind` is `catalog` and either of these holds:
     - the entry is not in `Allowed`;
     - a path is outside `<dir>/docs/test-catalog/`, or lies in the CI file set. `<dir>` may be empty (§4.6).
   - `Kind` is `fix` and a path is in the CI file set or under `<dir>/`.

   Tests: `TestGitLabCommitFilesCreate` and `TestCatalogPathWithDir`.
1. `GET /repository/branches/:Branch`. A 404 goes to step 2; an existing branch goes to step 3.
2. `POST /repository/commits {branch: Branch, start_sha: ParentSHA, commit_message, actions}`. The branch and
   its commit are created together (atomic). Every 4xx is an ordinary failure.
   - If the answer is 400 and a re-read shows the branch now exists, the branch was created between steps 1
     and 2. Go to step 3 (`TestGitLabCreateRace`).
3. **Adoption.** The existing branch is adopted only when all three hold. Otherwise the answer is
   `errRefExists`, and the caller refuses as it does today.
   - `GET /repository/compare?from=ParentSHA&to=<branch>&straight=false`, a merge-base compare, lists
     **exactly** the paths in `Files` and no others. A rename counts under both its old and new path. Because
     the compare runs against the merge base, a base branch that moved since the fix branch was cut does not
     add paths.
   - `fileAt` at the branch head gives the same content for each written path, and absence for each
     deleted one.
   - The head commit's message carries `Trailer`.

   This matches GitHub's whole-tree comparison (`autofixpr.go:449`). The commit author is not checked,
   because GitLab author fields are free text. Tests: `TestGitLabAdoption` (match, extra file, changed
   content, missing trailer, moved base) and `TestGitLabCommitFilesCreate`.

**Other GitLab write methods.**
- `createPR`: `POST /merge_requests` with the title `Draft: …`, `remove_source_branch: true`, the labels, and
  a body passed through `glSafeBody` (`TestGitLabCreatePR`).
- `findPR`: `GET /merge_requests?source_branch=&state=opened`.
- `addLabels`: `PUT {add_labels}`.
- `addComment`: a note, passed through `glSafeBody`.
- `closePR`: `PUT {state_event: close}`.
- `deleteRef`: works only on `gaos/fix-` branches, as on GitHub (`githubwrite.go:448-451`;
  `TestGitLabDeleteRefPrefix`).

**CI guard on GitLab.** It works at two times.

- **When the form is saved** (`validateAutoFix`), static rules only:
  - The built-in forbidden globs (`autofixglob.go:9-13`) gain `.gitlab-ci.yml`, `**/.gitlab-ci.yml` and
    `.gitlab/**`, for every forge.
  - An `AllowedGlobs` entry that can match one of these is refused (`TestGitLabCIForbiddenGlobs`).
- **At write time** (`ciFiles` for `gitlab-ci`, called before `commitFiles`):
  1. Read `ci_config_path` from `GET /projects/:id`. An empty value means `.gitlab-ci.yml`. The write is
     refused if the value contains `@`, `:` or `://`, which mean another project or a URL.
  2. Read the CI file at the parent SHA and resolve its includes recursively, up to 10 files:
     - every include form (a string, an array or a map) is resolved by its kind;
     - a bare string is treated as `local`;
     - `trigger: include: local:` (child pipelines) is followed as well.
  3. The write is refused on any of these:
     - a wildcard include;
     - an include path containing `$`;
     - a `project`, `remote`, `template` or `component` include;
     - `trigger: include: artifact:`;
     - an unreadable file;
     - more than 10 files.
  4. The CI files found are added to the forbidden paths for this write. If the change touches any of them,
     the write is refused with the reason `ci-file`. The same resolver, `glCIFileSet`, is used by `qaMR`
     (§4.6).
  5. Tests: `TestGitLabCIIncludes`, covering a nested include, a string form, a child pipeline, a wildcard,
     a `$` path, an artifact include, a remote include, and a custom or foreign `ci_config_path`.
- **The operator's statement.** A product with a GitLab target **or** automation repo needs
  `AutoFix.CIConfirmedGitLab`, a checkbox named `ciConfirmedGitLab` on the auto-fix form. The text is:

  > "Every CI/CD variable that holds a secret is Protected. Pipelines on unprotected branches (`gaos/*`,
  > `qa-auto/*`) can run only on ephemeral, container- or VM-isolated runners: no shell executor, no mounted
  > Docker socket, and no runner on the host that runs GAOS or holds its secrets. The CI job token of such
  > a pipeline may read only what a Developer may read."

  This replaces, for GitLab, the disposable-VM property GitHub Actions gives (D-105). §10 step 4 lists the
  runners eligible for `gaos/*` and records each one's executor.

  `CIConfirmed` remains the GitHub statement.
- **Catalog commits.**
  - They carry `[skip ci]`, as BR-67 requires. On GitLab this skips the push pipeline and the MR pipeline of
    that commit (§10 step 7 checks it).
  - Unlike on GitHub, GAOS cannot read which other triggers would run with secrets. So
    `ciSecretsRiskSkipCI` (`autofixcheck.go:701`) defers to `CIConfirmedGitLab` for `gitlab-ci`, and BR-67
    is amended to say so.

### 4.6 The monorepo (D-116)

**The setting.** `AutoFix.AutomationDirs map[string]string` maps a lower-case entry to a relative directory,
for example `automation`.
- **Valid values:** 1 to 4 segments of `[a-z0-9_-]{1,32}`, joined by `/`.
- **Only for automation repos:** a directory may be set only for a repo listed in `AutomationRepos`.
- **Saved with the rest of the form:** it is saved by the auto-fix form (`handlers_autofix.go:65-105`), which
  already records `AutoFixConfigured` (`defects.go:727-732`).
- **Form field:** `automationDirs` is a textarea read through `formLines`. Each line is `<entry> <dir>`,
  separated by a single space. A line that does not parse is refused with "Each automation directory line is
  '<repository> <directory>'." A directory that is invalid, or set for a repo outside `AutomationRepos`, is
  refused with "The automation directory of <repo> is invalid."

This is a new field on an existing write route, not a new route. Test: `TestAutomationDirValidation`.

**Which repos count as automation-only.**
`automationOnly(af, repo) = containsFold(af.AutomationRepos, repo) && af.AutomationDirs[lower(repo)] == ""`
replaces `containsFold(af.AutomationRepos, …)` at `reviewdefect.go:106,239`, `prrevision.go:233` and
`unitchecks.go:111` (`TestAutomationOnly`).

**Fix path guard.** For a repo with a directory, `<dir>/**` joins the forbidden globs of every fix write.
`validateAutoFix` refuses an `AllowedGlobs` entry that can match a path under the directory
(`TestFixRefusesAutomationDir`).

**QA-MR classification** is a pure function over the file list:

```go
// true only when every Filename AND every non-empty PreviousFilename is under dir/,
// and none of them is in the CI file set (glCIFileSet / the GitHub workflows, at the MR's base)
func qaMR(files []ghFile, dir string, ciSet map[string]bool) bool
```

It is computed in `prFlow.handle` (`prflow.go:474`) for a repo that has a directory. The result is carried
into planning as a new field, `PREvent.QA` (`QAUnknown`, `QAYes`, `QANo`). `prCardsFor` (`prflow.go:80-98`)
reads it.

**On `pr.opened`:**
1. Read the files. The outcome depends on the read:
   - a transient error gives `flowRetry`;
   - `errTooManyFiles`, which is deterministic, gives `QANo`;
   - otherwise, compute `qaMR`.
2. For `QAYes`, `prCardsFor` returns nothing. `prFlow` writes no PR row; the QA tool path (`qajobs.go:542`)
   stays the only writer of `qa` rows.
3. For `QANo`, planning proceeds as today.

**On `pr.merged`,** before `plantUnitWatch` (`prflow.go:491-505`):
1. Read the files again and compute `qaMR` again. A transient error gives `flowRetry`. `errTooManyFiles`
   gives `QANo`.
2. For `QAYes`, nothing is planted and nothing is planned. If a `qa` row from the QA tool exists, its own
   transition plans the merged-spec run (`pullrequests.go:242-246`, `mergedrun.go:54`) as today. An MR a
   person opened has no such row and gets nothing, which is correct because its content is automation only.
3. For `QANo`, the unit watch is planted and the merged cards are planned as today.
   - **Review at merge.** If no review card or review row exists for the MR, which happens when it was
     `QAYes` at open, `prCardsFor` adds one review spec with mode `merged`. The moot-cancel at
     `prflow.go:253-277` leaves it alone.
   - **What a `merged` review does.** It posts comments only: no review fix, no review defect, and no
     unresolved thread. It records the skip reason `merged-review`.

**The cost.** There is one extra file read per MR open and per merge, on a repo that has a directory. The
reviewer already reads the files on open, so the two reads are cached together.

There is no stored kind change and no new event type. `TestQAMRClassification` covers:
- all files inside the directory;
- one file outside;
- a rename from outside into the directory;
- a CI file inside the directory;
- application code pushed after open, then merge (review at merge, unit watch);
- a transient read failure;
- a file list that is too large.

**Bundle and backfill writers.** `bundles.go:399` and `pullrequests.go:352,378` write review rows. For a repo
with a directory, each of them first computes `qaMR`. A `QAYes` MR is skipped. A read failure falls back to
today's behaviour, writing the review row. That row only adds a review where none was needed: the merge path
still classifies by files.

**Catalog path.** `planEpicPath` (`automationplanner.go:376`) stays as it is. The planner strips `<dir>/`,
matches the rest, and writes to `<dir>/` + path. Three strings change:
- the error at `:461`: "the epic path is not under <dir>/docs/test-catalog/", or today's text when no
  directory is set;
- the prompt lines at `:291` and `:403`: `docs/test-catalog/` becomes `<dir>/docs/test-catalog/`.

Test: `TestCatalogPathWithDir`.

### 4.7 E2E for the product

No code change. `RepoKinds` (`repokinds.go`) gives the repo `fullstack`.

The QA tool opens spec MRs. It cannot open one on GitLab today: qa-automation-tools
`ai-backend/internal/services/repopool/worktree.go:289-306` returns `ErrNotGitHub` (dependency D2). Until D2
ships, an e2e card on the GitLab product runs and reports the cases that already exist, and "create" mode
fails with the QA tool's reason.

### 4.8 Unit source `gitlab-pipeline` (D-117, extends D-106)

**Settings.**
- `model.go:472` gains `unitSourceGitLab = "gitlab-pipeline"`.
- `SourceName()` (`:476`) returns it, instead of falling back to `github-actions` (`TestUnitSourceName`).
- For this source, `CheckName` is the **job** name and `Workflow` is unused.

**The forge check** runs in `SetUnitChecks`, which has the product:
- `gitlab-pipeline` requires every fix-target repo to be on GitLab;
- `github-actions` requires every fix-target repo to be on GitHub;
- Jenkins requires neither.

A product with fix targets on both forges can therefore only use Jenkins. Test: `TestSetUnitChecksForge`.

**The watch.** The schema does not change. For `gitlab-pipeline`, the watch is planted from `pr.merged` with
`UnitWatch.SHA` = the MR's **head** SHA, and the `SHA` field comment (`unitchecks.go:74`) says so. The key
stays unique per merged MR.

**The poll** (`dashboard/gitlabunit.go`) is a method reached as `fixPRPoller.fg.gitlab()` (§4.2). It is
**not** part of `forgeReader`. `unitpoll.go:146` dispatches to it by source, and the GitHub poll keeps
`fg.github()`. Each poll:

1. Re-reads the MR (`pullRequest`, using `UnitWatch.PR`) to get `source_branch` and its MR `iid`.
2. Lists `GET /projects/:id/pipelines?sha=<SHA>&order_by=id&sort=desc` and keeps the pipelines that run this
   SHA for this MR (A8):
   - a branch pipeline (`source=push`, `ref=<source_branch>`);
   - a detached MR pipeline (`source=merge_request_event`, `ref=refs/merge-requests/<iid>/head`).

   Both test the same tree, so the newest of them decides. If there is none, today's `unitNoRun` path
   applies. If more than one exists and an older one failed this job, the outcome note says
   `superseded-after-failure`.
3. Calls `GET /pipelines/:pid/jobs?include_retried=true` and keeps the jobs named `CheckName`.
   - If there are none, the result is inconclusive.
   - The latest attempt decides.
   - If an earlier attempt failed, the outcome note says `retried-after-failure`, and the unit defect, if
     any, says so too.
4. Maps the latest attempt's status:

   | Job status | Outcome |
   |---|---|
   | `created`, `pending`, `running`, `waiting_for_resource` | retry on today's schedule |
   | `success` | passed, plus the retry note if any |
   | `failed` | go to step 5 |
   | `canceled`, `skipped`, `manual` | inconclusive |

5. Calls `GET /pipelines/:pid/test_report` and turns each failed case into a `ghAnnotation`: name,
   class name, file and `system_output`. The output is cut to 4 KiB and passed through the egress check.
   - `unitFinish` does not change.
   - A failed job with no report follows today's "did not report" path.

Tests: `TestGitLabUnitPicksNewestBranchPipeline`, `TestGitLabUnitJobStates` and `TestGitLabUnitTestReport`.

**What this tests.** The branch before the merge, not the merged `main`. A conflict that exists only in the
merge result is not seen. BR-65 is amended.

### 4.9 Not in this design

- **The revision loop on GitLab.** GitLab sends review comments as `issue.commented` and approvals as
  `pr.reviewed` (A1), the reverse of what D-112 assumes. The loop stays off for GitLab (§4.3) and gets its
  own design.
- **A `Master.Repos` editor.** The GitLab entry is written by the seed, or by an ArcadeDB update with the
  dashboard stopped (§8 step 4).

## 5. Settings

| Setting | Where | Default |
|---|---|---|
| `GAOS_GITLAB_HOST`, `GAOS_GITLAB_TOKEN_FILE`, `GAOS_GITLAB_WRITE_TOKEN_FILE`, `GAOS_GITLAB_CA_FILE` | env (`deploy/stacks/compose.prod.yaml`; the override list in `deploy/rebuild-restart.sh`) | empty, meaning off |
| `BRAIN_TOWN_CONSUMER_KINDS` | env | `github` (unchanged) |
| `AutoFix.AutomationDirs`, `AutoFix.CIConfirmedGitLab` | auto-fix form | empty / false |
| `UnitChecks.Source = gitlab-pipeline` | unit form (`POST /products/{id}/autofix/unit`) | `github-actions` |

## 6. Phases

Each phase is one PR, in its own worktree, merged before the next one starts.

**Every PR's exit condition**, besides its own tests:

- `cd dashboard && go vet ./... && go test ./...` passes.
- `cd pustaka && go run . check ./docs` passes.
- §10 step 9 passes after deploy: a GitHub PR still gets its review.

| PR | Version | Content | Its own exit condition |
|---|---|---|---|
| 1 | v0.76.0 | §4.1, plus §4.2 with GitHub only; `commitFiles`, `fileEntry` and `ciFiles` on GitHub. **No behaviour change** for entries the old regexp accepts. | Existing tests change only as §4.2 lists (fakes, no assertions). New tests: `TestGhOwnerRepoUnchangedForGitHub`, `TestParseRepo`, `TestKeysRoundTripNestedRepo`, `TestPRURLRoundTrip`, `TestNoTokenPathsStillSkip`, `TestForgeHasTypedNil`, `TestNoNewConcreteForgeHolder`, `TestPrimitivesOnlyInRevision`, `TestDefectFixerFallsBackToGh`. |
| 2 | v0.77.0 | §4.3, §4.4 (review token), the consumer edge and project pinning. **Needs D1.** | New tests: `TestGitLabRefusesOldVersion`, `TestGitLabProjectPin`, `TestGitLabPullRequestMapping`, `TestGitLabAssociation`, `TestGitLabTooManyFiles`, `TestGitLabHostileNames`, `TestGitLabReviewEvents`, `TestGitLabBodiesNoQuickActions`, `TestGitLabReviewedRefused`, `TestGitLabFrameMatch`, `TestTokenLoaderGitLab`, `TestEgressGitLabFamily`, `TestTrafficPathGitLab`. Then §10 steps 1, 2, 3 and 5. |
| 3 | v0.78.0 | §4.6. Independent of the forge; tested with GitHub fakes and the GitLab fake. | New tests: `TestAutomationDirValidation`, `TestAutomationOnly`, `TestFixRefusesAutomationDir`, `TestQAMRClassification`, `TestCatalogPathWithDir`. Then §10 step 6. |
| 4 | v0.79.0 | §4.5, the write token, the GitLab CI guard and the `forgeTokens` signatures. | Existing token-kind tests are rewritten mechanically (§4.4). New tests: `TestGitLabCommitFilesCreate`, `TestGitLabCreateRace`, `TestGitLabAdoption`, `TestGitLabCreatePR`, `TestGitLabDeleteRefPrefix`, `TestGitLabCIForbiddenGlobs`, `TestGitLabCIIncludes`, `TestPreconditionsPerForge`. Then §10 steps 4 and 7. |
| 5 | v0.80.0 | §4.8. | New tests: `TestUnitSourceName`, `TestSetUnitChecksForge`, `TestGitLabUnitPicksNewestBranchPipeline`, `TestGitLabUnitJobStates`, `TestGitLabUnitTestReport`, `TestUnitSystemOutputEgress`. Then §10 step 8. |

Agents are assigned to the GitLab product as each PR lands:

| After | Agents |
|---|---|
| PR 2 | a-10 (reviewer), a-12 (triager), a-14 (test planner) |
| PR 3 | a-5 and a-6 (e2e cards). Until then, an automation MR in the monorepo is reviewed like any other MR. |
| PR 4 | a-13 (fixer), a-15 (automation planner) |
| PR 5 | a-11 (unit-test watcher) |

## 7. The change list, by PR

**PR 1.**
- New files:
  - `dashboard/repoid.go`, `dashboard/forge.go`, each with its `_test.go`.
- Changed files:
  - `github.go`: `ghOwnerRepo` body, error alias, `ghFile.PreviousFilename`.
  - `githubwrite.go`: `commitFiles`, `fileEntry`, `ciFiles`, `ghCommitFilesFromPrimitives`.
  - `autofixpr.go`, `automationplanner.go`: call the new methods; the new holders.
  - `defects.go`, `autofix_view.go`, `defecttriage.go`, `prview.go`, `pullrequests.go`, `retarget.go`,
    `unitchecks.go`, `unitdefect.go`, `unitresults.go`: `repoOK`.
  - `publicurl.go`, `qajobs.go`, `testplanner.go`, `prtemplate.go`, `api_tasks.go`, `bundles.go`: URLs and
    references.
  - `prflow.go`, `prreview.go`, `reviewdefect.go`, `notify.go`, `handlers_autofix.go`, `handlers_prs.go`,
    `unitpoll.go`, `fixprpoll.go`, `qajobs.go`: the §4.2 dispositions.
  - `main.go`: wiring.
  - The tests listed in §4.2: `automationplanner_test.go`, `fixpr_test.go`, `reviewdefect_test.go`,
    `prrevision_test.go`.

**PR 2.**
- New files:
  - `dashboard/gitlab.go`, with its `_test.go`.
  - `pustaka/docs/integrations/gitlab.html`, with placeholder names only (`gitlab.example.com`,
    `acme/route-api`, D-085), and its TOC entry in `pustaka/docs/assets/toc/integrations.js`.
- Changed files:
  - `braintown_consumer.go`: the GitLab edge, `PREvent.ProjectID`.
  - `prrevision.go`: the refusal `gitlab-unsupported`.
  - `model.go`: `Master.GitLabProjects`.
  - `store.go`, `store_mem.go`, `store_arcade.go`: `PinGitLabProject` and the property.
  - `egress.go`, `traffic.go`, `integrations.go`.
  - Deploy:
    - `deploy/stacks/compose.prod.yaml` and `deploy/stacks/compose.dev.yaml`:
      - environment `GAOS_GITLAB_HOST`;
      - secrets `gitlab_token` → `/run/secrets/gitlab-token` and `gitlab_ca` → `/run/secrets/gitlab-ca`,
        the same pattern as the GitHub token at `compose.prod.yaml:187,212`;
      - `GAOS_GITLAB_TOKEN_FILE=/run/secrets/gitlab-token`.
    - `deploy/stacks/dashboard.env.example`: the four variables, empty.
    - `deploy/rebuild-restart.sh`: `GAOS_GITLAB_HOST` joins the per-instance override list (`:95-104`);
      the file variables do not, because their paths are fixed.

**PR 3.**
- Changed files:
  - `model.go`: `AutomationDirs`, and `Clone`.
  - `autofix.go`: validation.
  - `autofixglob.go`.
  - `reviewdefect.go`, `prrevision.go`, `unitchecks.go`: `automationOnly`.
  - `prflow.go`: `PREvent.QA`, the merged review spec.
  - `bundles.go`, `pullrequests.go`: `qaMR` in the writers.
  - `automationplanner.go`: the catalog prefix.
  - `handlers_autofix.go`, `autofix_view.go`: the `automationDirs` field.
  - `defects.go`: the reason keys.

**PR 4.**
- New files:
  - `dashboard/gitlabwrite.go`, with its `_test.go`.
- Changed files:
  - `autofix.go`, `autofixpr.go`, `retarget.go`, `store.go`, `store_mem.go`, `store_arcade.go`,
    `handlers_autofix.go`, `autofix_view.go`, `defects.go`: `forgeTokens`, `CIConfirmedGitLab`.
  - `autofixcheck.go`, `autofixglob.go`: the GitLab CI guard.
  - The token-kind tests (§4.4).
  - Deploy: the write-token secret `gitlab_write_token` → `/run/secrets/gitlab-write-token` in both compose
    files.

**PR 5.**
- New files:
  - `dashboard/gitlabunit.go`, with its `_test.go`.
- Changed files:
  - `model.go`: `unitSourceGitLab`, `SourceName`.
  - `unitchecks.go`: `SetUnitChecks`.
  - `unitpoll.go`: dispatch.
  - `fixprpoll.go`: the `fg` field.

There is **no DDL change and no new event type** in any PR.

**Every PR** updates `pustaka/docs/changelog.html` and the registers below that belong to it.

**Registers by PR.**

| PR | Decision log (`pustaka/docs/product/decision-log.html`) | BRD (`pustaka/docs/product/brd.html`) | Docs pages |
|---|---|---|---|
| 1 | D-113 | BR-68 amended (the forge's PR URLs) | — |
| 2 | D-114; D-102 (3) marked "advisory on GitLab" | BR-70, BR-71; BR-61, BR-63, BR-66 amended | `integrations/gitlab.html` (new), `pr-agents.html`, `agents.html`, `brain-town-consumer.html`, `traffic.html`, `pustaka/docs/infra/environments.html` |
| 3 | D-116; D-111 marked "amended by D-116" | BR-72; BR-60 and BR-67 (catalog under `<dir>/`) amended | `autofix.html` |
| 4 | D-115 | BR-67 amended (GitLab CI statement, `private` visibility) | `autofix.html` |
| 5 | D-117; D-106 marked "extended by D-117" | BR-65 amended | `agents.html` (unit section) |

**The new BRD rules:**
- **BR-70.** A repository is `owner/repo` on GitHub, or `<host>/<path>` on the one configured GitLab host. The
  GitLab project id is pinned on the product and refused if it changes. A forge with no token is skipped
  exactly as before.
- **BR-71.** On GitLab, GAOS's review is advisory: a note, or an unresolved thread for a medium or worse
  finding. GAOS never approves, resolves or merges. Every text GAOS sends to GitLab has its quick actions,
  mentions and closing keywords neutralised.
- **BR-72.** In a monorepo with an automation directory, an MR is a QA MR only when every changed path, old
  and new, is in that directory and none is a CI file. This is decided at open and again at merge. A fix
  never writes into that directory or into a CI file of either forge.

**The amendments:**
- **BR-60:** "…except by the automation planner, under BR-67" becomes "…except by the automation planner,
  under BR-67, and by fixes outside `<dir>/` in a repository that is also a fix target, under BR-72".
- **BR-61:** "asks GitHub for changes" becomes "asks the forge for changes (GitHub: request-changes review;
  GitLab: an unresolved thread, advisory); a review planned at merge comments only".
- **BR-63:** "GitHub logins" becomes "forge logins (GitLab ones carry `gitlab:`)".
- **BR-65:** on `gitlab-pipeline`, the check is the job of the newest pipeline of the MR's last head commit (a
  branch or MR pipeline), not of the merge commit. A retry or a newer pipeline after a failure is noted.
- **BR-66:** adds the GitLab path templates.
- **BR-67:** three changes:
  - `<dir>/docs/test-catalog/` is the catalog path in an automation repo that has a directory;
  - a GitLab project is private only at visibility `private`;
  - on GitLab, the "workflow on another trigger with secrets" refusal is replaced by the GitLab CI statement,
    runner isolation included.
- **BR-68:** "GitHub pull-request URLs" becomes "the forge's pull-request URLs".

**QA test plan** (`pustaka/docs/product/qa-test-plan.html`). One TC per test named in §6, in order, then one
per live step:

| Source | TCs | Count |
|---|---|---|
| PR 1 tests | TC-954 … TC-962 | 9 |
| PR 2 tests | TC-963 … TC-975 | 13 |
| PR 3 tests | TC-976 … TC-980 | 5 |
| PR 4 tests | TC-981 … TC-988 | 8 |
| PR 5 tests | TC-989 … TC-994 | 6 |
| Live steps 1–9 | TC-995 … TC-1003 | 9 |

That is 41 tests and 9 live steps, 50 TCs in all.

**Dependencies outside GAOS:**
- **D1 (Brain Town), before PR 2.**
  - The GitLab envelope's `data` gains `gitlab.host`, `gitlab.pathWithNamespace` and `gitlab.projectId`.
    The host is taken from the integration's **configured** instance, not from a header.
  - A hook whose project is outside the integration's configured namespace is refused (brain-town
    `backend/internal/gitlab/handler.go`, next to `:131-140`).
  - If A6 does not hold, the draft-to-ready MR `update` is mapped to `pr.opened`.
- **D2 (QA tool), before e2e "create" works on GitLab.** A GitLab MR opener next to `worktree.go:289-306`.
- **In the product repository:** the test job runs in branch or MR pipelines on the head commit (A8) and
  publishes JUnit (`artifacts:reports:junit`, `when: always`).

## 8. Runbook for the GitLab product

Each step names the PR it needs.

1. **(PR 2) GitLab project.**
   - Create the review token: a project access token, role Reporter, scope `api`, with an expiry.
   - Protect `main`: "Allowed to push" and "Allowed to merge" both set to Maintainers.
   - Protect all tags (`*`) for Maintainers.
   - Protect every environment that deploys.
   - Leave `gaos/*` and `qa-auto/*` unprotected. GitLab CE cannot limit a branch to particular bot users, so
     GAOS checks those branches itself: adoption compares the whole diff (§4.5), and QA classification looks
     at files (§4.6).
2. **(PR 2, needs D1) Brain Town.**
   - Add a GitLab integration for the group.
   - Add a webhook on the project with **Merge request events** only.
   - Add a consumer scope for this GAOS instance: `kinds:["gitlab"]`, with types `pr.opened`, `pr.merged`
     and `pr.closed`.
3. **(PR 2) GAOS environment.**
   - Set `GAOS_GITLAB_HOST`.
   - Put the review token in the `gitlab_token` secret file (0600).
   - Set `BRAIN_TOWN_CONSUMER_*`, with `KINDS` including `gitlab`.
   - Add the product to `GAOS_API_QA_PRODUCTS` and `GAOS_API_AUTORUN_PRODUCTS`.
   - Redeploy.
4. **(PR 2) Product entry.**
   - Set `Master.Repos` to the full GitLab entry, through the seed or an ArcadeDB update.
   - The project id pins itself on first use. To clear a pin after a deliberate project move, remove that
     entry from the product's `gitLabProjects` property with the dashboard stopped.
5. **(PR 3) Repo kind and auto-fix repos.**
   - Repo kind: `fullstack`.
   - Auto-fix: the target repo and the automation repo are both the project; `automationDirs` is the line
     `<entry> automation`.
6. **(PR 4) Write token and CI.**
   - Create the write token: Developer, `api`, with an expiry, in the `gitlab_write_token` secret.
   - Set the allowed globs to the application code only. Base: `main`.
   - Make every secret CI/CD variable Protected.
   - Make sure only isolated runners take jobs on unprotected branches (see the statement in §4.5).
   - Then tick `ciConfirmedGitLab`.
   - Switch `Enabled` on last.
7. **(PR 5) Unit checks.**
   - Set the source to `gitlab-pipeline`, with the test job's name.
   - The test job runs on branch or MR pipelines and publishes JUnit.
8. **(each PR)** Assign the agents that §6 lists for that PR.

## 9. Risks and their residue

- **R1. Matching depends on D1.** Until D1 ships, GitLab frames are refused. Nothing is guessed.
- **R2. The GitLab CI guard is weaker than GitHub's.** GAOS cannot read CI/CD variables, the scope of the job
  token or the runner setup. The guard is three things together:
  - forbidden CI files, including resolved local and child includes;
  - refusal of every include that is not local;
  - the operator's statement, which covers runner isolation.

  OQ-40 (`pustaka/docs/product/open-questions.html:126`, "fork instead of same-repo branch") remains the
  stronger option and is not answered here.
- **R3. Unit checks test the branch, not the merge** (§4.8, A5). A job that was retried, or a pipeline that
  was superseded, after a failure is noted as such, not hidden.
- **R4. `gaos/*` and `qa-auto/*` are unprotected.** Adoption refuses any extra or changed path. A commit
  pushed after GAOS opened its draft shows in the MR but is not flagged. The MR stays a draft, and a person
  merges it.
- **R5. A3 false.** If it is false, pushed merges emit no `pr.merged`. §10 step 3 detects this, and the
  fallback is to merge through the GitLab UI.
- **R6. Tokens expire,** after a year at most. Both expiries are logged at start.
- **R7. Quick actions in text GAOS does not write.** A person's own note can still run `/approve`. That is
  GitLab's normal behaviour.
- **R8. A7 false.** If GitLab still acts on the neutralised text, PR 2 does not merge until the encoding in
  §4.3 is changed and §10 step 5 passes.

## 10. Live verification

1. `GET /api/v4/version`, called with the review token, answers 15.7 or later, and the token starts with
   `glpat-` (A4).
2. With D1 deployed, Brain Town shows `pr.opened` for a test MR, carrying host, full path and project id. A
   test MR opened as `Draft:` and then marked ready also shows `pr.opened` (A6).
3. Merge a test MR the product's usual way. Brain Town shows `pr.merged` (A3), the merge SHA has no pipeline
   (A5), and the MR's head SHA has a branch or MR pipeline that runs the test job (A8).
4. The write token gets 403 on each of these: a push to `main`, an MR merge into `main`, a tag creation, and
   a deploy to a protected environment. A Maintainer lists the runners eligible for unprotected branches and
   records each one's executor; each must be ephemeral and isolated (§4.5).
5. After PR 2:
   - The test MR gets one note or one thread from the review bot, and a triage card. A replayed frame plans
     nothing a second time.
   - A frame for a project with the same name in another subgroup is skipped.
   - A7: a GAOS comment that contains `/approve`, `/close` (also indented inside a list), `@all`, a user
     mention and `Closes #1` approves nothing, closes nothing and notifies no one.
6. After PR 3:
   - An MR that touches only `automation/**` plans no review card and writes no review row.
   - The same MR with `server/**` pushed after open is reviewed at merge and gets a unit watch.
   - e2e cards are planned for an application MR.
7. After PR 4:
   - A defect yields a draft `gaos/fix-*` MR that touches only allowed globs.
   - A second run adopts that branch.
   - An extra file pushed onto the branch makes adoption refuse.
   - A catalog MR starts no pipeline.
8. After PR 5: a failing unit test on a merged MR becomes a unit defect.
9. After each deploy: a GitHub PR on a GitHub product still gets its review (regression check).

## 11. Alternatives rejected

- **Push-mirror the GitLab project to GitHub.** Reviews and fix PRs would land on a mirror nobody works in.
- **Clone and push with git.** GAOS has no working tree (`githubwrite.go` writes objects remotely). Cloning
  would add disk, credentials on a command line and a second write path to secure.
- **A GitLab webhook receiver in GAOS.** Brain Town already receives and normalises the hook (A1). A second
  receiver would duplicate de-duplication and secrets.
- **Rebuild the repo from (top group, last segment) without D1.** Two projects with the same name in
  different subgroups would collide (round 1, SEC-1).
- **Several GitLab hosts.** Nobody needs it. The host stays inside the entry, so adding one later needs no
  data migration.
- **A GitLab client library.** `dashboard/` uses the standard library only (`dashboard/go.mod`).
- **Unit results pushed to D-106's `POST /api/v1/products/{id}/unit-results`** (`unitresults.go:34-90`).
  The head's pipeline finishes **before** the merge, when no watch exists yet, and a push needs a GAOS
  credential inside the product's CI.
- **Branch pipelines only.** Many GitLab projects run MR pipelines only (`workflow:rules`). Both kinds test
  the same tree on the head SHA, so §4.8 reads either.
- **The `/changes` fallback below 15.7.** §10 step 1 checks the version first.
- **Re-classifying stored PR rows with an event.** GAOS receives no MR "sync" event. The classification is
  computed again at merge instead (§4.6).
- **Pinning the project id in memory only.** A path swap would be accepted at the next start (round 3,
  SEC-3).

## 12. Non-goals

- The revision loop (D-112) on GitLab, and the GitHub-only revision write path (§4.9).
- The QA tool's GitLab MR support (D2).
- GitLab.com specifics, group webhooks, merge trains, approval rules and resolving threads.
- A `Master.Repos` editor, and an editor for pinned project ids.
- More than one GitLab project per **project** access token. A group access token serves a group's projects
  with no change in GAOS.
- Renaming `Contact.GitHubLogin`. GitLab logins are stored in it as `gitlab:<username>`, so they never
  collide with GitHub logins.
- Unit checks for a product whose fix targets span both forges, except through Jenkins (§4.8).
- The BRD's option (E) (`brd.html`, "Connector pack — issue trackers, forges"). That concerns *paid*
  connector packs. This design supports the operator's own product and does not settle it.

## 13. Round 1 triage

Report sources:
- **cmp** = `gitlab-forge-review-1.md`, comprehension lens
- **zo** = the same file, zoom-out lens
- **cr** = the same file, critic lens
- **rd** = the same file, readiness lens
- **SEC** = `gitlab-forge-security-review-1.md`

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| rd: router "no token" premise false | Blocker | PROPOSE FIX | §4.2 per-repo `reader`/`writer` with nil semantics, the site table, `TestNoTokenPathsStillSkip` |
| rd: interfaces vs `commitFiles` | Blocker | PROPOSE FIX | §4.5 exact `forgeWriter`, the `catalogWriter` replacement, revision path untouched |
| zo: never-nil router | Blocker | PROPOSE FIX | same as the rd Blocker |
| cr: BRs contradicted, none amended | Blocker | PROPOSE FIX | §7 amends BR-61, 63, 65, 66, 67, 68 |
| rd: `ciFiles` does not exist | Major | PROPOSE FIX | §4.5 defines it as a wrapper of `workflows`, with its callers |
| rd: change list incomplete | Major | PROPOSE FIX | §1 and §7 name every file |
| rd: `Master.Repos` write path | Major | PROPOSE FIX | editor dropped (§4.9); seed or ArcadeDB update |
| rd: `autoFixPreconditions` per forge | Major | PROPOSE FIX | §4.4 signature, message, callers |
| rd: fork fields for non-forks | Major | PROPOSE FIX | §4.3; five checks; anchor corrected to `:615` |
| rd: pipeline selection | Major | PROPOSE FIX | §4.8 filters and newest branch pipeline |
| rd: 400 means branch exists | Major | PROPOSE FIX | §4.5 branch read first; contents via `fileAt` |
| rd: per-PR tests and exit conditions | Major | PROPOSE FIX | §6 exit column |
| rd: `planEpicPath` dynamic | Major | PROPOSE FIX | §4.6 strip then match; exact strings |
| rd: classification read and race | Major | PROPOSE FIX | §4.6 retry, too large → review, writers listed |
| zo: `commitFiles` drops guards, revision | Major | PROPOSE FIX | `Allowed` and branch prefixes kept; revision not moved |
| zo: several hosts speculative | Major | PROPOSE FIX | one host (§4.4, §11) |
| zo: Brain Town lookup | Major | PROPOSE FIX | D1 is now a dependency; exact match |
| zo: reads only the revision loop needs | Major | PROPOSE FIX | `reviewComments` and `collaboratorPermission` stay GitHub-only |
| zo: fallbacks and extras | Major | PROPOSE FIX | `/changes`, variable listing and expiry chip dropped |
| zo: D-106 push route not weighed | Major | PROPOSE FIX | §11 weighs it; head semantics recorded in D-117 and BR-65 |
| zo: `host:username` contacts | Major | PROPOSE FIX | bare username (§12) |
| cmp: `errNoForge` vs nil | Major | PROPOSE FIX | §4.2 |
| cmp: head and base names | Major | PROPOSE FIX | §4.3 |
| cmp: contact login never matches | Major | PROPOSE FIX | bare username |
| cmp: classification read failure | Major | PROPOSE FIX | §4.6 |
| cmp: no head SHA for the poller | Major | PROPOSE FIX | `UnitWatch.headSha`, schema 25 |
| cmp: one `CIConfirmed`, two meanings | Major | PROPOSE FIX | `CIConfirmedGitLab` with its own text |
| cr: `errNoForge` | Major | PROPOSE FIX | §4.2 |
| cr: interface inventory incomplete | Major | PROPOSE FIX | §4.2 table, wiring lines, guard test |
| cr: `ghPR` fork mapping | Major | PROPOSE FIX | §4.3 |
| cr: Brain Town unknown case | Major | PROPOSE FIX | GitLab frame → retry, never pass-through |
| cr: QA-MR bypass | Major | PROPOSE FIX | files only, re-classification one way, branch prefix dropped |
| cr: GitLab CI files not forbidden | Major | PROPOSE FIX | §4.5 built-in globs for every forge |
| cr: CI guard cannot be enforced | Major | PROPOSE FIX | the protected-branch check is dropped; the guard is forbidden files, includes and the statement (R2) |
| cr: review blocking under local merges | Major | PROPOSE FIX | the operator chose advisory (D-114); human threads no longer mapped |
| cr: unit reads wrong commit | Major | PROPOSE FIX | `MergeCommitSHA` never falls back to the head; newest branch pipeline |
| cr: notifications never find a contact | Major | PROPOSE FIX | bare username |
| cr: trace leaks file names | Major | PROPOSE FIX | §4.4 GitLab templates and test |
| cr: `internal` treated as private | Major | PROPOSE FIX | only `private` counts as private |
| SEC-1 frame matching | High | PROPOSE FIX | D1, exact match, project id re-checked |
| SEC-2 branch prefix bypass | High | PROPOSE FIX | files only |
| SEC-3 CI files not forbidden | High | PROPOSE FIX | built-in globs, include refusal |
| SEC-4 write-token rights | High | PROPOSE FIX | §4.4 states them; §8 protects `main`; §10 step 4 |
| SEC-5 CI guard and includes | Medium | PROPOSE FIX | non-local includes refused; OQ-40 cited (R2) |
| SEC-6 association errors | Medium | PROPOSE FIX | only 404 → NONE; never empty |
| SEC-7 GitLab secret family | Medium | PROPOSE FIX | detector family, custom prefix, `system_output` through egress |
| SEC-8 `Repos` field surface | Medium | PROPOSE FIX | the field is dropped (§4.9) |
| SEC-9 URL encoding | Low | PROPOSE FIX | §4.3 `PathEscape`, ref validation, test |
| SEC-10 slug collision | Low | PROPOSE FIX | one host, no slugs |
| SEC-11 foreign commits | Low | PROPOSE FIX | adoption requires the bot as author; residue in R4 |
| SEC-12 private host in docs | Low | PROPOSE FIX | placeholders only (§7) |
| Nits: count 45 → 44; files named; `prtemplate.go`; §7 → §8 references; host port; type alias direction; runbook per PR; webhook events; glossary; BRD option (E); automation repos in the lookup; `deleteRef` prefixes; `validateUnitChecks` place; dead fast-forward; TC range; contacts | Nit | PROPOSE FIX | each one fixed in place |
| cmp: PR 1 normalises `github.com/o/r` | Nit | PROPOSE FIX | normalisation removed; PR 1 has no behaviour change |

## 14. Round 2 triage

Report sources:

| Code | Lens | File |
|---|---|---|
| zo | zoom-out | `gitlab-forge-review-2.md` |
| cr | critic | `gitlab-forge-review-2.md` |
| rd | readiness | `gitlab-forge-review-2.md` |
| SEC | security | `gitlab-forge-security-review-2.md` |

Round 2 ran the four lenses that raised a Blocker or a High in round 1. Comprehension had no Blocker and was not re-run.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| rd: holder table misstates the types; conflicts with PR 1's exit condition | Blocker | PROPOSE FIX | §4.2: field types unchanged; `forgeHas` replaces nil checks; fakes still fit; no test changes |
| rd: `forgeWriter` lacks methods the paths call | Blocker | PROPOSE FIX | §4.5: `fileEntry` added; `checkReviewFix` gets `rd`; `commit` absorbed into the GitHub `commitFiles` |
| cr: QA reclassification has no trigger | Blocker | PROPOSE FIX | §4.6: pure function computed again at `pr.merged`; no stored kind change, no event |
| cr: holder table wrong types; `rv` is the revision reader | Blocker | PROPOSE FIX | §4.2: `rv` stays `*ghClient`; `prReviewer.gh` and `prReviewer.rd` listed |
| zo: re-classification relies on a sync event | Major | PROPOSE FIX | same as the cr Blocker |
| zo: who writes the `qa` row | Major | PROPOSE FIX | prflow writes no row; bundle and backfill writers skip QA MRs; §10 step 6 reworded |
| zo: `headSha` and schema 25 not needed | Major | PROPOSE FIX | `SHA` = head SHA for `gitlab-pipeline`; no schema change |
| zo: draft → ready not covered | Major | PROPOSE FIX | A6, added to D1 if false, §10 step 2 |
| rd: precondition callers missed | Major | PROPOSE FIX | §4.4 lists every `tokenKind` function and the refusal texts |
| rd: project-id check has no data path | Major | PROPOSE FIX | §4.3 project pinning per entry; `PREvent.ProjectID` |
| rd: unit poll needs the branch; accessor | Major | PROPOSE FIX | §4.8 re-reads the MR; `forges.gitlab()` / `forges.github()` |
| rd: include globs have no evaluation time | Major | PROPOSE FIX | §4.5: static rules at save, includes at write time |
| rd: change list incomplete | Major | PROPOSE FIX | no schema or event any more; TOC entry, form and integrations files named |
| rd: §10 step 3 has no phase; step 5 expects e2e | Major | PROPOSE FIX | step 3 is in PR 2's exit; e2e moved to step 6 |
| rd: behaviours without tests | Major | PROPOSE FIX | §6 test list extended (40 tests); TC table recomputed |
| cr: adoption trusts a forgeable author | Major | PROPOSE FIX | author check dropped; whole-diff compare |
| cr: catalog file-exists refusal lost | Major | PROPOSE FIX | `fileEntry` keeps it; catalog trailer `GAOS-Catalog:`; GitHub keeps its tolerance |
| cr: project id outside the frame | Major | PROPOSE FIX | project pinning |
| cr: `ghPR` fields left undecided | Major | PROPOSE FIX | `Labels`, `Title`, `Body`, `HTMLURL`, `pullState`; levels below 30 → NONE |
| cr: CI guard misses custom path and nested includes; BR-67 | Major | PROPOSE FIX | `ci_config_path`, recursive local includes, statement required for any GitLab repo, BR-67 amended, §10 step 7 |
| SEC-1 quick actions | High | PROPOSE FIX | `glSafeBody` on every send path; BR-71; test |
| SEC-2 classification never re-checked | High | PROPOSE FIX | computed again at merge |
| SEC-3 adoption author and scope | High | PROPOSE FIX | whole-diff compare, no author claim |
| SEC-4 renames | Medium | PROPOSE FIX | `PreviousFilename`; both paths must be inside |
| SEC-5 includes, CI path, job token | Medium | PROPOSE FIX | as cr above; the job token is in the statement |
| SEC-6 D1 binding | Medium | PROPOSE FIX | D1 takes the host from the configured instance and refuses projects outside the namespace; pinned id |
| SEC-7 levels below 30 | Low | PROPOSE FIX | NONE, and inactive members → NONE |
| SEC-8 `AutomationDirs` validation | Low | PROPOSE FIX | `[a-z0-9_-]` segments; `AutoFixConfigured` already records it; §4.9 sentence corrected |
| SEC-9 same token, private CA | Low | PROPOSE FIX | values compared; `GAOS_GITLAB_CA_FILE`, no skip-verify |
| SEC-10 retries flip results | Low | PROPOSE FIX | `include_retried=true`; `retried-after-failure` recorded (R3) |
| zo nits: rename churn; token-prefix variable; data-model doc; client library | Nit | PROPOSE FIX | name `ghOwnerRepo` kept; prefix variable dropped (checked in step 1); no new event; §11 line |
| cr nits: grammar narrowing; event name; 200 cap; ownership lookup; step 3 gate; both-forge unit checks | Nit | PROPOSE FIX | each fixed in place (the event was removed; the lookup is `Repos` only, as GitHub) |
| rd nit: exact strings and constants | Nit | PROPOSE FIX | §4.4 refusal table; reasons named as new constants |

## 15. Round 3 triage

Round 3 re-ran three lenses: critic (cr) and readiness (rd), reported in `gitlab-forge-review-3.md`, and security (SEC), reported in `gitlab-forge-security-review-3.md`.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| rd: PR 1 "no existing test changed" cannot be met | Blocker | PROPOSE FIX | §4.2 lists the fakes that change (no assertion changes); `defectFixer` falls back to `gh`; `TestDefectFixerFallsBackToGh` |
| cr: `forgeHas` panics on struct fakes | Major | PROPOSE FIX | no reflection; type switch |
| cr: pass-level checks have no repo | Major | PROPOSE FIX | §4.2 disposition table: per-repo, pass-level, GitHub-only, not a check; new refusal texts |
| cr: pin re-pinned silently at start | Major | PROPOSE FIX | `Master.GitLabProjects` persisted (schema-less); a mismatch is refused |
| cr: one project token, one project | Major | PROPOSE FIX | 403/404 → `token-cannot-read`; group token noted (§12) |
| cr: post-merge review undefined | Major | PROPOSE FIX | `merged` review mode: comments only, `merged-review` |
| cr: MR-only pipelines ignored | Major | PROPOSE FIX | §4.8 reads branch or MR pipelines on the head SHA; A8 |
| cr: quick-action rule unverified | Major | PROPOSE FIX | A7, §10 step 5; rule stated by what GitLab matches |
| cr: BR-60 and D-111 not amended | Major | PROPOSE FIX | §7 registers |
| rd: `fixPRPoller` field layout | Major | PROPOSE FIX | `gh forgeReader` plus `fg *forges` |
| rd: `forgeHas` site list incomplete | Major | PROPOSE FIX | generated by a grep; disposition table |
| rd: QA at `pr.merged` undecided | Major | PROPOSE FIX | ordered steps before `plantUnitWatch`; `PREvent.QA`; merged review spec exempt from the moot-cancel |
| rd: too-large retried as transient | Major | PROPOSE FIX | `errTooManyFiles` → `QANo` |
| rd: `tokenKind` list incomplete | Major | PROPOSE FIX | `RetargetFixPR` and its twins; mechanical test rewrite |
| rd: PRs 2–5 lack suite and docs gates | Major | PROPOSE FIX | §6 common exit |
| rd: form shape undefined | Major | PROPOSE FIX | `automationDirs` lines, `ciConfirmedGitLab`, refusal texts, reason keys |
| rd: GitLab `commitFiles` guards | Major | PROPOSE FIX | step 0 |
| rd: pin trigger and failure | Major | PROPOSE FIX | lazy; transient errors not cached; 404 refused |
| rd: deploy underspecified | Major | PROPOSE FIX | secrets, both compose files, env example, override list |
| SEC-1 self-hosted runners | High | PROPOSE FIX | the statement covers runner isolation; §10 step 4 lists the runners; BR-67 |
| SEC-2 child and string includes, `ci_config_path` forms | Medium | PROPOSE FIX | §4.5 step 1–3 |
| SEC-3 pin across restarts | Medium | PROPOSE FIX | persisted pin |
| SEC-4 neutralising incomplete | Medium | PROPOSE FIX | all mentions, closing keywords, A7 live check |
| SEC-5 write-token rights | Medium | PROPOSE FIX | §4.4 list; tags and environments protected; §10 step 4 |
| SEC-6 CI file inside the directory | Low | PROPOSE FIX | `qaMR` takes the CI file set |
| SEC-7 newer pipeline overrides | Low | PROPOSE FIX | `superseded-after-failure` |
| SEC-8 forks under `GAOS_PR_ALLOW_FORKS` | Low | PROPOSE FIX | GitLab client refuses fork MRs unconditionally |
| SEC-9 bare usernames | Low | PROPOSE FIX | `gitlab:` prefix everywhere |
| SEC-10 notes pagination | Low | PROPOSE FIX | 10 pages cap |
| SEC-11 review-token expiry, prefixes | Low | PROPOSE FIX | both expiries logged; `glffct-`, `GR1348941` |
| SEC-12 catalog path not enforced in the writer | Low | PROPOSE FIX | step 0 |
| cr and rd nits: catalog trailer, compare mode, `Clone` and audit, `SetAutoFix` tests, `rv` type and line, deploy secrets, include forms, frame fields, writer read failures, change list by PR, registers by PR, narrowing wording, `errFileAbsent`, `TestParseRepo` cases, branch pipelines | Nit | PROPOSE FIX | each one fixed in place |
