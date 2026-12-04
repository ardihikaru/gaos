<!-- Round 2, 2026-12-04. Lens: critic. Target: docs/designs/notification-bell.md (rev 2). Verbatim reviewer output. -->

# Goldfish review: `docs/designs/notification-bell.md` (rev 2)

**Lens:** hostile design critic, structural reviewer and style reviewer, merged.
**Sources read:** the design; `docs/rules/gaos-design-review.md`; `docs/designs/README.md`; BR-04, BR-05, BR-53, BR-55, BR-59, BR-63 and BR-68 in `pustaka/docs/product/brd.html`; D-088 in `decision-log.html`; `open-questions.html` (nothing on a bell); the round-1 critic report and its triage.
**Paths:** paths are relative to the design's checkout, `/home/ardi/devel/projects/ardihikaru/my-projects/gaos-notification-bell`. Paths marked **main** are relative to the primary checkout, `/home/ardi/devel/projects/ardihikaru/my-projects/gaos`, which is at `e5a0015`.

**The strongest case against the design.** Rev 2 fixed the caller audit, but it bought that fix with three costs it does not count:
- **WhatsApp now waits on the database.** The notifier writes to the store before every WhatsApp send. When ArcadeDB is slow or down, WhatsApp, the only channel that works during that outage, waits behind it.
- **The text stays forever.** Model-written summaries and remote error strings become permanent BR-04 records. Only regular expressions screen them, and nothing can delete one later.
- **The bell can go quiet.** A single per-product daily cap means one noisy caller can silence the bell for real failures, and nobody can see that it happened.

Separately, the document reserves identifiers that `main` already gave to another feature.

---

### D-127, v0.85.0, TC-1049–TC-1056 and every register count are already taken on main - Severity: Blocker
- Affected scope: header ("Decision: D-127", "Version: v0.85.0"); §4 rows 5, 23–26; §5 "Register counts"; the TC column of §5.
- Finding and rationale: the design's checkout is older than `main`. The linked-repositories editor (`e5a0015`, PR #110) already took these identifiers and changed these counts:

  | Item | Design assumes | Already on main | Evidence (main) |
  |---|---|---|---|
  | Decision | D-127 is free | D-127 is the linked-repositories editor | `pustaka/docs/product/decision-log.html:2264-2265` |
  | Version | v0.85.0 is free | v0.85.0 is released | `pustaka/docs/changelog.html:39`, `pustaka/docs/assets/toc.js:22` (`semver: "0.85.0"`) |
  | Test cases | TC-1049…TC-1062 are free | TC-1049…TC-1056 are allocated | `pustaka/docs/product/qa-test-plan.html:1131-1138` |
  | Case count | 1 039 → 1 053 | 1 047 | `pustaka/docs/assets/toc/product.js:168` |
  | Go unit tests | 891 → 905 | 899 | same line |
  | Decision entries | 125 → 126 | 126 | `decision-log.html:18` |

  The line anchors have also moved on main:
  - `nt := &notifier{…}` is at `main.go:527`, not 525.
  - `newView` is at `main.go:895`, not 892.
  - `needsCount` is at `handlers_bo.go:747`, not 740.

  If the plan is followed as written, it writes a second D-127 into an append-only log, a second v0.85.0 changelog entry, and duplicate TC ids.
- Recommendation: rebase the design onto `main`, then:
  - Reallocate the identifiers: D-128, v0.86.0, TC-1057…TC-1070, "v0.86.0 adds one event" in `graph.html`.
  - Recount the registers: cases 1 047 → 1 061, Go tests 899 → 913, decisions 126 → 127.
  - Add `product.js:129` ("one hundred and twenty-five decisions") to row 25.
  - Re-anchor every `file:line` against the rebased tree.

### Raising before the send makes WhatsApp wait on ArcadeDB - Severity: Major
- Affected scope: §3.2 ("called first in each entry point"), "A failed raise never fails the work".
- Finding and rationale: under ArcadeDB, `RaiseNotice` runs inside `ArcadeStore.mutate`.
  - `mutate` holds the store-wide `s.mu` while it runs a database transaction (`store_arcade.go:665-677`).
  - Each statement may take up to 30 s (`arcade.go:75`).
  - Several callers pass `context.Background()`, so there is no deadline: `main.go:654`, `api_tasks.go:308`, `handlers_board.go:238`.

  Today the send happens first (`notify.go:95,260,313`) and the store write comes after it. Rev 2 reverses that order. With the database degraded, every WhatsApp line now waits, possibly for tens of seconds per call, and queues behind every other mutation. "A failed raise never fails the work" is true of errors but not of latency. The design gives no reason why the store must come first. Recording "before the send so a WhatsApp failure cannot lose it" would work just as well after the send.
- Recommendation: bound `raise` with a short timeout of its own (for example `context.WithTimeout(ctx, 2*time.Second)`). Or record the pieces first and write the event after the send on every exit path. State the ordering trade-off. Add a test in which a blocking store does not delay the fake WhatsApp send.

### The daily cap can silence real notices, drops cannot be seen, and the success line contradicts §3.4 - Severity: Major
- Affected scope: header "Success"; §3.4; §9 "Volume".
- Finding and rationale:
  - **Cap starvation.** One cap of 500 per product per UTC day, shared by every kind, lets a looping Jenkins job (`unitresults.go:302,325`) or a bearer client (`api_tasks.go:305-308`) use it up early. Every later `unit:failure` and `review:high` line that day is dropped. WhatsApp still delivers, so nobody notices that the bell has gone quiet.
  - **Drops are invisible.** "Each drop increments a counter", but no surface reads that counter: not `/healthz`, not the page.
  - **The success line contradicts §3.4.** It promises "one logged drop" per call, but §3.4 logs only the first drop of each kind per product per day.
  - **The repeat guard's memory is unspecified.** The design never says when the repeat map's entries are evicted or when the day counter resets.
- Recommendation:
  - Key the cap by (product, notice kind), or exempt the kinds that need a person.
  - Show the dropped count in the page header ("N notices dropped today") and in `/healthz`.
  - Change the success line to "…or is counted as dropped".
  - Specify eviction: entries older than 10 minutes are pruned on each call, and the day counter is reset when the UTC date changes.

### "A mark from an older stream counts as no mark" stops being true once the new stream passes it - Severity: Major
- Affected scope: §3.8 "Effective mark"; §3.5 "Persistence".
- Finding and rationale: a notice's seq is the global event seq (`store_mem.go:509`, `s.seq++` for every event), not a notice counter. After a memory-store restart or a database restore, the stream's highest seq soon passes an old cookie. From then on the stale cookie counts as valid, and it hides every new notice whose seq is at or below it, which that browser never saw. The clamp covers only the window before the new stream overtakes. Round 1 recommended binding the mark to a store epoch; rev 2 adopted only the clamp.
- Recommendation: store `epoch:seq` in the cookie, where the epoch is the first event's `At` plus its seq, or a boot id for the memory store. Treat an epoch mismatch as 0. If that is declined, put the limit in §9 as an accepted risk and correct the claim in §3.8.

### The irreversible risk is missing from §9: unredactable text in an append-only stream - Severity: Major
- Affected scope: §3.3; §9 "Error words"; §7 "Store only a template id…".
- Finding and rationale:
  - **Nothing can delete it.** BR-04 (`brd.html:1229`) makes every stored notice permanent, including in every ArcadeDB backup, and no deletion path exists.
  - **The screen is only as good as its patterns.** It is a regular-expression list (`prreview.go:156-170`). A credential shape it does not know is kept forever.
  - **The stored text includes the riskiest kinds.** It keeps raw `err.Error()` (`automationplanner.go:825`) and model output (`automationplanner.go:847`).
  - **§9's justification does not hold.** "They are what the WhatsApp chat already receives" is false where WhatsApp is off, where nothing was ever kept. It also ignores that a chat message can be deleted and has a smaller audience.
- Recommendation: add an explicit §9 risk: "a secret the detectors miss is kept forever; there is no redaction path." Have the operator accept it in the decision. Alternatively, store only an error class for the known error-carrying kinds, for example `automation:planned` when its catalog PR failed, using a `ghErrorClass`-style class.

### The new audience rule lives only in a decision's prose and nothing can enforce it - Severity: Major
- Affected scope: §3.1 "The audience changes"; §4 (no BRD row).
- Finding and rationale: the design makes it a standing rule that "a notifier line is product information… A future caller that needs a private line must not use the notifier." That limits what every future caller may send.
  - It is not a BR, and `brd.html` is not in §4.
  - No test or mechanism checks it.
  - BR-68 (`brd.html:1313`) routes lines to one person's contact, which suggests the opposite reading.
  - Nothing stops the next caller from passing private text.
- Recommendation: add the rule as a BR, or as an amendment to BR-68 that cites the new decision, and add `brd.html` to §4 with a recount. Give it a check, for example a test that pins the set of notice kinds, so that adding a kind forces a reviewer to classify it.

### §6 cannot be run as written: phase 1 does not compile and the exits of phases 2 and 3 test nothing - Severity: Major
- Affected scope: §6 phases 1–4; §4 rows 3 and 20.
- Finding and rationale:
  - **Phase 1 does not compile.** It includes change 3, and change 3 adds a `RaiseNotice` call to `drive()`. That method does not exist until changes 6 and 7, which are in phase 2.
  - **Phases 2 and 3 run no tests.** Their exit checks select tests that live in `bell_test.go`, which change 20 creates only in phase 4. `go test -run` then reports "no tests to run" and passes.
  - **Phase 3 runs a phase-4 test.** Once the file exists, phase 3's `TestNotice` pattern also selects TC-1058 `TestNoticeHintAndLiveListener`. That test needs changes 10 and 19, which are in phase 4.
- Recommendation:
  - Move the `drive()` half of change 3 to phase 2.
  - Add each phase's tests to `bell_test.go` in that same phase.
  - Rename TC-1058 or narrow phase 3's pattern.
  - Make every exit check fail when it runs zero tests, for example with `-run … -v` and a test count.

### The 300-rune cap gives 301 runes, and a long suffix would panic - Severity: Nit
- Affected scope: §3.3 step 4; TC-1052.
- Finding and rationale: `clipEllipsis(s, n)` returns `clip(s, n) + "…"`, which is n+1 runes (`handlers_bo.go:444-449`, `seq.go:107-113`). So TC-1052's "cut to 300 runes" fails, or the stored text is 301 runes. If the suffix were 300 runes or longer, `clip` would slice `r[:n]` with a negative n and panic.
- Recommendation: use `clipEllipsis(s, max(0, 299-runes(suffix)))`, and state the total length the test expects.

### Removing URLs throws away the most useful link and leaves a dangling colon - Severity: Nit
- Affected scope: §3.3 step 2; §3.6 "Pull request" link.
- Finding and rationale: `autofixpr.go:450` ends its text with `": " + rec.URL`, so the stored line ends `…auto-fix draft PR <ref>:`. That line has no pull-request link, because the card's key is not a PR key. `parsePRURL` and `prURLsIn` (`repoid.go:108,139`) already extract a forge PR link from free text.
- Recommendation: when `Ref` is empty, set it from the first `prURLsIn` match that `parsePRURL` accepts. Trim punctuation left at the end of the line.

### The trigger-filter "precedent" is a different form - Severity: Nit
- Affected scope: §3.8 "When it is posted".
- Finding and rationale: `backoffice.html:1344` uses a polling filter (`every 30s [...]`). The `load[...]` filter and `visibilitychange … from:document` are new in this design. Each live refresh re-renders the list, so if htmx does not remove the old `from:document` listener when the element is replaced, listeners pile up and POSTs repeat.
- Recommendation: say the form is new. Add a check that repeated refreshes do not multiply the `seen` POSTs.

### The bell refresh and the seen POST race on an open page - Severity: Nit
- Affected scope: §3.9 `onNotice`.
- Finding and rationale: on the Notifications page, `soon("bell")` and `soon("notices")` fire together. The bell GET is answered with the old cookie. The pane refresh's `load` then POSTs `seen`. Whichever response lands last wins, so the bell can show 1 unread while the page shows that very notice.
- Recommendation: when `data-view` is `notifications`, skip the bell GET; the `seen` response already carries `bell-oob`.

### The sign-in render never computes the bell - Severity: Nit
- Affected scope: §3.7 `newView`.
- Finding and rationale: `handleLogin` sets `v.SignedIn = true` after `newView` (`handlers_bo.go:102-103`), so `Unread` stays 0 in the sign-in response. The bell is right only once the SSE stream opens and fetches it.
- Recommendation: say that this is intended, as it is for the needs chip, or compute `Unread` after sign-in.

### §7 cites D-088 for "no body"; the data model says it, D-088 does not - Severity: Nit
- Affected scope: §7, first bullet.
- Finding and rationale: D-088 (`decision-log.html:1861-1888`) says the contact registry is never in an event. It says nothing about a body. "never the body" is in `artifacts/v1/gaos-arcadedb-model.html:1430`.
- Recommendation: cite the data-model row.

---

**Sections that hold up** (each checked against the code):
- **Brain Town:** the tap admits only three event types and never reads the event text (`braintown.go:309-313`, `43-44`).
- **Event kind:** `needsNotice` (`questions.go:100-103`) supports choosing `KindInfo`.
- **Fold:** the timeline case still applies log lines to a desk (`fold.go:439-468`), so a notice that carries a desk's pending log lines loses nothing.
- **Append sites:** the only three are `store_mem.go:532`, `conversation.go:747` and `store_arcade.go:2137`, and nothing else reassigns `s.events`.
- **Gate:** `auth.go:516-524` and `643-660` support the claims about the gate and the cross-origin check.
- **SSE:** the `sseName` seam and the `live.js` anchors are correct, and no test pins the set of SSE event names.
- **File count:** the arithmetic gives 34, as stated.
- **Page-route test:** the count change from 14 to 15 matches `urls_test.go:233`.
- **Nil notifier:** the `n.st == nil` guard keeps `notify_test.go:90` passing.
- **Notifier fan-in:** every WhatsApp send goes through the three entry points (`notify.go:95,260,313`).

Counts: B=1 M=6 N=6

---

## Author's triage (round 2)

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| D-127, v0.85.0, TC-1049–TC-1056 and every register count are already taken on main | Blocker | PROPOSE FIX | rebased on `e5a0015`; D-128, v0.86.0, TC-1057…TC-1071, counts 1 047 → 1 062, 899 → 914, 126 → 127; anchors re-checked |
| Raising before the send makes WhatsApp wait on ArcadeDB | Major | PROPOSE FIX | §3.2: a non-blocking queue and one worker with a 10 s timeout; TC-1066 |
| The daily cap can silence real notices, drops cannot be seen | Major | PROPOSE FIX | §3.4: cap per (product, kind), one visible cap notice, dropped totals on the page, eviction and order stated |
| A mark from an older stream counts as no mark — stops being true | Major | PROPOSE FIX | §3.8: `<epoch>.<seq>`, epoch = first event's At-Seq |
| The irreversible risk is missing from §9 | Major | PROPOSE FIX | §9 states it; the operator accepts it in D-128 |
| The new audience rule lives only in a decision's prose | Major | PROPOSE FIX | BR-68 amendment note (change 28); an enforcing test is declined in the text — notice kinds are free strings at the call sites |
| §6 cannot be run as written | Major | PROPOSE FIX | phases re-cut; tests added per phase; `-v` counts |
| The 300-rune cap gives 301 runes | Nit | PROPOSE FIX | `max(0, 299 - runes(suffix))` |
| Removing URLs throws away the most useful link | Nit | PROPOSE FIX | §3.3 step 2 sets Ref from the first PR URL; trailing punctuation trimmed |
| The trigger-filter "precedent" is a different form | Nit | PROPOSE FIX | §3.8 says the form is new and how htmx cleans listeners |
| The bell refresh and the seen POST race | Nit | PROPOSE FIX | §3.9 skips the bell GET on the page |
| The sign-in render never computes the bell | Nit | PROPOSE FIX | §3.7 states it, as for the needs chip |
| §7 cites D-088 for "no body" | Nit | PROPOSE FIX | cites the data-model row |
