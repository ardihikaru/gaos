<!-- Round 1, 2026-12-04. Lens: zoomout. Target: docs/designs/notification-bell.md (rev 1). Verbatim reviewer output. -->

# Zoom-out review: `docs/designs/notification-bell.md`

The design addresses the root problem. A notice is lost when WhatsApp is off, because all three entry points return early (`notify.go:85`, `:252`, `:277`). The fix records the notice before those checks, and it reuses the event stream, the broker and the fold rather than adding a new store. Recording it as an event (§3.1), raising it in the notifier (§3.2) and the rejected alternatives (§6) are sound and fairly argued. I checked these claims and they hold:
- the three append sites (`store_mem.go:532`, `conversation.go:747`, `store_arcade.go:2137`)
- `quietNotice` (`contacts.go:110-113`)
- the event catalog cannot change except through the fold (BR-05, `brd.html:1230`)
- the stream is append-only: `s.events` is only ever appended to, so an index into it stays valid.

The problems are where the design invents its own way of doing something the codebase already does, and in two places where the read-mark plan gives a wrong result.

### The bell does not follow the existing "Needs you" chip pattern, and `chrome.html` is missing from the change list - Severity: Major
- Affected scope: §3.6 (the bell carries `hx-swap-oob="true"`; "every mutation re-renders it"), §4 change list
- Simplicity rationale: The bar already has a live-counted badge with exactly this shape: the "Needs you" chip. Its slot is `backoffice.html:129`, its template is `chrome.html:80-87`, and its out-of-band copy is `chrome.html:89` (`hx-swap-oob="innerHTML:#needsSlot"`, guarded by `.SignedIn`). It is added to every mutation response through `oob-chrome` (`chrome.html:63-67`). The comment at `chrome.html:76-78` says why the chip itself carries no `hx-swap-oob`: "an oob element inside another is ambiguous". The design puts the out-of-band attribute on the bell element itself, which that comment warns against. It also says every mutation re-renders the bell, but that only happens if the bell is added to `oob-chrome`. Neither `oob-chrome` nor `chrome.html` is in §4.
- Recommendation: Copy the chip pattern one-for-one:
  - a `<span id="bellSlot">` in `.bo-end`;
  - a `bell` template;
  - a `bell-oob` template that swaps `innerHTML:#bellSlot` and renders only when signed in;
  - `bell-oob` added to `oob-chrome`.

  Add `dashboard/templates/chrome.html` to §4, or say that these templates live in `notices.html` and are included from `oob-chrome`.

### One read-mark number plus a product filter marks other products' notices as read without showing them - Severity: Major
- Affected scope: §3.5 (filter `?product=<id>`), §3.7 (`hx-vals='{"seq":"<max seq on the page>"}'`), §3.6 (`NoticesAfter` counts across all products)
- Simplicity rationale: The mark is a single global sequence number. Suppose an operator opens `/notifications?product=p-1`, and the newest notice there has seq 900. The mark moves to 900. Every notice of p-2 with a seq below 900 is now counted as read, though it was never on screen. Two features (the product filter and the single-number mark) combine into a wrong count.
- Recommendation: Take the smaller option first: drop the product filter in v1. The design already accepts "no pagination", and 200 rows across all products is one page. That also removes the `productID` parameter from `Notices` and the unspecified "products that have at least one notice" query. If the filter has to stay, advance the mark only from the unfiltered view, and state that rule.

### The reconnect catch-up claim is false for the path where the browser rebuilds the stream - Severity: Major
- Affected scope: §3.8 last bullet ("A reconnecting client catches up through `Last-Event-ID`")
- Simplicity rationale: `Last-Event-ID` (`broker.go:139`) is only sent when the browser's own `EventSource` retries. When the stream is closed (after a 401, a 501 or a proxy error page), `live.js:336-341` creates a new `EventSource`, which sends no `Last-Event-ID`. That is why the `open` handler re-fetches the chip directly (`live.js:328`, `get("ui/needs")`). The design adds no matching call, so the bell stays stale after that kind of reconnect.
- Recommendation: Add `get("ui/notices/bell")` next to `get("ui/needs")` in the `open` handler, and drop the claim that `Last-Event-ID` covers every reconnect.

### `noticeRef` cannot be "used by both" without changing the WhatsApp wording - Severity: Major
- Affected scope: §3.2 table (`notifyTo`/`Notify`: ref from `prKeyParts(t.DedupKey)`), §3.3 (`noticeRef(owner, repo, num, cardID)` "used by both the WhatsApp line and the notice"), §7 ("in the same words")
- Simplicity rationale: The two suffixes differ today:
  - `Notify` and `notifyTo` always write `" · card "+t.ID` and then URLs (`notify.go:95`, `:260`). The pull request appears only as a URL, and that URL comes from `cardLines`, which first rewrites planner keys through `plannerSourcePR` (`notify.go:46-48`).
  - `NotifyPR` writes `· owner/repo#n` when it has a repository (`notify.go:299-312`).

  A shared `noticeRef(owner, repo, num, cardID)` fed the parsed owner/repo/number would turn `Notify`'s WhatsApp line into `· owner/repo#n`, which breaks the §7 non-goal. Feeding it only the card id makes the notice text say `· card X` while `Reason` holds `owner/repo#n`. The design also skips the `plannerSourcePR` rewrite. Two engineers would build two different things.
- Recommendation: Leave the WhatsApp suffix code as it is. State the notice rule as data, not as a helper: "text = caller's text + `· card <id>` (Notify/notifyTo) or `· owner/repo#n` / `· card <id>` / `· PR #n` (NotifyPR, first matching case); Reason derived after the `plannerSourcePR` rewrite, exactly as `cardLines` does." Remove the helper's signature from the design (see the altitude nit below).

### The 300-rune cap rebuilds an existing helper - Severity: Nit
- Affected scope: §3.1 Text, §5 test 5
- Simplicity rationale: `clipEllipsis(s, n)` already exists (`handlers_bo.go:444-449`). It counts runes and appends `…`, so `clipEllipsis(text, 299)` gives exactly 300 runes ending in `…`. `clipRunes` (`board_page.go:216`) and `clip` (`seq.go:107`) also exist.
- Recommendation: Name `clipEllipsis(…, 299)` in §3.1.

### The pull-request link is limited to GitHub for no reason - Severity: Nit
- Affected scope: §3.5 List ("when the repository is a GitHub repository")
- Simplicity rationale: `githubPRURL` (`publicurl.go:43-48`) calls `prPageURL` (`repoid.go:152-157`), which already returns the GitLab URL for a GitLab entry. The extra check is new code that removes the link for GitLab products.
- Recommendation: Link whenever `Ref` parses to repository plus number, through `prPageURL`, and delete the GitHub condition.

### `indexEvent` folds an unrelated refactor into the hot append path - Severity: Nit
- Affected scope: §3.4 MemStore bullet
- Simplicity rationale: A per-type index is defensible, because the stream is unbounded (BR-04) and `newView` runs on every render (`main.go:892`). Moving the `needsNotice` increment into a new shared helper is a different change: it touches the floor's `Notifs` counter at all three append sites for no benefit to this feature. The design itself says that counter "belongs to the floor, not to the bell". The bullet also drops to implementation detail (slice name, binary search, cost estimate). The cost estimate is not even true for `Notices` with a product filter, which walks more than `limit` entries.
- Recommendation: Say only "MemStore keeps the seqs of `NoticeRaised` events, appended at the three append sites; `NoticesAfter` does not scan the stream". Leave the `needsNotice` lines as they are.

### The filter does not reuse the inbox's filter model - Severity: Nit
- Affected scope: §3.5 Filter, §4 row 13 (`BOView.Notices (rows, filter, products)`)
- Simplicity rationale: The inbox builds its product filter from the rows it already has, as `bo.Filter` / `bo.Filters []InboxFilter` (`handlers_bo.go:811-824`). `live.js` keys a refresh on `data-filter` (`live.js:88`). The design defines a parallel set of fields.
- Recommendation: If the filter survives the Major above, reuse `bo.Filter`/`bo.Filters` and `data-filter`.

### `Unread` is computed for signed-out renders - Severity: Nit
- Affected scope: §3.6 (`newView` sets `Unread` from `NoticesAfter(...)`)
- Simplicity rationale: `Needs` in the same struct goes through `needsCount`, which returns 0 when signed out (`handlers_bo.go:740-743`). `newView` also serves the login sheet (`handlers_bo.go:140-143`).
- Recommendation: Compute `Unread` only when `SignedIn`, the same way `needsCount` does.

### The counts in the document are inexact or not written down - Severity: Nit
- Affected scope: §3.2 ("The 14 call sites outside `notify.go`"), §4
- Simplicity rationale:
  - **Call sites:** the stated grep returns 14 lines outside `notify.go`, but one is the definition of `notifyIf` (`prreview.go:547`), so there are 13 call sites. The function values passed in as `notify: nt.Notify` / `direct: nt.notifyTo` (`main.go:591-608`, `:631-633`) are not counted at all. The conclusion still holds, because everything goes through the three methods.
  - **Files:** §4 has 22 rows. My count is 27 files, 3 of them new: rows 1-6 give 6, row 7 gives 3, rows 8-10 give 3, row 11 gives 2, rows 12-20 give 9, row 21 gives 3, row 22 gives 1. Add 1 for `chrome.html` (first Major) and it is 28 files.
  - **Tests:** 12 new tests matches 12 new QA rows.
- Recommendation: Say "13 call sites plus the function values wired in `main.go`", and state the file total with the arithmetic above.

Counts: B=0 M=4 N=6

---

## Author's triage (round 1)

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| The bell does not follow the existing "Needs you" chip pattern | Major | PROPOSE FIX | slot + `bell` + `bell-oob` in `oob-chrome`; `chrome.html` is change 17 |
| One read-mark number plus a product filter marks other products' notices read | Major | PROPOSE FIX | filter dropped |
| The reconnect catch-up claim is false | Major | PROPOSE FIX | bell fetched on `open` |
| `noticeRef` cannot be "used by both" | Major | PROPOSE FIX | per-entry-point table; WhatsApp code untouched |
| The 300-rune cap rebuilds an existing helper | Nit | PROPOSE FIX | `clipEllipsis` |
| The pull-request link is limited to GitHub for no reason | Nit | PROPOSE FIX | `prPageURL` |
| `indexEvent` folds an unrelated refactor into the hot append path | Nit | PROPOSE FIX | `needsNotice` lines left alone |
| The filter does not reuse the inbox's filter model | Nit | PROPOSE FIX | moot: no filter |
| `Unread` is computed for signed-out renders | Nit | PROPOSE FIX | guarded |
| The counts in the document are inexact or not written down | Nit | PROPOSE FIX | paths listed; file arithmetic in §4 |
