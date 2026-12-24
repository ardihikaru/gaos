**Verdict:** the store half (append-only event, second index, highest seq kept from `noticeIdx`) is sound. I found no Blocker. The weak parts are the dialog's request wiring, the "you saw this count" guarantee, and the claims about what record survives a clear.

### One form is given two requests, and the wiring is not decided - Severity: Major
- Affected scope: §4.4, with §3 "The popup" and §4.3
- Finding and rationale: "The form re-reads the count with `hx-get`", and the same form must also send `POST /ui/notices/clear`. The design never says which element posts. The choice changes behaviour in four ways:
  - **Closing:** "a 2xx closes the dialog" follows the existing pattern, which matches `e.detail.elt.id` (`static/app.js:377-381`). If the form is the element for both requests, the first successful count closes the dialog.
  - **Submit:** the listed `hx-trigger` has no `submit`, so htmx does not handle a form submit. Enter in the days field could then fall through to a native submit.
  - **Cancelling:** if the button posts instead, it inherits `hx-sync="this:replace"` from the form. A later count request can then abort a clear in flight, after the server may have applied it.
  - **Failed count:** the action is disabled until the count arrives. Nothing says what happens on a timeout or 5xx, so it stays disabled with no reason shown.
- Recommendation: Name the element for each request. For example, the form has `hx-post`, and a child element has the count `hx-get` with `hx-include` and its own `hx-sync`. Close only on a 2xx of the POST. Define the Enter key, the count route's status for bad input, and the failed-count message with a retry.

### The `change` trigger can swallow the click on "Clear N" - Severity: Major
- Affected scope: §4.4, `hx-trigger="input delay:200ms, change"`
- Finding and rationale: A number field fires `change` when it loses focus. The operator types 30, waits for the count, then presses the button. The mousedown blurs the field, `change` fires, and a new count request starts at once. Its answer replaces the action button, because the count route returns "the line and the action button" (§4.3). If that lands between mousedown and mouseup, the click is lost. If the script also disables the button on `change`, as §3's "from each change" suggests, the click is always lost. The browser check "a change then a quick click" would hit this only by luck.
- Recommendation: Drop `change`. `input` already fires for radios, selects and date fields. Update the button's label and state without replacing the element under the pointer.

### The confirmed count is not the set that is cleared - Severity: Major
- Affected scope: §3 "nobody clears a set whose size they did not see"; §4.3 `parseNoticeClear(form, now)`
- Finding and rationale: `upto` blocks new arrivals, but "older than N days" is computed from `now` twice, once for the count and once for the POST. If the dialog stays open for hours, notices that crossed the 10-day line in between are cleared without being counted. This breaks an explicit guarantee on an action with no undo, where the count is the only confirmation.
- Recommendation: Return the resolved `Until` with the count and post that value. Alternatively, post the expected count and refuse with a fresh count when it differs. Add the case to TC-1514 or TC-1515.

### "The event names who did it", but nobody can read it - Severity: Major
- Affected scope: §4.1 (text without the account), §4.3 "Any other account may clear"
- Finding and rationale: Letting every non-read-only account clear for everyone, for good, is justified by the event naming the actor. No screen or route shows that:
  - The text leaves the account out.
  - `Events()` strips every payload, `Actor` included (`store_mem.go:802-811`), so `GET /events` cannot show it (`handlers_tasks.go:29-44`).
  - The subject `notifications` is not a product, so no Timeline lists the event (`handlers_bo.go:456`).

  The account is readable only by querying the database.
- Recommendation: Show the last clear on the Notifications page (when, how many, and who by alias or handle), or put the handle in the text as the AI switch does (`aimswitch.go:183`). Otherwise, state plainly that attribution is database-only and have the operator accept that.

### The popup promises a record that some notices do not have - Severity: Major
- Affected scope: §3 quiet note; §2 last sentences
- Finding and rationale: The popup says "Each product's Timeline keeps its record." §2 admits this is untrue for deployment notices, which have no product Timeline. Those are the AI switch and AI profile changes (`aimswitch.go:182`, `aiprofiles.go:532,571,594`). They include who switched the AI manager off. After a clear they survive only in the raw `GET /events` output. The operator is given a wrong assurance just before an irreversible action, and §2 discloses the exception only to readers of the design.
- Recommendation: Either exclude `aiNoticeSubject` notices from a clear, or say in the popup that AI manager notices will no longer be shown on any page.

### `0` as "no bound" collides with a real date - Severity: Nit
- Affected scope: §4.1 `NoticeClear`; §4.3 `date`
- Finding and rationale: With a page zone of UTC, "Before 1970-01-01" parses to `Until = 0`, which means no bound, so it matches everything instead of nothing. No date range is specified.
- Recommendation: Refuse dates outside a stated range, and add the case to TC-1514.

### `total` and "stay" are not defined - Severity: Nit
- Affected scope: §4.2 `CountNotices`; §3 "134 of 210 … 76 stay"
- Finding and rationale: The design does not say whether `total` counts all live notices or only those up to `Upto`. The two differ once a notice arrives while the dialog is open.
- Recommendation: Define it in one sentence.

### The button needs an id for focus to return - Severity: Nit
- Affected scope: §3 "focus returns to the button"; §4.4
- Finding and rationale: `openTiming` stores `t.id`, and `returnFocus` looks the element up by that id (`static/app.js:203-241`). The design names the dialog's id but not the button's. Without one, focus falls to the page title. It does so anyway after "Everything", when the button is gone.
- Recommendation: Give the button an id, and state where focus goes when the button no longer exists.

### Clearing also removes a "Review now" control - Severity: Nit
- Affected scope: §2, §4.2
- Finding and rationale: A dropped review's notice carries a Review now button or a card link (`bell_view.go:226-235`). Clearing the notice removes it, and by design the dropped line is not raised again. The control remains on the Pull requests page, but the design does not mention the loss.
- Recommendation: Add one sentence in §2.

### No risks section and no success measure - Severity: Nit
- Affected scope: whole document
- Finding and rationale: Rollback, alternatives and non-goals are present. The accepted risks (irreversible, instance-wide, open to any writing account) are scattered over §3, §4.3 and §7, so the operator cannot approve them in one place.
- Recommendation: Add a short "Accepted risks" list.

**Checked and solid**
- BR-04 and BR-05 are respected.
- The read-mark reasoning matches `bell_view.go:51-54`.
- The drop-guard reasoning matches `aimswitch.go:210-233`.
- Unknown event types are ignored by the older fold (`fold.go:454-458`).
- The read-only refusal matches `auth.go:687`.
- D-171 is the newest decision in the log, so D-172 is free. TC-1511 to TC-1516 do not yet appear in the product docs.

Design reviewed: `docs/designs/notifications-cleanup.md`. Code paths above are relative to `dashboard/`.

Counts: B=0 M=5 N=5
