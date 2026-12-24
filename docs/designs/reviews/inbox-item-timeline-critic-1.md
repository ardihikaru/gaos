# inbox-item-timeline — critic review, round 1

Reviewer: `gaos-goldfish-critic`. Input: the design document and the rubric paths only.

# Goldfish critic report: `inbox-item-timeline.md`, revision 1

**Verdict:** not ready to implement. The server-side data claims mostly hold. The client-side script does not do what decisions 4 and 5 promise, and the planned tests would not catch that.

### Hidden-tab polling never starts - Severity: Blocker
- Affected scope: section 3 decision 5; section 4.4 item 6; section 5 risk 3
- Finding and rationale:
  - The design removes only the early return in `tick` (`dashboard/readonly_timeline.go:300`). It then says the return to visible works "as today (`:316`)".
  - The listener at `:316` ends with `else stop();`, and `stop()` clears the pending timer (`:297`). When the tab is hidden, the scheduled poll is cancelled and `tick` never runs again until the tab is visible.
  - The design does not mention this branch. Built as written, the tab title cannot change while the reader is elsewhere, which is the whole reason for decision 5.
  - There is also a double-loop hazard. `stop()` does not cancel a fetch in flight. If the tab becomes visible during a hidden fetch, `tick()` starts a second request, and both answers schedule a timer in the one `timer` variable. One loop is then orphaned. This race exists today, but hidden polling makes it more likely.
- Recommendation:
  - Specify the whole listener. On hidden, reschedule at 30000 ms. On visible, tick at once.
  - Add an in-flight guard or a generation counter so only one loop can exist.
  - State how the hidden wait combines with the error backoff.

### The attempt count never updates during polling - Severity: Major
- Affected scope: section 4.1 row 3b; section 4.4 item 4
- Finding and rationale:
  - The script redraws only when `sigOf` changes, and `sigOf` covers label, state, time and delta, not `detail` (`dashboard/readonly_timeline.go:255`, `:307`).
  - Row 3b has no time, and its label and state are constant. Only its detail changes, from none to `percobaan 1 dari 5`, then `2 dari 5`.
  - The page therefore shows a stale count through a retry schedule that lasts over an hour (`dashboard/inbox_worker.go:36`).
- Recommendation: Add `detail` to `sigOf`, and to the initial signature read from the server-rendered DOM. That signature needs an attribute such as `data-detail`, because the detail is a bare text node (`:245`). Add `terminal` and `failed` too.

### The tests cannot detect a broken script - Severity: Major
- Affected scope: section 6, TC-1530
- Finding and rationale:
  - TC-1530 checks the hidden-tab wait by looking for `30000` in the page. That string is already in the script as the error-backoff cap (`dashboard/readonly_timeline.go:312`), so the assertion passes with no change made.
  - No test or manual step covers the title change, the live-region message, the chip update or hidden polling. The post-deploy check only says the link "shows the stepper".
- Recommendation: Assert a unique marker, such as a named constant, and assert that the listener no longer calls `stop()` on hidden. Add a registered manual case: leave the tab hidden, answer the item, and watch the title change. Update the case count to match.

### "Mengirim" is false when nothing is being sent - Severity: Major
- Affected scope: section 4.1 row 3b; section 5 risk 4
- Finding and rationale:
  - With the outbound unconfigured, `RunOnce` returns without attempting or recording anything (`dashboard/inbox_worker.go:118-121`).
  - The page would still show a pulsing `Mengirim ke L` ("sending") and the chip `Berjalan` ("running"), and would poll until the link expires, up to 30 days (`dashboard/readonly_link.go:28`).
  - Risk 4 calls this "the truth of the item". It is not, because no delivery is in progress. The same wording also covers a one-hour backoff between attempts.
- Recommendation: Use a waiting label when `Attempts == 0`, for example `Menunggu pengiriman ke L`, and a retry label when `Attempts > 0`. If the unconfigured state should be distinguishable, say how the builder learns it. Otherwise correct risk 4.

### A canceled policy card becomes "Gagal" - Severity: Major
- Affected scope: section 4.2, the `Failed` row; section 4.4 items 3 to 5
- Finding and rationale:
  - `Failed` for a policy card is `Terminal` and `status != StatusDone`. `finished` also covers `StatusCanceled` (`dashboard/api_cards.go:228-229`).
  - Today the script turns the bar red only for `FAILED` (`dashboard/readonly_timeline.go:292`). After this change a canceled card gets a red bar, the chip `Gagal` ("failed") and a `✕` title.
  - The design presents this as a fix for failed cards and does not mention canceled ones.
- Recommendation: Decide the canceled case explicitly, either with its own chip word (`Dibatalkan`) or with a stated reason for treating it as failed. Test it.

### The registers and a published page are left contradicting the code - Severity: Major
- Affected scope: section 3 decision 6; section 4.5
- Finding and rationale:
  - D-138 (5) limits the stepper and the poll to "a policy card's read-only page" (`pustaka/docs/product/decision-log.html:2549`). The design widens that, defines "finished" for inbox items, and changes polling for policy cards too. "It rules nothing new" is not accurate.
  - `pustaka/docs/integrations/external-tasks-api.html:204` says the poll "carries times, repository names and pull request numbers only". That stops being true of the route once it returns a source label and attempt counts. The page is not in the change list.
- Recommendation: Add a decision-log entry, or amend D-138, covering the second kind, the definition of finished and the hidden polling. Add `decision-log.html` and `external-tasks-api.html` to section 4.5. Check whether BR-79 (`pustaka/docs/product/brd.html:1328`) needs a companion rule for inbox items.

### The first-paint fix for failed policy cards has no test - Severity: Major
- Affected scope: section 4.4 item 3; section 4.5 row 4 and the paragraph after the counts
- Finding and rationale:
  - The assertion is moved to an expired inbox item because it "exercises the same template line". It does not exercise `Failed` in `buildROTimeline`, which is separate code.
  - If that assignment is forgotten, the defect remains and the script regresses as well, because it will read `d.failed` instead of `d.status`. All planned tests would still pass.
- Recommendation: Assert `Failed` on the failed fixture that already exists in `TestReadOnlyStepperLayout` (`dashboard/policy_timeline_test.go:428-435`), and render it once to check `data-state="failed"`.

### Row 4 of the change list contradicts its own resolution - Severity: Nit
- Affected scope: section 4.5 row 4 and the last paragraph
- Finding and rationale: The row gives a conditional location for an assertion, and a later paragraph overrides it. The override sentence is also ungrammatical ("using a policy card driven to FAILED is not required").
- Recommendation: State the final decision in the row and delete the paragraph.

### Some "tugas" strings are missed - Severity: Nit
- Affected scope: section 4.4 items 1 and 2; section 7 alternative 2
- Finding and rationale: `aria-label="Kemajuan tugas"` and `aria-label="Langkah tugas"` (`dashboard/readonly_timeline.go:242`, `:244`) stay hard-coded. A screen reader would announce a "task" on a question page.
- Recommendation: Use neutral labels, `Kemajuan` and `Langkah`, or derive them from the kind.

### Template and script line anchors are wrong - Severity: Nit
- Affected scope: sections 2, 4.1, 4.3 and 4.4
- Finding and rationale: Several anchors do not match the file.

| Item | Design says | Actual line |
|---|---|---|
| Heading | `:249` | 242 |
| Total line | `:254` | 247 |
| `data-state` in the script | `:294` | 292 |
| Total sentence in the script | `:297` | 295 |
| Status badge copy | `:295` | 293 |
| 410 stop | `:303` | 302 |
| Template constant | `:203-320` | 199-320 |
| `<title>` (`readonly_link.go`) | `:198` | 199 |

- Recommendation: Re-anchor against the stated commit.

### Stale comments are not in the change list - Severity: Nit
- Affected scope: section 4.5 rows 1 and 2
- Finding and rationale: `dashboard/readonly_timeline.go:3-6` says only a policy card has a stepper, and `dashboard/readonly_link.go:188` says `Timeline` is nil for every other item. Both become false.
- Recommendation: Name both comments in the change list.

## Checked and sound
- **Data:** `ExternalGet` supplies every field the timeline needs, and a lapsed open item is reported as expired (`dashboard/external_inbox.go:262-273`). No store or event change is needed, so BR-05 is respected.
- **Push rule:** only `qa-tools` items are pushed (`dashboard/external_inbox.go:354-365`).
- **Arithmetic:** the worked percentages are correct. The starting counts of 1518 cases and 1337 tests match `README.md:142-144` and `deploy/check-workspace.sh:119`, `:133-134`. TC-1528 to TC-1530 do not appear in the test plan.
- **Disclosure:** leaving out `AnsweredBy` and `LastError` is right, and the page already shows the answer and the note.
- **Not covered here:** the change touches a public, token-authenticated route, so the rubric also calls for the security lens.

Counts: B=1 M=6 N=4
