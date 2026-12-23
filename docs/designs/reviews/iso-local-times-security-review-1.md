**Security review 1: `docs/designs/iso-local-times.md`, revision 1**

I found no Blocker: no trust boundary widens, and I found no new secret or injection path.

**What this proposes**
- Every absolute time on a page becomes ISO 8601 with offset, in one deployment zone set by `GAOS_TIME_ZONE` (default Asia/Jakarta).
- The Result section says when the AI review finished and how long it took. The Attempts table gains a Finished column.

**How the existing system works, per this document**
- Times are stored as Unix seconds and printed in four forms, in UTC or WIB.
- Reviewer cards already hold their runs, and `CardTiming` returns them.

### SEC-1 The public timeline JSON changes, but the design says no API does - Severity: Major
- **Evidence:** design §3.2 ("Not changed… the JSON APIs (Unix seconds)") and §4 ("No… API field… changes"). `dashboard/readonly_timeline.go:26,103,187` puts the `wibFull` text into the `time` field of `GET /ro/{token}/timeline`. That endpoint needs only the bearer link.
- **Risk:** a published, signed-out response changes form unannounced. The page documenting it, `pustaka/docs/integrations/external-tasks-api.html:165,204`, promises WIB and quotes the old "(WIB)" label, and is not in §4.
- **Fix:** name this endpoint as the exception in §3.2 and §4, add that docs page to §4, and test the JSON value.
- **Effort:** quick-win

### SEC-2 Two "page" changes are really log changes - Severity: Minor
- **Evidence:** §3.2 changes `autofix.go:283` and `apidispatch.go:69`, yet lists "the logs" as unchanged. I found those refusals reaching only the log (`autofix.go:454`, `apidispatch.go:147`). The Auto-fix page builds its own text (`autofix_view.go:658,661`).
- **Risk:** operational log text changes against the stated scope, and log searches for the old text stop matching.
- **Fix:** drop both rows, or declare the log change. If kept, pass `autoFixNow()` to `capResets`, the clock the cap uses.
- **Effort:** quick-win

### SEC-3 The timing read is costlier than the design says - Severity: Minor
- **Evidence:** §3.3 reads `CardTiming` "once per rendering". `timing.go:545` computes every card of the product under the store's read lock to return one. The section re-renders every 2 s while a pull request step runs (`handlers_repository_pr.go:19,149`), when `merging` is not reached (`:147-155`).
- **Risk:** any signed-in account, read-only included, can repeat this work with a plain GET. On a large product it can delay writers.
- **Fix:** read only when `merging` will print the line, or add a one-card run read like `AIProgress` (`timing.go:687`).
- **Effort:** small

### SEC-4 The change list is miscounted - Severity: Minor
- **Evidence:** §4 says "the 15 Go files of §3.2's table"; the table names 17. Callers of the removed `absTime` and `afClock` in `conversation.go:701`, `handlers_conversation.go:66` and `prview.go:340` are not named.
- **Risk:** the build catches removed functions, but not a missed inline format. Only TC-1433 guards that.
- **Fix:** correct the count and name the caller files.
- **Effort:** quick-win

### SEC-5 Tests must expect an escaped `+` - Severity: Minor
- **Evidence:** §5 expects `+07:00` on pages. Go's `html/template` writes `+` as `&#43;` in HTML, so a raw body search fails although browsers show it correctly.
- **Risk:** someone may "fix" the failure with `template.HTML`, removing escaping from the Result section, which also prints card and GitHub text.
- **Fix:** say in §5 that tests unescape the body first, and that no time value becomes `template.HTML`.
- **Effort:** quick-win

**Checked and sound**
- `time.LoadLocation` refuses names with `..` or a leading slash, and the rejected value is not logged.
- Link expiry is still checked on the token's own time; only its display changes.
- `AttemptTiming` (`timing.go:78`) carries no session id or error text, so the new line exposes none.
- The rows that decide a merge do not change.

I ran no tests and opened no credential file.

Counts: Blocker=0 Major=1 Minor=4
