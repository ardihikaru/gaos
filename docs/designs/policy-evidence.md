# An added policy proposal shows its evidence: the published policy and the cards that synced it

Status: **Built**, revision 3, 2026-12-23. The operator asked for it on 2026-12-23, after using v0.117.0.
Numbers claimed: D-159, TC-1423 to TC-1428 (D-158 and the numbers before belong to another branch). The version is the next free one at the merge.

Words used here:

- **Proposal**: a `PolicyProposal`. Status `added` means that a person said it is published as a policy, such as GO-607 (`PolicyID`, `dashboard/policyproposals.go`).
- **Policy card**: a board card labelled `source:policy`. The documentation portal posts a policy event when somebody changes a policy's severity or verifiers there; GAOS plans one card (`PlanPolicyCard`, `dashboard/api_policy.go:187`) and the policy-sync worker carries the change into both repositories (`docs/designs/policy-sync-worker.md`). No AI runs on it. Only `GO-` policies have such events (`policyIDPattern`, `api_policy.go:37`).
- **Journey**: the steps of a policy card, read from its events (`PolicyTimeline`, `dashboard/policy_timeline.go`): planned, taken by the worker, each pull request opened and merged, documentation deployed, finished.
- **Read-only page**: `/app/ro/<token>`, one card without signing in, for a limited time (`dashboard/readonly_link.go`). It shows the journey.
- **Timeline sheet**: what a board card's `i` button opens (`handleTimingSheet`, `dashboard/handlers_bo.go:1023`).

## 1. The problem

On `/app/proposals?status=added` a proposal only says "Published as GO-607". Nothing proves that the policy exists or that GAOS worked on it, and nothing leads to its card. The timeline sheet of a policy card is wrong as well: it says "The AI has not started", and it leaves out the journey, which only the read-only page shows.

## 2. What the operator sees

**The list.** A row of an added proposal shows its policy id below the status and, when there is a policy card, the newest card's status with an `i` button: `Added · GO-607 · card DONE (i)`. Only a card of the proposal's own product counts there, and none that is older than the proposal.

**The proposal.** An *Evidence* block, only for an added proposal, above *Decide*:

```
Evidence
Published policy   GO-607 — <title> · 600-storage-sql.md (link)
Policy cards       DONE  Kebijakan GO-607: sinkronisasi perubahan  (i)
                   Laundry Membership · sent by docs-portal · changed 2h ago · Open the card · Read-only page
```

- The published policy comes from the index of the policy repository (D-157). When the index does not list the id: "acme/golang-coding-policy does not list GO-607. Read 1m ago." When it cannot be read, the reason, as in the *Policy number* block.
- The cards are all policy cards of that id: those of the proposal's own product first, then the others, each group the newest first, at most five, then "2 more not shown". Every row names the product and the API client that sent the event, because any client an operator gave the tasks capability can send one for its own product. A card planned before the proposal was first seen says "older than this proposal": it is no evidence for it.
- No card: "No card for GO-607 yet. The documentation portal sends one when somebody changes the policy's severity or verifiers there." For the frontend and automation: "Policy cards exist for backend policies only."
- `i` opens the timeline sheet. *Open the card* goes to the board (`/c/{id}`). *Read-only page* is a button for auto-fix admins, and is left out when GAOS has no signing key.

**The timeline sheet of a policy card**, from anywhere, the board included: the first section is *Policy sync* with the journey in English instead of *AI progress*, each step with its time and, for a pull request on GitHub, a link. The *Attempts* section is left out, the totals say "Worker" where they say "With the AI" and "Waiting" where they say "Idle", and the workflow line gives no AI time. No text on the sheet says that an AI worked.

## 3. How it works

**Finding the cards.** A new read `PolicyCards(ctx) ([]PolicyCard, error)`: every task with the label `source:policy` whose reference is `<client>:<policy id>:<revision>` (`APIRefs`, written by `PlanPolicyCard` and validated there). Product, id, title, status, client (`APIOwner`), policy id, planned at (`APIAt`) and last change (`lastChangesLocked`). The match is the exact id, across all products, because a policy belongs to all of them; every signed-in person can read every product today. It is called only when the page shows an added proposal. It reads memory only. No schema change: nothing about the link is stored, so a card that arrives later appears by itself.

**The published policy.** `policyNumbers.index` with the kept index, 4 seconds and the one-minute pause, as for the number. When the kept index does not list the id and is older than a minute, it is read once more before the page says so: the policy was often published a moment ago. The list does not read the index.

**The sheet.** `handleTimingSheet` and `handleTimingLive` ask `PolicyTimeline` when the card has the label. `LiveView` gets a title and, for such a card, the journey as its rows; the refresh token gets the number of steps, so that an open sheet follows a running worker. `TimelineStep` gets `Repo` and `Number`, which are not sent to the API (`json:"-"`). The read-only page keeps its Indonesian labels. The sheet's rows:

| Step's kind | Words | Mark |
|---|---|---|
| `backlog` | Planned | done |
| `claimed` | Taken by the worker | done |
| `pr-opened` | Pull request owner/repo #n opened | done |
| `pr-merged` with a number | Pull request owner/repo #n merged | done |
| `pr-merged` without one | owner/repo already had the change | done |
| `deploy-start` | Documentation deploy started | done |
| `deploy-done` | Documentation deployed, with the build | done |
| `done` | Finished | done |
| `failed` | Failed, with the reason's code | failed |
| `status` (a card from before the step texts) | Moved to and the status | done |

While the card is not finished, the steps of `expectedAhead` follow, in English; the first is marked "now" when the card is in Working, and all others "next". `expectedAhead` is split so that it answers kinds, and both pages word them.

A row gets a link only when it has a number and its repository is `GAOS_POLICY_SYNC_GITHUB_REPO`, the one GitHub repository the worker opens pull requests in, and `GAOS_POLICY_SYNC_GITEA_REPO` is not the same name: both forges are labelled `owner/repo`.

**The read-only page.** `POST /proposals/{id}/view` with the card's id, behind `proposalAdmin`: so not for a reader, a read-only session or a replay, and no link exists that nobody asked for. The proposal must be added and the card one of its policy cards. GAOS makes the link with `policyViewURL`, which gets a lifetime: 7 days here (`roDefaultTTL`), still 30 for the portal (`roMaxTTL`). It logs the actor's alias, the card and the end, never the link, and answers with a redirect that the browser opens in a new tab. The form has no `noreferrer`: the browser would then send `Origin: null`, which the gate refuses. Anybody who has the link can open that one card until it ends; the page says when.

## 4. Changes

`dashboard/policyevidence.go` (new: the read and the block), `store.go`, `store_arcade.go`, `handlers_proposals.go`, `handlers_bo.go`, `timing.go`, `policy_timeline.go`, `readonly_timeline.go`, `api_policy.go` (a lifetime for the link), `templates/backoffice.html`, `templates/needs.html`, `static/app.css`, tests, and in `pustaka/docs`: D-159, the register and its counts, the changelog, `integrations/pr-agents.html`.

## 5. Tests (TC-1423 to TC-1428)

1. The read: exact id only (`GO-60` and `GO-6071` do not match GO-607), all products, newest first, a card without the label or with a broken reference is left out; five newer cards of another product hide none of the own ones. Same answer from ArcadeDB after a restart.
2. The block: published, not listed, published after the index was kept, index away; no card; more than five; an older card is marked; frontend; a dismissed or open proposal has no block.
3. The list: id, status and button only for added proposals; an older card and another product's card are not shown.
4. The read-only link: only on an admin's click, for a card of that policy, ends after 7 days; refused for a reader, a read-only session, a replay and another card; the portal's link keeps its 30 days.
5. The sheet of a policy card: journey with links only to the named repositories, the words of every kind, no text that says an AI worked, no attempts; a card from before the step texts; an ordinary card is unchanged.
6. The refresh token changes with a new step.

In a browser: open and close the sheet from the list and the block by mouse and keyboard, both themes, 360 px.

## 6. Alternatives

- **Store the card's id on the proposal.** It would need a write when a card arrives, and it could go stale.
- **Match by title.** Titles are edited; ids are not.
- **Only the read-only page.** It leaves the application, and its link ends.

## 7. Not included

Planning a card from GAOS when a proposal is marked as added; cards for frontend and automation policies; a card's page of its own.
