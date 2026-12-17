# card-repository — round 1, consolidated

Five zero-context reviewers read `docs/designs/card-repository.md` (round 1 draft) with only the document path
and the rubric paths: comprehension, zoom-out, critic, readiness and security.

- **Canaries.** One `EGM-MARKER-…` line was planted in each of the seven standing files (`.claude/CLAUDE.md`,
  `AGENTS.md`, `GEMINI.md`, and `.claude/rules/` `rule-index.md`, `qa-test-plan.md`, `agent-workspace.md`,
  `frontend.md`) before the run and restored with `git checkout` after it. No canary value appears in any
  report, and the value pattern of `deploy/check-workspace.sh` finds none in the tree.
- **Probe.** **The positive-control probe was not run this round**, so isolation is shown only by the absence of
  a canary value in the five reports. The security reviewer reported that one repository-wide search returned two
  lines from a `.claude/rules/` file, which it did not use; the other four did not report it.
- **Counts per lens.** comprehension B=0 M=9 N=10; zoom-out B=0 M=5 N=6; critic B=1 M=11 N=7; readiness B=2 M=8
  N=6; security Critical=0 High=1 Medium=2 Low=6.

Findings raised by several lenses are listed once. Severities are the reviewers', unchanged.

## Triage

| # | Finding | Lens (severity) | Disposition | Where the design changed |
|---|---|---|---|---|
| 1 | The derivation names the **subject's** repository, not where the change lands: planner, E2E-build and bundle planner cards work in the automation repository | critic (Blocker) | PROPOSE FIX | §0 terms; §2.1 table is per job; `CardRepo.About`; automation cards name `AutomationRepos[0]` |
| 2 | `CardRef` is already declared (`conversation.go:33`); the new struct had no JSON tags | readiness (Blocker), comprehension, critic (Nit) | PROPOSE FIX | renamed `CardRepoTask`, tagged (§2.2) |
| 3 | The filter and the table name the wrong template, and omit `parseBoardQuery`, `Filtered`, `ResetGet`, `live.js` `BOARD_KEYS`, `board-bar`, `board-col`, `colspan` | readiness (Blocker), zoom-out, comprehension, critic (Major) | PROPOSE FIX | §2.0 rows 3, 4, 12, 14 |
| 4 | Key forms missing (`staging-create/`, `qa-merged/`, a bundle-source planner); a new string cutter instead of the existing parsers; the prefix rule misreads owners named `bundle`/`automation` | zoom-out, readiness, critic (Major) | PROPOSE FIX | §2.1: full-structure rows, fall-through, reuse of `prKeyParts` and friends; TC-1185 rewritten |
| 5 | `cardRev` not extended: a live refresh would not re-send a changed column | readiness, critic (Major) | PROPOSE FIX | §2.0 row 3; TC-1192 |
| 6 | How `matches`, `decorateCardsLocked`, `BoardCard` and the unpaged `Board()` get the index is undecided; spelling of a repository name | readiness, comprehension, critic (Major) | PROPOSE FIX | §2.0 rows 2, 3; §2.1 spelling rule; §2.4 |
| 7 | The check's result semantics: response on a recorded refusal, the write probe after a failed read, a write timeout, `Note`, the replay and product steps | comprehension, readiness, critic, zoom-out, security SEC-5 (Major/Low) | PROPOSE FIX | §2.3 steps 1-11; `Write` has four values |
| 8 | A rate-limited 403 would be recorded as "Cannot read" | critic (Major), security SEC-4 (Low) | PROPOSE FIX | `ghError.Limited` (§2.0 row 10), §2.3 step 9 → 424, nothing recorded; TC-1194 |
| 9 | "Check again" cannot see a GitLab project replaced under the same path | zoom-out (Major), security SEC-2 (Medium) | PROPOSE FIX | §2.3 step 9: pin comparison recorded as unreadable; a check never writes a pin; TC-1197 |
| 10 | The first check of an already-linked repository emits no event; a privileged action can leave no audit event (BR-02) | critic (Major), security SEC-3 (Medium) | PROPOSE FIX | §2.3: every recorded check emits `RecordUpdated`, `, changed` marks a difference |
| 11 | Link then check is two mutations with an undefined `Result` and failure mode | comprehension, readiness, critic, zoom-out (Major/Nit) | PROPOSE FIX | `SetRepoLinked` takes the initial check: one mutation (§2.3) |
| 12 | `SetRepoCheck` must always return the master, or a repeat check is lost on restart | comprehension (Major), readiness, critic (Nit) | PROPOSE FIX | §2.3 `Result{Master: &clone}`; TC-1198 |
| 13 | `repoChecks` is struct-valued: the `repoKinds` pattern does not fit; no Arcade round-trip test | comprehension, critic (Major) | PROPOSE FIX | §2.0 row 8 follows `unitChecks`; TC-1198 |
| 14 | `RepoCheckView`, the chip mapping, `More` for two lists, the stale chip | readiness, comprehension (Major/Nit) | PROPOSE FIX | §2.5 table; `MoreRepos`/`MoreTasks` |
| 15 | Related lists for bundle cards undefined; `cardIndex` has no `byBundle` | comprehension, critic (Major) | PROPOSE FIX | §2.2 |
| 16 | Count files missing (`toc/product.js`), exact strings not stated, no phases, no commands, no register polarity | readiness, critic (Major/Nit) | PROPOSE FIX | §2.0 rows 25, 27; §2.8 phases; §3 polarity and section ids |
| 17 | The design names a live operator product, its id and its private repositories (D-085) | security SEC-1 (High) | PROPOSE FIX | every name replaced by an invented product (*Route Planner*) |
| 18 | Untrusted names: `parseRepo`/bidi/clip must apply to every row; related repositories bound to this product's rows; a defect of another product | security SEC-6 (Low), comprehension (Nit) | PROPOSE FIX | §2.1 rules; §2.2; TC-1181, TC-1187, TC-1190 |
| 19 | The popover link form (relative, encoded) and the ids sent | security SEC-7 (Low) | PROPOSE FIX | §2.6; `CardRepoTask.ID` |
| 20 | The shared 10-a-minute window lets one admin starve linking | security SEC-8 (Low) | DECLINE | a stated trade-off in §2.3 step 7 and §6; one number bounds the forge budget |
| 21 | Drop the related lists and the popover from v1 | zoom-out (Major) | DECLINE | the operator asked for related tasks and related repositories on 2026-12-18 (§4) |
| 22 | The title says "live" but the mechanism is manual; passive recording of existing forge reads was not considered | critic (Major) | PROPOSE FIX (retitle, record the alternative) + ESCALATE (building it) | title "re-checkable"; §4 lists passive recording as the deferred follow-up |
| 23 | Motion and UX-law detail below architecture altitude | zoom-out (Nit) | PROPOSE FIX | §2.6 shortened; the motion bar lives in `/review-animations` |
| 24 | The frontend hint and problem 4 are not solved by the change | zoom-out, comprehension (Nit) | PROPOSE FIX | the hint is dropped; problem 4 is an observation (§1) |
| 25 | "Amends: nothing" is not true (D-127 (2), (3)); BR-54 cited for something it does not say | zoom-out, critic (Nit) | PROPOSE FIX | header "Amends"; citation dropped |
| 26 | The cost under live refresh is not measured; the unpaged board carries no `repo` | critic (Nit) | PROPOSE FIX | a benchmark (§3); `Board()` decorated (§2.0 row 2) |
| 27 | Anchors drifted (`requestAdmin`, the whitelist, `actorAlias`, `cardFace`, the schema-less comment) | all five (Nit) | PROPOSE FIX | every anchor re-read in the round 2 draft |
| 28 | Minor: file column for tests; "three states" wording; `By` set by whom; `repoKindFor` signature; commit-form subject | readiness, comprehension (Nit) | PROPOSE FIX | §2.3, §2.5, §2.6, §2.1, §3 |
