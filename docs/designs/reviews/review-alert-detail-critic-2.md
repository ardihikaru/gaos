<!-- Round 2, 2026-12-04. Lens: critic. Target: docs/designs/review-alert-detail.md (rev 2). Verbatim reviewer output. -->

# Design review: review-alert-detail.md (rev 2), goldfish lens

**Document:** `docs/designs/review-alert-detail.md`

## The strongest case against the design

The safety case for sending agent-written text to a phone stands on three claims:

1. The findings reach one trusted number.
2. Their links are disabled.
3. The text was screened twice.

None of the three holds as written. The code allows the default recipient to be a WhatsApp group, including the pinned group. The caveat line says "links disabled" while bare domains and phone numbers stay live. The second screen runs on text the sanitiser has already changed, which hides two detector classes from it. Separately, D-130 contradicts D-101 (3) without amending it.

The rest is sound. Most line citations check out (`prreview.go:381/482-497/485/503/512`, `notify.go:234-283`, `wa.go:98-102/306-313/326-339/416-431`, `contacts.go:73-74/138/153-172/277-292/307/341/391`, `handlers_bo.go:449/1141`, `main.go:596/809`). The reasoning that the alert fires once per card is correct. Making `review:high` a retired kind keeps the `*` contact valid in the book (`notify.go:196` drops any contact that fails `ValidContact`), which is easy to miss and the design gets right.

### Findings can go to a WhatsApp group, including the pinned group - Severity: Major
- Affected scope: §3.4 step 3 ("The destination is used as stored"), §3.3 step 3, §7 ("Only the default recipient gets it", "Findings never go to the group")
- Finding and rationale: `ValidContact` accepts a group id (`…@g.us`) as the `*` destination. It refuses only `tracker` (`contacts.go:167-172`), and the error text even advises "give it a number or a group id" (`contacts.go:171`). The page invites the same (`backoffice.html:1956`). So the default recipient can be a group of any size and membership, and nothing stops it being the pinned group itself. In that case the findings land in exactly the place the operator decided should get "headline and links only, no findings" (§1 table). Three parts of the document already depend on this:
  - The operator answered "Which **number**?"
  - §3.3 step 3 concedes that "a destination group" can receive the alert.
  - §7 still argues the risk is bounded because one person receives it.
- Recommendation: Send findings only when `c.Destination` is a number or `@s.whatsapp.net` jid. For an `@g.us` destination, and always when it equals `n.wa.group()`, send the headline-only text with its own log line. Add a case (e) to TC-1078. Correct §7.

### D-130 contradicts D-101 (3) and does not amend it; the D-109 reference is wrong - Severity: Major
- Affected scope: §3.9, list of amended decisions
- Finding and rationale:
  - D-101 (3) says: "A high or critical review keeps its kind `review:<severity>`, so a contact's severity opt-in still reaches it" (`decision-log.html:2147`; also restated in the comment at `prreview.go:483-484`). D-130 removes exactly that: the author's contact gets nothing and the `review:high` box is retired. §3.9 lists D-109, D-110 and D-128 as amended, but not D-101.
  - §3.9 also says D-130 amends "D-109 (1) and (2)". D-109 (1) is the `GAOS_PUBLIC_URL` rule (`decision-log.html:2195`), which this change does not touch.
  - The quote "the findings stay on the card, and no code is pasted into a chat" is attributed to D-109. It comes from `notify.go:11-13` and `pr-agents.html:313`, not from D-109's text.
- Recommendation: Add "Amends D-101 (3)" with the new wording. Change "D-109 (1) and (2)" to "D-109 (2)". Attribute the quote to the pages that actually carry it. Add `prreview.go:483-484` to the list of comment edits.

### The BR-68 amendment text is left undrafted - Severity: Major
- Affected scope: §3.9 ("gets the note 'Amended by D-130: …'")
- Finding and rationale: BR-68 is the product's notification invariant (`brd.html:1313`). D-130 breaks it in three ways:
  - It breaks "one line of text".
  - It breaks routing to "that person's contact".
  - Its D-128 amendment says "a line never holds anything only its recipient may see".

  The design leaves the replacement rule as "…". Two engineers would write different business rules, which `docs/designs/README.md` rule 6 forbids. The same goes for the "example message with an invented product" promised for `pr-agents.html`.
- Recommendation: Draft the exact BR-68 note and the D-130 decision text in the design. The note should cover the recipient, the severities, the sanitising, the headline-only fallbacks, and the exception to D-128's "nothing only its recipient may see". Include the example message.

### "(links disabled)" is false for the most common phishing form - Severity: Major
- Affected scope: §3.3 step 2, the caveat line in §3.3, §7 "Integrity and phishing"
- Finding and rationale:
  - Only `scheme://` and `www.` tokens are defanged. WhatsApp linkifies bare `evil-login.com/reset`, `wa.me/…` and phone numbers. Phone numbers are not mentioned anywhere.
  - The fixed caveat then tells the recipient that the links are disabled. That raises trust in exactly the residual the design accepts, and it puts clickable links outside the three link lines BR-68 allows.
  - The reason given for not matching dotted words ("would mangle every `file.go:12`") overstates the cost: `file[.]go:12` is still perfectly readable.
- Recommendation: Choose one of these:
  - (a) Defang `.` in every token shaped like `label.label` (optionally sparing tokens followed by `:<digits>`), and break long digit runs that look like phone numbers.
  - (b) Reword the caveat to "links may still be live; do not open them". In that case, list phone numbers among the residual risks in §7.

  Add the bare-domain and phone-number cases to TC-1074.

### The re-screen runs on sanitised text and misses detectors that the raw text would trip - Severity: Major
- Affected scope: §3.4 step 5 "Re-screen", §7 ("passed the egress detectors twice")
- Finding and rationale: `screenBody(text)` runs after `alertSafeText`, which turns `@` into `＠`, `://` into `[:]//` and `.` into `[.]`.
  - `basic-auth-url` requires a literal `://…:…@` (`egress.go:373`), so a credential URL no longer matches after sanitising.
  - The `jwt` detector (`egress.go:350`) depends on dots that a URL defang rewrites.
  - The design says this step "guards future callers and the sanitiser's output", but it is weaker than the raw screen at `prreview.go:406`. A future caller that skips the raw screen would be protected only by the weaker one. Calling this "twice" overstates the protection.
- Recommendation: Screen the raw `reviewAlertFindings` entries (before sanitising) and the composed text, and fall back to headline-only if either fires. Add a TC-1078 case with a `https://u:pass@host` finding.

### fitAlert's budget arithmetic does not close - Severity: Major
- Affected scope: §3.4 "fitAlert" steps 1-4, TC-1075
- Finding and rationale: Two errors push the output over budget:
  - Step 1 reserves 43 runes (42 + `\n`), but step 4 appends `\n> … and <k> more…`, which is 45 runes because of the `> ` prefix.
  - Step 3's `clipEllipsis(entry, budget-43)` returns `clip(...)+"…"`, which is n+1 runes (`handlers_bo.go:449-454`, `seq.go:107-113`).

  Together the output can exceed the budget by 3 runes, so TC-1075's "result ≤ budget" would fail as specified. Smaller problems:
  - "99" assumes k < 100, but a 6000-byte body can hold more short items.
  - k = 1 produces "1 more findings".
  - The caveat line is 74 runes with its newline, not 79.

  Real truncation is unlikely today, because `trimLines` does not count `\n` (`wa.go:428`). But the claim "trimLines never cuts a finding" rests on arithmetic that is wrong.
- Recommendation: Reserve `runes("\n> … and 999 more findings on the pull request")`. Clip with `budget-reserve-1`. Use singular and plural wording. State the exact head size, or drop the estimate.

### §3.4 and §3.6 disagree on where the quiet and bell-only checks live - Severity: Nit
- Affected scope: §3.4 step 2 versus §3.6 "The callers keep…" and the `NotifyReviewAlert` bullet
- Finding and rationale: §3.4 says these checks "run in the shared helper (step 6)". §3.6 says `sendCard` only sends, logs and records, and that the callers keep the checks. Behaviour is the same for the review kinds, but the refactor's contract is ambiguous.
- Recommendation: Keep §3.6's version and fix §3.4 step 2.

### The threat and volume model overstates who can trigger an alert and omits the caps that bound it - Severity: Nit
- Affected scope: §3.3 opening ("a stranger can reliably cause an alert"), §7 "Volume"
- Finding and rationale: A stranger's pull request plans nothing by default: `prepare` refuses it as `stranger` and `fork` (`prflow.go:1011-1014`, D-088 "a stranger's pull request opens nothing"). Reviewer runs are also bounded by the daily autorun cap (BR-56). The realistic source of hostile text is a collaborator, or third-party content inside the diff.
- Recommendation: Restate the threat in those terms and cite the existing bounds. This makes "no new rate cap" a reasoned decision rather than a bare acceptance.

### Comments, test names and register text that become false are not in the change list - Severity: Nit
- Affected scope: §3.8, §4 "Unchanged"
- Finding and rationale: Each of these will be false after D-130:
  - `contacts.go:45-47`: `NotifyOn` lists `review:high`.
  - `contacts.go:339-341`: the default recipient gets "never a person's own line".
  - `prreview.go:483-484`: the comment citing D-101.
  - `TestTheDefaultRecipientTakesOnlyPersonlessLines` (`notify_links_test.go:215`): the name, and its register row.
- Recommendation: Add each of these to §3.8 and §4.

### The reviewer's Blueprint instruction states the finding format differently from the new contract - Severity: Nit
- Affected scope: §3.1
- Finding and rationale: The seed reviewer agent says "Every finding carries a severity (`low`, `medium`, `high`, `critical`)" (`deploy/seed/example/product.json:135`). It says nothing about parentheses or numbering, and leaves out `none`. The packet would then carry two format instructions that do not agree.
- Recommendation: Either update the seed text in step with §3.1, or state that the contract takes precedence and that the fallback covers the gap.

### The "readable in GAOS" justification does not survive a prune - Severity: Nit
- Affected scope: §3.9, the D-130 paragraph on the conversation
- Finding and rationale: After an operator prunes a finished card's conversation (BR-41, D-082, `brd.html:1302`), the reply is emptied. From then on the findings exist only on the forge and on the phone.
- Recommendation: Say this in the D-130 text, as part of amending D-128 (5).

### The heading promises a paragraph and delivers a list - Severity: Nit
- Affected scope: §2 "What changes, in one paragraph"
- Finding and rationale: The section is an eight-item bullet list.
- Recommendation: Rename it to "What changes".

Counts: B=0 M=6 N=6
