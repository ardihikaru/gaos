# persist-retry: goldfish review, round 1

Four lenses, zero context, 2026-12-22. Reports as returned.

# Comprehension

## Comprehension review: `docs/designs/persist-retry.md`

## What this proposes

1. **Classify failures.** `refusedWrite` recognises six ArcadeDB exception names as "the database refused this content". Any other failure that comes out of `send`, or from an `ArcadeError` not on that list, is an outage and is marked with `errOutage`.
2. **Queue on outage.** `ArcadeStore` gets an in-memory list, `waiting []Result`. If a write meets an outage, or something is already waiting, the `Result` is queued without its floor and `persist` returns `errWaiting`. Most callers turn that into success. `UseMergeConfirm` and `PolicySyncClaim` still report failure through `mutateDurable`, though their change stays queued.
3. **Move the injection's subgraph write** out of `apply` and into `persistOne`, carried by a new `Result.inject` field, so it can be queued too.
4. **Replay.** A goroutine ticks every 5 s, probes without the store lock, then writes the queue head by head, taking the lock for each one. Events already stored are skipped. An outage stops the drain. A refusal drops the head and logs it.
5. **Cap `Begin` at 5 s.** Other statements keep 30 s.
6. **Close.** `Close` stops the goroutine and drains once, within 5 s, after `ListenAndServe` returns.
7. **Report it.** `/healthz` gets a count, and a 503 after two minutes. Signed-in pages get a chip.
8. **Restate BR-02.** The graph still gets the event and the state change together. The projection may be ahead until the queue drains.

## How the existing system works, per this document

- A mutation changes the in-memory projection first and is then written to ArcadeDB in one transaction, under `s.mu`.
- If the write fails, the projection has already moved and the events are lost. Tasks, runs and desks are rewritten by a later persist. Other records are not, and are lost at the next restart.
- `writeEvent` is a plain `INSERT` on a unique `(tenantId, seq)`, so blindly repeating a commit whose reply was lost would be refused.
- A statement can hold `s.mu` for up to 30 s, and every other mutation waits behind it.
- `Inject` writes its subgraph in a separate transaction, before the event's transaction.
- The repository batch and the prune commit first and change the projection afterwards.

I could paraphrase every section. The problem statement matches the code, and the cited functions exist where stated, apart from the small line drifts in the last Nit.

## Findings

### An unlisted permanent failure blocks the queue for ever - Severity: Blocker
- Affected scope: §3.1, §3.4, Goal 3
- Finding: Every `ArcadeError` whose exception is not one of six names counts as an outage, and an outage at the head stops the drain until the next tick. If the server rejects a write permanently under any other name, or with no name, the head is retried every 5 s for ever.
  - Every later mutation is then queued behind it and reported as saved, although the database is healthy. A restart loses all of them. Today the same failure loses one write.
  - This contradicts Goal 3 ("never blocks another").
  - The queue has no size, age or attempt limit.
  - A third class is also undefined: §3.1 says an encoding failure is "neither" outage nor refusal, but §3.4 does not say what the drain does when the head returns one.
- Recommendation: Define the drain's action for all three classes. Add a rule for a head that keeps failing while the probe and `Begin` succeed, such as a limit on attempts followed by a logged, visible drop. State a queue bound and what happens when it is reached. Add a test with an unknown exception name.

### `Waiting()` makes `/healthz` and every page wait for the store lock - Severity: Major
- Affected scope: §3.2 (`waiting` "guarded by `mu`"), §3.7
- Finding: `persist` and the drain hold `s.mu` across database round trips. Reads today come from the projection and do not take that lock (`store_arcade.go`, "reads" section). `handleHealth` and `newView` would now call `Waiting()`, which needs it. During an outage, page renders and the health check would block behind a stalled statement. The handler's 5 s context does not bound a mutex wait.
- Recommendation: Keep the count and start time in atomics or under a small separate mutex, and say that `Waiting()` never takes `s.mu`. Test it while a statement is stalled.

### The drain has no time limit while it holds the lock - Severity: Major
- Affected scope: §3.4, §3.5, Goal 2
- Finding: The document does not say which context or budget the drain gives `persistOne`. The probe can succeed and the line then stall mid-transaction, which is the flapping described in §1. Each statement may then hold `s.mu` for 30 s, plus up to 5 s for the rollback, and this can recur on every tick. Goal 2 says mutations do not wait after the first failure, but they would wait here.
- Recommendation: Give each replayed head an explicit budget and state the worst-case lock hold. Reword Goal 2 to match, or let mutations enqueue without waiting for the drain's transaction.

### The repository batch and the prune overtake the queue - Severity: Major
- Affected scope: §3.2 last paragraph, Goal 1, §3.4 "so order holds"
- Finding: Both paths open their own transaction and write events with newer sequence numbers without checking `waiting`. If the database is back but the queue has not drained, they commit event N+1 while N is only in memory. A crash then leaves a permanent hole in the stream. "They already fail cleanly" is true today but does not cover a non-empty queue. The commit tap also sees the batch's event out of order.
- Recommendation: Have both refuse while anything waits, or drain first under the same lock. Add a test.

### The list of callers that act on the outside world is incomplete - Severity: Major
- Affected scope: §3.2 table, last row
- Finding: The rule is that a caller must not act outside on a record a crash could erase. Two others rely on a stored write first, and would now get success from `mutate`:
  - `mergeMint` stores the token hash with `SetMergeState`, then sends the confirmation link. Its error branch logs "nothing sent" (`mergewriteback.go`). A crash would leave a sent link that no longer resolves.
  - The defect fixer stores the parsed reply with `UpsertFixPR` "before the first write, so a restart never pays for a second agent turn" (`autofixpr.go:353`), then writes to the forge.
- Recommendation: Audit every `mutate` caller followed by an external call, list them, and give each a decision. Extend TC-1262 to match.

### "The used-up link stays used" is wrong for an accept, and a failed claim is unexplained - Severity: Major
- Affected scope: §3.2, paragraph after the table
- Finding:
  - **Accept:** it stores the outcome `accepting`. `confirmStateOf` (`mergestore.go`) reports that as busy for 30 s and then as valid again, so the link is reusable.
  - **Reject:** the link does stay used, but the person sees an error and `confirmVoid` never runs.
  - **`PolicySyncClaim`:** the card moves to RUNNING with a ten-minute lease and an extra attempt, and nobody runs it. The worker ticks every 15 s, so a long outage can claim one eligible card after another.
  - The document also calls the first case "a merge". The code records a merge in the task tracker.
- Recommendation: Describe each outcome as the code behaves. Consider having `mutateDurable` refuse before `apply` when something already waits, so that only the first failure leaves a half-made claim.

### A refusal during replay is a silent loss after success was reported - Severity: Major
- Affected scope: §3.4, §3.8, Goal 3
- Finding: A queued write has already been reported as saved, and the chip says "Your changes are kept and will be saved". If the database then refuses it, the head is dropped with only a log line. That is not "fails as it does today", where the caller sees the error. The projection also stays ahead until a restart, so §3.8's "until the queue drains" is false in this case.
- Recommendation: State this exception in Goal 3 and §3.8. Decide how the operator learns of it, for example a dropped-writes count in `/healthz` or a notice.

### The replayed floor may be a past one - Severity: Major
- Affected scope: §3.2, "the replay reads the floor again from the projection"
- Finding: `MemStore.floor()` and `Snapshot()` build desks from `view()`, which returns folded past desks when the replay cursor is not live (`store_mem.go:688-699`). The drain runs later, on its own clock. If an operator is viewing the past at that moment, the drain would write old desk state over the live records. The document does not name the function to use.
- Recommendation: Say that the replay reads the live desks regardless of the cursor. Add a test that drains while a replay is open.

### Where `errOutage` is applied is undecided, and one choice can break the boot - Severity: Major
- Affected scope: §3.1
- Finding: The wrapper "marks errors that come out of `send` or from a non-refused `ArcadeError`", but the layer is not named. `ApplySchema` uses a direct type assertion, `err.(*ArcadeError)` (`schema_embed.go:81`), to accept "already exists". Wrapping inside `Command` would defeat it for any such error whose exception is not on the list, and the boot would fail. `optional` and `edgeProps` use `errors.As`, so they need the wrapper to unwrap.
- Recommendation: Name the exact layer, preferably a classification inside `persistOne`. Require `Unwrap`, and state that `ApplySchema` is unaffected.

### `Close` runs while requests are still being served - Severity: Major
- Affected scope: §3.6
- Finding: `Shutdown` runs in a separate goroutine (`main.go`, around line 759). `ListenAndServe` returns as soon as `Shutdown` is called, not when it finishes. `Close` would therefore drain while handlers and background workers can still enqueue, and the process may exit with those writes lost. The 5 s bound also does not say whether it covers waiting for `s.mu`.
- Recommendation: Wait for `Shutdown` to return before calling `Close`. Define what `persist` does after `Close`, and say the bound includes the lock wait.

### The chip may not appear after a board move - Severity: Major
- Affected scope: §3.7, §5 item 5
- Finding: The chip goes in `backoffice.html`'s bar. A mutation made on the board is answered with the changed columns "instead of the whole sheet" (`view.go`, `BoardLive`), so that bar is not redrawn after the action most likely to be queued. The existing "needs you" chip lives in `chrome.html`, which is not in the change list.
- Recommendation: Say which response refreshes the chip, both when it appears and when it clears. Either put it in `chrome.html` beside `needsChip` or name the out-of-band swap.

### "All other writes are upserts or deletes" is not true - Severity: Nit
- Affected scope: §3.4
- Finding: `writeSnapshot` is a plain `INSERT INTO Snapshot` (`store_arcade.go:1509`), and its index is `NOTUNIQUE` (`schema/09-indexes.sql:71`). Replaying a lost reply that crosses a snapshot boundary stores a second copy. The copy looks harmless to the fold, but the stated premise is wrong.
- Recommendation: Skip the snapshot when its events were found, or state that a duplicate is accepted and why.

### Two sentences in §3.1 contradict each other - Severity: Nit
- Affected scope: §3.1
- Finding: "Every other error … is an outage" is followed by a class that is "neither". It also means a browser closing its request mid-write starts the queue and shows "Waiting for the database". That may be intended, but it is not explained.
- Recommendation: Replace the prose with a three-row table: refusal, outage, neither. Mention the cancelled request explicitly.

### Project terms are used without a definition or link - Severity: Nit
- Affected scope: §1, §3.2, §3.4, §4
- Finding: "Projection", "floor", "desk", "fingerprints were not staged", "commit tap", "the prune" and "the complaint of v0.40.2" are specific to this project and undefined here. BR-02 is explained but not linked.
- Recommendation: Add a short glossary, and link BR-02 and the v0.40.2 changelog entry.

### Small gaps in anchors and the change list - Severity: Nit
- Affected scope: §3.2, §3.6, §5, §6
- Finding:
  - `autofix.go:310` is a comment line; the function is at 311.
  - The prune's `commit` is at 140, not 139.
  - `ListenAndServe` is at `main.go:769`, not 764.
  - §5 names no test file, although §6 adds seven cases.
- Recommendation: Correct the lines and add the test file or files to §5.

## Sections that are solid

The rejected alternatives in §4 are real and reasoned. The rollback in §7 is consistent with there being no schema change. D-145 and TC-1258 onward follow the last numbers in the registers.

Counts: B=1 M=10 N=4

# Zoom-out

I read the rubric, the design contract, the design, and the code it cites. The citations land where the document says, give or take a line. The findings below are about claims the code contradicts and complexity the design can shed. I derived every code claim by reading; I ran nothing.

### An unlisted refusal freezes all persistence - Severity: Blocker
- Affected scope: §3.1 (design lines 41-46), §3.4 (lines 97-98), goal 3
- Simplicity rationale:
  - The design lists six refusal exceptions and calls every other server error an outage. A permanent error outside that list goes to the head of a strict FIFO queue. It fails every 5 s, and nothing behind it is ever written.
  - From then on, every mutation is accepted, reported as success and held only in memory, so a restart loses all of them. Today the same error loses one mutation's events. This is a worse failure mode than the one being fixed, and it breaks goal 3 ("never blocks another").
  - The list has no visible basis. Only `DuplicatedKeyException`, `ValidationException` and `SchemaException` appear anywhere else in the repository.
  - The code already describes one content refusal with no recorded class. An edge to a missing vertex "is refused at commit, taking the whole transaction with it" (`dashboard/store_arcade.go`, comment above `writeRuns`).
  - The `/healthz` 503 after two minutes reports the freeze but does not end it.
- Recommendation:
  - Invert the default. An outage is a transport error, a timeout, or a short list of measured transient server exceptions (expired transaction, database unavailable). Any other `ArcadeError` is a refusal, as today.
  - If the current default stays, add an escape: when the probe answers and the same head fails N times, set it aside, log it, and continue.
  - Either way, state how each class was measured, and add a test with an unknown exception name.

### Two writers bypass the queue and break the ordering goal - Severity: Major
- Affected scope: §3.2 (lines 79-80), goal 1, §3.4 line 99 ("so order holds")
- Simplicity rationale:
  - `persistRepositoryBatch` (`store_arcade_repository_task.go:140`) and the prune's `commit` (`store_arcade_blueprint.go:139`) both call `writeEvent`. The design leaves them untouched because they "already fail cleanly".
  - That covers an outage, not the period when the database answers again and `waiting` is not yet empty. The repository batch takes `m.seq+1` and commits it while lower sequence numbers are still queued.
  - A crash at that point leaves a permanent hole. `load` sets `m.seq` to the highest stored sequence, so the missing numbers are never reused.
  - The batch may also reference a Workflow or Task that is still queued.
- Recommendation: Add one guard to both: if `len(waiting) > 0`, return `errWaiting` before `Begin`. They already handle an error by changing nothing. Add this case to TC-1262.

### Not every other write is an upsert or a delete - Severity: Major
- Affected scope: §3.4, lines 91-94
- Simplicity rationale:
  - `writeSnapshot` is a plain `INSERT INTO Snapshot` (`store_arcade.go:1509`), and its index is `NOTUNIQUE` (`dashboard/schema/09-indexes.sql:71`). If a lost reply falls on a snapshot rung, the replay silently inserts a second row.
  - The per-event filter is also more than is needed. The section itself says a transaction is atomic, so either all of a Result's events are stored or none are.
- Recommendation: Check for one event only. If the first event of `r.NewEvents` is stored, the whole transaction landed: skip it, run the tap, and remove the head. Snapshots are written only when there are events, so this fixes the duplicate and removes the range query and the per-event skip. Results without events can still be repeated safely.

### The "must be durable first" list is incomplete - Severity: Major
- Affected scope: §3.2 table, last row, and lines 75-77
- Simplicity rationale:
  - The design names two callers that act on the outside world right after a write. There is at least one more.
  - `mergewriteback.go:356` stores a confirmation token's hash through `SetMergeState`. On error it logs "could not be stored … nothing sent" and returns. On success it sends the WhatsApp link.
  - With `mutate` returning `nil` during an outage, the link goes out with its hash only in memory. After a crash the recipient holds a link GAOS does not recognise.
- Recommendation: Audit every caller that treats a nil error as permission to act, and list the result. At minimum, the minting call needs `mutateDurable`. State the rule in one sentence so that new callers can be classified.

### Goal 2 does not hold while the queue drains - Severity: Major
- Affected scope: goal 2, §3.4 lines 96-98, §3.5, TC-1261
- Simplicity rationale:
  - The probe runs without `mu`, but `persistOne` runs under it. The stated problem is a path that stalls for 10-40 s, so a probe can succeed and the next statement can hang for 30 s, plus a 5 s rollback. Every mutation waits behind that, on every tick where it happens.
  - The drain is given no time budget. Today's background write has one (`backgroundPersistBudget`, 60 s), and the comment above it explains that a transaction is many statements, each with its own 30 s.
  - The first failure can also cost 30 s if it occurs after `Begin`.
- Recommendation: Give each drain attempt a short total budget (5-10 s) and state it. Reword goal 2 to the bound actually offered: "a mutation waits at most one drain attempt". Add a test where the probe answers and the next statement hangs.

### A refusal during the drain loses a change already reported as saved - Severity: Major
- Affected scope: §3.4 line 98, goal 3, §3.7, TC-1260
- Simplicity rationale:
  - Goal 3 says a refused write "fails as it does today". For a queued write it does not. The caller got success, the chip promised "Your changes are kept and will be saved", and the change is then dropped with one log line.
  - The dropped events leave a gap in the stream, and later queued writes may depend on the dropped record.
- Recommendation: Say plainly that this case is a loss, and make it visible with the smallest means available: a dropped-writes count in `/healthz`. Soften the chip's title. No new subsystem is needed.

### The graceful stop is neither bounded nor last - Severity: Major
- Affected scope: §3.6
- Simplicity rationale:
  - `ListenAndServe` returns as soon as `Shutdown` is called, not when it finishes. `Shutdown` runs in a separate goroutine that `serve()` does not wait for. In-flight handlers can therefore enqueue after `Close` has drained.
  - "Bounded by 5 s" is not achievable as described: `Close` must take `s.mu`, a plain `sync.Mutex`, which another writer may hold for 30 s.
  - This path matters because every deploy uses it, and no test case covers it.
- Recommendation: Wait for `Shutdown` to return, then close. Cancel the in-flight drain's context so `mu` is released, and state the total against the container's stop grace period. Add a test case.

### "Nothing holds them" is not true, and the obvious alternative is missing - Severity: Nit
- Affected scope: §1 line 12, §4
- Simplicity rationale:
  - The projection keeps every event with its payload: `emit` appends to `s.events` (`store_mem.go:548`), I found no code that trims it, and `rawEvents()` (`store_mem.go:805`) returns it.
  - Desks, tasks and runs are already retried through fingerprints. What is really lost is the retry of the events and the other `Result` records.
  - That suggests an option §4 never weighs: a "persisted up to seq" mark plus one merged pending batch, in place of a list of Results. Its cost is that one refused record would hold up the whole batch.
- Recommendation: Correct the sentence and add this alternative with its reason for rejection. The queue may still be the right choice.

### `Result.inject *Master` duplicates `Result.Master` - Severity: Nit
- Affected scope: §3.3, §5 item 4
- Simplicity rationale: `MemStore.Inject` already returns a clone of the master in `r.Master` (`store_mem.go:2060-2061`).
- Recommendation: Use an unexported `inject bool` and pass `*r.Master` to `injectSubgraph`.

### The description of the merge link is inaccurate - Severity: Nit
- Affected scope: §3.2, lines 75-77
- Simplicity rationale:
  - The action after `UseMergeConfirm` is recording the merge in the task tracker (`recordMerge`, `mergeconfirm.go`), not performing a merge.
  - "The used-up link stays used" is wrong for an accept. An "accepting" row becomes valid again after `confirmBusyFor`, 30 s (`mergestore.go:71`, `:112-121`).
- Recommendation: Say that an accept can be tried again after 30 s and a reject is final.

### The change list omits documents it alters - Severity: Nit
- Affected scope: §3.8, §5 item 6
- Simplicity rationale:
  - §3.8 reinterprets BR-02 but says nothing of BR-01 ("The orchestrator holds no authoritative state"), which waiting writes strain more directly. The BRD is not in the change list.
  - `pustaka/docs/infra/environments.html:253` explains a 503 only as a wrong network name, alias or credentials. The new 503 has another cause.
- Recommendation: Add both pages to §5, or say why D-145 alone is enough.

**Solid:**
- The root problem is real and correctly located in `persist`.
- The rejections of undo, of retrying inside `persist`, and of a disk queue are fair.
- Re-reading the floor from the projection instead of queueing it is the right simplification.
- Keeping `Waiting()` off the `Store` interface follows the existing pattern.
- D-145 and TC-1258 onward follow the last numbers I found in the registers.
- The design states no size target. Its change list comes to 10 code files (one new) plus the registers, which is proportionate.

Counts: B=1 M=6 N=4

# Critic

I read the design, the rubric, `docs/designs/README.md`, the business rules and the code. I changed nothing. I ran no tests and did not query a database; where a finding depends on ArcadeDB behaviour, I say so.

## Review: `docs/designs/persist-retry.md`

**Strongest counter-argument to the thesis.** Today a failed write is reported to the caller. Under this design it is reported as a success and held only in process memory. The design treats two callers as depending on that error, but the code has more. Several outcomes also turn an acknowledged change into a silent loss: a sequence number used twice, a late refusal, an unlisted exception, or a normal stop.

## Blockers

### A stored sequence number is taken as proof that this event was stored - Severity: Blocker
- Affected scope: §3.4 (line 91-93), §3.2 (line 79-80)
- Finding and rationale: The replay skips the `INSERT` when `(tenantId, seq)` exists. That holds only if a sequence number can belong to one event. The two paths the design leaves untouched break this:
  - `pruneCommit` allocates `s.seq + n` (`conversation.go:461`) and advances `s.seq` only after `commit` succeeds (`conversation.go:471-478`, `:749`).
  - `persistRepositoryBatch` does the same with `m.seq+1` (`store_arcade_repository_task.go:98`, `:130`, `:189`). It checks after a lost commit reply, but still returns the error if that check cannot reach the database (`:170-177`).
  - So if the commit lands and the reply is lost, the graph holds event N while the projection is still at N-1. The next `emit` reuses N (`store_mem.go:525`).
  - Today that second event fails loudly on the unique index. Under this design, if it is queued, the replay finds N, skips the insert, commits the rest and runs the tap. An operator's event is dropped and reported as written.
  - "They already fail cleanly and are not touched" is therefore wrong.
- Recommendation: Compare identity, not only `seq`. Read back `type`, `entityId` and `payload`, or store a random write id on each event. Define what happens on a mismatch. Resolve an ambiguous commit in both side paths before a sequence number can be reused. Add a test for a lost prune reply followed by a queued mutation.

### The list of callers that act outside after a write is incomplete - Severity: Blocker
- Affected scope: §3.2 table and line 75-77; TC-1262
- Finding and rationale: The design makes only `UseMergeConfirm` and `PolicySyncClaim` durable. Other callers also use the error as a gate before an external action:
  - **`SetPRAlerted`**: the table explicitly changes it to success. Both callers say `return // never send an alert that is not recorded first` (`bundles.go:509-510`, `:547-548`), then post a forge comment and a notification.
  - **`SetMergeState` when minting a confirmation**: on error it logs "could not be stored; nothing sent" and returns (`mergewriteback.go:356-360`). Otherwise it sends a one-use link over WhatsApp (`:376`). A crash would leave the person with a link whose hash is not in the graph.
  - **`UpsertFixPR` before a fix**: "The parsed reply is stored before the first write, so a restart never pays for a second agent turn" (`autofixpr.go:353-367`). It then commits files and opens a pull request (`:401-411`).
  - **`UpsertFixPR` before a revision**: "Store, then write" (`prrevision.go:861-866`), followed by a push (`:893`).
  - **Machine API**: `PlanAPICard` and `PlanPolicyCard` (`api_tasks.go:238`, `api_policy.go:281`) would tell an outside client its card was accepted while it exists only in memory.

  A runner turn is also sent after a write whose failure is only logged (`runner.go:163-172`, `store_arcade.go:149`). That gap exists today, but the table should state it.
- Recommendation: Make durable the default: `mutate` returns `errWaiting`, and callers opt in to "accepted, waiting" one by one. Otherwise, list every mutation whose caller then calls a forge, tracker, WhatsApp, the QA tool or an API client, with a decision for each. Extend TC-1262 to all of them.

### An unlisted error at the head stops all persistence indefinitely - Severity: Blocker
- Affected scope: §3.1 (line 41-46), §3.4 (line 96-99), Goal 3
- Finding and rationale: Every `ArcadeError` outside six exception names counts as an outage.
  - A permanent failure with another name, or none, stays at the head for ever. Examples are a permission error, a server-side bug triggered by one record, or a transaction that is always too large.
  - The probe does not detect it, because `/api/v1/ready` still answers (`arcade.go:105-133`).
  - Every later mutation then queues behind it and returns success. The queue has no limit on length or age, and `Result` can hold whole masters.
  - The only signals are a chip and a 503. The natural reaction, a restart, discards everything queued. Today the same error costs one write.
- Recommendation: Separate "could not reach the database" (transport errors) from "the database answered with an unknown error". Give the second a bounded number of attempts while the probe succeeds, then set the entry aside visibly. Bound the queue and return errors when it is full. Log the exception name on each failed head attempt.

## Majors

### Page renders and `/healthz` would wait on the write lock - Severity: Major
- Affected scope: §3.2 (line 50), §3.7
- Finding and rationale: `waiting` and `waitingSince` are guarded by `mu`, and `Waiting()` is called from `newView` and `handleHealth`. `mu` is held across database round trips, up to 60 s for a background write (`store_arcade.go:288-298`). Reads avoid that lock today by design (`store_arcade.go:216-221`). As written, page renders for signed-in users would stall during an outage, which is the v0.40.2 complaint that §4 cites. `/healthz` would hang past its 5 s context, because a mutex ignores it.
- Recommendation: Publish the count and time through atomics or a small separate mutex that is never held during I/O. Test that both calls return while a write is blocked.

### The drain still makes mutations wait for the database - Severity: Major
- Affected scope: Goal 2, §3.4 (line 96-98), §3.5
- Finding and rationale: The drain holds `mu` for the whole of `persistOne`, and no time limit is given for it.
  - Only `Begin` is limited to 5 s. If the line drops after the probe, each statement can hold the lock for 30 s, plus the rollback's 5 s. This can recur on every tick.
  - The reported fault is a router stalling 10-40 s several times an hour, so this is the expected case.
  - `persistRepositoryBatch` and the prune also still call the database during a known outage. They hold both `mu` and the projection's lock (`store_arcade_repository_task.go:108-131`, `conversation.go:438-472`), which blocks reads too.
- Recommendation: Give each drain attempt a short total budget, or replay without holding `mu` and use a separate writer lock for order. Make the two side paths refuse at once while anything waits. Add a test for a line that drops mid-drain.

### The side paths write ahead of the queue - Severity: Major
- Affected scope: Goal 1 ("in order"), §3.2 (line 79-80), "Only the drain removes from `waiting`, so order holds"
- Finding and rationale: If events 10-12 are waiting and the database returns before the next tick, a repository batch or prune can commit event 13 first. A kill at that point leaves a permanent hole. On boot, `load` takes the highest sequence number (`store_arcade.go:2242`), so the hole is never filled or reported. The commit tap also sees events out of order.
- Recommendation: Refuse both paths while `waiting` is not empty, or drain first under the same lock. Add a test.

### A late refusal loses acknowledged changes, and one bad record can take others with it - Severity: Major
- Affected scope: Goal 3, §3.4 (line 98), TC-1260
- Finding and rationale: Goal 3 says a refused write "fails as it does today". For a queued write that is false: the caller already saw success, and the only trace is a log line.
  - Refusals also spread. `writeTasks` writes every changed task of a desk (`store_arcade.go:1208-1221`), and a failed record stays unstaged, so it is written again next time.
  - Because replay reads the floor from the current projection, a bad task created later is pulled into earlier queued entries. Each is refused and removed in turn, with its valid events.
  - `DuplicatedKeyException` is also listed as a refusal. If a timed-out commit lands after the replay's `SELECT`, the entry is dropped as refused and its tap never runs.
- Recommendation: Keep refused entries in a visible list with a count in `/healthz` and a notice to the operator. On a duplicate key during replay, check identity again before dropping. State how a refused floor record is isolated from other entries' events.

### Replaying the floor can write a historical floor - Severity: Major
- Affected scope: §3.2 (line 61-63)
- Finding and rationale: "The replay reads the floor again from the projection" does not say which floor. `floor()` returns `s.view()`, which is the folded past while an operator is scrubbing (`store_mem.go:688-699`). Draining then would write old desk state over current `Workflow` rows. Background `publish` already has this exposure (`store_mem.go:276-287`), but the design extends it to changes made in live mode.
- Recommendation: Specify a read of the live desks that ignores the replay cursor. Test a drain with a replay open.

### `Close` runs while handlers and workers are still writing - Severity: Major
- Affected scope: §3.6
- Finding and rationale: `ListenAndServe` returns as soon as `Shutdown` is called, not when it finishes. `Shutdown` runs in a separate goroutine that nothing waits for (`main.go:755-772`). Requests in flight can therefore change state after the drain, and the process then exits. Runner goroutines are not joined either. The 5 s limit also cannot cover waiting for `mu`, which a statement may hold for 30 s.
- Recommendation: Wait for `Shutdown` to return, stop the background writers, then drain. Define what `mutate` returns after `Close`. Use a lock acquisition that respects the deadline, and check the total against the container's stop grace period.

### The conflict with BR-01, BR-02 and I-6 is not addressed - Severity: Major
- Affected scope: §3.8, §5 item 6
- Finding and rationale: The design discusses only BR-02.
  - **BR-01** says the orchestrator holds no authoritative state and anything cached must be reconstructible (`brd.html:1227`). A queued event is the only copy of an accepted change.
  - **I-6** says the UI never invents state the graph does not have (`brd.html:968`). The page would show such a change as done.
  - **BR-02** says an event never written is a change that never happened (`brd.html:1228`). Success would now be returned for one.

  §3.8 reinterprets a business rule, yet the BRD is not in the change list.
- Recommendation: State the exception to each rule and its limit, have the operator approve it in D-145, and add `pustaka/docs/product/brd.html` to §5. Mark affected results as "waiting to be saved", not only the top bar.

## Nits

### "All other writes are upserts or deletes" is false - Severity: Nit
- Affected scope: §3.4 (line 93)
- Finding and rationale: `writeSnapshot` is an `INSERT` (`store_arcade.go:1509`), and its index is `NOTUNIQUE` (`09-indexes.sql:71`). A lost reply on a write that crosses a snapshot boundary stores the snapshot twice. BR-21 makes that harmless to correctness.
- Recommendation: Skip the snapshot when the events were found, and correct the sentence.

### The `UseMergeConfirm` description does not match the code - Severity: Nit
- Affected scope: §3.2 (line 75-77)
- Finding and rationale: It does not perform a merge. It records an already merged pull request in the task tracker (`mergeconfirm.go:324`). "The used-up link stays used" is also wrong for an accept: the link becomes valid again after 30 s (`mergestore.go:112-121`). `PolicySyncClaim` likewise leaves its card `RUNNING` under a 10-minute lease (`policysync.go:39`, `:174`).
- Recommendation: Describe the real recovery for each: retry after 30 s, and re-claim after the lease.

### One wrong line reference, and unnamed test files - Severity: Nit
- Affected scope: §3.6 (line 109), §5
- Finding and rationale: `ListenAndServe` is at `main.go:769`, not `:764`. §5 names no test file for the seven cases, although every change must name its file.
- Recommendation: Correct the line and name the test files.

## Checked and sound
- The cited locations for `mutate`, `persistBackground`, `persist`, `writeEvent`, `injectSubgraph`, `ArcadeError` and the 30 s client timeout are correct.
- The injection statements are upserts or probed edges, as claimed.
- D-145 and TC-1258 to TC-1264 are free in the files I searched.
- The rejection of undoing the projection is well reasoned.

Counts: B=3 M=7 N=3

# Readiness

## Readiness review: `docs/designs/persist-retry.md` (D-145, v0.105.0)

**Verdict: not ready.** The core approach is sound, but one classification rule can wedge the whole queue, and several decisions are left to the implementer.

**Checked and correct:**
- The cited lines match the code: `store_arcade.go:149, :288, :464, :497, :509, :699, :717, :741, :1467, :1529`, `arcade.go:79, :158`, `autofix.go:310` and `mergestore.go:251`.
- D-145 and TC-1258 are the next free identifiers.
- The list of direct `persist` callers is complete.
- `injectSubgraph` contains only upserts and probed edges, as §3.3 says.

I did not verify the "measured on 26.7.2" claims or the production outage figures.

### An unlisted content error blocks the queue for ever - Severity: Blocker
- Affected scope: §3.1, §3.4; goals 1 and 3
- Finding: `refusedWrite` is a closed list of six exception names, and everything else counts as an outage. That includes any other permanent engine error, and an `ArcadeError` with no exception name, such as a 401, a 403 or a proxy's 4xx.
  - Such an error at the head stops the drain on every tick, and every later mutation then queues behind it while its caller is told it succeeded. The probe keeps answering, so the drain keeps retrying the same head.
  - This breaks goal 3 ("never blocks another"). It is also worse than today: one bad write stops all persistence until a restart, and the restart loses the whole queue.
- Recommendation: Define an escape for a head that keeps failing while the probe answers. For example, after N such attempts with an `ArcadeError`, log it in full, drop it and continue. State N, what `/healthz` says about a dropped change, and how 401/403 are treated. Add a test with an exception name that is not on the list.

### The replay can skip an event that was never stored - Severity: Major
- Affected scope: §3.4 ("a stored event means the lost reply was a success")
- Finding: The replay matches on `seq` alone, but a stored `seq` can belong to a different event.
  - `persistRepositoryBatch` and the prune's `commit` allocate the next seq and advance the projection only after a confirmed commit. If the commit lands and its reply is lost, the projection does not advance. The batch's follow-up check (`store_arcade_repository_task.go`) needs the same database, so it can fail too.
  - The next mutation reuses that seq. Its inline write is refused as a duplicate, or, if it is queued, the replay finds the seq and silently skips the event.
  - This happens in exactly the outage the design targets.
- Recommendation: Read back and compare identity (type, `entityId`, `payload.at`, text) before skipping. Say what happens on a mismatch. Also say how the two untouched transactions resolve an unknown commit result.

### Two transactions bypass the queue and write out of order - Severity: Major
- Affected scope: §3.2, last paragraph; goal 1; TC-1264
- Finding: `persistRepositoryBatch` and the prune's `commit` are "not touched". If the database answers again before the drain has finished, they commit events with a higher seq than those still waiting. A process killed at that moment leaves a hole in the stream. The repository batch is also the claim made before writing to GitHub.
- Recommendation: Decide what both do when `len(waiting) > 0`: refuse with `errWaiting`, or drain first. Add their files to §5 and a test.

### The list of callers that need a durable write is incomplete - Severity: Major
- Affected scope: §3.2 table, last row; §5 items 3 and 4; TC-1262
- Finding: The table names only `UseMergeConfirm` and `PolicySyncClaim` as acting on the outside world after the write.
  - `mergewriteback.go:356` is a third case. It stores the confirmation hash with `SetMergeState(... MergeMinting ...)`, and on an error logs "nothing sent" and returns. On success it sends a WhatsApp link carrying the token.
  - Under this design an outage returns success, so the link goes out with its hash only in memory. A crash leaves the author with a dead link.
  - There are close to 100 `mutate`/`dispatchPersisted` references in `dashboard/`, and the design does not say how the two were chosen.
- Recommendation: Add this `SetMergeState` transition to the durable set. State the selection criterion, and record the result of checking every caller whose success leads to an external call.

### `mutateDurable` changes state it then reports as failed - Severity: Major
- Affected scope: §3.2 ("so the used-up link stays used"); TC-1262
- Finding: The stated reason is wrong for an accept. `confirmStateOf` (`mergestore.go:112-121`) treats an `accepting` row as busy for only 30 s (`confirmBusyFor`). After that the link is valid again until it expires.
  - For `PolicySyncClaim`, each claim during an outage moves one more eligible card to RUNNING and returns an error. Successive passes can therefore strand several cards until their leases expire.
- Recommendation: Say whether `mutateDurable` refuses before running `apply` when something is already waiting. That would limit the damage to the first failure. Correct the sentence about the link, and describe recovery for both callers.

### The drain has no time limit while it holds `mu` - Severity: Major
- Affected scope: §3.4, §3.5; goal 2
- Finding: The probe runs without `mu`, but `persistOne` then runs under it, and no context or budget is given. A stalling router can pass the probe and then hang a statement for 30 s, and a transaction has many statements. Every mutation waits meanwhile, which goal 2 forbids. `mutate` also has no overall budget on the first failure.
- Recommendation: Give the drain's context and budget per item, and say whether it reuses `backgroundPersistBudget` (60 s) or a shorter one. State the longest time a mutation can wait, and test it with a server that answers the probe and stalls a statement.

### The replayed floor can be the past one - Severity: Major
- Affected scope: §3.2 ("the replay reads the floor again from the projection")
- Finding: The method is not named. The obvious one, `s.proj.Snapshot`, returns `floor()`, which uses `view()`. When an operator has parked the replay cursor, `view()` returns the folded past desks (`store_mem.go`). `Replay` is still reachable from `handlers_tasks.go:51`. The drain runs on a timer, so it could write past desks over the live ones, which BR-20 forbids.
- Recommendation: Specify a read of the live desks (`proj.desks`, cloned under its lock) regardless of `replayAtSeq`. Add a test that drains while the cursor is parked.

### Shutdown drains before the last changes arrive - Severity: Major
- Affected scope: §3.6
- Finding: `ListenAndServe` returns as soon as `Shutdown` is called, not when it finishes, and `Shutdown` runs in a separate goroutine with its own 5 s limit. `Close` would therefore run while handlers and background loops are still changing the projection. Changes queued after its single drain are lost although their callers saw success.
  - Shutdown's 5 s and `Close`'s 5 s also add up to Docker's default 10 s stop limit. I found no `stop_grace_period` in the compose files I searched.
  - How `serve()` reaches `Close` through the `Store` type is not stated.
- Recommendation: Specify the order: wait for `Shutdown` to return, then call `Close`. Say what `persist` does after `Close`, name the interface used, and set or justify the grace period.

### `waitingSince` is not defined - Severity: Major
- Affected scope: §3.2, §3.7; TC-1263
- Finding: `/healthz` answers 503 once `since` is over two minutes old. The design does not say whether `since` is when the queue became non-empty, when the current head was queued, or the last successful drain. During a long, progressing drain these give different answers.
- Recommendation: Define when it is set, moved and cleared. Storing an enqueue time per entry and reporting the head's age would settle it.

### Existing tests will fail and are not in the change list - Severity: Major
- Affected scope: §5, §6
- Finding: At least two existing tests contradict the new behaviour.
  - `braintown_test.go:445-452` persists, gets a 500 on commit, then expects a second direct `persist` to succeed. It would now return `errWaiting`.
  - The stalled-database test in `store_arcade_writes_test.go` (call at `:180`) expects `persistBackground` to return an error. It would now return `nil`.
  - §5 lists no test files, and §6 gives no file names, test function names or commands.
  - `NewArcadeStoreFor` also starts a goroutine for every test store, with no `Close` planned for them.
- Recommendation: List the test files to add and change, with the new expectation for each. Name the test functions, the verification commands, and what TC-1264 needs to run. Say how test stores are closed.

### The register changes are not given as paths or content - Severity: Major
- Affected scope: §5 item 6; §3.8
- Finding: Item 6 names registers, not files. Recent releases touched `README.md`, `pustaka/docs/assets/toc.js`, `pustaka/docs/assets/toc/product.js`, `pustaka/docs/changelog.html`, `pustaka/docs/product/qa-test-plan.html`, `deploy/check-workspace.sh` and the QA rule file. A new decision also touches `decision-log.html`. The new totals are not stated.
  - §3.8 changes what BR-02 means in practice, but `brd.html:1228` is not listed and no D-145 wording is given.
  - The header of `store_arcade.go` says every mutation is written "before it is visible as committed". Only the comments at `:268-287` are listed for change.
- Recommendation: List each path with its old and new count. Give the text of D-145 and of the BR-02 note, and include the header comment.

### No phases or exit conditions - Severity: Major
- Affected scope: §5
- Finding: The six items are grouped by file. There is no order, no dependency between them and no checkpoint. Returning success from `mutate` before the drain exists would lose writes silently, so the order matters.
- Recommendation: Split the work into phases, each with a command and expected result. For example: error classification and the `Begin` limit; queue, replay and drain; caller changes and `Inject`; shutdown, health and the chip; registers.

### Not every other write is an upsert or a delete - Severity: Nit
- Affected scope: §3.4
- Finding: `writeSnapshot` (`store_arcade.go:1509`) is a plain `INSERT`, and its index is `NOTUNIQUE` (`09-indexes.sql:71`). Replaying a landed commit that crossed a snapshot rung stores a duplicate row. It looks harmless on load, but the claim is false.
- Recommendation: Skip the snapshot when its event was found, or state that a duplicate is accepted.

### The queue's size limit is not mentioned - Severity: Nit
- Affected scope: §3.2, §4
- Finding: `waiting` has no cap, and the design does not say that this is deliberate.
- Recommendation: State that it is unbounded and why, or give a cap and what happens when it is reached.

### "In order" is not defined for dispatches - Severity: Nit
- Affected scope: §2 goal 1; TC-1258
- Finding: `dispatchPersisted` applies its change before taking `mu`, so two results can be queued in a different order from their seq numbers.
- Recommendation: Say that order means queue order, or sort by first seq. Make TC-1258 assert the chosen meaning.

Counts: B=1 M=11 N=3

# Triage

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| An unlisted error blocks the queue for ever (all four) | Blocker | PROPOSE FIX | §3.4: ten strikes, each proved by a canary write |
| A stored number taken as proof of this event | Blocker, Major | PROPOSE FIX | §3.4 step 1 compares identity; §3.3 never reuses a number of unknown fate |
| The list of callers that act outside is incomplete (all four) | Blocker, Major | PROPOSE FIX | §3.2: the rule and seven methods |
| Durable by default | Blocker (option) | DECLINE | 214 other methods would fail a change that is made and will be written |
| The batch and the prune overtake the queue | Major | PROPOSE FIX | §3.3 |
| `mutateDurable` changes state and reports failure | Major | PROPOSE FIX | refuses before applying when something waits |
| The drain has no limit; goal 2 | Major | PROPOSE FIX | budget per try, goal reworded |
| `Waiting()` takes the write lock | Major | PROPOSE FIX | §3.7 |
| A past floor could be written | Major | PROPOSE FIX | `liveDesks`, for direct writes too |
| A late refusal is a silent loss | Major | PROPOSE FIX | counted in `/healthz`, alerted from outside; stated in §3.4 |
| `Close` before the last handlers; grace period | Major | PROPOSE FIX | §3.6 |
| The chip is not redrawn after a board move | Major | PROPOSE FIX | the slot every mutation refreshes |
| BR-01, BR-02, I-6 | Major | PROPOSE FIX | §3.8; the operator approved the behaviour and its limit on 2026-12-22 |
| `errOutage` could break the boot | Major | PROPOSE FIX | nothing is wrapped |
| Existing tests, register paths, order of work, `waitingSince` | Major | PROPOSE FIX | §5, §3.7 |
| Merged batch alternative; size limit; snapshot; terms; line numbers; `inject` bool | Nit | PROPOSE FIX | |
