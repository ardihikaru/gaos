# faster-deploy: review round 1 (2026-12-22)

Four lenses read the first draft of `docs/designs/faster-deploy.md`. They ran as general agents given the lens
definitions, from a session of another project, so the canary probe and its positive control were not run: isolation
here was by instruction only. The security lens was not run: nothing in its trigger list is touched.

# Comprehension

**What this proposes**

1. **Test gate.** `run_go` becomes `run_mod`, which keeps Go's build cache in a named Docker volume. The dashboard tests are compiled once and dealt to up to four processes. The gate fails if a process fails or a listed test never starts. Pustaka keeps its own gate. Stage timings are printed.
2. **Image builds.** Both Go Dockerfiles get a BuildKit cache mount and a per-Dockerfile ignore file.
3. **Boot.** `ApplySchema` reads the database catalog once and skips `CREATE` statements whose object already exists. About 18 of 574 are still sent. If the catalog cannot be read, every statement is sent.

**How the existing system works, per this document**

One script checks invariants, tests, builds, recreates the stack and probes it. Without a local Go toolchain, tests run in a throwaway container with an empty cache. The dashboard sends all 574 statements at each boot and listens only afterwards, so boot is downtime. Repeated `CREATE`s are no-ops or answer "already exists", which is ignored.

I could paraphrase every section. The cited code lines I checked match, to within a line. The 17 `ALTER PROPERTY` statements, the one `BY ITEM` index and the test and case arithmetic also hold. I did not verify the timings or the 574 total.

### Parallel shards share one database when the ArcadeDB tests are enabled - Severity: Major
- Affected scope: §3.1, "The tests already hold no state outside their process except temporary directories"
- Finding: This is false when `GAOS_ARCADE_TEST_URL` is set. `arcadeTestTarget` (`dashboard/store_conformance_test.go:1734`) then points tests at one database, `gaos_conformance` by default. With native Go the variable is inherited, so up to four processes would apply the schema and write there concurrently. The read-only-mount measurement does not cover this.
- Recommendation: State the exception and choose a behaviour: one shard when the variable is set, a database per shard, or unset it in the gate.

### `GAOS_TEST_SHARDS` is not said to reach the container - Severity: Major
- Affected scope: §3.1 step 4; §5, second risk
- Finding: The production host has no Go, so the runner executes under `docker run`. Today that call passes only `GOCACHE` and `GOFLAGS` (`deploy/rebuild-restart.sh:435-442`). Unless the variable is forwarded, the documented mitigation silently does nothing on the host it is for. The design also does not say whether `GOFLAGS` is kept.
- Recommendation: List the variables `run_mod` forwards, including `GAOS_TEST_SHARDS`, and cover this in TC-1250.

### "All 1053 tests ran and passed" does not mention skips - Severity: Major
- Affected scope: §1 measurements; §3.3 last bullet; §6
- Finding: Tests that call `arcadeTestTarget` skip when `GAOS_ARCADE_TEST_URL` is unset, and the container gate does not pass it. `TestTheStoreRecordsWhatTheSchemaApplyDid`, cited as holding unchanged, is one of them. The gate therefore does not exercise the new boot path against a real database, and the reader is not told.
- Recommendation: Give passed and skipped counts, say the cited test needs the scratch database, and add running that suite to the manual pre-release check.

### The catalog row shape is not specified - Severity: Major
- Affected scope: §3.3; TC-1247, TC-1248
- Finding: The skip depends on the fields `schema:types` returns, but no field names or sample row are given. Two engineers could write different fakes. If the fake is wrong, the tests pass while production matches nothing and sends everything. The design logs only a failed query, not an unrecognised shape. The manual check compares final schemas, so it would not notice either.
- Recommendation: Include a captured row (type, property, index with `@out`/`@in`), log the number of statements skipped, and have the manual check assert that about 18 were sent on the second boot.

### The estimates have no arithmetic - Severity: Nit
- Affected scope: §2 Goals; §1
- Finding: Neither the 65 to 80 s nor the 20 s estimate is derived. It is unclear whether 20 s includes the 10 s ai-manager timeout. The 0.08 s catalog read was measured on a scratch database, while production reaches its database over WireGuard, which the document never says.
- Recommendation: Show the sum per stage, name the remote database as the reason statements are slow, and say that the first v0.104.0 deploy starts with cold caches.

### Where the compiled test binary goes is not stated - Severity: Nit
- Affected scope: §3.1 step 3
- Finding: By default `go test -c` writes into the module directory. In the container that is a bind mount, so a root-owned file could remain in the worktree.
- Recommendation: Specify a temporary directory, removed on exit.

### A test that starts is not a test that finished - Severity: Nit
- Affected scope: §3.1 step 5
- Finding: `go test` passes `-test.paniconexit0`; a directly run binary does not get it. A shard whose last test calls `os.Exit(0)` would pass.
- Recommendation: Pass that flag, or compare finished tests rather than started ones.

### Project terms are used without definition or link - Severity: Nit
- Affected scope: §1, §2
- Finding: "ai-manager", "the gateway", "in-memory projection", D-134 and D-142 are unexplained. The non-goal about mounts following "the tag's worktree path" assumes the reader knows `--tag` builds from a detached worktree.
- Recommendation: Add a short gloss for each, and link the decision log.

Counts: B=0 M=4 N=4

# Zoom-out

# Review: docs/designs/faster-deploy.md (zoom-out lens)

The problem is real and measured, and the stage sums hold: 128+30+3+75 = 236 s, or about 4 minutes. Re-deriving from the SQL gives 574 statements. The split of 240 successes and 334 "already exists", and the 18 that remain, also check out. The persistent `GOCACHE` volume and the build-cache mounts are small and right. I found no existing catalog reader or test sharder to reuse. The concerns are the schema alternative that was dismissed and the size of the test runner.

### The script alternative is rejected for a reason the repository can remove - Severity: Major
- Affected scope: §4 "Sending all statements as one script"; §3.3
- Simplicity rationale: The design rejects a script because "the first 'already exists' aborts it".
  - Exactly 334 of the 390 `CREATE PROPERTY` statements lack `IF NOT EXISTS`, the same number as the "already exists" answers in §1.
  - The other 56 carry the clause (for example `dashboard/schema/26-merge-confirm.sql:9-16`), and every other `CREATE` carries it too. The aborts therefore appear to come from the DDL text, not from the server.
  - `schema_embed.go:28-29` and `deploy/schema/apply.sh:19` both say every statement already has the clause. `TestEverySchemaDeclarationIsIdempotent` (`dashboard/schema_test.go:231`) checks only type declarations, so it misses the gap.
  - With the clause added, one script per file might replace the DDL matcher, the index-shape comparison, the fallback path and most of the new tests.
- Recommendation: Measure this on the scratch 26.7.2: add the clause to the 334 statements, then send each file as one script.
  - It is unproven. `Arcade.statement` sends only `language: "sql"` today (`dashboard/arcade.go:291`), and DDL behaviour and error detail inside a script need checking.
  - `present` would become 0, so the assertion at `dashboard/store_conformance_test.go:1625` would have to change.
  - If it works, prefer it. If it fails, record the measured reason in §4 and keep the catalog skip.

### The sharded runner is a second test harness with no stated payoff - Severity: Major
- Affected scope: §3.1, `deploy/go-test-sharded.sh`; TC-1251, TC-1252
- Simplicity rationale: On the workstation, the cache alone takes the gate from 64 s to 33 s. Sharding takes it from 33 s to about 18 s (5 vet + 2 compile + 11 run), a further 15 s.
  - That gain costs a new script that reimplements vet, listing, dealing, timeouts, output filtering and a completeness check, plus a stub-`go` harness.
  - Most of that code guards against a failure the script itself introduces: a test silently not run.
  - The test gate is not downtime. §1 places the downtime in the boot.
- Recommendation: Ship the cache volume with plain `go test -count=1 ./...`, measure on the production host, and add sharding only if the remainder justifies it.
  - If it stays now, make completeness structural. Shards 1 to N-1 use `-test.run`, and the last uses `-test.skip` with the union of those patterns. An unlisted test then still runs, and the started-versus-listed comparison can go.

### The 65 to 80 s target cannot be derived - Severity: Major
- Affected scope: §2 Goals
- Simplicity rationale: The target is "scaled from the figures above", but no factor or per-stage figure is given. The 128 s row also combines the invariant check, the dashboard gate and both Pustaka checks, so it cannot be scaled from the dashboard-only measurement. A reader cannot tell what each of the three parts buys, or when one could be dropped.
- Recommendation: Add an "after" column to the §1 table with the scaling factor, and give the gate's figure with and without sharding. For the boot, say whether 20 s includes the failing ai-manager check: 75 − 58 leaves 17 s before any schema work.

### The ignore files do not serve the production deploy - Severity: Nit
- Affected scope: §3.2, change 4, TC-1250
- Simplicity rationale: The 19 MB binary is git-ignored (`/dashboard/dashboard`), and `--tag` builds from a detached worktree, so it is never in that context. Leaving out tests helps only when nothing but tests changed, and the cache mount already makes that rebuild cheap.
- Recommendation: Drop both files and their assertion, or state the measured seconds they save.

### The multi-package fallback is speculative - Severity: Nit
- Affected scope: §3.1, runner step 1
- Simplicity rationale: All 301 Go files in `dashboard/` sit in one directory. The fallback is a second execution mode that no listed test case covers.
- Recommendation: If the runner stays, fail with a clear message when there is more than one package.

### The `t.Parallel()` alternative is overstated - Severity: Nit
- Affected scope: §4; §1 "one after another"
- Simplicity rationale: `dashboard/board_page_test.go` already has 18 `t.Parallel()` calls, so the tests are not strictly serial. Marking only the slowest eligible tests was not considered; the option was priced as touching all 1053.
- Recommendation: List the slowest tests from `go test -json`, then either mark those that touch no shared state or say why that is not enough.

### The `apply.sh` non-goal rests on a wrong statement - Severity: Nit
- Affected scope: §2, last non-goal
- Simplicity rationale: The design says the script "targets a local scratch database". Its usage lists `dev` and `prod` targets too (`deploy/schema/apply.sh:13-15`).
- Recommendation: Say that scratch is the default and that the deploy path never calls the script.

**Solid:** rejecting a stored schema version, rejecting a registry, keeping the gate unconditional, and `-count=1` beside a persistent cache. The test-count arithmetic (1243, 1056, 1081) follows from the case list. Dropping sharding would remove TC-1251 and TC-1252.

Counts: B=0 M=3 N=4

# Critic

## Critic review: `docs/designs/faster-deploy.md`

The measured causes point at the right code, and the 58 s schema apply is the right target. The weak part is §3.3's claim that a skipped statement "can change nothing". It holds for today's DDL, not as a general rule.

### A catalog read once goes stale after a DROP - Severity: Major
- Affected scope: §3.3, lines 87-95 and 102
- Finding and rationale: "Anything else" is always sent, but later skips still use the catalog read before it ran. Take a future file with `DROP INDEX …; CREATE INDEX …` or `DROP PROPERTY T.p; CREATE PROPERTY T.p …`. The DROP is sent and the CREATE is skipped as "exists", so the dashboard serves without the object. The current code sends both. No DROP exists in `dashboard/schema/` today, but it is the natural way to change an index or property, and no test covers it.
- Recommendation: After sending any statement that is neither a recognised CREATE nor `ALTER PROPERTY`, re-read the catalog or stop skipping. Add this to TC-1247 or TC-1248.

### "A changed index was never applied by a CREATE" is unproven - Severity: Major
- Affected scope: §3.3, lines 94 and 97-99
- Finding and rationale: The measurement in §1 re-applied an identical schema, so it says nothing about changed declarations. The skip key also ignores `UNIQUE`, `NOTUNIQUE` and `FULL_TEXT`. My recollection, not verified here, is that ArcadeDB's index builder can drop and recreate an index under `IF NOT EXISTS` when uniqueness differs. If so, the skip silently loses a uniqueness change the current boot applies.
- Recommendation: Test NOTUNIQUE to UNIQUE, and a changed property and type, on scratch 26.7.2, and record the results. Either way, compare uniqueness and index type before skipping, and send on a mismatch.

### The documented shard override does not reach the container - Severity: Major
- Affected scope: §3.1, lines 52-55 and 69; §5, line 124
- Finding and rationale: `GAOS_TEST_SHARDS=1` is the stated mitigation for load on the serving host. That host has no Go, so the gate runs through `docker run`, which today passes only `GOCACHE` and `GOFLAGS` (`deploy/rebuild-restart.sh:437-440`). The design never says `run_mod` forwards the variable. Built as written, the override does nothing where it is needed.
- Recommendation: Specify `-e GAOS_TEST_SHARDS` in `run_mod`, and assert it in TC-1250.

### The boot saving is unproven for the production database user - Severity: Major
- Affected scope: §2, line 35; §3.3, line 105; §6, lines 142-143
- Finding and rationale: Production uses a least-privilege user (`dashboard/schema_embed.go:96-101`). The design admits such a user may be unable to read `schema:types`, and then sends all 574 statements. The catalog was measured only on a scratch server, and the manual check is scratch-only too. If the read is refused, the release ships with its main benefit absent and one log line to show for it.
- Recommendation: Before approval, run the read-only query as a user with production's rights, over the same network path. Record the result, and state the expected accepted count as a post-deploy check.

### Shards can share a database when Go is native - Severity: Major
- Affected scope: §3.1, lines 74-75
- Finding and rationale: "The tests already hold no state outside their process" is false when `GAOS_ARCADE_TEST_URL` is set. The conformance tests then use one shared database (`dashboard/store_conformance_test.go:1734-1757`), and `arcadeOnce` guards the schema apply only within a process. Native mode inherits the variable, so four processes could apply DDL to one fresh database at once. A read-only source mount does not test this.
- Recommendation: Use one shard when the variable is set, or give each shard its own `GAOS_ARCADE_TEST_DB`. Correct the claim.

### The skip table does not match the real DDL syntax - Severity: Nit
- Affected scope: §3.3, lines 92-93
- Finding and rationale: The files write `CREATE VERTEX TYPE GaosVertex IF NOT EXISTS` (`dashboard/schema/01-supertypes.sql:15`), with the clause after the name. 56 property statements also carry `IF NOT EXISTS`, which the table omits. A literal parser would safely send these but miss the target of 18.
- Recommendation: Correct both forms, and have TC-1247 assert the exact remaining statements from the embedded DDL.

### The BuildKit claim is too absolute - Severity: Nit
- Affected scope: §3.2, line 80
- Finding and rationale: No evidence supports "the only builder Compose v2 uses". As I recall, `DOCKER_BUILDKIT=0` selects the classic builder, where `--mount` fails.
- Recommendation: State BuildKit as a requirement and note that the build fails before anything is replaced.

### "One after another" is not exact - Severity: Nit
- Affected scope: §1, line 16; §4, line 115
- Finding and rationale: `dashboard/*_test.go` already contains 19 `t.Parallel()` matches, some inside string fixtures. Real calls include `board_page_test.go:97`.
- Recommendation: Say "almost all sequentially".

### Measurements have no anchor - Severity: Nit
- Affected scope: §1, lines 14-31
- Finding and rationale: `docs/designs/README.md` rule 2 requires an anchor or an assumption label. The timings have neither, and no commands are given.
- Recommendation: Add the commands used.

**Solid:** The 574 statements, 17 `ALTER PROPERTY` and one `BY ITEM` index match the repository. The test-count and case-count arithmetic is consistent, D-144 is the next free decision, and I found no contradiction with a business rule.

Counts: B=0 M=5 N=4

# Readiness

The design is close: the gate steps, skip table, fallback and count arithmetic are mostly precise. Two gaps could change behaviour (the catalog's JSON shape and a shared test database), and there are no phases.

### The work is not phased - Severity: Major
- Affected scope: §7
- Finding: §7 is a flat list of ten files, with no order, dependencies or exit conditions. Some items depend on each other. The new `check-stacks.sh` cases need items 1–4. `check-workspace.sh:119` pins the Go test count, so it fails between adding `schema_skip_test.go` and updating the register.
- Recommendation: Split it into phases, for example gate and builds, then boot, then registers and release. Give each an exit command and expected result, such as `./deploy/check-stacks.sh` and `./deploy/check-workspace.sh` exiting 0.

### The catalog's response shape is not stated - Severity: Major
- Affected scope: §3.3; TC-1247 to TC-1249
- Finding: The skip rules depend on the rows from `select from schema:types`, but no field name is given for the type, its properties, its indexes or the index's property list. No other file in the repository mentions `schema:types`. §3.3 also says the `BY ITEM` index's "catalog form differs", without showing how. The Go tests use a fake server, so a wrong guess passes them. In production nothing matches and all 574 statements are sent, with no error.
- Recommendation: Paste one trimmed measured row with a property, a plain index, an `@out`/`@in` index and the `BY ITEM` index. Name the fields read and use that row as the test fixture.

### Shards can share one test database - Severity: Major
- Affected scope: §3.1, "The tests already hold no state outside their process except temporary directories"
- Finding: This is false when `GAOS_ARCADE_TEST_URL` is set, as `README.md:136` suggests for the ArcadeDB half. Those tests write to one shared database (`dashboard/store_conformance_test.go:1733-1757`). `run_go` passes the environment through when Go is native, so up to four processes would apply the schema and write there concurrently. The read-only-source measurement does not cover this.
- Recommendation: Choose one behaviour: unset the variable in the runner, or force one shard when it is set. Correct the sentence and add the choice to TC-1251 or TC-1252.

### The main goal has no acceptance check - Severity: Major
- Affected scope: §2 Goals; §3.1 stage timings; §6
- Finding: The goals are a warm deploy of 65–80 s and a boot of about 20 s, both labelled estimates. No step measures either, and no result counts as failure. The stage timings have no test or expected output. The number of statements skipped at boot is not checked against the expected 18 or so sent.
- Recommendation: Add a post-release check: deploy twice, record the printed stage seconds, and state the expected range and sent-statement count. Specify the timing line's format and assert it in `check-stacks.sh`.

### Decision-count updates are missing - Severity: Major
- Affected scope: §7 items 8 and 9
- Finding: Item 8 covers "the six cases and the counts" and item 9 only "D-144". The decision total is also spelled out in `decision-log.html:18`, `toc/product.js:129` and `check-workspace.sh:135`. All say "one hundred and forty-two", although D-143 is already in the log. The implementer cannot tell whether the new total is 143 or 144, and the check passes if nobody updates it.
- Recommendation: State the new total, explain the existing offset, and list all three places.

### The boot line's new wording is not given - Severity: Nit
- Affected scope: §7 item 5; §3.3 last bullet
- Finding: The plan changes "the wording of the boot line" without giving it. `main.go:253` prints "accepted" and "already declared"; skipped statements now count in the second figure without being sent.
- Recommendation: Quote the exact new line and say whether it shows the number sent.

### Type syntax differs from the schema files - Severity: Nit
- Affected scope: §3.3 table, row 1
- Finding: The table shows `CREATE … TYPE [IF NOT EXISTS] T`. The files write `CREATE VERTEX TYPE Tenant IF NOT EXISTS EXTENDS GaosVertex`. A strict matcher built from the table would skip none of the 80 type statements.
- Recommendation: Write `T [IF NOT EXISTS] [EXTENDS S]`.

### Test binary location is open - Severity: Nit
- Affected scope: §3.1 step 3
- Finding: `go test -c` writes `dashboard.test` into the module directory by default. That is a bind mount of the repository, and `.gitignore` does not cover the file. In a container it would be root-owned.
- Recommendation: Specify `-o` into a `mktemp -d` directory, removed by a trap.

### Ignore-file patterns are not literal - Severity: Nit
- Affected scope: §3.2
- Finding: "A locally built binary" is singular, but `.gitignore` names two for pustaka: `pustaka` and `halaman`.
- Recommendation: Give the literal contents of both files.

### A existing register entry becomes false - Severity: Nit
- Affected scope: §7 item 8
- Finding: TC-147's text (`qa-test-plan.html:1546`) says the container "keeps `GOCACHE` inside itself". The named volume makes that untrue, and item 8 mentions only new cases and counts.
- Recommendation: Add the TC-147 rewrite, and check TC-026's `go test ./...` wording.

Solid: TC-1247 to TC-1252 and D-144 are the next free identifiers, and the 1243, 1056 and 1081 totals are correct. The 574 statements and 17 `ALTER PROPERTY` match the schema files. The cited line anchors I opened resolve, and every file listed as modified outside `.claude/` exists. I did not open `.claude/rules/qa-test-plan.md`, which is off limits.

Counts: B=0 M=5 N=5

# Triage

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| The script alternative is rejected for a reason the repository can remove | Major | PROPOSE FIX | measured, and it works: §3.3 is now one script per file |
| Catalog row shape; catalog stale after a DROP; changed index unproven; skip table syntax; boot saving unproven | Major, Nit | PROPOSE FIX | the catalog read is gone; the production user was checked and may run scripts |
| Shards share one test database | Major | PROPOSE FIX | one shard when `GAOS_ARCADE_TEST_URL` is set |
| `GAOS_TEST_SHARDS` does not reach the container | Major | PROPOSE FIX | passed on, and held by TC-1250 |
| Skips are not mentioned | Major | PROPOSE FIX | 31 skips stated; the runner prints the number |
| The estimates have no arithmetic; no acceptance check | Major, Nit | PROPOSE FIX | per-stage table; the first two deploys are compared with it |
| Decision counts | Major | PROPOSE FIX | 143, in all places: D-078 was never used, so the old 142 was right |
| The work is not phased | Major | DECLINE | one small change, released as one tag |
| The sharded runner has no stated payoff | Major | DECLINE | about 20 s of every deploy, stated in §2; the operator asked for the fastest deploy and approved it. It was reduced: no multi-package mode |
| Ignore files; multi-package fallback; apply.sh; BuildKit; test binary location; paniconexit0; "one after another"; TC-147 | Nit | PROPOSE FIX | dropped or corrected |
| `t.Parallel()` alternative | Nit | PROPOSE FIX | wording |
| Project terms; measurement commands | Nit | DECLINE | the decision numbers point to the log |
