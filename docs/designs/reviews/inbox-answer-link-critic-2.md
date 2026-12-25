# inbox-answer-link — critic review, round 2

Reviewer: `gaos-goldfish-critic`. Input: revision 2 of the design document and the rubric paths only.

# Goldfish critic report: `inbox-answer-link.md`, revision 2

**No Blocker.** The strongest argument against the design is about authority. It makes an anonymous bearer's answer the decision of record, and its stated safeguard is that the source says `link`. The push that delivers that decision to the QA tool carries no source at all.

### The push to the QA tool drops the design's main safeguard - Severity: Major
- Affected scope: section 5 risk 3; section 4.8 row 11; section 4.9 last paragraph; section 8
- Finding and rationale:
  - Risk 3 says the control is "that the source is recorded as `link`" and that every display says the name is not verified.
  - A successful answer calls `s.inbox.Kick()`, which pushes it to the QA tool. The webhook body (`dashboard/inbox_worker.go:39-47`) has only `externalId`, `productId`, `status`, `choice`, `optionLabel`, `text` and `answeredAt`. It has no source or actor.
  - BR-57 acknowledges this (`brd.html:1378`): "the webhook is a notification and carries no source".
  - A QA tool that acts on the webhook alone will therefore treat an anonymous link answer like an operator's.
  - The design never mentions this gap. Section 4.9 lists `"answer": true` as the only QA tool change needed. Row 11 adds one documentation sentence about reading `source.kind`, but does not make it a condition.
- Recommendation:
  - Add this as a named risk.
  - Make it a precondition in 4.9: before the QA tool sends `answer: true`, it must read `source.kind` by GET before acting on a pushed decision.
  - Alternatively, add `source` to the webhook body and amend BR-57 to match.

### The answer page will still say no write actions are available - Severity: Major
- Affected scope: section 4.5, script step 2
- Finding and rationale:
  - The script replaces only "the footer's first sentence". The footer (`dashboard/readonly_link.go:297`) reads "Read-only link. Expires X. No write actions are available on this page."
  - With the key present it becomes "This link can answer this question once. Expires X. No write actions are available on this page." That contradicts itself directly below a working form.
  - Risk 2 relies on this footer to warn people that forwarding the link forwards the right to answer.
  - No test or browser step checks the footer.
- Recommendation:
  - Specify the full footer text for the answer state, without the last sentence.
  - Say what the badge and footer become when `roAnswerClose`, or a 409, 403, 404 or 410, removes the form. As written they keep promising an answer that is no longer possible.
  - Add the footer to browser steps A1 and A6.

### BR-57 as amended still contains sentences the change makes false - Severity: Major
- Affected scope: section 4.7, BR-57
- Finding and rationale: the design edits the first sentence and adds one after "it may not name the operator". Two other sentences at `brd.html:1378` stay as they are:
  - "Only the client's actor handle is taken from the request." This is now false, because the typed name also comes from the request.
  - "An identical retry by the same client is accepted again and writes nothing." Section 4.2 "Closed" gives a link answerer the same rule, and section 4.3 narrows the machine rule by kind. The BRD would state neither.
- Recommendation: give replacement text for both sentences in 4.7. For example: "Only the client's actor handle, or the name a link answerer typed, is taken from the request", and "an identical retry through the same channel and by the same actor".

### The secret refusal can point at the wrong field - Severity: Nit
- Affected scope: section 4.2 row 12
- Finding and rationale: the detector runs over `text` and `name`, but the refusal always returns field `text` and "Catatan terlihat memuat rahasia". The name pattern allows letters, digits, `_` and `-` up to 64 characters, so a key-shaped name can pass row 9. The user is then told to fix an innocent note.
- Recommendation: screen the two values separately and return the matching field and message.

### Closing the form discards what the reader typed - Severity: Nit
- Affected scope: section 4.5, step 7 and "The form closes when the item does"
- Finding and rationale:
  - Step 6 promises that nothing typed is lost. A poll that sees another person's answer replaces the whole form, along with a note of up to 4000 characters. A 409 does the same.
  - If the poll closes the form while a POST is in flight and that POST then fails, step 8 writes to `#roAnsErr`, which no longer exists.
- Recommendation: disable the form and keep the note readable, or state the loss as accepted. Say that `roAnswerClose` waits while a submit is in flight and is safe to call twice.

### `answerBusy` adds a refusal without adding safety - Severity: Nit
- Affected scope: section 4.2 row 13; section 4.1 server fields
- Finding and rationale: `AnswerExternal` already serialises writers under the store lock (`dashboard/external_inbox.go:280-294`), and decision 4 relies on that. The extra map makes a concurrent identical retry return 429 `busy`, where the "Closed" rule would have returned 200.
- Recommendation: remove it, or state the specific load it prevents.

### Risk 6 understates the cost of an accepted attempt - Severity: Nit
- Affected scope: section 5 risk 6
- Finding and rationale: row 14 calls `s.mut(r)`, which takes a full store `Snapshot` per call (`dashboard/main.go:182-186`). The cost list omits it.
- Recommendation: add it to the sentence about attempts that pass every check.

### Adding the fragment to an open tab does nothing - Severity: Nit
- Affected scope: section 4.5, script steps 1 and 2
- Finding and rationale: the script reads the fragment once, at load. If the same token's read-only address is already open and the reader adds `#jawab=…`, the browser does not reload, so the form stays hidden. Going from step A2 back to A1 in one tab reproduces this.
- Recommendation: also run the check on `hashchange`.

### The browser procedure misses the refusal and retry paths - Severity: Nit
- Affected scope: section 6, browser procedure
- Finding and rationale: steps 7 and 8 of the script are browser-only behaviour, and no Go test runs them. A1 to A7 never exercise a wrong key, a 409 on submit, or a lost reply followed by a retry.
- Recommendation: add one step for each.

## Checked and sound
- **Origin check:** the gate refuses `Origin: null` on public routes (`dashboard/auth.go:664-667`, `:729-733`). A default-mode `fetch` sends the real origin under `no-referrer`, so choosing script over a native form is correct.
- **Single use:** the store refuses a second or late answer under its write lock (`dashboard/external_inbox.go:287-294`).
- **Read-only links:** the path token cannot yield the key without the server's signing key.
- **Actor separation:** a machine handle cannot contain `/` (`dashboard/api_inbox.go:275`), so `CLIENT/link/ACTOR` cannot collide with one.
- **Route classification:** the existing route tests take their lists from `publicPatterns`, so the new public route needs no edit there.
- **Counts:** 1523, 1342, 1317 and 178 match `README.md:142-144` and `deploy/check-workspace.sh:118-135`. D-179 is the newest decision, so D-180 is free.

Counts: B=0 M=3 N=6
