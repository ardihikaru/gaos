# Policy findings on the line, a review by reference, and a backtest

Status: **Approved** by the operator on 2026-12-22, revision 2 (round 1: five reports `reviews/pr-review-inline-*-1.md`, triage in
`reviews/pr-review-inline-triage-1.md`). Base: `main` at v0.106.0. Security lens: applies.

**Order with another design.** `pr-review-filter.md`, approved on 2026-12-22 and not merged yet, changes `reviewnow.go` and the end of
`afterRun`: *Review now* restarts a review that failed or never started. This change is rebased on it if it merges first. The decision, version and case
numbers here (D-147, v0.107.0, TC-1283 on) are read again before the commit and move up if taken.

Terms. A **catalog** is one coding policy list the documentation portal serves (`be`, `fe` or `auto`, D-136). The **policy part** is that
catalog rendered into the packet the reviewer reads. A **finding** is one numbered item of a review body (`alertItemStart`,
`dashboard/prreview.go:315`). A **row** is a pull request on the Pull requests page. An **agent's pull request** is one `agentAuthored`
accepts (`dashboard/prrevision.go:154`). The **marker** is the hidden comment GAOS ends a review with (`reviewMarker`,
`dashboard/prrevision.go:94`).

## 1. The problem

The operator's example: a pull request put a database driver's transaction type into the service layer, against the backend coding policy,
and no review told the developer.

1. **The reviewer reads a cut policy.** `renderCodingPolicyEntry` (`dashboard/codingpolicy.go:364`) cuts a rule at 420 bytes and never renders
   `Scope` or `DetectionCue`, though the catalog carries both (`:50`, `:54`). In the operator's backend catalog 14 of 47 rules were longer; the
   cut removed the clause on layer dependencies. (The catalog has 48 policies once the missing one is added, outside this repository.)
2. **A finding is not on the code.** GAOS posts one body (`postReviewAt`, `dashboard/github_reviews.go:92`); the developer looks up `file:line` by hand.
3. **A pull request GAOS never heard of cannot be reviewed.** If its event was missed it has no row, and so no *Review now*.
4. **Nothing measures the reviewer.** A change of the contract or of a policy is judged by the next live review.

## 2. The policy part (`dashboard/codingpolicy.go`)

An entry gains `- Applies to: <scope, comma-joined, 120 bytes>` and `- Look for: <detection cue, 240 bytes>`. Tiers, richest first, limits in bytes:

| Tier | Rule | Expected fix | Applies to | Look for | Example |
|---|---|---|---|---|---|
| `policyTierFull` | 700 | 360 | yes | yes | 420 |
| `policyTierNoExample` | 700 | 360 | yes | yes | – |
| `policyTierNoCue` (new) | 700 | 360 | yes | – | – |
| `policyTierCompact` (new) | 420 | 360 | – | – | – |
| `policyTierRuleOnly` | 200 | – | – | – | – |
| `policyTierIDOnly` | – | – | – | – | – |

Compact is what today's NoExample renders. The renderer picks the richest tier at which every active policy fits `codingPolicyMaxBytes`
(49,152, header included, unchanged). Below NoExample it then raises entries in catalog order, in three passes, to Compact (as D-143 does today), to NoCue,
to NoExample; an entry that would not fit is skipped. So no catalog now rendered at rule plus fix gets less than today. A small catalog may lose its
examples to the longer rules and cues: a whole rule is worth more.

The operator measured the three real catalogs on 2026-12-22 (header included; not checkable from this repository):

| Catalog | Policies | Compact | NoCue | NoExample | Result |
|---|---|---|---|---|---|
| backend | 48 | 35,288 | 40,965 | 48,880 | all NoExample, 272 bytes to spare |
| frontend | 62 | 43,082 | 47,342 | 55,783 | all NoCue, about 13 with a cue |
| automation | 56 | 45,315 | 56,216 | 67,665 | all Compact, about 19 with a scope |

Gap 1 is closed for the backend and frontend catalogs and only partly for automation. With one more backend policy a few entries lose their cue; none loses its
rule, fix or scope. Cuts use `capBytes` (`dashboard/defects.go:299`), so no rune is split; `...` is added after the cut, as today. `screenPolicies` (`:331`)
also screens the cue and each scope entry; a match empties the field.

## 3. The contract (`prReviewContractWith`, `dashboard/prreview.go:225`)

When a policy part is attached (`RequirePolicyEvidence`), these are added after the evidence rules, for all three catalog kinds:

> - Check every changed file against each policy whose `Applies to` covers it. A policy with no `Applies to` line applies to every changed file. Use `Look for`, where present, to find the lines.
> - Report only lines this pull request adds or changes. Never ask for a rewrite of code it does not touch.
> - One finding per cause. Start it with one path and one line of the NEW version of the file, `1. path/to/file.go:88 [ID] — …`, at the first line that breaks the policy, and name the other lines inside the finding.

> - Periksa setiap file yang berubah terhadap setiap kebijakan yang `Applies to`-nya mencakup file itu. Kebijakan tanpa baris `Applies to` berlaku untuk semua file yang berubah. Gunakan `Look for`, bila ada, untuk menemukan barisnya.
> - Laporkan hanya baris yang ditambah atau diubah pull request ini. Jangan meminta penulisan ulang kode yang tidak disentuhnya.
> - Satu temuan per penyebab. Awali dengan satu path dan satu baris dari versi BARU file, `1. path/to/file.go:88 [ID] — …`, pada baris pertama yang melanggar, dan sebutkan baris lainnya di dalam temuan itu.

## 4. Findings on the line

### 4.1 Which lines can carry a comment

An assumption from GitHub's documentation, to be confirmed on the first live review: a review comment is accepted only on a line its diff shows.
`patchLines(patch) map[int]bool` returns the new-side numbers of a patch's added and context lines. The header is
`^@@ -\d+(?:,\d+)? \+(\d+)(?:,\d+)? @@`, counts optional; any other line starting with `@@` ends that file. `prContext` gains
`Lines map[string]map[int]bool`, filled by `fetchContextKey` (`dashboard/prflow.go:898`) from the files it already reads.

### 4.2 Splitting the review (new `dashboard/prinline.go`)

`splitReview(body, lines, lang) (summary string, comments []inlineComment)` is pure:

1. Items come from `reviewItems(body)`, one splitter that ignores numbers inside a code fence. `reviewAlertFindings` (`dashboard/prreview.go:330`)
   and `validatePolicyReview` (`:373`) use it too, so all three count the same findings.
2. An item is **anchored** when its first line matches ``^\d+[.)]\s+`?([^\s`:]+):(\d+)(?:-\d+)?`?`` or has the path alone in backticks
   (`` `path`:88 ``), and `lines` holds that path and line.
3. The first 30 anchored items become comments: the item without its number and anchor, continuation lines dedented. A fence tagged `suggestion`, in any case and with
   backticks or tildes, loses its tag: GitHub would offer it as a one-click commit.
4. The summary is the preamble, then `GAOS found N point(s); M are on the lines.` (`GAOS menemukan N temuan; M ada di barisnya.`), one bullet per comment
   (`path:line`, then the rest of the first line, `capBytes` 200), then every other item in full with its own number.
5. With no anchored item, comments are nil and the summary is the body, unchanged.

### 4.3 Posting

`inlinePoster` is an optional interface, as `pinnedPoster` is (`dashboard/prreview.go:615`): `postReviewInline(ctx, owner, repo, number, body, event, commitID, comments)`.
`*ghClient` adds `comments: [{path, line, side: "RIGHT", body}]` to the request `postReviewAt` makes; `*forges` routes to it. `afterRun` uses it only when the
repository is on GitHub, the cached context has a head and lines, the review is not one planned at merge, **the pull request is not an agent's**, and `splitReview`
returned a comment. Otherwise one body is posted, as today.

Agents' pull requests keep one body for two reasons. The revision loop stores at most 4 KiB of findings (`defectMaxExcerpt`, `dashboard/defects.go:64`) with
the body first, so bullets would push out the reasons. And it takes a person's `COMMENTED` review with an inline comment as a request for work
(`dashboard/prrevision.go:684`), so a "won't fix" reply on a thread could start a commit.

`afterRun` keeps its order: parse, `screenBody` and `validatePolicyReview` on the whole body, event, marker. The split comes last. Because it removes
anchors and indentation, `screenBody` then runs again on the summary and on every comment; a match goes the way of today's secret hold (`HoldReview`) and nothing
is posted. The marker and `prChangesLine` go on the summary. The alert (D-130) and the review defect (D-102) read the whole body.

**A 422 has two meanings.** Today it means the pinned commit is gone, and the card ends `review-stale` (`dashboard/prreview.go:763`). GitHub also answers 422 for a
comment it does not accept. So a 422 on an inline post is followed by exactly one `postReviewAt` with the whole body and the same commit, and that answer decides as
today. This relies on a refused review creating nothing (assumption, GitHub's documentation: one request, one review); any other failure is not retried here.

## 5. A review by reference

`POST /prs/review`, form field `ref` (at most 300 bytes). `prs-lookup`, a one-line form labelled "Review a pull request" with the hint "Paste its link, or owner/repo#number", stands above
the list on the Pull requests page.

| Viewer | The form |
|---|---|
| not an auto-fix admin, or a replay | absent |
| admin, AI manager off | disabled, with the reason *Review now* shows |
| admin | enabled |

`parsePRLink` trims, drops a query, a fragment and a `/files`, `/commits[/…]`, `/changes[/…]` or `/diffs` tail, then calls `parsePRRef`
(`dashboard/api_tasks.go:42`) or `parsePRURL` (`dashboard/repoid.go:108`). So GitHub and the configured GitLab host both work and no other host does. **The pasted
URL is never fetched.** Anything else is 400 "Paste a pull request link, or owner/repo#number."

The handler is *Review now* with a row built from the reference: the same admin, replay and body-size checks; the product from `firstLister`
(`dashboard/reviewnow.go:71`), none is 404 "No product in GAOS follows this repository."; `reviewPrechecks` with that row; `takeReview`; then
`prepare`, whose answer gives the **canonical name**: the row takes `pr.Base.Repo.FullName`. If that differs from the reference in more than letter case
(a renamed repository) the answer is 409 "This repository is now called <name>; use that." Without this, a pasted `Owner/Repo` would make a second card beside the
one an event plans, because card keys are compared exactly (`dashboard/api_cards.go:33`). `reviewNow` then runs with that row and plans, records and starts as it does
today, with its toast and `HX-Trigger: prs-changed`. A pull request that has a card gets the refusal *Review now* gives. The server log names the account, as today.

No schema statement, event type, task status or label is added.

## 6. The backtest

`dashboard review-backtest` is a subcommand beside `hash-password` (`dashboard/main.go:37`), in the new `dashboard/reviewbacktest.go`. **It opens no network connection**: no
store, forge, gateway or notifier. It writes prompts and scores replies; a model turn between the two is run by the operator, outside GAOS. So BR-56 and BR-77
are untouched.

```
dashboard review-backtest -cases DIR -catalog be=FILE[,fe=FILE,auto=FILE] -out DIR
```

- A case is `<name>.json` (`name`: `[a-z0-9-]{1,60}`): `{title, body, author, role, kind, lang, head, files: [ghFile], expect: [{policy, path, lines}], forbid: [ID]}`. A `kind`
  with no catalog is an error for that case.
- The prompt is built as production does: the catalog through the same `Stack` and `screenPolicies` step as `Fetch` (`dashboard/codingpolicy.go:234`), `renderDiff`,
  `renderCodingPolicyPart`, `prPacketParts`, `Screen` with the default policy (every detector on), `RenderPrompt`. The product's Blueprint is not in it; the report says so. The answer key never enters it.
- A prompt goes to `<out>/<hash>/<name>.prompt.md`, where `hash` is 12 hex characters over all prompts of the run. Replies are read from the same directory, `<name>.<i>.reply.md`, so replies to an
  older prompt are never scored. A case `Screen` refuses writes only the detector's name.
- A reply is read by `parsePRReview`, `validatePolicyReview` and `splitReview`. It **passes** when it is valid, every `expect` is met (that policy, that path, one of those lines) and no `forbid` ID is
  cited. A case passes when **every** reply passes. Findings outside the key are listed for a person.
- Exit 0: every case has a reply, all pass, except that up to 10% of all replies may be invalid. Exit 1: any miss, forbidden ID or more invalid replies. Exit 2: a case without a reply, or bad input.
- After resolving symlinks it refuses a `-cases` or `-out` inside a git work tree: cases hold private code and this repository is public (D-085). Directories are 0700, files 0600.

It is the **first commit** of the branch, before §2 and §3. A build of that commit gives the prompts of today's reviewer, so the same cases score both and show whether this change helps.

The operator's gate, outside this repository: about 12 real cases, four kept for the last run, three replies for each case of the new policy.

## 7. Changes, phases and tests

Commands run in `dashboard/` unless said; every one is expected to exit 0.

| Phase | Files | Tests | Done when |
|---|---|---|---|
| 1 backtest | `reviewbacktest.go` (new), `reviewbacktest_test.go` (new), `main.go`, `prreview.go` and `prinline.go` (new): `reviewItems`, `splitReview`, `patchLines`; `prinline_test.go` (new) | TC-1283 … TC-1286 | `go test -run 'Backtest\|SplitReview\|PatchLines\|ReviewItems' ./...`; baseline prompts written |
| 2 policy and contract | `codingpolicy.go`, `prreview.go`, `codingpolicy_test.go` | TC-1287 … TC-1289 | `go test -run 'Policy\|Contract' ./...` |
| 3 inline posting | `prreview.go`, `prflow.go`, `github_reviews.go`, `forge.go`, `prinline_test.go` | TC-1290 … TC-1293 | `go test -run 'Inline\|ReviewStays' ./...` |
| 4 by reference | `reviewnow.go`, `main.go` (route), `prview.go`, `templates/backoffice.html`, `reviewnow_test.go` | TC-1294, TC-1295 | `go test -run 'ParsePRLink\|ByReference' ./...`; checked in a browser, both themes, narrow width |
| 5 records | below | – | `go vet ./... && go test ./...`; in `pustaka/` `go test ./... && go run . check ./docs`; `deploy/check-stacks.sh`; `deploy/check-workspace.sh` |

`bell.html`, `app.js` and `app.css` do not change.

| Case | Go test | Asserts |
|---|---|---|
| TC-1283 | `TestPatchLines` | several hunks, a header without counts, deletions, no-newline mark, malformed header |
| TC-1284 | `TestSplitReview` | both backtick forms, a range, off-diff, unknown path, over 30, none, a `suggestion` fence; one count of findings for split, alert and validator with numbers in a fence |
| TC-1285 | `TestReviewBacktestScores` | met, missed, forbidden, invalid, one bad reply of three, no reply, wrong kind, each exit code; the key is not in the prompt |
| TC-1286 | `TestReviewBacktestKeepsCasesPrivate` | a directory in a work tree, also through a symlink; file modes; a refused prompt is not written; a bad name |
| TC-1287 | `TestPolicyPartCarriesScopeAndCue` | both lines; whole runes; a secret-like cue or scope is dropped |
| TC-1288 | `TestPolicyPartNeverBelowCompact` | catalogs sized as in §2: tier, cap, rule and fix kept for all |
| TC-1289 | `TestReviewContractAsksForScopeAndOneAnchor` | the three rules in both languages and all kinds; absent without a policy part |
| TC-1290 | `TestInlineReviewIsPostedOnTheLine` | comments, pin, event, marker; alert and validator see the whole body |
| TC-1291 | `TestInlineRefusalFallsBackToOneBody` | 422 then success; 422 twice is `review-stale`; 500 is not retried |
| TC-1292 | `TestReviewStaysOneBody` | GitLab, a review at merge, no cached context, an agent's pull request |
| TC-1293 | `TestInlinePiecesAreScreenedAgain` | an assignment right after the anchor holds the review; nothing is posted |
| TC-1294 | `TestParsePRLink` | accepted shapes on both forges; another host, `http`, user info, a port, extra path |
| TC-1295 | `TestReviewByReference` | plans, writes the row, starts; mixed case then a normal delivery makes one card; renamed; non-admin; replay; unknown repository; existing card; draft; fork; the form's three states |

13 Go tests: 1,273 + 13 = 1,286 cases; 1,082 + 13 = 1,095 Go tests in `dashboard/`, 1,120 with `pustaka/`.

Records, in the same commit as the code they describe. Under `pustaka/docs/`: `product/decision-log.html` (D-147), `product/brd.html` (BR-56: an auto-fix admin's start "by its row or by its reference"),
`product/qa-test-plan.html`, `integrations/pr-agents.html`, `integrations/agents.html`, `changelog.html`, `assets/toc.js`, `assets/toc/product.js`. Also `README.md`, `.claude/rules/qa-test-plan.md`,
`deploy/check-workspace.sh`.

## 8. Alternatives rejected

1. **JSON comments from the reviewer.** A second reply format to parse, screen and teach; the findings already carry `file:line`.
2. **One API call per comment.** A notification each, and a crash leaves half a review.
3. **Raise the 48 KiB cap.** The policy part must not push a diff out of the packet.
4. **Let the backtest call the gateway** (revision 1). `AIMClient` sends nothing without the stored switch (`dashboard/aimanager.go:150`); a way round it would break BR-77.
5. **The backtest as its own release.** The first commit gives the same baseline without a second deploy.
6. **Review again after a new push** (revision 1). Taken out, see §10.

## 9. Risks and rollback

- **Threads.** Each comment opens a thread. Where a repository requires resolved conversations, someone must resolve them before a merge; GAOS never does. No off switch is added until a repository needs one.
- **Louder reviews**, up to 30 comments. To our knowledge GitHub sends one mail per review.
- **A pull request labelled as an agent's after an inline review.** A maintainer's reply on an old thread can then start a revision. Narrow, and capped by the revision limit.
- **A badly anchored finding** stays in the body, in full. The backtest counts them.
- Rollback: the previous tag. No stored data changes shape.

## 10. Non-goals

**A second review of a pull request already reviewed.** Restarting a failed review is `pr-review-filter.md`; that design also decides that a posted review is not repeated. Reviewing again after a new push
would change that decision, so it needs the operator's word and its own design. Also: GitLab inline notes; suggested changes; resolving threads; dismissing a review; bulk review; the policy text.
