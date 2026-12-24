## Paraphrase

**What this proposes**
- A "Clean up…" dialog on `/notifications` removes notices by age, by date, or entirely, for every account and permanently.
- Nothing is deleted. One new event, `NoticesCleared`, carries time bounds, a highest seq (`Upto`), a count and the actor. A second in-memory index, `noticeLive`, drops the matching notices from the page and the bell count.
- It adds three back-office routes: two GETs (dialog and count) and one POST. Any account that is not read-only may clear.

**How the existing system works, per this document**
- Each notifier line is one `NoticeRaised` event on an append-only stream.
- The page lists the newest 200. The bell counts notices newer than a per-browser cookie mark.
- `noticeIdx` also feeds the AI-drop duplicate guard and the daily cap.
- Product notices also appear on that product's Timeline. Deployment notices do not.

## Trust boundaries

| Boundary | Authentication | Authorisation | Validation | Failure |
|---|---|---|---|---|
| Browser to dashboard | Signed session, verified by the gate (`dashboard/auth.go:668-686`) | Read-only accounts get 403 on the POST (`dashboard/auth.go:687`). Any other account may clear (SEC-1, SEC-2) | Closed form parser, with gaps (SEC-3, SEC-4, SEC-5) | 422, dialog stays open |
| Dashboard to ArcadeDB | Database user, unchanged | Unchanged | Event payload, no schema change | Existing `mutate` path; the design does not discuss it |

**Checked and sound**
- **Forged requests:** the POST passes the cross-origin check (`dashboard/auth.go:664`, `:720-736`). The GETs change nothing.
- **Session control:** the rubric's premise that the back-office cookie checks nothing is out of date. The gate now verifies a MAC, an expiry and an account fingerprint.
- **Replayed POST:** it matches nothing, so it writes no event.
- **Injection:** no free text enters the event.
- **AI-drop guard:** keeping `noticeIdx` intact stops a clear from resetting the cap that `aiDropLocked` reads (`dashboard/aimswitch.go:214-232`).
- **Outside origins:** the design adds none.

## Findings

### SEC-1 A clear hides admin-only control changes from the UI, and a non-admin can do it - Severity: Medium
- Component: authorisation, deployment notices
- Evidence: `docs/designs/notifications-cleanup.md:22`, `:81`; `dashboard/handlers_aimswitch.go:39`; `dashboard/aimswitch.go:176-183`
- Attack path: Only an auto-fix admin may flip the AI switch, and each flip raises a notice naming the account's handle. These notices have no product Timeline, and the switch's own row keeps only the latest change. Any writable non-admin account can choose "Everything" and remove the switch and AI-profile history from every page. It then survives only in raw event JSON and the server log. The dialog's note, "Each product's Timeline keeps its record" (`:40`), is untrue for these notices.
- Remediation: Exclude `aiNoticeSubject` notices from a clear, or let only an auto-fix admin clear them (`prViewerIsAdmin`, `dashboard/prview.go:685`). If neither is done, correct the dialog's note and record the accepted loss in D-172. Add a test case for the chosen rule.
- Effort: small

### SEC-2 One account can suppress unread alerts for everyone, and no page shows who did it - Severity: Medium
- Component: accountability, `NoticesCleared`
- Evidence: `docs/designs/notifications-cleanup.md:44`, `:64`, `:81`; `dashboard/handlers_bo.go:456`; `dashboard/handlers_tasks.go:29-43`; `pustaka/docs/product/open-questions.html:921-930`
- Attack path: A careless, compromised or malicious writable account clears "Since today" or "Everything". Failed-check and critical-review notices that others have not read leave their page and bell, with no undo. The design justifies this because "the event names who did it". But the event's subject is `notifications`, which is no product, and a Timeline lists only events whose subject is that product. The actor is therefore visible only through `GET /events`. The empty page says notices were cleared, but not by whom or when. After a partial clear, the design describes no trace on the page at all. OQ-37 (account roles) is open on this kind of right, and the design does not cite it.
- Remediation: Show the last clear on the page, empty or not: time, count, range and the actor's alias. Have the dialog state how many of the matching notices are unread by this browser. Cite OQ-37 in D-172 with the reason every writable account may clear.
- Effort: small

### SEC-3 The value 0 means "no bound", so one valid date clears everything - Severity: Medium
- Component: `NoticeClear`, `parseNoticeClear`
- Evidence: `docs/designs/notifications-cleanup.md:58`, `:83`; `dashboard/pagetime.go:29-39`
- Attack path: The page zone is configurable. With a UTC zone, `Before 1970-01-01` parses to `Until = 0`, which the event defines as unbounded. A request that should match nothing clears every notice up to `upto`. The button would show the full count, but a mistyped or direct POST fails towards the most destructive outcome. No range limit on the date is specified, unlike `days`.
- Remediation: Refuse dates outside a stated range, for example before 2000-01-01 or after tomorrow. Alternatively, carry an explicit mode in the payload so that "no bound" is never inferred from 0. Make `ClearNotices` refuse an unbounded range unless the mode is `all`. Add the UTC case to TC-1514.
- Effort: quick-win

### SEC-4 The "no more than a page has seen" guarantee rests on a client value - Severity: Low
- Component: `POST /ui/notices/clear`
- Evidence: `docs/designs/notifications-cleanup.md:42`, `:71`, `:83`
- Attack path: `upto` is an unsigned form field, and the store only caps it at the current highest seq. A signed-in caller can send a very large value and clear notices no page has shown. The POST also does not carry the count the person confirmed, so nothing on the server enforces "nobody clears a set whose size they did not see". This gives no privilege beyond "Everything", but the document states it as a guarantee.
- Remediation: Send the displayed count with the POST, and answer 409 with a refreshed count when the server's match differs. For `older`, also fix the cutoff time when the count is read. Otherwise, reword `:42` and `:83` as protection against accidents only.
- Effort: small

### SEC-5 No request body limit is specified for the new POST - Severity: Low
- Component: `bell_clear.go`
- Evidence: `docs/designs/notifications-cleanup.md:73-83`; compare `dashboard/handlers_aimswitch.go:48` and `dashboard/reviewnow.go:189`
- Attack path: A signed-in account can post a form far larger than five short fields need. Comparable handlers cap the body at 8 KB.
- Remediation: State `http.MaxBytesReader` at 8 KB before the form is parsed, and add an oversized case to TC-1515.
- Effort: quick-win

### SEC-6 The event would store a full account address where an alias is enough - Severity: Low
- Component: `NoticesCleared` payload
- Evidence: `docs/designs/notifications-cleanup.md:64`; `dashboard/model.go:275-281`; `dashboard/prflow.go:835`; `dashboard/handlers_tasks.go:29-43`
- Attack path: "As in D-082" means the session's email. It would sit permanently in an append-only stream that `GET /events` returns to every signed-in account, read-only ones included. Other operator actions store `actorAlias` instead (`dashboard/reviewnow.go:690`).
- Remediation: Store `actorAlias(email)`, and assert in TC-1511 that neither the text nor the actor contains an address.
- Effort: quick-win

No Critical or High finding is open, so this lens does not block approval.

Counts: Critical=0 High=0 Medium=3 Low=3
