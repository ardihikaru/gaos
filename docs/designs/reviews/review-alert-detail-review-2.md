<!-- Round 2, 2026-12-04. Consolidated triage by the author. Target: docs/designs/review-alert-detail.md rev 2 → rev 3. -->

# Round 2: triage

- **Lenses.** Three lenses ran: critic, readiness and security. Their reports are the `-2` files. Comprehension and
  zoom-out were not re-run; their round-1 findings were all fixed in rev 2.
- **Canaries.** They were planted in the seven standing files before the run and removed after it. The value pattern
  from `deploy/check-workspace.sh` finds nothing in the standing files or the reports.
- **Result.** No Blocker survived. Every Major below is fixed in rev 3.

| Finding | Lens | Severity | Disposition | Note |
|---|---|---|---|---|
| Findings can reach a group, including the pinned group | critic, readiness, security (SEC-1) | Major / High | PROPOSE FIX | findings only to a single-number `*`; a `@g.us` destination gets the headline (§3.4 step 4 row 2); TC-1078 (b) |
| Upgrade effect on existing `*` contacts | security (SEC-1) | High | PROPOSE FIX | §7 "Upgrade effect"; D-130 and changelog say so |
| All-products `*` | security (SEC-1) | High | DECLINE | an all-products `*` is a deliberate D-110 registration; the help text says what it receives (§6) |
| Re-screen runs on sanitised text | critic, security (SEC-2) | Major / Medium | PROPOSE FIX | screen raw entries after invisible-character removal, before defanging, and again after composing (§3.4 steps 5–6); TC-1078 (d) |
| Zl/Zp separators escape the quote | security (SEC-3) | Medium | PROPOSE FIX | U+2028, U+2029 and U+0085 become line breaks (§3.3 step 1); TC-1074 |
| "Links disabled" is false; bare domains are live | critic, security (SEC-4) | Major / Medium | PROPOSE FIX | any-scheme defang plus a dot defang for every `x.letter` (§3.3 steps 2–3); caveat reworded; phone numbers listed as residual |
| D-101 (3) not amended; D-109 (1) wrong | critic | Major | PROPOSE FIX | D-130 text amends D-101 (3), D-109 (2), D-110 and D-128 (5) |
| BR-68 note undrafted; no example | critic | Major | PROPOSE FIX | exact D-130 and BR-68 text and the example message in §3.9 |
| `fitAlert` arithmetic does not close | critic, readiness | Major | PROPOSE FIX | reserve computed from `more(len(entries))` including `> `; clip at `budget-reserve-1`; singular and plural; TC-1075 k ≥ 100 |
| Quiet and bell-only checks stated two ways | readiness, critic | Major / Nit | PROPOSE FIX | they stay in the callers; `sendCard` filters nothing (§3.4 step 2, §3.6) |
| §2 vs §3.4 withheld destination | readiness | Major | PROPOSE FIX | §2 points to the Success table, which lists the four cases with destinations |
| `pr-agents.html:418` lists `review:high` | readiness | Major | PROPOSE FIX | §3.9; P4 grep |
| SEC-5 cleartext private gateway | security | Low | DECLINE | `GAOS_WA_ALLOW_HTTP=1` is private-only and already carries the gateway credential; stated in §6 and §7 |
| SEC-6 threat model ignores the fork and stranger gates | security, critic | Low / Nit | PROPOSE FIX | §3.3 Threat and §7 Volume cite `prflow.go:1011-1014`, `GAOS_PR_ALLOW_FORKS` and BR-56 |
| SEC-7 / prune breaks the D-128 argument | security, critic | Low / Nit | PROPOSE FIX | the D-130 text names the prune and makes the PR comment the record |
| Edited rows not named | readiness | Nit | PROPOSE FIX | TC-552, 586, 590, 798, 799, 924 |
| P1 exit is a subset | readiness | Nit | PROPOSE FIX | full `go vet` and `go test` |
| `pustaka check` invocation; changelog grep | readiness | Nit | PROPOSE FIX | §5 P4 |
| Defang case and order | readiness | Nit | PROPOSE FIX | one regex, lower-case `hxxp`/`hxxps`; `HTTPS://WWW.` row |
| Blank lines; caveat count; precedence | readiness | Nit | PROPOSE FIX | empty lines dropped; caveat now 118 runes and stated; ordered table |
| Contract-test phase | readiness | Nit | PROPOSE FIX | TC-552 edit in P2 |
| False comments and test name | critic | Nit | PROPOSE FIX | §3.8 comments; TC-924 rename |
| Seed instruction differs | critic | Nit | DECLINE | compatible (severity, `file:line`, `Reason:`); the contract is more specific and the fallback covers the gap; noted in §3.1 and §8 |
| Heading says "one paragraph" | critic | Nit | PROPOSE FIX | renamed "What changes" |
