<!-- Round 1, 2026-12-04. Lens: security. Target: docs/designs/review-alert-detail.md (rev 1). Verbatim reviewer output. -->

# Security review: review-alert-detail (D-130, rev 1)

## Paraphrase

### What this proposes

When the PR reviewer posts a review of severity `high` or `critical`, the one-line WhatsApp notice to the PR author, tracker number or group is replaced by a single detailed message. That message goes to the product's default recipient (the reserved `*` contact), and the contact's `NotifyOn` opt-in is ignored. If there is no usable `*` contact, it goes to the pinned group. The message has the existing headline and card id, the PR and card links, a `Findings:` line, and then the findings. A new best-effort parser, `reviewAlertFindings`, takes the findings from the review body. It keeps items tagged `(high)` or `(critical)`. If no item carries a tag, it falls back to the whole body. Everything is clipped to a budget derived from a new 3500-character cap, `waMaxAlertText`, that applies to this message only. The bell still gets only the headline. Medium, low and held reviews are unchanged. Registers, version and tests are updated.

### How the existing system works, per this document

`prReviewer.afterRun` posts the agent's review to the forge. It runs `screenBody` first, and if the egress detectors fire it holds the review and sends a bodiless line. It then labels the card by severity. For `high` and above, it sets `LabelPRReviewNeedsManual` and sends one line through `notifier.Notify`. `route` sends that line to the author's contact if it opts in, otherwise the author's tracker number, otherwise the group. D-109 and BR-68 keep every WhatsApp notice to one text line plus at most three link lines, with no findings and no code in chat. The `*` contact receives only lines that have no person behind them (D-110). Only an auto-fix admin may change contacts. The gateway is GoWA. `Send` trims the text line by line to 1000 runes.

## Trust boundaries this design touches

| From | To | Authenticates | Authorises | Validates | If the far side fails |
|---|---|---|---|---|---|
| A stranger's PR (title, description, diff) | The reviewer agent, then `rv.Body` | Nothing. It is untrusted data (`prreview.go:147-150`) | — | The agent contract; `screenBody` only for secrets (`prreview.go:156-171`) | A body that fails to parse resolves the card as failed |
| Dashboard | GoWA gateway | Basic auth from a 0600 file (`wa.go:140-149`) | The gateway | `trimLines` strips only control characters (`wa.go:416-431`, `braintown_consumer.go:765-779`) | Recorded as `failed`, with no retry or outbox |
| GoWA / WhatsApp | The `*` recipient or the pinned group | WhatsApp | The `*` destination chosen by an admin (`handlers_bo.go:1141`); the group JID is pinned by the deployer (`wa.go:150-158`) | `normalizeDestination` (`contacts.go:190-212`) | — |
| Operator browser | Contacts page | A signed cookie, verified (`auth.go:380-396`) | `autoFixAdmin` (`handlers_bo.go:1141`, `:1174`) | `ValidContact` (`contacts.go:152-177`) | — |

On the identity question: my rubric says `signedIn()` checks nothing. In this tree that is out of date. `sessionFrom` verifies the cookie (`auth.go:391-394`), and a contact write is limited to auto-fix admins. So the design's claim in §7 that only an auto-fix admin can change the default recipient does hold in this code.

## Findings

### SEC-1 Text from an untrusted PR reaches the operator's phone from the trusted GAOS sender, with live links, and an injection attempt reliably triggers it - Severity: High
- Component: `NotifyDesignated` / `reviewAlertFindings` (design §3.1, §3.2 step 4)
- Evidence: design `review-alert-detail.md:62-65`, `:128-142`. The contract makes any injection attempt a high finding: `dashboard/prreview.go:147-150`. `trimLines` neutralises only control characters: `dashboard/wa.go:414-431`, `dashboard/braintown_consumer.go:765-779`. BR-68 allows "at most three link lines", all of them GAOS-built (`pustaka/docs/product/brd.html:1313`). The precedent for neutralising outbound text is BR-71 (`pustaka/docs/product/brd.html:1316`).
- Attack path: anyone who can open a pull request on a reviewed repository writes a title, description or diff meant to steer the reviewer. By contract, the reviewer has to report that steering as a `high` finding, and a finding usually describes or quotes what it found. Under this design, that text goes straight to the admin-chosen number (by default the operator's personal phone) from the GAOS sender the operator trusts. It arrives under a real GAOS headline and real card links. Free text after `Findings:` can carry clickable URLs that GAOS did not build, WhatsApp formatting, `@` mentions (which ping people when the destination is a group), and lines that imitate a GAOS headline or instruction. Today all of this stays on the PR and the card (D-109). The design names neither the injection-to-high coupling nor the link rule in BR-68, and its §7 residual risk covers only private code.
- Remediation: Treat `detail` as untrusted output in §3.1 and §3.2, and state it.
  1. Defang every URL in the findings so WhatsApp does not make it clickable (for example, remove the scheme or break the host). The only live links are the ones `cardLines` builds.
  2. Neutralise `@`-mentions and WhatsApp formatting characters.
  3. Prefix every findings line with a fixed quote marker, so no line can pass as a GAOS headline.
  4. Make `Findings:` a fixed caveat line saying the text below was written by the reviewer from an untrusted pull request.
  5. Amend BR-68 so it says plainly that the link-line limit still holds.
  6. Add negative tests: a finding with a URL, one with an `@`-mention, and one with a fake headline line.
- Effort: small

### SEC-2 With no `*` contact, the detailed findings go to the whole pinned group - Severity: Medium
- Component: `NotifyDesignated` destination fallback (design §3.2 step 3, §7 second bullet)
- Evidence: design `review-alert-detail.md:126-127`, `:270-271`. The group is the deployer-pinned JID: `dashboard/wa.go:41-42`, `:150-158`, `:336-338`.
- Attack path: no attacker is needed. On any product without a `*` contact, every high or critical review's findings, possibly quoting private code, are sent to every member of the pinned group. Today that group gets only a bodiless line, and only when the author has no contact. The operator's recorded choice (design `:48-54`) was that the alert "must land somewhere". It was not a choice to send the detail to a group. I rated this Medium rather than High because the group is pinned by the deployer and cannot be edited from the back office.
- Remediation: On the group fallback, send today's bodiless headline and links, and log that the detail was withheld because there is no default recipient. If the operator really wants the detail in the group, record that explicitly in D-130 as a separate decision, and add a test that asserts what the group receives.
- Effort: quick-win

### SEC-3 Existing `*` contacts silently start receiving private findings, including product-agnostic and group-id `*` contacts - Severity: Medium
- Component: the D-110 consent model (design §1, §3.2 step 3, §3.5)
- Evidence: design `review-alert-detail.md:43-46`, `:51-52`, `:123`. The `*` contact's scope is "lines that have no person behind them" (`dashboard/contacts.go:339-341`). A `*` destination may be any group id (`dashboard/contacts.go:195-199`). `Find` falls back to a contact with an empty `ProductID` that applies to every product (`dashboard/contacts.go:277-292`).
- Attack path: an admin who set up a `*` contact under D-110 accepted QA-defect lines, and may have pointed it at a broad group id, or set it once with no product so it applies everywhere. After D-130, that same destination receives detailed findings for every product it covers, and its `NotifyOn` opt-out is ignored by design. Nothing on the Contacts page shows that the scope has widened, apart from help text on the `review:high` row (§3.5). The design says the reference instance holds the operator's number, but nothing checks that this is true on other instances.
- Remediation:
  1. On the Contacts page, show on each `*` row that it receives detailed high and critical review alerts, and flag rows that are product-agnostic or point at a group id.
  2. Decide in D-130 whether a product-agnostic `*` contact qualifies. The safer choice is to require the product's own `*` contact, and to treat a missing one as the bodiless group fallback described in SEC-2.
  3. Add the upgrade note to the release.
- Effort: small

### SEC-4 "The result never contains a credential" overstates a pattern detector, and the generic entry point does not screen its own input - Severity: Medium
- Component: design §3.1 last paragraph; the `NotifyDesignated` signature
- Evidence: design `review-alert-detail.md:100-102`, `:106`. `screenBody` is a regex match, not a guarantee: `dashboard/prreview.go:156-171`. The D-109 rationale for keeping findings out of chat is at `dashboard/notify.go:11-13`.
- Attack path: if a credential pattern gets past the detectors, the miss now copies the secret into a third place: the GoWA host, WhatsApp, and the recipient's device or group history. Before this change it stayed on the forge and the card. D-109's no-findings-in-chat rule was the defence in depth against exactly that kind of miss, and this design removes it for the riskiest severities. Separately, `NotifyDesignated(…, detail string)` is a general method on the notifier. Any later caller can pass it text that was never screened, and it will send that text with the 3500-character cap.
- Remediation:
  1. Reword §3.1 to "the detectors did not fire on the body".
  2. In `NotifyDesignated`, run `screenBody` again on the final composed text and fall back to the bodiless headline if it fires. This is cheap and does not depend on the caller.
  3. Make the entry point review-specific in name and documentation (for example, an unexported `notifyReviewAlert`).
  4. Add a test: a detail that trips a detector is sent headline-only.
- Effort: quick-win

### SEC-5 Detailed findings can go to a gateway the operator allowed over public cleartext HTTP - Severity: Medium
- Component: `dashboard/wa.go` transport, interacting with §3.3
- Evidence: `dashboard/wa.go:98-102` (`GAOS_WA_ALLOW_HTTP=any` allows http to a public address), `dashboard/wa.go:255-256`, `dashboard/wa.go:207-208`; design `review-alert-detail.md:148-163`.
- Attack path: on an instance configured with `GAOS_WA_ALLOW_HTTP=any`, the payload today is one bodiless line. This design makes it up to 3500 characters of findings that may come from a private repository. Anyone on the network path can read them. The design does not mention transport at all.
- Remediation: Send the detail only when `!cfg.clearText`, or at minimum when `!cfg.publicHTTP`. Otherwise send the bodiless line and log why. State this rule in §3.2 and add a test for it.
- Effort: quick-win

### SEC-6 The whole-body fallback sends more than the stated scope - Severity: Low
- Component: `reviewAlertFindings` fallback (design §3.1 step 5)
- Evidence: design `review-alert-detail.md:10-13` (Success: only findings tagged high or critical), `:90-93` (untagged gives the whole stripped body, preamble included).
- Attack path: no attacker. If the agent leaves out the tags, or writes `[high]`, the recipient gets every finding, including medium and low ones and the preamble. That is more private review text in chat than the Success statement promises. A body crafted to drop the tags also gets the whole thing through (see SEC-1).
- Remediation: State in the Success line and §7 that the fallback sends the whole body. Alternatively, in the fallback, send only the lines that carry a `file:line` anchor. Add a test that pins down what the fallback contains.
- Effort: quick-win

### SEC-7 A stranger can steer long alerts to a personal number, with no rate cap - Severity: Low
- Component: alert volume (design §3.4 "When this fires", §6 non-goals)
- Evidence: one alert per card (`dashboard/prreview.go:391`, `:511-513`); a 429 is WhatsApp's anti-spam lockout (`dashboard/wa.go:323-325`); design `review-alert-detail.md:192-196`, `:260-261`.
- Attack path: each PR a stranger opens with injection text yields a high review (SEC-1), and so one up-to-3500-character message to the default recipient. Many PRs mean many long messages to one personal number, which can get the GAOS sender locked out by WhatsApp and silence every other notice. This is partly true today, but the target and the length are new.
- Remediation: Add a per-product cap on detailed alerts per hour. Above the cap, send the bodiless line. Alternatively, list this explicitly in §7 as an accepted risk.
- Effort: small

### SEC-8 The test plan has no security negatives, and one row cannot be built - Severity: Low
- Component: §4 tests
- Evidence: design `review-alert-detail.md:222-239`. `ValidContact` rejects a `*` contact whose destination is `tracker` (`dashboard/contacts.go:170-172`), and `contactBook` drops invalid contacts (`dashboard/notify.go:192-199`). So the `tracker` case in `TestAHighReviewAlertWithNoDefaultRecipientGoesToTheGroup` (design `:227`) cannot be set up through the book.
- Attack path: without tests, the mitigations for SEC-1, SEC-2, SEC-4 and SEC-5 can regress unnoticed.
- Remediation: Add tests for:
  - URL defanging, mention and format neutralisation, and resistance to a fake headline (SEC-1);
  - what the group fallback sends (SEC-2);
  - the re-screen of the composed text (SEC-4);
  - the cleartext gate (SEC-5).

  Replace the unreachable `tracker` case with a stored destination that is now invalid, or with an empty `*` destination. Update the TC-row counts to match.
- Effort: small

Counts: Critical=0 High=1 Medium=4 Low=3
