# inbox-answer-link — comprehension review, round 1

Reviewer: `gaos-goldfish-comprehension`. Input: the design document and the rubric paths only.

## What this proposes

1. The signed read-only link token gains an optional "may answer" flag. Tokens without it are unchanged and stay read-only.
2. The mint route accepts `answer: true`. It works only for an inbox item, only for the client that asked it, and only while the item is open. The link's expiry is capped at the item's deadline.
3. A new public route, `POST /ro/{token}/answer`, takes a choice, a note and a self-declared name. It checks them, calls the existing `AnswerExternal`, nudges the delivery worker and redirects to the page. "Once" comes from the item being answerable once; no per-link state is stored.
4. A new source kind, `link`, marks these answers.
5. The "answered" step now shows the option, the channel, the name (link answers only) and the note. This applies to the page and to the poll, and amends D-178 and BR-79.
6. The page gains a form, which the poll script removes when the item closes.
7. The rest is four new tests, three amended tests, a browser procedure and docs. The QA tool's side is a separate change.

## How the existing system works, per this document

- An outside client asks a question. It is answered in the back office or through the client's own API call. GAOS pushes the answer to the QA tool.
- Read-only links are stateless HMAC tokens that open one item without a login. The inbox page has a polled stepper that currently hides the answer.
- `AnswerExternal` refuses a second or late answer under the store lock.

I could paraphrase every section. The cited code locations I opened match, apart from the behaviours below.

## Findings

### The existing origin gate refuses every browser submit of the form - Severity: Blocker
- Affected scope: 4.2 step 1 (`Referrer-Policy: no-referrer`), the CSRF paragraph of 4.2, 4.5
- Finding: The design never mentions the gate's cross-origin check.
  - Public routes also pass through `crossOriginOK` (`dashboard/auth.go:664`, `:720-736`). It refuses a non-GET request whose `Origin` has no host.
  - A form posted from a page served with `no-referrer` sends `Origin: null`. The repository already records this at `dashboard/templates/backoffice.html:2254`: "noreferrer would send Origin: null, which the gate refuses". `dashboard/auth_test.go:447` asserts the 403 for a null Origin.
  - Each real submit would therefore get "cross-origin request refused" before the handler runs. Go tests that send no `Origin` header would still pass.
- Recommendation: Describe the gate, and serve any page that carries the form with `Referrer-Policy: same-origin`. That sends no Referer to another origin. Do not exempt the route from the gate. Add a test that posts with a same-host `Origin`, one with `Origin: null` (403), and one that checks the form page's header.

### Relative URLs break on the re-rendered 422, 409 and 503 pages - Severity: Blocker
- Affected scope: 4.2 steps 6 and 8; 4.5 (`Action`); 4.4 (the poll)
- Finding: These pages are rendered at `/app/ro/T/answer`, not `/app/ro/T`.
  - The action `<token>/answer` then resolves to `/app/ro/T/T/answer`, so correcting an error and resubmitting gives a 404.
  - The stepper builds its poll URL from `location.pathname + "/timeline"` (`dashboard/readonly_timeline.go:404`). It polls `/ro/T/answer/timeline`, gets a 404, shows "Tautan tidak lagi tersedia" and stops.
  - This defeats the stated "the form refills after a refused submit".
- Recommendation: Use prefix-aware absolute URLs for both the action and the poll (`sitePrefix(r)`, as used at `dashboard/cardlink.go:68`), or specify the correct relative form for each location. Add a test and a browser step: refused submit, correct it, resubmit successfully, with the poll still running.

### At the deadline the page and the link give the wrong result - Severity: Major
- Affected scope: 4.1 step 5; 4.2 step 8 (expired); 4.5 "Somebody else answers"; TC-1536
- Finding: The token expires no later than the item's deadline.
  - After that moment the poll returns 410 and the script takes its "stop" path (`dashboard/readonly_timeline.go:474`, `:485`). It never sees `status: expired`, so the form stays on screen.
  - A submit gets the plain-text 410 and the typed answer is lost.
  - The "kedaluwarsa" notice and the 409 expiry page are effectively unreachable for a minted link. TC-1536 can reach them only with a hand-signed token.
- Recommendation: Either let the token outlive the deadline, since the item already refuses late answers, or state that 410 is the normal outcome. In the second case the script must remove the form on 410 and 404, and the submit route needs a readable expired page.

### A replay refusal is reported as a missing choice - Severity: Major
- Affected scope: 4.2 steps 7 and 8
- Finding: The design uses `s.mut` because it refuses writes during replay. That refusal is `reject(replayRefusal)`, an `ErrRejected` (`dashboard/store.go:651-653`). Step 8 maps every `ErrRejected` to "Pilih salah satu jawaban…". A developer with a valid answer is told to choose one, and will retry without success.
- Recommendation: Validate the choice and the own-words rule before the store call. Give the replay refusal its own outcome, such as 503 with "Belum tersimpan. Coba kirim lagi.", and test it.

### The 16 KiB body limit rejects notes the form allows - Severity: Major
- Affected scope: 4.2 steps 4 and 6; 4.5 (`maxlength="4000"`)
- Finding: The body is URL-encoded, so a non-ASCII character takes 6 to 12 bytes. About 1,800 three-byte characters already exceed 16 KiB. A note within the promised 4,000 characters can get a bare 400, with the form and its text gone.
- Recommendation: Size the limit for 4,000 encoded characters plus the other fields (64 KiB is enough), or lower the character limit. Say what the user sees when the limit is hit, and test a 4,000-character non-ASCII note.

### A repeated submit tells the person their recorded answer was not sent - Severity: Major
- Affected scope: 4.2 step 8 (409)
- Finding: If the first POST succeeds but its response is lost, a retry gets "sudah dijawab lebih dulu. Jawaban Anda tidak dikirim." That is false, because their answer was recorded. The button script does not cover a network retry or a browser without scripts. The machine API already treats an identical retry as success (`dashboard/api_inbox.go:358-361`).
- Recommendation: When the stored answer has kind `link` and the same name, choice and text, redirect with 303 as a success. Otherwise show the 409.

### BR-57 is contradicted but not amended - Severity: Major
- Affected scope: decision 7; 4.3; 4.6 row 9
- Finding: BR-57 lists two origins for an answer: the back office with the signed-in account, or a machine client with its registered name, kind and origin. This change adds a third: a person with no account, recorded with kind `link` (not the client's registered kind) and an empty origin. Only BR-79 is listed for amendment, so the BRD would contradict the product.
- Recommendation: Add BR-57 to decision 7 and row 9, with the wording for the third origin. State why the origin is left empty.

### The name check promises more than it does - Severity: Nit
- Affected scope: section 5, risk 2
- Finding: `namesOperator` refuses only the exact word "operator" or an account's email (`dashboard/api_inbox.go:393-402`). "Operator GAOS" or an administrator's display name passes. The claim that the link "cannot be used to make an answer look like the operator's" is too strong.
- Recommendation: Say that only those exact forms are refused, and that the `link` source is the real protection.

### Which clients can mint an answer link is unclear - Severity: Nit
- Affected scope: decision 2; 4.1 step 3
- Finding: "Only the client that asked the item" suggests any client can do this. The route requires QA scope (`dashboard/readonly_link.go:125`), and registry clients carry a different scope (`scopeClient`, `dashboard/answer_source.go:264`).
- Recommendation: State whether registry clients can mint answer links. If they cannot, list that as a non-goal.

### The redirect should warn against `http.Redirect` - Severity: Nit
- Affected scope: 4.2 step 8 (success)
- Finding: Go's `http.Redirect` rewrites a relative target against the request path. After the proxy strips `/app`, `../<token>` becomes `/ro/<token>` and loses the prefix.
- Recommendation: Say that the `Location` header is set directly.

### Read-only wording left on the answer page - Severity: Nit
- Affected scope: 4.5 "Other changes"
- Finding: The badge and footer change, but the page title still reads "GAOS Read-Only" (`dashboard/readonly_link.go:199`). The design does not say whether that is intended.
- Recommendation: State the title for a page that carries the form.

The alternatives, the non-goals and the count arithmetic are clear and consistent.

Counts: B=2 M=5 N=4
