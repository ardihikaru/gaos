# More than one live turn per product

> **Status:** Approved (rev 5, 2026-12-22; the operator accepted the first row of §6; triage in §12). The code was then reviewed once more by an agent without this context: two major and five minor findings on the reservation, a resumed folder and two texts, all fixed before the merge
> **Policy:** `docs/rules/gaos-design-review.md`
> **Paths.** A bare name (`board.go`) is in `dashboard/`. A path starting with `docs/`, `pustaka/` or `deploy/` is relative to the repository root. "ai-manager" and "worker" (ai-claude-cli) are the operator's own services in another repository; statements about them are assumptions here.
> **Terms.**
> - *Turn*: one attempt at one card (`superviseRun`, `runner.go:108`). It is *live* while its task is `DISPATCHED` or `RUNNING`.
> - *Workspace*: a folder on a worker, named by an id. A product has a *main* and a *reviewer* workspace (`reviewer_workspace.go:40`), and each repository task has its own (`runner.go:652`).
> - *Run workspace* (new): a workspace made for one attempt and not reused by another card.
> - *Light card*: a test planner (`bundles.go:37`) or a PR review (`isPRReviewerRole`, `prroute.go:23`). They read and reply; they do not deliver code.
> - *Design review*: a task with `Kind == TaskKindReview`. It is not a PR review.
> - *Main card*: every other card: coding, triager, fixer, automation planner, repository task.

## 0. Scope, and why this revision is smaller

This release lets light cards of one product run together, on the providers the product already uses. Sending them to workers outside the AI profile is a later release with its own design.

Revisions 1 to 3 reused a fixed set of extra workspaces. Three review rounds showed that reuse is what needs protecting: contamination between cards, a turn that outlives its polling, state that must survive a restart. Since revision 4 they are not reused, so that state does not exist.

## 1. Problem

1. A product runs one turn at a time (BR-38). `liveTurnLocked` (`board.go:500`) refuses a second dispatch whatever the two cards do. Two test planners wait for each other, and a PR review waits for both.
2. The rule protects a folder: two agents in one can overwrite each other silently. A light card does not need the product's folder.
3. Two more places assume one turn: the scheduler pass that makes cards `READY`, which also runs under `GAOS_RUNNER=manual` (`runner.go:503-514`, `scheduler.go:333-337`), and the unattended pass, which starts one card per product (`apidispatch.go:93`).

**Goal.** A product may run up to N turns at once, 1 ≤ N ≤ 6, default 1. A run workspace never serves two cards. GAOS assigns no second turn to the main or reviewer workspace while one is live there, as today. A folder is not a wall between turns on one host; §6 names what that means.

## 2. The rule

BR-38 becomes: *At most N turns are live in a product, where N is its parallel limit (default 1). At most one of them is a main card. A light card runs in a workspace of its own when N is above 1. A design review runs alone in its product. A card that must wait stays ready, with the reason.*

| Card | Workspace | Beside |
|---|---|---|
| Light card, N ≥ 2 | a run workspace | other light cards, and one main card |
| Light card, N = 1 | main, as today | nothing |
| Main card | main, or its own checkout | light cards only |
| Design review | reviewer | nothing |

With N = 1 the behaviour and the texts are today's, except that a second start of a card still being prepared is refused at once.

**Waiting.** When the operator starts a main card or a design review and it is refused because the product is busy, the product is *reserved* for it: no other card starts there until that card runs, can no longer start for another reason, leaves `READY`, or 60 minutes pass. One reservation per product, in memory, the first refused card keeps it. A main card refused only because another main card is live makes no reservation. For unattended cards, `autoFixPass` already runs before `apiAutoPass` (`autofix.go:341-349`), and `apiAutoPass` tries main cards before light cards.

## 3. Admission

### 3.1 The limit

`GAOS_PARALLEL_TURNS`: a comma list of `product=limit`, such as `p-1=2`, read on every call as `autorunProducts` is (`apidispatch.go:22`). Not listed: 1. No `=`, or not a whole number from 1 to 6: 1, logged once per distinct value. Listed twice: the last entry.

`parallelLimit(productID)` returns 1 unless `runnerMode() == RunnerManual`, and 1 while `prAllowForks()` is true (`prflow.go:75`), because a fork's text must not run beside a coding turn; that is logged once. Under `on` the scheduler keeps its lease, and boot logs `parallel turns: the limit is ignored while GAOS_RUNNER=on`.

### 3.2 Starting a card

`dispatch` (`board.go`) has two locked sections with the egress pass and the workspace preparation between them. `MemStore` gains `starting map[string]start`, by task id, guarded by `s.mu`: the cards between the two sections. A `start` holds the token and `main bool`. `admitLocked(productID, taskID string, token uint64) error` replaces both `liveTurnLocked` calls:

1. The task is not `READY`: refuse, `%s is no longer ready (it is %s)`. The first call leaves this to `dispatch`, which asks it after the prerequisites, so a card that waits on another is told so.
2. The task is in `starting` with another token: refuse, `%s is already being started`.
3. *Others* are the product's other tasks that are `DISPATCHED`, `RUNNING` or in `starting`.
4. N or more others: refuse. N = 1 keeps today's text. N > 1: `%s already has %d live turns (%s), its limit (BR-38)`, ids sorted.
5. This card or one of the others is a design review, and there are others: refuse, `%s waits: a design review runs alone (BR-38)`.
6. This card uses main and one of the others does: refuse, `%s waits for %s: one code-changing turn at a time (BR-38)`.
7. The product is reserved for another card: refuse, `%s waits: %s is next (BR-38)`.

**Who uses main** is read from the workspace, not from the role, because a light card can be in main (N was 1 when it started, or it resumes an answer there). For a card in `starting` it is the entry's `main`, decided before the first call by the rule of §4.2 steps 1 and 2. For a live card without an entry it is true unless the open run's `TaskRunRecord.Workspace` is a run workspace of the product or the task is a design review. No run record, an empty value and a repository checkout all mean main. So a turn adopted at boot (`turns.go:184`) is classed correctly.

The first call adds the entry with a new token. The second repeats every step except 7, which is for new starts only, under the lock that moves the task, so a card the scheduler started in between is caught. The entry is removed, if the token still matches, on every refusal and otherwise once `superviseRun` has recorded the run (`runner.go:140`). From then on the task's status and its run are the claim, and they survive a restart as today.

### 3.3 Making cards ready

`SchedulerInput` gains `Parallel map[string]bool`: products whose limit is above 1, filled only on the manual path of `RunOnce`. For those, `Schedule` skips the two product-lease reasons (`scheduler.go:333-337`). It stays pure. Moving a card to `READY` spends nothing; `dispatch` is the gate.

### 3.4 The unattended pass

For each product, `apiAutoPass` tries main cards, then light cards, each by id, until N have started in this pass. A run workspace that cannot be prepared (`errPrepareWait`, §4.2) ends the pass for that product and keeps its light cards out of the pass for 10 minutes, in memory; the operator can still start one by hand. The daily cap is unchanged. `autoFixPass` keeps its `break`: its cards are main cards. `bundleMaxPlanners` (`bundles.go:33`) becomes `max(2, N)`.

## 4. Run workspaces

### 4.1 Id

`RunWorkspaceFor(productID, runID string) string` on `WorkspaceGateway` returns `workspaceID(tenant, productID, "-run-"+shortHash(runID+bootNonce, 16))` (`adapter_aimanager.go:138`), the form repository tasks use with `-task-`. `bootNonce` is 16 random bytes made at start. The run id names the card and the attempt. So a repeated start of one attempt uses the same id, a new attempt gets a new one, and after a restart an unrecorded folder is never met again. The id is recorded on the run (`TaskRunRecord.Workspace`), as for reviews. Nothing is added to the product's record. A long product id is cut before the mark, so `-run-` and the hash are always whole; `isRunWorkspace(id)` tests that ending.

### 4.2 In `clearFor`

`clearFor` (`runner.go:633`) decides before `Screen`, under its read lock, whether the card is light and N is above 1. If so:

1. **Session.** `sessionForLocked` (`turns.go:102`) runs first, so its rules for a lost session, a changed provider and a changed model still win (BR-45). The card resumes only if that returns a session *and* `answerResumesLocked` (`questions.go:268`) holds; then it runs in the latest run's workspace, and if that is main it counts as using main. In every other case it opens a new session, reason `SessionWorkspace = "workspace"` (new constant), and an answer travels in the packet. A retry therefore starts without the earlier conversation; its packet is whole on every attempt.
2. **Workspace.** `Packet.WorkspaceID` is the run workspace, or the resumed one.
3. **Version.** The published version and its files are read once, and the number is put on the packet as `Pinned *int` (nil: not read). `superviseRun` pins `*Pinned`, and calls `blueprintGate` as today only when it is nil (`runner.go:139`).
4. `Screen` runs, with the profile's egress target as today, on the packet and on the Blueprint files (`screenBlueprintFiles`, `workspace.go:233`). A refusal takes today's path with its event, and nothing has been written.
5. **Preparation.** The files are written to the workspace on every provider of `workspaceVendorsLocked`, with `SyncNewWorkspace` (`workspace.go:189`) for a new workspace, so an existing folder is never written to (D-122), and with `SyncWorkspace` for a resumed run workspace. If a resumed run workspace no longer exists on the provider that holds its session, nothing is created: the start returns to step 1 once, without the session. A resumed main workspace is not prepared; the product's gate covers it. All providers together have 60 seconds. With no published Blueprint the workspace is provisioned empty and the attempt pins version 0, as in the main workspace today.

If a provider fails in step 5, `clearFor` returns `errPrepareWait`, a new error for which `errors.Is(err, ErrRejected)` holds. `dispatch` then skips `refuseDispatch` and `BlockEgress` (`board.go:599-608`): the card stays `READY`, the desk is untouched, and the reason goes to the caller and is logged once per distinct text. The next try has the same id. `MemStore` keeps, in memory, the pairs of id and provider it has asked for, unless the provider answered that the folder was foreign; for those the retry uses `SyncWorkspace`. So repeated failures of one attempt leave one folder per provider.

**N = 1, after it was higher.** At any N, when the latest run's workspace is a run workspace and the card is to run in main, its session is dropped and a new one opens in main. A session never moves between folders, and main is never marked for what happened elsewhere.

### 4.3 After the turn

`checkAfterTurn` (`workspace.go:635`) marks the main or reviewer record by workspace id. For a run workspace it changes no record, does not block the desk and emits no `DispatchRefused`: no later card uses the folder. It writes the drift to the desk's log and the server log, and emits one `WorkspaceProvisioned` event of kind warning: `run %s changed its own instructions; its workspace %s is not used again`. The fold leaves the desk alone on that event (`fold.go:445`), so replay and live agree. If the card later resumes for an answer, step 5 rewrites the managed files; a leftover can then only reach the card that made it.

### 4.4 A turn that outlives its polling

GAOS can stop watching a turn that still runs. As read on 2026-12-22, ai-manager gives up after 600 s without cancelling, and the worker lets a job run for 30 minutes. A run workspace is safe from this by construction: no other card gets it. The main and reviewer workspaces have this gap today, and this release neither closes nor widens it. It becomes OQ-47, with isolation per turn on the worker.

### 4.5 Cleaning up

GAOS does not delete folders. Each start of a light card leaves one, on every provider of the profile, and a turn can leave many files in it (112 MB was seen in one product's main workspace). The worker can deregister a workspace (`DELETE /v1/workspaces/{id}`). **Before N goes above 1**, the operator installs a daily job on the worker host that deletes workspaces whose id contains `-run-` and that were last used more than 35 days ago, and empties what that moves to the trash. The number follows from `QuestionLifetime`, 30 days (`questions.go:31`): until then an answer may still need the folder. The job also reports the disk space the folders use. It belongs to the worker's repository.

## 5. What else assumed one turn

| Place | Change |
|---|---|
| `workflowTiming` (`timing.go:314`) | AI time becomes the union of the cards' AI segments (`timing.go:256-271`), so idle time (`timing.go:348`) stays right. At N = 1 only cards that run outside dispatch (the QA tool's, `qajobs.go`) could overlap, and those now count once too |
| `releaseDriftLocked` (`workspace.go:516`) | Unchanged. A desk reason overwritten by another card can keep a drift-blocked card blocked after a sync; the operator unblocks it. This exists today for two failures in a row |
| The auto-fix page (`autofix_view.go:607`) | Light cards read as what a fix waits for only when they fill the limit |
| Desk state, `afterRun` hooks, cost | Unchanged: under `s.mu`, or already concurrent across products (`runner.go:357`) |
| Desk route `DispatchTask` (`store_mem.go:1032`) | Unchanged: it starts a turn only under `on` (`store_mem.go:1143`), where N is 1 |

## 6. Risks

| Risk | Mitigation | Owner |
|---|---|---|
| **Light cards read text from pull requests** (reviews their content, test planners titles and author notes, `bundles.go:289`) **and run beside a coding turn on one host with full permissions.** One could be steered into the coding folder, or into another light card's | Put to the operator as a choice, with the alternative in §11. Strangers are refused (`prflow.go:1109`), and forks force N to 1 (§3.1). The fix is isolation per turn on the worker (OQ-47) | operator |
| A light card's handoff can enter the next card's packet: `freezePacketFor` takes the newest on the desk (`store_mem.go:1389-1413`). Untrusted text can travel that way without touching a file | Exists today and is not changed here; it can happen more often. Recorded in OQ-47 | operator |
| The worker host runs out of memory | Start at N = 2; stop when under 500 MB is available | operator |
| Turns queue in the worker and pass the deadline | N must not exceed the primary worker's jobs, 2 today | operator |
| Folders fill the disk | §4.5, a precondition | operator |
| Quota is used faster | The daily cap is unchanged | operator |
| A light card's retry loses its conversation | Accepted: the packet is whole | GAOS |

## 7. Change list and phases

Each phase ends with `cd dashboard && go vet . && go test ./...` passing; phase 1 also with `go test -race -run 'TestOneCard|TestConcurrent' .`. Until phase 3, `parallelLimit` returns 1 outside tests.

| Phase | Files in `dashboard/` unless a path is given | Change | Tests |
|---|---|---|---|
| 1. Admission | `parallel.go`, `parallel_test.go` (create), `board.go`, `store_mem.go` | §3.1, §3.2, the reservation; `liveTurnLocked` removed | 1271 to 1274 |
| 2. Run workspaces | `parallel.go`, `parallel_test.go`, `runner.go`, `workspace.go`, `adapter_aimanager.go`, `turns.go` (the constant), `egress.go` (`Pinned`, `Clone`), `board.go`; test callers of `clearFor` if its signature changes (`designgate_test.go`, `questions_test.go`, `reviewer_workspace_test.go`) | §4 | 1275 to 1278 |
| 3. Starting cards | `scheduler.go`, `runner.go`, `apidispatch.go`, `bundles.go`, `timing.go`, `autofix_view.go`, `main.go`, `parallel_test.go` | §3.3, §3.4, §5, the boot line | 1279 to 1281 |
| 4. Deploy | `deploy/stacks/compose.prod.yaml`, `deploy/stacks/dashboard.env.example`, `deploy/check-stacks.sh`, `deploy/README.md` | pass and document the variable, empty by default | 1282 |
| 5. Registers | below | `cd pustaka && go run . check ./docs` says `registry consistent`; `./deploy/check-workspace.sh` says `all checks passed` | |

Phase 5: `pustaka/docs/product/brd.html` (BR-38; BR-39, one sentence: a run workspace that drifts is not used again; R-14; the old rule at lines 156, 329, 404, 415, 715, 730, 860, 1308, 1502), `decision-log.html` (D-146), `open-questions.html` (OQ-27 narrowed, OQ-47 added), `faq.html`, `qa-test-plan.html`; `pustaka/docs/architecture/gateway.html`, `system.html`, `graph.html`; `pustaka/docs/integrations/pr-agents.html`; `pustaka/docs/infra/environments.html`; `pustaka/docs/changelog.html`; `pustaka/docs/assets/toc.js` and `toc/product.js`; `README.md`; `.claude/rules/qa-test-plan.md`; `deploy/check-workspace.sh`. The implementation plan's rows are history and stay.

**Counts.** 11 Go tests and 1 shell case. Go tests 1096 + 11 = 1107. Cases 1261 + 12 = 1273. Decisions 144 + 1 = 145. The questions register gains one. Read from `main` on 2026-12-22 at the merge; the numbers moved by 13 because D-145 and TC-1258 to TC-1270 were taken by another change that day. The triage below keeps the old ones.

**D-146** amends BR-38, D-060's one live turn as applied to the product, and D-071 clause 6 except for design reviews. BR-45 is unchanged. No new event type, task status, packet kind, CSS class, schema statement or stored field.

## 8. Tests

| TC | Test | Asserts |
|---|---|---|
| 1271 | `TestTheParallelLimitIsReadPerProduct` | unset, listed, twice, 0, 7, text, no `=`; 1 under `on` and while forks are allowed |
| 1272 | `TestOneCardStartedTwiceStartsOnce` | 20 concurrent starts of one card: one turn, one preparation; the entry is gone after every refusal |
| 1273 | `TestConcurrentStartsKeepTheRule` | 20 light and main cards, N = 4: 4 turns at most, one main card, 4 different workspaces; a design review waits for all, and all for it; a light turn adopted in main after a raise from 1 to 2 keeps main cards out |
| 1274 | `TestARefusedMainCardIsNext` | no light card starts until it runs, leaves `READY`, or 60 minutes pass; waiting only for a main card reserves nothing; a design review's holds back main cards too |
| 1275 | `TestALightCardRunsInItsOwnWorkspace` | N = 2: the gateway receives a new id and a new session for each start and retry; N = 1: main, and a retry resumes; from 2 back to 1: a new session in main |
| 1276 | `TestAnAnswerResumesWhereItWasAsked` | the same session and workspace; asked in main: keeps main cards out for the whole turn; a changed provider or a missing folder opens a new session with the answer in the packet |
| 1277 | `TestAWorkspaceThatCannotBePreparedWaits` | card `READY`, desk unchanged, no event; 10 failures leave one folder per provider; no unattended try for 10 minutes; an egress refusal of the Blueprint blocks with its event and writes nothing |
| 1278 | `TestDriftInARunWorkspaceStaysThere` | main and reviewer records and gate unchanged, desk not blocked, the warning event, replay equals live |
| 1279 | `TestACardBecomesReadyBesideALiveTurn` | starts from `PENDING` under manual; with N = 1 it stays |
| 1280 | `TestTheUnattendedPassFillsTheLimit` | main cards first; N starts; the daily cap; one failed preparation ends the pass |
| 1281 | `TestOverlappingTurnsCountOnce` | AI and idle time of two overlapping runs |
| 1282 | `deploy/check-stacks.sh` | prod passes `GAOS_PARALLEL_TURNS`, empty by default |

TC-448 (`runner_manual_test.go:307`) stays unchanged: it is the N = 1 case.

## 9. Rollout

1. Release v0.106.0 with the variable empty.
2. Install the cleanup job (§4.5) and check one run of it.
3. Note the median time from `READY` to `RUNNING` of light cards over the last week. Set the product to 2 and restart.
4. After two working days, keep it if that median fell and the host kept 500 MB available.
5. Above 2: after the later release that adds workers.

**Rollback:** empty the variable and restart. **Downgrade:** the same, then finish or cancel the light cards that last ran in a run workspace, because an older binary would resume their session there; then deploy. Nothing stored needs converting.

## 10. Non-goals

Two code-changing turns at once (OQ-27). Two design reviews at once. Workers outside the profile. Closing OQ-47. Changing which handoff a packet carries. Relaxing the gate for a broken provider of the profile. Parallel turns under `GAOS_RUNNER=on`. A new screen.

## 11. Rejected alternatives

- **A fixed set of reused workspaces** (revisions 1 to 3). Fewer folders, but it needs generations, retirement, stored state and a wait after every lost turn (§0).
- **Adding workers to the profile chain.** The chain is ordered, so they would serve only when the first fails, and each one that is down would hold the product.
- **Only light cards together, never beside a main card.** Safer (§6, first row), and a long coding turn would again hold every review. If the operator prefers it, §3.2 step 6 refuses whenever either card uses main.

## 12. Triage

The section numbers in rounds 1 and 2 are those of the revision that answered them; revision 4 replaced most of that text.

### Round 1

Reports: `docs/designs/reviews/parallel-turns-{comprehension,zoomout,critic,readiness}-1.md`, `parallel-turns-security-review-1.md`. "§4.4" below is rev 2's cooling, replaced in rev 3. Findings that several lenses share are one row.

| Finding | Highest severity | Disposition | Note |
|---|---|---|---|
| The scheduler lease also runs under manual | Blocker | PROPOSE FIX | §3.4, TC-1268 |
| Lane, session, provider and screen in a circle | Blocker | PROPOSE FIX | lane providers left the release; §3.3 |
| A hold keyed by task only | Blocker | PROPOSE FIX | token, §3.2, TC-1259 |
| Lane drift contradicts the fold | Blocker | PROPOSE FIX | §4.3 |
| A lane freed while its turn runs (SEC-3) | Blocker / High | PROPOSE FIX | §4.4 for lanes |
| The same gap in the main workspace | Blocker / High | ESCALATE | OQ-47; it exists today and N = 1 must not change |
| A contaminated lane is reused (SEC-1) | High | PROPOSE FIX | retired, §4.3 |
| Blueprint to a remote host under local-only (SEC-2), `Local: false` | High | PROPOSE FIX | profile target only, §4.2 |
| One shared worker token (SEC-4) | High | ESCALATE | release B requires one token per worker; no worker is added here |
| Released before the drift check (SEC-5) | Major / Medium | PROPOSE FIX | §3.2 |
| The pinned version may differ | Major | PROPOSE FIX | §4.2 |
| The foreign check never fires (SEC-6) | Major / Medium | PROPOSE FIX | §4.2 |
| Lane providers: no consumer, models, chain cases, audit (SEC-7), capacity mapping | Major | ESCALATE | release B |
| A failed preparation blocks the desk | Major | PROPOSE FIX | a wait, §4.2 |
| Preparation stalls the pass | Major | PROPOSE FIX | 60 s, one per product, §3.5 |
| One desk reason hides another | Major | PROPOSE FIX | §5, TC-1270 |
| Planners starve other cards | Major | PROPOSE FIX | order, §2 |
| PR reviews are not "reviews" | Major | PROPOSE FIX | they use lanes, §2 |
| Workspace table against resumption | Major | PROPOSE FIX | §3.3 |
| Second check dropped, runner on | Major | PROPOSE FIX | §3.1, §3.2 |
| Reviews beside untrusted turns (SEC-8) | Medium | PROPOSE FIX | design reviews run alone; per-turn isolation on the worker is upstream |
| No risks, phases, verification, counts, register list; downgrade | Major | PROPOSE FIX | §6 to §9 |
| `Packet.Clone` and the chain (SEC-9); worker names (SEC-10) | Low | PROPOSE FIX | the field and the names are gone |
| Idle time; anchors; no Blueprint | Nit | PROPOSE FIX | §5, §4.2 |

### Round 2

Reports: `docs/designs/reviews/parallel-turns-{critic,readiness}-2.md`, `parallel-turns-security-review-2.md`.

| Finding | Highest severity | Disposition | Note |
|---|---|---|---|
| Lane state is never written (security SEC-1) | Blocker / High | PROPOSE FIX | `publishMaster`, §4.1, TC-1269 |
| `Abandoned` misses turns that may run (SEC-2) | Blocker / High | PROPOSE FIX | the rule is inverted, §4.4, TC-1267 |
| A design review beside an abandoned turn (SEC-3); cooling outside the limit | High / Major | PROPOSE FIX | loose turns count, §4.4 |
| The goal is false for main and reviewer | Major | PROPOSE FIX | loose turns occupy them when N is above 1 |
| An abandoned or unchecked lane is reused (SEC-4) | Medium | PROPOSE FIX | retired, §4.3 |
| Retirement has no limit or signal (SEC-5) | Medium | PROPOSE FIX | five a day, an event each |
| A downgrade revives a retired lane (SEC-6) | Medium | PROPOSE FIX | lanes are never adopted |
| Starvation of reviews and main cards | Major | PROPOSE FIX | the reservation, §2 |
| A Blueprint egress refusal is silent; no wait signal | Major | PROPOSE FIX | `errLaneWait`, §4.2 |
| The version on a cleared packet | Major | PROPOSE FIX | read before `Screen` |
| Session comparison drops main sessions | Major | PROPOSE FIX | `runWorkspace` |
| N = 1 is not unchanged | Major | PROPOSE FIX | release at the move; one stated difference |
| Change list, phases, retirement state | Major | PROPOSE FIX | §4.1, §4.3, §7 |
| Drift release frees egress-blocked cards (SEC-8) | Low | PROPOSE FIX | §5 |
| "Alone" is per product (SEC-7) | Low | PROPOSE FIX | §6; OQ-47 |
| `-race`, parsing, success measure | Nit | PROPOSE FIX | §3.1, §7, §9 |

### Round 3

Reports: `docs/designs/reviews/parallel-turns-critic-3.md`, `parallel-turns-security-review-3.md`.

| Finding | Highest severity | Disposition | Note |
|---|---|---|---|
| `publishMaster` can overwrite newer data (critic, SEC-1) | Blocker / High | PROPOSE FIX | removed: nothing is stored on the product |
| The turn runs in the old folder after a generation change | Blocker | PROPOSE FIX | no generations; the id is fixed before `Screen` |
| A planted file is seen one turn late (SEC-2) | High | PROPOSE FIX | no other card uses the folder |
| Loose turns: classification, chain overlap, restart, adopted turns (SEC-3, 4, 6, 10) | Major / Medium | PROPOSE FIX | not needed for run workspaces; main and reviewer are OQ-47 |
| `InUse` without release; one provider checked (SEC-5) | Major / Medium | PROPOSE FIX | removed |
| Generations unbounded, ownership per provider (SEC-7) | Medium | PROPOSE FIX | always the refusing sync; cleanup is a precondition, §4.5 |
| A PR review beside a coding turn (SEC-8) | Medium | ESCALATE | named in §6 for the operator, with the alternative in §11 |
| The reservation is too short, or idles | Major | PROPOSE FIX | §2 |
| Drift release (SEC-9) | Major / Low | DECLINE | §5: left as today |
| Expired entries, register lines | Nit | PROPOSE FIX | §7 |

### Round 4

Report: `docs/designs/reviews/parallel-turns-critic-4.md`. Its findings are answered in revision 5, which no reviewer has read.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| A light card in main is taken for a light one | Blocker | PROPOSE FIX | classed by workspace, §3.2 |
| The cleanup deletes folders that questions need | Blocker | PROPOSE FIX | 35 days from last use; a missing folder is never recreated |
| Sessions after a return to N = 1 | Major | PROPOSE FIX | §4.2 last paragraph, §9 |
| Failed preparations leave folders | Major | PROPOSE FIX | one id per attempt, a 10-minute pause |
| Handoffs between cards | Major | ESCALATE | §6, §10, OQ-47 |
| The accepted risk is too narrow | Major | PROPOSE FIX | §6, §3.1; the choice goes to the operator |
| Answers bypass the session rules | Major | PROPOSE FIX | §4.2 step 1 |
| Reservation, id, timing source | Nit | PROPOSE FIX | §2, §4.1, §5 |
