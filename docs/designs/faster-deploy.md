# A faster production deploy

**Status:** Approved (the operator approved the plan on 2026-12-22; §3.3 was made simpler after review round 1)
**Decision:** D-144
**Release:** v0.104.0

## 1. Problem

`deploy/rebuild-restart.sh prod deploy --tag <ref>` is the only way GAOS reaches production. It checks the
invariants, runs the tests, builds three images, recreates the stack and probes it. On the original production
host (4 CPUs, 5 GB of memory, Docker, no Go toolchain) the v0.103.0 deploy of 2026-12-22 took about four minutes,
read back from the timestamps of the worktree, the images, the containers and the dashboard's log:

| Stage | Seconds | Cause |
|---|---|---|
| Invariant check and test gate | 128 | `run_go` starts a `--rm` container whose `GOCACHE` is inside it (`deploy/rebuild-restart.sh:435-442`), so every run compiles the standard library again; then 1053 tests run in one process, almost all of them sequentially |
| Image builds | 30 | `go build` runs with an empty cache whenever a source file changed (`deploy/Dockerfile.dashboard:16`, `deploy/Dockerfile.pustaka:10`) |
| `up -d` | 3 | |
| Dashboard boot, **site down** | 75 | `ApplySchema` sends 574 statements one at a time (`dashboard/schema_embed.go:65`): 58 s. A failing ai-manager boot check then took its 10 s limit, and the rest of the boot 7 s |

The dashboard listens only after the schema is applied, so the boot is downtime for every user on every deploy
and every restart. The Dockerfiles are already multi-stage; that is not the cause.

Measured on a workstation with the test container limited to 4 CPUs:

- Dashboard gate: 64 s with an empty cache, 33 s with a warm one, and with a warm one and four processes 2 s to
  compile plus 11 s to run. All 1053 tests ran and passed. Peak memory was at most 140 MB per process.
- `go vet .`: 5 s. Dashboard build: 22 s with an empty cache, 7 s with a warm one and a changed file.
- A scratch ArcadeDB 26.7.2 on the same machine, with the schema already in place: 574 single requests take 1.6 s.
  334 of them answer "already exists", because 334 `CREATE PROPERTY` statements carry no `IF NOT EXISTS`. With the
  clause added, the same DDL sent as one `sqlscript` per file takes 0.07 s in all, and on an empty database it
  leaves the same `schema:types` as the old path (80 types, 390 properties, 87 indexes).
- The production database user, which is not root, may run a `sqlscript` (checked with two `SELECT`s, 0.05 s).

## 2. Goals and non-goals

Goals, on that host. The estimates scale the workstation figures by the 1.7 its cold gate took longer:

| Stage | Today | Warm, estimated |
|---|---|---|
| Checks and tests | 128 s | 35 to 45 s (without the shards about 65 s) |
| Builds | 30 s | 15 to 20 s |
| `up -d` | 3 s | 3 s |
| Boot | 75 s | 10 s, or 20 s when the ai-manager check fails |

Every test and check that runs today still runs on every deploy. The first deploy of this release fills the caches
and is slower than the estimate. The printed stage times of the first two deploys are compared with this table.

Non-goals:

- The ai-manager boot check (D-134, D-142). It is slow only when the gateway is failing.
- The mounts that follow the tag's worktree path and so recreate every container on each deploy.
- Zero-downtime deploys. The dashboard holds one in-memory projection, so two cannot serve at once.
- Skipping the gate for a tree that already passed it. The gate always runs.
- `deploy/schema/apply.sh`: the deploy never calls it. It keeps sending single statements.

## 3. Design

### 3.1 The test gate

`deploy/rebuild-restart.sh`:

- `run_go <module> <go args>` becomes `run_mod <module> <command...>`, which runs any command in the module
  directory: natively when `go` is on `PATH`, otherwise in `GO_IMAGE`. In the container `GOCACHE` is the named
  volume `gaos-go-cache`, created by Docker on first use. Go's cache is keyed by content and safe for concurrent
  use, and Go trims entries it has not used for five days. Deleting the volume costs one slow deploy. `GOFLAGS`
  and `GAOS_TEST_SHARDS` are passed into the container.
- The dashboard gate runs `sh ../deploy/go-test-sharded.sh`. Pustaka stays `go test -count=1 ./...` and
  `go run . check ./docs` (about 1 s each when warm). `-count=1` keeps a cached result from standing in for a run,
  which the persistent cache would otherwise allow.
- The script prints the seconds spent on the tests, the build, the start and the wait for healthz, so a later
  slowdown is visible in the deploy output.

`deploy/go-test-sharded.sh` (new, POSIX `sh`, because the Go image is Alpine) runs in a module directory:

1. `go list ./...` must name exactly one package; otherwise the gate fails and says so, so a second package is never
   left out silently.
2. `go vet .`, because `go test -c` does not run the vet pass `go test` does.
3. `go test -c` once, into a temporary directory removed on exit, then `-test.list '.*'`, keeping names that start with `Test`, `Example` or `Fuzz`. An empty
   list fails.
4. Names are dealt round-robin to N processes, each run as `-test.run '^(A|B|...)$' -test.v -test.paniconexit0 -test.timeout 10m`
   from the module directory. N is `GAOS_TEST_SHARDS`, or the CPU count up to 4;
   it is 1 when `GAOS_ARCADE_TEST_URL` is set, because those tests share one database.
5. The gate fails if any process exits non-zero, printing its output without the lines of passing tests; and if
   the set of top-level tests that started differs from the list, naming each missing one.

Without that variable the tests hold no state outside their process except temporary directories: the measurement
above ran them with the source mounted read-only. The 31 tests that need a database skip, as they do in the gate
today; the conformance suite runs against a scratch database by hand before a release.

### 3.2 The image builds

Both Go builds get `RUN --mount=type=cache,target=/root/.cache/go-build`. The flags and the final image are
unchanged. The mount needs BuildKit, which `docker compose build` uses by default; without it the build fails before
anything is replaced.

### 3.3 The boot

- The 334 `CREATE PROPERTY` statements without `IF NOT EXISTS` in `dashboard/schema/*.sql` get the clause. The
  comments in those files, in `schema_embed.go` and in `apply.sh` already said that every statement has it.
- `ApplySchema` (`dashboard/schema_embed.go:48`) sends each file as one `sqlscript` request, in filename order: 31
  requests for 574 statements.
- If the server refuses a file, one log line says so and that file is sent statement by statement, as today. That
  names the failing statement, tolerates "already exists", and stops the boot on anything else. A script is not a
  transaction, so what ran before the refusal stays; the DDL is idempotent, so running it again is a no-op.
- The boot line keeps its form: `schema: 574 statements from the embedded DDL, none failed (574 accepted, 0 already
  declared)`. "Already declared" is above 0 only after a refusal.

## 4. Alternatives

- **A stored schema version that skips the whole apply.** Fewer requests still, but it trusts a record that can
  disagree with the database, and needs a new type in a closed schema. Rejected.
- **Reading the catalog once and skipping what exists.** The first draft of this design. It needs a DDL matcher, goes
  stale after a `DROP`, and still sends 18 statements. Rejected for the script.
- **One script for the whole schema.** No faster in practice, and a refusal would not name the file. Rejected.
- **Ignore files for the build contexts.** They save a 7 s rebuild only when nothing but tests changed. Rejected.
- **Marking the tests `t.Parallel()`.** Touches most of 1053 tests, and many set environment variables or package
  variables, which parallel tests in one process cannot do. Separate processes need no test change. Rejected.
- **Building on another machine and pushing images.** Needs a registry and a credential on both hosts. Rejected.

## 5. Risks

- *A stale build cache hides a failure.* Go keys the cache by content, compiler and flags. `docker volume rm
  gaos-go-cache` clears it.
- *Four test processes load a host that is serving.* They use the CPUs `go test` already used to compile, and at
  most about 0.6 GB together. `GAOS_TEST_SHARDS=1` restores one process.
- *A timing-sensitive test fails under load.* The gate then stops the deploy before anything is replaced.

Rollback: deploy v0.103.0 again. There is no schema change and nothing to undo.

## 6. Tests

| Case | Automation | What it asserts |
|---|---|---|
| TC-1247 | `TestABootSendsEachSchemaFileAsOneScript` | one `sqlscript` request per file, in order, holding the whole file, and the counts add up |
| TC-1248 | `TestARefusedSchemaScriptIsSentStatementByStatement` | only the refused file goes one by one, and "already exists" does not stop the boot |
| TC-1249 | `TestABrokenSchemaStatementStopsTheBootAndIsNamed` | a broken statement stops the boot, and the error names the file and the reason |
| TC-1250 | `check-stacks.sh` | both Go Dockerfiles mount the build cache, and the gate uses the named volume and passes on the shard count |
| TC-1251 | `check-stacks.sh` | the sharded runner, with a stub `go`, passes when every listed test ran |
| TC-1252 | `check-stacks.sh` | it fails when a shard fails, when a listed test never ran, and when vet fails |

Six new cases: 1237 + 6 = 1243. Three new Go tests: 1053 + 3 = 1056 in `dashboard/`, 1081 with pustaka's 25.

TC-111 now covers every `CREATE`, not only types; TC-274 now expects no statement on the one-by-one path; TC-147's
text on `GOCACHE` is corrected.

Also done by hand before release: the schema applied to one scratch ArcadeDB by the old code and to another by the
new code, booted repeatedly, must give the same `schema:types`.

## 7. Change list

1. `deploy/rebuild-restart.sh`: `run_mod`, the cache volume, the sharded gate, stage timings.
2. `deploy/go-test-sharded.sh`: new.
3. `deploy/Dockerfile.dashboard`, `deploy/Dockerfile.pustaka`: the cache mount.
4. `dashboard/schema/*.sql`: the clause, in 15 files.
5. `dashboard/schema_embed.go`, `dashboard/arcade.go`: the scripts. `dashboard/store_arcade.go`, `dashboard/main.go`:
   comments.
6. `dashboard/schema_apply_test.go`: new, the three Go tests. `dashboard/schema_test.go`,
   `dashboard/store_conformance_test.go`: TC-111 and TC-274.
7. `deploy/check-stacks.sh`: the three shell cases.
8. `deploy/check-workspace.sh`, `README.md`, `.claude/rules/qa-test-plan.md`,
   `pustaka/docs/product/qa-test-plan.html`, `pustaka/docs/assets/toc/product.js`: the six cases and the counts.
9. `pustaka/docs/product/decision-log.html`, `pustaka/docs/assets/toc/product.js`, `deploy/check-workspace.sh`: D-144
   and the decision count, 143 (D-078 was never used). `deploy/STACKS.md`, `deploy/README.md`: the gate and the cache.
10. `pustaka/docs/changelog.html`, `pustaka/docs/assets/toc.js`: v0.104.0.
