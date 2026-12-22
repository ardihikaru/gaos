# Agent switches: triage of round 1

Reports: `agent-switches-{comprehension,zoom-out,critic,readiness,security-review}-1.md`, on rev 1. Fixes are in rev 2; § is its section.
Isolation: no canary reached a report. The control (a general-purpose agent) saw `CLAUDE.md`; a goldfish on the same model did not, before or after reading under `docs/`. A first pair on a smaller model was discarded: its control wrongly answered NO.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| Critic, zoom-out, SEC-4: the reset has no event | Blocker, Major, Medium | PROPOSE FIX | §3: a boot mutation with `AutoFixConfigured` |
| Critic, comprehension, readiness, zoom-out: a pending card is stranded under `on` | Major | PROPOSE FIX | §5: waiting cards are canceled; only a ready one is left out of the scheduler |
| Critic: parked cards take review capacity | Major | PROPOSE FIX | §5.3 |
| Critic, comprehension: the API reports a start that will not happen | Major | DECLINE | §5.3 cancels those cards. What is left is a card returning from a failed turn; §5.4 states it |
| Critic, comprehension, readiness, zoom-out: a refused checkbox stays checked | Major | PROPOSE FIX | §7: a button |
| Critic, comprehension, readiness: the success response is undefined | Major | PROPOSE FIX | §7 |
| Critic, comprehension, readiness: the BRD is missing | Major | PROPOSE FIX | §8 |
| Critic: a revision's round stays open | Major | PROPOSE FIX | §6 |
| Comprehension: the goal is wider than the change (e2e) | Major | PROPOSE FIX | §1 records the operator's choice |
| Readiness: no phases | Major | PROPOSE FIX | §8 |
| Readiness, zoom-out, comprehension: tests to change are not named | Major, Nit, Nit | PROPOSE FIX | §8 |
| SEC-1: a refused reply is published later | Medium | PROPOSE FIX | §6 |
| SEC-2: off does not stop a write in progress | Medium | PROPOSE FIX | §6 |
| SEC-3: one click reuses an old CI statement | Medium | PROPOSE FIX | §7: `confirm` |
| SEC-5: off reported before it is durable | Medium | PROPOSE FIX | §4: `mutateDurable` |
| SEC-6, critic: the refusal costs a forge read | Low, Nit | PROPOSE FIX | §5.2 |
| SEC-7: a non-admin can start a card | Medium | ESCALATE | An existing right, OQ-37; §2 and §12 state it |
| SEC-8: the old route or a stale page can undo a switch | Low | DECLINE | Both need an auto-fix admin and leave an event; §7 states the second path. The form posts an absolute value, not a toggle |
| SEC-9: a lost admin file blocks off too | Low | PROPOSE FIX | §7 names the fallback |
| Zoom-out: one string-keyed method | Nit | PROPOSE FIX | §4: two methods |
| Zoom-out, comprehension: writing an equal value | Nit | PROPOSE FIX | §4: it does nothing |
| Zoom-out, comprehension: `PullRequestMerged` | Nit | PROPOSE FIX | §2 |
| Zoom-out: "on" does nothing where unit checks watch | Nit | PROPOSE FIX | §2, §7 |
| Critic: caps are normalised | Nit | PROPOSE FIX | §4 |
| Critic: skip-word order; retarget missing | Nit | PROPOSE FIX | §5.1; §1, §2 |
| Readiness, critic, zoom-out, comprehension: stale page text | Nit | PROPOSE FIX | §7 |
| Readiness: copy, view model, counts | Nit | PROPOSE FIX | §7, §8 |
| Comprehension: "first save", terms, the refused reply | Nit | PROPOSE FIX | §3, Terms, §6 |
