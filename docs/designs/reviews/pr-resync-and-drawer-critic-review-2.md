# critic lens, round 2 — docs/designs/pr-resync-and-drawer.md

# Goldfish critic review: `pr-resync-and-drawer.md`, round 2

**Scope note.** I checked the design against the worktree `gaos-pr-resync-b` and also against the main checkout `gaos`. The git snapshot shows `main` already at v0.83.1, so the comparison matters. When I read pustaka files in the main checkout, the harness attached two path-scoped rule files: `.claude/rules/agent-workspace.md` and `.claude/rules/qa-test-plan.md`. I did not open anything under `.claude/` myself, and I did not see `CLAUDE.md`.

---

### The design's identifiers are already used on `main` (D-123, v0.83.0, TC-1035, TC-1036) - Severity: Blocker
- Affected scope: header (Version v0.83.0), §2.0 rows 11-20, §2.2 "Decision D-123", §2.3, §3 counts.
- Finding and rationale: The design was counted against a stale worktree. It is at v0.82.2 (`gaos-pr-resync-b/pustaka/docs/assets/toc.js:22`), with 878 Go tests, 1025 test cases and 121 decisions (`gaos-pr-resync-b/deploy/check-workspace.sh:118-119,133-135`).
  - `main` has since merged "no news is good news" as **D-123, v0.83.0** (`gaos/pustaka/docs/product/decision-log.html:2263-2267`).
  - That merge registered **TC-1035 and TC-1036** (`gaos/pustaka/docs/product/qa-test-plan.html:1117-1118`).
  - `main` is now at v0.83.1 (`gaos/pustaka/docs/assets/toc.js:22`, `gaos/dashboard/templates/page.html:48-51`). Its counts are 880 Go tests, 1027 test cases and 122 decisions (`gaos/deploy/check-workspace.sh:118-119,133-135`).
  - So every identifier and count the design allocates is wrong:
    - D-123 would be a second D-123.
    - TC-1035 and TC-1036 would be reused, which the register's rule forbids.
    - v0.83.0 would go backwards from the shipped v0.83.1.
    - All the counts in rows 12-14 and 18-20 are wrong: 883 should be 885, 1030 should be 1032, and 122 should be 123.
  - The §3 line "1039 − 9 reserved = 1030" no longer holds either.
- Recommendation: Rebase onto `main` and re-allocate:
  - D-124, inserted before D-123's row;
  - TC-1037…TC-1041, with the highest TC-1041 and the next TC-1042;
  - 880 + 5 = 885 Go tests; 1027 + 5 = 1032 test cases; 122 + 1 = 123 decisions;
  - version v0.84.0.

  Then recheck every `file:line` against the rebased tree. The code anchors I sampled on `main` did not move: `fixprpoll.go:366`, `prview.go:134`, `app.js:724`, `backoffice.html:1570/1617/1800`.

### `X-GAOS-Refresh` does not stop the address from changing when `replaceOnly` is true - Severity: Major
- Affected scope: §2.1 Handler step 4; §2.2 "What `prs-changed` refreshes" ("the address is not touched").
- Finding and rationale: `pushURL` skips the refresh header only when `!replaceOnly` (`dashboard/urls.go:364`). The design passes `replaceOnly = true`. A refresh therefore still writes `HX-Replace-Url` whenever the query differs (`urls.go:377-378`). An existing test asserts exactly that for the Board: "a refresh, the address behind the filter" (`board_page_test.go:691`).
  - The quiet drawer refresh replays the drawer's own filter, which was captured when the drawer was rendered. After the operator pages the list (the pager drops `open` and replaces the address), a Re-sync makes the quiet refresh put back the old page and `open` value. The address then disagrees with the list on screen.
- Recommendation: Do one of two things:
  - skip `pushURL` in `handlePRDrawer` when `quiet=1` or `X-GAOS-Refresh` is present;
  - or state the real behaviour and add a TC-1035 case: "with `X-GAOS-Refresh` and `quiet=1`, no `HX-Replace-Url`".

  Fix the false sentence in step 4 in either case.

### `hx-headers` on `#prsDrawer` is inherited by every request inside the drawer - Severity: Major
- Affected scope: §2.2 "What `prs-changed` refreshes" (the `#prsDrawer` attributes), "The button" ("No `hx-disabled-elt`: the busy guard … already disables a submitting form").
- Finding and rationale: htmx 2 inherits `hx-headers` from ancestors. `page.html:16` sets no `disableInheritance`. Every request made from inside the `<aside>` would therefore carry `X-GAOS-Refresh: 1`:
  - the drawer's Re-sync form;
  - the close link (`backoffice.html:1805`);
  - the retarget form (`backoffice.html:1833`).
  
  The busy guard returns early for that header (`app.js:472`). So the drawer's Re-sync button is **not** disabled while it submits, and the design's reason for omitting `hx-disabled-elt` is false for the drawer. A double press sends two POSTs. Each one spends a rate slot, and the second one gets a 409 toast.
- Recommendation: Put the refresh trigger on a separate, childless element inside the slot, for example `<span hidden hx-get=… hx-trigger="prs-changed from:body" hx-headers=…>`. Alternatively, add `hx-disinherit="hx-headers"` to `#prsDrawer`. Then add a test assertion that the drawer form's request has no refresh header.

### `$.Admin` does not exist inside the `prs-drawer` template - Severity: Major
- Affected scope: §2.2 "The button": "when `$.Admin` (the page) and `.NoTaskCode`" … "in the drawer, after the facts".
- Finding and rationale: The row button sits in `prs-live`, which is executed with `PRPage`, so `$` is the page there. `prs-drawer` is invoked as `{{template "prs-drawer" .}}` with `.` set to `*PRDrawer` (`backoffice.html:1563`, and the proposed `prs-drawer-slot`). Inside that template, `$` is the `PRDrawer`. `PRDrawer` has no `Admin` field (`prview.go:82-91`). `html/template` would fail at execution with "can't evaluate field Admin". That breaks every drawer render, including TC-1035.
- Recommendation: Carry the decision on the row. Set `PRRow.CanResync = admin && prStillNoTaskCode(pq)` where the row is built (`prview.go:305-310`), before the drawer copies the row. Both templates then test `.CanResync`. This also removes the change to `PRPage.Admin`.

### A re-sync of an open row ignores the 90-day stop, so "the same as the next poll would" is false - Severity: Major
- Affected scope: §2.2 `ResyncRow` step 8 ("exactly a poll read"); "What a re-sync may cause", first bullet.
- Finding and rationale: `pollRow` never reads an open row older than 90 days (`fixprpoll.go:374-377`). §1.1 cites that stop itself. `ResyncRow` step 8 calls `recordRow` without the age check. For such a row a re-sync:
  - records state, `CheckedAt` and `FinalAt`, which no poll would have done;
  - can send the unknown-code GitHub comment and WhatsApp line (`bundles.go:528-559`) on a pull request GAOS deliberately stopped following.
  
  The design describes this effect as "the same as the next poll would", but for these rows there is no next poll.
- Recommendation: Decide and write it down. Either refuse past `pullRequestPollSeconds` (422, "GAOS no longer reads this pull request"), or keep it, state the outbound effect in D-124's text, and add a TC.

### The side effects on a final row are misstated: links, not the supersede loop, can pull in other rows - Severity: Major
- Affected scope: §2.2 "What a re-sync may cause", second bullet; D-123(2) in §3; the success toasts.
- Finding and rationale:
  - The precondition is `prStillNoTaskCode`, which means `BundleKey == ""` (`prview.go:423`). So `old` is empty, and the "unplanned `pr:` rows keyed to it move with it" loop (`bundles.go:105-110`) never runs.
  - What can run is the link logic:
    - the row is adopted by a linker, or gets a self `pr:` key when its body links other rows (`bundles.go:113-131`);
    - every linked row with no key and no code adopts its key (`bundles.go:134-139`).
  - So a final row whose body now **links** other pull requests, with no code, can form or join a bundle. That bundle can complete (`bundles.go:466-480`) and plan an unattended test-planner card.
  - In that case:
    - the toast still says "The pull request still names no task code.";
    - the chip disappears because `BundleKey` is no longer empty;
    - D-123(2) only covers "a code found".
  
  This is the side effect behind round 1's SEC-1, so it needs to be stated exactly.
- Recommendation: Rewrite the bullet using `bundles.go:113-139`. Extend D-124(2) to "a code or a link". Add a toast branch for "joined bundle `<key>`". Add a TC for a final row whose body links a merged sibling.

### The triage table changes severities and merges findings into shared rows - Severity: Major
- Affected scope: §8.
- Finding and rationale: The rubric says to give every finding exactly one disposition and to "never change a severity" (`docs/rules/gaos-design-review.md:76-86`). It also says the table has "one row per finding" (`docs/designs/README.md:41`). §8 breaks both:
  - SEC-1 is **High** (`reviews/pr-resync-and-drawer-security-review-1.md:47`). §8 records it as "Major". A High is a status blocker until it is closed (`gaos-design-review.md:101-102`).
  - SEC-2 and SEC-3 are Medium. §8 records them as "Major".
  - SEC-5 (an older read recorded last) and SEC-6's "sibling handlers echo `err.Error()`" have no row that names them.
  - About 16 nits share a single row.
  
  The operator cannot tell from §8 whether a High is still open.
- Recommendation: Give one row per finding, with its original label and lens (for example "SEC-1 High"). For SEC-1, state whether it is closed.

### `ResyncRow`'s `ErrNotFound` falls into the 424 "forge" branch - Severity: Nit
- Affected scope: §2.2 table, step 9; `ResyncRow` step 2.
- Finding and rationale: If the row is pruned between the handler's check (step 5) and the load inside `ResyncRow`, the result is `ErrNotFound`. No table row maps it, so the operator sees "The forge could not be read".
- Recommendation: Map `ErrNotFound` to 404 "No such pull request."

### A busy refusal still uses up a rate slot - Severity: Nit
- Affected scope: `ResyncRow` steps 4-5.
- Finding and rationale: The rate check appends `now` before the busy check, so a 409 busy refusal counts toward the 10-a-minute limit.
- Recommendation: Check busy first, or append to the rate window only after the busy marker is taken.

### The final-row path does not say what happens when `ApplyBundleLinks` fails - Severity: Nit
- Affected scope: `ResyncRow` step 7.
- Finding and rationale: `pollRow` logs this error and carries on (`fixprpoll.go:420-422`). Step 7 says only "return its row", so the error handling is undefined. An error would likely reach the 424 forge toast, which would be misleading.
- Recommendation: Return the error and map it to a fixed "could not be recorded" toast, or log it and answer the stored row.

### The quiet refresh replays the drawer's entry animation - Severity: Nit
- Affected scope: §2.2 quiet refresh; §7 step 3.
- Finding and rationale: `.af-drawer` has `@starting-style{opacity:0;transform:translateX(12px)}` (`app.css:2000`). Each re-render of the slot inserts a new `<aside>`, so the drawer fades and slides in again on every Re-sync. That is the kind of flicker §1.2 sets out to remove.
- Recommendation: Morph or patch the drawer, or mark the quiet render so the animation is suppressed.

### Focus after a Re-sync in a row goes to `<body>` - Severity: Nit
- Affected scope: §2.2; §7 step 3 ("focus does not jump").
- Finding and rationale: The focused button is inside `#prsLive`, and `prs-changed` replaces the whole list. When a drawer is open, the `afterSettle` handler (`app.js:741-746`) returns without restoring focus, so focus is lost.
- Recommendation: After `#prsLive` swaps, put focus back on the row whose Re-sync was pressed, for example in `prsDrawerState`.

### Two line anchors are off - Severity: Nit
- Affected scope: §2.1 "Addresses"; §2.2 "Who".
- Finding and rationale:
  - `prHref` is at `prview.go:134`, not 131.
  - Line 193 is `buildPRs`'s call. `prPage`'s `admin` parameter is declared at `prview.go:196`.
- Recommendation: Correct both anchors after the rebase.

These parts held up when checked:
- `retargetFail` and its 24 callers (`handlers_prs.go:22-27`).
- The 401, 403 and replay patterns (`handlers_prs.go:53-58,141-149`).
- The `readOnlyGET` rule (`auth_test.go:259-265,365`).
- The `pollRow` line ranges (`fixprpoll.go:367-443`).
- The `prs-live` poll drops `open` (`prview.go:516-517`).
- The `SetPRAlerted` nil-on-repeat behaviour (`bundles.go:157-158`).
- The busy guard on a normal form (`app.js:468-487`).
- Building the drawer before the filters (`prview.go:296-298,326-328`).
- The task-code regex (`prtemplate.go:31`).
- The `if fg != nil` wiring block (`main.go:596-603`).

Counts: B=1 M=6 N=6
