# An answer link for an inbox item, and the answer on its journey

Status: **Approved, revision 3, for v0.137.0.** The operator asked for the change and ruled on who may answer and on merging and deploying (2026-12-25). Round 1: five reports, `docs/designs/reviews/inbox-answer-link-*-1.md`, triage `inbox-answer-link-review-1.md`. Round 2 (critic and security, on revision 2): `inbox-answer-link-critic-2.md`, `inbox-answer-link-security-review-2.md`, triage `inbox-answer-link-review-2.md`. Revision 3 is revision 2 with the round-2 fixes; it had no Blocker.

All paths are relative to the repository root. Line numbers are those of `origin/main` at commit `e7e0438`.

## 1. The problem

An **inbox item** is a question an outside client (the QA tool) puts to the operator through the machine API; a person answers it; GAOS sends the answer back (`dashboard/external_inbox.go:12-26`, `dashboard/inbox_worker.go:12-27`).

Today a person can answer only in two places: signed in to the GAOS back office (`dashboard/handlers_questions.go:104-113`), or inside the asking client, which then calls `POST /v1/products/{id}/inbox/{externalId}/answer` with its own token (`dashboard/api_inbox.go:296-351`).

The QA tool also asks GAOS for a **read-only link** to the item (`POST /v1/products/{id}/readonly-links`, `dashboard/readonly_link.go:123-177`) and hands it to developers. Since v0.135.0 that page shows the item's journey as a stepper (`docs/designs/inbox-item-timeline.md`, D-178). Its second step, `Menunggu jawaban` (waiting for an answer), waits for a person, and the developer reading the page is usually the person who knows the answer. They have no GAOS account, so they cannot give it there.

The operator asked for two things (2026-12-25):

1. A link with a token, no login, with which a developer answers the item directly. It works once, and only while the item is still waiting for its answer.
2. Once the item is answered, the journey shows the answer. Today the step only says `Dijawab` (answered) with a time.

Asked who may answer, the operator ruled that **only a link issued with the right to answer may answer**: every read-only link already handed out stays read-only.

## 2. What exists and is reused

| Thing | Where | Reused how |
|---|---|---|
| The signed link token `v1.<payload>.<HMAC-SHA256>` | `dashboard/readonly_link.go:32-37`, `:62-110` | Unchanged. It stays a credential to read |
| The mint route, QA scope | `dashboard/readonly_link.go:123-177` | One optional body field |
| The page `GET /ro/{token}` and its poll `GET /ro/{token}/timeline` | `dashboard/readonly_link.go:451-480`, `dashboard/readonly_timeline.go:301-332` | The page gains a form; the poll gains one field per step |
| The merge confirmation page `/m`: a signed-out, one-time write whose token travels only in the URL fragment and in request bodies, posted by script, with a limiter per source | `dashboard/mergeconfirm.go:3-6`, `:19-54`, `:92-97` | The same pattern for the right to answer, and the same limiter type |
| `Store.AnswerExternal`: refuses a closed item and writes one `ExternalQuestionAnswered` event, under the store's lock | `dashboard/external_inbox.go:279-318` | Called as it is. It is what makes the link single-use |
| `AnswerSource`: who answered, through what | `dashboard/answer_source.go:30-36` | One new kind |
| The delivery worker's nudge | `dashboard/inbox_worker.go:71-80` | `s.inbox.Kick()` after an answer, as the back office does (`dashboard/handlers_questions.go:130`) |
| Text cleaning and the secret detector | `dashboard/api_inbox.go:56-68`, `dashboard/seed.go:120` | Called as they are |
| The gate's origin check on every non-bearer route, public ones included | `dashboard/auth.go:664-667`, `:720-736` | Unchanged, and it applies to the new route |

No new event type (BR-05), no store method, no schema statement, no migration.

## 3. Decisions

1. **The right to answer is a second secret, the answer key, and it never enters a URL path.** The key is `base64url(HMAC-SHA256(K, clientTokenDigest + token))`, 43 characters, where `K` is derived from the server's signing key with the label `gaos-answer-link-v1` (the read-only key uses `gaos-readonly-link-v1`, `dashboard/readonly_link.go:53-60`) and `clientTokenDigest` is the SHA-256 of the asking client's own API token (`apiClient.sum`). So replacing that client's token, or removing the client, ends every answer link it was given and leaves read-only links working. An answer link is the read-only link plus a fragment: `…/ro/<token>#jawab=<key>`. A browser never sends a fragment to a server, so the key is in no access log and no `Referer`; it reaches GAOS only in the body of the answering POST. The page's script takes the key out of the address as soon as it has read it (as `/m` does, `dashboard/static/confirm.js:17-20`) and keeps it for that tab only, so an address copied from the browser passes on the page and not the right to answer. The path token alone can only read, as today, and nobody can compute the key from it.
2. **Only the client that asked the item can get its answer link**, only while the item is open, and never the admin token (it has no client and, by D-083, never answers: `dashboard/api_inbox.go:298-300`). Today that means only `qa-tools`: the mint route needs QA scope, and registry clients are below it (`dashboard/api_v1.go:38-43`). A registry client getting answer links is a non-goal.
3. **Answering is a POST made by the page's script**, `POST /ro/{token}/answer`, answered in JSON. Opening the link never answers, so a chat application that previews it cannot use it up. Without script there is no form: the stepper on this page already needs script to update.
4. **"One time" is the item's own rule.** An item can be answered once; `AnswerExternal` refuses a second answer under the store's lock. Nothing is stored per link. The link's lifetime is not cut at the item's deadline: the store refuses a late answer itself, and the page can then show the expired journey instead of a dead link.
5. **The answerer names themselves, and every place that shows the name says it is not verified.** The record uses the new source kind `link`.
6. **The journey shows the answer** (amending D-178, which kept it out of the steps): the chosen option, the channel, the name of a link answerer, and the note. A back-office account's e-mail is never shown (BR-55). The page's "Answer" and "Note" rows are removed for an inbox item, because the step now carries them, live.
7. **Decision-log entry D-180.** BR-57 gains the third source, and BR-79's sentence on the inbox journey is reworded. The texts are in 4.7.

## 4. The change

### 4.1 Issuing an answer link

`dashboard/readonly_link.go`:

- `apiReadOnlyLinkBody` gains `Answer bool` (`json:"answer"`); `apiReadOnlyLinkOut` gains `Answer bool` (`json:"answer,omitempty"`).
- New `func (s *server) answerKey(token string, cl *apiClient) (string, bool)`: the key of decision 1; false when the server has no signing key or the client is nil.
- In `apiReadOnlyLinkCreate`, after the existing kind and target checks, when `body.Answer` is true, in this order:
  1. `cl == nil` (the admin token) → 403 `answer-not-allowed`, "the admin token cannot issue an answer link".
  2. `body.Kind != "inbox"` → 422 `answer-not-allowed`, "only an inbox item can have an answer link".
  3. `body.TargetID` does not match the inbox id pattern (`apiInboxID`, `dashboard/api_inbox.go:37`), or `x, err := s.store.ExternalGet(ctx, pid, body.TargetID)` gives an error, or `effectiveAsker(x.QuestionPayload) != cl.Name` → 404 `not-found`, "no such inbox item": one body for both, so a client learns nothing about another client's items.
  4. `x.Status != ExtOpen` → 409 `not-open`, "that question is already answered or expired". (`ExternalGet` reports a lapsed item as expired, `dashboard/external_inbox.go:261-271`.)
  5. The token is signed exactly as today; the reply's `url` is `<base>/ro/<token>#jawab=<key>` and it carries `"answer": true`.
  6. One log line: `api: answer link issued "<product>"/"<item>" by <client> expires <unix>` (ids printed with `%q`). Never the token or the key.
- A request without `answer`, or with `answer: false`, behaves exactly as today.

### 4.2 The answer route

New file `dashboard/readonly_answer.go`, handler `handleReadOnlyAnswer`, registered as `POST /ro/{token}/answer` beside its siblings (`dashboard/main.go:858-859`) and added to the public route list (`dashboard/auth.go:570-572`). The server gains `answerLimit confirmLimiter`.

**The gate applies.** `gateServe` runs `crossOriginOK` on public routes too. It refuses a non-GET request whose `Origin` has no host (`dashboard/auth.go:729-733`), and a native form POST from a page served with `Referrer-Policy: no-referrer` sends `Origin: null` (the trap recorded at `dashboard/templates/backoffice.html:2254`). So the page does **not** submit a native form: its script sends the POST with `fetch`, which carries the page's real origin. Neither the page's `no-referrer` policy nor `crossOriginOK` changes. This is also the CSRF control: a foreign page's request is refused by the gate, and it would not hold the key either.

Every answer is JSON, `{"ok":true}` or `{"error":CODE,"message":TEXT,"field":NAME}` (`field` only where given). In order:

| # | Check | Answer |
|---|---|---|
| 1 | The page's four headers are set (`dashboard/readonly_link.go:449-452`) | |
| 2 | `s.answerLimit.allow(jenkinsSource(r))`: 30 a minute per source, as `/m` | 429 `limited`, "Terlalu banyak percobaan. Tunggu sebentar." |
| 3 | No signing key; token invalid; token expired (`dashboard/readonly_link.go:457-471`) | 503 `unavailable`; 404 `not-found`, "Tautan tidak lagi tersedia."; 410 `expired-link`, "Tautan kedaluwarsa." |
| 4 | `Content-Type` starts with `application/x-www-form-urlencoded`; a 30-second read deadline (as `dashboard/api_v1.go:409`); `http.MaxBytesReader` of 64 KiB; `r.ParseForm()`. Only `r.PostForm` is read, so no field can arrive in the query string | 415 `bad-type`; 413 `too-large`, "Jawaban terlalu panjang."; 400 `bad-form` |
| 5 | `payload.Kind == "inbox"` and the target matches `apiInboxID` | 403 `forbidden`, "Tautan ini tidak bisa menjawab." |
| 6 | `x, err := s.store.ExternalGet(...)` | `ErrNotFound` → 404 `not-found`; another error → 503 `unavailable`, "Belum tersimpan. Coba kirim lagi." |
| 6a | The asking client (`effectiveAsker`) is still registered and still has the product, and `key` equals `answerKey(token, thatClient)` in constant time | 403 `forbidden`, the same message |
| 7 | Clean: `text = TrimSpace(inboxText(text))`; `name` = `inboxText(name)` with each run of white space made one space, trimmed | |
| 8 | The item is not open (see "closed", below) | 200 or 409 |
| 9 | `name` matches `^[A-Za-z0-9][A-Za-z0-9 .'_-]{0,63}$` (unaccented letters only, so no look-alike letter passes) and contains none of the words `operator`, `admin`, `administrator`, `gaos`, in any case, where a word is bounded by the start, the end or any character that is not a letter or digit | 422 `bad-name`, field `name`, "Isi nama Anda sendiri: huruf, angka, spasi atau titik, paling banyak 64 karakter." One message for every refused name |
| 10 | `choice` is `1..len(x.Options)` or `4`; with `4`, `text` is not empty | 422 `bad-choice`, field `choice`, "Pilih salah satu jawaban."; 422 `need-text`, field `text`, "Tulis jawaban Anda di kolom catatan." |
| 11 | `text` has at most `externalTextMax` (4000) characters | 422 `bad-text`, field `text`, "Catatan paling banyak 4000 karakter." |
| 12 | The secret detector finds nothing in `name`, then nothing in `text` | 422 `secret`, field `name`, "Nama terlihat memuat rahasia (kunci atau token). Isi nama Anda."; 422 `secret`, field `text`, "Catatan terlihat memuat rahasia (kunci atau token). Hapus lalu kirim lagi." |
| 14 | `s.mut(r).AnswerExternal(ctx, product, item, ExternalAnswer{Choice, Text, By: AnswerSource{Kind: SourceKindLink, Client: effectiveAsker(x.QuestionPayload), Actor: name}})` | success → `s.inbox.Kick()`, 200 `{"ok":true}`. `asAnswerClosed` → "closed". `ErrNotFound` → 404. Anything else, including the refusal of a store that is replaying (`dashboard/store.go:651-653`, an `ErrRejected`) → 503 `unavailable`, "Belum tersimpan. Coba kirim lagi." |

**Closed** (row 8, and a lost race in row 14), with `x` the item as it now is:

- `x.AnsweredBy` has kind `link` and actor `name`, and `x.Choice` and `x.Text` equal what was posted → **200 `{"ok":true}`**: the same answer again (a retry after a lost reply) is accepted and writes nothing, as BR-57 says of a machine client.
- `x.Status == ExtExpired` → 409 `expired`, "Pertanyaan ini sudah kedaluwarsa. Jawaban Anda tidak dikirim."
- otherwise → 409 `answered`, "Pertanyaan ini sudah dijawab lebih dulu. Jawaban Anda tidak dikirim."

Rows 9 to 12 run before the store's write, so a refused attempt never takes the write lock. Concurrent accepted writes are serialised by the store's own lock; no second guard is added. `AnswerExternal` accepts a source whose client is the asker (`dashboard/external_inbox.go:283`); the link was issued to the asker, so its answers are filed under it.

**The log.** Every answer of rows 5 to 14 writes one line, as the machine route does (`dashboard/api_inbox.go:377-381`): `ro: answer "<product>"/"<item>" <code> peer=<RemoteAddr> xff="<trimmed X-Forwarded-For>"`, with `ok` as the code on success. Never the token, the key, the name, the note, or the text that matched the secret detector.

### 4.3 The new source kind

`dashboard/answer_source.go`:

- `SourceKindLink = "link"`, added to `reservedClientKinds` (`:180`). A clients file that already has a client of kind `link` would lose that client at boot; the deploy checks both instances' boot logs for a skipped client line (section 6).
- `Phrase()` (`:52-71`) gets a first case: kind `link` → "through an answer link", then " by ACTOR (name not verified)" when the actor is not empty. Without the case the phrase would read "via QA tool by NAME", which is false.
- `eventActor` (`:109-117`): kind `link` → `CLIENT/link/ACTOR`, so a typed name can never produce the same actor as a handle the authenticated client reported (`CLIENT/ACTOR`).
- `dashboard/api_inbox.go:358`: the machine route's "same answer again" rule also requires `a.Kind == cl.Kind`, so a link answer is never taken for the client's own retry.
- `apiSourceOf` is unchanged: the machine API reports `{"kind":"link","client":"qa-tools","origin":"","actor":"NAME"}`. The origin is empty because no registered host gave the answer and GAOS does not record an observed address as an origin (BR-57).

### 4.3a The push to the asker carries the source

A link answer is pushed to the QA tool like any other (`s.inbox.Kick()`). Until now the push carried no source (`dashboard/inbox_worker.go:39-47`), so a receiver acting on the push alone could not tell an unverified link answer from the operator's. `inboxAnswerHook` gains `Source *apiSource` (`json:"source,omitempty"`), filled with `apiSourceOf(x.AnsweredBy)`: the same redacted object the machine API's GET reports, absent for an expiry. The QA tool's receiver already reads an optional `source` and ignores unknown fields (its `gaos_inbox_inbound.go`), so the order of the two deploys does not matter.

### 4.4 The journey shows the answer

`dashboard/readonly_timeline.go`:

- `roStep` gains `Note string` (`json:"note,omitempty"`).
- In `buildInboxTimeline` (`:199-269`) the `answered` row gets:
  - `Detail` = WHAT, then ` · ` + HOW when both are present.
    - WHAT: `x.OptionLabel()` when an offered option was chosen; `Jawaban sendiri` (own words) when `Choice == ChoiceOther`; empty otherwise.
    - HOW, from `x.AnsweredBy`: nil or no kind → empty; kind `gaos` → `di GAOS`; kind `link` → `lewat tautan jawaban`, plus ` oleh ACTOR (nama tidak diverifikasi)` when the actor is not empty; client `qa-tools` → `lewat QA tool`; anything else → `lewat klien lain`. An actor is printed for kind `link` only.
  - `Note` = `x.Text`.
- The template `tl`: each `<li>` gets `data-note`; a step with a note shows it in a block under its meta line that keeps line breaks, wraps long words and scrolls when it is long. The script's `fill()` builds the same block with `textContent`. The change signature `sigOf` appends `s.note || ""`, and the first-paint signature reads `data-note`.
- The reload line (`#roTlReload`, field `Reload`) goes, with its CSS and script line: the poll now brings the answer itself.
- The header comment (`:3-7`, "no name, no note, no answer") is rewritten.

`dashboard/readonly_link.go:397-402`: the "Answer" and "Note" rows are no longer added for an inbox item. The header comment's "The route is GET-only" (`:8`) is rewritten.

### 4.5 The form on the page

The server cannot know whether a visitor holds the key: the fragment never reaches it. So the page of **every open inbox item** carries the form, hidden, and the page's script shows it only when the address has `#jawab=` followed by 43 key characters. A visitor without the key who un-hides the form by hand gets the 403 of row 5. The form holds nothing secret.

`roViewData` gains `Answer *roAnswerForm`, set by `loadROItem` for an inbox item whose status is `open`:

```go
type roAnswerForm struct {
	Options []QuestionOption // as offered; value 1..n
}
```

Rendered after the question's text, so the question is read before it is answered, as `<section class="ans" id="roAnswer" hidden>`:

- Heading `Jawab pertanyaan ini`.
- `<p class="ans-err" id="roAnsErr" role="alert" hidden>` for a refusal's message.
- A `<fieldset>` with legend `Pilih jawaban`: one radio per offered option (`name="choice"`, value `1`..`n`), its label and, when present, its description; then a last radio, value `4`, `Jawaban lain (tulis sendiri)`. Nothing is preselected and the group is `required`, so an answer is never sent by accident.
- `<textarea name="text" maxlength="4000">` labelled `Catatan`, hint `Wajib bila memilih "Jawaban lain".`
- `<input name="name" required maxlength="64" autocomplete="name">` labelled `Nama Anda`, hint `Tidak diverifikasi. Dicatat bersama jawaban dan terlihat oleh siapa pun yang memegang tautan pertanyaan ini.`
- The button `Kirim jawaban`, and beside it `Hanya bisa dikirim satu kali dan tidak bisa diubah.`

The script (in the page, after the form):

1. Read the key: from `#jawab=` and 43 key characters in the address, on load and on `hashchange`; else from `sessionStorage` under a name that includes the page's path. A key found in the address is saved there and the fragment is removed with `history.replaceState`. No key → the form stays hidden.
2. With a key: show the form; set the first badge to `GAOS · Answer link`; the footer reads `This link can answer this question once. Expires X.`, without its sentence "No write actions are available on this page." (The title keeps `GAOS Read-Only`: the server sets it and does not know.)
3. While value `4` is chosen the textarea is `required`.
4. On submit: stop the native submit; let the browser's own validation run (`reportValidity`); disable the button and set it to `Mengirim…`; `fetch(location.pathname + "/answer", {method: "POST", credentials: "omit", body: URLSearchParams{key, choice, text, name}})`.
5. `{"ok":true}` → forget the key and `location.reload()`. The item is no longer open, so the page comes back with no form and the journey shows the answer.
6. 422, 413, 429, 503 → the message in `#roAnsErr`, the button back, focus on the named field. Nothing typed is lost: the page never navigated.
7. 409, 403, 404, 410 → the form is **closed**: a notice `<p class="ans-note" role="status">MESSAGE</p>` above it, every field disabled but still readable (a long note can be copied), the button row hidden, the key forgotten, and the badge and the footer back to their read-only texts.
8. A network failure → `Tidak terhubung. Coba kirim lagi.` in `#roAnsErr`, the button back.

Every message from the server is inserted with `textContent`.

**The form closes when the item does.** The stepper's script exposes one hook: when a poll reports a status other than `open`, or the poll stops on a 404 or a 410, it calls `window.roAnswerClose(reason)` if that exists. The form is then closed as in step 7 with `Pertanyaan ini sudah dijawab. Formulir ditutup.`, `Pertanyaan ini sudah kedaluwarsa. Formulir ditutup.`, or for a stopped poll `Tautan tidak lagi tersedia. Formulir ditutup.` The hook does nothing while a submit is in flight (that submit's own reply decides) and is safe to call twice.

**The page's policy.** The page now handles a secret and shows text other people wrote, so `GET /ro/{token}` gets its own Content-Security-Policy in place of the back office's: `default-src 'none'; script-src 'nonce-N'; style-src 'unsafe-inline'; connect-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'`, with a fresh nonce `N` per response on each of the page's inline scripts.

Styles are in the page's own `<style>` block with the prefix `ans-`. Each radio row is at least 44 px high and the whole row is its label. The page is not a pustaka docs page, so the closed docs vocabulary does not apply.

UX grounds (Laws of UX): the form sits under the step that waits (proximity); two or three options and one free answer (Hick); nothing preselected and a plain sentence that it cannot be undone (error prevention); a refusal keeps everything typed and names the field (Postel); the end is the journey turning to `Dijawab` with the reader's own answer on it (peak-end); large rows (Fitts). Motion: none added.

### 4.6 What each address answers

| Address | Method | Who can use it | Answers |
|---|---|---|---|
| `/ro/T` | GET | any holder of the link | the page; the form is in it, hidden, while the item is open |
| `/ro/T/timeline` | GET | the same | the journey as JSON, now with the answer |
| `/ro/T/answer` | POST | a holder who also has the key | JSON; one success per item |

The page's script builds both of its addresses from `location.pathname`, which is always `/…/ro/T` because the page is only ever served by GET. No page is rendered by the POST, so there is no second base address.

### 4.7 The rules as they will read

- **BR-57** also changes in three more places: "Only the client's actor handle is taken from the request" becomes "Only the client's actor handle, or the name a link answerer typed, is taken from the request"; "An identical retry by the same client is accepted again and writes nothing" becomes "An identical retry through the same channel by the same actor is accepted again and writes nothing"; and "the webhook is a notification and carries no source" becomes "the webhook carries the same redacted source as the API".
- **BR-57**, first sentence, becomes: "Every answer records where it came from &mdash; the back office with its deployment label and the signed-in account, a machine client with its registered name, kind and origin, or an answer link (<code>source.kind</code> <code>link</code>): a person without an account, who holds a link the asking client asked GAOS for, with the name they typed, no origin, and the asking client as its client &mdash; derived on the server." And after "it may not name the operator": "A link answerer's name is not verified and is shown as such; it is never an e-mail address." The sentence "a decision counts as the operator's only when its <code>source.kind</code> is <code>gaos</code>" stays, and gains "(D-180)" in the trailing references.
- **BR-79**, the sentence added by D-178, becomes: "The journey of an inbox item on its read-only page is built from a closed set of step phrases too; its answered step also shows the chosen option, the note, and the unverified name of someone who answered by link, never a back-office account and never a delivery error (D-178, amended by D-180)."
- **D-180**: "An inbox item can be answered from a link, without a login, by whoever the asking client gave the link to." Context: section 1. Decision: decisions 1 to 6 of section 3, in one paragraph. Accepted: risks 1 to 5 of section 5. Evidence: this document and its reviews.

### 4.8 Files changed

| # | File | Change |
|---|---|---|
| 1 | `dashboard/readonly_link.go` | 4.1; `roViewData.Answer`; the form's markup, styles and script; the "Answer" and "Note" rows removed for inbox; the header comment |
| 2 | `dashboard/readonly_answer.go` (new) | `handleReadOnlyAnswer`, `roAnswerForm`, the name rule |
| 3 | `dashboard/readonly_timeline.go` | 4.4; the `roAnswerClose` hook; the header comment |
| 4 | `dashboard/answer_source.go`, `dashboard/api_inbox.go`, `dashboard/inbox_worker.go` | 4.3, 4.3a |
| 5 | `dashboard/main.go`, `dashboard/auth.go` | the route, its public listing, the two server fields |
| 6 | `dashboard/readonly_answer_test.go` (new) | four tests, section 6 |
| 7 | `dashboard/readonly_inbox_timeline_test.go` | TC-1528 to TC-1530 amended |
| 8 | `dashboard/answer_source_test.go` | a `link` row in the phrase table of `TestAnswerSourcePhrase` (`:418`), a refused clients-file line of kind `link`, the actor form, and the machine API's source for a link answer. No new test function; the register rows of the amended functions are reworded |
| 9 | `pustaka/docs/product/qa-test-plan.html`, `pustaka/docs/assets/toc/product.js`, `deploy/check-workspace.sh`, `README.md`, `.claude/rules/qa-test-plan.md` | four new rows and their prose, the amended rows, the counts; `README.md` also the version (`:12`) |
| 10 | `pustaka/docs/product/decision-log.html`, `pustaka/docs/product/brd.html` | D-180 and its count; BR-57 and BR-79 as in 4.7 |
| 11 | `pustaka/docs/guide/qa-sync-api.html` | a new section "POST /products/{id}/readonly-links" under "The inbox" (the route had no published page), with the `answer` field, its refusals and what the link can do; a `link` row in the source table (`:238-245`); in the answer section (`:276-307`), that a 409 can name a link answer, and that a client reads `source.kind` before acting on a decision |
| 12 | `pustaka/docs/integrations/webhooks-and-clients.html` | `link` joins the reserved kinds (`:52`) |
| 13 | `pustaka/docs/integrations/external-tasks-api.html` | the journey paragraph says the answered step shows the answer |
| 14 | `pustaka/docs/changelog.html`, `pustaka/docs/assets/toc.js` | v0.137.0 |
| 15 | `docs/designs/inbox-answer-link.md`, `docs/designs/reviews/inbox-answer-link-*.md` | this document and its reviews |

Counts, from `origin/main` at `e7e0438` (`README.md:142-144`, `deploy/check-workspace.sh:119`, `:133-135`): registered cases 1523 + 4 = **1527**; Go tests 1342 + 4 = **1346** (dashboard 1317 + 4 = 1321, pustaka 25); decisions 178 + 1 = **179**. New ids `TC-1533` to `TC-1536`; next free `TC-1537`. Another session is working on this repository; if `origin/main` moves before the merge, the ids, the decision number and the version are taken again from the new head and nothing else changes.

### 4.9 Order of work

| Phase | Work | Exit |
|---|---|---|
| 1 | 4.3 and 4.4, rows 7 and 8 | `go test ./...` in `dashboard/` passes |
| 2 | 4.1, 4.2, 4.5, row 6 | `go test ./...` and `go vet ./...` in `dashboard/` pass |
| 3 | The browser procedure of section 6 | every step as expected |
| 4 | Rows 9 to 14 | `go run . check ./docs` in `pustaka/` and `deploy/check-workspace.sh` pass |

The QA tool must send `"answer": true` to get such a link. That is a change in its own repository with its own review; until it ships, nothing issues an answer link, and the hidden form on a page is never shown.

## 5. Risks and limits

1. **The link is a bearer credential that can write, once.** Whoever holds the full answer link can answer that one item, with any name. This is the feature. Its bounds: one item; one answer; only while open; only a link the asking client asked for; a read-only link cannot be turned into one without the server's key.
2. **Forwarding the original link forwards the right.** The message the QA tool sent holds the full link; whoever it is forwarded to can answer. The address copied from the browser does not: the script removes the key from it. The badge and the footer say when a page can answer.
3. **The name is not verified**, and it becomes visible to everyone who holds any link to the item, including read-only links already handed out (D-178 kept names off this page). The control is not the name filter: it is that the source is recorded as `link`, the actor as `CLIENT/link/NAME`, and every display says "name not verified". The filter only removes e-mail addresses and four words; "a colleague's name" passes.
4. **One answer link cannot be revoked by itself.** Answering the item (in the back office, for instance) ends it; replacing the asking client's API token ends all of that client's answer links, which is the step after a leaked QA token, and the issue log lines name the items; rotating the signing key ends every link.
5. **The key is wherever the link was pasted, and in the tab's session storage until the item closes.** It is not in the browser's history after the page loaded. It is not in the proxy's log, in a `Referer`, or in GAOS's own log. The read-only token is still in the path and so in the proxy's log, as D-178 recorded; that log line can read the item and nothing more.
6. **A public POST.** Per source, 30 requests a minute. Without a valid token: one HMAC, no store call. With a token and a wrong key: one fold of the stream under the read lock (`ExternalGet`), the same as one poll, and two HMACs. Only an attempt that passes every check takes one store snapshot (`s.mut`) and then the write lock. The limiter keys on the source the proxy reports, so one source behind many addresses is not bounded by it; the edge limit for `/app/ro/` that D-178 escalated is still not built.
7. **The answer and the name are now in the poll's answer**, see risk 3.
8. **The secret detector can refuse an honest note** that quotes something key-shaped. The message says why and the note stays in the form.
9. **A hidden form is on every open inbox item's page.** It is inert without the key (row 5), and its options are text the page already shows.
10. **A receiver that acts on the push must read its `source`.** GAOS now sends it (4.3a); a QA tool that treats every pushed decision as the operator's would treat a link answer so too. The QA tool's change that asks for answer links is where that is checked.

## 6. Tests

New file `dashboard/readonly_answer_test.go`, four test functions. All requests go through `s.routes()`, so the gate's origin check runs.

- **TC-1533** `TestAnswerLinkIsIssuedOnlyForAnOpenItemOfTheAsker` (positive and negative): the mint route with `answer: true` answers a URL that ends in `#jawab=` and 43 key characters, with `"answer": true`, and whose token is byte-for-byte a read-only token (minting the same item and second without `answer` gives the same path); the key equals `answerKey(token, client)`, differs for another token and for another client token; an id that is no inbox id gets the 404; the admin token → 403; kind `task` and `defect` → 422 `answer-not-allowed`; an unknown item and an item another client asked → 404 with identical bodies; an answered and an expired item → 409 `not-open`; without `answer` the URL has no fragment and the reply no `answer` key; the log line names the item and holds neither token nor key.
- **TC-1534** `TestAnswerLinkPageCarriesTheHiddenForm` (positive and negative): signed out. The page of an open inbox item has `<section class="ans" id="roAnswer" hidden>`, one radio per option plus value `4`, nothing `checked`, no `action` attribute, and the script that reads `#jawab=`; a hostile option label is escaped. The page of an answered item, of an expired item, of a defect and of a board card has no `id="roAnswer"`. The page keeps `Referrer-Policy: no-referrer`, never contains the key, and its policy allows only scripts with the response's nonce, which every script on the page carries.
- **TC-1535** `TestAnswerLinkAnswersOnce` (positive and negative): a POST with the key, a choice, a note and a name, and an `Origin` of the same host → 200 `{"ok":true}`; the item is answered with source kind `link`, the asker as client, the name as actor, and the event's actor is `qa-tools/link/NAME`; the delivery worker was nudged and its push carries the source; the page has no form and its `answered` step shows the option, `lewat tautan jawaban oleh NAME (nama tidak diverifikasi)` and the note; the poll carries the same. The same POST again → 200 and nothing written. A different answer → 409 `answered` and the first unchanged. The own-words choice with a 4000-character non-ASCII note works; with no note it is 422 `need-text` and nothing is written. The machine API then reports `source.kind` `link`, and its own identical answer is not taken for a retry.
- **TC-1536** `TestAnswerLinkRefusals` (negative): `Origin: null` and a foreign `Origin` → 403 from the gate, nothing written; no key, a wrong key, and the key of another item's token → 403 `forbidden`; the right key after the client's token was replaced, or after the client lost the product → 403; a tampered token → 404; an expired token → 410; a task token with its own key → 403; a JSON body → 415; fields in the query string are ignored; a body over 64 KiB → 413; an e-mail address, `Operator GAOS`, `si_admin-1`, an accented and a full-width name, an empty and a 65-character name → 422 `bad-name` with one message; a choice that was not offered → 422 `bad-choice`; a note that matches the secret detector → 422 `secret`, nothing written, and the log line without the note; a store that is replaying → 503 `unavailable`; an item past its deadline → 409 `expired`; the 31st request of a minute from one source → 429 `limited`; GET, PUT, DELETE and PATCH are refused; a back-office answer never shows its e-mail on the page or in the poll.

Amended, same numbers: TC-1528 (the `answered` step's detail and note for each source kind), TC-1529 (no reload line, no "Answer" and "Note" rows), TC-1530 (the poll carries the option and the note, and still nothing of the question, its context, the stored source or the delivery error; the script calls `roAnswerClose`), and the rows of the tests in `dashboard/answer_source_test.go` that row 8 extends.

**The browser procedure** (run once by the author with headless Chrome against a local server that sits behind the gate; not a registered case, for the reason D-178's design gives):

| Step | Do | Expect |
|---|---|---|
| A1 | Open the answer link of an open item | the stepper on `Menunggu jawaban`, the form visible, badge `GAOS · Answer link`, the footer without "No write actions", the address without the fragment, no script error and nothing blocked by the policy |
| A2 | In a new session, open the same address without the fragment; then add the fragment in that open tab; then reload | no form; the form appears; the form is still there |
| A3 | Submit with nothing chosen; then choose `Jawaban lain` with an empty note | the browser's "required" stop both times; no request |
| A4 | Submit with a name the server refuses (an e-mail) | the message above the fields, everything typed still there, the button usable again |
| A5 | Correct the name and submit | the request carries the page's real `Origin` and is accepted; the page reloads with no form; step 2 is `Dijawab` with the option, the name marked unverified, and the note |
| A6 | Type a note; have the item answered elsewhere; wait 5 seconds | the form is closed with the notice, the note still readable, badge and footer read-only again, without a reload |
| A8 | Submit with a wrong key; submit after the item was answered elsewhere; send the same answer twice | closed with "Tautan ini tidak bisa menjawab."; closed with "sudah dijawab lebih dulu"; the second is accepted and the page shows the answer |
| A7 | Narrow window (360 px), both themes | the form fits, rows are tappable, nothing overflows |

After each deploy: the boot log has no skipped client of kind `link`, and a read-only link of an open item on that instance returns the page with the hidden form.

## 7. Alternatives considered

1. **Every inbox read-only link may answer.** Rejected by the operator: links already forwarded would silently become able to write.
2. **A flag inside the signed token, and the token in the path** (revision 1). Rejected in round 1: the write credential would sit in the proxy's access log and in every `Referer`-like trace of the path, and the repository already has the fragment pattern of `/m` that avoids it.
3. **A separate page like `/m`, with the whole token in the fragment.** Rejected: the journey page would have to be rebuilt as a script-rendered shell, and the read-only link the QA tool already hands out would stop working as an address. Only the right to answer needs to stay out of the path.
4. **A native form post with a re-rendered page.** Rejected in round 1: the gate refuses its `Origin: null`, and a page rendered at the POST's address breaks every relative address on it.
5. **A table of used keys, so a link is single-use by itself.** Rejected: the item is already single-answer under a lock; a second record of the same fact can only disagree with it.
6. **Answer on GET** (a link per option). Rejected: link previews follow GET links; the first chat message that shows the link would answer the question.
7. **Cut the link's life at the item's deadline** (revision 1). Rejected in round 1: the store refuses a late answer anyway, and a dead link hides the expired journey and its notice.
8. **No name field.** Rejected: an answer with no actor is recorded as nobody's.
9. **Verify the name by e-mail.** Rejected: GAOS sends no mail, and the operator asked for no login.

## 8. Non-goals

- No answer link for a task's question, a defect or a board card, and none for a registry client's items.
- No change to the back office's inbox. The machine API's answer route changes only in its retry rule (4.3).
- No revocation, no per-link state, no edge rate limit, no proxy log redaction.
- No answering without script.
- The QA tool's side (asking with `answer: true` and showing the link) is a separate change in its repository.
- No new event type, status, store method, schema statement, environment variable or migration.
