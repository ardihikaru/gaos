# inbox-item-timeline — critic review, round 2

Reviewer: `gaos-goldfish-critic`. Input: revision 2 of the design document and the rubric paths only.

# Design critique: `inbox-item-timeline.md`, revision 2

**Strongest counter-argument.** The design departs from the house polling rule for one reason: a reader in another tab must notice the finish. The mechanism then stops 30 minutes after the tab is hidden. An inbox item lives 7 days by default and up to 30 (`dashboard/external_inbox.go:31-32`), and a person answers it. For any item not answered quickly, the hidden reader gets no signal. They are left where alternative 1 would have left them, with a more complicated poll loop.

### The hidden-tab limit defeats the goal it was added for - Severity: Major
- Affected scope: section 3 decision 5; section 4.4 item 8 (`HIDDEN_MAX`); sections 5.4 and 7.1
- Finding and rationale:
  - Decision 5 says the tab title "is the only signal that reaches a reader who is in another tab", then ends that signal after 30 minutes. Nothing justifies 30 minutes against how long an answer really takes.
  - It is also shorter than the system's own failure path. The waits between attempts are 30 s, 2 min, 10 min and 1 h (`dashboard/inbox_worker.go:36`), so `gave-up` comes at least 72 minutes after the first attempt. A tab hidden around the time of the answer can never show `✕`.
  - The stop is silent. An unmarked title then means either "not finished" or "no longer checking".
- Recommendation: Choose one and record it in D-178:
  - (a) Keep polling at a much slower rate (for example every 5 minutes) until the item is terminal or the link expires.
  - (b) Set the limit from the item's lifetime.
  - (c) Keep 30 minutes, state that longer waits get no signal, and mark the title when polling has paused.

### The "whole" poll loop never clears the connection error - Severity: Major
- Affected scope: section 4.4 item 8, `tick()`, "On success"
- Finding and rationale:
  - On failure, the loop writes `Tidak terhubung · mencoba lagi` into the live region. The success branch lists `errWait = 0`, render, `changedAt`, terminal and `next()`, but never clears that text.
  - Today's script does clear it (`dashboard/readonly_timeline.go:306`, `live.textContent = ""`). The section is titled "The poll loop, whole", so an implementer who follows it drops that line.
  - After one network error, the page would say it is disconnected until the item finishes, while polling normally.
- Recommendation: Add "clear the live region" to the success branch, before item 7 writes the outcome. Also say whether the script still updates `data-terminal` (`:308`).

### The page announces the finish but hides the answer, and the footer cue is removed - Severity: Major
- Affected scope: section 4.3 (footer), section 5 risk 5, section 8
- Finding and rationale:
  - When the poll sees the finish, the page shows `Dijawab`, `Selesai` and a full bar. The "Answer" and "Note" rows are still missing, because only a page load renders them (`dashboard/readonly_link.go:397-402`).
  - Section 1 names having to reload as the problem. The reader must still reload to see the outcome, and nothing says so.
  - The same change removes "snapshot" from the footer (`dashboard/readonly_link.go:297`), the only hint that the page is not fully live. The stated reason, "a page with a stepper updates itself", contradicts risk 5. The footer is also shared with defect pages and plain cards, which remain snapshots.
- Recommendation: When an inbox item turns terminal through a poll, show a line such as `Muat ulang untuk melihat jawaban` with a reload link. Keep "snapshot" on pages without a stepper.

### The riskiest new logic has no check - Severity: Major
- Affected scope: section 6, TC-1530 and steps P1 to P5
- Finding and rationale:
  - The loop adds a generation counter, error back-off, a quiet period, a hidden limit and resume on return. TC-1530 only checks that certain strings appear in the script. P1 to P5 cover the normal finish, one hidden finish and first paint.
  - Nothing covers recovery after an error, the hidden stop, resuming after it, hiding and showing during a request, or the 404 and 410 stops. The missing error clear above would pass every listed test.
- Recommendation: Add browser steps for:
  - a failed poll followed by a good one, where the message disappears;
  - hidden past `HIDDEN_MAX`, where requests stop, then visible, where one request goes out at once;
  - hide and show during a request, where only one loop survives;
  - a 410 and a 404.

  State how the constants are shortened or the clock is faked.

### The first-paint signature will not match as specified - Severity: Nit
- Affected scope: section 4.4 item 6
- Finding and rationale: `Detail` is `json:"detail,omitempty"` (`dashboard/readonly_timeline.go:28`), so a row without a detail arrives as `undefined`. Joined into a string it becomes `"undefined"`, while an empty `data-detail` gives `""`. The claim that the two signatures are equal is then false. The first poll always re-renders and resets `changedAt`.
- Recommendation: Specify `s.detail || ""` in `sigOf`.

### Browsers do not honour a 30-second timer in a hidden tab - Severity: Nit
- Affected scope: section 3 decision 5; section 6 step P3
- Finding and rationale: The "every 30 seconds" figure is an unlabelled assumption. Chrome can limit chained timers in a long-hidden tab to about one wake-up per minute, and browsers may freeze or discard background tabs. Overriding `visibilityState`, as P3 appears to do, does not reproduce this.
- Recommendation: Say "at best every 30 seconds; the browser may delay or suspend it", and label it as a limit.

### A 404 ends the page silently - Severity: Nit
- Affected scope: section 4.4 item 8; section 4.3
- Finding and rationale: On 404 the loop sets `over = true` with no message, so the chip stays on `Berjalan` for good. The handler returns 404 for every store error, not only for a missing item (`dashboard/readonly_timeline.go:187-189`). Rotating the signing key has the same effect.
- Recommendation: Write a short message on 404, as is done for 410. Answer 404 only for `ErrNotFound` or no timeline, and 5xx for other errors, so the loop retries.

### Decision 4 overstates where the outcome appears - Severity: Nit
- Affected scope: section 3 decision 4 against sections 4.3 and 4.4 item 7
- Finding and rationale: Decision 4 says the outcome is shown in three places for both kinds. The title has no mark for `run` or `stop`. The live region is written only when a poll sees the finish, not when the page loads already finished.
- Recommendation: Say the chip always shows the outcome, the title marks only `done` and `fail`, and the live region announces only a change seen by a poll.

### "Never the stored source" is promised but not tested - Severity: Nit
- Affected scope: section 4.1 ("Never in a step..."); section 6
- Finding and rationale: The six markers are the answerer, option label, answer text, question, context and delivery error. The stored source is on the "never" list but has no marker.
- Recommendation: Add a seventh marker through `ExternalAsk.Label`.

### Status and review files do not match the procedure - Severity: Nit
- Affected scope: header line 3; section 4.5 row 15
- Finding and rationale:
  - The document is marked Approved while revision 2 is still under review. The procedure asks the operator after triage, showing every Blocker and Major (`docs/rules/gaos-design-review.md:91-92`). I cannot verify the advance approval from the repository.
  - Row 15 lists only round 1 reports, although this round produces more.
- Recommendation: Use "In Review" until this round is triaged, or record the operator's waiver. Add the round 2 files to row 15.

## Checked and sound
- **Counts:** the decision log has 176 entries and the highest is D-177, so D-178 and 177 follow. The current 1518 and 1337 match `README.md:142-144` and `deploy/check-workspace.sh:118-135`.
- **State model:** the rows in 4.1 match the fold, the lapsed-item handling and the push rule for `qa-tools` (`dashboard/external_inbox.go:132-174`, `:261-273`, `:354-365`). The worked percentages are correct.
- **Business rules:** no new event type, so BR-05 holds. The closed phrases fit BR-79 (`brd.html:1328`).
- **Existing tests:** the inbox probe in TC-1178 uses an unknown id (`dashboard/policy_timeline_test.go:401`). It would still return 404, but for a different reason, so moving it to a defect token is right.

Counts: B=0 M=4 N=6
