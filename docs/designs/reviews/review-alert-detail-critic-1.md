<!-- Round 1, 2026-12-04. Lens: critic. Target: docs/designs/review-alert-detail.md (rev 1). Verbatim reviewer output. -->

# Goldfish design review: `review-alert-detail.md` (rev 1)

Lens: hostile design critic, structural reviewer and style reviewer. I checked the design against `docs/rules/gaos-design-review.md`, `docs/designs/README.md`, BR-68, D-109, D-110 and D-128, and against the code under `dashboard/` and `pustaka/docs/`.

**What I confirmed (one line each):**
- `afterRun` at `prreview.go:381`, the high branch at `:482-487`, the second `notifyIf` at `:497`, the held path at `:406-412` and the ladder at `:27/29` are all where the design says.
- The resume sweep skips cards with `LabelPRReviewNeedsManual` (`prreview.go:512`; the design says `:516`, which is close enough).
- `route` is at `notify.go:234`, `Notify` at `:260`, `destFor` at `:206` and the header comment at `:9-17`.
- `notifyOnWants` is at `contacts.go:307`, `resolveDestination` at `:332`, `DefaultRecipient` at `:341` and `Alias()` returns `default` at `:142-144`.
- `waMaxText` is at `wa.go:49` and `trimLines` at `:416`.
- The `prReviewer` wiring is at `main.go:596`.
- TC-1072 is the highest test id (`qa-test-plan.html:1154`), so TC-1073 is the next free one. D-130 is unused.

---

### D-130 drops D-109's link allowlist without saying so, and the prompt-injection path that triggers it is unmitigated - Severity: Blocker
- Affected scope: §3.1, §3.6 (D-130 text), §7 first bullet
- Finding and rationale:
  - **D-109 is not fully amended.** D-109(2) (`decision-log.html:2195`) and BR-68 (`brd.html:1313`) allow at most three link lines, "each a GitHub pull-request URL or GAOS's card link, nothing else". The published page repeats this (`pr-agents.html:348-349`). The new message pastes up to roughly 3400 runes of review text, and any `https://…` in it becomes a clickable WhatsApp link. §3.6 writes D-130 as amending D-109 only so the alert can carry findings. The link rule is the part being broken, and it is never named.
  - **The text comes from an attacker-influenced agent.** The reviewer reads a stranger's pull request (`prreview.go:147-150`).
  - **The attacker controls the trigger.** The contract tells the agent that an injection attempt "is itself a finding (severity high)" (`prreview.go:150`). Anyone who can open a pull request can therefore reliably cause a high review. That review then sends text the attacker influenced (a URL, an urgent instruction, a quoted "fix" command) to the operator's personal number, from GAOS's own trusted notifier.
  - **§7 only considers confidentiality.** It says "the same text is already public on the pull request". On GitHub the attacker's text sits in the attacker's own thread. On WhatsApp it arrives as a GAOS alert. That is a new integrity and phishing channel.
  - **The text is not sanitised.** `screenBody` only looks for secrets. `trimField` (`braintown_consumer.go:765-779`) only drops runes below 0x20 and 0x7f, so bidi overrides and zero-width characters (Unicode `Cf`) pass through, and they can make a `file:line` or a URL display as something else. The bell, given the same text, strips URLs and `Cf` (`bell_notify.go:78-88`, `defects.go:275-287`). The design does not explain why the WhatsApp copy gets less sanitising than the bell copy.
  - **Two exposure widenings go unstated.** A `*` contact registered for all products (D-110, `ContactBook.Find` fallback at `contacts.go:288`) now receives finding text from every product's possibly private repositories. The no-`*` fallback sends that same detail to the whole pinned group. D-109's accepted residual covered repository names and URLs only.
  - **Volume is bounded only by the reviewer's daily dispatch cap** (BR-56, `GAOS_API_AUTORUN_DAILY`). The design does not state this bound.
- Recommendation:
  - Make D-130 explicitly amend D-109(2) and BR-68's "one line, three links, nothing else".
  - Decide what happens to URLs inside findings: either defang them (for example `hxxps://` or `example[.]com`) or remove them as the bell does.
  - Strip `Cf` and bidi runes from the detail.
  - Add an integrity and phishing risk to §7 with its mitigation, and state the cap that bounds volume.
  - Decide whether the group fallback and an all-products `*` contact should receive the headline only.
  - Run the security lens on this specific attack path.

### The tagged-but-none-high fallback sends no findings, which defeats requirement 2 - Severity: Major
- Affected scope: §3.1 steps 3 and 5
- Finding and rationale:
  - If at least one item is tagged and none ranks `high` or worse, a `critical` review sends only `(the findings are on the pull request)`. That is exactly what the operator asked to stop.
  - This case is likely, not rare. The operator's own word is "major". An agent that writes `(major)`, `(severe)`, `[high]` or `High:` on its worst item, and `(medium)` on another, matches the tag regex only on the medium item. The whole-body fallback does not fire, and the critical alert arrives with no findings.
  - Taking the **last** parenthesised severity in an item is fragile. In "…(critical). Reason: unlike the (low) path…" the tag reads as `low` and the item is dropped silently.
  - The regex is case-insensitive, but `prSeverityRank` compares exact lowercase strings (`prreview.go:29-36`). `(High)` ranks -1 unless the match is lowercased first, and the design does not say to do that.
  - A numbered sub-list inside one finding (for example "steps: 1. … 2. …") is split into untagged items, and they are dropped.
- Recommendation:
  - When the overall severity is `high` or worse and no item ranks `high` or worse, send the whole stripped body, clipped. Never send the placeholder line.
  - Take the first severity match before `Reason:` and lowercase it before ranking.
  - Add `(major)`, a mixed-case tag and a nested numbered list to the `TestReviewAlertFindings` table.

### "Always reach" is promised, but the gates the design keeps can silently prevent it - Severity: Major
- Affected scope: Success line, §1 "Destination … enforced", §3.2 step 2, §6 last bullet
- Finding and rationale:
  - The operator asked for the alert to "always reach" the designated number. `NotifyDesignated` keeps `n.wa.covers(t.DeskID)` (`wa.go:313-315`), so a product missing from `GAOS_WA_PRODUCTS` sends nothing.
  - `Send` refuses everything once `VerifyGroup` has disabled the notifier because the pinned group is missing (`wa.go:306-309`, `wa.go:333-335`). A direct send to a number then fails because of a group problem the alert does not depend on.
  - A 429 or 400 is never retried (`wa.go:323-325`), and §6 rules out any retry or outbox. Sending a 3500-character message to one number again and again also raises the chance of the anti-spam lockout that `wa.go:324` mentions.
  - None of these limits appears in the Success line or in §7. The success metric ("exactly one WhatsApp message goes…") is therefore not true in states the system can be in.
- Recommendation:
  - Reword the Success line and §1 to say "when the notifier covers the product and is enabled; a failed send is recorded and not retried".
  - List these cases in §7. Alternatively, decide that the default-recipient path bypasses the group-verification disable, and say so.

### The test fixture reads only the first 1024 bytes, so the new assertions cannot work as written - Severity: Major
- Affected scope: §4, `TestAHighReviewAlertCarriesItsFindingsToTheDefaultRecipient`, `TestTheLinksSurviveALongAlert`
- Finding and rationale:
  - `notifyFixture` captures each request with a single `r.Body.Read` into `make([]byte, 1024)` (`notify_test.go:28-30`). A long alert's JSON body is truncated.
  - In the first test, "not the medium item" will pass even if the medium item is sent, because it falls past byte 1024.
  - In the second test, "≤ 3500 runes" cannot be measured from a truncated body.
  - The JSON also escapes newlines and non-ASCII characters, so substring checks on raw bytes are fragile.
- Recommendation: state that these tests use a fixture that reads the whole body (`io.ReadAll`) and JSON-decodes `message`, and that the assertions are made on the decoded text.

### The change list leaves out the published page and the version files - Severity: Major
- Affected scope: §3.6
- Finding and rationale:
  - `pustaka/docs/integrations/pr-agents.html` documents the rule this design changes: "one line of text followed by at most three link lines … nothing else" (`:347-349`), "the pull request's author for a review" (`:376`), and the routing table (`:381-388`). The design does not list it, although a published docs page is a design trigger in the policy and README rule 3 requires every changed file to be named.
  - "Bumped wherever v0.87.0 was bumped in commit `2c10751`" is not anchored to any file. v0.87.0 currently appears in `README.md`, `pustaka/docs/changelog.html`, `pustaka/docs/assets/toc.js`, `pr-agents.html` and `task-tracker.html`. No changelog entry is specified.
- Recommendation: list each file with its edit, namely `pr-agents.html` §notification-lines and §notification-routing, the changelog entry, `README.md` and `toc.js`.

### §3.5 makes `review:high` inert and leaves `review:medium` wrongly described - Severity: Major
- Affected scope: §3.5
- Finding and rationale:
  - After this change, `review:high` controls nothing for any contact. It never routes to an author, and the `*` contact's opt-in is ignored. The design keeps it in the vocabulary as a checkbox with no effect and only rewrites its help text. It does not decide this outright.
  - The `review:medium` text, "found a medium problem or worse" (`contacts.go:73`), becomes false and is not changed.
  - An admin who unticks `review:high` on `*` expecting quiet will still be paged, and nothing on the page says so.
  - `TestNotifyOnWantsManualKindsExactly` (`notices_test.go:141-143`) still asserts that a medium contact "gets review:high". That is now true only of `notifyOnWants`, which no longer controls high reviews.
- Recommendation: decide explicitly between removing `review:high` from `notifyKindDocs` (inert and accepted, like the bell-only kinds at `contacts.go:153-156`) and keeping it with "has no effect" text. Rewrite the `review:medium` meaning to "medium only (high and critical go to the default recipient)".

### The `tracker` case for the default recipient cannot happen - Severity: Nit
- Affected scope: §3.2 step 3 third bullet; §4 `…WithNoDefaultRecipientGoesToTheGroup`
- Finding and rationale: `ValidContact` refuses `*` with destination `tracker` (`contacts.go:170-171`), and `contactBook` loads contacts through `Add`, which validates (`notify.go:196`). A `*` tracker contact therefore never reaches `NotifyDesignated`, and the test's "or one with destination `tracker`" case cannot be built through the store.
- Recommendation: drop the tracker reasoning and the test case, or replace it with a case that can occur (a `*` contact for another product only).

### The "… and k more" line is not reserved in the budget - Severity: Nit
- Affected scope: §3.1 step 6, §3.3 last bullet
- Finding and rationale: the replacement line is appended after the last item that fits, so it can push the text past `budget`. `trimLines` then clips the replacement line itself. The claim that "the trim … never cuts a finding" still holds, but the "k more" count can be cut off.
- Recommendation: reserve `len("… and NN more on the pull request")+1` runes before adding items.

### The Success line contradicts the truncation and the fallback - Severity: Nit
- Affected scope: Success line versus §3.1 steps 5-6
- Finding and rationale: "lists every finding … tagged `high` or `critical`" cannot be true once the budget drops items. The untagged fallback also sends medium and low findings.
- Recommendation: say "as many as fit in 3500 characters, then a count of the rest; the whole body when untagged".

### The parser's test is in another file than the parser - Severity: Nit
- Affected scope: §3.4 and §4 row 1
- Finding and rationale: `reviewAlertFindings` is defined in `prreview.go`, but its table test is put in `notify_test.go`.
- Recommendation: move the test to `prreview_test.go`.

### "The page's totals each go up by 7" is ambiguous - Severity: Nit
- Affected scope: §4 last paragraph
- Finding and rationale: the seven new rows are split between positive, mixed and negative kinds. If the QA page counts totals by kind, "each go up by 7" is wrong.
- Recommendation: give each total the plan carries with its arithmetic.

### An unanchored claim about the instance - Severity: Nit
- Affected scope: §1, "On the reference instance it already holds the operator's number."
- Finding and rationale: this has no `file:line`, and it describes a private instance (D-085/D-118).
- Recommendation: label it an assumption, or delete it.

### Indentation is lost in code-bearing findings - Severity: Nit
- Affected scope: §3.2 step 4
- Finding and rationale: `trimField` drops tabs and `TrimSpace`s each line (`braintown_consumer.go:769,778`), so any indented code quoted in a finding arrives flush left.
- Recommendation: state this as accepted, or say that findings are sent as prose only.

The alternatives (§5), non-goals (§6) and the double-send analysis for the crash between label and send (§3.4) are sound.

Counts: B=1 M=5 N=7
