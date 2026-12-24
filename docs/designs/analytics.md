# Analytics: which coding policies are broken, where, by whom and when

Status: **Approved** in advance by the operator, who asked on 2026-12-24 that the work go through to the merge without a further question. Revision 2, after round 1: five reports `reviews/analytics-*-review-1.md`, no Blocker, triage in `reviews/analytics-triage-1.md`.
Numbers claimed: D-163, TC-1438 and up, v0.123.0 (the next free ones at base `6453e9a`; a branch that merges first takes them and this one takes the next).

Words used here:

- **Policy code**: the id of a coding policy, `GO-`, `FE-` or `AT-` and three digits (`policyNumberRe`, `dashboard/policynumber.go:38`).
- **Reviewer card**: the task whose AI turn reviews one pull request once. A re-review is another card (`reviewRound`, `dashboard/reviewoutcome.go:43`).
- **Finding**: one numbered item of a review. **Reply**: the raw text the reviewer answered, an `Artifact` of kind `reply` (`dashboard/runner.go:240`).
- **Tracker**: the operator's task tracker, whose directory says which verified GitHub login belongs to which person (`trPerson`, `dashboard/tasktracker.go:807`).

## 1. The problem

The operator wants a new top-bar menu, Analytics, that shows: (1) for every repository (three today), its most frequent violations, as bars; (2) the same by GitHub account, with the developer's name from the tracker; (3) violations per day, and the ten most violated policies; (4) a heatmap of policy codes over days, weeks, months or years. This repository is public, so no real name may enter it.

GAOS cannot answer any of it today. A finding exists only inside the reply's text, and the start deliberately does not load replies (`dashboard/store_arcade.go:2192`), because reading large texts at once ran the database out of heap (`:1791`). The pull request's author is on another row that is deleted about 30 days after its last read (`dashboard/pullrequests.go:33`).

## 2. What is counted

**One violation** is one distinct (repository, pull request number, policy code, file path) among the findings that were posted.

- Repositories are compared in lower case, as `prRefKey` does (`dashboard/reviewoutcome.go:68`).
- Its time is the end of the earliest review that reported it. A re-review is told to repeat every point still open (`dashboard/rereview.go:526`), so counting reports would count one mistake up to three times.
- Line numbers are not in the key: they move between commits. So two breaches of one policy in one file count once, and so do two findings of one policy that name no file. The page says so.
- Not counted: a finding without a policy code (`[GENERAL]`, `[PP-n]`, `[PROMPT-INJECTION]`), one GAOS took off before the post (D-152), an item of a clean review that lists what was checked, and every `Defect`.

**One reviewed pull request** is dated by its earliest review that could be read and had a catalog. It is **clean** when no review of it reported a violation. So the share of clean pull requests is taken over one set: those first reviewed in the period. A pull request whose reviews were all unreadable or had no catalog is in neither number.

## 3. Storage

One small record per posted reviewer card, in the new `dashboard/reviewtally.go`:

```go
type TallyFinding struct {
	Code string `json:"c"`
	Path string `json:"p,omitempty"` // at most 300 bytes
}
type ReviewTally struct {
	ID, ProductID, Repo string // ID is the card's id; Repo is owner/repo as the card's key has it
	Number, Round       int
	Author              string // the forge login, "" when not known; never a name
	NoAuthor            bool   // nobody can say any more: final
	Auto                bool   // opened by GAOS or a bot, not by a person
	Catalog             bool   // the review had a policy catalog
	Unread              bool   // an old review whose reply or prompt is gone
	At                  int64  // the end of the card's last run
	Findings            []TallyFinding // at most 100
}
```

- Schema file `dashboard/schema/34-review-tally.sql`: vertex `ReviewTally`, `productId`, `repo`, `number`, `round`, `author`, `noAuthor`, `auto`, `catalog`, `unread`, `reviewedAt` (LONG), `findingsJSON` (STRING), unique index on `(tenantId, id)`; every statement `IF NOT EXISTS`. That is vertex type 38 (`dashboard/schema_test.go:49`).
- Store: `ReviewTallies(ctx) ([]ReviewTally, error)` and `SaveReviewTallies(ctx, []ReviewTally) (Result, error)`, on `Store`, `MemStore`, `ArcadeStore` and `readOnly`. A save replaces the row with the same id. `Result.ReviewTallies` carries the rows to `writeResult`, the way `Result.PolicyProposals` does (`dashboard/store_arcade.go:835`).
- No event is emitted. The row is derived data kept outside the event stream, as `PullRequest` is (`dashboard/pullrequests.go:14`); this is the exception to BR-02 that D-163 records.
- All rows are loaded at start, in pages of 500 ordered by id. A row is well under 2 KB in the usual case; ten thousand reviews are a few MB.
- **Prune.** The row survives a prune of the conversation it came from. `pruneKept` and `pruneFormText` (`dashboard/conversation.go:87`) say so: "analytics rows (repository, pull request, author, policy codes, file paths)".

**Parsing** is one pure function, `tallyFindings(severity, body string, known map[string]string)`, over `reviewItems`, `itemAnchor`, `findingCitation(item, known)` and `headSeverity`. An item counts when its citation is in `known` and matches `policyNumberRe`. In a review of severity `none`, an item whose own severity is missing or `none` is skipped first, as in `sortReview` (`dashboard/policygap.go:180`).

**New reviews.** `prReviewer.afterRun` (`dashboard/prreview.go`) saves the row right after the review was posted or found on the forge, before the card is resolved, from the sorted `rv.Body` and `facts.IDs`; `Catalog` is `facts != nil`. The author is `fresh.User.Login`, else the stored `PullRequest.Author`. A failed save is logged and never stops the review: the next pass repairs it.

**Old reviews.** `tallyPass` runs 30 s after the start and then every 10 minutes, in one goroutine:

1. List the reviewer cards for which `cardPosted` is true and that have no row, the newest first.
2. One card at a time, 1 s apart: `Conversation` (`dashboard/store_arcade_blueprint.go:70`) gives the last attempt's reply and prompt. One card's texts are in memory at once, never more.
3. `parsePRReview`, then `stripMarkers`, then `tallyFindings`. `known` is every cited policy code that stands in the prompt, the rule `reviewPoints` uses (`dashboard/rereview.go:485`): what the catalog did not have was never posted. `Catalog` is true when the prompt holds `codingPolicyHeading`. A reply or prompt that is empty or cannot be parsed gives a row with `Unread`.
4. The author: the stored pull request, else one forge read per pull request, at most 100 per pass (a limit per start would leave a long history without authors until the next deploy). A 404 or 410 sets `NoAuthor` and is never asked again. A 401, a 429 or a rate limit ends the reads of that forge until the next pass (GitHub and GitLab have their own tokens); any other 403 skips that repository, so that it cannot hold up the others.
5. Rows are saved ten at a time. After the missing cards, rows with findings and without an author are asked for again, inside the same 100.
6. The pass ends when the store has waiting writes (`Waiting`, `dashboard/store_arcade_retry.go`), on a database error, or at shutdown; the next one goes on. A card that failed three times is left until the next start.

The pass keeps the number of posted reviews without a row. While it is not zero, the page says "N older reviews are not counted yet".

## 4. Who sees what

- The page is a back-office view: every signed-in account may open it, signed out nobody. Two controls guard it: `gate` (`dashboard/auth.go:648`) for `/analytics` and `/ui/bo/analytics`, and the check inside `handleBOSheet` (`dashboard/handlers_bo.go:140`) for `/ui/bo?view=analytics`. It is added to `noStoreView`.
- **"By developer" is for auto-fix admins only** (`prViewerIsAdmin`, `dashboard/prview.go:670`), logins included: a login often names the person, and BR-63 gives the tracker's per-person table to them alone. For everybody else the server leaves the section's data out of the answer and the section says who may see it. A read-only account that is not an admin is such a viewer.
- The tracker's display name is looked up when the page is built, from the directory in memory, through the bindings of the products that own the rows. It is never stored, logged, put in an event or sent to a model. The breaker is not consulted: a directory that was read stays usable in an outage. When products give two different names for a login, the first in product order is shown. A login without a name keeps its bar and reads "not linked in the task tracker".
- `Auto` rows are one bar, "Opened by GAOS or a bot". `Auto` is true when a stored GAOS record names the pull request (a `FixPR` that is not a revision, or a repository card's pull request) or the login ends with `[bot]`. A branch name alone never counts, because the author chooses it. A pull request labelled `ai-assisted` but opened by a person stays with that person. Rows without an author are one bar, "Author not recorded".
- **Retention.** 24 months after a review, the pass empties `Author` and sets `NoAuthor`. The counts stay, without a person.
- The section says: the count is for who opened the pull request, who need not have written the line, and an AI review can be wrong.

## 5. The page

Address `/analytics`, query `by=week|month|year` (day is the default and is left out), `repo=owner/repo` and `codes=all`. All are validated; `repo` must be one of the repositories that have rows.

One filter row scopes everything, so all numbers agree:

| `by` | Buckets | Compared with |
|---|---|---|
| day | the last 30 days | the 30 before |
| week | the last 26 weeks, from Monday | the 26 before |
| month | the last 12 months | the 12 before |
| year | the last 5 years | the 5 before |

Bucket edges are midnights in the page's zone (`pageZone`, D-160), computed with `time.Date` and `AddDate`, never by dividing seconds. The last bucket is the current, unfinished one. The comparison is shown only when the oldest row is not younger than the start of the period before and that period is not zero; otherwise it reads "no full earlier period to compare".

From top to bottom:

1. **Four figures**: violations, with the change; pull requests reviewed; share of them that is clean; policies violated (distinct codes). More violations is worse, so an increase wears the bad colour, with an arrow and words.
2. **Violations over time**: one column per bucket. The highest and the last column carry their number. A table of the same numbers sits in a `<details>`.
3. **By repository**: one card per repository, most violations first, each with its five most violated codes as horizontal bars, code, title and count. All cards share one scale. A repository without a violation in the period says "No violation in N reviewed pull requests"; one whose reviews never had a catalog says "Reviewed without a policy catalog, so nothing is counted".
4. **Top 10 policies** and **By developer** (§4), side by side from 1000 px: ranked horizontal bars. A developer's row also names the code they break most. The ten largest developers are shown and the rest sit in a `<details>`.
5. **Heatmap**: a real table, one row per code, most violations first, one column per bucket. A cell shows its number and one of five steps of one hue; the steps are fifths of the largest cell, rounded up, and zero is empty. Twenty codes are shown until `codes=all`. It scrolls sideways inside its card, with the code column fixed.

Equal counts are ordered by code, login or repository name.

Titles come from `policyNumbers.index(ctx, kind, false, 0)` (`dashboard/policynumber.go:448`), which holds retired policies too, serves its last good copy and never makes the page wait. It needs `GAOS_POLICY_REPOS`; without a title the bare code is shown.

**Form.** Server-rendered template (`templates/analytics.html`), CSS in `app.css`, one new script `static/analytics.js` for the tooltip only. No library, no build step, no request to another host. One hue for all bars, because length already carries the amount; the heatmap has its own ramp `--heat-1` to `--heat-5` in both themes, its number readable on every step. Nothing is said by colour alone.

**Motion.** Bars grow once (`transform`, 240 ms, `--ease-out`) when the page is opened without a filter, and not when a filter changes, because that is done often. Reduced motion turns it off (`app.css:705`).

**Tooltip.** One element, filled with `textContent`, on hover, focus and tap. Everything in it is also on the page or in its tables.

**Menu.** "Analytics" is a plain link after Contacts in the top bar (`templates/backoffice.html:106`).

## 6. Files

| File | Change |
|---|---|
| `dashboard/reviewtally.go` (new) | the types, `tallyFindings`, both stores' methods, the save after a post, the pass |
| `dashboard/schema/34-review-tally.sql` (new), `dashboard/schema_test.go` | the vertex type; 37 becomes 38 |
| `dashboard/analytics.go` (new) | the pure aggregation: rows, filter, `now` and zone in, page model out |
| `dashboard/analytics_view.go` (new) | the filter, address, names, titles, `buildAnalytics` |
| `dashboard/store.go`, `dashboard/store_mem.go`, `dashboard/store_arcade.go` | the interface, `Result.ReviewTallies`, the map, the write and the load |
| `dashboard/prreview.go` | one call after the post |
| `dashboard/conversation.go`, `dashboard/conversation_test.go` | the prune's two texts |
| `dashboard/main.go` | the pass's start |
| `dashboard/urls.go`, `dashboard/view.go`, `dashboard/handlers_bo.go`, `dashboard/integrations.go` | the view, its address, its field, its case, `noStoreView` |
| `dashboard/templates/analytics.html` (new), `backoffice.html`, `page.html` | the page, the link and dispatch, the script tag |
| `dashboard/static/app.css`, `dashboard/static/analytics.js` (new) | the look, the tooltip |
| `dashboard/reviewtally_test.go`, `dashboard/analytics_test.go` (new); `store_conformance_test.go`, `urls_test.go`, `auth_test.go`, `bo_menu_test.go`, `main_test.go` | tests |
| `landing-page/index.html` | the published figures for vertex types and graph types, one more each |
| `pustaka/docs/product/decision-log.html`, `pustaka/docs/product/qa-test-plan.html`, `pustaka/docs/changelog.html`, `pustaka/docs/assets/toc.js`, `pustaka/docs/assets/toc/product.js`, `README.md`, `deploy/check-workspace.sh`, `.claude/rules/qa-test-plan.md` | D-163, the register and every count, v0.123.0 |

## 7. Order and tests

| Phase | Done when |
|---|---|
| 1. Schema, types, store | the conformance suite passes on `MemStore` |
| 2. Parsing, the save after a post, the pass | `go test ./...` in `dashboard/` |
| 3. Aggregation, view, routes | the same |
| 4. Template, CSS, script | the same, and the browser check below |
| 5. Records | `go run . check ./docs` and `go test ./...` in `pustaka/`, `deploy/check-stacks.sh`, `deploy/check-workspace.sh` |

Each line is one `func Test…` and one register row, from TC-1438 up; a case of the store conformance suite gets no row.

- Parsing: a code of the catalog, an unknown one before a known one, `GENERAL`, a clean review's untagged and `(none)` items, a code in a path or a fence, no path.
- A posted review is saved with author, catalog and findings; a failed save does not stop the review.
- The pass: only posted cards without a row, last attempt only, a finding the prompt's catalog did not have is left out, an empty prompt is unread, waiting writes end it, a failing card is given up after three times.
- The author: 404 is final, a rate limit ends the reads, a plain 403 skips one repository, the limit of 100, the 24 months, who is `Auto` and that a branch name is not enough.
- Counting: a re-review counts once at the first time, repositories in two spellings are one, clean pull requests over their own set.
- Buckets: edges in the zone, a summer-time change, Mondays, the comparison's three states.
- Ranking, ties, limits and the heatmap's steps.
- The filter and address refuse unknown values.
- An admin sees login and name; another account's answer holds neither; two names resolve by product order; a login without a name.
- The three addresses signed out, and `no-store` signed in.
- Hostile titles, paths and logins are escaped; an empty store renders; a missing title falls back to the code.

`readOnly` and the paged load are covered by the conformance suite and by review. Fixtures use invented names only (`dev-one`, `acme/api`).

By hand: the page in a browser at 1440, 900 and 390 px in both themes, empty and with worst-case data. This is one more register row.

## 8. Alternatives

- **Parse replies when the page opens.** Rejected: it reads every reply each time, which is the read that already took the database down.
- **One row per finding.** Rejected: a review without findings would leave no row, so there would be no denominator, and one card would need many writes.
- **Count from `Defect` rows.** Rejected: there is one per pull request, only for some low reviews, without a policy code.
- **Store the tracker's name in the row.** Rejected: BR-63 keeps it in memory.
- **A chart library.** Rejected: the dashboard has no build step, and bars and a table need none.
- **Let `Contact` be the name map.** Rejected: a contact needs a destination and changes who is notified.

## 9. Risks and limits

- Old reviews whose reply was pruned are counted on the page as unreadable, not guessed.
- A policy code named elsewhere in an old prompt (in the diff, say) counts as known. That is the same limit a re-review has.
- Reading one card also reads its earlier attempts' prompts, so a card with many retries costs more than one prompt. It is still one card at a time.
- A renamed account appears twice. A person the tracker no longer lists appears by login.
- Rolling back to v0.122.0 is safe: the older binary ignores the new vertex type.

## 10. Not changed

The review, its text, what is posted, the severities, the policy proposals, the read-only links, the notifications, and what a model is sent. No live refresh: a reload shows new reviews. No export.
