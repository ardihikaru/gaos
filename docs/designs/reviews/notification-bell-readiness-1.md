<!-- Round 1, 2026-12-04. Lens: readiness. Target: docs/designs/notification-bell.md (rev 1). Verbatim reviewer output. -->

# Readiness review: `docs/designs/notification-bell.md`

**Paraphrase.** Every line handed to the notifier's three entry points is first recorded as a new `NoticeRaised` event, before any WhatsApp check. The event holds the text, the kind, the card and the pull-request reference. A bell in the back-office bar shows the unread count, based on a read-mark cookie. It opens a new global view, `/notifications`, and a new SSE hint name, `notice`, refreshes both the bell and the page live.

I checked the claims against the checkout. Most anchors are right: `notify.go:84/251/276`, the three event-append sites (`store_mem.go:532`, `conversation.go:747`, `store_arcade.go:2137`), `fold.go:439-450`, `sseName`, `publicPatterns`, `crossOriginOK`, `noStoreView`, `pageViews`, and `templates/*.html` parsed by glob (`render.go:55`). The event-model decision (§3.1), the Brain Town analysis and the alternatives (§6) hold up. The findings below are about what the implementer would still have to decide, and about files the change will touch that the list does not name.

---

### Two existing tests will fail and their files are not in the change list - Severity: Major
- Affected scope: §4 change list; §3.5 (the `pageViews` entry); §3.6–3.7 (the new GET route)
- Finding: Adding `{"notifications", …}` to `pageViews` and registering `GET /ui/notices/bell` breaks two tests in files the change list does not name:
  - `dashboard/urls_test.go:233` hard-codes `len(pageViews) + 3 == 14` ("eleven views…"). With the new view it becomes 15 and the test fails.
  - `dashboard/auth_test.go:259-297` (`readOnlyGET`, enforced at `auth_test.go:366-367`) fails for every GET pattern not on its list. `GET /notifications` and `GET /ui/notices/bell` are not on it.
  
  An implementer under a write allowlist hits a red suite and cannot fix it without touching unapproved files. §5 says these tests are "unaffected", which is not true.
- Recommendation: Add `dashboard/urls_test.go` (the count becomes 15, the message "twelve views") and `dashboard/auth_test.go` (two `readOnlyGET` entries, with their reason strings written out) to §4. List both under "Existing tests that change" in §5.

### The version bump misses its source of truth, `pustaka/docs/assets/toc.js` - Severity: Major
- Affected scope: §4 row 21
- Finding: `README.md:12` names `pustaka/docs/assets/toc.js` as where the product version lives. `dashboard/external_inbox_test.go:894-900` reads the semver from that file and checks the static `?v=` against it. Row 21 bumps `page.html` to v0.85.0 but leaves `toc.js` at 0.84.5, so the static-asset test fails. The changelog already records this exact slip twice (v0.84.3, v0.84.5).
- Recommendation: Add `pustaka/docs/assets/toc.js` to row 21. State the verification: `go test ./dashboard -run <the static-asset test name>` passes.

### The notice text, the `ref` argument and `noticeRef` are specified in contradictory ways - Severity: Major
- Affected scope: §3.2 table (rows for `notifyTo` and `Notify`); §3.1 Payload.Reason; §3.3
- Finding: Three things are left open:
  1. **The ref for card-based notices.** The table says `notifyTo`/`Notify` pass ref `""`, then in the same cell says "ref from `prKeyParts(t.DedupKey)` when it parses". It also does not say whether the `plannerSourcePR` remapping that `cardLines` applies first (`notify.go:46-48`) is part of this.
  2. **What `noticeRef` returns.** §3.3 says `noticeRef(owner, repo, num, cardID)` builds the suffix "once" for both the WhatsApp line and the notice. But `Notify` always writes `· card <id>` (`notify.go:260`), while `NotifyPR` puts `· owner/repo#n` ahead of `· card` (`notify.go:298-312`).
     - If `Notify` passes the parsed owner/repo/num into `noticeRef`, its WhatsApp line changes, which §7 forbids.
     - If it passes only `cardID`, the notice says `· card X` while `Payload.Reason` carries `owner/repo#n`.
  3. **Who appends the suffix.** `raise(ctx, productID, kind, text, ref, cardID)` gets no owner/repo/num, so it cannot call `noticeRef` itself. Nothing says whether callers pass `text` already suffixed, or whether `raise` builds the suffix from `ref`/`cardID`. It is also unclear whether the 300-rune cap applies before or after the suffix; test 5 implies after, which can cut off the reference.
  
  Two engineers will produce different stored text and different `Reason` values.
- Recommendation: Give a per-entry-point table of exact outputs: the stored `Text`, `Payload.Reason` and `Payload.Task` for `notifyTo`, `Notify` and each of `NotifyPR`'s three suffix branches. Give `noticeRef`'s exact signature and its contract for each caller, and state that `Notify`'s WhatsApp output is byte-for-byte unchanged. Say which function appends the suffix, and whether the cap applies to `text` alone or to `text + suffix`.

### A filtered or truncated Notifications page marks unseen notices as read - Severity: Major
- Affected scope: §3.5 (Filter, List); §3.7 (`hx-vals seq` = "max seq on the page"); §3.8 (pane refresh)
- Finding: The read mark is one global sequence number, and `NoticesAfter` counts across all products. The page posts the highest seq it shows. So:
  - Opening `?product=p-1` clears the unread state of every other product's notices with a lower seq, even though the operator never saw them.
  - With more than 200 unread notices, the ones beyond the first 200 are marked read without being shown.
  
  The filter is also under-specified:
  - The doc does not say whether it is carried in `BOView.Filter`. `live.js` `where()` reads `data-filter`, and `refreshPane` needs a URL to call; neither is given.
  - The `urls.go` `address` function has no notifications case, so `?product=` drops out of the pushed URL.
  - The source of "products with at least one notice" is not given: a scan of the whole index, or of the 200 shown.
- Recommendation: Decide and write down one rule, for example "only the unfiltered view posts `seen`" or "a filtered view posts nothing". Specify the `BOView` field that carries the filter, the `address` case, the exact refresh URL `live.js` builds, and the store call that lists the products for the select.

### The bell is not refreshed when the stream reconnects from scratch - Severity: Major
- Affected scope: §3.8, last bullet
- Finding: The doc relies on `Last-Event-ID` for catch-up. But after a `CLOSED` error, `live.js:336-341` creates a new `EventSource`, which sends no `Last-Event-ID`. Catch-up is also capped at `sseCatchUpMax` (`broker.go:147`). The existing `open` handler re-fetches only `ui/needs` (`live.js:328`). A notice raised while the stream was down leaves the badge stale until the next mutation re-renders the sheet.
- Recommendation: In the `open` handler, also `get("ui/notices/bell")`, the same way `ui/needs` is fetched, and say so in §3.8.

### No phases, exit conditions or verification commands - Severity: Major
- Affected scope: §4, §5 (whole plan)
- Finding: The 22 changes come as one flat list with no order or checkpoints. Dependencies that exist are not stated:
  - The event constant, catalog test and model doc must land together (BR-05).
  - The `Store` methods must exist before `notify.go` calls `RaiseNotice`.
  - The templates depend on `View.Unread` and `BOView.Notices`.
  
  No change carries a command and expected result. "The implementation runs the whole suite" names no command. Several changes have no check at all:
  - The `live.js` listener (the repo already asserts on `live.js` content from Go tests, e.g. `needs_test.go`).
  - The CSS.
  - The four doc pages.
  - The boot-path index. Test 6's "ArcadeStore-shaped restore" does not name the existing `arcadeTestTarget` / `NewArcadeStoreFor` pattern (`assign_test.go:257-269`), or that it skips without ArcadeDB.
- Recommendation: Split the work into phases with exit commands. For example:
  1. Event + catalog + fold + model doc: `go test ./dashboard -run 'Catalog|Fold'`.
  2. Store + index: tests 6–8.
  3. Notifier: tests 1–5.
  4. Routes, views and templates: tests 9–12, `TestEveryRouteIsClassified`, `TestADeepURLRendersThePage`, `TestEveryHtmxLinkHasAPageHref`.
  5. Docs and version: the static-asset test.
  
  Finish with `cd dashboard && go vet ./... && go test ./...`. Add a test asserting the `notice` listener and the `ui/notices/bell` fetch in `live.js`.

### QA case IDs are not allocated and the totals are not stated - Severity: Major
- Affected scope: §5, last paragraph; §4 row 19
- Finding: The QA plan registers each case by ID, as a table row (`qa-test-plan.html:1125-1130`) plus a scenario section quoting the failure messages (`:5098-5105`). The doc names 12 tests but allocates no IDs. The highest in use is TC-1048, so the next free are TC-1049 to TC-1060. "The totals moved by 12" gives neither the current nor the new totals. Two implementers will number and count differently, and the `// TC-nnnn` comments in the Go tests will not line up with the plan.
- Recommendation: Map tests 1–12 to TC-1049 to TC-1060 explicitly. State each case's Positive/Negative class and the before and after values of every total the plan prints.

### The counts for routes, handlers and call sites do not follow from the text - Severity: Nit
- Affected scope: §3.2 ("The 14 call sites"); §4 rows 6 and 10 ("the three handlers", "three routes")
- Finding: 
  - **Routes and handlers:** Only two new routes are specified: `GET /ui/notices/bell` and `POST /ui/notices/seen`. `/notifications` comes from `pageViews` (`main.go:724-726`), and `/ui/bo/notifications` goes through the existing `handleBOView`. So "three routes" and "three handlers" do not add up.
  - **Call sites:** The quoted grep returns 13 lines outside `notify.go`, one of which is the `notifyIf` definition. It also misses the callers that go through function-typed fields: `autofixpr.go:450`, `automationplanner.go:825/855`, `defecttriage.go:798`, `prreview.go:410`, `prrevision.go:991`, `testplanner.go:195/343`.
  
  The conclusion ("all go through the three") still holds.
- Recommendation: Name the routes and handlers one by one, and replace "14" with the real list or drop the number.

### The "no URL" claim does not hold for caller-written text - Severity: Nit
- Affected scope: §3.3; §5 test 4
- Finding: `autofixpr.go:450` puts `rec.URL` (the pull request's URL) into `text`. So stored notices can contain `http` even though the suffix carries none. Test 4 only covers the suffix.
- Recommendation: Narrow the claim to "the suffix adds no URL", or say how caller-written URLs are handled.

### Smaller precision gaps - Severity: Nit
- Affected scope: §3.4, §3.6, §3.7, §1, §4 row 4
- Finding: 
  - **Performance claim (§3.4):** `Notices` with a product filter walks `noticeAt` until it has `limit` matches. That is O(number of notices), not O(log n + limit).
  - **Clamp (§3.7):** "clamps to the store's current highest notice seq" has no store method behind it.
  - **Nested out-of-band swap (§3.6):** `backoffice.html:146-148` says the app never nests one out-of-band element inside another. The doc does not say the in-sheet bell and `bell-oob` share an inner template without `hx-swap-oob`.
  - **Signed-out renders (§3.6):** `newView` computes `Unread` even for signed-out renders.
  - **Line drift:**
    - The `· PR #n` line is at `notify.go:310-311`, not 316-317.
    - The `contacts` case is at `handlers_bo.go:275-277`.
    - `contacts.go:90-96` is `notifyKinds`, not `notifyKindDocs`.
  - **Docs (§4 row 4):** `pustaka/docs/architecture/graph.html:147-152` keeps a per-version "adds N events" paragraph, and it is not in the change list.
- Recommendation: Fix the complexity claim; specify the max-seq read (for example `Notices("",1)`); name a shared `bell` template; compute `Unread` only when signed in; correct the anchors; add the `graph.html` paragraph to row 4.

---

Counts: B=0 M=7 N=3

---

## Author's triage (round 1)

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| Two existing tests will fail and their files are not in the change list | Major | PROPOSE FIX | changes 21, 22 |
| The version bump misses `pustaka/docs/assets/toc.js` | Major | PROPOSE FIX | change 26 |
| The notice text, the `ref` argument and `noticeRef` are contradictory | Major | PROPOSE FIX | §3.2 table; cap before the suffix |
| A filtered or truncated page marks unseen notices as read | Major | PROPOSE FIX | filter dropped; past-200 rule written |
| The bell is not refreshed when the stream reconnects from scratch | Major | PROPOSE FIX | `open` fetch |
| No phases, exit conditions or verification commands | Major | PROPOSE FIX | §6 |
| QA case IDs are not allocated and the totals are not stated | Major | PROPOSE FIX | TC-1049…TC-1062; 1 039 → 1 053, 891 → 905 |
| The counts for routes, handlers and call sites do not follow | Nit | PROPOSE FIX | named |
| The "no URL" claim does not hold for caller-written text | Nit | PROPOSE FIX | URLs stripped from the whole text |
| Smaller precision gaps | Nit | PROPOSE FIX | highest seq from `NoticesAfter`; shared `bell` template; graph.html change 5 |
