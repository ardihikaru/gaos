**What this proposes**
- Every absolute time on a page takes one form, ISO 8601 with seconds and offset. The zone comes from `GAOS_TIME_ZONE` and defaults to Asia/Jakarta.
- The Result section says when the AI review finished and how long it took, or when it started if it is still running.
- The Attempts table gains a Finished column.
- Daily-cap texts name the reset moment; the day still turns at 00:00 UTC.

**How the existing system works, per this document**
- Pages format times separately, in UTC or WIB.
- Run times are already stored and returned by `CardTiming`.
- The newest posted review card supplies the severity.

I found no conflict in my search of the BRD, decision log and open questions for time zones and UTC. Their UTC-day caps stay as they are.

### Two "cap" edits change logs, which §3.2 says stay unchanged - Severity: Major
- Affected scope: §3.2, last table row against "Not changed… the logs"
- Finding: The refusals at `autofix.go:283` and `apidispatch.go:69` go to logs. Their only callers I found are the unattended passes, which log the text (`autofix.go:450-454`, `apidispatch.go:142-147`). The page builds its own text at `autofix_view.go:658,661`. The table and the exclusion therefore contradict each other.
- Recommendation: Drop these two rows, or state that these log lines change and why.

### The file list and count are wrong - Severity: Minor
- Affected scope: §4, "the 15 Go files of §3.2's table"
- Finding: The table names 17 Go files. Removing `absTime` and `afClock` also forces edits in three files that are never named: `conversation.go:701,716,738`, `handlers_conversation.go:66,71` and `prview.go:340-383,547-549`. That makes 20. README rules 3 and 4 require a complete list with its arithmetic.
- Recommendation: Name the three files and correct the count.

### The finish line is missing in states §2 does not mention - Severity: Minor
- Affected scope: §2 "The Result section"; §3.3 "`merging` prints them"
- Finding: `recorded` returns before `merging` for a merged pull request (`handlers_repository_pr.go:114-119`). `merging` also returns early when GitHub cannot be read, the card is not in Review or has rerun, the pull request is adopted, or its commits differ (`:206-215`). The finish time then disappears, notably after the merge. §3.3 says only "open pull request", and §2 gives no limit.
- Recommendation: List the states that show no line, or print it for merged pull requests too. Add the choice to TC-1431.

### "Four forms" undercounts the current formats - Severity: Minor
- Affected scope: §1, second paragraph
- Finding: Pages also show RFC 3339 with `Z` (`bell.html:88`, from `bell_view.go:220`), UTC with seconds (`traffic_view.go:408`) and WIB with seconds (`readonly_timeline.go:47`).
- Recommendation: Say "at least seven forms", or "several forms, for example".

### TC-1433 does not say what it detects - Severity: Minor
- Affected scope: §5, TC-1433
- Finding: "Formats a date for a page" is not something a test can check. A scan for `.Format(` would miss literal text such as "resets 00:00 UTC" in Go or in templates, which this design also removes.
- Recommendation: Name the exact patterns, and scan templates and Go strings for literal "UTC" and "WIB", with reasoned exceptions.

**Solid**
- The `Read` and newest-run rules are precise and match `reviewoutcome.go:98-114`.
- The `Date.parse` claim matches `live.js:395-404`.
- The fallback for an unknown zone is explicit.
- Alternatives and non-goals are real.

I did not verify the 450 KB binary figure or the "normally within seconds" posting delay. Neither has an anchor, so label both as assumptions.

Counts: B=0 M=1 N=4 (N = Minor)
