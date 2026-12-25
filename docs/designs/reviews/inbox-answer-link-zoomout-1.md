# inbox-answer-link — zoom-out review, round 1

Reviewer: `gaos-goldfish-zoom-out`. Input: the design document and the rubric paths only.

# Zoom-out review: An answer link for an inbox item (revision 1)

**Paraphrase.** The QA tool can request a signed link that carries a right-to-answer flag. A developer with no account opens the link, submits a form once, and the answer goes through the existing `AnswerExternal` path. The journey stepper then shows the answer.

**Overall.** The architecture is the right size. It adds one flag in the signed token and uses the store's existing single-answer rule, with no table of used tokens. The two Blockers are in the browser path, and the planned Go tests would not catch either one.

### Every real form submit is refused with 403 before the handler runs - Severity: Blocker
- Affected scope: 4.2 step 1 (`Referrer-Policy: no-referrer`), 4.2 "There is no CSRF token", 4.5 "The form posts with no script", section 6
- Simplicity rationale:
  - The design never mentions the existing gate. `gateServe` applies `crossOriginOK` to every non-bearer route, public ones included (`dashboard/auth.go:664-667`).
  - The page is served with `Referrer-Policy: no-referrer` (`dashboard/readonly_link.go:451`). Under the Fetch standard, a form POST from such a page sends `Origin: null`.
  - `crossOriginOK` parses `null`, finds an empty host and returns false (`dashboard/auth.go:729-733`). The user gets "cross-origin request refused" and the feature does not work.
  - `httptest` requests carry no `Origin`, so TC-1533 to TC-1536 would pass. Only browser step A4 would show the failure.
  - This is derived from the code and the standard. I did not run a browser.
- Recommendation:
  - Serve pages that contain the form with `Referrer-Policy: same-origin`, on both the GET and the re-rendered responses. This is the gate's own default (`dashboard/auth.go:662`) and still sends no referrer to another origin. Do not loosen `crossOriginOK`.
  - State that the gate's origin check applies to this route.
  - Add assertions to TC-1534 and TC-1535: the header value on a form page, a POST with a matching `Origin` that succeeds, and a foreign `Origin` that gets 403.

### The re-rendered 422, 409 and 503 pages have broken relative URLs - Severity: Blocker
- Affected scope: 4.2 steps 6 and 8, 4.5 `Action` ("`<token>/answer`, relative to /ro/<token>"), section 5 risk 8
- Simplicity rationale:
  - Refusals render the page at `/ro/T/answer`, not `/ro/T`. The action `T/answer` then resolves to `/ro/T/T/answer`, which matches no route. After one refusal, the corrected form cannot be sent, so the claim "nothing is lost: the form is refilled" is false.
  - The stepper builds its poll address from `location.pathname + "/timeline"` (`dashboard/readonly_timeline.go:404`). On these pages it asks for `/ro/T/answer/timeline`, gets 404, shows "Tautan tidak lagi tersedia" and marks itself stale (`:475`, `:485`).
- Recommendation:
  - Give the view one page-relative base for both addresses: `T` on the GET page and `../T` on the POST response. Use it for the form action and as a data attribute that the poll reads.
  - Add a test that resolves the action of a 422 page against `/app/ro/T/answer` and submits it again. Add a browser step: refused submit, correct it, submit.

### Capping the link at the deadline makes the expiry behaviour unreachable - Severity: Major
- Affected scope: decision 2, 4.1 step 5, 4.2 step 8 (expired 409), 4.5 "Somebody else answers", TC-1536
- Simplicity rationale:
  - The cap duplicates a rule the store already enforces. `AnswerExternal` refuses a lapsed item under its lock (`dashboard/external_inbox.go:290-294`).
  - With `exp = min(exp, Deadline)`, the token dies at the deadline (`dashboard/readonly_link.go:106`). A late submit gets a plain-text 410 and the typed text is lost.
  - The poll also gets 410 and stops, so it never receives `expired` and the form stays on screen. The two "kedaluwarsa" notices are effectively dead text.
  - A test that signs its own token with a later expiry would pass and hide this.
- Recommendation: drop the cap. The right to answer still ends at the deadline because of the store, and the holder sees the expired journey and the designed notice. If the cap stays, remove the expired branches and define what the form does on a 410 poll.

### BR-57 is contradicted and not in the change list - Severity: Major
- Affected scope: decision 7, 4.3, 4.6 rows 9 and 10
- Simplicity rationale:
  - BR-57 says every answer comes from the back office or from "a machine client with its registered name, kind and origin" (`pustaka/docs/product/brd.html:1378`). A `link` answer is neither: its kind is not the client's registered kind, and a person typed the name into a public page. The design amends only BR-79.
  - Two published pages are also missed. `pustaka/docs/integrations/webhooks-and-clients.html:52` lists the reserved kinds as only `gaos` and `qa-tool`. `pustaka/docs/guide/qa-sync-api.html:265-307` is the QA tool's own contract for `source` and for answering.
- Recommendation: amend BR-57 in D-180 with the third source. Keep its rule that only `source.kind` `gaos` is the operator's decision. Add both pages to row 10.

### The redirect must not use the standard helper - Severity: Major
- Affected scope: 4.2 step 8, "303 with `Location: ../<token>`"
- Simplicity rationale: Go's `http.Redirect` rewrites a relative target to an absolute path based on `r.URL.Path`. Behind the prefix-stripping proxy that gives `/ro/T` without `/app`, which is the case the design wants to avoid. An implementer would normally reach for that helper.
- Recommendation: say that the handler sets the `Location` header itself and calls `WriteHeader(303)`. TC-1535 should assert the exact header value.

### The ownership check re-derives existing helpers for a case that is nearly closed - Severity: Nit
- Affected scope: 4.1 step 3
- Simplicity rationale: `askerOf(cl)` already returns exactly the `name` described (`dashboard/api_inbox.go:134-139`). The route needs `scopeQA`, and registry clients sit below it (`dashboard/api_v1.go:38-43`, `:343`), so the caller is always the QA tool or the admin token. The check is still useful, because the QA token could name another client's item.
- Recommendation: write `name, _ := askerOf(cl)` and say that only `qa-tools` items can have an answer link today. Do not use `ownsItem`: it lets the admin token through for any item (`dashboard/api_inbox.go:143-145`).

### The form section drops below design altitude - Severity: Nit
- Affected scope: 4.4 template bullets, 4.5
- Simplicity rationale: CSS values, the Go struct and element-level markup take more space than the browser and gate data flow, which is where both Blockers are.
- Recommendation: keep the fields, states, messages and accessibility rules. Leave `max-height: 14em` and similar values to the implementation, and use the space for a short table of each response, its URL and how its links resolve.

### Stale statements in the touched files are not listed - Severity: Nit
- Affected scope: 4.6 rows 1 and 3, 4.7 phase 1
- Simplicity rationale:
  - `dashboard/readonly_link.go:8` says the route is GET-only, and `dashboard/readonly_timeline.go:5-7` says a step has "no name, no note, no answer". Both become false.
  - The page title still starts with `GAOS Read-Only` on an answer link (`dashboard/readonly_link.go:199`).
  - The phase 1 test filter does not name the answer-source tests, although phase 1 changes `Phrase()`.
- Recommendation: add the two comments and the title to the rows, and run the whole `dashboard/` suite in phase 1.

## Checked and solid
- **Reuse:** `AnswerExternal`, `inboxText`, `secretInStrings`, `namesOperator`, `Kick` and `mut` exist and behave as described. I found no existing public answer form to reuse.
- **Single use:** the item's own rule is enough, and rejecting a used-token table is right.
- **Alternatives:** they are fairly stated, and each rejection has a reason.
- **Arithmetic:** four new tests give 1342 + 4 = 1346 Go tests, and one decision gives 178 + 1 = 179. Both starting figures match `deploy/check-workspace.sh:119` and `:135`. I did not confirm the registered-case base of 1523, because its cited source is under `.claude/`, which I may not open.

Counts: B=2 M=3 N=3
