# Security review: `light-worker-pool.md` rev 2

All paths are relative to the repository root. `design` means `docs/designs/light-worker-pool.md`.

## What this proposes

Planner and PR-review cards may run on operator-named gateway providers outside the AI profile. Each provider has a set number of places. One that fails is rested, and the card goes to another worker or back to the profile. Packets and Blueprint files are screened against that worker as a non-local target.

## How the existing system works, per this document

A product runs up to N turns. Each light card gets its own run workspace, prepared on every provider of the ordered profile chain. Turns are polled by request id, and forks force N to 1.

## Boundaries that hold

- `local-only` refuses a non-local target (`dashboard/egress.go:567`), so screening the worker with `Local: false` is correct.
- New run folders use the sync that refuses an existing folder (`dashboard/workspace.go:211`).
- The setting's names are pattern-checked and never logged verbatim.

## Findings

### SEC-1 The stranger gate protecting a personal machine fails open - Severity: High
- Component: pull-request text on a worker
- Evidence: design:122, design:200; `dashboard/prflow.go:541`, `dashboard/prflow.go:1123`; stricter form at `dashboard/prrevision.go:634`
- Attack path: §6 relies on "Strangers are refused". `prAssociationOK` accepts an empty association, and the fork gate passes when the head repository name is empty. If the forge omits either value, that check does not refuse the author. Their text could then steer an agent holding a personal user's keys. Triage calls this "not about where a turn runs", but this design raises what a miss costs. The operator accepted the plain user, not an open gate.
- Remediation: Refuse an empty association or an empty head repository, at least for cards placed on a light worker. Add a test and correct §6. Recommend a dedicated OS user without personal keys.
- Effort: quick-win

### SEC-2 A switch to `Local` during preparation still sends the turn - Severity: Medium
- Component: egress pass, Local target
- Evidence: design:70, design:164; `dashboard/runner.go:711-733`, `dashboard/board.go:619-651`
- Attack path: The design checks that the pool is on when `clearOnce` runs. Preparation follows, for up to 20 seconds per worker. The second locked section has no pool or target check. An operator who switches to a `Local` profile in that window still has the packet sent to another host. TC-1311 promises that a switch "during the start sends nothing".
- Remediation: Recheck pool state and `egressTargetLocked().Local` in the second locked section, before the move to `DISPATCHED`. Test a switch made during preparation.
- Effort: small

### SEC-3 Worker names are not tied to a gateway - Severity: Medium
- Component: the setting, gateway routing
- Evidence: design:27-32; `dashboard/aiprofiles.go:146`, `dashboard/aiprofiles.go:845-867`; `dashboard/adapter_aimanager.go:230`
- Attack path: Each profile has its own gateway URL and credentials, and every call resolves the active profile again. `GAOS_LIGHT_WORKERS` is global. After a switch to a profile on another gateway, the same name may mean an unvetted machine there, which then receives Blueprint files and packets. A switch between preparation and submit splits them across gateways.
- Remediation: Bind the setting to one gateway origin and turn the pool off when the active origin differs. Use one resolved client for preparation and submit.
- Effort: small

### SEC-4 The gateway-outage rule misses the calls that prepare folders - Severity: Medium
- Component: workspace provisioning, availability
- Evidence: design:96, design:140; `dashboard/aimanager_admin.go:69-72`
- Attack path: The design marks `errGatewayUnreachable` only in `do` (`dashboard/aimanager.go:196`). Preparation uses `admin()`, which has its own transport and error, and that file is not in the change list. A brief gateway outage would therefore rest each worker tried, and then the profile, for 10 minutes. Copying the marker there is not enough: a 20-second timeout caused by a hung worker returns the same error. That worker would never rest and would be chosen again.
- Remediation: Add `aimanager_admin.go` to phase 2. Treat a failed connection as a gateway outage, and an expired preparation deadline as a worker failure. Test both through the admin route.
- Effort: small

### SEC-5 A worker that loads foreign instructions stays in service - Severity: Medium
- Component: drift gate (BR-39)
- Evidence: design:72, design:125; `dashboard/workspace.go:593-595`, `dashboard/workspace.go:622-625`, `dashboard/workspace.go:687-698`
- Attack path: Observed drift can come from the worker user's own configuration, not only from the run folder. For a run workspace, `checkAfterTurn` only warns, on the reasoning that the folder is never reused. The machine is reused, so its instructions can influence every later review. §9 checks this once, before listing, and §4 has no row for it.
- Remediation: Rest the worker for 60 minutes, or until the operator clears it, when a light run shows observed drift. Name the worker in the event.
- Effort: small

### SEC-6 Pruning's provider allowlist stops restricting anything - Severity: Low
- Component: session deletion
- Evidence: design:114; `dashboard/conversation.go:410`, `dashboard/conversation.go:494-507`; `dashboard/store_mem.go:1295-1296`; `dashboard/adapter_aimanager.go:463`
- Attack path: Allowing "the provider named on the run" makes `allowed[ref.Vendor]` always true. That name can be overwritten by the gateway's reply, so a wrong reply chooses where an admin-key deletion goes. The session may then remain on the real worker. UUID validation and query escaping limit the harm.
- Remediation: For light runs, keep the dispatched worker as the run's provider and log a differing reply. Allow only that dispatched name.
- Effort: small

### SEC-7 The rollout checklist does not require an encrypted worker link - Severity: Low
- Component: gateway to worker
- Evidence: design:172
- Attack path: The checklist limits who can reach the port, not who can read the traffic. On a shared network, an unencrypted link would expose the worker token and packets. The actual transport is in another repository and is unverified.
- Remediation: Require TLS or an encrypted tunnel before a worker is listed.
- Effort: quick-win

## Status

SEC-1 blocks "Approved" while it is open.

Counts: Critical=0 High=1 Medium=4 Low=2
