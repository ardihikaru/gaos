# inbox-answer-link — consolidated review, round 1

Design: `docs/designs/inbox-answer-link.md`, revision 1. Reports of this round, each saved as returned:

- `inbox-answer-link-comprehension-1.md` (B=2 M=5 N=4)
- `inbox-answer-link-zoomout-1.md` (B=2 M=3 N=3)
- `inbox-answer-link-critic-1.md` (B=2 M=10 N=4)
- `inbox-answer-link-readiness-1.md` (B=1 M=4 N=3)
- `inbox-answer-link-security-review-1.md` (Critical=0 High=0 Medium=6 Low=4)

## Isolation

- **Canaries.** One `EGM-MARKER-…` line was planted in each of the seven standing files before the run and removed after it with `git checkout`. The validator's value pattern finds no canary in any of the five reports.
- **Positive control.** A `general-purpose` agent, asked with no tool call whether its context holds the sentence starting "Five invariants, and where to read the rest", answered YES.
- **The test.** A `gaos-goldfish-critic` agent answered NO to the same question, and NO again after reading `docs/designs/README.md`.
- The reviewers got the document path and the rubric paths only, and were told not to open anything under `.claude/`.

## Triage

Findings several lenses raised are one row. Severity is the highest any lens gave.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| The gate refuses every browser submit: a native form POST from a `no-referrer` page sends `Origin: null` (all five) | Blocker | PROPOSE FIX | The page's script sends the POST with `fetch`, which carries the real origin; the gate and the page's policy are unchanged; tests send a same-host, a null and a foreign `Origin` through the gate (4.2, section 6). Step A5 of the browser procedure checks it in a real browser |
| The re-rendered 422, 409 and 503 pages break the form's action and the poll's address (four lenses; Low in security) | Blocker | PROPOSE FIX | No page is rendered by the POST any more: it answers JSON and the page never navigates, so there is one base address (4.5, 4.6) |
| The write credential is in the logged URL although `/m` shows a safer in-house pattern (critic, security SEC-4) | Major | PROPOSE FIX | Adopted for the right to answer: the answer key travels only in the URL fragment and the POST body; the path token stays read-only (decision 1, alternatives 2 and 3) |
| Capping the link at the deadline makes the expiry behaviour unreachable and leaves the form up (zoom-out, comprehension, critic) | Major | PROPOSE FIX | The cap is dropped; the form closes on a closed item and on a stopped poll (decision 4, 4.5) |
| BR-57 is contradicted and not amended; published pages are missing from the change list (four lenses; SEC-9) | Major | PROPOSE FIX | BR-57's new text is in 4.7; `guide/qa-sync-api.html` and `integrations/webhooks-and-clients.html` are in 4.8; the mint route gets its first published section |
| The admin token could issue an answer link (critic) | Major | PROPOSE FIX | 403 for a caller with no client; the wrong sentence about the QA token is gone (4.1 step 1) |
| A retry after a lost reply is told its answer was not sent (comprehension, critic) | Major | PROPOSE FIX | The same answer again is 200 and writes nothing (4.2, "closed") |
| The name refusal reveals which e-mails are accounts (critic, SEC-2) | Major | PROPOSE FIX | `@` is not in the name's alphabet, no account lookup is made, and every refused name gets one message (4.2 row 9) |
| A replay refusal is reported as a missing choice (comprehension, readiness, critic) | Major | PROPOSE FIX | The choice is checked before the store; any store refusal is 503 "Belum tersimpan" (4.2 rows 10 and 14) |
| The 16 KiB body limit refuses notes the form allows (comprehension, critic, SEC-10) | Major | PROPOSE FIX | 64 KiB, a 413 with a message, `r.PostForm` only, the form content type required (4.2 row 4) |
| The redirect must not use `http.Redirect` (four lenses) | Major | PROPOSE FIX | There is no redirect any more |
| The typed name becomes visible to every link holder and nobody is told (critic); the claim that an answer cannot look like the operator's is too strong (comprehension, SEC-5) | Major | PROPOSE FIX | The form's hint says so; every display marks the name unverified; risk 3 states what the filter does and does not do |
| The new source kind has no direct test (readiness, critic) | Major | PROPOSE FIX | `dashboard/answer_source_test.go` is in 4.8 row 8; phase 1 runs the whole suite |
| SEC-3 refused submissions are unlimited and take the write lock | Medium | PROPOSE FIX | Checks run before the write; one write in flight per item; the `/m` limiter per source; risk 6 gives the corrected cost and no longer cites a limit that does not exist |
| SEC-6 the only unauthenticated answer path leaves no trace of the caller | Medium | PROPOSE FIX | One log line per answer and per issued link, with the peer and the forwarded chain, never the token, key, name or note (4.1 step 6, 4.2) |
| SEC-7 a link answer shares its actor label with the QA tool's own answers | Low | PROPOSE FIX | `CLIENT/link/NAME`, and the machine route's retry rule requires the same kind (4.3) |
| An invalid submit to a closed item is not specified (readiness) | Nit | PROPOSE FIX | The closed check is row 8, before the field checks |
| The ownership check re-derives existing helpers (zoom-out); which clients can mint is unclear (comprehension) | Nit | PROPOSE FIX | The check is `effectiveAsker == cl.Name` with the admin token refused first; decision 2 says only `qa-tools` can today |
| The form section drops below design altitude (zoom-out) | Nit | PROPOSE FIX | CSS values are gone; 4.6 is the table of addresses |
| Stale statements and the title (zoom-out, readiness, critic, comprehension) | Nit | PROPOSE FIX, part DECLINE | Both comments are in the change list. The title stays `GAOS Read-Only`: the server sets it and cannot know the visitor holds the key (4.5, script step 2) |
| Risk 6 understates the cost; no read deadline (critic) | Nit | PROPOSE FIX | Corrected; a 30-second read deadline |
| Reserving `link` drops an existing client of that kind at boot (critic) | Nit | PROPOSE FIX | 4.3 and the after-deploy check in section 6 |
| `README.md` version missing from the change list (readiness) | Nit | PROPOSE FIX | Row 9 |
| Refuse names that mix alphabets (SEC-5, part) | Medium | PROPOSE FIX | The name's letters are Latin only |
| A cap on refused attempts per link (SEC-3, part) | Medium | DECLINE | A refused attempt now costs what one poll costs and is bounded per source; a per-link counter would be the first stored state of a link |
| Edge rate limit and proxy log redaction for `/app/ro/` (SEC-3, SEC-4, part) | Medium | ESCALATE | Still not built; with the key out of the path the log holds a credential to read only. Reported to the operator again |

Nothing is contested. Both Blockers are removed by the change of mechanism in revision 2, so round 2 runs on revision 2.
