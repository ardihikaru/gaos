<!-- Round 1, 2026-12-04. Lens: zoom-out. Target: docs/designs/review-alert-detail.md (rev 1). Verbatim reviewer output. -->

# Zoom-out review: `docs/designs/review-alert-detail.md` (rev 1)

**What the design does.** Today a `high` or `critical` PR review sends one line, without the findings, to the PR author's contact. This design replaces that line with one WhatsApp message to the product's default recipient (`*`), or to the group if there is none, and the message carries the high and critical findings. It does this through a new notifier entry point, a parser for the review body and a longer length cap for this one message.

The root problem is stated well. The operator's three answers are recorded, and the rejected "special-case `route`" option is fairly stated. Most code anchors check out against the source: `prreview.go:27`, `:29`, `:283`, `:381`, `:482-487`; `notify.go:206`, `:234`, `:245-250`, `:260`; `contacts.go:138`, `:307`, `:332`, `:341`; `wa.go:49`, `:416`; `bell_notify.go:77-97`; `main.go:596`. The test-plan arithmetic is right: 7 new tests, and the next free id is TC-1073 (`qa-test-plan.html:1154` ends at TC-1072). The findings below are about what the design builds that it does not need, and the few places where its own premises do not hold.

---

### The parser rests on a contract clause that does not exist - Severity: Major
- Affected scope: §3.1 step 5 ("The contract asks for a tag"), §5 third alternative, §6 first non-goal
- Simplicity rationale: The contract text at `dashboard/prreview.go:140-142` asks for exactly two things per finding: "every finding with a file:line and a Reason: clause". It never asks for a severity on each finding. The `(medium)` appears only inside the example at `prreview.go:130`. Yet the whole of §3.1 (the item splitter, the tag regex, the three fallback branches) exists to recover a per-finding severity the agent was never told to write. Building a best-effort parser on top of an implicit convention is the expensive way round. §5 rejects "parse into a struct" because it "would change the agent's contract", but it never considers the much smaller option: add one phrase to the line at `prreview.go:142`, for example "every finding with a file:line, its severity in parentheses, and a Reason: clause". That is a one-line prompt edit. It changes no wire format, no event and no post. The §6 non-goal "No change to the review contract" is what rules it out, and that non-goal is not argued.
- Recommendation: Correct the premise in step 5. Either add the one-phrase contract clarification and drop the non-goal, or keep the non-goal and state plainly that the tag is a convention the example implies. In that case the parser's hit rate is an assumption, and it should be labelled as one.

### The "tagged, but nothing high" branch sends a critical alert with no findings - Severity: Major
- Affected scope: §3.1 step 5, second half; §4 `TestReviewAlertFindings` ("tagged-but-none-high → the fixed line")
- Simplicity rationale: Step 5 gives two reasons for the fallback: "a critical review must never arrive empty", and "nothing is lost; the message is only longer" (§7). Then, in the same step, it adds a third branch that sends only `(the findings are on the pull request)`. That branch fires exactly when the agent's overall severity and its per-item tags disagree, which is the case where a person most needs the text. It breaks the operator's second request ("so the recipient can judge them without opening GAOS"). It also adds a special case, a fixed string and a test row that the plain fallback would make unnecessary.
- Recommendation: Merge the two cases. If no item ranks `high` or worse, for whatever reason, send the whole stripped body, clipped. That gives one fallback rule instead of two and one fewer table row.

### A fourth copy of the bell, gate, send and record sequence - Severity: Major
- Affected scope: §3.2 steps 1, 2, 5 and 6
- Simplicity rationale: The sequence "raise the bell, check `nil`/`covers`, check quiet and bell-only, `Send`, `logf`, `RecordNotification`" already exists three times: `Notify` (`notify.go:260-283`), `notifyTo` (`notify.go:88-113`) and `NotifyPR` (`notify.go:290-352`). D-129's bell-only check had to be pasted into all three. `notifyTo` already does nearly all of what §3.2 needs ("sends one line about a card to a destination chosen by the caller", `notify.go:86-87`). It lacks only a detail that skips the bell and a cap. `NotifyDesignated` as specified becomes a fourth copy, and the next gate added (rate limit, quiet hours, a new kind class) has to be found in four places.
- Recommendation: Extract the body of `notifyTo` into one private sender that takes `(t, kind, headline, detail, dest, alias, max)`. `notifyTo` calls it with an empty detail and `waMaxText`. The new entry point keeps only the destination lookup and calls the same sender. The net new code is the destination lookup plus a parameter.

### The default-recipient lookup is reinvented, and its `destFor` detour cannot run - Severity: Nit
- Affected scope: §3.2 step 3; §4 `TestAHighReviewAlertWithNoDefaultRecipientGoesToTheGroup` ("or one with destination `tracker`")
- Simplicity rationale: `route`'s personless branch already finds `*` and returns `c.Destination` and `c.Alias()` (`notify.go:246-249`). The only difference here is that it skips `notifyOnWants`. The design adds a `destFor(ctx, product, "", c.Destination)` call to handle a `*` contact whose destination is `tracker` or invalid, but such a contact cannot exist:
  - `ValidContact` refuses `*` with `tracker` (`contacts.go:170-172`) and refuses an invalid destination (`contacts.go:167`).
  - `contactBook` loads every contact through `book.Add`, which re-validates and drops failures (`notify.go:196`, `contacts.go:226`).
  - `UpsertContact` refuses both cases at write time (`contacts.go:369`).

  So the "tracker" half of that test row cannot be set up through the store.
- Recommendation: Move the existing `*` lookup into a small helper with an "ignore opt-in" flag and use it from both `route` and the new path. Drop the `destFor` call and the tracker half of the test row.

### Item-level clipping duplicates `trimLines` and an existing helper; the section drops to pseudocode - Severity: Nit
- Affected scope: §3.1 step 6; §3.3 last bullet
- Simplicity rationale: Step 6 hand-specifies the joining, the `… and <k> more` line, and clipping to `budget-1` runes plus `…`. That last operation already exists as `clipEllipsis(s, n)` (`dashboard/handlers_bo.go:449`, used by the bell at `bell_notify.go:95`). The gateway's `trimLines` already cuts line by line from the end (`wa.go:416-431`), which is why the links survive. The regexes, rune arithmetic and ordering of operations sit at a lower altitude than the rest of the document.
- Recommendation: Name `clipEllipsis` for the over-long case. State the behaviour once at interface level ("whole items in body order until the budget, then one '…and k more' line"). Leave the regexes to the implementation and its table test.

### `NotifyDesignated` is generic in name and review-specific inside - Severity: Nit
- Affected scope: §3.2 signature; §3.4 ("`NotifyDesignated` calls `reviewAlertFindings(detail, budget)` itself")
- Simplicity rationale: The entry point takes a generic `kind, headline, detail` but always runs the review-body parser on `detail`. A future caller with a non-review detail would get its text mangled. The generality is in the name only, which is a mild YAGNI.
- Recommendation: Name it for what it does (for example `NotifyReviewAlert(ctx, t, severity, body)`), or pass the detail already shaped and expose the budget as a computed value. The first option is simpler.

### The `review:high` box on the Contacts page becomes inert - Severity: Nit
- Affected scope: §3.5
- Simplicity rationale: After this change, no person's contact is ever consulted for `review:high` or `review:critical`, and the `*` contact's opt-in is ignored. So ticking `review:high` (`contacts.go:74`) has no effect for anyone. New help text on a box that does nothing still leaves a dead control. The codebase already has the pattern for this: a kind that is accepted but inert and not offered on the page (`contacts.go:114-118`, `:153-155`, D-129).
- Recommendation: Remove `review:high` from `notifyKindDocs` and accept it as inert, the way D-129 handles bell-only kinds. Or say explicitly why a no-op box is kept.

### The test-plan rows do not match the existing tests - Severity: Nit
- Affected scope: §4 table and the "Unchanged" paragraph
- Simplicity rationale:
  - `TestAHighFindingIsPostedAndHandedToAPerson` (`prreview_test.go:126-134`) sets no `notify` hook and checks no notification. "The notification it checks moves from `notify` to `alert`" describes an edit that does not exist. It passes unchanged, so the "2 edited rows" should be 1, unless an assertion is added on purpose.
  - `TestAReviewFindingReachesThePullRequestAuthorsContact` is described as "(medium)", but it sends `review:high` (`notify_test.go:47`). After this change it tests a route that production no longer uses for that kind. It should switch to `review:medium` and be counted as an edit.
  - `notifyFixture` reads only the first 1024 bytes of the request in a single `Read` (`notify_test.go:28-30`). `TestTheLinksSurviveALongAlert` cannot check "≤ 3500 runes" through it.
- Recommendation: Correct the three descriptions and recompute the edited-row count. Note that the long-alert test needs a fixture that reads the whole body.

### The size arithmetic and two anchors are off - Severity: Nit
- Affected scope: §3.3 third bullet; §3.4 "When this fires"
- Simplicity rationale:
  - "About ten findings" does not follow from the design's own numbers. The header is roughly 190 runes (headline about 80, two URLs about 50 each, `Findings:`). (3500 − 190) / 150 ≈ 22 items. The derivation should be written down.
  - The "6000-character cap" is a byte cap: `len(r.Body) > prReviewMaxBody` (`prreview.go:86`).
  - The sweep's skip on `LabelPRReviewNeedsManual` is at `prreview.go:512`, not `:516`.
  - §3.6 "wherever v0.87.0 was bumped in commit `2c10751`" leaves the file list unwritten, against README rule 3.
- Recommendation: Write out the size arithmetic, say "bytes", fix the line anchor, and list the version-bump files.

---

Sections that hold up:
- **§1 problem statement and operator decisions:** accurate.
- **§3.4 wiring and once-per-card reasoning:** correct, and `notifyIf` has only the two callers the design names (`prreview.go:486`, `:497`).
- **§5 first, second and fourth alternatives:** fair.
- **§6 non-goals:** clear, apart from the contract one challenged above.
- **§3.6 registers:** BR-68's amendment form matches `brd.html:1313`.

Counts: B=0 M=3 N=6
