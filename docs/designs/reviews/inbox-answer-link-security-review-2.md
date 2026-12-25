# inbox-answer-link — security review, round 2

Reviewer: `gaos-goldfish-security`. Input: revision 2 of the design document and the rubric paths only.

# Security review: `docs/designs/inbox-answer-link.md`, revision 2

All paths are relative to `/home/ardi/devel/projects/ardihikaru/my-projects/gaos-inbox-answer-link`.

## What this proposes

- The QA tool may ask, when it mints a read-only link for an open inbox item it asked, for the right to answer that item.
- The link is the existing signed `/ro/<token>` address plus a 43-character answer key in the URL fragment. The key is an HMAC of the token under a separately derived key.
- The page of an open item carries a hidden form. Page script reveals it when a key-shaped fragment is present, and posts key, choice, note and a self-typed name to a new public route, `POST /ro/{token}/answer`.
- "Once" is enforced by the store's rule that an item is answered once, not by per-link state.
- The answer is recorded under a new source kind, `link`, with an unverified name.
- The journey page and its poll now show the option, the note, the channel and that name.

## How the existing system works, per this document

- An outside client asks a question through the machine API. It is answered in the back office or by the asking client with its bearer token.
- `AnswerExternal` accepts the first answer under a lock, and a worker pushes the decision to the QA tool.
- A read-only link is a stateless, time-limited HMAC token in the path. Its page polls a JSON timeline, which today omits the answer.
- The gate applies an origin check to public POST routes.
- `/m` is the precedent for a signed-out, one-time write with a fragment-only token.

## Trust boundaries checked

| Boundary | Authenticates | Authorises | Validates | On failure |
|---|---|---|---|---|
| QA tool to mint route | QA bearer, product scope | asker equals caller, item open | kind, target, status | 4xx, nothing written |
| Public browser to answer route | token HMAC plus answer key | possession only; the person is unverified | rows 4 and 7 to 12 of section 4.2 | 503, the form is kept |
| GAOS to QA tool (webhook) | the outbound token | not applicable | **the source is not carried** (SEC-1) | retries, then gives up |

These held up against the code:

- **IDOR:** the item comes only from the signed token, and mint returns one 404 body for unknown and foreign items.
- **Escalation:** a read-only holder cannot compute the answer key.
- **CSRF:** `crossOriginOK` covers public routes (`dashboard/auth.go:664`), and the key is also required.
- **Replay and races:** the store's lock decides (`dashboard/external_inbox.go:280-295`).
- **Body size and slow bodies:** both are bounded.
- **Source limiter:** it keys on the edge-set `X-Real-IP` (`dashboard/staging.go:276-279`).
- **Identity:** the back office now verifies sessions (BR-55), so the design does not rest on a non-existent identity.

## Findings

### SEC-1 The webhook delivers an unverified link answer with nothing to distinguish it from the operator's - Severity: Medium
- Component: GAOS to QA tool boundary, `dashboard/inbox_worker.go`
- Evidence: `dashboard/inbox_worker.go:39-47` and `:162-163` (the body has no source field). Design `:88` kicks this worker after a link answer. Design `:194` handles it only in documentation, and `inbox_worker.go` is absent from the change list at `:180-198`. `pustaka/docs/guide/qa-sync-api.html:303-308` states the push carries no source.
- Attack path: Anyone holding a forwarded answer link picks "Approve", one of the default options. The QA tool receives the same push it would get for an operator's approval. If it acts on the push without a second GET, an unauthenticated person has made an operator-level decision. Until now an answer without a source came only from a signed-in account or the client's own token, so this change raises the cost of that omission.
- Severity note: Not High, because the published contract already tells the client to read `source.kind`, and the client opts in per link. Whether the QA tool obeys is not verifiable from this repository.
- Remediation: Add the redacted source (`apiSourceOf`) to `inboxAnswerHook`, or at least `sourceKind`. First confirm the receiver tolerates an unknown field. Amend BR-57's "carries no source" and add a test. If the push stays unchanged, list this in section 5 and make "GET the source before acting" a stated precondition for the QA tool sending `answer: true`.
- Effort: small

### SEC-2 The answer key stays in the address bar, although the cited precedent removes it - Severity: Medium
- Component: page script, section 4.5
- Evidence: Design `:29` says "the same pattern" as `/m`. `dashboard/static/confirm.js:17-20` reads the fragment once and removes it from the address bar and history. Design `:147-156` has no such step, and `:216` says the page "cannot prevent" forwarding of the right.
- Attack path: A developer opens the link and copies the address to a colleague or a group "just to look". The recipient can now answer, once, under any name. The key also stays in synced browser history and in screenshots.
- Remediation: Read the key into a script variable, then call `history.replaceState` to drop the fragment before showing the form. If a reload must keep the form, hold the key in `sessionStorage` under the path and clear it on success or closure. Correct risks 2 and 5: only forwarding the original message then passes on the right. Add a browser step that checks the address bar after load.
- Effort: quick-win

### SEC-3 A page that now handles a write credential runs under a CSP with no script restriction - Severity: Medium
- Component: `/ro/{token}` response headers
- Evidence: `dashboard/auth.go:588` (`backOfficeCSP` has no `default-src`, `script-src` or `connect-src`), used at `dashboard/readonly_link.go:450`. Design `:75` keeps the headers as they are. The `/m` precedent has a strict policy at `dashboard/mergeconfirm.go:25-26`.
- Attack path: The page renders client-written questions and options, and will now also render an anonymous person's note and name. No injection was found: templates escape, and the design requires `textContent`. If one escaping mistake is made later, injected script could read the key, answer as the visitor and send data to any origin. It would also run on the back office's origin.
- Remediation: Give the `/ro` page its own policy: `default-src 'none'`, `connect-src 'self'`, `base-uri 'none'`, `form-action 'none'`, `frame-ancestors 'none'`, and a per-response nonce for its inline scripts. Inline `style` attributes are used, so `style-src` needs `'unsafe-inline'`. Assert the header in TC-1534. State in 4.5 that the script inserts server messages with `textContent`.
- Effort: small

### SEC-4 An answer link outlives the credential that issued it - Severity: Medium
- Component: key derivation and revocation, sections 3 and 4.1
- Evidence: Design `:40` derives the key only from the server's signing key and the token. Design `:218` lists the revocation options and does not mention a compromised or rotated QA token. The link lifetime reaches 720 hours (`dashboard/readonly_link.go:28`).
- Attack path: Someone who briefly holds the QA token mints answer links for the open items whose ids they know. The operator rotates the token, which ends their API access. The links still write until each item closes or the link expires. The only broad remedy is rotating the signing key, which also ends every back-office session and every read-only link.
- Remediation: Mix the asking client's current token digest (`apiClient.sum`) into the answer-key derivation, and look that client up when verifying. Rotating the QA token, or removing the client, then voids its answer links without stored state and leaves read-only links working. Also refuse when the client no longer has the product. Otherwise, add this case to risk 4 with an incident step: use the issuance log lines to find and close affected items.
- Effort: small

### SEC-5 The new log line can carry an unvalidated target id - Severity: Low
- Component: logging, section 4.2
- Evidence: Design `:98` logs `<product>/<item>` from row 5 onwards, before the item lookup in row 6. The mint route checks only that `targetId` is non-empty and at most 160 bytes (`dashboard/readonly_link.go:143-151`), not against the pattern at `dashboard/api_inbox.go:37`.
- Attack path: A QA-token holder mints an ordinary read-only link whose target id contains a line break, then posts with a wrong key. The row 5 refusal writes a forged second line into the log that serves as the trail for these anonymous writes.
- Remediation: Log product and item with `%q`. For kind `inbox`, also require `apiInboxID` to match, at mint or before logging. Add the case to TC-1536.
- Effort: quick-win

### SEC-6 The reserved-word check on names is easy to pass and ambiguously specified - Severity: Low
- Component: name rule, section 4.2 row 9
- Evidence: Design `:83` allows all of `\p{Latin}` and refuses four "whole words". Design `:217` says only e-mail addresses and those words are filtered.
- Attack path: An answerer uses full-width Latin letters, an accented letter or a digit in place of a letter, and the name still reads as "operator" on the page and in the back office. "Whole word" is also undefined around `_`, `-` and `.`, so two implementers would accept different names. The "not verified" label limits the harm.
- Remediation: Compare a normalised copy: compatibility-fold, strip diacritics, lower-case, and split on every character that is not a letter or digit. Or restrict letters to an explicit range without full-width forms. Name the separators in row 9 and add these cases to TC-1536. Keep the label as the main control, as the design says.
- Effort: quick-win

Counts: Critical=0 High=0 Medium=4 Low=2
