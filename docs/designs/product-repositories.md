# Linked repositories: a back-office editor for the repositories a product follows

**Status:** approved by the operator 2026-12-04 and implemented (v0.85.0); round 3 (round 1: `reviews/product-repositories-consolidated-1.md`; round 2:
`reviews/product-repositories-consolidated-2.md`; triage in each report)
**Base:** `main` at v0.84.4 (D-126 is the last decision; TC-1048 the last case; 891 Go tests)
**Version:** v0.85.0 (minor: one new route, one decision)
**Builds on:** D-088 (the pull-request flows), D-091 (auto-fix and its admin list), D-102 (agent assignment), D-103 (repository kinds), D-114 (GitLab entries and project pins), D-116 (review at merge), D-124 (an admin-triggered forge read), D-125/D-126 (the account GAOS posts as)
**Amends:** D-114 (2) (an admin's unlink and re-link is the sanctioned re-pin, §2.2); the *New product* form (an auto-fix admin only may name a repository, §2.7)
**Security lens:** applies (a new mutating back-office route that makes outbound forge calls).

## 0. Terms

- **Entry**: one string in `Master.Repos` (`dashboard/model.go:392`): `owner/repo` on GitHub, or
  `host/namespace…/project` on the instance's one GitLab host (D-114).
- **Linked repository**: an entry in `Master.Repos`. **Primary**: `Repos[0]`.
- **Placeholder**: an entry starting `loop/`, which `CreateProduct` invents for an empty Repository field
  (`store_mem.go:1840-1841`). It parses as GitHub but names no real repository of the product.
- **Auto-fix admin**: a signed-in account whose email is in the file `GAOS_AUTOFIX_ADMINS` names
  (`handlers_autofix.go:15-38`); `requestAdmin(r)` answers it (`board_view.go:357-360`).
- **Brain Town reader**: the consumer that receives pull-request events from Brain Town (`braintown_consumer.go`;
  docs `integrations/brain-town-consumer.html`). Brain Town sends only events inside the **scope** the operator
  registered there (`brain-town-consumer.html#scope`). Instances' scopes must never overlap (`infra/instances.html`).
- **Pin**: the GitLab project id stored for an entry in `Master.GitLabProjects`; a frame or a later resolution with
  another id is refused (D-114 (2), `gitlab.go:374-427`, `:462-482`). Each `glClient` also caches ids in memory,
  `c.ids` (`gitlab.go:383-388`).
- **Review router** `s.codeSrc`: `newForges(ghc, nil).withGitLab(glc)` (`main.go:438`, `:450`), the GitHub and GitLab
  review clients. The pull-request flow reads and posts through it (`main.go:447-450`).
- **Write router** `s.fixWriter`: `newForges(nil, ghw).withGitLab(glc).withGitLabWriter(glw)` (`main.go:482-487`):
  the GitHub write client, the GitLab **review** client and the GitLab write client. Write checks here name
  `f.ghw.c` and `f.glw.c` directly, never `glFor` (`forge.go:56-68`, which prefers the review client).
- **Instance**: one GAOS deployment with its own database; instances share nothing.

## 1. The problem

`Master.Repos` decides what GAOS acts on. A pull-request event is matched to the **first** product whose list holds
its repository (`prflow.go:526-533`). The same list gates:

| Reader | Where |
|---|---|
| Planning PR cards | `prflow.go:246-248` |
| The staging callback | `staging.go:448` |
| The external task API: a bearer client may plan PR cards only on a linked repository | `api_tasks.go:180-185` |
| Bundles | `bundles.go:385` |
| The revision loop | `prrevision.go:424` |
| The Brain Town reader's ownership filter (cached 30 s) | `braintown_consumer.go:78`, `:737-753` |
| The Pull requests page | `pullrequests.go:99-104`, `prview.go:333`, `prview.go:470-477` |
| Which repositories a defect, and so auto-fix, may target (with `AutoFix.TargetRepos`) | `defects.go:324-328`, `:552`, `:580` |
| The fix-PR poll, the PR handlers and retarget, through the same set | `fixprpoll.go:300`, `handlers_prs.go:48`, `retarget.go:53`, `:159` |
| The primary: the product card's repository and every context slice's `repo:` reference | `handlers_bo.go:369-372`, `store_mem.go:933-935` |
| Readiness: "Repository linked", 8 points, while the list is not empty | `model.go:821` |

There is **no way to change the list** after creation, and creation does not guard it. The *New product* form's one
**Repository** field (`templates/backoffice.html:221`) is open to every signed-in account (`handlers_bo.go:459-467`
calls only `requireBO`), and `CreateProduct` stores it unvalidated, with no check against other products, as the
only entry (`store_mem.go:1839-1862`). The seed sets one `repo`. The other repository editors change other lists:
the auto-fix lists (`handlers_autofix.go:102-105`) and the kinds of linked ones (`repokinds.go:47-84`).

On the live instance the operator's product links two repositories; the second was added by an SQL `UPDATE` with the
dashboard stopped. Its other sibling repositories trigger nothing. The operator's ruling (2026-12-04): *"we need the
GUI … only the linked repos will trigger actions"*.

## 2. The change

An auto-fix admin links and unlinks repositories from a **Repositories** block on the product page; everyone signed
in sees the list. Naming a repository at creation becomes an admin action with the same checks (§2.7).

### 2.0 Change list

| # | File | Kind | What |
|---|---|---|---|
| 1 | `dashboard/repolinks.go` | create | `repoRefusal`, `errNotThatRepo`, `repoLinkTimeout`, `linkableEntry`, `isPlaceholder`, `MemStore.SetRepoLinked`, `repoReader`/`repoWriter`/`gitLabForgetter`, `forges.repoReadable`/`repoWritable`/`forgetGitLab`, `server.handleRepoLink`, the link rate window, `ownerWarnings` (§2.1–§2.4) |
| 2 | `dashboard/store.go` | modify | `SetRepoLinked` on `Store` beside `SetRepoKinds` (`store.go:220-221`); `ProductDraft` gains `Admin bool`; the `readOnly` stub beside `store.go:582-584` returns `reject(replayRefusal)` |
| 3 | `dashboard/store_arcade.go` | modify | `ArcadeStore.SetRepoLinked` wraps the projection in `s.mutate` (`store_arcade.go:570-574` pattern) |
| 4 | `dashboard/github_reviews.go` | modify | `ghClient.repoFacts(ctx, owner, repo) (ghRepoFacts, error)` (§2.4) |
| 5 | `dashboard/gitlab.go` | modify | `glClient.projectFacts(ctx, path) (glProjectFacts, error)`; `glClient.forget(entry)` deletes `c.ids[lower(entry)]` under `c.mu` (§2.4) |
| 6 | `dashboard/braintown_consumer.go` | modify | `func (c *btConsumer) forgetRepos()`: under `reposMu`, `c.repos = nil` |
| 7 | `dashboard/main.go` | modify | `handle("POST /products/{id}/repos", s.handleRepoLink) // D-127` beside `:777-779`; `server` gains `repoLinkMu sync.Mutex`, `repoLinkAt []time.Time` |
| 8 | `dashboard/store_mem.go` | modify | `CreateProduct` (`:1832-1863`): a non-empty repository goes through `linkableEntry` and the other-product check of §2.2 and, with `ProductDraft.Admin` false, is refused (§2.7) |
| 9 | `dashboard/handlers_bo.go` | modify | `handleProductCreate` (`:459-467`) sets `ProductDraft.Admin = requestAdmin(r)`; `ProductDetail.Repos` (`:390`) becomes the count text; fills `RepoAdmin` and `RepoNotes` (§2.5) |
| 10 | `dashboard/view.go` | modify | `ProductDetail` (`view.go:133` area) declares `RepoAdmin bool`, `RepoNotes map[string]string` |
| 11 | `dashboard/templates/backoffice.html` | modify | the block, first in `<aside class="inject">` (`:270`); the *New product* Repository field's help line (`:221`) says "auto-fix admins only" (§2.5, §2.7) |
| 12 | `dashboard/templates/page.html` | modify | static `?v=0.85.0` |
| 13 | `dashboard/repolinks_test.go` | create | TC-1049…TC-1056 (§2.6) |
| 14 | `dashboard/store_conformance_test.go` | modify | the read-only refusal map (`:918` onward) gains `SetRepoLinked` |
| 15 | `pustaka/docs/integrations/pr-agents.html` | modify | new `h2 id="linked-repos"` after `#routing` (§3.2) |
| 16 | `pustaka/docs/integrations/github-bot-account.html` | modify | "GAOS has no inactive &ldquo;known repositories&rdquo; list yet" → a link to `pr-agents.html#linked-repos`: linking there is what turns GAOS on for a repository |
| 17 | `pustaka/docs/integrations/brain-town-consumer.html` | modify | `#scope` gains: a repository linked in GAOS must also be inside this scope |
| 18 | `pustaka/docs/integrations/gitlab.html` | modify | `#repository`: "clear the product's pin with the dashboard stopped" → unlink and link the entry again from the Repositories block |
| 19 | `pustaka/docs/assets/toc/integrations.js` | modify | the `pr-agents` entry gains the `linked-repos` section |
| 20 | `pustaka/docs/product/qa-test-plan.html` | modify | rows TC-1049…TC-1056; eight `h3`s; case count `one thousand and thirty-nine` → `one thousand and forty-seven` (×2); TC-124/TC-125's stale "forty-five contract cases" → the table's real size, counted at implementation |
| 21 | `pustaka/docs/product/decision-log.html` | modify | D-127 row before D-126; "Amended by D-127" on D-114; lede `One hundred and twenty-five entries` → `One hundred and twenty-six entries` |
| 22 | `pustaka/docs/assets/toc/product.js` | modify | `one thousand and forty-seven` (×2); `eight hundred and ninety-nine`; `One hundred and twenty-six decisions` |
| 23 | `pustaka/docs/assets/toc.js` | modify | `semver: "0.85.0"` |
| 24 | `pustaka/docs/changelog.html` | modify | v0.85.0 entry |
| 25 | `deploy/check-workspace.sh` | modify | `:118-119` `eight hundred and ninety-one`/`891` → `eight hundred and ninety-nine`/`899`; `:122` failure text → `register says eight hundred and ninety-nine`; `:133-134` → `one thousand and forty-seven`; `:135` → `One hundred and twenty-six entries` |
| 26 | `README.md` | modify | `899 Go tests: 874 in dashboard/ and 25 in pustaka/`; `1047 registered test cases`; `Product version 0.85.0` |
| 27 | `.claude/rules/qa-test-plan.md` | modify | highest TC-1056, next TC-1057; the counts; the `dashboard (go test)` map row gains TC-1049…TC-1056 |

**No CSS change**: the block reuses `.block`, `h4`, `.proj`, `.tm-line`, `.mono`, `.btn` and `af-note`.

**Counts** (re-read at implementation; other sessions move `main`): 891 Go tests + 8 = 899 (eight new `func Test…`,
counted by `check-workspace.sh:117`); 1039 cases + 8 = 1047; highest TC-1048 → TC-1056; 125 decisions → 126.

### 2.1 Entry rules

`linkableEntry(entry string) (string, error)` returns the trimmed entry or a refusal; the store, the route and
creation use it:

1. Trimmed; empty, longer than `gitLabEntryMax`, or holding a control character → 422 `Write a repository as owner/repo, or host/path on the GitLab host.`
2. `parseRepo(entry)` (`repoid.go:49-59`) fails → the same 422.
3. A segment `.` or `..` on either forge → the same 422. (`githubRepoRe`, `repoid.go:28`, admits them; GitLab
   already refuses them, `repoid.go:70`.) A leading dot is allowed (`org/.github` is a real repository).
4. A placeholder (`isPlaceholder`: first segment `loop`, case-insensitive) → 422 `loop/… is a placeholder, not a repository.`

A GitLab entry is recognised only when its first segment is the configured host (`repoid.go:49-53`). With no host
configured, `host/group/project` fails rule 2; a two-segment `host/project` parses as GitHub and fails the read check
unless GitHub has it.

Comparisons are `strings.EqualFold` on trimmed strings, as `productOwns` (`prflow.go:451-459`). **Unlink does not
apply these rules**: it matches the stored string, after capping the submitted one at `gitLabEntryMax` and dropping
control characters, so an entry that no longer parses, and a placeholder, can be removed. Texts and events name the
**stored** string.

### 2.2 The store: `SetRepoLinked`

```go
// SetRepoLinked links (linked=true) or unlinks one repository of a product (D-127).
// pin is the GitLab project id the route read at link time (0 for GitHub, and for unlink).
SetRepoLinked(ctx context.Context, productID, entry string, linked bool, pin int64, actor string) (Result, error)

// repoRefusal is a refusal with its HTTP status and the exact text the toast shows.
type repoRefusal struct{ Status int; Msg string }
func (e repoRefusal) Error() string { return e.Msg }
```

`MemStore.SetRepoLinked`, under `s.mu`; `alias := actorAlias(actor)` (`prflow.go:644-649`), never the email:

1. `m := s.masterPtr(productID)`; nil → `ErrNotFound`.
2. **Link:**
   1. `e, err := linkableEntry(entry)`; err → it.
   2. In `m.Repos` → `repoRefusal{409, "Already linked: <stored>."}`.
   3. In another product's `Repos` → `repoRefusal{409, "<e> is linked to <other product name>. Unlink it there first: only the first product would get its events."}`.
   4. `len(m.Repos) >= 64` → `repoRefusal{422, "A product links at most 64 repositories."}`.
   5. GitLab and `pin > 0`: if `m.GitLabProjects[lower(e)]` is non-zero and differs → `repoRefusal{409, "<e> now names another GitLab project (id <pin>; this product pinned <old>). Unlink it, then link it again to accept the new project."}`; else store `pin` there. (A stale pin can only exist from before this change: unlink clears it, step 3.4.)
   6. Append `e`.
   7. `ev := s.emit(RecordUpdated, productID, name+": repository "+e+" linked by "+alias [+ " (GitLab project "+id+")"], KindInfo, EventPayload{Actor: alias, Rule: "repo-link"})`.
   8. `Toast: "Linked " + e + "."`
3. **Unlink:**
   1. Index `i` of the entry in `m.Repos`. None → `repoRefusal{404, "Not linked: <submitted, capped>."}`.
   2. Remove index `i`; the rest keep their order.
   3. `delete(m.RepoKinds, lower(stored))`: a kind must not come back unchosen on a re-link (`repokinds.go:25-27`).
   4. `delete(m.GitLabProjects, lower(stored))` when `glListsEntry(*m, stored)` (`gitlab.go:430-439`) is now false.
      The route also evicts the clients' `c.ids[lower(stored)]` (§2.3 step 8). This **amends D-114 (2)**: an admin's
      unlink then link is the sanctioned way to accept a project now at that path; the link reads and pins the new
      id in the same store call (step 2.5), and the event names it. Today no code clears a pin (the log at
      `gitlab.go:413` tells the operator to clear it in the database).
   5. `ev` as in link step 2.7 with `unlinked` and `Rule: "repo-unlink"`; if `i == 0` and the list is not empty, the
      text adds `; <new first> is now the primary repository`.
   6. `Toast: "Unlinked " + stored + "."`
4. `ev2 := s.evaluateReadiness(productID, *m)` (`store_mem.go:2023-2046`): BR-10 requires `ReadinessDropped` on a
   downward band crossing, and emptying the list costs 8 points (`model.go:821`).
5. `c := m.Clone(); return Result{Master: &c, NewEvents: append([]Event{ev}, ev2...), Toast: …}, nil`.

**No new event type.** `RecordUpdated` is in the catalog (`events.go:38`) and the fold's no-op list (`fold.go:442`).
BR-05 stays closed.

**The graph.** `writeMaster` upserts a `Repository` vertex and a `USES_REPOSITORY` edge per entry
(`store_arcade.go:1016-1025`) and never deletes one, so an unlinked repository's edge stays. Nothing reads
`USES_REPOSITORY` today (its only uses are that write, `schema/08-edges.sql:23`, `:30` the unused `primary`
property, and `schema/09-indexes.sql:119`); `Master.Repos` is loaded from the `Product` document
(`store_arcade.go:1696`). A `DELETE EDGE` in the subquery form of `store_arcade.go:1617-1620` is likely to work but
**unmeasured** on ArcadeDB 26.7.2 (non-goal 3). The reader it would mislead is the planned repository index, BRD
A-5 (`brd.html:772`, *Designed*): that work must delete or ignore edges of repositories not in `Master.Repos`, and
may use the `primary` property for `Repos[0]`.

### 2.3 The route: `POST /products/{id}/repos`

The gate in front of every back-office route refuses an unsigned or forged session with 401 (`auth.go:616-634`;
`auth_test.go:360-373` checks every non-public pattern) and a cross-site POST (`crossOriginOK`, `auth.go:643-660`).
The handler:

1. `ss, _ := sessionOf(r)`; `!requestAdmin(r)` → 403 `Only an auto-fix admin can change the linked repositories.`
2. `r.Body = http.MaxBytesReader(w, r.Body, 4<<10)`; `ParseForm` error → 400 `The form could not be read.`
3. `action` not `link`/`unlink` → 400 `Unknown action.`
4. `_, ro := s.mut(r).(readOnly)`; `ro` → 409 `This view is a replay; nothing is written.`
5. `m, err := s.store.Master(ctx, id)`; `ErrNotFound` → 404 `No such product.` (before any forge call).
6. **Link only:**
   1. `e, err := linkableEntry(entry)` → its 422.
   2. Rate window: at most **10 link attempts a minute per instance** (`repoLinkAt`, pruned to 60 s under
      `repoLinkMu`, as D-124 caps re-syncs) → 429 `Too many link attempts in the last minute. Try again in a minute.`
   3. **Read check, on the review router only**, because the pull-request flow reads and posts with it.
      `!forgeHas(s.codeSrc, e)` → 422 `No review token for <GitHub|GitLab> on this instance: GAOS could not review its pull requests.`
      `rd, ok := s.codeSrc.(repoReader)`; `!ok` → 422 `This instance cannot check access to <e>.` Call
      `rd.repoReadable(ctx, e)` with `repoLinkTimeout` (a package `var`, 15 s; tests shorten it), outside the store lock:
      - `ghError` 401, 403, 404, or `errTokenCannotRead` → 422 `The token GAOS reads with cannot read <e>. Give its account access first.`
      - `ghError` 3xx → 422 `<e> has moved (GitHub answered a redirect). Link its new name.`
      - `errNotThatRepo` → 422 `The forge's answer for <e> was not that repository.`
      - any other error, or the deadline → 424 `The forge did not answer; try again in a minute.`
   4. **Write check** (never refuses). `forgeHasWrite(s.fixWriter, e)` and `w, ok := s.fixWriter.(repoWriter)`;
      call `w.repoWritable(ctx, e)` with `repoLinkTimeout`. The note:
      - `writeYes` → `The write token's account can push to it.`
      - `writeNo` → `The write token's account cannot push to it: auto-fix branches, labels and draft pull requests will fail there.`
      - `writeUnknown` → `The write token's access could not be confirmed.`
      - no write client for that forge → `No write token for <GitHub|GitLab> on this instance: reviews only.`
   5. Warnings (`ownerWarnings`), each a sentence, in this order, when true:
      - `It is a public repository.` / `It is visible to every account on the GitLab host.` (GitLab `internal`).
      - `None of this product's other repositories shares its owner (<owner>).` — owner = the text before the last `/`,
        compared with `EqualFold` to the owners of the product's entries that parse and are not placeholders; no
        warning when there are none.
      - `<other product> lists it as an auto-fix target or automation repository.` — for each other product naming it in
        `AutoFix.TargetRepos` or `AutoFix.AutomationRepos`.
7. `res, err := s.mut(r).SetRepoLinked(ctx, id, entryOrE, action == "link", facts.ProjectID, ss.Email)`.
   `errors.As(err, &rr)` with `var rr repoRefusal` → `rr.Status`, `rr.Msg`; `ErrNotFound` → 404 `No such product.`;
   other → `s.fail(w, r, err)`.
8. Success:
   - a link: `res.Toast = strings.Join(append([]string{res.Toast, note}, warnings...), " ")`;
   - an unlink of a GitLab entry: `forgetGitLab(stored)` on both routers (`s.codeSrc`, `s.fixWriter`), each by a
     comma-ok assertion to `gitLabForgetter`, which `*forges` implements by calling `forget` on each GitLab client it
     holds;
   - both: `if s.btConsumer != nil { s.btConsumer.forgetRepos() }`;
   - `s.renderBOAfter(w, r, res, id, tab)` (`handlers_bo.go:610-614`), `tab` from the hidden field, default `brd`.

**Every refusal** goes through `s.retargetFail(w, r, status, msg)` (`handlers_prs.go:25-30`) — the D-124 re-sync's
path (`handlers_prs.go:306-324`) — and writes one log line: `repolinks: refused <status> <action> <product> <entry, capped> by <alias>`
(no body, no email). Every status is 4xx, which the page swaps into `#sink` and shows (`templates/page.html:8-16`).

**Why the reader's cache must be cleared.** When `ownsRepoKnown` answers "known, not owned", the reader skips the frame
and moves its cursor past it (`braintown_consumer.go:559-563`, GitLab `:607-610`); it never comes back. Without
`forgetRepos`, a pull request opened in the 30 s after a link would be lost.

**Pull requests already open at link time** are not reviewed: nothing lists a repository's open pull requests, and no
`pr.opened` frame comes again. When one of them merges, its `pr.merged` frame now matches the product, and the flow
plans what it plans for any merge of a never-reviewed pull request: a *review at merge*, comments only (D-116,
`prflow.go:236-241`), plus the after-merge work the product has turned on (`prflow.go:561-577`).

### 2.4 The forge reads

```go
var errNotThatRepo = errors.New("the forge's answer names another repository")
type repoFacts struct{ Private, Internal bool; ProjectID int64 } // ProjectID: GitLab only
type writeAccess int // writeYes, writeNo, writeUnknown
type repoReader interface{ repoReadable(ctx context.Context, entry string) (repoFacts, error) }
type repoWriter interface{ repoWritable(ctx context.Context, entry string) (writeAccess, error) }
type gitLabForgetter interface{ forgetGitLab(entry string) }
```

- **GitHub read** — `ghClient.repoFacts` on `f.gh`: `GET /repos/{url.PathEscape(owner)}/{url.PathEscape(repo)}` through
  `c.get` (`github.go:469-477`: no redirect, the traffic label, the token header; errors carry the status, never the
  body, `github.go:324-335`). `ghRepoFacts{FullName string; Private bool; Permissions *struct{Push bool}}`. It counts
  only if `FullName` equals the entry (`EqualFold`) **and** `Permissions != nil`; else `errNotThatRepo`.
- **GitHub write** — `repoWritable` calls `f.ghw.c.repoFacts`: `Permissions.Push` true → `writeYes`, false → `writeNo`.
  *Assumption, stated in the note's wording:* `permissions` describes the token's **account**; a fine-grained token
  without Contents: write still reads `push: true`. The note says "the write token's account", not "GAOS".
- **GitLab read** — `glClient.projectFacts` on `f.gl`: `GET /projects/{url.PathEscape(ref.Path)}` (as `gitlab.go:392`),
  no cache write, no pin. `glProjectFacts{ID int64; PathWithNamespace, Visibility string; Permissions struct{ProjectAccess, GroupAccess *struct{AccessLevel int}}}`.
  Counts only if `PathWithNamespace` equals `ref.Path` (`EqualFold`) and `ID > 0`; else `errNotThatRepo`.
  `Private = Visibility == "private"`, `Internal = Visibility == "internal"`, `ProjectID = ID`.
- **GitLab write** — `f.glw.c.projectFacts`: the larger non-nil access level ≥ 30 (Developer) → `writeYes`; a non-nil
  level < 30 → `writeNo`; both nil (inherited or shared membership is not shown there) → `writeUnknown`.
- `forges.repoReadable` / `repoWritable` dispatch on `forgeOfEntry` (`forge.go:96-103`); a missing client for that
  forge returns `errNoForge` (`forge.go`); the route has already refused that case.
- **What the check proves**: that the review token reaches the repository, not that it belongs to the product. Under
  D-126 the token reaches far beyond one product; the admin list (now also on creation, §2.7), the warnings and the
  `RecordUpdated` line are the scope controls.
- Unlink makes no forge call.

### 2.5 The block

First block of the side panel (`backoffice.html:270`), on every tab that shows it (all but the Board). The template
sits inside `{{with .Detail}}` (`backoffice.html:229`), where `$` is the `BOView`; the block therefore starts with
`{{$d := .}}` and uses `$d.ID`, `$d.RepoAdmin` and `index $d.RepoNotes $r`.

```
Repositories                                                   (i → docs#linked-repos)
  acme/route-api            primary                     [Unlink]    ← Unlink: admin only
  acme/route-e2e            also an auto-fix target     [Unlink]
  Only pull requests in these repositories start GAOS's flows.
  [ owner/repo                        ] [Link]                      ← admin only
```

- `{{range $i, $r := $d.Master.Repos}}`; row 0 carries `primary`.
- `RepoNotes[entry]` (filled in `handlers_bo.go` beside `:390`), joined by ` · `, any of: `placeholder: unlink it once a
  real repository is linked`; `also linked to <other product>: only the first product gets its events`; `also an
  auto-fix target`; `also an automation repository`; `does not parse`.
- Empty list: `No repository linked: GAOS acts on no pull request of this product.`
- Non-admin: the list, the notes and the one line; no forms.
- **Unlink** `hx-confirm`: `Unlink <entry>? GAOS stops planning cards for its pull requests, and stops their revision rounds and staging runs. Open cards finish. It stays an auto-fix target if it is one.`;
  on row 0 while others remain, plus ` <second> becomes the primary repository.`
- Forms: `hx-post="products/{{$d.ID}}/repos" hx-target="#sink" hx-swap="innerHTML" hx-disabled-elt="find button"`
  (the v0.72.0 busy guard); hidden `action`, `entry` (unlink), `tab`.
- Entries in `.mono`, wrapped, never cut.
- The header line (`backoffice.html:235`) shows the count text (change 9); the block title carries no count, and the
  Graph projection's `Repository` count (`:278`) stays.
- The frontend pass loads the three skills `.claude/rules/frontend.md` names before writing the block.

### 2.6 Tests

One `func Test…` each, in `dashboard/repolinks_test.go`. Every refusal assertion checks the exact toast text.

| ID | Func | Asserts |
|---|---|---|
| TC-1049 | `TestSetRepoLinkedLinks` | a valid entry is appended, one `RecordUpdated` with `Rule "repo-link"` whose text has no `@`; duplicate → 409 `Already linked`; another product's → 409 naming it; `../x`, `a/..`, `a b`, `loop/x` → 422 (and `org/.github` is accepted); the 65th → 422; GitLab with a differing kept pin → 409, with no pin → the pin is stored |
| TC-1050 | `TestSetRepoLinkedUnlinks` | the entry goes, its kind goes, its GitLab pin goes unless an auto-fix list names it, the auto-fix lists stay; index 0 names the new primary; a stored entry that does not parse, and a placeholder, are unlinked; unknown → 404 `Not linked`; unlinking the last repository of a product in the Minimum band emits `ReadinessDropped` |
| TC-1051 | `TestRepoLinkRouteRefuses` | non-admin 403; a 5 KiB body 400; unknown action 400; replay 409 and unknown product 404, both with no forge call; the 11th link in a minute 429; no review client 422 (a write client alone is not enough); a reader that is not a `repoReader` 422; reader 404 → 422 "cannot read"; 301 → 422 "has moved"; `errNotThatRepo` → 422; a 500 and an elapsed `repoLinkTimeout` → 424; a cross-site POST → 403 from the gate; each logs one `repolinks: refused` line; no store change in any |
| TC-1052 | `TestRepoLinkRouteLinks` | an admin links: the toast carries each write note (`writeYes`, `writeNo`, `writeUnknown`, no write client) and each warning (public, internal, owner — not with an empty or placeholder-only list —, another product's auto-fix list); a fake where the review and write routers answer differently: the note follows the write router; `forgetRepos` called; unlink makes no forge call, calls `forgetGitLab` for a GitLab entry; the rendered product page (tab `brd`) shows, for an admin, the entry, `primary`, each `RepoNotes` text, the forms and the row-0 confirm text, and for a non-admin no form; the header reads `1 repository` / `2 repositories` / `no repository linked`; the empty-state line |
| TC-1053 | `TestLinkedRepoGatesTheFlow` | linked: `pr.opened` for PR 7 plans cards; a `pr.merged` for PR 5, opened before the link, plans the review at merge; after unlink a **new** `pr.opened` for PR 8 plans nothing (`prflow.go:531-533`); the "no longer followed" row label is the existing behaviour of `prview.go:333`, not re-tested here; `defectOwnedRepos` keeps the entry only when `AutoFix.TargetRepos` names it |
| TC-1054 | `TestRepoLinksSurviveARestart` | on ArcadeDB (`GAOS_ARCADE_TEST_URL`, skipped without it): link two, unlink one, reopen with `NewArcadeStoreFor`, read the list and the pins back (TC-820's pattern, `repokinds_test.go:69-89`) |
| TC-1055 | `TestRepoFactsGitHub` | an `httptest` GitHub: the path is escaped; a matching `full_name` with `permissions` reads; a different `full_name`, or no `permissions`, is `errNotThatRepo`; 404 and 301 surface as `ghError`; `private`; the write client's `push` maps to `writeYes`/`writeNo` |
| TC-1056 | `TestProjectFactsGitLab` | an `httptest` GitLab: the whole path is one escaped segment; `path_with_namespace` must match; `visibility`; access levels 40, 20 and both null → `writeYes`, `writeNo`, `writeUnknown`; `c.ids` stays empty after `projectFacts`, and `forget` empties it after a `projectID` |

### 2.7 Creation

`handleProductCreate` sets `ProductDraft.Admin = requestAdmin(r)`. `CreateProduct`, for a non-empty Repository:
`!d.Admin` → `repoRefusal{403, "Only an auto-fix admin can name a repository. Leave Repository empty; an admin links it from the product page."}`;
else `linkableEntry` (a placeholder typed by hand is refused) and the other-product check of §2.2 step 2.3, and the
`ProductCreated` event text adds `; repository <e> linked by <alias>`. An empty field keeps today's placeholder.
The seed (`POST /api/v1/seed/product`, admin token) sets `Admin: true`. TC-1049 gains three assertions: a non-admin
naming a repository → 403; an admin naming another product's repository → 409; an empty field → the placeholder.
The *New product* form's Repository field keeps its place; its help line says `Auto-fix admins only. Leave empty to link later.`

## 3. Decision, texts and counts

### 3.1 D-127

> **Only an auto-fix admin links a product's repositories: from the product page, or by naming one at creation.**
> Context: `Master.Repos` decides which pull requests GAOS acts on, which repositories auto-fix may target and where a
> bearer client may plan PR cards, but could only be set at creation, by any signed-in account, unchecked; the live
> product's second repository was added by hand in the database (2026-12-04). Decision (the operator's ruling of
> 2026-12-04): (1) a *Repositories* block on the product page lists them to everyone signed in and lets an auto-fix
> admin link and unlink; creation may name a repository only when an admin creates the product; (2) a link is refused
> unless the entry parses and is not a placeholder, the review token can read it, the product holds fewer than 64,
> and no other product of the instance links it; the check proves reachability, not ownership, so a public or
> internal repository, a different owner, or another product's auto-fix repository is linked with a warning, and the
> write token's access is reported, not required; (3) an unlink drops the repository's kind and, when no auto-fix
> list names it, its GitLab pin — amending D-114 (2): unlink then link is how an admin accepts a new project at the
> path, pinned at link time; it keeps the auto-fix lists, open cards and the graph edge; planning, revision rounds and
> staging runs for it stop; (4) both emit `RecordUpdated` (no new event type), re-evaluate readiness (BR-10) and clear
> the Brain Town reader's ownership cache; pull requests already open at link time are not reviewed, and their merge
> gets the review at merge of D-116. A repository must also be inside the instance's Brain Town scope, and scopes of
> two instances never overlap (`infra/instances.html`).

### 3.2 The docs section (`pr-agents.html#linked-repos`)

Title *Linked repositories*. In this order:
1. What linking does: the gates of §1 in plain words, including auto-fix targets and bearer clients.
2. Who changes it: auto-fix admins, here and at creation; everyone sees it.
3. Before linking: the account GAOS posts as needs access (`github-bot-account.html#tutorial`), and the Brain Town
   scope must include it (`brain-town-consumer.html#scope`).
4. The refusals, notes and warnings of §2.3, quoted exactly.
5. What an unlink does and does not do (§2.2 step 3, D-127 (3)), the primary, and pull requests open at link time.
6. Two instances never link one repository; their Brain Town scopes never overlap.

## 4. Phases

Run every command from `dashboard/` unless it says otherwise.

| Step | Changes | Ends with |
|---|---|---|
| 1 Store and creation | 1 (store part), 2, 3, 8, 14 | `go test -run 'TestSetRepoLinked|TestStoreConformanceMemory' ./...` (TC-1049 holds the creation cases) |
| 2 Forge reads | 1 (forge part), 4, 5, 6 | `go test -run 'TestRepoFactsGitHub|TestProjectFactsGitLab' ./...` |
| 3 Route | 1 (route part), 7, 9 (create flag) | `go test -run 'TestRepoLinkRoute|TestLinkedRepoGatesTheFlow|TestEveryRoute' ./...` |
| 4 Restart | — | from the repo root `deploy/schema/scratch.sh up`; then `GAOS_ARCADE_TEST_URL=… go test -run TestRepoLinksSurviveARestart ./...` |
| 5 Block | 9 (view part), 10, 11, 12 | `go test ./...` (TC-1052's render assertions) |
| 6 Docs and counts | 15–27 | from the root: `cd pustaka && go run . check ./docs`; `./deploy/check-stacks.sh`; `./deploy/check-workspace.sh` |
| 7 Deploy | — | both instances; §7's live checks |

`TestEveryRoute` stands for the auth test that walks every pattern (`auth_test.go:340-373`); its real name is read at
implementation.

## 5. Alternatives rejected

1. **A free-text list on the Auto-fix settings page.** A third list there blurs which does what; a pasted list skips
   the per-entry check.
2. **The editor on the Agents page beside the kinds** (`backoffice.html:916-955`). The smallest diff, but the operator
   looks on the product, and a non-admin could not see the list.
3. **An inactive "known repositories" inventory.** A second list with its own seed path; the *Link* field reaches the
   same end (non-goal 1).
4. **No access check at link time.** The failure would surface later, at the first event, as a card to trace back.
5. **A per-instance owner allowlist that refuses anything else.** A real scope control, but a second private list to
   keep in step; the warnings and the admin gate are kept instead.
6. **Keep the GitLab pin on unlink** (round 2). It made a re-link onto a re-pointed path look successful while every
   event was refused, with no way to clear the pin but the database.

## 6. Non-goals

1. No inactive inventory of sibling repositories.
2. No edit of `Product.Repo`, which `GET /api/v1/products` returns (`api_v1.go:487`); the back-office card shows
   `Repos[0]` (`handlers_bo.go:369-372`), which an unlink can change (§2.5 confirm text).
3. No delete of the `USES_REPOSITORY` edge.
4. No change to the auto-fix lists, their editor, or defects already recorded.
5. No periodic re-check of access after a link; no listing of pull requests open at link time.
6. No cross-instance check and no change to the Brain Town scope (registered in Brain Town).

## 7. Verification

- `cd dashboard && go test ./...`; TC-1054 against `deploy/schema/scratch.sh up`.
- `cd pustaka && go run . check ./docs && go test ./...`; `./deploy/check-stacks.sh`; `./deploy/check-workspace.sh`.
- Live, on the operator's instance. **Precondition:** the repository is inside the Brain Town scope. As an admin, link
  one sibling repository; read the toast and the `RecordUpdated` line; open a test pull request there and see a review
  card; unlink it and see the next new pull request plan nothing. As a non-admin, try *New product* with a repository
  and see the 403 toast.

## 8. Risks

| Risk | Mitigation |
|---|---|
| A link outside the product | admin-only (block and creation); public/internal, owner and other-product warnings; the audit line; D-127 states reachability is not ownership |
| Events lost while the reader's cache is stale | `forgetRepos` on every change |
| Linked but outside the Brain Town scope | docs item 3; §7 precondition |
| A write note read from the wrong token | write checks call `f.ghw.c` / `f.glw.c` only; TC-1052 differing-router case |
| The write note overstates (GitHub fine-grained) or cannot tell (GitLab inherited) | the wording names "the write token's account"; `writeUnknown` |
| Unlinking the primary changes agents' context | confirm text and event name the new primary |
| A GitLab path re-pointed at another project | a re-link onto a different id is refused with the way out (unlink, link); the new id is pinned at link time and named in the event |
| Readiness drops with the last repository | `evaluateReadiness` in the same mutation (BR-10) |
| An admin session burns the forge quota | 10 link attempts a minute per instance |

## 9. Triage

Round 1: `reviews/product-repositories-consolidated-1.md`. Round 2: `reviews/product-repositories-consolidated-2.md`.
Both hold every finding with its disposition.
