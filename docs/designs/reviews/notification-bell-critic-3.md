<!-- Round 3, 2026-12-04. Lens: critic. Target: docs/designs/notification-bell.md (rev 3). Verbatim reviewer output. -->

# Goldfish review: `docs/designs/notification-bell.md` (rev 3)

**Lens:** hostile design critic, plus structural and style review.
**Checkout:** `/home/ardi/devel/projects/ardihikaru/my-projects/gaos-notification-bell` (at `e5a0015`). All paths below are relative to it.
**Rubric read:** `docs/rules/gaos-design-review.md`, `docs/designs/README.md`, and these parts of the domain sources:
- BR-04, BR-05, BR-53 and BR-68 in `pustaka/docs/product/brd.html` (lines 1229, 1230, 1362, 1313);
- D-127 and the entry count in `pustaka/docs/product/decision-log.html`;
- `pustaka/docs/product/open-questions.html` (it has no entry on in-app notices).

**Earlier rounds:** I read critic-2, readiness-2 and security-review-2, with their triage. Rev 3 applied the round-2 fixes, and I checked most of them against the code.

**The strongest case against rev 3.** The bell's main output is an unread count, and the design makes that count close to meaningless:
- A missing or reset mark counts as 0.
- Sign-out deletes the mark.
- Sessions expire every 12 hours.
- Under ArcadeDB, notices are kept forever.

So once there is a little history, every fresh sign-in shows "99+", and the only way to clear it is to open the page. The rev-3 fixes also add costs the plan does not account for:
- The sign-out cleanup cannot work for the `__Host-` cookie.
- The new event type breaks a release check that phase 5 runs.
- The index is a second, eager mechanism, even though the store already has a lazy index built for exactly this.

---

### Adding the event breaks `./deploy/check-stacks.sh`, which phase 5 runs; `landing-page/index.html` is missing from §4 - Severity: Major
- Affected scope: §4 change list and file count (35); §6 phase 5.
- Finding and rationale:
  - `deploy/check-stacks.sh:458` counts the catalog as `grep -cE '^[[:space:]]*[A-Za-z]+[[:space:]]+EventType = "' dashboard/events.go`. That count is 66 today.
  - `deploy/check-stacks.sh:468` then compares it with `landing-page/index.html:154`, `<b data-fig="events">66</b>`. This is TC-623 (`qa-test-plan.html:4612`).
  - Change 1 adds a 67th constant, and no change edits the landing page. Phase 5's `./deploy/check-stacks.sh` then fails with "the landing page says 66 event types, and the catalog declares 67".
  - BR-05's "lands together" set (§2) therefore leaves out one of the places the catalog is mirrored.
- Recommendation: add `landing-page/index.html` (`data-fig="events"` 66 → 67) to §4, recount the files (36), and list it in §2's "land together" sentence.

### Sign-out cannot delete a `__Host-` cookie the way `handleLogout` expires cookies - Severity: Major
- Affected scope: §3.8 "Sign-out clears it"; §4 change 13; TC-1068 "sign-out expires it".
- Finding and rationale:
  - `handleLogout` (`handlers_bo.go:115-118`) expires its cookies with `&http.Cookie{Name: n, Value: "", Path: "/", MaxAge: -1}`, without `Secure`.
  - Browsers reject any `Set-Cookie` for a `__Host-` name that lacks `Secure`, and that includes the deletion.
  - So "adds the cookie to the ones it expires" leaves `__Host-gaos_notice_seen` in place in production, the only setting where the prefix is used. The round-2 SEC-7 fix therefore does nothing there.
  - TC-1068 would still pass, because `httptest` checks the header, not what a browser does with it.
  - The loop also has to pick the right name for `secureCookies()`.
- Recommendation: specify a separate expiry for the mark with `Secure: secureCookies()`, `Path=/`, no `Domain` and the name that matches the mode. Make TC-1068 assert that the expiring `Set-Cookie` carries `Secure` when the prefix is used.

### The unread count becomes "99+" after every sign-in, so the bell carries no signal - Severity: Major
- Affected scope: §3.8 "Effective mark", "Sign-out"; §3.7 badge; §9 "per browser".
- Finding and rationale:
  - The effective mark is 0 for a missing cookie.
  - Sign-out deletes the cookie (`auth.go:47`, `authTTL = 12 * time.Hour`).
  - Under ArcadeDB, notices are kept forever (§3.5), and up to 100 per (product, kind) per day may be added (§3.4).
  - The result: an operator who signs out at the end of the day sees every notice since the first deploy as unread the next morning. The same happens on any new browser and after every memory-store restart.
  - §9 records only "a second browser shows notices as unread", which understates this. In practice the badge is permanently "99+" until the page is opened, which defeats the success criterion's "sees it … in the bell's count".
- Recommendation: decide what an absent or invalid mark means, for example "notices from the last 24 h are unread" (`NoticesAfter` of the highest seq older than now−24h). Alternatively, stop deleting the mark at sign-out, since the round-2 decline of account binding already accepts that the mark is not tied to an account. State the choice and test it.

### The position index repeats a mechanism the store already has, and the existing mechanism is safer - Severity: Major
- Affected scope: §3.5 MemStore bullet; §4 change 8; TC-1058.
- Finding and rationale:
  - `timing.go:430-454` (`extendIndexLocked`) already keeps type-filtered position indexes of `s.events`. One of them, `convIdx` (D-082), is exactly "the positions of events of type X".
  - It extends lazily from a high-water mark, "whoever appended those events (emit, or ArcadeStore's load)" (`timing.go:400-402`), and resets if the stream shrinks (`timing.go:433`).
  - The design instead hooks three append sites and refactors the boot loop into `appendLoaded`. Any future append site, or any code that rebuilds the stream, would silently miss notices.
  - The repository already has such code: the test helper `restartFrom` (`external_inbox_test.go:75-95`) sets `n.events = nil` and appends directly. A store built that way would answer `NoticesAfter` wrongly under the design's index.
  - "`s.events` is only ever appended to" is true in production code, but the existing index deliberately does not rely on it.
- Recommendation: add a `noticeIdx` to `extendIndexLocked` (case `NoticeRaised`). That removes the edits in `conversation.go` and `store_arcade.go` and the `appendLoaded` refactor. TC-1058 can then use `restartFrom`. Update change 8, the file count and §3.5 to match.

### Three new `Store` methods with no case in the store conformance suite - Severity: Major
- Affected scope: §3.5; §5 "Existing tests that change"; §4.
- Finding and rationale:
  - `store_conformance_test.go:18-34` (T-008) runs one suite against both stores, "what stops the seam from rotting".
  - Earlier designs that added store methods added conformance cases, for example `docs/designs/gaos-pr-overview.md:252` and `docs/designs/design-iterate.md:495`.
  - Here, the ArcadeStore half of `RaiseNotice`, `Notices` and `NoticesAfter` has no test at all. That covers the `mutate` wrapper, the `Rule`/`Task`/`Reason` round trip through `eventPayloadWire`, and the reload into the index.
  - That is the production path (§3.5 "Persistence").
- Recommendation: add a conformance case: raise two notices, read them with `Notices` and `NoticesAfter`, and check `ErrNotFound` for an unknown product. On ArcadeDB, add a restart round trip. Put `store_conformance_test.go` in §4 and §5.

### The success line and the drop counter miss the failure the queue was built for - Severity: Major
- Affected scope: header "Success"; §3.2 "A failed raise…"; §3.4 `dropped`; §9.
- Finding and rationale:
  - The success line promises one `NoticeRaised` "or is counted as dropped".
  - A store error, including a 10 s timeout while ArcadeDB is degraded (the reason for `noticeQ`, §3.2), is only logged as `notice: not recorded (store)`. It is not added to `dropped`.
  - Notices still in the queue at shutdown are lost and not counted either.
  - Reads go to the in-memory projection, so the page keeps rendering during a database outage. Its header ("<n> notices were not recorded today") says nothing about the failures most likely to happen.
  - Also, `count` and `recent` are updated before the queue send (§3.4 step 4). A notice dropped as `queue` still uses up the cap, and a retry within 10 minutes is then dropped as `repeat` although nothing was ever stored.
- Recommendation: add a `store` reason to `dropped` (and `shutdown`, or drain the queue with a deadline on cancel). Update `count` and `recent` only after a successful enqueue. Reword the success line to match.

### Phase exits still run fewer tests than they claim - Severity: Major
- Affected scope: §6 phases 1 and 3.
- Finding and rationale:
  - Phase 1's pattern includes `TestTheCatalog`, and no test matches it. The catalog tests are `TestEveryEmittedEventIsInTheClosedCatalog` (`events_test.go:68`) and `TestTheUnemittedNames…` (`:96`).
  - So the BR-05 check, the one test that fails on an emitted name missing from the catalog, does not run in the phase that adds the event. "the catalog tests by name prefix" is false.
  - §6's preamble requires "the named number of `--- PASS` lines". Phases 1 and 3 name no number ("those tests pass", "all pass"), so a pattern that matches too little goes unnoticed.
- Recommendation: use `TestEveryEmittedEventIsInTheClosedCatalog|TestTheUnemittedNames|TestTheEventCatalogIsUnchanged` and state "→ 5 passes" for phase 1. State the expected pass count for phase 3 (5 new tests plus the 3 existing ones it names).

### The published "A notice" section still says the text is never kept - Severity: Nit
- Affected scope: §4 change 27.
- Finding and rationale: `pustaka/docs/integrations/overview.html:194-205` draws the notifier flow ending in `ContactNotified {alias, kind, outcome} (never the number, never the text)`. After this change, every line's text is kept in `NoticeRaised`. A reader of that page would conclude GAOS keeps no notice text. Change 27 updates only `pr-agents.html`.
- Recommendation: add one line to that diagram and paragraph (`NoticeRaised {kind, cleaned text, card, PR}`), and add the file to §4.

### Stale anchor and a precedent that does exist - Severity: Nit
- Affected scope: §3.8 "When it is posted".
- Finding and rationale:
  - `backoffice.html:1344` is now `{{end}}`. The `every 30s […]` filter moved to `:1376`, so the triage's "anchors re-checked" missed this one.
  - The `from:` form is not new: `backoffice.html:1616` uses `prs-changed from:body`.
- Recommendation: cite `:1376` for the filter syntax and `:1616` for `from:`. Only `load[…]` and `visibilitychange` are new.

### TC-1062's length assertion contradicts §3.3 step 5 - Severity: Nit
- Affected scope: §5 TC-1062; §3.3 step 5.
- Finding and rationale: step 5 cuts the caller's text to `299 − runes(suffix)` runes plus `…`, so the whole stored text is 300 runes. TC-1062 says the text is "stored as 300 runes ending `…` plus its suffix intact", which means 300 runes plus the suffix. Two implementers would write different assertions.
- Recommendation: "the stored text is exactly 300 runes, its caller part ends `…`, and it ends with the intact suffix".

### `server.notices` duplicates `srv.nt`; `buildNotices` cannot resolve product names - Severity: Nit
- Affected scope: §3.4 last paragraph; §3.6; §4 change 11.
- Finding and rationale:
  - `srv.nt = nt` already exists (`main.go:536`), so a second pointer to the same notifier is redundant.
  - `buildNotices(r, bo)` takes no product list. TC-1070 needs a name lookup with a raw-id fallback, and the neighbouring case `buildContacts(r, bo, products, productID)` (`handlers_bo.go:276`) shows the usual shape.
- Recommendation: read the totals through `s.nt` (nil-safe), and give `buildNotices` the `products` slice.

### `noticeQ`'s construction point is unspecified, and the nil fallback hides a missed wiring - Severity: Nit
- Affected scope: §3.2; §4 change 11.
- Finding and rationale:
  - The notifier is already used by a goroutine started before the hook block (`go jr.Run(ctx)`, `main.go:561`).
  - If `noticeQ` is assigned later, beside `go nt.runNotices`, that is a data race.
  - If it is never assigned, production silently takes the synchronous "test" path, and WhatsApp waits on ArcadeDB again.
- Recommendation: create the channel in the `&notifier{…}` literal at `main.go:527`, and log at start whether the queue worker is running.

---

**Sections that hold up** (checked against the code):
- **The notifier:** the three entry points are independent, so nothing is raised twice (`notify.go:84,251,276`). The callers' kinds come from a fixed set.
- **The nil guard:** `n.st == nil` keeps `notify_test.go:90` passing.
- **The fold:** the timeline case (`fold.go:439-450`) and `KindInfo` versus `needsNotice` (`questions.go:100-103`) are as claimed.
- **Brain Town:** the tap's allowlist is as claimed (`braintown.go:309-313`).
- **The epoch:** the ArcadeDB projection starts empty and loads the whole stream (`store_mem.go:300`, `store_arcade.go:2120-2149`), so the epoch is stable under ArcadeDB. The memory store writes a new genesis at boot (`store_mem.go:378`).
- **Routes and the gate:** they match `main.go:726-728,751`, `auth.go:516-524,612-660` and `auth_test.go:259-297`.
- **The page-pattern count:** 14 → 15 matches `urls_test.go:233`.
- **The static-asset version test:** it is at `external_inbox_test.go:893-909`.
- **Register values on this checkout:** TC-1056 is the highest (`qa-test-plan.html:1138`), the counts are 1 047 and 899 (`product.js:162,168`), there are 126 decisions (`product.js:129`), D-127 is the newest (`decision-log.html:2264`), and the version is 0.85.0 (`toc.js:22`). The 15 new TCs give 1 062 and 914.
- **The cleaner:** `stripBR53` turns line breaks into spaces (`defects.go:275-288`). `clipEllipsis` returns `n` runes plus `…` (`handlers_bo.go:444-449`). `parsePRURL` and `prURLsIn` match their use (`repoid.go:108,139`). Every `prPageURL` link is preceded by a `parseRepo` check.
- **htmx:** it is 2.0.4 (`static/htmx.min.js`), consistent with §3.8's claim about listener cleanup.

Counts: B=0 M=7 N=6

---

## Author's triage (round 3)

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| Adding the event breaks `./deploy/check-stacks.sh`; `landing-page/index.html` missing | Major | PROPOSE FIX | change 29; §2's land-together list |
| Sign-out cannot delete a `__Host-` cookie the way `handleLogout` expires cookies | Major | PROPOSE FIX | own `Secure` expiry |
| The unread count becomes "99+" after every sign-in | Major | PROPOSE FIX | default mark = notices of the last 24 h |
| The position index repeats a mechanism the store already has | Major | PROPOSE FIX | `noticeIdx` in `extendIndexLocked`; no append site changes; TC-1058 uses `restartFrom` |
| Three new `Store` methods with no case in the conformance suite | Major | PROPOSE FIX | change 30 |
| The success line and the drop counter miss the failure the queue was built for | Major | PROPOSE FIX | `store` reason; drain on shutdown; cap and repeat updated only after a successful enqueue |
| Phase exits still run fewer tests than they claim | Major | PROPOSE FIX | exact names and counts |
| The published "A notice" section still says the text is never kept | Nit | PROPOSE FIX | change 31 |
| Stale anchor and a precedent that does exist | Nit | PROPOSE FIX | `:1376`, `:1616` |
| TC-1062's length assertion contradicts §3.3 step 5 | Nit | PROPOSE FIX | exact |
| `server.notices` duplicates `srv.nt`; `buildNotices` cannot resolve product names | Nit | PROPOSE FIX | `s.nt`; `name` closure |
| `noticeQ`'s construction point is unspecified | Nit | PROPOSE FIX | the literal at `main.go:527`; start log |
