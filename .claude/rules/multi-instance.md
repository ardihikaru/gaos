---
paths:
  - "deploy/**"
  - "dashboard/modelconfig.go"
  - "dashboard/adapter_aimanager.go"
  - "dashboard/reviewer_workspace.go"
  - "pustaka/docs/infra/**"
---

# Several GAOS instances, no dependency between them

GAOS runs as more than one production instance, each on its own domain and its own
VM. This rule says what keeps them apart. Read it before you deploy an instance,
add a product to one, or touch how GAOS names anything in a shared service. The
operator-facing version is `pustaka/docs/infra/instances.html`; the decision is
D-122.

## The invariant

- Two instances share no state and no namespace: each one can be deployed, restarted, reseeded or removed without another one noticing.
- An external service that two instances both call is shared only through a namespace that is unique per instance and set explicitly, never through a default.
- Product ids are not unique across instances: every database starts again at `p-1`, so anything keyed by a product id alone collides.

## Every shared surface, and its condition

| System | Shared? | Condition |
|---|---|---|
| ArcadeDB | no | each instance has its own database (`GAOS_ARCADE_DB`); the tenant name may repeat only across different databases |
| ai-manager | yes | a unique `GAOS_AIM_TENANT` per instance. It names every workspace (`gaos-<tenant>-<product>`, and `-review`) and every turn (`gaos.<tenant>.<run>`); unset, it falls back to `GAOS_ARCADE_TENANT`, which is `loop-eng` in both prods |
| Brain Town | yes | one consumer per instance; their owner and repository scopes never overlap |
| GitHub and GitLab | yes (a token) | never two instances on the same repository: both would review, fix and label the same pull request |
| QA tool | no | its own instance and port |
| WhatsApp gateway | yes | its own pinned group and `GAOS_WA_PRODUCTS` |
| Back office | no | its own `GAOS_BO_LABEL`, users file and session key |
| Edge vhost, certificate, tunnel port | no | per instance (`deploy/STACKS.md`); `GAOS_EDGE_IP` names the one front server it trusts (D-176) |
| `deploy/stacks/prod.*` secrets, `deploy/local/instances/*.env` | no | per VM, never copied between instances |

## Before you add an instance, or a product to one

- Set `GAOS_AIM_TENANT` in the instance's `prod.dashboard.env` to a name no other instance uses, before its first Blueprint sync: the sync provisions the workspace, and a name taken by another instance overwrites that instance's workspace.
- Check the ai-manager host for an existing `gaos-<tenant>-<product>` folder before a new product's first sync on an instance that shares ai-manager.
- Give the instance its own Brain Town consumer and compare its scope with every other consumer's.
- Never rename the tenant of an instance that already ran work: ai-claude-cli keys transcripts by the workspace id, and the folder holds the product's repository checkout. The one rename so far (below) was safe only because that instance's two turns had all run in the collided workspace.

## The guards (rev 3)

- The dashboard refuses to start in ai-manager mode without an explicit, usable `GAOS_AIM_TENANT` (`aimTenantOK` in `dashboard/modelconfig.go`).
- `deploy/rebuild-restart.sh` refuses a prod deploy whose `prod.dashboard.env` lacks it, in the pre-flight, before the running stack is touched.
- It also refuses one with `GAOS_BO_LABEL` empty, which means the instance's `deploy/local/instances/<label>.env` was not loaded into the shell.
- A Blueprint sync or a reviewer reset never writes into a workspace that already exists on ai-manager and that this instance never provisioned: it is refused with rule `foreign-workspace` and nothing is written (`SyncNewWorkspace`, `ownsWorkspace` in `dashboard/workspace.go`). If the folder really is this instance's own (a lost provisioning reply, a restored database), list it in `GAOS_AIM_ADOPT_WORKSPACES` and restart, then sync again. A product with no published Blueprint has no sync, so its turns rely on the first two guards; the app flags such a product on every tab and on its card until one is published.

## Why this rule exists

On 2026-12-04 the original prod created a product `p-6` while the second prod already had one.
Both instances used tenant `loop-eng` and the same ai-manager, so the original prod's first
Blueprint sync provisioned `gaos-loop-eng-p-6`, the second prod's live workspace. It wrote its
Blueprint over the other product's, beside that product's repository checkout. For an hour each
side's agents ran under the other's rules, and the second prod's drift gate (BR-39) refused every
dispatch of its product. The original prod now runs with `GAOS_AIM_TENANT=office`; the second
prod keeps `loop-eng`. The original prod held one product with two turns, both run in the collided
workspace, so the rename lost nothing; its run ids differed from the second prod's, so no
turn result was crossed.
