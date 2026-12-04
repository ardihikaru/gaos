<!-- Round 2, 2026-12-04. Lens: security. Target: docs/designs/review-alert-detail.md (rev 2). Verbatim reviewer output. -->

# Security review: review-alert-detail.md (D-130, rev 2)

## Paraphrase

### What this proposes

When the automated PR reviewer posts a `high` or `critical` review, GAOS would stop sending today's one-line notice to the PR author. Instead it would send one WhatsApp message to the product's **default recipient**, the contact whose login is `*`, even if that contact has not opted in to review notices. The message would contain the review's `high` and `critical` findings, up to 3500 characters. If no finding carries a severity tag, it would contain the whole review body, clipped. Before sending, the findings text would be cleaned: invisible characters removed, http/https/ftp/`www.` links defanged, `@` swapped for a full-width `＠`, every line quoted with `> `, and a fixed caveat line placed in front. The composed text would be checked by the egress secret detectors again.

The message drops back to the one-line headline when:
- the product has no `*` contact (the line then goes to the pinned group);
- the gateway is plain HTTP to a public address;
- the composed text trips a detector.

To support this:
- the reviewer contract would ask for a severity tag on each finding;
- the send path gets a longer limit used only by this message (`sendMax`) and one shared send-and-record helper (`sendCard`);
- the `review:high` box leaves the Contacts page.

### How the existing system works, per this document

`afterRun` posts the review to GitHub after the egress screen (`prreview.go:406`). For `high` or worse it labels the card "needs manual" and sends a one-line headline plus the PR URL and the card URL through `Notify` and `route`: the author's contact, then the tracker number, then the group. D-109 and BR-68 forbid findings or code in a chat. The bell records every line as a notice. `ContactNotified` records the alias, kind and outcome, never the text. Only an auto-fix admin may write a contact (`handlers_bo.go:1141`).

### Boundaries touched

| Boundary | Authenticates | Authorises | Validates | If the far side fails |
|---|---|---|---|---|
| Reviewer agent output → dashboard | none (agent text is untrusted) | — | `parsePRReview` (`prreview.go:46-90`), `screenBody` (`prreview.go:159`) | review held, line goes out |
| Dashboard → WhatsApp gateway | Basic auth from a 0600 file (`wa.go:118-149`) | `GAOS_WA_PRODUCTS` / `covers` (`wa.go:313`) | `trimLines` (`wa.go:416`), plus the new sanitiser | recorded once, not retried |
| Operator browser → Contacts page | signed session cookie (`auth.go:380-396`) | `autoFixAdmin` (`handlers_bo.go:1141`) | `ValidContact` (`contacts.go:152-177`) | — |

Checked and not raised as findings:
- **The admin gate is real.** The rubric says the back-office cookie checks nothing, but `sessionFrom` verifies a signed cookie (`auth.go:391`). The "only an auto-fix admin" claim can be implemented.
- **No text leaks into the traffic recorder.** It records sizes only (`traffic.go:350-357`).
- **No text leaks into the event.** `RecordNotification` stores no body (`contacts.go:389-405`).
- **Invalid stored contacts never reach the gateway.** They are dropped when the book is loaded (`notify.go:196`, `contacts.go:226`).

---

### SEC-1 Findings go to whatever the `*` contact points at, including a WhatsApp group and an all-products contact, with no re-consent - Severity: High
- Component: contact routing, `defaultRecipientOf` (§3.4 step 3), Contacts page (§3.8)
- Evidence:
  - The design says "Findings never go to the group" (`docs/designs/review-alert-detail.md:347`) and "Only the default recipient gets it" (`:344`).
  - A `*` contact may hold any group id: `ValidContact` refuses only `tracker` for `*` (`dashboard/contacts.go:170-172`), and `normalizeDestination` accepts any `<digits>@g.us` (`dashboard/contacts.go:195-199`). That includes the pinned group's own id.
  - `Find` falls back to an all-products contact (`dashboard/contacts.go:277-292`).
  - Today's help text promises the `*` contact only "lines that have no person behind them" (`dashboard/templates/backoffice.html:1940`). Under D-110 those were one-liners with no findings (`dashboard/notify.go:11-13`).
  - The design ignores the contact's opt-in (§3.4 step 3, `:144-145`).
- Attack path: no attacker is needed. A deployment that set `*` to a team or customer group under D-110's one-line terms would start receiving full review findings after this upgrade, with no admin action and no way for the contact to opt out. The findings may quote code from a private repository. With an all-products `*`, every product's findings go to one destination, so products with different audiences can leak into each other. If `*` holds the pinned group's id, the design's own guarantee that findings never reach the group is broken. This is data exposure through a changed meaning of existing configuration. I rated it High, not Critical, because an admin chose the destination in the first place; I rated it above Medium because the exposure happens silently on upgrade.
- Remediation:
  - Send findings only when the `*` destination is a single number (digits, or `…@s.whatsapp.net`). For a `@g.us` destination, send the headline-only text and log why. Always do so when it equals `waConfig.group`.
  - Decide in writing whether an all-products `*` may receive findings. Either require the product's own `*` contact, or say on the help text that an all-products `*` receives every product's findings.
  - Add a TC-1078 case: a group-id `*` gets no findings.
  - Name the upgrade effect in D-130 so the operator can review existing `*` contacts before deploying.
- Effort: small

### SEC-2 The re-screen runs on the defanged, quoted text, so two detectors can no longer fire and split secrets can get through - Severity: Medium
- Component: `NotifyReviewAlert` re-screen (§3.4 step 5), `alertSafeText` (§3.3)
- Evidence:
  - The design re-screens `screenBody(text)` after composing (`docs/designs/review-alert-detail.md:163-165`).
  - The `basic-auth-url` detector needs a literal `://` and `@` (`dashboard/egress.go:373`). §3.3 rewrites `://` to `[:]//` and `@` to `＠` (`docs/designs/review-alert-detail.md:122-128`), so that detector can never match the composed text.
  - The `env-assignment` detector is anchored at the start of a line (`dashboard/egress.go:356`). The `> ` prefix (§3.3 step 4) breaks that anchor. Only the narrower `inlineSecret` remains, which needs 12 or more `[A-Za-z0-9+/_-]` characters (`dashboard/prreview.go:156`).
  - Step 1 removes `Cf` runes (`:119`). A credential the agent wrote with a zero-width character inside its scheme separator passes the first screen. It is then rebuilt by step 1 and hidden again by step 2 before the re-screen runs.
- Attack path: an injected PR steers the reviewer agent to quote a credential URL or a short `KEY=value` from the diff, split by an invisible character. The raw-body screen misses it (`prreview.go:406`). After sanitising, the credential is readable, only defanged, in a WhatsApp chat outside GAOS.
- Remediation:
  - Screen each entry after step 1 (invisible-character removal) and before steps 2 to 4 (defang, mention, quote). Keep the final screen as well.
  - Add a TC-1078 (c) variant: a credential URL split by a zero-width rune produces no findings in the message.
- Effort: quick-win

### SEC-3 Unicode line and paragraph separators get past the sanitiser and can break out of the quote - Severity: Medium
- Component: `alertSafeText` step 1 and step 4 (§3.3)
- Evidence:
  - Step 1 drops only `unicode.Cf` and control runes (`docs/designs/review-alert-detail.md:119`), as `stripBR53` does (`dashboard/defects.go:282`).
  - `trimField` drops only runes below 0x20 and 0x7f (`dashboard/braintown_consumer.go:769`).
  - U+2028 (Zl) and U+2029 (Zp) are neither `Cf` nor `Cc`, so they survive both. Splitting the input on `\n` does not split on them either.
  - Step 4 claims "no findings line can pass for a GAOS headline or link line" (`:130-131`).
- Attack path: text in the PR leads the agent to emit a separator in the middle of a line. A client that renders it as a line break shows text after it outside the `> ` quote. That lets the attacker forge a line that looks like a GAOS headline or a "card link" line, for example one carrying a bare domain (see SEC-4). The client-side rendering is not verified here. The design's integrity guarantee depends on it, so it counts as an unverified control.
- Remediation:
  - In step 1, also treat `unicode.Zl` and `unicode.Zp` as line breaks (or drop them).
  - Add both runes to TC-1074. Assert that every output line starts with `> ` after splitting on every Unicode line terminator.
- Effort: quick-win

### SEC-4 The link defang is easy to bypass, and the caveat says "links disabled" anyway - Severity: Medium
- Component: `alertSafeText` step 2, caveat line (§3.3)
- Evidence:
  - Only `(?:https?|ftp)://\S+` and `www.\S+` are matched (`docs/designs/review-alert-detail.md:121`).
  - Bare hosts are admitted as a residual risk (`:126-127`, `:352`).
  - The caveat line is `…(links disabled):` (`:133`).
  - How upper-case schemes are rewritten is not specified (`:122` reads "`http` becomes `hxxp`"), and TC-1074 tests only lower case (`:286`).
- Attack path: the attacker controls the text through injection, so they will simply use a form the regex skips: a bare `domain.tld/path`, a shortener without a scheme, `wa.me/…`, or another URI scheme. The mobile client still makes those tappable. The caveat tells the recipient that links are disabled, which makes a phishing tap more likely, not less.
- Remediation:
  - Change the caveat to something true, for example "addresses defanged; do not open any address from this text".
  - Match any `[a-z][a-z0-9+.-]*:` scheme case-insensitively and defang it.
  - Defang every dot in a token of the form `label.label…`, unless the token matches the `path/file.ext:line` shape the contract asks for.
  - Add upper-case and bare-domain rows to TC-1074.
- Effort: small

### SEC-5 Findings still go over a cleartext gateway on "private" addresses, including carrier CGNAT - Severity: Low
- Component: `NotifyReviewAlert` step 4 gate (§3.4)
- Evidence:
  - The gate checks only `publicHTTP` (`docs/designs/review-alert-detail.md:156`).
  - With `GAOS_WA_ALLOW_HTTP=1`, `clearText` is true for loopback, RFC 1918, link-local and CGNAT addresses (`dashboard/wa.go:101-102`, `dashboard/wa.go:193-199`). 100.64.0.0/10 is also an ISP's carrier-NAT range, not only a tailnet's.
- Attack path: someone on the path between GAOS and a cleartext gateway can read the findings. Today such a gateway carries only a headline. The Basic credential already crosses that path, which is why this is Low.
- Remediation: gate on `clearText`, not `publicHTTP`, so findings need TLS. Alternatively, state in §7 that cleartext-private gateways carry findings and that the operator accepts it.
- Effort: quick-win

### SEC-6 The volume and stranger threat model leaves out the existing fork and stranger gates - Severity: Low
- Component: §7 Volume, §3.3 introduction
- Evidence:
  - The design says "a stranger can reliably cause an alert" and describes "a stranger who opens many pull requests" (`docs/designs/review-alert-detail.md:115-116`, `:354-356`).
  - Forks are refused unless `GAOS_PR_ALLOW_FORKS=1` (`dashboard/prflow.go:71-74`, `dashboard/prflow.go:591`, `dashboard/prflow.go:1011`).
  - Authors other than OWNER, MEMBER or COLLABORATOR are refused (`dashboard/prflow.go:486-491`).
  - A burst cap exists (`dashboard/prcap.go`).
- Attack path: by default, the realistic attackers are a collaborator, or third-party text carried in a collaborator's diff. A true stranger can drive the WhatsApp anti-spam lockout (`wa.go:323-325`) only when forks are allowed. As written, the accepted risk is not tied to the setting that decides it.
- Remediation:
  - Cite these gates in §7.
  - State that `GAOS_PR_ALLOW_FORKS=1` reopens the stranger path.
  - Consider headline-only alerts for fork PRs when that setting is on.
- Effort: quick-win

### SEC-7 After a reply is pruned, the recipient holds findings GAOS no longer shows, which breaks the D-128 amendment - Severity: Low
- Component: D-130 register text (§3.9)
- Evidence:
  - The BR-68 D-128 amendment says "a line never holds anything only its recipient may see" (`pustaka/docs/product/brd.html:1313`).
  - The design keeps that true by pointing at the conversation view (`docs/designs/review-alert-detail.md:256-258`).
  - Stored replies can be pruned (`dashboard/prreview.go:521`).
- Attack path: no attacker. After pruning, the only copies of the findings are the PR comment and a phone outside GAOS, so the invariant cannot be checked.
- Remediation: say in D-130 that the PR comment is the record of the findings and that the conversation copy may be pruned. Or amend the D-128 sentence explicitly rather than relying on the conversation view.
- Effort: quick-win

Counts: Critical=0 High=1 Medium=3 Low=3
