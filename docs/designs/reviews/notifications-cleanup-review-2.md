Reviewed against the checkout with a skeptical-architect lens. The core approach holds: one appended event, no row deletion. The main problem is one unrequested option, "Since", which causes most of the store complexity.

### "Since" is speculative and drives the hardest part of the store design - Severity: Major
- Affected scope: §3 choice table (line 35), §4.1 `NoticeClear`, §4.2 `noticeLive`, TC-1511
- Simplicity rationale:
  - The request in §1 is "older than 10 days", "everything", or "by a date". The document does not show that anyone asked to clear the newest notices and keep the stale ones.
  - "Since" is the opposite of a clean-up. For every account, with no undo, it can remove unread lines and leave the old ones.
  - It is also the only choice that is not "everything up to a point". The other three clear a prefix of `noticeIdx`, which is already in seq order (`dashboard/bell.go:53`, `dashboard/timing.go:466`). "Since" is what forces time bounds in the event and a second index with removal from the middle.
  - §7 never considers the simpler prefix design.
- Recommendation:
  - Drop "Since", or quote the operator asking for it.
  - Resolve each choice on the server to one cut seq, the newest notice that qualifies. The event then carries only `Upto` and `Count`.
  - The store keeps one integer, the highest cleared seq, rebuilt in `extendIndexLocked`. `Notices` stops at it, and `NoticesAfter` counts from `max(seq, cleared)`.
  - `noticeIdx` stays whole, so the drop guard (`dashboard/aimswitch.go:214`) and the highest seq (`dashboard/bell_view.go:52`) stay correct with no second index.
  - State the assumption that `At` rises with seq. `emit` stamps both at append (`dashboard/store_mem.go:558`), so only a clock step breaks it.
  - If "Since" is a real requirement, keep the current design and record that reason in §7.

### The second `change` trigger can swallow the click on "Clear" - Severity: Major
- Affected scope: §4.4, `hx-trigger="input delay:200ms, change"`; §4.3 count route
- Simplicity rationale:
  - `input` already fires for the number, date, select and radio controls, so `change` is redundant.
  - It is also harmful. A typed number or date fires `change` when the field loses focus, which happens when the person presses the action button.
  - That sends a new count request, and its answer replaces the action button. If it lands between press and release, the click is lost.
  - I inferred this from the stated trigger and did not run it. §5 leaves the case to a manual check.
- Recommendation: Use `input` alone, with the delay. §4.4 already disables the action on `input`, so the two then agree.

### The confirmed count is not bound to what is cleared - Severity: Nit
- Affected scope: §3 "nobody clears a set whose size they did not see"; §4.3 `parseNoticeClear(form, now)`
- Simplicity rationale: The POST works out "older than N days" again from its own `now`. A dialog left open can therefore clear more than the button said. `upto` blocks only newly arrived notices, not ones that aged past the limit. The effect is small, but the sentence is absolute.
- Recommendation: With the prefix design, have the count answer carry the cut seq and let the POST use it, capped at the highest notice. Otherwise soften the sentence and say that the toast gives the real number.

### The popup promises a Timeline record that some notices do not have - Severity: Nit
- Affected scope: §3 quiet note (line 40) against §2 (line 22)
- Simplicity rationale: §2 says AI-switch and AI-profile notices have no product Timeline, and the code agrees (`dashboard/aimswitch.go:182`, `dashboard/aiprofiles.go:532`). The irreversible dialog still says "Each product's Timeline keeps its record", with no exception.
- Recommendation: Use "Product notifications stay on their product's Timeline", or add the exception.

### Markup-level detail in the design - Severity: Nit
- Affected scope: §4.4
- Simplicity rationale: Exact htmx attributes and "a few lines of `app.js`" are implementation detail, and the trigger string is where the second Major came from.
- Recommendation: State the behaviour: one count request after input settles, the latest wins, and the action is off until it answers.

**Solid, checked in code**
- **Append-only:** appending an event instead of deleting rows follows BR-04 and BR-05 (`brd.html:1233-1234`).
- **Read mark:** keeping the highest seq from the full index is necessary, as §4.2 says.
- **Dialog reuse:** `data-sheet-open`, `openTiming` and the two dialog-id lists exist (`dashboard/static/app.js:190`, `234`, `604`). I found no existing clear or date-parsing helper being duplicated.
- **Live refresh:** `notice` already redraws the open page or the bell (`dashboard/static/live.js:113`).
- **Rollback:** an unknown event type leaves the fold unchanged (`dashboard/fold.go:454`).
- **Arithmetic:** six test cases, TC-1511 to TC-1516, match the table. The registers end at D-171 and TC-1510. The design sets no file-count target.
- **Scope:** rejecting automatic retention, undo and per-browser clearing is fair.

Counts: B=0 M=2 N=3
