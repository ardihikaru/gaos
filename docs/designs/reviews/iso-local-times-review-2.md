Paths are relative to `dashboard/` unless they say otherwise. I found no Blocker and no conflict with a business rule; I searched the registers and did not read them whole.

### Change list and file count are wrong - Severity: Major
- **Affected scope:** §3.2 table; §4 "the 15 Go files"
- **Finding:** The table names 17 Go files, not 15. Removing `absTime` and `afClock` also breaks callers in three files the design never names:
  - `conversation.go:701,716,738`
  - `handlers_conversation.go:66,71`
  - `prview.go:340,342,378,383,547,549`
- **Recommendation:** Name all 20 and correct the count.

### Scope contradicts itself on two pages - Severity: Major
- **Affected scope:** §2 "Every absolute time on a page"; §7
- **Finding:** §7 excludes "the Pull requests page" and "times on the board's own cards". But the `afClock` change alters the Pull requests page (`prview.go`, above). The `since` change alters the board table's tooltip (`templates/backoffice.html:696`). Two engineers could build different results.
- **Recommendation:** State that both pages get the new format, and limit §7 to the chip wording and to adding new times.

### Two "page" changes only reach logs - Severity: Minor
- **Affected scope:** §3.2, `autofix.go:283`, `apidispatch.go:69`
- **Finding:** Their only callers log the refusal (`autofix.go:450-454`, `apidispatch.go:142-147`). §3.2 says logs do not change.
- **Recommendation:** Drop both rows, or list them as an exception.

### `EXITED` does not mean success - Severity: Minor
- **Affected scope:** §3.3 "Finished"
- **Finding:** `closeRun` sets `EXITED` on failed attempts too and records the failure separately (`store_mem.go:1288-1293`). The filter relies on the newest run being the one that posted. A later failed run on a card still marked posted would supply the wrong time. I did not confirm that this state is reachable.
- **Recommendation:** Also require an empty `FailureSignature`, or explain why it cannot happen. Add a test.

### Wrong claim about GitHub being down - Severity: Minor
- **Affected scope:** §3.3 "if GitHub was down, the post is later"
- **Finding:** A failed post sets the card to `FAILED` (`prreview.go:973-984`); it is not queued. Late posts come from the restart sweep (`prreview.go:1073`).
- **Recommendation:** Correct the sentence.

### A running re-review is not shown - Severity: Minor
- **Affected scope:** §2 "While the AI is reviewing"
- **Finding:** The "reviewing" text appears only when nothing is posted (`handlers_repository_pr.go:216-239`). During a re-review, the operator sees the old finish time with no sign of the new run.
- **Recommendation:** Say so in §2, or add the started line for this case.

### Timing is read when it is not shown - Severity: Minor
- **Affected scope:** §3.3 `server.result`
- **Finding:** `CardTiming` computes every card of the product (`timing.go:545`). The section polls every 2 seconds while busy, and that path returns before `merging` prints anything (`handlers_repository_pr.go:147-155`).
- **Recommendation:** Skip the read while busy, or read only that card's runs.

### The architecture test has gaps - Severity: Minor
- **Affected scope:** TC-1433
- **Finding:** It allows all of `braintown.go`, which holds two page times (`:537`, `:553`). It also ignores templates, where `templates/backoffice.html:1684` hard-codes "00:00 UTC".
- **Recommendation:** Allow by function, and scan templates for literal zones.

### Existing documentation goes stale - Severity: Minor
- **Affected scope:** §4
- **Finding:** TC-627, TC-1149 and TC-1177 describe the old text (`pustaka/docs/product/qa-test-plan.html:719,1232,1260`), but §4 lists only "D-160, the tests". `pustaka/docs/infra/environments.html`, which documents settings, is missing.
- **Recommendation:** Add both edits.

**Solid:** the env file reaches the container without a compose change, embedding `time/tzdata` suits the distroless image, and the alternatives are real.

Counts: B=0 M=2 N=7

(N counts the Minor findings.)
