# Policy cards become real work: the policy-sync worker

Status: **Revision 1, v0.96.0.** One fork of the operator's session wrote and built this; the EGM goldfish review of `docs/rules/gaos-design-review.md` could not run (a worker fork spawns no subagent) and is **pending**: the reviewer should read sections 4, 5 and 7 first. Decision record: D-137; rule: BR-78.

## 1. The problem

Since v0.95.0 a documentation portal tells GAOS about a policy change (`POST /v1/products/{id}/policy-events`) and GAOS keeps a tracker card for it. The card was tracker-only: `labelsAllowDispatch` refuses `source:policy`, so it sat in the backlog until a person moved it, and the change itself (the severity and verifiers of one policy, in two repositories) was made by hand. The operator chose to make the card real work (2026-12-17): GAOS opens the pull requests, merges them, deletes the branches and closes the card.

## 2. Decisions

1. **A deterministic worker, not a model.** The change is a fixed transformation of five files, already written as a script (`golang-coding-policy/scripts/apply-policy-meta.py`). A model turn would add cost, latency and a way to write something else. The agent role on the card stays `planner` (the `Task.role` column is regexp-constrained and a new role would be a schema migration for nothing); the worker is the card's only consumer. `labelsAllowDispatch` **keeps refusing** `source:policy`, so no scheduler, no unattended dispatch and no board dispatch ever starts it with a model.
2. **Auto-merge.** The operator asked for it ("since this is simply a doc update"). Both pull requests are merged by the worker once the parity gate passes. This is the risk this design adds (section 8).
3. **The delta lives on its own property.** `TaskRecord.PolicyDelta` (`Task.policyDelta`, schema `30-policy-sync.sql`), not `Story`: `laneOf` (`board.go`) uses a non-empty `Story` as the board lane, so a JSON delta there would put the card in a lane named after JSON.
4. **Two forges, one small interface.** GitHub for `golang-coding-policy`, Gitea for the documentation repository, both behind `psRepo` (`policysync_git.go`), standard library only. The existing `ghWriter` is guarded for fix branches and is left alone.

## 3. The request and the card

### 3.1 The body

`verifiers[]` entries gain `verifiedAtWib` (at most 40 characters) and `note` (at most 300). Both are optional and default to empty. A verifier field or a note holding a control character or invalid UTF-8 is `422 invalid-field` (a newline would start a new Markdown list item). The answers of `POST` and `GET` are unchanged.

### 3.2 The delta

`validatePolicyBody` returns the delta as JSON (`psDelta`: externalId, policyId, severity, verifiers with the four fields, editedBy, editedAtWib). `PlanPolicyCard` stores it in `Task.policyDelta` and sets `AutoDispatch = true`. It round-trips through `MemStore` and `ArcadeStore` and survives a restart (`TestPolicyDeltaSurvivesARestart`, against a real ArcadeDB). A card for an `externalId` that already has one is returned as before and its delta is **not** replaced: a revision is a new card.

The read-only page and the `GET` answer show nothing beyond the card's current status and time: no verifier names, no note.

## 4. The transformation

`policysync_text.go` ports the part of `apply-policy-meta.py` one policy needs, byte for byte, and changes one thing on purpose: it rewrites **only the target policy's** lines (the script rewrites every policy, a no-op on lines already canonical).

| Repository | File | Change |
|---|---|---|
| golang-coding-policy | `policies/index.json` | the entry's `violation_severity` and `verifiers` (order-preserving codec; Python `json.dumps(indent=2, ensure_ascii=False)` form) |
| | `policies/<series>.md` | the two list lines under the policy's heading |
| | `policies/README.md` | the policy's table row |
| documentation repository | `docs/_kebijakan-golang/policies.json` | same as `index.json` (bundled copy; `sync-check.py` compares parsed equality) |
| | `docs/kebijakan-golang/<series>.html` | the policy's `policy-gov` block |
| | `docs/kebijakan-golang/ikhtisar.html` | the policy's overview row |

Verifier rendering uses Python's `html.escape` (`&#x27;`, not Go's `&#39;`). A catalog that does not re-encode to itself byte for byte is refused (never reformatted wholesale).

**Parity gate** (`gatePlan`), run before anything is written: every change touches only its expected span (prefix and suffix of the old file unchanged); the Markdown severity and the page's `data-violation-severity` equal the delta's; the bundled catalog equals the policy repository's (`Catalog`). A failure fails the card with `policy-sync-parity` and the repository is left untouched. `TestPolicySyncParityWithScript` runs the real script on copies of both repositories and demands identical bytes (skipped unless `GAOS_PARITY_POLICY_DIR`, `GAOS_PARITY_DOCS_DIR`, `GAOS_PARITY_DOCS_ENV` and python3 exist).

## 5. The worker

`policySyncLoop` runs on its own 15 s ticker (not `autoFixLoop`'s: a slow forge must not delay the auto-fix pass). Off unless `GAOS_POLICY_SYNC_GITHUB_REPO`, `_GITEA_URL`, `_GITEA_REPO`, `_GITEA_TOKEN_FILE` and `GAOS_GITHUB_WRITE_TOKEN_FILE` are all set.

**Claim** (`PolicySyncClaim`, under the store lock, like `apiClaimLocked`): a `source:policy` card with `AutoDispatch` and a delta, on a product in `GAOS_API_AUTORUN_PRODUCTS`, `GAOS_RUNNER` on or manual (off: untouched), and the product under `GAOS_API_AUTORUN_DAILY` (counted through `AutoAt`, stamped on the first claim only, so a retry never counts twice). Eligible states: PENDING; READY once its backoff (60 s, then 300 s) has passed; RUNNING with an expired lease (a crash; `Reconcile` also requeues a RUNNING card at boot). The claim moves PENDING → READY → DISPATCHED → RUNNING, stamps a 10-minute lease, and counts the attempt.

**Per repository** (`psSyncRepo`; policy repository first, then docs), each step looking at what is already there:

1. Read the files from the base branch; compute and gate the plan. No change → "already applied"; close a leftover PR, delete a leftover branch.
2. A leftover `gaos/policy-sync-<go-id>-r<rev>` branch is adopted only if every file on it equals the plan; otherwise its PR is closed and it is deleted and rebuilt. No half-state is merged.
3. Create the branch, write each file (bot author; message `chore(policy): sync <GO-ID> governance (GAOS)`), read every file back and compare.
4. Open the PR (Indonesian title and body: policy, revision, severity, verifiers, files; no personal data beyond display name and role), merge it, delete the branch.

**Close.** Both done → RUNNING → REVIEW → DONE (updatedAt moves; `column` becomes `done`). A transient failure (network, 5xx, 429, a 405/409 on a merge) → READY with `Retry+1`; the third failure → FAILED `policy-sync-retries`. A permanent one → FAILED with `policy-sync-parity`, `-delta`, `-forge` or `-config`; the API shows only `failed`. A FAILED card moved back to READY by an operator gets a fresh retry budget. **A re-run after repository 1 merged and repository 2 failed finds repository 1 already applied and finishes repository 2 only.** Events (`TaskMoved` with `policy-sync:*` rules; no new event type, BR-05) say which repository is done (`org/repo PR #n merged`, `... already applied`).

## 6. Credentials and limits

- The GitHub token is `GAOS_GITHUB_WRITE_TOKEN_FILE` (existing; a classic `ghp_` token is refused unless `GAOS_AUTOFIX_ALLOW_CLASSIC=1`). The Gitea token is `GAOS_POLICY_SYNC_GITEA_TOKEN_FILE`, scope `write:repository` on one repository, mounted read-only at `/run/secrets/policy-sync-gitea-token`. Both files are read at the start of every run; neither value is an environment variable, a log line or an event text. An error says the operation and the HTTP status, never the server's body or a header.
- Every call has a 20 s deadline, an 8 MiB body cap, no redirect following, `DisableKeepAlives`. The Gitea URL must be https with no credentials, query or fragment, and the client refuses to dial a loopback, private, link-local or shared address (SSRF); there is no environment switch for plain http.
- A run is bounded to 5 minutes and one card per tick.
- `GAOS_POLICY_SYNC_COMMITTER_NAME` / `_EMAIL` (optional) name the bot author; the defaults are `GAOS policy sync` / `gaos-policy-sync@noreply.invalid`.

## 7. Tests

17 cases, TC-1152 to TC-1168, registered in `qa-test-plan.html`: the transformation and idempotence, the gate, byte parity with the real script, the delta and `autoDispatch`, the happy path (both PRs merged, branches deleted, DONE), a no-op re-run, a partial failure resumed, the retry budget, a parity refusal, a leftover branch, the four gates (product, runner, cap, config), crash recovery, the scheduler still refusing `source:policy`, an unreadable delta, the two providers against `httptest` (paths, auth, merge, delete, no token and no server text in an error, SSRF, redirects), a refused token file, and the delta surviving a restart.

## 8. Risks

1. **Auto-merge of a change to the repository the GAOS reviewers read as policy.** A wrong severity or a verifier name would merge without a human. Mitigation: the parity gate, the byte-exact port, a change limited to one policy's lines, and a PR trail in both forges. Accepted by the operator.
2. **A leaked Gitea token** can write to one repository. Scope it to `write:repository` on that repository and rotate it by replacing the file.
3. **The portal must send `verifiedAtWib` and `note`.** Until it does, the files get verifiers without a time or a note.
4. A card that stays PENDING because the product is not in `GAOS_API_AUTORUN_PRODUCTS`, the runner is off, or the cap is spent is the intended behaviour, not a failure; the board shows it in the backlog.
5. `Reconcile` at boot requeues a RUNNING card to READY without a lease check; the worker takes it on its next tick (the plan is idempotent).
