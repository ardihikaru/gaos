# Repository task intake, review round 1

This round covered intake and issue publication before the operator added
branch selection and agent execution. The updated design needs a fresh pass
because it changes the workspace and dispatch scope.

| Lens | Blocker | Major | Nit |
| --- | ---: | ---: | ---: |
| Comprehension | 4 | 1 | 1 |
| Zoom-out | 1 | 3 | 1 |
| Critic | 2 | 5 | 0 |
| Readiness | 4 | 4 | 0 |

The reviewers paraphrased the first draft as one operator submission yielding
one GAOS Backlog card and one GitHub issue per selected repo, with durable
recovery after a partial or uncertain result.

| Finding | Lens and severity | Disposition | Revision |
| --- | --- | --- | --- |
| Exact issue content unavailable after restart | Comprehension B, Critic B, Readiness B | PROPOSE FIX | Store the immutable normalized payload with the receipt. |
| No way to reopen a receipt | Comprehension B, Zoom-out M, Readiness M | PROPOSE FIX | Link surviving cards to the receipt. Specify scoped retry and reconciliation routes before implementation. |
| Credential basename outside ignored paths | Comprehension B, Critic M | PROPOSE FIX | Use an existing ignored prod.pr-* path. |
| Immediate publication of uncommitted task event | Critic B, Readiness B | PROPOSE FIX | Stage events and publish after commit. Resolve uncertain acknowledgement with a durable read. |
| Source discriminator and dispatch boundaries missing | Comprehension B, Zoom-out M, Critic M, Readiness B | PROPOSE FIX | Use strict key parsing. New scope allows operator dispatch only and adds verified branch routing. |
| Receipt transitions and live recovery underspecified | Comprehension M, Critic M, Readiness M | PROPOSE FIX | Specify state transitions, gated claim, restart and audit. Complete transition table in expanded review. |
| Migration and schema unique keys unspecified | Readiness B | PROPOSE FIX | Reserve numbered migration and explicit unique receipt key in the implementation-ready revision. |
| Card workflow and first-use provisioning unclear | Critic M, Readiness B | PROPOSE FIX | Choose and document exact workflow ownership before implementation. |
| Repository persisted outside existing deduction mechanism | Zoom-out B, Comprehension N | PROPOSE FIX | Derive from a strict dedup key; keep publish state in the receipt. |
| Title may leave via Brain Town | Zoom-out M, Critic M | PROPOSE FIX | Export card ID as title for this source. |
| Two persistence shapes for one bounded request | Zoom-out N | PROPOSE FIX | Use one bounded aggregate receipt. |
| Missing deployment fail-closed contract | Readiness M | PROPOSE FIX | Require ArcadeDB and a dedicated credential and allowlist. Specify malformed config handling in expanded review. |
| Verification lacks precise QA and phase gates | Readiness M | PROPOSE FIX | Define exact route/DDL/QA allocations and review checkpoints before implementation. |

Isolation probe: the five review responses contained no planted marker. The
positive control returned its assigned standing-file marker. All planted edits
were removed before writing this report.
