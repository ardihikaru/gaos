# Review a dropped pull request by hand, and give each repository its own coding policy

Status: **Approved** by the operator on 2026-12-22, with the Pull requests page button added (revision 3; after round 1: `reviews/manual-pr-review-review-1.md`,
`reviews/manual-pr-review-security-review-1.md`; the triage is at the end of the first).

Terms: an **auto-fix admin** is an account on the list `GAOS_AUTOFIX_ADMINS` names (`dashboard/handlers_autofix.go:18`).
A **repository kind** is what an operator says a repository holds (D-140). A **catalog** is one coding policy list the
documentation portal serves (`be`, `fe` or `auto`); the **policy part** is that catalog rendered into the packet a
reviewer reads. An **automation-only** repository is listed as an automation repository with no directory
(`dashboard/monorepo.go:42`). The **assignment gate** plans a card only for a role with an assigned agent (D-102).

## 1. The problem

1. **A dropped review cannot be brought back.** While the AI manager switch is off (BR-77), an opened pull
   request gets no reviewer card, only an `ai:dropped` notice (`dashboard/prflow.go:379-396`,
   `dashboard/aimswitch.go:192`). D-133 and `docs/designs/aimanager-switch.md` §5.4 say there is no recovery: the
   event reader's cursor has moved on. The operator wants to start that review from the Notifications page.
2. **A frontend repository often gets the wrong policy or none.** The reviewer role follows the changed files
   (`dashboard/prroute.go:95`). In a web application's repository one `.graphql` or `.sql` file picks the backend
   reviewer, which on a repository not of kind `be` gets no policy (`:136`), and one `Dockerfile` picks the
   automation reviewer and its policy.
3. **Two catalogs do not fit.** The policy part is capped at 36 KiB = 36,864 bytes (`dashboard/codingpolicy.go:30`).
   Rendered with rule and expected fix, a 62-policy frontend catalog needs 42,382 bytes and a 56-policy automation
   catalog 44,637 (computed on 2026-12-22 with the renderer's own field limits), so both fall to a 200-character
   rule with no expected fix, for every policy at once (`:408-427`).
4. **The contract shows Go examples to every reviewer** (`dashboard/prreview.go:167`), an accepted risk of D-136.

The portal starts serving `fe` and `auto` in its own repository (an assumption about a service outside this one).
Until it does it answers `tbd`, and a review runs with no policy, as today.

## 2. Review now

### 2.1 The control

`aimswitch.go` gains `aiDropText(what, ref, agent)`, which `aiDropLocked` uses to write the sentence, and
`aiDropIsReview(n Notice) bool`, true when the kind is `ai:dropped` and the text equals
`aiDropText(aiPROpened, n.Ref, role)` for a role in `reviewerRoles`. Writer and reader share one function, so a
wording change cannot remove the control from new notices; one test pins the sentence for stored ones.

`buildNotices` (`dashboard/bell_view.go:197`) gives such a notice an action when its ref parses, the product still
lists the repository (`productOwns`), and the product has a review row for it (`PRKindReview`) in state `open`. It
is computed at render, so older notices get it too. Rows and cards are read once per product per render.

| First condition that holds | What the row shows |
|---|---|
| A reviewer card exists (key `owner/repo#n:pr-reviewer`) | the existing `Card` link, to that card |
| The row waits for card room (`CapSkippedAt > 0`) | "Waiting for room" |
| The view is a replay | nothing |
| Not an auto-fix admin | disabled `Review now`, "Only an auto-fix admin can start a review." |
| The switch is off | disabled `Review now`, "AI manager is off." and a link to Integrations |
| Otherwise | `Review now` |

Only the newest eligible notice of a pull request carries it. A reason is visible text joined with
`aria-describedby` (the D-142 pattern). The form uses `hx-post`, `hx-target="#sink"`, `hx-swap="innerHTML"` and
`hx-disabled-elt="find button"`; the page's own busy guard (`static/app.js`) draws the running state.

**The Pull requests page** (the operator's addition) offers the same action, by the same table, on every open review
row with no reviewer card: the enabled button in the list, and the button or its reason in the row's drawer. So a drop
past the bell's cap of 100 notices a day, or past the newest 200 shown, can still be started. That form posts
`view=prs`, whose success answers the toast and `HX-Trigger: prs-changed`, as Re-sync does.

### 2.2 The route

`POST /products/{id}/prs/review`, form fields `ref` and `view`, in `dashboard/reviewnow.go`. The gate's session, origin and
read-only checks apply. Then, in order, each refusal a toast through `retargetFail`, none of them after a forge read:

| Check | Status and text |
|---|---|
| no session | 401, as `handlePRResync` |
| not an auto-fix admin | 403 "Only accounts on the auto-fix admin list can start a review." |
| replay | 409 "This view is a replay; nothing is written." |
| form over 8 KiB or unreadable | 400 "The form could not be read." |
| no review row of this product with that repo and number | 404 "No such pull request." |
| `productOwns` is false | 422 "GAOS no longer follows this repository for this product." |
| the first product that lists the repository is another one | 409 "Another product receives this repository's events; start the review there." |
| a reviewer card exists | 409 "This pull request already has a review card." |
| the switch is off | 409 "AI manager is off. Switch it on in Integrations first." |
| the runner is off | 409 "The runner is off (GAOS_RUNNER); no review can start." |
| `forgeHas(flow.gh, row.Repo)` is false | 422 "Reading pull requests from this repository's forge is not configured." |
| this pull request is being started | 409 "GAOS is already starting this review." |
| 10 starts in the last minute, whole instance | 429 "Too many reviews started in the last minute. Try again in a minute." |

The last two are a mutex-guarded in-flight set and a time window on `prFlow`, the shape of `ResyncRow`
(`dashboard/fixprpoll.go:546-571`); the rate is counted after the in-flight check.

### 2.3 The plan

`prFlow.reviewNow(ctx, productID string, row PullRequest, actor string) (reviewToast, *reviewRefusal)` in
`dashboard/reviewnow.go`; `reviewRefusal` carries a status and a text. The handler calls it with
`context.WithoutCancel` and a 90-second deadline, so closing the tab cannot cut a write in half.

1. `prepare` (`dashboard/prflow.go:1090`): the draft, fork and stranger gates.
2. A merged or not open pull request is refused.
3. `handle` with the event `replanCapped` builds (`dashboard/prcap.go:127`). Classification, assignment gate, card
   cap and context fetch run as for a delivery. A card is found by its de-duplication key, so the QA card already
   there is not planned again.
4. The reviewer card is read back by key. If it is missing, the first match below answers.

| Detected by | Status and toast |
|---|---|
| `prepare` error, `lookupTransient` | 424 "The forge could not be read; try again in a minute." |
| `prepare` error, any other | 422 "The forge refused to show this pull request; check GAOS's access to the repository." |
| `prepare` skip | 422 "GAOS does not review this pull request: it is a draft." / "…: it comes from a fork." / "…: its author is not a member of the repository." |
| merged or not open | 409 "This pull request is no longer open." |
| `handle` returned `flowRetry` | 424, the first text |
| the row now has `CapSkippedAt > 0` | 200 "The card cap is full. The review is planned when there is room." |
| no role of `reviewerRoles` runs for the product | 422 "No reviewer agent is assigned to this product." |
| the switch is now off | 409, the switch text |
| otherwise | 409 "GAOS planned no review: the pull request changes only QA files, or its state changed meanwhile." |

### 2.4 The start

One new store method, `ReadyReviewCard(ctx, productID, taskID, actor string) (Result, error)`: a card of a reviewer
role on the product's pull-request lane that is `PENDING` moves to `READY`, its event naming `actorAlias(actor)`;
in any other status it changes nothing and returns no error; another card is `ErrNotFound`. `ArcadeStore` wraps it
in `mutate`, `readOnly` refuses. It exists because `legalMove` (`dashboard/board.go:229`) leaves this hop to the
scheduler, which may take two seconds or have done it already.

The handler then re-reads the card and, when it is `READY`, calls `MoveCard` to the working column: the board's own
start, persisted by `store_arcade_blueprint.go:176`, with every gate (switch, runner, readiness, BR-38, BR-39,
context, BR-32). It re-reads the card afterwards; **the card's status, not the error, picks the toast**:

| Status after | Toast (all 200) |
|---|---|
| `DISPATCHED`, `RUNNING` or later | "Review of <ref> started." (also when the scheduler or a second click was first) |
| `READY` or `PENDING` | "Review of <ref> is planned but has not started: <gate sentence>. Start it from the board." |
| `BLOCKED` | "Review of <ref> is blocked: <gate sentence>. Unblock it on the board." An egress refusal ends here (`dashboard/runner.go:698-723`). |

The gate sentence is printed only for an `ErrRejected`; those are GAOS's own words, with a detector name and an
offset at most. Any other error prints "its state could not be recorded; check the board" and logs the error class.
Every click that passes §2.2 logs the ref, `actorHandle` and the outcome. The start is not counted by the unattended
daily cap: a person asked for it, as on the board. The answer re-renders the page with
`renderBOView(…, "notifications")`; refusals answer the toast only.

## 3. Repository kind `fe`

`RepoKindFE = "fe"`, "Frontend only", between the other two in both selects of `dashboard/templates/backoffice.html`.

| Place | For `fe` |
|---|---|
| `repoKindOK` (`dashboard/repokinds.go:24`) | accepted; both refusals read "a repository kind is be, fe or fullstack" |
| `classifyReviewer`, `classifyReviewerRole` (`dashboard/prroute.go:95,168`) | always `pr-reviewer-fe`, no file read |
| `reviewerLensRules` (`dashboard/prreview.go`) | the frontend lens gains the automation lens's CI sentence, as a `fe` repository's workflow changes no longer reach that reviewer |
| `withRepoKind` (`dashboard/repokinds.go:33`) | the staging card is labelled `e2e-kind:fullstack`; there is no new label value |
| `createLevels` (`dashboard/stagingcreate.go:68`) | `WEB` and `E2E`, never `API` |
| `dashboard/static/board.js:173`, `app.css` | chip word "front end"; dot `.repo-dot.is-fe`, the right half filled |

Texts. `kindToast`: "<repo>: Frontend only. Its pull requests go to the frontend reviewer with the frontend coding
policy." or "…; this instance has no frontend coding policy to attach.", then "Its staging runs cover every case and
may write browser specs." Leaving `fe` adds "It no longer always gets the frontend reviewer." Guide row: Review "The
frontend reviewer, or the first assigned reviewer when it is not assigned, whatever files changed. It is given the
frontend coding policy when the instance has it, and then a review that cites no policy evidence is not posted.";
Staging run "Labelled `e2e-kind:fullstack`. Every case runs."; Missing automation "May create browser specs."
The "A web app" bullet becomes "**A web app** (React, TypeScript): **Frontend only**." with the same evidence
sentence as the Go bullet. The `kindToast` of kind `be` loses nothing.

`policyKindFor(repoKind string, automationOnly bool, role string) string`, first match: kind `be` → `be`; kind `fe`
→ `fe`; automation-only → `auto`; role `pr-reviewer-fe` → `fe`; role `pr-reviewer-auto` → `auto`; else none. A card
the assignment gate re-roled keeps its repository's policy. `fe` and `auto` are requested only when
`GAOS_CODING_POLICY_KINDS` lists them. Callers that pass no role (the at-merge review and the task API) now get the
`fe` policy by kind, and the task API the `auto` one, as they already get `be`.

Storage needs no schema change (a JSON map, `dashboard/store_arcade.go:1053`).

## 4. The policy part and the contract

- **Cap.** `codingPolicyMaxBytes` becomes 48 KiB = 49,152 bytes; the per-part limit is 64 KiB (`defaultPartBytes`,
  `dashboard/modelconfig.go:77`). At about 760 bytes a policy this leaves room for about 8 more frontend or 5 more
  automation policies.
- **Past the cap.** When the best tier that holds every policy is below "rule and expected fix", the renderer then
  raises entries to that tier one by one, in catalog order, while they fit. A growing catalog so loses the detail of
  its last entries only. A catalog that fits at that tier renders as today, so the Go one (33,712 bytes) is unchanged.
- **Kind.** `Fetch` refuses a catalog whose non-empty `stack` differs from the requested kind (no policy, one log
  line) and otherwise sets the stack to the requested kind, so the part's `Stack: <kind>` header line is always there.
  `RenderPrompt` reads it only above the first `## ` heading, as `prReviewOpts.PolicyKind`.
- **Screening.** `exampleSafeForEgress` now also guards the title, summary and expected fix. A field a detector
  matches is left out (a title becomes the id) and the policy id and field name are logged, so one credential-shaped
  placeholder in the catalog cannot refuse every review of a kind.
- **Contract.** `be` or empty keeps today's text. For `fe` and `auto`, `[GO-XXX]` becomes `[FE-XXX]` or `[AT-XXX]`,
  the fence named in the rules becomes `tsx` or `ts`, and the example becomes, in English:

```
severity: high
body: |
  1. src/pages/orders/filter.tsx:42 [FE-403] — the field name `orderNo` is not in the form type (high).
     Reason: the field stays undefined, so the filter silently does nothing.
     Reference: [FE-403](https://docs.example.test/policy/fe-400.html#fe-403)
     Example Fix:
     (tsx fence) <TextField name="orderNumber" label="Order number" />
```

```
severity: high
body: |
  1. tests/orders/create.spec.ts:18 [AT-701] — the test waits a fixed time before its assertion (high).
     Reason: a fixed sleep is either too short or too slow, and proves nothing about the page.
     Reference: [AT-701](https://docs.example.test/policy/at-700.html#at-701)
     Example Fix:
     (ts fence) await expect(page.getByRole('alert')).toBeVisible();
```

  In Indonesian the labels are `Alasan:`, `Referensi:` and `Contoh Perbaikan:`, and the sentences read "nama field
  `orderNo` tidak ada pada tipe form", "field tetap undefined sehingga filter tidak bekerja tanpa error", "test menunggu
  dengan waktu tetap sebelum assertion" and "waktu tunggu tetap bisa terlalu singkat atau terlalu lama dan tidak
  membuktikan kondisi halaman". `validatePolicyReview` is unchanged: it accepts any id prefix.

## 5. Alternatives rejected

- **Start the review while the switch is off.** It breaks BR-77. The operator chose a disabled button.
- **Replay every dropped pull request when the switch turns on.** It spends without a person asking.
- **Search the documentation portal per review.** It returns at most 24 snippets of 260 characters, so a policy the
  query misses is never checked. The operator chose the catalog.
- **Reuse kind `fullstack` for web applications.** It means "chosen from the changed files" today.
- **One neutral contract example.** Smaller, but the reviewer imitates the example, and a review without the
  catalog's id form and a code block is refused.
- **Two releases.** The operator asked for both together; the phases below keep them separable.

## 6. Risks and rollback

- **Rollback.** An older version does not know `fe`: it would label staging runs `e2e-kind:fe` and refuse a save of
  the kinds. Set those repositories to "No kind" before going back.
- **Spending.** A new way to start a turn: admins only, one card a pull request, 10 a minute, every board gate.
- **Policy depends on the portal.** An outage means a review with no policy, as today.
- **It worked when** a dropped pull request gets its review comment after one click, and a web repository's review
  cites `[FE-…]`.

## 7. Phases and tests

| Phase | Files | New tests |
|---|---|---|
| A. Policy part, contract | `dashboard/codingpolicy.go`, `dashboard/prreview.go`, `dashboard/adapter_aimanager.go` | in `dashboard/codingpolicy_test.go`: `TestALargeCatalogKeepsItsExpectedFixes`, `TestTheReviewContractFollowsTheCatalog`, `TestACatalogOfAnotherKindOrWithASecretIsContained` |
| B. Kind `fe` | `dashboard/repokinds.go`, `dashboard/prroute.go`, `dashboard/prflow.go`, `dashboard/stagingcreate.go`, `dashboard/templates/backoffice.html`, `dashboard/static/board.js`, `dashboard/static/app.css` | in `dashboard/repokinds_test.go`: `TestAFrontendRepositoryKeepsItsReviewerAndPolicy` |
| C. Review now | `dashboard/reviewnow.go` (new file), `dashboard/aimswitch.go`, `dashboard/bell_view.go`, `dashboard/prview.go`, `dashboard/templates/bell.html`, `dashboard/templates/backoffice.html`, `dashboard/static/app.css`, `dashboard/main.go`, `dashboard/prflow.go`, `dashboard/store.go` | in `dashboard/reviewnow_test.go` (new file): `TestADroppedReviewOffersReviewNow`, `TestReviewNowRefusesWithoutReadingTheForge`, `TestReviewNowPlansAndStartsOneReview`, `TestReviewNowSaysWhyNothingStarted` |
| D. Registers | §8 | none |

What they assert, beyond their names: the 62- and 56-policy catalogs at the measured entry sizes fit whole, and at 90
policies the first entries still carry the fix; each contract shows its own prefix and fence and no other's, `be`
byte for byte; `fe` with `.graphql`, `.sql` and `Dockerfile` changes, also after a re-role, and a workflow change
gets the CI sentence; every row of the §2.1, §2.2 and §2.3 tables, with the forge fake counting no call for §2.2;
two products listing one repository, the other gaining no card; the scheduler winning the race under `manual` and
`on`, two concurrent clicks, a live turn, and a secret in the diff.

Existing tests that change: `dashboard/repokinds_test.go:329` (`"fe"` as a bad kind), the `policyKindFor` table of
`TestPolicyKindFollowsRepoKindThenReviewerRole`, and the lens text in `dashboard/prroute_test.go`.

Eight new tests: TC-1239 to TC-1246. `dashboard/` 1045 → 1053, all Go tests 1070 → 1078, registered cases 1229 → 1237.

After each phase `go vet ./... && go test ./...` in `dashboard/` passes. Exit: also `go test ./...` and
`go run . check ./docs` in `pustaka/`, `deploy/check-stacks.sh` and `deploy/check-workspace.sh`.

## 8. Registers and pages

- `pustaka/docs/product/decision-log.html`: **D-143**, amending D-133 (a dropped **review** can be started by hand;
  a unit-test card still cannot), D-135 (kind `fe` decides the role), D-136 (repository kind, then automation-only,
  then role; the Go example risk is closed) and D-140 clause 4 (there is a frontend kind). 141 → 142 in its count.
- `pustaka/docs/product/brd.html`: **BR-56** gains "or when an auto-fix admin starts a dropped review from
  Notifications (D-143)"; **BR-62** gains "a Frontend only repository is sent as `fullstack`"; **BR-77** gains "an
  auto-fix admin can start a dropped review by hand once the switch is on (D-143)".
- `pustaka/docs/product/qa-test-plan.html`, `pustaka/docs/assets/toc/product.js`, `README.md`,
  `deploy/check-workspace.sh`, `.claude/rules/qa-test-plan.md`: the cases and counts.
- `pustaka/docs/integrations/pr-agents.html`, `agents.html`, `ai-manager-api.html` (same folder): the control, the
  kind, the cap. `deploy/stacks/dashboard.env.example`: the comment on kinds.
- `docs/designs/aimanager-switch.md` §5.4 points here. `pustaka/docs/changelog.html` and
  `pustaka/docs/assets/toc.js`: v0.103.0, with the rollback note.

## 9. Non-goals

Recovering unit-test, fixer or API drops; a new event type, task status or schema statement; changing the catalog
endpoint, its token or its opt-in; setting any repository's kind.
