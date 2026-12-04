# Review round 1: notify-links-contacts-automation-planner (v1)

Five zero-context lenses reviewed v1:
- comprehension;
- critic;
- readiness;
- security;
- zoom-out.

This file records each finding's title and severity, and the author's triage. The reports were
returned as text and are summarised here, not quoted whole.

**Isolation note.** Two reviewers (critic, readiness) reported that the harness attached
`.claude/CLAUDE.md` to their context when they read under `pustaka/docs/`. Neither opened it, and
neither used it.

**Totals:**

| Lens | Blocker | Major | Nit |
|---|---|---|---|
| Comprehension | 2 | 11 | 5 |
| Critic | 4 | 13 | 5 |
| Readiness | 3 | 18 | 4 |
| Security | 5 High | 3 Medium | 5 Low |
| Zoom-out | 0 | 7 | 6 |

## Triage

Findings that several lenses raised appear once, with every lens that raised them.

| Finding | Lenses | Severity | Disposition | Note |
|---|---|---|---|---|
| Auto-fill shows and stores a tracker number (BR-63) | sec, critic, comp, ready | Blocker | PROPOSE FIX | v2 §6.3: a contact's destination may be `tracker`, which is resolved at send time. No number reaches a page or storage. BR-63 is unchanged. |
| The tracker datalist is visible to every account | sec, critic, ready | Blocker | PROPOSE FIX | v2 §6.4: `People` is filled only for auto-fix admins. |
| Any account can make itself the default recipient | sec, critic | Blocker | PROPOSE FIX | v2 §6.3: every contact write is admin-only (403). This is part of BR-68. |
| The catalog push skips the workflow-secrets check | sec, critic | Blocker | PROPOSE FIX | v2 §7.6 step 5 runs `ciSecretsRisk`, as auto-fix does. |
| Untrusted text reaches a spec that runs before anyone approves it | sec | Blocker | PROPOSE FIX | v2 §7.5: every outcome keeps the e2e card BLOCKED until a person releases it. The note is stripped. The QA tool's approval stays. |
| BR-60 forbids writing to the automation repository | critic | Blocker | PROPOSE FIX | v2 §9 amends BR-60 to point at BR-67. |
| `ResolvePRCard` cannot move a card to READY | critic, ready | Blocker | PROPOSE FIX | v2 never moves the card to READY. The card stays BLOCKED with the planned case. |
| The planner's context is in memory only | critic | Blocker | PROPOSE FIX | v2 §7.3: `plannerCtx`, a `plannerPass` rebuild, and a gate in `apiContextReady`. |
| §4.2 card auto-open does not match the board | comp, ready, zoom | Blocker | PROPOSE FIX | Dropped. `/c/` redirects to existing pages (v2 §5). |
| No change list, phases or checks | ready | Blocker | PROPOSE FIX | v2 §10. |
| The catalog branch is refused by `createRef` | ready, sec | Blocker | PROPOSE FIX | v2 §7.6: a separate `createCatalogRef`, and a test that the two prefixes do not cross. |
| The catalog-rules source is undecided | ready, zoom | Blocker | PROPOSE FIX | The knowledge source is dropped. The product's Blueprint `custom` policy loads in the workspace (v2 §7.3 item 5). |
| A missing login goes to the default recipient | zoom, comp, critic, ready, sec | Major | PROPOSE FIX | v2 §6.2: `whoFor` returns a `personless` value. Only a QA run's defects are personless. A failed lookup goes to the group. |
| Review defects never send `defect:complex`; unit defects have a person | critic | Major | PROPOSE FIX | Unit defects resolve to the commit author. The review-defect path serves `fix:pr` and the other kinds. TC-923 covers the table. |
| `/c/` returns JSON when the user is signed out | critic, ready, comp | Major | PROPOSE FIX | Added to `pagePatterns`. |
| `validTaskID` does not exist | comp, ready, sec | Major | PROPOSE FIX | v2 defines `cardIDPattern` and looks the card up in the store. |
| Third link versus the two-link rule | zoom, critic, ready | Major | PROPOSE FIX | BR-68 allows at most three link lines, of two kinds. |
| Counts wrong (decision log, TC) | zoom, comp, critic, ready | Major | PROPOSE FIX | Recounted against `fe5809f`. TC-916…931. |
| `ApplyBundleLinks` misdescribed | comp, critic, ready | Major | PROPOSE FIX | v2 §3.1 is corrected. #5026 is listed in §12. |
| The extractor accepts any dashed word | critic | Major | PROPOSE FIX | The code shape needs a dash and a digit. The assumption is recorded in D-110. |
| `automation:planned` reaches the first committer | comp, ready | Major | PROPOSE FIX | `automation:` added to the author branch. |
| The planner's `cases` duplicate the test planner | zoom | Major | PROPOSE FIX | Dropped. |
| The QA tool's `update` mode is out of scope | zoom | Major | CONTEST | The operator asked for the planner to "create new/update automation script". The mode stays, behind a capability. Execution still needs a person's release and the QA tool's approval. |
| The handoff skips the tracker write-back | critic | Major | PROPOSE FIX | The handoff calls `afterDone` with zero counts. |
| Unbounded Opus spend and shared caps | critic, sec | Major | PROPOSE FIX | `GAOS_PLANNER_DAILY` (default 10). An `automation/` key never counts toward `bundleMaxPlanners`. |
| The model is hard-coded; BR-36 | critic, comp | Major | PROPOSE FIX | Added `GAOS_MODEL_AUTOMATION_PLANNER`. The BR-36 exception is recorded in D-111. Antigravity is stated. |
| The write token's scope | sec, critic | Major | PROPOSE FIX | The class `catalog-token-refused`, a rollout step, and a D-111 note. |
| Title and summary are not screened; repository visibility | sec | Major | PROPOSE FIX | `stripBR53` and `stripBidi` are applied. `repoPrivate` refuses a public repository. |
| Trigger (a)'s context and bundle key undefined | comp, ready | Major | PROPOSE FIX | v2 §7.2 and §7.3 define the source, the key and the id hash. |
| `source:pr` is not in the label vocabulary | ready | Major | PROPOSE FIX | No label. The planner is gated by assignment. |
| The case fields the planner needs do not exist | ready | Major | PROPOSE FIX | Named: `Scenario`, `Implemented`, `EffectiveStatus()`, `Total`. |
| Number normalisation breaks group ids and assumes Indonesia | ready, critic, zoom | Major | PROPOSE FIX | The suffix is checked first. A leading 0 is refused, not rewritten. |
| The Contacts page is underspecified | ready | Major | PROPOSE FIX | v2 §6.4 and §6.5 give the full form and the kind table. |
| The e2e card is stranded on most outcomes | ready | Major | PROPOSE FIX | v2 §7.5 has an outcome table. |
| Undefined terms | comp | Major | PROPOSE FIX | Glossary added (v2 §0). |
| Implementation started before approval | critic, sec | Major | ACCEPT | Phase 1 (the task-code bug fix) and the link change were drafted during the review and revised to v2. The operator asked for the change end to end. |
| Anchors off by a few lines | comp, critic, ready | Nit | PROPOSE FIX | Re-anchored to `fe5809f`. |
| Use `d.FixTask` and `d.Repo` | zoom, critic, ready | Nit | PROPOSE FIX | Done. |
| One kind list | zoom | Nit | PROPOSE FIX | `notifyKinds` is derived from `notifyKindDocs`. |
| Reuse the reason format | zoom, comp, sec | Nit | PROPOSE FIX | `qa-planned case:<code> mode:<mode>`, anchored and re-checked against the catalog. |
| Duplicate catalog pull requests | critic | Nit | PROPOSE FIX | The branch comes from the epic code, and `findPR` runs first. |
| An empty Notify-on selection means everything | critic | Nit | PROPOSE FIX | "Everything" is an explicit `*` value, and none ticked also means everything. That is stated, not a trap. |
| An "All products" contact sees every product's repositories | sec | Nit | ACCEPT | Recorded in D-109. |
| Any pull request starts an Opus run | sec | Nit | PROPOSE FIX | Covered by `GAOS_PLANNER_DAILY`. |
