# One time format and zone on every page, and when an AI review finished

Status: **Approved** by the operator on 2026-12-23, revision 2, after one round (`reviews/iso-local-times-triage-1.md`). Line references: `main` at v0.117.0 (0f24c48); paths are under `dashboard/` unless they say otherwise.
Numbers claimed: D-160, TC-1429 to TC-1434 (D-158, D-159 and TC-1399 to TC-1428 belong to two open branches). The version is the next free one at the merge. All are taken again at the last rebase.

**Terms**

- **Repository card**: a card for which GAOS opens a GitHub issue and, on a click, a pull request (`docs/designs/repository-task-pr.md`).
- **Review card**: the separate card on which the AI reviews one pull request. A re-review is another review card.
- **Timing sheet**: the dialog behind a card's `i` button. Its **Result section** shows a repository card's pull request (`handlers_repository_pr.go:200`).
- **Run**: one attempt of the AI on a card, `TaskRunRecord` (`model.go:1084`), with `StartedAt` and `EndedAt` in Unix seconds.
- **Posted**: the review reached GitHub (`cardPosted`, `reviewoutcome.go:36`).

## 1. The problem

The operator watched a repository card whose pull request had been reviewed (2026-12-23). The Result section says what the review found, but not when it finished or how long it took.

The pages also show times in several forms, for example `2026-12-23 07:23 UTC` (`timing.go:756`), `23 Dec 2026, 14:23 WIB` (`mergeconfirm.go:151`), `2026-12-23 14:23 WIB` (`readonly_link.go:334`) and `Wed 23 Dec 2026, 07:23 UTC` (`handlers_bo.go:801`). The operator, who is in Jakarta, must add seven hours to most of them.

The operator decided: ISO format, and one zone for the whole frontend, Asia/Jakarta (GMT+7), changeable by configuration.

## 2. What the operator sees

**Every absolute time on a page** has one form, ISO 8601 with seconds and offset: `2026-12-23T14:23:08+07:00`. The zone is the deployment's, not the browser's, so two people see the same text. Relative times ("12m ago") stay; the absolute time in their tooltip takes the new form. This includes the board's table and the Pull requests page.

**The Result section** of an open or merged pull request gains one line after the lines about the branch and the issue, before the sentence that says what the review found:

> The AI review finished at 2026-12-23T14:23:05+07:00. It took 3m 12s from sending to answer.

While the first review runs: "The AI review started at 2026-12-23T14:19:53+07:00." While a re-review runs, the line of the finished one stays and "A new AI review started at …" follows it. Nothing is added while a click's work is going on, when the pull request was closed, or when the times are not known.

**The Attempts table** of every timing sheet gains a column **Finished** after Duration, empty while an attempt runs. So a review card's own sheet gives the same answer.

**A daily cap** that says "until 00:00 UTC" on the Auto-fix page names the moment instead: "until 2026-12-24T07:00:00+07:00", and "resets at 2026-12-24T07:00:00+07:00" where it says "resets 00:00 UTC". The day still turns at 00:00 UTC.

## 3. How it works

### 3.1 The format and the zone

A new file `pagetime.go`:

- `pageZone *time.Location`, a package variable, starts as the default zone.
- `pageZoneOf(name string, logf) *time.Location`: trimmed; empty means `Asia/Jakarta`; otherwise `time.LoadLocation(name)`. For `Local` and any name that does not load it logs the line below and answers the default zone.
- `pageTime(sec int64) string`: `""` for `sec <= 0`, else `time.Unix(sec, 0).In(pageZone).Format("2006-01-02T15:04:05-07:00")`. That layout prints `+00:00` for UTC, where `time.RFC3339` prints `Z`, so the form never changes.
- `capResets(now int64) string`: `pageTime` of the next 00:00 UTC after `now`; callers pass `autoFixNow()`, the clock the caps use.

`main` calls it with `GAOS_TIME_ZONE` once, before it serves and before any background work starts, and sets `pageZone`. **A name that does not load does not stop GAOS**: it logs `GAOS_TIME_ZONE is not a known zone; using Asia/Jakarta` (never the value) and uses the default. A display setting must not take the site down. Nothing writes `pageZone` later, so it needs no lock.

`pagetime.go` imports `time/tzdata`, because the default zone itself must load, whatever the image holds (assumption: about 450 KB more in the binary). The default is loaded in the package's initialisation, with a fixed +07:00 as its fallback, as `mergeconfirm.go:140` does today.

### 3.2 Where it is used

| Place | Today | Change |
|---|---|---|
| `timing.go:752` `absTime`; `:782` `EnteredISO` | UTC, minutes | `absTime` returns `pageTime(sec)`, so its callers (`conversation.go`, `handlers_conversation.go`) do not change; `EnteredISO` is `pageTime` |
| `autofix_view.go:440` `afClock` | UTC, minutes | returns `pageTime(at)`; `prview.go` does not change |
| `handlers_proposals.go:248`, `handlers_qa.go:73-74`, `bell_view.go:220`, `cardrepo.go:104`, `render.go:184` (`since`) | UTC | `pageTime` |
| `handlers_bo.go:769-771`, `:801`, `:947` | UTC, words | `pageTime`; the title is "Asked " and the time |
| `traffic_view.go:408` `trafficAbs` | UTC, seconds | returns `pageTime(t.Unix())` |
| `mergeconfirm.go:141-151` `confirmZone`, `confirmTime` | WIB, words | `confirmZone` goes; `confirmTime` returns `pageTime(sec)` |
| `readonly_link.go:297`, `:333`, `:342`, `:439` | WIB and UTC | `pageTime`; the words "UTC" and "(WIB)" beside them go |
| `readonly_timeline.go:43` `wibFull` | WIB | "—" for no time, else `pageTime` |
| `wa.go:419`, `:423`, `braintown.go:537`, `:553`, `braintown_consumer.go:374` (last delivery on the Integrations page) | UTC | `pageTime` |
| `autofix_view.go:658`, `:661`, `:1086`, `:1087`, `templates/backoffice.html:1684` | "00:00 UTC" | `capResets`; the template calls it through a new template function `capResets` in `render.go` |

`live.js:395-404` reads these attributes with `Date.parse`, which accepts the offset. `board.js:92` writes an attribute that nobody reads as text; it stays.

**Not changed**, because no person reads them on a page or another system depends on them: what is stored (Unix seconds; `store_arcade.go:2458`, `:2501`), every day count and cap (`utcDay` and the like), the logs (also the refusals of `autofix.go:283` and `apidispatch.go:69`, which only reach the log), the JSON APIs (Unix seconds; one exception follows), the event sent to Brain Town (`braintown.go:395`), and `editedAtWib` / `verifiedAtWib`, which are another platform's fields shown as they came.

**The exception:** `GET /ro/{token}/timeline` answers the journey page's own text, so its `time` field changes from `2026-12-23 14:23:08 WIB` to the new form (`readonly_timeline.go:26`, `:103`). It is that page's polling answer; its documentation changes with it (§4).

### 3.3 When the review finished

Nothing new is stored. The times come from the store method `AIProgress(productID, taskID)` (`timing.go:687`): one card's newest run, with a state that tells an answer from a failure. (`EXITED` alone does not: a failed run has it too, `store_mem.go:1288`.)

- `reviewOutcome` (`reviewoutcome.go:77`) gains `Read *TaskRecord`: the posted card with the highest round, the one `Severity` comes from.
- **Finished** is `EndedAt` of `Read`'s progress, only in the state `aiAnswered` with both times recorded. **It took** is `EndedAt - StartedAt`, written by `fmtDur` (`timing.go:386`). `StartedAt` is when GAOS sent the run, so the time includes a wait at ai-manager; the sentence says "from sending to answer". ai-manager's own split of waiting and working is only in memory and is lost at a restart, so it is not used.
- **Started** is `StartedAt` of `Latest`'s progress, in the states `aiContacting`, `aiPending` and `aiProcessing`.
- In every other state, or on an error, the line is left out. The section never guesses. A posted card whose newest run failed therefore shows no line.
- GAOS posts right after the answer. After a restart in between, the boot sweep posts later (`resumeReviews`, `prreview.go`), and the line still tells when the AI finished.

`server.result` (`handlers_repository_pr.go`) makes these reads, at most two, only for a pull request that is open or merged and whose record is not busy, so the poll every 2 s does not make them. A new method `resultState.reviewTimes` adds the lines to `Last` before `merging` adds its own; for a merged pull request they are the only ones. The rows of `docs/designs/merge-ok.md` §2 and what decides them do not change.

`AttemptRow` (`timing.go:747`) gains `Finished`, `pageTime(EndedAt)`.

## 4. Changes

Two phases. Each ends with `go vet ./... && go test ./...` in `dashboard/` passing.

| Phase | Files | Change |
|---|---|---|
| 1 Format and zone | new `pagetime.go`; `main.go`; the 15 Go files of §3.2: `timing.go`, `autofix_view.go`, `handlers_proposals.go`, `handlers_qa.go`, `bell_view.go`, `cardrepo.go`, `render.go`, `handlers_bo.go`, `traffic_view.go`, `mergeconfirm.go`, `readonly_link.go`, `readonly_timeline.go`, `wa.go`, `braintown.go`, `braintown_consumer.go`; `templates/backoffice.html` | §3.1, §3.2 |
| 2 Review times | `reviewoutcome.go`, `handlers_repository_pr.go`, `timing.go`, `templates/needs.html`; `static/app.css` only if a line does not fit at 360 px | §3.3 |
| with 1 | `deploy/stacks/dashboard.env.example`, `deploy/README.md` (settings table), `pustaka/docs/infra/environments.html` | `GAOS_TIME_ZONE` |
| with 1 | `pustaka/docs/integrations/external-tasks-api.html` | the read-only page's label and times |
| with 2 | `pustaka/docs/product/decision-log.html`, `qa-test-plan.html` and the counts of `.claude/rules/qa-test-plan.md`, `pustaka/docs/changelog.html`, version | D-160; new rows; TC-627, TC-1149 and TC-1177 get the new text. `pustaka check` passes |

Tests that hold the old text and change: `autofix_view_test.go`, `api_policy_test.go`, `policy_timeline_test.go`; and any other that the suite then names.

No event type, task status, schema, permission or outside call changes, and no API field but the one of §3.2. An instance that sets nothing gets Asia/Jakarta. Rollback is the older version; nothing stored differs.

## 5. Tests

`html/template` writes `+` as `&#43;`: tests unescape the page first, and no time ever becomes `template.HTML`.

- **TC-1429** `pageZoneOf`: empty, `Asia/Jakarta`, `UTC`, `America/New_York` (another offset in summer); an unknown name, `Local` and `../etc/passwd` answer Jakarta and one log line without the value.
- **TC-1430** `pageTime`: 0 and negative give `""`; a known second gives the exact text in Jakarta and `+00:00` in UTC. `capResets` one second before and exactly at 00:00 UTC.
- **TC-1431** The Result section: the lines for a clean review, one with findings, a review after a failed attempt, a merged pull request, a first review that runs and a re-review that runs; no line when the newest run failed, without a run, and while a click's work is going on.
- **TC-1432** The Attempts table shows Finished, and nothing for a running attempt.
- **TC-1433** Architecture: in the non-test Go files, a call of `.Format(` with a date layout or `time.RFC3339` stands only in `pagetime.go` or in a listed function with its reason (`nowStamp`, the stored times of `store_arcade.go`, the UTC day keys, the Brain Town envelope, a log line). No template and no Go string that reaches a page holds the words `00:00 UTC` or ` WIB`; the listed exceptions are the two log refusals.
- **TC-1434** By hand, in a browser set to another zone: the timing sheet, Notifications, Traffic, the confirm page and a read-only link show +07:00; both themes; 360 px.

## 6. Alternatives

- **The browser's zone, by JavaScript.** Rejected: the operator wants one zone; two people comparing a time would read different texts.
- **Each user chooses a zone.** Rejected: nobody asked, and it needs a stored setting.
- **A fixed `+7` offset as the setting.** Rejected: wrong for zones with summer time.
- **A choice on the Integrations page.** Rejected for now: it changes about never, and an environment line is how GAOS sets such things.
- **`2026-12-23 14:23`, without `T` and offset.** Easier to read, but it hides the zone and is not strict ISO 8601.
- **`CardTiming`** (revision 1). Rejected: it computes every card of the product and cannot tell a failed run from an answer.
- **Storing the moment of the post.** Rejected: a new stored field, to gain a few seconds of accuracy.

## 7. Not in this change

Why a review is not clean, the rules of Merge OK, new times on the board's cards or on the Pull requests page (its chip stays "reviewed · none"; the times it already shows take the new form), and the documentation site.
