# Review round 1 — repo-kind-guide (consolidated)

Five zero-context lenses read `docs/designs/repo-kind-guide.md` (draft 1) with only the document path and the rubric.
The reviewers' full texts are not reproduced here; this report keeps every finding's lens, title and **severity as
reported**, and the author's disposition. No severity was changed.

| Lens | Blocker | Major | Minor / Low | Nit |
|---|---|---|---|---|
| comprehension | 0 | 6 | — | 13 |
| zoom-out | 0 | 6 | — | 4 |
| critic | 0 | 10 | — | 10 |
| readiness | 0 | 8 | — | 10 |
| security | 0 (Critical 0, High 0) | 4 (Medium) | 5 (Low) | — |

## Isolation

- Canaries were planted in seven standing files (ten marker lines through the `.agents` links) and removed with
  `git checkout -- .claude/CLAUDE.md AGENTS.md GEMINI.md .claude/rules/` after the run; a search of the tree finds the string
  `EGM-MARKER-` only in older design documents that quote it as text.
- None of the canary values appears in any reviewer's reply (checked by reading the five replies; the values were not
  searched with a tool, because the replies live in the conversation, not in a file).
- **CLAUDE.md probe** (runbook step 4): a `general-purpose` agent asked, with no tool call, whether its context holds the
  sentence "Five invariants, and where to read the rest" answered **YES**; a goldfish agent asked the same answered
  **NO**. The probe can see the file and the reviewers cannot.
- Not run: the canary positive control (a review with the exclusion disabled that must print a canary). Isolation of the
  canaries is therefore shown by absence only; the CLAUDE.md probe above is the positive evidence.

## Findings and triage

Lens codes: **C** comprehension, **Z** zoom-out, **K** critic, **R** readiness, **S** security.

| # | Finding (lens, severity as reported) | Disposition | What changed in the design |
|---|---|---|---|
| 1 | The root cause is not considered: give the backend reviewer the `be` catalog whatever the kind (Z Major, K Major) | **ESCALATE** | §5 gains this alternative and D-135/D-136's reason against it; the design keeps one knob and records "one knob, two effects" as an accepted risk (§6). The operator decides whether the rule should change instead |
| 2 | The bulk editor can overwrite a per-row change; §6 overstates the mitigation (Z Major, C Major, K Major, S Medium SEC-2) | PROPOSE FIX | the bulk save applies only the rows the user changed (`orig.<repo>` fields); the remaining window is one request, stated in §6 |
| 3 | "Applies from now on" is false: the policy follows the kind whenever a reviewer's context is built, and staging at the next deploy (C Major, K Major, R Nit, S Medium SEC-4) | PROPOSE FIX | §2.1 states the verified behaviour with its anchors; the guide sentence and the toast follow; the "assumption" label is gone |
| 4 | `RepoKinds` keyed by lower-cased entry misses mixed-case rows in the template (Z, C, R, K — all Major) | PROPOSE FIX | keyed by the stored entry like `RepoChecks`; TC-1207 gets a mixed-case row |
| 5 | A `<select>` has no busy state from the existing guard; a second change is dropped; markup unspecified (Z, C, R, K — all Major) | PROPOSE FIX | §2.4 gives the exact markup (a form per row, `hx-disabled-elt`, `aria-busy`) and says what a change during a request does (it cannot happen: the select is disabled) |
| 6 | `ErrNotFound` maps to "No such product."; 422 text unspecified (Z Major, R Major, C Nit) | PROPOSE FIX | the store returns `repoRefusal{404,"Not linked: <stored>."}` and `repoRefusal{422,…}`; exact texts written |
| 7 | `repokinds_test.go` already exists (Z, R, K, C) | PROPOSE FIX | the file is extended, and each TC names its file |
| 8 | The rename breaks TC-819 (R Major) | PROPOSE FIX | the summary becomes "Repository kinds for {{.ProductName}}"; TC-819's assertion and its register row text are listed in the change list |
| 9 | Toast copy incomplete, two owners, and promises a policy the instance may lack (R Major, K Major, C Major) | PROPOSE FIX | one function `kindToast` in `repokinds.go`, called by the handler; all three sentences verbatim; the policy clause depends on the instance |
| 10 | No phases, verification commands or target counts (R Major) | PROPOSE FIX | §3.1 phases with exit commands; §4 target counts spelled out |
| 11 | The web-app advice is wrong: no kind already runs every case; the review text is the same for no kind and `fullstack` (R Major) | PROPOSE FIX | the guide bullet and the table rows rewritten |
| 12 | "Always the backend reviewer" is false under assignment gating (K Major) | PROPOSE FIX | copy says "or the first assigned reviewer"; TC-1208 asserts it |
| 13 | A policy makes a review without evidence fail (`review-missing-policy-evidence`) (K Major) | PROPOSE FIX | one guide sentence and a §6 risk |
| 14 | The staging columns contradict BR-62 and lose the "create missing automation on" condition (K Major) | PROPOSE FIX | both columns qualified |
| 15 | One accidental change can drop the backend policy with no confirmation (S Medium SEC-1) | PROPOSE FIX | a row whose kind is `be` carries `hx-confirm` naming the loss; a downgrade toast names it |
| 16 | "On" reports configuration, not delivery; `(not configured)` misreports a failed start (S Medium SEC-3, K Nit, C Nit) | PROPOSE FIX | the predicate matches `Fetch`'s; wording "available" / "off (not configured or failed to start)" |
| 17 | The event carries no previous value; entry text should come from the store; a fixed 422 text (S Low SEC-5) | PROPOSE FIX | the event says `<prev> → <new>`; the stored spelling is used everywhere |
| 18 | An unchanged value still writes and emits an event; no limit (S Low SEC-6) | PROPOSE FIX | an unchanged kind writes nothing and emits nothing; the toast says "Already …" |
| 19 | Unlink drops the kind and nobody says so (S Low SEC-7) | PROPOSE FIX | the unlink confirmation and the guide say it |
| 20 | Kinds and policy state become visible to every signed-in user (S Low SEC-8) | PROPOSE FIX | stated as intended; the guide renders booleans only; a test asserts no URL |
| 21 | Index-based ids can move focus to another repository's select (S Low SEC-9, C Nit) | PROPOSE FIX | ids derive from the stored entry |
| 22 | Citations drifted; the test count says four; 24 vs 64 repositories; TC-1206 contradicts itself; `page.html` needs no change (all Nit) | PROPOSE FIX | corrected |
| 23 | The docs gap is overstated (`pr-agents.html#coding-policy` exists); the docs example `acme/route-web` = `fullstack` contradicts the guide (C, K, Nit) | PROPOSE FIX | the premise reworded; the example kept with its reason |
| 24 | The per-row toast hides the product-wide staging effect and the two-product case (K Nit) | PROPOSE FIX | one clause each, in `kindToast` |
| 25 | Placeholder and unparseable entries; Agents "No kind" label; `KindGuide` fields; automation-repository exception; terms undefined; the anecdote unanchored; no Arcade persistence test for the new setter; security lens undeclared; D-136 "amends" (Nit) | PROPOSE FIX | each settled in the design |
| 26 | Too much UX detail for a design document (Z Nit) | **DECLINE** | the operator asked for the best UI and UX; the laws list is shortened but the specification stays |

Every Major is addressed or escalated. No Blocker was raised.
