<!-- Round 1, 2026-12-04. Lens: comprehension. Target: docs/designs/notification-bell.md (rev 1). Verbatim reviewer output. -->

# Comprehension review: `docs/designs/notification-bell.md`

## Paraphrase

### What this proposes

1. **A new event type, `NoticeRaised`** (execution group, next to `ContactNotified`). Every line the WhatsApp notifier is asked to send is recorded as one of these events. The event holds:
   - the line's text, capped at 300 runes, with GAOS's card or PR reference appended and no URLs;
   - an event `Kind` of `KindInfo`, so the floor's `Notifs` counter does not move;
   - the notice kind in `Payload.Rule`;
   - the card id in `Payload.Task`;
   - a PR reference (`owner/repo#n` or `#n`) in `Payload.Reason`.

   The fold skips the type explicitly. The catalog document and the catalog test gain it. Brain Town ignores it.
2. **A private `raise(...)` method on the notifier.** It is called first in `notifyTo`, `Notify` and `NotifyPR`, before the WhatsApp-off, group-linked and quiet checks. Quiet kinds are not raised. A failed raise is logged and the send goes on. A new helper, `noticeRef`, builds the reference suffix for both WhatsApp and the notice.
3. **Three new `Store` methods: `RaiseNotice`, `Notices` and `NoticesAfter`.**
   - MemStore keeps an index of the notice events (`noticeAt`), kept up to date at the three places an event is appended, through one new helper (`indexEvent`).
   - ArcadeStore wraps the write in `mutate`.
   - `readOnly` refuses the write.
4. **A Notifications view** at `/notifications` and `/ui/bo/notifications`. It has a product filter, shows the newest 200 notices with a Card link and a PR link, marks unread rows, and is served `no-store`.
5. **A bell in the back-office bar** with an unread badge. `View.Unread` is computed in `newView`. A `GET /ui/notices/bell` fragment returns just the bell, for live refresh.
6. **A read mark held in a cookie (`gaos_notice_seen`).** It is set by `POST /ui/notices/seen`, which the Notifications list fires on load. The mark is per browser, not per account.
7. **Live updates.** `sseName` maps `NoticeRaised` to `notice`. `live.js` refreshes the bell after a 200 ms debounce, and refreshes the pane when the Notifications view is open.
8. **No schema change and no migration.**

### How the existing system works, per this document

- The notifier has three entry points. Each returns at once when WhatsApp is off or the product's group is not linked.
- A sent line leaves a `ContactNotified` event that holds the alias, the kind and the outcome, and never the text (D-088).
- The unit-checks poller sends the Jenkins no-CI line once a day through `NotifyPR`, which appends `· PR #n`.
- Events are persisted, reloaded at boot, and published to the SSE broker. The broker names hints `question`, `task` or `event`, and replays missed hints from `Last-Event-ID`.
- Quiet kinds (`automation:routine`, D-123) are never sent.
- Back-office routes need a session. POSTs pass a cross-origin check.
- Per the document, every mutation re-renders the back-office sheet. Checked below: this is not accurate.

I could paraphrase every section. There is no comprehension Blocker.

## Findings

### `dashboard/notices_test.go` already exists - Severity: Major
- Affected scope: §4 rows 6 and 18 ("`dashboard/notices_test.go` (new)"); §5 ("New, in `dashboard/notices_test.go`").
- Finding: The file exists today. It holds the D-101 manual-review notice tests (`noticeServer`, `waCounter`, `TestManualLabelSendsOneNotice`, `dashboard/notices_test.go:13-60`). Its own header says "The manual-review notices". The design treats it as a new file, so an implementer would either overwrite those tests or clash with the helpers. The planned `dashboard/notices.go` would also share the "notice" name with an unrelated D-101 feature.
- Recommendation: Put the 12 tests in a file that does not exist yet (for example `bell_test.go` or `noticeraised_test.go`), or say plainly that they are appended to the existing file. Consider the same for `notices.go` and `templates/notices.html`.

### Two existing route tests will fail and are not in the change list - Severity: Major
- Affected scope: §4 change list; §5 "Existing tests that change".
- Finding:
  - `dashboard/urls_test.go:233` requires exactly 14 page patterns ("eleven views, a product section, the redirect and the card link"). Adding `{"notifications", …}` to `pageViews` makes it 15.
  - `dashboard/auth_test.go:259-297` (`readOnlyGET`) must list every GET pattern, and `TestEveryRouteIsClassified` (`auth_test.go:365-368`) fails on any GET that is missing. Both `GET /notifications` and `GET /ui/notices/bell` are missing.
  - §5 names only the catalog test and two event-counting tests. This breaks README rule 3 (the change list must be complete).
- Recommendation: Add `dashboard/urls_test.go` (count 14 → 15, and the message text) and `dashboard/auth_test.go` (two `readOnlyGET` entries, each with its reason) to §4 and to §5's list of existing tests that change.

### `raise` panics on a notifier with no store - Severity: Major
- Affected scope: §3.2 "`n == nil`: raise returns at once; tests that build no notifier are unaffected".
- Finding: `TestANilNotifierIsSilent` (`dashboard/notify_test.go:90`) calls `(&notifier{}).Notify(...)`, which is a non-nil notifier with a nil `st`. Today it returns at `n.wa == nil` (`notify.go:252`). Once `raise` runs first, `n.st.RaiseNotice` is called on a nil interface and panics. The guard the design gives (`n == nil`) does not cover this case, so the claim "tests … are unaffected" is wrong.
- Recommendation: Specify `if n == nil || n.st == nil { return }` in `raise`, and name this existing test as one that must keep passing.

### How the notice text and reference are built is left undecided - Severity: Major
- Affected scope: §3.1 Text and Payload.Reason; §3.2 table; §3.3.
- Finding: Two engineers would build different things here.
  - **The text suffix.** `raise` takes `(productID, kind, text, ref, cardID string)` and has no owner, repo or number, so it cannot call `noticeRef(owner, repo, num, cardID)` itself. The document does not say whether the caller passes the text with the suffix already added, or `raise` adds it.
  - **The table contradicts itself.** The `notifyTo` row passes `""` for ref and then says "(ref from `prKeyParts(t.DedupKey)` when it parses)".
  - **`noticeRef` cannot serve both lines.** `Notify` and `notifyTo` always send `" · card "+t.ID` followed by the URL lines (`notify.go:95`, `notify.go:260`). `NotifyPR` prefers `· owner/repo#n` over `· card` (`notify.go:297-312`). One `noticeRef(owner, repo, num, cardID)` that both lines use would either change `Notify`'s WhatsApp wording, which breaks the §7 non-goal "same words", or need a mode flag the design does not mention.
  - **Planner keys.** `cardLines` maps planner keys through `plannerSourcePR` before `prKeyParts` (`notify.go:46-49`). §3.2 calls `prKeyParts(t.DedupKey)` directly, so an automation-planner card would lose its PR reference.
- Recommendation: Give the exact signature and the exact text for each entry point. For example: Notify and notifyTo produce `text + " · card " + t.ID`, with ref = `owner/repo#n` from `plannerSourcePR` then `prKeyParts`. NotifyPR produces `text + firstLine(suffix)`. State that the WhatsApp string is byte-for-byte unchanged, and fix the table row.

### A product filter marks other products' notices as read - Severity: Major
- Affected scope: §3.5 Filter; §3.7 "Set by … `{"seq":"<max seq on the page>"}`"; §3.4 `NoticesAfter`.
- Finding: The mark is one global sequence number, and `NoticesAfter` counts across all products. If the page is opened with `?product=A`, it posts A's highest seq. Unread notices of product B with a lower seq then fall at or below the mark and leave the badge, although the operator never saw them. The 200-row limit has a milder version of the same effect.
- Recommendation: Decide one of these: post the mark only from the unfiltered view; post the global highest notice seq only when the list is unfiltered; or document that a filtered view clears every product's badge. Add a test for whichever you choose.

### The rule for clamping the read mark contradicts itself and fails after a sequence reset - Severity: Major
- Affected scope: §3.7 "clamps `seq` to the store's current highest notice seq, never lowers an existing mark"; §5 test 10.
- Finding: When the cookie already holds a value above the store's highest notice seq, "clamp" and "never lower" disagree. That happens with the local memory-only stack: `main.go:875-878` calls an unconfigured database "the local stack", the store holds its events in memory, so `seq` restarts at 0 on every boot. It also happens after a database wipe or restore. If "never lower" wins, the badge stays at 0 until new notices pass the old cookie value, and opening the page cannot fix it.
- Recommendation: Say which rule applies when the existing cookie is above the highest notice seq. The likely answer is to clamp the existing value too, and to treat a cookie above the highest seq as 0 when rendering. Extend test 10 to cover it.

### The bell's freshness rests on a wrong premise - Severity: Major
- Affected scope: §3.6 "every render of the sheet — and every mutation re-renders it — prints the right count"; §3.8 "A reconnecting client catches up through `Last-Event-ID` … the hints it replays include missed `NoticeRaised` events".
- Finding: The premise does not hold in three places.
  - **Mutations.** A mutation response appends `oob-chrome` (`templates/chrome.html:61-67`: stat strip, needs chip, toast), not the back-office sheet. A bell that lives only in `.bo-end` is not refreshed by mutations.
  - **The existing pattern.** The needs chip is refreshed through a slot by selector (`hx-swap-oob="innerHTML:#needsSlot"`, `chrome.html:76-89`), because the sheet is itself an oob swap unit. The design puts `id="bellSlot"` on the `<a>` and uses `hx-swap-oob="true"`, which departs from that pattern without saying why.
  - **Reconnects.**
    - After a `CLOSED` error, `live.js` builds a new `EventSource` (`static/live.js:336-341`). A new `EventSource` sends no `Last-Event-ID`, so nothing is replayed.
    - The `open` handler re-fetches only `ui/needs` (`live.js:321-329`).
    - Even replay is capped at the last 200 events (`broker.go:27`, `147-149`).

  As a result, the badge can stay stale until the next full navigation.
- Recommendation:
  - Put the bell in a slot (`<span id="bellSlot">`) that is refreshed by selector, like `needsSlot`.
  - Add a signed-in-only bell oob to `oob-chrome`, or drop the "every mutation" claim.
  - Have the `open` handler also `get("ui/notices/bell")`.
  - Correct the claim about `Last-Event-ID`.

### Stale line references - Severity: Nit
- Affected scope: §1, §3.1, §3.3, §3.8, §4.
- Finding: Several `file:line` anchors point to the wrong lines:
  - The `· PR #<n>` suffix is built at `notify.go:310-311`; `316-317` is the outcome assignment.
  - The suffix code is at `notify.go:297-312`, not `304-318`.
  - `contacts.go:90-96` is `notifyKinds`; `notifyKindDocs` is the table that ends at line 87.
  - `07-events.sql`: `type` is at line 23 and `payload` at line 27, not 22 and 26.
  - `refreshPane` is at `live.js:92-97`, not `80-95`.
- Recommendation: Re-anchor these lines.

### "kind" and `Payload.Reason` each carry two meanings - Severity: Nit
- Affected scope: §3.1, §3.4 `Notice{…Kind…}`, §3.5 "the kind as a mono chip".
- Finding: "Kind" means both `Event.Kind` (always `KindInfo`) and the notice kind (stored in `Payload.Rule`, exposed as `Notice.Kind`). `Payload.Reason` holds the delivery outcome in `ContactNotified` (`contacts.go:387`) but a PR reference in `NoticeRaised`.
- Recommendation: Call the notice kind "notice kind" or "rule" throughout, and say once that `Reason` is reused here with a different meaning.

### "No schema change" is worded against BR-05 - Severity: Nit
- Affected scope: §2 last sentence; §4 last paragraph.
- Finding: BR-05 (`brd.html:1230`) says "A new event type is a schema change to the fold, not a free addition." The design does make that change (§3.1, §4 rows 1-4). It means "no database schema change", but it says "no schema change".
- Recommendation: Write "no database schema statement changes; this is a BR-05 catalog change (catalog, constant and fold together)".

### Which routes `main.go` gains is unclear - Severity: Nit
- Affected scope: §4 row 10 ("three routes").
- Finding:
  - `GET /notifications` is registered automatically from `pageViews` (`main.go:724-726`, `urls.go:79-85`).
  - `GET /ui/bo/notifications` comes from the existing `GET /ui/bo/{view}`.
  - §3.6 and §3.7 name only two new handlers.

  So "three routes" does not match.
- Recommendation: List the route patterns added in `main.go` by name.

### The PR link is limited to GitHub, though the link builder already handles GitLab - Severity: Nit
- Affected scope: §3.5 List ("when the repository is a GitHub repository").
- Finding: `githubPRURL` delegates to `prPageURL`, which already builds GitLab merge-request URLs (`repoid.go:152-157`). BR-68, as amended by D-113, treats forge PR URLs as the link lines. The design also does not say how a stored `owner/repo#n` with a nested GitLab path is split back into its parts.
- Recommendation: Either link every forge, splitting on the last `#` and calling `prPageURL(entry, n)`, or record why GitLab links are left out.

### The starting payload for `NoticeRaised` is not stated - Severity: Nit
- Affected scope: §3.1, §3.4.
- Finding: `RecordNotification`, the method the design says to model on, starts from `deskPayload(...)`, which sets `Task` to the desk's current task (`store_mem.go:557-559`, `contacts.go:386`). If `RaiseNotice` copies that pattern, a notice with no card gets the desk's task in `Payload.Task`. The page would then render a wrong Card link, and the SSE hint would carry the wrong `task`.
- Recommendation: Say that the payload is built fresh: `EventPayload{Rule, Task: card, Reason: ref}`.

### The complexity claim does not hold for the filter or the product select - Severity: Nit
- Affected scope: §3.4 "Both are O(log n + limit)".
- Finding: `Notices("p-1", limit)` walks the index of all notices until it finds `limit` notices of one product. For a product with few notices, that is a scan of every notice. The "products that have at least one notice" select in §3.5 also needs a full pass.
- Recommendation: Limit the claim to `NoticesAfter` and the unfiltered list, or add a per-product index.

### The call-site count is not reproducible - Severity: Nit
- Affected scope: §3.2 "The 14 call sites … (`grep …`)".
- Finding: The grep counts the definition `prreview.go:547`. It misses calls made through function values: `rv.notify`, `tp.notify`, `ap.notify`, `tp.direct` (= `nt.notifyTo`, `main.go:607`) and `flow.notifyPR` (`main.go:631-633`). The conclusion still holds, because every one of those reaches the three entry points.
- Recommendation: Replace the number with the wiring list in `main.go:591-633`.

### Test 6 is vague - Severity: Nit
- Affected scope: §5 item 6 ("survives a reload of an `ArcadeStore`-shaped restore").
- Finding: The phrase does not say which fixture is used. An existing one is `arcadeOver` / `fakeGraph` (`bundles_test.go:661-662`).
- Recommendation: Name the fixture and the boot path the test runs.

Sections that hold up: the Brain Town claim (`braintown.go:308-313` and `401-403`, both confirmed), the auth and gate claims (`auth.go:505-524`, `auth.go:612-660`), the `noStoreView` entry, the read-only refusal, the fold case, and the alternatives and non-goals.

Counts: B=0 M=7 N=9

---

## Author's triage (round 1)

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| `dashboard/notices_test.go` already exists | Major | PROPOSE FIX | new files are `bell.go`, `bell_test.go`, `bell.html` |
| Two existing route tests will fail and are not in the change list | Major | PROPOSE FIX | changes 21, 22 |
| `raise` panics on a notifier with no store | Major | PROPOSE FIX | `n.st == nil` guard; TestANilNotifierIsSilent named |
| How the notice text and reference are built is left undecided | Major | PROPOSE FIX | §3.2 table, §3.3 steps |
| A product filter marks other products' notices as read | Major | PROPOSE FIX | filter dropped |
| The rule for clamping the read mark contradicts itself | Major | PROPOSE FIX | §3.8 effective mark and POST rule |
| The bell's freshness rests on a wrong premise | Major | PROPOSE FIX | chip pattern; `open` fetch |
| Stale line references | Nit | PROPOSE FIX | re-anchored |
| "kind" and `Payload.Reason` each carry two meanings | Nit | PROPOSE FIX | "notice kind" defined; Reason's reuse stated |
| "No schema change" is worded against BR-05 | Nit | PROPOSE FIX | reworded |
| Which routes `main.go` gains is unclear | Nit | PROPOSE FIX | named in change 11 |
| The PR link is limited to GitHub | Nit | PROPOSE FIX | `prPageURL` |
| The starting payload for `NoticeRaised` is not stated | Nit | PROPOSE FIX | built fresh (§3.1) |
| The complexity claim does not hold for the filter | Nit | PROPOSE FIX | no filter |
| The call-site count is not reproducible | Nit | PROPOSE FIX | paths listed |
| Test 6 is vague | Nit | PROPOSE FIX | TC-1057 names `arcadeOver`/`fakeGraph` |
