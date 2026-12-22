# Security review of `docs/designs/parallel-turns.md` (rev 1)

All paths below are relative to `the repository root`.

## What this proposes

- A product may run up to N turns at once. N is 1 to 6, defaults to 1, and is set per product by `GAOS_PARALLEL_TURNS`.
- BR-38's lease moves from the product to the workspace. Coding turns use the main workspace, reviews use the reviewer workspace, and test planners use new extra workspaces called *lanes*.
- An in-memory `holds` map reserves a workspace from the first locked section of `dispatch` until the run finishes.
- `GAOS_LANE_PROVIDERS` lets lanes prefer three new workers on other hosts, outside the AI profile. A lane provider that fails preparation is dropped rather than holding the product.
- Drift seen after a lane turn is recorded on the lane and does not block the desk.
- ai-manager must accept extra workers as `name=url`, using "the shared workspace token".

## How the existing system works, per this document

- One turn is live per product, checked twice by `liveTurnLocked`.
- A product has a main workspace and a reviewer workspace. The reviewer workspace is reset before each review.
- Every provider in the profile chain must hold the published Blueprint before anything dispatches.
- After a turn, `checkAfterTurn` compares the workspace with the pinned version. On drift it blocks the desk.
- A turn is polled for up to 660 s. After a restart it is recovered by request id.

No section was impossible to paraphrase.

## Trust boundaries touched

| Boundary | Authentication and authorisation | Validation | If the far side fails |
|---|---|---|---|
| Browser to dashboard | Verified session (`dashboard/auth.go:416-438`). My brief says this cookie checks nothing; that no longer holds. The design adds no route. | unchanged | unchanged |
| Dashboard to ai-manager | Admin key, unchanged | Egress pass, but see SEC-2 | see SEC-3 |
| ai-manager to new workers | One shared token, see SEC-4 | none specified | The lane drops the provider |
| Pull-request text to test planner | Author-association gate, then DATA fences | Secret detectors only | see SEC-1 |
| Repository or deploy shell to dashboard | Host file permissions | `GAOS_LANE_PROVIDERS` has none, see SEC-7 | n/a |

## Findings

### SEC-1 A contaminated lane is reused, because the "rewrite" does not remove what drift detected - Severity: High
- Component: lane drift handling (§4.3, §4.5), BR-39
- Evidence:
  - The design does not block the desk because "the next use rewrites the lane" (`docs/designs/parallel-turns.md:103`). It also accepts leftover files (`:91`).
  - The sync writes only when the managed digest differs (`dashboard/workspace.go:219`).
  - The worker allowlist covers only `CLAUDE.md` and `.claude/rules/*.md` (`pustaka/docs/architecture/gateway.html:373-374`).
  - `observedDrift` also detects other `CLAUDE.md` kinds, agents, skills and commands (`dashboard/workspace.go:589-622`). None of these are in the digest, so the sync neither notices nor removes them.
  - BR-39 requires a workspace whose observed context shows foreign instructions to refuse dispatch (`pustaka/docs/product/brd.html:1301`).
  - Planner input is untrusted pull-request text (`dashboard/bundles.go:282-324`).
- Attack path: A pull-request author who passes the association gate puts hostile text in a title or in the test notes. If it steers a planner into leaving an extra instruction file in the lane, that file loads for every later planner there. `checkAfterTurn` reports it each time and nothing stops the next turn. In the main workspace the same event blocks the desk until someone acts. Lanes therefore remove the control for the role that reads the most untrusted text.
- Remediation:
  - Quarantine a lane whose drift came from `observedDrift`. `admitLocked` must skip it until it is verified clean.
  - Specify a real reset upstream that empties the folder, or retire the lane id and use a new one.
  - Correct §4.5, because the sync does not repair this kind of drift.
  - Add a test where the managed digest matches but the observed context shows an extra agent or `CLAUDE.local.md`.
- Effort: structural

### SEC-2 The Blueprint can reach a remote lane host under a local-only policy - Severity: High
- Component: egress pass (BR-32, L-6), §4.3 and §4.4
- Evidence:
  - The lane *packet* is screened against `Local: false` (`docs/designs/parallel-turns.md:99`).
  - The lane *Blueprint* gets "the same egress screen as the reviewer's" (`:83`). That screen uses the profile's target (`dashboard/workspace.go:234-242`), and its `Local` value comes from the profile (`dashboard/aiprofiles.go:472-475`).
  - The order is not stated. Preparation may drop providers from the chain (`docs/designs/parallel-turns.md:85`), and the chain travels on the packet (`:95`).
  - Only `Screen` can build a `Cleared` (`dashboard/egress.go:270-293`). The natural implementation therefore prepares the lane before screening the packet.
- Attack path: An operator has a local profile, a local-only policy and `GAOS_LANE_PROVIDERS` set. A planner starts, and the Blueprint is screened as local, passes, and is written to remote hosts. The packet is then refused, after the standing files have already left. Those files carry the product's stories and decisions. I rated this High rather than Medium because an irreversible send is exactly what L-6 exists to prevent.
- Remediation:
  - Give `screenBlueprintFiles` an explicit target, and pass the lane's remote target.
  - Fix the order: check the policy against every provider in the candidate chain, then write files, then screen the final packet.
  - Add a test that a local-only policy with lane providers makes zero gateway writes.
- Effort: small

### SEC-3 A lane is released while its turn may still be running - Severity: High
- Component: hold release (§3.2, §3.3), BR-38
- Evidence:
  - The hold is released by `finishRun` in every case (`docs/designs/parallel-turns.md:55`).
  - One unreachable poll returns `ErrGatewayTransient` (`dashboard/aimanager.go:194-196`). It ends the attempt (`dashboard/adapter_aimanager.go:414-419`, `:444-445`) or moves on to the next chain step (`:302-310`). A passed deadline does the same (`:427-428`).
  - Nothing upstream can cancel the turn (`:51-52`).
  - The gateway document requires the workspace to stay leased until the turn must have ended (`pustaka/docs/architecture/gateway.html:221-228`). Only recovery's failed-resume path waits that long (`dashboard/turns.go:226-247`).
  - Queue time counts against the 660 s deadline, and GAOS does not enforce capacity (`docs/designs/parallel-turns.md:123`, `:131`).
- Attack path: No attacker is needed. A network blip or a full worker queue ends the attempt in GAOS while the worker continues. The lane becomes free, the unattended pass starts the next planner there, and `prepareLane` writes files under a live agent. Two agents then share one folder, which the design's goal forbids. The gap exists today. The design makes it likelier through more hosts, more queueing and automatic refill. I chose High over Medium because it breaks the one invariant this change must keep.
- Remediation:
  - On a transient, deadline or request-lost outcome, keep the workspace occupied until the submit time plus the deadline. Track this per provider when the chain advanced.
  - Persist it, or derive it from the run record, so a restart keeps it.
  - Refuse, or at least warn at boot about, a limit above a declared capacity.
  - Add a test for a transient poll error followed by a second planner.
- Effort: small

### SEC-4 One shared workspace token is extended to three more hosts - Severity: High
- Component: ai-manager to worker boundary (§6)
- Evidence:
  - Extra workers are configured as `name=url`, "using the shared workspace token" (`docs/designs/parallel-turns.md:117`), on three other hosts (`:18`).
  - That token authorises the routes that create workspaces and write instruction files (`pustaka/docs/architecture/gateway.html:349-364`).
  - The same page says the worker port stays private. The design does not say how that holds across hosts.
  - The existing second pool has its own token (`:394-395`).
- Attack path: Someone who compromises one new host, or observes an unencrypted link to it, obtains the token. With network reach to another worker, they can rewrite the standing files of any product there, including reviewer workspaces. How the hosts are networked is not in this repository, so that reach is unverified. I rated this High because the token controls the instructions that fully privileged agents run under (R-14, `pustaka/docs/product/brd.html:1461`).
- Remediation: Make these §6 requirements and preconditions of rollout step 3:
  - one admin token per worker, read from a file;
  - TLS or an authenticated private tunnel for every non-loopback URL;
  - no redirects;
  - the worker port reachable only from ai-manager;
  - a documented way to revoke a single host.
- Effort: small

### SEC-5 The after-turn check runs after the lane is released - Severity: Medium
- Component: drift detection (§3.2, §4.5), BR-39
- Evidence:
  - The hold is released in the locked section that moves the task (`docs/designs/parallel-turns.md:55`).
  - `checkAfterTurn` runs after `finishRun` (`dashboard/runner.go:187-188`, `dashboard/turns.go:252-253`) and reads the live digest (`dashboard/workspace.go:669`).
- Attack path: A planner rewrites its own `CLAUDE.md`. Before the check reads the digest, another dispatch takes the lane and `prepareLane` restores the file. The tampering is never recorded. In the reverse case, the second turn's change is blamed on the first run.
- Remediation: Release the hold only after `checkAfterTurn` returns, with a bounded timeout, on both the supervised and the recovered path. Keep the workspace occupied even though the task is no longer `RUNNING`. Add a test that a dispatch between the two steps is refused.
- Effort: small

### SEC-6 The foreign-workspace check never fires for a lane - Severity: Medium
- Component: instance isolation (D-122), §4.3
- Evidence:
  - A lane counts as this instance's own when "the main workspace is owned" (`docs/designs/parallel-turns.md:89`).
  - `blueprintGate` must pass first (`:87`), so for a product with a published Blueprint the main workspace is effectively always owned by then.
  - Lane providers are hosts the main workspace never touches (`:79`), so owning it proves nothing about them.
  - The refusal applies only when the workspace is treated as new (`dashboard/workspace.go:205-209`).
- Attack path: Two GAOS instances share an ai-manager and, by mistake, a tenant name. Both derive the same lane id. The second instance overwrites the first one's lane instead of being refused, and their turns can share a folder. D-122 exists to catch this mistake.
- Remediation: Decide ownership per lane and per provider. Use the refusing sync unless `Lanes[id]` records that provider, or the id is listed in `GAOS_AIM_ADOPT_WORKSPACES`. Record each provision even when the turn is later refused. Add a test with a lane that already exists on a new provider.
- Effort: small

### SEC-7 Lane providers bypass the audited AI profile - Severity: Medium
- Component: provider authorisation (§4.2)
- Evidence:
  - `GAOS_LANE_PROVIDERS` adds destinations that are "not added to the profile" (`docs/designs/parallel-turns.md:77-79`).
  - All outbound AI calls are meant to resolve through the active default profile (`dashboard/aiprofiles.go:22-25`). Profile changes carry a revision, an actor and a notice (`:522-535`).
  - The comparable repository-provider setting accepts only a fixed list (`dashboard/repository_dispatch.go:21-28`).
  - The design states no validation, no boot message and no UI for this variable (`docs/designs/parallel-turns.md:113`, `:146`).
- Attack path: Whoever can edit the deploy environment can send every product's planner packets and Blueprint to another account or host. The back office shows nothing. A typo is only a log line. The list also stays active when the operator switches the profile to another gateway.
- Remediation: Validate names against a pattern and the gateway's provider list. Log the accepted list at boot. Show it read-only in the Integrations view. Tie it to a named profile, or opt in per product.
- Effort: small

### SEC-8 Reviews now run beside untrusted planner turns on the same host - Severity: Medium
- Component: reviewer isolation (D-071), §2
- Evidence:
  - A planner may run beside a review or a coding turn (`docs/designs/parallel-turns.md:35`).
  - D-071 clause 7 records that sibling folders share one root and that the gateway documents no read boundary between them (`pustaka/docs/product/decision-log.html:1426-1428`). Clause 6 limited the product to one live turn across both folders (`:1424-1425`).
  - The model runs with full permissions in its workspace (`pustaka/docs/product/brd.html:1461`).
  - The design says review isolation matters (`docs/designs/parallel-turns.md:91`) but does not assess the loss of clause 6.
- Attack path: A planner steered by pull-request text runs while a review is live on the same worker. It may read the reviewer's folder. If the write boundary is not enforced by the operating system, it may also change that folder after the reset and before the verdict. Enforcement lives in the other repository, so I could not verify it.
- Remediation: State the dependency. Require per-turn filesystem isolation on the worker before N rises above 1, or refuse to run a review and a lane turn on the same provider together. Record the change to D-071 clause 6 in D-145.
- Effort: structural

### SEC-9 The chain is mutable routing data with no copy rule - Severity: Low
- Component: `Packet.Chain` (§4.4)
- Evidence:
  - `Cleared.Packet()` returns a clone so that nothing can edit a screened packet (`dashboard/egress.go:300-302`). `Packet.Clone` copies each slice explicitly (`:120-129`).
  - The change list adds the field but not the clone (`docs/designs/parallel-turns.md:143`).
  - The chain is outside the digest (`:95`), so a change to it would leave no trace there.
- Attack path: A later code change edits the shared slice after screening and redirects a cleared packet. This is a latent hazard, not a present path.
- Remediation: Deep-copy `Chain`, including `FallbackOn`, in `Packet.Clone`, and test it. Record the prepared chain on the run.
- Effort: quick-win

### SEC-10 The design commits new operator-specific worker names - Severity: Low
- Component: published artefacts (D-085, D-118)
- Evidence:
  - `docs/designs/parallel-turns.md:77` names two real workers. I found neither full name elsewhere in the Go, Markdown, HTML, shell, YAML or JavaScript files. Shorter names of the same family are already tracked (`dashboard/repository_dispatch.go:23`).
  - D-085 keeps one operator's instance out of tracked files (`pustaka/docs/product/decision-log.html:1786-1790`).
- Attack path: A reader of the public repository learns how the operator's hosts and accounts are organised. That helps target them but grants nothing directly.
- Remediation: Use neutral examples such as `claude-worker-a,claude-worker-b` here, in `dashboard.env.example` and in the published pages.
- Effort: quick-win

## Positive observations

- With both variables empty, behaviour stays as it is today, and rollback is a restart.
- Taking the hold before preparation closes a real race between two dispatches.
- Invalid limits fall back to 1, so that control fails safe.
- The daily unattended cap is still checked per start, under the lock.

Under the review policy, the four High findings block "Approved" status.

Counts: Critical=0 High=4 Medium=4 Low=2
