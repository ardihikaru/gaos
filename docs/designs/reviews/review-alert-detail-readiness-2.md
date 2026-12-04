<!-- Round 2, 2026-12-04. Lens: readiness. Target: docs/designs/review-alert-detail.md (rev 2). Verbatim reviewer output. -->

# Readiness review: `review-alert-detail.md` (rev 2)

The design is close to ready. There are no Blockers, but five Majors leave a decision to the implementer or leave a test unable to pass as written. The code anchors check out against the tree: `prreview.go:24/27/29/130/142/381/482-497/512`, `notify.go:88-113/234-256/260-283`, `wa.go:49/75/102/313/326-364/416-431`, `contacts.go:73-74/112-121/138/153-156/277-293/307`, `handlers_bo.go:449/1141`, `main.go:596`, `notify_test.go:24-38`, and all the named existing tests. D-130 is free (the newest row is `d-129`, `decision-log.html:2264`), TC-1072 is the newest QA case, and the version is 0.87.0 in both `README.md:12` and `toc.js:22`.

### `fitAlert` arithmetic does not deliver its own "≤ budget" guarantee - Severity: Major
- Affected scope: §3.4 "fitAlert" steps 1–4; TC-1075
- Finding: Step 1 reserves 43 runes: the 42-rune `… and 99 more findings on the pull request` plus one `\n`. Three things break that reserve:
  - Step 4 appends `\n> … and <k> more …`, which is 2 runes longer because of the `> ` prefix.
  - `k` can be three digits. A 6000-byte body holds hundreds of short numbered items.
  - Step 3's `clipEllipsis(entry, budget-43)` returns `n+1` runes: `clip(s, n) + "…"` at `handlers_bo.go:449-453`.

  TC-1075 asserts "result ≤ budget runes counting `\n`", so the arithmetic as written can fail its own test. The implementer has to choose a fix.
- Recommendation: Write down the exact reserve: `len("\n> … and ") + digits(maxK) + len(" more findings on the pull request")`, or compute it from the actual `k`. Clip to `budget - reserve - 1` so the ellipsis fits. Add a TC-1075 row with k ≥ 100.

### Where the quiet and bell-only checks live is stated two ways - Severity: Major
- Affected scope: §3.4 step 2 vs §3.6 "The callers keep" / "NotifyReviewAlert" bullets
- Finding: §3.4 step 2 says "The quiet and bell-only checks run in the shared helper (step 6)". §3.6 says the callers keep them, and that `NotifyReviewAlert` runs them itself after `covers`. The choice changes behaviour. If the checks move into `sendCard`, `Notify` would call `route` (and through it `whoFor`, a GitHub call) for a quiet or bell-only kind before dropping it. Today those kinds return before routing (`notify.go:265-272`, and `pr-agents.html:341` says "dropped before routing").
- Recommendation: Remove the §3.4 step 2 sentence and keep §3.6: the checks stay in each caller, before routing. State that `sendCard` has no kind filtering.

### §2 and §3.4 disagree on where a withheld alert goes - Severity: Major
- Affected scope: §2 "Sender" bullet vs §3.4 steps 4–5 and TC-1078(b)(c)
- Finding: §2 says the bodiless line goes "to the group" in all three cases: no default recipient, a detector trip, and a public-HTTP gateway. §3.4 and TC-1078 send it to the default recipient in the last two cases. An implementer following §2 would build the wrong destination.
- Recommendation: Reword §2: "to the default recipient without findings when the composed text trips a detector or the gateway is public HTTP; to the group, without findings, when there is no default recipient."

### A default recipient whose destination is a group breaks "findings never go to the group" - Severity: Major
- Affected scope: §3.3 step 3, §3.4 step 3 ("used as stored"), §7 risk 1, third bullet
- Finding: `ValidContact` accepts a `…@g.us` destination for `*` (`contacts.go:167-172`). The Contacts-page test stores `*` with `120363000000000001@g.us` (`contacts_page_test.go:144`). That destination can be the pinned group's own JID or any other group. §7 says "Findings never go to the group", and §3.3 half-acknowledges the group case, but no rule decides it:
  - whether findings go to a group destination at all;
  - whether a destination equal to `n.wa.group()` gets headline only.
- Recommendation: Decide it explicitly. Either:
  - add a row to the §3.4 step 4 table ("`c.Destination == n.wa.group()` → headline only") with a test, or
  - reword §7 to say findings can reach whatever group an admin registered as `*`, and get the operator to accept that.

### The Contacts docs still list the retired `review:high` box - Severity: Major
- Affected scope: §3.8, §3.9 (`pr-agents.html` bullet list)
- Finding: `pustaka/docs/integrations/pr-agents.html:418` (the "Notify on" row) lists `review:high` as a box on the Contacts page. §3.8 removes that box, but §3.9 names only `pr-agents.html` `:309-313`, `:334`, `:346-349` and `:375-391`. The published page would describe a box that no longer exists. By README rule 3, the change list is incomplete.
- Recommendation: Add `pr-agents.html:418` to §3.9: drop `review:high` from the list and note that it is retired and inert since D-130. Also grep `review:high` in the P4 exit check, with the expected hits limited to `qa-test-plan.html` and code comments.

### The edited register rows and paragraphs are not named by ID - Severity: Nit
- Affected scope: §4 "Edited", "Counts"
- Finding: The design says "5 edited rows" but gives no TC IDs. The five are:
  - TC-798 and TC-799 (`qa-test-plan.html:889-890`);
  - TC-586 (`:4575`);
  - TC-590 (`:4579`);
  - the contract test's case (`:4541`).

  Each also has an `<h3>` paragraph that quotes failure messages, and those messages change. For example, TC-798's "a high review must send review:high only" (`:4841`) and TC-799's "a review:medium contact must still get review:high" (`:4842`).
- Recommendation: List the five TC IDs, and say that both the table row and the quoted-message paragraph change for each.

### P1 exit runs only a filtered subset after refactoring shared code - Severity: Nit
- Affected scope: §5 P1
- Finding: `sendCard` replaces the tail of `notifyTo`, which the test planner uses (`main.go:612`, `direct: nt.notifyTo`). P1's `-run 'Notify|Notice|Bell|WA|Send'` may miss tests named otherwise, such as those in `tasktracker_flow_test.go` and the bundle tests. The phase could end in a broken state that is not detected until P3.
- Recommendation: Make P1's exit `cd dashboard && go vet ./... && go test ./...`, which passes unchanged.

### `pustaka check` is not runnable as written - Severity: Nit
- Affected scope: §5 P4
- Finding: The documented invocation is `./pustaka check ./docs` from `pustaka/` (`pustaka/README.md:82`). The P4 grep also leaves out `changelog.html`.
- Recommendation: Write `cd pustaka && ./pustaka check ./docs`, and add `grep -n 'id="v0-88-0"' pustaka/docs/changelog.html`.

### Link-defang rules leave small choices open - Severity: Nit
- Affected scope: §3.3 step 2
- Finding:
  - With a case-insensitive match, it is unclear what `HTTPS://` becomes (`hxxpS`? `HXXPS`?).
  - `https://www.x` matches both regexes. Applying them in sequence versus independently gives different output.
  - `ftp://` gets no `hxxp` rewrite.
- Recommendation: Use one alternation regex applied once. Replace the scheme case-insensitively with lower-case `hxxp`/`hxxps`/`fxp`, and add a `HTTPS://WWW.` row to TC-1074.

### Blank lines inside an item and the caveat-line count - Severity: Nit
- Affected scope: §3.2 step 4; §3.4 "Arithmetic"
- Finding:
  - A blank line inside a kept item is joined, then quoted as `> `, and reaches the phone as a bare `>` line that still uses budget.
  - The caveat line is 73 runes, not 79.
  - When `!ok` and `publicHTTP` both hold, the §3.4 table does not say which log line is written.
- Recommendation:
  - Drop empty lines in step 4.
  - Correct the figure.
  - State the precedence: the `!ok` row wins.

### Contract-test assertion phase is ambiguous - Severity: Nit
- Affected scope: §5 P2/P3, §4 "Edited"
- Finding: The contract edit is in P2 and P2's exit regex includes `Contract`, but the test edit is listed only under P3's "the edits".
- Recommendation: Put the `severity in parentheses` assertion in P2.

The other sections are sound: the parser (§3.2), the cap split (§3.5), the wiring and its once-only timing argument (§3.7), and the identifier allocation (D-130, TC-1073 to TC-1080, v0.88.0).

Counts: B=0 M=5 N=6
