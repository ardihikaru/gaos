## What this proposes

1. **Change BR-38.** Today a product may have one live turn. The new rule is one live turn per workspace and at most N per product, with N from 1 to 6 and a default of 1.
2. **Set N by environment.** `GAOS_PARALLEL_TURNS` lists `product=limit` pairs. It applies only under `GAOS_RUNNER=manual`.
3. **Add lanes.** A lane is an extra workspace used only by test-planner cards. Reviews stay in the reviewer workspace, and everything else takes the main slot.
4. **Replace the live-turn check.** `admitLocked` picks a workspace and records an in-memory hold from the first locked section of `dispatch` until the turn ends. After a restart, occupancy comes from the persisted `TaskRunRecord.Workspace`.
5. **Give lanes their own providers.** `GAOS_LANE_PROVIDERS` names a preferred provider per lane, followed by the profile chain. The Blueprint is written to each provider before each lane turn, and a provider that fails is dropped for that turn.
6. **Adjust the surroundings.** The unattended pass starts up to N cards, the open-planner cap rises to `max(2, N)`, and lane drift is recorded on the lane without blocking the desk.
7. **Roll out in steps.** Release with both variables empty, set N = 2 for one product, add lane providers after an ai-manager change, then raise N.

## How the existing system works, per this document

- `dispatch` calls `liveTurnLocked` twice, once before and once after preparing the packet outside the lock. It refuses if any other card of the product is `DISPATCHED` or `RUNNING`.
- A product has a main and a reviewer workspace. The reviewer workspace is rewritten before each review.
- `blueprintGate` requires every provider in the default profile chain to hold the published Blueprint, so one broken provider stops the product.
- The unattended pass starts one card per product.
- After a turn, `checkAfterTurn` compares the workspace digest and marks either the main or the reviewer record.
- The document says the scheduler's own lease matters only under `GAOS_RUNNER=on`. **That is wrong; see the first finding.**

I could paraphrase every section. Apart from one nit below, the code anchors I checked are accurate. I could not verify the ai-manager behaviour in §6, the worker job counts in §7 or the 401 incident in §1.5 from this repository.

## Findings

### The scheduler's one-per-product lease also runs under `manual`, so a second card never becomes ready - Severity: Blocker
- Affected scope: §3.1 (second paragraph), §3.4, §8, §9 ("Parallel turns under `GAOS_RUNNER=on`")
- Finding:
  - The document treats the lease in `scheduler.go` as relevant only under `on`. `RunOnce` also calls `Schedule` under `manual` (`runner.go:503-514`), and its result is what moves cards from `PENDING` to `READY`.
  - `Schedule` blocks every other card of a product that has a live turn (`scheduler.go:333-335`).
  - Bundle planner cards are created `PENDING` (`api_cards.go:63`). The board refuses backlog to ready by hand (`board.go:240`). Both the board and `apiAutoPass` start only `READY` cards.
  - A planner planned while another turn is live therefore waits for that turn to end. Parallelism happens only for cards that were already `READY`.
  - `scheduler.go` is not in the change list. TC-1260, TC-1261 and TC-1267 can pass with cards seeded as `READY` and miss this.
- Recommendation: State how `PENDING` cards become `READY` under `manual` while a turn is live, for example by not applying the live-turn lease to the ready step in that mode. Add `scheduler.go` or `runner.go` to §8. Add a test that starts from a `PENDING` planner while another planner is live.

### Lane choice depends on the session, and the session depends on the lane's provider - Severity: Blocker
- Affected scope: §3.2 step 5, §4.2, §4.4
- Finding:
  - Step 5 calls `sessionForLocked` to choose the lane. That function needs the vendor and model, and returns no session when the vendor differs from the last run's (`turns.go:129`). A lane turn's vendor is known only after the lane is chosen, and the document does not say which vendor to pass.
  - Passing today's `vendorForLocked` value (the profile's first provider) fails for any planner last served by a lane provider. Admission finds no session and takes the first free lane, say lane 1.
  - `clearFor` then recomputes the session with the lane's provider. If that matches the last run, it finds the old session from lane 2.
  - The adapter sends a resumed session without a workspace id (`adapter_aimanager.go:282-287`), so the turn runs in lane 2 while the hold and run record say lane 1. Another planner can hold lane 2 at that moment, which breaks the core rule.
- Recommendation: Define one decision, made once under the lock, that returns lane, chain, vendor, model and session together. For example, look up the last run's workspace and provider first, build that lane's chain, then test the session against it. `clearFor` must use that result and not recompute it. Add a retry test where lanes 1 and 2 share a provider.

### A hold keyed only by task id does not protect against two dispatches of the same card - Severity: Blocker
- Affected scope: §3.2 (steps 1-4 and the release paragraph), §10 TC-1262 and TC-1263
- Finding:
  - Step 1 counts only the product's *other* tasks, and the first locked section of `dispatch` has no `READY` check; that check is only in the second (`board.go:620`).
  - Two concurrent starts of one card (a double click, or the board and the unattended pass) both pass admission, and the second overwrites the first's entry.
  - "The hold is still this task's" is true for both calls. The loser is refused as "no longer ready", and its deferred release deletes the winner's hold.
  - Until `startRun` writes the run, the live card has neither a hold nor a run, so step 2 counts it in the main workspace. Its lane looks free, and a second planner can enter it.
  - For a review, the loser can also reset the reviewer workspace under the live turn. The claim that this "closes an existing gap" does not hold for the same card.
- Recommendation: Refuse in the first section when the task is not `READY` or already has a hold. Give each hold a unique token, and have both the re-check and the release compare it. Add a test with concurrent dispatches of one card.

### Lane drift that "does not block the desk" contradicts the event replay - Severity: Major
- Affected scope: §4.5, §10 TC-1266
- Finding:
  - The document emits `DispatchRefused` with rule `observed-drift` and leaves the desk unblocked. The fold sets the desk to blocked on every `DispatchRefused`, whatever its rule (`fold.go:320-338`), so a replayed floor and the live floor would disagree.
  - The existing reason text, "the next dispatch is refused until the Blueprint is synced" (`workspace.go:683`), would also be false for a lane.
- Recommendation: Either make the fold skip lane drift, naming the payload field it reads and adding `fold.go` to §8, or use an event that does not block the desk. Give the lane's reason text, and test that replay equals live.

### A failed lane preparation blocks the whole desk and leaves the card stuck - Severity: Major
- Affected scope: §4.3 (second paragraph), §2 ("waits with the reason")
- Finding:
  - When no provider is left, "the turn is refused (rule `blueprint-drift`)". On that path `refuseDispatch` blocks the desk and moves the card to `BLOCKED` (`runner.go:698-722`), even while other turns are live.
  - For unattended starts, `dispatch` also sets `BlockReason = BlockEgress` (`board.go:601-607`), and `apiAutoPass` skips such cards from then on. A short network failure therefore stops the card until someone acts.
  - A Blueprint sync releases it only if the desk's reason contains `(BR-39)` (`workspace.go:518`), and the document does not require that marker.
- Recommendation: Decide whether this is a wait (card stays `READY`, desk untouched, retried next pass) or a block (reason carries `(BR-39)`, with the release path described). Say which applies to unattended starts.

### The order of session, screening and preparation in `clearFor` is not defined - Severity: Major
- Affected scope: §4.3, §4.4, §8 row 3
- Finding:
  - The packet's `Chain`, `Vendor`, `Model` and session, and the egress target, depend on which providers survive `prepareLane`. In `clearFor` those are set before `Screen`, and preparation runs after it (`runner.go:641-689`). `Screen` returns a `Cleared` whose packet callers only read as a copy.
  - The document does not say whether preparation moves before the screen or the packet is rebuilt and screened again.
  - If the order stays as it is, a dropped provider remains in the chain and may serve the turn without the pinned Blueprint, which breaks the BR-39 claim in §4.3.
- Recommendation: Write the exact sequence for a lane turn, including what is recomputed after a provider is dropped.

### The preferred lane provider is sent another provider's model name - Severity: Major
- Affected scope: §4.2 ("The preferred step takes the profile's first step's models")
- Finding:
  - Model names belong to a provider. The adapter already guards against this, with a comment recording that `claude-ardi` was once sent a model it does not host (`adapter_aimanager.go:262-267`).
  - Lane providers must be `claude-*` workers (§6). If the profile's first step is a different kind of provider, its model is rejected, `ErrModelNotOffered` counts as unavailable, and every lane turn falls through to the profile chain. The new workers would do nothing, with only a log line to show it.
- Recommendation: Leave the preferred step's model empty so the provider's default applies, or let `GAOS_LANE_PROVIDERS` carry a model. State what the run records and how a skipped preferred provider becomes visible.

### Pull-request reviews are not "reviews" in this design - Severity: Major
- Affected scope: §1.1, §2 table, §9 ("Two reviews at once")
- Finding:
  - The table defines a review as `Kind == TaskKindReview`, which covers design-gate reviews. Pull-request reviewer cards are planned with `TaskKindImplement` (`api_cards.go:63`, `adapter_aimanager.go:186`), so they fall under "Everything else" and share the main slot with coding and fixer cards.
  - A reader of "one coding-type turn and one review are live at once" will expect a PR review to run beside a coding turn. It will not.
- Recommendation: Name the two kinds of review separately, give PR reviewer cards their own table row, and state that they wait for the main slot, or assign them a workspace.

### Session affinity contradicts the workspace table and the N = 1 promise - Severity: Major
- Affected scope: §2 (table, "With N = 1 the behaviour is today's"), §3.2 step 5, §11 (rollback)
- Finding:
  - A planner that ran in the main workspace while N was 1 has its session there. After N rises to 2, step 5 makes the main workspace its only candidate, but the table says "never the main workspace".
  - In the other direction, after N returns to 1, a planner with a lane session still runs in that lane. That is not today's behaviour.
  - Nothing says which chain and preparation apply in either case.
- Recommendation: State which rule wins in each direction. Opening a new session when the old workspace is no longer allowed is the simplest consistent choice. Add a test for each direction.

### `Local: false` breaks local-only instances even with no lane providers - Severity: Major
- Affected scope: §4.4 (last paragraph)
- Finding: The target of every lane turn is fixed at `Local: false`, on the reasoning that a lane provider is remote. When `GAOS_LANE_PROVIDERS` is empty the lane uses the profile chain, which may be marked local (`aiprofiles.go:474`). On an instance whose policy is local-only, raising N to 2 would then refuse every test planner that ran before.
- Recommendation: Use the profile's own target when the chain is only the profile chain, and `Local: false` only when a lane provider is in the chain.

### The capacity table does not match the lane-to-provider rule - Severity: Major
- Affected scope: §4.2, §7
- Finding:
  - Lane `k` prefers entry `(k-1) mod len`. With the three new workers listed once, six planners put two lanes on each of A, B and C, but B and C run one job each. Two turns queue against their 660-second deadline while the primary sits idle, because no lane prefers it.
  - "N = 6 needs every slot free" is therefore not enough.
- Recommendation: Show the list value that realises each N, for example by repeating entries or including the primary, and state that the list must be weighted by worker capacity.

### A test planner on a product with no published Blueprint is undefined - Severity: Nit
- Affected scope: §4.3
- Finding: `blueprintGate` lets a product with no published Blueprint dispatch (`workspace.go:487-490`), while `prepareReviewWorkspace` refuses that case. The document does not say which `prepareLane` follows.
- Recommendation: State the behaviour in one sentence.

### Workflow idle time also becomes wrong - Severity: Nit
- Affected scope: §5, first row
- Finding: `IdleSeconds` is lead time minus AI time, floored at zero (`timing.go:348`). With overlapping turns it is understated, not only the sum. The document mentions only the total.
- Recommendation: Mention idle time, and either accept it explicitly or compute a real union.

### D-071 clause 6 is not named as superseded - Severity: Nit
- Affected scope: §8 row 13
- Finding: D-071 clause 6 decides "one live turn per product, across both folders", and OQ-27 repeats it as the answer to its second question. The row lists D-145 and "OQ-27 narrowed" without saying that clause is replaced. The BRD also restates the product-wide rule outside the BR-38 row (`brd.html:415`).
- Recommendation: Say that D-145 supersedes D-071 clause 6, and list the other BRD passages to change.

### Small anchor and reference gaps - Severity: Nit
- Affected scope: Terms, §4.3, §4.4, §8 row 15, §10
- Finding:
  - `superviseRun` is at `runner.go:108`, not 110.
  - `SyncNewWorkspace`, `SessionVendor` and `blueprintGate` carry no line number, which the design contract asks for.
  - The test at `runner_manual_test.go:307` is not named by its id, TC-448.
  - Row 15 does not say what changes in `deploy/check-workspace.sh`.
- Recommendation: Correct the line, add the missing anchors and the id, and describe the script change.

Counts: B=3 M=8 N=4
