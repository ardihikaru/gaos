# product-repositories — round 1, consolidated

Five zero-context reviewers read `docs/designs/product-repositories.md` (round 1 draft) with only the document path
and the rubric paths: comprehension, zoom-out, critic, readiness and security.

- **Canaries.** One `EGM-MARKER-…` line was planted in each of the eight standing files (`.claude/CLAUDE.md`,
  `AGENTS.md`, `GEMINI.md`, and `.claude/rules/` `rule-index.md`, `qa-test-plan.md`, `agent-workspace.md`,
  `frontend.md`, `multi-instance.md`) before the run and restored with `git checkout` after it. No canary value
  appears in any report; the value pattern of `deploy/check-workspace.sh` finds none in the tree.
- **Probe.** Positive control: a `general-purpose` agent answered YES to holding the sentence that opens
  `.claude/CLAUDE.md`. Test: a `gaos-goldfish-zoom-out` agent answered NO before and after reading a file under
  `docs/`, and saw no marker.
- **Counts per lens.** comprehension B=1 M=4 N=9; zoom-out B=0 M=4 N=5; critic B=0 M=10 N=13; readiness B=1 M=7
  N=5; security Critical=0 High=1 Medium=3 Low=3.

Findings shared by several lenses are listed once, with every lens that raised them. Severities are the
reviewers', unchanged.

## Triage

| # | Finding | Lens (severity) | Disposition | Where the design changed |
|---|---|---|---|---|
| 1 | The access check reads `s.codeSrc`, which holds no write client; GitLab always "read-only"; write-token-only instance refused; `permissions.push` read with the review token | comprehension (Blocker), readiness (Blocker), zoom-out (Major), critic (Major), security SEC-5 (Low) | PROPOSE FIX | §0 terms; §2.3 5.3–5.4; §2.4: read on the review router (else the write router), write on `s.fixWriter` with the write client |
| 2 | `s.codeSrc.(*forges)` panics on fakes; test seam undecided; `forges.repoAccess` signature missing | zoom-out (Major), readiness (Major), comprehension (Nit), critic (Major) | PROPOSE FIX | §2.3 5.3 comma-ok on `repoReader`/`repoWriter`; §2.4 signatures; fakes implement the interfaces |
| 3 | Refusals written as JSON land in the hidden `#sink`; the 502 is never shown | comprehension (Major), readiness (Major), critic (Major), zoom-out (Nit) | PROPOSE FIX | §2.3: every refusal via `retargetFail` (toast, 4xx); forge failure is 424 as D-124 |
| 4 | Unlink deletes the GitLab pin; the client's id cache keeps the old id; D-114 silently amended | zoom-out (Major), comprehension (Major), critic (Major), readiness (Major), security SEC-4 (Medium) | PROPOSE FIX | §2.2 3.4: the pin is kept on unlink |
| 5 | The 30 s ownership cache drops (not delays) events after a link | comprehension (Major), critic (Major) | PROPOSE FIX | change 6 `forgetRepos`; §2.3 step 7 and the paragraph after it |
| 6 | The Brain Town scope is a gate the design omits | critic (Major) | PROPOSE FIX | §0; §3.1; §3.2 item 3; change 16; §7 precondition; §8 |
| 7 | "Survives a reload" cannot be a `storeContract` row; read-only refusal map missing | zoom-out (Major), readiness (Major), critic (Major) | PROPOSE FIX | TC-1054 `TestRepoLinksSurviveARestart`; change 13; counts +6 |
| 8 | A stored entry that does not parse can never be unlinked | critic (Major) | PROPOSE FIX | §2.1 last paragraph; §2.2 3.1; TC-1050 |
| 9 | The one-product-per-repository rule holds on one path only (creation unchecked) | readiness (Major), critic (Major), comprehension (Nit, existing duplicates) | PROPOSE FIX | D-127 narrowed ("a link is refused"; creation not checked); the block flags an existing duplicate (§2.5) |
| 10 | Position 0 is the primary repository (context slices, product card); readiness 8 points; non-goal 2 premise wrong | comprehension (Major), critic (Major) | PROPOSE FIX | §1 table; §2.2 3.5; §2.5 `primary` and confirm text; non-goal 2 corrected; readiness paragraph in §2.2 |
| 11 | TC-1053 replays the same event, which dedup would pass anyway; wrong gate cited | critic (Major), comprehension (Nit), readiness (Nit) | PROPOSE FIX | TC-1053 sends a new PR number; cites `prflow.go:531-533` |
| 12 | "GitLab not configured for that host" can never fire | comprehension (Nit), readiness (Major), critic (Nit) | PROPOSE FIX | bullet dropped; §2.1 explains host detection and the two-segment case |
| 13 | A link grants auto-fix write scope (`defectOwnedRepos`) the design does not list; unlink does not take it back | security SEC-1 (High) | PROPOSE FIX (document and flag) + ESCALATE (changing recorded defects) | §1 table rows; D-127 (3); confirm text; block flag "also an auto-fix target"; TC-1053 asserts `defectOwnedRepos`. Removing a repository from defects already recorded changes D-091's model and is out of scope |
| 14 | The read check scopes nothing under D-126; public repositories pass | security SEC-2 (Medium) | PROPOSE FIX (warn) | §2.3 5.5 owner and public warnings; §2.4 "what the check proves"; D-127 (2); alternative 5 records the refused allowlist |
| 15 | A 200 without `permissions` counts as readable; `.`/`..` segments parse for GitHub | security SEC-3 (Medium), critic (Nit) | PROPOSE FIX | §2.1 rule 3; §2.4 `full_name` / `path_with_namespace` must match and `permissions` must be present; TC-1049, TC-1051 |
| 16 | No rate limit on admin-triggered forge reads | security SEC-6 (Low) | PROPOSE FIX | §2.3 5.2: 10 a minute per instance, 429 |
| 17 | Session gate and cross-origin control not cited; no cross-site test | security SEC-7 (Low) | PROPOSE FIX | §2.3 opening paragraph; TC-1051 cross-site case |
| 18 | `Result.Events` is `NewEvents`; no `Rule`; `reject` line number | zoom-out, comprehension, readiness, critic (Nit) | PROPOSE FIX | §2.2 step 4 and 2.6 |
| 19 | `RepoNote` not in the change list; `Result.Toast` exists; `RepoList` duplicates `.Master.Repos`; use `requestAdmin` | zoom-out, comprehension, readiness (Major), critic (Nit) | PROPOSE FIX | toast carries the note; `RepoList` dropped; `RepoAdmin` from `requestAdmin`; `RepoNotes` declared (changes 8–9) |
| 20 | Use `renderBOAfter` / the existing refusal helper | zoom-out (Nit) | PROPOSE FIX | §2.3 steps 6–7 |
| 21 | The header line lists every repository | zoom-out (Nit), critic (Nit) | PROPOSE FIX | change 8: the header shows the count |
| 22 | `app.css` change left undecided | zoom-out, readiness, critic (Nit) | PROPOSE FIX | "No CSS change" under §2.0 |
| 23 | The `loop/<slug>` placeholder | comprehension (Nit) | PROPOSE FIX | §2.1: shown, unlinkable like any entry |
| 24 | Terms used without definition | comprehension (Nit) | PROPOSE FIX | §0 |
| 25 | The stale edge versus BRD A-5; the rationale overstated | comprehension (Nit), critic (Nit) | PROPOSE FIX | §2.2 "The graph": unmeasured, labelled; A-5 named as the follow-up reader |
| 26 | Phases have no exit conditions | readiness (Nit) | PROPOSE FIX | §4 table |
| 27 | The unlink text overstates what continues | readiness (Nit), critic (Nit) | PROPOSE FIX | confirm text and D-127 (3) |
| 28 | The forge call runs before the replay refusal | critic (Nit) | PROPOSE FIX | §2.3 step 4 |
| 29 | The 409 text would carry the `conflict:` prefix | critic (Nit) | PROPOSE FIX | `repoRefusal` with exact texts (§2.2) |
| 30 | No risks section | critic (Nit) | PROPOSE FIX | §8 |
| 31 | Stale counters next to the ones edited (TC-124/125 "forty-five", `check-workspace.sh:122`) | critic (Nit) | PROPOSE FIX | changes 18 and 23 |
| 32 | The new invariant is not a business rule | critic (Nit) | DECLINE | creation stays unchecked (non-goal 4), so it is an editor refusal, not a product-wide invariant; D-127 records it |
| 33 | `RepoNote` threading through `sheet` | comprehension (Nit), readiness (Major) | PROPOSE FIX | same as 19: the toast carries it, no view field |

No severity was changed. No finding was contested.
