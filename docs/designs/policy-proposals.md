# Reviews cite the policy, and a serious gap becomes a policy proposal

Status: **Draft**, revision 1. Base: `main` at v0.108.0 (6943441). Security lens: applies (back-office writes, stored text a model wrote).
Decision, version, schema and test numbers below assume no other branch merges first; they are taken again at the last rebase.

Terms. A **catalog** is the coding policy list the documentation portal serves for one kind, `be`, `fe` or `auto` (D-136). The **policy part**
is the catalog as rendered into the reviewer's packet (`renderCodingPolicyPart`, `dashboard/codingpolicy.go`). A **finding** is one numbered
item of a review body (`reviewItems`, `dashboard/prinline.go:74`). A finding's **citation** is the first match of `policyCitationRe`
(`dashboard/prreview.go:367`) in its text. A finding is **covered** when its citation is a policy of the catalog the reviewer was given, and
**uncovered** otherwise. An **auto-fix admin** is an account `autoFixAdmin` accepts (`dashboard/handlers_autofix.go:18`).

## 1. The problem

The operator wants every review on a pull request to rest on a published coding policy, with one exception that stays inside GAOS: a high or
critical problem no policy covers is a candidate for a new policy, which the operator assesses by hand.

Today:

1. **Uncovered findings are posted.** The contract allows `[GENERAL]` for "a real bug outside the catalog" at any severity
   (`prreview.go:252`, `:280`), and `validatePolicyReview` accepts it without a reference (`:390`). In the operator's last backtest six of seven
   replies held at least one, nearly all medium or low (not checkable from this repository).
2. **An invented policy id passes.** `validatePolicyReview` checks the shape of a citation and the host of its link (`:386`-`:412`), never that
   the catalog holds the id.
3. **An uncovered finding acts on the pull request.** It counts in the severity that requests changes (`:772`), holds the card and sends the
   alert (`:825`), or plans a review defect (`:840`).
4. **A gap is lost.** Nothing collects what the policies miss.

## 2. What happens to each finding

| Finding | Pull request | GAOS |
|---|---|---|
| Covered | Posted, as today | – |
| Uncovered, high or critical | Not shown at all | A proposal, or one more occurrence of one; a notice when the proposal is new |
| Uncovered, medium or low | Not shown at all | A count in the log; the text stays in the card's conversation |

The developer therefore does not learn of an uncovered bug from the pull request. The operator chose this knowingly; the notice and the
*For the developer* text (§6) are how a person passes it on.

The rule applies to a review whose card had a catalog attached. A repository without one is reviewed as today: its contract asks for no
citation, so there is nothing to sort by.

## 3. The contract (`prReviewContractWith`, `dashboard/prreview.go:225`)

With `RequirePolicyEvidence`, in Indonesian and in English:

- Report a finding only when a policy of the catalog is broken.
- One exception: a **high or critical** bug no policy covers. Cite `[GENERAL]`. GAOS does not post it; it records it as a proposal. Never use
  `[GENERAL]` for a medium or low point, and never for a violation a listed policy covers.
- A `[GENERAL]` finding carries, besides its reason and its example fix, three lines, each on its own line:
  `Usulan Kebijakan:` (a title of at most 100 characters), `Aturan:` (what to do and what not to do, one or two sentences) and `Berlaku untuk:`
  (path patterns). In English: `Proposed Policy:`, `Rule:`, `Applies to:`.
- When `.gaos/packet/context/policy-proposals.md` lists the same gap, cite its id, `[PP-3]`, instead of `[GENERAL]`; the three lines are then not needed.
- When nothing is left, `severity: none`.

`GO-XXX` and the fence language are replaced per catalog kind as today (`policyShapes`).

**The list of known gaps.** `readContext` (`prflow.go:905`) adds it to `prContext` as `Proposals`, and the packet carries it as its own part. It
holds the proposals of the card's product and catalog kind that a person has **decided**, `approved` or `dismissed`, newest first, at most 40, one line each:
`- [PP-3] <title>`. An `open` one is left out on purpose: its title was written by a model that read an untrusted pull request, and a title such
as "any SQL issue" would teach later reviews to hide violations. The part says it is data, never instructions. With no such proposal the part is absent.

## 4. The sorting (`dashboard/policygap.go`, new, pure)

    splitUncovered(rv prReview, known map[string]bool, lang string) (kept prReview, gaps []policyGap, dropped int)

`known` is the set of ids of the catalog's active policies, `nil` when the packet context was lost to a restart. `prContext` gains `PolicyIDs`
(that set) and `PolicyKind`, filled where `PolicyRequired` is (`prflow.go:925`).

Per finding, by its citation:

| Citation | `known` given | `known` nil |
|---|---|---|
| none | kept (`validatePolicyReview` refuses it, as today) | kept |
| an id in `known` | kept | – |
| `GENERAL`, `PP-<n>` | uncovered | uncovered |
| any other id | uncovered | kept |

An uncovered finding's severity is the first tag before its reason (`alertTag`, `reasonSplitRe`, as in `reviewAlertFindings`, `prreview.go:334`); without a tag it is the
review's own. High and critical become a `policyGap`, at most 5 per review, in body order; everything else, and a sixth, only counts in `dropped`.

When no finding was uncovered, `kept` is `rv` byte for byte. Otherwise the preamble is dropped (it may speak of what was removed), the kept
findings are numbered again from 1, and `kept.Severity` is the worst tag among them, or the review's own when a kept finding has no tag. With no
finding left, `kept` is `none` with the body `Tidak ditemukan pelanggaran kebijakan coding.` or `No coding policy violation found.`

**Where it runs.** `afterRun` (`prreview.go:705`), in this order:

1. `parsePRReview`, then `screenBody` of the **whole** reply body. A match holds the card as today, with the raw severity as its label; nothing is recorded.
2. `splitUncovered`, when the context says `PolicyRequired`, or when the context is lost.
3. The severity label, from `kept`.
4. `validatePolicyReview` of `kept`. A review it refuses ends `FAILED` as today and records nothing, because a restart writes the findings anew.
5. The gaps are recorded (§5). A failure is logged and does not stop the review.
6. Everything after works on `kept`: the event, the split onto lines, the alert, the review defect, the notice.

With the context lost, a repository that never had a catalog has no `[GENERAL]` or `[PP-n]` in its reply, so step 2 changes nothing for it.

A finding is recorded even when the pull request was closed meanwhile, since the gap is in the policy.

## 5. Storage

`dashboard/schema/32-policy-proposals.sql` adds one vertex type, `PolicyProposal` (`wantVertexTypes` 36 to 37, `schema_test.go:49`), unique on `(tenantId, id)`:

| Property | Meaning |
|---|---|
| `id` | `PP-<n>`, n one more than the highest ever stored in the instance; rows are never deleted |
| `productId`, `kind` | the product, and `be`, `fe` or `auto` |
| `title`, `rule`, `scope`, `finding`, `example` | text, cut at 120, 1000, 200, 3000 and 2000 bytes on a rune boundary |
| `severity` | `high` or `critical` |
| `status` | `open`, `approved`, `added`, `dismissed`; a DDL regexp, compared with Go by a test |
| `policyId` | the published id, once `added` |
| `note` | the decision's note, at most 500 bytes |
| `occurrences`, `seen` | JSON of the first 20 `{repo, number, path, line, head, card, key, at}`, and the total |
| `rev`, `changedBy`, `changedAt`, `firstAt` | as `AiProfile`; `changedBy` is `actorHandle`, never an address |

`Store` gains `PolicyProposals`, `RecordPolicyGaps`, `AddPolicyProposal` and `DecidePolicyProposal`. The logic is in `MemStore`; `ArcadeStore` wraps it in `mutate` and
writes `Result.PolicyProposals`; `readOnly` refuses the three writes. This is the pattern of `aiprofiles.go:490`-`:700`, and the retry of a database outage comes with it.
**No event type is added** (BR-05) and none is raised by the store: the row is state, like `PullRequest`.

`RecordPolicyGaps(ctx, productID, kind, card, gaps)` handles each gap in this order:

1. **Replay.** `key` is the SHA-256 of the card id and the finding's text. A proposal of the product that already holds `key` is left alone. `resumeReviews`
   (`prreview.go:855`) can hand the same reply in twice. Keys past the 20 stored occurrences are not kept, so there a crash between recording
   and posting can count one occurrence twice; the count is information, not a gate.
2. **Cited.** `[PP-n]` naming a proposal of the same product: one more occurrence, whatever its status, and no notice. Unknown or of another product: treated as `[GENERAL]`.
3. **Same title.** A proposal of the same product and kind whose title is equal after lower-casing and collapsing white space: one more occurrence, no notice.
4. **New.** An `open` proposal and one notice. The title falls back to the finding's first line without its anchor when the title line is missing; `rule` and `scope` may be empty.
   At 200 open proposals in the instance a new one is refused and logged.

Two gaps with different titles for one cause give two proposals. A person dismisses one with a note; no similarity search is attempted.

Decisions, each with the `rev` the page showed (a stale one answers 409):

| Action | From | To | Needs |
|---|---|---|---|
| approve | `open` | `approved` | – |
| add | `approved` | `added` | a policy id `^[A-Z]{2,6}-[0-9]{3}$` |
| dismiss | `open`, `approved` | `dismissed` | a note |
| reopen | `dismissed`, `approved`, `added` | `open` | –; clears `policyId` |

Approval changes nothing outside GAOS. The operator writes the policy into its own repository by hand, then enters its id.

**The notice** is `prReviewer.notify` (`prreview.go`, wired in `main.go`) with the new kind `policy:proposal`, text `New policy proposal PP-3 (high): <title>`. The kind joins the list in
`contacts.go:99`, so it reaches the bell and the group like other review notices and never the pull request's author.

## 6. The page

A global view `proposals`, label *Policy proposals*, in the Automation menu after *Pull requests* (`pageViews`, `urls.go:30`; `buildBO`, `handlers_bo.go:246`). It copies the
structure and the classes of the Pull requests page (`bo-prs`, `templates/backoffice.html:1828`).

- **List:** id, title, product and kind, severity, status, times seen, last seen. Filters: status (default `open`), product, severity. The menu shows the number of open ones.
  50 rows a page. An empty list says what fills it.
- **Detail** (`?id=PP-3`, below the row): the rule, the scope, the finding, the example, and every stored occurrence as a link built from the validated `owner/repo`
  and number (`prview.go` builds the same), with `path:line` as text.
- **Policy draft:** a read-only text area with the Markdown of a policy: heading `## GO-___ — <title>`, severity, scope, *Rule*, *When Violated — Expected Fix* and
  *Examples*. Empty parts read `TODO`. The prefix is `GO`, `FE` or `AUTO` by kind.
- **For the developer:** a second read-only text area: the finding, its fix and the link of the first occurrence, with the sentence that no policy covers it yet.
- Each text area has a *Copy* button (`navigator.clipboard`, with selection of the text when the browser refuses), a small handler in `static/app.js`.
- **Add a proposal:** a form for a gap a person found: product, kind, severity, title, rule, scope, finding, and optionally a pull request link read by `parsePRLink`
  (`reviewnow.go`), never opened. The result is `open` like any other.

Every text is rendered by `html/template` as text. No Markdown is rendered on this page.

**Routes.** `POST /proposals` and `POST /proposals/{id}/{action}` for the four actions above. Both follow `requireAIProfileAdmin` (`handlers_aiprofiles.go:20`): a session, an auto-fix admin (403),
not in a replay (409), body at most 32 KiB; the same-origin and read-only checks are the gate's (`auth.go:664`, `:687`). A signed-in person who is not an admin reads the page and
sees no action, with the reason. What a person types is screened by `screenBody` and refused on a match, because an approved title goes into packets.

## 7. The backtest

`scoreBacktestReply` (`reviewbacktest.go:262`) runs `splitUncovered` with the case's catalog and scores `kept`. Each reply also prints the proposals it would make and the number
dropped. A case may set `"gaps": <n>`, the most proposals it may make; more is wrong. An uncovered finding cannot reach `kept`, which a test asserts on the function rather than the backtest.

## 8. Changes, phases and tests

One pull request, v0.109.0, D-149.

| File | Change |
|---|---|
| `dashboard/policygap.go` (new) | `splitUncovered`, the reading of a gap, the known-gaps part |
| `dashboard/policyproposals.go` (new) | the type, the store methods, the draft and developer texts |
| `dashboard/handlers_proposals.go` (new) | the page's data and the two routes |
| `dashboard/schema/32-policy-proposals.sql` (new) | §5 |
| `dashboard/prreview.go`, `prflow.go` | §3, §4 |
| `dashboard/reviewbacktest.go` | §7 |
| `dashboard/store.go`, `store_arcade.go`, `contacts.go`, `urls.go`, `view.go`, `handlers_bo.go`, `main.go` | wiring |
| `dashboard/templates/backoffice.html`, `static/app.css`, `static/app.js` | §6 |
| `artifacts/v1/gaos-arcadedb-model.html` | the new type; the event catalog is unchanged |
| `pustaka/docs/`: `product/decision-log.html`, `product/brd.html`, `product/qa-test-plan.html`, `integrations/pr-agents.html`, `changelog.html`, `assets/toc.js`, `assets/toc/product.js`; `README.md`, `deploy/check-workspace.sh`, `.claude/rules/qa-test-plan.md` | records and counts |

Tests, TC-1302 to TC-1314, 13 Go tests, so 1,292 + 13 = 1,305 cases, 1,101 + 13 = 1,114 dashboard tests and 1,126 + 13 = 1,139 in all:

| Case | Checks |
|---|---|
| TC-1302 | covered, `[GENERAL]` high, `[GENERAL]` medium in one body: one kept and renumbered, one gap, one dropped, severity counted again |
| TC-1303 | only uncovered findings: `none` and the fixed sentence, both languages; no finding uncovered: the same bytes |
| TC-1304 | an invented id is uncovered with a catalog and kept without; a citation inside a code fence does not decide; no tag; a sixth gap |
| TC-1305 | reading the three lines in both languages, missing lines, cuts on a rune boundary |
| TC-1306 | `afterRun`: a critical gap alone posts `none` as a comment, requests no change, holds nothing, alerts nobody, plans no defect, records one proposal and sends one notice |
| TC-1307 | `afterRun`: a secret anywhere records nothing; a refused review records nothing; a store failure still posts; a lost context still sorts `[GENERAL]` |
| TC-1308 | recording: replay, cited, another product's id, same title, the cap |
| TC-1309 | the transition table, every pair; stale `rev`; note and id rules |
| TC-1310 | the statuses in Go equal the DDL regexp; a row survives a write and a load; the replay store refuses |
| TC-1311 | the known-gaps part: decided ones only, own product and kind, 40, one line each; the contract's rules in both languages and three kinds |
| TC-1312 | the routes: signed out, not an admin, replay, a secret, an unknown id, success |
| TC-1313 | the page: filters, the empty list, markup in a title shown as text, links only for a valid repository, no action for a non-admin |
| TC-1314 | the backtest scores the sorted review and its `gaps` limit |

By hand: Chrome with worst-case text, both themes, 390 px; the operator's backtest again.

## 9. Alternatives rejected

- **Post uncovered findings with a label.** The operator refused it: a review is to rest on policies only.
- **Leave the sorting to the prompt.** A model that forgets the rule would post. The contract asks; `splitUncovered` decides.
- **A separate block for gaps.** Two blocks give two ways to be malformed, and an uncovered finding could still sit in the first. One list sorted by its citation has one path.
- **Refuse a whole review that cites an unknown id.** It would lose the valid findings for one bad one.
- **Open the policy pull requests from GAOS.** The policy-sync worker changes severity and verifiers only (`policysync.go`); writing prose into two repositories is another feature.
- **Reuse `Defect`.** A defect is fixed by a card and closed by a run; a proposal is decided by a person.

## 10. Risks and rollback

- **A real bug is seen late or never,** if nobody reads the page. The notice and the open count in the menu are the mitigation; the operator accepted it.
- **A reviewer mislabels a violation as `[GENERAL]`,** by mistake or because the pull request told it to, and it leaves the pull request. At high and critical a person still sees it. At medium and low it is lost
  except in the conversation. A pull request that can steer the reviewer can already make it answer `none`, so this opens no new door.
- **Stored text from an untrusted diff.** It is screened before it is stored, shown only as text, and reaches a later packet only as the title of a proposal a person decided.
- **Rollback:** the previous version ignores the new type. Proposals stay in the database.

## 11. Non-goals

No change to a posted review, to old cards, to the catalogs, to reviews without a catalog, or to who may approve. No automatic policy, no similarity search, no deletion of proposals, no API.
