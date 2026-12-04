# The pull-request card cap: visible, and nothing dropped

Status: **Approved (rev 2, 2026-12-04; the operator asked for the change end to end)** · Decision: D-120 · Rule: BR-74 · Release: v0.81.0 · Round 1: `reviews/pr-card-cap-consolidated-1.md`

## 1. The problem

A product may hold at most `GAOS_PR_MAX_OPEN` open pull-request cards. The default is 5, and the
operator's second instance uses 20. The check is in `planPullRequestCardsLocked`
(`dashboard/prflow.go`, `len(fresh) > 0 && s.openPRCardsLocked(productID) >= prMaxOpen()`). It was
seen live on 2026-12-04, and three things go wrong:

1. **It is invisible.** When a pull request is refused at the cap, the only trace is one log line,
   `prflow: skip cap`. The board and the Pull requests page show nothing, and the operator cannot
   see how full the cap is.
2. **The refused pull request is dropped.** The flow answers `flowDone`, the Brain Town cursor passes
   the event, and no row is persisted. The comment above the cap check in `prflow.go` says so:
   "A pull request refused by the cap below has no card and so no row". The pull request is reviewed
   only if it is reopened, or marked ready for review again.
3. **The cap fills with finished work.** A merge cancels only *pending* or *ready* review and e2e
   cards (`prflow.go`, the merge block). An e2e card that ended **BLOCKED** stays open after its pull
   request merges, and so does a READY unit-test card. On the live product, 10 of 10 slots were
   cards of merged pull requests.

A fourth gap comes from D-112:

4. A revision's next review that the cap or the assignment gate refused is tried again only at the
   next boot. `resumeRevisions` (`dashboard/prrevision.go`) is started once in `main.go`.

## 2. The design (rev 2)

### 2.0 The cap applies to an opened pull request only

The check at `dashboard/prflow.go:335` covered every event, so a merge's unit-test card (`prflow.go:91-94`)
and its D-116 review at merge were refused at the cap too (`mergefinish_test.go:100-119`). From now on the
check runs only for `pr.opened`. A merge's cards are **never** refused, which makes the operator note
true. A staging deploy's run card (`staging.go:464-479`) keeps the cap, and its refusal is reported to
the caller. TC-545's cap test and the capped-merge test in `mergefinish_test.go` change to match.

### 2.1 Show the cap (Pull requests page)

`Store.OpenPRCards(ctx, productID) (int, error)` is a read under `RLock` of `openPRCardsLocked`
(`prflow.go:181`), the same count the cap uses. `PRPage` gains `Caps []PRCap`, one per product shown:
the product, an `AFLimit` (`autofix_view.go:374`) for used/max, the number of waiting pull requests, and
the age of the oldest one. `prs-live` renders a block before the list, using only the closed
vocabulary of the Auto-fix page: `h4.af-h`, `ul.af-caps`, the `af-limit` template
(`templates/backoffice.html`), and `p.af-note`. The note says:

> Counts the open cards of pull requests — review, e2e, unit-test, re-review and staging-run cards that
> are not done, failed or canceled; blocked cards count. Defect, API, bundle and automation-planner
> cards do not. At the cap, a newly opened pull request plans no card: it waits here, and GAOS plans
> waiting pull requests oldest first as soon as there is room; a new one never overtakes them. A merge
> is never refused. Set by `GAOS_PR_MAX_OPEN`.

A waiting row gets `chip st-warn` "waiting for room" in the existing row markup.

### 2.2 Remember a refused pull request, and plan it in order

- **Schema 25.** `CREATE PROPERTY PullRequest.capSkippedAt IF NOT EXISTS LONG;`. It is persisted in
  `store_arcade_pullrequests.go`.
- **At the cap** (only for `pr.opened`), `planPullRequestCardsLocked` sets the row's `CapSkippedAt`
  (first time only) and answers `Result{PullRequests, Capped: true}` with a nil error, so the row is
  stored. A row that is `closed` (a reopened pull request) is set back to `open`.
- **No overtaking.** An opened pull request is also treated as capped when another row of the product
  is waiting with an earlier `CapSkippedAt`. A new pull request (mark 0) waits behind every waiting
  row. The order is `CapSkippedAt` ascending, then the key.
- **Planning** clears the mark in the same mutation.
- **`prFlow.replanCapped(ctx)`** runs on the auto-fix ticker (`autofix.go`), outside every lock. For
  each product whose `OpenPRCards < prMaxOpen()`, it takes the first waiting row (open, review kind)
  and calls `f.prepare(ctx, owner, repo, n) (ghPR, skip string, error)` (`prflow.go:968`). The outcome
  decides the action:

  | Outcome | Action |
  |---|---|
  | transient error (5xx, 429, network) | nothing; the next tick tries again |
  | other error, or `skip` = draft, fork or stranger, or `pr.Merged`, or `pr.State != "open"` | `ClearCapSkipped`, and log `prflow: cap: … no longer waits (<why>)` |
  | none of the above | `f.handle(ctx, PREvent{Kind:"github", Type:"pr.opened", Org, Repo, PRNumber, Title: pr.Title})`: the Brain Town path; `handle` reads the pull request once more (accepted: one extra read per replanned pull request) |

  It handles at most one pull request per product per tick.
- **A waiting pull request that merges first** gets the poller's `merged` state, and the merge event
  clears its mark. `hasReviewRowLocked` (`pullrequests.go:363`) ignores a row with `CapSkippedAt > 0`,
  so a D-116 review at merge is still planned for it. In an ordinary repository the row shows "merged"
  and never got a review (accepted, and visible on the page).
- **Residual.** The waiting count is not bounded. The page shows the count and the oldest age, so an
  operator sees a growing queue.

### 2.3 Free the cap when a pull request merges

The merge path (`prflow.go`, the moot loop, when `ev.MergeChecked`) and a poller sweep
`CancelMergedBlockedE2E` cancel, with rule `pr-merged`, a **BLOCKED** e2e-automation card of a merged
pull request. The sweep runs on each pass (`fixprpoll.go:204`, next to `FinishMergedReviews`, which is
defined at `prflow.go:914`). It skips a card that a person still acts on:

- its reason starts with `catalog pull request ` (`automationplanner.go:798`);
- its reason starts with `plannedReasonPrefix` (`automationplanner.go:661`);
- an automation-planner card whose key ends with this pull request is not final.

The sweep relies on the PullRequest row's `merged` state. A card whose row was never written or was
pruned (`pullrequests.go:31`) is not swept. This is a residual: the live product was cleaned by hand on
2026-12-04. READY unit-test cards are not cancelled, because a merge asked for them (§2.0).

### 2.4 Retry a refused re-review

`main.go` runs `fx.resumeRevisions` at boot and then every 5 minutes. Each record is processed inside
the `defectFixer` claim, keyed by its defect key: the same claim `afterRun` holds through
`runRevision` → `finishRevision`, so the two never overlap. `finishRevision` re-reads the record before
writing `reviseDone`, so a newer state (the poller's `merged`) is not overwritten. The cost of a record
whose closing writes are not done is two GitHub reads per pass (`selfLogin`, cached, and
`issueComments`). A record that is final costs nothing.

## 3. What does not change

- The cap's value and its count.
- Defect, API, bundle, automation-planner, staging-create and merged-spec cards are still outside it.
- No new event type, no task status and no CSS class.

## 4. Change list

| File | Change |
|---|---|
| `dashboard/prcap.go` (new) | mark, clear, `ClearCapSkipped`, `OpenPRCards`, `capWaiting`, `replanCapped`, `e2eStillWaitsLocked`, `cancelMergedE2ELocked`, `CancelMergedBlockedE2E` |
| `dashboard/prflow.go` | cap only for opened; capped → mark; no overtaking; clear on plan; merge cancels a blocked e2e |
| `dashboard/pullrequests.go` | `CapSkippedAt`; `hasReviewRowLocked` ignores a waiting row |
| `dashboard/store_arcade_pullrequests.go`, `dashboard/schema/25-pr-cap.sql`, `dashboard/schema_test.go` | the property |
| `dashboard/store.go` | interface for `OpenPRCards`, `ClearCapSkipped`, `CancelMergedBlockedE2E` |
| `dashboard/fixprpoll.go` | the sweep |
| `dashboard/autofix.go`, `dashboard/main.go` | the `prReplan` hook; `resumeRevisions` every 5 minutes |
| `dashboard/prrevision.go` | the claim in `resumeRevisions`; re-read before writing |
| `dashboard/prview.go`, `dashboard/templates/backoffice.html` | `PRCap`, the block, the chip |
| `dashboard/prcap_test.go` (new); `prflow_test.go` (TC-545) and `mergefinish_test.go` amended | tests |
| `pustaka/docs/integrations/pr-agents.html`, `pustaka/docs/integrations/pull-requests.html` | "When the cap is full", the page block |
| `pustaka/docs/product/decision-log.html`, `brd.html`, `qa-test-plan.html`, `pustaka/docs/changelog.html`, `artifacts/v1/gaos-arcadedb-model.html` | D-120, BR-74, TC-1026…TC-1032, v0.81.0, the property |

## 5. Phases and tests

1. **Store and planner.** Exit: `go test ./dashboard -run 'TestTheCapRefusesABurst|TestPRCap'`.
   - The count equals the cap's own count.
   - A refusal persists the mark, and a replay keeps the first time.
   - A new pull request does not overtake a waiting one.
   - Planning clears the mark.
   - A reopened row is reopened.
   - A merge is never capped.
   - The review at merge still applies to a waiting row.
2. **Replan and sweep.** Exit: the `TestPRCap*` tests.
   - No GitHub call while the cap is full.
   - The oldest waiting pull request is planned, one per product per tick.
   - Each row of the outcome table.
   - The merge path and the sweep cancel a blocked e2e card, and keep the three cases a person still
     acts on.
3. **Revisions.** The claim in the sweep, and the re-read.
4. **Page.** The rendered block shows `used / max`, the waiting count, the note and the chip.
5. **ArcadeDB.** The round trip of `capSkippedAt` (scratch database).
6. **Docs and registers.** `pustaka check` and `deploy/check-workspace.sh` pass.

## 6. Alternatives rejected

- **Leave blocked cards of merged pull requests out of the count, instead of cancelling them.**
  The board would still be full of cards that nobody can act on. The operator chose cancelling on
  2026-12-04.
- **Count pull requests instead of cards.** The env setting and the docs already say cards, and
  changing the unit would silently change every product's effective limit.
