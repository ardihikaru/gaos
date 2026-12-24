# inbox-item-timeline — consolidated review, round 1

Design: `docs/designs/inbox-item-timeline.md`, revision 1. Reports of this round, each saved as returned:

- `inbox-item-timeline-comprehension-1.md` (B=0 M=3 N=6)
- `inbox-item-timeline-zoomout-1.md` (B=0 M=4 N=6)
- `inbox-item-timeline-critic-1.md` (B=1 M=6 N=4)
- `inbox-item-timeline-readiness-1.md` (B=0 M=8 N=4)
- `inbox-item-timeline-security-review-1.md` (Critical=0 High=0 Medium=2 Low=3)

## Isolation

- **Canaries.** One `EGM-MARKER-…` line was planted in each of the seven standing files (`.claude/CLAUDE.md`, `AGENTS.md`, `GEMINI.md`, `.claude/rules/rule-index.md`, `qa-test-plan.md`, `agent-workspace.md`, `frontend.md`) before the run and removed after it with `git checkout`. No canary value is in any of the five reports.
- **Positive control.** A `general-purpose` agent, asked with no tool call whether its context holds the sentence starting "Five invariants, and where to read the rest", answered YES.
- **The test.** A `gaos-goldfish-zoom-out` agent answered NO to the same question, and NO again after reading `docs/designs/README.md`.
- The reviewers got the document path and the rubric paths only, and were told not to open anything under `.claude/`.

## Triage

Findings several lenses raised are one row. Severity is the highest any lens gave.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| Hidden-tab polling never starts: the listener's `else stop()` stays (critic, zoom-out, comprehension, readiness, security note) | Blocker | PROPOSE FIX | Section 4.4 item 8 now specifies the whole loop: `next()`, `tick()`, the listener, the generation counter that makes a second loop impossible, and how the error wait combines with the hidden wait |
| The attempt count never redraws: `sigOf` leaves out `detail` (all five) | Major | PROPOSE FIX | 4.4 items 5 and 6: `data-detail` on each row, detail, outcome and status in both signatures |
| A cancelled policy card would read as failed (four lenses) | Major | PROPOSE FIX | `Failed` is replaced by `Outcome` with four values; a cancelled card is `stop`, chip `Dibatalkan`, no title mark (4.2, 4.4 items 4 and 7) |
| Hidden-tab polling reverses a house habit without weighing the smaller option (zoom-out) | Major | PROPOSE FIX | Kept, because noticing the finish from another tab is the operator's stated goal; now bounded (30 minutes hidden, slow after 10 quiet minutes), the reason is in decision 5 and the smaller option is alternative 1 |
| Test markers that already exist in the page prove nothing (critic, readiness) | Major | PROPOSE FIX | Section 6 names exact, unique strings: the opening tag, the full chip, the `<title>` prefix, the named constants, and the absence of `else stop()` |
| No check for the live finishing behaviour (critic, readiness) | Major | PROPOSE FIX | Section 6 has a five-step browser procedure with expected results, run once by the author with headless Chrome. It is not a registered case, and the document says why, so the counts stand |
| "Mengirim" is shown when nothing is being sent (critic Major, zoom-out Nit) | Major | PROPOSE FIX | Row 3b is `Menunggu terkirim ke QA tool`, true in every pending case; risk 4 is corrected |
| The registers and a published page are left contradicting the code; "rules nothing new" is inaccurate (critic, readiness, comprehension, zoom-out) | Major | PROPOSE FIX | D-178 is added; BR-79's wording, `external-tasks-api.html` and the two stale comments are in the change list (4.5 rows 12 to 14, 4.3) |
| The first-paint fix for a failed policy card has no test; row 4 contradicts its own paragraph (critic, readiness, zoom-out, comprehension) | Major | PROPOSE FIX | Row 4 states one decision: `TestReadOnlyStepperLayout` asserts the four outcomes and renders the failed card. The contradicting paragraph is deleted |
| The plan has no phases or exit conditions (readiness) | Major | PROPOSE FIX | Section 4.6 |
| SEC-1 unthrottled public polling repeats a full fold for up to 30 days per tab | Medium | PROPOSE FIX, part ESCALATE | The page's own polling is bounded in decision 5. An edge rate limit for `/app/ro/` is escalated: it is an edge change with its own design trigger. A server cache is alternative 6, rejected with its reason |
| SEC-2 the bearer token is in the polled URL and the proxy access log is on | Medium | ESCALATE | True today for every page load and policy poll; this change adds lines, not a new exposure. Recorded as risk 3 with the follow-up (redact the path in the proxy logs) |
| SEC-3 an unrevocable link becomes a live monitor, and the footer says "snapshot" | Low | PROPOSE FIX, part ESCALATE | The footer is reworded (4.3) and risk 1 says a link cannot be revoked. Per-link revocation is out of scope |
| SEC-4 the disclosure claim is inaccurate; stored text used where a constant would do | Low | PROPOSE FIX | Row 3 names the constant `ExternalSource`; decision 2 has no free-text exception; risk 1 lists the new facts; BR-79 is extended |
| SEC-5 the leak tests do not cover every excluded field on every output | Low | PROPOSE FIX | Section 6: six marker strings, asserted absent from every step, from the poll body, and (answerer and delivery error) from the page |
| Rows with a detail and no time start with a stray separator (comprehension) | Nit | PROPOSE FIX | 4.4 item 5 |
| More finishing signals and fields than the goal needs (zoom-out) | Nit | PROPOSE FIX, part DECLINE | The ring is dropped and `Heading` is out of the JSON. `Kind` stays: the type has the field, the tests name rows by it, and removing it saves nothing |
| Two accessible names still say "tugas" (four lenses) | Nit | PROPOSE FIX | `Kemajuan` and `Langkah` (4.4 item 1) |
| Many line references are wrong (four lenses) | Nit | PROPOSE FIX | Re-anchored against `29ec414` |
| Project terms and Indonesian labels are not explained (comprehension) | Nit | PROPOSE FIX | "Policy card" is defined in section 1; the 4.1 table glosses every label |
| The `Total waktu` assertion can fail within one second (readiness) | Nit | PROPOSE FIX | `Elapsed` uses the existing `>=`; the test records the delivery at a later second and names the expired fixture |
| Small inconsistencies: "and its reviews", 400 ms against "under 400 ms" (readiness) | Nit | PROPOSE FIX | Row 15 names the paths; the ring and its duration are gone |
| Stale comments are not in the change list (critic, comprehension) | Nit | PROPOSE FIX | Named in 4.3 |

Nothing is contested. The one Blocker is fixed in revision 2; round 2 checks that fix.

## Approval

The operator's request for this change said to proceed without asking, so revision 2 is implemented on that standing approval. The two escalated items (an edge rate limit for `/app/ro/`, and redacting that path in the proxy logs) are reported to the operator with the result.
