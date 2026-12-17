# Repository kinds: say what they do, and set them where the repository is listed

**Status:** Approved by the operator 2026-12-18, after round 1 (`reviews/repo-kind-guide-consolidated-1.md`) and without a
second reviewer round. The operator chose to keep one knob (§5).
Product version 0.98.1 today; this change is v0.99.0 and D-140. The security lens ran (it touches an admin action on
the back office and shows deployment configuration, `docs/rules/gaos-design-review.md`).
**Operator ask (2026-12-18):** explain in the UI the effect and the setup of a repository's kind, make sure there is a
UI to set it, and guide the user clearly, with the best UI and UX.

Terms. An **auto-fix admin** is an account listed in `GAOS_AUTOFIX_ADMINS` (`requestAdmin`, `board_view.go:364`); only
they link repositories and set kinds. The **Release B switches** are the two checkboxes beside the kinds on the Agents
page, "create missing automation on a staging deploy" and "auto-merge an approved spec" (`repokinds.go:50`).

## 1. Problem

A repository of a product may have a **kind** (`be` or `fullstack`; no entry means none) — `repokinds.go:17-18`.
Three facts about it are true in the code and absent from the UI.

1. **The UI describes only the staging effect.** The kinds panel says "A kind says what a staging run of that
   repository covers" (`dashboard/templates/backoffice.html:982`); the table in `pustaka/docs/integrations/agents.html:375-380`
   has three columns, all about staging. The review effect is in the docs, but elsewhere
   (`pustaka/docs/integrations/pr-agents.html:317`, `#coding-policy`), not beside the kinds. A kind of `be` also:
   - **forces the backend reviewer** for every pull request of that repository, whatever files changed
     (`classifyReviewer`, `prroute.go:96-98`; `classifyReviewerRole`, `prroute.go:173-177`); and
   - is **the only thing that gives a reviewer the backend (Go) coding-policy catalog** (`policyKindFor`,
     `prroute.go:137-139`; fetched at `prflow.go:905`, only when `GAOS_CODING_POLICY_URL` is set,
     `codingpolicy.go:140`). A Go repository with no kind is reviewed by the backend reviewer (chosen by its files) with
     **no policy**.
   Operator report (2026-12-18, not anchored in the repository): sixteen Go repositories of one product were linked with
   no kind and so reviewed without the policy until the operator asked what a kind does.
2. **The control is far from the list.** The kinds editor is a collapsed `<details>` on the Agents page
   (`backoffice.html:975-1012`), reached through the Agents tab and a product filter. The Repositories block, where an
   admin links repositories and reads their state (`backoffice.html:276-319`), shows no kind.
3. **A frontend repository has no stated answer.** "What do I set for the web app?" The honest answer is nothing: the
   frontend reviewer is chosen from the changed files, and the frontend and automation catalogs are off unless the
   deployer lists them in `GAOS_CODING_POLICY_KINDS` (`codingpolicy.go:95-109`). There is no `fe` kind and this
   change does not add one (§5).

## 2. Change

### 2.1 What a kind does (the facts the UI states)

| Kind | Review of its pull requests | Staging run | A staging deploy, "create missing automation" on |
|---|---|---|---|
| **Backend only** (`be`) | the backend reviewer — or the first assigned reviewer when the backend reviewer is not assigned (`prflow.go:461-475`) — whatever files changed; given the backend coding policy when the instance has it, and then a review that cites no policy evidence is not posted (`prreview.go:633-639`) | labelled `e2e-kind:be` (`withRepoKind`, `repokinds.go:31-45`); the QA tool then runs the API and GraphQL cases, when it supports kinds (BR-62, `qajobs.go:386`) | may create API specs (`stagingcreate.go:70-72`) |
| **Frontend and backend** (`fullstack`) | chosen from the changed files, as for No kind (`prroute.go:140-146`) | labelled `e2e-kind:fullstack`; every case | may create browser specs; API specs too when the product has no Backend-only repository (`stagingcreate.go:73-85`) |
| **No kind** | chosen from the changed files; an automation-only repository gets the automation reviewer (`prroute.go:99-101`); the frontend or automation reviewer gets a coding policy only when the instance lists it, the backend reviewer none | no label; every case (`repokinds.go:34-37`) | nothing |

**When a change takes effect** (verified, `prflow.go:645,893-929`): the reviewer of a pull request is chosen when GAOS
plans its cards and does not change afterwards; the coding policy follows the kind whenever a review's context is built,
including a later review round of a pull request that is already open; a staging deploy uses the kind it finds.

### 2.2 Where the user sees and sets it

- **Repositories block** (`backoffice.html:276-319`). Every row whose entry `repoCheckable` accepts (`render.go:195`;
  never a placeholder or an entry that does not parse) gains a **kind control** under the name:
  - an auto-fix admin sees a native `<select>` with three options (`Backend only`, `Frontend and backend`, `No kind`);
  - everyone else sees the same words as a quiet chip. The kind and the instance's policy state are visible to every
    signed-in user on purpose: they are not secrets, and the guide renders booleans only, never a URL, token or path.
  Beneath the list, a closed `<details class="kind-guide">` summarised **What is a kind?** holds the guide (§2.3).
- **Kinds panel on the Agents page** keeps its per-repository selects and the two switches, uses the same option words
  (`kindLabel`, so "No kind", not "No kind (run every case)"), carries the guide in place of the one-line intro, and its
  summary becomes **Repository kinds for {{.ProductName}}** (it still ends "N of M with a kind · …"). **Its save applies
  only the rows the user changed:** each select is accompanied by a hidden `orig.<repo>` holding the value it was
  rendered with; the handler overlays only the rows whose posted value differs from `orig` onto the product's current
  kinds, then calls `SetRepoKinds`. A stale form therefore cannot revert a change made elsewhere; the window that remains is
  one request (§6).
- **A new action `kind`** on the existing route `POST /products/{id}/repos` (`repolinks.go`, `handleRepoLink`), beside
  `link`, `unlink` and `check`. Fields: `action=kind`, `entry` (any case), `kind` (`be`, `fullstack` or empty), `tab`.
  It runs after the admin gate, the replay refusal and the product read, and **before** `repoLinkAllowed` and the
  review-token checks: it makes no forge call and spends none of the ten-a-minute window. Refusals go through `refuse`:
  403 for a non-admin (existing); **404 `Not linked: <stored spelling>.`**; **422 `A repository kind is be or fullstack.`**
  (a fixed text; it never echoes the submitted value). The store returns `repoRefusal` for these two, as `SetRepoCheck`
  does (`cardrepo.go:49-51`), because `ErrNotFound` reads "No such product." (`repolinks.go:488-489`).
- **No-op.** A kind equal to the stored one writes nothing and emits no event; the toast says it is already that kind.
- **The toast** is composed by one function, `kindToast`, in `repokinds.go`, called by the handler (which holds the policy
  client); the store returns no toast text for this action. Sentences, verbatim, `<repo>` the stored spelling:
  - `be`: `<repo>: Backend only. Its pull requests go to the backend reviewer` + ` with the backend coding policy.` when the
    instance has it, else `; this instance has no coding policy to attach.` + ` Its staging runs cover the API and GraphQL
    cases when the QA tool supports kinds.` + (only when this is the product's first `be` repository and it has
    `fullstack` repositories) ` Frontend-and-backend repositories of this product stop creating API specs.`
  - `fullstack`: `<repo>: Frontend and backend. Its reviewer is chosen from the changed files. Its staging runs cover every
    case and may write browser specs.`
  - none: `<repo>: No kind. Its reviewer is chosen from the changed files, with no backend coding policy. Its staging runs
    cover every case.`
  - leaving `be` appends ` It no longer gets the backend reviewer or the backend coding policy.`
  - unchanged: `<repo> is already <label>.`
  - when another product also lists the repository (`repolinks.go:557-560`), append ` Only the first product that lists
    it gets its events.`
- **Confirm before leaving `be`.** A row whose stored kind is `be` carries `data-kind-guard="be"`; a small handler in
  `static/app.js` asks `Change the kind of <repo>? It will lose the backend reviewer and the backend coding policy.` on any
  change of that select, and on cancel sets the select back to `be` and stops the event. The Unlink confirmation
  (`backoffice.html:298`) gains the sentence `Its kind is forgotten.`

### 2.3 The guide (exact copy)

One shared template partial `kind-guide`, used in both places.

> **What is a kind?** A kind tells GAOS what code a repository holds. It changes how its pull requests are reviewed and
> what its staging runs cover. A pull request already planned keeps its reviewer; the coding policy and staging follow
> the kind from the next review round or deploy.
>
> (the table of §2.1, columns **Review**, **Staging run**, **Missing automation**)
>
> **Which should I pick?**
> - **A Go service** (backend, consumers, integrations): **Backend only**. Every finding of its reviews must then cite a
>   policy; a review without that evidence is not posted.
> - **A web app** (React, TypeScript): **No kind**. The frontend reviewer is chosen from the changed files, and running
>   every case on staging needs no kind. Choose **Frontend and backend** only if its staging deploys should write
>   missing browser specs (with "create missing automation" on).
> - **An automation suite**: **No kind**. Backend only would replace the automation reviewer.
> - **PHP, SQL migrations, documents, agent workspaces**: **No kind**.
> - **Not sure**: leave **No kind**; you can change it at any time. Unlinking a repository forgets its kind, so set it
>   again after linking.
>
> **On this instance:** Backend coding policy **available|off** · Frontend policy **available|off** · Automation policy
> **available|off**. Off means not configured or failed to start (see the log). A deployer turns them on
> (`GAOS_CODING_POLICY_URL`, `GAOS_CODING_POLICY_KINDS`; [docs](../docs/integrations/pr-agents.html#coding-policy)).

The last line is read from the running configuration: **Backend** is `available` when the server's PR flow holds a
coding-policy client with a base URL and not `disabled` (`flow.policy`, `main.go:688`; the same predicate as `Fetch`,
`codingpolicy.go:204`); **Frontend** and **Automation** are `available` when that client also lists them
(`kindEnabled`, `codingpolicy.go:97-99`). "Available" means the integration is set up; a catalog that is empty or TBD
still yields no policy for a given repository (`codingpolicy.go:229`).

### 2.4 UX specification

Laws applied, each once: Jakob (native select, native `<details>`), Hick (three options per row), Miller (one table and
five bullets), Von Restorff (nothing is highlighted: No kind is a normal state, not a warning), Fitts (select at least
32 px high with a 44 px hit area), Postel (the entry matches case-insensitively).

**Markup, per row** (so two engineers build the same thing): a `<form class="kind-control" hx-post="products/{{$d.ID}}/repos"
hx-trigger="change delay:400ms" hx-target="#sink" hx-swap="innerHTML" hx-disabled-elt="find select">` holding hidden
`action=kind`, `entry`, `tab` and a `<select id="kind-<slug>" name="kind" aria-label="Kind of <repo>" data-kind-guard="…">`.
The `id` derives from the stored entry (lower-cased, every character outside `a-z0-9` replaced by `-`), never from the row
index, so htmx restores focus to the same repository after the redraw even if a row above was unlinked.

**Busy and in-flight behaviour.** The existing busy guard marks a submit button (`static/app.js:463-487`) and a form with no
button shows nothing, so the select is itself the indicator: `hx-disabled-elt` disables it for the request, CSS draws a
disabled select at reduced opacity with `cursor: progress`, and `aria-busy="true"` is set on the form. A disabled select
cannot take a second change, so nothing is dropped silently. The 400 ms debounce means arrowing through the options with the
keyboard sends one request for the last value; the busy state starts when the request does, not at the first key.

Motion (`review-animations`): no entrance animation; the guide opens with the native `<details>` behaviour; nothing
animates on a live refresh; reduced motion needs no override.

Edge cases the implementation must hold (`break-ui`): a 200-character or four-segment name wraps and never widens the
row; 64 repositories (the cap, `repolinks.go:23`) scroll inside the existing 320 px block; a product with no repository
shows no control; a repository unlinked while the page is open answers 404 `Not linked: …`; a viewer who is not an admin
sees a chip, never a select.

## 3. Change list

25 files = 11 code (rows 1-11) + 7 docs (rows 12-18) + 4 registers and counts (rows 19-22) + 3 tests (rows 23-25).

| # | File | Change |
|---|---|---|
| 1 | `dashboard/repokinds.go` | `MemStore.SetRepoKind(ctx, productID, entry, kind, actor)`: under the store lock, `entry` must be one of the product's repositories (case-insensitive, else `repoRefusal{404,"Not linked: <stored>."}`; an unknown product stays `ErrNotFound`), `kind` must be `be`, `fullstack` or `""` (else `repoRefusal{422,…}`); an unchanged kind returns without writing or emitting; otherwise it sets one key, leaves the other kinds and both switches untouched, and emits `RecordUpdated` `<product>: kind of <stored> <prev> → <new> by <alias>` (`none` for empty; rule `repo-kind`). Also `kindToast`, `kindGuideOf(policy *codingPolicyClient) KindGuide{Backend, Frontend, Automation bool}` (nil-safe) |
| 2 | `dashboard/store.go` | interface method `SetRepoKind`; `readOnly` stub refuses with `reject(replayRefusal)` (beside `store.go:646`) |
| 3 | `dashboard/store_arcade.go` | `ArcadeStore.SetRepoKind` wraps `s.proj.SetRepoKind` as `SetRepoKinds` does (`store_arcade.go:610-614`); `repoKinds` is already persisted |
| 4 | `dashboard/repolinks.go` | `handleRepoLink` whitelist gains `kind`; the branch of §2.2 after the replay refusal and the product read, before `repoLinkAllowed`; builds the toast with `kindToast` |
| 5 | `dashboard/handlers_assign.go` | the `kinds` branch applies only the rows whose value differs from `orig.<repo>`, overlaid on the current kinds (read with `s.store.Masters`); `AgentAssign` rows use `kindLabel` |
| 6 | `dashboard/view.go` | `ProductDetail.RepoKinds map[string]string` **keyed by the stored entry** (as `RepoChecks`, `view.go:140-142`), `ProductDetail.KindGuide`, `AgentAssign.Guide`, `RepoKindPick.Orig` |
| 7 | `dashboard/handlers_bo.go` | fills those fields from `m.RepoKinds[strings.ToLower(r)]` for each `r` in `m.Repos` and from `s.flow.policy` (nil-safe) |
| 8 | `dashboard/render.go` | template funcs `kindLabel` (`be` → `Backend only`, `fullstack` → `Frontend and backend`, `""` → `No kind`) and `kindID` (the entry slug of §2.4) |
| 9 | `dashboard/templates/backoffice.html` | the `kind-guide` partial; the per-row form and the "What is a kind?" `<details>` in `#repoBlock`; the Agents panel: guide, summary, `orig` hidden fields, option words; the Unlink confirmation sentence |
| 10 | `dashboard/static/app.css` | `.kind-control`, `.kind-chip`, `.kind-guide`, the disabled-select treatment; no new colour; the comment naming the old label at `app.css:1841` |
| 11 | `dashboard/static/app.js` | the `data-kind-guard` confirm handler of §2.2 |
| 12 | `pustaka/docs/integrations/agents.html` | `#repo-kinds`: the table becomes the three columns of §2.1; a new `h3 id="repo-kind-choose"` ("Which kind do I choose?"); the sentence at line 382 names the Repositories block too; the `acme/route-web` example stays `fullstack` and says why (its staging deploys write browser specs); links `pr-agents.html#coding-policy` |
| 13 | `pustaka/docs/integrations/pr-agents.html` | `#linked-repos`: one paragraph on the kind control |
| 14 | `pustaka/docs/assets/toc/integrations.js` | ToC text for both pages |
| 15 | `pustaka/docs/changelog.html` | v0.99.0 |
| 16 | `pustaka/docs/assets/toc.js` | `semver: "0.99.0"` |
| 17 | `pustaka/docs/product/decision-log.html` | D-140 above D-139, with "see also D-103, D-135, D-136" (D-140 changes no behaviour); entry count |
| 18 | `pustaka/docs/assets/toc/product.js` | the QA case count and the Go-test count (lines 162 and 168) and the decision count |
| 19 | `pustaka/docs/product/qa-test-plan.html` | rows and `h3`s of §4; the row text of TC-819 (its assertion changes); the counts |
| 20 | `deploy/check-workspace.sh` | the Go-test count and the three prose counts of §3.2 |
| 21 | `README.md` | the test and case counts, `Product version 0.99.0` |
| 22 | `.claude/rules/qa-test-plan.md` | highest and next TC, the counts, the `dashboard (go test)` row range |
| 23 | `dashboard/repokinds_test.go` (existing, six tests at `:17,70,96,144,198,219`) | adds TC-1204, 1205, 1208, 1209; edits `:61` to expect `Repository kinds`; the restart test at `:70` gains the per-row setter |
| 24 | `dashboard/repolinks_test.go` | adds TC-1206, 1207 |
| 25 | `dashboard/store_conformance_test.go` | the read-only refusal map gains `SetRepoKind` |

`dashboard/templates/page.html` is not changed: its `?v=` is a fingerprint computed at render time (`page.html:46-50`).
No event type is added (BR-05): `RecordUpdated` carries it, as `SetRepoKinds` does (`repokinds.go:72`). No schema statement
changes.

### 3.1 Phases

| Phase | Rows | Exit |
|---|---|---|
| P1 store, route, toast | 1-4, 8 (`kindID` aside), 23 (TC-1204, 1205), 24 (TC-1206), 25 | `cd dashboard && go vet ./... && go test -run 'SetRepoKind\|TheKindRoute\|RepoKindsAre' ./...` passes |
| P2 views and UI | 5-11, 23 (TC-1208, 1209), 24 (TC-1207) | `go test ./...` in `dashboard/` passes; the page renders locally (`/run`) with the guide and the select |
| P3 docs and registers | 12-22 | `cd pustaka && go run . check ./docs` valid and `./deploy/check-workspace.sh` "all checks passed" |
| P4 verification | — | `go test ./...` in `dashboard/` and `pustaka/`; manual TC-1210 in both themes; `/code-review` |

### 3.2 Counts (before → after)

Go tests 1044 → **1050** (six added, `deploy/check-workspace.sh:118-122`; `dashboard/` 1019 → 1025). Register cases 1194 → **1201**
(six Go cases and one manual). Decisions "One hundred and thirty-eight entries" → "One hundred and thirty-nine entries".
The prose strings: `one thousand and forty-four` → `one thousand and fifty`; `one thousand one hundred and ninety-four`
→ `one thousand two hundred and one` (register lede and intro, `toc/product.js`); README `1044 Go tests: 1019 in dashboard/`
→ `1050 Go tests: 1025 in dashboard/`, `1194 registered test cases` → `1201`. Highest TC `TC-1203` → `TC-1210`.

## 4. Tests (each also a row of the QA register, in the same commit)

Next free id is `TC-1204` (highest in use `TC-1203`, `pustaka/docs/product/qa-test-plan.html:1285`).

| TC | Polarity | Test | File | Asserts |
|---|---|---|---|---|
| 1204 | + | `TestSetRepoKindChangesOneRepositoryAndKeepsTheRest` | repokinds_test | sets and deletes one kind; the other kinds and both switches are untouched; one event `<prev> → <new>` with the alias, no email, the stored spelling; an unchanged kind writes nothing and emits nothing |
| 1205 | − | `TestSetRepoKindRefusesAnUnlinkedRepositoryABadKindAndAReplay` | repokinds_test | the 404 and 422 texts verbatim (the 422 never echoes the input); nothing stored on a refusal; the read-only store refuses |
| 1206 | − | `TestTheKindRouteIsAdminOnlyAndNeverCallsTheForge` | repolinks_test | 403 viewer, 404, 422; a replay refused first; zero forge hits during ten kind changes; the link window not spent (a link after ten changes answers 200); the unchanged and the downgrade toasts |
| 1207 | + | `TestTheRepositoriesBlockShowsEachKindAndOnlyAdminsGetTheSelect` | repolinks_test | a mixed-case entry (`Acme/Route-API`) shows its stored `be`; an admin page has the select with the stored value, a viewer page a chip; a `be` row carries `data-kind-guard`; no control for a placeholder or an unparseable entry; the select id is stable when a row above is unlinked; the Unlink confirmation names the kind; the guide is present |
| 1208 | + | `TestTheKindGuideStatesEveryEffectAndFollowsTheInstancePolicy` | repokinds_test | the guide, in the block and in the Agents panel, names the backend reviewer, the first assigned reviewer, the coding policy, "not posted", "QA tool supports kinds" and "create missing automation"; the instance line is `off` with no client or a disabled one, Backend `available` with one, Frontend and Automation only when listed; no URL, token or path in the HTML; the three toast sentences, the leaving-`be` suffix, the no-policy variant and the first-`be` clause verbatim |
| 1209 | + | `TestTheBulkSaveAppliesOnlyTheRowsTheUserChanged` | repokinds_test | a per-row change made after the Agents form was rendered survives that form's save; a row the user changed in the form is applied; the switches are saved |
| 1210 | + | manual, browser | — | both themes, keyboard only (arrowing sends one request), a second change during a request is impossible (the select is disabled), the confirm on leaving `be` and its cancel, reduced motion, a viewer account, 64 repositories and a 200-character name |

The restart test at `repokinds_test.go:70` is extended for the per-row setter; its register row text is extended with it, so
the Arcade persistence of `SetRepoKind` is covered without a new case.

## 5. Alternatives and non-goals

**Decided by the operator (2026-12-18): keep one knob.** The alternative was to give the backend reviewer the backend catalog whatever the kind. The incident came from
`policyKindFor` returning `""` for the backend reviewer on a repository of no kind (`prroute.go:137-147`). Changing that
rule would fix every future Go repository without anyone setting a kind, and it needs no new UI. It was not taken because
D-135 and D-136 decided that the policy follows the repository kind, never the role, and that every other case gets none
(`decision-log.html:2287,2293`); it is a product decision, not a UI one. The operator kept the rule. They also announced a follow-up, not part of
this change: a `frontend` kind that brings its own coding-policy repository, and an `automation` kind that brings an
automation template, next to the Go policy that runs today. The per-row control and the guide are built so a new kind is one
more option and one more row of the §2.1 table.

**Accepted risk: one knob, two effects.** A kind decides both the review policy and the staging scope; setting `be` to
get the policy also narrows the staging run and changes what sibling `fullstack` repositories create. The guide and the
toast say so; this design does not split them.

**Rejected: only rewrite the copy.** The honest words would still sit on a collapsed Agents page, away from the list the
operator looks at.

**Rejected: a bulk "set every Go repository to Backend only".** GAOS holds no language fact about a repository; a guess
would be a silent policy change.

**Rejected: an `fe` kind.** It would open a vocabulary (`repoKindOK`, `repokinds.go:21`) and promise a forced frontend
reviewer and a frontend catalog that today is a deployer switch (`GAOS_CODING_POLICY_KINDS`). That is its own decision.

**Non-goals.** Changing what a kind does; adding a kind; touching `GAOS_PR_MAX_OPEN`, `GAOS_CODING_POLICY_*` or any deploy
variable; inferring a kind; any change to the card repository chip of D-139.

## 6. Risks

- **A select that submits on change can fire by accident.** Mitigated by the 400 ms debounce, by the confirm on leaving
  `be` (the change that loses a policy), by the toast that states the effect, and by the event line that records
  `<prev> → <new>`.
- **Copy drifts from the code again.** TC-1208 fails when the guide stops naming each effect.
- **The bulk editor and the per-row control write the same map.** The bulk save applies only changed rows, so a stale
  form cannot revert another change; the window that remains is the one request between reading the current kinds and
  `SetRepoKinds`. Accepted: admins only, one product.
- **Turning on the policy can fail reviews.** A review with findings and no policy evidence fails its card with
  `review-missing-policy-evidence` and posts nothing (`prreview.go:633-639`). The guide says so. After the sixteen Go
  repositories were set to `be` (done by the operator before this change), watch for that reason on the board.
- **A repository listed by two products.** Only the first product's kind is read (`prflow.go:924-926`); the toast says so.
