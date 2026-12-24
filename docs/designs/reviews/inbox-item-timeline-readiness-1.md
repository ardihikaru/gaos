# inbox-item-timeline — readiness review, round 1

Reviewer: `gaos-goldfish-readiness`. Input: the design document and the rubric paths only.

# Goldfish readiness review: `docs/designs/inbox-item-timeline.md` (revision 1)

I checked the design against the code at the stated paths. The store, state and delivery claims in section 2 hold. So do the worked examples in 4.1, the base counts and the next free id (TC-1528). The gaps are in the poll script, the tests that guard it, and phasing.

### The delivery attempt count never updates in an open page - Severity: Major
- Affected scope: section 4.1 row 3b; section 4.4 items 4 and 5
- Finding: Row 3b shows `percobaan N dari 5` in `Detail`. The poll script repaints only when `sigOf(d)` changes, and `sigOf` covers label, state, time and delta, not detail (`dashboard/readonly_timeline.go:255`, `:307`). From attempt 1 to attempt 4 the label, state, time and delta stay the same, so the page keeps the old number until the item finishes. The first failed attempt after a page load is missed the same way. The design does not mention `sigOf`.
- Recommendation: State that `detail` joins the signature in both places: `sigOf`, and the initial signature read from the DOM (`:256-259`). The second needs a named source for the detail, for example a `data-detail` attribute on the `<li>`, set by the template and by `fill`. Add a check for it.

### The hidden-tab change does not cover the handler that stops the poll - Severity: Major
- Affected scope: section 3 decision 5; section 4.4 item 6
- Finding: The `visibilitychange` handler ends with `else stop()` (`dashboard/readonly_timeline.go:316`), which clears the timer when the tab becomes hidden. The design changes `tick` and describes only the change to visible, "as today". If an implementer follows it literally and keeps `else stop()`, a tab that is hidden after loading never polls again and its title never changes. That defeats decision 5.
- Recommendation: Specify the whole handler. On hidden, clear the timer and schedule `tick` in 30000 ms if the page is not terminal. On visible, tick at once if it is not terminal. Also state what happens after a 404 or 410 stop, and when a fetch is already in flight as the tab becomes visible.

### A cancelled policy card would be labelled "Gagal" - Severity: Major
- Affected scope: section 4.2 (`Failed` for a policy card); section 4.4 items 3 and 4
- Finding: `Failed` is `Terminal` and `status != StatusDone`. `finished()` is also true for `CANCELED` (`dashboard/api_cards.go:228-230`). Today the script marks only `FAILED` as failed (`dashboard/readonly_timeline.go:292`). Under this design a cancelled card gets a red bar, the chip `Gagal`, the `✕` title mark and "Selesai dengan kegagalan". The document presents item 3 only as a first-paint fix and does not mention this change.
- Recommendation: Decide the cancelled case explicitly. Either set `Failed` to `status == StatusFailed` and define the chip word, title mark and bar for `CANCELED`, or state that a cancelled card is meant to read as failed. Add a `buildROTimeline` assertion for `FAILED` and `CANCELED`.

### Several test markers already exist in the page, so they prove nothing - Severity: Major
- Affected scope: section 6, TC-1529 and TC-1530
- Finding:
  - TC-1530 checks the hidden-tab wait by looking for `30000`. The script already contains it (`Math.min(wait * 2, 30000)`, `dashboard/readonly_timeline.go:312`), so the test passes with the feature missing.
  - TC-1529 checks `data-state="failed"` on first paint. That string is already in the CSS (`:209`, `:219`, `:225`), and an expired item's row 2c also carries it.
  - The chip words and `✓ ` will appear in the script as well as in the markup.
  - As a result, neither the hidden-tab behaviour nor the first-paint fix has a working check.
- Recommendation: State exact, unique strings: the full opening `<section ... data-state="failed">` tag, the full chip `<span ... data-s="done">Selesai</span>`, `<title>✓ GAOS Read-Only`, and the exact hidden-wait expression. The existing test already anchors on `<li class="tl-step" data-state=...` for this reason.

### There is no check for the live finishing behaviour - Severity: Major
- Affected scope: section 4.4 items 4 to 6; section 6 "Verification before the PR"
- Finding: The purpose of the change is that a reader notices the finish in an open page. The chip update, title change, live-region text, one-shot ring, reduced motion and hidden polling are all browser behaviour. The Go tests check only server output and script text. The only later check is "the operator's own link shows the stepper", which does not exercise the transition.
- Recommendation: Add a manual procedure with expected results. For example: open the link, hide the tab, answer the item, and expect the title to start with `✓ ` after the next hidden poll following delivery. Repeat with an expired item and with reduced motion. Say whether it is registered as a manual TC; if so, the case counts and next free id change.

### The plan has no phases or exit conditions - Severity: Major
- Affected scope: sections 4.5 and 6
- Finding: The work is a flat table of 12 rows with one verification line at the end. No order, dependency or intermediate stable state is given. There are real dependencies: the three `roTimeline` fields must be filled for policy cards before the shared template uses `{{.Heading}}` and `{{.Since}}`, or policy pages lose their heading. The register counts and `deploy/check-workspace.sh` must change together with the three new tests, or the workspace check fails (`deploy/check-workspace.sh:117-123`, `:133-134`).
- Recommendation: Add phases, each with a command and an expected result:
  1. Fields and template with policy cards unchanged: `TestReadOnlyPolicyPageShowsTheStepper` and `TestReadOnlyStepperLayout` pass.
  2. Inbox builder, wiring and new tests: `go test ./...` passes.
  3. Script behaviour: the manual check passes.
  4. Registers, version and changelog: `go run . check ./docs` and `deploy/check-workspace.sh` pass.

### Change-list row 4 contradicts the paragraph that decides it - Severity: Major
- Affected scope: section 4.5 row 4 and the last paragraph of 4.5
- Finding: Row 4 puts an assertion in `policy_timeline_test.go` "only if a failed fixture already exists there, otherwise in the new file". The closing paragraph then puts it in the new file, on an expired inbox item. The row is an open "A or B", and the paragraph's sentence is garbled ("using a policy card driven to FAILED is not required"). The chosen fixture also never exercises the policy `Failed` value, which is the defect section 4.4 item 3 claims to fix.
- Recommendation: Reduce row 4 to the TC-1178 probe change and delete the conditional. State the final assertion once in section 6, and add a policy-card assertion on `Failed`.

### "Rules nothing new" is not accurate - Severity: Major
- Affected scope: section 3 decision 6
- Finding: D-138 (5) covers only "a policy card's read-only page". Its design says "For `source:policy` task cards only" and polls only while "the tab is visible" (`docs/designs/policy-timeline-and-deploy.md:32`). This design extends the public poll to a second item kind, reverses the hidden-tab rule for policy cards, and defines when an inbox item is finished. With no entry, the decision log stays silent on all three.
- Recommendation: Allocate the next decision number, amending D-138, and add `pustaka/docs/product/decision-log.html` and its entry count (`deploy/check-workspace.sh:135`) to the change list. Otherwise, have the operator explicitly confirm that no entry is wanted, and record the reason.

### The `Total waktu` assertion can fail when a test runs within one second - Severity: Nit
- Affected scope: section 4.1 `Elapsed`; section 6 TC-1529
- Finding: `Elapsed` is empty when the last time "is not after" `AskedAt`, while the existing builder accepts equality (`dashboard/readonly_timeline.go:139`). `AskExternal` and `AnswerExternal` both stamp the current second. A test that also records delivery at `time.Now()` usually gets no `Total waktu` line, although TC-1529 requires one.
- Recommendation: Use the existing `>=` rule, or state that the test records delivery at a later `at`. Also name the fixture for an expired item, for example the backdated `Deadline` used at `dashboard/external_inbox_test.go:380`.

### Line references for the template are wrong - Severity: Nit
- Affected scope: sections 2 and 4.4
- Finding: In `dashboard/readonly_timeline.go`, these references do not match the file:

| Item | Cited | Actual |
|---|---|---|
| Template constant | 203-320 | 199-320 |
| Heading and live region | 249 | 242 |
| Total line | 254 | 247 |
| Script `data-state` | 294 | 292 |
| Status badge copy | 295 | 293 |
| Script total sentence | 297 | 295 |
| 410 handling | 303 | 302 |
| Empty chip rule | 232 | 227 |
| 95 percent cap | 132-136 | 134-138 |

- Recommendation: Correct them.

### Remaining task-only wording is not addressed - Severity: Nit
- Affected scope: section 4.4 item 1; section 4.5 rows 1 and 2
- Finding: The template also hard-codes `aria-label="Kemajuan tugas"` and `aria-label="Langkah tugas"` (`dashboard/readonly_timeline.go:242`, `:244`), so a screen reader would announce a question as a task. The comments at `readonly_timeline.go:3-6` and `readonly_link.go:188` would also become false.
- Recommendation: Give neutral wording for both labels and list the comment updates.

### Small inconsistencies in the change list and motion rule - Severity: Nit
- Affected scope: section 4.5 row 12; section 4.4 item 5 and the UX paragraph
- Finding: Row 12 says "and its reviews", which is not a path. The ring lasts 400 ms, but the motion rule says "under 400 ms".
- Recommendation: Write `docs/designs/reviews/inbox-item-timeline-review-<n>.md` and the security review path. Align the two durations.

Counts: B=0 M=8 N=4
