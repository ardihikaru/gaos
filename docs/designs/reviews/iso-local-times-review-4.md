# Skeptical Architect review: `docs/designs/iso-local-times.md`, revision 1

The root problem is clear, and storing nothing new is right. Code paths are under `dashboard/`.

### Finished time can come from a failed attempt - Severity: Major
- **Affected scope:** §3.3, "newest run with status `EXITED`"
- **Simplicity rationale:** `EXITED` means "ended, well or badly" (`model.go:1056`), and `closeRun` sets it on failures too (`store_mem.go:1288-1293`). Review now can mark a card posted because the review was "found on the forge" (`reviewnow.go:525`). Its newest run may then be a failed one, so the page shows a false time. §3.3 promises that it "never guesses". `AttemptTiming` deliberately omits the failure signature, so `CardTiming` cannot tell the two apart.
- **Recommendation:** Require a successful run, otherwise omit the line. Add this case to TC-1431.

### Reuse `AIProgress`, not `CardTiming` - Severity: Major
- **Affected scope:** §3.3, "which `CardTiming` already returns"
- **Simplicity rationale:** `CardTiming` computes the timing of every card of the product, plus the workflow (`timing.go:532-549`). The Result section asks again every 2 s while work is under way. In that state `recorded` returns before `merging` (`handlers_repository_pr.go:147-155`), so the read is wasted. `AIProgress` (`timing.go:687`) is already on the Store interface. It reads one card and no events, and returns `StartedAt`, `EndedAt` and a state that separates `aiFailed` from `aiAnswered`.
- **Recommendation:** Use `AIProgress`: `aiAnswered` for finished, an open run for started. This also fixes the finding above. Skip the read when the record is busy. State that a posted card whose newest run failed shows no line.

### Change list is incomplete and its count is wrong - Severity: Major
- **Affected scope:** §3.2 table; §4, "the 15 Go files"
- **Simplicity rationale:** The table names 17 distinct Go files, not 15. Removing `absTime` and `afClock` also breaks callers in three unlisted files:
  - `conversation.go:701`, `:716`, `:738`
  - `handlers_conversation.go:66`, `:71`
  - `prview.go:340`, `:342`, `:378`, `:383`, `:547`, `:549`

  That makes 20. §7 excludes the Pull requests page, yet `prview.go` builds its times, so the scope reads two ways.
- **Recommendation:** Either list all 20, or keep `absTime` and `afClock` as one-line wrappers over `pageTime`, which avoids touching those three files. Say in §7 that the Pull requests page's times do change and only its chip does not.

### Two cap messages are log-only - Severity: Minor
- **Affected scope:** §3.2, `autofix.go:283` and `apidispatch.go:69`
- **Simplicity rationale:** Their only production callers log the refusal (`autofix.go:450-454`, `apidispatch.go:142-147`). §3.2 also says the logs do not change, so the design contradicts itself.
- **Recommendation:** Drop both rows. The page text comes from `autofix_view.go` and the template. The Go file count then falls by two.

### The architecture test has a gap - Severity: Minor
- **Affected scope:** §5, TC-1433
- **Simplicity rationale:** Allowing all of `braintown.go` for its event timestamp (`:395`) also exempts the two page times this change fixes (`:537`, `:553`).
- **Recommendation:** Allow by function or by count per file.

### Embedded zone data lacks a stated need - Severity: Minor
- **Affected scope:** §3.1, `time/tzdata`
- **Simplicity rationale:** The design does not say what the current image holds. It is `distroless/static-debian12` (`deploy/Dockerfile.dashboard:21`), which to my knowledge ships zone data; I did not verify that. The import is still a reasonable guard, because the default zone itself must load.
- **Recommendation:** Keep it, but give that reason. Say what happens if the default fails to load; `mergeconfirm.go:144` has a fixed-offset fallback today.

**Solid:** one deployment-wide zone, the fallback on a bad name, the `Date.parse` claim, and the alternatives. I found no conflicting time-zone decision in the BRD, decision log or open questions.

Counts: B=0 M=3 N=3
