# AI review on or off, per linked repository

Status: Revision 2, after five reviews · Target: v0.124.0 · Decision: D-165

## 1. Problem

GAOS plans an AI review for every pull request opened in a repository that a product links
(`dashboard/prflow.go:97-104`, `prCardsFor`). An operator wants some repositories of a product to get none,
while the repository stays linked for everything else, and wants to change that later in the dashboard.
Today the only ways are to unlink the repository (`dashboard/repolinks.go`, `SetRepoLinked`), which also stops
its other cards, or to remove the reviewer agents from the whole product (`gateUnassigned`,
`dashboard/prflow.go:463`).

## 2. What changes for a person

In a product's page, the *Repositories* block lists each linked repository with a *kind* select
(`dashboard/templates/backoffice.html:295-305`). Under it comes a second select, for auto-fix admins:

- **AI review: on** (the default)
- **AI review: off**

Everyone else signed in sees the chip *AI review: off* on a repository that has it off, and nothing on the
others. The choice belongs to the product and the repository. It is saved at once, like the kind.

When it is off:

| Event | Result |
|---|---|
| A pull request is opened | No reviewer card, no `AI-initial-review` label, no reviewer classification. The QA automation card is planned as before. The pull request keeps its row on the Pull requests page, with the chip *AI review off* in place of *not reviewed*, and its template is still recorded for the task tracker. |
| A pull request is merged | No review at merge (`prflow.go:249`). All other merge work is unchanged. |
| A pull request that waited for card room gets its turn | Its QA card is planned, no reviewer card, and it stops waiting (§3.3). |
| A person presses **Review now** | The review runs. It is an explicit request for one pull request. With the card cap full it is refused at once, *The card cap is full; try again when a card finishes.*, and nothing is stored: a later turn could not tell it from an ordinary one. A row that already waits for its QA card has no button until its turn, as today. |
| An admin opens the pull request of a repository card (D-156, `startOwnReview`) | The review runs, under the same rule: the click asks for one AI review (BR-56), and Merge OK needs it (BR-82). |
| A person adds `#1-re-review` or `#2-re-review`, or a client asks for a `pr-review` card through the tasks API | Unchanged: explicit requests. |
| A revision round of the auto-fix (D-112) pushed a commit | Unchanged: the round has its own per-product switch and cap, and answers a review that exists, an AI's or a person's. So a pull request that carries the loop's label can still get an AI re-review after a round. |
| A review card that is already on the board | It runs. An admin can cancel it on the board. The toast says so. |

Turning it on again acts on pull requests opened from then on. The ones opened between are not reviewed by
themselves, at merge either; **Review now** covers them while they are open.

## 3. Implementation

### 3.1 Data

`Master.ReviewOff map[string]bool` (`dashboard/model.go`, beside `RepoKinds` at `:433`): the lower-case entries
whose AI review is off; a missing key means on; an empty map is stored as nil. `Master.Clone` copies it
(`:671`). `reviewOffFor(m Master, owner, repo string) bool` reads it.

ArcadeDB: a schema-less document property `reviewOffRepos` of `Product`, a sorted list of strings, written in
`writeMaster` beside `repoKinds` (`dashboard/store_arcade.go:1104`), named in `arcadeProductSelect` (`:2606`)
and read in `load` (`:1952`). `repoKinds` has no schema statement either, so there is no schema file. A
version without this field ignores the property. That version also does not write it, and a rollback followed
by an upgrade keeps the value, because `writeMaster` updates only the properties it names. The property is always written, as an empty list when
nothing is off. `load` drops an entry that is not linked, so an unlink made by the older version is forgotten too.

### 3.2 The setter and the route

`SetRepoReview(ctx, productID, entry string, on bool, actor string) (Result, error)` on `Store`, `MemStore`,
`ArcadeStore` (through `mutate`) and `readOnly` (refuses), in a new file `dashboard/reporeview.go`. It follows
`SetRepoKind` (`dashboard/repokinds.go:157`): an unknown product is `ErrNotFound`; an entry that is not linked
is `repoRefusal{404, "Not linked: …"}`; the value already stored writes nothing and emits nothing; a change
emits the existing event type `RecordUpdated` with rule `repo-review` and the text
`<product>: AI review of <repo> off by <alias>`. No new event type (BR-05).

The route is a new `action=review` of `POST /products/{id}/repos` (`dashboard/repolinks.go`, `handleRepoLink`),
so it inherits its order of checks: admin (403), body cap, known action (400), replay (409), product (404). The
field `review` must be exactly `on` or `off`; any other value, or none, is 422 and stores nothing. It makes no
forge call. Success re-renders the page through `renderBOAfter` with a toast:

- off: `<repo>: AI review is off. New pull requests get no AI review; Review now still works. Reviews already on the board still run.`
- on: `<repo>: AI review is on for pull requests opened from now on.`
- unchanged: `AI review of <repo> is already <on|off>.`

Unlinking a repository forgets the switch, as it forgets the kind (`repolinks.go:165`). The confirmation of
Unlink says "Its kind and its AI review setting are forgotten."

### 3.3 Planning

`PREvent.Asked bool`: set only by `reviewNow` (`dashboard/reviewnow.go:492`, both its callers), never read from
Brain Town, like `NoReview` (`dashboard/braintown_consumer.go:127`).

The planner is the only authority. In `planPullRequestCardsLocked` (`prflow.go:236`), under the store lock,
`off := reviewOffFor(*m, ev.Org, ev.Repo)` and `drop := off && !ev.Asked`:

- opened, `drop`: the `prJobReviewer` spec is left out in the loop that already leaves out unit-test specs
  (`prflow.go:278`), and `Result.Skipped` gets the word `repo-review-off`;
- merged, `drop`: no review at merge (`prflow.go:249`);
- `drop` with nothing to plan: the early return (`prflow.go:362`, `len(fresh) == 0 && len(events) == 0`) clears
  the waiting mark with `clearCapSkippedLocked`. Without it `replanCapped` (`dashboard/prcap.go:126`), which takes
  the oldest waiting pull request first, would take the same one on every tick and hold up the rest;
- `off && ev.Asked`: only the open-card count caps it, not the pull requests waiting ahead, the rule a requested
  re-review has (`planRoundLocked`). When capped it answers `ErrPRSkipped: cap` and marks nothing.
  `whyNoReview` (`dashboard/reviewnow.go:561`) then answers 409 with the sentence of §2.

`prFlow.handle` (`prflow.go:605`) reads the same predicate only to save reads: `classifyReviewerRole` and the
context fetches, which serve a reviewer and may wait for a policy catalog, are skipped. If the switch is turned
on between that read and the planner's, one card is planned with the legacy reviewer role and no context;
`warmContexts` (`prflow.go:1028`) reads the context, and the role stays. That window is one forge read long and
is accepted. `recordTemplate` also runs when `Skipped` contains `repo-review-off` and no card was planned, the rule
D-133 has for `skipAIOff`.

### 3.4 Pages

- `ProductDetail.RepoReviewOff map[string]bool`, keyed by the entry as stored, like `RepoKinds`
  (`dashboard/view.go:152`, `dashboard/handlers_bo.go:407`). The select reuses the `kind-control` form, its
  styles, its busy state and its disabled state, so there is no new CSS. Its id is `review-<slug>`, from the
  entry and not its row.
- If a save fails, the select must not keep showing a value that was not saved: `static/app.js` resets the
  form of a `.kind-control` whose request did not answer 2xx. This also corrects the kind select.
- `dashboard/prview.go`: an open review row with no reviewer card in such a repository shows *AI review off*. A merged or
  closed row says *not reviewed*, as today. Both stay under the *Not reviewed* filter: that is what they are.

## 4. Files

`dashboard/`: `reporeview.go` (new), `reporeview_test.go` (new), `model.go`, `store.go`, `store_arcade.go`,
`store_conformance_test.go`, `repolinks.go`, `repolinks_test.go` (the Unlink sentence), `prflow.go`, `braintown_consumer.go`, `reviewnow.go`, `view.go`,
`handlers_bo.go`, `prview.go`, `templates/backoffice.html`, `static/app.js`.
Docs and registers: `pustaka/docs/integrations/pr-agents.html`, `product/brd.html` (D-165 amends BR-61,
BR-72 and BR-74: a repository with its AI review off gets no reviewer card at open or at merge, and a waiting pull
request of it is planned without one), `product/decision-log.html` (D-165),
`product/qa-test-plan.html`, `changelog.html`, `assets/toc.js`, `assets/toc/product.js`, `README.md`,
`deploy/check-workspace.sh`, `.claude/rules/qa-test-plan.md` (the counts, from the registers).

Order: model, store and setter; planner and flow; route and pages; registers and version. Each step ends with
`go build ./... && go vet ./...` and its own tests; the last with all Go tests, `pustaka check`,
`check-stacks.sh` and `check-workspace.sh` at exit code 0.

## 5. Tests

Each is a Go test and one register row, from TC-1468:

1. The setter: off, on, unchanged, other case, another repository untouched, refusals, unlink forgets.
2. The value survives a restart on ArcadeDB (skipped without a target, like TC-820).
3. An opened pull request with the switch off plans the QA card only, keeps its row, records its template, reads no
   changed files; another repository of the same product still gets a review.
4. No review at merge with the switch off.
5. A waiting pull request with nothing left to plan stops waiting, and the next one gets its turn.
6. Review now still plans and starts a review; with the cap full it is refused and the row does not wait.
7. The route: non-admin 403, missing or unknown value 422, replay 409, success; the page shows the select to
   an admin and the chip to others, and the Pull requests page the chip *AI review off*.
8. The read-only store refuses (in the existing conformance case, no new row).

The form reset of `static/app.js` has no Go test; it is checked by hand in a browser.

## 6. Alternatives

- **A text list of repositories in the auto-fix form.** Rejected: that form replaces the whole record, so an
  omitted field clears the list; and a typed name can be wrong, while a linked row cannot.
- **An environment variable.** Rejected: the operator asked for the dashboard, and it needs a restart.
- **Cancel the queued reviews when switched off.** Rejected: a canceled card is final
  (`reviewCanceled`, `dashboard/reviewnow.go`), so Review now could never review those pull requests.

## 7. Risks

- A merge without any AI review becomes normal for these repositories. That is the request; the chip on the
  Pull requests page shows it while a pull request is open.
- Only the first product that lists a repository gets its events (D-127), so the switch of a second product
  has no effect, like its kind.

- After a rollback, a repository that was unlinked and linked again by the older version comes back with its old
  setting. Check the switches after a rollback and upgrade.

## 8. Not in this change

Per-branch or per-author rules; a switch for the QA automation card; the revision loop; the tasks API.
