<!-- Round 3, 2026-12-04. Lens: readiness. Target: docs/designs/notification-bell.md (rev 3). Verbatim reviewer output. -->

# Readiness review: `docs/designs/notification-bell.md` (rev 3)

**Paraphrase.** Every non-quiet line passed to `notifyTo`, `Notify` or `NotifyPR` is recorded first as a new `NoticeRaised` event. This happens before any WhatsApp check, and the record goes through a guard (repeats and a per-kind daily cap), a 256-slot queue and one worker. The stored text is one line: control characters stripped, URLs removed, screened for secrets, clipped, with its suffix kept. A cookie holds the read mark as `<epoch>.<seq>`, and a bell in the back-office bar counts the notices after it. `/notifications` lists the newest 200. The page marks them seen when it is visible, and a new SSE name, `notice`, refreshes the bell or the page.

**Round-2 items.** All round-2 items are fixed in rev 3:
- D-128, v0.86.0 and TC-1057…TC-1071 are all free on `e5a0015`. The decision log has 126 entries (`decision-log.html:18`), and the next free TC is TC-1057.
- Phase 1 now compiles.
- `appendLoaded` gives TC-1058 a real mechanism (`newProjection`, `store_mem.go:300`, starts with no events).
- The count returned by the seen POST is stated.
- The guard's state is named.

**Checks that held:**
- The file-count arithmetic in §4 gives 35.
- 15 TCs means 1 047 → 1 062 cases and 899 → 914 Go tests.
- The phase 2 count of 9 is right: 8 `TestBell*` tests plus `TestANilNotifierIsSilent`.
- These anchors are accurate: `notify.go`, `fold.go:439-450`, `store_mem.go:509-534`, `store_arcade.go:670-682` and `:2126-2142`, `broker.go:46-55`, `live.js:92-97` and `:317-343`, `chrome.html:63-67`, `backoffice.html:128-136`, `handlers_bo.go:57-125` and `:275` and `:444`, `urls.go:31-36` and `:387-390`, `integrations.go:27-28`, `auth.go:505-524`, `urls_test.go:233`, `external_inbox_test.go:893-909`.

---

### Phase exits 1 and 3 do not check what they claim, and no phase before 5 runs the existing suite - Severity: Major
- Affected scope: §6 phases 1–3
- Finding:
  - **The phase 1 pattern names a test that does not exist.** Phase 1's exit pattern includes `TestTheCatalog`, and no test has that name. The catalog tests in `dashboard/events_test.go` are `TestEveryEmittedEventIsInTheClosedCatalog` (`:68`) and `TestTheUnemittedNamesAreExactlyTheOnesStillOwedToLaterModules` (`:96`). The first one is the BR-05 check that fails when an emitted name is missing from `catalog`, and phase 1 never runs it. The second only walks `catalog` (`:126`), so it cannot notice a `NoticeRaised` that was left out.
  - **Two exits have no count.** §6 says every exit must report "the named number of `--- PASS` lines", but phases 1 and 3 just say "those tests pass" and "all pass". Phase 1 should be 4 and phase 3 should be 8.
  - **A count would be affected by subtests.** If an implementer uses `t.Run`, `-v` also prints indented `--- PASS` lines for the subtests, so the count rule needs to say "top-level".
  - **The existing tests run only at phase 5.** Phase 2 makes `raise` the first statement of all three entry points. Every existing notifier test now appends an extra event, synchronously, because `noticeQ` is nil. That includes `notify_test.go`, `notices_test.go`, `notify_links_test.go` and the fixtures in `pullrequests_test.go`, `unitpoll_test.go` and `unitresults_test.go`. A regression there would only show up at phase 5, so phases 2 and 3 do not leave the tree in a known-good state.
- Recommendation:
  - Phase 1: `-run '^(TestNoticesAfterAndNewestFirst|TestNoticeIndexIsRebuiltAtBoot|TestEveryEmittedEventIsInTheClosedCatalog|TestTheUnemittedNamesAreExactlyTheOnesStillOwedToLaterModules)$'` → 4 top-level passes.
  - Phase 3: state 8.
  - Add `go test .` in `dashboard/` to the exits of phases 1–3.

### A notifier built as a literal has nil guard maps and no queue; who creates `noticeQ`, and its type, are not stated - Severity: Major
- Affected scope: §3.2 (`noticeQ`, `runNotices`), §3.4 (`noticeGuard`), §4 changes 9 and 11
- Finding:
  - **The maps are nil in every existing literal.** `noticeGuard` has three maps (`recent`, `count`, `dropped`). Its zero value is what every `&notifier{…}` literal produces: `main.go:527`, `notify_test.go` (2), `notices_test.go:51,85`, `notify_links_test.go` (2) and `api_tasks_test.go`. Step 4, `recent[key] = …`, then panics on a nil map. Step 1 "clears" `count` and `dropped`, which leaves them nil. The document never says where the maps are made.
  - **The queue's creation is open.**
    - Change 11 lists `go nt.runNotices(ctx)` but not where `noticeQ` is made.
    - If `runNotices` makes it, that write races with `raise` reading it.
    - The channel's element type is never named, even though it must carry the product id and the `NoticeIn`.
  - **The direct path has no context.** `raise(productID, kind, text, suffix, ref, card string)` takes no `ctx`, yet when `noticeQ` is nil it "calls `RaiseNotice` directly". Which context and timeout that call uses is not stated.
  - **Shutdown is not specified.** It is not said what happens to queued notices when `ctx` ends. They could be drained or dropped, and after the worker exits, `raise` keeps filling the channel and counting `queue` drops.
- Recommendation:
  - `raise` makes the guard's maps lazily under `mu`.
  - The literal at `main.go:527` sets `noticeQ: make(chan queuedNotice, 256)`, with `type queuedNotice struct{ productID string; in NoticeIn }` in `bell.go`. `runNotices` only receives from it.
  - `raise` takes `ctx`, and the direct path uses `context.WithTimeout(ctx, 10*time.Second)`.
  - State the behaviour on shutdown, for example: queued notices are dropped and not counted.

### Sign-out cannot expire the `__Host-` mark through the existing logout loop - Severity: Major
- Affected scope: §3.8 "Sign-out clears it"; §4 change 13; TC-1068
- Finding:
  - §3.8 says `handleLogout` "adds the cookie to the ones it expires".
  - The loop at `handlers_bo.go:116-118` writes `&http.Cookie{Name: n, Value: "", Path: "/", MaxAge: -1}` with no `Secure`.
  - Browsers reject any `Set-Cookie` for a `__Host-` name that lacks `Secure`, including an expiry. So on every deployed tier (`secureCookies()` on), sign-out would leave the mark in place.
  - TC-1068's "sign-out expires it" passes under `httptest` because it only sees the header, so the test cannot catch this.
- Recommendation:
  - Expire the mark with its own `http.SetCookie`: the name chosen by `secureCookies()`, `Path=/`, `Secure: secureCookies()`, `HttpOnly`, `MaxAge: -1`.
  - TC-1068 asserts the expiry header has `Secure` and the `__Host-` name when secure.

### The cap notice and the drop totals are underspecified, and TC-1065 states no values - Severity: Major
- Affected scope: §3.4 step 3 and the header paragraph; TC-1065
- Finding: two implementers would build different things on each of these points:
  - **The cap notice's fields.** It is unclear whether the cap notice carries the 101st notice's suffix, `ref` and `card`, or none of them.
  - **Its path through the pipeline.** It is unclear whether it goes through §3.3 and the queue, so that it could itself be dropped as `queue`.
  - **Its effect on the count.** It is unclear whether it increments `count`.
  - **The 101st notice.** It is replaced by the cap notice, and it is unclear whether it also counts in `dropped["cap"]`.

  TC-1065 says "the `dropped` totals count both" without the expected numbers.

  **Stale totals.** The day is reset only inside `raise`. After midnight, until the next notice, the page header shows yesterday's totals as "today".
- Recommendation:
  - Specify the cap notice exactly: `suffix=""`, `ref=""`, `card=""`; it goes through steps 1–6 and the queue; it is not counted in `count`; the 101st notice counts as `cap`=1.
  - Have the header reader apply the same UTC-day check under `mu`.
  - Pin TC-1065's values, for example `repeat=1, cap=1` after 101 notices plus 1 repeat.

### `readOnly.RaiseNotice` and the ArcadeStore wrapper have no verification, and the pinned refusal list is not in §4 - Severity: Major
- Affected scope: §3.5 (readOnly, ArcadeStore); §4 change 6 and change 8; §5 "Existing tests that change"
- Finding:
  - **The refusal list is not updated.** `dashboard/store_conformance_test.go:918-983` (`caseReadOnlyHandleRefusesEveryMutation`) is the pinned map of every mutation that `readOnly` must refuse. D-127 added `SetRepoLinked` to it at `:929`. The design adds a mutation but neither adds it to the map nor lists the file.
  - **The ArcadeStore half is untested.** No TC exercises the ArcadeStore half of change 8 (the `mutate` wrapper and the projection reads). A wrong wrapper would only show up in production.
- Recommendation:
  - Add a `"RaiseNotice"` entry to that map.
  - Add a conformance case that runs under both `TestStoreConformanceMemory` and `TestStoreConformanceArcadeDB`: raise, then `Notices`/`NoticesAfter`.
  - Add `store_conformance_test.go` to §4 and to "Existing tests that change", and recount: 36 files.

### `server.notices` duplicates the existing `srv.nt` - Severity: Nit
- Affected scope: §3.4 last paragraph; §4 change 11
- Finding: `server` already holds the notifier as `nt *notifier` (`main.go:119-120`, set at `:536`). `notices_test.go:51,85` sets only `srv.nt`. A second pointer can disagree with it in tests and needs its own nil handling.
- Recommendation: read the drop totals through `s.nt` (nil-safe), and remove `srv.notices = nt` from change 11.

### `app.css` already has a `.bell` rule - Severity: Nit
- Affected scope: §4 change 18; §3.7
- Finding: `dashboard/static/app.css:263-268` already defines `.bell{position:relative}` and a `.bell b` badge, left over from a retired bell. Change 18 "adds `.bell`", and the badge becomes `.bell-n`. Whether to replace the old rules or extend them is not decided.
- Recommendation: say that change 18 replaces `.bell`/`.bell b` at `app.css:263-268` with `.bell` and `.bell-n`.

### TC-1062's length assertion is worded against §3.3 step 5 - Severity: Nit
- Affected scope: §5 TC-1062; §3.3 step 5
- Finding:
  - §3.3 makes the whole stored text at most 300 runes, suffix included.
  - TC-1062 says "stored as 300 runes ending `…` plus its suffix intact", which reads as 300 runes plus the suffix.
- Recommendation: state the exact value. For example, for a 1 000-rune line with suffix `" · PR #5040"` (11 runes), `Event.Text` is 300 runes, rune 289 is `…`, and the text ends with the suffix.

### Count mirrors that row 23 does not name - Severity: Nit
- Affected scope: §4 row 23
- Finding:
  - The case count appears at `qa-test-plan.html:19` and `:79`, and at `product.js:162` and `:168`.
  - `product.js:162` currently reads "one thousand and forty-seven-one". A literal word swap would carry that stray "-one" forward.
- Recommendation:
  - List the four lines in row 23.
  - Say that `:162` becomes "one thousand and sixty-two".

### `buildNotices(r, bo)` lacks the inputs the row rendering needs - Severity: Nit
- Affected scope: §3.6; §4 change 14
- Finding:
  - **Product names.** `buildBO` already has `products` and a `name` closure that falls back to the raw id (`handlers_bo.go:200-210`). The proposed signature does not receive it.
  - **Row state.** `BOView.Notices` is "(rows, total, dropped)". It does not say where the effective mark lives (for the unread dot) or where the highest seq lives (for `hx-vals`).
- Recommendation:
  - Use the signature `buildNotices(r, bo, name)`.
  - Add `Mark int` and `Highest int` to `BOView.Notices`, or a per-row `Unread bool`.

---

Sound as written: §3.1 (catalog, fold and docs anchors), §3.2's per-entry-point table, §3.5's index design, §3.6's routing and caching, and §3.9's live-channel wiring.

Counts: B=0 M=5 N=5

Files referenced:
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos-notification-bell/docs/designs/notification-bell.md
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos-notification-bell/dashboard/events_test.go
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos-notification-bell/dashboard/store_conformance_test.go
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos-notification-bell/dashboard/handlers_bo.go
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos-notification-bell/dashboard/main.go
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos-notification-bell/dashboard/notices_test.go
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos-notification-bell/dashboard/static/app.css
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos-notification-bell/pustaka/docs/assets/toc/product.js

---

## Author's triage (round 3)

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| Phase exits 1 and 3 do not check what they claim | Major | PROPOSE FIX | exact anchored names, top-level counts (5, 9, 8), `go test .` after each phase |
| A notifier built as a literal has nil guard maps and no queue | Major | PROPOSE FIX | lazy maps; `noticeQ` made in the literal; `queuedNotice`; `raise(ctx, …)`; shutdown drain 2 s |
| Sign-out cannot expire the `__Host-` mark through the logout loop | Major | PROPOSE FIX | its own `Secure` expiry; TC-1068 asserts it |
| The cap notice and the drop totals are underspecified | Major | PROPOSE FIX | cap notice fields and path stated; reader applies the day check; TC-1065 values pinned |
| `readOnly.RaiseNotice` and the ArcadeStore wrapper have no verification | Major | PROPOSE FIX | change 30: conformance case and refusal map |
| `server.notices` duplicates `srv.nt` | Nit | PROPOSE FIX | `s.nt` |
| `app.css` already has a `.bell` rule | Nit | PROPOSE FIX | replaced (change 18) |
| TC-1062's length assertion is worded against §3.3 step 5 | Nit | PROPOSE FIX | exact 300 runes |
| Count mirrors that row 23 does not name | Nit | PROPOSE FIX | listed, stray "-one" fixed |
| `buildNotices(r, bo)` lacks the inputs | Nit | PROPOSE FIX | `name` closure; row `Unread`, highest seq |
