The core idea is sound: protect the folder, not the product, with a fixed set of lanes. But as written, the limit will often have no effect, because the scheduler's own one-per-product rule also runs in manual mode. The lane-provider half also adds complexity before anything can use it.

Code paths below are under `dashboard/`.

### The scheduler still enforces one turn per product in manual mode - Severity: Blocker
- Affected scope: §3.1, §3.4, §8 (`scheduler.go` is missing), §9 "Parallel turns under `GAOS_RUNNER=on`"
- Simplicity rationale: The design treats the scheduler lease as an `on`-only concern, but manual mode uses it to promote cards.
  - `RunOnce` calls `Schedule` under manual and passes the result to `readyPending` (`runner.go:503-514`). `withoutReady` removes only READY tasks, so a DISPATCHED or RUNNING task still holds its product (`runner.go:592-600`).
  - `Schedule` then blocks every other card of that product (`scheduler.go:231-238`, `:333-335`). `dispatch` requires READY (`board.go:620`), and `apiAutoPass` skips anything else (`apidispatch.go:116`).
  - So a planner card still PENDING when another turn starts is not promoted by the scheduler until that turn ends. Two planners overlap only if both were READY beforehand. The other paths to READY that I found are defect cards and "review now" (`defecttriage.go:836`, `reviewnow.go:406`).
  - TC-1260 and TC-1267 could pass with cards seeded READY and miss this.
- Recommendation: In manual mode, let the scheduler's product lease stop blocking PENDING to READY, since that move spends nothing and `dispatch` does the real admission. Do it in the input, beside `withoutReady`, so `Schedule` stays pure. Check that agent seats still resolve. Add `scheduler.go` or `runner.go` promotion to §8, and a test where a card is planned while another turn is live.

### Session, lane and provider are chosen in a circular order - Severity: Major
- Affected scope: §3.2 step 5, §4.3, §4.4
- Simplicity rationale: Two steps need answers that come later.
  - Step 5 calls `sessionForLocked` to choose the lane, but that function takes the vendor and model (`turns.go:102`), which §4.4 derives from the lane.
  - §4.4 says a dropped preferred provider leads to a new session through the existing rule. In `clearFor`, that rule runs before `Screen`, and preparation runs after it (`runner.go:661-689`). The cleared packet is then immutable (`egress.go:300-302`).
  - If preparation drops the first provider, `turn` sends the old session to the new step 0 (`adapter_aimanager.go:282-283`). That is a worker that never opened it.
- Recommendation: State one order: take the task's last run and its workspace, choose the lane, prepare it, fix the surviving chain, resolve the session against its first step, then screen. Add a test for a resumed planner whose preferred provider fails preparation.

### The lane-provider mechanism has no consumer yet - Severity: Major
- Affected scope: §4.2, §4.3 (dropping providers), §4.4 (`Packet.Chain`), §6, §11 step 3
- Simplicity rationale: §6 says the ai-manager setting does not exist, so `GAOS_LANE_PROVIDERS` must ship empty. The release would still carry a second chain source, a packet field, a new egress target rule and partial-failure semantics, none of which production can exercise. The first target, N = 2, fits the existing primary (§7).
- Recommendation: Split the work. Release 1 is admission, lanes on the profile chain, and the scheduler fix. Release 2 adds lane providers once the ai-manager contract is deployed and can be tested. If both must stay together, say why.

### Planners can use the whole limit and starve reviews and coding - Severity: Major
- Affected scope: §1.1, §2, §3.4
- Simplicity rationale: §1.1 complains that a review waits for two planners. With N = 2 it still does, because two planners fill the product limit while the main and reviewer workspaces sit idle. Planner cards start unattended (`bundles.go:191`), and §3.4 raises the open-planner cap to N, so this can persist at any N.
- Recommendation: Use the workspace lease as the main rule and apply the limit only to lanes: one main turn, one review, and up to L planners. That removes the total count and meets the stated goal. If a hard total is needed for capacity, reserve a slot for non-planner work, or state that starvation is accepted.

### "Review" excludes pull-request reviewers - Severity: Major
- Affected scope: §2 table, §1.1, §9 "Two reviews at once"
- Simplicity rationale: The table matches `Kind == TaskKindReview`. Pull-request reviewers are implement-kind cards identified by role (`adapter_aimanager.go:184-186`), so they fall under "everything else" and share the main slot with coding, triage and fixer cards. They can also start unattended (`prflow.go:1119-1121`). The document never says this, so a reader would expect PR reviews to run beside coding.
- Recommendation: Name PR reviewers, triagers and automation planners in the table. Then either let reply-only roles use lanes, or list their exclusion as a non-goal with the reason.

### The capacity claim for N = 6 does not match the lane mapping - Severity: Major
- Affected scope: §4.2, §7
- Simplicity rationale: Total capacity is 2 + 2 + 1 + 1 = 6. With the three new workers listed once each, six planner lanes map to A, B, C, A, B, C. Hosts B and C each get two turns for one slot, and the primary gets none. Queueing starts at lane 5, and queued time counts against the 660-second deadline. N = 4 maps to A, B, C, A, which does fit.
- Recommendation: Derive the maximum per mapping. Either cap this layout at 4, or document a weighted list with repeated names that includes the primary. A maximum of 4 would also be a smaller first commitment than 6.

### Lane preparation repeats an existing sync function - Severity: Nit
- Affected scope: §4.3, §8 row 1
- Simplicity rationale: `syncWorkspaceTo` already writes one workspace to a list of vendors and returns separate success and failure lists (`workspace.go:261-291`). `prepareReviewWorkspace` already handles screening, ownership and recording (`reviewer_workspace.go:65-128`). "Four at a time" adds concurrency with no measured delay behind it.
- Recommendation: Share the reviewer's preparation, with the record and the failure policy as the only differences. Keep the per-provider timeout, and start sequentially. Note that `syncWorkspaceTo` stops at a foreign workspace, so say whether that refuses the turn.

### Workflow idle time also becomes wrong - Severity: Nit
- Affected scope: §5, `workflowTiming` row
- Simplicity rationale: The design corrects only a comment. `IdleSeconds` is lead time minus summed AI time, floored at zero (`timing.go:348`), so overlapping turns understate idle time as well.
- Recommendation: Compute the union of run intervals, or state that idle is a lower bound when N > 1.

### The documentation list misses pages that state the old rule - Severity: Nit
- Affected scope: §8 rows 13-14
- Simplicity rationale: The rows name 30 files in total, and the document states no target to compare with. Two pages that say "one live turn per product" are absent: `pustaka/docs/architecture/graph.html:306` and `pustaka/docs/integrations/pr-agents.html:323`. D-071 clause 6 set the product-wide rule (`pustaka/docs/product/decision-log.html:1424`), and the design does not say that it is amended.
- Recommendation: Add both pages, and have D-145 explicitly amend D-071 clause 6.

**Solid sections:**
- Keeping new workers out of the profile chain is well argued, because `blueprintGate` does loop over every provider (`workspace.go:493`).
- Taking the hold before preparation closes a real race on the reviewer workspace.
- Lane-specific drift handling is needed, because unknown workspace ids do fall through to the main record (`workspace.go:690`).
- The rejected alternatives are fairly stated.
- The ten test IDs match the stated range.

Counts: B=1 M=5 N=3
