# Security review: hide-pr-secrets

## What this proposes

GAOS will replace values that look like secrets with `***` in a pull request's title, description and diff before it builds the reviewer's packet. A new pure function, `maskSecrets`, does this with four ordered rules: private-key blocks, known token shapes, assignments at the start of a line, and assignments inside a line. The reviewer gets a notice with the count. `Screen` is unchanged and runs on the masked text. A detected secret in a pull request therefore no longer blocks the review; it is hidden and the review continues.

## How the existing system works, per this document

The pull request text is one context part of the packet. `Screen` refuses the whole dispatch if any detector matches. `env-assignment` is anchored to the start of a line, so it fires on unchanged diff lines but misses lines that start with `+` or `-`. I confirmed both in `dashboard/egress.go:366-367`.

## Findings

### SEC-1 Masking the BEGIN line disarms the only key detector while key material can remain - Severity: Critical
- Component: rule 1, egress boundary to the model provider
- Evidence: `docs/designs/hide-pr-secrets.md:34-36`; `dashboard/egress.go:359-360` (the detector matches only the BEGIN line); `docs/designs/hide-pr-secrets.md:77` ("True today as well")
- Attack path: Today any BEGIN line refuses the dispatch. After this change the BEGIN line is gone, so `Screen` cannot see key lines that rule 1 leaves behind. No attacker is needed:
  - **Key rotation.** When the END line also differs (for example, a changed newline at the end of the file), the diff reads: unchanged BEGIN, removed old body, removed END, added new body, added END. Hiding stops at the removed END, so the **new, live** key body is sent.
  - **Several hunks.** Hiding stops at `@@`. If BEGIN is in one hunk and more of the body is in the next, that body is sent.
  - **False file header.** A removed line whose content is `-- x (y)` renders as `--- x (y)` and ends the block early.

  The leftover text is also stored as the prompt record (BR-41). This is a regression from refusal to exposure, not an existing gap.
- Remediation:
  - Track the removed and added sides separately. A `-` END closes only the old side, and a `+` END only the new side.
  - Carry an open key across `@@` to the end of that file.
  - Mask per file from `ghFile`, before `renderDiffN` joins the files, instead of recognising headers in the text.
  - If a key is not closed on each side, leave the BEGIN line in place so `Screen` still refuses.
  - Add all three cases to TC-1539 and TC-1540.
- Effort: small

### SEC-2 A pull request author can hide code from the reviewer - Severity: High
- Component: rules 1 and 3, review integrity
- Evidence: `docs/designs/hide-pr-secrets.md:34-36,39-41,51-53`
- Attack path: The author controls what gets masked.
  - A comment holding a BEGIN marker at the top of a new file has no END, so it hides the rest of the hunk. For a new file, that is the whole file.
  - Rule 3 hides **everything** after the separator. Any statement that starts with a name containing `token` or `secret` loses its right-hand side, including function calls and further statements on the line.

  The notice then tells the reviewer never to report `***` as broken code.
- Remediation:
  - Hide key lines only when they have the shape of PEM content (base64 or PEM headers). Stop at the first line that does not, and let `Screen` refuse if the block is malformed.
  - In rule 3, hide only a literal value (a quoted string or one unbroken token). Keep calls, operators and anything after the value.
  - Tell the reviewer to report a hidden region that it cannot judge.
- Effort: small

### SEC-3 A review of hidden text can still be recorded as "clean" - Severity: High
- Component: verdict, merge gate, clearing of blocks
- Evidence: `dashboard/reviewverdict.go:57-70`; `dashboard/prflow.go:1040-1043` (`Whole` is computed from the raw files); `dashboard/repository_pr_watch.go:59`; `dashboard/rereview.go:757-770`; not mentioned in `docs/designs/hide-pr-secrets.md:58-63`
- Attack path: `verdictPartial` exists for "the AI did not see the whole change". Masking does not affect `Whole`, so a review of masked code can return `verdictClean`. That verdict feeds the merge gate, posts "No issues found", and can help clear an earlier change request. With SEC-2, an author can hide a defect and still get a clean verdict. A person still clicks Merge, but relies on a false statement.
- Remediation: Keep the hidden count in `prContext`. Return `verdictPartial` when a value was hidden on a `+` line or a key block was hidden. Apply the same rule in `planBlocks`. Add both files to the "Where" table, with a test.
- Effort: small

### SEC-4 A newly committed secret no longer reliably reaches a person - Severity: High
- Component: the L-4 control being replaced
- Evidence: `docs/designs/hide-pr-secrets.md:51-53,81-82`; `dashboard/prreview.go:866-898`
- Attack path: Today a recognised token on an added line blocks the card, and a person sees it. After the change, detection depends on the model reporting it "when a policy covers it". Without a covering policy the instruction asks for nothing. The only other trace is a count in the log. The secret can be merged with a clean review.
- Remediation: Have `maskSecrets` also return the count on added lines. When it is above zero, GAOS itself should tell the operator, giving file and line but never the value, and the verdict should not be clean. Do not make this depend on the model or the catalog.
- Effort: small

### SEC-5 Masking a match can leave the rest of the credential, and `Screen` no longer refuses it - Severity: High
- Component: rules 2, 3 and 4
- Evidence: `docs/designs/hide-pr-secrets.md:37-38,43-45`; `dashboard/egress.go:366-367,375,384`
- Attack path: A detector match today is a tripwire for the whole packet. Used as a replacement range, it covers only the match:
  - `basic-auth-url` stops at the first `@`, so the tail of a password containing `@` is sent.
  - An AWS key id is hidden, but a secret key beside it without a recognised name (a CSV row, positional arguments) is sent.
  - A quoted value that continues on the next line loses only its first line.
  - Rule 4 stops at `$`, `&`, `(` and similar characters, so the tail of such a password is sent. This one was already sent today, but it would now be counted as hidden.
- Remediation:
  - For a URL, hide up to the last `@` before a blank, quote or `/`.
  - When an AWS key id matches, hide the other long tokens on that line and the adjacent lines.
  - Continue an unclosed quote to its end, or leave the line unmasked so `Screen` refuses.
  - Add a test for each case.
- Effort: small

### SEC-6 Diffs of credential files get no special handling - Severity: Medium
- Component: file-name rules
- Evidence: `dashboard/egress.go:391-412` (`isEnvFile`), `dashboard/egress.go:512-526` (applies to `KindRepo` only); `dashboard/prreview.go:556` (the diff is `KindContext`); `docs/designs/hide-pr-secrets.md:77-78`
- Attack path: A pull request that touches `.env`, `.netrc`, `.npmrc` or `*.key` sends its content. Names such as `DB_PASS`, or a `.netrc` password separated by a blank, match no rule. The gap exists today, but this change is where the file name is available.
- Remediation: When `isEnvFile(filename)` is true, hide the content of every line in that file's patch and keep the diff markers. This follows naturally from masking per file (SEC-1).
- Effort: quick-win

### SEC-7 Encrypted and PGP private keys match neither the mask nor the egress pass - Severity: Medium
- Component: `private-key-block` detector, reused by rule 1
- Evidence: `dashboard/egress.go:359-360`; `docs/designs/hide-pr-secrets.md:25-26,34`
- Attack path: The pattern has no `ENCRYPTED` variant. It also requires `PRIVATE KEY-----`, while real PGP armour ends in `PRIVATE KEY BLOCK-----`. Both kinds are sent whole. The second layer cannot catch this because it uses the same pattern.
- Remediation: Accept any label before `PRIVATE KEY` and an optional ` BLOCK` after it, in the shared detector. Say in the design that the egress table changes.
- Effort: quick-win

### SEC-8 Common secret forms are missing from the stated residual risk - Severity: Medium
- Component: rules 3 and 4
- Evidence: `docs/designs/hide-pr-secrets.md:43-45,77-78`
- Attack path: These forms are sent and are not listed as known gaps:
  - a quoted passphrase with blanks inside a line
  - an unquoted value after ` = ` inside a line
  - `Authorization: Bearer <value>`
  - `--password <value>`
  - names using `PASS`, `PWD` or `CREDENTIAL`
- Remediation: Allow blanks inside a quoted value. Add a bearer rule, a command-flag rule and the missing words. List whatever remains under Risks.
- Effort: small

### SEC-9 The measurement does not cover the proposed rules - Severity: Medium
- Component: evidence for the accepted risk
- Evidence: `docs/designs/hide-pr-secrets.md:19-20,39-45,79`; `dashboard/egress.go:367`
- Attack path: The figure of 2 lines in 35,533 is for the `env-assignment` shape. That shape needs six unbroken characters straight after one separator, so it does not match `token := newToken(ctx)`. Rule 3, as written, matches that line, and also allows `.` and `-` in names. Rule 4 was not measured. The claim that hiding "costs almost no readable code" is therefore unsupported, and SEC-2 depends on it.
- Remediation: Run the finished `maskSecrets` over the same 60 pull requests. Report hidden lines per rule, and how many were code rather than secrets.
- Effort: quick-win

### SEC-10 The notice can be imitated by the pull request - Severity: Low
- Component: reviewer prompt
- Evidence: `docs/designs/hide-pr-secrets.md:51-54`; `dashboard/prreview.go:549-552`
- Attack path: The notice appears only when something was hidden, and it sits inside the part headed as untrusted data. An author can write the same sentence and literal `***` in the description to excuse broken code. When GAOS hid nothing, no genuine line contradicts it.
- Remediation: Always state the count, including zero. Put the notice in a GAOS-authored part such as `task.md`, and say that any similar sentence in the pull request is untrusted.
- Effort: quick-win

### SEC-11 The review backtest changes behaviour without being listed - Severity: Low
- Component: `reviewbacktest.go`
- Evidence: `dashboard/reviewbacktest.go:255-263`; `docs/designs/hide-pr-secrets.md:58-63`
- Attack path: The backtest calls `prPacketParts` and then `Screen`. Cases that were refused will now produce prompts, so any leftover from SEC-1 or SEC-5 also leaves by this path.
- Remediation: List the backtest as affected and add a masked case to it. Update the comment at `dashboard/prreview.go:542-544`, which still says a secret in the diff refuses the dispatch.
- Effort: quick-win

## Checked, no finding

- Logging only the count, never which value was hidden, is consistent with the `Finding` rule (`dashboard/egress.go:248-258`).
- Masking inside `prPacketParts` keeps `Screen` as the last step, so the `Cleared` type guarantee still holds.
- Keeping the line count and diff markers leaves inline-comment anchors valid, because they come from the raw files.

I did not run any code. The leak paths come from reading the design's rules against the detector table.

Counts: Critical=1 High=4 Medium=4 Low=2

## Triage of both reports (author)

CR critic, SEC security. The other three lenses and the canary were not run: the change is one filter on one part.

| Finding (reports) | Severity | Disposition | Note |
|---|---|---|---|
| Hiding a key's first line lets the rest out (CR-2, SEC-1) | Blocker | PROPOSE FIX | keys and known tokens are not hidden; they refuse as before |
| A review of hidden code counts as clean (CR-1, SEC-3) | Blocker | PROPOSE FIX | an added hidden value makes the change not whole |
| An author can hide code (SEC-2, CR-3) | High | PROPOSE FIX | in a source file only a quoted text goes |
| Nobody is told (CR-5, SEC-4) | Major | PROPOSE FIX | the posted review and the default recipient, by GAOS |
| Part of a credential stays (SEC-5) | High | PROPOSE FIX | shapes refuse; an open quote and a bare value go to the end of the line |
| The review that shows the fix is held (CR-4) | Major | PROPOSE FIX | `screenBody` accepts `${NAME}` |
| The notice can be forged (CR-6, SEC-10) | Major / Low | PROPOSE FIX | a part of its own. A count of zero: DECLINE, it would change every packet for a sentence the reviewer already treats as data |
| The second layer is empty (CR-8) | Major | PROPOSE FIX | the shapes are its job now |
| No owner for the log line (CR-9) | Major | PROPOSE FIX | hidden in `readContext` |
| Rules left open (CR-10) | Major | PROPOSE FIX | the test table is the contract |
| Measurement (CR-3, SEC-9) | Major | PROPOSE FIX | repeated with the finished functions |
| Encrypted and PGP keys (SEC-7) | Medium | PROPOSE FIX | the shared detector |
| Common forms missing (SEC-8) | Medium | PROPOSE FIX | blanks in quotes, bearer, pass and pwd; the rest is under Risks |
| Credential files (SEC-6) | Medium | DECLINE | a gap of today, listed under Risks |
| Change list, backtest, anchors (CR-7, CR-11, SEC-11) | Major / Nit | PROPOSE FIX | TC-1246 stays true: its token still refuses |
