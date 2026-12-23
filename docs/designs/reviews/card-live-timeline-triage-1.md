# Triage of round 1, `card-live-timeline.md`

Reports: `card-live-timeline-comprehension-1.md` (C), `-zoom-out-1.md` (Z), `-critic-1.md` (K), `-readiness-1.md` (R), `-security-1.md` (S). Severities are the reviewers' own. "§" is revision 2.

Isolation: the positive control reported the project-memory sentence and a planted marker; the comprehension reviewer, asked the same, answered NO twice; no marker appears in a report. The markers were removed.

| Finding | Severity | Disposition |
|---|---|---|
| C, R, K, Z: the attempts table is inside and outside the refreshed element | Blocker, Major | PROPOSE FIX: only the AI progress section is refreshed; the element tree and what each response sends are written out (§3.6) |
| C, K, R: "Sent" is shown for a turn that was never sent, or not known to be | Major | PROPOSE FIX: one table of rows, first match wins, with an `unknown` mark (§2, §3.4) |
| C, K, R, Z: reason codes no run carries, `run-not-started` missing, no precedence | Major | PROPOSE FIX: the table is built from the places that store a signature (§3.4); TC-1356 drives real turns |
| C, K: an unreadable design or review reads as success | Major | PROPOSE FIX: "The AI answered", with a line for a blocked card (§2) |
| K, Z, C: polling stops for good when the card leaves Working | Major, Nit | PROPOSE FIX: a slow poll until the card is done (§2) |
| K, R; S SEC-1: a lost session or a failed refresh leaves a frozen sheet | Major, Medium | PROPOSE FIX: 401 closes the sheet, any other failure says "Not updating" (§3.6) |
| K, R; S SEC-5: times that are missing, pending or implausible | Major, Low | PROPOSE FIX (§3.3) |
| S SEC-2; K: the cost of a refresh | Medium, Nit | PROPOSE FIX: a refresh reads one card; the rest only after a change (§3.3, §3.5) |
| R: no phases or commands | Major | PROPOSE FIX (§3.11) |
| R: register values and decision text missing | Major | PROPOSE FIX (§3.10) |
| S SEC-3: the query parameter is not validated | Low | PROPOSE FIX: compared only, never echoed (§3.5) |
| S SEC-4: the allowlist is widened; the JSON route has no test | Low | PROPOSE FIX: closed reason codes; `CardTiming` is untouched; asserted in TC-1357 (§3.3) |
| S SEC-6: the product filter | Low | PROPOSE FIX (§3.3), TC-1356 |
| S SEC-7: `no-store` | Low | PROPOSE FIX (§3.5) |
| C, K: the chain step is lost when the run ends | Nit | PROPOSE FIX: looked up by run id (§3.2) |
| C, K, R: the old attempt's number on a retry | Nit, Major | PROPOSE FIX: "New attempt" (§2) |
| C, Z, R: the live region is replaced | Nit | PROPOSE FIX: its text only (§3.6) |
| C, Z, K, R: the drag guard does nothing | Nit | PROPOSE FIX: removed (§3.7) |
| R: the button's place on a waiting card | Nit | PROPOSE FIX: its parent is the card (§3.7) |
| Z: "always four rows"; pixel values | Nit | PROPOSE FIX (§2, §3.7) |
| R, K: paths; tests without a file; `tm-step` is counted; the snapshot comment; C: a line reference | Nit | PROPOSE FIX (§3.8, §3.9, §5) |

Nothing was contested, escalated or declined.
