# A card's timeline shows where the AI turn is, live

Status: **Approved** by the operator on 2026-12-23, revision 3 (2026-12-23), after rounds 1 and 2 (`reviews/card-live-timeline-triage-1.md`, `-triage-2.md`). Line references: `main` at v0.112.1 (ba3a200).
Security lens: applies (one new back-office route).
Numbers claimed: D-153, TC-1354 to TC-1359, v0.113.0. They are taken again at the last rebase.

**Terms**

- **Card**: one task on a product's board. **Working** is the column of the statuses `DISPATCHED` and `RUNNING` (`dashboard/board.go:168`).
- **Attempt** or **run**: one time an AI worked on a card, stored as a `TaskRunRecord` (`dashboard/model.go`). Its statuses are `STARTED`, `RUNNING`, `EXITED`, `TIMEOUT`, `ORPHANED`, `KILLED` (`model.go:1054-1059`).
- **ai-manager**: the gateway that runs every AI turn. GAOS sends a turn with a request id, gets 202 at once, and asks `GET /v1/requests/{id}/result` until the reply is there (`dashboard/adapter_aimanager.go:399`).
- **Step** of a fallback chain: when one AI provider is unavailable, the same attempt is sent to the next one under the request id plus `.s1`, `.s2` (`stepRequestID`, `adapter_aimanager.go:550`).
- **Timing sheet**: the dialog a card's lead-time chip (⏱) opens, `GET /ui/timing/{id}/{taskId}` (D-081, `docs/designs/card-timing.md`; template `timing-modal`, `dashboard/templates/needs.html:162`).

## 1. The problem

The operator asked for a timeline on every card, opened by an `i` icon, that also says what ai-manager is doing with the task. Today:

1. **The timeline exists and is hard to find.** The chip that opens the timing sheet looks like a label.
2. **The sheet is a snapshot.** It does not change while the AI works (`needs.html:158-161`).
3. **It cannot tell waiting from working.** Both are `RUNNING` in GAOS. ai-manager knows the difference, and says so in the body of every "not finished yet" (202) reply:
   `{"status":"pending|processing","created_at":…,"started_at":…}`. `Result` throws that body away (`dashboard/aimanager.go:257`).

ai-manager's contract, read in its source (`apps/ai-manager/internal/server/handlers_requests.go` of the workspace repository, not checkable from here): the status is
`pending` (waiting for a free slot), `processing`, `completed` or `failed`; times are RFC 3339 in UTC; `started_at` is absent while pending. A finished request answers `/result` with the reply itself, so `completed` and `failed` never arrive in a 202.

## 2. What the operator sees

The sheet gains a first section, **AI progress**, for the latest attempt:

```
AI PROGRESS                       Attempt 1 · claude-ardi
 ✓  Sent to ai-manager            2026-12-23 01:21 UTC
 ✓  Waited for a free slot        1s
 ●  AI is working                 1m 12s      processing
 ○  Finished
 Last update from ai-manager 2s ago
```

A row is `done` (✓), `now` (●), `next` (○), `failed` (✕) or `unknown` (–). The mark and the words carry the state, and the `now` row has `aria-current="step"`; colour only repeats it. A row that would be a guess is left out.

The first line of this table that matches wins. "Heard" means that ai-manager's status for this attempt is in memory (§3.2). An empty cell is a row not shown. The latest run is the one with the highest attempt number. It is **open** when its status is `STARTED` or `RUNNING` and it has no end time, and **ended** otherwise.

| # | State code: when | Row 1 | Row 2 | Row 3 | Row 4 |
|---|---|---|---|---|---|
| 1 | `starting`: card in Working, and no run or the latest run has ended | now "Starting" | next | next | next |
| 2 | `none`: no run | | | | |
| 3 | `contacting`: card in Working, run open, not heard | now "Contacting ai-manager" | next | next | next |
| 4 | `pending`: card in Working, run open, last heard `pending` or no status | done | now "Waiting for a free slot", waiting time, label `pending` | next | next |
| 5 | `processing`: card in Working, run open, last heard `processing` | done | done, waited time | now "AI is working", working time, label `processing` | next |
| 6 | `lost`: run open, card not in Working | unknown | | | failed "GAOS has no result for this attempt" |
| 7 | `failed`: run ended with a failure signature, or with a status other than `EXITED` | §3.4 | §3.4 | §3.4 | failed, the sentence of §3.4 |
| 8 | `asked`: run `EXITED`, card `AWAITING_INPUT` | done | if heard: done, waited time | if last heard `processing`: done "AI worked", working time | done "The AI asked you a question", end time, label `completed` |
| 9 | `answered`: run `EXITED` | done | as 8 | as 8 | done "The AI answered", end time, label `completed` |

- The words of a `next` row are "Waiting for a free slot", "AI is working" and "Finished". A `done` row 1 reads "Sent to ai-manager" with the run's start time.
- Line 4 with no status (an answer that did not say) reads "ai-manager has the task" in row 2, with no time and no label.
- Only lines 4 and 5 have the "Last update from ai-manager" line. When it was last heard more than 30 s ago, that line becomes "No update from ai-manager for 40s. The task may still be running."
- Line 2 shows a sentence in place of rows: "The AI has not started.", and for a Ready card with the runner on `manual` also "Move the card to Working to start it."
- Line 9 says "answered", not "succeeded": what came of the answer is the card's status. When the card is `BLOCKED` it adds "The card is blocked.", and "The reason is on the card." only when the card has a stored reason: an AI that reports itself blocked leaves none (`dashboard/runner.go:302`, `:330`).
- The heading is "New attempt" on line 1, and otherwise "Attempt n · provider". On a chain step k above 0 it is "Attempt n · backup provider k" while the run is open, because the run still names the first provider (`runner.go:146`); once it ended, the recorded provider.

**The section refreshes while the sheet is open and the tab visible**: every 3 seconds while the card is in Working, every 15 seconds otherwise, and never once the card is `DONE` or `CANCELED`. So a sheet opened on a Ready card follows it into Working, and into a second attempt.

**The rest of the sheet** (status in the header, totals, status history, attempts, cost and workflow lines) keeps its order and stays below the section. It is sent again only when the card's status, its attempt or the state code changed. In between it is a snapshot, as today. So that no frozen number stands beside a running one, an open attempt's duration reads "in progress" and the open row of the history reads "now" with the time it began. The total "AI working", which also counts the wait for a slot (`timing.go:119`), is renamed "With the AI (waiting and working)"; the line under the totals already says when they were measured.

**When a refresh fails**, the section says so (§3.6).

**The `i` button** is on every card and in every table row, always visible. The chip stays: it shows the lead time at a glance. Both open the same sheet.

## 3. The change

### 3.1 The client reads the 202 (`dashboard/aimanager.go`)

```go
// TurnProgress is what ai-manager says about a turn that has not finished.
type TurnProgress struct {
	Status    string // "pending", "processing"; "" when it did not say
	CreatedAt int64  // unix seconds; 0 = not said
	StartedAt int64
	HeardAt   int64 // GAOS's clock, when this was heard
}
func (c *AIMClient) poll(ctx context.Context, requestID string) (reply ChatReply, pr TurnProgress, done bool, err error)
```

`poll` is today's `Result` with the 202 body decoded; `Result` becomes a call of `poll` that drops `pr`, so its callers do not change. A body that does not decode, an unknown status or a time that does not parse leaves that field empty. It is never an error and never logged: a turn must not fail because of its progress.

### 3.2 The adapter remembers it (`dashboard/adapter_aimanager.go`)

`watch` calls `poll`, and stores `pr` under the request id when the answer is "not finished". Every kind of turn goes through `watch`: normal, chain step, light worker, repository, and resumed after a restart (`:301`, `:340`, `:396`, `:516`, `lightworkers.go:384`, `repository_dispatch.go:101`).

The store is a map in the adapter under its own mutex, at most 256 entries; a new id over that evicts the one heard longest ago. An entry outlives its turn, so a sheet opened just after still shows how long it waited. It is memory only: a restart empties it, and a resumed turn fills it again at the next poll.

`Progress(runID string) (pr TurnProgress, step int, ok bool)` takes the **run id**, not the stored request id, because `closeRun` replaces that one with the last step's (`store_mem.go:1314`). It builds the base id with `RequestIDFor` and returns the entry of the highest chain step known, asking from `maxAIChainSteps-1` down to 0 with `stepRequestID`.

No new request leaves GAOS. The poll interval, the deadline and every decision of `watch` stay as they are.

### 3.3 The store joins it (`dashboard/timing.go`, `dashboard/store.go`, `dashboard/store_arcade_blueprint.go`)

A new `Store` method, `AIProgress(ctx, productID, taskID string) (AIProgress, error)`, next to `CardTiming`; `ArcadeStore` forwards it to its projection. Under the read lock it finds the one task by product and id (`ErrNotFound` otherwise) and its latest run, with the product filter `productTimingsLocked` uses (`timing.go:485`). It reads no events and no other card. Then, when the adapter implements `interface{ Progress(string) (TurnProgress, int, bool) }`, it asks that. The adapter's lock is taken under the store's read lock and never the other way round: `watch` holds no store lock when it writes.

`AIProgress` holds the card's status, the state code, attempt number, provider, chain step, whether heard, the time heard, the start and end times, the two durations and a **reason code** from the closed set of §3.4. The stored signature is mapped inside the store and never leaves it; an unknown one becomes `other`. There is no request id, session id, workspace or error text. This is a narrow, deliberate exception to the rule of `AttemptTiming` (`timing.go:72-77`), which leaves the failure out altogether.

`CardTiming` does not change, so the JSON route does not either.

**Times**, in `fmtDur`:

- waited = `StartedAt - CreatedAt`; waiting, while pending = now - `CreatedAt`; working = (`EndedAt`, or now) - `StartedAt`.
- ai-manager's and GAOS's hosts are assumed to keep network time. A time that is 0, more than 60 s in the future, or more than 60 s before the run's own start counts as not said, and a duration with such an end is left out. A negative result within that margin is 0s.

### 3.4 How a failed attempt reads

A fixed sentence per code, never the stored text. These are all the signatures a run is stored with (`adapter_aimanager.go:568-615`, `turns.go:236`, `store_mem.go:1326`); the signature decides, so an `ORPHANED` run reads as `request-lost`. An ended run with no signature and a status other than `EXITED` (old records only) reads as the last line.

| Signature | Row 1 | Sentence | Label |
|---|---|---|---|
| `turn-unsaved` | done | The AI answered, but its session was not saved. | `completed` |
| `handoff-missing` | done | The AI answered, but without the result GAOS needs. | `completed` |
| `gateway-failed` | done | ai-manager reported an error for this attempt, or it ran past the time limit. | none |
| `session-lost` | done | The AI's earlier session is gone. | none |
| `request-lost` | done if heard, else unknown | ai-manager does not know this request, so nothing of it runs. | none |
| `run-not-started` and any other | done if heard, else unknown | This attempt ended without a result. ai-manager may have refused it, stopped it or never received it. | none |

`run-not-started` has two kinds of cause: nothing was sent (`errNothingSent`, the switch off), or ai-manager refused or ended it for a reason that is not transient (quota, credentials, model, workspace, busy: `aimanager.go:286-304`). `gateway-failed` has two as well: ai-manager's own 5xx, and a turn GAOS stopped watching after an hour, because `errTurnCeiling` wraps the same error (`aimanager.go:40`).

GAOS does not store which. It does remember it: `watch` marks the entry of §3.2 (`TurnProgress.Failed`) when ai-manager itself ends a turn it was heard to have. With that mark, both signatures read "ai-manager reported that this attempt failed.", with the label `failed`.

Rows 2 and 3 of a failed attempt:

- The first two signatures prove an answer: as on line 8 of §2.
- The others prove nothing after the last thing heard. That step is `unknown`, reads "Last seen waiting for a free slot" or "Last seen working", and has no time. When `processing` was heard, row 2 is done with the waited time. Not heard: neither row.

An unknown row 1 reads "Not confirmed: sent to ai-manager".

Corrected while building (2026-12-23): revision 3 had the one-hour limit under `run-not-started`. The test that drives a real turn showed otherwise.

### 3.5 The route (`dashboard/handlers_bo.go`, `dashboard/main.go`)

`GET /ui/timing/{id}/{taskId}/live?seen=<token>`, on the route list of `dashboard/auth_test.go`. It calls `requireBO` first, like the sheet, writes nothing and calls no other service. It and the sheet's own route set `Cache-Control: no-store`, as the other live fragments do (`autofix_view.go:1160`).

The token is `<card status>.<attempt>.<state code>`. The handler computes the current one from `AIProgress` and compares: equal means nothing changed. The received value is only compared, never echoed, logged or put in the next URL; a missing or odd one counts as changed. Only when it changed does the handler also ask `CardTiming`, which computes the whole product (`timing.go:482`). The normal refresh costs one scan of the tasks and one of the runs, both in memory: the handler renders from its own small view and does not call `newView`, which takes a snapshot of the whole store (`main.go:1014`).

**Both routes read `AIProgress` first**, take the token and the trigger from it, and read `CardTiming` after. A card that moves between the two reads then shows newer data under an older token, and the next refresh corrects it. When the first read says the card is not finished, the trigger is there to do so.

An unknown card answers 404 with the section alone: no trigger, and "This card is no longer on the board".

### 3.6 The template (`dashboard/templates/needs.html`) and the client (`dashboard/static/app.js`)

`KEY` is `shortHash(product + "/" + task, 12)` (`api_cards.go:480`). An answer for a card whose sheet was replaced by another's finds no element and is dropped.

```
#timingModal
  header   … · <span id="tmStatus-KEY">RUNNING</span>        title, close
  .modal-body
    <p id="tmSay-KEY" class="sr-only" role="status">
    <section id="tmLive-KEY" class="tm-live">                 AI progress
    <div id="tmRest-KEY">                                     reason, totals, history, attempts, cost, workflow
```

| Response | tmLive | tmStatus, tmRest | tmSay |
|---|---|---|---|
| The sheet (200) | in place | in place | in place, empty |
| Refresh, token equal | sent | not sent | not sent |
| Refresh, token changed | sent | sent | sent: the `now` or last row's words, without times |
| Unknown card (404) | sent, no trigger | not sent | not sent |

`tmLive`, `tmStatus` and `tmRest` are sent with `hx-swap-oob="true"`; `tmSay` with `hx-swap-oob="innerHTML"`, so the live region stays in the page and only its text changes. The dialog itself is never replaced, so its scroll position, focus and opening animation are not touched. The section has nothing to focus.

```html
<section class="tm-live" id="tmLive-…" hx-get="…/live?seen=…" hx-target="#sink" hx-swap="innerHTML" hx-sync="this:drop"
     hx-request='{"timeout":10000}'
     hx-trigger="every 3s [!document.hidden && !document.getElementById('timingModal').hidden]">
```

The `hx-` attributes are left out when the card is `DONE` or `CANCELED`, and the interval is 15s outside Working.

After each request of a `.tm-live` section (`htmx:afterRequest`), `app.js` looks at the outcome:

- **401**: empties and closes `#timingModal` and puts the focus on the sign-in form (`#loginUser`). That ends the polling, takes the card's data off the screen and shows the sign-in sheet, which the 401 already brought and which would otherwise lie behind the dialog.
- **The section that asked is still in the page**, so nothing replaced it: shows its hidden line "Not updating: GAOS is not answering. Trying again." This covers no answer, a timeout, a 5xx, and a 404 page of a proxy during a deploy, which htmx swaps without an error. The trigger is still there, and the next good answer replaces the section and the line with it.

### 3.7 The `i` button

- **Client board** (`dashboard/static/board.js`): `timelineButton(product, card)` is returned by `cardFace` beside the face, so its parent is the card itself; the order, which is also the Tab order, is badge, button, face. Class `info-btn card-info` (the existing 22px circle), id `ti-<card>`, `aria-label="Timeline of <title>"`, `aria-haspopup="dialog"`, `data-timing-open` as the chip has, and the chip's `keydown` guard (`board.js:98`). `app.js:49` already opens any `data-timing-open`. The library already ignores a drag that starts on a button (`dashboard/static/vendor/sisflow/board/dnd/pointer.js:7`).
- **Server board and table** (`dashboard/templates/backoffice.html:617`, `:693`): the same button in the card, and before the chip in its cell. Dragging there is unchanged.
- **Place**: the card's top right corner, whether or not it has a "Needs you" badge, which sits at the left. The library's `⋯` trigger, shown on hover, moves to the button's left. A long title never runs under either.
- **Target**: 32 by 32px everywhere, by an invisible `::before` around the 22px circle.

### 3.8 Style (`dashboard/static/app.css`)

Existing variables only: `--done`, `--run`, `--fail`, `--ink-*`, `--line`. The rows' class is `tm-prog`, not `tm-step`, which `timing_test.go:286` counts. No pulse and no spinner: the seconds that change are the sign of life. At 520px and below a row's time goes under its words. Both themes.

### 3.9 Files

| File | Change |
|---|---|
| `dashboard/aimanager.go` | §3.1 |
| `dashboard/adapter_aimanager.go` | §3.2 |
| `dashboard/timing.go`, `dashboard/store.go`, `dashboard/store_arcade_blueprint.go` | §3.3, §3.4, the view model, "in progress" |
| `dashboard/handlers_bo.go`, `dashboard/main.go` | §3.5 |
| `dashboard/templates/needs.html`, `dashboard/templates/backoffice.html` | §3.6, §3.7, and the comment that calls the sheet a snapshot |
| `dashboard/static/app.js`, `dashboard/static/board.js`, `dashboard/static/app.css` | §3.6, §3.7, §3.8 |
| `dashboard/aimanager_test.go`, `dashboard/timing_test.go`, `dashboard/auth_test.go` | §5 |
| `pustaka/docs/product/qa-test-plan.html`, `pustaka/docs/product/decision-log.html`, `pustaka/docs/changelog.html`, `pustaka/docs/assets/toc.js`, `pustaka/docs/assets/toc/product.js`, `README.md`, `deploy/check-workspace.sh`, `.claude/rules/qa-test-plan.md` | §3.10 |

### 3.10 The registers

**D-153**: "A card's timing sheet shows where the AI turn is, live. GAOS keeps in memory what ai-manager's 202 answers already say (waiting or working, since when), and the sheet asks for it while it is open. Nothing is stored, no call is added, and a step GAOS cannot prove is shown as unknown or left out."

| Count | From | To |
|---|---|---|
| Go tests | 1177 (1152 + 25) | 1182 (1157 + 25) |
| Cases | 1344 | 1350 |
| Highest case | TC-1353 | TC-1359 |
| Decisions in the log | one hundred and fifty-one | one hundred and fifty-two |
| Version | v0.112.1 | v0.113.0 |

They are worked out again at the last rebase.

### 3.11 Order of work

Each step ends with `cd dashboard && go vet ./... && go test ./...` clean, and can be committed alone.

1. §3.1, §3.2 with TC-1354 and TC-1355.
2. §3.3, §3.4 with TC-1356.
3. §3.5, §3.6 with TC-1357.
4. §3.7, §3.8 with TC-1358, then TC-1359 in a browser.
5. §3.10. `cd pustaka && go run . check ./docs` reports every page valid, and `deploy/check-workspace.sh` passes.

One pull request, one release.

## 4. Alternatives

- **Ask `GET /v1/requests/{id}` when the sheet is open.** Rejected: one more call per viewer every 3 seconds for what the current poll already receives, a second path past the ai-manager switch (`aimanager.go:194`), and a wait inside a page request.
- **Push the progress over the event stream.** Rejected: the stream carries catalog events, and the catalog is closed (BR-05). A progress tick is not a fact worth keeping.
- **Store the waiting time on the run record.** Not now: it needs a schema statement. After a restart an old attempt shows fewer rows, and says nothing false.
- **A popover on the card.** Rejected: the history does not fit, and it would be a second copy of the sheet.
- **Refresh the whole sheet every time.** Rejected: it recomputes every card of the product (`timing.go:482`) and resets the table's scroll for data that has not changed.
- **Refresh on the board's `task` hint instead of polling outside Working** (`dashboard/static/live.js:261`). Rejected: the hint is only acted on while the board tab is shown, and the sheet also opens from the Pull requests pane. A slow poll of one card covers both.
- **New failure codes that separate "never sent", "refused" and "ran too long"**. Not now: they are stored as `run-not-started` and `gateway-failed`, and changing what a run stores touches recovery and retry. §3.4 uses a sentence that is true for every cause.

## 5. Tests

One register row each.

| Case | Test, file | Asserts |
|---|---|---|
| TC-1354 | `TestAnUnfinishedReplySaysWhereTheTurnIs`, `aimanager_test.go` | pending and processing are read with their times; an empty, broken or unknown body gives no status, no error and `done=false` |
| TC-1355 | `TestTheAdapterKeepsTheProgressOfItsTurns`, `aimanager_test.go` | recorded for a normal, a repository, a light and a resumed turn; the highest chain step wins, also after the run ended under the step's id; the 257th id evicts the oldest; the turn's result is the same with a broken body |
| TC-1356 | `TestTheTimelineSaysWhereTheAIIs`, `timing_test.go` | every line of the table in §2 and of §3.4; the never-sent, refused, quota after `processing`, watched-too-long, AI-reported-blocked, unreadable-review and lost-request cases come from real turns against the fake gateway, not hand-made records; missing, future and too old times give no duration; another product's run with the same task id is not used |
| TC-1357 | `TestTheLiveTimelineFollowsTheCard`, `timing_test.go` | 3s in Working, 15s in Ready, no trigger when done; Ready, Working, Ready, Working is followed; an equal token sends the section alone, a changed, missing or hostile one sends the rest and is not echoed; a card that moves between the two reads is corrected by the next refresh; 404 without a trigger; signed out gets no card data; `no-store`; no request, session or workspace id and no stored error text; the JSON route has no progress |
| TC-1358 | `TestEveryCardOpensItsTimeline`, `timing_test.go` | the server board and the table carry the button with its label; a title with markup is escaped |
| TC-1359 | manual, in a browser | the client board: click, Enter and Space open it, a press on it does not drag, focus returns to it; scroll and focus survive refreshes; a stopped GAOS and a bare 404 page show "Not updating" and recover; an expired session closes the sheet and puts the focus on the sign-in form; a screen reader hears a change of step once; both themes, 360px width, reduced motion, long and non-Latin titles, a waiting card |

## 6. Limits and non-goals

- L1. No step-by-step agent activity. ai-manager does not report it.
- L2. After a dashboard restart, attempts that ended before it show no waiting or working time.
- L3. A state that starts and ends between two polls (2 s) is not seen, so a very short turn may show no waiting or working row.
- L4. "Never sent" and "refused" share one stored code, and so do "ai-manager failed" and "watched for the full hour". After a restart, or when the attempt was never heard of, the sheet names the possible causes together.
- N1. No new event type, task status, schema statement, setting or outbound call.
- N2. The read-only product view (`dashboard/readonly_timeline.go`) and the JSON timing route do not change.
- N3. No stop button: a running turn cannot be cancelled (OQ-26).
