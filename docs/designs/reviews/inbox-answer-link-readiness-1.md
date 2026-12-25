# inbox-answer-link — readiness review, round 1

Reviewer: `gaos-goldfish-readiness`. Input: the design document and the rubric paths only.

# Readiness review: `docs/designs/inbox-answer-link.md` (revision 1)

**Not ready.** As written, a standard browser cannot submit the form, and the planned tests would not catch it.

I checked the document's claims against the code. Paths below are relative to `/home/ardi/devel/projects/ardihikaru/my-projects/gaos-inbox-answer-link`. I did not open `.claude/`, so the anchors to `.claude/rules/qa-test-plan.md` are unchecked.

### The gate refuses the browser's form POST - Severity: Blocker
- Affected scope: 4.2 step 1 and the "no CSRF token" paragraph; 4.6 row 5; section 6, TC-1535
- Finding:
  - The page is served with `Referrer-Policy: no-referrer` (`dashboard/readonly_link.go:451`). Under that policy, browsers send `Origin: null` on a native form POST.
  - Listing the route in `publicPatterns` does not skip the origin check. `gateServe` calls `crossOriginOK` for every non-bearer route (`dashboard/auth.go:664`).
  - `crossOriginOK` refuses an Origin with no host (`dashboard/auth.go:729-733`). `dashboard/auth_test.go:447` asserts that a null Origin gets 403.
  - So a real submit gets "cross-origin request refused" before `handleReadOnlyAnswer` runs.
  - A Go test that sends no `Origin` header passes, so TC-1533 to TC-1536 stay green. Only browser step A4 would show the failure, after phase 2 has "passed".
- Recommendation:
  - Choose one mechanism and write it down. One option is to serve the answer-link page with `Referrer-Policy: same-origin`, so the browser sends the real Origin. The other is a named exemption for this one pattern in the gate, with its security reasoning.
  - Say which responses carry the chosen header, including the re-rendered 422, 409 and 503 pages.
  - Add a TC-1535 case that sends the headers a browser sends under the chosen policy, and one that sends a foreign Origin.
  - Correct the CSRF paragraph, which does not mention the existing origin check.

### A re-rendered page has a broken form action and a broken poll - Severity: Major
- Affected scope: 4.2 steps 6 and 8; 4.5 `roAnswerForm.Action`; section 6, TC-1536
- Finding:
  - `Action` is `<token>/answer`, "relative to /ro/<token>". The 422 and 503 pages are served at `/ro/<token>/answer`, where it resolves to `/ro/<token>/<token>/answer`, a 404. A person who corrects a refused submit can never send it.
  - The stepper builds its poll address from `location.pathname + "/timeline"` (`dashboard/readonly_timeline.go:404`). On a re-rendered page that is `/ro/<token>/answer/timeline`. It answers 404, so the page says "Tautan tidak lagi tersedia" and stops watching. The form then never closes when somebody else answers.
- Recommendation:
  - State the action for both addresses, for example `<token>/answer` on the GET page and `answer` on a page rendered by the POST.
  - State how the script derives the poll address, for example by removing a trailing `/answer` first.
  - Assert both in TC-1536. Add a browser step that is refused by the server, corrected and sent again.

### A replay refusal is reported as a missing choice - Severity: Major
- Affected scope: 4.2 steps 7 and 8
- Finding:
  - `s.mut` returns `readOnly` during a replay. Its `AnswerExternal` returns `reject(replayRefusal)` (`dashboard/store.go:651-652`), which is an `ErrRejected`.
  - Step 8 maps every `ErrRejected` to 422 "Pilih salah satu jawaban, atau tulis jawaban Anda sendiri." A developer with a valid answer is told they chose nothing, and sending again cannot help.
  - No test covers this path.
- Recommendation:
  - Check the choice and the empty own-words case in step 6, and give any remaining `ErrRejected` its own status and message. Alternatively, detect the replay before the call and answer 503 "Belum tersimpan. Coba kirim lagi."
  - Add the replay case to TC-1536.

### The published pages that this change makes wrong are not all listed - Severity: Major
- Affected scope: section 3 decision 7; 4.6 rows 9 and 10
- Finding:
  - `pustaka/docs/integrations/webhooks-and-clients.html:52` says only `gaos` and `qa-tool` are reserved kinds. Section 4.3 reserves `link` too, and the page is not listed.
  - `pustaka/docs/guide/qa-sync-api.html:276-307` is the reference for inbox answers, the 409 body and `source.kind`. It is not listed.
  - `pustaka/docs/product/brd.html:1378` (BR-57) says an answer comes from the back office or from a machine client with its registered kind and origin. An answer by link is neither, and only BR-79 is amended.
  - Row 10 adds "the `answer` field of the mint route" to `external-tasks-api.html`, but that page has no `readonly-links` text to extend. An implementer must decide where the route's documentation goes.
- Recommendation:
  - Add the two pages and BR-57 to 4.6.
  - Name the page and section that will document the mint route.
  - Write the new BR-57 and BR-79 sentences and the text of D-180 in the design, because they are rules and not wording left to the implementer.

### The new source kind has no direct test - Severity: Major
- Affected scope: 4.3; 4.6; 4.7 phase 1; section 6
- Finding:
  - Three behaviours of 4.3 have no check: the `Phrase()` wording, the reservation of `link` in `reservedClientKinds`, and the machine API's `source` for such an answer.
  - The existing table test is `TestAnswerSourcePhrase` (`dashboard/answer_source_test.go:418`). That file is not in the change list, and the phase 1 filter `TestReadOnly|TestInboxTimeline|TestPolicy` does not run it.
  - The new `Phrase()` case matters because, without it, the record reads "via QA tool by NAME".
- Recommendation:
  - Add `dashboard/answer_source_test.go` to 4.6 with a `link` row in the phrase table, a refused `link` client line and an `apiSourceOf` assertion.
  - Say which registered case each belongs to.
  - Add `TestAnswerSource` to the phase 1 filter.

### An invalid submit to a closed item is not specified - Severity: Nit
- Affected scope: 4.2 steps 6 to 8; 4.5
- Finding: Step 6 answers 422 with "the form still filled", but `loadROItem` sets `Answer` only while the item is open. If the item closed while the page was open and the name is also invalid, two implementers could return a 422 or a 409.
- Recommendation: Say that the item is read with `ExternalGet` before step 6, and that a closed item gives the 409 page whatever the fields hold.

### The redirect should name its mechanism - Severity: Nit
- Affected scope: 4.2 step 8, success
- Finding: Go's `http.Redirect` turns `../<token>` into the absolute path `/ro/<token>`, which loses the `/app` prefix. The stated `Location` value is right only if the header is set directly.
- Recommendation: Add "set the `Location` header and call `WriteHeader(303)`; do not use `http.Redirect`".

### Small gaps in the change list - Severity: Nit
- Affected scope: 4.6 rows 1, 3, 8 and 11
- Finding:
  - `README.md:12` states the product version, but row 8 gives `README.md` only the counts and row 11 omits it.
  - Two header comments become false and are not mentioned: `dashboard/readonly_link.go:8` ("The route is GET-only") and `dashboard/readonly_timeline.go:6-7` ("no name, no note, no answer").
- Recommendation: Add the version to the `README.md` entry, and both comments to rows 1 and 3.

## Sections that hold

- **Identifiers and counts:** D-180 and TC-1533 to TC-1536 are the next free values. The totals 1527, 1346 and 179 follow from the change list and match the figures in `README.md`, `deploy/check-workspace.sh` and the decision log.
- **Single use:** `AnswerExternal` refuses a second answer under the store's lock, as the design claims (`dashboard/external_inbox.go:279-295`).
- **Mint route (4.1):** The order of checks, the status codes and the expiry cap are fully specified.
- **Phasing:** The phases are ordered correctly and each has an exit condition. The gap is the phase 1 filter noted above.

Counts: B=1 M=4 N=3
