# simple-example-fixes: triage of round 1

Four zero-context reviews of revision 1 (comprehension, zoom-out, critic, readiness), no Blocker. The changes are in revision 2. The security criterion does not
match: no authorisation, credential, egress or back-office surface changes. Isolation: no canary reached a report; the positive control answered YES and the
readiness reviewer, asked the same before any tool call, NO.

| Finding | Severity | Disposition |
|---|---|---|
| All four: the leave-out rule misses its own case, is subjective, or conflicts with the catalog-only rule | Major | PROPOSE FIX: the rule and the "real bug" sentence are deleted; the policy text decides what is a violation |
| All four: "never base a finding on it" can switch off every cut policy | Major | PROPOSE FIX: "apply the part you can read" |
| Zoom-out, critic, readiness: "has to be created" is a claim the reviewer cannot make, and libraries are forbidden | Major | PROPOSE FIX: libraries in use are allowed; otherwise the developer checks |
| All four: the backtest has no pass rule, no baseline, and forbids an id and not a finding | Major | PROPOSE FIX (§3) |
| Critic (Major), comprehension and zoom-out (Nit): no meaning for `[GENERAL]` and `[PP-n]` | Major / Nit | PROPOSE FIX: "what the finding needs", "the bug you describe" |
| Readiness: no commands, README version missing; critic: records incomplete | Major / Nit | PROPOSE FIX (§3, §4) |
| Critic, comprehension, readiness: cut fields and limits incomplete | Major / Nit | PROPOSE FIX: the sentence names no field, so it covers all; §1 gives the limits |
| Critic: cut at a sentence boundary instead | part of a Major | DECLINE: listed in §5 with the reason |
| Critic, comprehension, readiness: the test misses the risky sentences | Nit | PROPOSE FIX: those sentences are gone, and every new sentence is in the test |
| Zoom-out: TC-1295 already has this shape | Nit | PROPOSE FIX: its table is extended; no new case |
| Zoom-out: the block repeats itself | Nit | PROPOSE FIX: three sub-rules and the sentence on cut text |
| Readiness: published text left open | Nit | PROPOSE FIX (§4) |
| Critic, comprehension: evidence not labelled | Nit | PROPOSE FIX (§1) |
