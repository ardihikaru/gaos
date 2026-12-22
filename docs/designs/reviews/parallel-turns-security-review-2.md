# Security review: `docs/designs/parallel-turns.md` (rev 2)

All paths are under ``. Bare Go file names are in `dashboard/`.

## What this proposes

- A product may run up to N turns at once. N is 1 to 6, defaults to 1, is set by `GAOS_PARALLEL_TURNS`, and is honoured only under `GAOS_RUNNER=manual`.
- Test planners and PR reviews move to extra per-product workspaces called lanes. All other implementation work keeps the main workspace. A design review runs alone in its product.
- An in-memory, token-guarded hold reserves a workspace from admission until the after-turn drift check returns.
- A lane is written with the published Blueprint before each turn, using the same egress screen and the D-122 ownership rule.
- A drifted lane is retired by raising its generation. A lane whose turn may still be running cools for 660 seconds.
- No worker, provider, origin or credential is added. That is left to release B.

## How the existing system works, per this document

- BR-38 is enforced by `liveTurnLocked`, which refuses a second dispatch in a product whatever the two cards do.
- A product has a main and a reviewer workspace on the worker, both written from the published Blueprint.
- Agents are assumed to run with full permissions, so a folder is not a wall between two turns on one host.
- GAOS cannot cancel a turn, and it can stop watching one that is still running.
- Drift found after a turn blocks the desk until a sync. The desk carries one block reason.

I could paraphrase every section.

## Trust boundaries

| Boundary | Result |
|---|---|
| Browser to dashboard | No new route. `signedIn` now verifies the cookie (`auth.go:417-438`), so the rubric's "checks nothing" premise is out of date. The design needs no new identity. |
| Dashboard to gateway | Same credentials. More workspace ids are provisioned. Packet and Blueprint both use the profile's egress target, so the egress pass is not weakened. |
| Gateway to provider and worker | This is where the risk sits: isolation between concurrent full-permission turns, and knowing when a turn has ended (SEC-1 to SEC-5, SEC-7). |
| Dashboard to ArcadeDB | No new grant or DDL. The write path for the new lane state is missing (SEC-1). |
| Public edge, repository to host | No new exposure. One non-secret environment variable is added. |

The desk route `DispatchTask` has no lease, but it starts a turn only under `on` (`store_mem.go:1143`), where the limit is forced to 1. It is not a bypass of this design.

## Findings

### SEC-1 Lane retirement and cooling are not durably written - Severity: High
- Component: lane record, ArcadeDB persistence
- Evidence:
  - The design says `BusyUntil` "is persisted" (`docs/designs/parallel-turns.md:127`) and that a retired folder "is never used again" (`:119`). It relies on the `workspace` JSON property (`:102`).
  - That property is written only by `writeMaster`, which runs only when `Result.Master` is set (`store_arcade.go:773-785`, `:1042`).
  - Runner-side writes go through `publish`, which sends the floor and events with no master (`store_mem.go:276-286`). `finishRun` and `checkAfterTurn` both use it (`runner.go:360`, `workspace.go:708`).
  - The dispatch result carries no master either (`board.go:645`).
  - No store file for this is in the change list (`parallel-turns.md:158-160`), and no test covers a retired generation surviving a reopen (`:184-185`).
- Attack path: A turn that processed untrusted pull-request text plants an extra instruction file in its lane, and the lane is retired in memory. If the process restarts before an unrelated master write, the old generation loads as this instance's own. The next card then runs in the contaminated folder. A cooling lane is likewise free again after a restart. If the lane's id was never written, the lane is refused as foreign, which pushes the operator towards adoption (SEC-6).
- Remediation:
  - Specify that every change to `Lanes` (id, generation, `BusyUntil`) is published with the product's master, in the same transaction as its event. Add the files to the change list.
  - For retirement and cooling, write before the hold is released. If the write fails, keep the lane unavailable.
  - Add reopen tests against the Arcade store for both cases.
- Effort: small

### SEC-2 The `Abandoned` condition misses turns that may still be running - Severity: High
- Component: §4.4, gateway turn supervision
- Evidence:
  - `Abandoned` is set only for `ErrGatewayTransient` "after its submit" (`parallel-turns.md:127`).
  - A 404 poll is `ErrRequestUnknown`, and the adapter's own comment says that turn may still be running (`adapter_aimanager.go:440-443`).
  - A submit whose reply is lost is also `ErrGatewayTransient` (`aimanager.go:194-197`), although the gateway may have accepted it. The design's wording does not clearly cover this.
  - Other poll errors return an empty `Attempt` (`adapter_aimanager.go:414-419`, `aimanager.go:259-260`), and `superviseRun` discards the attempt on error (`runner.go:178-181`), so a flag on it is lost. The hold is then released at once (`parallel-turns.md:70`).
- Attack path: No attacker is needed. A gateway restart or an unexpected status during a poll frees the lane at once. A second full-permission agent starts in the same folder, which breaks the goal at `parallel-turns.md:23` and lets one card's untrusted input reach another card's turn.
- Remediation:
  - Invert the rule. After any submit attempt, a lane cools unless GAOS received a terminal result for every step it submitted, or a definite refusal of the submit.
  - Carry this outside the success-only `Attempt`, for example in a typed error or on the run record.
  - Extend TC-1267 with a 404, a lost submit reply and an untyped poll error.
- Effort: small

### SEC-3 A design review can start beside an abandoned lane turn - Severity: High
- Component: §3.2 admission, D-071 clause 6
- Evidence:
  - A cooling lane "does not count toward N" (`parallel-turns.md:62`), and a design review is refused only when that count is above 0 (`:64`).
  - The design says a review must run alone because a folder is not a wall between turns on one host, and that clause 6 "still holds" (`:37`).
  - The two folders are siblings with no documented read boundary (`pustaka/docs/product/decision-log.html:1426-1428`).
- Attack path: A lane turn influenced by hostile pull-request text is abandoned but still running. The count is 0, so a design review is admitted beside it. The lane agent can then read or alter the reviewer's folder. The gate's verdict can write DONE with no human approval (`runner.go:286-288`), so tampering here affects an approval control. I was torn between Medium and High, because the turn must first be abandoned, and chose High for that reason.
- Remediation: Treat a cooling lane as a live turn for the design-review rule. State whether it also counts toward N; counting it would keep the worker's capacity bound true. Add the case to TC-1262 or TC-1267.
- Effort: quick-win

### SEC-4 An abandoned or unchecked lane is reused, not retired - Severity: Medium
- Component: §4.3 and §4.4, the BR-39 after-turn check
- Evidence:
  - Only a lane that drifted is retired (`parallel-turns.md:119`). An abandoned lane only cools (`:127`).
  - Its after-turn check runs while the turn may still be writing, and a failed attempt carries no observed context (`adapter_aimanager.go:450-453`), which counts as no drift (`workspace.go:575-578`).
  - A digest read that fails also counts as no drift (`workspace.go:667-669`). The new 30-second timeout (`parallel-turns.md:70`) adds one more way to fail.
  - A restart between `finishRun` and `checkAfterTurn` (`runner.go:187-188`) skips the check, because recovery adopts only open runs (`turns.go:191-193`).
  - The design itself says a sync cannot remove an extra instruction file (`parallel-turns.md:119`).
- Attack path: A long-running turn leaves an instruction file after the check. The lane cools, is synced and is reused. The next card runs one full turn under instructions GAOS did not write before drift is seen.
- Remediation: Retire a lane whenever its turn was abandoned or its after-turn check did not complete. Record "check pending" with the run so that a restart retires the lane too.
- Effort: small

### SEC-5 Automatic retirement removes the human stop and has no limit - Severity: Medium
- Component: §4.3, BR-39, worker disk
- Evidence:
  - Today drift blocks the desk and emits `DispatchRefused` (`workspace.go:698-706`), and BR-39 is the stated treatment for risk R-14 (`pustaka/docs/product/brd.html:1461`).
  - For a lane the design writes only logs and a later `WorkspaceProvisioned` event (`parallel-turns.md:121`), yet says BR-39 is unchanged (`:168`).
  - The folder count grows by one per drift (`:209`), and GAOS cannot delete a folder.
- Attack path: Someone who can influence pull-request content repeatedly causes an agent to alter its instructions. Each time the lane is replaced and unattended work continues, with no attention signal. The folders accumulate on the worker, limited only by the daily start cap.
- Remediation:
  - Cap retirements per product per day. At the cap, stop lane use and raise an operator-visible block.
  - Show each retirement as a warning when it happens, not at the next provisioning.
  - Amend BR-39 and R-14 in the register list to describe the lane behaviour.
- Effort: small

### SEC-6 The downgrade procedure can bring back a retired lane - Severity: Medium
- Component: §9 rollout, D-122 adoption
- Evidence: After a downgrade the lane records are lost, and the operator must list "the old lane ids" in `GAOS_AIM_ADOPT_WORKSPACES` (`parallel-turns.md:201`). With no record, the generation restarts at the first one. Adoption makes `ownsWorkspace` true from the id alone (`workspace.go:155-158`).
- Attack path: An operator following the runbook adopts a first-generation folder that had been retired for contamination. The sync leaves its extra instruction file in place, and the next card runs under it.
- Remediation: Do not re-adopt lanes after a downgrade. Start at a generation that was never used, for example by probing upwards past existing folders, or by adding a per-install random part to the lane id. At minimum, say that only never-retired ids may be adopted and where to find them.
- Effort: small

### SEC-7 "Runs alone" is per product, but the stated reason is per host - Severity: Low
- Component: §2, §6
- Evidence: The justification is about two turns on one host (`parallel-turns.md:37`), while the rule and the risk row cover only the product (`:27`, `:149`). Turns of different products already run together (`:138`).
- Attack path: A lane turn of product A can run beside a design review of product B on the same worker. This exists today, but more concurrent turns raise the exposure, and the text reads as if it were closed.
- Remediation: State the cross-product gap in §6 and link it to an open question. Name per-turn isolation on the worker as the real fix.
- Effort: quick-win

### SEC-8 The drift release can also free egress-blocked cards - Severity: Low
- Component: §5, `releaseDriftLocked`
- Evidence:
  - When the desk reason carries the BR-39 marker, the current code releases every blocked card that no operator holds and clears its reason (`workspace.go:518-535`), although its comment says only drift is released (`:512-515`).
  - The design adds a per-card match (`parallel-turns.md:137`) but does not say it replaces the broad loop.
  - The unattended path overwrites the card's reason with the egress marker after any refusal (`board.go:600-606`), which would erase the drift reason the design wants to match.
- Attack path: With several cards per product, one card's drift can overwrite another's egress refusal on the desk. A sync then readies the egress-refused card and removes the marker that keeps the unattended pass off it (`apidispatch.go:52`). The packet is screened again, so nothing leaks directly, but the operator's stop is lost.
- Remediation: For N > 1, release only cards whose own reason is drift, and never one marked as an egress refusal. Set the egress marker only for egress rules. Make TC-1270 assert that the egress-blocked card stays blocked.
- Effort: quick-win

## Unverifiable from the repository

- The worker's permission mode and its 600-second cap are assumptions about another repository, and the design labels them as such. The 660-second cooling period depends on the cap covering time spent queued in the worker as well as running time. Please confirm that before enabling N = 2.

Counts: Critical=0 High=3 Medium=3 Low=2
