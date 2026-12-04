# The notification bell — every notice in GAOS, live

**Status:** Approved (rev 4, after round 3; approved by the operator 2026-12-04; rebased on `main` at `e5a0015`)
**Decision:** D-128 (recorded with the implementation; D-127 is the linked-repositories editor)
**Version:** v0.86.0
**Author:** the elephant (one session); reviewers: the five `gaos-goldfish-*` lenses. The security
lens applies: the change adds back-office routes, a cookie and a new stored text
(`docs/rules/gaos-design-review.md`, "The security criterion").

**Success:** with WhatsApp off, every `NotifyPR`, `Notify` and `notifyTo` call of a non-quiet kind
produces exactly one `NoticeRaised` event or is counted as dropped (§3.4), and a signed-in operator sees
it on `/notifications` and in the bell's count without reloading.

## 1. The problem

GAOS tells people things only through WhatsApp. The notifier (`dashboard/notify.go`) has three
entry points: `notifyTo` (`notify.go:84`), `Notify` (`notify.go:251`) and `NotifyPR`
(`notify.go:276`). Each one returns at once when WhatsApp is off or the product's group is not
linked (`notify.go:85`, `notify.go:252`, `notify.go:277`). What it does send is recorded as a
`ContactNotified` event that holds the alias, the kind and the outcome, and by design never the
text (`dashboard/contacts.go:379-393`; the data-model row at
`artifacts/v1/gaos-arcadedb-model.html:1430`, "never the destination, never the body").

Take this line from the unit-checks poller:

```
no unit-test result from Jenkins on a merge; is the Jenkins stage installed? · PR #5040
```

`dashboard/unitpoll.go:122` writes the text, `unitpoll.go:277-287` sends it once a day through
`NotifyPR`, and `NotifyPR` appends `· PR #<n>` at `notify.go:310-311`. The line exists nowhere
inside GAOS. An operator who is not in the WhatsApp group never sees it, nor does anyone on a
product whose group is not linked, and nobody can read it again once the chat has scrolled past.

The operator asked for these lines to be in GAOS: a bell icon in the back-office bar, a
notifications page, and live updates over server-sent events.

## 2. What changes, in one paragraph

Every line the notifier is asked to deliver is first recorded as one new event, `NoticeRaised`.
The event holds a cleaned, screened, one-line copy of the text, the notice kind, the product, the
card it is about and the pull request it names. This happens before the WhatsApp checks, so it
happens whether WhatsApp is on, linked or failing. The back-office bar gets a bell that shows how
many notices this browser has not seen. The bell opens a new global view, **Notifications**, at
`/notifications`, which lists the newest 200 notices. The existing SSE stream
(`GET /events/stream`, `dashboard/broker.go:114-188`) already sends a hint for every event. A
`NoticeRaised` hint goes out under a new SSE event name, `notice`, and `static/live.js` refreshes
the bell (and the page, when it is open) when one arrives. The read mark is a cookie that holds a
sequence number. **No database schema statement changes and nothing is migrated.** This is a
BR-05 catalog change (`pustaka/docs/product/brd.html:1230`): the constant, the fold case, the
catalog document, the catalog test and the landing page's event count
(`landing-page/index.html:154`, `data-fig="events"` 66 → 67, checked by `deploy/check-stacks.sh:458-468`,
TC-623) land together.

## 3. Decisions

### 3.1 The record is a new event type, `NoticeRaised`

The event stream is GAOS's record (BR-04, append-only). It is already persisted
(`store_arcade.go:1350-1358`, which writes `Text`, `Kind` and the payload for each event) and
already reloaded at boot (`store_arcade.go:2121-2143`). It is also what the SSE broker fans out
(`store_mem.go:534`, `s.live.Publish(e)`). A notice is an event, so it lives there.

- **Type:** `NoticeRaised`, in the *execution* group of the catalog, next to `ContactNotified`.
- **DeskID:** the product id.
- **Event.Text:** the stored text, built by the rule in §3.3.
- **Event.Kind:** `KindInfo` for every notice. `needsNotice` (`questions.go:100-103`) counts
  `KindWarn` and `KindFail` into the floor's `Notifs` counter (`store_mem.go:530-532`). That
  counter belongs to the floor, so a notice must not move it.
- **Payload:** built fresh, never from `deskPayload` (which would put the desk's current task in
  `Task`, `store_mem.go:558-560`). It is `EventPayload{Rule: <notice kind>, Task: <card id or "">,
  Reason: <pull-request reference or "">}`. In this event, `Reason` holds a pull-request reference
  (§3.2), not an outcome as it does in `ContactNotified` (`contacts.go:387`). In this document,
  **"notice kind"** means the string the caller passes to the notifier (`unit:failure`,
  `review:high`, `e2e:failure`, `pr:…`, `bundle:…`). It never means `Event.Kind`.

`fold.go:439-450` gains `NoticeRaised` in the "recorded on the timeline" case, so the fold skips it
by name (BR-05). The catalog document (`artifacts/v1/gaos-arcadedb-model.html:780`, the group list;
a new row after line 1430; a D-128 paragraph) gains it. So do the architecture page's
per-release register of event additions (`pustaka/docs/architecture/graph.html:130-154`, "v0.86.0
adds one event") and the catalog test (`dashboard/events_test.go:17-55`). `drive()` in the same
file (`events_test.go:136`) gains one `RaiseNotice` call, so that
`TestTheUnemittedNamesAreExactlyTheOnesStillOwedToLaterModules` (`events_test.go:126-131`) sees the
event emitted.

**Why text is stored now, when `ContactNotified` deliberately stores none.** `ContactNotified`
records a *delivery to a person*, so storing the body next to the alias would build a per-person
message log. `NoticeRaised` records the *fact GAOS noticed*, with no destination, no alias and no
account.

The callers do not all write tame text, though. Round 1 found these:
- a pull-request URL (`autofixpr.go:450`);
- a summary the model wrote, plus a URL on its own line (`automationplanner.go:847-850`);
- a raw `err.Error()` (`automationplanner.go:825`);
- an API client's name (`api_tasks.go:308`);
- QA reasons (`qajobs.go:518`, `testplanner.go:195`).

So the stored text is never the caller's text as given. It is cleaned and screened by §3.3 first.
These texts are untrusted under BR-53 (`brd.html:1362`), and §3.3 treats them the way
`screenDefectText` treats a defect's title (`defects.go:310-321`).

**The audience changes.** A line that `notifyTo` or `route` sends to one person
(`notify.go:61-80`, `notify.go:225-247`; `testplanner.go:343`) is now also readable by every
back-office account. Back-office accounts have no per-product scope. D-128 records that a notifier
line is product information, never anything only its recipient may see, and BR-68
(`brd.html:1313`) gains an amendment note saying so (change 28). A future caller that needs a
private line must not use the notifier. No test enforces it: notice kinds are free strings at the
call sites, and the rule is a review rule, like BR-68's routing.

**Brain Town.** The emitter's `Tap` admits only three event types (`braintown.go:309-313`) and never
reads `Event.Text` (`braintown.go:43-44`). `NoticeRaised` is not among those types, so nothing
about a notice leaves the instance.

### 3.2 Where the notice is raised, and what it holds

A new notifier method, `raise(ctx, productID, kind, text, suffix, ref, card string)`, is called
**first** in each entry point, before the `n.wa == nil`, `covers` and `quietNotice` checks. Its
first line is `if n == nil || n.st == nil || quietNotice(kind) { return }`. The `n.st == nil` guard
keeps `TestANilNotifierIsSilent` (`notify_test.go:90`) passing, because that test calls
`(&notifier{}).Notify(...)`.

**`raise` never waits on the store.** Under ArcadeDB a store write runs inside `mutate`, which holds
the store-wide lock for a database transaction (`store_arcade.go:670-682`) of up to 30 s per
statement (`arcade.go:75`), and several callers pass `context.Background()`. So `raise` builds the
stored text (§3.3), applies the guards (§3.4), and hands the notice to a buffered channel,
`notifier.noticeQ chan queuedNotice` (capacity **256**; `type queuedNotice struct{ productID
string; in NoticeIn }` in `bell.go`), with a non-blocking send. The channel is made in the
`&notifier{…}` literal at `main.go:527`, before any goroutine that uses the notifier starts
(`go jr.Run(ctx)`, `main.go:561`). One goroutine, `notifier.runNotices(ctx)`, started right after
the literal, only receives from it and calls `RaiseNotice` with
`context.WithTimeout(ctx, 10*time.Second)`; `main.go` logs `notice: queue worker on`. When `ctx`
ends, the worker drains what is already queued for at most 2 s, then returns. A full channel drops
the notice as `queue`; a store error drops it as `store` (§3.4). When `noticeQ` is nil (every
existing test literal), `raise` calls `RaiseNotice` directly with
`context.WithTimeout(ctx, 10*time.Second)`, so tests stay synchronous. The WhatsApp
send therefore never waits on the database, and the order of the raise and the send stops
mattering.

The WhatsApp strings are **byte-for-byte unchanged**. No WhatsApp code is refactored. `raise`
gets the pieces it needs from the table below, which each entry point computes from the values it
already holds:

| Entry point | `suffix` | `ref` (stored in `Reason`) | `card` (stored in `Task`) |
|---|---|---|---|
| `notifyTo(t, …)` | `" · card " + t.ID` | `owner/repo#n` when `prKeyParts(key)` parses, where `key` is `t.DedupKey` after the same `plannerSourcePR` remap `cardLines` applies (`notify.go:44-48`); else `""` | `t.ID` |
| `Notify(t, …)` | same as `notifyTo` | same as `notifyTo` | `t.ID` |
| `NotifyPR(productID, owner, repo, num, kind, text, cardID)`, owner, repo and num set | `" · " + owner + "/" + repo + "#" + n` | `owner/repo#n` | `cardID` |
| `NotifyPR`, else `cardID` set | `" · card " + cardID` | `""` | `cardID` |
| `NotifyPR`, else `num > 0` | `" · PR #" + n` | `"#" + n` | `""` |
| `NotifyPR`, none | `""` | `""` | `""` |

The `NotifyPR` rows follow the order of its existing `switch` (`notify.go:297-312`). The ref
computation for `Notify`/`notifyTo` lives in one helper, `noticeRefOf(t TaskRecord) string`. Every
path into the notifier ends in one of these three entry points. That includes the function-field
paths wired at `main.go:591-633`: `rv.notify`, `tp.notify`, `tp.direct` (that is, `nt.notifyTo`),
`ap.notify`, `flow.notifyPR`, `poller.unitNotify` and `srv.unitNotify`. Their callers include
`autofixpr.go:450`, `automationplanner.go:825,855`, `defecttriage.go:798`, `prreview.go:410,551`,
`prrevision.go:686,991`, `testplanner.go:195,343`, `unitpoll.go:341` and `unitresults.go:337`. No
call site changes.

**Quiet kinds are not raised.** `quietNotice` (`contacts.go:110-113`, D-123) names the notices that
are good news and never sent (`automation:routine`). They stay on their card and in the stream as
they are today.

**A failed raise never fails the work.** An error from the store is logged as
`notice: not recorded (unknown product)` for `ErrNotFound` and `notice: not recorded (store)` for
anything else, is counted as a `store` drop, and the delivery goes on. A WhatsApp failure cannot lose a notice: the notice is
handed over before the send. In production the notifier is always built (`main.go:527`).

### 3.3 The stored text

`raise` builds `Event.Text` in this order:

1. `s := stripBR53(text)` (`defects.go:275`), which removes bidirectional and control characters.
2. When `ref` is empty, the first URL in `text` that `parsePRURL` accepts (`repoid.go:108`, found
   with `prURLsIn`, `repoid.go:139`) becomes `ref` as `<entry>#<n>`. This keeps the link that
   `autofixpr.go:450` puts in its text.
3. Every match of `https?://\S+` is deleted, every run of whitespace, newlines included, becomes one
   space, and the result is trimmed of spaces and of a trailing `:`, `,`, `;` or `-`.
4. If `screenBody(text)` or `screenBody(s)` (`prreview.go:159`, the egress detectors) reports a hit,
   `s` becomes the fixed sentence `notice withheld: its text matched a secret detector`, and the
   log says `notice: withheld for <product>` (never the text, never the detector's match).
5. `s = clipEllipsis(s, max(0, 299 - runes(suffix)))` (`handlers_bo.go:444`; it returns `n` runes
   plus `…`). The cap applies to the caller's text alone, so the suffix is never cut, and the whole
   stored text is at most 300 runes for any suffix under 300 runes.
6. `suffix` itself passes through `stripBR53`, and `ref` and `card` are cut to 200 runes. `Event.Text
   = s + suffix`.

So the example line is stored, and shown, as
`no unit-test result from Jenkins on a merge; is the Jenkins stage installed? · PR #5040`.

A remote error string keeps its words, minus its URLs (step 3). §9 records what that leaves.

### 3.4 Volume

Before this change, nothing was written to the store when WhatsApp was off. After it, every call
writes, and callers outside the process can trigger calls: a bearer client (`api_tasks.go:305-308`)
or a looping Jenkins job (`unitresults.go:302,325`). The notifier gains one field,
`guard noticeGuard`, defined in `bell.go`. Its maps are made lazily under `mu`, so the zero value
in every existing `&notifier{…}` literal works:

```go
type noticeGuard struct {
	mu      sync.Mutex
	recent  map[string]time.Time   // product|kind|stored text -> when it was last raised
	day     string                 // the UTC date the counts belong to
	count   map[string]int         // product|kind -> notices raised today
	dropped map[string]int         // reason (repeat|cap|queue|store) -> drops today
}
```

`raise` checks, in this order, under `mu`:

1. **The day.** When the UTC date is not `day`, `count` and `dropped` are cleared and `day` is set.
2. **Repeats.** Entries of `recent` older than 10 minutes are deleted. A notice whose key is still
   in `recent` is dropped as `repeat`. A repeat does not count toward the cap.
3. **The cap.** At most **100** notices per (product, notice kind) per UTC day. The 101st is
   counted as a `cap` drop and, the first time only, replaced by one *cap notice*: same product and
   kind, text `more <kind> notices today were not recorded (100 a day)`, empty suffix, ref and card.
   The cap notice goes through §3.3 and the queue like any notice, and does not count toward
   `count`. Every later one that day is a `cap` drop. One noisy kind cannot silence another:
   `unit:failure` keeps its own 100.
4. Otherwise the notice is sent to the queue. Only when the send succeeds is its key put into
   `recent` and `count` incremented; a `queue` drop leaves both untouched, so a retry is not taken
   for a repeat and a lost notice does not use the cap.

Each drop is logged once per (reason, product, kind) per day:
`notice: dropped (<reason>) for <product> <kind>`. The `dropped` totals are shown in the page's
header when any is non-zero: `<n> notices were not recorded today (repeats, the daily cap or a full
queue)`. The page reads them through the server's existing notifier pointer, `s.nt` (`main.go:536`),
nil-safe, applying the same UTC-day check under `mu` so yesterday's totals never show as today's.
The guard resets at restart; it bounds bursts, not totals.

### 3.5 The store

Three methods join `Store` (`store.go:261` holds the neighbouring `RecordNotification`):

```go
// RaiseNotice records one NoticeRaised event. ErrNotFound for a product that does not exist.
RaiseNotice(ctx context.Context, productID string, n NoticeIn) (Result, error)
// Notices is the newest notices first, at most limit, across all products.
Notices(ctx context.Context, limit int) ([]Notice, error)
// NoticesAfter is how many notices have a seq greater than seq, the highest notice seq (0: none)
// and the stream's epoch (§3.8).
NoticesAfter(ctx context.Context, seq int) (n, highest int, epoch string, err error)
```

`NoticeIn{Kind, Text, Ref, Card string}` (where `Kind` is the notice kind and `Text` the final
stored text). `Notice{Seq int, At int64, ProductID, Kind, Text, Ref, Card string}`.

- **MemStore** keeps the positions in `s.events` of the `NoticeRaised` events in `noticeIdx []int`,
  built by the store's existing lazy index, `extendIndexLocked` (`timing.go:430-454`), which gains
  a `case NoticeRaised` beside the conversation index `convIdx` (`store_mem.go:56`). That index
  extends from a high-water mark whoever appended the events (emit, the boot load or a test's
  rebuilt stream) and resets if the stream shrinks, so no append site changes. `NoticesAfter` and
  `Notices` take `s.timingMu` and `s.mu` like the conversation reads (`timing.go:415-428`), extend
  the index, then binary-search the seqs at those positions (`NoticesAfter`) or read the last
  `limit` positions (`Notices`). Neither scans the stream: the count runs on every sheet render
  (§3.7).
- **ArcadeStore** wraps `RaiseNotice` in `s.mutate`, like `RecordNotification`
  (`store_arcade.go:530-532`). The two reads go to the projection.
- **readOnly** (`store.go:422`) refuses `RaiseNotice` with `replayRefusal`, like every other
  mutation. The notifier holds the raw store (`main.go:527`), so this refusal is for interface
  completeness only.
- **Persistence.** Notices survive a restart only when `GAOS_STORE=arcadedb` (the production
  setting). With the default memory store (`main.go:187`) they go when the events go. §3.8's mark
  rule handles the seq restarting.

### 3.6 The Notifications view

- **Address:** `GET /notifications` is a page route: `pageViews` (`urls.go:31-36`) gains
  `{"notifications", "Notifications"}`, and `main.go:726-728` registers it. `GET
  /ui/bo/notifications` is served by the existing `GET /ui/bo/{view}` route (`handleBOView`,
  `handlers_bo.go:152-161`). `buildBO` gains a `case "notifications"` beside `"contacts"`
  (`handlers_bo.go:275-277`), which calls `buildNotices(r, bo, name)` — `name` is `buildBO`'s product-name closure, which falls back to the raw id (`handlers_bo.go:200-210`). Neither route is in
  `publicPatterns` (`auth.go:516-524`), so the gate refuses a signed-out caller.
- **No filter.** Version 1 lists all products together. Leaving the filter out keeps the
  single-number read mark (§3.8) correct.
- **List:** the newest **200** notices, newest first, one row each. A row shows:
  - the time, relative, with the absolute time as the `title`;
  - the product's name;
  - the notice kind as a mono chip;
  - the text;
  - up to two links:
    - **Card** (`c/<id>`, the card-link route) when `Card` is set;
    - **Pull request** when `Ref` has the form `<entry>#<n>`, split on the last `#`, with
      `parseRepo(entry)` ok (`repoid.go:49`) and `n > 0`. The link is `prPageURL(entry, n)`
      (`repoid.go:152`), so GitHub and GitLab are both covered, and it carries
      `rel="noopener noreferrer"` and `target="_blank"`. A `Ref` of `#n` alone, or one that does
      not parse, gets no link.

  A row whose seq is greater than the read mark carries an "unread" dot on that render. The
  header says `Showing the newest 200 of <N>` when there are more than 200. Older notices remain
  on each product's Timeline tab, where `NoticeRaised` appears like every other event.
- **Empty:** "No notifications yet. GAOS lists here every line it would send to WhatsApp — a
  failed check, a review that needs a person, a unit-test result that never came."
- **No pagination, no delete, no per-row read state.**
- **Caching:** the view sets `Cache-Control: no-store`. `urls.go:389` calls `noStoreView`
  (`integrations.go:27`), and its list gains `notifications`.

### 3.7 The bell

It copies the "Needs you" chip one-for-one (`templates/chrome.html:61-89`):

- In `templates/backoffice.html`, `.bo-end` (`backoffice.html:128-136`) gains
  `<span class="bell-slot" id="bellSlot">{{template "bell" .}}</span>` before the needs slot.
  `.bo-end` appears in both bar modes.
- A `bell` template (new, `templates/bell.html`) carries no `hx-swap-oob`. It is a link,
  `<a class="icon-btn bell" href="notifications" hx-get="ui/bo/notifications" hx-target="#sink"
  hx-swap="innerHTML">`, with `aria-label` "Notifications" or "Notifications, N unread". It holds a
  bell SVG and, when N > 0, `<span class="bell-n">N</span>`. N above 99 prints `99+`.
- A `bell-oob` template is `{{if .SignedIn}}<div hx-swap-oob="innerHTML:#bellSlot">{{template
  "bell" .}}</div>{{end}}`. `oob-chrome` (`chrome.html:63-67`) gains `{{template "bell-oob" .}}`,
  so every mutation response refreshes the bell the same way it refreshes the chip.
- `GET /ui/notices/bell` (new, back-office) renders `bell-oob`. It is what the live channel fetches.
- `View` gains `Unread int`. `newView` (`main.go:895-905`) sets it **only when `v.SignedIn`**, the
  way `needsCount` returns 0 when signed out (`handlers_bo.go:747-750`). The value is
  `NoticesAfter(effectiveMark)` (§3.8). Signed out, the store is never read for it. The sign-in
  response is rendered before `SignedIn` is set (`handlers_bo.go:57`), so it shows no count, as it
  shows no needs count; the live stream's `open` handler fetches the bell a moment later (§3.9).

### 3.8 The read mark

The mark is a cookie that holds `<epoch>.<seq>`. Its name is `__Host-gaos_notice_seen` when
`secureCookies()` is on (`handlers_bo.go:110-113`; the `__Host-` prefix needs `Secure`, `Path=/` and
no `Domain`, which the cookie has, so no sibling host can set it) and `gaos_notice_seen` on a
plain-HTTP local stack.

- **Epoch.** The stream's epoch is `<At>-<Seq>` of the first event in `s.events`. A memory store
  writes a new genesis at every boot, so its epoch changes at every restart; a database restore to
  another stream changes it too. `NoticesAfter` returns it with the count (§3.5).
- **Effective mark:** the cookie's seq when its epoch equals the stream's epoch and the seq is
  between 0 and the highest notice seq. Anything else — a missing cookie, a malformed or negative
  value, another epoch, a seq above the highest — gets the **default mark**: the seq of the newest
  notice older than 24 hours, so only the last day's notices count as unread. It is found in the
  newest 200 (`Notices(ctx, 200)`); when all 200 are younger than 24 h the default is the oldest
  of them minus one, and the badge prints `99+` anyway. A fresh sign-in, a new browser or a memory
  store's restart therefore shows the last day, not the whole history.
- **`POST /ui/notices/seen`** (new, back-office) takes a form field `seq`. It computes
  `new = max(effective, min(seq, highest))` (a malformed or negative `seq` is 0) and sets the
  cookie to `<epoch>.<new>` with `Path=/`, `HttpOnly`, `SameSite=Lax`, `Secure` as
  `secureCookies()` says (the session cookie's attributes, `auth.go:505-508`), and `Max-Age` one
  year. It renders `bell-oob` with `v.Unread = NoticesAfter(new)`, so the badge clears in the same
  response. It sets `Cache-Control: no-store`. Being a POST, it passes the gate's cross-origin
  check (`auth.go:612`, `643-660`); being a back-office route, it needs the session.
- **When it is posted.** The Notifications list carries `hx-post="ui/notices/seen"
  hx-vals='{"seq":"<highest seq on the page>"}' hx-target="#sink" hx-swap="innerHTML"
  hx-trigger="load[document.visibilityState==='visible'], visibilitychange[document.visibilityState==='visible'] from:document"`.
  The trigger-filter syntax is the one `backoffice.html:1376` uses and the `from:` form the one
  `backoffice.html:1616` uses; only `load[…]` and `visibilitychange` are new here. htmx 2 removes an element's `from:`
  listeners when it cleans the element up on a swap, so a re-rendered list does not pile up
  listeners. The result:
  - a page shown in the foreground marks its notices seen;
  - a page left open in a background tab does not;
  - a background tab that becomes visible marks them then.
- **A navigation from another site.** `SameSite=Lax` sends the session on a top-level navigation,
  so a link elsewhere that opens `/notifications` in a visible tab marks the notices seen. This is
  accepted: it hides nothing (the notices stay on the page and the Timeline), and it needs the
  operator to look at the opened page.
- **More than 200 unread.** Opening the page marks every notice up to the newest one as seen,
  including any older unread notices beyond the 200 shown. The header line (§3.6) says how many
  exist, and the older ones stay on the Timeline tab. This is accepted: the alternative is
  pagination, a non-goal.
- **Sign-out** clears it with its own `http.SetCookie`, not through the loop at
  `handlers_bo.go:116-118`: the name chosen by `secureCookies()`, `Path=/`, no `Domain`,
  `Secure: secureCookies()`, `HttpOnly`, `MaxAge: -1`. A browser ignores a `__Host-` deletion that
  lacks `Secure`, which is why the loop cannot do it. The next sign-in starts from the default mark.
  A session that expires without a sign-out keeps the mark for the next account on that browser;
  this is accepted (§9).
- **Per browser, not bound to the account.** One operator on two browsers sees the count on each
  until each one has shown the page. §7 records the alternative.

### 3.9 The live channel

- `sseName` (`broker.go:46-55`) gains `case NoticeRaised: return "notice"`.
- `static/live.js` gains `es.addEventListener("notice", onNotice)` beside the two at
  `live.js:330-331`. `onNotice`:
  - When `#boMain[data-view]` is `notifications`, it calls only
    `soon("notices", function () { refreshPane("ui/bo/notifications", at); })`, where `at` is
    `where()` taken when the hint arrived. The re-rendered list posts `seen`, whose response
    carries the bell, so no separate bell fetch races it. `refreshPane` (`live.js:92-97`) holds a
    refresh while the operator is typing or a dialog is open.
  - On any other view, it calls `soon("bell", function () { get("ui/notices/bell"); })`, the
    existing 200 ms debounce.
- The `open` handler (`live.js:321-329`) also calls `get("ui/notices/bell")`, beside
  `get("ui/needs")`. A stream that the browser rebuilt sends no `Last-Event-ID` (`live.js:336-341`),
  and catch-up is capped at 200 events (`broker.go:27,147-149`). So the bell is re-read on every
  open, rather than trusting the replay.
- `GET /ui/notices/bell` sets `Cache-Control: no-store`.

## 4. Change list

| # | File | Change |
|---|---|---|
| 1 | `dashboard/events.go` | the `NoticeRaised` constant in the execution group, with a comment |
| 2 | `dashboard/fold.go` | `NoticeRaised` in the timeline case |
| 3 | `dashboard/events_test.go` | `NoticeRaised` in `catalog`; one `RaiseNotice` call in `drive()` |
| 4 | `artifacts/v1/gaos-arcadedb-model.html` | the §08 execution list, the payload row, a D-128 paragraph |
| 5 | `pustaka/docs/architecture/graph.html` | "v0.86.0 adds one event" paragraph |
| 6 | `dashboard/store.go` | three `Store` methods, `NoticeIn`, `Notice`, `readOnly.RaiseNotice` |
| 7 | `dashboard/bell.go` (new) | the MemStore methods; `raise`, `noticeRefOf`, the §3.3 cleaner; `noticeGuard`; `queuedNotice`; `runNotices`; the mark; the two handlers; `buildNotices` |
| 8 | `dashboard/store_mem.go`, `dashboard/timing.go`, `dashboard/store_arcade.go` | the `noticeIdx` field; its case in `extendIndexLocked`; the ArcadeStore wrappers |
| 9 | `dashboard/notify.go` | the `noticeQ` and `guard` fields; `raise` called first in the three entry points |
| 10 | `dashboard/broker.go` | the `sseName` case |
| 11 | `dashboard/main.go` | routes `GET /ui/notices/bell` and `POST /ui/notices/seen`; `newView` sets `Unread`; `noticeQ` in the literal; `go nt.runNotices(ctx)` |
| 12 | `dashboard/urls.go`, `dashboard/integrations.go` | the `pageViews` entry; the `noStoreView` list |
| 13 | `dashboard/handlers_bo.go` | `case "notifications"` in `buildBO`; `handleLogout` expires the mark with its own `Secure` cookie |
| 14 | `dashboard/view.go` | `View.Unread`; `BOView.Notices` (rows with an `Unread` flag, total, highest seq, dropped) |
| 15 | `dashboard/templates/backoffice.html` | the bell slot in `.bo-end`; the `bo-main` dispatch to `bo-notices` |
| 16 | `dashboard/templates/bell.html` (new) | `bell`, `bell-oob`, `bo-notices` |
| 17 | `dashboard/templates/chrome.html` | `oob-chrome` includes `bell-oob` |
| 18 | `dashboard/static/app.css` | the retired bell's `.bell` / `.bell b` (`app.css:263-268`) are replaced by `.bell`, `.bell-n`; new `.bell-slot`, `.notice-row`, `.notice-unread`; existing colour variables only |
| 19 | `dashboard/static/live.js` | the `notice` listener; the bell fetch on `open` |
| 20 | `dashboard/bell_test.go` (new) | the tests in §5, added phase by phase (§6) |
| 21 | `dashboard/auth_test.go` | `readOnlyGET` gains `GET /notifications` and `GET /ui/notices/bell`, each with its reason |
| 22 | `dashboard/urls_test.go` | page patterns 14 → 15, "twelve views" |
| 23 | `pustaka/docs/product/qa-test-plan.html`, `pustaka/docs/assets/toc/product.js` | TC-1057…TC-1071 and the case count at `qa-test-plan.html:19,79` and `product.js:162,168` (`:162`'s stray "forty-seven-one" becomes "sixty-two"); the Go-test count at `product.js:168`; the decision-log mirror at `product.js:129` |
| 24 | `.claude/rules/qa-test-plan.md` | the highest TC, the counts and the range map's `dashboard (go test)` row |
| 25 | `pustaka/docs/product/decision-log.html` | D-128; the entry count 126 → 127 |
| 26 | `pustaka/docs/changelog.html`, `pustaka/docs/assets/toc.js`, `README.md`, `dashboard/templates/page.html` | v0.86.0 (the semver, the `?v=`) |
| 27 | `pustaka/docs/integrations/pr-agents.html` | one paragraph: notices are also on the Notifications page |
| 28 | `pustaka/docs/product/brd.html` | an amendment note on BR-68 citing D-128 (no new rule; the count of rules is unchanged) |
| 29 | `landing-page/index.html` | `data-fig="events"` 66 → 67 |
| 30 | `dashboard/store_conformance_test.go` | a `storeContract` case: two notices raised, `Notices`/`NoticesAfter` read back, `ErrNotFound` for an unknown product (covered by TC-124 and TC-125, no new TC); `"RaiseNotice"` added to the read-only refusal map (`:918-983`) |
| 31 | `pustaka/docs/integrations/overview.html` | the notice flow (`:194-205`) gains `NoticeRaised {kind, cleaned text, card, PR}` |

**As built:** `page.html` needs no `?v=` bump since v0.85.1 (the static files are versioned by content). Change 7 is split across three files by concern — `bell.go` (the store half), `bell_notify.go` (`raise`, the cleaner, the guard, the queue) and `bell_view.go` (the mark, the two handlers, `buildNotices`); nothing else differs.

**File count.** Rows 1–6 give 6 files. Row 7 is 1. Row 8 is 3. Rows 9–11 are 3. Row 12 is 2.
Rows 13–22 are 10. Row 23 is 2. Rows 24–25 are 2. Row 26 is 4. Rows 27–31 are 5. That makes **38
files**, 3 of them new (`bell.go`, `bell.html`, `bell_test.go`).

No file under `dashboard/schema/` changes: `Event.type` is a free `STRING`
(`schema/07-events.sql:23`) and the payload is a `MAP` (`07-events.sql:27`). **No migration.**

## 5. Tests

New, in `dashboard/bell_test.go`. Each is one `func Test…` with one register row. The IDs follow
the highest in use on `main`, TC-1056.

| TC | Test | Kind | Phase | Asserts |
|---|---|---|---|---|
| TC-1057 | `TestNoticesAfterAndNewestFirst` | Positive | 1 | three notices among other events: `NoticesAfter(0)` is 3 with the highest seq and the epoch; after the second notice's seq it is 1; `Notices(2)` is the newest two, newest first |
| TC-1058 | `TestNoticeIndexIsRebuiltAtBoot` | Positive | 1 | a store rebuilt by `restartFrom` (`external_inbox_test.go:75-95`) from one holding notices answers the same `NoticesAfter` and `Notices` as the original |
| TC-1059 | `TestBellRaisesWithWhatsAppOff` | Positive | 2 | `wa == nil`; `NotifyPR` of the Jenkins line on PR 5040 leaves one `NoticeRaised` with the text ending `· PR #5040`, Rule `unit:failure`, Reason `#5040`, and no `ContactNotified` |
| TC-1060 | `TestBellRaisesBeforeAFailedSend` | Negative | 2 | the send fails: the notice is there and `ContactNotified` says `failed` |
| TC-1061 | `TestBellSkipsQuietKinds` | Negative | 2 | `automation:routine` leaves no `NoticeRaised` |
| TC-1062 | `TestBellTextIsOneLineWithNoURL` | Positive | 2 | the `autofixpr.go:450`-shaped line keeps no `http`, ends without `:`, and gets its PR as Reason; the `automationplanner.go:847-850`-shaped line has no newline and no `http`; a 1 000-rune line with suffix ` · PR #5040` is stored as exactly 300 runes whose caller part ends `…` and which ends with the intact suffix |
| TC-1063 | `TestBellWithholdsASecret` | Negative | 2 | a text with a token-shaped secret is stored as the withheld sentence, kind and suffix kept |
| TC-1064 | `TestBellLeavesWhatsAppUnchanged` | Positive | 2 | with a fake WhatsApp, `Notify` and `NotifyPR` send exactly the strings they sent before (pinned); an automation-planner card's notice carries the source PR's `owner/repo#n` in Reason |
| TC-1065 | `TestBellGuardDropsRepeatsAndCapsPerKind` | Negative | 2 | the same notice twice within 10 minutes is stored once; 101 distinct `review:manual` notices store 100 plus the one cap notice; a later `unit:failure` is still stored; the totals are `repeat=1, cap=1` |
| TC-1066 | `TestBellDoesNotWaitOnTheStore` | Negative | 2 | with a queue and a store whose `RaiseNotice` blocks, `NotifyPR` returns and the fake WhatsApp send happens; a full queue counts a `queue` drop and leaves the cap count untouched; a store error counts a `store` drop |
| TC-1067 | `TestNoticeHintAndLiveListener` | Positive | 3 | `sseName(NoticeRaised) == "notice"`; `static/live.js` holds `addEventListener("notice"` and fetches `ui/notices/bell` in its `open` handler |
| TC-1068 | `TestSeenMarkRules` | Negative | 3 | a POST below the cookie keeps it; above the highest it is clamped; a negative, malformed or other-epoch cookie gets the default mark (only notices younger than 24 h count); the POST's response carries the bell with no badge; the cookie is `__Host-` prefixed when secure; sign-out's expiring `Set-Cookie` carries `Secure` and the `__Host-` name when secure |
| TC-1069 | `TestNotificationRoutesNeedTheSession` | Negative | 3 | the four routes signed out are refused (the sign-in page or 401); a cross-site `POST /ui/notices/seen` is 403 |
| TC-1070 | `TestNotificationsPageRendersLinks` | Positive | 3 | a card and `owner/repo#n` render the card link and `prPageURL`'s link; `#n` alone and a malformed entry render no PR link; text is HTML-escaped; a row of a deleted product shows its raw id |
| TC-1071 | `TestUnreadIsZeroSignedOut` | Negative | 3 | signed-out `GET /` and `GET /ui/needs` carry no bell; signed in, the sheet's bell shows the count |

**Existing tests that change:**
- `events_test.go`: the catalog and `drive()`, change 3.
- `store_conformance_test.go`: one contract case and the refusal map, change 30.
- `auth_test.go`: `readOnlyGET`, change 21.
- `urls_test.go`: the page-pattern count, change 22.

`notify_test.go:90` (`TestANilNotifierIsSilent`) must keep passing unchanged (§3.2). Tests that
look for `ContactNotified` by type (`notify_test.go:57`, `bundles_test.go:653`) are unaffected by
an extra `NoticeRaised`.

**Register counts.** Cases go 1 047 → **1 062** ("one thousand and sixty-two"). Go unit tests in
the ToC text go 899 → **914** ("nine hundred and fourteen"). The highest TC becomes TC-1071, so
the next free one is TC-1072. Decisions go 126 → **127**. No automation and no CI workflow changes.

## 6. Phases and exit checks

Each exit runs with `-v` and must report exactly the named number of top-level `--- PASS` lines
and no `FAIL`; "no tests to run" is a failure. Each of phases 1–3 also ends with `go test .` in
`dashboard/` passing, so the tree is green between phases.

1. **Event and store.** Changes 1–8 (store half of 7), 29, 30, and TC-1057, TC-1058 into
   `bell_test.go`. Exit, in `dashboard/`:
   `go test -v -run '^(TestNoticesAfterAndNewestFirst|TestNoticeIndexIsRebuiltAtBoot|TestEveryEmittedEventIsInTheClosedCatalog|TestTheUnemittedNamesAreExactlyTheOnesStillOwedToLaterModules|TestStoreConformanceMemory)$' .`
   → 5 passes.
2. **Notifier.** Changes 7 (notifier half) and 9, and TC-1059…TC-1066. Exit, in `dashboard/`:
   `go test -v -run '^(TestBell.*|TestANilNotifierIsSilent)$' .` → 9 passes.
3. **Surface.** Changes 10–22, and TC-1067…TC-1071. Exit, in `dashboard/`:
   `go test -v -run '^(TestNoticeHintAndLiveListener|TestSeenMarkRules|TestNotificationRoutesNeedTheSession|TestNotificationsPageRendersLinks|TestUnreadIsZeroSignedOut|TestEveryRouteIsClassified|TestADeepURLRendersThePage|TestEveryHtmxLinkHasAPageHref)$' .`
   → 8 passes.
4. **Docs and version.** Changes 23–28 and 31. Exit: `cd ../pustaka && go run . check ./docs`
   passes, and in `dashboard/` the static-asset version test (`external_inbox_test.go:893-909`)
   passes.
5. **Whole.** In `dashboard/`: `go vet ./... && go test ./...`. In `pustaka/`: `go test ./...`. From
   the repository root: `./deploy/check-stacks.sh` and `./deploy/check-workspace.sh`. All pass.

## 7. Alternatives

- **Keep the text in `ContactNotified`.** Rejected: that event exists only when WhatsApp sent
  something, which is the gap this change closes, and its data-model row says it never holds the
  body (`artifacts/v1/gaos-arcadedb-model.html:1430`).
- **A separate `Notice` document type in ArcadeDB.** Rejected: it needs a schema change and a
  second write path for what is an event. The stream already persists, reloads and broadcasts.
- **An in-memory ring buffer.** Rejected: with ArcadeDB, which is production, it would lose notices
  that the stream keeps across a deploy.
- **Store only a template id and structured fields, no text.** Rejected for now: the callers write
  free sentences (the planner's, the QA tool's), and turning each one into a template is a rewrite
  of every caller. §3.3's cleaning and screening keeps the useful words and removes what is
  dangerous.
- **A server-side read mark per account** (a `NoticesSeen` event or a property on the account),
  or a cookie signed with the account. Rejected for now: the first adds a second event type or a
  schema change just for a counter; the second adds a signing key path for a mark whose worst
  failure is a notice shown as read that is still on the page. There are few back-office accounts.
  The cookie can be replaced later without touching the notices.
- **A per-product filter with a per-product mark.** Rejected for v1: it needs one mark per product
  and a product select. The page is one list.

## 8. Non-goals

- WhatsApp is unchanged: the same lines go to the same people, in the same bytes.
- No new notice is invented. Only lines the notifier is already asked to send are recorded.
- No per-row read state, dismissal, deletion, filter or pagination beyond 200. No email and no
  browser push notification.
- No change to the public `GET /ui/needs` or to the needs chip.
- No change to Brain Town (§3.1).

## 9. Risks

- **Irreversible text.** BR-04 makes every stored notice permanent, in every database backup, with
  no redaction path. The screen (§3.3 step 4) is a fixed detector list; a credential shape it does
  not know, echoed in a remote error or a model summary, is kept forever. The operator accepts this
  in D-128. Today, on an instance with WhatsApp on, the same unscreened text already goes to the
  chat (`wa.go:326-343`); screening the WhatsApp line is out of scope and is escalated as a
  follow-up in D-128.
- **The same text is served elsewhere without `no-store`.** The product Timeline fragment and
  `GET /events` (pre-existing, `handlers_tasks.go:29-44`) carry every event's text, notices
  included, without `Cache-Control: no-store`. This design does not change those routes; it is
  escalated in D-128.
- **Volume.** This is an assumption, not measured. The unit no-CI line is sent once a day per
  product (`unitpoll.go:280`). Review and failure lines are bounded by the number of cards. §3.4
  bounds bursts per kind.
- **The read mark is per browser** (§3.8): a second browser shows the last day's notices as unread
  until it has shown the page, and an expired session leaves its mark to the next account on that
  browser.

## 10. Amendment (D-129, v0.87.0): GAOS-only notices

**Operator's request, 2026-12-04:** the test-plan-ready line ("A test plan is ready: 16 draft case(s),
0 link(s) · card …") is to be kept in GAOS's notifications only, with no WhatsApp message.

A third notice class joins sent and quiet (D-123): **GAOS-only**. `bellOnlyKinds` in `contacts.go`
names it; `bundle:planned` is the only member. In each of the three notifier entry points, `raise`
runs first as before (§3.2), so the notice is kept; right after the existing `quietNotice` check a
`bellOnlyNotice` check returns before any routing or send, logging
`wa: <kind> kept in GAOS only, not sent`. No `ContactNotified` is written. The kind leaves
`notifyKindDocs` (the Contacts page's boxes); `ValidContact` skips a GAOS-only kind instead of
refusing it, so a contact saved with the box ticked stays valid and the tick is inert. The test
planner's tracker note is unchanged. One test, TC-1072 (`TestBellOnlyNoticeIsKeptNotSent`).

This is an amendment of an approved design, not a new feature: it adds no route, store method,
event type or schema statement — one closed set gains a member and one check — so it was not sent
through another review round.
