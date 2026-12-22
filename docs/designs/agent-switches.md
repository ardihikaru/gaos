# Agent switches: auto-fix and the unit-test creator, per product, off by default

Status: **Approved (rev 3, 2026-12-22, by the operator)** · Decision: D-151 · Amends: D-091, D-099, D-102, D-121 · Rules: BR-56, BR-61, BR-74 · Release: v0.111.0 · Triage: `reviews/agent-switches-triage-1.md` (round 1), `reviews/agent-switches-critic-2.md` (round 2)

Line numbers are of `main` at v0.109.0; the numbers of D-, TC- and the release were taken again after v0.110.0 merged. Every path is under `dashboard/` unless it says otherwise.

Terms. **Unit-test creator**: the agent of role `unit-test`, shown as "Unit Test Builder" (`fixtures.go:34`); this
document, the page and the docs call it the unit-test creator. **Runner mode**: `GAOS_RUNNER`, off, manual or on
(BR-56). **Unattended start**: GAOS itself starting a card under `manual` (BR-56). **Auto-fix admin**: an account in
the file `GAOS_AUTOFIX_ADMINS` (`handlers_autofix.go:18`).

## 1. The problem

The operator wants GAOS to do pull-request review only for now, and named two agents to switch off:

1. **Auto-fix** (the triager and the fixer, D-091). A product has a consent, `AutoFix.Enabled` (`model.go:532`),
   which every automatic path reads: the dispatch loop (`autofix.go:373`, claim at `autofix.go:229`), the review fix
   (`reviewdefect.go:102`), the revision loop (`prrevision.go:231`), a retarget (`retarget.go:180`) and the opening
   of a fix pull request (`autofixpr.go:100`). The page shows the state but has **no control for it**. The only
   writer is `POST /products/{id}/autofix` (`handlers_autofix.go:136`), which replaces the whole settings record.
   Some products may have it on.
2. **The unit-test creator.** Every merged pull request plans a card (`prflow.go:98`), except in a repository whose
   CI result GAOS reads and in an automation repository (`prflow.go:268-276`). **There is no switch.**

E2E cards also take work when a pull request opens or staging deploys. The operator was asked and chose to leave
them as they are; a product stops them by assigning no `qa` agent (D-102).

## 2. The behaviour

| | Off (default) | On |
|---|---|---|
| Auto-fix | What `AutoFix.Enabled=false` does today: no automatic triage or fix, no review fix, no revision, no retarget, no fix pull request. A QA defect is still recorded and its triage card waits in ready. | As today |
| Unit-test creator | A merge plans no card. The API's `unit-test` kind is refused. Cards that have not started are canceled when it goes off. | As today |

- **A running turn is not stopped, and its result is not published.** §6 says what happens to a fixer's reply.
- **A person may still start a waiting defect card from the board**, admin or not, as today. The switch governs
  automatic work; the page says so. No pull request can follow while auto-fix is off.
- **Unit tests (CI)** (`UnitChecks`, D-105) is another feature: it reads the repository's CI and creates no test.
  Its setting is kept. While auto-fix is off it files no defect and cannot be saved as on (`unitchecks.go:211`), as
  today. A repository it watches gets no unit-test card even with the creator on; the row says so.
- **Review and e2e cards do not change.**
- **Fewer timeline lines.** `PullRequestMerged` is emitted only when a merge planned a card (`prflow.go:405-412`), so
  most merges stop writing it. No code reads it beyond the fold's list of types. Accepted.

## 3. The data and the one-time reset

`Master` (`model.go:386`) gains `UnitTestAgent bool`. `AutoFix.Enabled` stays the auto-fix switch. In
`store_arcade.go` the property `unitTestAgent` is written beside `autoFix` (line 1079), named in
`arcadeProductSelect` (line 2534) and read as `*bool` (near line 1800). It is schema-less, so no DDL changes.

A product whose stored `unitTestAgent` is absent was last saved before this release. It is reset **once, at boot, as
a recorded change** (BR-02), on the pattern of `backfillSlugs` (`store_arcade.go:191`), called right **before** it:

1. The load keeps the ids of those products and sets `AutoFix.Enabled=false` in the projection, remembering which
   were on. So nothing can dispatch even if step 2 fails. The product is marked reset-pending, and `writeMaster`
   (`store_arcade.go:1029`) omits `unitTestAgent` for a pending product, so no other save can store the marker.
2. `resetAgentSwitches` runs one `mutateDurable` per product. It clears the pending mark, writes the product (the marker, `false`, is now stored) and
   cancels its unstarted unit-test cards (§5). If auto-fix was on, it emits `AutoFixConfigured` with the actor
   `gaos` and the reason `enabled=false reset=v0.111.0`. If it was already off and no card moved, it emits nothing:
   the stored value did not change.
3. If the write fails, for an outage or a refusal, the pending mark is put back and the product id is logged. Auto-fix
   stays off in memory and, with no marker stored, the next boot tries again. An admin's switch on that product also
   clears the mark.

The other auto-fix settings are kept. A second boot finds the marker and does nothing. Rolling back to v0.109.0
leaves auto-fix off; the `AutoFixConfigured` events name the products that had it on. The step can be deleted once
every instance has booted v0.111.0.

## 4. The store methods

New file `agentswitch.go`, two methods on the `Store` interface (`store.go:279`), each for `MemStore`, `ArcadeStore`
and `readOnly` (which refuses):

```go
SetAutoFixEnabled(ctx context.Context, productID string, on bool, actor string, tokens forgeTokens) (Result, error)
SetUnitTestAgent(ctx context.Context, productID string, on bool, actor string) (Result, error)
```

- **Off** uses `mutate` (`store_arcade.go:737`): it takes effect in memory at once, also while the database is down,
  and the write waits in the queue that every change uses. A process that stops before the queue drains loses it,
  like any other change; the page's existing notice of waiting writes is the sign. **On** uses `mutateDurable`
  (`store_arcade_retry.go:139`), because it is permission to act outside GAOS: during an outage it is an error.
- An unknown product is `ErrNotFound`. A value equal to the current one writes the product again and emits nothing, so
  a second "off" repairs a write the database refused. Its toast is the same as for a change.
- `SetAutoFixEnabled` changes that one field under the lock. "On" first runs `validateAutoFix` (`autofix.go:54`) on
  the stored settings. It emits `AutoFixConfigured` through the event text of `SetAutoFix`, extracted as
  `autoFixEventLocked`. The cap normalisation of `SetAutoFix` (`defects.go:741`) stays there and is not applied.
  Toasts: `Auto-fix is on for <product>.` and `Auto-fix is off for <product>.`
- `SetUnitTestAgent` sets the field, cancels cards on "off" (§5) and emits `RecordUpdated` with rule
  `unit-test-agent` and the text `<product>: unit-test creator on|off by <alias>`. Toasts: `Unit-test creator is on
  for <product>.` and `Unit-test creator is off for <product>; <n> waiting card(s) canceled.`

No event type is added (BR-05).

## 5. The unit-test creator's gates

"A unit-test card" is a task with `keyJob(t.DedupKey) == prJobUnitTest`, never one a person wrote with that role.

1. **A merge** (`prflow.go:276`): the spec is dropped and `Result.Skipped` gains `unit-test-off`. If unit checks or
   an automation repository already drop it, only their word is reported. This runs before the assignment gate
   (`prflow.go:350`), so a role both off and unassigned reports `unit-test-off`.
2. **The API**: `409 agent-off`, "the unit-test creator is off for this product". Checked in the handler after the
   existing-card lookup and before the forge is read (`api_tasks.go:211`), and again under the lock in `PlanAPICard`
   (`api_cards.go:320`), after its lookup and before the caps. A repeated request still gets its existing card.
3. **Waiting cards are canceled** when the switch goes off and at the reset: status pending, ready or blocked, rule
   `unit-test-agent`. Left waiting they would hold the pull-request card cap that reviews need (BR-74; D-121 records
   13 of 18 slots lost that way) and the client's own cap (`api_cards.go:345`). Canceled is final: switching on
   again plans later merges only.
4. **A card that comes back.** A turn running when the switch goes off may fail and return to ready. It is not
   started again by GAOS: `apiClaimLocked` (`apidispatch.go:41`) rejects it, and `schedulerInputLocked`
   (`store_mem.go:2456`) leaves out a **ready** unit-test card under `on`. A pending one is still readied, so a
   person can start or cancel it. Until then the API's `dispatch` field for it may read `scheduler` or `auto`.

## 6. A fixer's reply while auto-fix is off

Today `fixEligible` refuses it and the card stays in Review (`autofixpr.go:204`). At every boot `resumeFixPRs`
(`autofixpr.go:475`) offers such a card again, so an old reply would become a pull request after a later "on"; and a
revision's open round blocks further rounds (`prrevision.go:246`). With one-click switches both get easy to reach:

- **Both refusal sites**, `afterRun` (`autofixpr.go:204`) and `resumeOne` (`autofixpr.go:577`), end the card blocked
  with the reason `autofix-off` when the refusal is "auto-fix is off", and close a `preparing` record as today. A
  review fix or a revision also closes its defect (`refuseReview`, `endRevision`), so its round is over. The reply
  stays in the card's history.
- **What a person can do then.** A QA or unit defect's card can go back to ready for a new turn. A review fix or
  revision needs a new review. `autoClaimLocked` (`autofix.go:229`) refuses a card whose defect is closed, so such a
  card spends no turn if it is moved to ready.
- **The switch is re-read before each step that publishes**: before `commitFiles`, before `createPR`, and before a
  revision's `updateRef`. Off before `createPR` deletes the branch this run created (the cleanup at
  `autofixpr.go:414`) and ends the card as above. What cannot be recalled is the request already sent: at worst a
  branch without a pull request, a pull request whose create call was in flight, or one pushed revision.
- **A crash after a write, then a boot with auto-fix off.** A branch or a revision commit already on the forge stays
  there and is not recorded; the card ends as above. GAOS writes nothing more to it.

## 7. The route and the page

`POST /products/{id}/agent-switch`, form fields `agent` (`autofix` or `unit-test`), `on` (`1` or `0`) and, for
auto-fix on, `confirm=1`. In order: no session, `requireBO`; not an auto-fix admin, 403; replay, 409; body over 8 KiB
or unreadable, 400; unknown agent or `on`, 422; auto-fix on without `confirm`, 422 "Confirm the repositories and the
CI statement first."; unknown product, 404; a store refusal, 422 with its sentence. Refusals use `failStatus`, the
page's toast, as `handleAISwitch` does. The session, read-only-role and cross-site checks of back-office writes apply
to the route by default (`auth.go:648-690`).

Success re-renders the Auto-fix page (`s.sheet(..., "autofix", "", "")`, fragment `bo-main-oob`) with the query of
the post, which carries the page's current filter and section. A caller without htmx gets `200 {"ok": "<toast>"}`.

**The page.** One block "Agents by product", above the unit-check sections and outside `#afLive`, so the 30-second
poll does not replace it. Per product in scope, two rows with the pattern of the ai-manager switch
(`templates/backoffice.html:1164`): the state, a sentence, and a **Switch on / Switch off** button. A button keeps no
state in the browser, so a refusal has nothing to revert. View model: `AutoFixPage.Agents []AFAgents{ProductID, Name,
PostURL, AutoFix, UnitTest AFAgentSwitch}`, `AFAgentSwitch{On bool, Why string}`.

| Row | Sentence |
|---|---|
| Auto-fix, on | Triages reported defects, drafts fixes and revises GAOS pull requests. |
| Auto-fix, on but not ready | On, but it cannot work: `<afOffReason>` |
| Auto-fix, off and ready | Defects are recorded and wait. A person can still start a card on the board. |
| Auto-fix, off, not ready | Off. Before it can be switched on: `<afOffReason>` The settings are set with `POST /products/{id}/autofix`. (button disabled) |
| Unit-test creator, on | A merged pull request gets a unit-test card, except in an automation repository or one watched by Unit tests (CI). |
| Unit-test creator, on, `roleRuns(m, "unit-test")` false | On, but no unit-test agent is assigned to this product, so no card is planned. |
| Unit-test creator, off | Merged pull requests get no unit-test card. |

"Ready" is `autoFixPreconditions(af, tokens) == nil` (`autofix.go:199`); `afOffReason` gives only the words, because it is
never empty for a product that is off. `afBlockWords` (`autofix_view.go:49`) gains `autofix-off`: "auto-fix was switched
off before the fix was published".

Switching auto-fix on shows the target repositories, the allowed paths, the base branch and the stored CI statement,
with a required checkbox "These are still right" (`confirm`). Off is one click. Without admin rights both buttons are
disabled with the ai-manager switch's explanation. If the admin file is lost, nobody can switch either way: the
fallback is to restore the file or set `GAOS_RUNNER=off`; the docs say so.

`backoffice.html:1667` (the raw-route hint) becomes "Switch auto-fix on under Agents by product.", and the
"Read-only" comment at line 1513 is corrected. The old route still writes `Enabled` with the rest of the record; it
stays the documented way to set the other settings.

## 8. Files and phases

| Phase | Files | Done when |
|---|---|---|
| 1 Store | `agentswitch.go` (new), `model.go`, `store.go`, `store_arcade.go`, `defects.go`, `store_conformance_test.go` | `go test ./...` passes; tests 1, 2 and 5 to 7 of §9 |
| 2 Gates | `prflow.go`, `api_cards.go`, `api_tasks.go`, `apidispatch.go`, `store_mem.go`, `autofixpr.go`, `prrevision.go`; the tests that expect a unit-test card or its skip word use one helper, `unitAgentOn(t, store, product)`: `prflow_test.go`, `api_tasks_test.go`, `assign_test.go`, `lightworkers_test.go`, `monorepo_test.go`, `unitchecks_test.go`, and any other of `reviewdefect_test.go`, `mergefinish_test.go`, `aimswitch_test.go` the suite shows failing for that reason | `go test ./...` passes; tests 3, 4 and 8 |
| 3 Route and page | `agentswitch.go`, `main.go`, `autofix_view.go`, `autofix_view_test.go`, `auth_test.go` (route list), `templates/backoffice.html` | `go test ./...` passes; tests 9 and 10; a look in the browser, light and dark |
| 4 Docs and registers | `pustaka/docs/`: `integrations/agents.html`, `autofix.html`, `pr-agents.html`, `external-tasks-api.html`, `downloads/gaos-external-tasks-api.md`, `product/brd.html`, `product/decision-log.html`, `product/qa-test-plan.html`, `changelog.html`, `assets/toc.js`, `assets/toc/product.js`; `deploy/check-workspace.sh`, `README.md`, `.claude/rules/qa-test-plan.md` | `go run . check ./docs` and `go test ./...` in `pustaka/`, `deploy/check-stacks.sh`, `deploy/check-workspace.sh` all pass |

All four land in one pull request. No class is added to the stylesheet.

**BRD.** No rule is added, so the count stays seventy-nine. Three are amended by D-151: BR-56 (a unit-test card is not
started by GAOS while its product's creator is off), BR-61 ("runs every flow as before" gains "except the unit-test
creator and auto-fix, which each have a switch, off by default") and BR-74 (a merge plans no unit-test card while the
creator is off, and switching it off cancels the waiting ones).

**Counts.** Cases 1318 + 10 = 1328. Go tests 1151 + 10 = 1161. Decisions 149 + 1 = 150. TC rows about a merge's
unit-test card (TC-541 among them) gain "with the creator on".

## 9. Tests

One `func Test…` each, TC-1328 to TC-1337:

1. Both switches are off on a new product; saving each survives a reload; an equal value emits nothing.
2. The reset: a product without a slug and without the property gets both; a refused reset followed by another save is still reset at the next boot; a stored product without the property and with auto-fix on boots off, with one `AutoFixConfigured`, its other settings kept and its waiting unit-test cards canceled; a second boot emits nothing; after "on", a reload keeps it on.
3. A merge plans no unit-test card when off and reports `unit-test-off`; plans it when on; an opened pull request plans its review in both.
4. The API answers `409 agent-off` without a forge call, creates when on, and returns an existing card when off.
5. Switching the creator off cancels pending, ready and blocked cards, leaves running ones and other jobs, and frees the card cap for a review.
6. Auto-fix on is refused without its preconditions; both directions keep every other setting, a cap of 0 included.
7. With the database unavailable, "off" takes effect at once and is stored when it is back, and "on" is an error; a second "off" after a refused write stores it.
8. A card that returns to ready while off is started by neither the unattended pass nor the scheduler, and a person can start it. A fixer's reply while off ends blocked `autofix-off`, a restart after "on" opens no pull request, a revision's round is closed, off before `commitFiles`, `createPR` or `updateRef` stops that call, a `preparing` record resumed while off ends the same way, and a card of a closed defect is not claimed.
9. The route: 403, 404, 409, 422 without `confirm`, the success fragment, and the kept filter.
10. The page: the rows and sentences (the unassigned one included), a product that is off and ready can be switched on, disabled buttons for a viewer who is not an admin, and the block outside `#afLive`.

## 10. Alternatives

- **An environment variable per instance.** Smaller; the operator chose per product in the back office.
- **Only agent assignment** (D-102). Saving one turns gating on for every role (`assign.go`, `SetAssigned`).
- **A separate boolean over `AutoFix.Enabled`.** Two values for one question.
- **No reset; an admin switches the enabled products off by hand.** Simpler, but the operator asked for off by default, and approved a plan that resets every product.
- **Leave waiting unit-test cards in place** (rev 1). They would hold the review cap.

## 11. Risks

- **The release stops auto-fix where someone relies on it.** That is the request. An event names each product.
- **Canceled unit-test cards do not come back**, and an API request for the same pull request gets the canceled card.
- **A client that asks for unit tests starts to get 409.** Documented with the code.

## 12. Non-goals

E2E automation and runs; a form for the other auto-fix settings; unit checks; limiting who may start a card on the board (OQ-37); the ai-manager switch; a deploy.
