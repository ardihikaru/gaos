# Triage of round 1, `policy-proposals.md`

Reports: `policy-proposals-comprehension-1.md` (C), `-zoom-out-1.md` (Z), `-critic-1.md` (K), `-readiness-1.md` (R), `-security-1.md` (S). Severities are the reviewers' own. "§" is revision 2.

Isolation: the positive control reported the project-memory sentence and the planted markers; the comprehension reviewer, asked the same, answered NO; no marker appears in a report. The markers were removed.

| Finding | Severity | Disposition |
|---|---|---|
| C, R, Z, K; S SEC-4: the notice reaches the author | Blocker, Major, High | PROPOSE FIX: own route, never `whoFor` (§5), TC-1313 |
| C, Z, K: decisions emit no event | Blocker, Major | PROPOSE FIX: `NoticeRaised` on every write (§5) |
| K; S SEC-2: a repeat reaches nobody | Blocker, High | PROPOSE FIX: a message per proposal and pull request, whatever the status (§5) |
| K, Z, R; S SEC-2: an attempt to instruct the reviewer becomes a policy idea | Blocker, Major, High | PROPOSE FIX: `[PROMPT-INJECTION]`, held (§2, §3) |
| K; S SEC-2: a critical gap no longer holds or alerts | Blocker, High | PROPOSE FIX for the alert and for agents' pull requests (BR-69). DECLINE the hold on a person's pull request: the operator's approved plan excludes it (§10) |
| S SEC-1: a path decides the sorting | High | PROPOSE FIX: the anchor never counts (§4), TC-1304 |
| S SEC-3: a dismissed title is fed back | High | PROPOSE FIX: only approved ones, by a label the admin confirms (§3) |
| Z, K; S SEC-5: caps and failures lose a gap | Major, High | PROPOSE FIX: no cap per review, a cap per product, a failure holds the card (§2, §5) |
| C, R, K: no kind when the context is lost; `[GENERAL]` without a catalog in Indonesian | Major | PROPOSE FIX: worked out again; the line moves (§3, §4) |
| C, K: a failed post records twice | Major | PROPOSE FIX: recorded after the post (§4) |
| C, Z, K: two definitions of a citation | Major | PROPOSE FIX: one helper (§4) |
| C, R, K: a removed finding sets the severity | Major | PROPOSE FIX: the policy's own severity (§4) |
| C, R: the prefix is `AT` | Major | PROPOSE FIX (§5) |
| C, R, K: rules not named | Major | PROPOSE FIX (§8) |
| R: how a gap is read | Major | PROPOSE FIX: struct, rules, example (§4) |
| R: 50 rows against D-097 | Major | PROPOSE FIX: ten (§6) |
| Z, R, K, C: files missing from the list | Major, Nit | PROPOSE FIX (§9); `graph.html` is a non-goal |
| R: TC-1291 breaks, `forbid` weakened | Major | PROPOSE FIX (§7) |
| K: the backtest cannot see a missed gap | Major | PROPOSE FIX: `expectGaps`, release criteria (§7) |
| R: no phases | Major | PROPOSE FIX (§9) |
| R: source of the known gaps | Major | PROPOSE FIX: first owner, literal text (§3) |
| K: a catalog outage posts an ungoverned review | Major | ESCALATE: existing behaviour; waiting instead could stop every review. Reported to the operator (§11) |
| S SEC-6; K: extracted fields not screened | Medium, Nit | PROPOSE FIX (§4 step 3) |
| S SEC-7: model text in a message | Medium | PROPOSE FIX: no model text (§5) |
| S SEC-8: the draft carries untrusted text | Medium | PROPOSE FIX: warning, invisible characters, fences (§6). DECLINE the empty rule: the proposed rule is what the operator assesses |
| S SEC-9: every account can read | Low | PROPOSE FIX: stated, no-store (§6) |
| Z: the manual form has no reason | Nit | CONTEST: the operator approved it by name; now stated (§6) |
| Z: the notice-only alternative | Nit | PROPOSE FIX (§10) |
| K: an entered id may not exist | Nit | DECLINE: shape and prefix are checked, reopen corrects a typo (§12) |
| C, K, R: manual rules, lost message, terms, anchors, order, `known`, backtest without a catalog | Nit | PROPOSE FIX |
