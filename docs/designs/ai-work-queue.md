# The AI work queue on the Pull requests page

Status: Revision 1 · Target: v0.129.0 · Decision: D-172

## 1. Problem

After an operator starts many reviews (`dashboard/reviewnow.go`), the Pull requests page does not say whether they
move. It shows how many cards are open against the cap (`dashboard/prview.go:734`, `prCapOf`) and, per pull request,
the word *reviewing* (`dashboard/reviewoutcome.go`, `chip`), which also covers a card that waits for a worker. Which
worker has a card, since when, and what waits behind it is only in the timing sheet of one card
(`dashboard/timing.go:687`, `AIProgress`; `dashboard/templates/needs.html`, `timing-modal`). That sheet opens from
the card's id in the *Task* column, which does not look like a way to details.

## 2. What changes for a person

The Pull requests page (`dashboard/templates/backoffice.html`, `prs-live`) gets a block **AI work queue** between
*The card cap* and the list. It has one part per product, and follows the page's product filter only: the state,
kind, review and label filters do not apply to it.

**Workers.** One chip per light worker of the product: its name and the places in use, `claude-a 1 / 2`, and
*resting* when GAOS gives it no work for now. No chips when the product uses no light workers.

**The table.** Columns: *Now*, *Work*, *Worker*, *Time*, and a details button.

| Now | Which cards | Order | Time |
|---|---|---|---|
| Working | the card is `DISPATCHED` or `RUNNING` | the longest running first | since the turn was sent |
| Waiting | the card is `READY` and an agent may run it (`labelsAllowDispatch`, `dashboard/labels.go:187`) | the oldest card first | since it became ready |
| Finished | the card's last turn ended in the last hour and the card is in neither row above | the newest first, at most 5 | how long the turn took |

- *Work* is `owner/repo#number` and the kind in words (*Review*, *Re-review 2*, *Review at merge*, *Unit tests*); a
  card that belongs to no single pull request shows its title.
- *Now* is the first words of the timing sheet's step for a working card (*Starting*, *Contacting ai-manager*,
  *Waiting for a free slot*, *AI is working*), and *Answered* or *Failed* for a finished one.
- *Worker* is the provider the turn was sent to; *backup provider n* when ai-manager moved on to its nth fallback; a
  dash while the card waits. GAOS knows a worker by the name ai-manager gives it. It does not know the machine behind
  the name, so the page does not claim one.
- **The details button** is the page's round *i* (`.info-btn`) with the card's title in its accessible name. It opens
  the existing timing sheet: the live steps, the worker, the status history, every attempt, its cost. The sheet keeps
  refreshing by itself as it does today.
- At most 10 waiting rows are shown, then *and n more waiting*. All working rows are shown.
- An empty queue says *Nothing is working or waiting.*

The same round *i* is added before the card id in the *Task* column of the list.

The block refreshes with the page, every 30 seconds. It is not sorted or filtered by a person, and it starts nothing.

*Waiting* does not promise an order of start: a free worker takes a ready card by the scheduler's own rules, so the
rows carry no position number.

## 3. Implementation

### 3.1 The store

`AIQueue(ctx, productID string) (AIQueue, error)` on `Store` (`dashboard/store.go`), in a new file
`dashboard/aiqueue.go`. `MemStore` builds it under one read lock; `ArcadeStore` asks its projection, as `AIProgress`
does (`dashboard/store_arcade_blueprint.go:61`); `readOnly` embeds `Store` and needs nothing. It writes nothing and
emits no event.

```go
type AIQueue struct {
	Workers                    []AIWorker
	Working, Waiting, Finished []AIQueueItem
}
type AIWorker struct{ Name string; Used, Places int; Resting bool }
type AIQueueItem struct {
	TaskID, Title, DedupKey string
	Since                   int64      // working: the turn's start (the card's change when it has none yet); waiting: the card's last change
	Progress                AIProgress // zero for a waiting card
}
```

It covers the pull-request cards, which are those `PRCards` returns: `DedupKey != ""` (`dashboard/prflow.go:1166`). It goes
over the product's tasks once and its runs once, keeping each card's last run as `AIProgress` picks it
(`dashboard/timing.go:701`). The part of `AIProgress` after that lookup becomes `aiProgressLocked(task, last)`, used
by both. Workers come from `lightPoolLocked` and `lightUseLocked` (`dashboard/lightworkers.go:112,147`) and
`restingLocked`. An unknown product is `ErrNotFound`.

### 3.2 The page

`PRPage` gets `Queues []QueueView`, one per product that has a working, waiting or finished card or a light worker in
use, built in `prPage` where the caps are built (`dashboard/prview.go`). The words come from `buildLiveView`
(`dashboard/timing.go`): the row marked *now* and the provider part of its heading, which moves to a helper
`workerWords(AIProgress)` used by both. Elapsed times use `fmtDur`. Text is printed by `html/template`; no value is
marked safe.

Styles: the block uses `af-block`, `af-table`, `af-st` and `chip`; new rules only for the worker chips' row and the
button's column, with existing colour variables. No JavaScript: the button carries `data-timing-open`, which
`static/app.js` handles.

### 3.3 Who sees it

Whoever may open the Pull requests page (`requireBO`), read-only accounts included. The same accounts can open the
timing sheet, which already names the worker. The block shows no request id, session, workspace, cost or error text,
as `AIProgress` is an allowlist without them.

## 4. Not in this change

The other AI work of a product (board cards without a pull request), a position in the queue, starting, stopping or
moving a card, and the machine behind a worker.

## 5. Failure modes

- The queue of a product cannot be read: its part is left out and the rest of the page renders, as the cap does.
- After a restart ai-manager's word is not in memory until it is heard again: the row says *Contacting ai-manager*,
  as the sheet does.
- A card is `RUNNING` but its run already ended: `aiProgress` answers *starting*; the row says *Starting*.
- The page is polled every 30 seconds by each open browser: one pass over tasks and runs in memory for each product,
  the cost `decorateCardsWorkerLocked` already has on the board.

## 6. Tests

Go tests with a register row each, from TC-1512:

1. `AIQueue`: a ready, a dispatched, a running, a just finished, an hour-old finished, a manual and a done card
   without a turn, each in its part or in none; the order; another product's cards stay out.
2. The workers: used and places, resting, and none when the setting is empty.
3. The page: worker name, step, details button with its address; a waiting row has no worker; *and n more waiting*
   at 11; the empty sentence; a hostile title is escaped; a read-only account sees the block.
4. The provider words are the same in the sheet and the queue, with a fallback too.

One manual case: on a live product with reviews under way, the block names the workers that ai-manager reports, the
button opens the timeline, and a card moves from *Waiting* to *Working* to *Finished*.

Registers in the same commit: the decision (D-172), the test plan, the changelog, `pull-requests.html`.

## 7. Alternatives

- **A page of its own.** The question is asked while looking at pull requests; a second page needs its own menu
  entry and poll.
- **A new detail panel.** The timing sheet already has the timeline, the worker and the attempts.
