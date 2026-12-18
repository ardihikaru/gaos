# Repository tasks with an explicit source branch

Status: Approved for implementation on 2026-12-18. The operator approved
verified checkout on the worker and the dedicated fine-grained issue token.

## Operator flow

On Board and Table, **New repository task** opens a product-locked form with a
title, optional description, and one or more repository selections. Each
selected repository requires its own source branch, even if the branch names
are identical. Show the repo and branch of each destination before submit.
The JSON API takes the same values and an idempotency key:
`{"title":"…","description":"…","targets":[{"repo":"owner/repo","branch":"develop"}]}`.
This is a new back-office JSON/HTMX route under
`POST /products/{id}/board/repository-task`. It requires a write session,
same-origin access and a live dashboard. It is not part of the existing
bearer machine API that accepts only typed work with generated titles
(`dashboard/api_tasks.go:56`, BR-59). Authorize and validate the entire batch
before performing any side effects.

For N distinct repositories, write N GAOS cards in one transaction, then
publish one linked GitHub Issue per card. A card shows the canonical
repository, selected source branch and publication result. Creation does
not dispatch. The scheduler may mark these cards Ready. They leave Ready
only upon an operator's existing board move to Working. A published issue is
a prerequisite to starting work on its card. The GAOS card owns the agent
state and shows the issue link; automatic issue close and merging changes
are outside this feature.

The current **New task** wizard creates a graph from stories
(`dashboard/templates/backoffice.html:514`, `dashboard/handlers_cw.go:68`).
The direct legacy board card creation API refuses POST
(`dashboard/main.go:854`); keep that contract. A linked tracker independently
receives write-back for existing tasks
(`pustaka/docs/downloads/task-tracker-v1.proto:19`).

## Persisting intake and GitHub publication

- Enable the writer only on ArcadeDB. Use a single bounded receipt row with
  a unique ID derived from product ID, session account and request ID. It holds
  the full immutable normalized payload, its digest, and up to five destination
  entries with canonical repo, branch, source commit and publication state.
  Repeating the key with the identical payload returns the stored receipt,
  including when a destination is later unlinked. A mismatch returns 409.
- Verify each GitHub repo against the product's current linked entries and
  the deployment issue allowlist. Resolve the exact GitHub branch ref,
  rejecting absent refs, tags and invalid ref names. Persist the resulting
  commit SHA so a later branch update cannot silently change the task's base.
  Cap the POST body at 32 KiB, title at 200 runes and description at 8 KiB;
  reject bidirectional control characters and invalid UTF-8. Display a notice
  that the title and description will be sent to the selected repos.
- Following D-139, store the repository and opaque receipt ID in a new
  strictly parsed DedupKey namespace. The existing TaskPlanned payload already
  includes this field (`dashboard/api_cards.go:72`). Derive the repository
  chip and related cards through `dashboard/cardrepo.go:337`. Keep branch and
  publication state on the receipt. Use the card ID in the outbound Brain Town
  event's title for this source (`dashboard/braintown.go:407`).
- Stage task rows, receipt, events and event sequence in one transaction and
  publish the projection and subscriber notifications after the transaction
  commits. `dashboard/store_mem.go:521–548` publishes immediately, so calling
  that path and reversing the projection is insufficient. Resolve a missing
  commit acknowledgement by reading the durable receipt before issuing any
  outbound POST. Keep transient receipt transitions auditable with a dedicated
  event whose catalog, fold and data-model definition land together (BR-02,
  BR-05). Events hold IDs, transition and issue number, with no task description.
- For each entry, prevent duplicate writes by committing a compare-and-set
  claim before sending. Enforce the replay and current target checks inside
  the claim transaction. At most one external write runs per instance at a
  time. Bound admissions and retry calls per account and per instance using a
  durable 10-minute window. Only retry after a confirmed rejection or before
  any claim. Claimed writes with an unknown outcome become **Check GitHub**;
  they are never resent automatically. Provide a receipt link from each card,
  with scoped retry and reconciliation actions. Reconciliation checks the
  exact server-generated marker, writer identity, repo and issue type.
  Construct the URL locally from the exact repo and positive issue number.
- Read the issue-writer token from `prod.pr-github-issue-token` (matches the
  existing stack secret ignore pattern and read-only mount convention).
  Use mode 0600, separate from review, auto-fix, and checkout credentials.
  Its client only contacts `https://api.github.com`, refuses redirects and has
  a separate repo allowlist. Require the operator's dedicated fine-grained PAT. The issue writer uses only
  issue endpoints on allowlisted destinations. The existing review client
  resolves branch metadata through its separate credential.
  This file and its operations are not accessible to an agent or included in
  model packets. The configured token was validated without a write; no scope
  or token value belongs in a committed instance config.

## Branch-aware agent execution

A branch label in a prompt cannot establish the agent's starting checkout.
The current GAOS adapter sends a workspace ID to ai-manager
(`dashboard/adapter_aimanager.go:233–240,321–331`). The workspace provisioning
API accepts allowlisted instruction files and has no git source/branch option
in the inspected sibling repository
(`apps/ai-manager/docs/workspace-management.md:104–120` in that repository).
GAOS must keep BR-42's workspace-ID boundary.

For arbitrary branches, extend the trusted worker/gateway contract to
materialize a task-scoped checkout from a structured tuple (canonical repo,
branch, pinned commit) obtained from the GAOS receipt. The operator supplies
no path, remote URL, shell commands or workspace ID. The worker resolves the
fixed GitHub origin, permits only deployer-approved repos, fetches the selected
branch with its existing GitHub SSH checkout identity, checks the pinned commit
is from that branch and creates an isolated checkout rooted at that commit.
Use the worker's existing host SSH configuration, without putting a credential
in the job or workspace. Verify the pinned HEAD when the job is accepted. Respect the worker workspace
allowlist, use a unique instance/product/task-derived workspace ID, disallow
fallback to a different checkout, and retain work and trace by task ID for
retry and review. The worker returns task workspace ID and verified HEAD.
GAOS rejects dispatch before consuming a turn if these disagree with the
receipt. Preserve one live turn per product, AI switch, runner switch,
readiness, egress, drift and dependency gates
(`dashboard/board.go:526–593`, BR-07, BR-32, BR-38, BR-39, BR-42, BR-56).

The first release pins source work to a configured Claude worker. Provision with
the existing authenticated admin route and the structured source tuple, then
submit only to that same provider with fallback disabled. An HMAC-derived
per-workspace grant binds admission to its provisioning. Only the grant hash
persists with the source. This rollout uses stateless turns so a resumed
session cannot select another checkout. A pinned source
checkout lives under `source/` inside its provisioned workspace so the
Blueprint remains separate and can be checked by manifest digest. Use the
existing server-side workspace registration before any chat submission.
Recheck the product link and deployer grant before preparing the checkout and
when claiming the actual dispatch. The worker fails closed on automatic
Claude configuration inside the checkout. It verifies HEAD again at job
launch. The executor runs repo turns in a Docker container with only the task
workspace mounted, a temporary home, dropped capabilities and no host socket,
SSH keys or issue credentials. The container has no network interface except
loopback. A private Unix socket supplies CONNECT only to the exact Anthropic API
and public Go module services.

## Implementation and verification sequence

1. Confirm the branch checkout strategy and review the expanded design and
   credential decision. Split work into durable intake, publish/recover, and
   verified manual dispatch. Complete concrete API, DDL, test-register and
   release changes in the approved design before implementing them.
2. Verify API and browser Board/Table through a fake GitHub server and gateway.
   Cover exact destination mapping, branch nonexistence, two repos on
   different branches, no dispatch on creation, repeat/concurrent submission,
   failed and ambiguous commits, replay, read-only, wrong workspaces, and
   explicit Working dispatch. Run both deploy validators and Go suites.
3. Merge, tag and deploy the GAOS release and any gateway release it requires.
   Confirm the target instance before provisioning its secret. Check effective
   runner state and use manual mode if the instance was off and that change is
   authorized. Confirm the API account has write access.
4. Use the deployed API to create the authorized smoke task, then move that
   exact card to Working. Verify the persisted source branch and commit, linked
   issue, actual workspace/HEAD and a real agent attempt. Task work is a small
   unit test based on the operator-provided repository and branch; no automatic
   push or merge. If a defect surfaces, fix, retest, merge and redeploy the next
   tag, then repeat. Reuse the same smoke receipt when testing recovery or
   retrying ambiguous sends. Use a new clearly labeled task only when verifying
   a genuinely separate create operation.
