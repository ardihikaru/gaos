# The two builder agents follow the coding policy

**Status:** Draft
**Decisions:** D-169 (the unit-test builder), D-170 (the automation script builder's repository)
**Date:** 2026-12-25

## 1. The problem

GAOS plans work for two agents that write tests. Neither is held to a coding policy by GAOS.

**The unit-test builder** (role `unit-test`). A merged pull request plans a card "Unit tests for
repo#n" (`dashboard/prflow.go:106`) while the product's unit-test creator is on (D-151, off by
default). Root cause, found by reading the path of that card:

1. The packet has no source. `prPacketParts` answers nil for every role but a PR reviewer
   (`dashboard/prreview.go:542`), and the packet hook adds parts only for the reviewer, the test
   planner and the automation planner (`dashboard/main.go:736`). The agent gets a title.
2. The packet has no policy. The coding policy enters only through `prContext.CodingPolicyMD`,
   which is the reviewer's (`dashboard/prreview.go:555`).
3. The turn has no output contract. `contractsForWith` has no branch for the role
   (`dashboard/adapter_aimanager.go:255`), so it gets the generic handoff.
4. Nobody reads the reply. The after-run hook only sends a notice when the card failed
   (`dashboard/main.go:751`). The card waits in Review with prose.

So the agent cannot write a test, and cannot follow a policy.

**The automation script builder** is the QA tool's job; GAOS asks for it (`qaJobRunner.start`,
`dashboard/qajobs.go:349`) and its automation planner writes the catalog file
(`openCatalogPR`, `dashboard/automationplanner.go:568`). Both take the repository from
`AutoFix.AutomationRepos[0]`. The repository kind `automation` ("Automation only", D-166) only
chooses the reviewer and its policy; D-166 says it does not choose where specs are written. A
product can therefore build specs in a repository that is marked as backend, and whose pull
requests are then reviewed against the backend policy.

## 2. The unit-test builder

New file `dashboard/unitbuilder.go`; type `unitBuilder{st, flow, src, w, tokens, notify, logf}`,
where `flow` is the pull-request flow (its reads and `policyFacts`), `src` the read client
(`codeSource`), `w` the `forgeWriter` of the fix path and `tokens` what `autoFixPreconditions` needs.
It acts only on cards for which `isUnitTestCard` holds (`dashboard/agentswitch.go:40`).

### 2.1 Before the turn: build the context, or refuse

`warm(ctx)` runs on the auto-fix ticker next to `prWarm` (`dashboard/autofix.go:345`), outside every
lock. It takes each `ready` or `pending` unit-test card with no cached context, at most 5 cards per
pass, and does this in order. "Blocks" is `ResolvePRCard(BLOCKED, <reason>)`; a person moves the card
to Ready to try again.

| # | Step | Outcome |
|---|---|---|
| 1 | The creator is off | skip (the card is cancelled by the switch) |
| 2 | `autoFixPreconditions(af, tokens)` fails, or the repository is not in `AutoFix.TargetRepos` | blocks `unit-test-no-target: ` + why. No paid turn is spent on tests that cannot be published. |
| 3 | Read the pull request and its files | class `token` (401, 403, 404) blocks `unit-test-source-unreadable`; any other error is retried at the next pass |
| 4 | It is not merged, or `prSourceRefused` names it | blocks `unit-test-not-merged` / `unit-test-<fork or stranger>` |
| 5 | Pick the sources: changed files that are not removed, end in `.go .ts .tsx .js .jsx`, are not a test (2.3), generated or vendored (`prsize.go`'s rule) or forbidden (`pathForbidden`) | none: `DONE`, reason `no source file to test`. This also ends the card of the builder's own merged pull request, which holds tests only, so there is no loop. |
| 6 | Read the policy: `flow.policyFacts(owner, repo, role)`, `role` from `classifyReviewer` | unreadable: wait (`policyWaits` says it once). A catalog client is configured but no kind applies: blocks `unit-test-no-policy: set the kind of the repository`. No client on this instance: go on without a policy. |
| 7 | Read the head of the branch the pull request was merged into (`w.head`), then at most 6 sources at that commit, 32 KiB each and 96 KiB in all, in the order of most added lines; and for each the test file with the conventional name, if there is one (at most 3) | a source that is gone or too large is left out and named; none left: `DONE`, `no source file to test` |

Then the context is cached in a bounded in-memory map like `prContextCache` (64 entries), and
`apiContextReady` (`dashboard/bundles.go:258`), which every dispatch path asks, admits the card. A
restart loses the map; the next pass builds it again.

### 2.2 The packet and the contract

Two parts join the packet, screened by the egress pass like every part:
`.gaos/packet/context/unit-tests.md` (title, description, diff by `renderDiffN`, the sources, the
existing tests; all marked as data) and the coding policy at the path the reviewer already uses
(`codingPolicyPacketPath`).

`contractsForWith` gains a branch for role `unit-test` when the packet holds `unit-tests.md`. The turn
ends with one block tagged `gaos-unit-tests`, then the handoff:

```
{"summary":"one line","skip":"","policies":[{"id":"XX-101","how":"one line"}],
 "newFiles":[{"path":"pkg/a/b_test.go","content":"..."}]}
```

The contract says: new test files only; test the changed behaviour, one failing path at least where
the code has one; follow every policy that applies to test code and cite only ids the packet lists;
nothing was run, so claim nothing; `skip` with a reason instead of files when no test is worth adding.

### 2.3 After the turn: check, then a draft pull request

`afterRun` runs for a unit-test card in Review. Under a per-card claim it re-reads the product and
repeats steps 1, 2 and 6 of 2.1, because settings may have changed. A missing or malformed block
blocks `unit-test-unreadable`. `skip` ends the card `DONE` with the reason. Then `checkUnitTests`, pure:

- 1 to 3 files, at most 32 KiB each and 400 lines together; every path passes `fixPathOK`, is not
  forbidden and does not exist at the head;
- every path is a test: it matches `AutoFix.TestGlobs` and has a test's name (`*_test.go`,
  `*.test.*`, `*.spec.*`), and lies in the folder of a changed source or its `__tests__`;
- no line over 400 characters, no bidirectional character, no secret (`screenBody`);
- Go (stdlib `go/parser`): it parses; its package is a source's, or that name with `_test`; it has a
  `TestXxx(t *testing.T)` and each one can fail (it calls a method of `t`, passes `t` on, or uses
  `assert`/`require`); no `TestMain`, `init`, `Skip`, `os/exec`, `syscall` or `unsafe`. It is committed as
  `go/format` prints it;
- TypeScript and JavaScript: it has a `test(` or `it(` and an `expect(`; no `.only`, `.skip`, `.todo`,
  `@ts-ignore`, `@ts-nocheck`, `eslint-disable`, `any` type or `child_process`.

A failure blocks `unit-test-refused: <what>`. Policy ids the catalog does not list are left out of the
pull request and counted in the log; an invented id is never shown.

Publishing reuses the fix path's calls in its order (`dashboard/autofixpr.go:269`): CI secrets check,
switch re-read, `commitFiles` with `writeKindFix` on `gaos/fix-unit-tests-<n>-<8 hex of the card key>`
and the card key as trailer, `findPR`, switch re-read, `createPR` (always a draft) against the branch
the pull request was merged into, labels `ai-assisted` and, on GitHub, the unit-test worker label. A
branch this run created is deleted when the pull request fails. The body is `renderPRBody` with the
product's template; its limits slot carries the counts, the cited policies and "GAOS did not run these
tests". The card ends `DONE`, `draft pull request <url>`; the notice is kind `fix:pr`.

At boot, cards in Review whose stored reply holds a `gaos-unit-tests` block go through `afterRun` once
more. Every step is idempotent: the branch is adopted only by trailer and tree, and an open pull
request of the branch is reused.

The tests are held to the policy a second time when a person marks the draft ready: that opens the
normal review with the same catalog.

## 3. The automation script builder's repository

**The effective kind.** `repoKindFor` (`dashboard/repokinds.go:39`) answers the stored kind; when there
is none and the auto-fix form lists the repository as automation without a directory
(`automationOnly`), it answers `automation`. That is what `automationRepo` already treats as
automation, so no reviewer or policy changes. `repoKindViews` uses it, so the product page shows
"Automation only" with no write and no migration.

**The lock.** New `automationTarget(m Master) (repo, why string)` in `dashboard/monorepo.go`:

1. the linked repositories whose effective kind is `automation`: `AutomationRepos[0]` if it is one of
   them, else the first linked;
2. else `AutomationRepos[0]` when it has an automation directory (D-116, a monorepo);
3. else none, `why` = `no repository of kind "Automation only" is linked to this product; set the kind on the product page`.

Every place that read `AutomationRepos[0]` reads it: the planner's context and catalog write
(`automationplanner.go:281, 581, 794, 823`), the card index (`cardrepo.go:224`) and the page
(`prview.go:296`). The catalog write passes that one repository as its allowed list.
`prRepos` (`dashboard/pullrequests.go:131`), which says whose pull requests a QA row may name, answers the
listed automation repositories plus this one, so a repository locked by its kind alone gets its rows.
`qaJobRunner.start` asks it for `create` and `update`, before the planner is asked and before the QA tool
is called: none blocks the card with `why`. A `run` writes nothing and is not gated.

The product page marks the repository the builder writes in with the line "The automation script
builder writes here", and the kind guide's sentence that the kind does not choose is replaced.

The QA tool keeps its own setting of the automation repository; GAOS cannot change it (non-goal).

## 4. Files

| File | Change |
|---|---|
| `dashboard/unitbuilder.go` | new: 2.1 to 2.3 |
| `dashboard/unitbuilder_test.go` | new |
| `dashboard/adapter_aimanager.go` | the contract branch |
| `dashboard/bundles.go`, `dashboard/autofix.go`, `dashboard/main.go` | readiness, the pass, the wiring |
| `dashboard/agentswitch.go`, `dashboard/contacts.go` | the switch's and the notice's sentence |
| `dashboard/repokinds.go`, `dashboard/monorepo.go` | the effective kind, `automationTarget` |
| `dashboard/automationplanner.go`, `dashboard/cardrepo.go`, `dashboard/prview.go`, `dashboard/pullrequests.go`, `dashboard/qajobs.go` | the lock |
| `dashboard/handlers_bo.go`, `dashboard/view.go`, `dashboard/templates/backoffice.html` | the page |
| `dashboard/automationtarget_test.go` | new |
| `pustaka/docs/**`, `README.md`, `deploy/check-workspace.sh` | decisions, rules, register, changelog, counts |

No event type, task status, schema statement, setting or CSS class is added.

## 5. Risks

- **Prompt injection.** The diff and the description are written by others and reach an agent whose
  output is committed. The output can only be new test files beside changed sources, on a `gaos/fix-`
  branch, in a draft. CI runs those tests; the operator's CI statement and the workflow check (no
  secrets on that branch) are preconditions, as for a fix.
- **A product stops building specs.** One whose automation repository is not linked, or has another
  kind, now gets a blocked card with the reason. That is the lock.
- **The tests may not compile or may fail.** GAOS runs nothing. The draft and its text say so.

## 6. Alternatives

- *Make the unit-test card a defect and use the fixer.* The fixer needs a defect with a verdict and at
  least one record per card; its caps (120 test lines) and edits are for a fix. Rejected.
- *Give the agent a repository checkout* (the repository task of `docs/designs/repository-task-pr.md`).
  It could run the tests, but it needs a light worker on another machine and a new permission. Later.
- *Store the kind at boot for listed repositories.* A migration with a mark, for a value that can be
  computed. Rejected.

## 7. Non-goals

Switching the unit-test creator on; a repair turn; running the tests; the QA tool's own prompts and
gates (its repository has its own change); choosing between two automation repositories.

## 8. Checks

Each row of 2.1's table, each bullet of 2.3, the packet with and without a policy, the contract, the
draft's body and labels, a restart between reply and pull request, the switch turned off before the
commit and before the pull request, the loop guard, the effective kind, the three branches of
`automationTarget`, and a create, an update and a run without a target.
