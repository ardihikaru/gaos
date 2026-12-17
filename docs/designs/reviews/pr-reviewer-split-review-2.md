# pr-reviewer-split: round 2 (readiness, security, critic), condensed record and triage

Revision 2 was reviewed. Counts: readiness B=1 M=11 N=5; security High=2 Medium=6 Low=4; critic B=2 M=9 N=9.
This file keeps each finding's claim and the author's triage; it holds no secret text.

| # | Finding (lens) | Severity | Triage | Where addressed (rev 3) |
|---|---|---|---|---|
| 1 | Default ON makes the boot smoke check a hard boot dependency (`main.go:306-309`) (critic) | Blocker | **Accept** | §2.1 boot downgrade when the switch was never changed |
| 2 | P3 BE evidence path contradictory; hits in `coding-policy.md` would break the gate (readiness, critic, security) | Blocker | **Accept** | §4.3 one path per purpose: catalog-only `coding-policy.md`, hits in `search-hits.md` |
| 3 | Routing can leave a PR with no review when the routed role is unassigned; PR author steers dominance (security, critic) | High | **Accept** | §3.2 assignment fallback; any be-class file forces be |
| 4 | Search query is author-controlled; "nothing author-controlled" claim false (all three) | High | **Accept** | §4.3 closed vocabulary, no directory names; §6 per-product scoping is a stated non-goal |
| 5 | "Switch OFF before upgrading" cannot be done from the UI; memory store forgets OFF; no admins file (critic, security) | Major | **Accept** | §2.1 `GAOS_AI_DEFAULT=off` override |
| 6 | Boot-time ON skips the probe and Blueprint resync prompt (critic, security) | Major/Medium | **Accept, disclose** | §2.1 smoke check only; changelog states the drift |
| 7 | `PolicyRequired` keyed two ways; `PolicyDocsBase` change unlisted (all three) | Major | **Accept** | §3.4, §4.3: repo kind only; catalog derivation unchanged |
| 8 | `replanCapped` claim wrong; legacy-role gating undefined; re-review without original (readiness, critic) | Major | **Accept** | §3.2 |
| 9 | P1 stale rows (TC-1111, TC-1118, test name, comments), BR-77 clause-only wording, "amends D-133" (readiness, critic) | Major | **Accept** | §2.1 |
| 10 | P3 change list: wiring, `fetchContextKey` role, `prContext`, extraction from `codingpolicy.go`; request body; call site and latency (readiness, critic) | Major | **Accept** | §4.2, §4.3, §4.4 |
| 11 | Counts: schema test and others unnamed; phase dependencies; exit commands (readiness, critic) | Major | **Accept** | §1, §2.2, §3.6, §4.4 |
| 12 | Credential handling: file mode, loopback, stale cap, source filtering on the GAOS side; untrusted header; baseline security lens (security) | Medium/Low | **Accept** | §4.2, §4.3, §3.4 |
| 13 | Rule table oddities (yaml, renames, more extensions); wrong anchors; vendor function; seeding; concurrency (critic, readiness) | Nit | **Accept** | §3.2, §3.3, §3.5 |
| 14 | `classifyReviewer` before fork and association checks (security) | Low | **Accept** | §3.2 |
