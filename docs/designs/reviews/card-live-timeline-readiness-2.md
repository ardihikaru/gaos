Revision 2 holds up well on scope, phasing and identifiers. I found no Blockers. Three Majors leave a wrong display or an open choice.

**Solid sections**
- **Files (§3.9):** every listed path is concrete and exists, except that I did not open `.claude/rules/qa-test-plan.md` (off limits).
- **Store change (§3.3):** `Store` has only the two implementations the design changes.
- **Identifiers:** D-153 and TC-1354 to TC-1359 are the next free values. The arithmetic follows: 5 Go tests plus 1 manual case makes 6 cases.
- **Phases (§3.11):** the steps are ordered, and each has a command as its exit condition.
- **Swap mechanics (§3.6):** these match the app's htmx configuration (4xx bodies are swapped, 5xx are not) and the existing `hx-trigger` filter pattern.

### `run-not-started` covers more than the two causes the design names - Severity: Major
- Affected scope: §3.4 last table row, §4 last bullet, §6 L4
- Finding: The design says this code means "never sent" or "watched for the full hour", and that its sentence is true of both. There is a third group.
  - `answered` (`dashboard/adapter_aimanager.go:568-582`) returns false for `ErrQuotaExhausted`, `ErrModelNotOffered`, `ErrWorkspaceInactive`, `errCredentialsRefused` and `ErrTurnRunning`. The run then closes as `run-not-started` (`store_mem.go:1320-1326`).
  - In these cases ai-manager gave a definite answer. `turns.go:218` calls it "a failure ai-manager stored".
  - A turn heard as `processing` that then ends on a quota error would read "The AI may still be running". That is false.
  - A turn refused at submit would read "ai-manager may not have received it", although it answered.
  - TC-1356 tests only never-sent and watched-too-long, so nothing would catch this.
- Recommendation:
  - Name the third cause in §3.4 and L4.
  - Choose words that are true of all three, for example "GAOS got no usable result for this attempt. ai-manager may have refused it, or the AI may still be running." Alternatively, keep a reason in memory next to the progress entry.
  - Add a refused submit and a quota error after `processing` to TC-1356.

### A failed attempt can show rows that contradict its own sentence - Severity: Major
- Affected scope: §2 table line 7 (rows 2 and 3), with §3.4 `run-not-started` and `request-lost`
- Finding: Line 7 applies the same row 2 and row 3 rules to every signature.
  - **Hour limit reached while `processing`:** row 3 is ✓ "AI worked" with a final working time (`EndedAt - StartedAt`). Row 4 then says "The AI may still be running."
  - **Last heard `pending`, then given up or lost:** row 2 is ✓ "Waited for a free slot" because the rule is only "if heard". Nothing shows that the wait ended.
  - Both break the design's rule that a step GAOS cannot prove is shown as unknown or left out (§3.10).
- Recommendation: Make rows 2 and 3 depend on the signature and the last status heard.
  - For `run-not-started` and `request-lost`, use `unknown` for the last step heard, with no final duration.
  - Mark row 2 `done` only if `processing` was heard or the signature proves the AI answered.
  - Assert both cases in TC-1356.

### The order of the two store reads is not stated for the sheet - Severity: Major
- Affected scope: §3.5, the sheet's own route
- Finding: The sheet needs both `CardTiming` and `AIProgress`, and each takes the store lock separately.
  - §3.5 fixes the order for the live route (`AIProgress`, then `CardTiming`) but says nothing for `handleTimingSheet`, which today calls `CardTiming` first (`handlers_bo.go:1026`).
  - Adding `AIProgress` after it is the obvious edit. If the card moves between the two reads, the header and history are old but the `seen` token is new.
  - Every later refresh then compares equal, so the stale part stays until the next state change. For a finished card there is no trigger, so it never corrects.
- Recommendation: State that both routes read `AIProgress` first and build the token from it, then read `CardTiming`. A move in between then makes the next refresh correct the sheet. For a card that reaches `DONE` or `CANCELED`, decide the trigger from that first read as well.

### "Run open", "ended" and "latest run" are not defined - Severity: Nit
- Affected scope: §2 table, §3.3
- Finding: The repository has more than one reading of each.
  - Open is tested by status alone in `turns.go:184`, and by status plus `EndedAt == 0` in `timing.go:286`.
  - Latest is the highest `Attempt` in `turns.go:98`, and the latest `StartedAt` in `store_mem.go:1357`.
- Recommendation: Write one line: open means status `STARTED` or `RUNNING`, ended means any other status, and latest means the highest `Attempt`.

### The "Last update from ai-manager" line is only specified for two states - Severity: Nit
- Affected scope: §2, mock-up and the bullet on lines 4 and 5
- Finding: The design gives this line's words for `pending` and `processing`. It does not say whether `contacting`, `lost`, `failed`, `asked` or `answered` show it. One engineer would hide it, and another would show "Last update 14h ago" on a finished attempt.
- Recommendation: Say that it appears only on lines 4 and 5, or list the states that have it.

### The `i` button's position in the card and its 32px target are left open - Severity: Nit
- Affected scope: §3.7
- Finding:
  - "Returned by `cardFace` beside the face" does not give the array order, which sets the Tab order. A waiting card already returns `[needsBadge, face]` (`board.js:464`).
  - The button reuses the 22px `.info-btn` circle (`app.css:2213`) but must have a 32px target. The design does not say whether the circle grows or an invisible hit area is added.
- Recommendation: Give the order, for example `[needsBadge, timelineButton, face]`, and the same order for the server card. State how the target reaches 32px, for example a `::before` that extends the hit area around the 22px circle.

Counts: B=0 M=3 N=3
