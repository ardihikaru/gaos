# A high or critical review reaches the default recipient, findings included

**Status:** Approved (rev 3, after round 2; approved by the operator 2026-12-04)
**Decision:** D-130 (recorded with the implementation)
**Version:** v0.88.0
**Author:** the elephant (one session); reviewers: the five `gaos-goldfish-*` lenses. The security lens applies
because the change sends text an agent wrote from a pull request to a phone (`docs/rules/gaos-design-review.md`,
"The security criterion").

**Success.** This holds when three conditions are met: WhatsApp is on, the product is linked to the group
(`wa.go:313` `covers`), and the notifier has not disabled itself (`wa.go:306-309`). Under those conditions, posting a
pull-request review of severity `high` or `critical` attempts exactly one WhatsApp message:

- **The product's default recipient (`*`) is a single number.** The message goes there, whatever that contact's
  opt-in says. It carries the review's `high` and `critical` findings, defanged and quoted (§3.3), as many as fit in
  3500 characters, then a count of the rest. If no finding is tagged `high` or worse, it carries the whole review
  body, clipped instead.
- **Otherwise, today's headline and links, without findings.** This covers four cases:

  | Case | Where it goes |
  |---|---|
  | The product has no default recipient | the pinned group |
  | The default recipient's destination is a group id | that destination |
  | The findings trip a secret detector | the default recipient |
  | The gateway is plain HTTP to a public address | the default recipient |

The PR author's contact gets nothing for that review. A failed send is recorded and not retried, as today.

## Glossary

- **The group:** the WhatsApp group GAOS is pinned to (`wa.go:68` `waConfig.group`). The deployer sets it in a file,
  and it cannot be edited from the back office.
- **Default recipient:** the Contacts-page contact whose GitHub login is the reserved `*` (`contacts.go:341`, D-110).
  - An auto-fix admin creates it (`handlers_bo.go:1141`).
  - It belongs to one product, or to all products, because `ContactBook.Find` falls back to a contact with no product
    (`contacts.go:277-292`).
  - Its destination is a number or a group id (`contacts.go:186-212`).
- **Tracker number:** a person's number in the product's bound task tracker, read at send time (D-104, D-118).
- **GAOS marker:** the hidden HTML comment GAOS appends to a posted review (`prrevision.go:93`). `stripMarkers`
  removes it (`prrevision.go:104`).
- **The live hook / the boot sweep:** the live hook is `afterRun` running when the reviewer's run ends. The boot sweep
  is `resumeReviews` (`prreview.go:503`) re-running it at boot for a card left in Review.

## 1. The problem

`prReviewer.afterRun` (`dashboard/prreview.go:381`) posts the agent's review on the pull request, then branches on
severity (`prreview.go:481-497`). The ladder is `none, low, medium, high, critical` (`prreview.go:27`).

For `high` or worse, the card gets `LabelPRReviewNeedsManual` and stays in Review. GAOS then sends one line
(`prreview.go:486`): "Review posted (critical): a person must take over · card <id>", followed by the pull request's
URL and the card link. It goes through `notifier.Notify` (`notify.go:260`) and `route` (`notify.go:234`):

1. the author's contact, if it wants the kind (`contacts.go:332-336`); a contact that filters the kind out sends the
   line to the group;
2. with no contact at all, the author's tracker number (`notify.go:62-71`);
3. otherwise the group.

D-101 (3) keeps the kind `review:<severity>` so that a contact's severity opt-in reaches it (`decision-log.html:2147`,
`prreview.go:483-484`). The line carries no findings. Three places say so:

- `notify.go:11-13`: "the findings stay on the card, and no code is pasted into a chat";
- `pustaka/docs/integrations/pr-agents.html:313`;
- D-109 (2) and BR-68: "one text line and at most three link lines, each a GitHub pull-request URL or GAOS's card link,
  nothing else" (`decision-log.html:2195`, `brd.html:1313`).

The operator asked for two things on 2026-12-04:

1. A review with a critical or major finding must always reach the product's designated WhatsApp number. "Major" is
   `high`, since the ladder has no "major".
2. The message must carry those findings in detail, so the recipient can judge them without opening GAOS.

The operator then answered five questions:

| Question | Answer |
|---|---|
| Which severities? | `high` and `critical` |
| Which number? | The default recipient (`*`), whatever its opt-in |
| What about the line to the author? | Replace it: the author gets nothing for high and critical |
| What if the product has no default recipient? | The group gets today's headline and links only, no findings |
| What about text the agent wrote from an untrusted PR? | Defang addresses, strip invisible characters, break `@` mentions, and label the block as the reviewer's text |

## 2. What changes

- **Contract.** It asks for each finding's severity in parentheses (§3.1).
- **Parser.** `reviewAlertFindings` picks the `high` and `critical` findings, and falls back to the whole body (§3.2).
- **Sanitiser.** `alertSafeText` strips invisible characters, defangs addresses, breaks mentions and quotes every line
  (§3.3).
- **Sender.** `NotifyReviewAlert` sends the findings to a default recipient that is a single number, whatever its
  opt-in. It sends today's headline-only line in the four cases listed under Success. The precedence is in §3.4.
- **Cap.** The text may be up to 3500 characters instead of 1000 (§3.5).
- **Refactor.** `Notify`, `notifyTo` and the new sender share one send-and-record helper (§3.6).
- **Wiring.** `afterRun`'s `high`-or-worse branch calls the new sender instead of `notifyIf` (§3.7).
- **Contacts.** The `review:high` box leaves the Contacts page; existing opt-ins stay valid and inert (§3.8).

What does not change:

- a medium review still goes to the author;
- a low review sends nothing;
- the held-for-secret line is unchanged;
- the bell keeps only the one-line headline.

## 3. The design

### 3.1 The contract asks for the tag (`dashboard/prreview.go:142`)

The body bullet currently reads: "every finding with a file:line and a Reason: clause". It becomes: "every finding
on its own numbered line: its file:line, what is wrong, its severity in parentheses (one of none, low, medium, high,
critical), then a Reason: clause".

- The example at `prreview.go:130` already has this shape.
- This is a prompt edit only. The `gaos-pr-review` block, the post and the events do not change.
- `TestTheReviewerContractNamesTheBlockAndTheHandoff` (TC-552) gains one assertion: the contract contains
  `severity in parentheses`.

The seed reviewer instruction (`deploy/seed/example/product.json:135`) already asks for a severity, a `file:line` and
a `Reason:` on every finding. It is compatible and is left alone. The contract is the more specific of the two, and the
fallback in §3.2 covers an agent that follows only the seed.

### 3.2 Choosing the findings: `reviewAlertFindings(body string) []string` (`dashboard/prreview.go`, new)

The function returns the entries to send, in body order, before any screening, sanitising or budgeting.

1. Set `s := stripMarkers(body)` (`prrevision.go:104`).
2. Split `s` into **items**. An item starts at a line matching `^\d+[.)]\s`. The number must be at column 0, so an
   indented sub-list stays inside its item. Every following line belongs to the item until the next item starts.
   Text before the first item is dropped.
3. Find each item's **tag**. Take the item's text up to its first `Reason:`, or the whole item if it has none. The tag
   is the first case-insensitive match of `\((none|low|medium|high|critical)\)` in that text, lowercased. An item with
   no match has no tag.
4. **Keep** the items whose tag satisfies `prSeverityRank(tag) >= prSeverityRank("high")` (`prreview.go:29`). Each kept
   item becomes one entry: its non-empty lines, each trimmed, joined with `\n`.
5. **Fallback.** If no item is kept, for any reason (no items, no tags, or tags that disagree with the overall
   severity, such as `(major)`), the result is one entry: the non-empty trimmed lines of `s`, joined with `\n`.
   Because this is the only fallback, a high or critical alert never arrives without text.

### 3.3 Making the text safe to send: `alertSafeText(entry string) string` (`dashboard/notify.go`, new)

**Threat.** The findings are text an agent wrote after reading a pull request, and the pull request is untrusted
(`prreview.go:147-150`). By contract, an injection attempt is itself a `high` finding (`prreview.go:150`), so a person
whose pull request GAOS reviews can cause an alert and steer its wording.

By default that person is a collaborator. A fork pull request is refused as `fork`, and an author outside OWNER,
MEMBER and COLLABORATOR is refused as `stranger` (`prflow.go:1011-1014`). Only `GAOS_PR_ALLOW_FORKS=1` reopens the
fork path (`prflow.go:71-74`). Hostile text can also arrive inside a collaborator's diff. The sanitiser therefore
treats every line as hostile.

**Steps.** `alertSafeText` applies these to one entry, in order:

1. **Line breaks and invisible characters.**
   - `\r`, U+0085, U+2028 (Zl) and U+2029 (Zp) become `\n`.
   - Every other rune in `unicode.Cc` or `unicode.Cf` is dropped, as `stripBR53` does (`defects.go:275-287`). This
     covers zero-width and bidi-override characters.
   - The entry is then split on `\n`, and empty lines are dropped.
2. **Schemes.** Each match of `(?i)\b[a-z][a-z0-9+.\-]*://` is rewritten:
   - `http://` becomes `hxxp[:]//` and `https://` becomes `hxxps[:]//`, in lower case whatever the input case;
   - any other scheme `x://` becomes `x[:]//`.

   One regex is applied once.
3. **Dots.** Every `.` that has a letter, a digit or `-` immediately before it and a letter immediately after it
   becomes `[.]`.
   - `evil.example/x`, `wa.me/123`, `www.evil.example` and `charge.go:88` become `evil[.]example/x`, `wa[.]me/123`,
     `www[.]evil[.]example` and `charge[.]go:88`.
   - `1.5` and the end of a sentence are unchanged.

   Bare domains are what WhatsApp links most often, and a file name stays readable. A literal `[.]` in a finding is
   only cosmetic.
4. **Mentions.** `@` becomes `＠` (U+FF20).
5. **Quote.** Every line gets the prefix `> `. WhatsApp renders it as a quote, so no findings line can pass for a GAOS
   headline or link line.

The block is introduced by one fixed caveat line, 118 runes:

`Findings, written by the reviewer from the pull request. Addresses are defanged; do not open or call anything in them:`

A phone number in a finding is still recognised by WhatsApp. The caveat says not to call it, and §7 lists it as
residual.

### 3.4 Sending: `notifier.NotifyReviewAlert(ctx, t TaskRecord, severity, body string)` (`dashboard/notify.go`, new)

The entry point is review-specific by name. Its kind is `"review:"+severity`. Its headline is
`"Review posted ("+severity+"): a person must take over"`, today's exact text, and `line := headline + " · card " +
t.ID + n.cardLines(t)` is today's whole line. In order:

1. **Raise the bell first (D-128).** Call `n.raise(ctx, t.DeskID, kind, headline, " · card "+t.ID, noticeRefOf(t),
   t.ID)`, as `Notify` does (`notify.go:261`). The findings never reach the bell.
2. **Gates.** Return if `n == nil || n.wa == nil || !n.wa.covers(t.DeskID)`. Then apply `quietNotice(kind)` and
   `bellOnlyNotice(kind)` with their log lines, as `notifyTo` does (`notify.go:93-100`). Neither applies to
   `review:high` or `review:critical` today (`contacts.go:105-121`).
3. **Destination.** `c, ok := defaultRecipientOf(n.contactBook(ctx), t.DeskID)` is a new helper. It answers
   `book.Find(productID, DefaultRecipient)` and never consults `notifyOnWants`, which is what "enforced" means here.
   - `route`'s personless branch (`notify.go:245-250`) calls the same helper and then applies `notifyOnWants` itself,
     so its behaviour is unchanged.
   - The destination is used as stored. Every contact in the book has passed `ValidContact` (`notify.go:196`,
     `contacts.go:226`), which refuses `tracker` and invalid destinations for `*` (`contacts.go:167-172`).
   - `single := ok && !strings.HasSuffix(c.Destination, "@g.us")` is true for a number or an `@s.whatsapp.net` jid.
4. **Headline only.** Send `line` through `sendCard(..., waMaxText)` (§3.6) in the first case that applies, write its
   log line, and stop:

   | Order | Case | Destination, alias | Log line |
   |---|---|---|---|
   | 1 | `!ok` | the group, `group` | `wa: no default recipient for <product>; the review alert went to the group without findings` |
   | 2 | `!single` (a group id) | `c.Destination`, `c.Alias()` | `wa: the default recipient is a group; the review alert was sent without findings` |
   | 3 | `n.wa.cfg.publicHTTP` (`wa.go:98-102`) | `c.Destination`, `c.Alias()` | `wa: the gateway is public http; the review alert was sent without findings` |

5. **Screen the raw findings.** Set `entries := reviewAlertFindings(body)`. If `screenBody` (`prreview.go:159`) fires
   on any entry after only step 1 of §3.3, before defanging, then send `line` to `c.Destination` with the log line
   `wa: the review alert tripped a detector; sent without findings`, and stop.
   - Screening at this point keeps every detector working, because the defang later breaks `://`, `@` and `.`, which
     `basic-auth-url` (`egress.go:373`) and `jwt` (`egress.go:350`) rely on.
   - The caller already refused a body that trips the detectors (`prreview.go:406`). This second check sees the text
     after invisible-character removal, which can rejoin a token that a zero-width rune had split.
6. **Compose.**
   - `head := line + "\nFindings, written by the reviewer from the pull request. Addresses are defanged; do not open or call anything in them:"`
   - `text := head + "\n" + fitAlert(alertSafeText over entries, waMaxAlertText - runes(head) - 1)`
   - If `screenBody(text)` fires, fall back to `line` as in step 5.
7. **Send and record.** Call `n.sendCard(ctx, t.DeskID, kind, text, c.Destination, c.Alias(), waMaxAlertText)`.
   - The alias is `default` for an unnamed `*` (`contacts.go:138-146`).
   - This produces one `ContactNotified` (`RecordNotification`, `contacts.go:391`) carrying the alias, the kind and the
     outcome, never the text.

**`fitAlert(entries []string, budget int) string`** counts every rune, including each `\n` inside and between
entries.

1. `more(k)` is the line `> … and <k> more finding on the pull request` when `k == 1`, and `> … and <k> more findings
   on the pull request` otherwise.
2. `reserve := 1 + runes(more(len(entries)))`. The extra 1 is the `\n` before the line, and `len(entries)` bounds `k`.
3. Add whole entries in order while the running total plus the next entry plus its joining `\n` stays within
   `budget - reserve`.
4. If not even the first entry fits, add `clipEllipsis(entry, budget-reserve-1)` (`handlers_bo.go:449`, which returns
   at most n+1 runes) and count it as added.
5. If `k > 0` entries are left out, append `"\n" + more(k)`.

The result is never longer than `budget`. In the fallback case, which has one entry, `k` is 0.

**Arithmetic.** For a sample card on an invented product:

- `line` is 52 (headline) + 7 (` · card `) + about 30 (id) + 1 + about 45 (PR URL) + 1 + about 45 (card URL), about
  181 runes.
- `head` adds 1 + 118, about 300 runes.
- That leaves 3500 − 300 − 1 ≈ 3199 runes for `fitAlert`.
- The contract's example finding is about 150 runes after quoting, so about 20 findings fit.
- The review body is capped at 6000 **bytes** (`prreview.go:24`, compared with `len` at `prreview.go:86`), so a long
  review is cut and counted, never silently dropped.

`trimLines` (`wa.go:416-431`) trims each line and drops empty lines, so indentation in quoted code is lost and the
findings arrive as prose. This is accepted.

### 3.5 A longer cap for this message only (`dashboard/wa.go`)

- `Send(ctx, dest, text)` becomes `return w.sendMax(ctx, dest, text, waMaxText)`.
- `sendMax` is today's body of `Send` with `waMaxText` replaced by `max`.
- A new constant, `waMaxAlertText = 3500`, is used only by §3.4 step 7.
- Every other caller keeps 1000.

`trimLines` counts runes without the `\n` between lines (`wa.go:428`), and §3.4 counts them. So a composed text within
3500 runes is never cut. WhatsApp's own limit is 65,536 characters. That figure is an assumption from the gateway's
public documentation and is not verified here.

### 3.6 One send-and-record helper (`dashboard/notify.go`)

`notifyTo` (`notify.go:88-113`) and `Notify` (`notify.go:260-283`) end with the same tail: `Send`, the log line and
`RecordNotification`. That tail moves into one helper:

```go
// sendCard sends a fully composed text and records the outcome. "" is the group. It filters nothing.
func (n *notifier) sendCard(ctx context.Context, productID, kind, text, dest, alias string, max int)
```

- **What it does:** sets `alias = "group"` when `dest == ""`, then runs `err := n.wa.sendMax(ctx, dest, text, max)`,
  logs `wa: notify <alias> sent|failed`, and records `RecordNotification(ctx, productID, alias, kind, outcome)`.
- **What the callers keep, in today's order:** the bell, `covers`, the quiet and bell-only checks, and routing. A quiet
  or bell-only kind is still dropped before `route` runs (`notify.go:265-272`; `pr-agents.html:341`).
- **`notifyTo` and `Notify`** pass `text+" · card "+t.ID+n.cardLines(t)` and `waMaxText`, so their behaviour is
  unchanged.
- **`NotifyPR`** is not touched. It has no card and its own suffix rules (`notify.go:290-352`).

### 3.7 Wiring (`dashboard/prreview.go`, `dashboard/main.go`)

- `prReviewer` (`prreview.go:283`) gains the field `alert func(ctx context.Context, t TaskRecord, severity, body
  string)`. When it is nil, nothing is sent.
- `main.go:596` adds `alert: nt.NotifyReviewAlert`.
- In `afterRun`'s first case (`prreview.go:482-487`), the `notifyIf(...)` call is replaced by `if p.alert != nil {
  p.alert(ctx, t, rv.Severity, rv.Body) }`. The comment at `:483-484` is rewritten to cite D-130.
- The medium and default path (`prreview.go:497`) and the held path (`prreview.go:410`) do not change.

**When it fires.** Once per card, from the live hook or the boot sweep.

- The sweep skips a card that already carries `LabelPRReviewNeedsManual` (`prreview.go:512`).
- That label is set before the alert is sent (`prreview.go:485`).

So a crash between the label and the send loses the alert rather than sending it twice. This is today's trade-off. The
card keeps the finding and the label.

### 3.8 The Contacts page and comments (`dashboard/contacts.go`, `dashboard/templates/backoffice.html`)

- **`review:medium`** (`contacts.go:73`): its meaning becomes "The reviewer found a medium problem. High and critical
  go to the default recipient."
- **`review:high`** (`contacts.go:74`) leaves `notifyKindDocs`. Since D-130, no person and no opt-in receives it.
  - The D-129 tolerance in `ValidContact` (`contacts.go:153-156`) becomes a `retiredNotifyKinds` set: `bellOnlyKinds`
    plus `review:high`. A contact saved with `review:high` still validates, which keeps it in the book
    (`notify.go:196`), and the kind is inert.
- **`notifyOnWants`** (`contacts.go:307`) keeps its rank match. Its comment gains: "since D-130 no high or critical
  review line is routed through it."
- **Comments:**
  - `contacts.go:44-46` (`NotifyOn`) drops `review:high` from its examples.
  - `contacts.go:339-340` (`DefaultRecipient`) becomes: "it receives the lines that have no person behind them (a QA
    run's defect) and, since D-130, every high or critical review alert".
- **The default-recipient help** (`backoffice.html:1940`) becomes: "Receives the lines that have no person behind
  them, such as a defect found by a QA test run, and every high or critical pull-request review. A number receives
  the review's findings; a group id receives only the headline."

### 3.9 Registers, docs and version

**D-130** in `pustaka/docs/product/decision-log.html`, a new top row:

> **A high or critical pull-request review sends its findings to the product's default recipient.**
>
> Context: a high or critical review sent one line, with no findings, to the author's contact. The operator asked for
> critical and major findings to always reach the product's designated number, in detail (design
> `docs/designs/review-alert-detail.md`).
>
> Decision:
>
> 1. A review of severity `high` or `critical` sends one message to the product's default recipient (`*`, D-110),
>    whatever that contact's *Notify on* says. The author's contact gets nothing.
> 2. When the default recipient is a number, the message is the usual line and links. A caveat line follows, then the
>    review's high and critical findings, at most 3500 characters in all, with a count of the rest. If no finding is
>    tagged, the whole review follows instead, clipped.
> 3. The findings are quoted line by line. Invisible characters are removed, addresses are defanged (`hxxps[:]//`,
>    `[.]`) and `@` is broken, so the only live links remain the pull request's and the card's.
> 4. Only the usual line is sent in four cases:
>    - with no default recipient, to the group;
>    - to a default recipient that is a group id;
>    - when the findings trip a secret detector;
>    - over a gateway that is plain HTTP to a public address.
> 5. The `review:high` box leaves the Contacts page. An existing opt-in stays valid and inert.
>
> Amends D-101 (3): a high or critical review no longer reaches a contact through a severity opt-in.
>
> Amends D-109 (2): this message is the one exception to "one text line and three link lines". Its added lines are
> quoted and defanged, never links.
>
> Amends D-110: the default recipient also takes these alerts.
>
> Amends D-128 (5): the message holds more than its notice. Every back-office account can read the same findings in
> the card's conversation (`/ui/conversation/{id}/{taskId}`, behind the back-office session), until an operator prunes
> it (BR-41). The pull request's review comment remains the record.

Trace: TC-1073 to TC-1080; `pr-agents.html#whatsapp`; the design.

**BR-68** (`brd.html:1313`) gets one more note:

> *Amended by D-130: a high or critical review sends the default recipient a message whose text after the line is the
> review's findings, quoted and defanged, at most 3500 characters. A group id, no default recipient, a secret
> detector or a public-HTTP gateway sends the line only. The findings stay readable in the card's conversation until
> it is pruned.*

**`pustaka/docs/integrations/pr-agents.html`:**

- `#whatsapp` (`:309-313`): the paragraph gains "A `high` or `critical` review is the exception (D-130): it goes to
  the default recipient with its findings, as below."
- `#quiet-notices` row "Review medium or worse" (`:334`): becomes "Review medium (to the author), high or critical (to
  the default recipient, D-130), manual review, held review".
- `#notification-lines` (`:346-349`): after the rule, add a paragraph with the D-130 exception, and this example with
  the invented product *Route Planner*:

  ```
  Review posted (critical): a person must take over · card wf-pr-p-6-route-backend-4-pr-reviewer
  https://github.com/acme/route-backend/pull/4
  https://gaos.example/app/c/wf-pr-p-6-route-backend-4-pr-reviewer
  Findings, written by the reviewer from the pull request. Addresses are defanged; do not open or call anything in them:
  > 1. internal/pay/charge[.]go:88 — the retry loop has no upper bound (critical). Reason: a failing gateway holds the request open forever.
  ```

- `#notification-routing` (`:375-391`): add a sentence after the table: "A high or critical review goes to the
  default recipient whatever its *Notify on*, never to the author (D-130)."
- `:418` (the *Notify on* row): drop `review:high` from the list and add "`review:high` is retired since D-130; an
  old opt-in is kept and does nothing".

**Other files:**

- `pustaka/docs/integrations/overview.html:195-198`: "never code and never the findings" becomes "never code; the
  findings only for a high or critical review, to the default recipient (D-130)".
- `dashboard/notify.go:9-17`: the header gains one sentence for the exception.
- Version 0.88.0: `pustaka/docs/assets/toc.js:22` (`semver`), `README.md:12`, and a `v0-88-0` entry at the top of
  `pustaka/docs/changelog.html`. Commit `2c10751` touched the same three files for 0.87.0.
- Test register: `pustaka/docs/product/qa-test-plan.html` (§4), and its counts where `2c10751` updated them:
  `.claude/rules/qa-test-plan.md`, `deploy/check-workspace.sh` and `pustaka/docs/assets/toc/product.js`.

## 4. Tests (`dashboard/`)

All tests use invented products and repositories. `notifyFixture` (`notify_test.go:24-38`) reads only 1024 bytes, so
it gains a variant, `notifyFixtureFull`, which reads the whole body with `io.ReadAll` and JSON-decodes `phone` and
`message`. Assertions run on the decoded text.

| TC | Test | File | Kind | Asserts |
|---|---|---|---|---|
| 1073 | `TestReviewAlertFindings` (table) | `prreview_test.go` | positive + negative | only high and critical items are kept, in order; a tag before `Reason:` wins over a later `(low)`; `(High)` counts; an indented sub-list stays in its item; `(major)` everywhere gives the whole body; a body with no items gives the whole body; markers are stripped; blank lines are dropped |
| 1074 | `TestAlertSafeText` (table) | `notify_test.go` | negative | `HTTPS://WWW.Evil.example/x` → `hxxps[:]//WWW[.]Evil[.]example/x`; `ftp://h.example` → `ftp[:]//h[.]example`; `wa.me/62811` → `wa[.]me/62811`; `charge.go:88` → `charge[.]go:88`; `1.5` unchanged; a zero-width and a bidi rune are removed; U+2028 and U+2029 start new quoted lines; `@6281…` → `＠6281…`; every output line starts with `> ` |
| 1075 | `TestFitAlertKeepsWholeFindingsAndCountsTheRest` (table) | `notify_test.go` | positive + negative | entries are added whole; the `… and <k> more` line appears with correct singular and plural; k ≥ 100; an over-long first entry is clipped with `…` and followed by the count; for every row, the result ≤ budget runes counting `\n` |
| 1076 | `TestAHighReviewAlertCarriesItsFindingsToTheDefaultRecipient` | `notify_test.go` | positive | one message to the `*` number, containing: the headline, the card id, the PR URL, the card URL, the caveat line and both high/critical items quoted, but not the medium item; ≤ 3500 runes and links intact with a 6000-byte body; one `ContactNotified` with alias `default` and kind `review:critical` |
| 1077 | `TestAHighReviewAlertIgnoresTheDefaultRecipientsOptIn` | `notify_test.go` | positive | the `*` contact's `NotifyOn` is `e2e:failure` only, and the alert still arrives with findings |
| 1078 | `TestAHighReviewAlertWithheldGoesWithoutFindings` (table) | `notify_test.go` | negative | (a) no `*` contact: to the group with today's line, no caveat, alias `group`; (b) a `*` with a `@g.us` destination, including the pinned group's: no findings; (c) a public-HTTP gateway: to `*`, no findings; (d) a finding holding `https://u:pass@host` or a token split by a zero-width rune: to `*`, no findings; (e) product not covered: nothing sent, one notice raised |
| 1079 | `TestAHighReviewNoLongerTellsTheAuthor` | `prreview_test.go` | negative | a critical review calls `alert` once (`critical`, the body) and `notify` never; a medium review calls `notify` once and `alert` never |
| 1080 | `TestTheBellKeepsOnlyTheAlertsHeadline` | `bell_test.go` | negative | the raised notice is `Review posted (critical): a person must take over · card <id>`, with no finding text |

**Edited.** Each has its table row and its `<h3>` paragraph updated, including the quoted failure messages.

- **TC-552** `TestTheReviewerContractNamesTheBlockAndTheHandoff`: also asserts `severity in parentheses`.
- **TC-586** `TestAContactIsValidated`: also asserts that a contact with `review:high` still validates, and that
  `review:high` is not in `notifyKindDocs`.
- **TC-590** `TestAReviewFindingReachesThePullRequestAuthorsContact` (`notify_test.go:47`): sends `review:medium`
  instead of `review:high`.
- **TC-798** `TestHeldAndHighReviewsSendOneLine` (`notices_test.go:104-129`): the held half is unchanged. The high
  half now asserts one `alert` call with severity `high` and no `notify` call. The message becomes "a high review must
  call the review alert only".
- **TC-799** `TestNotifyOnWantsManualKindsExactly` (`notices_test.go:131-147`): the code is unchanged. The register
  text for "a review:medium contact must still get review:high" adds "(the rank match; since D-130 no high review is
  routed through it)".
- **TC-924** `TestTheDefaultRecipientTakesOnlyPersonlessLines` (`notify_links_test.go:215`) is renamed to
  `TestRouteGivesTheDefaultRecipientOnlyPersonlessLines`. It tests `route`, which D-130 does not change.

**Unchanged and still expected to pass:** `TestAHighFindingIsPostedAndHandedToAPerson` (status and label only),
`TestALowFindingPostsButDoesNotNotify`, and the `contacts_page_test.go` cases that post `review:high`. A retired kind
still validates, so saving it works. Those cases are checked at implementation, and any that assert the box is
rendered are edited and listed in the PR.

**Counts:** 8 new tests (TC-1073 to TC-1080) and 6 edited rows. The new `<h3 id="go-review-alert">` section follows
TC-1072's. The page's per-kind totals are recomputed from its own table at implementation.

## 5. Phases and exit checks

All work is in the worktree.

| Phase | Work | Exit |
|---|---|---|
| P1 | `wa.go` `sendMax`; the `notify.go` `sendCard` refactor | `cd dashboard && go vet ./... && go test ./...` passes with no test changed |
| P2 | the contract line and TC-552; `reviewAlertFindings`; `alertSafeText`; `fitAlert`; TC-1073 to TC-1075 | `go test ./... -run 'ReviewAlert\|AlertSafe\|FitAlert\|Contract'` passes |
| P3 | `NotifyReviewAlert`, `defaultRecipientOf`, the wiring, the Contacts page and comments; TC-1076 to TC-1080 and the edits | `go vet ./... && go test ./...` passes |
| P4 | registers, docs pages, version, counts | `cd pustaka && ./pustaka check ./docs` passes; `deploy/check-workspace.sh` passes; `grep -n '0.88.0' README.md pustaka/docs/assets/toc.js` shows both; `grep -n 'id="v0-88-0"' pustaka/docs/changelog.html` shows one; `grep -rn 'review:high' pustaka/docs/integrations/` shows only the retired note |

The Contacts help text is also checked by eye on the rendered page.

## 6. Alternatives rejected

- **Special-case `review:high` inside `route`.** `route` is shared by every kind. Doing it there would mix D-110's
  personless rule with a severity rule and keep the 1000-character cap.
- **Send both the author line and the alert.** The operator chose replace.
- **Parse findings into a struct when the reply is read.** That changes the block format and the post. The alert is
  the only consumer, so a tag in the prose plus one fallback is enough.
- **Raise `waMaxText` for everyone.** Every other line would grow, against D-109.
- **Strip addresses from the findings, as the bell does.** The operator chose to defang them, so the recipient still
  sees which address a finding names.
- **Require the product's own `*` contact and ignore an all-products one.** An all-products default recipient is a
  deliberate admin registration (D-110, `pr-agents.html:384`). The help text (§3.8) now says what it receives.
- **Withhold findings on any cleartext gateway, including private addresses.** `GAOS_WA_ALLOW_HTTP=1` admits only
  loopback, private, CGNAT and link-local addresses (`wa.go:98-102`, `wa.go:193-199`). The gateway's Basic credential
  already crosses that path. The residual risk is in §7.

## 7. Risks

- **Review text leaves GAOS for a phone.** It may quote a private repository. Four things limit this:
  - Only a default recipient that is a single number gets it, and only an auto-fix admin sets that contact
    (`handlers_bo.go:1141`).
  - It passed the detectors on the raw body before the post, on the entries after invisible-character removal, and on
    the composed text. That means the detectors did not fire; it does not prove there is no secret.
  - No group destination and no public-HTTP gateway receives it.
  - A cleartext gateway on a private or CGNAT address (`GAOS_WA_ALLOW_HTTP=1`) does carry it. This is accepted, as
    for the gateway's own credential.

  The operator accepted the residual risk by asking for detail.
- **Upgrade effect.** An existing default recipient that is a number starts receiving findings on upgrade, without an
  admin action. The changelog entry and D-130 say so, so the operator can review `*` contacts before deploying.
- **Integrity and phishing.** A collaborator's pull request, or hostile text inside one, can trigger a high review and
  steer its wording. Addresses are defanged, mentions are broken, invisible characters and Unicode line separators are
  normalised, every line is quoted, and the caveat names the source. What remains:
  - phone numbers are still recognised;
  - a host written without a letter after its dot (an IP address such as `203.0.113.5`) is not defanged;
  - persuasive wording still arrives.
- **Volume.** There is one alert per review card. Reviews are bounded by the fork and stranger gates (§3.3) and by the
  daily autorun cap (BR-56). If they are still too many, WhatsApp's anti-spam lockout (`wa.go:323-325`) silences every
  notice. No new rate cap is added; one is a follow-up if this happens.
- **"Always" has limits.** A product not linked to the group, or a notifier disabled at boot, sends nothing on
  WhatsApp. The bell still records the headline. A failed send is recorded and not retried.
- **The tag may be missing or wrong.** The fallback sends the whole body. One case still loses a finding: a critical
  item left untagged, inside a body whose other items carry `high` tags. That finding is still on the pull request
  and in the card's conversation.

## 8. Non-goals

- No change to the severity ladder, the GitHub post, the review event or the `gaos-pr-review` block format. The
  contract wording changes only as §3.1 states.
- No change to medium, low or held reviews, to e2e, unit, defect, template or bundle lines, or to `NotifyPR`.
- No new event type, no new contact field and no new notify kind.
- No per-product "alert number" setting. The default recipient is that setting.
- No retry, outbox or rate cap.
- No change to the seed reviewer instruction (§3.1).

## 9. Amendment (D-131, v0.88.1): findings over a public-http gateway, by opt-in

At deploy time the one instance with WhatsApp on reached its gateway as `GAOS_WA_ALLOW_HTTP=any` (plain HTTP to a
public address, `wa.go:98-102`), so §3.4 step 4 row 3 would have withheld the findings there for good. The operator
chose an explicit opt-in (2026-12-04):

- `GAOS_WA_ALERT_FINDINGS_OVER_HTTP=1` sets `waConfig.alertFindingsHTTP`, read in `waConfigFromEnv` only when
  `publicHTTP` is true; unset or with `=1`/https it is false.
- §3.4 step 4 row 3 becomes `n.wa.cfg.publicHTTP && !n.wa.cfg.alertFindingsHTTP`.
- `deploy/stacks/compose.prod.yaml` passes it from the deploy shell, empty by default; `deploy/check-stacks.sh`
  asserts the pass-through and that it is never hard-coded (TC-616).
- Tests: TC-605 (the env read, off by default, ignored without `=any`) and TC-1078 (with the opt-in a public-http
  gateway carries the findings). No new `func Test`.

The residual risk of §7 widens accordingly: with the opt-in, findings cross the internet in clear text, as the
gateway's login already does. The other withheld cases are unchanged.
