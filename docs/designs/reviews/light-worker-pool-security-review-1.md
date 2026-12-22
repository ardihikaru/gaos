# Security review 1: light-worker-pool (rev 1)

Paths are relative to `/home/ardi/devel/projects/ardihikaru/my-projects/gaos-light-worker-pool`. "Design" is `docs/designs/light-worker-pool.md`. ai-manager and ai-claude-cli are not in this repository, so I could not verify claims about them.

## What this proposes

An environment variable names gateway providers that run only test planners and PR reviews. GAOS picks the freest one, prepares a run workspace there and sends one turn with no fallback. A failing worker is paused, and the profile is used when no worker is free. The pool is off at limit 1, with forks allowed, or under a `Local` profile.

## How the existing system works, per this document

Light cards get their own folder but run on the ordered provider chain of the profile. Every provider in the chain is prepared first. `Screen` checks the packet before anything is written.

## Boundaries walked

| Boundary | Result |
|---|---|
| Egress pass | Content screening is reused, but the target is wrong (SEC-1) |
| `Local` profile | The gate can be bypassed by timing (SEC-1) |
| PR text on a worker | SEC-2, SEC-3, SEC-5 |
| Provisioning | SEC-4, SEC-7 |
| The setting | Environment only, no new back-office surface, bad text never logged. Scope problem in SEC-6 |

## Findings

### SEC-1 The egress pass judges the profile, not the worker - Severity: High
- Component: egress, L-6
- Evidence: Design:34, 60, 76, 82; `dashboard/aiprofiles.go:472-476`; `dashboard/runner.go:711-714`; `dashboard/workspace.go:240`; `dashboard/egress.go:567`
- Attack path: The worker is chosen in the first locked section, and the target is read later, in `clearOnce`. If an operator switches to a `Local` profile in between, or during the retry loop, `Screen` sees `Local: true`. It then clears a packet already bound for a remote worker, even under `LocalOnly`. The Blueprint screen has the same fault. §3.4 also does not say that an answer may not resume on a worker once the pool is off.
- Remediation: When `Packet.Worker` is set, screen the packet and the files against `Target{Provider: worker, Local: false}`. Re-check that the pool is on, using `egressTargetLocked().Local`, at `clearOnce` and under the second lock. This also covers installations with no stored profile. Say that §3.4 requires the pool to be on. Add tests for a mid-start switch and for `LocalOnly`.
- Effort: small

### SEC-2 PR text runs as the user of a personal machine - Severity: High
- Component: worker isolation, OQ-47
- Evidence: Design:117; `dashboard/prflow.go:539-541`; `dashboard/prreview.go:312-315`
- Attack path: A collaborator, or someone holding a collaborator's account, puts instructions in a pull request. The agent has full permissions and could reach that user's keys, browser data and other projects. The only barrier inside the turn is prompt text. The author check also accepts an empty association, so "strangers are refused" is not strict. The operator's acceptance is recorded, but it does not remove the path.
- Remediation: Require a dedicated OS user without personal files or keys as a rollout precondition, or leave the personal machine out. Refuse an empty association when the pool is on. If the operator still accepts the risk, record it in D-149 with the exact exposure.
- Effort: small

### SEC-3 One token per worker is stated, not required - Severity: High
- Component: gateway to worker credentials
- Evidence: Design:119, 161; `docs/designs/parallel-turns.md:204`
- Attack path: A steered turn (SEC-2) can probably read its own worker's token, since both run as the same user. If tokens are shared, it opens the coding host. The earlier design made separate tokens a requirement of this release, but §9 has no step for it. I chose High over Medium because this turns one compromised laptop into access to the main worker.
- Remediation: Make distinct tokens a checked step in §9 and `deploy/README.md`. Add steps for rotation and for a lost machine. Restrict which hosts can reach each worker.
- Effort: quick-win

### SEC-4 Pruning cannot delete sessions on a light worker - Severity: High
- Component: data retention, BR-41
- Evidence: `dashboard/conversation.go:494-509`; Design:111, 123, 129-135
- Attack path: `deleteSessions` allows only Claude, Antigravity and providers in stored profiles. A light worker is outside the profile by definition, so each deletion counts as failed without being tried. The bodies are already emptied and the card is marked pruned, so a later prune skips it (`dashboard/conversation.go:381`, `449`). The conversation, including private diffs, stays on that machine. The change list omits this file.
- Remediation: Allow configured workers and any provider named on the run being pruned. Make failed deletions retryable, because these machines are often off. Document how to wipe a worker that is removed. Add a test.
- Effort: small

### SEC-5 A worker's handoff returns to the coding turn - Severity: Medium
- Component: cross-card context
- Evidence: Design:125; `dashboard/store_mem.go:1396-1427`, `1586-1593`
- Attack path: The newest handoff on a desk enters the next card's packet. A steered review on a light worker can therefore place text in a coding turn on the main host. The design claims better isolation and lists only `profile` above 0 as the gap.
- Remediation: Correct the claim, and add this path to §6 and to the narrowed OQ-47. Preferably, exclude light-card handoffs from main cards with the existing `ownOnly` style of filter.
- Effort: small

### SEC-6 The setting overrides vendor policy for every product - Severity: Medium
- Component: the setting, BR-45
- Evidence: Design:28, 36, 71, 141; `pustaka/docs/product/brd.html:1309`; `dashboard/adapter_aimanager.go:463`
- Attack path: BR-45 ties a task's vendor to its product's policy and forbids silent fallback. Here one instance-wide list sends packets from every product with a limit above 1 to any provider name, possibly another company's model. No product can opt out. Recording "the worker" could also hide a reply that came from another provider. D-149 amends only BR-38.
- Remediation: Amend BR-45 explicitly. Allow workers per product, or require opt-in. Check names against the gateway's provider list. Fail the turn if the reply names a different provider.
- Effort: small

### SEC-7 Integrity failures are treated as "off" - Severity: Medium
- Component: workspace provisioning
- Evidence: Design:93, 97, 101; `dashboard/workspace.go:211-213`, `229-231`; `dashboard/parallel.go:361-370`
- Attack path: A foreign workspace, a digest mismatch after writing and a rejected token all become `prepareWait`. The worker is paused for 10 minutes and then trusted again, with only a server log line. A tampered or misconfigured worker looks like a laptop that is asleep.
- Remediation: Separate "unreachable" from "foreign, wrong digest or unauthorised". Keep the second group out until restart, and show it to the operator with an existing event type.
- Effort: small

### SEC-8 Personal agent configuration may load unseen - Severity: Medium
- Component: drift gate, BR-39
- Evidence: Design:72, 117; `dashboard/workspace.go:551-563`, `592-596`
- Attack path: The drift check knows four instruction-file kinds, all in or above the workspace. It has no kind for user-level instructions, hooks or connected tools. On a plain personal account these could change a review, or give a steered turn signed-in tools. Whether the worker disables them is unverifiable here.
- Remediation: Require a clean agent configuration directory with no hooks or connectors, and check it before a worker is listed.
- Effort: small

### SEC-9 A lost turn does restart by itself after a reboot - Severity: Low
- Component: recovery
- Evidence: Design:94, 103; `dashboard/turns.go:226-248`
- Attack path: §4 says a `request-lost` card stays `FAILED` until a click. Boot recovery instead requeues it to `READY` after the 660-second deadline, while the worker may run for 30 minutes. An unattended pass can then start a second turn on another machine.
- Remediation: State this case, apply the worker pause there, and either hold the card for 35 minutes or accept the overlap explicitly.
- Effort: quick-win

SEC-1 to SEC-4 block approval under `docs/rules/gaos-design-review.md:101`.

Counts: Critical=0 High=4 Medium=4 Low=1
