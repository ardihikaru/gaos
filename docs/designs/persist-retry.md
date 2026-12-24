# A write that meets an outage is retried, not lost

**Status:** Implemented
**Decision:** D-145
**Release:** v0.105.0

## 1. Problem

`ArcadeStore` applies a mutation to its in-memory projection first and writes it to ArcadeDB second
(`dashboard/store_arcade.go:717` `mutate`, `:288` `persistBackground`, both through `:741` `persist`). When the write
fails, the projection has already moved. `mutate` returns the error, `persistBackground`'s caller logs it (`:149`), and in
both cases nothing writes the mutation's events again: they stay in the process and go with it. Its task, run and desk records are written
again by the next persist, because their fingerprints were not staged; every other record a `Result` carries (pull requests,
defects, contacts, QA cases, `dashboard/store.go:364`) is not, and is lost at the next restart.

The path between a dashboard host and the database can drop. On one production instance on 2026-12-22 a router stalled
for 10 to 40 seconds several times an hour. Between 05:20 and 06:49 UTC the dashboard logged four failed writes. Those four were
empty sweeps (fixed in v0.104.5), so nothing was lost that day; an operator's move at the same moment would have been.

A lost reply is worse than a lost request: the commit landed, the caller is told it failed, and `writeEvent` (`:1467`) is a plain
`INSERT` on a unique `(tenantId, seq)`, so a naive second try would be refused for ever.

While the database is unreachable each write also holds `s.mu` until a request times out (30 s, `dashboard/arcade.go:79`),
so every other mutation waits behind it.

## 2. Goals and non-goals

Goals:
1. A mutation the projection accepted reaches the graph once the database answers again, in queue order, exactly once.
2. While writes wait, a new mutation does not call the database. It can wait behind at most one replay attempt, which starts only
   after the database answered a probe and is limited to 10 s (§3.4).
3. A write the database refuses does not block the ones behind it, and its loss is visible outside the log.
4. `/healthz` and the page say that writes are waiting, and neither waits for the write lock to say it.

Non-goals: surviving a killed process while writes wait (they are in memory; a graceful stop tries once more, §3.6); changing
a schema; the network itself.

Terms: the *projection* is the in-memory `MemStore` that serves reads; the *floor* is its desk list; the *commit tap* is the
callback that tells Brain Town about stored events; the *prune* empties the documents of archived conversations.

## 3. Design

### 3.1 Which failures are which

`arcade.go` gains `classify(err)`, called only by the code of §3.2 and §3.4; no error is wrapped, so `ApplySchema` and `optional` see what they see today.

| Class | What it is | Direct write | Replay |
|---|---|---|---|
| refused | an `*ArcadeError` whose `Exception` contains `DuplicatedKeyException`, `ValidationException`, `SchemaException`, `CommandSQLParsingException`, `CommandParsingException` or `IllegalArgumentException` | returned | set aside (§3.4) |
| broken | a JSON encoding error: it could not even be sent | returned | set aside |
| outage | everything else: network errors, a reply cut short, timeouts, a cancelled request, every other `*ArcadeError` | queued | kept, tried again |

The status code cannot be used: measured on 26.7.2 (2026-12-22), a validation error, an SQL error, an expired transaction and a missing
database all answer 500. An unknown name is an outage because the opposite mistake destroys data; §3.4 stops it from blocking the queue for ever.

### 3.2 The queue

`ArcadeStore` gains `waiting []waitingWrite{r Result; at time.Time; tries, strikes int}`, guarded by `mu`. `persist` becomes: nothing for a zero
Result; if `waiting` is not empty, enqueue and return `errWaiting`; otherwise `writeResult` (today's body of `persist`), and on an outage
enqueue and return `errWaiting`.

`writeResult` writes `s.proj.liveDesks()` instead of `r.Floor.Desks` whenever `r.Floor.Desks` is not nil. `liveDesks` clones the live
desks whatever the replay cursor shows, so a write never stores a past floor. The queue therefore keeps no floor, only the fact that there was one.
Records written on replay can be newer than the event beside them; the events that explain them follow in the same drain.

**Who sees `errWaiting`.** The rule: a caller for which success is permission to act outside GAOS gets the failure; everyone else gets success, because the
change is made and will be written.

| Method | Acts outside with | During an outage |
|---|---|---|
| `UseMergeConfirm` | a comment in the task tracker | fails |
| `SetMergeState` to `MergeMinting` | a WhatsApp link that carries the token | fails |
| `SetPRAlerted` | a comment on the forge and a notification | fails |
| `UpsertFixPR` before a write to the forge (`durably(ctx)`); the calls that record a finished step queue | commits and a pull request | fails |
| `PolicySyncClaim` | a policy push | fails |
| `PlanAPICard`, `AdoptAPICard`, `PlanPolicyCard`, `AskExternal`, `ReportDefects` | "accepted" to another program, which will not send it again (503 `database-away`) | fails |
| `AnswerExternal` | nothing itself, but the inbox worker posts what it finds: `ExternalPending` lists nothing while a write waits | succeeds |
| every other `mutate`, `dispatchPersisted`, `ApplyBundleLinks`, the prune's `record` | nothing, or only after another write above | succeeds |
| `persistBackground` (the runner) | an agent turn | succeeds; the turn was sent before v0.105.0 too, whatever the write did |

The methods that fail use `mutateDurable`: when something already waits it returns `errWaiting` **before** applying, so nothing changes. Only the write that
meets the outage first is applied, queued and reported as failed, as today. What that leaves behind recovers by existing rules: an accepted link is usable again after 30 s
(`mergestore.go:112`), a policy card is claimed again when its lease ends, an API client's repeat finds the card it planned (`created` false), and a fix record that is
still *preparing* is resumed at the next boot, as before. `SetPRAlerted` takes its mark back, so a later poll sends the alert.

`mutate` also returns `errWaiting` before applying once 2,000 writes wait: past that the operator is told instead of memory growing.
Background writes still queue.

### 3.3 The two writers with their own transaction, and the injection

`persistRepositoryBatch` (`store_arcade_repository_task.go:140`) and the prune's `commit` (`store_arcade_blueprint.go:140`) commit first and
change the projection after. Two changes, in both:
- return `errWaiting` before `Begin` while anything waits, so that they cannot write ahead of the queue. The repository batch first tries to drain, because it also records
  an issue that already exists on the forge;
- when the outcome of a commit stays unknown, skip the sequence numbers it used (`proj.seq` advances). Otherwise the next event would reuse a number
  that may be in the graph. The prune first gets the check the batch already has: read back its first event. A skipped number is a gap, and nothing reads the
  stream by position: `load`, `fold` and the bell compare `Seq`. Known limit: if a repository batch landed and neither its reply nor the check came through, a repeat of
  the request adds a second `TaskPlanned` event for the same cards.
Both hold the projection's lock during their transaction, as before, so pages can wait for them.

`Inject` (`store_arcade.go:699`) writes the subgraph inside `apply`, after the projection moved. It now sets the unexported `Result.inject`, and `writeResult`
calls `injectSubgraph(ctx, *r.Master)` before its own transaction. Every statement there is an upsert or a probed edge, so a repeat is safe.

### 3.4 Replaying

`retryWaiting(ctx)` is started by `serve()` and ticks every 5 s. When something waits it calls `Arcade.Probe` (3 s limit) without `mu`; if that
answers, it drains: take `mu`, try the head, release `mu`, and go on until the queue is empty or a try fails.

One try has a budget of 10 s times the number of tries so far plus one, at most 60 s (a large injection needs more than 10 s):
1. `writeResult`. On success remove the head.
2. On *refused* or *broken*, ask whether it had landed already: read the event under the first `seq` and compare `type`, `entityId`, `payload.text` and
   `payload.at`. Equal means an earlier reply was lost, and since a transaction is atomic the whole Result is stored: run the commit tap, remove the head.
   Otherwise set the head aside. The unique index on `(tenantId, seq)` is what refuses the second copy; an `INSERT` of an event comes first, so a snapshot is not doubled either.
3. On an outage keep it. If the server answered (an `*ArcadeError`, not from `begin`, not an expired or conflicting transaction), run a **canary**: one small transaction that
   updates `updatedAt` of one `Agent` row. A canary that commits one row proves that the database takes writes and this one is the problem: a strike. Ten strikes set the head aside.
   A full disk or a lost permission fails the canary too. **A dropped line or a timeout never counts**: a long transaction can meet every cut that the short canary misses, and the
   test of TC-1266 lost a valid write to that rule before it was changed. The price is that a write which always times out holds the queue until someone acts on the alert.

A commit that fails may have landed, so `writeResult` then forgets the fingerprints (`written`) of the records in it. Otherwise a card that went back to its old value meanwhile would be skipped and the graph would keep the other one.

**A backlog (D-164, v0.123.1).** From its second try on, a head that carries a floor first calls `writeBacklog`: the changed desks, cards, packets, documents
and runs, in transactions of at most 25 packets, runs and documents or about 1 MiB. Each one that commits stays stored, so a backlog of any size shrinks with every try. Before that, all
of them went into the head's own transaction, which past some size could never finish.

**Set aside** means: removed, logged with its event types, entities and texts, and counted in `rejectedChanges`. Its desk, task and run records are not staged
and are written by the next persist; its events and other records are lost at the next restart. `persistBackground` counts a refusal the same way.
A desk or task record that is itself refused is in every write until it changes, as today, and each of those writes is refused and counted.

### 3.5 Shorter first wait

`Arcade.Begin` gets a 5 s limit of its own: it carries no data and answers in one round trip. Other statements keep 30 s.

### 3.6 Stopping

`ListenAndServe` returns when `Shutdown` starts, not when it ends. `serve()` now waits for the `Shutdown` goroutine (5 s limit, as today), then calls
`(*ArcadeStore).Close(ctx)` with 8 s: it takes `mu` by `TryLock` until the deadline, drains once without a probe, and logs how many writes remain.
Both stacks set `stop_grace_period: 20s`; Docker's default of 10 s is shorter than the sum. Runner goroutines are not waited for, as today;
boot reconciliation covers them.

### 3.7 Saying so

A separate mutex, never held during I/O, guards the published state: count, the time the current head was enqueued, and the set-aside count.
`(*ArcadeStore).Waiting()` reads it, through a small interface, not `Store` (a `MemStore` never waits).
- `/healthz` adds `waitingWrites` and `rejectedChanges`, and answers 503 with `ok:false` when the head is older than two minutes. The outage alert outside GAOS
  (Brain Town's `deploy/monitor/`) reads these fields and tells the operator.
- The back office shows a chip in the head, in the slot of the "needs you" chip, which every mutation response and `GET /ui/needs` already refresh:
  "Saving is delayed", which asks for `GET /ui/needs` again every 10 s until it is gone, titled "The database is not answering. Changes are kept in memory and saved when it answers."
- The toast of a mutation made while writes wait ends with "(not saved yet)".

### 3.8 The business rules

The graph itself still obeys BR-02: a transaction carries the event and the change or neither. While writes wait, three rules have an exception, recorded in D-145 and beside BR-02
in the BRD: BR-01 and BR-02, because the only copy of an accepted change is in this process; I-6, because the page shows it. The exception ends when the queue
drains, is shown on the page, and is preferred to today's behaviour, where the projection is ahead until a restart and nobody is told.

## 4. Alternatives rejected

- **Undo the projection on failure.** There is no inverse for a transition, and a lost reply would undo a change that landed.
- **Retry inside `persist`.** It holds `mu` for the whole outage: the board freezes, as before v0.40.2.
- **One merged batch with a "stored up to seq" mark** instead of a list. One refused record would hold everything.
- **Fail every mutation while the database is away.** Honest, but the first one has already changed the projection, and sweeps and runners cannot be told.
- **Put the queue on disk.** `Result` needs its own format and migration. It would cover only a kill that coincides with an outage.

## 5. Changes, in order

1. `dashboard/arcade.go`: `classify`, the limit in `Begin`. Check: `go test -run 'Arcade' ./...`.
2. `dashboard/store_arcade_retry.go` (new): the queue, the drain, `mutateDurable`, `Close`, `Waiting`. `dashboard/store_arcade.go`: `persist`, `writeResult`,
   `mutate`, `persistBackground`, `Inject`, and the comments of the file header and of `persistBackground`. `dashboard/store.go`: `Result.inject`. `dashboard/store_mem.go`: `liveDesks`.
3. The callers of §3.2 and §3.3: `store_arcade.go`, `mergestore.go`, `store_arcade_blueprint.go`, `store_arcade_repository_task.go`.
4. `dashboard/main.go`, `view.go`, `templates/chrome.html`, `static/app.css`, `deploy/stacks/compose.{dev,prod}.yaml`.
5. Tests: `dashboard/store_arcade_retry_test.go` (new). Changed: `store_arcade_writes_test.go` and `braintown_test.go`, where a second direct `persist` after a failed commit now
   happens through a drain, and a stalled background write returns nil and waits.
6. Registers: `decision-log.html` (D-145), `brd.html` (the note beside BR-02), `environments.html` (the new 503), `qa-test-plan.html`, `changelog.html`, and the counts and version
   where the last release changed them.

## 6. Tests

TC-1258 to TC-1270, in `dashboard/store_arcade_retry_test.go`; the QA register lists them. Each was seen to fail with its part of the change taken out. TC-1266 runs against
a real ArcadeDB behind a proxy that cuts the line at random, and skips without a database.

## 7. Rollback

Deploy the previous tag. No schema or stored format changes. A rollback while writes wait goes through the graceful stop of §3.6.
