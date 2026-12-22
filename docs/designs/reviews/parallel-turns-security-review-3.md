I reviewed rev 3 of the design against the repository. Statements about ai-manager and the worker live in another repository, so I could not verify them and I mark them as assumptions.

## What this proposes

- **Limit.** A product may run up to N turns at once (1 to 6, default 1). N comes from `GAOS_PARALLEL_TURNS` and applies only under `GAOS_RUNNER=manual`.
- **Workspaces.** Test planner and PR review cards run in extra workspaces called lanes. Code-changing cards stay in the main workspace. A design review runs alone in its product.
- **Admission.** In-memory holds with tokens claim a workspace before the egress pass and release it after the drift check.
- **Lanes.** Each lane has a generation and is stored in the product's master record. A lane is retired, never repaired, when it drifts, goes unchecked or has a loose turn. Five retirements in a day close the product's lanes.
- **Loose turns.** A turn whose end GAOS never learned keeps its place for 40 minutes.
- **Boundaries.** There is no new origin, credential, endpoint or worker. The egress target stays the active profile's.

## How the existing system works, per this document

- One turn runs per product (BR-38), checked by `liveTurnLocked` at two points in `dispatch`.
- A product has a main and a reviewer workspace on the worker. Published Blueprint files are screened and synced into both.
- After a turn, GAOS compares the workspace digest and the observed context with the pinned version. Drift blocks the next dispatch (BR-39).
- Workers run agents with full permissions, so a folder does not isolate two turns on one host. GAOS cannot cancel a turn, and one can outlive its polling.
- The workspace record is written only when a `Result` carries `Master`. The runner's `publish` never carries it.

## Boundaries touched

| Boundary | Authenticates | Authorises | Validates | If the far side fails |
|---|---|---|---|---|
| dashboard to gateway | existing gateway keys, unchanged | product limit, holds | egress pass, refusing sync | wait, or loose turn (SEC-3, SEC-4, SEC-7) |
| gateway to worker | unchanged | none per turn | digest and observed context | retire the lane (SEC-2, SEC-5, SEC-8) |
| dashboard to ArcadeDB | unchanged | unchanged | none on write order | logged only (SEC-1, SEC-6) |
| operator to dashboard | unchanged | the design assumes no new identity | n/a | n/a |

## Findings

### SEC-1 `publishMaster` can overwrite newer security settings with an older copy - Severity: High
- Component: ArcadeDB persistence of the master record
- Evidence: `docs/designs/parallel-turns.md:113`; `dashboard/store_mem.go:276-286`; `dashboard/store_arcade.go:288-294`, `:717-728`, `:773-785`, `:1037-1089`; `dashboard/store_arcade_blueprint.go:28-29`
- Attack path:
  - `publish` takes its snapshot under the projection lock, releases it, then waits for the store lock. `publishMaster` is specified "beside `publish`" with the same shape, and the design sets no ordering rule.
  - `writeMaster` writes the whole record, not only `workspace`. That includes the auto-fix policy, `autoMergeSpecs`, repository kinds, vendor policy, pinned GitLab project ids and Blueprint policies.
  - An operator who turns spec auto-merge or auto-fix off while a lane write is queued has the change committed, then overwritten in the database by the older copy. Memory stays right, so nothing shows until a restart re-enables the setting.
  - The window can last seconds, because a Blueprint sync holds the store lock across network calls.
  - Two lane writes can also land out of order. That can restore a retired lane's id, or clear an `InUse` that marks an unchecked lane.
- Remediation: Read the master inside the store lock at write time, not before it. Better, write only the `workspace` property on this path. State the rule in §4.1. Add a test that interleaves a settings change with a queued lane write, reopens the store, and checks both survive.
- Effort: small

### SEC-2 A lane counts as clean although a file planted during the turn is not yet visible - Severity: High
- Component: lane drift check and reuse
- Evidence: `docs/designs/parallel-turns.md:103`, `:116`, `:136-141`; `dashboard/workspace.go:574-577`, `:626-631`, `:661-663`, `:677-682`; `dashboard/runner.go:187-188`, `:357-364`; `pustaka/docs/integrations/ai-manager-api.html:149`
- Attack path:
  - Someone who controls pull-request text steers a PR review turn into writing an extra instruction file in its lane.
  - The design says a sync cannot remove such a file and that observation detects it. The observed context is documented as the files the worker loaded, so a file written during the turn would be reported only by the next turn.
  - The first check therefore passes, `InUse` is cleared, and the next PR review runs under the planted instructions.
  - That review's reply goes to the `afterRun` hook, which posts it, before `checkAfterTurn` runs. Retirement comes one posted review too late.
  - Two further cases are undefined. A reply with no observed context counts as no drift. A product with no published Blueprint returns before any check, yet §4.2 allows lanes for it.
  - The main workspace has the same limit today (R-14). I chose High over Medium because this design adds pooled reuse across unrelated pull requests and claims reused lanes are checked.
- Remediation:
  - Reuse a lane only after a listing taken after the turn shows no unmanaged instruction file. If the worker cannot provide one, use a new generation per card for PR reviews.
  - Define "clean check" as a digest match plus a reported, matching context. Anything else retires the lane.
  - For lanes, run the check before `afterRun`, and hold the reply on drift.
  - Say what happens when no Blueprint is published.
- Effort: structural

### SEC-3 The definite-refusal rule accepts answers that do not prove the turn ended - Severity: Medium
- Component: loose-turn classification
- Evidence: `docs/designs/parallel-turns.md:153`, `:221`; `dashboard/adapter_aimanager.go:372-381`; `dashboard/aimanager.go:247-256`; `pustaka/docs/architecture/gateway.html:152`
- Attack path:
  - Any refusal of the submit counts as definite. A 409 means another turn of that session is running, which is evidence that the workspace is busy.
  - A 5xx on submit may come from an intermediary after the request was accepted.
  - `submitWith` discards a failed `SubmitAnswer` error and then calls `Submit`. A lost first reply followed by a refusal looks definite, although the first call may have started a turn.
  - In each case the workspace is freed while a full-permission agent may still be in it.
- Remediation: List the definite refusals by status (400, 401, 403, 410, 423, 429). Treat 409, every 5xx and any lost `SubmitAnswer` as loose. Add these cases to TC-1267.
- Effort: small

### SEC-4 A fallback step can start beside its own loose step in the same workspace - Severity: Medium
- Component: profile chain inside one attempt
- Evidence: `docs/designs/parallel-turns.md:25`, `:155-161`; `dashboard/adapter_aimanager.go:280-287`, `:302-310`, `:426-428`; `dashboard/aiprofiles.go:386-407`
- Attack path:
  - When step 0 passes its deadline, `turn` submits step 1 at once with the same workspace id. Looseness is reported only when the attempt ends.
  - Profile validation does not forbid two steps on one provider, so both agents can write one folder, contrary to the goal in §1.
  - With different providers, both still run on the host while counting as one turn. A design review is then not alone either.
  - I rate this Medium because the shared-folder case needs a repeated provider in the chain.
- Remediation: With N above 1, end the attempt as loose instead of falling back after an unanswered step. Otherwise, forbid fallback to the same provider in that case and count the loose step immediately. Correct the goal sentence if any overlap is accepted.
- Effort: small

### SEC-5 Only the last provider's copy of a lane is checked - Severity: Medium
- Component: `checkAfterTurn` for lanes
- Evidence: `docs/designs/parallel-turns.md:72`, `:126`, `:147`; `dashboard/workspace.go:636-643`, `:669`; `dashboard/store_mem.go:1281-1283`; `dashboard/runner.go:178-181`
- Attack path:
  - A lane has one copy per provider in the profile. `closeRun` replaces the run's provider with the one that answered, and the check asks only that provider.
  - If step 0 ran, changed its copy and then failed definitively, step 1's clean result clears `InUse` for the whole lane.
  - If step 1's submit is refused, `superviseRun` returns an error and no check runs, yet the hold is released. The design does not say whether that lane is free.
- Remediation: Record every provider where a submit was accepted and check each copy. Retire the lane if any check is missing. State the lane's outcome on the error path.
- Effort: small

### SEC-6 A failed write of `InUse` or `Loose` is ignored, so a restart forgets an occupied workspace - Severity: Medium
- Component: durable lane and loose-turn state
- Evidence: `docs/designs/parallel-turns.md:120`, `:141`, `:157-161`; `dashboard/store_arcade.go:274-287`
- Attack path:
  - The safety argument covers only a lost lane id. If the id is already stored and the later `InUse` write fails, a crash before the check leaves a lane that looks free and checked. Its next card resumes in an unchecked folder.
  - A lost `Loose` write for the main or reviewer workspace leaves no trace after a restart. GAOS can then start a second agent, or a design review, beside one that still runs.
- Remediation: Make the `InUse` write a precondition, so its failure returns `errLaneWait` before the submit. Retry a failed `Loose` write. At boot, also derive loose turns from recent runs that ended by deadline, lost request or gateway failure.
- Effort: small

### SEC-7 New generations are not bounded, and ownership is not tracked per provider - Severity: Medium
- Component: lane preparation
- Evidence: `docs/designs/parallel-turns.md:127`, `:145`, `:185`; `dashboard/workspace.go:204-217`, `:261-290`
- Attack path:
  - If a provision succeeds on the worker but its reply is lost, the record does not name the folder. The next attempt sees it as foreign and moves to a new generation.
  - Such moves are not retirements, so the five-a-day limit does not apply. A slow worker plus the repeating unattended pass can create folders without limit, although §6 says at most five a day.
  - Ownership is one id per lane. Once one provider's copy is recorded, the non-refusing sync is used for all of them. It can overwrite another instance's folder of the same name on a provider not yet provisioned, which is the case D-122 exists to prevent.
- Remediation: Persist the intended id before provisioning, and count every generation change toward the daily limit. Use the refusing sync for each provider whose copy is not in the lane's record.
- Effort: small

### SEC-8 PR reviews of untrusted text run beside a code-changing turn - Severity: Medium
- Component: placement rule and risk acceptance
- Evidence: `docs/designs/parallel-turns.md:33`, `:37`, `:39`, `:183`
- Attack path:
  - The design keeps design reviews alone because a folder is not a wall between two full-permission turns. It then allows a PR review, which reads pull-request text, beside a coding turn.
  - An injected review could change the coding checkout while the coder works, and a coding turn could alter the review's folder.
  - The stated acceptance is that different products already share a host. That does not cover this pairing, because today a product's own turns never overlap.
- Remediation: Until the worker isolates turns, do not run a PR review beside a main card, or allow only lane cards together. If the operator accepts the risk, name this pairing in §6 and OQ-47, with the pull-request author as the threat source.
- Effort: small

### SEC-9 The drift release relies on card reasons the code does not write - Severity: Low
- Component: `releaseDriftLocked` with N above 1
- Evidence: `docs/designs/parallel-turns.md:171`; `dashboard/runner.go:698-723`; `dashboard/board.go:599-607`
- Attack path:
  - The design says `refuseDispatch` writes the reason on the card. It writes it only on the desk.
  - It also says `BlockEgress` is set only for an egress rule. The code sets it for any refusal on the two automatic paths.
  - Built on these premises, a sync would release no drift-blocked card. This fails closed, so it costs availability only.
- Remediation: List both as changes to make: write `v.Reason` on the card in `refuseDispatch`, and set `BlockEgress` only for egress rules. Assert both in TC-1273.
- Effort: quick-win

### SEC-10 Rollback drops the loose-turn protection while turns may still run - Severity: Low
- Component: rollout
- Evidence: `docs/designs/parallel-turns.md:163`, `:240`
- Attack path: Rollback is "empty the variable and restart". With N = 1, loose turns are ignored at once, so a design review or main card can start beside a turn that is still running. Only the downgrade path says to wait, and it waits for live lane turns, not loose ones.
- Remediation: Honour unexpired `Loose` records at any N if they were recorded while N was above 1. Otherwise, tell the operator to wait until no turn is live or loose before rollback and downgrade.
- Effort: quick-win

## Checked, no finding

- **Desk route.** `DispatchTask` has no lease check, but it starts a turn only under `GAOS_RUNNER=on`, where the limit is 1 (`dashboard/store_mem.go:1143`).
- **Event fold.** `WorkspaceProvisioned` does not move the desk in the fold (`dashboard/fold.go:445`), and `DispatchRefused` does (`:320`), as the design says.
- **Egress.** An egress refusal of a packet or Blueprint keeps its event and is not turned into a wait.

Counts: Critical=0 High=2 Medium=6 Low=2
