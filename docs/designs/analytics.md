# Analytics: which coding policies are broken, where, by whom and when

Status: **In Review**, revision 1. Asked for by the operator on 2026-12-24, who asked in advance that the work go through to the merge without a further question.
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

**One violation** is one distinct (repository, pull request number, policy code, file path) in the reviews that reached the forge.

- Its time is the end of the earliest review that reported it. A re-review is told to repeat every point still open (`dashboard/rereview.go:526`), so counting reports would count one mistake up to three times.
- Its severity is the worst one reported for it.
- Line numbers are not in the key: they move between commits. So two breaches of one policy in one file count once. The page says so.
- Not counted: a finding that cites no policy code (`[GENERAL]`, `[PP-n]`, `[PROMPT-INJECTION]`), an item of a clean review that only lists what was checked (`dashboard/policygap.go:180`), and every `Defect`.

## 3. Storage

One small record per posted reviewer card, in the new `dashboard/reviewtally.go`:

```go
type TallyFinding struct {
	Code     string `json:"c"`
	Path     string `json:"p,omitempty"` // at most 300 bytes
	Severity string `json:"s"`           // low | medium | high | critical
}
type ReviewTally struct {
	ID, ProductID, Repo string // ID is the card's id; Repo is owner/repo as the card's key has it
	Number, Round       int
	Author              string // the forge login, "" when not known; never a name
	Auto                bool   // opened by GAOS or by a bot, not by a person
	Unread              bool   // an old review whose reply is gone
	At                  int64  // the end of the card's last run
	Findings            []TallyFinding // at most 100
}
```

- Schema file `dashboard/schema/34-review-tally.sql`: vertex `ReviewTally`, `productId`, `repo`, `number`, `round`, `author`, `auto`, `unread`, `reviewedAt` (LONG), `findingsJSON` (STRING), unique index on `(tenantId, id)`; every statement `IF NOT EXISTS`.
- Store: `ReviewTallies(ctx) ([]ReviewTally, error)` and `SaveReviewTallies(ctx, []ReviewTally) (Result, error)`, on `Store`, `MemStore`, `ArcadeStore` and `readOnly`. A save replaces the row with the same id. `Result.ReviewTallies` carries the rows to `writeResult`, the way `Result.PolicyProposals` does (`dashboard/store_arcade.go:835`). No event is emitted, so the closed event catalog (BR-05) is untouched.
- All rows are loaded at start. A row is well under 2 KB in the usual case; ten thousand reviews are a few MB. They are read in pages of 500 ordered by id, so no start asks for an unbounded answer.

**New reviews.** `prReviewer.afterRun` (`dashboard/prreview.go`) saves the row right after the review was posted or found on the forge, before the card is resolved. Findings come from the sorted, validated `rv.Body`; the author from `fresh.User.Login`, else the stored `PullRequest.Author`. A failed save is logged and never stops the review: the backfill repairs it at the next start.

**Parsing** is one pure function, `tallyFindings(severity, body)`, over the parsers that exist: `reviewItems`, `itemAnchor`, `findingCitation(item, nil)`, `headSeverity`. A severity that is missing or `none` becomes `medium`; an item with neither a severity nor `none` in a review of severity `none` is skipped.

**Old reviews.** `backfillTallies` runs once per start in its own goroutine, 30 s after it:

1. List the reviewer cards for which `cardPosted` is true and that have no row.
2. Take 10 cards. For each, the last run (`Runs`) gives the reply's id and `EndedAt`. Read those replies by id through a new store method, `Replies(ctx, runIDs) (map[string]string, error)`, which refuses more than 25 ids. It is `artifactBodies` (`dashboard/store_arcade_blueprint.go:104`) for replies only, never prompts.
3. Parse, find the author (the stored pull request, else one forge read per pull request, at most 300 per start), save the 10 rows in one mutation, wait 2 s, go on.
4. Stop when the store has waiting writes (`Waiting`, `dashboard/store_arcade_retry.go`), on any database error, or at shutdown. The next start continues, because the rows already saved are skipped.

An empty reply gives a row with `Unread`. A row that has findings but no author is tried again at each start, inside the same limit of 300.

## 4. Who sees the names

- The page is a back-office view: every signed-in account may open it, signed out nobody (`gate`, `dashboard/auth.go:648`). It is added to `noStoreView`.
- **Everybody signed in sees the GitHub login. Only an auto-fix admin sees the tracker's display name**, because BR-63 gives the tracker's per-person table to them alone. For others the server does not put the name in the page at all. The decision is made with `prViewerIsAdmin` (`dashboard/prview.go:670`).
- The name is looked up when the page is built, from the tracker directory in memory, through the binding of the products that own the rows. It is never stored, logged, put in an event or sent to a model. The breaker is not consulted: a directory that was read stays usable in an outage. When products give two different names for a login, the first in product order is shown.
- A login without a name keeps its bar. An admin reads "not linked in the task tracker" under it.
- `Auto` rows are one bar, "Opened by GAOS or a bot". `Auto` is true when `gaosOpened` says so (`dashboard/prrevision.go:175`), the head branch starts with `gaos/`, or the login ends with `[bot]`. A pull request labelled `ai-assisted` but opened by a person stays with that person. Rows without an author are one bar, "Author not recorded".
- The page says: the count is for who opened the pull request, who need not have written the line, and an AI review can be wrong.

## 5. The page

Address `/analytics`, query `by=week|month|year` (day is the default and is left out) and `repo=owner/repo`. Both are validated; `repo` must be one of the repositories that have rows. `codes=all` shows every heatmap row.

One filter row scopes everything, so all numbers agree:

| `by` | Buckets | Compared with |
|---|---|---|
| day | the last 30 days | the 30 before |
| week | the last 26 weeks, from Monday | the 26 before |
| month | the last 12 months | the 12 before |
| year | the last 5 years | the 5 before |

Bucket edges are midnights in the page's zone (`pageZone`, D-160), computed with `time.Date` and `AddDate`, never by dividing seconds.

From top to bottom:

1. **Four figures**: violations (with the change against the period before), reviewed pull requests, share of them with a violation, violations per reviewed pull request. More violations is worse, so an increase wears the bad colour, with an arrow and words.
2. **Violations over time**: one column per bucket. The highest and the last column carry their number. A table of the same numbers sits in a `<details>`.
3. **By repository**: one card per repository, most violations first, each with its five most violated codes as horizontal bars, code, title and count. All cards share one scale. A repository with reviews and no violation says "No policy violation recorded in N reviews".
4. **By developer** and **Top 10 policies**, side by side from 1000 px: ranked horizontal bars. A developer's row also names the code they break most. The ten largest are shown and the rest sit in a `<details>`.
5. **Heatmap**: a real table, one row per code, most violations first, one column per bucket. A cell shows its number and one of five steps of one hue. The steps are quarters of the largest cell, and zero is empty. Twenty codes are shown until `codes=all`. It scrolls sideways inside its card, with the code column fixed.

Titles come from the policy catalogs. A page view never waits for them: it reads a map in memory and, when that is older than 10 minutes, starts one background read. Until then, or for a policy that is gone, the bare code is shown.

**Form.** Server-rendered template (`templates/analytics.html`), CSS in `app.css`, one new script `static/analytics.js` for the tooltip only. No library, no build step, no request to another host. One hue for all bars, because length already carries the amount; the heatmap has its own ramp `--heat-1` to `--heat-5` in both themes, its number readable on every step. Nothing is said by colour alone.

**Motion.** Bars grow once (`transform`, 240 ms, `--ease-out`) when the page is opened from the menu, and not when a filter changes, because that is done often. Reduced motion turns it off (`app.css:705`).

**Tooltip.** One element, filled with `textContent`, on hover, focus and tap. Everything in it is also on the page or in its tables.

**Menu.** "Analytics" is a plain link after Contacts in the top bar (`templates/backoffice.html:106`).

## 6. Files

| File | Change |
|---|---|
| `dashboard/reviewtally.go` (new) | the types, `tallyFindings`, both stores' methods, the save after a post, the backfill |
| `dashboard/schema/34-review-tally.sql` (new) | the vertex type |
| `dashboard/analytics.go` (new) | the pure aggregation: rows, filter, `now` and zone in, page model out |
| `dashboard/analytics_view.go` (new) | the filter, address, names, titles, `buildAnalytics` |
| `dashboard/store.go`, `store_mem.go`, `store_arcade.go` | the interface, `Result.ReviewTallies`, the map, the write and the load |
| `dashboard/prreview.go` | one call after the post |
| `dashboard/main.go` | the backfill's start, the catalog client for the titles |
| `dashboard/urls.go`, `view.go`, `handlers_bo.go`, `integrations.go` | the view, its address, its field, its case, `noStoreView` |
| `dashboard/templates/analytics.html` (new), `backoffice.html`, `page.html` | the page, the link and dispatch, the script tag |
| `dashboard/static/app.css`, `static/analytics.js` (new) | the look, the tooltip |
| tests | `reviewtally_test.go`, `analytics_test.go` (new); `store_conformance_test.go`, `urls_test.go`, `auth_test.go`, `bo_menu_test.go`, `main_test.go` |
| records | D-163 in the decision log; the register and its counts; the changelog, `toc.js`, `toc/product.js`, `README.md`, `deploy/check-workspace.sh`, `.claude/rules/qa-test-plan.md` |

## 7. Tests

Each is one `func Test…` and one register row: parsing (codes, `GENERAL`, a clean review's checklist, a code in a path or a fence); a review posted is saved with its author; a failed save does not stop the review; the backfill reads only missing cards, in batches, last attempt only, and stops on waiting writes; a re-review counts once, at the first time, with the worst severity; bucket edges in the zone, a summer-time change included; ranking and ties; the filter refuses unknown values; an admin sees the name, another account's page does not contain it; signed out sees nothing; hostile titles, paths and logins are escaped; an empty store renders. The store's round trip is a case of the conformance suite. Fixtures use invented names only (`dev-one`, `acme/api`).

Done means: `go vet` and `go test ./...` in `dashboard/`, `go test ./...` and `go run . check ./docs` in `pustaka/`, `deploy/check-stacks.sh` and `deploy/check-workspace.sh` pass, and the page was looked at in a browser at 1440, 900 and 390 px in both themes, empty and with worst-case data.

## 8. Alternatives

- **Parse replies when the page opens.** Rejected: it reads every reply each time, which is the read that already took the database down.
- **One row per finding.** Rejected: a review without findings would leave no row, so there would be no denominator, and one card would need many writes.
- **Count from `Defect` rows.** Rejected: there is one per pull request, only for some low reviews, without a policy code.
- **Store the tracker's name in the row.** Rejected: BR-63 keeps it in memory.
- **A chart library.** Rejected: the dashboard has no build step, and bars and a table need none.
- **Let `Contact` be the name map.** Rejected: a contact needs a destination and changes who is notified.

## 9. Risks and limits

- Old reviews whose reply was pruned are counted on the page as unreadable, not guessed.
- In an old review a serious finding with an invented code looks like a real one. It is shown as its bare code.
- A renamed account appears twice. A person the tracker no longer lists appears by login.
- Rolling back to v0.122.0 is safe: the older binary ignores the new vertex type.

## 10. Not changed

The review, its text, what is posted, the severities, the policy proposals, the read-only links, the notifications, and what a model is sent. No live refresh: a reload shows new reviews. No export.
