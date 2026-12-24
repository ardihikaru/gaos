# Analytics: security review, round 1 (2026-12-24)

Reviewed: `docs/designs/analytics.md`, revision 1.

**What this proposes**

- A new back-office view, `/analytics`. It counts coding-policy violations from posted AI reviews, by repository, developer, policy and time.
- Each posted reviewer card gets a permanent `ReviewTally` row. It holds the repository, pull request number, forge login, time, and up to 100 findings of code, path and severity.
- New reviews write the row right after the post. A background job fills in old reviews from stored replies, with up to 300 forge reads per start.
- Every signed-in account sees violations per forge login. Only auto-fix admins also see the tracker's display name.
- The page is server-rendered, with one small tooltip script. It sends nothing new to a model and adds no new external origin.

**How the existing system works, per this document**

- Findings exist only inside the stored reply text, which is not loaded at start because large reads exhausted the database heap.
- The pull request's author is on a separate row, deleted about 30 days after its last read.
- The tracker directory links verified logins to people and lives in memory only. BR-63 gives its per-person table to auto-fix admins.
- Back-office views need a session, enforced by `gate`. Sensitive views are marked `no-store`.

**Trust boundaries**

| Boundary | Result |
|---|---|
| Browser to dashboard | Sessions are real now: `dashboard/auth.go:668-691` checks them, and the admin test at `dashboard/prview.go:670` fails closed. See SEC-1 and SEC-4. |
| Dashboard to ArcadeDB | Id lists are bound parameters and capped at 25. See SEC-2 for retention. |
| Dashboard to forge | Existing client and token. See SEC-5. |
| Pull request author to stored data | Paths, codes and branch names are influenced by the author. Rendering is through escaped templates and `textContent`, with hostile-input tests planned. See SEC-3 and SEC-6. |
| Dashboard to model provider | Not touched. |

GitLab logins carry a `gitlab:` prefix (`dashboard/gitlab.go:547`), so they cannot match another person's GitHub login. I found no problem there.

### SEC-1 A ranked per-person violation table is open to every account, including read-only ones - Severity: Medium
- Component: authorisation, personal data (BR-63)
- Evidence: `docs/designs/analytics.md:68-69`, `docs/designs/analytics.md:95`; `pustaka/docs/product/brd.html:1314`; `dashboard/auth.go:687`
- Attack path: Any signed-in account, read-only included, can open "By developer" and read who breaks which policy most. BR-63 lists GitHub logins among the people data and keeps the per-person table for auto-fix admins. The design hides only the display name, but a login often identifies the person by itself. The logins here come from the forge, not the tracker, so BR-63 may not strictly apply. The document does not argue that; it treats hiding the name as enough.
- Remediation: Build the "By developer" section only when `prViewerIsAdmin` is true, and leave it out of the server's response for others. If the wider audience is intended, record it in D-163 as an explicit decision that amends or interprets BR-63, naming read-only accounts. Test the read-only case.
- Effort: small

### SEC-2 Per-person records are kept forever, with no way to delete them - Severity: Medium
- Component: data retention
- Evidence: `docs/designs/analytics.md:30-51`, `docs/designs/analytics.md:140-149`; `dashboard/pullrequests.go:32-33`; `dashboard/store.go:174`, `dashboard/store.go:244`
- Attack path: Today the author is dropped with the pull request row, and an operator can prune a card's conversation. The new row copies the login, file paths and severities out of both and outlives them. Anyone with an account or a database backup can read a person's history years later, including after they leave. The longest view is five years, yet nothing deletes older rows.
- Remediation: State a retention period, at most the five years the page can show plus its comparison period. Prune past it, or blank `author` after a shorter period and keep the anonymous counts. Say what happens to a row when its conversation is pruned, and give an operator a way to clear one login.
- Effort: small

### SEC-3 The tally can blame a developer for findings GAOS never posted, or under the wrong code - Severity: Medium
- Component: integrity of per-person data
- Evidence: `docs/designs/analytics.md:21`, `docs/designs/analytics.md:55`, `docs/designs/analytics.md:59-61`, `docs/designs/analytics.md:143`; `dashboard/prreview.go:856-888`; `dashboard/policygap.go:129-140`, `dashboard/policygap.go:183-198`
- Attack path:
  - The backfill parses the raw reply. Since D-152 the posted review is the sorted one, with uncovered findings removed. A withheld or dropped finding that cites an unknown code is therefore counted against the author, although section 2 counts only what reached the forge. The author never saw it and cannot contest it.
  - `findingCitation(item, nil)` returns the first code in the head. The live path passes the catalog and prefers a known code. A finding that names an invented code before a real one is stored under the invented code, for new reviews too.
  - Section 9 admits this only for old reviews with invented codes.
- Remediation: Pass the catalog's ids to `tallyFindings`. On the live path use the `facts.IDs` already in hand. In the backfill run `sortReview` with the current catalog and tally `Kept`. When no catalog can be read, mark the row as unverified and keep it out of the per-person figures. Test a reply with a withheld finding and one with two codes.
- Effort: small

### SEC-4 The access claim names a control that does not cover every route to the view - Severity: Low
- Component: authentication
- Evidence: `docs/designs/analytics.md:68`, `docs/designs/analytics.md:127`; `dashboard/auth.go:565`; `dashboard/handlers_bo.go:140-148`
- Attack path: None today. The document says `gate` keeps signed-out visitors out, but `GET /ui/bo` is on the gate's public list and takes the view name from the query. Only the check inside `handleBOSheet` protects `view=analytics` there. A later change to that handler could expose per-person data while the design still says the gate covers it.
- Remediation: Name both controls. Make the signed-out test cover `/analytics`, `/ui/bo/analytics` and `/ui/bo?view=analytics`, and check `no-store` on all three when signed in.
- Effort: quick-win

### SEC-5 Unresolvable authors use the shared forge quota again at every start - Severity: Low
- Component: outbound forge calls, availability
- Evidence: `docs/designs/analytics.md:61-64`
- Attack path: A row with findings but no author is retried at every start. A deleted repository or a revoked token never resolves, so the same rows can fill the 300-read limit each time and starve newer ones. Repeated restarts multiply the reads on the credentials that also serve reviews. The stop conditions cover database errors and shutdown, not forge errors.
- Remediation: Record a final "author not available" state for a 404 or 410 and do not retry it. Stop forge reads for that start on a 401, 403, 429 or rate-limit answer. Test both.
- Effort: small

### SEC-6 A developer can leave their own bar by choosing a branch name - Severity: Low
- Component: integrity of attribution
- Evidence: `docs/designs/analytics.md:72`; `dashboard/prrevision.go:174-185`
- Attack path: Any head branch that starts with `gaos/` sets `Auto`, and the author of a pull request chooses that name. A developer who uses the prefix has their violations counted as "Opened by GAOS or a bot". The existing `gaosOpened` check avoids this by requiring a matching stored record.
- Remediation: Set `Auto` from a stored GAOS record or from the login of GAOS's own forge account, not from the prefix alone. If the prefix stays as a fallback for old rows, require that the author is also GAOS's account or unknown.
- Effort: quick-win

Counts: Critical=0 High=0 Medium=3 Low=3
