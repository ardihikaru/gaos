<!-- Round 2, 2026-12-04. Lens: readiness. Target: docs/designs/notification-bell.md (rev 2). Verbatim reviewer output. -->

# Readiness review: `docs/designs/notification-bell.md` (rev 2)

**Paraphrase.** Every line the notifier is asked to deliver is first saved as a new `NoticeRaised` event, before any WhatsApp check. The saved text is a cleaned, screened, one-line copy with its suffix (the card or pull request it refers to). It is stored with the notice kind, the card and a pull-request reference. Two in-memory guards limit how many are stored: repeats are dropped and there is a daily cap. A bell in the back-office bar counts the notices after a `gaos_notice_seen` cookie mark. It opens `/notifications`, which lists the newest 200. A new SSE event name, `notice`, refreshes the bell and the open page.

**Round-1 readiness findings.** All 10 were addressed in rev 2:
- The test files are now in the change list (changes 21 and 22), and so is `toc.js` (change 26).
- The per-entry-point table removes the `ref` and suffix ambiguity.
- The filter is gone, and the over-200 rule is written down.
- The `open` handler now re-reads the bell.
- Phases now exist (§6), and TC IDs are allocated.

These anchors are accurate: `notify.go:84/251/276/297-312`, `fold.go:439-450`, `store_mem.go:532`, `conversation.go:747`, `store_arcade.go:2137` and `:530-532`, `broker.go:46-55`, `live.js:92-97/321-341`, `chrome.html:63-67/89`, `backoffice.html:128-136`, `handlers_bo.go:115-118/152-161/275-277/444/740-743`, `urls.go:31-36/389`, `integrations.go:27`, `main.go:724-726/892-902`, `urls_test.go:233`, `auth_test.go:259-297/366`, and `repoid.go:49/152`. The URL-addressing path needs no new `address` case, because the `default` branch handles a `pageViews` entry. The file-count arithmetic in §4 (34 files) is correct.

---

### D-127, v0.85.0, TC-1049…TC-1056 and every register count are already taken on `main` - Severity: Blocker
- **Affected scope:**
  - Header (Decision D-127, Version v0.85.0)
  - §2 and §3.1 (the D-127 paragraph, "v0.85.0 adds one event")
  - §4 rows 4, 5, 23–26
  - §5 (TC table, "Register counts")
- **Finding:** The checkout this design was written against is one merge behind `main`. `main` already holds PR #110 (`358ad73`, "linked repositories editor … (D-127, v0.85.0)"). On `main`:
  - `pustaka/docs/product/decision-log.html:2264-2266` is D-127, the linked-repositories decision.
  - `pustaka/docs/assets/toc.js:22` is `semver: "0.85.0"`.
  - `pustaka/docs/product/qa-test-plan.html:1131-1138` and `:5115-5137` already register TC-1049…TC-1056.
  - The case count is "one thousand and forty-seven" and the Go unit-test count is "eight hundred and ninety-nine" (`pustaka/docs/assets/toc/product.js:162,168`).
  - The decision log has 126 entries.

  So every identifier the design allocates collides:
  - the decision number;
  - the version (also the `?v=` in change 26 and graph.html's "v0.85.0 adds one event");
  - 8 of its 14 TC IDs;
  - every before/after count: 1 039 → 1 053, 891 → 905, 125 → 126, "next free TC-1063".

  An implementer following the document verbatim would overwrite or duplicate D-127, re-issue TC IDs that are already in use, and get a changelog entry that clashes. Line anchors have also drifted slightly on `main`: `store.go` `RecordNotification` is at 261, `readOnly` at 422, and `newView` is at `main.go:895`.
- **Recommendation:**
  - Rebase the design onto current `main` and re-allocate from the next free values there: D-128; the next version (pick v0.85.x or v0.86.0 and say which); TC-1057…TC-1070.
  - Restate every count with its true before value: cases 1 047 → 1 061, Go tests 899 → 913, decision-log entries 126 → 127, next free TC-1071.
  - Re-check every `file:line` in §3 against `main`.

### Phase 1 cannot compile: `drive()` calls `RaiseNotice` before it exists - Severity: Major
- **Affected scope:** §6 phase 1; §4 change 3; §3.1 (the `drive()` paragraph)
- **Finding:**
  - Phase 1 includes change 3, which adds "one `RaiseNotice` call in `drive()`" (`events_test.go:136`).
  - `RaiseNotice` is declared in change 6 and implemented on MemStore in change 7. Both are in phase 2.
  - So phase 1's exit, `go test -run 'Catalog|Unemitted|Fold' .`, fails to build the package.
  - Without the call, the phase also cannot pass: `TestTheUnemittedNamesAreExactlyTheOnesStillOwedToLaterModules` (`events_test.go:126-131`) fails for a catalog name nothing emits.

  The constant, the catalog entry and an emitter have to land together, and the phasing separates them.
- **Recommendation:** Do one of the following:
  - Move changes 6, 7 (store half) and 8 into phase 1.
  - Or split change 3: add the catalog entry plus a temporary `owed` entry in phase 1, then remove the `owed` entry and add the `drive()` call in phase 2.

  State which one.

### The exits for phases 2 and 3 pass without running anything - Severity: Major
- **Affected scope:** §6 phases 2 and 3; §4 change 20
- **Finding:**
  - Every new test lives in `dashboard/bell_test.go`, which is change 20, a phase 4 change.
  - Phase 2's exit (`-run 'TestNoticesAfter|TestNoticeIndex'`) and phase 3's exit (`TestNotice…|TestRepeated`) therefore select no new test when they run.
  - `go test -run` with no match exits 0 with "no tests to run".
  - Both checkpoints are "it looks right" dressed as a command.
- **Recommendation:** Split change 20 so that each phase creates the tests its exit names:
  - phase 2: TC for `TestNoticesAfterAndNewestFirst` and `TestNoticeIndexIsRebuiltAtBoot`;
  - phase 3: the five notifier and cleaner tests and the guard test;
  - phase 4: the rest.

  Also give each exit its expected result, e.g. "N tests run, all pass", so that a vacuous run counts as a failure.

### `TestNoticeIndexIsRebuiltAtBoot` names a harness that cannot exercise the boot path - Severity: Major
- **Affected scope:** §5 TC-1057; §3.5 (boot load at `store_arcade.go:2137`)
- **Finding:** TC-1057 says to use "an `arcadeOver` / `fakeGraph` store … loaded from a stream holding notices". That harness cannot do this:
  - `arcadeOver` builds the store "without the boot path" (`store_arcade_writes_test.go:76-82`).
  - `fakeGraph.handler` answers every query with `{"result":[]}` (`store_arcade_writes_test.go:53`).

  Nothing in that harness can feed `ArcadeStore.load` (`store_arcade.go:1649`) the Event rows it reads at `:2115-2144`. The implementer has to invent one of three things:
  - a new fake that answers the `SELECT seq, type, … FROM Event` query;
  - a live-ArcadeDB test that skips without a database;
  - a refactor of the load loop.

  Each gives a different test, and under a write allowlist the first and third touch files outside the change list.
- **Recommendation:** Name the mechanism. One option is to extract the per-row append into a helper, e.g. `(m *MemStore) appendLoaded(e Event)` in `store_arcade.go`, which change 8 already covers. The test then calls that helper on a `newProjection()` with notice events and compares `NoticesAfter`. Alternatively, specify a fake handler that returns Event rows, and add its file to §4.

### The count returned by `POST /ui/notices/seen` is not specified - Severity: Major
- **Affected scope:** §3.8 ("It answers with `bell-oob`"); §3.7 (`newView` sets `Unread`)
- **Finding:**
  - `Unread` is computed in `newView` from the request's cookie (§3.7). The POST sets a *new* cookie in the response.
  - If the handler renders `bell-oob` from `newView(r)`, the badge keeps showing the old unread count right after the page was marked seen. It stays wrong until the next mutation or hint.
  - If the handler recomputes from `new`, the badge clears.

  Two implementers will ship different visible behaviour. TC-1059 does not assert the response body either.
- **Recommendation:**
  - State that the handler sets `v.Unread = NoticesAfter(new)` before rendering `bell-oob`.
  - Add to TC-1059: "the POST's response carries the bell with N=0 after marking the highest seq."

### The guard state, the drop counter and the raise-failure log are underspecified - Severity: Nit
- **Affected scope:** §3.2 ("`notice: not recorded (<error class>)`"); §3.4
- **Finding:** Four details are left open:
  - **Where the state lives.** "Under its own mutex" does not say where the mutex and maps live. A field on `notifier` would need a `notify.go` struct change, which change 9 does not describe; a package-level variable would not.
  - **Check order.** It does not say whether a repeat-dropped notice counts toward the daily cap, or which guard is checked first.
  - **The counter.** "Each drop increments a counter" names no counter and no reader.
  - **The log text.** `<error class>` is not defined, e.g. `ErrNotFound` → "unknown product", else "store".

  Separately, the Success line says "or one logged drop", but §3.4 logs only the first drop per kind, per product, per day.
- **Recommendation:**
  - Name the struct fields (e.g. `notifier.guard noticeGuard` with `mu`, `seen map[key]time.Time`, `day map[productID]struct{date string; n int}`).
  - State the check order, and how a stale `seen` entry is evicted.
  - Either drop the counter or say where it is read.
  - List the error classes.
  - Reword the Success line to "or one counted drop".

### Register mirrors and wording that the change list does not name - Severity: Nit
- **Affected scope:** §4 rows 23–25; §6 phase 5; §3.8; §3.6
- **Finding:**
  - **Decision-log count mirror.** The count is mirrored at `pustaka/docs/assets/toc/product.js:129`. Row 25 changes only `decision-log.html`, and row 23 mentions `product.js` only for TC counts.
  - **QA rule file.** Row 24 says "the highest TC and the counts". The rule file also keeps a range→area table, whose `dashboard (go test)` row ends at the current highest TC, and that table must be extended.
  - **Phase 5 path.** "Run from `dashboard/`" plus `cd pustaka` fails. It should be `cd ../pustaka`. Phase 6's `./deploy/...` scripts also run from the repo root, not from `dashboard/`.
  - **Trigger precedent.** §3.8 calls `backoffice.html:1344` "the trigger-filter form the dashboard already uses". That line is `every 30s [!document.hidden …]`, not a filtered `load`/`visibilitychange`, so the precedent covers the filter syntax only.
  - **Row rendering.** §3.6 does not name the relative-time helper (`relSpan`, used at `handlers_bo.go:735`). It also does not say how a row's product name is resolved, or what a row shows when its product no longer exists.
- **Recommendation:**
  - Add the `product.js:129` decision-log count to row 25.
  - Add the range-map row to row 24.
  - Fix the `cd` paths.
  - Soften the precedent claim.
  - Name `relSpan` and the product-name lookup (e.g. from `products` in `buildBO`, falling back to the raw id).

---

Counts: B=1 M=4 N=2

Files referenced:
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos-notification-bell/docs/designs/notification-bell.md
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos/pustaka/docs/product/decision-log.html (main: D-127 already used)
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos/pustaka/docs/product/qa-test-plan.html (main: TC-1049…TC-1056 already used)
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos/pustaka/docs/assets/toc.js (main: 0.85.0)
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos-notification-bell/dashboard/events_test.go
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos-notification-bell/dashboard/store_arcade_writes_test.go
- /home/ardi/devel/projects/ardihikaru/my-projects/gaos-notification-bell/dashboard/store_arcade.go

---

## Author's triage (round 2)

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| D-127, v0.85.0, TC-1049…TC-1056 and every register count are already taken on `main` | Blocker | PROPOSE FIX | rebased; D-128, v0.86.0, TC-1057…TC-1071; counts restated |
| Phase 1 cannot compile | Major | PROPOSE FIX | event and store in one phase |
| The exits for phases 2 and 3 pass without running anything | Major | PROPOSE FIX | tests per phase; `-v` pass counts |
| `TestNoticeIndexIsRebuiltAtBoot` names a harness that cannot exercise the boot path | Major | PROPOSE FIX | `appendLoaded` helper; TC-1058 drives it |
| The count returned by `POST /ui/notices/seen` is not specified | Major | PROPOSE FIX | `v.Unread = NoticesAfter(new)`; TC-1068 |
| The guard state, the drop counter and the raise-failure log are underspecified | Nit | PROPOSE FIX | `noticeGuard` fields, order, reader, error classes |
| Register mirrors and wording that the change list does not name | Nit | PROPOSE FIX | `product.js:129`, the range map, `cd ../pustaka`, the precedent softened; product name falls back to the raw id |
