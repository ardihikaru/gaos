**Review of `docs/designs/iso-local-times.md`, revision 1 (Tech Lead lens)**

I read the code but ran nothing. Paths are under `dashboard/` unless stated.

### File boundary is incomplete and miscounted - Severity: Major
- Affected scope: §3.2 table; §4 row 2 ("the 15 Go files")
- Finding: The table names 17 distinct Go files, not 15. It also removes `absTime` and `afClock` but omits three files that call them, so the build breaks inside the stated boundary:
  - `conversation.go:701, 716, 738`
  - `handlers_conversation.go:66, 71`
  - `prview.go:340, 342, 378, 383, 547, 549`
- Recommendation: List all 20 files by name in §4.

### "Took" includes ai-manager's queue - Severity: Major
- Affected scope: §3.3 "Finished"; §2 example line
- Finding: The design says the duration is "the AI's work on that attempt, without the wait for a place". `StartedAt` is set when the run record opens, before the turn is submitted (`model.go:1054`, `store_mem.go:1233`). The sheet labels that moment "Sent to ai-manager" (`timing.go:920`). `aiProgress` counts waiting there separately from work (`timing.go:675-682`). A review queued for ten minutes would therefore read as ten minutes longer.
- Recommendation: Define it as the time from sending to the answer, queue included, and word the sentence to match. If work time alone is wanted, name a stored source, because §3.3 says nothing new is stored.

### Existing QA rows would become false - Severity: Major
- Affected scope: §4, `qa-test-plan.html` row
- Finding: Only D-160 and "the tests" are listed. Existing rows assert the old text: TC-627 ("until 00:00 UTC", lines 719 and 4963), TC-1149 and TC-1177 ("in WIB", lines 1232 and 1260).
- Recommendation: Name these rows as amended, with their new expected text.

### Cap messages contradict "logs do not change" - Severity: Minor
- Affected scope: §3.2 table, `autofix.go:283` and `apidispatch.go:69`; "Not changed"
- Finding: The only callers I found write these two refusals to the log (`autofix.go:454`, `apidispatch.go:147`). The table changes them, while the next paragraph says logs stay.
- Recommendation: Drop both rows, or state the exception.

### Reset wording is open - Severity: Minor
- Affected scope: §2 "A daily cap"; §3.2 last row
- Finding: Only the "until" form is specified. `autofix_view.go:1086-1087` and `backoffice.html:1684` say "resets 00:00 UTC". The new template field is unnamed, and no clock is named for `capResets`, although the caps count by `autoFixNow()`.
- Recommendation: Give the exact text, for example "resets at <time>", the view and field name, and the clock.

### TC-1433 is not decidable - Severity: Minor
- Affected scope: §5
- Finding: "Formats a date for a page" has no detection rule. Allowing all of `braintown.go` also hides its two page times (`:537`, `:553`). Hard-coded "UTC" or "WIB" text is not covered.
- Recommendation: State the pattern matched, allow by file and function, and check string literals for those words.

### Zone fallback has no test - Severity: Minor
- Affected scope: §3.1; TC-1429
- Finding: TC-1429 tests only that the loader returns errors. Nothing checks that startup continues in Asia/Jakarta, or that the log omits the value.
- Recommendation: Put the fallback in a helper that `main` calls, and test both.

### No phases or commands; test list is open - Severity: Minor
- Affected scope: §4, §5
- Finding: There is no order of work, exit condition or verification command. The test files end with "others the suite names".
- Recommendation: Add two phases (format and zone, then review times), each with its command and expected result. List the remaining test files.

### Deployment guide omitted - Severity: Minor
- Affected scope: §4
- Finding: `deploy/README.md:122-123` documents comparable settings in a table, but the file is not in the change list.
- Recommendation: Add a `GAOS_TIME_ZONE` row.

**Solid:** both compose files load the dashboard env file, so the setting reaches the container. `live.js` parses offsets. D-160 and the TC range do not collide with this worktree's registers; I did not check the two open branches.

Counts: B=0 M=3 N=6
