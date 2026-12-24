# Clean up the Notifications page

Status: **Approved** on 2026-12-25, revision 2, after five reviews (`reviews/notifications-cleanup-triage-1.md`). The operator had asked for the work to go on without a further permission · Target: v0.130.0
Numbers claimed: D-173, TC-1516 to TC-1521. Taken again at the last rebase (D-172, v0.129.0 and TC-1511 to TC-1515 went to another change).
Paths are under `dashboard/` unless they say otherwise; lines are `main` at 6afc3a4.
Security lens: applies (new back-office routes, one of which changes what every account sees).

**Terms**

- **Notice**: one `NoticeRaised` event (D-128), a line the notifier was asked to deliver. The Notifications page (`/notifications`) lists the newest 200 (`bell_view.go:16`).
- **Bell**: the icon in the back-office bar that counts notices newer than this browser's **read mark**, a cookie `<epoch>.<seq>` (`bell_view.go:32`).
- **Seq**: an event's number on the one append-only stream. A higher seq is a later event.
- **Clear**: what this change adds. A cleared notice is not listed and not counted, for every account, for good.
- **Page zone**: the time zone all pages print in, Asia/Jakarta by default (`pagetime.go:26`).

## 1. The problem

Nothing ever leaves the Notifications page. The operator asked (2026-12-25) for a way to clean it up: a popup on a click, which by default removes notifications older than 10 days, and where a person can choose otherwise, in their words "clear it all, or add date since when".

## 2. What "delete" means here

The event stream is append-only and never updated (BR-04, `pustaka/docs/product/brd.html:1233`), and the folds and the restart read it from the start (`store_arcade.go:2311`). So a clear does not remove rows. It appends one event, `NoticesCleared`, that says which notices no longer count, and every reader of the page and the bell obeys it. The notices remain on each product's Timeline, as the page already says of notices beyond the newest 200 (`templates/bell.html`). The popup says so. A notice of the deployment itself (the AI switch, an AI profile; subject `aiNoticeSubject`, `aimswitch.go:99`) has no product Timeline: after a clear only the event log holds it.

A notice of a dropped review also carries **Review now** (D-143, `bell_view.go:226`). It goes with the notice; the same button stays on the Pull requests page. If an older notice of the same pull request stays (after a clear "Since"), the button moves to it, as it does today for the newest one listed.

This frees no database space. The changelog and the decision say so.

## 3. What the operator sees

**The button.** `Clean up…` (id `noticesClearBtn`) at the right of the page's header, while there is at least one notice. A read-only account (`auth.go:407`) does not see it.

**The popup.** A dialog named "Clean up notifications" with one question, "Which notifications?", and three choices:

| Choice | Controls | Clears |
|---|---|---|
| **Older than** `10` **days** (chosen at open) | a number, 1 to 3650 | notices raised before now minus N × 24 hours |
| **By date** | `Before` or `Since`, and a date (at open: `Before`, and today minus 10 days) | Before: raised before 00:00 of that day in the page zone. Since: raised at or after it |
| **Everything** | none | all |

Using a control chooses its row. Under the choices, one line says what will happen, read again from the server on each change: "134 of 210 notifications will be cleared. 76 stay." With no match: "No notification matches." With bad input: the reason ("Enter a number of days from 1 to 3650.", "Choose a date from 2000-01-01 to today."). When the count cannot be read: "The count could not be read. Change a value to try again." The total is the notices still listed up to `upto`.

Then a quiet note: "This is for everyone and cannot be undone. Product notifications stay on their product's Timeline; AI manager ones do not."

The footer has `Cancel` and the action, whose label carries the count: "Clear 134 notifications" ("Clear 1 notification"). It is disabled when the count is 0 or the input is bad, and from each change until the new count has arrived, so nobody clears a set whose size they did not see. The count on the button is the confirmation; there is no second dialog. The server enforces it: the form posts the count it showed, `expect`, and when another number matches by then (a notice crossed the 10-day line, or somebody else cleared) nothing is cleared, the answer is 409 with the new count in the dialog, and the toast says "The list changed. Check the new number."

**After it.** The dialog closes, the page and the bell are drawn again, and the toast says "Cleared 134 notifications." Above the list, and on the empty page, one line says who did it last: "Last cleared 2026-12-25T10:00:00+07:00 by ardi: 134 notifications." An empty page where a notice once existed (the highest seq is above 0) says "No notifications." and "They were cleared. New ones appear here."; the present first-use text stays for an instance that never had a notice. A refusal keeps the dialog open and the toast says why.

A notice that arrives while the dialog is open is not cleared: the form carries the newest seq at open, `upto`, and "Everything" means everything up to it. It protects a page from a race; it is not a permission.

**Keyboard and motion.** The dialog uses the shared modal (`.modal-back.modal-anim`, `static/app.js:169`): Tab stays inside, Esc and Cancel close it, focus returns to the button, or to the page's title when the button is gone; opened by a key it appears without motion. No new animation. Both themes use existing variables. Below 520 px the footer buttons and the date controls wrap.

## 4. How it works

### 4.1 The event

`NoticesCleared` joins the closed catalog (BR-05). `EventPayload` gets `Cleared *NoticeClear`, set by this event and nothing else, and copied in `Clone`:

```go
type NoticeClear struct {
	From, Until int64 // unix seconds: From <= At < Until; 0 is no bound
	Upto        int   // only notices with Seq <= Upto
	Count       int   // how many it cleared, for the reader
}
```

`Actor` holds the account's alias (`actorAlias`), never its address, and fills the `Event.actor` column. `DeskID` is the new constant `noticeSubject = "notifications"`: the event belongs to no product, as the AI switch's own notice uses `aiNoticeSubject` (`aimswitch.go:99`). The text is "Notifications cleared: 134", without the account; the page shows who. The kind is `KindInfo`. The floor's fold names the type in the no-op case (`fold.go:440`). `sseName` maps it to `notice` (`broker.go:54`), so other open pages and bells refresh. The Brain Town tap admits three types only, so nothing leaves the instance.

### 4.2 The store

- `extendIndexLocked` (`timing.go:452`) keeps `noticeIdx` as it is, because `aiDropLocked` (`aimswitch.go:214`) reads it to avoid repeating a line and to keep the daily cap: a clear must not make GAOS raise a dropped line again. A second index, `noticeLive`, gets the same positions, and a `NoticesCleared` removes from it every position whose notice matches. It is rebuilt from the stream at boot, with no other storage.
- `Notices` and the count of `NoticesAfter` read `noticeLive`. The *highest seq* of `NoticesAfter` still comes from `noticeIdx`: if it fell after a clear, a browser's read mark would be past it, count as stale (`bell_view.go:56`), and read notices would turn unread.
- `CountNotices(ctx, NoticeClear) (match, total int, err error)` for the popup. Both count only listed notices with `Seq <= Upto`.
- `LastNoticeClear(ctx) (NoticeCleared, bool, error)`: when, by whom and how many, from the newest `NoticesCleared`.
- `ClearNotices(ctx, NoticeClear, actor string) (Result, error)`: `Count` is what the person saw. Under the lock it caps `Upto` at the highest notice seq and counts; another count, or 0, is `errNoticesChanged` and emits nothing; otherwise it emits one event and answers the toast. `ArcadeStore` wraps it in `mutate`; `readOnly` (a replay) refuses it as it does `RaiseNotice` (`store.go:623`).

### 4.3 The routes

| Route | Answer |
|---|---|
| `GET /ui/notices/clear` | the dialog, open, with the default choice and its count |
| `GET /ui/notices/clear/count` | the count line for the form's values; 200 for bad input too, with the reason as the line |
| `POST /ui/notices/clear` | clears; the page, the bell and the toast. 422 for bad input, 409 with the new count line when `expect` does not match |

All need a session (`requireBO`). The POST goes through the origin check, and the gate refuses a read-only account with 403 (`auth.go:687`), because the pattern is not in `readOnlyMayPost`. Any other account may clear (roles are open, OQ-37): the page is shared, the event stays, and the page names who did it. The body is limited to 8 KB.

`parseNoticeClear(form, now) (NoticeClear, error)` is the only reader of the fields, for the count and the POST: `mode` = `older` | `date` | `all`, `days`, `side` = `before` | `since`, `date` = `YYYY-MM-DD` from 2000-01-01 to today in the page zone (so no valid date is the 0 that means no bound), `upto` a positive number, and for the POST `expect`, a positive number. Anything else is refused. The code is in a new `bell_clear.go`.

### 4.4 The page

Template `notices-clear-modal` in `templates/bell.html`, included hidden in `page.html` beside the other dialogs. The button has `data-sheet-open="ui/notices/clear"`, which `openTiming` in `static/app.js` already serves; the dialog's id `clearNoticesModal` joins the two lists there that open a swapped dialog and return the focus. Each request has its own element, because htmx binds every verb of an element to all its triggers:

- The form, id `noticesClearForm`, has `hx-post` and the default submit trigger, so Enter submits only through the enabled button.
- A child, id `ncCount`, has the `hx-get`, `hx-include="closest form"`, `hx-trigger="input from:closest form delay:200ms"` and its own `hx-sync="this:replace"`. No `change` trigger: it fires when a field loses focus, which is the moment the button is pressed.
- The count's answer is the element `ncLine`, out of band, with `data-n`, `data-label` and the hidden field `expect`. The button itself is never replaced; `app.js` sets its label and state from the line.

`app.js` also disables the button on `input`, chooses the row whose control was used, writes the failed-count sentence on a 5xx or no answer, and closes the dialog on a 2xx of `noticesClearForm` only.

Added while building: only the chosen row's controls are Tab stops, so Tab on the way to the buttons does not change the choice; a clear that got no answer keeps the dialog open and says so; a 401 closes it and puts the focus on the sign-in.

## 5. Order of work and tests

After each step `cd dashboard && go vet ./... && go test ./...` passes.

| Step | Closed by |
|---|---|
| 1. Event, payload, index, store methods | TC-1516 to TC-1518, the conformance suite |
| 2. Routes, the parser and the templates | TC-1519 to TC-1521 |
| 3. JS and CSS | the browser check |
| 4. Registers and docs | `cd pustaka && go run . check ./docs`, `./deploy/check-workspace.sh`, `./deploy/check-stacks.sh` |

| TC | `func` | Asserts |
|---|---|---|
| TC-1516 | `TestClearNoticesByRange` | older, before, since, all; the bound itself; newer than `Upto` stays; another count than expected, or none, writes no event; the actor is an alias |
| TC-1517 | `TestAClearSurvivesARestart` | the list, the count and the highest seq are the same after a reload; the stream still holds every `NoticeRaised` |
| TC-1518 | `TestAClearKeepsTheReadMarkAndTheDropGuard` | after a clear of the newest notices the read ones stay read; a dropped line is not raised again |
| TC-1519 | `TestTheClearFormIsParsed` | each mode in the page zone; each bad value refused with its sentence |
| TC-1520 | `TestClearNoticesOverHTTP` | 200 with page, bell and toast; 422 on bad input and 409 on another count write nothing; an oversized body is refused; read-only 403; signed out 401 |
| TC-1521 | `TestTheCleanUpDialog` | the button is there with notices, absent without and for a read-only account; the dialog opens with 10 days and the count; the count route at 0 and at bad input; the form has no `hx-get` and the counter no `hx-post`; both empty pages; the last-cleared line |

`storeContract` gets a clear beside its notice case, so both stores are covered (TC-124, TC-125). `TestEveryRouteIsClassified` gets the two GET routes, `events_test.go` the type and a `ClearNotices` in `drive`, `caseReadOnlyHandleRefusesEveryMutation` a row.

**Browser check**, on a local instance:

| Action | Expected |
|---|---|
| Open with a click, then with Enter; Esc | it opens with "Older than" chosen and the count; Esc closes it and the button has the focus |
| Change days from 10 to 1 and press the button at once | the button is disabled, no POST in the network log; then the new count |
| Type in the date | its row is chosen |
| Stop the server, change a value | the failed-count sentence, button disabled |
| Clear | dialog closes, toast, list and bell drawn again, the last-cleared line |
| Both themes; 375 px wide | nothing overflows or is cut |

## 6. Files

`dashboard/`: `bell_clear.go` and `bell_clear_test.go` (new), `bell.go`, `bell_view.go`, `events.go`, `model.go`, `fold.go`, `timing.go`, `broker.go`, `store.go`, `store_mem.go`, `store_arcade.go`, `view.go`, `main.go`, `templates/bell.html`, `templates/page.html`, `static/app.js`, `static/app.css`, and the tests `auth_test.go`, `events_test.go`, `store_conformance_test.go`.
Docs: `artifacts/v1/gaos-arcadedb-model.html` and `pustaka/docs/architecture/graph.html` (the event), `integrations/pr-agents.html#notifications-page`, D-173 in `decision-log.html` amending D-128; the rows and counts in `qa-test-plan.html`, `assets/toc/product.js`, `README.md`, `.claude/rules/qa-test-plan.md`, `deploy/check-workspace.sh`; `landing-page/index.html` (69 event types); `changelog.html` and `product.semver` in `assets/toc.js`. Targets: 1,506 + 6 = 1,512 cases, 1,326 + 6 = 1,332 Go tests, 171 + 1 = 172 decisions.
No schema statement changes: the payload is a map (`schema/07-events.sql`).

**Accepted risks.** A clear is for every account and final; any account that may write can do it; AI manager notices then exist only in the event log.

**Rollback.** An older build does not know the type: its fold ignores unknown names (`fold.go`, `default`), so cleared notices show again and nothing breaks.

## 7. Alternatives

- **Delete the rows.** Breaks BR-04, leaves holes in the seq that the restart and the replay rely on, and would also empty the Timeline. Rejected.
- **Clear per browser, by a cookie, as the read mark.** Each person would have to repeat it on each device, and a date range does not fit a mark. Rejected.
- **An automatic retention of 10 days.** Not asked for, and it hides lines nobody has read. It can come later on the same event. Rejected.
- **Undo.** It needs a second event type and a list of past clears. The count before the click prevents the mistake it would repair. Rejected.
- **Count in the browser from the listed rows.** The page holds 200 rows at most, so the number would be wrong. Rejected.

- **One cut-off seq instead of a range.** Simpler, but "Since" is not a prefix, and the operator asked for it. Rejected.

## 8. Non-goals

A filter by product or kind, selecting single notices, freeing database space, and clearing the Timeline.
