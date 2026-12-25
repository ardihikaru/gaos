# inbox-answer-link — critic review, round 1

Reviewer: `gaos-goldfish-critic`. Input: the design document and the rubric paths only.

The design's core holds: the right to answer is signed into the token, answering is a POST only, and the store's lock enforces a single answer. However, the form it specifies cannot be submitted from a browser. Its retry path is also broken, and it contradicts BR-57 and the published inbox contract in several places.

### Every browser submit is refused as cross-origin - Severity: Blocker
- Affected scope: 4.2 step 1, 4.2 last paragraph (CSRF), 4.5
- Finding and rationale:
  - The page and the answer route keep `Referrer-Policy: no-referrer`. A browser that submits a form POST from such a page sends `Origin: null`.
  - The gate runs `crossOriginOK` on public routes too (`dashboard/auth.go:664`). It refuses an Origin with no host (`dashboard/auth.go:729-733`), so the answer is a 403 before the handler runs.
  - The repository already records this trap: "noreferrer would send Origin: null, which the gate refuses" (`dashboard/templates/backoffice.html:2254`). `dashboard/auth_test.go:447` pins the refusal of a null Origin.
  - `/m` is not a counter-example. It posts by script and its CSP forbids forms (`dashboard/mergeconfirm.go:25-26`).
  - The Go tests in section 6 send no Origin header, so they would pass. Only browser step A4, in phase 3, would show the failure.
  - The "no CSRF token" paragraph never mentions the gate's origin check.
- Recommendation:
  - Use `Referrer-Policy: same-origin` on every response that renders the form, including the 422 and 503 re-renders. Do not loosen `crossOriginOK`.
  - State the exception to the page's current policy, which `dashboard/readonly_link_test.go:108` pins for read-only links.
  - Add test cases that send `Origin` with the same host (accepted) and `Origin: null` (refused), and assert the header on the form page.

### The re-rendered page has a broken form action and a broken poll - Severity: Blocker
- Affected scope: 4.2 steps 6 and 8, 4.5 (`Action`), risk 8
- Finding and rationale:
  - A 422, 409 or 503 is rendered at `/app/ro/T/answer`, not `/app/ro/T`. The relative action `<token>/answer` then resolves to `/app/ro/T/T/answer`, which matches no route.
  - The first correction after any refusal therefore fails and the typed text can be lost. Risk 8 says "nothing is lost".
  - The poll builds its URL from `location.pathname + "/timeline"` (`dashboard/readonly_timeline.go:404`). On the re-rendered page it asks for `/ro/T/answer/timeline`, gets a 404, shows "Tautan tidak lagi tersedia" and stops for good.
  - Opening that address again with GET answers 405.
- Recommendation:
  - Give the action and the poll URL as values that are correct from both addresses. For example, use the public prefix plus `/ro/<token>/...`, or have the handler pass a different relative base for each address.
  - Add a test that takes the action out of a 422 body, resolves it against the POST URL and submits it successfully. Add a refused-then-corrected step to the browser procedure.

### The form stays on the page after the link expires - Severity: Major
- Affected scope: 4.1 step 5, 4.5 "Somebody else answers", 4.2 step 8, TC-1536
- Finding and rationale:
  - The link's expiry is capped at the item's deadline. A token fails when `now > Exp` (`dashboard/readonly_link.go:106`) and an item lapses when `now >= Deadline` (`dashboard/external_inbox.go:180`).
  - For a minted link, the "sudah kedaluwarsa" notice and the 409 expiry page are therefore reachable for about one second. After that the poll gets 410.
  - The script's 410 branch only sets a label and stops (`dashboard/readonly_timeline.go:474`, `:485`), and the design does not change it. The form stays usable, and a submit gets a plain-text 410 that loses the note.
- Recommendation: On 410 and 404 the script must also replace `#roAnswer` with a notice. Say what a POST with an expired link renders. Test the expiry with a token minted by the route, not only a hand-signed one.

### The admin token could issue an answer link - Severity: Major
- Affected scope: 4.1 step 3
- Finding and rationale:
  - The design treats a caller with no client as `ClientQATools` and calls it "the legacy QA token and the admin token". The first half is wrong: the QA token always has a client (`dashboard/api_v1.go:176-179`). Only the admin token has none.
  - The existing rule is that the admin token never answers. The answer route returns 403 for it (`dashboard/api_inbox.go:298-300`), and the published contract says so (`pustaka/docs/guide/qa-sync-api.html:234`, `:297`).
  - As designed, the admin token can mint a link and answer with it, and the record will name `qa-tools`.
- Recommendation: Return 403 when `answer` is true and the caller has no client, and add it to TC-1533. If the operator wants the opposite, record it as a decision that amends D-083. Correct the sentence about the QA token.

### BR-57 is changed but not amended, and the wrong docs page is listed - Severity: Major
- Affected scope: decisions 5 and 7, 4.3, 4.6 rows 9 and 10
- Finding and rationale:
  - BR-57 allows two sources: the back office, or a machine client "with its registered name, kind and origin" (`pustaka/docs/product/brd.html:1378`). An answer by link has an unregistered kind, an empty origin and an actor typed by an anonymous person. It is a third source, yet only BR-79 is to be reworded.
  - The table of source kinds that clients rely on is in `pustaka/docs/guide/qa-sync-api.html:238-245`. That file is not in the change list.
  - Row 10 names `external-tasks-api.html` for "the `answer` field of the mint route", but no page under `pustaka/docs` mentions `readonly-links`. There is no text to extend.
- Recommendation: Amend BR-57 in D-180. Add `guide/qa-sync-api.html` to the change list with a `link` row in the source table, and document the mint route there in full. State why the origin is empty.

### A retry after a lost response tells the person their answer was not sent - Severity: Major
- Affected scope: 4.2 step 8 (409), 4.5 script (b)
- Finding and rationale:
  - If the first POST succeeds and the 303 is lost, or the form is sent twice without script, the second POST gets "Pertanyaan ini sudah dijawab lebih dulu. Jawaban Anda tidak dikirim." That is false, because the recorded answer is theirs.
  - BR-57 says an identical retry by the same client is accepted and writes nothing. The machine route does this (`dashboard/api_inbox.go:358-361`).
- Recommendation: When the closed item has kind `link` and the same name, choice and cleaned text, answer 303 to the page. Add it to TC-1535.

### The refusal of a name reveals which e-mails are back-office accounts - Severity: Major
- Affected scope: 4.2 step 6, risk 2
- Finding and rationale:
  - The name pattern allows `@` and `.`, and `namesOperator` answers with its own message when the name is an account's e-mail (`dashboard/api_inbox.go:393-402`). Anyone holding an open answer link can test e-mail addresses without using the link up, with no rate limit.
  - That e-mail is the sign-in identifier, and the login takes care not to reveal it: an unknown address is checked against a dummy account and gets the same message (`dashboard/auth.go:479-490`).
  - Risk 2 also overstates the protection. Only the exact word "operator" and exact account e-mails are refused, so "Operator GAOS" passes.
- Recommendation: Remove `@` from the pattern, so no e-mail can be entered, and use one message for every refused name. Reword risk 2 to what the check really does.

### The 16 KiB body limit refuses notes the form allows - Severity: Major
- Affected scope: 4.2 step 4, 4.5 (`maxlength="4000"`)
- Finding and rationale:
  - The form is URL-encoded, so one non-ASCII character takes 6 to 12 bytes. A note of 4000 such characters needs 24 to 48 KB. Notes well within the stated limit get a 400.
  - The 400 is not one of the outcomes that re-render the form, so the note is lost.
- Recommendation: Raise the limit to 64 KiB, which other form handlers use (`dashboard/handlers_prs.go:66`). Say what the 400 shows. Test a 4000-character non-ASCII note.

### The repository's own pattern for a public one-time action is not considered - Severity: Major
- Affected scope: risk 3, section 7
- Finding and rationale:
  - The design accepts a write credential in the URL path, and so in the proxy's log, and calls redaction "more urgent" while leaving it out.
  - GAOS already has a signed-out, one-time write page built to avoid this. On `/m` the token travels only in the URL fragment and in request bodies, and there is a limiter per source (`dashboard/mergeconfirm.go:3-6`, `:31-54`).
  - Section 7 does not mention it. This is the strongest argument against the design's thesis that extending the read-only link is the natural choice.
- Recommendation: Add this alternative with a real reason for rejecting it, or adopt part of it. One option is to carry the right to answer in the fragment and post it in the body, while the path keeps the read-only token.

### A refusal during replay shows the wrong message - Severity: Major
- Affected scope: 4.2 steps 7 and 8
- Finding and rationale: While the store replays, `s.mut` returns a handle whose `AnswerExternal` answers `reject(replayRefusal)` (`dashboard/store.go:651-652`). The design maps `ErrRejected` to "Pilih salah satu jawaban, atau tulis jawaban Anda sendiri." The person has made a valid choice and is told, on every try, to make one.
- Recommendation: Check the choice and the empty own-words case in the handler first, and give those the 422. Treat any other rejection as "Belum tersimpan. Coba kirim lagi." with 503. Add a replay case to TC-1536.

### The typed name becomes visible to every link holder, and nobody is told - Severity: Major
- Affected scope: decisions 5 and 6, 4.4, 4.5 hint, risk 7
- Finding and rationale:
  - Risk 7 says the poll only repeats what the holder already saw. That is true of the option and the note, not of the name, which D-178 kept off this page.
  - The name now appears for every holder of any link to the item, including read-only links already handed out. The form's hint says only "Dicatat bersama jawaban."
- Recommendation: Change the hint to say the name is shown to anyone with a link to this question. State the new disclosure in risk 7 and in D-180.

### The redirect must not use http.Redirect - Severity: Nit
- Affected scope: 4.2 step 8
- Finding and rationale: `http.Redirect` turns a relative target into an absolute path from the request path. The proxy has already stripped `/app`, so `../T` would become `/ro/T`. The design gives the right header value but does not warn about the usual helper.
- Recommendation: Say that the handler sets `Location` itself and then writes 303.

### Risk 6 understates the cost of a request - Severity: Nit
- Affected scope: risk 6
- Finding and rationale: The design counts one fold of the stream for a failed attempt. An attempt that reaches the store also costs a snapshot (`dashboard/main.go:185-191`), a second fold under the write lock, and another `ExternalGet` to re-render the page. The server sets only a header timeout (`dashboard/main.go:796-800`), so a slow body has no deadline.
- Recommendation: Correct the figure, and set a 30-second read deadline as `apiDecodeLimit` does (`dashboard/api_v1.go:409`).

### Section 4.3 has no test - Severity: Nit
- Affected scope: 4.3, section 6
- Finding and rationale: No test checks the phrase "through an answer link by NAME" or that the kind `link` is reserved. Reserving it also drops any existing client of that kind at boot, which the design does not say.
- Recommendation: Extend the existing phrase table (`dashboard/answer_source_test.go:439`) and the clients-file test. Add a line about checking the clients file before the deploy.

### Text left behind that will be false - Severity: Nit
- Affected scope: 4.5, 4.6 rows 1 and 3
- Finding and rationale: The design changes the badge and the footer only. The tab title still says "GAOS Read-Only" (`dashboard/readonly_link.go:199`). File comments still say "The route is GET-only" (`dashboard/readonly_link.go:8`) and "no name, no note, no answer" (`dashboard/readonly_timeline.go:6-7`).
- Recommendation: List these in rows 1 and 3, and decide the title of an answer page.

**Checked and sound:**
- The omitted token field keeps old links valid and read-only.
- `AnswerExternal` refuses a second answer under the lock, as claimed.
- The test and case counts match `README.md:142-144` and `deploy/check-workspace.sh:119`.
- D-180 is the next free decision number.

Counts: B=2 M=10 N=4
