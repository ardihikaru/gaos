# A policy proposal gets its series, its number and the policy repository's format

Status: **Built**, revision 3, 2026-12-23. The operator asked for it on 2026-12-23 and asked for it to be built, merged and deployed in one go; this document is reviewed before the code, and its open points are listed in §8.
Numbers claimed: D-157, TC-1391 to TC-1398, v0.117.0. They are taken again at the last rebase.

Words used here:

- **Proposal**: a `PolicyProposal` (`dashboard/policyproposals.go:78`), such as PP-2: a serious problem that a review found and that no coding policy covers. Its page is `/app/proposals?id=PP-2` (D-152, `docs/designs/policy-proposals.md`).
- **Kind**: which policies it belongs to: `be` (ids `GO-…`), `fe` (`FE-…`) or `auto` (`AT-…`).
- **Policy repository**: the GitHub repository that holds one kind's policies. The operator has three.
- **Index**: `policies/index.json` in a policy repository. It lists every policy with `id`, `series` (`GO-600`), `series_name`, `title`, `summary`, `expected_fix`, `scope`, `status`, `source_file`, and for Go `docs_path`.
- **Series**: a group of a hundred numbers with one file: `GO-600` is `policies/600-storage-sql.md` and holds GO-601 to GO-606 today.
- **Draft**: the Markdown on the proposal's page that a person copies into the policy repository (`proposalDraft`, `dashboard/handlers_proposals.go:279`).

## 1. The problem

The draft is headed `GO-___`, so a person looks up the series and the next number by hand. It also does not have the repositories' format. Their generator (`scripts/policy-index.py`) refuses a frontend or automation policy without its `<a id="fe-807"></a>` line, a *Source* line and a *Detection Cue* section; the draft has none of them, and writes "Docs Anchor", which only the Go repository uses.

The operator asked for: (1) the same format as the three repositories; (2) the series followed automatically; (3) the next number set automatically, and a **Sync** button that reads the repository and finds it.

## 2. What the operator sees

A block **Policy number** on the page of a proposal that is open or approved, above *Decide*:

```
Policy number
GO-607   recommended, not saved yet
[ GO-600 — Storage Layer & SQL Patterns · next GO-607 (recommended) v ]  [ Sync ]
Closest policy: GO-603 — <title>. Check the series: GAOS compares words and paths only.
Read from acme/golang-coding-policy, 3 minutes ago.
```

- **Sync** (auto-fix admins) reads the index again, takes the chosen series, and **saves** the number on the proposal. The first Sync uses the recommended series unless the person chose another. Afterwards the block says "saved".
- **Approve** saves a number too when the proposal has none: for the series chosen in the block, from an index read at that moment. An approved proposal so has its number without another click. If another number than the shown one is saved, the answer says so. When the index cannot be read, approving still works and the answer says that the number is missing.
- Another proposal never gets a number that is saved on this one.
- When a saved number is found published, Sync **changes nothing** and the block shows the published title: "GO-607 is published now: "…"." with two choices: **It is this policy**, which marks an approved proposal as added under that number, and **Take the next number**. GAOS does not guess, because a draft is edited before it is published. An equal title is said to be equal.
- The field of **Mark as added** holds the saved number; the person can change it.
- The draft uses the number, and below it stands where the text goes: the end of the series file, with a link, and that the index is regenerated as that repository's README says.
- Without a configured repository: "GAOS does not know the repository of the frontend policies. Set `GAOS_POLICY_REPOS`." The draft then has `FE-___`, as today. When GitHub cannot be read, the block says that, and a saved number stays.

## 3. How it works

### 3.1 Which repository

`GAOS_POLICY_REPOS`, such as `be=acme/golang-coding-policy,fe=acme/fe-policy,auto=acme/e2e-policy`: a comma list of `kind=owner/repo`. The owner fits `^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`, the repository `^[A-Za-z0-9._-]{1,100}$` and is not `.` or `..`. An entry that does not fit is ignored and logged by its kind. For `be` without an entry, `GAOS_POLICY_SYNC_GITHUB_REPO` is used, under the same pattern; it already names the same repository. The setting is passed by `deploy/stacks/compose.prod.yaml`, empty by default. The names are never taken from a pull request, a proposal or an index.

### 3.2 Reading the index

One GET of `/repos/{owner}/{repo}/contents/policies/index.json` on the default branch, with the existing GitHub **review** client (`ghc`, `dashboard/main.go:474`), at most 1 MiB decoded, 8 seconds. The write token is never used for this, although the policy-sync worker reads the Go repository with it: whether the review token can read the three repositories is therefore **not proven**, and is checked at the deploy (§8). On a 401, 403 or 404 the block says "The GitHub review account cannot read acme/fe-policy." Without a client it says that GitHub is not configured. `fileAt` is not used, because it stops at 64 KiB and the indexes have 110 to 126 KB. No new token and no write.

An index is kept in memory for one hour; Sync always reads. Opening a proposal's page uses the kept one, and reads when there is none, with 4 seconds; after a failure the page does not try again for a minute. Requests for one kind share one read, which has its own 8 seconds and does not end with the request that began it; each request waits only its own time. A failed Sync starts the pause too, and Sync itself ignores the pause.

The index is another repository's text and is not trusted. An entry counts only when its id fits `^(GO|FE|AT)-[1-9]\d\d$` with the kind's own prefix and its number is not a multiple of 100; the series is computed from the id, never read from the entry. A `source_file` counts only when it fits `^policies/[1-9]00-[a-z0-9-]+\.md$` and its digit is the series', a `docs_path` only when it fits `^[a-z0-9-]+(/[a-z0-9-]+)*\.html$`. Names and titles are cut to one line of at most 120 bytes with the invisible characters removed (`policyLineText`). At most 900 entries. An index with no valid entry is an error, and the kept one stays.

### 3.3 The next number

For a series: the highest number in the index, **deprecated policies included**, plus one; while a proposal other than this one holds that id, one more. A proposal holds its saved number while it is open or approved, and its published one when it is added. Numbers below the highest are never offered, even when they are free: a retired policy may have been removed, and the repositories forbid using an id again. Above 99: "This series is full", and nothing is saved.

When a saved number is free it is kept, so pressing Sync twice changes nothing. Two proposals never get the same number, because the choice and the save happen under the store's lock (§3.5). A number that another person's open pull request in the policy repository uses is not seen; the block does not claim otherwise, and the repository's own check refuses a duplicate. The next Sync after the merge moves on.

### 3.4 The recommended series

A comparison of words and paths, with no AI call:

- Words: split at capitals, lower-cased, letters and digits, at least three, starting with a letter.
- Each series *s* is one document: its name's words six times, and once each word of every policy's title, first 1,000 bytes of summary and first 400 of expected fix (once per policy). `tf(w,s)` is a word's count in it, `len(s)` the document's length, `df(w)` the number of the *M* series that have the word.
- The query is the proposal's title twice, its rule and its label; `c(w)` is a word's count and `q(w) = 1 + ln c(w)`.
- `text(s) = sum over w in both of q(w) * ln((M+1)/df(w)) * ln(1 + 300*tf(w,s)/len(s)) / sum over all w of q(w)`
- `path(s)`: for each policy, the most equal leading folders between any of its scopes and any path of the proposal (*Applies to* and the places it was found). A policy's path loses its first part, the repository; the proposal's loses it only when that is a repository's name (§3.6). Folders end at the first part with `*`, `{` or `.`. The mean of the three best policies, or of all when there are fewer.
- `score(s) = text(s) + 0.25 * path(s)`. The best score is recommended; an equal one goes to the lower series. A best score of 0 recommends nothing.

Measured with the built code by hiding each real policy and guessing its series: Go 77 % right, and 91 % within the best two; frontend 54 % and 70 %; automation 55 % and 69 %. So it is **a suggestion**: the list shows the best two first, the page says what was compared and names the closest policy, and a person can choose any series. An index's words can only change this order. When nothing matches, no series is recommended, no number is shown, and the person chooses.

### 3.5 What is stored

Two properties on `PolicyProposal`: `draftId` (`GO-607`) and `draftAt` (when it was saved). Both `IF NOT EXISTS`; an older GAOS ignores them. The series follows from the id. A new store method:

`NumberPolicyProposal(ctx, id, rev, index, series, next, actor)`: under the lock, checks the revision, that the proposal is open or approved and that the series is in the index. It keeps a saved number of that series, free or published; `next` (the button *Take the next number*) makes it leave a published one. Otherwise it takes §3.3's. It writes only a change. In a replay it is refused like the other writes.

`DecidePolicyProposal`: *add* and *dismiss* clear `draftId`; *reopen* does not. *Add* refuses an id that is saved on another open or approved proposal, and names that proposal; one published policy may still answer two proposals. *Approve* does not take a number itself: its form also sends the chosen series and the number that was shown. The handler approves, then reads the index with 4 seconds and calls `NumberPolicyProposal` with the revision of the first answer. It joins the two answers into one: the later floor, both lists of events and proposals, and one sentence for the person. When the second write fails, the approval stands. *It is this policy* is the existing *add* with the saved number.

The page's GET writes nothing.

### 3.6 The draft's format

| Part | Go | Frontend, automation |
|---|---|---|
| Before the heading | `---` and an empty line, which separate it from the policy above | the same, then `<a id="fe-807"></a>` |
| Heading | `## GO-607 — <title>` | `## FE-807 — <title>` |
| `- **Severity:**` | `` `blocker` `` for high and critical | the same |
| `- **Violation Severity:**` | the proposal's | the same |
| `- **Verifiers:**` | `_Unverified_` | the same |
| `- **Scope:**` | each path in backticks (commas inside `{…}` do not split), with the repository's name in front when it has none (below) | the same |
| Last line of the list | `- **Docs Anchor:** ` with the series' `docs_path` and `#go-607` | `- **Source:** ` with the pull request the problem was found on and the proposal's id |
| Sections, in this order, the text directly below each heading | *Rule*, *When Violated — Expected Fix*, *Examples*, *Detection Cue* | the same |

**The repository's name.** A path has one when its first part is the first part of any scope in the index, or the name of a repository the problem was found in. Otherwise the name of the newest place's repository is put in front. Without a place, the path stays as it is.

**Without a pull request** (a proposal a person added), *Source* reads `TODO: where this rule comes from`. Without a valid `docs_path`, *Docs Anchor* reads `TODO`.

*Examples* is one code block in the language of the file where the problem was found (`go`, `ts`, `tsx`, `sql`, `graphql`; else `text`; without a file, `go` for backend and `ts` for the others): the suggested fix under a comment `✅ EXPECTED`, after a `❌ VIOLATION` part that the person fills in. The two marks are comments of that language: `//`, `--` for `sql`, and `#` for `graphql` and `text`, which GAOS writes itself and does not indent. What GAOS does not know reads `TODO:` with what to write; GAOS invents no rule text. `blocker` is what 83 of the 89 high and critical policies in the three repositories have today; the person changes it where it does not fit.

A proposal's texts were written by a model that read an untrusted pull request. As today, `<`, `>` and `&` are escaped in prose; now not inside a pair of single backticks, where Markdown shows them as they are and the escape would be visible. An odd number of backticks, two in a row, or a backslash anywhere escapes everything: `` \` `` opens no code span. A title follows its heading's number, so it cannot start a block. The rule stands on a line of its own: when it starts with a Markdown block mark (`#`, `-`, `+`, `*`, `=`, `_`, `~`, `|`, a backtick fence, or a number with `.` or `)`), that mark gets a backslash. A line of the example that starts with `#`, `<a id`, `---` or `- **` is indented by one space, because the repositories' generator reads headings inside code blocks too.

The text stays in the language the reviewer wrote. The page still says that an AI wrote it.

## 4. Changes

| File | Change |
|---|---|
| new `policynumber.go` | the setting, the index, its reader, series, next number, recommendation |
| new `policydraft.go` | the draft, moved from `handlers_proposals.go` |
| `policyproposals.go`, `store.go`, `schema/32-policy-proposals.sql` | the two properties, `NumberPolicyProposal` |
| `handlers_proposals.go`, `main.go`, `auth_test.go` | the block, `POST /proposals/{id}/sync`, approving |
| `templates/backoffice.html`, `static/app.css` | the block |
| `deploy/stacks/compose.prod.yaml`, `deploy/stacks/dashboard.env.example`, `deploy/check-stacks.sh` | the setting and its check |
| `store_conformance_test.go` | the round trip of the two properties |
| `pustaka/docs` | D-157 (adds the number to BR-80, which still says that a person writes the policy), the register and its counts, the changelog, `integrations/pr-agents.html` |

## 5. Security

| Risk | Answer |
|---|---|
| A reader makes GAOS call GitHub often | one kept index per kind, one read at a time, a minute's pause after a failure; Sync is for admins |
| A hostile index | every field is checked against a pattern or cut (§3.2) and printed as text; links are built from the setting and checked paths |
| A hostile proposal text breaks out of its place in the draft | §3.6; the person is told to check every line |
| The token | the existing review token, sent only to GitHub's API host as today; the write token is not used; GAOS writes nothing to a policy repository |
| Who may save a number | `proposalAdmin` (`handlers_proposals.go:323`): a session, an auto-fix admin, no replay, 32 KiB |

## 6. Tests (TC-1391 to TC-1398)

1. Each kind's draft has the exact text of a recorded policy block; without a number it has `___`. The frontend and automation drafts pass the rules of the repositories' generator (copied as patterns).
2. Hostile title, rule, scope and example: no second heading, anchor or fence outside its place; code spans keep `<`.
3. The next number: a gap, a deprecated last policy, a full series, numbers held by other proposals, a dismissed proposal gives its number back.
4. Sync: saves; keeps a free number; a published one stays until the person takes the next; an old revision, a wrong series, an added proposal and a replay are refused; two proposals at once get two numbers.
5. The recommendation on a small index: by path, by words, and none.
6. The index: wrong prefix, a multiple of 100, a bad file name, too large, not JSON, empty: refused or skipped; a failed read keeps the last one; one read for requests at once; a page view does not retry within a minute.
7. The page: an admin and a reader, not configured, GitHub away; GET writes nothing; approving saves the number, and works without an index.
8. `GAOS_POLICY_REPOS`: the forms, the fallback, bad entries.

By hand: the drafts of the three kinds are pasted into copies of the real repositories and their own `policy-index.py` runs on the two that have it.

## 7. Alternatives

- **The documentation portal's catalog** (`GAOS_CODING_POLICY_URL`), which the reviews use. It has only the Go policies here, and is a copy that follows the repository.
- **Reading the Markdown files.** Eight reads instead of one, and a second parser. The index is generated from them and checked.
- **The AI names the series in its review.** Probably better than §3.4, but it changes the review prompt, which is released only after a paid backtest. It can replace §3.4 later without touching the rest.
- **GAOS opens the pull request in the policy repository.** Not asked for, and it needs a write token there.

## 8. Not included, and open

- Translating a proposal into English; writing the missing sections with an AI.
- Numbers used by open pull requests in a policy repository.
- At the deploy: one Sync per kind shows whether the review account can read the repository; if not, it needs Contents: read there.
- The operator sets `GAOS_POLICY_REPOS` for the frontend and automation repositories at the deploy; the backend needs no new setting.
