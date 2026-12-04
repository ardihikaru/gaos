<!-- Round 2, 2026-12-04. Lens: security. Target: docs/designs/notification-bell.md (rev 2). Verbatim reviewer output. -->

# Security review: notification bell (`docs/designs/notification-bell.md`, rev 2)

## Paraphrase

### What this proposes

Every line the notifier is asked to deliver becomes one new append-only event, `NoticeRaised`. This covers all three entry points: `notifyTo`, `Notify` and `NotifyPR`. Quiet kinds are the only exception.

- **When it is written.** The event is written before any WhatsApp check, so it exists whether WhatsApp is off, unlinked, failing or working.
- **What it holds.**
  - A cleaned text. The cleaning strips bidirectional and control characters (BR-53), deletes URLs and folds whitespace. If the egress detectors fire on the raw or the cleaned text, the whole text is replaced by a fixed "withheld" sentence. The text is cut to 300 runes, then a card or PR suffix is added.
  - The notice kind in `Payload.Rule`, the card in `Payload.Task` and a PR reference in `Payload.Reason`.
  - `Event.Kind` is always `KindInfo`, so the floor's counter does not move.
- **Volume guards.** Two in-memory guards limit volume: a repeat of the same (product, kind, stored text) within 10 minutes is dropped, and at most 500 notices per product per UTC day are kept. Both reset at restart.
- **Store.** Three methods are added: `RaiseNotice`, `Notices` and `NoticesAfter`. They use a position index kept at the three places an event is appended. Replay mode refuses the write.
- **Back office.**
  - A new view at `/notifications` lists the newest 200 notices with card and PR links. PR links are validated with `parseRepo` and `n > 0` and built by `prPageURL`. The view is sent `no-store`.
  - A bell in `.bo-end` shows the unread count. The count is computed only when the request is signed in.
  - The read mark is a cookie, `gaos_notice_seen`. It holds a seq, only moves up, is clamped to the newest notice, and counts as 0 when it is above the newest notice. `POST /ui/notices/seen` sets it automatically when the page is visible. Sign-out expires it.
  - A new SSE name, `notice`, makes `live.js` re-fetch `GET /ui/notices/bell`.
- **Unchanged.** No schema change. WhatsApp sends the same bytes as before. Brain Town is not affected.

### How the existing system works, per this document

- **Notifier.** Today the notifier returns at once when WhatsApp is off or the product's group is unlinked. A send is recorded only as `ContactNotified` (alias, kind and outcome, never the text, D-088).
- **Event stream.** The stream is GAOS's append-only record (BR-04). It is persisted to ArcadeDB, reloaded at boot and fanned out as hints over a session-gated SSE stream.
- **Callers.** They write free text: model summaries, `err.Error()` strings, URLs, API client names, QA reasons. Some lines go to one person.
- **Back office.** Accounts have no per-product scope. Routes outside `publicPatterns` need a verified session. Non-GET requests marked cross-site are refused. The session cookie is `HttpOnly`, `SameSite=Lax` and `Secure` per `secureCookies()`.

## Trust boundaries

**Note on the rubric's premise.** The rubric says `signedIn()` accepts any cookie. That is out of date in this checkout. `signedIn` calls `sessionFrom` (`dashboard/auth.go:375-386`), which verifies the MAC, the expiry and the account (BR-55, `pustaka/docs/product/brd.html:1364`). The design's "only signed-in accounts" assumption is implementable.

| From → To | Authenticates | Authorises | Validates | If the far side fails |
|---|---|---|---|---|
| Browser → `/notifications`, `/ui/bo/notifications`, `/ui/notices/bell`, `POST /ui/notices/seen` | Verified session (`auth.go:616-634`) | Any back-office account, with no product scope | Cross-origin check on the POST (`auth.go:612,643-660`); `seq` clamped (design:273-274) | Sign-in page or 401 |
| Notifier callers (in-process; reached by bearer clients via `api_tasks.go:244-247` and Jenkins Basic via `unitresults.go:302,325`) → event store | Upstream: bearer or Basic (BR-52) | A bearer client is limited to its own products (BR-52, `brd.html:1361`) | §3.3 cleaner and screen; §3.4 guards | Logged; the work continues (design:144-147) |
| Store → browser over SSE | Session (`broker.go:116`) | Any account | A hint carries no text (`broker.go:32-42`) | Reconnect; the bell is re-read on `open` |
| Store → Brain Town | n/a | n/a | `Tap` filters event types (`braintown.go:309-313`) | n/a |
| Gateway, provider, ArcadeDB grants, edge, deploy | Not touched | | | |

## Round-1 findings: status

| Round 1 | Status in rev 2 |
|---|---|
| SEC-1 no secret screen | Resolved: §3.3 steps 1-3 mirror `screenDefectText` (`defects.go:312-321`), screening before the clip |
| SEC-2 unread computed signed-out | Resolved: design:262-264; TC-1062 |
| SEC-3 unbounded writes | Partly resolved: guards added, but see SEC-1 below |
| SEC-4 audience change | Resolved: design:100-104 |
| SEC-5 URLs in text | Resolved: §3.3 step 2; TC-1052 |
| SEC-6 PR link validator | Resolved: design:232-236, with `parseRepo` checked first (`repoid.go:49-59`) |
| SEC-7 mark survives sign-out | Resolved for an explicit sign-out (design:290-291); residual in SEC-4 below |
| SEC-8 route and cross-origin tests | Resolved: change 21, TC-1060 |

## Findings

### SEC-1 A bearer client can use up a product's daily notice cap and hide later failure notices from the bell - Severity: Medium
- Component: §3.4 volume guards, `raise`
- Evidence:
  - The repeat key is (product, notice kind, **stored text**), and the stored text includes the suffix ` · card <id>`. The cap is 500 per product per day, shared by every kind (design:175-177, 159-160, 124-125).
  - A bearer client with the `tasks` capability raises one `Notify` per new manual task, each on a new card: `dashboard/api_tasks.go:244-247` and `305-308`.
  - The only per-client throttle is "one write in flight" (`dashboard/api_v1.go:386-396`), so serial creation is not rate-limited.
  - After the cap trips, every later notice that day is dropped and only logged (design:179-180). That includes `unit:failure`, `e2e:failure` and `review:high`.
- Attack path:
  - A misbehaving or compromised API client creates manual-review tasks on its own product, about 500 in a day.
  - Each notice carries a different card id, so the repeat guard never fires.
  - Once the cap is reached, the bell and the Notifications page silently stop showing that product's real failure and review notices until UTC midnight.
  - On an instance with WhatsApp off, which is the case this design exists for (design:10-12), the bell is GAOS's only notice channel. The operator gets no signal that anything was suppressed, apart from a server log line.
  - Why Medium and not High: the actor is a provisioned, authenticated client limited to its own products (BR-52). WhatsApp delivery and the cards themselves are unaffected. The drop is logged.
- Remediation:
  - Give each notice kind its own budget, or reserve headroom for failure and review kinds, so no single kind can starve the rest.
  - Apply the repeat key to the caller's text **before** the suffix for kinds raised from outside the process (`KindReviewManual`).
  - When the cap first trips for a product on a given day, raise one visible notice: "N notices dropped today (cap)". A suppression then shows on the bell, not only in a log.
  - State how the repeat map is pruned, so its memory is bounded.
  - Extend TC-1055 so that 500 distinct-card manual notices do not suppress a later `unit:failure`.
- Effort: small

### SEC-2 A secret the detectors miss becomes permanent and cannot be redacted; the residual risk is not stated - Severity: Low
- Component: §3.3, §9, D-127
- Evidence:
  - The screen is a fixed detector list (`dashboard/egress.go:347-372`, `dashboard/prreview.go:156-171`).
  - The stored text includes `err.Error()` and model-written summaries (design:89-94).
  - The event is append-only (BR-04), persisted and reloaded at boot (design:57-59), and visible to every account (design:100-102).
  - §9 (design:427-435) does not name what happens when a detector misses.
  - A detector hit is not logged (design:156-157).
  - The same line still goes to WhatsApp unscreened (`dashboard/wa.go:326-343`).
- Attack path: An internal credential format that the detectors do not know (for example a vendor token echoed in a remote error) is stored permanently in a record with no redaction path. Today, with WhatsApp off, it is stored nowhere.
- Remediation:
  - State this residual risk in §9 and in D-127.
  - Log `notice: withheld (<detector name>)`, without the matched text, so a hit can be seen.
  - Record as an open question that a screen hit still leaves the same text going to WhatsApp unscreened. That is out of scope here; escalate it rather than fix it in this change.
- Effort: quick-win

### SEC-3 The `no-store` control covers the Notifications view, but the same text is also served without it - Severity: Low
- Component: §3.6 caching
- Evidence:
  - The design sets `no-store` for `notifications` only (design:244-245).
  - The same notice text appears on the product Timeline tab (design:239-240), which is built at `dashboard/handlers_bo.go:419-430`.
  - That tab's htmx response passes through `sheet` → `noStoreView` (`dashboard/urls.go:387-390`), whose list leaves out the product view (`dashboard/integrations.go:28`).
  - `GET /events` returns the whole stream as JSON (`dashboard/main.go:736`, `dashboard/handlers_tasks.go:29-44`) with no cache header (`dashboard/render.go:299`).
- Attack path: A shared or kiosk browser, or any intermediate cache, can keep the notice text (error words, model summaries, client names) after sign-out through the Timeline fragment or the `/events` JSON. The Notifications page does not leave that copy behind; the Timeline fragment and the JSON can.
- Remediation:
  - Either extend `no-store` to the product Timeline tab and to `GET /events`, or state in §3.6 why the control covers only the new view.
  - Add `no-store` to `GET /ui/notices/bell` for consistency.
- Effort: quick-win

### SEC-4 The read mark can be moved forward without the operator reading anything - Severity: Low
- Component: §3.8 read mark
- Evidence:
  - The mark is posted automatically on `load` when the page is visible (design:279-285).
  - The session cookie is `SameSite=Lax` (`dashboard/auth.go:507`), so it is sent on a top-level navigation from another site.
  - The automatic POST then comes from the GAOS origin itself, so the cross-origin check (`auth.go:648-659`) passes it.
  - The cookie name has no `__Host-` prefix (design:268).
  - The mark is not tied to an account. Sign-out clears it (design:290-291), but a 12-hour session expiry (BR-55) does not.
  - Design:270 does not say how a negative value is treated.
- Attack path:
  - A link or popup on any site navigates a signed-in operator to `/notifications` and closes it. Every notice is then marked seen.
  - On a shared browser whose session expired rather than being signed out, the next account inherits the mark.
  - A host on a sibling subdomain can set the cookie.
  - Each of these hides unread warnings. The notices themselves stay intact.
- Remediation:
  - Name the cookie `__Host-gaos_notice_seen` when `secureCookies()` is on.
  - Bind the mark to the account by carrying an HMAC of the session email and treating a mismatch as 0.
  - Treat a negative value as malformed.
  - Either accept the navigation case explicitly in §3.8 or mark notices seen only on an operator action.
  - Add these cases to TC-1059.
- Effort: small

### SEC-5 The suffix, `Ref` and `Card` skip the §3.3 cleaner - Severity: Low
- Component: §3.2 and §3.3 step 5
- Evidence:
  - The suffix is appended after cleaning and screening (design:158-160).
  - It is built from caller-supplied `owner`, `repo` and card id (design:122-129; `dashboard/notify.go:299-311`), which come from PR rows (`dashboard/bundles.go:518`).
  - `Ref` is stored as given. Only the link is validated (design:232-236).
- Attack path: Nothing is exploitable today. Output is HTML-escaped (TC-1061), and the link requires `parseRepo` to succeed. The risk is a future caller that passes an unvalidated `owner` or `repo`: its control characters or newlines would then reach the stored text unchecked, while the design says the stored text is always cleaned.
- Remediation:
  - Run `stripBR53` over the suffix, or build the suffix and `Ref` only when `parseRepo(owner+"/"+repo)` succeeds.
  - Cap the length of `Ref` and `Card`.
- Effort: quick-win

## Checked and found sound

- **Session gating.** All four new routes are back-office routes. Signed-out callers are refused by the gate, page routes get the sign-in page (`auth.go:616-633`), and `View.Unread` is computed only when signed in (design:262-264).
- **SSE.** Hints carry no text (`broker.go:32-42`). The stream ends when the session expires (`broker.go:161-166`).
- **Brain Town.** `Tap` admits only `ProductCreated`, `TaskPlanned` and `TaskMoved` (`braintown.go:309-313`).
- **PR links.** The design checks `parseRepo` first, so `prPageURL`'s unvalidated fallback (`repoid.go:152-157`) is never reached.
- **Bearer path text.** The Jenkins-route texts are constants (`unitresults.go:302,325`). The bearer route's text names only the client (`api_tasks.go:308`).
- **Published docs.** Change 27 adds a single paragraph and exposes no new hostname or topology.
- **Reviewer reach.** This design does not change reviewer reach. Change 24 edits a rule file's counts only.

Counts: Critical=0 High=0 Medium=1 Low=4

---

## Author's triage (round 2)

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| SEC-1 A bearer client can use up a product's daily notice cap | Medium | PROPOSE FIX | cap per (product, kind); one visible cap notice; repeat-map eviction stated; TC-1065 |
| SEC-2 A secret the detectors miss becomes permanent | Low | PROPOSE FIX | §9 residual risk; `notice: withheld` log; WhatsApp unscreened escalated in D-128 |
| SEC-3 The `no-store` control covers only the new view | Low | ESCALATE | bell and seen responses get `no-store`; the Timeline fragment and `GET /events` are pre-existing and escalated in D-128 |
| SEC-4 The read mark can be moved forward without the operator reading anything | Low | PROPOSE FIX | `__Host-` prefix, negative = malformed, navigation case accepted in §3.8; account binding DECLINED (§7) |
| SEC-5 The suffix, `Ref` and `Card` skip the cleaner | Low | PROPOSE FIX | §3.3 step 6 |
