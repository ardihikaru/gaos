# Comprehension review: notifications-cleanup, revision 1

Reviewed `docs/designs/notifications-cleanup.md` against that checkout only.

## What this proposes

1. **Button and dialog.** `Clean up…` on the Notifications page opens a dialog with three choices: older than N days (default 10), before or since a date, or everything. The server supplies a live count, which is repeated on the action button. There is no second confirmation and no undo.
2. **Clearing is an event, not a deletion.** One `NoticesCleared` event is appended with a time range, a highest seq (`Upto`), a count and the actor. The page and the bell hide matching notices for every account.
3. **Store.** `noticeIdx` stays complete, for the drop guard and the highest seq. A new `noticeLive` index, rebuilt from the stream, serves the list and the counts.
4. **Routes.** Two GETs (dialog, count) and one POST. Any account that is not read-only may clear.
5. **The rest.** Six test cases, register and docs updates, a rollback note, alternatives and non-goals.

## How the existing system works, per this document

- Each line the notifier is asked to deliver becomes a `NoticeRaised` event on an append-only stream (BR-04). The event catalog is closed (BR-05).
- The page lists the newest 200 notices. The bell counts those newer than a per-browser cookie mark.
- Products have a Timeline that also shows notices. Deployment-level notices (AI switch, AI profile) belong to no product, so they have no Timeline.
- `aiDropLocked` reads the notice index to avoid repeats and to enforce a daily cap.
- The gate refuses POSTs from read-only accounts unless the route is exempted.

I could paraphrase every section. The BR-04, BR-05, `aimswitch.go:99` and `:214`, `auth.go:407` and `:687`, `store_arcade.go:2311`, `store.go:623`, `timing.go:452`, `broker.go:54` and Brain Town claims all check out. So does the reason for taking the highest seq from `noticeIdx`.

## Findings

### The count and the irreversible POST can share one trigger - Severity: Major
- Affected scope: §4.4
- Finding: The form gets `hx-get` with `hx-trigger="input delay:200ms, change"`, but the document never says which element carries the `hx-post`. The dialog this would be copied from puts `hx-post` on the form. The vendored htmx registers every `hx-<verb>` on an element against all of that element's triggers. A form carrying both would therefore POST the clear on each edit, with no undo. "A 2xx closes the dialog" is also ambiguous: the existing send-back handler (`static/app.js:377`) matches on the form's id, so a successful count request would close the dialog too. No listed TC would catch either.
- Recommendation: Name the element for each verb, for example the POST on the form with `submit` only and the count on a separate inner element with `hx-include`. Say that only a 2xx from the POST closes the dialog. Add a test that the rendered form has no `hx-post` under an input or change trigger.

### The cleared set can differ from the count shown - Severity: Major
- Affected scope: §3 "nobody clears a set whose size they did not see"; §4.2; §4.3 `parseNoticeClear(form, now)`
- Finding: `older` is computed from `now` at each request. A dialog left open clears notices that crossed the cutoff after the count was drawn. A clear by another account also changes the count. `upto` guards only against new notices. The document calls the count "the confirmation", so the guarantee is false.
- Recommendation: Either carry the resolved cutoff from the count response into the POST, or post the expected count and refuse with a fresh count when it differs. Otherwise, weaken the claim and state the accepted drift.

### The popup's promise is false for deployment notices - Severity: Major
- Affected scope: §2 against §3 ("Each product's Timeline keeps its record")
- Finding: §2 says AI-switch and AI-profile notices have no product Timeline, so only the event log holds them after a clear. The popup, shown before an action that cannot be undone, tells the operator the Timeline keeps the record, with no exception.
- Recommendation: Change the sentence to cover them, for example "Product notifications stay on each product's Timeline; AI manager notices do not." Or exclude deployment notices from a clear.

### Clearing removes "Review now" actions, and this is not mentioned - Severity: Major
- Affected scope: §2, §3, §4.3 ("no record is lost")
- Finding: A notice row can carry an action. `buildNotices` (`bell_view.go:216-234`, D-143) offers "Review now", or a card link, on the newest listed notice of a dropped review. After a clear that shortcut disappears for every account. "Since" can clear the newest such notice and leave an older one, so the button moves to the older row. The document treats notices as plain text.
- Recommendation: State the effect, say where the action remains available (the Pull requests page), and decide whether the popup should mention it. Cover the "Since" case.

### The account that cleared is recorded but not shown - Severity: Nit
- Affected scope: §4.1, §4.3 ("the event names who did it")
- Finding: The event text omits the account and its subject has no Timeline. The accountability argument for letting any account clear therefore rests on the raw stream (`GET /events`) or the database. The document does not say so.
- Recommendation: Say where an operator looks this up, or show "Last cleared by … at …" on the page.

### "No request clears more than a page has seen" is too strong - Severity: Nit
- Affected scope: §4.3
- Finding: `upto` comes from the client and is only capped at the highest notice seq. A request with a very large `upto` clears everything, including notices no page showed.
- Recommendation: Say that `upto` protects an honest page from a race and is not a server-enforced limit.

### Count route: bad input, failure and "total" are undefined - Severity: Nit
- Affected scope: §3, §4.2 `CountNotices`, §4.3
- Finding: Three things are left open:
  - the status the count route returns for bad input (422 is stated for the POST only);
  - what the disabled action does if a count request fails, since it is re-enabled only when a count arrives;
  - whether `total` ("of 210", "76 stay") includes live notices newer than `Upto`.
- Recommendation: State all three.

### The "never had a notice" test is not specified - Severity: Nit
- Affected scope: §3 "After it"
- Finding: Two empty-page texts are required, but the document does not say how the template tells them apart. `NoticesView.Total` will read the live index and be 0 in both cases.
- Recommendation: Name the signal, for example a highest seq above 0 from `NoticesAfter`, and add the case to TC-1516.

### Small corrections - Severity: Nit
- Affected scope: §4.2, §4.4, §3
- Finding:
  - The stale-mark check is at `bell_view.go:52`, not `:56`.
  - Focus returns by element id (`returnFocus`, `app.js:203`), but no id is given for the `Clean up…` button. The document also does not say where focus goes when a clear empties the page and removes the button.
  - The copy has no singular form for a count of 1.
- Recommendation: Fix the anchor, name the button id and the fallback focus target, and give the singular wording.

The event design, the two-index split, the rollback note and the alternatives are clear and need no change.

Counts: B=0 M=4 N=5
