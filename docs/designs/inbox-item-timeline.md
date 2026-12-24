# A timeline on the read-only page of an inbox item

Status: **Approved, revision 3, for v0.135.0.** Two review rounds: the reports are `docs/designs/reviews/inbox-item-timeline-*-1.md` and `-critic-2.md`, the triage is in `inbox-item-timeline-review-1.md` and `-review-2.md`. The operator waived the approval step for this change: the request said to proceed without asking, so the Blockers and Majors are reported with the result and not before it. Reviewer: read sections 3, 4 and 5 first.

All paths are relative to the repository root. Line numbers are those of `origin/main` at commit `29ec414`.

## 1. The problem

A read-only link (`GET /ro/{token}`, publicly `/app/ro/{token}`) shows one defect, one inbox item or one board card to whoever holds the link, with no login (`dashboard/readonly_link.go:1-20`, handler at `:447`).

A **policy card** is a board card with the label `source:policy` (`dashboard/labels.go:49`): it follows a change of a coding policy. For such a card the page has a vertical stepper named "Perjalanan tugas" (the journey of the task): what happened, when, what is happening now and what is still expected. The page polls and updates itself (`dashboard/readonly_timeline.go`, design `docs/designs/policy-timeline-and-deploy.md` section 5).

For an **inbox item** the page has none of that. It shows a title, a status badge with the word `open`, a source and the question text (`dashboard/readonly_link.go:384-409`). An inbox item is a question an outside client (the QA tool) puts to the operator; the operator answers it in the back office; GAOS then sends the answer back to the QA tool (`dashboard/external_inbox.go:12-26`, `dashboard/inbox_worker.go:12-27`).

The person who holds the link cannot tell, without reloading and reading a small badge:

- when the question arrived and when it must be answered by;
- whether it has been answered;
- whether the answer reached the QA tool, which is the moment the item is really **finished**.

The operator asked for the stepper on this page too, built the same way, so that it is easy to notice when the item finished.

## 2. What exists and is reused

| Thing | Where | Reused how |
|---|---|---|
| The stepper's data type `roTimeline` and row type `roStep` | `dashboard/readonly_timeline.go:20-42` | The same types; three fields are added (section 4.2) |
| The stepper's HTML, CSS and poll script, template `tl` | `dashboard/readonly_timeline.go:199-320` | The same template renders both kinds |
| The poll route `GET /ro/{token}/timeline` | `dashboard/main.go:859`, handler `dashboard/readonly_timeline.go:167` | The same route answers for an inbox item |
| The page slot `{{with .Timeline}}{{template "tl" .}}{{end}}` | `dashboard/readonly_link.go:295` | Unchanged |
| Time and wait formatting `roTime`, `roDelta`, `roSpan` | `dashboard/readonly_timeline.go:45-66` | Unchanged |
| The item's state `ExternalItem` | `dashboard/external_inbox.go:106-112` | Read only |

Everything the timeline needs is already in `ExternalItem`, which `Store.ExternalGet` returns (`dashboard/store.go:368`) and the page already calls (`dashboard/readonly_link.go:385`):

- `AskedAt`, `AnsweredAt`, `Deadline` (unix seconds, `dashboard/questions.go:60-71`);
- `Status`: `open`, `answered` or `expired` (`dashboard/external_inbox.go:37-39`). `ExternalGet` already reports an open item past its deadline as `expired`, with `AnsweredAt` set to the deadline (`dashboard/external_inbox.go:261-271`);
- `Delivery.State`: `pending`, `delivered` or `gave-up`; `Delivery.Attempts`; `Delivery.LastAt` (`dashboard/external_inbox.go:97-103`);
- the source label is the constant `ExternalSource`, `QA tool` (`dashboard/external_inbox.go:29`), for every item whose answer is pushed;
- who asked: `effectiveAsker(item.QuestionPayload)` (`dashboard/external_inbox.go:66-71`). Only an item asked by the client `qa-tools` has its answer pushed; any other client polls for it (`dashboard/external_inbox.go:350-365`).

So this change adds **no store method, no event type, no schema statement and no migration**.

## 3. Decisions

1. **One stepper, two sources.** A policy card builds its `roTimeline` from its events as today. An inbox item builds one from its `ExternalItem`. The template, the poll route and the script are shared.
2. **The steps of an inbox item are a closed list of phrases** (section 4.1). No text stored with the item goes into a step. The third row names the constant `ExternalSource` (`QA tool`), never the item's stored source.
3. **"Finished" is defined.** An item asked by `qa-tools` is finished when `Delivery.State` is `delivered` or `gave-up`. An item asked by any other client is finished when `Status` is not `open`, because nothing is pushed for it.
4. **A journey has one of four outcomes**: `run` (not finished), `done`, `fail`, `stop` (a cancelled policy card). For both kinds of stepper a word chip in the stepper's head always shows it; the browser tab's title is marked for `done` and `fail` only; the screen-reader live region announces only an ending that a poll saw (section 4.4). The progress bar keeps its role.
5. **A hidden tab keeps polling, slowly and for a bounded time.** Today the poll stops while the tab is hidden (`dashboard/readonly_timeline.go:300`, `:316`), as the back office's polls do (`dashboard/templates/needs.html:207`). That is right for a page somebody works in. This page is one somebody *waits on*: the operator's stated goal is to notice the finish, and the tab title is the only signal that reaches a reader who is in another tab. So a hidden tab keeps polling until the journey ends or the link expires: every 30 seconds for the first 30 minutes after it was hidden, then every 5 minutes. It never stops silently, because an item can wait days for its answer (7 by default, `dashboard/external_inbox.go:31`) and its delivery can take over an hour to give up (`dashboard/inbox_worker.go:36`). A visible tab polls every 4 seconds, and every 30 seconds once nothing has changed for 10 minutes. These are the script's waits at best: a browser may delay or suspend the timers of a hidden tab, which only delays the mark.
6. **Decision-log entry D-178** records decisions 3, 4 and 5 and the extension of D-138 point 5 to inbox items. BR-79's last sentence is extended to name the inbox journey.

## 4. The change

### 4.1 The steps of an inbox item

New function in `dashboard/readonly_timeline.go`:

```go
func buildInboxTimeline(x ExternalItem) roTimeline
```

`pushed` is `effectiveAsker(x.QuestionPayload) == ClientQATools`. `N` is `x.Delivery.Attempts`; `5` is `inboxMaxAttempts` (`dashboard/inbox_worker.go:30`), printed from the constant.

| # | Condition | Label (English) | State | Time | Detail |
|---|---|---|---|---|---|
| 1 | always | `Pertanyaan masuk` (question arrived) | `done` | `AskedAt` | none |
| 2a | `Status == open` | `Menunggu jawaban` (waiting for an answer) | `active` | none | `batas ` + `pageTime(Deadline)` (deadline) when `Deadline > 0`, else none |
| 2b | `Status == answered` | `Dijawab` (answered) | `done` | `AnsweredAt` | none |
| 2c | `Status == expired` | `Kedaluwarsa tanpa jawaban` (expired unanswered) | `failed` | `AnsweredAt` | none |
| 3a | `pushed`, `Status == open` | `Terkirim ke QA tool` (delivered to the QA tool) | `expected` | none | none |
| 3b | `pushed`, not open, `Delivery.State == pending` | `Menunggu terkirim ke QA tool` (waiting to be delivered) | `active` | none | `N dari 5 percobaan gagal` (N of 5 attempts failed) when `N > 0`, else none |
| 3c | `pushed`, `Delivery.State == delivered` | `Terkirim ke QA tool` | `done` | `Delivery.LastAt` | none |
| 3d | `pushed`, `Delivery.State == gave-up` | `Gagal dikirim ke QA tool` (could not be delivered) | `failed` | `Delivery.LastAt` | `N percobaan` (N attempts) |
| - | not `pushed` | no third row | | | |

Row 3b's label is true in every pending case: before the first attempt, between retries (waits of 30 seconds to one hour, `dashboard/inbox_worker.go:36`) and when the outbound is not configured and nothing is sent at all (`dashboard/inbox_worker.go:118-121`).

`Kind` is `asked`, `waiting`, `answered`, `expired`, `expected`, `sending`, `delivered`, `gave-up` for rows 1, 2a, 2b, 2c, 3a, 3b, 3c, 3d. Nothing on the page reads it; it exists because `roStep` has the field and the tests name a row by it. `Column` is empty (the chip hides itself when empty, `dashboard/readonly_timeline.go:227`). `Index` is the row's position.

`Delta` is set on a row that has a time when an earlier row has one, with the existing `roDelta`: the rule of `buildROTimeline` (`dashboard/readonly_timeline.go:108-114`).

The rest of the answer:

- `Done` = rows whose state is `done` or `failed`. `Total` = all rows.
- `Terminal` = decision 3.
- `Outcome` = `run` when not `Terminal`; else `fail` when `Status == expired` or `Delivery.State == gave-up`; else `done`.
- `Percent` = `Done * 100 / Total`; then `100` when `Outcome == done`; then capped at `95` when `Terminal` and `Outcome != done` (the existing rule, `dashboard/readonly_timeline.go:134-138`).
- `Status` = `x.Status`; the script already copies it into the page's status badge (`dashboard/readonly_timeline.go:293`). `Column` = empty.
- `Elapsed` = `roSpan(lastTime - AskedAt)` when `Terminal`, `AskedAt > 0` and `lastTime >= AskedAt` (the existing builder's `>=`, `dashboard/readonly_timeline.go:139`), where `lastTime` is the time of the last row that has one. Otherwise empty.

Never in a step or anywhere in the poll's answer: who answered (`AnsweredBy`), the chosen option, the answer's words, the question, its context, the stored source, and `Delivery.LastError`.

Worked examples (all `qa-tools` unless said). Open: rows 1, 2a, 3a → `Done 1`, `Total 3`, `Percent 33`, `run`. Answered, not yet sent: 1, 2b, 3b → `2`, `3`, `66`, `run`. Answered and delivered: 1, 2b, 3c → `3`, `3`, `100`, `done`. Expired and delivered: 1, 2c, 3c → `3`, `3`, `95`, `fail`. Gave up: 1, 2b, 3d → `3`, `3`, `95`, `fail`. Answered, another client: 1, 2b → `2`, `2`, `100`, `done`.

### 4.2 Three new fields on `roTimeline`

```go
Outcome string `json:"outcome"`         // run | done | fail | stop
Heading string `json:"-"`               // the stepper's title; never changes, so not in the poll
Since   string `json:"since,omitempty"` // what Elapsed is counted from
```

| Field | Policy card (`buildROTimeline`) | Inbox item |
|---|---|---|
| `Outcome` | `run` when not terminal; `done` for `StatusDone`; `fail` for `StatusFailed`; `stop` for any other finished status, which today is `StatusCanceled` only (`dashboard/api_cards.go:228-230`) | section 4.1 |
| `Heading` | `Perjalanan tugas` | `Perjalanan pertanyaan` |
| `Since` | `masuk backlog` | `pertanyaan masuk` |

The existing JSON fields keep their names and meanings. Assumption, labelled: no client other than the page's own script reads `/ro/{token}/timeline`; the policy portal reads `milestones` from another route (`docs/designs/policy-timeline-and-deploy.md` section 2, decision 4).

### 4.3 Wiring

- `dashboard/readonly_timeline.go`: `roPolicyTimeline` (`:146`) is renamed `roTimelineFor` and gains one branch: `p.Kind == "inbox"` → `ExternalGet(ctx, p.ProductID, p.TargetID)` → `buildInboxTimeline`. A store error is returned as today and the handler answers 404 (`:186-190`). `p.Kind == "defect"` still answers `(nil, nil)` → 404. `handleReadOnlyTimeline` is otherwise unchanged: same token check before any store call, same four headers, GET only. The file's header comment (`:3-6`) is rewritten to name both kinds.
- `dashboard/readonly_link.go:384-409`: the `inbox` case sets `v.Timeline` from `buildInboxTimeline(item)`. The comment on the field (`:188`) is rewritten.
- `dashboard/readonly_link.go:199` (the `<title>`): `✓ ` before `GAOS Read-Only` when `Timeline.Outcome == done`, `✕ ` when `fail`, nothing otherwise and nothing without a timeline (method `TitleMark`).
- `dashboard/readonly_link.go:297` (the footer): a page with a stepper says `Read-only link.`, because part of it updates itself; a page without one keeps `Read-only snapshot link.`.
- `handleReadOnlyTimeline` answers 404 only when the item is not found (`ErrNotFound`) or has no timeline; any other store error is 503, which the script retries.

### 4.4 The template `tl` (shared by both kinds)

All in the constant `roTimelineHTML`, `dashboard/readonly_timeline.go:199-320`.

1. The heading is `{{.Heading}}` (`:242`). The two accessible names become neutral: `aria-label="Kemajuan"` (`:242`) and `aria-label="Langkah"` (`:244`).
2. The total line reads `Total waktu: {{.Elapsed}} sejak {{.Since}}` (`:247`); the script builds the same sentence from `d.since` (`:295`).
3. The root `<section>` is rendered `data-state="failed"` by the server when `Outcome == fail`, and `data-state=""` otherwise. Today only the script sets it (`:292`), so a failed card's bar is green until the first poll. The script sets it from `d.outcome === "fail"`.
4. **The outcome chip**, between the heading and the count: `<span class="tl-state" id="roTlState" data-s="{{.Outcome}}">WORD</span>`. WORD is `Berjalan` (run), `Selesai` (done), `Gagal` (fail), `Dibatalkan` (stop). Colours: `run` is a brass outline; the three endings are filled (`done` the stepper's `--ok`, `fail` its `--bad`, `stop` `--ink-2`) with the panel colour as text, so an ended journey is the one element that stands out. Every pair is at least 4.5:1 in both themes. The word always changes with the colour. The live region's text uses `--ink-2` for the same contrast reason, and at 520 px or less it takes its own line.
5. **Each `<li>` carries `data-detail`**, and a detail is preceded by ` · ` only when a time or a delta precedes it, in the template and in `fill()`. (Rows 2a and 3b have a detail and no time.)
6. **The change signature covers everything that is drawn.** `sigOf` (`:255`) joins label, state, time, delta **and detail** (`s.detail || ""`, because the JSON omits an empty one) per step, then appends `#` + `d.outcome` + `#` + `d.status`. The first-paint signature (`:256-259`) reads the detail from `data-detail`, the outcome from the chip's `data-s` and the status from `#roStatus`, so it equals the signature of an unchanged first poll.
7. **The moment of finishing.** When a poll answers `terminal: true`, the script renders, then once: prefixes `document.title` with `✓ ` (done) or `✕ ` (fail), nothing for `stop`; writes `Selesai`, `Selesai dengan kegagalan` or `Dibatalkan` into the live region `#roTlLive` (`aria-live="polite"`, `:242`); sets `data-terminal="1"`; and reveals the reload line. The reload line exists only on an inbox item that was not finished at first paint: `<p class="tl-meta tl-reload" id="roTlReload" hidden><a href="">Muat ulang halaman</a> untuk melihat rincian terbaru</p>` (new field `Reload string` with `json:"-"`, empty for a policy card), because the poll moves the stepper and not the "Answer" and "Note" rows. No new animation: the bar's existing 300 ms transition and the chip's change of word and colour are the signal. Then polling ends for good.
8. **The poll loop, whole.** Constants in the script, by these names: `FAST = 4000`, `SLOW = 30000`, `IDLE = 300000`, `QUIET = 600000`, `HIDDEN_MAX = 1800000`. State: `timer`, `gen` (a counter), `errWait` (0 when the last poll succeeded), `changedAt` (the time of the last changed answer, the load time at first), `hiddenAt`, `over` (true once terminal, or after a 404 or a 410).
   - `next()`: clear `timer`. Return if `over`. Wait = hidden: `IDLE` when `now - hiddenAt > HIDDEN_MAX`, else `SLOW`; visible: `SLOW` when `now - changedAt > QUIET`, else `FAST`. Set `timer` to run `tick` after `max(errWait, wait)`.
   - `tick()`: clear `timer`; take `g = ++gen`; fetch. An answer or an error whose `g` is no longer `gen` is ignored, so a second loop can never exist. On 410: the live region says `Tautan kedaluwarsa`, `over = true`. On 404: it says `Tautan tidak lagi tersedia`, `over = true`. After either stop the root gets `data-stale="1"`: the chip dims and the active dot stops pulsing, so the page does not look as if it still watches. On another failure: `errWait = min(max(errWait, FAST) * 2, SLOW)`, the live region says `Tidak terhubung · mencoba lagi`, `next()`. On success: `errWait = 0`; the live region is cleared; if the signature changed, render and set `changedAt`; if terminal, item 7 and `over = true`; else `next()`.
   - `visibilitychange`: return if `over`. Hidden: `hiddenAt = now`, `next()`. Visible: `tick()` at once.
   - Load: `over` is the server's `data-terminal`; if not over, `hiddenAt = now` and `next()`.
   The line `else stop()` of today's listener (`:316`) and the early return on `document.hidden` in `tick` (`:300`) are both gone.
9. No CSS class outside the `tl-` prefix; the styles stay in the stepper's own `<style>` block. This page is not a pustaka docs page, so the closed docs component vocabulary does not apply to it.

UX grounds (Laws of UX): the same stepper for both kinds (Jakob's law); a visible goal and a bar that fills (goal-gradient, Zeigarnik); one element that differs when the state differs (Von Restorff: the chip and the tab mark); first paint from the server, no spinner (Doherty threshold); three rows at most (Miller, Hick). Motion (Emil Kowalski's rules as the dashboard applies them): nothing new moves; the rare event changes a word, a colour and the bar; routine polls move nothing; reduced motion keeps its existing rules.

### 4.5 Files changed

| # | File | Change |
|---|---|---|
| 1 | `dashboard/readonly_timeline.go` | `buildInboxTimeline`, `roTimelineFor`, the three fields and `Reload`, the 503 of 4.3, `Outcome` in `buildROTimeline`, the template and script of 4.4, the header comment |
| 2 | `dashboard/readonly_link.go` | the `inbox` case sets `Timeline`; the `<title>` mark; the footer; the field comment |
| 3 | `dashboard/readonly_inbox_timeline_test.go` (new) | three tests, section 6 |
| 4 | `dashboard/policy_timeline_test.go` | `TestReadOnlyTimelineRoute` (TC-1178): the "another kind is refused" probe uses a `defect` token. `TestReadOnlyStepperLayout` (TC-1179): asserts `Outcome` for a pending, a done, a failed and a cancelled card, and renders the failed one to assert the opening tag `<section class="tl" id="roTl" aria-labelledby="roTlH" data-terminal="1" data-state="failed">`. No new test function |
| 5 | `pustaka/docs/product/qa-test-plan.html` | rows and prose for TC-1528, TC-1529, TC-1530; the reworded TC-1178 and TC-1179 rows; the two counts |
| 6 | `pustaka/docs/assets/toc/product.js` | the case count, the Go test count, the decision count |
| 7 | `deploy/check-workspace.sh` | the same three counts |
| 8 | `README.md` | version, Go tests, registered cases |
| 9 | `.claude/rules/qa-test-plan.md` | highest id, next free id, the counts |
| 10 | `pustaka/docs/assets/toc.js` | `semver` `0.134.0` → `0.135.0` |
| 11 | `pustaka/docs/changelog.html` | the v0.135.0 note |
| 12 | `pustaka/docs/product/decision-log.html` | D-178; "One hundred and seventy-six entries" → "seventy-seven" |
| 13 | `pustaka/docs/product/brd.html` | BR-79's last sentence names the inbox journey and D-178; the rule count is unchanged |
| 14 | `pustaka/docs/integrations/external-tasks-api.html` | the journey paragraph (`:204`) says what the poll carries for each kind |
| 15 | `docs/designs/inbox-item-timeline.md`, `docs/designs/reviews/inbox-item-timeline-{comprehension,zoomout,critic,readiness}-1.md`, `-security-review-1.md`, `-critic-2.md`, `-review-1.md` and `-review-2.md` (the triage) | this document and its reviews |

Counts: registered cases 1518 + 3 = **1521**; Go tests 1337 + 3 = **1340** (dashboard 1312 + 3 = 1315, pustaka 25); decisions 176 + 1 = **177**. Highest id `TC-1527` → `TC-1530`; next free `TC-1531`.

### 4.6 Order of work

| Phase | Work | Exit |
|---|---|---|
| 1 | The three fields, filled for policy cards; the template and script of 4.4; row 4 of 4.5 | `go test -run 'TestReadOnly|TestPolicy' ./...` in `dashboard/` passes |
| 2 | `buildInboxTimeline`, the wiring of 4.3, the new test file | `go test ./...` and `go vet ./...` in `dashboard/` pass |
| 3 | The browser procedure of section 6 | every step shows its expected result |
| 4 | Rows 5 to 14 of 4.5 | `go run . check ./docs` in `pustaka/` and `deploy/check-workspace.sh` pass |

## 5. Risks and limits

1. **The link is a bearer credential, and it cannot be revoked.** A link is valid by signature and expiry only (`dashboard/readonly_link.go:80-110`); short of rotating the signing key it works until it expires. The timeline tells its holder facts the page did not show before: when the question was asked and answered, its deadline, whether the answer reached the QA tool, and how many attempts failed. They are accepted: they are less sensitive than the question, the chosen answer and the operator's note, which the same page already shows (`dashboard/readonly_link.go:394-408`). Per-link revocation is out of scope.
2. **The poll costs a fold of the event stream.** Each poll of an inbox item calls `ExternalGet`, which folds the stream in memory under the store's read lock (`dashboard/external_inbox.go:128-172`): the work the page load already does. The page's own script is bounded by decision 5: at most one request per 4 seconds for 10 minutes after a change, then one per 30 seconds, and one per 5 minutes from a tab hidden for more than 30 minutes. A holder who requests the route in a loop by hand is not bounded by the script; neither is the page load today. An edge rate limit for `/app/ro/` is the right bound and is escalated, not built here (`deploy/edge/` is another change with its own design trigger).
3. **The token is in the polled URL and so in the proxy's access log**, as it already is for every page load and every policy-card poll. More lines now carry it. Accepted for this change and escalated: redact the path of `/app/ro/` in the proxy logs.
4. **An item whose answer can never be pushed** (the QA outbound is not configured) stays on `Menunggu terkirim ke QA tool` with outcome `run`. The page says it is waiting, which is true; a tab left open on it polls every 30 seconds while visible and every 5 minutes once it has been hidden for 30 minutes, until the link expires (at most 30 days, `dashboard/readonly_link.go:28`: at most 8,640 requests from a tab hidden that whole time).
5. **The rest of the page is a snapshot.** The poll updates the stepper and the status badge, not the "Answer" and "Note" rows; they appear on reload, and the reload line of 4.4 item 7 says so when the item ends in front of the reader.

## 6. Tests

New file `dashboard/readonly_inbox_timeline_test.go`, three test functions. Every fixture seeds distinct marker strings for the answerer's name, the option label, the answer text, the question, the context, the last delivery error and the stored source: seven markers.

- **TC-1528** `TestInboxTimelineSteps` (positive and negative): `buildInboxTimeline` for the six worked examples of 4.1, plus pending with 2 attempts (`2 dari 5 percobaan gagal`, `run`), open with no deadline (no detail) and a zero `AskedAt` (time `—`, no elapsed). No step of any case contains a marker.
- **TC-1529** `TestReadOnlyInboxPageShowsTheStepper` (positive and negative): through the real routes, signed out. Open item: `Perjalanan pertanyaan`, one `<li class="tl-step" data-state="active"` and one `data-state="expected"` row, `Langkah 1 dari 3`, `data-s="run">Berjalan</span>`, `<title>GAOS Read-Only`, no cookie, `no-store`. After the answer and a delivery recorded at a later second: `data-terminal="1" data-state=""`, `--p:100%`, `data-s="done">Selesai</span>`, `<title>✓ GAOS Read-Only`, `Total waktu`. An expired item (a backdated deadline, as `dashboard/external_inbox_test.go:380` does): the opening tag with `data-state="failed"`, `data-s="fail">Gagal</span>`, `<title>✕ GAOS Read-Only`. The page never contains the answerer marker or the delivery-error marker. A defect page and a plain board card have no stepper.
- **TC-1530** `TestReadOnlyInboxTimelinePoll` (positive and negative): `GET /ro/{token}/timeline` for an inbox item answers JSON with `outcome`, `terminal` and the steps; it moves `run` → `run` (answered, 2 of 3) → `done` as the item is answered and delivered; a failed attempt changes row 3's `detail`; POST, PUT, DELETE and PATCH are refused; a tampered token is 404, an expired one 410, an unknown item 404, a defect token 404; the body contains none of the seven markers. The page's script contains the constants line, the hidden wait `now - hiddenAt > HIDDEN_MAX ? IDLE : SLOW`, the `data-detail` read, `d.outcome` in the signature, the generation counter and the 404 message, and does not contain `else stop()`.

Changed, same numbers: TC-1178 (a defect link is refused) and TC-1179 (the four outcomes of a policy card and the failed first paint), as row 4 of 4.5 says.

**The browser procedure** (the author runs it once before the PR, with headless Chrome over its debugging protocol against a local server; it is not a registered case, because the register holds automations the product owner can run and this needs a browser driver the repository does not ship):

| Step | Do | Expect |
|---|---|---|
| P1 | Open the link of an open item | the stepper, chip `Berjalan`, title without a mark, no script error |
| P2 | Answer the item and record a delivery; wait 5 seconds | row 2 `Dijawab`, row 3 `Terkirim ke QA tool`, chip `Selesai`, bar full, title starts `✓ `, no further request |
| P3 | Same as P2 with the page hidden (`visibilityState` hidden) and `SLOW` passed | the title starts `✓ ` while hidden |
| P4 | Open the link of an expired item | red bar on first paint, chip `Gagal`, title starts `✕ ` |
| P5 | Open the link of a policy card | the stepper as before, heading `Perjalanan tugas`, chip present |
| P6 | Make the poll answer 503, wait 5 seconds; then let it answer again, wait 10 seconds | `Tidak terhubung · mencoba lagi`, then the message is gone |
| P7 | Make the poll answer 404 | `Tautan tidak lagi tersedia`, then no further request |
| P8 | Hide and show the tab six times in a row | one request per return, then exactly one loop: 3 requests in 12.5 seconds |
| P9 | Hide the tab for 12 seconds; then move the script's clock past `HIDDEN_MAX` and show it | no request while hidden (the wait is 30 seconds), one at once on return |

The driver hides the tab by overriding `document.hidden` and dispatching `visibilitychange`, and moves the clock by offsetting `Date.now`; it does not reproduce a browser's own throttling of hidden tabs. Result of the run on 2026-12-25: P1 to P9 all as expected, no script error.

After deploy: the operator's own link shows the stepper with chip `Berjalan`.

## 7. Alternatives considered

1. **Keep today's pause while hidden and mark the title on return.** The smallest change, and the house habit. Rejected for this page only: a reader who has left the tab is exactly the one who needs the signal, and on return they see the page anyway. The cost is bounded by decision 5.
1a. **Poll a hidden tab for 30 minutes, then stop** (revision 2). Rejected in round 2: an answer usually takes longer than that, and a silent stop makes an unmarked title mean two things.
2. **Read the three events of the item instead of the projection.** Rejected: `ExternalItem` already is the fold of those events; a second fold is new store surface for no new fact.
3. **A separate template for the inbox stepper.** Rejected: two copies of 120 lines of CSS and script that must stay alike.
4. **Push instead of poll (server-sent events).** Rejected: a long-lived public connection per link holder, for an item that changes two or three times in its life.
5. **A browser notification when it finishes.** Rejected: a permission prompt on a public read-only page is hostile; the tab mark needs none.
6. **A short server-side cache of the built timeline.** Rejected: it bounds only the poll, not the page load that costs the same, and it makes a just-answered item look unanswered for its lifetime.

## 7a. The interface review

After the implementation the `gaos-frontend` agent reviewed the stepper's head in both themes and at narrow width. Applied: `--ink-3` failed AA for the cancelled chip and the live text (3.97:1 dark, 4.21:1 light), now `--ink-2`; the ended chips are filled; the chip sits beside the heading so the count wraps first; the live text takes its own line at 520 px or less; the total-time line is inserted above the reload line; the reload line's words are true for an expired item too; a stopped page is marked stale. Not applied: moving the finishing word to a hidden status element (the visible word next to the chip is a harmless repeat).

## 8. Non-goals

- The back-office inbox ("Needs you") is not changed.
- No timeline for a defect link or for a board card that is not a policy card.
- The "Answer" and "Note" rows are not live-updated.
- No new event, status, store method, schema statement, environment variable or migration.
- No edge or proxy change (rate limit, log redaction): escalated in section 5.
- The page's English chrome and the stepper's Indonesian words stay as they are today.
