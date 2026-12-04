<!-- Round 1, 2026-12-04. Lens: critic. Target: docs/designs/notification-bell.md (rev 1). Verbatim reviewer output. -->

# Goldfish review: `docs/designs/notification-bell.md`

**Lens:** hostile design critic, structural reviewer and style reviewer, merged.
**Sources read:** the design; `docs/rules/gaos-design-review.md`; `docs/designs/README.md`; the business rules and the BR-05 note in `pustaka/docs/product/brd.html`; D-088 and the D-125/126 rows in `decision-log.html`; `open-questions.html` (nothing on notifications). Claims were checked against the checkout at `/home/ardi/devel/projects/ardihikaru/my-projects/gaos-notification-bell`.

**The strongest case against the design.** The design argues that a notice is "the fact GAOS noticed", so storing its text in the append-only stream is safe and different from D-088. That argument depends on what callers put in `text`, and the caller audit is incomplete. The audit uses a grep (§3.2). That grep misses every caller that reaches the notifier through a function field (`notify`, `notifyPR`, `unitNotify`, `direct`). Those callers send URLs, newlines, error strings from remote services and model-written summaries. Once that text is in the BR-04 stream, it can never be removed.

---

### The case for storing the text rests on a caller audit that missed callers - Severity: Blocker
- Affected scope: §3.1 "Why the text is stored now…", §3.3, §5 test 4, §3.2 "The 14 call sites…"
- Finding and rationale: §3.1 says the text "can name a repository, a pull request number, a defect's short hash and a card id". §3.3 says the stored text has "no base URL baked in". Neither is true of the callers:
  - `dashboard/autofixpr.go:450` puts `": "+rec.URL` (a PR URL) inside `text`.
  - `dashboard/automationplanner.go:847-850` puts `capRunes(summary, 160)` (a summary written by the model) in `text`, then `"\n"+catalogURL`.
  - `dashboard/automationplanner.go:825` puts the raw `err.Error()` from the forge client in `text`.

  None of these are found by the §3.2 grep (`Notify(\|NotifyPR(\|notifyTo(\|notifyIf(`). They reach the notifier through `p.notify`/`a.notify`/`p.direct` fields wired at `main.go:591-608`.

  Today D-088 keeps this text out of the stream (`contacts.go:377-392`; `artifacts/v1/gaos-arcadedb-model.html:1430`). Under BR-04 (`brd.html:1229`), whatever `NoticeRaised` records stays permanently and cannot be redacted later. The data model also keeps free text out of nearby events on purpose (`gaos-arcadedb-model.html:1432`: DefectReported, "never the title or the excerpt"). So D-127 reverses a recorded decision based on a wrong premise. Test 4 passes only because its fixture line contains no URL. The page will also show stray `\n` and URL fragments, which §3.5 does not handle.
- Recommendation: List every path into the three entry points, including the function-field paths above, and classify each `text` by where it comes from (fixed string, identifiers, remote error text, model output). Then decide one of the following:
  - (a) Strip and screen the stored text: drop URLs and newlines; replace `err.Error()` with a class such as `ghErrorClass`; pass model output through the egress detectors.
  - (b) Store only a fixed template id plus the structured fields.

  Record that choice in D-127. Rewrite test 4 to use the `autofixpr` and `automationplanner` lines.

### Opening a filtered Notifications page marks every product's notices read - Severity: Major
- Affected scope: §3.5 "Filter", §3.7 "Set by"
- Finding and rationale: The bell counts `NoticesAfter(seenMark)` across **all** products (§3.6). The page posts `seq = <max seq on the page>` (§3.7). With `?product=p-1`, that maximum is p-1's newest seq, and every unread notice of p-2 with a lower seq disappears from the bell without ever being shown. The same happens without a filter when more than 200 notices are unread, because the 200-row limit hides the older ones. "Read" ends up meaning "has a lower seq than something I saw".
- Recommendation: Either advance the mark only from the unfiltered view, or keep one mark per product. Write down what happens past 200 rows. Add a test: a filtered view leaves the other products' count unchanged.

### Existing tests that will break are missing from the change list - Severity: Major
- Affected scope: §4 row 3, §5 "Existing tests that change"
- Finding and rationale: Three existing tests fail as soon as the change lands, and none is listed:
  - `dashboard/events_test.go:126-131` (`TestTheUnemittedNamesAreExactlyTheOnesStillOwedToLaterModules`) fails for any catalog name that `drive()` (`events_test.go:136-325`) does not emit and the `owed` list does not name. Adding `NoticeRaised` to `catalog` alone fails it.
  - `dashboard/auth_test.go:259-297,365-368` fails any GET pattern missing from `readOnlyGET`. `GET /notifications` and `GET /ui/notices/bell` are not added.
  - `dashboard/urls_test.go:233` pins `len(pageViews)+3 == 14` ("eleven views"). Adding `notifications` makes it 15.

  Saying "the implementation runs the whole suite to confirm" is not a decision (README rule 6).
- Recommendation: Add these three files to §4. Have `drive()` call `RaiseNotice` (or put it in `owed` with a reason). Add the two `readOnlyGET` entries with reasons. Change the page-pattern count to 15 / "twelve views". Then recount the QA-plan totals.

### `noticeRef` cannot serve both the WhatsApp line and the notice without changing WhatsApp - Severity: Major
- Affected scope: §3.2 table, §3.3 last paragraph, §7 first bullet
- Finding and rationale: The two entry points build different first lines today:
  - `Notify`/`notifyTo` always send `" · card "+t.ID` (`notify.go:95,260`). The PR appears only as a URL line, from `cardLines`, which first remaps planner keys (`notify.go:46-48`).
  - `NotifyPR` prefers `· owner/repo#n` over `· card` over `· PR #n` (`notify.go:298-312`).

  A single `noticeRef(owner, repo, num, cardID)` "used by both" will do one of two things for `Notify` when `prKeyParts` parses. It may return `· owner/repo#n`, which changes the WhatsApp words and breaks the §7 non-goal. Or it may return `· card <id>`, which contradicts the §3.2 table's "ref from `prKeyParts`". The table also ignores the `plannerSourcePR` remap. Two engineers would build this two different ways.
- Recommendation: State the exact stored suffix for each entry point. For example: `Notify`/`notifyTo` store `· card <id>` with `Reason` taken from `prKeyParts` after the `plannerSourcePR` remap; `NotifyPR` keeps its current order. Say whether `noticeRef` replaces any code on the WhatsApp side or is used only for the notice. Add a test that pins the WhatsApp text from `Notify` before and after the change.

### The read mark is unsigned, tied to no store, and never moves back - Severity: Major
- Affected scope: §3.7, §6 "An in-memory ring buffer"
- Finding and rationale: The default store is memory (`main.go:185`, `GAOS_STORE` defaults to `memory`), so seq starts again at every restart. A cookie of 800 from before a restart hides every new notice until seq passes 800. "Never lowers an existing mark" means the POST cannot repair it. §3.7 also contradicts itself: the handler "clamps seq to the store's highest" but also "never lowers an existing mark". When the existing mark is above the highest seq, the two rules disagree. §6 rejects a ring buffer because it is "lost on every restart", but under the default store the stream itself is lost on every restart. The design never says the feature only persists under `GAOS_STORE=arcadedb`.
- Recommendation: In `seenMark` and on POST, treat a mark above the store's highest notice seq as 0, or bind the cookie to a store epoch, for example a boot id or the first event's id. Say which rule wins. State in §6 and §8 that notices only survive a restart with ArcadeDB.

### A Notifications page open in a background tab marks everything read - Severity: Major
- Affected scope: §3.8 first bullet ("a notice that arrives while the page is open is read at once")
- Finding and rationale: `refreshPane` only holds back for a dialog, a focused field or an open menu (`live.js:63-67,92-97`). It does not check whether the page is visible. With the page left open in any tab, every notice triggers a re-render and the `load` POST. The shared cookie advances, and the bell in every other tab of that browser stays at zero. An operator who keeps the page pinned never sees the bell move, which defeats the feature.
- Recommendation: Advance the mark only while `document.visibilityState === "visible"`. Otherwise defer the POST until a `visibilitychange` to visible. Add this to §3.8 and to a test.

### Bell catch-up on reconnect is claimed but not true for the reconnect path that drops Last-Event-ID - Severity: Major
- Affected scope: §3.8 second bullet
- Finding and rationale: After a CLOSED stream (401, 501, proxy error), `live.js:336-341` builds a **new** `EventSource`, which sends no `Last-Event-ID`. `broker.go:139` therefore replays nothing. The code makes up for this on `open` by refreshing only `ui/needs` (`live.js:321-329`). Nothing in the design refreshes the bell on `open`. The catch-up is also capped at the newest 200 events (`broker.go:27,147-149`).
- Recommendation: Add `get("ui/notices/bell")` next to `get("ui/needs")` in the `open` handler, and correct the §3.8 claim.

### "14 call sites" comes from a grep that does not find the call paths - Severity: Nit
- Affected scope: §3.2
- Finding and rationale: The grep returns 13 calls plus the definition of `notifyIf` (`prreview.go:547`). The real entry paths also include the function-field calls at `autofixpr.go:450`, `automationplanner.go:825,855`, `defecttriage.go:798`, `prreview.go:410,551`, `prrevision.go:686,991`, `testplanner.go:195,343`, `unitpoll.go:341` and `unitresults.go:337`.
- Recommendation: Replace the count with the list of paths, or with a pattern that includes the field calls.

### Line references that have drifted - Severity: Nit
- Affected scope: §1, §3.1, §3.6, §4
- Finding and rationale:
  - `· PR #<n>` is appended at `notify.go:310-311`, not 316-317, which are the outcome lines.
  - The payload property is `07-events.sql:27`; line 26 is `actor`.
  - `contacts.go:90-96` is `notifyKinds`; `notifyKindDocs` is above it.
  - `.bo-end` is `backoffice.html:128-136`.
  - `refreshPane` is `live.js:92-97`.
- Recommendation: Correct the anchors.

### The architecture register of event additions is not in the change list - Severity: Nit
- Affected scope: §4
- Finding and rationale: `pustaka/docs/architecture/graph.html:130-154` records each release's event additions ("v0.48.0 adds five events…"). `NoticeRaised` needs a "v0.85.0 adds one event" paragraph there.
- Recommendation: Add the file to §4.

### Is the 300-rune cap applied before or after the suffix? - Severity: Nit
- Affected scope: §3.1 "Text", §5 test 5
- Finding and rationale: If the cap applies after the reference is appended, a long line loses the `· card`/`· PR` suffix that §3.3 exists to keep.
- Recommendation: Say "cap `text` at 300 − len(suffix), then append the suffix", and test that the suffix survives.

### How a "GitHub repository" is detected is not decided - Severity: Nit
- Affected scope: §3.5 "Pull request" link
- Finding and rationale: `Ref` stores `owner/repo#n` with no forge. Since D-115 a GitLab repository can be a fix target (`unitpoll.go:156-163`).
- Recommendation: Name the check, for example `forgeOf(owner, repo) == forgeGitHub`.

### The complexity claim is wrong for the product filter - Severity: Nit
- Affected scope: §3.4 MemStore bullet
- Finding and rationale: `Notices(productID, limit)` walking `noticeAt` from the end is O(total notices) when one product is rare. The filter's "products with at least one notice" list is a full scan.
- Recommendation: Remove the claim, or keep one index per product.

### `Unread` is computed for signed-out renders - Severity: Nit
- Affected scope: §3.6 `newView`
- Finding and rationale: `newView` runs for public `/` and `/ui/bo` too (`main.go:892-902`). `needsCount` guards with `signedIn` (`handlers_bo.go:740-743`).
- Recommendation: Apply the same guard and return 0 when signed out.

### Replay refusal is not reachable from the notifier - Severity: Nit
- Affected scope: §3.2 "A failed raise", §3.4 readOnly
- Finding and rationale: The notifier holds the raw store (`main.go:525`). `readOnly` wraps only request-scoped stores (`main.go:169-172`), so "replay mode" can never be the error class `raise` logs.
- Recommendation: Drop "replay mode" from the error classes, or say how the notifier would ever see a `readOnly` store.

### "No schema change" sits awkwardly next to BR-05 - Severity: Nit
- Affected scope: §2 last sentence, §4 footer
- Finding and rationale: BR-05 (`brd.html:1230`) and the model document (`gaos-arcadedb-model.html:774`) both call a new event type "a schema change to the fold". The design handles the fold, but its wording contradicts the rule's.
- Recommendation: Say "no database schema change and no migration; a fold/catalog change under BR-05".

### The live pane refresh must keep the filter - Severity: Nit
- Affected scope: §3.8
- Finding and rationale: `onQuestion` rebuilds `?product=` from `data-filter` (`live.js:111-112`). The design does not say `BO.Filter` is set for `notifications`, or that the refresh URL keeps it.
- Recommendation: State both.

### No success metric, and the security-lens trigger is not stated - Severity: Nit
- Affected scope: header, §8
- Finding and rationale: The design adds back-office routes and a cookie, which is a security trigger under `gaos-design-review.md:96-99`. It has no measurable success criterion, for example "every `NotifyPR` produces exactly one `NoticeRaised` while WhatsApp is off".
- Recommendation: Add a short "Success" line, and state that the security lens applies.

---

**Sections that hold up:**
- §3.1 Brain Town: confirmed. `Tap` admits only three types (`braintown.go:309-313`), and the file never reads `Event.Text` (`braintown.go:43-44`).
- §3.1 Kind choice (`questions.go:100-103`, `store_mem.go:529-531`): sound.
- §3.4 append sites: confirmed. The only three are `store_mem.go:532`, `conversation.go:747` and `store_arcade.go:2137`.
- §3.5 gating: confirmed against `auth.go:516-524,596-633`.
- §3.8 `sseName` seam: confirmed (`broker.go:46-55`).
- D-127 is unallocated; D-126 is the latest (`decision-log.html:2264`).

Counts: B=1 M=6 N=11

---

## Author's triage (round 1)

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| The case for storing the text rests on a caller audit that missed callers | Blocker | PROPOSE FIX | rev 2 §3.1 lists the real sources; §3.3 strips BR-53 characters, URLs and newlines, screens with the egress detectors and withholds on a hit; §3.2 lists the function-field paths; TC-1052/1053 use the autofixpr and planner shapes |
| Opening a filtered Notifications page marks every product's notices read | Major | PROPOSE FIX | the filter is dropped in v1 (§3.6); past-200 behaviour written down (§3.8) |
| Existing tests that will break are missing from the change list | Major | PROPOSE FIX | changes 3, 21, 22 |
| `noticeRef` cannot serve both the WhatsApp line and the notice | Major | PROPOSE FIX | no shared helper; per-entry-point table in §3.2; WhatsApp bytes pinned by TC-1054 |
| The read mark is unsigned, tied to no store, and never moves back | Major | PROPOSE FIX | effective mark = 0 when above the highest notice seq; POST rule `max(effective, min(seq, highest))`; persistence stated (§3.5, §3.8) |
| A Notifications page open in a background tab marks everything read | Major | PROPOSE FIX | the seen POST fires only while visible (§3.8) |
| Bell catch-up on reconnect is claimed but not true | Major | PROPOSE FIX | the `open` handler fetches the bell (§3.9) |
| "14 call sites" comes from a grep that does not find the call paths | Nit | PROPOSE FIX | §3.2 lists the paths |
| Line references that have drifted | Nit | PROPOSE FIX | re-anchored |
| The architecture register of event additions is not in the change list | Nit | PROPOSE FIX | change 5 |
| Is the 300-rune cap applied before or after the suffix? | Nit | PROPOSE FIX | before; the suffix is never cut (§3.3 step 4) |
| How a "GitHub repository" is detected is not decided | Nit | PROPOSE FIX | `parseRepo` + `prPageURL`, every forge (§3.6) |
| The complexity claim is wrong for the product filter | Nit | PROPOSE FIX | no filter; claim limited |
| `Unread` is computed for signed-out renders | Nit | PROPOSE FIX | only when signed in (§3.7) |
| Replay refusal is not reachable from the notifier | Nit | PROPOSE FIX | §3.5 says so |
| "No schema change" sits awkwardly next to BR-05 | Nit | PROPOSE FIX | reworded (§2) |
| The live pane refresh must keep the filter | Nit | PROPOSE FIX | moot: no filter |
| No success metric, and the security-lens trigger is not stated | Nit | PROPOSE FIX | header |
