**Readiness review of `docs/designs/notifications-cleanup.md`, revision 1**

The premise and the store design are sound. The code citations I checked against the tree hold. The gaps are in the dialog wiring, the phase boundaries and the verification of the client half.

### The dialog's request wiring is open, and the natural reading posts the clear on every change - Severity: Blocker
- Affected scope: §4.4, §4.3
- Finding:
  - The design puts `hx-get`, `hx-trigger="input delay:200ms, change"` and `hx-sync` on "the form". It never says which element carries `hx-post`.
  - The repository's dialog pattern puts `hx-post` on the form itself (`dashboard/templates/needs.html:395`).
  - The vendored htmx loops over every `hx-<verb>` on an element and binds each one to the same trigger list (`dashboard/static/htmx.min.js`, function `wt`). A form with both attributes would therefore send `POST /ui/notices/clear` on each input or change. That is an irreversible clear, for every account, with no click.
  - "A 2xx closes the dialog" is also ambiguous. The existing handlers match on the requesting element's id (`dashboard/static/app.js:377-381`), so a successful count GET from the same form would close the dialog.
- Recommendation:
  - Specify the markup: the form id with `hx-post` and its default submit trigger, and a separate element for the count with `hx-get`, `hx-include`, its own trigger and `hx-sync`.
  - State that the close handler acts only on the POST.
  - Add to TC-1516 an assertion that no element carries both verbs.

### Step 2 cannot be closed before step 3 - Severity: Major
- Affected scope: §5, order of work
- Finding: Step 2 (routes) is closed by TC-1515, which expects a 200 with page, bell and toast. The two GET routes also render `notices-clear-modal` and the count fragment. Those templates are built in step 3, so step 2 has routes with nothing to render and is not a stable checkpoint.
- Recommendation: Move the templates into step 2 and leave JS and CSS for step 3. Give each step its command, for example `cd dashboard && go test ./...`.

### The "never clear a set you did not see" guard has no pass criterion - Severity: Major
- Affected scope: §3 "The popup", §4.4, §5 "Browser check"
- Finding:
  - Several behaviours live only in `app.js`: disabling the action until the new count arrives, choosing the row whose control was used, closing on 2xx, staying open on a refusal, and returning focus.
  - No TC covers them. Their only check is "both themes, 375 px wide, keyboard only, a change then a quick click", with no expected results. That exit condition amounts to "it looks right".
- Recommendation: Write each browser check as an action and an expected result. For example: "change days from 10 to 1 and click at once: the button is disabled and no POST appears in the network log". Include the refusal, focus-return and empty-page cases.

### The count fragment's contract is incomplete - Severity: Major
- Affected scope: §3 (the count line), §4.2 `CountNotices`, §4.3
- Finding: Three points are left to the implementer.
  1. **What `total` counts.** It could be all live notices, or only those with `Seq <= Upto`. The two differ once a notice arrives while the dialog is open, which changes "of 210" and "76 stay".
  2. **The status of the count route on bad input.** The table gives 422 only for the POST.
  3. **What a failed count request does.** After a 5xx or a lost connection, the button stays disabled and the old line stays on screen, with no stated message.
- Recommendation: Define `total`, name the count route's status for bad input, and state the line shown when the count cannot be read. Assert the first two in TC-1511 and TC-1516.

### The existing tests that must change are under-specified - Severity: Nit
- Affected scope: §5, last paragraph; §6
- Finding:
  - "`events_test.go` the type" covers only the catalog map. `TestTheUnemittedNamesAreExactlyTheOnesStillOwedToLaterModules` also fails unless `drive` emits the event (`dashboard/events_test.go:98-138`).
  - The read-only refusal table lists its mutations by hand (`dashboard/store_conformance_test.go:1114`), so `ClearNotices` is untested there unless it is added.
- Recommendation: Name both edits: a `ClearNotices` call in `drive`, and a `ClearNotices` row in `caseReadOnlyHandleRefusesEveryMutation`.

### The new register counts are not written down - Severity: Nit
- Affected scope: §6, Docs
- Finding: The design says "the rows and counts" without values. `docs/designs/README.md` rule 4 requires the arithmetic. `deploy/check-workspace.sh:117-135` pins 1,501 cases, 1,322 Go tests and 170 decisions.
- Recommendation: State the targets: 1,507 cases, 1,328 Go tests (if only the six named functions are added) and 171 decisions.

### A bound of 0 means "no bound", and a date can produce 0 - Severity: Nit
- Affected scope: §4.1 `NoticeClear`, §4.3 `parseNoticeClear`
- Finding: With the page zone set to UTC, "Before 1970-01-01" parses to `Until = 0`, which means everything. The parser states no range for `date`, although it does for `days`. The count would show the result before the click.
- Recommendation: Give `date` a range, for example 2000-01-01 to today, with its refusal sentence, and add the case to TC-1514.

### Small wiring details are missing - Severity: Nit
- Affected scope: §3 "After it", §4.4
- Finding:
  - The button has no id, but focus return looks the trigger up by id (`dashboard/static/app.js:203-215, 237`).
  - The design does not say how the page tells "cleared" from "never had a notice".
- Recommendation: Name the button's id. State the condition, for example: the highest seq from `NoticesAfter` is above 0 while the list is empty.

**Solid sections**
- **Identifiers:** D-172 and TC-1511 to TC-1516 are the next free values, and each is allocated once.
- **Store:** keeping `noticeIdx` for the drop guard and the read mark is correct against `aimswitch.go:214` and `bell_view.go:52`.
- **Access:** the read-only refusal and the Brain Town claim match the code.
- **Rollback:** the older build's payload decoder tolerates unknown fields.
- **Alternatives and non-goals:** both are real and stated.

Counts: B=1 M=3 N=4
