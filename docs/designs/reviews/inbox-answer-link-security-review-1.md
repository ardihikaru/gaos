# inbox-answer-link — security review, round 1

Reviewer: `gaos-goldfish-security`. Input: the design document and the rubric paths only.

# Security review: `docs/designs/inbox-answer-link.md`, revision 1

## What this proposes

- The asking client can request a signed link (`"answer": true`) for its own open inbox item.
- Anyone holding that link can answer the item once, without signing in, through `POST /ro/{token}/answer`. They type a name that GAOS does not verify.
- The right to answer is a flag under the token's HMAC, so links already issued stay read-only.
- "Once" is enforced by the item's own rule in `AnswerExternal`, not by a per-link record.
- The answer, its channel, the link answerer's name and the note then appear on the public journey and in its poll.

## How the existing system works, per this document

- A client asks a question through the machine API. The operator answers it in the back office, or the client answers it with its own bearer token.
- A worker pushes the decision to the QA tool.
- A QA-scoped client can already mint a time-limited, HMAC-signed, read-only link. It opens a page that polls a timeline.
- These links hold no server state and cannot be revoked one by one. The token sits in the URL path.

## Trust boundaries checked

| Boundary | Result |
|---|---|
| Forged token, or a read-only link upgraded to an answer link | Sound. The flag is signed, and `verifyROToken` checks the signature before parsing (`dashboard/readonly_link.go:85-102`). |
| IDOR | Sound. Product and item come only from the signed payload. |
| Minting for another client's item | Sound. The ownership check answers with the same 404. |
| Replay and races | Sound. The status check and the write share one lock (`dashboard/external_inbox.go:280-310`). |
| Link previews | Sound. GET never writes. |
| Injection | Sound as designed: `html/template` on the server, `textContent` in the script. |
| BR-05 and BR-32 | No new event type and no model dispatch. |
| Operator identity | The gate now verifies sessions (`dashboard/auth.go:668-691`), and the design relies on no unenforceable "operator only" rule. |

## Findings

### SEC-1 The page's own headers make the origin gate refuse the form - Severity: Medium
- Component: public POST route, cross-origin check
- Evidence:
  - Design `:70` and `:87`: the page keeps `Referrer-Policy: no-referrer`, and the design says no CSRF control applies.
  - `dashboard/auth.go:664-667` and `:720-735`: the gate checks the origin on public routes too, and refuses an `Origin` with no host.
  - `dashboard/auth_test.go:447-452`: a null `Origin` must get 403.
  - `dashboard/templates/backoffice.html:2254`: a comment already records this trap.
- Attack path: No attacker gains anything directly.
  - Under `no-referrer`, a browser sends `Origin: null` on a form POST, so every real submission gets 403 before the handler runs.
  - Handler tests that send no `Origin` will pass. Only browser step A4 would show it.
  - The security risk is the late fix: exempting the route or accepting `null` would weaken a check that also protects sign-in.
  - I rate it Medium because it fails closed. **Treat it as a functional blocker anyway: the feature cannot work as written.**
- Remediation:
  - Send `Referrer-Policy: strict-origin` on the answer-link page and on the POST route's HTML responses. The browser then sends a real `Origin`, and the token path never enters a `Referer`.
  - State that `crossOriginOK` is not changed, and correct `:87` to say the gate applies.
  - Add tests: matching `Origin` gives 303; `null` and foreign give 403.
- Effort: quick-win

### SEC-2 The name check tells a signed-out caller which emails have back-office accounts - Severity: Medium
- Component: answer route, `namesOperator`
- Evidence:
  - Design `:76-77`: the name pattern allows `@`, and an account's email gets its own message.
  - `dashboard/api_inbox.go:393-402`: the check looks the value up in the accounts table.
  - `dashboard/auth.go:479-490`: sign-in gives an unknown email the same work and message as a wrong password.
- Attack path: A link holder submits candidate emails as the name, with an invalid choice.
  - The reply says whether each one is an account. The item stays open, so the probe can be repeated without limit.
  - Sign-in's lockout message already hints at this, but only by visibly locking the account. This route is silent.
  - Today only authenticated machine clients can reach the check.
- Remediation:
  - Remove `@` from the allowed characters, so no email reaches the lookup.
  - Use one generic message for every refused name.
  - Test that an account's email and an unknown email get identical replies.
- Effort: quick-win

### SEC-3 Refused submissions are unlimited, and each one takes the store's write lock - Severity: Medium
- Component: public POST route, availability
- Evidence:
  - Design `:188` prices a failed attempt at "one fold of the stream (`ExternalGet`)".
  - `dashboard/external_inbox.go:280-301`: `AnswerExternal` takes the exclusive lock and folds the whole stream before it checks the choice.
  - Design `:80` and `:84`: a separate `ExternalGet` runs first, and the page is rendered again afterwards.
  - `dashboard/main.go:185-191`: `s.mut` adds a snapshot read.
  - `deploy/edge/gaos.conf:45-48`: `/app` has no rate limit. `pustaka/docs/product/decision-log.html:2275` says none was built.
- Attack path: A link holder posts a choice that was not offered, in a loop.
  - Each request costs about three folds, one of them under the exclusive lock, which blocks every reader and writer.
  - The item never closes, so the loop can run until the link expires. The accepted polling risk took only the read lock.
- Remediation:
  - Check the choice and the empty own-words case against the item from `ExternalGet`, before calling the store.
  - Allow one write in flight per item, as `beginWrite` does per token (`dashboard/api_v1.go:386-397`), and add a small cap on refused attempts.
  - Correct the cost in risk 6. Do not cite an edge limit that does not exist as cover.
- Effort: small

### SEC-4 A write credential is placed in the logged URL, although a safer in-house pattern exists - Severity: Medium
- Component: token transport and lifetime
- Evidence:
  - Design `:185-186` accepts the exposure and the lack of revocation.
  - `deploy/traefik/traefik.yml:39`: the access log is on with defaults.
  - `dashboard/auth.go:566-569`: the merge confirmation page carries its token in the request body.
  - Design section 7 (`:215-222`) does not consider that pattern.
- Attack path: Anyone who can read the proxy log, a copy of it, or a shared browser history can answer an open item as anyone.
  - The false answer is final and is pushed to the QA tool at once.
  - The same URL is the one people forward "just to look", so sharing the view also shares the right to answer.
- Remediation:
  - Preferred: put the answer credential in the URL fragment and send it in the POST body, and keep the path token read-only.
  - Otherwise: make the `/app/ro/` log redaction a condition for release, and set a short default lifetime for answer links (for example 24 to 48 hours, not 7 days).
  - In both cases, record the merge-page pattern as an alternative, with the reason if it is rejected.
- Effort: small

### SEC-5 The claim that a link answer cannot look like the operator's is not true - Severity: Medium
- Component: unverified identity
- Evidence:
  - Design `:184` makes the claim.
  - Design `:76` allows any Unicode letter, plus spaces.
  - `dashboard/api_inbox.go:393-402` refuses only the exact word "operator" or an exact account email.
  - Design `:106` prints the name on the journey with no "unverified" mark.
- Attack path: A link holder uses a longer phrase containing "operator", a look-alike letter from another alphabet, or a colleague's name. The public journey and the back office then show that name as the person who decided.
- Remediation:
  - Mark the name wherever it is shown, for example `nama tidak diverifikasi`, in both the journey text and `Phrase()`.
  - Refuse names containing "operator", "GAOS" or "admin" as a word, and names that mix alphabets.
  - Reword risk 2: the control is the `link` source kind and the visible mark, not the name filter.
- Effort: quick-win

### SEC-6 The only unauthenticated answer path leaves no trace of the caller - Severity: Medium
- Component: audit
- Evidence:
  - `dashboard/api_inbox.go:377-381`: the authenticated answer route logs the peer and the forwarded chain "as a lead".
  - Design `:80-85` lists the outcomes with no log line. Design `:55-61` records nothing when a link is issued.
- Attack path: Someone uses a leaked link under a false name. GAOS itself cannot say where the answer came from or when the link was issued. The remaining evidence is the proxy log, which SEC-4 asks to redact.
- Remediation:
  - Log each accepted answer and each refusal with product, item, source kind, peer and trimmed `X-Forwarded-For`.
  - Log each answer link issued with the client, item and expiry.
  - Never log the token, the note or the text that matched the secret detector.
- Effort: quick-win

### SEC-7 A link answer shares its actor label with the QA tool's own answers - Severity: Low
- Component: event attribution
- Evidence:
  - Design `:95` keeps `qa-tools/NAME`.
  - `dashboard/answer_source.go:109-117` builds that label from the client and the actor.
  - `dashboard/api_inbox.go:358-360` treats an answer with the same client, actor, choice and text as the client's own retry.
- Attack path: A name typed on a link gives the same `Event.actor` as a handle reported by the authenticated QA tool. If all four values match, the QA tool also gets 200 for an answer it did not give. The stored source kind still differs, which limits the harm.
- Remediation: Give link answers their own prefix, such as `qa-tools/link/NAME`. Require the source kind to match in the retry comparison.
- Effort: quick-win

### SEC-8 After a refused submission, the form and the poll use wrong addresses - Severity: Low
- Component: 422 and 409 pages
- Evidence:
  - Design `:75` and `:119`: the page is rendered again at `/ro/T/answer`, with an action relative to `/ro/T`.
  - `dashboard/readonly_timeline.go:404`: the poll address is built from the page's own path.
- Attack path: None direct. The corrected form posts to `/ro/T/T/answer` and gets 404, and the poll asks for `/ro/T/answer/timeline` and also gets 404. The person cannot retry, and the token is written into more log lines.
- Remediation: Have the server set the form action and poll address for the page being rendered (`answer` and `timeline` when it is served from the POST route). Test a 422 followed by a successful second submission from that page.
- Effort: quick-win

### SEC-9 BR-57, the rule on who may answer, is not amended - Severity: Low
- Component: trust-model record
- Evidence:
  - `pustaka/docs/product/brd.html:1378` says an answer comes from the back office or a registered machine client. It also says the webhook carries no source, and that a decision is the operator's only when `source.kind` is `gaos`.
  - Design `:45` and `:163` amend only BR-79.
- Attack path: An integrator who acts on the webhook alone could treat an anonymous link answer as an authorised decision. The rule that prevents this would not mention the new source.
- Remediation: Amend BR-57 to add the `link` source, its unverified name and its limits. In the integration page, tell clients to read `source.kind` before acting on a decision.
- Effort: quick-win

### SEC-10 The form parsing rules leave two gaps - Severity: Low
- Component: input handling
- Evidence: Design `:74` sets a 16 KiB body and `r.ParseForm()` but does not say which values are read. Design `:79` allows 4000 characters.
- Attack path:
  - If the handler reads `r.Form`, answer fields can arrive in the query string, and the note then lands in the access log.
  - Percent-encoding can turn 4000 non-ASCII characters into more than 16 KiB, so a valid note gets a bare 400 and is lost.
- Remediation: Read `r.PostForm` only, and require the form content type. Raise the limit to 64 KiB, or state a smaller character limit.
- Effort: quick-win

## Limits of this review

- This was a reading of the design and source only. I ran no code and no browser. SEC-1 rests on standard browser behaviour plus the repository's own comment and test.
- I did not open production stack files, so log retention and who can read the logs are unverified.
- No Critical or High finding is open, so the security criterion does not block approval. SEC-1 and SEC-8 still need fixing before the feature can work.

Counts: Critical=0 High=0 Medium=6 Low=4
