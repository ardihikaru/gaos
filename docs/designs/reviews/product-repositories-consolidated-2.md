# product-repositories — round 2, consolidated

Three zero-context reviewers read the round-2 draft with only the document path and the rubric paths: readiness,
critic and security. Comprehension and zoom-out were not re-run: round 1 found no Blocker in their lenses that the
round-2 text left open, and the two Blockers of round 1 (readiness, comprehension) were re-checked by readiness here.

- **Canaries.** One `EGM-MARKER-…` line in each of the eight standing files before the run, restored with
  `git checkout` after it. No canary value in any report; the validator's value pattern finds none in the tree.
- **Report naming.** One consolidated file per round instead of one per lens: a deliberate deviation from
  `docs/designs/README.md`, as `pr-card-cap-consolidated-1.md` did, so that each round's triage table sits beside the
  findings it answers. The critic noted it (finding 35 below).
- **Counts.** readiness B=0 M=7 N=6; critic B=0 M=9 N=9; security Critical=0 High=1 Medium=2 Low=5. **No Blocker.**

Severities are the reviewers', unchanged. No finding was contested.

## Triage

| # | Finding | Lens (severity) | Disposition | Round-3 change |
|---|---|---|---|---|
| 1 | Product creation lets any signed-in account name any repository, bypassing the admin gate, the checks and the audit line; it can also squat a repository and block admins | security SEC-1 (High), critic (Major) | PROPOSE FIX | §2.7: naming a repository at creation is admin-only and goes through `linkableEntry` and the other-product check; change 8–9; D-127 (1); TC-1049 creation assertions; §7 live check |
| 2 | The read check falls back to the write router, which the PR flow never uses | critic (Major) | PROPOSE FIX | §2.3 6.3: review router only; "No review token … could not review its pull requests"; TC-1051 |
| 3 | §0 wrong: the write router also holds the GitLab review client; `glFor` prefers it | critic (Major), readiness (Nit) | PROPOSE FIX | §0; §2.4 names `f.ghw.c` / `f.glw.c`; TC-1052 differing-router case |
| 4 | Keeping the GitLab pin makes a re-link onto a re-pointed path look successful while every event is refused; no way to clear a pin; the link-time check neither compares nor records the id (first-link TOCTOU) | critic (Major), readiness (Major), security SEC-3 (Medium) | PROPOSE FIX | `projectFacts` returns `id`; link refuses a differing kept pin with the way out, else pins at link time (§2.2 2.5); unlink clears the pin and evicts `c.ids` (§2.2 3.4, §2.3 step 8); amends D-114 (2); alternative 6 records the round-2 choice |
| 5 | `$.ID` / `$.RepoNotes` inside `{{with .Detail}}` point at `BOView` and fail at execute time | critic (Major) | PROPOSE FIX | §2.5 `{{$d := .}}`; TC-1052 renders the page as admin and non-admin |
| 6 | Unlinking the last repository can cross a readiness band without `ReadinessDropped` (BR-10) | critic (Major) | PROPOSE FIX | §2.2 step 4 `evaluateReadiness`; TC-1050 |
| 7 | Pull requests open at link time: not reviewed; their merge and review events undefined | critic (Major) | PROPOSE FIX | §2.3 last paragraph (review at merge, D-116); D-127 (4); TC-1053 `pr.merged` for PR 5 |
| 8 | The write note's meaning is assumed (GitHub account role vs fine-grained scopes; GitLab inherited membership shows null) | critic (Major) | PROPOSE FIX | §2.4: assumption stated; wording "the write token's account"; `writeUnknown` for null GitLab levels |
| 9 | The owner warning fires on the placeholder, checks only the primary, and is undefined for an empty list; the likeliest mistake (another product's repository in the same organisation) warns nothing | critic (Major), security SEC-2 (Medium) | PROPOSE FIX | placeholder defined (§0), refused as a link and flagged (§2.1 rule 4, §2.5); owner compared with every real entry, none when empty; a warning when another product lists it as auto-fix/automation repository; internal visibility warns |
| 10 | Phase 1 cannot build without `store_arcade.go`; no phase-to-change map | readiness (Major) | PROPOSE FIX | §4 "Changes" column |
| 11 | Phase gates name a missing test, pass vacuously, and do not say where to run | readiness (Major), critic (Nit) | PROPOSE FIX | §4: `TestStoreConformanceMemory`; step 2 runs TC-1055/1056; "run from `dashboard/`" |
| 12 | The real forge reads and the router dispatch have no test | readiness (Major) | PROPOSE FIX | TC-1055 `TestRepoFactsGitHub`, TC-1056 `TestProjectFactsGitLab` (`httptest`); counts +8 |
| 13 | "Not that repository" has no named error; facts structs unshaped | readiness (Major) | PROPOSE FIX | §2.4 `errNotThatRepo`, `repoFacts`, `ghRepoFacts`, `glProjectFacts`, `writeAccess`; TC-1051 asserts exact texts |
| 14 | The handler never reads the product before spending a forge call | readiness (Major), critic (Nit) | PROPOSE FIX | §2.3 step 5 reads `Master` first, 404 before any forge call |
| 15 | The view changes have almost no verification | readiness (Major) | PROPOSE FIX | TC-1052 lists every rendered string; 5 KiB body and the non-`repoReader` cases in TC-1051 |
| 16 | Refused and unauthorised attempts leave no record | security SEC-4 (Low) | PROPOSE FIX | §2.3: one `repolinks: refused …` log line per refusal, alias only |
| 17 | Path escaping of the new reads unspecified | security SEC-5 (Low), critic (Nit) | PROPOSE FIX | §2.4 `url.PathEscape` per GitHub part, whole GitLab path as one segment; TC-1055/1056 |
| 18 | The unlink input is unbounded and echoed | security SEC-6 (Low) | PROPOSE FIX | §2.1 cap + control characters dropped; texts name the stored entry; `MaxBytesReader` named |
| 19 | The actor alias function not named | security SEC-7 (Low) | PROPOSE FIX | §2.2 `actorAlias`; TC-1049 asserts no `@` |
| 20 | Linking widens what bearer clients may plan, unstated | security SEC-8 (Low) | PROPOSE FIX | §1 row; D-127 context; docs item 1 |
| 21 | Rule 3's premise wrong; refuses `org/.github` | readiness (Nit), critic (Nit) | PROPOSE FIX | §2.1 rule 3: `.` and `..` only, both forges |
| 22 | "Event as in 2.6" | readiness (Nit), critic (Nit) | PROPOSE FIX | "as in link step 2.7" |
| 23 | The new check-workspace texts not written out | readiness (Nit) | PROPOSE FIX | change 25 gives each string |
| 24 | Toast joining unspecified | readiness (Nit) | PROPOSE FIX | §2.3 step 8 `strings.Join` |
| 25 | A renamed GitHub repository (301) gets "try again" | readiness (Nit), critic (Nit) | PROPOSE FIX | 3xx → 422 "has moved" |
| 26 | A secondary rate-limit 403 reads as "give access" | critic (Nit) | DECLINE | indistinguishable without the response body, which the client never keeps (`github.go:324-335`); the rate window makes it rare; the docs list both causes |
| 27 | The timeout cannot be tested | critic (Nit) | PROPOSE FIX | `repoLinkTimeout` package var |
| 28 | `ss` never obtained | critic (Nit) | PROPOSE FIX | §2.3 step 1 |
| 29 | The count shown three times; the edge's `primary` property | critic (Nit) | PROPOSE FIX | block title carries no count; `primary` mentioned with A-5 |
| 30 | The cross-instance enforcement point (Brain Town scopes never overlap) | critic (Nit) | PROPOSE FIX | §0; D-127; docs item 6 |
| 31 | GitLab `internal` visibility | critic (Nit) | PROPOSE FIX | warning |
| 32 | Change 25 (`.claude/rules/qa-test-plan.md`) unverifiable by the lenses | readiness, security (note) | — | the lenses may not open `.claude/`; the author checks it at implementation |
| 33 | `gitlab.html` tells operators to clear a pin in the database | (follows from 4) | PROPOSE FIX | change 18 |
| 34 | Phase 3 "auth test" name | (author) | PROPOSE FIX | §4 note |
| 35 | Report naming deviates from the contract | critic (Nit) | PROPOSE FIX | recorded at the top of this report |

## Still open for the operator (not findings)

- §2.7 changes who may name a repository at creation: a non-admin creating a product must leave Repository empty.
- §2.2 step 3.4 amends D-114 (2): unlink then link becomes the admin's way to accept a new GitLab project at a path.
