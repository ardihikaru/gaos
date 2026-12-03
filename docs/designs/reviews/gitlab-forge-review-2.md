# gitlab-forge — review round 2 (general lenses)

Design: `docs/designs/gitlab-forge.md` rev 2. Lenses zoom-out, critic and readiness, run 2026-12-04 with the isolation note of round 1; the reviewers were told not to open `docs/designs/reviews/`.

---

## Lens: gaos-goldfish-zoom-out

# Zoom-out review: `docs/designs/gitlab-forge.md` (rev 2)

**Lens:** Skeptical Architect: simplicity, YAGNI, reuse, root problem.

## Arithmetic and claims checked against the code

- **Call-site count holds.** `grep -n 'ghOwnerRepo(' dashboard/*.go | grep -v _test` gives 45 matches. One is the definition at `github.go:201`, which leaves 44 call sites in exactly the 19 files the design names.
- **`defectRepo` users hold.** The 8 files listed in §1 match a grep. §7 lists only the 3 that are not already among the 19.
- **Test-case numbering holds.** §6 names 6+7+5+5+4 = 27 tests, which become TC-954…TC-980. The 8 live steps become TC-981…TC-988, so 35 in all. The current last test case in `qa-test-plan.html` is TC-953, so the numbering continues correctly.
- **The next numbers are free and in sequence.** Schema 25 follows `schema/24-revisions.sql`. D-113 follows D-112, and BR-70 follows BR-69.
- **Spot-checked anchors are accurate:** `reviewdefect.go:106`, `prrevision.go:233`, `unitchecks.go:111`, `braintown_consumer.go:182,534`.

## Sections that are solid

- **§4.1 and §4.2:** the repo grammar, the one-host decision and keeping nil-holder semantics are minimal and keep behaviour unchanged.
- **§11:** the rejected alternatives are fairly stated.
- **§4.9 and §12:** keeping the revision loop and the `Repos` editor out of scope is the right cut.
- **§4.3:** writing GitLab with the standard library only is consistent with the stdlib-only policy in `dashboard/go.mod`.

---

### Re-classification relies on a "sync" event that never reaches GAOS - Severity: Major
- Affected scope: §4.6, the "Re-classification on each `pr.opened` or sync" bullet; §7 Storage (`ReclassifyPullRequest`) and §4.6's new `pr.reclassified` event.
- Simplicity rationale:
  - `prFlow.handle` accepts only `pr.opened`, `pr.merged` and `pr.reviewed` (`dashboard/prflow.go:48-50,475`; `prrevision.go:474`). There is no sync type.
  - A1 maps only GitLab's `open`, `merge`, `close` and `approval` actions. The runbook (§8 step 2) subscribes only to `pr.opened`, `pr.merged` and `pr.closed`.
  - A push of new commits to an open MR (GitLab action `update`) therefore never reaches GAOS. So the new store method in three stores, the new event type, its fold and its data-model entry are machinery that never fires.
  - The threat it was meant to cover is still open: a QA MR that later gains a file outside `<dir>/` stays unreviewed.
- Recommendation: Drop `ReclassifyPullRequest` and `pr.reclassified`. Make the classification a pure function of the file list, computed at `pr.opened` and computed again at `pr.merged`, which is an event that does exist. At merge, an MR that touches anything outside `<dir>/` is treated as a review MR for the unit watch, e2e and the test plan. This stores no change of kind and adds no event type.

### Who writes the `qa` row is undecided, and the race statement is wrong - Severity: Major
- Affected scope: §4.6, the "A QA MR" and "Other writers of PR rows" bullets; §10 step 6 ("its row is `qa`").
- Simplicity rationale:
  - Today the only writer of a QA row is the QA tool path, `qajobs.go:542`. An upsert never changes the kind of an existing row (`pullrequests.go:104-106`). `mergedrun.go:54,104` requires `Kind == PRKindQA` and a `QACase`.
  - The design never says whether `prFlow.handle` writes a row for a QA MR, and either answer causes a problem:
    - **If prflow writes a `qa` row**, the row has no `QACase`, so the merged-spec run finds nothing to run.
    - **If prflow writes no row**, §10 step 6 cannot pass before D2. The QA tool cannot open GitLab MRs until then (§4.7), so nothing writes a `qa` row.
  - The claim "a review row they write first can only be wrong in the safe direction" overlooks one effect. A review row written first (by `bundles.go:399` or a backfill) permanently blocks the merged-spec run for that MR, because the kind is never changed.
- Recommendation:
  - State that prflow writes **no row** for a QA MR and only skips planning cards. The QA tool path stays the only `qa` writer, as today.
  - Change §10 step 6 to "no review card and no review row".
  - Either accept in R-list that a review row written first means no merged-spec run for that MR, or keep bundle and backfill writers off MRs whose files are all inside `<dir>/`.

### `UnitWatch.headSha` and schema 25 are not needed - Severity: Major
- Affected scope: §4.8 "The watch"; §6 PR 5 ("schema 25"); §7 New files and Storage (`store.go`, `store_mem.go`, `store_arcade.go` for `headSha`).
- Simplicity rationale:
  - For `gitlab-pipeline`, the poll looks the pipeline up by the **head** SHA only (§4.8 step 1). The merge SHA is never used to read CI, and the Jenkins post-back (D-106) is not involved for this source.
  - Under A5, the design's own fallback already puts the head SHA into `UnitWatch.SHA`.
  - Storing both values costs a schema statement, a property in three stores and a migration, for a value nothing reads.
- Recommendation: For `gitlab-pipeline`, set `UnitWatch.SHA` to the MR's head SHA always, and document that in the `SHA` field comment (`unitchecks.go:74`). The key stays unique per merged MR. Drop `schema/25-gitlab-unit-head.sql` and the store changes. BR-65's amendment already says the head is what is tested.

### Draft MRs and the "ready" transition are not covered - Severity: Major
- Affected scope: §2 A1; §10 step 2; §1 (root problem: "the agents a GitHub product already has").
- Simplicity rationale:
  - `prFlow` skips drafts at open (`prflow.go:234,507-519`). On GitLab, marking a `Draft:` MR ready emits Merge Request Hook action `update`, which A1 does not map. Opening as `Draft:` is a common GitLab habit.
  - If Brain Town emits nothing at that moment, the reviewer, triager and test planner never see those MRs. The headline goal then fails silently, and none of the §10 steps would notice, because step 5 uses a non-draft test MR.
- Recommendation:
  - Add an assumption, A6: "Brain Town maps `update` with a draft→ready change to `pr.opened`." Add it to the D1 dependency if it is false.
  - Add a §10 check: open a test MR as a draft, mark it ready, and confirm it gets reviewed.
  - If this is out of scope, list it in §12 and R-list as a known gap.

### Renaming `ghOwnerRepo` across 19 files adds churn without changing behaviour - Severity: Nit
- Affected scope: §4.1 "`splitRepo` replaces `ghOwnerRepo` at all 44 sites"; §7 "The 19 call-site files".
- Simplicity rationale: The behaviour change lives in one function body, but PR 1 touches 44 sites in 19 files to rename it. That widens the diff a "no behaviour change" PR has to prove safe.
- Recommendation: Either keep the name `ghOwnerRepo` and give it the new body, or rename it in a separate mechanical commit within PR 1 so the semantic diff stays reviewable.

### `GAOS_GITLAB_TOKEN_PREFIX` is speculative - Severity: Nit
- Affected scope: §4.4 Loader and Egress; §5.
- Simplicity rationale: Nothing in §2 or §10 shows that the target instance uses a custom token prefix. The setting adds a variable, a second loader branch and a dynamic egress pattern.
- Recommendation: Check the instance's prefix in §10 step 1. Add the variable only if the instance actually uses a custom prefix.

### The data-model document is missing from the §7 docs list - Severity: Nit
- Affected scope: §4.6 ("added to the data-model document"); §7 Docs pages.
- Simplicity rationale: README rule 3 requires a complete change list, and §4.6 names a page that §7 does not list. This disappears if the first finding is accepted.
- Recommendation: Either name the page in §7 or drop the event.

### Using a GitLab client library is not listed as a rejected alternative - Severity: Nit
- Affected scope: §11.
- Simplicity rationale: Using a GitLab client library is the obvious alternative a reader will ask about. It is rejected implicitly by the stdlib-only policy in `dashboard/go.mod`, but the design never says so.
- Recommendation: Add one line to §11 citing `dashboard/go.mod`'s stdlib-only rule.

Counts: B=0 M=4 N=4

---

## Lens: gaos-goldfish-critic

The design is not ready to approve. Two Blockers remain: the QA-MR rule (BR-72) can be bypassed, and the forge-holder plan in §4.2 starts from a false premise. Six Majors and six Nits follow.

Checked against the repository and found correct (no finding):
- **Identifiers:** the latest TC-, D- and BR- numbers are TC-953, D-112 and BR-69. The design's TC-954…988, D-113…117 and BR-70…72 continue them without gaps.
- **TC count:** 6+7+5+5+4 = 27 tests plus 8 live steps gives 35, ending at TC-988. This matches §6.
- **Call-site counts:** `ghOwnerRepo(` has 45 non-test matches, so 44 call sites plus the definition, in exactly the 19 files listed. The `defectRepo` users are the 8 files listed.
- **Most §1 anchors match:**
  - `github.go:129`, `:201`, `:325`/`:338`
  - `defects.go:72`, `autofix.go:128,142`, `unitresults.go:93`
  - `braintown_consumer.go:182,534,546-555`
  - `autofixglob.go:9-13`, `autofixcheck.go:701,717`, `model.go:472-481`
  - `prrevision.go:146,593,615`, `traffic.go:65,394`, `egress.go:360`
  - `pullrequests.go:83,395`, `prtemplate.go:33,132`

### QA-MR reclassification has no trigger; a QA MR can carry app code past review and unit checks - Severity: Blocker
- Affected scope: §4.6 "Re-classification on each `pr.opened` or sync"; §8 step 2; A1; BR-72 (§7).
- Finding and rationale:
  - GAOS has no "sync" event. `prFlow.handle` handles only opened, merged and reviewed (`dashboard/prflow.go:474-476`). The only PR event strings in the code are `pr.opened`, `pr.merged` and `pr.reviewed`.
  - A1 maps only GitLab's `open`, `merge` and `close` actions; it maps no `update` action. §8 step 2 subscribes only to `pr.opened`, `pr.merged` and `pr.closed`.
  - So classification happens once, at `pr.opened`. Someone can open an MR that touches only `automation/**`, which classifies it `qa`, and then push `server/**` changes.
  - On `pr.merged` the row is still `qa`, so it goes "only to the merged-spec run". It gets no review card and no unit watch.
  - This is round 1's SEC-2 (High) bypass coming back through the timing gap. The §13 triage marks SEC-2 fixed, and BR-72 as written cannot be enforced.
- Recommendation:
  - Reclassify from the MR's final file list at `pr.merged`, before the row is routed to `mergedrun.go`. A row that moves to `review` must still get its unit watch.
  - Either map and subscribe GitLab's MR `update` action as a GAOS event (BR-05 applies), or drop "or sync" from the text.
  - Add a live step: open an automation-only MR, push app code, merge, and check that it was reviewed and the unit watch was planted.
  - Add the scenario to `TestQAMRClassification`.

### §4.2 holder table describes the wrong types; the refactor cannot meet PR 1's exit condition - Severity: Blocker
- Affected scope: §4.2 holder table, "Each holder … keeps its field. Its type becomes the interface shown"; §6 PR 1 exit "no existing test changed except for renames".
- Finding and rationale:
  - **Today's types are not `*ghClient`.** Most holders are already narrow interfaces:
    - `prFlow.gh prSource` (`prflow.go:417-427`)
    - `authorSource` (`notify.go:16-20`)
    - `codeSource` (`defecttriage.go:204`)
    - `branchChecker` (`handlers_prs.go:13`)
    - `bundleSource` (`bundles.go:268`)
    - `defaultReader` (`unitchecks.go:463`)
  - **Tests inject fakes into those fields.** Examples: `mergefinish_test.go:248` (`gh: fakePRSource{…}`), `reviewseverity_test.go:68` (`gh: &fakePoster{…}`), `notify_links_test.go:180`, `fixprpoll_test.go:76`. About 14 test files do this. Retyping the fields to `*forges` breaks all of them, so PR 1's exit condition cannot be met.
  - **`prFlow.rv` is not the reviewer.** It is a `revisionReader` (`prflow.go:436`, `prrevision.go:477-484`; wired at `main.go:409` with the comment "D-112: the revision loop's review reads"). It needs `reviewComments` and `collaboratorPermission`, which §4.2 keeps off `forgeReader`. Routing it through `reader` contradicts the design's own interface.
  - **The reviewer's holders are missing.** They are `prReviewer.gh prPoster` (`prreview.go:274`) and `prReviewer.rd` (`prreview.go:278`). The nil check at `prreview.go:403` is on `p.gh`, not on `rv`.
- Recommendation:
  - Redo the table from the real field types.
  - Keep the narrow interfaces as field types and add a per-repo lookup in front of them, so test fakes still satisfy the fields. Or state honestly which tests change.
  - Keep `rv` on the GitHub-only revision path, like `defectFixer.gh`.
  - List `prReviewer.gh` and `prReviewer.rd` as holders.
  - Spell out the typed-nil-in-interface rule (`reader` must return a literal `nil`, not a nil `*glClient`) next to `TestNoTokenPathsStillSkip`.

### GitLab branch adoption trusts a forgeable author and checks only the files GAOS wrote - Severity: Major
- Affected scope: §4.5 "Adoption" bullets 2 and 4; R4; §13 SEC-11.
- Finding and rationale:
  - **The author check cannot work as written.** §4.3 says GitLab commits carry no username, so "the commit's author is the write token's own user" can only compare `author_email`/`author_name`, which `git commit --author` sets freely.
  - **It names the wrong user.** `selfLogin` belongs to the review client (`forgeReader`). The write token is a different project access token with a different bot user.
  - **Extra files are never checked.** Bullet 4 confirms only that the paths in `Files` match. A Developer can force-push a replacement commit on the unprotected `gaos/fix-*` branch. It keeps the same parent and trailer, forges the author and adds one extra file, and adoption accepts it. GAOS then opens it as its own `ai-assisted` draft.
- Recommendation:
  - Adopt only when the branch head equals a commit SHA that GAOS itself recorded when it created the branch.
  - Failing that, require that the compare of `ParentSHA..head` lists exactly the paths in `Files`, and look up the write token's own user with `GET /user` using the write token.
  - Remove the author check, or call it advisory, and update R4.

### The catalog's file-exists refusal and its retry semantics are lost on the move - Severity: Major
- Affected scope: §4.5 "`catalogWriter` … is replaced by the subset …"; "The code moves out of … `automationplanner.go:583-601`"; `FileWrite.Trailer`.
- Finding and rationale:
  - **The new-file check is dropped.** Today the planner refuses `catalog-file-exists` through `treeEntry` at `automationplanner.go:567-571`. That line is outside the moved range, and `treeEntry` is not in the new subset. Nothing in the design keeps BR-67's "only a new test-catalog file".
  - **GitHub tolerates a ref that already exists.** `createCatalogRef` ignores `errRefExists` (`:599`).
  - **GitLab adoption needs `Trailer`, but the catalog has none.** The design says a catalog write carries none. With an empty trailer, "message carries `Trailer`" is always true, or it is undefined.
  - So the GitLab catalog retry path is undecided.
- Recommendation:
  - Keep the file-exists check as an explicit step: in `commitFiles` for `Kind=catalog`, or through `fileAt` in the planner.
  - Define GitLab catalog adoption: a fixed catalog trailer, or treat a matching existing branch the way GitHub does today.
  - Test both cases.

### The project-id check has no source outside the frame path - Severity: Major
- Affected scope: §4.3 `pullRequest` "Project check: `project_id` must equal the frame's project id".
- Finding and rationale:
  - `pullRequest` is called from many paths that carry no frame: the PR poller, bundles (`bundles.go:269`), `parsePRRef` API tasks, the notifier, the fix-PR poller and the automation planner.
  - The product's project id is stored nowhere, because `Master.Repos` holds only the path. Those paths cannot run the check, and the design does not say whether they skip it or fail.
  - The check is therefore unenforceable for most callers. A GitLab project renamed or transferred into the old path goes unnoticed.
- Recommendation:
  - Store the project id next to the entry. Options: pin it on first resolution with `GET /projects/:path`, or keep a map in `AutoFix`/`Master`.
  - Check it on every GitLab read, and refuse with `errProjectMismatch` everywhere.
  - Alternatively, state that non-frame paths do not check it, and accept that risk in §9.

### The GitLab `ghPR` mapping leaves fields current logic depends on undecided - Severity: Major
- Affected scope: §4.3 `pullRequest` row; `pullState` (§4.2 interface).
- Finding and rationale:
  - **`Labels` is unmapped.** `ghPR.Labels` (`github.go:58-60`) drives `agentAuthored` (`prrevision.go:154-156`). BR-61 says an agent's PR gets comments only and no review-fix draft. Without `labels` mapped, GAOS's own `ai-assisted` fix MRs count as human, and a low finding can plan a review fix on them.
  - **`Title`, `Body` and `HTMLURL` are unmapped.** `Body` feeds the PR-template reading (BR-64); `Title` is used at `bundles.go:400` and `automationplanner.go:216`.
  - **`pullState` has no GitLab row.** The fix-PR poller distinguishes draft, open, merged and closed.
  - **Access levels 5–29 are unmapped.** These are Guest, Reporter and Planner members. `TestGitLabAssociationNeverEmpty` forbids an empty answer but nothing defines the value. That value feeds the stranger check (BR-60).
- Recommendation:
  - Add rows: `Labels` ← `labels[]`; `Title`, `Body` ← `title`, `description`; `HTMLURL` ← `web_url`; `pullState` from `state` + `draft`.
  - Map levels below 30 to NONE or CONTRIBUTOR, chosen explicitly.
  - State the reviewer's behaviour on an agent-authored GitLab MR while the revision loop is off.

### The GitLab CI guard misses custom CI paths and nested includes; the catalog's secrets check is waived without amending BR-67 - Severity: Major
- Affected scope: §4.5 CI-guard table; §7 BR-67 amendment; R2.
- Finding and rationale:
  - **Custom CI file path.** A GitLab project can set its CI configuration file to any path (`ci_config_path` on `GET /projects/:id`). The guard forbids only `.gitlab-ci.yml` and `.gitlab/**`, so a project using e.g. `ci/pipeline.yml` stays writable by fixes.
  - **Nested and wildcard includes.** `include: local:` can nest (an included file includes more) and can use wildcards. Only the top level is collected.
  - **Static validation vs per-repo paths.** `validateAutoFix` runs when settings are saved, but include paths depend on each repo's base branch. The design does not say when the refusal happens.
  - **The fix path's handling of `gitlab-ci` is unstated.** §4.5 says the callers "branch on kind" but not what the fix path does for `gitlab-ci`.
  - **BR-67's secrets refusal is waived.** BR-67 (`brd.html:1362`) requires refusing "when a workflow on any other trigger would run with secrets". The design makes `ciSecretsRiskSkipCI` return no risk for `gitlab-ci`. The §7 BR-67 amendment does not mention this.
  - **No secrets statement for a separate GitLab automation repo.** `CIConfirmedGitLab` is required only for a GitLab *target* repo.
  - **The `[skip ci]` assumption is unverified.** The design does not show that `[skip ci]` stops `merge_request_event` pipelines when the catalog MR is created. There is no anchor and no §10 step.
- Recommendation:
  - Read `ci_config_path`, forbid it, and refuse a non-default path pointing at another project.
  - Resolve local includes recursively, refusing wildcards, at write time in `ciFiles`, not only in `validateAutoFix`.
  - State the fix path's rule for `gitlab-ci`.
  - Require `CIConfirmedGitLab` for any GitLab automation repo.
  - Amend BR-67 explicitly.
  - Add a live step proving that a catalog MR starts no pipeline.

### The GitHub grammar is not "exactly today's `defectRepo` language" - Severity: Nit
- Affected scope: §4.1 Grammar, GitHub bullet; "`splitRepo` … returns exactly what `ghOwnerRepo` returns".
- Finding and rationale:
  - `defectRepo` (`defects.go:72`) allows `.` in the owner.
  - `ghOwnerRepo` (`github.go:201-205`) accepts any two non-empty segments, including `-x`, `..` and dotted owners.
  - §4.1 refuses all of those. The behaviour is harmless for real GitHub names, but the "exactly" claims and `TestSplitRepoMatchesGhOwnerRepo` cannot both hold.
- Recommendation: Describe the grammar as a deliberate narrowing, and limit the equivalence test to entries the grammar accepts.

### The new event name breaks the EventType convention - Severity: Nit
- Affected scope: §4.6 "writes the event `pr.reclassified`".
- Finding and rationale: The fold's event types are PascalCase, for example `PullRequestOpened` and `PullRequestMerged` (`events.go:130,133`). `pr.reclassified` uses the town-event style.
- Recommendation: Name it `PullRequestReclassified`.

### The entry length cap and the consumer's field cap disagree - Severity: Nit
- Affected scope: §4.1 "at most 255 characters"; §4.3 Brain Town edge.
- Finding and rationale: `trimField` caps frame fields at `btConsumerFieldMax = 200` (`braintown_consumer.go:57`). A legal entry of 201–255 characters is silently truncated and never matches. It fails closed, but nobody says so.
- Recommendation: Align the two caps, or refuse oversized frames with a named reason.

### Repository-ownership lookup now differs between GitHub and GitLab - Severity: Nit
- Affected scope: §4.3 Matching, "listed in some product's `Repos`, `AutoFix.TargetRepos` or `AutoFix.AutomationRepos`".
- Finding and rationale: `ownsRepoKnown` reads only `m.Repos` today (`braintown_consumer.go:694-697`). Widening the lookup for GitLab alone makes the two forges behave differently, and the design does not say so or say why.
- Recommendation: State whether GitHub also gets the wider lookup.

### Live step 3 is gated by no PR - Severity: Nit
- Affected scope: §6 exit column; §10 step 3; R5.
- Finding and rationale: The PR exit conditions cite steps 1–2, 4–8. Step 3 is never cited, yet it is the only check of A3 and A5, and R5 relies on it.
- Recommendation: Add step 3 to PR 2's exit condition, or to PR 5's.

### A product with targets on both forges cannot have unit checks - Severity: Nit
- Affected scope: §4.8 "The forge check".
- Finding and rationale: Every fix-target repo must be on the unit source's forge, and `UnitChecks` has one source. A product with targets on both forges therefore can have no unit checks. This consequence is not stated.
- Recommendation: State it in §4.8 and §12.

Counts: B=2 M=6 N=6

---

## Lens: gaos-goldfish-readiness

## Readiness review: `docs/designs/gitlab-forge.md` (rev 2)

**What I checked.** I compared the design against the dashboard source (`dashboard/*.go`, `dashboard/schema/`), the last feature merge (`477b935`, which touched 41 files) and the registers. Most anchors are correct: `ghOwnerRepo` has 45 matches, which is 44 call sites plus the definition, across the 19 files named; the `defectRepo` users, `prtemplate.go:33`, `prrevision.go:593/615`, `braintown_consumer.go:182/534` and `autofix.go:142` all check out. The new identifiers are the next free values: D-113 (last used D-112), BR-70 (last BR-69), TC-954 (last TC-953) and schema 25 (last is 24). The TC arithmetic is right: 6+7+5+5+4 = 27, plus 8 live steps = 35, which makes TC-954 … TC-988. §4.1's grammar, §4.8's status table and §11 are solid.

### The holder table misstates today's types and conflicts with PR 1's exit condition - Severity: Blocker
- Affected scope: §4.2 holder table; §6 PR 1 exit condition
- Finding: Most holders the table lists as `*ghClient` are interfaces today:
  - `prFlow.gh` is `prSource` (`prflow.go:427`);
  - `prReviewer.gh` is `prPoster` (`prreview.go:274`);
  - `notifier.gh` is `authorSource`;
  - `server.codeSrc` is `codeSource`;
  - `server.branches` is `branchChecker`.

  Tests inject fakes into these fields: `mergefinish_test.go:248` (`gh: fakePRSource{…}`), `reviewseverity_test.go:68` (`gh: &fakePoster{}`) and `notify_test.go:39` (`gh: fakeAuthors{…}`). The table says the fields become `*forges`, a struct with concrete `*ghClient`/`*glClient` fields. A fake cannot be put into that, so every one of those tests must be rewritten. That contradicts PR 1's exit rule: "no existing test changed except for renames".

  There are two further errors in the table:
  - `prFlow.rv` is labelled "reviewer, `prreview.go:258-319`". It is actually `revisionReader`, the D-112 revision reads (`main.go:408`, "D-112: the revision loop's review reads"). The design keeps the revision loop on GitHub only, and those reads need `reviewComments`, which §4.2 keeps off `forgeReader`.
  - Several holders are missing: `prReviewer.rd` (`prReader`, `main.go:513`), `prReviewer.src` and `prFlow.src` (`main.go:535,539`), and `autoFixLoop(ctx, store, srv.codeSrc)` (`main.go:507`).
- Recommendation: Rewrite the table from the actual field declarations. Choose one of two models:
  - each interface field stays and is filled by a per-repo adapter that `forges` returns, so the fakes still fit; or
  - every listed fake test is allowed to change, and the exit condition says so.

  Leave `prFlow.rv` on `*ghClient`, and add rows for `rd`, `src` and `autoFixLoop`.

### `forgeWriter` lacks methods the fix and catalog paths call - Severity: Blocker
- Affected scope: §4.5 `forgeWriter` and the `catalogWriter` subset
- Finding: The fix path calls three things the interface does not offer:
  - `p.gh.treeEntry(...)` inside `checkFix` (`autofixpr.go:278-280`);
  - `p.gh.commit(...)` (`:357`, `:444`);
  - `checkReviewFix(ctx, p.gh, …)` (`autofixpr.go:346`), which needs `reviewReads`: `pullRequest`, `pullFiles`, `repoDefault`, `branchProtected` (`reviewdefect.go:253-258`).

  The catalog path calls `w.treeEntry` (`automationplanner.go:567`, the `catalog-file-exists` check) and `w.commit` (`:584`). Neither is in the subset §4.5 names. As specified, neither path can be ported, and nothing says how GitLab answers `treeEntry` (whether a file exists and its mode).
- Recommendation: Add `treeEntry` to `forgeWriter`, or a forge-neutral `fileEntry` with its GitLab mapping (`GET /repository/files/:path` and its 404 case). Add the `reviewReads` methods too, or say that `checkReviewFix` gets a reader. State whether `commit` is fully absorbed into `commitFiles`.

### The precondition and token-kind change misses its real callers - Severity: Major
- Affected scope: §4.4 "Pre-conditions"
- Finding: The design lists four callers: `autofix.go`, `autofix_view.go:866`, `retarget.go:183` and `handlers_autofix.go`. In the code:
  - `handlers_autofix.go` does not call `autoFixPreconditions`.
  - The callers it misses are `fixEligible` (`autofixpr.go:81,102`, called at `:175,584` through `defectFixer.tokenKind`), `validateAutoFix(a, tokenKind)` (`autofix.go:54`, called at `handlers_autofix.go:141`) and `SetAutoFix(…, tokenKind)` in the store.
  - The precondition at `autofix.go:152` requires `CIConfirmed` unconditionally. The design says a GitLab-only product needs `CIConfirmedGitLab` but never says `CIConfirmed` becomes conditional, or in which function each statement is checked.
  - The refusal text "Each target repository must be owner/repo" (`:150`) also needs new wording, which is not given.
- Recommendation: List every function that takes `tokenKind` and its new signature. Give the exact switch for which statement each forge set needs. Give the new text for the target-repo refusal.

### The project-id check has no data path - Severity: Major
- Affected scope: §4.3 `pullRequest`, "Project check"; the Brain Town edge
- Finding: `pullRequest` must compare `project_id` with "the frame's project id". But `forgeReader.pullRequest(ctx, owner, repo, n)` has no parameter for it. `PREvent` (`braintown_consumer.go:95`) has no `ProjectID` field, and none is listed under the `braintown_consumer.go` change. Many callers have no frame at all: `fixprpoll`, `bundles`, `api_tasks`, `reviewdefect` and `notify`. Two engineers would plumb this differently, or one would skip it outside the event path.
- Recommendation: Add `PREvent.ProjectID`. Say where the id is held for frame-less callers (resolved once from `GET /projects/:path` and cached per entry, or not checked), and how it reaches `glClient.pullRequest`.

### The unit poll needs data the watch does not store - Severity: Major
- Affected scope: §4.8 "The poll" step 1; the holder-table row for the unit poller
- Finding: The query filters on `ref=<source_branch>`, but `UnitWatch` (`unitchecks.go:69-91`) has no branch field, and schema 25 adds only `headSha`. The design does not say whether the branch is stored or re-read from the MR. Separately, `fixPRPoller.gh` becomes `forgeReader`, but the GitHub unit poll uses `workflowRuns`, `checkRuns` and `checkAnnotations`. Those are not in the `forgeReader` list, and no GitLab pipeline method is in it either.
- Recommendation: Either add `UnitWatch.sourceBranch` to schema 25, or state "re-read the MR on each poll". Say how `gitlabunit.go` reaches the GitLab client and the GitHub poll reaches `*ghClient`, for example a typed accessor on `forges` rather than `reader`.

### The CI include globs have no defined evaluation time - Severity: Major
- Affected scope: §4.5 CI guard table, first row
- Finding: The design adds "every `include: local:` path in the base branch's `.gitlab-ci.yml`" to the built-in forbidden globs. It also says `validateAutoFix` refuses `AllowedGlobs` entries that match them. But `builtinForbiddenGlobs` is a static slice (`autofixglob.go:9-13`), and `validateAutoFix` runs at form save with no forge read. The design never says when the base branch is read (on save, on each write, or both), or what happens when it is unreadable at save time.
- Recommendation: Split the rule into two parts:
  - static globs, enforced at save;
  - include paths, read by `ciFiles` and enforced in the write path at commit time, with the refusal reason it returns.

### The change list is incomplete for schema, store, events and docs - Severity: Major
- Affected scope: §7 change list
- Finding: Several files the work needs are missing:
  - **Store:** the store methods live in `store_arcade_pullrequests.go` and `store_arcade_unitwatch.go`, not `store_arcade.go`.
  - **Schema:** the last schema change (`477b935`) also touched `artifacts/v1/gaos-arcadedb-model.html` (the schema source of truth, per `schema/RECONCILIATION.md`) and `dashboard/schema_test.go`. Neither is listed for schema 25.
  - **Data-model page:** "the data-model document" for the new event is `pustaka/docs/architecture/graph.html`, which is not named.
  - **Event name:** the event is named `pr.reclassified`, but the closed catalog uses PascalCase `EventType` constants (`PullRequestOpened`, `events.go:130`). The Go identifier and the wire string are both open.
  - **New docs page:** `gitlab.html` needs its table-of-contents entry (`pustaka/docs/assets/toc/integrations.js`).
  - **Templates:** they are left to a `grep` in PR 4 instead of being named.
- Recommendation: Name each of these files, and fix the event as `PullRequestReclassified` (or another constant name) with its payload fields.

### §10 step 3 belongs to no phase, and step 5 expects cards that are not yet on - Severity: Major
- Affected scope: §6 exit conditions; §10 steps 3 and 5
- Finding: Step 3 is the A3/A5 check. It decides whether `pr.merged` fires at all, which R5 depends on. No exit condition includes it (PR 2 has 1–2 and 5, PR 3 has 6, PR 4 has 4 and 7, PR 5 has 8), yet it has a TC. Step 5 runs after PR 2 and expects "the triage and e2e cards", but §6 switches on a-5/a-6 only after PR 3.
- Recommendation: Put step 3 in PR 2's exit condition. Drop "e2e cards" from step 5, or move that expectation to step 6.

### Several specified behaviours have no test - Severity: Major
- Affected scope: §6 exit column, compared with §4.3–§4.8
- Finding: These behaviours are specified but no named test checks them:
  - `postReview` mapping `REQUEST_CHANGES` to a `discussions` thread;
  - the start-up refusal below 15.7;
  - `changes_count: "1000+"` returning `errTooManyFiles`;
  - the `pr.reviewed` refusal `gitlab-unsupported`;
  - `parsePRURL`/`prWebURL` for GitLab;
  - `AutomationDirs` validation (no `..`, 64 characters, only for an `AutomationRepos` entry);
  - the `CIConfirmedGitLab` requirement;
  - the GitLab `createPR` (`Draft:` prefix, `remove_source_branch`) and the `deleteRef` prefix guard;
  - the race in which a 400 is followed by an existing branch;
  - `ciSecretsRiskSkipCI` returning no risk for `gitlab-ci`;
  - `SourceName()` no longer falling back to GitHub;
  - `system_output` passing through egress.

  `TestKeysRoundTripNestedRepo` is named in §6 but not described in §4.
- Recommendation: Add a named test, with its asserted outcome, for each item. Extend the TC table to match.

### The GitLab precondition and frame reasons lack exact strings - Severity: Nit
- Affected scope: §4.3 and §4.4
- Finding: Two strings are missing. The design gives one new refusal message, but not the GitLab equivalent of the CI-statement refusal at `autofix.go:153`. It also does not say whether the skip reasons `gitlab-frame-incomplete`, `not-owned` and `repo-refused` are new constants or reuse existing ones.
- Recommendation: Give the text and the constant names.

Counts: B=2 M=7 N=1

