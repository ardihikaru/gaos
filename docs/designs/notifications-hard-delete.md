# Clearing notifications deletes them from the database

Status: **Approved** on 2026-12-25, revision 3 (the statement of §4; revision 2 was reviewed), after five reviews (`reviews/notifications-hard-delete-triage-1.md`). The operator ordered the hard delete and asked for the work to go on without a further permission · Target: v0.132.0
Numbers claimed: D-175, TC-1524 and TC-1525.
Paths are under `dashboard/` unless they say otherwise; lines are `main` at 1b85c7d.
Security lens: applies (a back-office action that destroys stored records).

**Terms**

- **Notice**: one `NoticeRaised` event, a line shown on `/notifications` and counted by the bell (D-128).
- **Clear**: the action of the page's **Clean up…** dialog (D-173, `bell_clear.go`). Today it writes one `NoticesCleared` event with a range (`NoticeClear`: `From`, `Until`, `Upto`, `Count`); the page skips the notices in it, and their events stay.
- **Seq**: an event's number, unique per tenant (`schema/09-indexes.sql:69`).
- **BR-04** (`pustaka/docs/product/brd.html:1233`): the event stream is append-only and never updated.

## 1. The problem

The operator asked on 2026-12-24/25 for notifications to be deleted. D-173 hid them, because of BR-04, and told the operator so. The operator ruled on 2026-12-25: "it will be REALLY to hard delete. I just clean it up." So BR-04 gets one exception, and notices already cleared go too.

## 2. What changes for the operator

The dialog, its three choices, the count and its check, and who may use it stay. The words change, since the act does:

| Place | Now | New |
|---|---|---|
| Count line | "134 of 210 notifications will be cleared." | "… will be deleted." |
| Button | "Clear 134 notifications" | "Delete 134 notifications" |
| Note | "… Product notifications stay on their product's Timeline; AI manager ones do not." | The dialog says they leave the database and the Timeline, and which changes stay on record. |
| Toast | "Cleared 134 notifications." | "Deleted 134 notifications." |
| Page | "Last cleared … by ardi: 134 notifications." | "Last clean-up … by ardi: 134 notifications deleted." |
| Empty page | "They were cleared." | "They were deleted." |

## 3. BR-04, amended

"The event stream is append-only and never updated. It is the only type whose retention policy differs from everything else. One exception: a person's clean-up of the Notifications page deletes the notices it names, and the clean-up itself stays as an event (D-175)."

**What stays stored, off the page** (`noticeHoldsLogs`, `bell_clear.go`):

- *(Until v0.134.0. The operator then ruled that these go too, D-177.)* A change of the AI switch (`aimswitch.go:182`), of an AI profile (`aiprofiles.go:532`) or of a policy proposal (`policyproposals.go:174`). The notice is the only event of that change (BR-02), and every account that may write can clean up, so a delete would let a person erase the trace of their own change.
- A notice that carries a desk's log lines. The fold appends them (`fold.go:465`), and a stored snapshot may hold them, so without the notice a replay from a snapshot and one from genesis would differ (BR-21). `emit` (`store_mem.go`) gives a notice no log lines any more, so only old ones do.

## 4. How it works

**One rule.** D-173's index stays the only judge of what is cleared. A purge then deletes every cleared notice that is no record (`purgeNoticesLocked`). The clean-up runs it, and so does the boot; so what an older version only hid goes at the first start.

**Memory.** The stream becomes a new slice, and the indexes, which hold positions, are built again. Numbers are never used twice: the clean-up's own event has a higher one and stays.

**Read marks.** The highest notice seq is kept as a running maximum over the notices and the `Upto` of **every** clear (`noticeTop`, `timing.go`), and a new clear is capped by it. So a second clear that reaches less far does not move it back.

**Database.** `Result.NoticeDeletes` holds the seqs. `writeResult` runs, in the transaction of the `NoticesCleared` event:

```sql
DELETE FROM Event WHERE tenantId = :t AND type = 'NoticeRaised' AND seq IN :s
```

Revision 3 (v0.133.1): v0.133.0 sent ranges, and ArcadeDB 26.7.2 refuses a range on `seq` in a transaction that has already changed that index ("Long cannot be cast to Integer"). Nothing was deleted and nothing was lost; the next start deletes them.

**Outage.** The clean-up is `mutateDurable`: while a write waits it is refused and changes nothing. When its own write is the first to meet the outage, the person gets the error sentence, the page is already clean, and the write waits as any other. If the process stops before it is stored, the notices are back.

**Boot.** `NewArcadeStoreFor` calls `purgeCleared` right after `markLoaded`, for at most 60 s, before anything is served. It logs `deleted N cleared notification(s), events A to B`. When the database refuses, it logs that, starts anyway, lists none of them, and tries again at the next start.

**Lost on purpose.** The guard against repeating a dropped-work line and its daily cap read the notices (`aimswitch.go:206`), so after a clean-up the same line can be raised again, up to the cap. A replay to a deleted notice answers "not found". Database files do not shrink, and an older backup still holds the notices.

**Who may.** Unchanged: any account that may write (D-173, OQ-37). The deploy that brings this takes a database backup first where the operator has one.

## 5. Tests

TC-1524 (memory), TC-1525 (the statements, an outage, the boot, a refusal). TC-1517 and TC-1518 are amended. TC-125 counts the rows of a real ArcadeDB after a clean-up and after a restart: `./deploy/schema/scratch.sh up`, then `go test -run Conformance`; it must run, not skip, before a release that changes the delete.

## 6. Rollback

v0.131.0 reads such a stream. A browser's read mark may then go stale once. Deleted notices do not come back.

## 7. Alternatives

- **Empty the text and keep the row.** Then the event is updated, which BR-04 forbids too, and the rows stay. The operator asked for a hard delete. Rejected.
- **Delete by a background job, later.** The page would say "deleted" long before it is true. Rejected.
- **Give the three kept kinds an event type of their own.** Cleaner, but the old ones would still need this rule. Not now.
- **Only an admin may clean up.** Safer now that it is final, but it takes a right away that D-173 gave. Left to the operator with OQ-37.
- **Leave what was cleared before.** The operator had just cleaned up and said it must be a hard delete. Rejected.

## 8. Non-goals

Deleting any other event type, automatic retention, deleting from backups.
