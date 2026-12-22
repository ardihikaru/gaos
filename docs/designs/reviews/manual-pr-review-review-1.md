# Manual PR review: round 1, general lenses

---

# Lens: Comprehension

## What this proposes

1. **Review now.** The Notifications page gets a button on the newest `ai:dropped` notice of an opened pull request whose review was lost while the AI manager switch was off. The conditions are:
   - The pull request has an open review row.
   - No reviewer card exists.
   - It is not waiting for card room.
   - The viewer is an auto-fix admin.
   - The switch is on.
2. **A route behind the button.** `POST /products/{id}/prs/review` takes only a ref and resolves it against a stored row. It then does the following:
   - It checks the pull request on the forge.
   - It replays the ordinary "opened" event through `handle`, which plans the card.
   - It moves that card `PENDING` to `READY` and dispatches it through the board's gates. If a gate refuses, the card stays `READY` and the toast says why.
3. **Repository kind `fe`.** It always selects the frontend reviewer and the `fe` catalog. The QA tool still sees `fullstack`. The policy choice becomes repository kind, then automation-only, then role.
4. **A larger policy part and a matching contract.** The cap goes from 36 to 48 KiB. The reviewer's example follows the attached catalog (`GO`, `FE` or `AT`).
5. Seven tests, a file list and register updates.

## How the existing system works, per this document

- With the switch off, an opened pull request gets a notice and no reviewer card. The event reader's cursor has moved on, so nothing recovers it.
- The reviewer role follows the changed files. The policy follows kind `be`, or the frontend or automation role.
- An oversized catalog drops to a shorter tier with no expected fix.
- The contract always shows Go examples.
- A pull request over the card cap is marked waiting, and `replanCapped` plans it later.
- The operator cannot move a card from backlog to ready. The scheduler does that.

I could paraphrase every section. The code anchors I opened resolve, including `prcap.go:127`, `prflow.go:1090`, `prroute.go:95,136,168`, `board.go:229,527`, `aimswitch.go:192`, `codingpolicy.go:30` and `store_arcade.go:1053`. TC-1239 and D-143 are the next free numbers. I could not verify the catalog sizes in §1 and §4: they are measurements of an outside service with no source given.

## Findings

### A card started by something else is reported as "has not started" - Severity: Major
- Affected scope: §2.3 step 4, §2.4
- Finding: §2.4 defines only a card that is `PENDING`. Between `handle` and `StartReview`, the scheduler or the unattended pass can ready or start the same card. A second concurrent click can too, since both clicks pass the "no card" check.
  - `dispatch` then refuses with "is no longer ready (it is DISPATCHED)" (`board.go:620-626`).
  - By §2.4 the toast reads "planned but has not started", and the text says the card stays `READY`. Both are false, because the review is running.
- Recommendation: Define `StartReview` for each status it can find. `PENDING` is readied and dispatched, `READY` is dispatched, and `DISPATCHED` or later answers "Review of <ref> started." Add the concurrent-click and scheduler-race cases to the tests.

### The contract can still show Go examples for a frontend catalog - Severity: Major
- Affected scope: §4, second bullet; §1 item 4
- Finding: The design reads the kind from the part's `Stack: <kind>` line and says `renderCodingPolicyPart` writes it "from a closed set".
  - That line comes from the portal's `cat.Stack` and is written only when the value is exactly `be`, `fe` or `auto` (`codingpolicy.go:390-392`). `Fetch` never compares it with the requested kind.
  - If the portal omits `stack` or sends another word, `PolicyKind` is empty and the reviewer gets the Go text. That is the defect this change claims to remove, and nothing is logged.
- Recommendation: Write the line from the kind GAOS requested, not from the response. State what happens when the response's `stack` disagrees, and test a catalog with a missing stack.

### The change reverses D-140 and D-133 without saying so - Severity: Major
- Affected scope: §3, §5, §7 (register row)
- Finding: D-140 (4) rules that "the kinds stay be and fullstack: there is no frontend kind". It also says a further frontend kind is planned but not part of that decision. D-133 rules that "a dropped review or unit-test card cannot be brought back". The document cites neither ruling. The register row names only D-143 and "the BR-77 note", so the log would hold contradictory rulings.
- Recommendation: State that D-143 amends D-140 (4) and D-133, for reviews only. Give the wording of D-143 and the BR-77 note.

### The kind guide's new content is left undecided - Severity: Major
- Affected scope: §3, row `kindWord`, `kindToast`, `KindGuide`
- Finding: "Its own words" leaves the operator-facing text to the implementer.
  - The current guide tells operators to pick **No kind** for "a web app (React, TypeScript)" (`templates/backoffice.html:1064`). That is the choice §1 item 2 calls wrong. If it stays, operators will not choose `fe`.
  - `KindGuide` is a struct of three booleans (`repokinds.go:194`), not a place for words. The guide text is in the `kind-guide` template.
- Recommendation: Write out the guide row, the replacement web-app advice and the toast sentences, including the toast for leaving `fe`. Name the template.

### The board's kind marker is missing from the change list - Severity: Major
- Affected scope: §3 table, §7
- Finding: `static/board.js:173` holds `KINDS = { be, fullstack }` and draws a marker only for those kinds (`:201-207`). An `fe` repository's cards would look like cards with no kind. `board.js` is not in §7. `static/app.css`, which holds the `.repo-dot.is-*` rules (`:2454-2455`), is listed for §2.1 only. The README requires a complete change list.
- Recommendation: Add `static/board.js` and the `app.css` dot rule under §3, with the word and marker for `fe`.

### Permanent forge failures are reported as temporary - Severity: Nit
- Affected scope: §2.3, first outcome row
- Finding: Every `prepare` error answers "try again in a minute". `prepare` also returns `errGitHubOff` when that repository's forge has no reader (`prflow.go:1091`), and it passes through 403 and 404. Retrying does not fix those. The §2.2 "no forge reader" check does not say whether it is per repository.
- Recommendation: Make the §2.2 check per repository with `forgeHas`. Use `lookupTransient` to separate "try again" from "the forge refused this pull request".

### Some dropped reviews never get a control - Severity: Nit
- Affected scope: §2.1, §8
- Finding: The control depends on a visible notice. Drop notices stop at 100 per product per day (`bell_notify.go:24`, `aimswitch.go:212`), and the page shows the newest 200 (`bell_view.go:15`). Reviews outside those limits stay unrecoverable from the UI, since §8 excludes a Pull requests page button. The document does not say so.
- Recommendation: State this as an accepted limit.

### Project terms are used without a definition or link - Severity: Nit
- Affected scope: whole document
- Finding: These terms are neither defined nor linked: "auto-fix admin", "policy part", "packet", "catalog", "assignment gate", "re-roled", "at-merge review", "readiness floor", "drift", "context ready", "unattended pass", "replay", "automation-only repository" and "pull-request lane". "Kind" also has three senses: notice kind, repository kind and catalog kind.
- Recommendation: Add a short glossary with one line and a link per term. Always write "repository kind" or "catalog kind" in full.

## Sections with no findings

§5 gives real alternatives with reasons. The count arithmetic in §6 is consistent with the seven tests and the current registers.

Counts: B=0 M=5 N=3

---

# Lens: Zoom-out

The design can be built as written. I found no wrong premise and nothing that would make it unsafe to start. Four Majors should be fixed first: two are false or missing outputs, and two are fixes that only partly remove the problem they target.

### "Planned but has not started" and "stays READY" are false on two real paths - Severity: Major
- Affected scope: §2.4 outcome bullets; §6 `TestReviewNowSaysWhyNothingStarted`
- Simplicity rationale: The design treats every `dispatch` refusal as "the card waits in READY". The code has two exceptions.
  - **Egress refusal:** `dispatch` calls `refuseDispatch` (`dashboard/board.go:598-600`), which moves the card to `BLOCKED` (`dashboard/runner.go:721`). The unattended pass then will not start it, and the operator must unblock it first.
  - **Another starter wins:** `handle` commits the card and only then reads the diff and the catalog over HTTP (`dashboard/prflow.go:649-668`).
    - Under `GAOS_RUNNER=on`, the 2-second scheduler can dispatch the card in that gap (`runner.go:487`, `:571-572`).
    - On a product listed for autorun, `apiAutoPass` can do the same.
    - `dispatch` then refuses with "is no longer ready (it is DISPATCHED)" (`board.go:626`). The toast says the review has not started while it is running.
- Recommendation: After a refusal, re-read the card and choose the toast from its status. `DISPATCHED` or later means "started", `BLOCKED` means "blocked: <reason>", and `READY` means "planned, not started". That is one lookup and no new mechanism. Add both cases to the test.

### The larger cap moves the cliff by about five policies - Severity: Major
- Affected scope: §4 first bullet; §5 last bullet; §6 `TestAPolicyCatalogOfSixtyKeepsEveryExpectedFix`
- Simplicity rationale: The root problem is that `renderCodingPolicyPart` lowers the tier for every policy as soon as one does not fit (`dashboard/codingpolicy.go:408-427`).
  - 48 KiB is 49,152 bytes. The automation catalog needs 44.6 KB for 56 policies, about 0.8 KB each. That leaves about 4.5 KB, or roughly five more policies.
  - After that, every expected fix disappears again with no signal. The code comment at `codingpolicy.go:321-324` records that a catalog already grew from 40 to 46 policies.
  - The document does not state this headroom. The only alternative it rejects is tiers by severity.
- Recommendation: Keep the constant change, since it is the small edit, but state the headroom and log one line when a catalog renders below rule plus expected fix. Also add the missing alternative to §5: lower the tier only for the entries that do not fit, in catalog order. It needs no severity logic. Cite the 64 KiB per-part limit too (`defaultPartBytes`, `dashboard/modelconfig.go:77`). It is the nearer bound, and the design names only the 256 KiB packet limit.

### The contract's example depends on a remote field, though GAOS already knows the kind - Severity: Major
- Affected scope: §4 second bullet (`PolicyKind` read from the `Stack:` line)
- Simplicity rationale: The design writes a value into Markdown and parses it back out.
  - The `Stack:` line comes from `cat.Stack`, which the portal returns, and it is omitted when the portal leaves it empty or sends another value (`codingpolicy.go:390-392`). `Fetch` does not check it.
  - An `fe` catalog without that field therefore falls back to the Go example. That is the defect in §1 item 4, and it returns silently.
  - `fetchContextKey` already holds the requested kind (`prflow.go:904-905`).
- Recommendation: Take the smaller option first: one neutral contract that says "cite the `[ID]` exactly as the catalog writes it", with a language-neutral example. This removes `PolicyKind`, the parsing, and the per-kind examples in two languages. If per-kind examples are required, write the `Stack:` line from the kind GAOS requested, never from the response. Either way, list the neutral contract in §5.

### The change list misses the board's own table of kinds - Severity: Major
- Affected scope: §3 table; §7 change list
- Simplicity rationale: `dashboard/static/board.js:173` holds `const KINDS = { be: "back end", fullstack: "full stack" }`. Lines 201-207 and 218 use it for the repository chip's dot and tooltip. The server sends the kind as stored (`dashboard/cardrepo.go:449`), so a repository of kind `fe` shows on the board as if it had no kind. The dot also needs a style beside `.repo-dot.is-fullstack` (`dashboard/static/app.css:2455`). §7 lists `app.css` for §2.1 only and does not list `board.js`.
- Recommendation: Add `static/board.js`, the `app.css` dot and the comment at `cardrepo.go:149` to §3 and §7.

### `StartReview` can be composed from existing parts - Severity: Nit
- Affected scope: §2.4
- Simplicity rationale: `readyPending` (`runner.go:612`) already moves one card `PENDING` to `READY` under the lock and publishes it, and `runner.go:529` already calls it for a single card. Under `manual`, the scheduler makes the same hop within about two seconds. `ArcadeStore.MoveCard` already persists a dispatch correctly (`dashboard/store_arcade_blueprint.go:176-179`). The design also labels the first hop `dispatch`, while every existing `PENDING` to `READY` hop I found uses `MoveSchedule`.
- Recommendation: Keep the reviewer-role and lane guard, then call `readyPending` and the existing dispatch. Keep the rule `schedule` on the first hop.

### Eligibility is parsed from the notice's prose - Severity: Nit
- Affected scope: §2.1 first condition
- Simplicity rationale: Matching two fixed phrases ties a control to display text, so a later wording change removes the button silently. The other facts do most of the work: kind `ai:dropped`, a parsed ref, an open review row and no reviewer card. A unit-test drop belongs to a merged pull request, whose row is not open.
- Recommendation: Drop the text match, or say which case still needs it. Also state one limit: past the bell's daily cap a drop raises no notice (`dashboard/aimswitch.go:212-214`), so that pull request never gets a button.

### Two independent changes share one design - Severity: Nit
- Affected scope: title; §2 compared with §3 and §4
- Simplicity rationale: "Review now" is a back-office write route that spends money. The `fe` kind, the cap and the contract change what a reviewer reads. Neither needs the other, yet they share one approval, one version (v0.103.0) and one rollback.
- Recommendation: Split them into two designs, or at least two releases, and state the order.

### The decisions being reversed are not named - Severity: Nit
- Affected scope: §3; §7 registers row
- Simplicity rationale: D-140 clause 4 says "there is no frontend kind" and calls one planned. D-133 says a dropped review "cannot be brought back". The design reverses both and cites neither.
- Recommendation: State that D-143 amends D-133, D-136 and D-140.

**Sections that hold up**
- **Planning reuse (§2.3):** it correctly reuses `prepare`, `handle` and the de-duplication key, as `replanCapped` does.
- **Route (§2.2):** it follows `handlePRResync` and takes the repository from the stored row.
- **Arithmetic (§6):** seven tests in the table give TC-1239 to TC-1245, and 1045+7=1052, 1070+7=1077 and 1229+7=1236. The base counts match `README.md:142-144`, and the last registered case is TC-1238.
- **Kind `fe` (§3):** a separate kind is justified. Reusing `fullstack` would change what operators already rely on.

Counts: B=0 M=4 N=4

---

# Lens: Critic

# Design review: manual-pr-review (critic lens)

The strongest case against the design is in three places:
- The recovery control sits on a capped, text-parsed notice, although the design itself says the pull-request row is the authority.
- The start step describes card states that the code does not guarantee.
- The larger policy cap postpones an existing failure and does not remove it.

I found no Blocker.

### An egress refusal leaves the card BLOCKED, not READY - Severity: Major
- Affected scope: §2.4, "A gate refused … The card stays `READY`"; §6 `TestReviewNowSaysWhyNothingStarted`
- Finding and rationale: This is false for one class of refusal.
  - When `clearFor` fails, `dispatch` calls `refuseDispatch` (`dashboard/board.go:598-600`). That moves the task to `BLOCKED` and can also block the desk (`dashboard/runner.go:698-723`).
  - `clearFor` fails on an egress refusal and on a failed review-workspace preparation (`dashboard/runner.go:686-688`).
  - A secret in the diff is a realistic trigger, because the diff is in the packet.
  - The operator is told the card can be started from the board or by the unattended pass. In fact it must be unblocked first, and the unattended pass only considers `READY` cards (`dashboard/apidispatch.go:116`).
  - The planned test covers only a live turn, so it would not catch this.
- Recommendation: Split the outcome in two. Lock, readiness, drift and context refusals leave the card `READY`. Refusals from `clearFor` leave it `BLOCKED`, with their own toast naming the unblock step. Add a test with a secret in the diff.

### `StartReview` does not say what happens when the card is no longer PENDING - Severity: Major
- Affected scope: §2.4, first paragraph
- Finding and rationale: The text covers only a `PENDING` card. Other GAOS loops can move the card between planning and starting, because `handle` makes a forge read and a policy fetch after it commits the card (`dashboard/prflow.go:665-668`).
  - Under `GAOS_RUNNER=manual`, the scheduler moves `PENDING` to `READY` on a 2-second tick (`dashboard/runner.go:487`, `503-514`). An implementer who refuses anything not `PENDING` would break a common case.
  - Under `GAOS_RUNNER=on`, the scheduler can dispatch the card itself (`dashboard/runner.go:571-572`). `dispatch` then answers "is no longer ready (it is DISPATCHED)" (`dashboard/board.go:620-627`). The toast would say the review "has not started" while it is running.
  - Two concurrent clicks reach the same state.
- Recommendation: Add a state table.
  - `PENDING`: move to `READY`, then dispatch.
  - `READY`: dispatch.
  - `DISPATCHED` or `RUNNING`: answer 200 "already started".
  - Anything else: refuse and name the state.
  - Test it under both `manual` and `on`.

### The change contradicts BR-56 and D-140, and the register plan omits both - Severity: Major
- Affected scope: §7 registers row ("D-143, the BR-77 note"); §2.4; §3
- Finding and rationale:
  - BR-56 says that under `manual` a turn is sent "only when a signed-in operator moves a ready card to working", and lists its exceptions (`pustaka/docs/product/brd.html:1308`). This route readies the card and dispatches it from another page, so it is a new path to spending.
  - D-140 (4) states "there is no frontend kind" (`pustaka/docs/product/decision-log.html:2282`). §3 reverses that without citing it.
  - BR-62 says GAOS sends an e2e kind only when the operator set one (`brd.html:1310`). An `fe` repository would send `fullstack`, which the operator did not set.
- Recommendation: Name the amendments in the design and in D-143: BR-56, BR-62, D-133 §5.4, D-135, D-136 and D-140. Give the BR-56 wording.

### The contract's example depends on a remote field, not on the kind GAOS requested - Severity: Major
- Affected scope: §4, second bullet
- Finding and rationale: `renderCodingPolicyPart` writes `Stack:` from `cat.Stack`, the portal's own answer. It omits the line when the value is not `be`, `fe` or `auto` (`dashboard/codingpolicy.go:390-392`). `Fetch` never compares that value with the kind it asked for (`codingpolicy.go:221-233`).
  - If the portal answers an empty or different stack for `kind=fe`, `PolicyKind` is empty and the reviewer gets the `[GO-XXX]` text again. That is problem 4, returning silently.
  - §1 already labels the portal's `fe` and `auto` support an assumption.
- Recommendation: Pass the requested kind into the renderer and write the `Stack` line from it. Decide what happens on a mismatch, for example log it and attach no policy. Test an empty and a mismatched stack.

### The 48 KiB cap keeps the all-or-nothing drop, with little headroom - Severity: Major
- Affected scope: §4, first bullet; §5, last alternative; §1.3
- Finding and rationale: The renderer uses one detail tier for the whole catalog (`dashboard/codingpolicy.go:408-427`).
  - By the design's own figures, the 56-policy automation catalog needs 44.6 KB of about 49.2 KB. At about 0.8 KB per policy, roughly five more push every policy to a 200-character rule with no expected fix.
  - The code comment records a catalog that already grew from 40 to 46 policies (`codingpolicy.go:321-324`).
  - Nothing tells the operator when the tier drops.
  - The measurements have no source, and the text mixes KB and KiB.
- Recommendation: State the headroom in policies, use one unit, and say how the sizes were measured. Log the chosen tier when it falls below "no example". Otherwise adopt mixed tiers, which the design rejects only as "more code".

### Recovery depends on a notice that may not exist - Severity: Major
- Affected scope: §2.1; §8 ("a button on the Pull requests page")
- Finding and rationale: §2.2 says "No notice is required: the row is the authority", yet the only control is on a notice.
  - Drop notices stop at 100 per product per day (`dashboard/aimswitch.go:212-214`, `dashboard/bell_notify.go:24`).
  - The page shows only the newest 200 notices of all kinds (`dashboard/bell_view.go:15`, `202`).
  - A dropped pull request outside either limit has an open row, no card and no button, so problem 1 remains for it.
  - Eligibility also depends on parsing an English sentence, so a wording change removes the button silently.
  - The Pull requests page is the obvious alternative. It is listed as a non-goal with no reason.
- Recommendation: Offer the action on the pull-request row, or add this alternative to §5 with a reason and state the limits. If the text is parsed, build and parse it through one shared function with a round-trip test.

### Transient and permanent forge failures get the wrong answer - Severity: Major
- Affected scope: §2.3 outcome table
- Finding and rationale:
  - `handle` returns `flowRetry` when a later forge read fails transiently (`dashboard/prflow.go:602`, `628-630`, `645-647`; `dashboard/prroute.go:181-183`). The table ignores that return value, so the operator reads 409 "GAOS planned no review" when the right advice is to try again.
  - Every `prepare` error becomes "try again in a minute". That includes a 403, a 404, and `errGitHubOff` for a repository whose forge has no token (`prflow.go:1091-1093`), none of which a retry fixes.
  - A QA merge request, which plans nothing by rule (BR-72), also falls into "any other reason".
- Recommendation: Map `flowRetry` to 424. Split `prepare` errors with `lookupTransient` and `errGitHubOff`. Give the QA merge request its own sentence.

### A long request runs on the browser's context - Severity: Major
- Affected scope: §2.3, `reviewNow(ctx, …)`
- Finding and rationale: One click makes four or five forge calls in sequence, each with a 20-second client timeout (`dashboard/github.go:194`), plus a policy fetch. `replanCapped`, whose steps it copies, runs on a background ticker instead.
  - If the operator closes the tab, the request context is cancelled.
  - `ArcadeStore.mutate` applies the change in memory and then persists it with that same context (`dashboard/store_arcade.go:716-727`). A cancel in that window leaves a card in memory that the database does not hold.
  - `handle` only logs the error (`prflow.go:661-662`), so `reviewNow` would not see it.
- Recommendation: Run the plan and start on `context.WithoutCancel` with an explicit deadline. Say what the button shows while it waits. Consider the busy and rate guards the re-sync route already has (`dashboard/handlers_prs.go:315-318`).

### No risks, rollback or success measure - Severity: Major
- Affected scope: whole document
- Finding and rationale: There is no risks section, though the change adds a spending path and a stored value. Rollback is a concrete gap once a repository is stored as `fe`. An older binary would label its staging run `e2e-kind:fe` (`dashboard/repokinds.go:37-44`), a value the QA tool was never told about. It would also refuse a kinds save that still carries `fe` (`repokinds.go:71-72`).
- Recommendation: Add a short section covering rollback (clear `fe` kinds first), the portal dependency, the extra spend, and how the operator will know the change worked.

### The board's kind marker is missing from the change list - Severity: Nit
- Affected scope: §3; §7
- Finding and rationale: `dashboard/static/board.js:173` maps only `be` and `fullstack`, and line 201 draws no dot for any other kind. `app.css` is listed only for §2.1, though the dot's style is there too (`app.css:2455`).
- Recommendation: Add `board.js` and the `fe` dot style to §3 and §7.

### The at-merge claim cannot apply to automation-only repositories - Severity: Nit
- Affected scope: §3, last paragraph
- Finding and rationale: An at-merge review needs `QA == QANo` (`dashboard/prflow.go:247`), which is set only when the repository has an automation directory (`dashboard/monorepo.go:180-183`). Automation-only means it has none (`monorepo.go:42-44`). Only the repository kind can decide the policy at merge.
- Recommendation: Limit the automation-only half of the sentence to the task API.

### The QA label row reads as a contradiction - Severity: Nit
- Affected scope: §3 table, `withRepoKind` row
- Finding and rationale: "Still told `e2e-kind:fullstack`; no label is added" can mean either that the card is labelled or that it is not.
- Recommendation: Write "the card is labelled `e2e-kind:fullstack`; no new label value is introduced".

**Solid:**
- The code anchors I checked resolve.
- The 1045 dashboard test count matches the tree, and TC-1239 and D-143 are the next free numbers.
- The unattended-cap statement in §2.4 holds, because only the claim path stamps `AutoAt`.

Counts: B=0 M=9 N=3

---

# Lens: Readiness

# Readiness review: manual-pr-review

Reviewed `docs/designs/manual-pr-review.md` against its own tree. Code paths below are relative to that tree.

**Solid:**
- The counts are correct: 7 tests, and TC-1245 minus 9 reserved gives 1236 rows.
- TC-1239, D-143 and v0.103.0 are the next free values.
- The §2.2 refusal table is precise.
- The §5 alternatives are real.

### StartReview is undefined for a card that is no longer PENDING, which is the normal race - Severity: Blocker
- Affected scope: §2.4; §2.3 step 4; test `TestReviewNowPlansAndStartsOneReview`
- Finding: `StartReview` is specified only for a `PENDING` card, but `handle` commits the card and then reads the diff and policy over the network.
  - The scheduler ticks every 2 seconds (`dashboard/runner.go:487`). Under `manual` it moves the card `PENDING -> READY` (`runner.go:503-514`, `readyPending`). Under `on` it can move it to `DISPATCHED` and start the turn (`runner.go:571-576`).
  - The unattended pass or a second concurrent click can also get there first.
  - The document does not say whether `READY` is accepted or refused. One implementer would refuse a `READY` card, so the button often starts nothing.
  - Another would call `dispatch` on a running card and report "planned but has not started: … is no longer ready (it is RUNNING)", which is false.
- Recommendation: Add a status table for `StartReview`.
  - `PENDING`: move to `READY`, then dispatch.
  - `READY`: dispatch.
  - `DISPATCHED` or `RUNNING`: success, "already started".
  - Any other status: a named refusal.
  - Re-read the status after a dispatch refusal, and test each case.

### An egress refusal blocks the card; it does not stay READY - Severity: Major
- Affected scope: §2.4, "A gate refused … The card stays `READY`"
- Finding: `dispatch` calls `refuseDispatch` when the egress pass refuses (`dashboard/board.go:598-609`). That function moves the task to `BLOCKED` and blocks the desk (`runner.go:698-723`). The promised state and the advice to start it from the board are wrong for this gate.
- Recommendation: Split the outcome. Pre-egress gates leave the card `READY`; an egress refusal leaves it `BLOCKED`, with its own toast and recovery step. Add the case to `TestReviewNowSaysWhyNothingStarted`.

### StartReview has no signature or result contract across the two stores - Severity: Major
- Affected scope: §2.4; §7 row `apidispatch.go`, `store.go`
- Finding: `MemStore.StartReview` is described as one method doing both moves. `ArcadeStore` must persist the first with `mutate` and the second with `dispatchPersisted`.
  - Arcade therefore cannot wrap the single projection method; it needs two projection calls that the document does not name.
  - Both helpers return an empty `Result` on error. The document does not say how the `READY` event reaches the caller when dispatch then refuses.
  - It also does not say how the handler tells a gate refusal (200) from a store failure.
- Recommendation: Name both store methods and their signatures. State what `Result` and error are returned for started, gate-refused and store-failed, and the HTTP status for a store failure.

### `reviewNow` cannot derive its outcomes from `handle`, and several map wrongly - Severity: Major
- Affected scope: §2.3 outcome table; §2.2 "no forge reader"
- Finding: `handle` returns only `flowDone` or `flowRetry` and logs its reasons (`dashboard/prflow.go:568-682`). The document does not say how each "no card" row is detected.
  - `flowRetry`, a transient forge failure during classification or the second read, falls into 409 "GAOS planned no review" instead of 424.
  - "No forge reader" has no stated predicate. If it means a nil client, a repository whose own forge is not configured makes `prepare` return `errGitHubOff`. The user is then told to "try again in a minute".
  - Permanent 403 and 404 lookups also get "try again in a minute", although `lookupTransient` already separates them.
- Recommendation: Give the return type of `reviewNow` and the exact check and order for each row. Map `flowRetry` to 424, use `forgeHas(flow.gh, row.Repo)` for the 422, and add a permanent-failure text.

### A shared repository can plan a review elsewhere while the toast says none was planned - Severity: Major
- Affected scope: §2.3, last paragraph
- Finding: `handle` acts on the first product that lists the repository. When that is another product, the click can create cards there, and the unattended pass may start the review. The operator still reads "GAOS planned no review for this pull request."
- Recommendation: Check ownership before calling `handle`. If the first owner is not `productID`, refuse without planning and name the reason, or plan for the asked product explicitly. Test it.

### The contract follows the catalog's optional `Stack` line, so Go examples can survive - Severity: Major
- Affected scope: §4, second bullet
- Finding: `renderCodingPolicyPart` writes `Stack:` only when the remote response carries a known value (`dashboard/codingpolicy.go:390-392`). `Fetch` does not check that value against the requested kind. An `fe` catalog with a missing or wrong `stack` gives an empty or wrong `PolicyKind`, and "empty keeps today's text" shows the Go contract. That is problem 4 again.
- Recommendation: Write the line from the kind GAOS requested, or reject a catalog whose `stack` differs. State which, and test a missing and a mismatched stack.

### The new contract examples are described, not specified - Severity: Major
- Affected scope: §4 table; `TestTheReviewContractFollowsTheCatalog`
- Finding: Each `fe` and `auto` example is one phrase. The existing contract needs a full finding: severity, reason, reference URL and fix code, in English and Indonesian (`dashboard/prreview.go:171-223`). Two engineers would write different prompts, which changes reviewer behaviour.
- Recommendation: Put the four literal example blocks in the design, and list every rule line where `[GO-XXX]` and the `go` fence are replaced.

### The kind `fe` copy is undecided, and existing guide advice would contradict it - Severity: Major
- Affected scope: §3 table, row `kindWord`, `kindToast`, `KindGuide`
- Finding: "Its own words" leaves the toast and guide row to the implementer. The guide also tells operators to pick **No kind** for a web app (`dashboard/templates/backoffice.html:1064`). The design does not say to change that, so the guide would steer users away from the feature.
- Recommendation: State the exact toast variants, the guide table row and the replacement for the "A web app" bullet. Include the text for leaving kind `fe`.

### The board does not know kind `fe`, and its files are missing from the change list - Severity: Major
- Affected scope: §3; §7
- Finding: `dashboard/static/board.js:173` maps only `be` and `fullstack`, so an `fe` repository gets no kind dot on its card. `app.css:2454-2455` styles only those two. `board.js` is not in the change list, and `app.css` is listed only for §2.1.
- Recommendation: Add `dashboard/static/board.js` and the §3 use of `dashboard/static/app.css`, with the label and dot style. Add a check for them.

### The design reverses D-140 and changes D-136 without saying so - Severity: Major
- Affected scope: §3; §7 registers row
- Finding: D-140 (4) decides that "there is no frontend kind". D-136 decides that, outside kind `be`, the card's final role picks the catalog. This design adds the frontend kind and puts the repository's kind and automation-only setting ahead of the role. Only the accepted risk of D-136 is mentioned.
- Recommendation: State that D-143 amends D-140 (4) and D-136, and list the amendment notes in the change list. Give the substance of the D-143 entry and the BR-77 note.

### There are no implementation phases - Severity: Major
- Affected scope: §6 "Exit"; §7
- Finding: The work covers three separable parts: the manual review, the `fe` kind, and the policy cap and contract. It has one exit condition for everything, with no order or dependencies. Nothing defines a stable intermediate state.
- Recommendation: Define phases, for example policy and contract, then kind `fe`, then store and flow, then route and page, then registers and counts. Give each its files, tests and exit command.

### The change list cannot serve as a write allowlist - Severity: Major
- Affected scope: §7
- Finding: `dashboard/*_test.go` is a glob over hand-written files, and the new tests have no file names.
  - Several paths are relative to an unstated base. `assets/toc/product.js` is really `pustaka/docs/assets/toc/product.js`, and `changelog.html` is `pustaka/docs/changelog.html`.
  - Existing tests that must change are only partly named. `repokinds_test.go:329` uses `"fe"` as an invalid kind, so it breaks for a reason the document does not give.
- Recommendation: List full repository-relative paths, the file for each new test, and each existing test to amend.

### The catalog size test does not state its fixture size - Severity: Nit
- Affected scope: §6 `TestAPolicyCatalogOfSixtyKeepsEveryExpectedFix`; §4 first bullet
- Finding: "The measured size" is not given per policy. The test also uses the 62-policy catalog (42.4 KB) rather than the larger 56-policy one (44.6 KB). The unit, 1000 or 1024 bytes, is not stated.
- Recommendation: State the fixture's field lengths and the expected byte total, and cover the larger catalog.

### The button's request behaviour is not described - Severity: Nit
- Affected scope: §2.1, §2.2
- Finding: The control makes several forge calls in one request. The document gives no pending state, no disabling while in flight, and no htmx target.
- Recommendation: Name the htmx attributes and the in-flight state.

Counts: B=1 M=11 N=2

---

# Triage (author)

- **Isolation.** One canary was planted in each of seven standing files and removed after the run; none reached a
  report. The positive control, a `general-purpose` agent, answered YES to the `CLAUDE.md` probe and quoted a canary.
- One row covers findings that several lenses raised. Severities are as reported.

| Finding | Lens, severity | Disposition | Note |
|---|---|---|---|
| `StartReview` undefined for a card that is not `PENDING` | readiness Blocker; comprehension, critic, zoom-out Major | PROPOSE FIX | §2.4: a no-op outside `PENDING`; the status re-read picks the toast |
| Egress refusal leaves the card `BLOCKED` | readiness, critic, zoom-out Major | PROPOSE FIX | §2.4 table |
| No signature or result contract | readiness Major | PROPOSE FIX | §2.4: one store method, then `MoveCard` |
| Outcomes of `handle` cannot be derived; transient and permanent failures mixed | readiness, critic Major; comprehension Nit | PROPOSE FIX | §2.3 table names each check |
| Shared repository plans elsewhere | readiness Major; SEC-2 Medium | PROPOSE FIX | §2.2, refused before any forge call |
| Contract follows the remote `stack` | all four Major; SEC-7 Low | PROPOSE FIX | §4 Kind |
| Contract examples described, not specified | readiness Major | PROPOSE FIX | §4, literal text |
| Kind `fe` copy undecided, guide contradicts it | readiness, comprehension Major | PROPOSE FIX | §3 texts |
| Board marker missing | readiness, comprehension, zoom-out Major; critic Nit | PROPOSE FIX | §3, §7 |
| Amended decisions and rules not named | readiness, comprehension, critic Major; zoom-out Nit | PROPOSE FIX | §8 |
| No phases; change list not an allowlist | readiness Major | PROPOSE FIX | §7, §8 |
| The larger cap keeps the cliff | critic, zoom-out Major | PROPOSE FIX | §4: headroom stated, entries raised one by one |
| Recovery depends on a notice that may not exist | critic Major; comprehension Nit | PROPOSE FIX | declined at first; the operator then asked for the button on the Pull requests page too (§2.1) |
| Request context can cut a write | critic Major | PROPOSE FIX | §2.3 |
| No risks or rollback | critic Major | PROPOSE FIX | §6 |
| Eligibility parsed from prose | zoom-out Nit | PROPOSE FIX | §2.1, one function writes and reads it |
| `StartReview` can be composed | zoom-out Nit | PROPOSE FIX | §2.4 |
| Two changes, one design | zoom-out Nit | DECLINE | §5; phases keep them apart |
| Terms undefined; at-merge claim; QA label wording; fixture size; request behaviour | Nits | PROPOSE FIX | head, §3, §7, §2.1 |
| SEC-1 unlinked repository read | Medium | PROPOSE FIX | §2.1, §2.2 |
| SEC-3 no rate limit or single flight | Medium | PROPOSE FIX | §2.2 |
| SEC-4 actor not recorded | Medium | PROPOSE FIX | §2.4: event alias and log handle |
| SEC-5 `fe` loses the CI checks | Medium | PROPOSE FIX | §3, lens row |
| SEC-6 unscreened expected fix | Medium | PROPOSE FIX | §4 Screening |
| SEC-8 storage error text | Low | PROPOSE FIX | §2.4 |
