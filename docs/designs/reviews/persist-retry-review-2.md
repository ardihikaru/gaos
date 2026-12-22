# persist-retry: goldfish review, round 2

The critic lens on the revised design, 2026-12-22, read against the code before the change. Report as returned.

**Verdict:** not safe to act on yet. Two Blockers: one loses data silently, one lets an outside action happen on an unrecorded write. All code citations are to git HEAD.

### A landed commit leaves stale fingerprints, so a later change is silently skipped - Severity: Blocker
- Affected scope: §3.4 step 1; §3.2
- Finding and rationale: `writeResult` skips a record when `s.written[key]` matches (`store_arcade.go` `unchanged`, `writeTasks`). `commitStage` runs only after an acknowledged commit.
  1. The graph holds task value P, and `written` = P.
  2. A write commits value A, but its reply is lost.
  3. While it waits, the card returns to P (a label or rank changed back).
  4. Step 1 finds the event and removes the head. `written` is still P.
  5. The next write sees P = P and skips the record. The graph keeps A.

  A restart then loads A, because tasks load from rows. This breaks goal 1. "The whole Result is stored" is true but not sufficient.
- Recommendation: When a commit's outcome is unknown, delete every staged key from `written` before enqueueing. Add this return-to-P case to TC-1259.

### §3.2 misses `AnswerExternal`, which leads to an outside POST - Severity: Blocker
- Affected scope: §3.2 table, "every other `mutate`"
- Finding and rationale: `AnswerExternal` changes the projection. `inboxWorker.RunOnce` reads `ExternalPending` from that projection and POSTs the answer to the QA tool, on a kick or a 10 s tick. Under this design the answer succeeds while queued, so the tool is told before anything is stored. If the process is killed, the question reopens and a different answer can be sent. The worker's header says delivery is durable "because its state is events".

  Three more methods meet the table's own "accepted to another program" test:
  - `AskExternal` (`api_inbox.go:190`)
  - `ReportDefects` (`defects.go:806`)
  - `AdoptAPICard` (`api_tasks.go:202`)
- Recommendation: Make all four durable. Also make `ExternalPending` delivery skip answers whose event is still queued, because the first write to meet the outage is applied anyway. Derive the table from call sites and state the audit.

### `SetPRAlerted`: the first failure permanently suppresses the alert - Severity: Major
- Affected scope: §3.2, "recovers by existing rules"
- Finding and rationale: The first write is applied, queued and reported as failed, so the caller returns without commenting (`bundles.go:509`, `:547`). `Alerted` is already set, so later polls skip the row. Today a restart clears it; now the drain stores it for good. The recovery sentence omits this method and `UpsertFixPR`, whose `preparing` records resume only at boot (`main.go:663`).
- Recommendation: State recovery for every failing row. Undo the alert mark on failure, or send the alert after the drain.

### Refusing writes that record a finished outside action - Severity: Major
- Affected scope: §3.2 `UpsertFixPR`; §3.3 repository batch
- Finding and rationale: `changeRepositoryEntry` records the claim, then the created issue (`handlers_repository_task.go:185`, `:192`). Any unrelated queued write now makes the second call return `errWaiting`. The issue exists, but the entry stays `claimed` until someone reconciles it by hand. `UpsertFixPR` likewise serves as both permission and record: `closeRecord` (`autofixpr.go:242`) and `ReviseDone` (`prrevision.go:1016`). Refusing `ReviseDone` makes the 5-minute sweep repeat closing writes, including the cap notification.
- Recommendation: Split by intent: claims fail, outcomes queue. Let the batch outcome wait for a drain or be queued.

### An unknown batch commit can be recorded twice - Severity: Major
- Affected scope: §3.3
- Finding and rationale: If the insert landed but the read-back also failed, skipping the number leaves the projection without the batch. A retry with the same key produces the same batch and card IDs, upserts them, and inserts a second `TaskPlanned` event.
- Recommendation: Remember unknown batches and check the stored receipt before the next insert or change.

### A head that always times out blocks the queue for ever - Severity: Major
- Affected scope: §3.1, §3.4 step 4
- Finding and rationale: Strikes require an `*ArcadeError`. A write that exceeds 60 s, or a statement that exceeds the 30 s client limit, is a network or context error and never earns one. At 2,000 waiting, every mutation is refused. This contradicts goal 3 and §3.1. Conversely, strikes are not stated to be consecutive, so expired transactions on a flapping line can discard a valid write.
- Recommendation: Define behaviour for repeated timeouts with a passing canary. Exclude expired-transaction and conflict errors from strikes.

### Pages can still block during a batch write - Severity: Major
- Affected scope: goal 4, §3.7, TC-1261
- Finding and rationale: `insertRepositoryBatch` and `changeRepositoryEntry` hold the projection's `m.mu` across database I/O. Page reads need that lock, so a separate status mutex does not help.
- Recommendation: Release `m.mu` during I/O, or state the exception and its bound.

Solid: refusing by exception name, re-checking after a duplicate key, and `liveDesks` against a parked replay cursor.

Counts: B=2 M=5 N=0

# Triage

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| Stale fingerprints after a lost reply | Blocker | PROPOSE FIX | a failed commit forgets them; TC-1267 |
| `AnswerExternal`, `AskExternal`, `ReportDefects`, `AdoptAPICard` | Blocker | PROPOSE FIX | three are durable; answers are delivered only once stored; TC-1269 |
| `SetPRAlerted` suppresses the alert | Major | PROPOSE FIX | the mark is taken back; TC-1268 |
| Writes that record a finished action are refused | Major | PROPOSE FIX | `UpsertFixPR` is durable only where the caller asks; the batch drains first |
| An unknown batch commit can be recorded twice | Major | DECLINE | needs the commit reply and the check lost together; the cards are not doubled; stated in §3.3 |
| A head that always times out | Major | DECLINE | the canary cannot tell it from a bad line (TC-1266 lost a valid write that way); the alert after two minutes covers it. Expired and conflicting transactions earn no strike |
| Pages block during a batch write | Major | DECLINE | as before this change; stated in §3.3 |
