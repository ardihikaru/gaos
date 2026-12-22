# The ai-manager switch — one on/off control, OFF by default

**Status:** Approved (operator, 2026-12-14) — round 1 reports in `docs/designs/reviews/aimanager-switch-*-1.md`, triage at the end of the readiness report
**Decision:** D-133 and BR-77 (recorded with the implementation)
**Scope:** `dashboard/` (store, routes, Integrations view, ai-manager client, card planners), one schema
file, the landing page's schema counts, docs pages and the QA plan (change list in §10).

## 1. Problem

Whether an agent may work is decided only by environment variables read by the process:
`GAOS_MODEL_MODE` (`dashboard/modelconfig.go`) selects the ai-manager adapter and `GAOS_RUNNER`
(`dashboard/runner.go:52`, BR-56) allows spending. Changing either needs a restart. The Integrations view
(`dashboard/templates/backoffice.html:1056`) shows ai-manager's state and controls nothing.

The operator asked for:

1. a switch on `/app/integrations` that enables or disables ai-manager, **OFF by default**;
2. while OFF, no agent works, including on work arriving from GitHub;
3. while OFF, a message that would give an agent work is **dropped**: no card is created and nothing is
   replayed later;
4. each drop adds **one bell notification** (never WhatsApp) naming the agent and the reason;
5. while OFF, GAOS starts **no** request to ai-manager. A turn already running is still polled to its
   end, because ai-manager cannot cancel it (OQ-26, `dashboard/adapter_aimanager.go:247`).

**This amends BR-56** (a turn is now sent only when the runner switch **and** this switch allow it) and keeps
BR-74 (§5.3).

**Consequence:** every existing instance is OFF after the upgrade and stays OFF until someone switches it on.

## 2. State

```go
type AISwitch struct {
	On        bool
	Rev       int    // 0 if never changed; +1 per change
	ChangedBy string // actorHandle(email) (handlers_prs.go:250), never the email
	ChangedAt int64  // epoch seconds
}
```

- One value per tenant, which is one per deployment. The zero value is OFF.
- `MemStore` holds it and mirrors `On` into an `atomic.Bool`. **Every gate reads only the atomic**, so no gate
  takes a store lock (`ArcadeStore.mutate` holds its mutex across workspace calls,
  `store_arcade_blueprint.go:28`, so a locking read would deadlock).
- `Store` gains `AISwitch(ctx) (AISwitch, error)`, `SetAISwitch(ctx, on bool, rev int, actor string)
  (Result, error)` and `AIFlag() *atomic.Bool`. `readOnly` refuses the setter and reads the live value.
  `SetAISwitch(true, rev, …)` is refused when `rev` is not the stored `Rev`, so a slow ON cannot overwrite a
  later OFF. `SetAISwitch(false, …)` ignores `rev`: OFF always wins.
- `ArcadeStore` persists through `mutate`: `Result` gains `AISwitch *AISwitch`, `persist`
  (`store_arcade.go:699`) writes it, `load` (`store_arcade.go:1663`) reads it and sets the atomic. No row
  leaves the default, OFF.
- New `dashboard/schema/27-aimanager-switch.sql`: vertex type `AiSwitch EXTENDS GaosVertex` with
  `enabled BOOLEAN`, `rev INTEGER`, `changedBy STRING`, `changedAt LONG`, id `ai-manager`, unique index
  `(tenantId, id)`, the shape of `Contact` (`schema/04-execution.sql:111`).
- With the memory store the switch is OFF again after every restart.
- **Audit (BR-02).** Every change emits an existing event, `NoticeRaised` with kind `ai:switch`, in the same
  mutation: "AI manager switched on|off by <handle>". No new event type (BR-05). Every event must name a
  subject, so this one names `ai-manager` where a product id would stand.

## 3. The view and the route

- The ai-manager block of `bo-integrations` gains: "Agents: on|off · changed <N> ago by <handle>", and one
  button, "Switch on" or "Switch off", posting `on` and `rev` to `POST /integrations/aimanager` (registered
  beside `POST /contacts`, `main.go:794`). The template's "Read-only" comment, the info popover and the setup
  line are updated to name the switch.
- The handler, `handlers_aimswitch.go`, checks in this order: session; `autoFixAdmin`
  (`handlers_autofix.go:18`, else 403); replay view (409); body cap 8 KiB as in `handleContactSave`
  (`handlers_bo.go:1135`); then, for ON only: adapter configured (else 422 "no model adapter is configured"),
  `rev` current (else 409 "the switch changed since this page was loaded"), the provider check; then write.
- Admin only for both directions. Non-admins see the state and no button. **If `GAOS_AUTOFIX_ADMINS` is
  unset, nobody can switch it on** (§8).
- The provider check runs `Smoke` (`adapter_aimanager.go:57`) on a **new `AIMAdapter` holding a copy of the
  client whose flag is a local `true`**. No context key and no exempt endpoint. On failure: stays OFF, toast
  "ai-manager did not answer the provider check; it stays off.", the gateway's error goes to the log only.
  On success the boot-check row shows "passed <N> ago".
- On success the toast is "AI manager is on. Sync any Blueprint published while it was off." (§4).
- Chip: no adapter → `Off`; adapter and switch OFF → `Disabled`; ON → `Connected`, as today. All three are in
  `chipLabels` (`integrations.go:327`).

The switch and `GAOS_RUNNER` are independent. Both must allow a turn:

| | runner `off` | runner `manual` | runner `on` |
|---|---|---|---|
| switch OFF | no turn; intake drops | no turn; intake drops | no turn; intake drops |
| switch ON | no turn; intake plans (today) | today | today |

## 4. Gates: no new request, no new turn

| # | Where | While OFF |
|---|---|---|
| G1 | `AIMClient.do` (`aimanager.go:141`) and `.admin` (`aimanager_admin.go:45`) | return `errAIMOff` without sending, except the two reads that finish a running turn: `GET /v1/requests/{id}/result` and the workspace file read behind the post-turn drift check (BR-39, `workspace.go:636`) |
| G2 | `MemStore.dispatch` (`board.go:515`), `.DispatchTask` (`store_mem.go:1022`), `RetargetFixPR` (`retarget.go:195`) | refuse: "AI manager is disabled (Integrations)" |
| G3 | `RunOnce` (`runner.go:498`), `autoFixPass` (`autofix.go:373`), `apiAutoPass` (`apidispatch.go:93`), `replanCapped` (`prcap.go:127`) | start and plan nothing. In `RunOnce` the return is the existing `mode != RunnerOn` one, before the drift loop, so no refusal is written per tick; `manual` still readies cards |
| G4 | the boot `Smoke` call only (`main.go:264`) | skipped. `SetAdapter` and the log line still run. The boot-check row reads "not run (switched off)". With the switch ON an unreachable gateway still fails the boot, as today |
| G5 | `handlePrune` (`handlers_conversation.go:166`) | refused (409): a prune must delete the card's gateway sessions, which it cannot do while OFF |

G1 is the guarantee and **fails closed**: `AIMClient` gains `Switch *atomic.Bool`, and nil means OFF. `main.go`
sets it from `store.AIFlag()` right after `selectAdapter`. Client-only tests set it to a true flag
(`newFakeAIM`, `aimanager_test.go:59`).

If the switch turns OFF between G2 and the submit, the submit returns `errAIMOff`: the timeline shows run
started, then "could not start", the task goes FAILED and, on the board and scheduler paths, back to READY
(`runner.go:257-279`, `:571`, `board.go:625`). One attempt number is used.

Unavailable while OFF, through existing error paths: workspace sync and provisioning, and the provider list on
the vendors tab. A Blueprint published or a product created while OFF needs a manual sync after ON, or the
drift gate (BR-39) refuses its cards. Answering an agent's question while OFF is accepted and the card waits
in READY. Cards that already exist stay where they are and run after ON under the existing runner and caps.

## 5. Intake: drop and notify

### 5.1 The rule

**A card is dropped only at intake: when a message arriving from outside GAOS would create it** (a forge
event, the task API, a QA-tool defect report, a CI unit result). A card that GAOS creates from its own work
(a finished turn, or a periodic pass over what it already stores) is still created and waits, undispatched.

### 5.2 The notice

One locked helper in `bell.go`, shared with `RaiseNotice`, emits `NoticeRaised` kind `ai:dropped` into the
caller's mutation. It never passes through the notifier; the kind is also added to `bellOnlyKinds`
(`contacts.go:118`). `Ref` is `owner/repo#n` (as the other notices write it, GitLab included) or empty;
`Card` is empty. Text:

> `<what> <ref>: action for the <agent> agent dropped, AI manager is currently disabled.`

`what` is one of `Pull request opened`, `Pull request merged`, `Review submitted on`, `API task request`,
`Defect report`, `Unit test failure on`. `agent` is the card's role: `pr-reviewer`, `unit-test`, `fixer`,
`triager`. A defect's ref is `Defect.Ref()`, bounded and pattern-checked at intake (`defects.go:230-236`).
No title or body from outside is included.

- No second notice with the same product and text since `ChangedAt`.
- At most 100 `ai:dropped` notices per product per UTC day (the bell's existing cap, `bell_notify.go`).
- `noticeTone` (`bell_view.go:149`) **gains** `ai:dropped` → `warn`.

### 5.3 The drop points

Every drop returns a **nil error** with `Skipped` containing `ai-off` and the notice in `NewEvents`:
`ArcadeStore.mutate` discards the result of an erroring apply (`store_arcade.go:683`).

| # | Entry | Change |
|---|---|---|
| D1 | `planPullRequestCardsLocked` (`prflow.go:225`) | **after** the card-cap decision (`prflow.go:351-366`), when the items are built: specs for which `labelsAllowDispatch` is true (`labels.go:179`) are left out, each with a notice (pr-reviewer on open and at merge, unit-test on merge) |
| D2 | `PlanRevision` (`prrevision.go:307`) | after its refusals: no defect, no card; notice (`fixer`); `Skipped: "; ai-off"`. This includes a review submitted on an AI-assisted pull request: it arrives as a forge message |
| D3 | `PlanAPICard` (`api_cards.go:320`), model kinds that would create a card (after the find/adopt branch) | nothing planned; notice. `apiTaskCreate` maps `Skipped == "ai-off"` to 409 `ai-off` (beside the `runner-off` answer's style, `api_tasks.go:187`) |
| D4 | `ReportDefects` (`defects.go:408`), immediately before each `newDefectLocked` or `reopenDefectLocked` | **nothing is recorded**: the item is rejected with reason `ai-off` and raises the notice (`triager`). A later report takes the ordinary new-key or reopen path. Updates, repeats and fixed/closing reports are unchanged |
| D5 | the unit-defect gate, step 4 before create and reopen (`unitdefect.go:352`) | refuses with slug `ai-off`, and raises the notice (`triager`). No record. Updates of an open record are unchanged |

Because D4 and D5 record nothing, there are no cardless defects and no new recovery code.

Not dropped: QA-tool cards (`e2e:automation`, `e2e:run`, staging creates, merged-spec runs), workflow plans an
operator creates, pull-request rows, merge cancels, the merge write-back, unit watches, fix-PR polling; and,
as GAOS's own work: `PlanReviewDefect` and its low-severity fix, `ResolveTriage`'s fix card, `PlanReReview`,
the closed-fix-PR card, `PlanAutomationPlanner` (both callers), `PlanBundleCard`.

**One wait, not a drop (BR-74).** A pull request the card cap refuses is "not dropped: its row is marked
waiting". That stays: the mark is kept, `replanCapped` does nothing while OFF (G3), and after ON the pull
request is planned in full, its review included. D1 runs after the cap decision, so a capped pull request
raises no drop notice. This is the only way a message received while OFF produces an agent card later.

### 5.4 What cannot be brought back

*(Amended by D-143, `manual-pr-review.md`: an auto-fix admin can start a dropped review by hand.)*

A dropped review or unit-test card has **no recovery control**: the forge reader's cursor has moved on, and
Resync (`handlers_prs.go:260`) only re-reads rows that name no task code. A dropped API request can be sent
again by its client. A dropped revision is included when a later review arrives on the same pull request,
because its review ids were never recorded as handled.

## 6. Alternatives rejected

- **Only set `GAOS_RUNNER=off`.** Needs a restart and has no control on the page.
- **Make `GAOS_RUNNER` settable from the page, with the drop rule on `off`.** It reuses the runner gates, but
  turns an env variable into stored state with three values and a precedence rule, and it still would not
  block the workspace and provider calls the operator asked to block. The operator asked for one on/off
  switch for ai-manager.
- **Gate only the HTTP client.** Cards would still be planned and every attempt would fail.
- **Queue work and run it on ON.** The operator chose to drop it.

## 7. Tests (`dashboard/aimswitch_test.go`, new)

**How existing tests keep working.** A package variable `aiDefaultOn` (false) is what `NewMemStore` starts
from. `aimswitch_test.go` sets it true in an `init()`, so no existing test file changes for it. Tests of the
default set it false and restore it (no `t.Parallel`). Existing files that do change: `aimanager_test.go`
(`newFakeAIM` sets the client flag) and `schema_test.go` (vertex count).

| Test | Asserts |
|---|---|
| 1 | With `aiDefaultOn` false: a new store and an ArcadeStore with no row read OFF; a saved ON survives a reload; a stale `rev` cannot switch ON; OFF always applies |
| 2 | OFF, PR opened: no reviewer card, E2E card planned, one notice; redelivery adds none |
| 3 | OFF, PR merged: no unit-test card, one notice |
| 4 | OFF: review submitted, API task (409, notice survives an ArcadeStore reload), defect report, unit failure: no card, no record, notice |
| 5 | OFF then ON then the same defect report: ordinary record and triage card |
| 6 | OFF: board, desk, scheduler and both auto passes start no turn; `replanCapped` plans nothing; the fake gateway receives no request; a client with a nil flag sends nothing |
| 7 | A turn in flight is collected, drift check included, after switching OFF |
| 8 | Route: non-admin 403, replay 409, failed check stays OFF, success records the handle and raises `ai:switch`; prune refused while OFF |
| 9 | Boot with the switch OFF and an unreachable gateway succeeds |
| 10 | No `ai:dropped` notice reaches the WhatsApp fake |
| 11 | Workspace sync with the switch ON under ArcadeStore returns (no deadlock) |

Exit condition: `go test ./...` in `dashboard/`, `bash deploy/check-stacks.sh`, and `pustaka check`, all pass.

## 8. Upgrade

Every instance starts OFF, and pull requests arriving before someone switches it on lose their review and
unit-test cards for good (§5.4). So: **set `GAOS_AUTOFIX_ADMINS` before deploying, and switch on right after.**
If the switch cannot be used to stop agents (no admin file), `GAOS_RUNNER=off` and a restart still does. Both
lines go in the changelog's "On upgrade" note and on the ai-manager docs page.

## 9. Non-goals

A per-product switch; cancelling a running turn; changing `GAOS_RUNNER` or `GAOS_MODEL_MODE`; automatic
Blueprint re-sync on ON; letting non-admins switch OFF; deploying.

## 10. Change list

| # | File | Change |
|---|---|---|
| 1 | `dashboard/schema/27-aimanager-switch.sql` (new) | §2 |
| 2 | `dashboard/aimswitch.go` (new) | type, MemStore methods, `aiDefaultOn` |
| 3 | `dashboard/handlers_aimswitch.go` (new) | §3 route |
| 4 | `dashboard/aimswitch_test.go` (new) | §7 |
| 5-7 | `store.go`, `store_mem.go`, `store_arcade.go` | interface, `Result.AISwitch`, `readOnly`, persist, load, G2 |
| 8-10 | `main.go`, `aimanager.go`, `aimanager_admin.go` | route, flag wiring, G1, G4 |
| 11-16 | `board.go`, `retarget.go`, `runner.go`, `autofix.go`, `apidispatch.go`, `prcap.go` | G2, G3 |
| 17-22 | `prflow.go`, `prrevision.go`, `api_cards.go`, `api_tasks.go`, `defects.go`, `unitdefect.go` | D1-D5 |
| 23-25 | `bell.go`, `bell_view.go`, `contacts.go` | §5.2 |
| 26-28 | `integrations.go`, `view.go`, `templates/backoffice.html` | §3 |
| 29 | `handlers_conversation.go` | G5 |
| 30-31 | `aimanager_test.go`, `schema_test.go` (34→35) | §7; as built also `aimanager_admin_test.go`, `integrations_test.go`, `store_conformance_test.go` |
| 32 | `landing-page/index.html` | vertex 35→36, types 77→78 (`check-stacks.sh`) |
| 33 | `pustaka/docs/architecture/graph.html` | vertex count and the new type |
| 34 | `pustaka/docs/product/qa-test-plan.html` | TC-1111 to TC-1118, one per `func Test`; the boot case (§7 test 9) was checked by hand |
| 35-36 | `pustaka/docs/product/decision-log.html`, `brd.html` | D-133; BR-77 and the BR-56 amendment note |
| 37-39 | `pustaka/docs/changelog.html`, `assets/toc.js` (0.89.0→0.90.0), `assets/toc/product.js` | release |
| 40-41 | `pustaka/docs/integrations/ai-manager-api.html`, `pustaka/docs/integrations/overview.html` | switch, default, upgrade, §5.4 |

Paths without a prefix are under `dashboard/`. **41 files: 4 new, 37 changed.**

Order: (a) rows 1-2 and 5-7 with test 1; (b) G1-G5 with tests 6, 7, 9, 11; (c) D1-D5 and the notice with tests
2-5, 10; (d) route and view with test 8; (e) docs.

**BR-77 wording:** "Agents work only while the AI manager switch is on; it is off until an auto-fix admin turns
it on. While off, GAOS starts no request to ai-manager, and a message from outside that would give an agent
work is dropped with a bell notice; a pull request already waiting for card room keeps waiting (BR-74).
Amends BR-56."
