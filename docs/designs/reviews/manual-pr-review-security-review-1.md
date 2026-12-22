# Manual PR review: round 1, security lens

# Security review: `docs/designs/manual-pr-review.md`

Every `path:line` below is relative to `the worktree`.

## What this proposes

- **Review now.**
  - A button on the Notifications page and a new route, `POST /products/{id}/prs/review`. An auto-fix admin uses it to restart a pull-request review that was dropped while the AI manager switch was off.
  - The client sends only a ref. GAOS finds the stored row, re-reads the pull request, re-applies the draft, fork and stranger gates, and replays an "opened" event to plan the cards.
  - A new store method, `StartReview`, moves the reviewer card `PENDING → READY` and sends it through the board's normal `dispatch`.
- **Repository kind `fe`.** It always selects the frontend reviewer and the frontend policy catalog, without reading the changed files. An automation-only repository always gets the `auto` catalog.
- **Policy part.** The cap rises from 36 to 48 KiB, and the reviewer contract shows examples in the attached catalog's own style.

## How the existing system works, per this document

- With the switch off, an opened pull request gets an `ai:dropped` notice and no reviewer card. The event cursor has moved on, so nothing brings it back.
- `replanCapped` already re-plans pull requests that waited for card room, using `prepare` and then `handle`. The new path copies those steps.
- The board's `dispatch` applies the switch, runner, readiness, one-live-turn, drift, context and egress gates. An operator cannot move a card from backlog to ready.
- The reviewer role follows the changed files unless the repository is `be` or automation-only. The policy catalog follows the repository kind, then the role.
- A catalog that does not fit the cap is rendered at a leaner detail tier.

## Trust boundaries touched

| Boundary | Authentication and authorisation | Validation | If the far side fails |
|---|---|---|---|
| Browser → dashboard | Verified session, origin check and read-only refusal (`dashboard/auth.go:640-691`), then the admin list | 8 KiB form; ref matched to a stored row | Toasts; see SEC-3, SEC-4, SEC-8 |
| Dashboard → forge | GAOS's read token | Ownership is not checked before the read (SEC-1) | 424 |
| Dashboard → gateway | Existing `dispatch`, all gates kept | Egress pass | Card stays `READY` |
| Policy portal → packet | Optional bearer token | Fences neutralised, only examples pre-screened (SEC-6) | No policy |

The review brief says the back-office cookie "checks nothing". That is out of date in this tree: `sessionFrom` verifies it (`dashboard/auth.go:422-438`). The design's admin-only rule can therefore be implemented.

## Findings

### SEC-1 The route can read a repository the product no longer lists - Severity: Medium
- Component: `reviewNow`, dashboard → forge
- Evidence:
  - `docs/designs/manual-pr-review.md:71-72` claims this cannot happen, and the checks at `:59-69` include no ownership check.
  - Unlinking removes the repository, its kind and its GitLab pin, but not its pull-request rows (`dashboard/repolinks.go:157-180`).
  - `prepare` calls the forge without checking ownership (`dashboard/prflow.go:1090-1094`). `handle` checks it only afterwards (`:577-580`).
  - The sibling route does check first (`dashboard/fixprpoll.go:542-545`).
- Attack path: An admin clicks an old notice, or posts its ref, after the repository was unlinked. GAOS uses its token on a repository the operator withdrew. On GitLab the pin is gone too, so if no product lists the path, `projectID` accepts whatever project it now names (`dashboard/gitlab.go:402-425`). That weakens BR-70.
- Remediation:
  - Before `prepare`, require `productOwns(m.Repos, owner, repo)` and answer 422 "GAOS no longer follows this repository for this product."
  - Add the same condition to the button in §2.1.
  - Add a test that no forge call is made.
- Effort: quick-win

### SEC-2 A click on one product can plan work on another and report that nothing happened - Severity: Medium
- Component: `reviewNow` → `handle`, product isolation
- Evidence:
  - `docs/designs/manual-pr-review.md:98-99` sends this case to the 409 at `:95`, "GAOS planned no review for this pull request."
  - `handle` plans on the first product that lists the repository (`dashboard/prflow.go:577-580`, `:649`).
  - A reviewer card there can be marked for unattended start (`:397-398`).
- Attack path: Where two products list one repository, an admin acting on product B creates cards on product A. If A is listed for unattended work, a paid turn can start there. The admin is told nothing was planned.
- Remediation: Before any forge call, find the first product that lists the repository. If it is not the product in the URL, refuse with 409 and name the owner. Alternatively, pass the product id into the planning step. Test that the other product gains no card.
- Effort: small

### SEC-3 No rate limit or single-flight on a route that makes forge reads - Severity: Medium
- Component: new route, shared forge read token
- Evidence:
  - The refusals at `docs/designs/manual-pr-review.md:59-69` include no limit.
  - One click reads the pull request in `prepare` and again in `handle`. It can also list the files twice, for classification and for context (`dashboard/prflow.go:626`, `:645`, `:894`), at up to 30 pages a listing (`dashboard/github.go:242-247`).
  - The comparable re-sync route has a ten-a-minute limit, a per-row busy guard and a 15-second timeout (`dashboard/fixprpoll.go:504`, `:546-571`).
- Attack path: Repeated clicks, or a script holding an admin session, on a pull request that ends without a card (fork, stranger, no reviewer assigned) repeat the reads each time. That can exhaust the token's quota and stall the poller and other reviews. Card de-duplication does not help, because no card exists.
- Remediation: Share the re-sync window or add an equal one. Add a per-row in-flight guard and a bounded timeout. Specify the 429 and "busy" toasts and test them.
- Effort: small

### SEC-4 The person who starts a paid review is not recorded - Severity: Medium
- Component: `StartReview`, audit trail
- Evidence:
  - `docs/designs/manual-pr-review.md:103` gives the method no actor, and `:104` uses the plain `dispatch` rule.
  - `:118` exempts the start from the daily cap because "a person asked for it".
  - A move names an account only when an actor is passed (`dashboard/runner.go:472-475`).
  - Re-sync logs a hashed handle (`dashboard/fixprpoll.go:594`).
- Attack path: A misused or stolen admin session can start uncapped turns. The events look the same as any board dispatch, so nobody can tell which account did it.
- Remediation: Pass the account to `StartReview`. Put `actorAlias` on the `PENDING → READY` event, with a distinct rule if wanted, and log `actorHandle`. No new event type is needed. Assert it in `TestReviewNowPlansAndStartsOneReview`.
- Effort: quick-win

### SEC-5 Kind `fe` removes the CI security checks from workflow changes - Severity: Medium
- Component: reviewer classification
- Evidence:
  - `docs/designs/manual-pr-review.md:127` sets `pr-reviewer-fe` always, with no file read.
  - Today a CI or build file with no backend code selects the automation reviewer (`dashboard/prroute.go:122-123`).
  - Only that role is told to check workflow triggers, untrusted inputs in run steps, unpinned actions and secrets in logs (`dashboard/prreview.go:803-806`).
- Attack path: A contributor to an `fe` repository changes a workflow or `Dockerfile`. The reviewer gets the general baseline and an accessibility, escaping and state lens, but no CI instruction. A risky workflow change is less likely to be flagged. Kind `be` already has this gap; the design extends it and does not list it as a risk.
- Remediation: Keep the `fe` role and catalog, but add the CI sentence to the contract for every `fe` review, or when the diff contains a CI-class file. Otherwise record the loss as an accepted risk in D-143. Test an `fe` pull request that changes a workflow file.
- Effort: small

### SEC-6 The larger cap sends unscreened "Expected Fix" text that can block every review of a kind - Severity: Medium
- Component: policy part, egress pass (BR-32)
- Evidence:
  - `docs/designs/manual-pr-review.md:143-146` moves the frontend and automation catalogs to the tier that includes expected fixes. `:15-17` says they fall below it today.
  - Only examples are screened before rendering (`dashboard/codingpolicy.go:311-319`, `:369`). The expected fix is written unscreened (`:360-366`).
  - One detector match refuses the whole dispatch (`dashboard/egress.go:554-559`).
- Attack path: A catalog editor writes a fix containing a credential-shaped placeholder, which is likely in a policy about secrets. Every review that attaches that catalog is then refused. This fails closed, so nothing leaks, but one edit on another service stops reviews for all repositories of that kind.
- Remediation: Apply the `exampleSafeForEgress` check to the expected fix, and to the summary and title. Omit only the field that matches, and log the policy id and field name, never the text. Add a test with one such policy among sixty.
- Effort: quick-win

### SEC-7 The contract's policy kind is read back from text supplied by the portal - Severity: Low
- Component: `RenderPrompt`, `PolicyKind`
- Evidence:
  - `docs/designs/manual-pr-review.md:147-149` reads the kind from the part's `Stack:` line.
  - That value comes from the response, not the request, and the line is omitted when unknown (`dashboard/codingpolicy.go:390-392`). `Fetch` never compares the two (`:221-233`).
  - Catalog text keeps its newlines (`:305-309`), so a policy body could supply a line of that form.
- Attack path: A misconfigured or altered portal answers an `fe` request with another stack, and the reviewer gets the wrong catalog or example. The closed set limits the effect to review quality.
- Remediation: Reject a catalog whose non-empty `stack` differs from the requested kind. Write the requested kind into the header. Parse only the header, before the first `## ` entry.
- Effort: quick-win

### SEC-8 Start failures that are not gate refusals have no defined answer - Severity: Low
- Component: `StartReview` error handling
- Evidence:
  - `docs/designs/manual-pr-review.md:111-114` defines only "started" and "a gate refused", and says the sentences carry no outside text.
  - `dispatchPersisted` can return a storage error after the turn has already been launched (`dashboard/autofix.go:311-319`, `dashboard/board.go:647-653`).
- Attack path: On a database failure, an implementer following the text would show raw storage error text in the toast. They would also tell the admin the review "has not started" while a paid turn is running.
- Remediation: Print the message only for `ErrRejected`. For any other error, use a fixed text such as "The review's state could not be recorded; check the board", and log the error class. Add the row to §2.4 and a test.
- Effort: quick-win

## Checked, no finding

- **Request forgery and read-only accounts:** the gate covers the new route by default, because any unlisted route needs a session (`dashboard/auth.go:555-558`, `:664-690`).
- **Injection through the ref:** it is only compared with stored rows, and the forge client escapes owner and repository.
- **Dispatch bypass:** `StartReview` uses the shared `dispatch`, so BR-32, BR-38, BR-39 and BR-77 still apply. The live-turn check is repeated under the lock (`dashboard/board.go:614-618`).
- **Fork and stranger gates:** they run in `prepare` and again in `handle` (`dashboard/prflow.go:624-643`).
- **Egress refusal text in the toast:** it names a detector, path and offset, not the matched text (`dashboard/egress.go:557-559`).

Counts: Critical=0 High=0 Medium=6 Low=2
