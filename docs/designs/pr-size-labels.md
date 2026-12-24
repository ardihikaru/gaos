# Pull request size: flag big and huge ones, and do not review a huge one

Status: Approved, revision 2 (after five reviews; the operator asked for the change to be carried through without further questions) · Target: v0.126.0 · Decision: D-168 · Rule: BR-84

## 1. Problem

GAOS plans an AI review for every pull request opened in a repository a product links
(`dashboard/prflow.go:97`, `prCardsFor`), whatever its size. A very large pull request costs a full model turn and
gets a poor review: GitHub leaves out or shortens the patch of a large file (`dashboard/reviewverdict.go:25`), so
the AI does not see the whole change. The operator's pull request size policy says such a pull request must be
split. Nothing in GAOS measures size today.

The policy, as given by the operator:

| Size | Lines changed (added + removed) | Files | Policy |
|---|---|---|---|
| Normal | 0-400 | 0-15 | 1 reviewer |
| Big | 401-1,000 | 16-30 | explain why in the description; 2 reviewers |
| Huge | over 1,000 | over 30 | split, unless the lead approves an exemption |

If lines and files fall in different sizes, the larger size counts. Lockfiles, generated code, vendored code and
pure renames are not counted. Database migrations are always counted.

The operator asks: measure every incoming pull request; label a big one `big-pull-request` and a huge one
`huge-pull-request`; skip the AI review for a huge one only.

## 2. What changes for a person

Terms: the *row* is GAOS's stored record of a pull request (`dashboard/pullrequests.go:35`); the *card cap* is
`GAOS_PR_MAX_OPEN` (`pr-card-cap.md`); an *auto-fix admin* is an account on that list; *Asked* marks an admin's own
request (`repo-review-switch.md` §3.3); the *revision loop* is D-112; Brain Town is the service that delivers forge events.

| Event | Result |
|---|---|
| A normal pull request is opened | No size label. Reviewed as today. |
| A big one is opened | Label `big-pull-request`. Reviewed as today. |
| A huge one is opened | Label `huge-pull-request`. No reviewer card and no `ai-initial-review` label. The QA automation card, the row, the task code: as today. The review chip says *huge, not reviewed*, also after it is merged or closed. |
| A push, or a new target branch, changes the size of an open one | At the next poll (5 minutes for a pull request younger than 7 days, else 1 hour) the label follows. |
| A huge one becomes big or normal and its review was skipped | GAOS plans the review then, as if it had just been opened. While the AI manager is off it waits. |
| A normal or big one becomes huge | Only the label changes. A review card already on the board still runs. |
| An auto-fix admin presses **Review now** on a huge one, or opens the pull request of a repository card (D-156) | The review runs. This is the policy's exemption: an admin's explicit act for one pull request. |
| A label `#1-re-review` or `#2-re-review` | Unchanged. It needs an earlier posted review (`dashboard/rereview.go:151`), so it cannot start the review that was skipped; the page says why it waits. |
| The revision loop, or a `pr-review` card through the tasks API | Unchanged, as D-165 has it: each has its own switch, cap or credential. |
| A review at merge (D-116) of a huge one | Not planned. |
| A person removes the size label, or adds the wrong one | GAOS puts it right at the next poll. The label always says the measured size, and never decides anything. |

The drawer of a measured pull request gets a line *Size*: `huge · 1,240 lines in 12 files`. On the Board and the
Pull requests page both labels are in the label filter and the legend, in the group *Pull request size*.

GitLab has no labels in GAOS (D-158): there the size is measured, shown and obeyed, and nothing is written.

## 3. Implementation

### 3.1 Measuring: `dashboard/prsize.go` (new)

`prSize{Class, Lines, Files, Of}`; `Of` is `<head sha> <base branch>` at the measurement. The limits are constants:
over 400 lines or 15 files is big, over 1,000 or 30 is huge, the larger class wins.

`sizeOf(files, pr)` adds `Additions + Deletions` and one file for each file that counts. A binary file is a file with no
lines. When the listing is shorter than `ghPR.ChangedFiles` (`dashboard/github.go:63`; GitHub lists at most 3,000),
the files not listed count as files.

`countsForSize` answers by the first line that holds. Paths are compared in lower case.

1. **Vendored: no.** The path starts with `vendor/`; or has a segment `node_modules` or `third_party`; or has a
   segment `vendor` followed by a directory segment with a dot (`tools/vendor/github.com/…`). A plain directory
   named `vendor` deeper in the tree counts: it may be the product's own code about vendors.
2. **Migration: yes**, whatever follows. A directory segment `migration`, `migrations` or `migrate`; or a base name
   that ends in `.up.sql` or `.down.sql`, or matches `^v\d+(_\d+)*__.*\.sql$`.
3. **Pure rename: no.** `Status == "renamed"` and no line added or removed.
4. **Lockfile: no.** Base name one of `go.sum`, `go.work.sum`, `package-lock.json`, `npm-shrinkwrap.json`,
   `yarn.lock`, `pnpm-lock.yaml`, `bun.lock`, `bun.lockb`, `composer.lock`, `gemfile.lock`, `poetry.lock`,
   `pipfile.lock`, `uv.lock`, `cargo.lock`, `pubspec.lock`, `podfile.lock`, `packages.lock.json`, `gradle.lockfile`.
5. **Generated: no.** Base name ends in `.pb.go`, `.pb.gw.go`, `_gen.go`, `.gen.go`, `_generated.go`,
   `.generated.go`, `.generated.ts`, `.min.js`, `.min.css`, `.js.map`, `.css.map`, `.snap`, or starts with
   `zz_generated`; or a directory segment is `__generated__` or `generated`; or the patch starts at line 1 of
   the file and one of its first 20 lines (context or added) matches Go's own marker
   `^// Code generated .* DO NOT EDIT\.$`.
6. **Everything else: yes.**

Rule 1 comes before rule 2 on purpose: a migration inside a vendored library is not a migration of this database.

`prFlow.measure(ctx, owner, repo, n, pr)` reads the files and answers the size. When the listing cannot be had it does
not give up:

- the network, a 5xx, a 429 or a rate-limit 403 (`ghError.Limited`, `github.go:345`) is an error, to be tried again;
- anything else (GitLab's `errTooManyFiles` above 300 files, a refusal, an answer cut at 4 MiB that is not JSON any more)
  is measured by the pull request's own totals, with nothing left out: `ChangedFiles`, and `additions` and
  `deletions`, which `ghPR` gets. So a pull request is always measured, and the largest are huge.

### 3.2 Stored on the row

`PullRequest` gets `SizeClass`, `SizeLines`, `SizeFiles`, `SizeOf` and `SizeSkipped bool` (its first review was left out
because of the size). Schema `dashboard/schema/35-pr-size.sql`: `sizeClass`, `sizeOf` STRING, `sizeLines`,
`sizeFiles` LONG, `sizeSkipped` BOOLEAN, each `CREATE PROPERTY PullRequest.… IF NOT EXISTS`; no new vertex type. An older version
ignores them. An empty `SizeOf` is a row from before this release: it stays as it is, unlabelled and unmeasured.

`PREvent.Size` is set by the flow and never read from Brain Town, like `Asked` (`dashboard/braintown_consumer.go:130`).
`reviewRowLocked` (`pullrequests.go:384`) writes it to the row, with `SizeSkipped = huge and no reviewer card exists`.

`SetPRSize(ctx, productID, key, size)` on the four stores (`readOnly` refuses) records a new measurement: the four size
values, and it drops the size labels of another class from `Labels` and `LabelsSeen`. No event: a row is a cache
outside the event floor (`pullrequests.go:14`).

### 3.3 When a pull request arrives

`prFlow.handle` (`prflow.go:620`), opened, not a draft, forge configured: after the source checks and before
`classifyReviewerRole` it measures, also when the repository's AI review is off, because the flag is for people. An error is
`flowRetry`, as for the read of the pull request just before it. When huge and not Asked, the reviewer classification and the context read are
skipped. A merged event measures only when `ev.QA == QANo && !ev.NoReview`, the one case that may plan a review at
merge, and writes no label.

`planPullRequestCardsLocked` (`prflow.go:236`) is the only authority. `noAuto := reviewOff || huge` takes the place of
`reviewOff` in all its uses, so a huge pull request follows the D-165 rules exactly: no reviewer card at open or at
merge; the waiting mark is cleared when nothing is left to plan; an Asked one is refused at once when the card cap is full,
and never waits. `Result.Skipped` says `huge-pull-request`. A fix pull request GAOS opened itself has no row
(`pullrequests.go:389`) and small caps of its own: its size is ignored, by the planner and the labels.

`recordTemplate` also runs for this skip word. `whyNoReview` (`reviewnow.go:561`) treats a huge row like a repository that is off.

### 3.4 Following an open pull request

`pollRow` (`dashboard/fixprpoll.go:405`) reads the pull request already. For an open review row with a `SizeOf` it calls
`prFlow.resize` before `askReReview`:

1. When the head or the base differ from `SizeOf`: `measure`, then `SetPRSize`. An error is logged; the next poll tries again.
2. The labels (§3.5).
3. When the row is not huge, `SizeSkipped` is set and the AI switch is on: `handle` with an opened event, as `replanCapped`
   does (`dashboard/prcap.go:126`). The planner plans the reviewer card, finds the QA card there, and clears the mark. The
   condition is stored state, so a restart or a failed read loses nothing. With the card cap full the row waits as usual.

`ghPRState` gets `ChangedFiles`, `Additions` and `Deletions`, filled by both `pullState` methods (`fixprpoll.go:51`,
`gitlab.go:616`). `resize` runs under a deadline of 60 seconds.

### 3.5 The labels

`ailabels.go` gets the group *Pull request size*, both added by GAOS:

| Name | Colour | Text |
|---|---|---|
| `big-pull-request` | `fef2c0` | Over 400 changed lines or 15 files: say why in the description |
| `huge-pull-request` | `b60205` | Over 1000 changed lines or 30 files: split it. Not reviewed by AI |

The list drives the creation of missing labels, the filter, the legend and the chips. `deploy/setup-ai-labels.sh` gets the
same two lines and says *all eight*.

`removeSizeLabel` on `ghClient` and `forges`, joined to `aiLabelPoster`, sends `DELETE
/repos/{o}/{r}/issues/{n}/labels/{name}` with the review token that already adds labels. It refuses any other name before a
request is made; a 404 is success. This amends BR-83's "never removes a label" for these two names.

`aiLabeler.size(ctx, row, have)`, for GitHub and measured rows, with the hour's pause after a failure that `add` has: remove a
size label that is in `have` and wrong, add the right one when it is not in `have`. `handle` calls it after planning, before
the label of the first review, with the labels of the pull request it read; `resize` with those the poll read. A label
that fails never stops a review or a skip.

### 3.6 Pages

`prview.go`: a review row with no reviewer card and `SizeSkipped` shows *huge, not reviewed*, in every state; an open row whose
repository is off shows *AI review off* first. Its re-review label waits with *It is huge, and its first review was skipped.* The drawer gets
the fact *Size*. It stays under the *Not reviewed* filter. No new CSS class and no template change.

## 4. Files and order

1. Measure and store: `prsize.go` (new), `schema/35-pr-size.sql` (new), `github.go`, `gitlab.go`, `pullrequests.go`, `store.go`,
   `store_arcade_pullrequests.go`, `braintown_consumer.go`.
2. Labels: `ailabels.go`, `deploy/setup-ai-labels.sh`.
3. Flow and poll: `prflow.go`, `reviewnow.go`, `fixprpoll.go`, `main.go`.
4. Pages: `prview.go`.
5. Tests: `prsize_test.go` (new), `ailabels_test.go`, `labelfilter_test.go` (21 labels become 23), `reporeview_test.go` (one more read),
   `store_conformance_test.go`.
6. Registers, in the same commit: `pustaka/docs/integrations/pull-requests.html`, `integrations/pr-agents.html`,
   `integrations/github-bot-account.html`, `architecture/graph.html`, `product/brd.html` (BR-84 new; BR-61, BR-72, BR-74 and BR-83
   amended), `product/decision-log.html` (D-168), `product/qa-test-plan.html`, `changelog.html`, `assets/toc.js`,
   `assets/toc/product.js`, `README.md`, `deploy/check-workspace.sh`, `.claude/rules/qa-test-plan.md`.

After 1 to 4 `go build ./... && go vet ./...`; at the end `go test ./...` in `dashboard/` and `pustaka/`, `go run . check
./docs`, `deploy/check-stacks.sh` and `deploy/check-workspace.sh`, all with exit code 0. The numbers are those after the merge of v0.125.0,
which took D-166, D-167 and TC-1475 to TC-1484 first.

By its own rule this change is huge. It is one behaviour whose parts do not work alone, mostly registers and
review reports, and the operator asked for it as one.

## 5. Tests

Go tests, one register row each, from TC-1485 to TC-1493, and one manual row, TC-1494:

1. `sizeOf` at each limit, the larger of the two, a short listing.
2. `countsForSize`: every rule, with a counter-example each.
3. `measure`: which failures are tried again, and which use the totals (a cut answer, GitLab's 301 files).
4. Opened: huge is labelled, not reviewed, keeps its QA card and row; big is labelled and reviewed; normal has no size label. The same
   for a repository that is off. A transient read at open uses the totals under a provisional mark; the next poll measures again (changed after the code review: a retry could lose the event).
5. Polls: shrinking swaps the label and plans the review once, waits while the AI switch is off, and after a failed read; growing
   swaps the label only; a row from before is never touched.
6. The labels follow the measured size whatever a person does, and no other name can be removed.
7. Review now on a huge one, with room and with the cap full.
8. No review at merge for a huge one.
9. The pages: chip open and merged, drawer, waiting text.
10. Manual, on one linked repository: a normal, a big and a huge test pull request. Expected: no size label and a reviewer card;
    `big-pull-request` and a reviewer card; `huge-pull-request`, no reviewer card, the chip. Then the huge one is shrunk and gets its review.
    All are closed and their branches deleted.

The size surviving a restart is part of the store conformance case (TC-124, TC-125).

## 6. Alternatives

- **Only the pull request's own totals, without reading files.** It cannot leave out lockfiles, generated or vendored
  code, which the policy demands. Used as the fallback.
- **A CI action in each repository.** A change in every repository, and GAOS would have to trust a label anyone with
  triage rights can set. For the same reason the label never decides the skip.
- **A stored exemption that also gates re-review labels** (revision 1). Dropped: a re-review label cannot start the skipped
  review anyway, and a pull request that grew after its review could never be exempted.
- **Settings for the limits.** Not now: one policy, one place in code.

## 7. Risks

- **An author can avoid the AI review by making the pull request huge.** That is the rule as asked. The label, which
  GAOS puts back, and the chip, which stays after the merge, show it. The AI review never approves, so no merge is unlocked by it.
  One that is shrunk and merged before the next poll is not reviewed either.
- One more read of the file list for each opened pull request and each push the poll sees: up to 30 pages.
- A generated file without a listed name, whose marker the patch does not show, makes a pull request look larger. So do docs and
  tests, which the policy does not exempt. Review now is the way out.
- Code hidden behind a listed name makes it look smaller. It is still reviewed.
- GitLab gives no line counts; they come from the diff text, so a diff it leaves out counts as a file with no lines.
- After a rollback the labels stay on GitHub and huge pull requests are reviewed again.

## 8. Not in this change

Pull requests that were open before the release; draft, fork, stranger and QA merge requests, which GAOS does not plan
today; a comment that tells the author to split; a check of the description or of the number of reviewers; a
separate role for "the lead".
