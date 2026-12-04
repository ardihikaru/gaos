# Several GAOS instances on several domains, with no dependency between them

Status: **Approved (rev 3: the guards, asked for by the operator on 2026-12-04; rev 2: the operator asked for it end to end, 2026-12-04; round 1: `reviews/multi-instance-review-1.md`)** · Decision: D-122 · No release: docs, a rule and a decision only

## 1. The problem

GAOS runs as two production instances: the original prod, and the second prod on another VM and
another domain (D-085 forbids naming the operator's instances in this repository). Each instance
has its own database and its own back office. Both, however, call one shared ai-manager
(`GAOS_AIM_URL`), and ai-manager names everything by a tenant:

- a workspace is `gaos-<tenant>-<product>`, with the reviewer copy `gaos-<tenant>-<product>-review`
  (`dashboard/adapter_aimanager.go:89-95`, `dashboard/reviewer_workspace.go:40`);
- a turn's request id is `gaos.<tenant>.<run id>` (`dashboard/adapter_aimanager.go:101`).

The tenant is `GAOS_AIM_TENANT`, and it falls back to `GAOS_ARCADE_TENANT`
(`dashboard/modelconfig.go:101`). Both prods set `GAOS_ARCADE_TENANT: "loop-eng"`, the compose
default (`deploy/stacks/compose.prod.yaml:98`). Product ids restart at `p-1` in every database. So
when the first instance created a product `p-6` on 2026-12-03, and the second instance already had
a `p-6`, both mapped to one workspace:

- On 2026-12-04 at 01:24 UTC the first instance provisioned "its" `p-6` workspace. It wrote its
  Blueprint over the second instance's files, next to that product's repository checkout.
- Each instance's agents then ran under the other product's rules.
- The second instance's drift gate (BR-39) refused every dispatch of its `p-6` for an hour.

The docs promise the opposite. `pustaka/docs/infra/environments.html` (§ "The model gateway")
(§ "The model gateway, per tier") says "the tenant is part of the workspace id, so the two tiers can
never share a product's workspace". That sentence was written about the dev and prod tiers (dev was
retired on 2026-11-03), and it holds only when the tenants differ; the correction reframes it for
instances.

Already done, as live operations on 2026-12-04:
- the first instance got `GAOS_AIM_TENANT=office` in its `prod.dashboard.env`;
- the second instance re-synced its Blueprint;
- the first instance synced its own Blueprint, which provisioned `gaos-office-p-6`.

What is missing is the rule that stops this happening again, a docs page that states it, and the
memory.

## 2. The change

1. **A rule** `.claude/rules/multi-instance.md`, path-scoped to `deploy/**` and to
   `dashboard/modelconfig.go` / `dashboard/adapter_aimanager.go`, and listed in
   `.claude/rules/rule-index.md`. It holds:
   - **The invariant.** Two GAOS instances share no state and no namespace. Each one is
     deployable, restartable and removable without the other noticing.
   - **The table** of every external system, saying for each one whether it may be shared and on
     what condition:

     | System | May it be shared? | Condition |
     |---|---|---|
     | ArcadeDB | No | Its own database |
     | ai-manager | Yes | A unique `GAOS_AIM_TENANT`, set explicitly |
     | Brain Town | Yes | Its own consumer, with owner and repo scopes that never overlap |
     | QA tool | No | Its own instance |
     | WhatsApp gateway | Yes | Its own group and products |
     | GitHub and GitLab tokens | Yes | Never two instances on the same repository |
     | Back office | No | Its own label, users and session key |
     | Edge vhost and certificate | No | Its own |
     | Secret files | No | Its own |

   - **A checklist** for adding an instance, and for adding a product to one (product ids collide
     across databases).
   - **The incident** above, as the reason.
2. **A docs page** `pustaka/docs/infra/instances.html`, "Several GAOS instances", registered in
   `pustaka/docs/assets/toc/infra.js`. It covers the same invariant, table and checklist, written
   for the operator, plus what happened on 2026-12-04 and how it was repaired. It uses no new CSS
   class.
3. **A correction** of `pustaka/docs/infra/environments.html`'s sentence, linking the new page.
4. **D-122** in `pustaka/docs/product/decision-log.html` and the counts. There is no release:
   only the docs service is redeployed.
5. **Memory:** a feedback/project note with the invariant and the live state.

### 2.1 What rev 2 added after round 1

- **The rename of the original prod is safe, and here is why.** That instance holds one product,
  `p-6`. It has run two turns, both in the collided workspace. The older folder
  `gaos-loop-eng-p-1` belongs to demo products deleted long ago. So nothing it keyed by `loop-eng`
  was left behind.
- **Request ids.** The original prod's two run ids (a GitLab review and a defect triage) differ
  from every run id of the second prod, so no turn result was polled across instances. From now
  on the tenants differ, so they cannot meet.
- **The deploy files now lead a new instance correctly.** Three changes:
  - `deploy/stacks/dashboard.env.example` gains `GAOS_AIM_TENANT=` with the rule;
  - `deploy/stacks/compose.prod.yaml` gets a comment at `GAOS_ARCADE_TENANT`;
  - `README.md` no longer calls the setting "turn tuning".
- **The rule's scope** also covers `pustaka/docs/infra/**`. The setting itself lives in an
  untracked env file, so the trigger is the deploy and docs edits that go with adding an instance.
- **The memory note** is outside the repository, in the agent's own memory directory.
- **The security lens was not run.** No token, route or credential handling changes: the table
  describes existing settings.

## 2.2 Rev 3: the guards

The operator asked for the guard that rev 2 rejected ("we need this to avoid further issue").
Both prods now set `GAOS_AIM_TENANT` explicitly: the second prod's `prod.dashboard.env` gained
`GAOS_AIM_TENANT=loop-eng`, the same value with no rename. That removes the reason for the
rejection. There are three guards, one at each point the collision could start:

1. **Boot.** `aimAdapterFor` (`dashboard/modelconfig.go`) refuses to build the gateway adapter
   when `GAOS_AIM_TENANT` is unset, or is not a usable name: lower-case letters, digits and dashes,
   at most 32 characters, and unchanged by `safeID`. The fallback to `GAOS_ARCADE_TENANT` still
   exists for modes without a gateway. `AIMConfig.TenantSet` records whether the setting was
   given.
2. **Deploy.** `deploy/rebuild-restart.sh`'s pre-flight refuses a prod `deploy`
   whose `prod.dashboard.env` has no usable `GAOS_AIM_TENANT`. It does this before the running
   stack is touched, so guard 1 can never take prod down. It prints how to add the value the
   instance already uses.
3. **First provisioning.** A Blueprint sync (`MemStore.SyncBlueprint`) and the reviewer-copy reset
   (`prepareReviewWorkspace`) use `AIMAdapter.SyncNewWorkspace` when this instance does not own the
   product's workspace. It owns it when `Workspace.ID` names it, or, for a record from before ids
   were kept, when it has synced a version into it. `SyncNewWorkspace` refuses a workspace that
   already exists whole on the worker:
   - nothing is written;
   - a `DispatchRefused` event with rule `foreign-workspace` is recorded;
   - the operator is told to give the instance its own tenant, or to remove the folder if it is
     their own.

   A pool whose members disagree is a half-done provisioning of this instance's own and is
   repaired as before. This guard catches the collision even when two instances explicitly
   choose the same name. It costs no extra call, because the sync already reads the workspace
   first.

Round 2 (critic) fixes, in the same release:
- a pool whose members disagree is foreign for a workspace this instance never provisioned
  (TC-1040);
- ownership is per workspace, and what a sync provisioned before a refusal stays recorded;
- `GAOS_AIM_ADOPT_WORKSPACES` (a comma list of workspace ids) declares a folder this instance's
  own, after a lost provisioning reply or a restored database;
- the reviewer's refusal carries rule `foreign-workspace` and still marks (BR-39);
- the pre-flight runs on `deploy` only. It reads only the plain form `GAOS_AIM_TENANT=name`, which Docker's `env_file` reads identically in every compose version, and refuses anything else. Accepting `export` or a trailing comment, as the critic suggested, could pass a value the dashboard then boots without.

Residual: a turn in a product with **no published Blueprint** is not checked by guard 3, since
there is no sync. Turns and request ids rely on guards 1 and 2, which make a shared namespace a
deliberate misconfiguration.

Tests:
- TC-1037 (the tenant rule and the adapter refusal);
- TC-1038 (a sync and a reviewer reset never write into a workspace another instance holds; the
  first sync of a free id records it; later syncs write);
- TC-1039 (the deploy pre-flight, run against a sandbox copy of the block);
- TC-385 amended: its fixture now syncs first, as live.

## 3. Non-goals

- Rev 2 had no code change and rejected a boot refusal. Rev 3 adds it, together with the deploy
  pre-flight that keeps it from taking prod down (§2.2).
- The second instance keeps `loop-eng`. Renaming it would orphan its workspace and the repository
  checkout inside it.
