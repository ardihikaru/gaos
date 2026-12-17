# Card repository: every kanban card says which repository it is worked in, and linked repositories show a re-checkable verified state

**Status:** Approved by the operator 2026-12-18 (round 2 draft, no second reviewer round at the operator's choice); round 1: `reviews/card-repository-consolidated-1.md` (triage in it)
**Base:** `main` at v0.97.0 (D-138 is the last decision; TC-1179 the last case)
**Version:** v0.98.0 (minor: one new action on an existing route, one new document property, one decision)
**Builds on:** D-127 (the linked-repositories editor, `docs/designs/product-repositories.md`), D-103 (repository kinds), D-088 (cards and labels), D-100 (the PR template and its links), D-091 (defects)
**Amends:** D-127 (2) (the 10-a-minute window now also counts checks) and D-127 (3) (an unlink also drops the repository's check). No closed vocabulary opens.
**Security lens:** applies (a new mutating back-office action that makes outbound forge reads; untrusted repository names rendered in the browser).
**Example names.** This document uses an invented product, *Route Planner*, with `acme/route-tests` (its automation repository), `acme/route-api` (backend) and `acme/route-web` (frontend). It names no real instance (D-085).

## 0. Terms

- **Linked repository** (*entry*): a string in `Master.Repos` (`dashboard/model.go:392` area; edited by `SetRepoLinked`, `dashboard/repolinks.go:105`). `Repos[0]` is the **primary**.
- **Card**: a `TaskRecord` (`dashboard/model.go:965`), shown as a `BoardCard` (`dashboard/board.go:40`).
- **Dedup key**: `TaskRecord.DedupKey` (`model.go:985`).
- **Subject repository** (`About`): the repository the card's *subject* is in: the pull request a reviewer reads, the repository a defect lives in.
- **Working repository** (`Name`): the one repository the card's *change lands in*. It is the subject repository for a card that reads or fixes application code, and the product's **automation repository** (`Master.AutoFix.AutomationRepos[0]`, `model.go:546` area) for a card that writes or plans QA specs (§2.1). The two are different on exactly the cards the operator most needs to tell apart.
- **Subject**: what a card is about, the join key for related tasks: a pull request (`owner/repo#n`), a defect key or a bundle key.
- **Related tasks / related repositories**: §2.2. Display only.
- **Check**: one read of a linked repository on its forge with the review token (`forges.repoReadable`, `repolinks.go:203`) and, when it was readable, one write probe with the write token (`forges.repoWritable`, `repolinks.go:237`).
- **Auto-fix admin**: an account `requestAdmin(r)` answers true for (defined `board_view.go:357`; called `repolinks.go:382`).

## 1. The problem

1. A board card does not say which repository it is worked in. `BoardCard` has `Labels`, `Role`, `Vendor`, `Qa` and others, and no repository (`board.go:40-93`). Only the *title* of a card made by a pull-request event names one (`prflow.go:111`, `:250`), and that is the pull request's repository, not always where the work lands.
2. Related work is invisible. A reviewer card, an E2E-build card and a planner card of one pull request, and the cards of the pull requests its template links, are separate cards with nothing that joins them.
3. A linked repository is verified once, at link time (`handleRepoLink`, `repolinks.go:374-492`), and the answer is thrown away except a toast. After a token is revoked or a repository is renamed, the Repositories block (`templates/backoffice.html:277-304`) still lists it as if it were healthy.

*Observation (motivation, not solved here):* a product whose QA catalog speaks of a frontend repository nobody linked cannot show that repository on any card. Linking it is an operator action (§5).

## 2. The change

Read-time derivation of a card's working repository, subject repository, related repositories and related tasks (display only, like `BoardCard.Qa`, `board.go:60-63`); one chip on the card; a repository filter; and a persisted, re-checkable verification state for each linked repository. It is **re-checkable by hand**, not live: §4 records why a timer and passive recording are deferred.

### 2.0 Change list

| # | File | Kind | What |
|---|---|---|---|
| 1 | `dashboard/cardrepo.go` | create | `CardRepo`, `CardRepoTask`, `RepoCheck`, `RepoCheckView`, `cardIndex`, `buildCardIndex`, `(*MemStore).decorateCardsRepoLocked`, `workingRepoOf`, `cardSubject`, `repoCheckView` (§2.1-§2.5) |
| 2 | `dashboard/board.go` | modify | `BoardCard` gains `Repo *CardRepo` (`json:"repo,omitempty"`) beside `Qa` (`:63`); `Board()` (`:265`) calls the decoration too, so the unpaged document carries it |
| 3 | `dashboard/board_page.go` | modify | `BoardQuery.Repo` (`:51`); `BoardFacets.Repos` (`:71`); `parseBoardQuery` reads `repo` (`:179-214`); `Encode` (`:225`); `clean` (`:365`); `matches(t, text, repo string)` (`:328`); the facet walk derives each task's repository once into `map[taskID]string` (`:450-480`); `decorateCardsLocked` gains an `ix *cardIndex` parameter, nil meaning "build one" (`:412`; callers `:545`, `:569`, `:651`); `cardRev` and `revCard` gain the repo (`:708-733`) |
| 4 | `dashboard/board_view.go` | modify | `RepoOpts []AFOpt` (`:52`) built with `boardOpts("Every repo", …)` after the Label select (`:97`); `Filtered` (`:89`) and `ResetGet` (`:130`) include `repo`; a **Repo** column in `tableHeads` (`:72-75`) |
| 5 | `dashboard/model.go` | modify | `Master.RepoChecks map[string]RepoCheck` beside `RepoKinds` (`:433`); `Clone` copies it (`:660` area) |
| 6 | `dashboard/store.go` | modify | `SetRepoCheck` on `Store` beside `SetRepoLinked` (`:248-250`); `SetRepoLinked` gains `check *RepoCheck` (§2.3); the `readOnly` stubs (`:642-648`) refuse with `reject(replayRefusal)` |
| 7 | `dashboard/store_mem.go`, `dashboard/repolinks.go` | modify | `MemStore.SetRepoCheck`; `MemStore.SetRepoLinked` stores the initial check in the same mutation and deletes it on unlink (§2.3) |
| 8 | `dashboard/store_arcade.go` | modify | `ArcadeStore.SetRepoCheck` wraps the projection (`:610-617` pattern); a struct-valued property follows the **`unitChecks`** path, not `repoKinds`: written through `jsonMap` (`:1061`), loaded as `json.RawMessage` (`:1740`) and decoded with `decodeInto` (`:1811`); `arcadeProductSelect` names `repoChecks` (`:2464`) |
| 9 | `dashboard/repolinks.go` | modify | `handleRepoLink` accepts `action=check` (§2.3); `ownerWarnings`' neighbours unchanged |
| 10 | `dashboard/github.go` | modify | `ghError` gains `Limited bool`, set where a 403 or 429 is a rate limit (`:396-398`), so a check can tell it from a permission answer (§2.3) |
| 11 | `dashboard/handlers_bo.go`, `dashboard/view.go` | modify | `buildBO` fills `ProductDetail.RepoChecks map[string]RepoCheckView`, keyed by the entry **as stored in `m.Repos`** (so `index $d.RepoChecks $r` finds it) (§2.5) |
| 12 | `dashboard/templates/backoffice.html` | modify | `#repoBlock` rows (`:282-291`) gain the state chip, the age and **Check again**; `board-bar` (`:527-537`) gains the Repo select; `board-col` (`:579-592`) renders the chip as plain text without the popover (the server board is what shows until the client mounts, `board.js:3-5`); `board-table` (`:634-663`) gains the Repo cell and `colspan="12"` becomes `13` (`:657`) |
| 13 | `dashboard/static/board.js` | modify | `repoChip(card)` and its popover; `cardFace` (`:167`) appends it. **The vendored `sisflow` files are not edited** (`vendor/sisflow/NOTICE-sisflow.txt`: "Vendored unmodified") |
| 14 | `dashboard/static/live.js` | modify | `BOARD_KEYS` gains `"repo"` (`:144`), or the filter is dropped on the next live refresh |
| 15 | `dashboard/static/app.css` | modify | `.repo-chip`, `.repo-pop`, `.repo-state`, in both themes, with new variables (§2.6) |
| 16 | `dashboard/cardrepo_test.go` | create | TC-1180 … TC-1192 (§3) |
| 17 | `dashboard/repolinks_test.go` | modify | TC-1193 … TC-1198 (§3), including the Arcade round trip beside `TestRepoLinksSurviveARestart` |
| 18 | `dashboard/store_conformance_test.go` | modify | the read-only refusal map gains `SetRepoCheck` |
| 19 | `dashboard/templates/page.html` | modify | static `?v=0.98.0` |
| 20 | `pustaka/docs/integrations/pr-agents.html` | modify | `#linked-repos`: the verified state, **Check again**, "unlinked"; a new `h2 id="card-repository"`: the chip, the popover, the filter, "No repo" (there is no board guide page; this page already owns the board's pull-request cards) |
| 21 | `pustaka/docs/assets/toc/integrations.js` | modify | the `pr-agents` entry gains `card-repository` |
| 22 | `pustaka/docs/assets/toc.js` | modify | `semver: "0.98.0"` |
| 23 | `pustaka/docs/product/qa-test-plan.html` | modify | rows TC-1180 … TC-1201 (§3), their `h3`, the case count (twice) |
| 24 | `pustaka/docs/product/decision-log.html` | modify | D-139 before D-138; "Amended by D-139" on D-127; lede count |
| 25 | `pustaka/docs/assets/toc/product.js` | modify | the case count and the unit-test count in words (`:162`, `:168` today), the decision count |
| 26 | `pustaka/docs/changelog.html` | modify | the v0.98.0 entry |
| 27 | `deploy/check-workspace.sh` | modify | the Go-test count (`:118-119`), the case count (`:133-134`), the decision count (`:135`) |
| 28 | `README.md` | modify | test counts, case count, `Product version 0.98.0` |
| 29 | `.claude/rules/qa-test-plan.md` | modify | highest TC, next TC, the counts, the `dashboard (go test)` map row |

**No DDL file.** `repoKinds`, `gitLabProjects` and `unitChecks` are schema-less document properties (the comment at `store_arcade.go:2459-2460`: a schema-less property "must be named here or it is never read back"); `repoChecks` follows them.
**No new event type.** The record uses `RecordUpdated` (`events.go:38`), already a fold no-op (`fold.go:442`). BR-05 stays closed. **No new route.** **No CSS class outside `app.css`** (the docs component vocabulary is untouched).

**Counts** (re-read at implementation; other sessions move `main`): Go test funcs +19 (13 in `cardrepo_test.go`, 6 in `repolinks_test.go`); registered cases +22 (19 + 3 manual); highest TC 1179 → 1201; decisions +1 (D-139). The exact prose forms the validator greps are derived at implementation from the then-current base, written in the same commit as the register rows.

### 2.1 The working and the subject repository (derived)

`workingRepoOf(t TaskRecord, m Master, ix *cardIndex) (name, about, source string)` reads the card's `DedupKey`. Rows are tried in order; a row matches only its **full structure**, and a mismatch falls through to the next row, so a pull-request card for a repository whose *owner* is named `bundle` or `automation` is never captured by an earlier row.

| # | Full key structure (anchor) | Subject repository `about` | Working repository `name` | `source` |
|---|---|---|---|---|
| 1 | `defect:<defectKey>:<gen>:<job>` (`defecttriage.go:44`, `:49`), the defect in `s.defects` and `Defect.ProductID` equal to the card's product | `Defect.Repo` (`defects.go:98`) | `Defect.Repo` | `defect` |
| 2 | `automation/<productID>/pr:<owner/repo#n>[~gen]` (`automationplanner.go:23`, `:41`), `<productID>` equal to the card's product | the repository of the pull request | `AutomationRepos[0]` | `planner` |
| 3 | `automation/<productID>/<bundle source>` where the source is not `pr:` (a `task:<code>` bundle, `bundles.go:104`) | none | `AutomationRepos[0]` | `planner` |
| 4 | `bundle/<productID>/<bundleKey>:test-planner` (`bundles.go:44`) | none | `AutomationRepos[0]` | `bundle` |
| 5 | `qa-merged/<productID>:<owner/repo>#<n>:<case>` (`mergedrun.go:18`, `:34`) | the text between the first `:` and the last `#` | `AutomationRepos[0]` | `merged run` |
| 6 | `qa-run/<productID>/<client>/<code>/<externalId>:e2e-run` (`api_cards.go:165`) | none | `AutomationRepos[0]` | `QA run` |
| 7 | `staging-create/<productID>:<case>#<n>` (`stagingcreate.go:36-37`) | none | `AutomationRepos[0]` | `QA create` |
| 8 | `policy:<client>/<externalId>` (`api_policy.go:162`) | none | none (tracker-only card) | none |
| 9 | a pull-request key `<owner>/<repo>#<n>:<job>` or `<owner>/<repo>@<sha>:<job>` (`braintown_consumer.go:132-137`; the existing parser `prKeyParts`, `prreview.go:451-471`, already skips rows 2-8) with `<job>` = `e2e-automation` (`prflow.go:52`) | `<owner>/<repo>` | `AutomationRepos[0]` | `E2E automation` |
| 10 | the same pull-request key, any other job (reviewer, unit-test, e2e-run, revision, …) | `<owner>/<repo>` | `<owner>/<repo>` | `pull request` |
| 11 | empty or any other key | none | none | none |

Rules:
- Implementation reuses the existing parsers (`parseDefectCardKey`, `plannerKeyParts`/`plannerSourcePR`, `bundleOfCard` `testplanner.go:170`, `prKeyParts`, `keyJob` `prflow.go:1000`) and adds only a `qa-merged` reader beside `qaMergedCase`. It does not write a second "cut at the last colon" rule.
- `AutomationRepos[0]` empty means `name` is none; `about` still shows, and the chip says `No repo` with the subject in its popover. Nothing is guessed.
- **Every displayed name** (`name`, `about`, every related repository) passes `parseRepo` (`repoid.go:49-59`), and is clipped to 200 runes (`clipRunes`, `board_page.go:216`). A name that fails `parseRepo`, **or holds a bidirectional-control character** (`stripBidi` would change it), is dropped (shown as none), never rendered and never cleaned: cleaned, it could read as a repository the product links and give hostile text a `linked` state (found while implementing TC-1190).
- **Spelling.** When the name equals an entry of `m.Repos` (`strings.EqualFold`, as `productOwns`, `prflow.go:495-503`) the stored spelling is used everywhere (chip, facet, filter value); otherwise the key's text lower-cased. The filter's facet therefore never lists one repository twice.
- **State.** `linked` when `name` is in `m.Repos`; `unlinked` when it is not (unlinked after the card was made); `none` when there is no `name`. A card whose `name` is the automation repository and which is no longer linked shows `unlinked` as well.
- **Kind.** `m.RepoKinds[strings.ToLower(entry)]` when `linked`, else "".
- A product's cards are decorated under the store read lock, in the same walk the board already does (`board_page.go:450`).

### 2.2 Related tasks and related repositories

`cardSubject(t)`: the pull-request reference `owner/repo#n` (lower-cased, `~gen` removed) for rows 2, 5 and 9-10; for an `@sha` card, the reference `owner/repo@sha`; the defect key for row 1; the bundle key for rows 3-4 (`pr:<ref>` or `task:<code>`); "" otherwise.

`cardIndex`, built once per request by `buildCardIndex(s, m, productID)` (one pass over the product's tasks and one over its pull-request rows; the defects the derivation needs are read from `s.defects`, `store_mem.go:222`):
- `bySubject map[string][]*TaskRecord`;
- `prByRef map[string]PullRequest`, keyed by the lower-cased `owner/repo#n` (a `PullRequest.Key` is `productId/owner/repo#n`, `pullrequests.go:36`; the product prefix is cut);
- `byBundle map[string][]PullRequest`, keyed by `PullRequest.BundleKey` (`pullrequests.go:58`).

For a card with subject `S`:
- **Related tasks** = `bySubject[S]` without the card; for a pull-request subject also the cards of every reference in that row's `Links` (`pullrequests.go:57`) and of every row in its `byBundle`, and the bundle's test-planner card; for a bundle subject the cards of every member row and of the members' `Links`.
- **Related repositories** = the distinct `name` and `about` of those cards; the repositories of the linked and bundled rows **found in this product's `prByRef` only** (a template link to an unknown `owner/repo#n` contributes nothing: a pull-request author cannot put arbitrary names on the operator's board); for a defect, `Defect.TargetRepos` (`defects.go:85`). The card's own `name` is removed.
- **Bound.** At most 5 of each; `MoreTasks` and `MoreRepos` count the rest. Tasks ordered by `TaskRecord.Ordinal` then `ID`; repositories alphabetical, case-folded.
No card is created, moved or changed: this is a read.

```go
type CardRepo struct {
	Name      string         `json:"name"`            // working repository, "" when none
	About     string         `json:"about,omitempty"` // subject repository, when it differs from Name
	Kind      string         `json:"kind,omitempty"`  // "be" | "fullstack" | ""
	State     string         `json:"state"`           // "linked" | "unlinked" | "none"
	Source    string         `json:"source,omitempty"`
	Repos     []string       `json:"repos,omitempty"`
	Tasks     []CardRepoTask `json:"tasks,omitempty"`
	MoreRepos int            `json:"moreRepos,omitempty"`
	MoreTasks int            `json:"moreTasks,omitempty"`
}
// CardRef already exists (conversation.go:33); this type is new.
type CardRepoTask struct {
	ID     string `json:"id"`     // only an id that matches cardIDPattern (cardlink.go:15) is sent
	Title  string `json:"title"`  // clipped to 90 runes (afLine)
	Status string `json:"status"`
}
```

### 2.3 The verified state of a linked repository

```go
// RepoCheck is what the last check found. Stored on the product, keyed by the lower-cased entry.
type RepoCheck struct {
	Read  bool   `json:"read"`
	Write string `json:"write"`          // "yes" | "no" | "none" (no write token for that forge) | "unknown" (not confirmed)
	Note  string `json:"note,omitempty"` // the text the check answered, clipped to 200 runes
	At    int64  `json:"at"`             // unix seconds
	By    string `json:"by"`             // set by the store to actorAlias(actor) (prflow.go:705), never the email
}
```

**One mutation on link.** `SetRepoLinked(ctx, productID, entry, linked, pin, check *RepoCheck, actor)` (`store.go:248-250`) takes the initial check with the pin; on a link it stores it in the same mutation (one `Result`, one Arcade transaction), on an unlink `check` is nil and the repository's check is deleted (`delete(m.RepoChecks, lower(stored))`), so a re-link starts unchecked. This is D-127 (3)'s list (kind, pin) plus the check.

**`SetRepoCheck(ctx, productID, entry string, c RepoCheck, actor string) (Result, error)`** (`action=check` only): under `s.mu`; no product → `ErrNotFound`; the entry not in `m.Repos` → `repoRefusal{404, "Not linked: <entry>."}`. It stores `c` with `By` set by the store, and **always returns `Result{Master: &clone}`** (`ArcadeStore.persist` writes the product only when `Result.Master` is set, `store_arcade.go:759-771`; BR-06). **Every recorded check emits one `RecordUpdated` event** (BR-02: a check changes `At` and `By` at least): `<product>: <entry> checked by <alias>: <readable|unreadable>, <write state>` with `Rule: "repo-check"`, and `, changed` when `Read` or `Write` differs from the previous check or when there was none and the result is not fully healthy. The route's 10-a-minute window bounds the event rate.

**`handleRepoLink` for `action=check`** (`repolinks.go:374`). The action whitelist (`:396`) becomes `link`, `unlink`, `check`. Order (the existing steps are kept):
1. `requestAdmin` → 403 (`:382`).
2. 4 KiB body cap; `ParseForm` → 400 (`:386`).
3. The whitelist → 400.
4. A replay view → 409 (`:400-403`), **before any forge call**.
5. `Master` load → 404 `No such product.` (`:405-409`).
6. The entry has no case-insensitive match in `m.Repos` → 404 `Not linked: <entry>.` The forge target is the **stored string**, never the form's.
7. `!s.repoLinkAllowed(now)` → 429 (the one 10-a-minute window; link and check share it, a deliberate trade-off recorded in D-139: one number bounds the forge budget).
8. No review token for the forge or no `repoReader` → 422 with the link path's texts (`:419-428`).
9. `rd.repoReadable(ctx, stored)` under `repoLinkTimeout`:
   - a **timeout, a rate limit** (`ghError.Limited`, change 10; a secondary-limit 403 and a 429) **or any other non-access error** → 424 `The forge did not answer; try again in a minute.` and **nothing is recorded**;
   - an **access answer** (401, 403 that is not a rate limit, 404, a redirect, `errNotThatRepo`, or, on GitLab, `facts.ProjectID` differing from a non-zero pin in `m.GitLabProjects[lower(entry)]`, the case `SetRepoLinked` refuses, `repolinks.go:132-138`) is a **result**: it is recorded as `Read:false`, `Write:"unknown"`, `Note` = the `readRefusal` text (`:496`), **no write probe runs**. The response is the usual 200 `renderBOAfter` (`handlers_bo.go:636`) with that text as the toast, so the block shows `Cannot read`. A check never writes a pin.
10. On a read success the write probe runs as the link path does (`:449-458`): `Write` = `yes` / `no` from `writeAccess`; `none` when the forge has no write client; on a write-probe **timeout or non-access error** the **previous** `Write` is kept (`unknown` when there was none). `Note` = `writeNote(...)` (`:361-371`).
11. `SetRepoCheck`, then `renderBOAfter` with the toast.

Link path: `handleRepoLink` builds the `RepoCheck` from the `facts` and `wa`/`werr` it already holds (`:440-459`) and passes it to `SetRepoLinked`: no second forge call, no second mutation.

### 2.4 The board filter

- `BoardQuery.Repo string`: a working-repository name (stored spelling), or `-` for "No repo". `parseBoardQuery` reads `repo`; `Encode` writes it; `clean` clears it when the product's cards do not offer it (`board_page.go:362-364`); `Filtered` and `ResetGet` (`repo=` listed empty, because "a key present in the URL wins even when empty", `board_page.go:143-147`) include it; `live.js` `BOARD_KEYS` includes it.
- `BoardFacets.Repos`: the distinct `name`s on the product's cards, sorted, with `-` appended when any card has none. The facet walk (`board_page.go:450`) derives `map[taskID]string` once from `workingRepoOf`; `matches(t, text, repo)` compares it. No second pass.
- The select reads "Every repo" and sits after the Label select.

### 2.5 The Repositories block (back office)

Each row of `#repoBlock` gains, under the name and the existing note line, a state chip, the age and, for an auto-fix admin, **Check again** (a form posting to `products/{id}/repos` with `action=check`, the Unlink form's pattern, `:285-289`, with `hx-disabled-elt="find button"` and a spinner inside the button).

`RepoCheckView{Chip, Tone, AgeText, DateTime, By string; Stale bool}`, built by `repoCheckView(m, now)` in `cardrepo.go` and keyed in `ProductDetail.RepoChecks` by the entry as stored. `now` is `time.Now()` in `buildBO`, so the template has no clock. The chip:

| Check | Chip | Tone |
|---|---|---|
| none stored | `Not checked yet` | quiet, dashed |
| `Read` and `Write=yes` | `Readable · writable` | quiet |
| `Read` and `Write=no` | `Readable · read-only` | quiet |
| `Read` and `Write=none` | `Readable · no write token` | quiet |
| `Read` and `Write=unknown` | `Readable · write unconfirmed` | warm |
| `!Read` | `Cannot read` | alarm |

`Stale` (`At` more than 7 days ago, `repoCheckStale` a package const) adds a second chip `Check is old` (warm) beside the state chip. The age reads `checked 3 d ago by <alias>` in a `<time datetime>` (the pattern of `needs.html:40`).

### 2.6 The UI (craft)

**Card face** (`board.js`, `cardFace`, `:167`): one `repoChip(card)` built with `document.createElement` and `textContent` only (the pattern of `qaBadge`, `:52`), appended to the meta row. `linked`: the short name (text after the last `/`) and a kind dot, quiet muted ink, the full name in `title`. `none`: a dashed `No repo`. `unlinked`: an amber `<short name> · unlinked`. **Exactly two coloured states on the card** (none, unlinked); the back office adds the alarm and warm chips of §2.5. The chip is a `<button aria-expanded>` that opens a small non-modal popover: *Worked in* (full name and `source`), *About* (the subject repository, when it differs), *Related repositories*, *Related tasks*. Each related task is a link whose `href` is set as a property to `"c/" + encodeURIComponent(id)` (relative to the page's `<base>`, `auth.go:545`; never `innerHTML`); it lands on the board through the card link's 303 (`cardlink.go:18-37`), which is the accepted behaviour. Lists show 5 and `+N more`. Esc and an outside click close it; focus returns to the chip.
**Motion** (`/review-animations`; the standards live in the skill, not here): `transform` and `opacity` only, no `transition: all`, ease-out, origin-aware, under 200 ms, `:active` press feedback, `prefers-reduced-motion` honoured, and **nothing animates when a live refresh redraws a card**.
**Back-office block:** the chip and age change with a short opacity crossfade; the button shows its spinner within one frame (Doherty).
**Laws of UX applied:** Jakob (the GitHub `owner/repo` form), Hick (one filter, one chip), Miller (five related items), Von Restorff (only the exceptional states are coloured), Fitts (button size).
**Colour:** new variables `--repo-warn`, `--repo-bad` and their dim pairs in **both** `data-theme` blocks, or the change does not land.
**`/break-ui` edge cases before it is called done:** a 200-character name; a GitLab path with four segments; a card with 0 and 50 related tasks; a product with 0, 1 and 64 repositories; a card whose repository was unlinked; a check older than a year; two checks in one second; an owner named `bundle`.

### 2.7 Documentation

`pr-agents.html#linked-repos` explains the state chips and **Check again**; `#card-repository` explains the chip, the popover, the filter and `No repo`. D-139 records: *a card's repository is derived, never stored; the working repository is where the change lands, the subject repository is what it is about; verification is re-checked by hand, not on a timer; link and check share one rate window.*

### 2.8 Phases (each leaves the tree building)

| Phase | Changes | Exit condition (command → expected) |
|---|---|---|
| 1 Model and store | 5, 6, 7, 8, 10, 18 | `cd dashboard && go build ./... && go vet ./... && go test -run 'Contract\|RepoCheck\|RepoLink' ./...` → ok |
| 2 Derivation and board document | 1 (derivation), 2, 3 | `go test -run 'TheWorkingRepository\|RelatedTasks\|RelatedRepositories\|Prefix' ./...` → ok; `go test -bench BoardPage -run xxx ./...` runs and its time is reported in the PR |
| 3 Filter and server templates | 4, 12 (`board-bar`, `board-col`, `board-table`), 14 | `go test -run 'RepoFilter\|NoRepo\|BoardDocument' ./...` → ok |
| 4 Check action and block | 9, 11, 12 (`#repoBlock`), 17 | `go test -run 'ACheck\|OnlyAnAutoFixAdmin\|Unlinking' ./...` → ok |
| 5 Client and style | 13, 15, 19 | `/run` the dashboard, exercise TC-1199 … TC-1201 by hand, both themes |
| 6 Docs and registers | 20 … 29 | `deploy/check-workspace.sh` → all green; `pustaka check` → ok; `go test ./...` in `dashboard/` and `pustaka/` → ok |

## 3. Tests

Go tests; every one is a registered case (positive `+`, negative `-`):

| TC | Pol. | Test | File | Proves |
|---|---|---|---|---|
| 1180 | + | `TestThePullRequestCardNamesItsRepositoryFromItsKey` | cardrepo_test | row 10, `#n` and `@sha`, a GitLab path |
| 1181 | + | `TestTheDefectCardNamesTheDefectsRepository` | cardrepo_test | row 1; none when the defect has none or is another product's |
| 1182 | + | `TestAutomationCardsAreWorkedInTheAutomationRepository` | cardrepo_test | rows 2-7 and 9: `name` = `AutomationRepos[0]`, `about` = the pull request's |
| 1183 | - | `TestACardWithoutAWorkingRepositoryHasNone` | cardrepo_test | rows 8, 11, and an empty `AutomationRepos` (`No repo` with `about`) |
| 1184 | - | `TestAnUnlinkedRepositoryShowsAsUnlinkedOnItsOldCards` | cardrepo_test | state `unlinked` after unlink |
| 1185 | - | `TestAnOwnerNamedLikeAKeyPrefixIsStillAPullRequest` | cardrepo_test | owners `bundle`, `automation`, `qa-run`, `staging-create` |
| 1186 | + | `TestRelatedTasksShareASubjectAndAreBoundedAtFive` | cardrepo_test | §2.2 and `MoreTasks` |
| 1187 | - | `TestRelatedRepositoriesComeOnlyFromThisProductsRows` | cardrepo_test | template links, bundle rows, unknown links ignored, `MoreRepos` |
| 1188 | + | `TestTheRepoFilterNarrowsTheBoardAndRoundTrips` | cardrepo_test | `parseBoardQuery`, `matches`, `Encode`, `clean`, `Filtered`, `ResetGet` |
| 1189 | + | `TestTheRepoFilterOffersNoRepoOnlyWhenACardHasNone` | cardrepo_test | the `-` facet; one spelling per repository |
| 1190 | - | `TestARepositoryNameIsValidatedStrippedAndClipped` | cardrepo_test | `parseRepo`, a bidi control drops the name, 200 runes |
| 1191 | + | `TestEveryBoardDocumentCarriesTheRepo` | cardrepo_test | paged, single-card and unpaged documents |
| 1192 | + | `TestAnUnlinkReSendsTheColumnOnALiveRefresh` | cardrepo_test | `cardRev` carries the repo |
| 1193 | + | `TestACheckRecordsReadAndWriteAndEmitsAnEventEachTime` | repolinks_test | §2.3, the `changed` suffix |
| 1194 | - | `TestACheckTimeoutOrRateLimitRecordsNothingAndAReplayIsRefusedFirst` | repolinks_test | 424, `Limited`, 409 before any forge call, 404 unlinked |
| 1195 | - | `TestOnlyAnAutoFixAdminCanCheckAndTheWindowIsShared` | repolinks_test | 403, 429 shared with link |
| 1196 | + | `TestLinkingStoresTheFirstCheckAndUnlinkingDeletesIt` | repolinks_test | one mutation, re-link starts unchecked |
| 1197 | - | `TestACheckOfAReplacedGitLabProjectIsRecordedAsUnreadable` | repolinks_test | the pin comparison; no pin written |
| 1198 | + | `TestRepoChecksSurviveAnArcadeRoundTrip` | repolinks_test | the `unitChecks` path; reopen and read back (skips without the ArcadeDB test target) |

Manual cases (the product owner runs them, D-025): **TC-1199** the chip and popover: keyboard, Esc, both themes; **TC-1200** the Repositories block: all six states of §2.5 and Check again with its spinner; **TC-1201** the `/break-ui` worst-case toggle: no overflow, no layout shift. Section `h3`: `go-card-repository` for 1180-1198, `manual-card-repository` for 1199-1201.

A benchmark beside the existing board-page test measures the decoration's cost; it is not a registered case.

## 4. Alternatives considered

- **A stored `Task.repo` column.** Rejected: DDL, a migration of every card, a field on the `TaskPlanned` payload (`api_cards.go:72-73`); old cards would stay blank. A derived value is right for old and new cards the day it ships.
- **A timer that re-checks every repository.** Rejected for v1: an unattended outbound call and write probe per repository spends the token's rate limit.
- **Recording the outcome of the forge reads GAOS already makes (passive).** Deferred: it would give a live state at no extra cost, but it needs a classifier on every forge client (`ghErrorClass`, `github.go:349-350`) and is a design of its own. It is the follow-up if "Check is old" is common in practice.
- **A cross-product repository page.** Rejected for v1: the block is the per-product list; a cross-product page repeats `ownerWarnings`' job (`repolinks.go:324`).
- **Dropping the related lists** (suggested in review). Declined: related tasks and related repositories were asked for by the operator on 2026-12-18.

## 5. Non-goals

Choosing a repository when planning a card; changing which repositories trigger flows (`Master.Repos` semantics, D-127); a new event type or route; editing the vendored `sisflow` board; auto-linking sibling repositories; linking a product's missing frontend or integration repositories on a live instance (an operator action after release); a timer or passive recording.

## 6. Risks

- **The derivation cannot know a card's work location when the key does not say.** Those cards say `No repo`, honestly, and the filter finds them (`-`).
- **A repository name from a forge is hostile text.** It passes `parseRepo`, loses bidi controls, is clipped, and is rendered with `textContent`; the popover links only to `c/<encoded id>` for an id that matches `cardIDPattern`; related repositories come only from this product's own rows.
- **`check` is an outbound call an admin can trigger.** Admin-only, resolved from the stored entry, shares the 10-a-minute window (one admin can use it up: a stated trade-off), records nothing on a timeout or a rate limit, and every recorded check leaves an event.
- **Cost.** (Amended in v0.98.1.) A board page: one pass over the product's tasks and one over its pull-request rows per request, under the read lock, as the board walk already does. A single card (`BoardCard`, every drag) builds no such index: it reads only the cards that share its subject (`buildCardIndexFor`), because the full index cost it 800 KB on 2,000 cards. Before that fix: one pass over the product's tasks and one over its pull-request rows per request, under the read lock, as the board walk already does (`board_page.go:5-10` records why it must stay cheap). The benchmark in §3 reports it.
