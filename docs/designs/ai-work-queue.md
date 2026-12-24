# The AI work queue on the Pull requests page

Status: Approved (revision 2, after five reviews; approved under the operator's standing instruction) · Target: v0.129.0 ·
Decision: D-172.

## 1. Problem

After an operator starts many reviews (`dashboard/reviewnow.go:340`), the Pull requests page does not say whether they
go as expected: which worker has which one, since when, what waits and for what, and how the last ones ended. The
review chip says *review not started* or *reviewing* (`dashboard/reviewoutcome.go:160-165`), and *reviewing* also
covers a turn that waits for a slot at ai-manager. The rest is only in the timing sheet of one card
(`dashboard/timing.go:687`), which opens from the card's id in the *Task* column and does not look like a way to details.

Terms: a *turn* is one attempt of an AI on a card. *ai-manager* is the gateway that runs turns. A *worker* is one of
its providers, by name. *Light workers* are those GAOS spreads reviews over, each with a number of places
(`docs/designs/light-worker-pool.md`).

## 2. What changes for a person

A block **AI work queue** above the card cap. It follows the page's product filter only.

**Workers**, once for the block, under the words *places in use, by all products and all AI work*: each light worker's
name and `1 / 2`, and *resting* while GAOS gives it no work. None are shown when no shown product uses light workers.
A turn on the default profile has no chip; its row names the provider.

**The table**, one per product with a row. It lists the cards an AI works on for one pull request: reviews (first, re-review, at
merge) and unit tests. QA jobs, defects, API cards, bundles, planners and repository cards are not in it: no AI turn,
or a page of their own.

| Part | Which cards | Order | Time |
|---|---|---|---|
| Working | `DISPATCHED`, `RUNNING`, or being started now | the longest first | since the turn was sent; none while starting |
| Waiting | `READY` | the oldest first | since the card's last change |
| Finished | the last turn ended within the last hour, and neither of the above | the newest first, at most 5 | how long the turn took |

Five waiting rows are shown, then *and n more waiting*, then the finished ones.

| Part | *Now* says | When |
|---|---|---|
| Working | Starting | no open turn yet |
| | Contacting ai-manager | sent, no word yet |
| | Sent to ai-manager | it has the task and named no state |
| | Waiting for a free slot | ai-manager says pending |
| | AI is working | ai-manager says processing |
| Waiting | Waiting for a worker | GAOS starts it by itself: the scheduler (`GAOS_RUNNER=on`), or the unattended start (`apiClaimLocked`, `dashboard/apidispatch.go:41`) |
| | GAOS reads the pull request first | that start waits for the card's context |
| | Daily limit of unattended starts reached | that start refuses for its cap |
| | Ready, a person starts it | any other refusal |
| | AI manager is off / The runner is off | that switch |
| Finished | Failed | the turn failed |
| | No result | the card left Working and its turn never ended |
| | Asked a question | it waits for the operator's answer |
| | Review posted | a review that reached the forge (`cardPosted`) |
| | Answered, then the card failed | the card is `FAILED` |
| | Answered, a person looks at it | the card is blocked, or carries `pr-review:needs-manual` |
| | Answered | else |

*Worker* is the provider the turn was sent to, *backup provider n* when ai-manager moved to its nth fallback, and a dash
when there is none yet. GAOS knows a worker by the name ai-manager gives it, not the machine behind it.

**Details.** Each row ends with the round *i* (`.info-btn`), named *Timeline of &lt;card&gt;*. It opens the existing timing
sheet: the live steps, the worker, the status history, every attempt and its cost. The button in the *Task* column of the
list gets the same sign inside it.

With no row at all the block says *Nothing is working or waiting.* When the queue cannot be read it says *The queue
could not be read.* and the cause goes to the log.

The block asks again every 10 seconds while the tab is visible. It starts nothing.

## 3. Implementation

### 3.1 The store

`AIQueue(ctx, productIDs []string) (AIQueue, error)` on `Store`, in a new file `dashboard/aiqueue.go`. `MemStore` builds
it under one read lock for all products, `ArcadeStore` asks its projection (as `dashboard/store_arcade_blueprint.go:61`),
`readOnly` embeds `Store`. It writes nothing and emits no event.

It returns `Workers []AIWorker{Name, Used, Places, Resting}` and `Items []AIQueueItem{ProductID, Part, TaskID, Key, Title,
Wait, Worker, Since, Progress, Posted, Attention}`. The set is `reviewRound(t)` ok, or `keyJob(t.DedupKey) == prJobUnitTest`, with
`prCardRef(t) != ""`. `s.starting` makes a card *Working* and gives its worker. Last changes come from
`lastChangesLocked` (`dashboard/board_page.go:316`). The part of `AIProgress` after its lookup becomes
`aiProgressLocked(task, last)`, used by both.

### 3.2 The page

`GET /ui/bo/prs/queue?product=` (`requireBO`, no-store) answers the block alone, out of band. The block is its own element
`#prsQueue`, outside `#prsLive`: that one stops refreshing while focus is inside it, and the sheet gives focus back to
the button that opened it. The buttons have the ids `aq-<card>`, so htmx keeps the focus over a refresh. The page
renders the block with its first answer; `/live` and `/drawer` do not build it.

Every text of a card or a pull request goes through `afLine` (`dashboard/autofix_view.go:436`), which withholds
secrets and drops invisible characters, and is escaped by the template. The provider words move from `buildLiveView`
to `workerWords(AIProgress)`. No JavaScript: `data-timing-open` is handled by `static/app.js`.

### 3.3 Who sees it

Whoever may open the Pull requests page, read-only accounts included. New for them are the names, places and *resting* of
idle workers; the names of busy ones are in the timing sheet today. No reason for a rest, request id, session, workspace, cost or
error text is shown.

### 3.4 Files

New: `dashboard/aiqueue.go`, `dashboard/aiqueue_test.go`. Changed: `dashboard/store.go`, `timing.go`, `prview.go`, `main.go`,
`templates/backoffice.html`, `static/app.css`; the decision log, test plan, changelog, `pull-requests.html`,
`assets/toc.js`, `assets/toc/product.js`, `README.md`, `deploy/check-workspace.sh`, `.claude/rules/qa-test-plan.md`.
BR-74 stays true. There is no schema change.

## 4. Not in this change

Other AI work, a position in the queue, starting, stopping or moving a card, and the machine behind a worker.

## 5. Failure modes and cost

- After a restart ai-manager's word is not in memory until it is heard again: *Contacting ai-manager*, as in the sheet.
- Each request scans the tasks and runs in memory once, and again for each live light card (`lastRunLocked`) and each worker
  (`restingLocked`): the cost of one start of a card. It does not grow with the number of products.

## 6. Tests

Steps: the `AIProgress` split with the timing tests green; the store; the page; the registers. `go vet` and `go test ./...` in `dashboard`,
the docs check, `check-stacks.sh` and `check-workspace.sh` pass with exit code 0.

- **TC-1511** which cards are in which part, with one card of each excluded family, a card being started, the order and other products.
- **TC-1512** the words of every state in the two tables of §2, and the same provider words in the sheet.
- **TC-1513** the workers: used by another product, places, resting, none without the setting.
- **TC-1514** the page: rows, button address and id, 11 waiting, singular and plural, the empty and the failed sentence, a secret-shaped and a
  hostile title, a read-only account, a signed-out one, and `/live` without the block.
- **TC-1515** (manual, live): the block names the workers that ai-manager reports, the button opens the timeline, the block still
  refreshes after the sheet is closed, and a card goes from *Waiting* or *Starting* to *Finished*.

Docs, fixtures and the recorded result use invented names.

## 7. Alternatives

- **A page of its own.** The question is asked while looking at pull requests; a second page needs its own menu
  entry and poll.
- **A new detail panel.** The timing sheet already has the timeline, the worker and the attempts.
