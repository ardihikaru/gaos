# Review 2: `docs/designs/task-tracker-contract.md` (revision 2)

Lenses: critic and readiness, both zero context. They were chosen because they raised round 1's Blockers. The
findings are condensed by the author; titles, severities and remedies are the reviewers' own.

**Isolation.** Canaries were planted in the seven standing files before the round and removed after it. No canary
value appears in any report.

## Critic (B=0 M=10 N=10)

| # | Finding | Severity |
|---|---|---|
| K1 | The old tag's `check-stacks.sh` refuses the rollback, because of the profile folder | Major |
| K2 | A rollback splits bundles; the loss is understated | Major |
| K3 | TC-1022 uses flags that do not exist; the obvious fix deploys prod | Major |
| K4 | The quoted BR-63 deletes its privacy rules | Major |
| K5 | The overlap with gitlab-forge includes code files, not only registers | Major |
| K6 | "Unchecked" silently turns validation off; `record` never sees it | Major |
| K7 | `RESOURCE_EXHAUSTED` latches a whole connection for an hour | Major |
| K8 | The phases cannot each end green, because Go compiles the package | Major |
| K9 | `products` limits GAOS products, not tracker codes | Major |
| K10 | Rewording review internals goes beyond D-085 | Major |
| K11 | Counts: 15 tests, 10 test files, `:295-306` | Nit |
| K12 | `main.go` `:449`, `:521`; handling a migration error | Nit |
| K13 | The runbook loses the product code for the rebind | Nit |
| K14 | Emptying `credentials` does not turn a live connection off | Nit |
| K15 | The `active` filter, `page_size`, the `capped` definition | Nit |
| K16 | Migration `BundledAt`; a permanent catch-all | Nit |
| K17 | The window query can block forever and is not scoped | Nit |
| K18 | "Directory" is used in three senses | Nit |
| K19 | Unbacked claim about code 12 | Nit |
| K20 | Deploy checks diverge from the `api-clients` precedent | Nit |

## Readiness (B=1 M=6 N=7)

| # | Finding | Severity |
|---|---|---|
| R1 | TC-1022 and TC-1023 cannot be run; the obvious fix runs a prod deploy | Blocker |
| R2 | The phases cannot each end green | Major |
| R3 | The test-file glob is not an allowlist; there are 10 files, not 12; no file column | Major |
| R4 | "Code from the rows" can pick the wrong task | Major |
| R5 | Saving a disabled or orphaned binding is undecided | Major |
| R6 | The `check-stacks` branch is under-specified; `stat -L` | Major |
| R7 | The deny-list change has no verification | Major |
| R8 | The Go test count is off by one | Nit |
| R9 | The retired sentence is specific to the CLI | Nit |
| R10 | The window query's scope and its statuses | Nit |
| R11 | The `tm` rename collides with the `.tm-*` CSS classes | Nit |
| R12 | Register anchors and tags | Nit |
| R13 | `check` signature, `errTrackerUnchecked` class, migration placement, the credential claim | Nit |

## Triage (revision 3)

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| R1, K3 | Blocker / Major | PROPOSE FIX | New `deploy/ensure-trackers-dir.sh`; TC-1022/1023 run it on a temp dir; no deploy runs |
| R2, K8 | Major | PROPOSE FIX | §12: A mechanical rename package-wide, B behaviour, C deploy, D docs; exit commands with directories |
| R3, K11 | Major / Nit | PROPOSE FIX | §6.1 lists the 11 test files; §11 file column; 15 tests; `:295-306` |
| R4 | Major | PROPOSE FIX | §6.4 the code is read from the key (also security round 2, SEC-1); TC-1015 |
| R5 | Major | PROPOSE FIX | §5.2 a disabled save may have `connection=""`; §8 disabled options; TC-1011 |
| R6, K20 | Major / Nit | PROPOSE FIX | §4.3 `api-clients`-shaped branch, `stat -L`, every file 600, exact messages. The owner check is DECLINED: the profile files are read by the container, which needs no owner match beyond mode 600, as for `prod.api-clients` |
| R7 | Major | PROPOSE FIX | `check-workspace.sh` assertion; TC-1024 |
| K1 | Major | PROPOSE FIX | §13 rollback step 0 moves the folder out |
| K2 | Major | PROPOSE FIX | §13 accepted-cost paragraph; §7 the migration refuses to merge into a planned key; TC-1014 |
| K4 | Major | PROPOSE FIX | §15 sentence-level diff |
| K5 | Major | PROPOSE FIX | §16 lists the shared code files; the second to merge rebases; anchors re-derived; gitlab-forge's version table is not edited |
| K6 | Major | PROPOSE FIX | §3.2: OK without a task is forbidden; 5-minute cache; counter; Degraded after 10; classified in `getTask` |
| K7 | Major | DECLINE | Round-1 SEC-1: code 8 is the reference tracker's lock-out signal. The blast radius (one profile) is stated in §3.2, §14 and §17 |
| K9 | Major | PROPOSE FIX | §4.1 `products` lines pin `<product> <code|*>`; the handler returns 422; `ready` re-checks |
| K10 | Major | PROPOSE FIX | §9 D-118 covers reviews and internals; README and rule updated |
| K12, R13 | Nit | PROPOSE FIX | §6.1 `main.go` row; §6.3 `check` signature; §3.2 class `unchecked`; §4.1 credential claim |
| K13 | Nit | PROPOSE FIX | §13 step 2 records the codes; roll-forward always rebinds |
| K14 | Nit | PROPOSE FIX | §4.1 "off" applies at start; the live switch is the binding |
| K15 | Nit | PROPOSE FIX | §3.1 `page_size` honoured; §6.2 filter dropped and `capped` defined |
| K16 | Nit | PROPOSE FIX | §7 `BundledAt` unchanged; removed in the release after next |
| K17, R10 | Nit | PROPOSE FIX | §13 step 3 scoped by `deskId`, with the statuses and a 30-minute operator decision |
| K18 | Nit | PROPOSE FIX | §0 "people directory" and "profile folder" |
| K19 | Nit | PROPOSE FIX | §10 both outcomes (code 12 or 7) are named and safe |
| R8 | Nit | PROPOSE FIX | 15 |
| R9 | Nit | PROPOSE FIX | §11 exact sentence |
| R11 | Nit | PROPOSE FIX | §6.1 the CSS classes are excluded |
| R12 | Nit | PROPOSE FIX | §9 `#go-task-tracker` and tag `task-tracker` |
