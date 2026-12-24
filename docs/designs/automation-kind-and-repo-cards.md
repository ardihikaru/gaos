# Kind "automation", no card without a repository, and a re-review when a pull request is ready

Status: Approved, revision 2 after four reviews (`reviews/automation-kind-and-repo-cards-review-1.md`); the operator asked to proceed without an approval step · Target: v0.125.0 · Decisions: D-166 (the kind), D-167 (no card without a repository)

Three operator requests in one release. Names in the examples are invented (`acme/route-tests`, D-085).

## 1. Problems

**1.1 No kind for an automation repository.** A linked repository has the kind `be`, `fe`, `fullstack` or none
(`dashboard/repokinds.go:19-26`). The guide tells an operator to leave an automation suite on *No kind*
(`dashboard/templates/backoffice.html`, `define "kind-guide"`). Its reviewer is then chosen from the changed
files (`dashboard/prroute.go:95`), so a pull request with one `.sql` or `.py` file goes to the backend reviewer,
and `policyKindFor` (`prroute.go:140`) attaches no policy. Only a repository listed in the auto-fix form
(`automationOnly`, `dashboard/monorepo.go:42`) is always reviewed under the automation policy.

**1.2 Cards with no repository.** Backlog fills with *Confirm boundaries against the diagrams and ADRs*, *Design
the objective* and others. Root cause:

- One function writes these titles: `MemStore.PlanWorkflow` (`dashboard/store_mem.go:2157`), a fixed template of
  8 tasks when no story is picked. *Design the objective* appears only in that case.
- One route plans and stores it for a person: `POST /workflows` (`dashboard/handlers_cw.go:68`), the last step of
  the wizard behind three buttons: *Create workflow* in the top bar (`templates/chrome.html:40`) and in a
  product's title row (`backoffice.html:249`), and *New task* on the board (`backoffice.html:528`). Nothing plans
  them on a timer, and a restart plans none.
- The wizard never asks for a repository and the tasks carry no `DedupKey` (`store_mem.go:2327`), which is what a
  card's repository is derived from (`dashboard/cardrepo.go`, `derive`). So each run adds 8 or more cards that
  say *No repo*.
- With `GAOS_RUNNER=manual` nothing starts them, so they stay in Backlog for good.

Two more places make a card with no key: the product seed (`dashboard/seed.go:440-450`) and the QA catalog's card
of a new epic (`dashboard/qacatalog_create.go`, `qaAddCardLocked`). A policy card has a key but shows no
repository (`cardrepo.go`, the `policyKeyPrefix` case).

**1.3 A pull request that becomes ready is not re-assessed at once.** Brain Town sends `pr.opened` for GitHub's
`opened`, `reopened` and `ready_for_review`. A draft with `#1-re-review` or `#2-re-review` waits with the reason
"draft" (`dashboard/rereview.go`, `reReview`, through `prepare`). When it becomes ready, `prFlow.handle` finds
the first review's card, logs "duplicate" and stops (`dashboard/prflow.go:760-766`): it never looks at the
labels. Only the poll repairs it, up to 2 minutes later, and up to 1 hour later for a pull request older than 7
days (`fixPRInterval` and `pollRow`, `dashboard/fixprpoll.go`).

## 2. What changes for a person

**Kind.** Both kind selects (the product page's Repositories block and the Agents page) offer **Automation only**.
Such a repository:

| | Automation only |
|---|---|
| Review | The automation reviewer, or the first assigned reviewer when it is not assigned, whatever files changed; the automation coding policy when the instance has one and it is not empty, and then a review that cites no policy evidence is not posted |
| Staging run | No label; every case runs, as for No kind |
| Missing automation | Nothing, as for No kind |
| Merge | No unit-test card, unit watch, review fix or revision round, as for a repository listed in the auto-fix form (D-121) |

**Cards.** The three wizard buttons are gone. The board keeps *New repository task* (D-155), which asks for the
repository and is now the primary button. Existing cards with no repository that never ran and only wait are
canceled at the start of this version (§3.2, item 6). A policy card shows the policy repository. A new epic of the
QA catalog is recorded and makes no card any more.

**Re-review.** A pull request that is opened, reopened or marked ready with one of the two labels on it is weighed
for that round at once. Every condition of D-158 stays: at most 3 reviews, a new commit since the last review,
no draft, the card cap.

## 3. Implementation

### 3.1 The kind

- `repokinds.go`: `RepoKindAuto = "automation"`; `repoKindOK` accepts it; `kindWord` gives "Automation only"; the
  two refusal texts read "a repository kind is be, fe, fullstack or automation" (and capitalised, with a full
  stop, in `SetRepoKind`). `withRepoKind` returns the specs unchanged for it, so the `e2e-kind` label vocabulary
  and the QA tool's contract stay closed. `createLevels` (`stagingcreate.go:68`) already answers nil for it.
- `kindToast`: "<repo>: Automation only. Its pull requests go to the automation reviewer with the automation
  coding policy. Its staging runs cover every case." or, without the policy, "...go to the automation reviewer;
  this instance has no automation coding policy to attach. Its staging runs cover every case." Leaving the kind
  adds "It no longer always gets the automation reviewer."
- One predicate, `automationRepo(m Master, entry) bool` beside `automationOnly` (`monorepo.go:42`): the entry has no
  automation directory, and its kind is `automation` or `automationOnly` holds. It replaces `automationOnly` at
  every caller: `prflow.go:274`, `:1042`, `prroute.go:183`, `prrevision.go:239`, `reviewdefect.go:106`, `:239`,
  `unitchecks.go:112`. So `classifyReviewer` and `policyKindFor` do not change. The kind `be` or `fe` still wins.
- A repository with an automation directory also holds application code. Both setters refuse the kind for it, 422:
  "<repo> has an automation directory, so it also holds application code. Choose another kind." When a directory
  is added later, the predicate ignores the kind.
- The kind does not choose where QA specs are written; that stays the auto-fix form's list. The guide says so.
- `static/board.js` `KINDS` and `app.css` get the kind's dot, in the colour and shape style of the other three.
- Storage is unchanged: `repoKinds` is a schema-less map (`store_arcade.go:1104`, `:1954`).
- Templates: the option in both selects, a row in the guide's table, the guide's advice for an automation suite
  becomes **Automation only**, and the guide's last line names `GAOS_CODING_POLICY_URL`,
  `GAOS_MINIMAL_CC_POLICY_URL` and `GAOS_AUTOMATION_POLICY_URL` in place of the retired
  `GAOS_CODING_POLICY_KINDS`.

**The policy source.** Nothing new is configured in code. The automation catalog is read from
`GAOS_AUTOMATION_POLICY_URL` (D-162), and the policy numbers from the `auto=owner/repo` entry of
`GAOS_POLICY_REPOS` (D-157). The guide on the page says whether the first is set.

### 3.2 No card without a repository

1. Delete the routes `GET /ui/cw`, `POST /ui/cw/step/{n}` and `POST /workflows` (`main.go:951-953`), the file
   `handlers_cw.go` (its helpers `toast`, `itoa` and `knownProduct` move to a kept file when something else uses
   them), `templates/workflow.html`, `CWView` and its parts in `view.go`, the include in `page.html:73`, the
   three buttons, and the wizard's rules in `static/`. A request to a deleted route is an ordinary 404.
2. The empty board says "No cards yet. A pull request in a linked repository makes one, and so does New
   repository task." The words about *New repository task* appear only when the button does. The board help's
   first step says the same in place of the wizard's text.
3. **The desk.** `CreateWorkflow` was the only code that gives a new product a desk (`store_mem.go:2269-2298`), and
   without one a pull request plans no card (`prflow.go:241`) and *New repository task* is refused
   (`store_arcade_repository_task.go:52`, `:73`). The block becomes `seatDeskLocked(productID) int`, which seats an
   idle desk at the same place in the order and gives it the next `wf-<n>` id when it has none. `CreateProduct`
   calls it (its Result carries the floor, so ArcadeDB writes the `Workflow` row), `CreateWorkflow` uses it, and
   the start calls `SeatDesks(ctx)` for products that have none.
4. The seed plans no workflow: step 9, step 10 and `seedPlan` go, and with them the need for `plan.goal` and the
   readiness refusal of step 7. The score is still answered. `plan` is optional and not used, so old files load. An
   epic is still required. `seedOut.Tasks` stays and counts the cards the product already has.
5. **The QA catalog.** A new epic is recorded and makes no card: `qaAddCardLocked` goes, `CardsAdded` stays 0 and
   `CardsDeferred` answers the new reason `no-repository` when epics were added (`replay` while parked, as today).
   Its card depended on a review only the wizard planned. BR-54 is amended.
   A policy card works in the backend policy repository, `policyReposFromEnv`'s `be` entry (`policynumber.go:409`),
   source "policy"; none set: no repository, as today.
6. **The sweep.** `CancelCardsWithoutRepo(ctx)` on `Store`, `MemStore`, `ArcadeStore` (through `mutate`) and
   `readOnly` (does nothing), in the new `dashboard/norepo.go`. After this change nothing makes a card with an
   empty `DedupKey`, so every such card is an old one. It cancels, with rule `no-repository`, a card with an empty
   `DedupKey` that has no run and no attempt, and is PENDING, READY or DEFERRED, or BLOCKED with the reason
   `ReasonDesignUnreviewed` or `ReasonQaEpicAdded`. Every other BLOCKED card (an egress refusal, an expired
   question) waits for a person and stays. A workflow with such a card (empty `DedupKey`; before v0.126.1 any card) in DISPATCHED, RUNNING, AWAITING_INPUT or REVIEW
   is left whole and is named in the log. It depends on no setting, so it runs at every start and finds nothing
   after the first. `main.go` calls it after the load and **before** `Reconcile` (`main.go:380`), not while parked, and logs the ids.
   The event is the existing `TaskMoved`. The Result carries `Floor`, or ArcadeDB would not write the task rows
   (`store_arcade.go:775`); it is empty when nothing changes.
7. `PlanWorkflow` and `CreateWorkflow` stay in the store. No route calls them any more. The scheduler, the design
   gate and the conversations still serve cards planned earlier, and their tests build those cards with these
   two methods. A comment on each says so. `TestNoRouteMakesACardWithoutARepository` holds the line.

### 3.3 Re-review on ready

At the end of `prFlow.handle`, for `pr.opened` on GitHub that was read and is neither draft, fork nor stranger:
when the pull request's labels hold `#1-re-review` or `#2-re-review`, call `reReview` with them, after the planning
switch. `reReview` holds its own claim per pull request and plans a round once, so an event together with the
poll plans one card. The outcome stays `flowDone`; the poll repeats what fails.

## 4. Tests

Go tests, one register row each, from TC-1475:

1. The kind `automation`: accepted by both setters, survives a store restart, other values refused.
2. Routing: any files (a `.sql` one too) go to the automation reviewer with the policy kind `auto`, no changed
   file is read; a merge plans no unit-test card; a staging spec gets no `e2e-kind` label.
3. The page: both selects offer *Automation only*, and the toast with and without the policy; a repository with an
   automation directory is refused.
4. No route makes a card without a repository: the three routes are 404, no page has a wizard button.
5. The seed adds no card.
6. The QA catalog: a new epic is recorded, makes no card and answers `no-repository`.
7. The sweep: the cards and reasons of §3.2 item 6, each kept case, an active workflow left whole, a second call
   that changes nothing, and an ArcadeDB restart.
   A product made through the route has a desk, also after a restart, and then a pull request plans a card.
8. A policy card shows the policy repository.
9. Ready: a draft with `#1-re-review`, reviewed before, with a new commit, gets round 2 from its `pr.opened`
   event without a poll; no label, or no new commit, plans nothing; a repeated event plans one card.

Existing tests of the wizard's routes and pages are deleted, and their register rows are struck as Retired with
the case that replaces them. Tests that only use the store methods stay.

## 5. Alternatives

- **Ask for a repository in the wizard.** It would keep the fixed template, whose cards the operator does not
  want. *New repository task* already makes a card for a chosen repository.
- **Hide cards with no repository.** They would still count and hold prerequisites, unseen.
- **Delete the old cards.** The event stream is the record (BR-04); a canceled card keeps its history.
- **Store the kind as `auto`.** The operator's word is `automation`, and the page's log reads better with it.

## 6. Risks

- The cancel cannot be undone (`CANCELED` has no exit, `dashboard/taskstate.go:96`). It covers every product of
  the instance, not one. An operator who wants to keep such a card must start it before the upgrade.
- After a rollback, an older version reads the kind `automation` as unknown: its reviewer is chosen from the
  files again, and saving the Agents page's kinds form is refused until the value is changed.
- With a re-review label, a ready event reads the pull request again and the reviews, as a label event does.
- Keyed QA cards (runs, creates, bundles, planner) of a product whose auto-fix form lists no automation repository
  still show no repository. They are asked for by a person or the QA tool; D-167 names them as the exception.

## 7. Not in this change

Setting the kind of a real repository (an operator does it on the page); the policy portal; removing
`PlanWorkflow`, `CreateWorkflow` and the design gate; a re-review without a new commit.

## 8. Files

`dashboard/`: `repokinds.go`, `prroute.go`, `prflow.go`, `cardrepo.go`, `qacatalog_create.go`, `seed.go`,
`norepo.go` (new), `store.go`, `store_mem.go`, `store_arcade.go`, `main.go`, `view.go`, `handlers_cw.go`
(deleted), `templates/{backoffice,chrome,page}.html`, `templates/workflow.html` (deleted),
`static/{app.css,app.js}` and tests. Docs: `pustaka/docs/integrations/{pr-agents,agents}.html`,
`product/{brd,decision-log,qa-test-plan}.html`, `guide/qa-sync-api.html`,
`delivery/implementation-plan.html`, `changelog.html`, `assets/toc.js`, `assets/toc/product.js`,
`README.md`, `deploy/check-workspace.sh`, `.claude/rules/qa-test-plan.md`, `deploy/acceptance/live-aim-run.sh`, `deploy/seed/README.md`, `deploy/seed/seed.sh`.

Order: re-review; kind; desk and sweep; wizard, seed and QA catalog; documents. Each step ends with `go build ./...`,
`go vet ./...` and all Go tests at exit code 0; the last also with `pustaka check`, `check-stacks.sh` and
`check-workspace.sh`.

`live-aim-run.sh` posts to `/workflows` for TC-303. It plans its card through another existing route if one can make
a runnable card in its setup; otherwise TC-303 is retired with that reason on its row.
