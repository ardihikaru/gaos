<!-- Round 1, 2026-12-04. Lens: security. Target: docs/designs/notification-bell.md (rev 1). Verbatim reviewer output. -->

# Security review: notification bell (`docs/designs/notification-bell.md`)

## Paraphrase

### What this proposes

Every line the notifier is asked to send becomes one new append-only event, `NoticeRaised`. The event is written before any WhatsApp check, so it exists whether WhatsApp is off, unlinked, failing or working. It carries:
- the line's text, capped at 300 runes, with a card or PR reference added and no URL;
- the kind as `KindInfo`, so the floor's counter does not move;
- the notice kind in `Payload.Rule`, the card in `Payload.Task` and `owner/repo#n` or `#n` in `Payload.Reason`.

Quiet kinds (`automation:routine`) are not recorded. A failed write is logged and never fails the work.

Three store methods (`RaiseNotice`, `Notices`, `NoticesAfter`) sit on an in-memory index. Replay mode refuses the write.

The back-office bar gets a bell with an unread count, computed on every page render from a per-browser cookie `gaos_notice_seen`. That cookie holds the highest notice number seen, and a POST sets it when the page loads; the number only moves up and is capped at the newest notice.

A new back-office view (`/notifications`, `/ui/bo/notifications`) lists the newest 200 notices, with a product filter, links to the card and the GitHub PR, and `no-store` caching. A bell fragment route (`/ui/notices/bell`) and an SSE event named `notice` refresh the bell live. There is no schema change and no migration, and Brain Town does not receive the new event.

### How the existing system works, per this document

The notifier has three entry points (`notifyTo`, `Notify`, `NotifyPR`). Each returns at once when WhatsApp is off or the product's group is not linked. A successful send is recorded as `ContactNotified`, which holds the alias, the kind and the outcome, and never the text (D-088).

The event stream is GAOS's append-only record (BR-04). It is saved to ArcadeDB, reloaded at boot, and broadcast as small hints over `GET /events/stream`. Back-office routes are every route not listed in `publicPatterns`, so the gate refuses signed-out callers. A POST that the browser marks as cross-origin is refused. The session cookie is `HttpOnly`, `SameSite=Lax` and `Secure`, as `secureCookies()` decides.

## Trust boundaries

| From → To | What authenticates it | What authorises it | What validates it | If the far side fails |
|---|---|---|---|---|
| Operator browser → dashboard (new routes) | Signed session cookie, checked against its MAC, expiry and account (`dashboard/auth.go:380-396`, BR-55 `brd.html:1364`). **Note:** the rubric says `signedIn()` accepts any cookie. In this checkout that is out of date: `sessionFrom` checks the cookie's signature (MAC), and `TestEveryRouteIsClassified` sends a forged cookie and expects 401 (`auth_test.go:359-373`). | Any back-office account. There is no per-product scope in `auth.go`. | The cross-origin check covers `POST /ui/notices/seen` (`auth.go:612`, `643-660`). The `seq` value is clamped to the newest notice. | Not applicable |
| Notifier callers → event store (new write path) | In-process | None. Any caller of `Notify`/`NotifyPR`/`notifyTo` writes. | 300-rune cap only (design:57-58). No secret screen, no bidirectional-character strip. | Logged; the work goes on (design:109-111) |
| Dashboard → browser over SSE | Session (`broker.go:116`) | Any account | Hint has only seq, type, kind, product and task (`broker.go:32-42`). **No text crosses this boundary.** | Client reconnects with `Last-Event-ID` |
| Event store → Brain Town | Not applicable | Not applicable | `Tap` lets only three event types through (`braintown.go:309-313`). This filter, not `mapEvent`, is what actually keeps `NoticeRaised` local. | Not applicable |
| Public edge / gateway / ai-manager / deploy | Not touched by this design | | | |

## Findings

### SEC-1 Notice text is stored permanently without the secret screen GAOS applies to other untrusted stored text - Severity: Medium
- **Component:** `notify.go` `raise`, and the `NoticeRaised` record
- **Evidence:**
  - The design claims the text holds only a repository, a PR number, a short hash and a card id (`docs/designs/notification-bell.md:80-82`). The callers put more into it:
    - a model-written summary (`dashboard/automationplanner.go:847`);
    - a raw `err.Error()` (`dashboard/automationplanner.go:825`);
    - an outside API client's name (`dashboard/api_tasks.go:308`);
    - QA reasons (`dashboard/qajobs.go:518`, `dashboard/testplanner.go:195`).
  - `wa.Send` does not screen text (`dashboard/wa.go:326-342`).
  - The established pattern for untrusted text that GAOS stores is to strip bidirectional characters and run the secret screen, withholding the text on a hit (`dashboard/defects.go:310-321`; BR-53 at `pustaka/docs/product/brd.html:1362`).
  - The design applies only a length cap (design:57-58, 91-92).
- **Attack path:**
  - Someone whose text reaches a model (for example a PR author) gets it to echo a credential-shaped string into the planner summary.
  - The line is now written to an append-only stream that cannot be redacted (BR-04, `brd.html:1229`).
  - Every account sees it on the Notifications page and the Timeline tab, and it is reloaded at every boot.
  - Today the same text reaches only a WhatsApp chat. After this change it becomes a permanent GAOS record, and it is also recorded on instances where WhatsApp is off.
  - **Why Medium:** I rate this Medium rather than High because I found no demonstrated secret-bearing path. `ghError.Error()` is status-only (`dashboard/github.go:335`).
- **Remediation:**
  - In `raise`, run `stripBR53` and `screenBody` on the text before `RaiseNotice`.
  - On a hit, store a fixed sentence such as "notice withheld: the text matched a secret detector", keeping kind, card and ref.
  - Add a test for this.
  - Correct the claim at design:80-82 to list the real sources: model output, error strings, client names.
- **Effort:** quick-win

### SEC-2 The unread count is computed for signed-out requests; only the template keeps it hidden - Severity: Medium
- **Component:** `newView`, `View.Unread`
- **Evidence:**
  - The design sets `Unread` in `newView` unconditionally (design:189-191).
  - `newView` also runs for public routes: `GET /{$}` (`dashboard/handlers_tasks.go:18`), `GET /ui/needs` (`dashboard/handlers_bo.go:921`), and failed login (`dashboard/handlers_bo.go:72`).
  - The neighbouring `needsCount` returns 0 when signed out (`dashboard/handlers_bo.go:740-743`).
  - Today the bell would be hidden only because `.bo-end` sits inside `{{if .BO}}` (`dashboard/templates/backoffice.html:46-47,128`).
- **Attack path:**
  - Today: a signed-out caller makes the server do one store read per request on public routes.
  - Later: any template that prints `.Unread` outside `.BO`, for example in `needs-oob` or the top bar, tells an unauthenticated visitor how active the instance is.
  - **Why Medium:** I picked Medium over Low because the authorisation control is implicit, held only by the template.
- **Remediation:**
  - Compute `Unread` only when `v.SignedIn`, as `needsCount` does.
  - Add a test that the signed-out `GET /` and `GET /ui/needs` carry no count.
- **Effort:** quick-win

### SEC-3 A new write to the append-only store on every notifier call, with no limit of its own - Severity: Medium
- **Component:** `raise` and the event store
- **Evidence:**
  - Today, with WhatsApp off or unlinked, every entry point returns before any store write (`dashboard/notify.go:85,252,277`). After the change every call writes an event (design:91-92).
  - Outside callers can trigger these calls:
    - bearer clients (`dashboard/api_tasks.go:305-308`);
    - the Jenkins unit-results route (`dashboard/unitresults.go:302,325`).
  - The stream has no retention (BR-04). It is fully scanned on every SSE reconnect (`dashboard/broker.go:140-146`) and reloaded at boot.
  - The design calls its volume claim "Assumption, not measured" (design:317-319).
  - **Why Medium:** I picked Medium over Low because the limit is unverified by the design's own admission.
- **Attack path:** A misbehaving or compromised bearer client, or a looping Jenkins job, causes repeated notifier calls. The stream now grows on instances where none of those calls were written before. This raises boot time, catch-up cost and storage without limit.
- **Remediation:**
  - In `raise`, drop repeats of the same (product, kind, ref, card, text) within a window, or cap notices per product per day.
  - Log the count of dropped notices.
  - State the cap in the design and test it.
- **Effort:** small

### SEC-4 Directed notices become visible to every back-office account - Severity: Low
- **Component:** `notifyTo` and `route`
- **Evidence:**
  - `notifyTo` carries messages to a chosen person (`dashboard/testplanner.go:343`; `dashboard/notify.go:84-95`).
  - `route` and `viaTracker` send to an individual or a tracker person (`dashboard/notify.go:61-80,225-247`).
  - Back-office accounts have no per-product scope (`dashboard/auth.go`).
  - The design raises every line globally (design:94-98) and does not mention this change of audience.
- **Attack path:** A line meant for one person is now readable by every account and stays in the record forever. The content is low-sensitivity today; the risk is in future callers.
- **Remediation:**
  - State the change of audience in §3.1 and in D-127.
  - Add a rule that a notifier line must never contain anything that only its recipient may see.
- **Effort:** quick-win

### SEC-5 "No URL in the stored text" is not true for every caller - Severity: Low
- **Component:** §3.3, test 4
- **Evidence:**
  - The design says the stored text has no URL baked in (design:120-122), and test 4 checks only the suffix path (design:266-267).
  - Callers put URLs in the text itself (`dashboard/autofixpr.go:450`, `dashboard/automationplanner.go:849`).
  - A transport error's message can carry the request URL (`dashboard/automationplanner.go:825`).
- **Attack path:** None directly; the links are escaped and rendered as plain text. The problem is that a security claim in the design is false, so a later reviewer will rely on it.
- **Remediation:** Either strip lines that start with `http` from the caller's text in `raise`, or reword §3.3 to say that only the added suffix carries no URL. Make test 4 cover a caller URL.
- **Effort:** quick-win

### SEC-6 The PR link is rebuilt from a stored string without a named validator - Severity: Low
- **Component:** `buildNotices` link rendering
- **Evidence:**
  - The view rebuilds `Ref` (`owner/repo#n`) into a GitHub link "when the repository is a GitHub repository" (design:171-173), without naming the check.
  - Owner and repo come from PR rows and card keys (`dashboard/bundles.go:518`); `githubPRURL` does no validation (`dashboard/publicurl.go:43-48`).
  - `ghOwnerRepo` exists for exactly this check (`dashboard/notify.go:140`).
- **Attack path:** A malformed owner or repo value, such as one with path segments, gives a link to an unintended `github.com` path. The host cannot change, so this is low risk.
- **Remediation:**
  - Name the parser: `ghOwnerRepo` plus `n > 0`, else no link.
  - Build the link only through `githubPRURL`, with `rel="noopener noreferrer"`.
  - Cover the malformed case in test 12.
- **Effort:** quick-win

### SEC-7 The read-mark cookie survives sign-out - Severity: Low
- **Component:** §3.7 read mark
- **Evidence:**
  - The cookie lives one year (design:205-206). Sign-out clears only the session and tenant cookies (`dashboard/handlers_bo.go:115-118`).
  - Sessions are per account and verified (BR-55), so a per-account mark is possible, contrary to the reason given at design:209-211 and 298-300.
- **Attack path:** On a shared browser, the next account inherits the previous account's mark. Notices that account has never seen show as read, which hides a warning such as a failed check.
- **Remediation:** Clear `gaos_notice_seen` in `handleLogout`, or bind the mark to the account by naming or keying the cookie per session email.
- **Effort:** quick-win

### SEC-8 The change list leaves out the route-classification and cross-origin tests - Severity: Low
- **Component:** §4, §5
- **Evidence:**
  - `TestEveryRouteIsClassified` fails on any GET route missing from `readOnlyGET` (`dashboard/auth_test.go:259-297,365-368`). `GET /notifications` and `GET /ui/notices/bell` must be added there.
  - The cross-origin POST test (`dashboard/auth_test.go:419-450`) does not name `POST /ui/notices/seen`.
  - Neither file is in the change list (design:228-251), and test 11 checks only the session (design:278-279).
- **Attack path:** None today; the suite fails safe. The risk is that the implementer "fixes" the failure by loosening the list instead of classifying the route.
- **Remediation:**
  - Add `dashboard/auth_test.go` to §4, with the two `readOnlyGET` entries and their reasons.
  - Add a test that `POST /ui/notices/seen` is refused when cross-origin.
- **Effort:** quick-win

## Checked and found sound

- No notice text goes out over SSE (`dashboard/broker.go:32-42`).
- Brain Town ignores the event at `Tap` (`dashboard/braintown.go:309-313`).
- The new routes are back-office routes, and page routes get the gate's sign-in page (`dashboard/urls.go:79-85`).
- The cookie has the same attributes as the session cookie (`dashboard/auth.go:505-508`).
- D-088's "never in an event" covers the contact registry, and the design stores no alias or destination (`dashboard/notify.go:95,260,313`).

Counts: Critical=0 High=0 Medium=3 Low=5

---

## Author's triage (round 1)

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| SEC-1 Notice text stored without the secret screen | Medium | PROPOSE FIX | §3.3: stripBR53 + screenBody, withheld sentence; TC-1053 |
| SEC-2 The unread count is computed for signed-out requests | Medium | PROPOSE FIX | only when signed in; TC-1062 |
| SEC-3 A new write on every notifier call, with no limit | Medium | PROPOSE FIX | §3.4 repeat window and daily cap; TC-1055 |
| SEC-4 Directed notices become visible to every account | Low | PROPOSE FIX | audience change stated; D-127 rule |
| SEC-5 "No URL in the stored text" is not true for every caller | Low | PROPOSE FIX | URLs stripped from the whole text; TC-1052 |
| SEC-6 The PR link is rebuilt without a named validator | Low | PROPOSE FIX | `parseRepo` + `n > 0` + `prPageURL`, `rel="noopener noreferrer"`; TC-1061 |
| SEC-7 The read-mark cookie survives sign-out | Low | PROPOSE FIX | logout expires it; TC-1059 |
| SEC-8 Route-classification and cross-origin tests missing | Low | PROPOSE FIX | change 21; TC-1060 |
